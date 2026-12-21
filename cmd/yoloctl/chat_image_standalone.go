package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/filelink"
)

// Standalone human chat owns its host terminal, so it is its own image host:
// it probes the terminal once, reads, prepares and draws previews itself and
// filters every frame so that only its one preview's placeholder cells
// display, as the outer TUI does for a chat pane. It shares the TUI's probe,
// preparation, ID, cache and filter code (internal/chatimage). Standalone
// yoloctl follow uses the same host for the pictures its document links to
// (follow_image_standalone.go).

const (
	standaloneUnknown = iota
	standaloneProbing
	standaloneSupported
	standaloneUnsupported
)

type standaloneImages struct {
	ctx   context.Context
	space string
	read  func(context.Context, string, chatimage.Frame) ([]byte, error)
	send  func(tea.Msg) // the program's Send, for finished jobs
	// nav is the view's pinned navigation context, which a linked picture
	// (the file source) is read inside; nil serves none. readFile reads it.
	nav      *filelink.Context
	readFile func(context.Context, filelink.Context, string) ([]byte, error)

	state        int
	probe        *chatimage.Probe
	generation   uint64 // advertised capability; 0 before the first
	ids          *chatimage.IDs
	cellW, cellH int // CSI 16t; zero while unmeasured

	diagramRequest uint64
	diagramRefit   chatimage.Frame
	prepareDiagram func(context.Context, chatimage.Frame, int, int) (chatimage.Prepared, error)
	job            *standaloneJob
	cache          chatimage.Cache
	// active are the shown previews, oldest first, at most limit
	// (seams.image_previews).
	active []chatimage.Placement
	limit  int
}

type standaloneJob struct {
	req          chatui.PreviewRequest
	frame        chatimage.Frame
	generation   uint64
	cellW, cellH int
	cancel       context.CancelFunc
	prepared     chatimage.Prepared
	err          error
	// followers asked for the same file at the same size during the read.
	followers []standalonePreviewMsg
}

type (
	standaloneProbeTick  uint64
	standalonePreviewMsg struct {
		req   chatui.PreviewRequest
		frame chatimage.Frame
		err   error
	}
	standaloneReleaseMsg string
	standaloneJobDone    struct{ job *standaloneJob }
)

// ownsTerminalImages reports whether this chat view is its own image host: it
// has no TUI image channel, is not inside a TUI (whose emulated terminal it
// must never probe) and seams.images is on.
func ownsTerminalImages(previews *chatPreviews, yoloctlTUI string, enabled bool) bool {
	return previews.conn == nil && yoloctlTUI != "1" && enabled
}

func newStandaloneImages(ctx context.Context, space string, read func(context.Context, string, chatimage.Frame) ([]byte, error)) *standaloneImages {
	var seed [4]byte
	_, _ = rand.Read(seed[:])
	return &standaloneImages{ctx: ctx, space: space, read: read, readFile: readLinkedImage, ids: chatimage.NewIDs(binary.BigEndian.Uint32(seed[:])), limit: 1}
}

// configure installs the preview callbacks. Identities are captured when the
// person asks, as for the TUI channel.
func (img *standaloneImages) configure(s *chatSession, opts *chatui.Options) {
	opts.DiagramControl = standaloneDiagramControl
	opts.PreviewImage = func(req chatui.PreviewRequest) tea.Cmd {
		s.mu.Lock()
		header := s.header
		s.mu.Unlock()
		return func() tea.Msg { return standalonePreviewRequest(header, req) }
	}
	opts.ReleasePreview = func(token string) tea.Cmd {
		return func() tea.Msg { return standaloneReleaseMsg(token) }
	}
}

func standalonePreviewRequest(header chatstream.Header, req chatui.PreviewRequest) standalonePreviewMsg {
	frame, err := chatPreviewFrame(header, req)
	return standalonePreviewMsg{req: req, frame: frame, err: err}
}

// standaloneChat wraps the view's model: image messages stay here,
// everything else reaches the view, and its frames are filtered. translate,
// when set, turns the host's replies into the view's own messages.
type standaloneChat struct {
	inner     tea.Model
	img       *standaloneImages
	translate func(tea.Msg) tea.Msg
}

func (img *standaloneImages) wrap(inner tea.Model) tea.Model {
	return &standaloneChat{inner: inner, img: img}
}

func (c *standaloneChat) Init() tea.Cmd { return tea.Batch(c.inner.Init(), c.img.start()) }

func (c *standaloneChat) View() tea.View {
	v := c.inner.View()
	v.Content = c.img.filter(v.Content)
	v.ReportFocus = v.ReportFocus || c.img.supported()
	return v
}

func (c *standaloneChat) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	generation := c.img.generation
	imgCmd, handled := c.img.update(msg)
	if handled {
		if _, measured := msg.(uv.CellSizeEvent); !measured || generation == c.img.generation {
			return c, imgCmd
		}
		// Commit the measurement in the pane before a queued ready message
		// can arrive for a tile rendered at the old cell size.
		msg, imgCmd = c.img.capability(), nil
	}
	if c.translate != nil {
		msg = c.translate(msg)
	}
	var cmd tea.Cmd
	c.inner, cmd = c.inner.Update(msg)
	cmd = tea.Batch(imgCmd, cmd)
	switch msg.(type) {
	case tea.FocusMsg, tea.WindowSizeMsg:
		if c.img.supported() {
			// Font changes can change cell pixels without changing the grid.
			cmd = tea.Batch(cmd, tea.Raw("\x1b[16t"))
		}
	}
	return c, cmd
}

// start asks the host terminal for its version, a non-storing graphics query
// and its cell size, once.
func (img *standaloneImages) start() tea.Cmd {
	id, ok := img.ids.Next()
	if !ok {
		img.state = standaloneUnsupported
		return nil
	}
	img.state = standaloneProbing
	img.probe = chatimage.NewProbe(1, id, time.Now())
	return tea.Batch(
		tea.RequestTerminalVersion,
		tea.Raw(img.probe.GraphicsQuery()+"\x1b[16t"),
		tea.Tick(chatimage.ProbeBudget, func(time.Time) tea.Msg { return standaloneProbeTick(1) }),
	)
}

// update handles the owner's messages and reports whether msg was one of
// them; the terminal version reply also reaches chat.
func (img *standaloneImages) update(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.TerminalVersionMsg:
		if img.probe != nil {
			img.probe.Version(msg.Name)
			return img.checkProbe(), false
		}
		return nil, false
	case uv.KittyGraphicsEvent:
		if img.probe != nil {
			img.probe.Graphics(msg.Options.ID, string(msg.Payload))
		}
		return img.checkProbe(), true
	case uv.CellSizeEvent:
		return img.acceptCellSize(msg.Width, msg.Height), true
	case standaloneProbeTick:
		if img.probe != nil {
			img.probe.Expire()
		}
		return img.checkProbe(), true
	case standalonePreviewMsg:
		return img.answer(msg), true
	case standaloneDiagramMsg:
		return img.diagram(chatimage.Frame(msg)), true
	case standaloneReleaseMsg:
		return img.release(string(msg)), true
	case standaloneJobDone:
		finished := img.finish(msg.job)
		return tea.Batch(finished, img.startDiagramRefit()), true
	}
	return nil, false
}

func (img *standaloneImages) supported() bool {
	return img.state == standaloneSupported && img.cellW > 0 && img.cellH > 0
}

func (img *standaloneImages) checkProbe() tea.Cmd {
	if img.probe == nil {
		return nil
	}
	ok, done := img.probe.Result(time.Now(), img.cellW > 0 && img.cellH > 0)
	if !done {
		return nil
	}
	img.probe = nil
	img.state = standaloneUnsupported
	if ok {
		img.state = standaloneSupported
	}
	return img.advertise()
}

// advertise starts a new capability generation: chat collapses a preview of
// an older one, and the cache is cleared.
func (img *standaloneImages) advertise() tea.Cmd {
	img.generation++
	img.cache.Clear()
	capability := img.capability()
	return func() tea.Msg { return capability }
}

func (img *standaloneImages) capability() chatui.PreviewCapabilityMsg {
	capability := chatui.PreviewCapabilityMsg{Supported: img.supported(), Generation: img.generation,
		MaxCols: chatimage.MaxPreviewCells, MaxRows: chatimage.MaxPreviewCells}
	if capability.Supported {
		capability.Pixels = chatimage.CellPixels{Width: img.cellW, Height: img.cellH}
	}
	return capability
}

// acceptCellSize records a measured cell size; a change after the probe is a
// new generation, since shown previews were scaled for the old size.
func (img *standaloneImages) acceptCellSize(w, h int) tea.Cmd {
	if w < 1 || h < 1 || w > 1<<12 || h > 1<<12 || (w == img.cellW && h == img.cellH) {
		return nil
	}
	img.cellW, img.cellH = w, h
	if img.probe != nil {
		return img.checkProbe()
	}
	if img.state == standaloneSupported {
		img.diagramRefit = chatimage.Frame{}
		if job := img.job; job != nil && job.frame.Op == chatimage.OpDiagram {
			job.cancel()
			img.job = nil
		}
		return img.advertise()
	}
	return nil
}

func previewError(req chatui.PreviewRequest, code string) tea.Cmd {
	return func() tea.Msg { return chatui.PreviewErrorMsg{Request: req.Request, Code: code} }
}

// answer replies to one preview request: stale, unsupported or busy at once,
// a cached preview without another read, otherwise the single read/decode
// job of this process starts.
func (img *standaloneImages) answer(msg standalonePreviewMsg) tea.Cmd {
	req := msg.req
	switch {
	case msg.err != nil:
		return previewError(req, "failed")
	case req.Generation != img.generation:
		return previewError(req, "stale")
	case !img.supported():
		return previewError(req, "unsupported")
	case msg.frame.Source == chatimage.SourceFile:
		return img.answerFile(msg)
	case img.read == nil:
		return previewError(req, "unavailable") // a view without posted files: no reader call
	}
	// Before the cache: a person's request, even one the cache answers,
	// ends an automatic read, so its late result never replaces theirs.
	var superseded []tea.Cmd
	if j := img.job; j != nil {
		switch {
		case j.frame.Source == "" && msg.frame.Source == "" &&
			chatimage.CacheKey(j.frame, j.cellW, j.cellH) == chatimage.CacheKey(msg.frame, img.cellW, img.cellH):
			// The same file at the same size: its own placement from that read.
			j.followers = append(j.followers, msg)
			if !msg.frame.Auto {
				j.frame.Auto = false // a person's now: no longer ended by another
			}
			return nil
		case j.frame.Auto && !msg.frame.Auto:
			// A person's request never waits for an automatic one.
			superseded = img.endJob(j)
		}
	}
	if msg.frame.Source == "" {
		if p, ok := img.cache.Get(chatimage.CacheKey(msg.frame, img.cellW, img.cellH)); ok {
			return tea.Batch(append(superseded, img.show(req, p))...)
		}
	}
	if img.job != nil {
		return previewError(req, "busy") // another file is being read
	}
	// The read captures msg.frame by value. Followers can change job.frame.Auto.
	read, space := img.read, img.space
	img.startJob(req, msg.frame, func(ctx context.Context) ([]byte, error) { return read(ctx, space, msg.frame) })
	return tea.Batch(superseded...)
}

// answerFile answers a picture a document links to: always a fresh read
// inside the view's pinned navigation context, never from the cache and
// never joined with another read. It ends an automatic read as a person's
// request does.
func (img *standaloneImages) answerFile(msg standalonePreviewMsg) tea.Cmd {
	if img.nav == nil || img.readFile == nil {
		return previewError(msg.req, "unavailable")
	}
	var superseded []tea.Cmd
	if j := img.job; j != nil {
		if !j.frame.Auto || msg.frame.Auto {
			return previewError(msg.req, "busy") // another file is being read
		}
		superseded = img.endJob(j)
	}
	nav, readFile, path := *img.nav, img.readFile, msg.frame.Path
	img.startJob(msg.req, msg.frame, func(ctx context.Context) ([]byte, error) {
		if msg.frame.FileOrigin != "" {
			var err error
			nav, err = verifyFileOrigin(ctx, nav, filelink.Target{Mode: nav.Mode, Space: nav.Space, Root: msg.frame.FileRoot, Path: path, Origin: msg.frame.FileOrigin})
			if err != nil {
				return nil, err
			}
		}
		return readFile(ctx, nav, path)
	})
	return tea.Batch(superseded...)
}

// endJob cancels job j, answering it and its followers busy.
func (img *standaloneImages) endJob(j *standaloneJob) []tea.Cmd {
	j.cancel()
	img.job = nil
	out := []tea.Cmd{previewError(j.req, "busy")}
	for _, f := range j.followers {
		out = append(out, previewError(f.req, "busy"))
	}
	return out
}

// startJob starts this process's single read/decode job: read, then
// prepare, and the program learns when it is done.
func (img *standaloneImages) startJob(req chatui.PreviewRequest, frame chatimage.Frame, read func(context.Context) ([]byte, error)) {
	ctx, cancel := context.WithTimeout(img.ctx, chatViewRequestTimeout)
	job := &standaloneJob{req: req, frame: frame, generation: img.generation, cellW: img.cellW, cellH: img.cellH, cancel: cancel}
	img.job = job
	send := img.send
	go func() {
		defer cancel()
		data, err := read(ctx)
		if err == nil {
			job.prepared, err = chatimage.Prepare(data, job.cellW, job.cellH, frame.MaxCols, frame.MaxRows)
		}
		if err == nil {
			err = ctx.Err()
		}
		job.err = err
		if send != nil {
			send(standaloneJobDone{job: job})
		}
	}()
}

// finish consumes the finished job: a result for an older generation, a
// withdrawn capability or another cell size is stale; otherwise it is cached
// and shown.
func (img *standaloneImages) finish(job *standaloneJob) tea.Cmd {
	if img.job != job {
		return nil // cancelled
	}
	img.job = nil
	reqs := []chatui.PreviewRequest{job.req}
	for _, f := range job.followers {
		reqs = append(reqs, f.req)
	}
	each := func(code string) tea.Cmd {
		var cmds []tea.Cmd
		for _, r := range reqs {
			cmds = append(cmds, func() tea.Msg { return chatui.PreviewErrorMsg{Request: r.Request, Code: code} })
		}
		return tea.Batch(cmds...)
	}
	switch {
	case job.generation != img.generation || !img.supported() || job.cellW != img.cellW || job.cellH != img.cellH:
		return each("stale")
	case errors.Is(job.err, chatimage.ErrNotPNG):
		return each("not_png")
	case errors.Is(job.err, chatimage.ErrTooLarge):
		return each("too_large")
	case job.err != nil:
		return each("failed")
	}
	if job.frame.Op == chatimage.OpDiagram {
		return img.showDiagram(job.frame, job.prepared)
	}
	if job.frame.Source == "" {
		// A linked picture is read afresh at each Show.
		img.cache.Put(chatimage.CacheKey(job.frame, job.cellW, job.cellH), job.prepared)
	}
	cmds := make([]tea.Cmd, 0, len(reqs))
	for _, r := range reqs {
		cmds = append(cmds, img.show(r, job.prepared))
	}
	return tea.Sequence(cmds...)
}

// show deletes the previous image, transmits p under a new ID and answers
// ready only after the transmit is written.
func (img *standaloneImages) show(req chatui.PreviewRequest, p chatimage.Prepared) tea.Cmd {
	return img.place(req, p, "")
}

func (img *standaloneImages) place(req chatui.PreviewRequest, p chatimage.Prepared, hash string) tea.Cmd {
	id, ok := img.ids.Next()
	if !ok {
		return previewError(req, "failed")
	}
	var seq strings.Builder
	order := req.Order
	if issued := img.ids.Allocated(); order == 0 || order > issued {
		order = issued
	}
	shown := chatimage.Placement{ID: id, Rows: p.Rows, Cols: p.Cols, Token: rand.Text(), Order: order, Request: req.Request, Generation: img.generation, SourceHash: hash}
	var evicted []chatimage.Placement
	img.active, evicted = chatimage.PlacePreview(img.active, shown, img.limit)
	var cmds []tea.Cmd
	for _, old := range evicted {
		seq.WriteString(chatimage.DeleteSequence(old.ID))
		cmds = append(cmds, func() tea.Msg {
			return chatui.PreviewErrorMsg{Request: old.Request, Code: "evicted", Token: old.Token}
		})
	}
	seq.WriteString(chatimage.TransmitSequence(id, p))
	ready := chatui.PreviewReadyMsg{Request: req.Request, Generation: img.generation, Token: shown.Token,
		ID: id, Cols: p.Cols, Rows: p.Rows, Format: p.Format, Animated: p.Animated, Order: order, Tile: p.Tile}
	return tea.Sequence(append(cmds, tea.Raw(seq.String()), func() tea.Msg { return ready })...)
}

// release deletes the shown image token names, and only it.
func (img *standaloneImages) release(token string) tea.Cmd {
	for i, p := range img.active {
		if token != "" && p.Token == token {
			img.active = append(append([]chatimage.Placement(nil), img.active[:i]...), img.active[i+1:]...)
			return tea.Raw(chatimage.DeleteSequence(p.ID))
		}
	}
	return nil
}

// filter neutralizes every placeholder cell that is not one of the shown
// preview's cells.
func (img *standaloneImages) filter(content string) string {
	if !strings.ContainsRune(content, chatimage.Placeholder) {
		return content
	}
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		lines[i] = chatimage.FilterLine(line, img.active)
	}
	return strings.Join(lines, "\n")
}

// close cancels a running job and deletes the shown image once the program
// has exited.
func (img *standaloneImages) close(w io.Writer) {
	if img.job != nil {
		img.job.cancel()
		img.job = nil
	}
	for _, p := range img.active {
		_, _ = io.WriteString(w, chatimage.DeleteSequence(p.ID))
	}
	img.active = nil
}
