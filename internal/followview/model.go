package followview

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/linkview"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/termgate"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/internal/vmapi"
)

type Format string

const (
	Auto     Format = "auto"
	Text     Format = "text"
	Markdown Format = "markdown"
)

func ParseFormat(value string) (Format, error) {
	switch Format(value) {
	case Auto, Text, Markdown:
		return Format(value), nil
	}
	return "", fmt.Errorf("unknown format %q; use auto, text or markdown", value)
}

type Options struct {
	DiagramControl func(chatimage.Frame) tea.Cmd
	Navigation     *filelink.Navigator
	FileSearch     *filelink.Search
	OpenFile       func(filelink.Target) tea.Cmd // nil outside the TUI: a click says so
	OpenLink       func(string) tea.Cmd
	ConfirmLinks   bool
	Reader         Reader
	Path           string               // already absolute and pinned by the CLI
	Workdir        string               // title base only; selected space workdir or host launch cwd
	Space          string               // empty is explicit host mode
	Format         Format               // auto has already been resolved from the selected name
	Copy           func(string) tea.Cmd // caller applies the existing host clipboard policy
	// Mermaid draws admitted mermaid fences of Markdown files; nil
	// (markdown.mermaid off) keeps them as code cards.
	Mermaid Renderer
	// Commands gives each ```yoloctl command fence its card (the command
	// as it would be typed, and a Show chip); nil keeps them as code cards.
	// It must not block or do I/O.
	Commands func(markdownview.CommandFence) (markdownview.CommandCard, bool)
	// PreviewImage asks the host for a picture a document links to, and
	// ReleasePreview hides a shown one; nil offers no pictures (pictures.go).
	PreviewImage   func(PictureRequest) tea.Cmd
	ReleasePreview func(token string) tea.Cmd
	// PictureLimit is how many pictures show at once (seams.image_previews,
	// at least one): Show releases the oldest beyond it, as chat does.
	PictureLimit int
	// PicturesRefused, when set, is why a setting turned pictures off,
	// said once when the host supports them.
	PicturesRefused string
	// Relay, when set, starts delivering the host's picture messages with
	// the program's send once the program exists.
	Relay func(send func(tea.Msg))
	// Wrap, when set, wraps the view's model for the program: an image
	// host that owns the terminal (standalone) sees every message first.
	Wrap func(tea.Model) tea.Model
	// CommandsAt, when set, is Commands for a snapshot read from disk (the
	// snapshot's Disk): a ▶ Run chip binds to the disk of what is shown.
	CommandsAt func(disk string) func(markdownview.CommandFence) (markdownview.CommandCard, bool)
	// Run asks the TUI to run a ▶ Run chip's line; CommandsChanged signals
	// that the cards' chips changed (their targets were read again).
	Run func(markdownview.Action) tea.Cmd
	// Withdraw closes the TUI's popup for the nth ⚠ Confirm chip activated
	// here (counting from 1), when its card changed (edited, removed or
	// another target). The host counts Confirm activations the same way.
	Withdraw        func(n int) tea.Cmd
	CommandsChanged <-chan struct{}
	// CommandsShown is told the command lines of the cards on screen each
	// time that set changes: only those cards' targets are read.
	CommandsShown func(lines []string)
}

// commandsChangedMsg redraws the cards after their chips' targets changed.
type commandsChangedMsg struct{}

// reportShown tells CommandsShown the cards on screen when they changed.
func (m *Model) reportShown(lines []string) {
	if m.opts.CommandsShown == nil {
		return
	}
	key := strings.Join(lines, "\x00")
	if m.shownCards != nil && *m.shownCards == key {
		return
	}
	m.shownCards = &key
	m.opts.CommandsShown(lines)
}

func (m *Model) watchCommands() tea.Cmd {
	if m.opts.CommandsChanged == nil {
		return nil
	}
	changed := m.opts.CommandsChanged
	return func() tea.Msg {
		if _, ok := <-changed; !ok {
			return nil
		}
		return commandsChangedMsg{}
	}
}

// commandsFor is the card function for a snapshot.
func (m *Model) commandsFor(s Snapshot) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
	if m.opts.CommandsAt != nil {
		return m.opts.CommandsAt(s.Disk)
	}
	return m.opts.Commands
}

type rendered struct {
	drawn      drawResult
	doc        markdownview.Document
	rows       []markdownview.BodyRow
	starts     []int       // line starts in the cleaned text
	fileStarts []int       // same lines in the bytes read from the file
	shifts     []fileShift // changes of byte offset within cleaned lines
	text       string
	markdown   bool
	records    []markdownview.TableRecord
	refused    []markdownview.TableRowID
	compact    map[int]bool
	controls   map[markdownview.TableRowID]bool
	// lines maps each display line to its source line (an index of starts)
	// when mermaid drawings or notes changed the line count; nil when they
	// are the same lines.
	lines []int
	// pictureTotals counts the picture references of each group
	// (pictures.go) in this render.
	pictureTotals map[string]int
	// Shown occurrences still in the document whose destinations need
	// checking again, even when their captions are outside the viewport.
	pictureChecks map[string]bool
}

// sourceLine is the source line display line d shows (or comes from).
func (v *rendered) sourceLine(d int) int {
	if v.lines == nil || d < 0 || d >= len(v.lines) {
		return d
	}
	return v.lines[d]
}

// displayLine is the first display line of the last source line at or
// before line that has one: the top of a drawing for a line inside its fence.
func (v *rendered) displayLine(line int) int {
	if v.lines == nil {
		return line
	}
	d := max(0, sort.Search(len(v.lines), func(i int) bool { return v.lines[i] > line })-1)
	for d > 0 && v.lines[d-1] == v.lines[d] {
		d--
	}
	return d
}

func renderFile(raw []byte, large, source bool, format Format, width int, method ansi.Method, theme spaceview.Theme, draw drawing) *rendered {
	return renderFileTables(raw, large, source, format, width, method, theme, draw, nil, nil, picturesView{})
}
func renderFileTables(raw []byte, large, source bool, format Format, width int, method ansi.Method, theme spaceview.Theme, draw drawing, opened map[followTableKey]bool, commands func(markdownview.CommandFence) (markdownview.CommandCard, bool), pics picturesView, policies ...markdownview.LinkPolicy) *rendered {
	text := markdownview.Plain(string(raw))
	isMarkdown := format == Markdown && !large
	options := markdownview.ParseOptions{Method: method, Theme: theme, Source: source || !isMarkdown}
	// Plain rows already have source offsets unless a tab expands.
	options.MapSource = !options.Source || strings.Contains(text, "\t")
	// Each fence is decided on the raw bytes: cleaning for display must not
	// turn a fence with hidden characters into a command. Card rows change
	// the line count, so the source is mapped.
	if commands != nil && !options.Source {
		options.Commands, options.CommandSource = commands, string(raw)
	}
	if !isMarkdown {
		options.Decorate = func(_ string, pieces []markdownview.Piece, _ spaceview.Theme, _ bool) []markdownview.Piece {
			return pieces
		}
	}
	if len(policies) > 0 {
		options.Links = policies[0]
	}
	if len(policies) > 1 {
		options.ShowLinks = policies[1]
	}
	// Each parse counts the picture references afresh, so an occurrence
	// keeps its key between the parses of a drawn document.
	totals := map[string]int{}
	pictureParse := func() {
		if isMarkdown && !options.Source {
			clear(totals)
			options.Images = imagePolicy(pics, options.Links, totals)
		}
	}
	pictureParse()
	var mermaidSources []string
	if draw.renderer != nil && !options.Source {
		// The parse collects the closed mermaid fences; only a document
		// that has some is drawn and parsed again with their drawings.
		options.Diagrams = func(source string) (markdownview.Diagram, bool) {
			mermaidSources = append(mermaidSources, source)
			return markdownview.Diagram{}, false
		}
	}
	doc := markdownview.Parse(text, options)
	if gone := pics.ambiguous(totals); len(gone) > 0 {
		// An edit changed how many references share a shown picture's
		// destination and caption: which one was opened is unknown, so it
		// collapses (keepDrawnPictures releases it) and offers Show again.
		pics = pics.without(gone)
		mermaidSources = nil
		pictureParse()
		doc = markdownview.Parse(text, options)
	}
	var result drawResult
	if len(mermaidSources) > 0 {
		result = draw.draw(mermaidSources, max(1, width), method)
		// The parse meets the fences in the same order: each occurrence
		// gets its own outcome.
		next := 0
		options.Diagrams = func(string) (markdownview.Diagram, bool) {
			if next >= len(result.diagrams) {
				return markdownview.Diagram{}, false
			}
			next++
			return result.diagrams[next-1], true
		}
		pictureParse()
		doc = markdownview.Parse(text, options)
	}
	records := markdownview.TableRecords(doc)
	open := map[markdownview.TableRowID]bool{}
	for _, record := range records {
		if opened[followKey(record)] {
			open[record.ID] = true
		}
	}
	doc = pictureFailureNotes(doc, pics.failed, theme)
	layout := markdownview.Layout(doc, max(1, width), markdownview.LayoutOptions{Method: method, Theme: theme, UnlimitedRows: true, CompactTables: true, OpenTableRows: open})
	compact := map[int]bool{}
	controls := map[markdownview.TableRowID]bool{}
	for _, row := range layout.Rows {
		for _, run := range row.Runs {
			if run.Act.Kind == markdownview.IntentToggleTableRow {
				id, ok := markdownview.ParseTableRowID(run.Act.Value)
				if ok {
					controls[id] = true
				}
			}
		}
		if row.Closed {
			compact[row.Line] = true
		}
	}
	starts := []int{0}
	for i, c := range text {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	view := &rendered{drawn: result, doc: doc, rows: placePictures(layout.Rows, doc, pics, theme, max(1, width), method), pictureTotals: maps.Clone(totals), starts: starts, text: text, markdown: isMarkdown, records: records, refused: layout.RefusedTableRows, compact: compact, controls: controls}
	view.fileStarts = starts
	if string(raw) != text {
		view.fileStarts, view.shifts = fileLineStarts(raw, starts)
	}
	if len(pics.shown) != 0 && options.Links != nil {
		view.pictureChecks = map[string]bool{}
		for key := range pics.shown {
			dest := pictureDestination(key)
			if a := options.Links(dest); a.Kind == markdownview.IntentNone && a.Value != "" {
				view.pictureChecks[dest] = true
			}
		}
	}
	if doc.Sources != nil {
		view.lines = make([]int, len(doc.Sources))
		for d, ls := range doc.Sources {
			view.lines[d] = max(0, sort.Search(len(starts), func(i int) bool { return starts[i] > ls.Start })-1)
		}
	}
	return view
}

type fileShift struct{ clean, raw int }

// Match markdownview.Plain. Line starts account for CRLF. Within a line
// only removed controls and runs of invalid UTF-8 change the byte count.
func fileLineStarts(raw []byte, cleaned []int) ([]int, []fileShift) {
	starts := make([]int, 1, len(cleaned))
	var shifts []fileShift
	for i, at := 0, 0; i < len(raw); {
		r, n := utf8.DecodeRune(raw[i:])
		i += n
		switch {
		case r == '\r' || r == '\n':
			if r == '\r' && i < len(raw) && raw[i] == '\n' {
				i++
			}
			at = cleaned[len(starts)]
			starts = append(starts, i)
			continue
		case r == utf8.RuneError && n == 1:
			// strings.ToValidUTF8 replaces a whole run with one rune.
			for i < len(raw) {
				if r, n := utf8.DecodeRune(raw[i:]); r != utf8.RuneError || n != 1 {
					break
				}
				i++
			}
			at += len("�")
		case r == '\t' || !unicode.IsControl(r):
			at += n
			continue
		}
		if last := len(shifts) - 1; last >= 0 && shifts[last].clean == at {
			shifts[last].raw = i
		} else {
			shifts = append(shifts, fileShift{at, i})
		}
	}
	return starts, shifts
}

// jobs joins owned reads/renders on exit. A queued Bubble Tea command that
// starts after close cannot add work, and never reaches the reader.
type jobs struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func newJobs(ctx context.Context) *jobs {
	ctx, cancel := context.WithCancel(ctx)
	return &jobs{ctx: ctx, cancel: cancel}
}
func (j *jobs) run(fn func(context.Context) tea.Msg) tea.Msg {
	j.mu.Lock()
	if j.closed {
		j.mu.Unlock()
		return nil
	}
	j.wg.Add(1)
	j.mu.Unlock()
	defer j.wg.Done()
	return fn(j.ctx)
}

// spawn runs fn in the background under the jobs' context, joined on close:
// work that outlasts the job that started it. It reports false once closed.
func (j *jobs) spawn(fn func(context.Context)) bool {
	j.mu.Lock()
	if j.closed {
		j.mu.Unlock()
		return false
	}
	j.wg.Add(1)
	j.mu.Unlock()
	go func() {
		defer j.wg.Done()
		fn(j.ctx)
	}()
	return true
}
func (j *jobs) cancelWork() { j.mu.Lock(); j.closed = true; j.cancel(); j.mu.Unlock() }
func (j *jobs) close()      { j.cancelWork(); j.wg.Wait() }

type pollMsg struct{}
type resultMsg struct {
	read         bool
	gen          uint64
	snapshot     Snapshot
	raw          []byte
	view         *rendered
	admissions   filelink.Admissions
	linkBatch    []string
	linkEpoch    uint64
	linksPending bool
	// admitting delivers the visible links' admissions that the refresh did
	// not wait for: it showed them inert at its publish point.
	admitting <-chan filelink.Admissions
	err       error
	// scheduled marks a read that only the one-second poll asked for:
	// only those count as growth evidence.
	scheduled bool
	// query is what the read asked, and owed that it began while a manual
	// read was still owed (Model.owed).
	query Query
	owed  bool
}
type CopyResultMsg struct{ Err error }
type ActionResultMsg struct {
	Err  error
	Text string
}
type localCheckMsg struct {
	gen          uint64
	target       filelink.Target
	picture      markdownview.Action
	pictureTotal int
	picked       bool
	unavailable  bool
	err          error
}
type point struct{ line, offset int }
type selection struct{ anchor, focus point }

type Model struct {
	filePicker    *linkview.Picker
	fileChoice    fileSearchMsg
	diagramImages markdownview.DiagramImages
	pics          pictures // pictures.go
	// confirmChips are the ⚠ Confirm chips activated here whose popup may
	// still be open (syncConfirm); confirmCount counts every activation.
	confirmChips []followChip
	confirmCount int
	observed     map[string]bool
	checking     map[string]bool
	linkEpoch    uint64
	hoverAction  markdownview.Action
	// chipFocus is the command chip Tab focused; Enter shows it.
	chipFocus markdownview.Action
	// shownCards is the last set of cards on screen told to CommandsShown.
	shownCards *string
	// detailTop and detailRows are the body rows the last frame covered with
	// a chip's detail: they are no pointer target.
	detailTop, detailRows           int
	hoverX, hoverY                  int // the body cell of the last hover
	opening                         bool
	admissions                      filelink.Admissions
	linkPrompt                      *browserPrompt
	pasting                         bool
	pressKey                        string
	pressGen                        uint64
	opts                            Options
	jobs                            *jobs
	width, height                   int
	method                          ansi.Method
	theme                           spaceview.Theme
	bg                              color.Color
	dark                            bool
	basicColors                     bool // 16 basic colors: their code shade
	openTables                      map[followTableKey]bool
	source, following, busy, closed bool
	gen                             uint64
	pendingRead, pendingRender      bool
	query                           Query
	snapshot                        Snapshot
	raw                             []byte
	view                            *rendered
	top                             int
	anchor                          int64
	stale, notice                   string
	stopped                         vmapi.SpaceStoppedError
	selection                       *selection
	drag                            bool
	pressed                         markdownview.Action
	// pressX/pressY locate the press; moved records that the pointer
	// left that cell, which makes the release a drag selection.
	pressX, pressY  int
	moved           bool
	now             func() time.Time // the refresh budget's clock
	diagramAttempts map[renderKey]diagramAttempt
	diagramOrder    []renderKey
	diagramActive   *diagramJob
	diagramWake     *diagramWake
	diagramPosition map[string]markdownview.DiagramPosition
	diagramPan      markdownview.DiagramPan

	// pendingPoll and pendingManual record who asked for the pending read.
	pendingPoll, pendingManual bool
	growth                     growth // growth.go
	// jump is a move to another window of a large file still on its way:
	// the current page and its byte range stay until its read arrives.
	jump jump
	// reuse is the last accepted read when it was stable, of the window
	// reuseQuery asked: a timer-only check of that window carries it, so an
	// unchanged file is not read again. owed records a manual read that
	// only an accepted real read answers: until then no check carries it.
	reuse      *Reuse
	reuseQuery Query
	owed       bool
	// viewGen is the generation view was made for.
	viewGen uint64
}

// admissionsMsg carries link admissions that finished after their refresh
// showed the view.
type admissionsMsg struct {
	key        string
	epoch      uint64
	batch      []string
	admissions filelink.Admissions
}

func New(ctx context.Context, opts Options) *Model {
	j := newJobs(ctx)
	return &Model{opts: opts, jobs: j, dark: true, theme: spaceview.NewTheme(true, nil, nil), pendingRead: true, now: time.Now}
}
func (m *Model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.poll(), m.work(false, false), m.watchCommands())
}
func (m *Model) Close() {
	m.closed = true
	m.jobs.close()
	if r, ok := m.opts.Reader.(interface{ Close() }); ok {
		r.Close()
	}
}
func (m *Model) poll() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return pollMsg{} })
}
func (m *Model) work(read, render bool) tea.Cmd { return m.request(read, render, false) }

// request queues a read and/or render; polled marks the read as the
// one-second poll's.
func (m *Model) request(read, render, polled bool) tea.Cmd {
	if m.closed {
		return nil
	}
	m.pendingRead = m.pendingRead || read
	m.pendingRender = m.pendingRender || render
	if read {
		m.pendingPoll = m.pendingPoll || polled
		m.pendingManual = m.pendingManual || !polled
		m.owed = m.owed || !polled
	}
	if m.busy || m.width <= 0 || (!m.pendingRead && !m.pendingRender) {
		return nil
	}
	m.busy = true
	read, render = m.pendingRead || m.snapshot.Key == "", m.pendingRender
	// The shown layout is reused only while it was made for the current
	// generation: a resize, a theme or a move since lays out again.
	retained := m.view
	if retained != nil && m.viewGen != m.gen {
		render = true
	}
	scheduled := read && m.pendingPoll && !m.pendingManual
	m.pendingPoll, m.pendingManual = false, false
	draw := drawing{renderer: m.opts.Mermaid, now: m.now, attempts: maps.Clone(m.diagramAttempts)}
	m.pendingRead, m.pendingRender = false, false
	gen, q, raw, snapshot := m.gen, m.query, m.raw, m.snapshot
	epoch := m.linkEpoch
	// Workers render from their own snapshot. The update loop may receive a
	// late result while this work is queued or reading the next file window.
	admissions := make(filelink.Admissions, len(m.admissions))
	maps.Copy(admissions, m.admissions)
	requested := make(map[string]bool, len(m.observed)+len(m.checking))
	maps.Copy(requested, m.observed)
	maps.Copy(requested, m.checking)
	top, height, following := m.top, m.bodyHeight(), m.pinned()
	draw.height, draw.position = height, maps.Clone(m.diagramPosition)
	draw.images, draw.dark = m.diagramImages.Snapshot(), m.dark
	path := m.opts.Path
	q.Previous, q.Reusable = snapshot.Key, true
	// A whole file may grow into windows on this read. Ask for the
	// paused row instead of byte zero, unless a jump names the window.
	// Whole-file reads ignore the offset.
	if !m.following && m.jump == noJump && !snapshot.Large {
		q.Offset = m.anchor
	}
	owed := m.owed
	sameWindow := !snapshot.Large || q.Offset == m.reuseQuery.Offset && q.Tail == m.reuseQuery.Tail
	if scheduled && !owed && m.reuse != nil && sameWindow {
		q.Reuse = m.reuse
	}
	width, method, theme, source, format := m.width, m.method, m.theme, m.source, m.opts.Format
	opened := map[followTableKey]bool{}
	for key, value := range m.openTables {
		opened[key] = value
	}
	pics := m.pics.view()
	return func() tea.Msg {
		return m.jobs.run(func(ctx context.Context) tea.Msg {
			result := resultMsg{gen: gen, read: read, snapshot: snapshot, raw: raw, linkEpoch: epoch, scheduled: scheduled, query: q, owed: owed}
			if read {
				next, err := m.opts.Reader.Read(ctx, q)
				result.err = err
				if err == nil {
					result.snapshot = next
					if next.Changed {
						result.raw = next.Data
					}
					// The same bytes from another disk lay out again: their
					// cards and links belong to that disk.
					render = render || next.Changed || next.Disk != snapshot.Disk
				}
			}
			if ctx.Err() != nil {
				return resultMsg{gen: gen, read: read, err: ctx.Err()}
			}
			links := m.opts.Navigation != nil && !source && format == Markdown && !result.snapshot.Large
			checked := false
			if read && !render && result.err == nil && links && retained != nil {
				// A quiet check keeps its layout: only links it newly shows
				// are checked, and admitted ones lay it out again.
				result.linkBatch, result.linksPending = m.visibleLinks(retained, top, height, following, requested)
				result.admissions, result.admitting = m.admit(ctx, result.linkBatch, m.now().Add(drawBudget))
				if len(result.admissions) > 0 {
					maps.Copy(admissions, result.admissions)
					render, checked = true, true
				}
			}
			if render && (result.err == nil || snapshot.Key != "") {
				draw.owner = fmt.Sprintf("%s\x00%d", path, result.snapshot.Start)
				// The view shows by its publish point even while links are
				// still being checked; those stay inert until they are.
				publishAt := m.now().Add(drawBudget)
				draw.fallback = publishAt
				if result.snapshot.Key != snapshot.Key || result.snapshot.Disk != snapshot.Disk {
					clear(admissions)
					clear(requested)
				}
				result.view = renderFileTables(result.raw, result.snapshot.Large, source, format, width, method, theme, draw, opened, m.commandsFor(result.snapshot), pics, linkview.Policy(admissions, string(result.raw)), m.showPolicy(admissions, string(result.raw)))
				if links && !checked {
					result.linkBatch, result.linksPending = m.visibleLinks(result.view, top, height, following, requested)
					// An older, still-wanted fence can be due before this
					// refresh's link publish point.
					for _, attempt := range result.view.drawn.attempts {
						if attempt.result.Status == "" && attempt.fallback.Before(publishAt) {
							publishAt = attempt.fallback
						}
					}
					result.admissions, result.admitting = m.admit(ctx, result.linkBatch, publishAt)
					if len(result.admissions) > 0 || result.admitting != nil && len(result.view.drawn.attempts) != 0 {
						maps.Copy(admissions, result.admissions)
						result.view = renderFileTables(result.raw, result.snapshot.Large, source, format, width, method, theme, draw, opened, m.commandsFor(result.snapshot), pics, linkview.Policy(admissions, string(result.raw)), m.showPolicy(admissions, string(result.raw)))
					}
				}
			}
			return result
		})
	}
}

// visibleLinks are the targets of view's shown pictures, then of the links on
// screen from top (or at the end while following) in height rows, that were
// not requested yet: at most filelink.MaxTargets, and pending when more wait.
// Pictures come first so a full page of links cannot postpone their checks.
func (m *Model) visibleLinks(view *rendered, top, height int, following bool, requested map[string]bool) (batch []string, pending bool) {
	rows := view.rows
	start := min(top, max(0, len(rows)-height))
	if following {
		start = max(0, len(rows)-height)
	}
	visible := slices.Sorted(maps.Keys(view.pictureChecks))
	seen := map[string]bool{}
	maps.Copy(seen, view.pictureChecks)
	for _, row := range rows[start:min(start+height, len(rows))] {
		for _, run := range row.Runs {
			a := run.Act
			key := m.fileInputKey(a)
			if (a.Kind == markdownview.IntentNone || a.Kind == markdownview.IntentLocalFile) && a.Value != "" && !seen[key] {
				seen[key] = true
				visible = append(visible, key)
			}
		}
	}
	for _, target := range visible {
		if requested[target] {
			continue
		}
		if len(batch) < filelink.MaxTargets {
			batch = append(batch, target)
		} else {
			pending = true
		}
	}
	return batch, pending
}

// admit checks the visible links until publishAt. Admissions that finish
// later arrive on the returned channel instead.
func (m *Model) admit(ctx context.Context, batch []string, publishAt time.Time) (filelink.Admissions, <-chan filelink.Admissions) {
	if len(batch) == 0 {
		return nil, nil
	}
	done := make(chan filelink.Admissions, 1)
	if !m.jobs.spawn(func(ctx context.Context) { done <- m.admitFiles(ctx, batch) }) {
		return nil, nil
	}
	timer := time.NewTimer(max(0, publishAt.Sub(m.now())))
	defer timer.Stop()
	select {
	case admitted := <-done:
		return admitted, nil
	case <-timer.C:
		return nil, done
	case <-ctx.Done():
		return nil, nil
	}
}

func (m *Model) resetLinkAdmissions() {
	m.linkEpoch++
	m.admissions, m.observed, m.checking = nil, nil, nil
}

func (m *Model) recordLinkAdmissions(batch []string, admitted filelink.Admissions) {
	if m.observed == nil {
		m.observed = make(map[string]bool, len(batch))
	}
	for _, target := range batch {
		delete(m.checking, target)
		m.observed[target] = true
	}
	if len(admitted) != 0 {
		if m.admissions == nil {
			m.admissions = make(filelink.Admissions, len(admitted))
		}
		maps.Copy(m.admissions, admitted)
	}
}

// acceptLinkBatch keeps a result's link checks while they are of the shown
// bytes on the shown disk: equal bytes from another disk (a discarded read)
// have the same key, but their links are that disk's.
func (m *Model) acceptLinkBatch(msg resultMsg) tea.Cmd {
	if len(msg.linkBatch) == 0 || msg.linkEpoch != m.linkEpoch || msg.snapshot.Key != m.snapshot.Key || msg.snapshot.Disk != m.snapshot.Disk {
		return m.work(false, false)
	}
	if msg.admitting == nil {
		m.recordLinkAdmissions(msg.linkBatch, msg.admissions)
		// A resize can discard the layout without invalidating the checks.
		if msg.gen != m.gen && len(msg.admissions) != 0 {
			m.pendingRender = true
		}
		return m.work(false, false)
	}
	if m.checking == nil {
		m.checking = make(map[string]bool, len(msg.linkBatch))
	}
	for _, target := range msg.linkBatch {
		m.checking[target] = true
	}
	key, epoch, batch, admitting := msg.snapshot.Key, msg.linkEpoch, msg.linkBatch, msg.admitting
	return tea.Batch(m.work(false, false), func() tea.Msg {
		return admissionsMsg{key: key, epoch: epoch, batch: batch, admissions: <-admitting}
	})
}

func (m *Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(message)
	if c := m.syncConfirm(); c != nil {
		cmd = tea.Batch(cmd, c)
	}
	return model, tea.Batch(cmd, m.syncDiagramImages())
}

func (m *Model) update(message tea.Msg) (tea.Model, tea.Cmd) {
	if m.closed {
		return m, nil
	}
	if m.filePicker != nil {
		switch message.(type) {
		case tea.WindowSizeMsg:
			m.filePicker.Handle(message)
		case tea.KeyPressMsg, tea.MouseClickMsg, tea.MouseReleaseMsg, tea.MouseMotionMsg, tea.MouseWheelMsg, tea.PasteStartMsg, tea.PasteEndMsg:
			index, cancel := m.filePicker.Handle(message)
			if cancel {
				m.filePicker = nil
				m.fileChoice = fileSearchMsg{}
				m.opening = false
				return m, nil
			}
			if index >= 0 {
				target := m.filePicker.Targets[index]
				m.filePicker = nil
				// The person chose an exact displayed target. Layout and
				// subsequent document reads do not change that choice.
				choice := m.fileChoice
				choice.gen = m.gen
				return m, m.checkSearchFile(choice, target, true)
			}
			return m, nil
		}
	}
	if cmd, ok := m.picturesUpdate(message); ok {
		return m, cmd
	}
	switch msg := message.(type) {
	case fileSearchMsg:
		return m, m.finishFileSearch(msg)
	case localCheckMsg:
		m.opening = false
		pictureCurrent := msg.picture.Kind != markdownview.IntentImage || m.pictureChoiceCurrent(msg.picture, msg.pictureTotal)
		m.fileChoice = fileSearchMsg{}
		if !pictureCurrent || m.source || (!msg.picked && msg.gen != m.gen) {
			return m, nil
		}
		if msg.err != nil {
			m.notice = markdownview.Plain(msg.err.Error())
			if msg.unavailable {
				m.notice = "File unavailable. Click the link again to refresh the list."
			}
			return m, nil
		}
		if msg.picture.Kind == markdownview.IntentImage {
			return m, m.openSelectedPicture(msg.picture, msg.target, msg.pictureTotal, false)
		}
		if m.opts.OpenFile == nil {
			m.notice = openFilesInTUI
			return m, nil
		}
		return m, m.opts.OpenFile(msg.target)
	case ActionResultMsg:
		m.notice = msg.Text
		if msg.Err != nil {
			m.notice = markdownview.Plain(msg.Err.Error())
		}
	case tea.PasteStartMsg:
		m.pasting = true
	case tea.PasteEndMsg:
		m.pasting = false

	case tea.WindowSizeMsg:
		width, height := max(0, msg.Width), max(0, msg.Height)
		if m.linkPrompt != nil && (width != m.width || height != m.height) {
			m.linkPrompt.closeWidth = 0
		}
		m.captureAnchor()
		if markdownview.DiagramWidth(max(1, msg.Width)) != markdownview.DiagramWidth(max(1, m.width)) {
			m.cancelDiagram()
			m.waitForDiagram(time.Time{})
		}
		m.width, m.height = width, height
		m.gen++
		return m, tea.Batch(m.work(false, true), m.refitPictures())
	case tea.BackgroundColorMsg:
		m.dark, m.bg = msg.IsDark(), msg.Color
		m.setTheme()
		return m, m.work(false, true)
	case tea.ColorProfileMsg:
		if basic := msg.Profile == colorprofile.ANSI; basic != m.basicColors {
			m.basicColors = basic
			m.setTheme()
			return m, m.work(false, true)
		}
		return m, nil
	case tea.ModeReportMsg:
		if msg.Mode == ansi.ModeUnicodeCore && (msg.Value == ansi.ModeReset || msg.Value == ansi.ModeSet || msg.Value == ansi.ModePermanentlySet) && m.method != ansi.GraphemeWidth {
			m.captureAnchor()
			m.resetDiagrams()
			m.method = ansi.GraphemeWidth
			m.clearSelection()
			m.gen++
			return m, m.work(false, true)
		}
	case commandsChangedMsg:
		return m, tea.Batch(m.work(false, true), m.watchCommands())
	case pollMsg:
		return m, tea.Batch(m.poll(), m.request(true, false, true))
	case resultMsg:
		m.busy = false
		if msg.gen != m.gen {
			return m, m.acceptLinkBatch(msg)
		}
		// A reader can move while a whole-file poll is in flight. If the
		// first window misses that new position, retain the visible file
		// and read once for the current anchor. An unchanged request may
		// legitimately be clamped after a rewrite. A jump lands where it asked.
		if msg.read && msg.err == nil && !m.following && m.jump == noJump && !m.snapshot.Large && msg.snapshot.Large &&
			m.anchor != msg.query.Offset && (m.anchor < msg.snapshot.Start || m.anchor >= msg.snapshot.End) {
			return m, m.work(true, false)
		}
		// A successful read is the destination of the jump on its way:
		// moves and pauses bump gen, so no older read gets here.
		arrived := msg.read && msg.err == nil && m.jump != noJump
		var reread bool
		if msg.read {
			m.reuse = nil // only an accepted stable read arms it again
			// A manual read queued while this one ran is still owed: its
			// own read has not begun.
			if msg.err == nil && msg.owed && !m.pendingManual {
				m.owed = false
			}
			var withhold bool
			if reread, withhold = m.detectGrowth(msg); withhold {
				// A rewritten tail stays unseen while the top is read.
				return m, m.work(true, false)
			}
		}
		if arrived {
			m.land()
		}
		keepTop := msg.view != nil && m.sameTopRow(msg.view, msg.snapshot.Start)
		bodyHeight := m.bodyHeight()
		// Cached rerendering says nothing about source availability. Only an
		// actual read (including an unchanged success) can change that state.
		if msg.read {
			m.stopped = ""
			if msg.err != nil {
				_ = errors.As(msg.err, &m.stopped)
				m.stale = markdownview.Plain(msg.err.Error())
			} else {
				m.stale = ""
				if msg.snapshot.Key != m.snapshot.Key || msg.snapshot.Disk != m.snapshot.Disk {
					m.resetLinkAdmissions() // another disk's checks are not this one's
					msg.linkEpoch = m.linkEpoch
				}
				if !m.following && msg.snapshot.Large &&
					(!m.snapshot.Large || msg.query.Offset > msg.snapshot.Size-WindowBytes) {
					// Keep the window actually read, including a large-file
					// rewrite that clamped the request to its last window.
					m.query.Offset = msg.snapshot.Start
				}
				m.snapshot = msg.snapshot
				m.raw = msg.raw
				if msg.snapshot.Stable {
					m.reuse, m.reuseQuery = msg.snapshot.reuse(), Query{Offset: msg.query.Offset, Tail: msg.query.Tail}
				}
				if msg.snapshot.Changed {
					m.clearSelection()
					m.drag = false
				}
			}
		}
		if msg.view != nil {
			if m.selection != nil && m.view != nil && !sameThrough(m.view.doc.Lines, msg.view.doc.Lines, max(m.selection.anchor.line, m.selection.focus.line)) {
				m.clearSelection() // a drawing replaced rows at or above it
			}
			// A resting pointer keeps its hint while the new view has the
			// same action under it (an unchanged poll redraws every second).
			hovered := m.hoverAction != markdownview.Action{}
			m.hoverAction = markdownview.Action{}
			// The refusal notice is news only when the refused rows change:
			// a refresh must not bring back a notice that was cleared or
			// replaced (a copy's), as an unchanged poll redraws every second.
			sameRefused := m.view != nil && slices.Equal(m.view.refused, msg.view.refused)
			m.view, m.viewGen = msg.view, msg.gen
			if !slices.Contains(m.commandChips(), m.chipFocus) {
				m.chipFocus = markdownview.Action{} // its fence changed or left
			}
			if msg.linksPending {
				m.pendingRender = true
			}
			if m.view.markdown && !m.source {
				retained := map[followTableKey]bool{}
				for _, record := range m.view.records {
					key := followKey(record)
					if m.openTables[key] {
						retained[key] = true
					}
				}
				m.openTables = retained
				if len(m.view.refused) > 0 && !sameRefused {
					m.notice = "Table row exceeds display limits; kept closed"
				}
			}
			if keepTop {
				m.top = min(m.top, m.maxTop())
			} else {
				m.placeAnchor()
			}
			if hovered && m.hoverY < m.bodyHeight() {
				_, m.hoverAction, _ = m.pointAt(m.hoverX, m.hoverY)
			}
			m.acceptDiagrams(msg.view.drawn)
		} else if bodyHeight != m.bodyHeight() {
			// The stop command takes a footer row. Keep the same reading
			// position, or the last line when following the end.
			m.top = min(m.top, m.maxTop())
			if m.pinned() {
				m.top = m.maxTop()
			}
		}
		var next tea.Cmd
		if reread {
			next = m.work(true, false) // the window the new mode shows
		}
		return m, tea.Batch(next, m.acceptLinkBatch(msg), m.diagramCommands(), m.keepDrawnPictures())
	case diagramDoneMsg:
		if msg.job != m.diagramActive {
			return m, nil
		}
		m.cancelDiagram()
		m.diagramAttempts[msg.job.key] = diagramAttempt{
			fallback: m.diagramAttempts[msg.job.key].fallback,
			result:   msg.result,
		}
		return m, tea.Batch(m.work(false, true), m.diagramCommands())
	case diagramWakeMsg:
		if msg.wake != m.diagramWake {
			return m, nil
		}
		// Keep the wake valid until the displayed layout exposes the source.
		return m, m.work(false, true)
	case admissionsMsg:
		if msg.epoch != m.linkEpoch || msg.key != m.snapshot.Key {
			return m, nil
		}
		m.recordLinkAdmissions(msg.batch, msg.admissions)
		if len(msg.admissions) == 0 {
			return m, m.keepDrawnPictures()
		}
		m.pendingRender = true
		return m, m.work(false, false)
	case tea.KeyPressMsg:
		if m.linkPrompt != nil {
			return m, m.browserKey(msg)
		}
		if cmd, ok := m.diagramKey(msg); ok {
			return m, cmd
		}
		switch msg.String() {
		case "q", "ctrl+c":
			m.closed = true
			m.jobs.cancelWork()
			return m, tea.Quit
		case "r":
			render := m.retryDiagrams()
			if m.opts.Navigation != nil {
				m.resetLinkAdmissions()
				if m.notice == refreshFileLinks {
					m.notice = ""
				}
				render = true
			}
			if render {
				m.gen++
			}
			return m, m.work(true, render)
		case "ctrl+s":
			m.chipFocus = markdownview.Action{} // the source view has no chips
			m.captureAnchor()
			m.resetDiagrams()
			m.source = !m.source
			m.clearSelection()
			m.gen++
			return m, m.work(false, true)
		case "f", "end":
			m.chipFocus = markdownview.Action{}
			m.following = true
			m.growth.held, m.growth.auto = false, false
			m.query.Tail = true
			if m.snapshot.Large && m.snapshot.End < m.snapshot.Size {
				m.hold(jumpEnd)
			} else {
				m.jump = noJump
				m.top = m.maxTop()
			}
			m.gen++
			return m, m.work(true, false)
		case "home":
			m.pause()
			m.query.Offset = 0
			if m.snapshot.Start > 0 {
				m.hold(jumpTop)
			} else {
				m.anchor, m.top = 0, 0
			}
			m.gen++
			return m, m.work(true, false)
		case "up", "k":
			return m, m.scroll(-1)
		case "down", "j":
			return m, m.scroll(1)
		case "pgup", "ctrl+u":
			return m, m.scroll(-max(1, m.bodyHeight()-1))
		case "pgdown", "ctrl+d":
			return m, m.scroll(max(1, m.bodyHeight()-1))
		case "w":
			return m, m.toggleTableRows("", true)
		case "y", "ctrl+shift+c":
			return m, m.copySelection()
		case "tab":
			if !m.pasting {
				m.focusChip(1)
			}
		case "shift+tab":
			if !m.pasting {
				m.focusChip(-1)
			}
		case "enter":
			// A fresh Enter only: not a repeat, not inside a paste, not in the
			// source view.
			if m.chipFocus.Kind != markdownview.IntentNone && !msg.IsRepeat && !m.pasting && !m.source {
				if m.chipFocus.Kind == markdownview.IntentImage {
					return m, m.togglePicture(m.chipFocus)
				}
				return m, m.activateChipAt(m.chipFocus, m.chipLine(m.chipFocus))
			}
		case "esc":
			if m.chipFocus.Kind != markdownview.IntentNone {
				// A picture still being read is abandoned: its late reply is
				// released when it comes.
				if m.chipFocus.Kind == markdownview.IntentImage {
					m.cancelPicture(m.chipFocus.Extra)
				}
				m.chipFocus = markdownview.Action{}
				break
			}
			m.clearSelection()
			m.notice = ""
		}
	case tea.MouseMsg:
		if m.linkPrompt != nil {
			if m.width >= 20 && m.height >= 7 && spaceview.DialogCloseClick(&m.linkPrompt.closeWidth, m.width, msg) {
				return m, m.browserKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
			}
			return m, nil
		}
		return m, m.mouse(msg)
	case CopyResultMsg:
		if msg.Err != nil {
			m.notice = markdownview.Plain(msg.Err.Error())
		} else {
			m.notice = "Copied displayed text"
		}
	}
	return m, nil
}
func (m *Model) stoppedCommandRows() []string {
	if m.stopped == "" {
		return nil
	}
	return m.stopped.StartCommandRows(m.width, m.height-2)
}

func (m *Model) bodyHeight() int {
	return max(0, m.height-1-len(m.stoppedCommandRows()))
}
func (m *Model) maxTop() int {
	if m.view == nil {
		return 0
	}
	return max(0, len(m.view.rows)-max(1, m.bodyHeight()))
}

// A byte anchor cannot distinguish overlapping table rows or a separator
// from the record it precedes. Retain the actual top row when it still
// occupies the same position in the new layout.
func (m *Model) sameTopRow(next *rendered, start int64) bool {
	old := m.view
	if m.pinned() || old == nil || m.snapshot.Start != start || m.top >= len(old.rows) || m.top >= len(next.rows) {
		return false
	}
	a, b := old.rows[m.top], next.rows[m.top]
	if a.Line != b.Line || a.Start != b.Start || a.End != b.End || a.Decor != b.Decor || a.Closed != b.Closed {
		return false
	}
	oldLine, newLine := old.sourceLine(a.Line), next.sourceLine(b.Line)
	if oldLine < 0 || oldLine >= len(old.fileStarts) || newLine < 0 || newLine >= len(next.fileStarts) ||
		old.fileStarts[oldLine] != next.fileStarts[newLine] {
		return false
	}
	return old.doc.Lines[a.Line].Text == next.doc.Lines[b.Line].Text &&
		slices.Equal(a.Frags, b.Frags) &&
		slices.EqualFunc(a.Runs, b.Runs, func(x, y markdownview.Run) bool {
			return x.Text == y.Text && x.Start == y.Start && x.Copy == y.Copy && x.Tail == y.Tail
		})
}

// anchorOffset maps a display boundary to a byte in the file window.
// Undo failure notes before consulting the pre-decoration source map.
func (v *rendered) anchorOffset(line, offset int) int {
	original := offset
	for _, sub := range v.doc.Lines[line].Subs {
		if sub.Start >= offset {
			break
		}
		if sub.Copy == "" {
			original -= min(offset, sub.End) - sub.Start
		}
	}
	source := v.sourceLine(line)
	start := v.starts[source]
	at := start + original
	if v.lines != nil {
		dl := v.doc.Lines[line]
		if dl.Diagram > 0 || dl.Decor {
			return v.fileStarts[source]
		}
		if src := v.doc.Sources[line].Src; src != nil {
			at = src.After(min(original, len(src.At)))
		}
		end := len(v.text)
		if source+1 < len(v.starts) {
			end = v.starts[source+1] - 1
		}
		at = min(max(at, start), end)
	}
	i := sort.Search(len(v.shifts), func(i int) bool { return v.shifts[i].clean > at }) - 1
	if i >= 0 && v.shifts[i].clean >= start {
		return v.shifts[i].raw + (at - v.shifts[i].clean)
	}
	return v.fileStarts[source] + (at - start)
}

func (m *Model) captureAnchor() {
	if m.view == nil || len(m.view.rows) == 0 {
		return
	}
	v := m.view
	r := v.rows[min(m.top, len(v.rows)-1)]
	line := v.sourceLine(r.Line)
	if r.Line >= 0 && line < len(v.starts) {
		m.anchor = m.snapshot.Start + int64(v.anchorOffset(r.Line, r.Start))
	}
}
func (m *Model) placeAnchor() {
	if m.pinned() {
		m.top = m.maxTop()
		return
	}
	if m.view == nil {
		return
	}
	v := m.view
	relative := max(0, m.anchor-m.snapshot.Start)
	line := max(0, sort.Search(len(v.fileStarts), func(i int) bool { return int64(v.fileStarts[i]) > relative })-1)
	display := v.displayLine(line)
	exact := v.sourceLine(display) == line && (v.lines == nil || v.doc.Lines[display].Diagram == 0)
	target := 0
	for i, row := range v.rows {
		// Markup such as <br> can split one source line into several
		// display lines. Search all of them for the saved byte.
		if row.Line > display && (!exact || v.sourceLine(row.Line) != line) {
			break
		}
		target = i
		if row.Line < display {
			continue
		}
		if exact {
			offset := v.anchorOffset(row.Line, row.End)
			end := int64(offset)
			if end < relative {
				continue
			}
			// captureAnchor saves the top row's start. At a shared wrap
			// boundary the byte belongs to the next row, not this row's end.
			if end == relative && row.Start < row.End && i+1 < len(v.rows) {
				next := v.rows[i+1]
				if v.sourceLine(next.Line) == line && next.Start < next.End && v.anchorOffset(next.Line, next.Start) == offset {
					continue
				}
			}
		}
		break
	}
	m.top = min(target, m.maxTop())
}

// commandChips are the view's command chips and picture Shows in document
// order: Show chips carry their hint in Extra, which links never do, and a
// picture's Show and ✕ are one action named by its occurrence.
func (m *Model) commandChips() []markdownview.Action {
	if m.view == nil || m.source {
		return nil
	}
	var chips []markdownview.Action
	for _, row := range m.view.rows {
		for _, run := range row.Runs {
			if a := run.Act; (a.Kind == markdownview.IntentLocalFile && a.Extra != "" || a.Kind == markdownview.IntentImage || a.Kind == markdownview.IntentRun && a.Extra != "" || a.Kind == markdownview.IntentDiagram) && !slices.Contains(chips, a) {
				chips = append(chips, a)
			}
		}
	}
	return chips
}

// focusChip moves the chip focus by step, wrapping, and scrolls its row into
// view.
func (m *Model) focusChip(step int) {
	chips := m.commandChips()
	if len(chips) == 0 {
		return
	}
	i := slices.Index(chips, m.chipFocus)
	switch {
	case i < 0 && step > 0:
		i = 0
	case i < 0:
		i = len(chips) - 1
	default:
		i = (i + step + len(chips)) % len(chips)
	}
	m.chipFocus = chips[i]
	// A control reached keeps reading at this position, even after f/End,
	// so redraws and appends leave it where it is.
	m.pause()
	m.captureAnchor()
	for r, row := range m.view.rows {
		if slices.ContainsFunc(row.Runs, func(run markdownview.Run) bool { return run.Act == m.chipFocus }) {
			if r < m.top || r >= m.top+m.bodyHeight() {
				m.top = min(max(0, r-m.bodyHeight()/2), m.maxTop())
				m.captureAnchor()
			}
			break
		}
	}
}

// pause records the person's reading choice: following stays off, even
// automatic following, until f or End. It cancels a jump on its way: the
// current page stays.
func (m *Model) pause() {
	m.growth.held = true
	m.growth.auto = false
	if m.following || m.jump != noJump {
		m.following = false
		m.jump = noJump
		m.query.Tail = false
		m.query.Offset = m.snapshot.Start
		if m.busy {
			m.gen++
			m.pendingRead = true
			m.pendingManual = true
		}
	}
}
func (m *Model) scroll(delta int) tea.Cmd {
	m.pause()
	old := m.top
	m.top = min(max(0, m.top+delta), m.maxTop())
	m.captureAnchor()
	if m.snapshot.Large && delta < 0 && old == 0 && m.snapshot.Start > 0 {
		m.anchor = m.snapshot.Start
		m.query.Offset = max(0, m.snapshot.Start-WindowBytes)
		m.gen++
		return m.work(true, false)
	}
	if m.snapshot.Large && delta > 0 && old == m.maxTop() && m.snapshot.End < m.snapshot.Size {
		m.anchor = m.snapshot.End
		m.query.Offset = m.snapshot.End
		m.gen++
		return m.work(true, false)
	}
	if m.opts.Navigation != nil {
		return m.work(false, true)
	}
	return nil
}

// sameThrough reports whether two renders show the same document lines up to
// line last: a mermaid drawing that replaced code rows (or the reverse) at or
// above a selection moves the lines its offsets point at.
func sameThrough(a, b []markdownview.DisplayLine, last int) bool {
	if last >= len(a) || last >= len(b) {
		return false
	}
	for i := range last + 1 {
		if a[i].Text != b[i].Text || a[i].Diagram != b[i].Diagram {
			return false
		}
	}
	return true
}
func less(a, b point) bool { return a.line < b.line || a.line == b.line && a.offset < b.offset }
func (m *Model) selectedBounds() (point, point, bool) {
	if m.selection == nil {
		return point{}, point{}, false
	}
	a, b := m.selection.anchor, m.selection.focus
	if less(b, a) {
		a, b = b, a
	}
	if m.view != nil {
		a.offset, b.offset = markdownview.CompactSelection(m.view.doc.Lines, m.view.compact, a.line, a.offset, b.line, b.offset, false)
	}
	return a, b, a != b
}
func (m *Model) selectedText() string {
	a, b, ok := m.selectedBounds()
	if !ok || m.view == nil {
		return ""
	}
	var lines []string
	for n := a.line; n <= b.line && n < len(m.view.doc.Lines); n++ {
		line := m.view.doc.Lines[n]
		if line.Decor {
			continue
		}
		lo, hi := 0, len(line.Text)
		if n == a.line {
			lo = min(a.offset, hi)
		}
		if n == b.line {
			hi = min(b.offset, hi)
		}
		lines = append(lines, line.CopyText(min(lo, hi), hi))
	}
	return strings.Join(lines, "\n")
}

// copyText writes text through the host clipboard callback, which applies
// seams.clipboard, with the chat view's notices for the same outcomes.
func (m *Model) copyText(text string) tea.Cmd {
	if text == "" {
		return nil
	}
	if len(text) > 1<<20 {
		m.notice = "Selection is larger than 1 MiB; nothing was copied"
		return nil
	}
	if m.opts.Copy == nil {
		m.notice = "Host clipboard is off (seams.clipboard); nothing was copied"
		return nil
	}
	lines := strings.Count(text, "\n") + 1
	what := fmt.Sprintf("%d characters", len([]rune(text)))
	if lines > 1 {
		what = fmt.Sprintf("%d lines", lines)
	}
	m.notice = "Copied " + what + " of displayed text · " + escClears
	return m.opts.Copy(text)
}
func (m *Model) copySelection() tea.Cmd { return m.copyText(m.selectedText()) }

// clearSelection drops the highlight and ends any drag in progress, so a
// later motion or release of that gesture neither panics nor copies.
func (m *Model) clearSelection() {
	m.selection = nil
	m.drag, m.moved = false, false
}
func (m *Model) pointAt(x, y int) (point, markdownview.Action, bool) {
	if m.view == nil || len(m.view.rows) == 0 {
		return point{}, markdownview.Action{}, false
	}
	if m.detailRows > 0 && y >= m.detailTop && y < m.detailTop+m.detailRows {
		return point{}, markdownview.Action{}, false // a chip's detail covers it
	}
	// A drag past the body's last row or into the footer selects up to the
	// last drawn row. Only a drawn document row has an action: never the
	// empty space below a short document, nor a hidden row under the footer.
	body := m.bodyHeight()
	index := min(max(m.top+min(y, body-1), 0), len(m.view.rows)-1)
	row := m.view.rows[index]
	line := min(max(row.Line, 0), len(m.view.doc.Lines)-1)
	lo, hi := markdownview.HitRun(m.method, row.Runs, max(0, x), row.End)
	_ = hi
	var act markdownview.Action
	if y >= 0 && y < body && m.top+y < len(m.view.rows) {
		act = markdownview.ActionAt(m.method, row.Runs, max(0, x))
	}
	return point{line: line, offset: min(lo, len(m.view.doc.Lines[line].Text))}, act, true
}
func (m *Model) mouse(msg tea.MouseMsg) tea.Cmd {
	if cmd, handled := m.diagramMouse(msg); handled {
		return cmd
	}
	mouse := msg.Mouse()
	switch msg.(type) {
	case tea.MouseWheelMsg:
		if mouse.Button == tea.MouseWheelUp {
			return m.scroll(-1)
		}
		if mouse.Button == tea.MouseWheelDown {
			return m.scroll(1)
		}
	case tea.MouseClickMsg:
		if mouse.Button != tea.MouseLeft || mouse.Y < 0 || mouse.Y >= m.bodyHeight() {
			return nil
		}
		p, act, ok := m.pointAt(mouse.X, mouse.Y)
		if !ok {
			return nil
		}
		m.pause()
		m.captureAnchor()
		m.drag = true
		m.pressed = act
		m.pressKey, m.pressGen = m.snapshot.Key, m.gen
		m.pressX, m.pressY, m.moved = mouse.X, mouse.Y, false
		m.selection = &selection{anchor: p, focus: p}
	case tea.MouseMotionMsg:
		if !m.drag {
			m.hoverAction = markdownview.Action{}
			if mouse.Y >= 0 && mouse.Y < m.bodyHeight() {
				_, m.hoverAction, _ = m.pointAt(mouse.X, mouse.Y)
				m.hoverX, m.hoverY = mouse.X, mouse.Y
			}
		}
		if m.drag && m.selection != nil {
			if mouse.X != m.pressX || mouse.Y != m.pressY {
				m.moved = true
			}
			if p, _, ok := m.pointAt(mouse.X, mouse.Y); ok {
				m.selection.focus = p
			}
		}
	case tea.MouseReleaseMsg:
		if m.drag && m.selection != nil {
			p, act, ok := m.pointAt(mouse.X, mouse.Y)
			m.drag = false
			if ok {
				m.selection.focus = p
			}
			// A human-authorized drag copies its displayed text on release,
			// exactly like the chat view, through the same seams.clipboard
			// callback. A click without a drag still only activates the copy
			// button it was pressed and released on.
			if m.moved {
				return m.copySelection()
			}
			if ok && act == m.pressed && m.pressGen == m.gen && m.pressKey == m.snapshot.Key && m.selection.anchor == p && (act.Kind == markdownview.IntentURL || act.Kind == markdownview.IntentLocalFile || act.Kind == markdownview.IntentRun) {
				return m.activateChipAt(act, p.line)
			}
			if ok && act.Kind == markdownview.IntentDiagram && act == m.pressed && m.selection.anchor == p {
				return m.diagramAction(act)
			}
			if ok && act.Kind == markdownview.IntentImage && act == m.pressed && m.selection.anchor == p {
				return m.togglePicture(act)
			}
			if ok && act.Kind == markdownview.IntentToggleTableRow && act == m.pressed && m.selection.anchor == p {
				return m.toggleTableRows(act.Value, false)
			}
			if ok && act.Kind == markdownview.IntentCopyCode && act == m.pressed && m.selection.anchor == p {
				return m.copyText(act.Value)
			}
		}
	}
	return nil
}
func (m *Model) View() tea.View {
	if m.width == 0 || m.height == 0 {
		return tea.NewView("")
	}
	if m.filePicker != nil {
		m.reportShown(nil)
		return m.filePicker.View(m.width, m.height, m.method, m.theme)
	}
	if m.linkPrompt != nil {
		m.reportShown(nil) // the confirmation covers every card
		return m.browserView()
	}
	// The pane/window title names the file; it is not repeated in a body row.
	path := m.opts.Path
	if Within(path, m.opts.Workdir) {
		if relative, err := filepath.Rel(m.opts.Workdir, path); err == nil {
			path = relative
		}
	}
	title := strings.ReplaceAll(markdownview.Plain(path), "\n", " ")
	rows := make([]string, 0, m.height)
	a, b, selected := m.selectedBounds()
	var shown []string // the command cards on screen
	defer func() { m.reportShown(shown) }()
	pan := markdownview.Action{Kind: markdownview.IntentDiagram, Value: m.diagramPan.ID, Extra: "pan"}
	focused := func(run markdownview.Run) bool {
		return run.Act.Kind != markdownview.IntentNone && (run.Act == m.chipFocus || run.Act == pan)
	}
	for y := range m.bodyHeight() {
		i := m.top + y
		var runs []markdownview.Run
		line := -1
		if m.view != nil && i < len(m.view.rows) {
			runs = m.view.rows[i].Runs
			line = m.view.rows[i].Line
			if line >= 0 && line < len(m.view.doc.Lines) {
				if c := m.view.doc.Lines[line].Card; c != "" && !slices.Contains(shown, c) {
					shown = append(shown, c)
				}
			}
			if (m.chipFocus.Kind != markdownview.IntentNone || m.diagramPan.ID != "") && slices.ContainsFunc(runs, focused) {
				runs = slices.Clone(runs)
				for j := range runs {
					if focused(runs[j]) {
						runs[j].Style.Bold, runs[j].Style.Underline = true, true
					}
					if runs[j].Act == pan {
						runs[j].Style.BG = m.theme.Raised
					}
				}
			}
		}
		highlight := func(run markdownview.Run) (int, int) {
			if !selected || line < a.line || line > b.line {
				return 0, 0
			}
			lo, hi := run.Start, run.Start+len(run.Text)
			if line == a.line {
				lo = max(lo, a.offset)
			}
			if line == b.line {
				hi = min(hi, b.offset)
			}
			if lo >= hi {
				return 0, 0
			}
			return lo - run.Start, hi - run.Start
		}
		// Body padding keeps the terminal background, like chat transcript
		// rows: prose runs carry no background, so a Surface fill would draw a
		// lighter bar in the padding after each line's text. Code cards and
		// selections keep their own backgrounds.
		rows = append(rows, markdownview.Paint(m.method, runs, m.width, 0, highlight, spaceview.Style{FG: m.theme.Text, BG: m.theme.Raised}))
	}
	// The mode follows the byte range it describes, so it stays within 80
	// columns. A jump on its way says so over the page it keeps.
	state := "reading"
	switch {
	case m.jump == jumpEnd:
		state = "loading end"
	case m.jump == jumpTop:
		state = "loading start"
	case m.following:
		state = "following"
	}
	act := m.hoverAction
	if act.Value == "" {
		act = m.chipFocus
	}
	// The footer names the pointer's or the focused control's action, then
	// the destination it opens; a Show chip's whole command and file wrap
	// above the footer, the command alone when both do not fit.
	action, dest := "", ""
	detail, detailCommand := "", ""
	if act.Value != "" && act.Kind != markdownview.IntentDiagram {
		action, dest = "not admitted as a readable local file", act.Value
		if act.Kind == markdownview.IntentLocalFile {
			action = "click opens Follow"
			if m.opts.OpenFile == nil {
				action = "" // outside the TUI a click opens nothing
			}
		}
		if act.Kind == markdownview.IntentImage {
			switch m.pictureState(act.Extra) {
			case "hide":
				action = "click hides the picture"
				if m.hoverAction.Value == "" {
					action = "Enter hides the picture · Esc"
				}
			case "cancel":
				action = "reading the picture · click stops"
				if m.hoverAction.Value == "" {
					action = "reading the picture · Enter or Esc stops"
				}
			default:
				action = "click shows the picture"
				if m.hoverAction.Value == "" {
					action = "Enter shows the picture · Esc"
				}
			}
		}
		if act.Kind == markdownview.IntentLocalFile && act.Extra != "" {
			dest, action = "", "click to show"
			detail, detailCommand = markdownview.ShowDetail(act.Extra)
			if m.hoverAction.Value == "" {
				action = "Enter shows · Esc"
			}
		}
		if act.Kind == markdownview.IntentRun {
			dest, action = "", "click to run"
			detail, detailCommand = markdownview.RunDetail(act.Value, act.Extra)
			if m.hoverAction.Value == "" {
				action = "Enter runs · Esc"
			}
		}
		if act.Kind == markdownview.IntentURL {
			action = "click to open host browser"
			if m.opts.OpenLink == nil {
				action = "opening links is off (seams.browser)"
			} else if m.opts.ConfirmLinks {
				action = "click, then Ctrl+O to open host browser"
			}
		}
	}
	style := spaceview.Style{FG: m.theme.Dim, BG: m.theme.Surface}
	m.detailRows = 0
	cut := false
	if detail != "" {
		// Wrapped over the last body rows, which are then no click target.
		ranges := markdownview.WrapRanges(m.method, detail, m.width, true)
		if len(ranges) > len(rows) {
			detail = detailCommand
			ranges = markdownview.WrapRanges(m.method, detail, m.width, true)
		}
		// Never over the chip's row that opened it: the row under the
		// pointer, or the focused chip's first visible row, so it stays
		// visible and clickable while the rest is the hint's.
		var trigger []int
		if m.hoverAction.Value != "" {
			trigger = []int{m.hoverY}
		} else {
			for y := range rows {
				if i := m.top + y; m.view != nil && i < len(m.view.rows) && slices.ContainsFunc(m.view.rows[i].Runs, func(run markdownview.Run) bool { return run.Act == act }) {
					trigger = []int{y}
					break
				}
			}
		}
		start, n := markdownview.PlaceDetail(len(rows), len(ranges), trigger)
		m.detailTop, m.detailRows = start, n
		cut = n == 0 // no row left for the hint: the footer says it is cut
		hint := spaceview.Style{FG: m.theme.Bright, BG: m.theme.Raised}
		for i, r := range ranges[:n] {
			text := detail[r[0]:r[1]]
			if i == n-1 && n < len(ranges) {
				text = markdownview.Truncate(m.method, text+"…", m.width, "…") // longer than the room: visibly cut
			}
			rows[start+i] = markdownview.Paint(m.method, []markdownview.Run{markdownview.Deco(text, hint)}, m.width, m.theme.Raised, nil, spaceview.Style{})
		}
	}
	status := m.footer(state, action, dest, cut, selected)
	if m.stopped != "" || m.stale != "" {
		// The stopped and unavailable lines replace the footer, as before.
		if m.stopped != "" {
			status = "Space " + m.opts.Space + " is stopped"
			if len(status) > m.width {
				status = "Space stopped"
			}
			if m.snapshot.Key != "" {
				status += " · last seen"
			}
		} else {
			status = "Unavailable: " + m.stale
			if m.snapshot.Key != "" {
				status = "Unavailable (last display retained): " + m.stale
			}
			if m.opts.FileSearch != nil {
				status = "File unavailable. Press r to refresh this file. " + m.stale
				if m.snapshot.Key != "" {
					status += " · last display retained"
				}
			}
		}
		if cut {
			status = "▤ … · " + status
		}
		style.FG = m.theme.Bad
	}
	rows = append(rows, markdownview.Paint(m.method, []markdownview.Run{markdownview.Deco(strings.ReplaceAll(status, "\n", " "), style)}, m.width, m.theme.Surface, nil, spaceview.Style{}))
	for _, row := range m.stoppedCommandRows() {
		command := markdownview.Deco(row, spaceview.Style{FG: m.theme.Bright, BG: m.theme.Surface})
		rows = append(rows, markdownview.Paint(m.method, []markdownview.Run{command}, m.width, m.theme.Surface, nil, spaceview.Style{}))
	}
	v := tea.NewView(strings.Join(rows[:min(len(rows), m.height)], "\n"))
	v.AltScreen = true
	v.KeyboardEnhancements.ReportEventTypes = true
	v.MouseMode = tea.MouseModeAllMotion
	v.WindowTitle = title
	return v
}

// programOptions starts Follow's program; inside the TUI it draws for the
// host's color depth when that is lower than the tab's (termio.HostColorsEnv).
func programOptions(ctx context.Context, getenv func(string) string) []tea.ProgramOption {
	options := []tea.ProgramOption{tea.WithContext(ctx), tea.WithoutSignalHandler()}
	if profile, ok := termio.HostColorProfile(getenv); ok {
		options = append(options, tea.WithColorProfile(profile))
	}
	return options
}

func Run(ctx context.Context, opts Options) error {
	m := New(ctx, opts)
	defer m.Close()
	var model tea.Model = m
	if opts.Wrap != nil {
		model = opts.Wrap(m)
	}
	p := termgate.NewProgram(model, nil, nil, programOptions(ctx, os.Getenv)...)
	if opts.Relay != nil {
		opts.Relay(p.Send)
	}
	_, err := p.Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}

// setTheme rebuilds the theme for the terminal's background and color
// profile; the caller renders again.
func (m *Model) setTheme() {
	m.theme = spaceview.NewTheme(m.dark, m.bg, nil)
	if m.basicColors {
		m.theme = m.theme.BasicColors()
	}
	m.gen++
}
