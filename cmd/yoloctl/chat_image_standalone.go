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
)

// Standalone human chat owns its host terminal, so it is its own image host:
// it probes the terminal once, reads, prepares and draws previews itself and
// filters every frame so that only its one preview's placeholder cells
// display, as the outer TUI does for a chat pane. It shares the TUI's probe,
// preparation, ID, cache and filter code (internal/chatimage).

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

	state        int
	probe        *chatimage.Probe
	generation   uint64 // advertised capability; 0 before the first
	ids          *chatimage.IDs
	cellW, cellH int // CSI 16t; zero while unmeasured

	job   *standaloneJob
	cache chatimage.Cache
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
	return &standaloneImages{ctx: ctx, space: space, read: read, ids: chatimage.NewIDs(binary.BigEndian.Uint32(seed[:])), limit: 1}
}

// configure installs the preview callbacks. Identities are captured when the
// person asks, as for the TUI channel.
func (img *standaloneImages) configure(s *chatSession, opts *chatui.Options) {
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

// standaloneChat wraps the chat model: image messages stay here, everything
// else reaches chat, and its frames are filtered.
type standaloneChat struct {
	inner tea.Model
	img   *standaloneImages
}

func (img *standaloneImages) wrap(inner tea.Model) tea.Model {
	return &standaloneChat{inner: inner, img: img}
}

func (c *standaloneChat) Init() tea.Cmd { return tea.Batch(c.inner.Init(), c.img.start()) }

func (c *standaloneChat) View() tea.View {
	v := c.inner.View()
	v.Content = c.img.filter(v.Content)
	return v
}

func (c *standaloneChat) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	imgCmd, handled := c.img.update(msg)
	if handled {
		return c, imgCmd
	}
	var cmd tea.Cmd
	c.inner, cmd = c.inner.Update(msg)
	cmd = tea.Batch(imgCmd, cmd)
	if _, focus := msg.(tea.FocusMsg); focus {
		// A font change shows up as a new cell size; focus is when to ask.
		cmd = tea.Batch(cmd, tea.Raw("\x1b[16t"))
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
	case standaloneReleaseMsg:
		return img.release(string(msg)), true
	case standaloneJobDone:
		return img.finish(msg.job), true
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
	capability := chatui.PreviewCapabilityMsg{Supported: img.supported(), Generation: img.generation,
		MaxCols: chatimage.MaxPreviewCells, MaxRows: chatimage.MaxPreviewCells}
	return func() tea.Msg { return capability }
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
	}
	// Before the cache: a person's request, even one the cache answers,
	// ends an automatic read, so its late result never replaces theirs.
	var superseded []tea.Cmd
	if j := img.job; j != nil {
		switch {
		case chatimage.CacheKey(j.frame, j.cellW, j.cellH) == chatimage.CacheKey(msg.frame, img.cellW, img.cellH):
			// The same file at the same size: its own placement from that read.
			j.followers = append(j.followers, msg)
			if !msg.frame.Auto {
				j.frame.Auto = false // a person's now: no longer ended by another
			}
			return nil
		case j.frame.Auto && !msg.frame.Auto:
			// A person's request never waits for an automatic one.
			j.cancel()
			img.job = nil
			superseded = append(superseded, previewError(j.req, "busy"))
			for _, f := range j.followers {
				superseded = append(superseded, previewError(f.req, "busy"))
			}
		}
	}
	if p, ok := img.cache.Get(chatimage.CacheKey(msg.frame, img.cellW, img.cellH)); ok {
		return tea.Batch(append(superseded, img.show(req, p))...)
	}
	if img.read == nil {
		return previewError(req, "unavailable")
	}
	if img.job != nil {
		return previewError(req, "busy") // another file is being read
	}
	ctx, cancel := context.WithTimeout(img.ctx, chatViewRequestTimeout)
	job := &standaloneJob{req: req, frame: msg.frame, generation: img.generation, cellW: img.cellW, cellH: img.cellH, cancel: cancel}
	img.job = job
	// The read gets its own copy of the frame: a follower that joins it
	// marks job.frame a person's on this goroutine meanwhile.
	read, space, send, frame := img.read, img.space, img.send, job.frame
	go func() {
		defer cancel()
		data, err := read(ctx, space, frame)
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
	return tea.Batch(superseded...)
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
			cmds = append(cmds, previewError(r, code))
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
	img.cache.Put(chatimage.CacheKey(job.frame, job.cellW, job.cellH), job.prepared)
	cmds := make([]tea.Cmd, 0, len(reqs))
	for _, r := range reqs {
		cmds = append(cmds, img.show(r, job.prepared))
	}
	return tea.Sequence(cmds...)
}

// show deletes the previous image, transmits p under a new ID and answers
// ready only after the transmit is written.
func (img *standaloneImages) show(req chatui.PreviewRequest, p chatimage.Prepared) tea.Cmd {
	id, ok := img.ids.Next()
	if !ok {
		return previewError(req, "failed")
	}
	var seq strings.Builder
	// At the limit the oldest shown preview goes first.
	for len(img.active) >= max(img.limit, 1) {
		seq.WriteString(chatimage.DeleteSequence(img.active[0].ID))
		img.active = img.active[1:]
	}
	seq.WriteString(chatimage.TransmitSequence(id, p))
	shown := chatimage.Placement{ID: id, Rows: p.Rows, Cols: p.Cols, Token: rand.Text()}
	img.active = append(img.active, shown)
	ready := chatui.PreviewReadyMsg{Request: req.Request, Generation: img.generation, Token: shown.Token,
		ID: id, Cols: p.Cols, Rows: p.Rows, Format: p.Format, Animated: p.Animated}
	return tea.Sequence(tea.Raw(seq.String()), func() tea.Msg { return ready })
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
