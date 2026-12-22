package followview

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// Pictures a Markdown document links to, ![alt](img/flow.png): the
// reference reads "▣ alt [Show]" once its file is admitted as a link would
// be, and Show draws the picture under its line (the caption stays, Show
// goes, and the frame's ✕ hides it). The host (the TUI, or the standalone
// image host) reads the file through this view's navigation context and
// draws it; this view only asks, places and releases.

// PictureRequest asks the host for one picture: Path is the admitted file,
// Caption the reference's text, Cols×Rows the area it may fill.
type PictureRequest struct {
	Request, Generation uint64
	Path, Caption       string
	Target              filelink.Target
	Cols, Rows          int
}

// PictureCapabilityMsg is the host's capability; a new generation or
// withdrawn support collapses every shown picture.
type PictureCapabilityMsg struct {
	Supported        bool
	Generation       uint64
	MaxCols, MaxRows int
	Pixels           chatimage.CellPixels
}

// PictureReadyMsg places the picture of Request: Token releases it, ID
// colours its placeholder cells, and Format and Animated are what the host
// decoded (a GIF shows its first frame and says so).
type PictureReadyMsg struct {
	Request, Generation uint64
	Token               string
	ID                  uint32
	Cols, Rows          int
	Format              string
	Animated            bool
	Tile                *chatimage.DiagramTile
}

// PictureErrorMsg answers Request with a reason code.
type PictureErrorMsg struct {
	Request uint64
	Code    string
	Token   string // an evicted placement's token
}

// picture is one occurrence's picture: pending while token is empty.
type picture struct {
	request    uint64
	asked      uint64 // when Show asked for it, for the limit's oldest
	path       string // the admitted file
	target     filelink.Target
	caption    string
	total      int // its group's references when Show was pressed
	token      string
	id         uint32
	cols, rows int
	// want×wantRows is the area its request named.
	want, wantRows int
	format         string
	animated       bool
	failed         string
}

type pictures struct {
	supported        bool
	generation       uint64
	maxCols, maxRows int
	next             uint64
	pixels           chatimage.CellPixels
	byKey            map[string]*picture
	refusalSaid      bool
}

// picturesView is what a render needs of the pictures: whether Show is
// offered, the shown ones by occurrence key, and the failed ones.
type picturesView struct {
	supported bool
	shown     map[string]picture
	failed    map[string]bool
}

func (p *pictures) view() picturesView {
	v := picturesView{supported: p.supported, shown: map[string]picture{}, failed: map[string]bool{}}
	for key, pic := range p.byKey {
		switch {
		case pic.token != "":
			v.shown[key] = *pic
		case pic.failed != "":
			v.failed[key] = true
		}
	}
	return v
}

// without is v less the shown pictures named in gone.
func (v picturesView) without(gone []string) picturesView {
	v.shown = maps.Clone(v.shown)
	for _, key := range gone {
		delete(v.shown, key)
	}
	return v
}

// pictureGroup is the references an occurrence counts among: the same
// destination and alt text.
func pictureGroup(dest, alt string) string { return dest + "\x00" + alt }

// pictureKey names an occurrence: its group and its place among the
// document's references in that group, so an unchanged poll, or an edit
// elsewhere, keeps every picture.
func pictureKey(dest, alt string, n int) string {
	return fmt.Sprintf("%s\x00%d", pictureGroup(dest, alt), n)
}

// pictureDestination is the destination of an occurrence key.
func pictureDestination(key string) string {
	dest, _, _ := strings.Cut(key, "\x00")
	return dest
}

// keyGroup is the group of an occurrence key.
func keyGroup(key string) string {
	return key[:max(strings.LastIndexByte(key, '\x00'), 0)]
}

// ambiguous are the shown pictures whose group has another number of
// references than when Show was pressed: an edit added or removed one of
// them, so which one the person opened is unknown, and they collapse.
func (v picturesView) ambiguous(totals map[string]int) []string {
	var out []string
	for key, p := range v.shown {
		if totals[keyGroup(key)] != p.total {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

// imagePolicy classifies picture references for one parse, counting each
// group's references in totals: a web address stays a link (web pictures
// come later), a shown picture keeps its caption, an
// admitted local file shows Show when pictures are supported, one not yet
// checked asks for admission as a link would, and any other is the caption
// alone.
func imagePolicy(pics picturesView, links markdownview.LinkPolicy, totals map[string]int) markdownview.ImagePolicy {
	return func(p markdownview.Picture) (markdownview.Action, bool) {
		dest := p.Destination
		if _, ok := markdownview.ParseArtifactLocator(dest); ok {
			return markdownview.Action{}, true
		}
		if strings.Contains(dest, "://") {
			return markdownview.Action{}, false
		}
		if p.InTable {
			return markdownview.Action{}, true // the caption alone, not counted
		}
		group := pictureGroup(dest, p.Alt)
		key := pictureKey(dest, p.Alt, totals[group])
		totals[group]++
		var a markdownview.Action
		if links != nil {
			a = links(dest)
		}
		switch {
		case a.Kind == markdownview.IntentLocalFile && pics.supported:
			kind := markdownview.IntentLocalFile
			if _, shown := pics.shown[key]; shown {
				kind = markdownview.IntentImage
			}
			return markdownview.Action{Kind: kind, Value: dest, Extra: key}, true
		case a.Kind == markdownview.IntentNone && a.Value != "":
			return a, true
		}
		return markdownview.Action{}, true
	}
}

// failedPicture follows a caption whose picture could not be shown.
const failedPicture = " · cannot show this image"

// pictureFailureNotes adds the note to its Show's display line before layout,
// so it wraps together with the rest of the line. Each insertion maps back
// to an empty copy range, preserving the original text around it.
func pictureFailureNotes(doc markdownview.Document, failed map[string]bool, theme spaceview.Theme) markdownview.Document {
	if len(failed) == 0 {
		return doc
	}
	notes := make([][]markdownview.Replacement, len(doc.Lines))
	for line, dl := range doc.Lines {
		for i, p := range dl.Pieces {
			if p.Act.Kind != markdownview.IntentImage || !failed[p.Act.Extra] {
				continue
			}
			if i+1 < len(dl.Pieces) && dl.Pieces[i+1].Act == p.Act {
				continue // a styled fragment before the end of Show
			}
			notes[line] = append(notes[line], markdownview.Replacement{
				Start: p.End, End: p.End, Text: failedPicture, Style: spaceview.Style{FG: theme.Dim},
			})
		}
	}
	doc.Lines = markdownview.ApplyReplacements(doc.Lines, notes)
	return doc
}

// placePictures puts frames under the last row of their reference's line.
// Failure note replacements take part in wrapping, but are decorations for
// hit tests and drag selection.
func placePictures(rows []markdownview.BodyRow, doc markdownview.Document, pics picturesView, theme spaceview.Theme, width int, method ansi.Method) []markdownview.BodyRow {
	if len(pics.shown) == 0 && len(pics.failed) == 0 {
		return rows
	}
	out := make([]markdownview.BodyRow, 0, len(rows))
	var pending []string // shown keys waiting for the end of their line
	for i, row := range rows {
		var notes []markdownview.TextSub
		if row.Line >= 0 && row.Line < len(doc.Lines) {
			notes = doc.Lines[row.Line].Subs
		}
		for k, run := range row.Runs {
			if run.Copy {
				for _, note := range notes {
					if note.Copy == "" && note.Start <= run.Start && run.Start+len(run.Text) <= note.End {
						row.Runs[k].Copy = false
						break
					}
				}
			}
			if a := run.Act; a.Kind == markdownview.IntentImage {
				if _, ok := pics.shown[a.Extra]; ok {
					if !slices.Contains(pending, a.Extra) {
						pending = append(pending, a.Extra)
					}
					row.Runs[k].Act = markdownview.Action{} // the caption locates the frame
				}
			}
		}
		out = append(out, row)
		if len(pending) > 0 && (i+1 == len(rows) || rows[i+1].Line != row.Line) {
			for _, key := range pending {
				out = append(out, framedPicture(row.Line, key, pics.shown[key], theme, width, method)...)
			}
			pending = nil
		}
	}
	return out
}

// frameCols is what the frame adds to a picture's width.
const frameCols = 4

// framedPicture is a shown picture's frame as decor rows of line. ✕ hides
// it. A GIF says so on the frame's border, as in chat.
func framedPicture(line int, key string, p picture, theme spaceview.Theme, width int, method ansi.Method) []markdownview.BodyRow {
	hide := markdownview.Action{Kind: markdownview.IntentImage, Value: pictureDestination(key), Extra: key}
	border := spaceview.Style{FG: theme.Frame}
	cells := spaceview.Style{FG: spaceview.RGB(uint8(p.id>>16), uint8(p.id>>8), uint8(p.id))}
	caption := ""
	if p.format == chatimage.FormatGIF {
		caption = "GIF"
		if p.animated && method.StringWidth(chatimage.GIFCaption)+2+frameCols <= width {
			caption = chatimage.GIFCaption
		}
	}
	var out []markdownview.BodyRow
	for _, segments := range chatimage.FramedRows(p.cols, p.rows, caption, method.StringWidth(caption)) {
		var runs []markdownview.Run
		for _, seg := range segments {
			switch seg.Kind {
			case chatimage.SegmentClose:
				runs = append(runs, markdownview.Run{Text: seg.Text, Style: spaceview.Style{FG: theme.Label, Bold: true}, Act: hide})
			case chatimage.SegmentCells:
				runs = append(runs, markdownview.Deco(seg.Text, cells))
			case chatimage.SegmentCaption:
				runs = append(runs, markdownview.Run{Text: seg.Text, Style: spaceview.Style{FG: theme.Dim}})
			default:
				runs = append(runs, markdownview.Run{Text: seg.Text, Style: border})
			}
		}
		out = append(out, markdownview.BodyRow{Line: line, Runs: runs, Decor: true})
	}
	return out
}

// pictureArea is the area a picture may fill: the view's width less the
// frame, and its body less the frame's two borders, at most the host's.
func (m *Model) pictureArea() (cols, rows int) {
	return max(1, min(m.width-frameCols, m.pics.maxCols)), max(1, min(m.bodyHeight()-2, m.pics.maxRows))
}

// fits reports whether shown picture p, placed for its request, is still
// what a request for a cols×rows area would place, as chat's previews do:
// it fits the area and was not held smaller by an area bound that has
// since changed. A picture bound only by its own size keeps its cells.
func (p *picture) fits(cols, rows int) bool {
	if p.cols > cols || p.rows > rows {
		return false
	}
	widthBound, heightBound := p.cols >= p.want, p.rows >= p.wantRows
	return (!widthBound || cols == p.want) && (!heightBound || rows == p.wantRows)
}

// togglePicture is Show on an occurrence: it asks for the picture, hides a
// shown or pending one, and asks again for one that failed.
func (m *Model) togglePicture(a markdownview.Action) tea.Cmd {
	key := a.Extra
	redraw := false // the failure note or a released frame goes
	if p, ok := m.pics.byKey[key]; ok {
		delete(m.pics.byKey, key)
		if p.failed == "" {
			var cmd tea.Cmd
			if p.token != "" && m.opts.ReleasePreview != nil {
				cmd = m.opts.ReleasePreview(p.token)
			}
			return tea.Batch(cmd, m.work(false, true))
		}
		redraw = true
	}
	if m.opts.FileSearch != nil {
		cmd := m.findFile(a)
		if redraw {
			return tea.Batch(cmd, m.work(false, true))
		}
		return cmd
	}
	t, admitted := m.admissions[a.Value]
	if admitted {
		return m.openSelectedPicture(a, t, m.pictureGroupTotal(a.Extra), redraw)
	}
	if redraw {
		return m.work(false, true)
	}
	return nil
}
func (m *Model) pictureGroupTotal(key string) int {
	if m.view == nil {
		return 0
	}
	return m.view.pictureTotals[keyGroup(key)]
}

// A positive unchanged count preserves every ordinal in this group. A
// changed count at any published render invalidates the pending choice.
func (m *Model) pictureChoiceCurrent(a markdownview.Action, total int) bool {
	return total > 0 && m.fileChoice.action == a && m.fileChoice.pictureTotal == total &&
		m.pictureGroupTotal(a.Extra) == total
}

func (m *Model) openSelectedPicture(a markdownview.Action, t filelink.Target, total int, redraw bool) tea.Cmd {
	key := a.Extra
	var cmds []tea.Cmd
	if m.pics.supported && m.opts.PreviewImage != nil {
		if m.pics.byKey == nil {
			m.pics.byKey = map[string]*picture{}
		}
		if room := m.makePictureRoom(); room != nil {
			cmds, redraw = append(cmds, room), true
		}
		m.pics.next++
		p := &picture{asked: m.pics.next, path: t.Path, target: t, caption: "▣ " + path.Base(a.Value), total: total}
		m.pics.byKey[key] = p
		cmds = append(cmds, m.askPicture(p))
	}
	if redraw {
		cmds = append(cmds, m.work(false, true))
	}
	return tea.Batch(cmds...)
}

// askPicture sends p's request for the view's current area.
func (m *Model) askPicture(p *picture) tea.Cmd {
	m.pics.next++
	p.request = m.pics.next
	p.want, p.wantRows = m.pictureArea()
	return m.opts.PreviewImage(PictureRequest{Request: p.request, Generation: m.pics.generation, Path: p.path, Target: p.target, Caption: p.caption, Cols: p.want, Rows: p.wantRows})
}

// refitPictures asks again for a shown picture the view's current area
// would place differently, releasing its old placement. The host reads one
// picture at a time, so it asks for one and the next when that one is
// answered; a pending one is checked when its reply arrives.
func (m *Model) refitPictures() tea.Cmd {
	if m.opts.PreviewImage == nil {
		return nil
	}
	keys := sortedKeys(m.pics.byKey)
	for _, key := range keys {
		if p := m.pics.byKey[key]; p.token == "" && p.failed == "" {
			return nil // a read is under way: the rest when it is answered
		}
	}
	cols, rows := m.pictureArea()
	for _, key := range keys {
		p := m.pics.byKey[key]
		if p.token == "" || p.fits(cols, rows) {
			continue
		}
		var release tea.Cmd
		if m.opts.ReleasePreview != nil {
			release = m.opts.ReleasePreview(p.token)
		}
		p.token = ""
		return tea.Batch(release, m.askPicture(p), m.work(false, true))
	}
	return nil
}

// cancelPicture abandons the pending picture of key, if it is one: its late
// reply is released when it arrives.
func (m *Model) cancelPicture(key string) bool {
	p, ok := m.pics.byKey[key]
	if !ok || p.token != "" || p.failed != "" {
		return false
	}
	delete(m.pics.byKey, key)
	return true
}

// pictureState is what Show on key does now: "show", "cancel" (pending) or
// "hide" (shown).
func (m *Model) pictureState(key string) string {
	switch p, ok := m.pics.byKey[key]; {
	case !ok || p.failed != "":
		return "show"
	case p.token == "":
		return "cancel"
	}
	return "hide"
}

// makePictureRoom releases the oldest asked or shown pictures until one
// more fits the limit. The host keeps at most that many and would drop the
// oldest itself, leaving its frame here empty.
func (m *Model) makePictureRoom() tea.Cmd {
	var live []string
	for _, key := range sortedKeys(m.pics.byKey) {
		if m.pics.byKey[key].failed == "" {
			live = append(live, key)
		}
	}
	excess := len(live) - max(m.opts.PictureLimit, 1) + 1
	if excess <= 0 {
		return nil
	}
	slices.SortFunc(live, func(a, b string) int { return cmp.Compare(m.pics.byKey[a].asked, m.pics.byKey[b].asked) })
	drop := map[string]bool{}
	for _, key := range live[:excess] {
		drop[key] = true
	}
	return m.releasePictures(func(key string) bool { return drop[key] })
}

// pictureByRequest is the occurrence waiting for request.
func (m *Model) pictureByRequest(request uint64) (string, *picture) {
	for key, p := range m.pics.byKey {
		if p.request == request && p.token == "" {
			return key, p
		}
	}
	return "", nil
}

// picturesUpdate handles the host's picture messages.
func (m *Model) picturesUpdate(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case PictureCapabilityMsg:
		if msg.Supported && m.opts.PicturesRefused != "" && !m.pics.refusalSaid {
			// Pictures are off by a refused setting: said once, plainly.
			m.pics.refusalSaid = true
			m.notice = "Pictures are off: " + m.opts.PicturesRefused
		}
		// Show is offered only where it can ask: the host supports pictures
		// and this view has a request to send (a refused setting has none).
		supported := msg.Supported && m.opts.PreviewImage != nil
		changed := msg.Generation != m.pics.generation || supported != m.pics.supported
		m.pics.supported, m.pics.generation, m.pics.maxCols, m.pics.maxRows, m.pics.pixels = supported, msg.Generation, msg.MaxCols, msg.MaxRows, msg.Pixels
		if !changed {
			return nil, true
		}
		// A new generation or withdrawn support: every picture collapses.
		return tea.Batch(m.releasePictures(func(string) bool { return true }), m.work(false, true)), true
	case PictureReadyMsg:
		if markdownview.IsDiagramRequest(msg.Request) {
			id, cmd := m.diagramImages.Ready(msg.Request, msg.Generation, msg.Token,
				markdownview.DiagramImage{ID: msg.ID, Cols: msg.Cols, Rows: msg.Rows, Tile: msg.Tile})
			if id != "" {
				return tea.Batch(cmd, m.refreshDiagram()), true
			}
			return cmd, true
		}
		_, p := m.pictureByRequest(msg.Request)
		if p == nil || msg.Generation != m.pics.generation {
			// Hidden or replaced meanwhile: the late picture goes at once,
			// and a refit it held up goes on with the next.
			var release tea.Cmd
			if m.opts.ReleasePreview != nil {
				release = m.opts.ReleasePreview(msg.Token)
			}
			return tea.Batch(release, m.refitPictures()), true
		}
		p.token, p.id, p.cols, p.rows, p.format, p.animated = msg.Token, msg.ID, msg.Cols, msg.Rows, msg.Format, msg.Animated
		// Asked for an area the view has left meanwhile: asked again.
		return tea.Batch(m.work(false, true), m.refitPictures()), true
	case PictureErrorMsg:
		if markdownview.IsDiagramRequest(msg.Request) {
			id, cmd := m.diagramImages.Fail(msg.Request, msg.Token)
			if id != "" {
				if msg.Code != "evicted" && msg.Code != "hidden" && msg.Code != "stale" {
					m.notice = "Mermaid image could not be drawn"
				}
				return tea.Batch(cmd, m.refreshDiagram()), true
			}
			return cmd, true
		}
		if msg.Code == "evicted" {
			for key, p := range m.pics.byKey {
				if p.request == msg.Request && (p.token == "" || p.token == msg.Token) {
					delete(m.pics.byKey, key)
					return tea.Batch(m.work(false, true), m.refitPictures()), true
				}
			}
			return m.refitPictures(), true
		}
		key, p := m.pictureByRequest(msg.Request)
		if p == nil {
			// Nobody waits for it now: a refit it held up goes on.
			return m.refitPictures(), true
		}
		m.notice = "Picture unavailable: " + chatimage.Reason(msg.Code)
		if msg.Code == "busy" || msg.Code == "stale" {
			// Nothing was read: no note on the line, and Show asks again.
			delete(m.pics.byKey, key)
			return m.refitPictures(), true
		}
		p.failed = msg.Code
		return tea.Batch(m.work(false, true), m.refitPictures()), true
	}
	return nil, false
}

// releasePictures drops the occurrences gone matches, releasing shown ones.
func (m *Model) releasePictures(gone func(key string) bool) tea.Cmd {
	var cmds []tea.Cmd
	for _, key := range sortedKeys(m.pics.byKey) {
		p := m.pics.byKey[key]
		if !gone(key) {
			continue
		}
		delete(m.pics.byKey, key)
		if p.token != "" && m.opts.ReleasePreview != nil {
			cmds = append(cmds, m.opts.ReleasePreview(p.token))
		}
	}
	return tea.Batch(cmds...)
}

// keepDrawnPictures releases the pictures whose reference left the view,
// or whose group changed its number of references (ambiguous).
func (m *Model) keepDrawnPictures() tea.Cmd {
	if (m.filePicker != nil || m.opening) && m.fileChoice.action.Kind == markdownview.IntentImage &&
		m.pictureGroupTotal(m.fileChoice.action.Extra) != m.fileChoice.pictureTotal {
		m.fileChoice.pictureTotal = 0 // the original occurrence is ambiguous or gone
	}
	if len(m.pics.byKey) == 0 {
		return nil
	}
	present := map[string]bool{}
	var totals map[string]int
	if m.view != nil {
		totals = m.view.pictureTotals
		for _, row := range m.view.rows {
			for _, run := range row.Runs {
				if run.Act.Kind == markdownview.IntentImage {
					present[run.Act.Extra] = true
				}
			}
		}
	}
	return m.releasePictures(func(key string) bool {
		if totals[keyGroup(key)] != m.pics.byKey[key].total {
			return true
		}
		// An unchecked reference has no frame. Keep the token until
		// refusal or until the admitted layout can show it again.
		dest := pictureDestination(key)
		if m.view != nil && m.view.pictureChecks[dest] && m.pics.byKey[key].token != "" {
			_, admitted := m.admissions[dest]
			return m.observed[dest] && !admitted
		}
		return !present[key]
	})
}

func sortedKeys(m map[string]*picture) []string { return slices.Sorted(maps.Keys(m)) }
