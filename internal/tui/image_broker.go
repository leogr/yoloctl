package tui

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/term"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// Bounds of the preview broker's queues. Image control frames from chat
// panes wait in imageInbox until the event loop drains them; frames to a chat
// pane wait in that pane's own queue for its writer (term.Session.QueueImage),
// so a pane that stops reading holds only itself. The host reports a
// refused Save even when the frame inbox is full.
const (
	imageInboxCap = 16
	// Preview requests held while the host terminal is probed.
	imagePendingCap = 8
)

// ReadChatArtifact reads one previewed artifact for a chat pane of space
// ("" means the default space). cmd/yoloctl sets it; nil means previews are
// unavailable. It must accept only the frame's exact size and hash.
var ReadChatArtifact func(ctx context.Context, space string, f chatimage.Frame) ([]byte, error)

// ReadLinkedImage reads one picture a document links to, at path inside the
// pane's registered navigation context, through that context's boundary
// (the host's bounded open, or the VM reader with the space's grants
// checked again). cmd/yoloctl sets it; nil means such pictures are
// unavailable.
var ReadLinkedImage func(ctx context.Context, c filelink.Context, path string) ([]byte, error)

type imageMsg struct {
	session *term.Session
	frame   chatimage.Frame
	space   string // the pane's space ("" = default), fixed at its launch
	// follow marks a Follow pane: it may ask only for linked pictures.
	follow bool
	// nav is the navigation context the pane registered, nil until then.
	nav *atomic.Pointer[filelink.Context]
}

// linkedImage is a file request's pane context, or false when the pane may
// not read that path: no context yet, or a path its context does not admit.
func (msg imageMsg) linkedImage() (filelink.Context, bool) {
	if msg.nav == nil {
		return filelink.Context{}, false
	}
	c := msg.nav.Load()
	if c == nil {
		return filelink.Context{}, false
	}
	t := filelink.Target{Mode: c.Mode, Space: c.Space, Root: c.Root, Path: msg.frame.Path}
	if msg.frame.FileOrigin != "" {
		return *c, VerifyFileOrigin != nil && filelink.CleanAbsolute(msg.frame.FileRoot) && filelink.Within(msg.frame.Path, msg.frame.FileRoot)
	}
	return *c, c.Accept(t)
}

// imageJob is the one fetch/decode in flight for the whole TUI.
type imageJob struct {
	msg        imageMsg
	generation uint64
	cellW      int
	cellH      int
	cancel     context.CancelFunc
	// followers asked for the same file at the same size while it was read:
	// each gets its own placement (or the same error) from this one read.
	followers []imageMsg
	// set by the worker when done
	prepared chatimage.Prepared
	err      error
	done     bool
}

type imageBroker struct {
	downloadContext context.Context
	downloads       map[*downloadJob]struct{}
	mu              sync.Mutex
	inbox           []imageMsg
	saveRefused     bool       // one host retry notice per inbox drain
	refitInbox      []imageMsg // latest refit received from each pane before the next update
	pending         []imageMsg // preview requests waiting for the probe
	// queue hands a frame to a pane's writer; nil means
	// (*term.Session).QueueImage. A seam for tests.
	queue func(*term.Session, chatimage.Frame) bool
	// advertised is the current capability; told is the generation each
	// chat pane was last sent.
	advertised struct {
		known, supported bool
		generation       uint64
	}
	told map[*term.Session]uint64
	// hidden are panes answered hidden: told once they are shown.
	hidden map[*term.Session]bool
	// job is the single fetch/decode slot; deletes are image IDs to free.
	job             *imageJob
	deletes         []uint32
	diagramRequests map[*term.Session]uint64
	diagramRefits   []imageMsg // latest refit waiting for the worker in each pane
	prepareDiagram  func(context.Context, chatimage.Frame, int, int) (chatimage.Prepared, error)
	cache           chatimage.Cache
}

// imageHandler is OnImage for native chat panes: it only queues the frame
// and wakes the event loop; it never blocks.
func (m *model) imageHandler() func(*term.Session, chatimage.Frame) {
	return m.imageHandlerFor("", false, nil)
}

func (m *model) imageHandlerFor(space string, follow bool, nav *atomic.Pointer[filelink.Context]) func(*term.Session, chatimage.Frame) {
	return func(s *term.Session, f chatimage.Frame) {
		b := &m.images
		msg := imageMsg{session: s, frame: f, space: space, follow: follow, nav: nav}
		b.mu.Lock()
		queued := true
		switch {
		case f.Op == chatimage.OpDiagram && f.Token != "":
			// A font change can reach every pane together. Keep each pane's
			// latest refit even when the ordinary control inbox fills up.
			if i := slices.IndexFunc(b.refitInbox, func(old imageMsg) bool { return old.session == s }); i < 0 {
				b.refitInbox = append(b.refitInbox, msg)
			} else if b.refitInbox[i].frame.Request < f.Request {
				b.refitInbox[i] = msg
			}
		case len(b.inbox) < imageInboxCap:
			b.inbox = append(b.inbox, msg)
		default:
			queued = false
			b.saveRefused = b.saveRefused || f.Op == chatimage.OpSave && !follow
		}
		b.mu.Unlock()
		if !queued && f.Op == chatimage.OpDiagram {
			s.QueueImage(chatimage.Frame{Op: chatimage.OpError, Generation: f.Generation, Request: f.Request, Code: "busy"})
		}
		m.wake()
	}
}

// sendImage queues a host frame for a chat pane without blocking the event
// loop; the pane's own writer keeps its order.
func (m *model) sendImage(s *term.Session, f chatimage.Frame) (queued bool) {
	if q := m.images.queue; q != nil {
		return q(s, f)
	}
	return s.QueueImage(f)
}

// A pane that misses a placement update can no longer draw the host's
// active images. Close its channel so it falls back to chips and captions.
func (m *model) sendImagePlacement(s *term.Session, f chatimage.Frame) bool {
	if m.sendImage(s, f) {
		return true
	}
	s.CloseImageChannel()
	for _, p := range m.imageRegistry.Release(s) {
		m.images.deletes = append(m.images.deletes, p.ID)
	}
	return false
}

func (m *model) capabilityFrame() chatimage.Frame {
	a := m.images.advertised
	f := chatimage.Frame{Op: chatimage.OpCapability, Generation: a.generation, Supported: a.supported, Downloads: m.downloadsEnabled()}
	if a.supported {
		f.MaxCols, f.MaxRows = chatimage.MaxPreviewCells, chatimage.MaxPreviewCells
		f.Pixels = chatimage.CellPixels{Width: m.hostGeometry.width, Height: m.hostGeometry.height}
	}
	return f
}

// syncImages runs after every update: it drains queued frames, advertises a
// changed capability to every chat pane and answers held requests once the
// probe has an outcome.
func (m *model) syncImages() tea.Cmd {
	b := &m.images
	b.mu.Lock()
	inbox, refits, saveRefused := b.inbox, b.refitInbox, b.saveRefused
	b.inbox, b.refitInbox, b.saveRefused = nil, nil, false
	b.mu.Unlock()

	if saveRefused && m.downloadsEnabled() {
		m.postNotice(prettylog.KindWarn, "Chat is busy. Choose Save again.")
	}
	var cmd tea.Cmd
	var shown []tea.Cmd
	if known := !m.cfg.ImagesEnabled() || m.imageHost.state == imageSupported || m.imageHost.state == imageUnsupported; known {
		supported := m.imagesSupported()
		if !b.advertised.known || b.advertised.supported != supported {
			b.advertised.known, b.advertised.supported = true, supported
			b.advertised.generation++
			b.cache.Clear() // a host change clears the cache
		}
	}
	// The first chat pane starts the probe; every live chat pane learns the
	// current capability once per generation.
	live := map[*term.Session]bool{}
	m.eachSession(func(p *panes.Pane) {
		if !p.Session.HasImageChannel() || p.Exited {
			return
		}
		live[p.Session] = true
		if c := m.startImageProbe(); c != nil {
			cmd = c
		}
		if b.advertised.known && b.told[p.Session] != b.advertised.generation {
			if b.told == nil {
				b.told = map[*term.Session]uint64{}
			}
			// Only a queued frame counts: a dropped one is sent again on a
			// later update.
			if m.sendImage(p.Session, m.capabilityFrame()) {
				b.told[p.Session] = b.advertised.generation
			}
		}
	})
	for job := range b.downloads {
		if !live[job.surface] {
			m.cancelDownloads(job.surface)
		}
	}
	if d := m.browserDialog; d != nil && d.download != nil && !live[d.surface] {
		m.closeDownloadPrompt()
	}
	for s := range b.told {
		if !live[s] {
			delete(b.told, s)
		}
	}
	for s := range b.hidden {
		switch {
		case !live[s]:
			delete(b.hidden, s)
		case m.paneShown(s):
			// Only a queued frame counts: a refused one is sent again on a
			// later update, as for the capability.
			if m.sendImage(s, chatimage.Frame{Op: chatimage.OpShown}) {
				delete(b.hidden, s)
			}
		}
	}
	for s := range b.diagramRequests {
		if !live[s] {
			delete(b.diagramRequests, s)
		}
	}
	for _, msg := range inbox {
		switch msg.frame.Op {
		case chatimage.OpSave:
			if live[msg.session] {
				shown = append(shown, m.approveDownload(msg))
			}
		case chatimage.OpDiagram:
			if live[msg.session] {
				m.answerDiagram(msg)
			}
		case chatimage.OpDiagramCancel:
			m.cancelDiagramImage(msg.session, msg.frame.Request)
		case chatimage.OpRelease:
			if p, ok := m.imageRegistry.ReleaseToken(msg.session, msg.frame.Token); ok {
				b.deletes = append(b.deletes, p.ID)
			}
		case chatimage.OpPreview:
			if !b.advertised.known {
				if len(b.pending) < imagePendingCap {
					b.pending = append(b.pending, msg)
				}
				if c := m.startImageProbe(); c != nil {
					cmd = c
				}
				continue
			}
			shown = append(shown, m.answerPreview(msg))
		}
	}
	for _, msg := range refits {
		if live[msg.session] {
			m.answerDiagram(msg)
		}
	}
	if b.advertised.known && len(b.pending) > 0 {
		for _, msg := range b.pending {
			shown = append(shown, m.answerPreview(msg))
		}
		b.pending = nil
	}
	if job := b.job; job != nil && job.msg.frame.Op == chatimage.OpDiagram && !m.paneShown(job.msg.session) {
		job.cancel()
		b.job = nil
		m.sendImage(job.msg.session, chatimage.Frame{Op: chatimage.OpError, Generation: b.advertised.generation,
			Request: job.msg.frame.Request, Code: "hidden"})
	}
	shown = append(shown, cmd, m.finishImageJob(live))
	m.syncDiagramRefits(live)
	shown = append(shown, m.flushImageDeletes())
	return tea.Batch(shown...)
}

// flushImageDeletes frees released images on the host terminal, by ID only.
func (m *model) flushImageDeletes() tea.Cmd {
	b := &m.images
	if len(b.deletes) == 0 {
		return nil
	}
	var seq strings.Builder
	for _, id := range b.deletes {
		seq.WriteString(chatimage.DeleteSequence(id))
	}
	b.deletes = nil
	return tea.Raw(seq.String())
}

// answerPreview replies to one preview request: stale, unsupported or busy
// at once, otherwise it starts the single fetch/decode job.
func (m *model) answerPreview(msg imageMsg) tea.Cmd {
	if msg.frame.Source == chatimage.SourceFile || msg.follow {
		return m.answerLinkedImage(msg)
	}
	b := &m.images
	a := b.advertised
	key := chatimage.CacheKey(msg.frame, m.hostGeometry.width, m.hostGeometry.height)
	code := ""
	switch {
	case msg.frame.Generation != a.generation:
		code = "stale"
	case !a.supported || !m.imagesSupported():
		code = "unsupported"
	case (msg.frame.Auto || msg.frame.Source == chatimage.SourcePosted) && !m.paneShown(msg.session):
		// A chat in a background tab costs nothing by itself: no read. It
		// is told when it is shown (syncImages), to ask again then.
		code = "hidden"
		if msg.frame.Auto {
			if b.hidden == nil {
				b.hidden = map[*term.Session]bool{}
			}
			b.hidden[msg.session] = true
		}
	}
	// Before the cache: a person's request, even one the cache answers,
	// ends an automatic read, so its late result never replaces theirs.
	if j := b.job; code == "" && j != nil && ReadChatArtifact != nil {
		switch {
		case msg.frame.Source == "" && j.msg.frame.Source == "" &&
			chatimage.CacheKey(j.msg.frame, j.cellW, j.cellH) == key && j.cellW == m.hostGeometry.width && j.cellH == m.hostGeometry.height:
			// The same file at the same size is being read: this request
			// gets its own placement from that one read, which a person's
			// request makes theirs (no longer ended by another).
			j.followers = append(j.followers, msg)
			if !msg.frame.Auto {
				j.msg.frame.Auto = false
			}
			return nil
		case j.msg.frame.Auto && !msg.frame.Auto:
			// A person's request never waits for an automatic one: that
			// read ends, its request is answered busy (quietly, by the
			// chat), and this one starts at once.
			j.cancel()
			b.job = nil
			m.sendImage(j.msg.session, chatimage.Frame{Op: chatimage.OpError, Generation: a.generation, Request: j.msg.frame.Request, Code: "busy"})
			for _, f := range j.followers {
				m.sendImage(f.session, chatimage.Frame{Op: chatimage.OpError, Generation: a.generation, Request: f.frame.Request, Code: "busy"})
			}
		}
	}
	if code == "" && msg.frame.Source == "" {
		// A preview shown before, at this cell size and under the same
		// identities, is shown again without another read.
		if p, ok := b.cache.Get(key); ok {
			return m.showPrepared(msg.session, msg.frame, a.generation, p)
		}
	}
	switch {
	case code != "":
	case ReadChatArtifact == nil:
		code = "unavailable"
	case b.job != nil:
		code = "busy"
	}
	if code != "" {
		m.sendImage(msg.session, chatimage.Frame{Op: chatimage.OpError, Generation: a.generation, Request: msg.frame.Request, Code: code})
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostFailSafe)
	job := &imageJob{msg: msg, generation: a.generation, cellW: m.hostGeometry.width, cellH: m.hostGeometry.height, cancel: cancel}
	b.job = job
	read := ReadChatArtifact
	go func() {
		defer cancel()
		data, err := read(ctx, msg.space, msg.frame)
		var prepared chatimage.Prepared
		if err == nil {
			prepared, err = chatimage.Prepare(data, job.cellW, job.cellH, msg.frame.MaxCols, msg.frame.MaxRows)
		}
		b.mu.Lock()
		job.prepared, job.err, job.done = prepared, err, true
		b.mu.Unlock()
		m.wake()
	}()
	return nil
}

// finishImageJob consumes a finished job: a result for a pane that is gone,
// an old generation or a withdrawn capability is discarded; otherwise the
// image is transmitted, registered for that pane and announced as ready.
func (m *model) finishImageJob(live map[*term.Session]bool) tea.Cmd {
	b := &m.images
	b.mu.Lock()
	job := b.job
	done := job != nil && job.done
	b.mu.Unlock()
	if !done {
		return nil
	}
	b.job = nil
	s, f := job.msg.session, job.msg.frame
	reply := func(code string) {
		for _, w := range append([]imageMsg{job.msg}, job.followers...) {
			if live[w.session] {
				m.sendImage(w.session, chatimage.Frame{Op: chatimage.OpError, Generation: b.advertised.generation, Request: w.frame.Request, Code: code})
			}
		}
	}
	switch {
	case !live[s] && len(job.followers) == 0:
		return nil
	case f.Op == chatimage.OpDiagram && !m.paneShown(s):
		reply("hidden")
		return nil
	case job.generation != b.advertised.generation || !m.imagesSupported() ||
		job.cellW != m.hostGeometry.width || job.cellH != m.hostGeometry.height:
		reply("stale")
		return nil
	case errors.Is(job.err, chatimage.ErrNotPNG):
		reply("not_png")
		return nil
	case errors.Is(job.err, chatimage.ErrTooLarge):
		reply("too_large")
		return nil
	case job.err != nil:
		reply("failed")
		return nil
	}
	if f.Op == chatimage.OpDiagram {
		return m.showDiagram(s, f, job.generation, job.prepared)
	}
	if f.Source == "" {
		// Only ordinary file chips use the cache. A reference asks for a
		// fresh read, including an explicit Show of a posted publication.
		b.cache.Put(chatimage.CacheKey(f, job.cellW, job.cellH), job.prepared)
	}
	var cmds []tea.Cmd
	if live[s] {
		cmds = append(cmds, m.showPrepared(s, f, job.generation, job.prepared))
	}
	for _, w := range job.followers {
		if live[w.session] {
			cmds = append(cmds, m.showPrepared(w.session, w.frame, job.generation, job.prepared))
		}
	}
	return tea.Sequence(cmds...)
}

// showPrepared transmits a prepared preview under a new ID, registers it for
// the pane and announces it as ready after the transmit is written.
func (m *model) showPrepared(s *term.Session, f chatimage.Frame, generation uint64, prepared chatimage.Prepared) tea.Cmd {
	b := &m.images
	id, ok := m.nextImageID()
	if !ok {
		m.sendImage(s, chatimage.Frame{Op: chatimage.OpError, Generation: generation, Request: f.Request, Code: "failed"})
		return nil
	}
	token := rand.Text()[:20]
	order := f.Order
	if issued := m.imageHost.ids.Allocated(); order == 0 || order > issued {
		order = issued
	}
	placement := chatimage.Placement{ID: id, Rows: prepared.Rows, Cols: prepared.Cols, Token: token, Order: order, Request: f.Request, Generation: generation}
	evicted, _ := m.imageRegistry.Activate(s, newDiagramPlacement(placement, f), f.Chip, m.previewLimit())
	for _, old := range evicted {
		b.deletes = append(b.deletes, old.ID)
	}
	for _, old := range evicted {
		if !m.sendImagePlacement(s, chatimage.Frame{Op: chatimage.OpError, Generation: old.Generation, Request: old.Request, Code: "evicted", Token: old.Token}) {
			return nil
		}
	}
	ready := imageReadyMsg{session: s, frame: chatimage.Frame{Op: chatimage.OpReady, Generation: generation, Request: f.Request,
		Token: token, ID: id, Cols: placement.Cols, Rows: placement.Rows, Format: prepared.Format, Animated: prepared.Animated, Order: order, Tile: prepared.Tile}}
	// The pane learns "ready" only after the transmit is written, so it
	// never draws placeholder cells for an image the terminal lacks.
	return tea.Sequence(tea.Raw(chatimage.TransmitSequence(id, prepared)), func() tea.Msg { return ready })
}

// imageReadyMsg follows a preview's transmit write.
type imageReadyMsg struct {
	session *term.Session
	frame   chatimage.Frame
}

func (m *model) imageReady(msg imageReadyMsg) {
	// If the image was evicted, activation of its successor already
	// completed the displaced request.
	for _, p := range m.imageRegistry.Active(msg.session) {
		if p.Token != msg.frame.Token || p.ID != msg.frame.ID {
			continue
		}
		if p.SourceHash != "" && !m.paneShown(msg.session) {
			m.imageRegistry.ReleaseToken(msg.session, p.Token)
			m.images.deletes = append(m.images.deletes, p.ID)
			m.sendImagePlacement(msg.session, chatimage.Frame{Op: chatimage.OpError, Generation: p.Generation,
				Request: p.Request, Code: "hidden"})
			return
		}
		m.sendImagePlacement(msg.session, msg.frame)
		return
	}
}

// paneShown reports whether s is a pane of the current tab.
func (m *model) paneShown(s *term.Session) bool {
	cur := m.tabs.Current()
	if cur == nil {
		return false
	}
	if z := cur.Layout.Zoomed(); z != nil {
		return z.Session == s // a zoomed pane hides its siblings
	}
	for _, p := range cur.Layout.Panes() {
		if p.Session == s {
			return true
		}
	}
	return false
}

// previewLimit is how many previews one chat pane may show at once: the
// chat asks for no more (seams.image_previews), and this host keeps no more.
func (m *model) previewLimit() int {
	n, err := m.cfg.ImagePreviews()
	if err != nil {
		return 1 // the chat shows none and says why
	}
	return n
}

// endImagePane handles a pane that ended: its in-flight read stops promptly
// and frees the single slot, its result is dropped, and an ended chat
// connection clears the preview cache.
func (m *model) endImagePane(s *term.Session) {
	m.cancelDownloads(s)
	if job := m.images.job; job != nil && job.msg.session == s {
		kept := false
		for _, w := range job.followers {
			kept = kept || w.session != s
		}
		if !kept { // another pane waiting on this read keeps it going
			job.cancel()
		}
	}
	delete(m.pastes, s)
	if s.HasImageChannel() {
		m.images.cache.Clear()
	}
}

// deleteOwnedImages frees every image this TUI still owns on the host
// terminal when it exits, by ID only.
func (m *model) deleteOwnedImages(w io.Writer) {
	var seq strings.Builder
	for _, p := range m.imageRegistry.All() {
		seq.WriteString(chatimage.DeleteSequence(p.ID))
	}
	if seq.Len() > 0 {
		_, _ = io.WriteString(w, seq.String())
	}
}

// paneImageHandler gives native chat and Follow panes the image channel. A
// chat pane may ask for posted files and linked pictures, a Follow pane for
// linked pictures only; nav is the navigation context the pane registers.
func (m *model) paneImageHandler(args []string, nav *atomic.Pointer[filelink.Context]) func(*term.Session, chatimage.Frame) {
	v, ok := parseReopenView(args)
	if ok && v.kind == "chat" && (m.cfg.ImagesEnabled() || m.downloadsEnabled()) {
		return m.imageHandlerFor(chatPaneSpace(v, m.ctxSpace), false, nav)
	}
	if ok && v.kind == "follow" && m.cfg.ImagesEnabled() {
		return m.imageHandlerFor(v.space, true, nav)
	}
	return nil
}

// chatPaneSpace uses the effective explicit space or the TUI's pinned default.
func chatPaneSpace(view reopenView, pinned string) string {
	if view.spaceExplicit {
		return view.space
	}
	return pinned
}

// answerLinkedImage answers a request for a picture a document links to,
// and any request from a Follow pane: a Follow pane may ask for nothing
// else. The picture is read afresh through the pane's own navigation
// context, never answered from the cache and never joined to another read,
// and a person's request ends an automatic read as for posted files.
func (m *model) answerLinkedImage(msg imageMsg) tea.Cmd {
	b := &m.images
	a := b.advertised
	c, admitted := msg.linkedImage()
	code := ""
	switch {
	case msg.frame.Source != chatimage.SourceFile || !admitted:
		code = "denied"
	case msg.frame.Generation != a.generation:
		code = "stale"
	case !a.supported || !m.imagesSupported():
		code = "unsupported"
	case ReadLinkedImage == nil:
		code = "unavailable"
	}
	if j := b.job; code == "" && j != nil {
		if j.msg.frame.Auto {
			j.cancel()
			b.job = nil
			m.sendImage(j.msg.session, chatimage.Frame{Op: chatimage.OpError, Generation: a.generation, Request: j.msg.frame.Request, Code: "busy"})
			for _, f := range j.followers {
				m.sendImage(f.session, chatimage.Frame{Op: chatimage.OpError, Generation: a.generation, Request: f.frame.Request, Code: "busy"})
			}
		} else {
			code = "busy"
		}
	}
	if code != "" {
		m.sendImage(msg.session, chatimage.Frame{Op: chatimage.OpError, Generation: a.generation, Request: msg.frame.Request, Code: code})
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostFailSafe)
	job := &imageJob{msg: msg, generation: a.generation, cellW: m.hostGeometry.width, cellH: m.hostGeometry.height, cancel: cancel}
	b.job = job
	read, path := ReadLinkedImage, msg.frame.Path
	go func() {
		defer cancel()
		var err error
		if msg.frame.FileOrigin != "" {
			target := filelink.Target{Mode: c.Mode, Space: c.Space, Root: msg.frame.FileRoot, Path: path, Origin: msg.frame.FileOrigin}
			c, err = VerifyFileOrigin(ctx, c, target)
		}
		var data []byte
		if err == nil {
			data, err = read(ctx, c, path)
		}
		var prepared chatimage.Prepared
		if err == nil {
			prepared, err = chatimage.Prepare(data, job.cellW, job.cellH, msg.frame.MaxCols, msg.frame.MaxRows)
		}
		b.mu.Lock()
		job.prepared, job.err, job.done = prepared, err, true
		b.mu.Unlock()
		m.wake()
	}()
	return nil
}
