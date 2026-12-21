package chatui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// Image previews: the host (the outer TUI) owns the terminal and draws
// images; chat only asks for one, then draws the placeholder cells the host
// placed the image under. One preview per pane at a time.

// PreviewCapabilityMsg is the host's current image capability.
type PreviewCapabilityMsg struct {
	Supported        bool
	Downloads        bool
	Generation       uint64
	MaxCols, MaxRows int
	Pixels           chatimage.CellPixels
}

// PreviewReadyMsg says the host transmitted the requested image under ID and
// placed it on Cols×Rows cells; Token releases it.
type PreviewReadyMsg struct {
	Request, Generation uint64
	Token               string
	ID                  uint32
	Cols, Rows          int
	Order               uint64 // host's placement order
	// Format is what the host decoded: "gif" shows its first frame, labelled;
	// Animated says the GIF has more frames.
	Format   string
	Animated bool
	Tile     *chatimage.DiagramTile
}

// PreviewErrorMsg says the host could not show the requested image.
type PreviewErrorMsg struct {
	Request uint64
	Code    string
	Token   string // an evicted placement's token
}

// PreviewShownMsg is the host telling a pane it answered hidden that it is
// visible now.
type PreviewShownMsg struct{}

// PreviewRequest asks the host for one message's artifact.
type PreviewRequest struct {
	Request, Generation uint64
	Channel, MessageID  string
	Artifact            ArtifactRef
	Target              filelink.Target
	Path                string                        // a picture the message links to, admitted in the pane's context, instead of Artifact
	Posted              *markdownview.ArtifactLocator // scope of an explicit posted-picture reference
	Chip                string
	// Cols×Rows is the area the pane can show the preview in, in cells:
	// the host fits the image inside it, keeping its aspect ratio, and
	// never enlarges it beyond its own size.
	Cols, Rows int
	Order      uint64 // previous placement's order on a refit
	// Auto marks a preview the chat asked for by itself: the host lets a
	// person's request end it.
	Auto bool
}

// imagePreview is the pane's one requested or shown preview: the image of
// one chip of one message, drawn under the line that holds the chip.
type imagePreview struct {
	key        string // the message's transcript key
	chip       int    // the chip's index among the message's previewable files
	channel    string
	request    uint64
	generation uint64
	order      uint64
	hostPlaced bool
	want       int    // the width in cells it was requested at
	wantRows   int    // the height in cells it was requested at
	token      string // empty while pending
	id         uint32
	cols, rows int
	format     string // what the host decoded; "gif" is its first frame
	animated   bool   // a GIF with more frames than the one shown
	auto       bool   // asked for by the chat itself, not a person
	file       string // notImageKey of its artifact
	target     filelink.Target
	caption    string
	posted     *postedPicture // authenticated source of a linked posted image
}

// previewArtifacts are the files a message may preview, in chip order: a
// server artifact or each published attachment, of a message with a server
// message ID.
func previewArtifacts(msg *Message) []ArtifactRef {
	if msg == nil || !chatstream.ValidArtifactID(msg.ID) {
		return nil
	}
	if msg.Artifact != nil {
		return []ArtifactRef{*msg.Artifact}
	}
	arts := make([]ArtifactRef, 0, len(msg.Attachments))
	for i := range msg.Attachments {
		arts = append(arts, msg.Attachments[i].ArtifactRef)
	}
	return arts
}

// chipAction is the button of chip k of the message with server ID id.
func chipAction(id string, k int) action {
	return action{Kind: actPreview, Value: id, Extra: strconv.Itoa(k)}
}

// previewWidth is the widest a preview may be: the message text's width, at
// most the host's widest preview.
func (m *Model) previewWidth() int {
	return max(min(m.textWidth()-frameCols, m.previewCap.MaxCols), 1)
}

// A shown image is drawn in a rounded frame: a border and a padding cell on
// each side, and a top and a bottom border (the ✕ in the top one, a GIF's
// caption in the bottom one). The layout is drawFramedPreview's alone.
const (
	frameCols = 4
	frameRows = 2
)

// previewSpace is the pane rows under the chip line a preview and its
// caption may take, before the host's own image cap: the transcript's steady
// height less one row, so the chip line stays in view with the whole image.
// A draft's extra lines or a notice do not shrink it, so typing never asks
// for the image again.
func (m *Model) previewSpace() int { return max(m.steadyBodyHeight()-1-frameRows, 1) }

// imageRowsFor is the rows chip k's image of msg may take: the pane's space
// inside the frame less the message's rows after the chip, so chip, frame
// and that text stay on screen together; at most the host's image cap. When
// those rows alone fill the space, they cannot share the pane with the chip:
// the image takes the whole space, and a person's Show puts the chip line at
// the top (showPreview), the text after it below. The
// rows after the chip are counted in the layout the shown chip has (its own
// row), whether it is shown yet or not, so the request and the fit check
// agree and a shown image is never asked for again by itself.
func (m *Model) imageRowsFor(msg *Message, k int) int {
	space, after := m.previewSpace(), m.rowsAfterChip(msg, k)
	if after >= space {
		after = 0
	}
	return max(min(space-after, m.previewCap.MaxRows), 1)
}

// rowsAfterChip is how many of msg's rows follow chip k's own row when it is
// shown, at the current text width.
func (m *Model) rowsAfterChip(msg *Message, k int) int {
	width := m.textWidth()
	body := m.body(msg, width)
	refs := chipRefs(msg)
	states := make([]chipState, len(refs))
	for j := range refs {
		states[j].shown = j == k
	}
	rows := m.chipLayout(msg, body.lines, width, messageKey(*msg), states).Rows
	n, _, hi, ok := chipSpan(msg, body.lines, k)
	if !ok {
		return 0
	}
	for i, r := range rows {
		if r.Line == n && r.End == hi {
			return len(rows) - 1 - i
		}
	}
	return 0
}

// fits reports whether shown preview p, placed on p.cols×p.rows cells for
// its request, is still what a request for a cols×rows area would place: it
// is when it fits the area and was not held smaller by an area bound that
// has since changed. An image bound only by its own size keeps its cells
// whatever the pane does.
func (p *imagePreview) fits(cols, rows int) bool {
	if p.cols > cols || p.rows > rows {
		return false
	}
	widthBound, heightBound := p.cols >= p.want, p.rows >= p.wantRows
	return (!widthBound || cols == p.want) && (!heightBound || rows == p.wantRows)
}

// canPreview reports whether a "Show image" action applies to msg now.
// The pane must also draw truecolor: a placeholder's colour is its image ID,
// and a reduced colour would leave the host filter nothing to show. It must be
// connected with sending access to the channel, so a preview the host has
// cached is never offered where a new read would be refused.
func (m *Model) canPreview(msg *Message) bool {
	return m.canShowPictures() && len(m.previewChips(msg)) > 0
}

// previewShown reports whether one of msg's previews is requested or shown.
func (m *Model) previewShown(msg *Message) bool {
	if msg == nil {
		return false
	}
	key := messageKey(*msg)
	for _, p := range m.previews {
		if p.key == key {
			return true
		}
	}
	return false
}

// previewOf is msg's preview of chip k, requested or shown, or nil.
func (m *Model) previewOf(key string, k int) *imagePreview {
	for _, p := range m.previews {
		if p.key == key && p.chip == k {
			return p
		}
	}
	return nil
}

// previewLimit is how many previews the pane shows at once.
func (m *Model) previewLimit() int { return max(m.opts.PreviewLimit, 1) }

// makePreviewRoom reserves a place for a person-opened picture. A pending
// automatic replacement has no placement to release and spends no place.
func (m *Model) makePreviewRoom() tea.Cmd {
	var oldest *imagePreview
	places := 0
	for _, p := range m.previews {
		if p.hostPlaced || p.auto && p.order == 0 {
			continue
		}
		if oldest == nil || p.order != 0 && (oldest.order == 0 || p.order < oldest.order) {
			oldest = p
		}
		places++
	}
	if places >= m.previewLimit() {
		return m.releaseOne(oldest)
	}
	return nil
}

// nextPreview is the chip the footer action shows next for msg: the first
// not shown after the last one shown; -1 hides msg's previews once no other
// can be shown.
func (m *Model) nextPreview(msg *Message) int {
	arts := previewArtifacts(msg)
	from := 0
	key := messageKey(*msg)
	for _, p := range m.previews {
		if p.key == key {
			from = max(from, p.chip+1)
		}
	}
	// After the posted files come the pictures the message links to.
	for _, k := range m.previewChips(msg) {
		if k >= from && m.canPreview(msg) && (k >= len(arts) || !m.isNotImage(arts[k])) {
			return k
		}
	}
	return -1
}

// gifCaption is an animated GIF's caption.
const gifCaption = chatimage.GIFCaption

// notImageKey names a file by its artifact ID and digest.
func notImageKey(a ArtifactRef) string { return a.ID + "/" + a.SHA256 }

func (m *Model) isNotImage(a ArtifactRef) bool { return m.notImage[notImageKey(a)] }

// isGIF says whether shown preview p is a GIF: the host's decoded format.
func (p *imagePreview) isGIF() bool { return p.format == chatimage.FormatGIF }

// imageActionLabel names what the footer action does for msg.
func (m *Model) imageActionLabel(msg *Message) string {
	chips := m.previewChips(msg)
	k, n := m.nextPreview(msg), len(chips)
	switch {
	case k < 0:
		return "Hide image"
	case n > 1:
		return fmt.Sprintf("Show image %d of %d", slices.Index(chips, k)+1, n)
	}
	return "Show image"
}

// stepPreview runs the footer action: the next image of msg, or hides
// msg's previews when none is left to show.
func (m *Model) stepPreview(msg *Message) tea.Cmd {
	if k := m.nextPreview(msg); k >= 0 {
		return m.showPreview(msg, k, false)
	}
	return m.releaseWhere(func(p *imagePreview) bool { return p.key == messageKey(*msg) })
}

// togglePreview shows the image of msg's chip k, or hides it when it is
// shown. Showing one more than the limit first releases the oldest.
func (m *Model) togglePreview(msg *Message, k int) tea.Cmd {
	if p := m.previewOf(messageKey(*msg), k); p != nil {
		return m.releaseOne(p)
	}
	return m.showPreview(msg, k, false)
}

func (m *Model) showPreview(msg *Message, k int, auto bool) tea.Cmd {
	if a, ok := markdownview.ParseArtifactLocator(m.pictureDestination(msg, k)); ok && !auto {
		return m.showPostedPicture(msg, k, a)
	}
	arts := previewArtifacts(msg)
	if dest := m.pictureDestination(msg, k); !auto && m.opts.FileSearch != nil && dest != "" {
		key, ok := m.fileMessage(messageKey(*msg))
		input := filelink.Input{Value: dest}
		if !ok || m.linksOpening || len(m.fileSearches[key][input].Matches) == 0 || !m.canPreview(msg) {
			return nil
		}
		origin := fileOpenedMsg{key: key, view: m.channelView, epoch: m.linkEpoch, destination: dest, input: input, picture: &k}
		return m.checkFile(func(ctx context.Context) fileOpenedMsg {
			result := m.opts.FileSearch.FindInputs(ctx, []filelink.Input{input})[input]
			origin.search = &result
			return origin
		})
	}
	if file, caption, ok := m.localPicture(msg, k); ok && !auto {
		if !m.canPreview(msg) {
			m.say(levelNotice, "Image previews are not available in this terminal")
			return nil
		}
		release := m.makePreviewRoom()
		request := m.requestLocalPreview(msg, k, file, caption, 0)
		m.keepChip = m.openedChip(msg, k)
		return tea.Sequence(release, request)
	}
	if k < 0 || k >= len(arts) || !m.canPreview(msg) {
		if !auto {
			m.say(levelNotice, "Image previews are not available in this terminal")
		}
		return nil
	}
	if m.isNotImage(arts[k]) {
		if !auto {
			m.say(levelInfo, oneLine(arts[k].Name)+" is not a PNG, JPEG or GIF image")
		}
		return nil
	}
	release := m.makePreviewRoom()
	// Before the host decodes it, the name is the only hint of a GIF; a
	// wrong guess is refitted when the ready reply names the format.
	request := m.requestPreview(msg, k, chipKind(arts[k]) == fileAnimation, auto, 0)
	if !auto {
		// A picture the person opened keeps its chip line in view while
		// the view follows the latest (keepOpenedChip).
		m.keepChip = m.openedChip(msg, k)
	}
	return tea.Sequence(release, request)
}

// chipAnchor is where chip k of msg starts: its display line and byte.
func (m *Model) chipAnchor(msg *Message, k int) (viewAnchor, bool) {
	lines := m.body(msg, m.textWidth()).lines
	n, lo, _, ok := chipSpan(msg, lines, k)
	if !ok && k >= len(previewArtifacts(msg)) {
		// A Markdown caption has no attachment copy range. Its preview
		// follows the caption's last row, which is the row to keep.
		var end int
		n, end, ok = m.previewChip(msg, lines, k)
		lo = max(end-1, 0)
	}
	return viewAnchor{key: messageKey(*msg), line: n, offset: lo}, ok
}

// chipRow is the transcript row holding a: the last row of its line that
// starts at or before its byte.
func chipRow(rows []transcriptRow, a viewAnchor) int {
	at := -1
	for i, row := range rows {
		if row.key == a.key && row.line == a.line && row.offset <= a.offset {
			at = i
		}
	}
	return at
}

// openedChipOnScreen is the picture the person opened whose chip line the
// last frame showed while following the latest, if any: a pane-size change
// keeps that chip line in view (keepOpenedChip). A picture already scrolled
// away, or one the chat showed by itself, leaves the conversation in place.
func (m *Model) openedChipOnScreen() *openedChip {
	if !m.follow {
		return nil
	}
	for _, p := range m.previews {
		i := m.indexOf(p.key)
		if p.auto || i < 0 {
			continue
		}
		a, ok := m.chipAnchor(&m.messages[i], p.chip)
		if r := chipRow(m.lastTranscript, a); ok && r >= m.scroll && r < m.scroll+m.lastBodyHeight {
			return m.openedChip(&m.messages[i], p.chip)
		}
	}
	return nil
}

// openedChip names a picture the person opened, kept in view while the view
// follows the latest and no newer message has arrived (last is the newest
// message's key when it was kept).
type openedChip struct {
	key, last string
	chip      int
}

func (m *Model) openedChip(msg *Message, k int) *openedChip {
	c := &openedChip{key: messageKey(*msg), chip: k}
	if n := len(m.messages); n > 0 {
		c.last = messageKey(m.messages[n-1])
	}
	return c
}

// keepOpenedChip runs on each placed frame: while the view follows the
// latest and the picture the person opened (at Show, or on screen before a
// pane-size change) would leave the screen without a newer message, its chip
// line goes to the top, as if the person had scrolled to it. It lets go once
// the reader scrolls, a newer message arrives, the channel changes or the
// picture is hidden.
func (m *Model) keepOpenedChip(transcript []transcriptRow, bodyHeight int) {
	c := m.keepChip
	if c == nil {
		return
	}
	i := m.indexOf(c.key)
	last := ""
	if n := len(m.messages); n > 0 {
		last = messageKey(m.messages[n-1])
	}
	if !m.follow || i < 0 || last != c.last {
		m.keepChip = nil
		return
	}
	if m.previewOf(c.key, c.chip) == nil {
		// A posted picture may still be resolving the publication from
		// the original click. Keep its anchor without moving the view.
		p := m.postedPictures.lookup
		if p == nil || p.origin != m.name || p.key != c.key || p.chip != c.chip {
			m.keepChip = nil
		}
		return
	}
	a, ok := m.chipAnchor(&m.messages[i], c.chip)
	if r := chipRow(transcript, a); !ok || r < 0 || r >= m.scroll && r < m.scroll+bodyHeight {
		return
	}
	m.keepChip = nil
	m.follow, m.picked, m.anchor = false, false, &a
	m.diagrams.moves++
	m.place(transcript, bodyHeight)
}

// requestPreview asks the host for chip k of msg at the current width, with
// room for the frame (and a GIF's caption in its border).
func (m *Model) requestPreview(msg *Message, k int, gif, auto bool, order uint64) tea.Cmd {
	arts := previewArtifacts(msg)
	if k >= len(arts) {
		// A picture chip (pictures.go), asked again by a resize.
		if file, caption, ok := m.localPicture(msg, k); ok && !auto {
			return m.requestLocalPreview(msg, k, file, caption, order)
		}
		return nil
	}
	return m.requestArtifactPreview(msg, k, arts[k], auto, nil, order)
}

// requestArtifactPreview places the image under msg, while a linked image's
// read names the verified publication in its original channel.
func (m *Model) requestArtifactPreview(msg *Message, k int, art ArtifactRef, auto bool, posted *postedPicture, order uint64) tea.Cmd {
	m.previewSeq++
	p := &imagePreview{key: messageKey(*msg), chip: k, channel: msg.Channel, request: m.previewSeq,
		generation: m.previewCap.Generation, want: m.previewWidth(), wantRows: m.imageRowsFor(msg, k), auto: auto, file: notImageKey(art), posted: posted, order: order}
	m.previews = append(m.previews, p)
	m.touch()
	req := PreviewRequest{Request: p.request, Generation: p.generation, Channel: msg.Channel, MessageID: msg.ID,
		Artifact: art, Chip: artifactLabel(&art), Cols: p.want, Rows: p.wantRows, Auto: auto, Order: order}
	if posted != nil {
		req.Channel, req.MessageID, req.Posted = posted.channel, posted.locator.Message, &posted.locator
	} else {
		m.markAutoTried(p.file) // once per file: never shown by itself again here
	}
	return m.opts.PreviewImage(req)
}

// requestLocalPreview asks the host for picture chip k of msg, the admitted
// file at path.
func (m *Model) requestLocalPreview(msg *Message, k int, target filelink.Target, caption string, order uint64) tea.Cmd {
	m.previewSeq++
	p := &imagePreview{key: messageKey(*msg), chip: k, channel: msg.Channel, request: m.previewSeq,
		generation: m.previewCap.Generation, want: m.previewWidth(), wantRows: m.imageRowsFor(msg, k), file: "file:" + target.Path, order: order, target: target, caption: caption}
	m.previews = append(m.previews, p)
	m.touch()
	return m.opts.PreviewImage(PreviewRequest{Request: m.previewSeq, Generation: m.previewCap.Generation, Channel: msg.Channel,
		MessageID: msg.ID, Path: target.Path, Target: target, Chip: caption, Cols: p.want, Rows: p.wantRows, Order: order})
}

// resizePreview refits one shown preview at a time. The hosts share one
// reader, so a pending request finishes before the next fit check starts.
func (m *Model) resizePreview() tea.Cmd {
	if m.opts.PreviewImage == nil || m.previewRefit != 0 ||
		slices.ContainsFunc(m.previews, func(p *imagePreview) bool { return p.token == "" }) {
		return nil
	}
	for _, p := range m.previews {
		i := m.indexOf(p.key)
		if i < 0 || !m.canPreview(&m.messages[i]) {
			continue
		}
		if p.fits(m.previewWidth(), m.imageRowsFor(&m.messages[i], p.chip)) {
			continue
		}
		release := m.releaseOne(p)
		before := m.previewSeq
		var request tea.Cmd
		if p.target.Path != "" {
			request = m.requestLocalPreview(&m.messages[i], p.chip, p.target, p.caption, p.order)
		} else if p.posted != nil {
			request = m.requestArtifactPreview(&m.messages[i], p.chip, p.posted.artifact, false, p.posted, p.order)
		} else {
			request = m.requestPreview(&m.messages[i], p.chip, p.isGIF(), p.auto, p.order)
		}
		if m.previewSeq != before {
			m.previewRefit = m.previewSeq
		}
		return tea.Sequence(release, request)
	}
	return nil
}

func (m *Model) forgetPreview(p *imagePreview) bool {
	i := slices.Index(m.previews, p)
	if i < 0 {
		return false
	}
	m.previews = slices.Delete(m.previews, i, i+1)
	m.touch()
	return true
}

// releaseOne collapses preview p and tells the host to free its image.
func (m *Model) releaseOne(p *imagePreview) tea.Cmd {
	if !m.forgetPreview(p) || p.token == "" || m.opts.ReleasePreview == nil {
		return nil
	}
	return m.opts.ReleasePreview(p.token)
}

// releaseWhere releases every preview that match reports.
func (m *Model) releaseWhere(match func(*imagePreview) bool) tea.Cmd {
	var cmds []tea.Cmd
	for _, p := range slices.Clone(m.previews) {
		if match(p) {
			cmds = append(cmds, m.releaseOne(p))
		}
	}
	return tea.Batch(cmds...)
}

// releasePreview releases every preview (a lost connection, colour or
// capability).
func (m *Model) releasePreview() tea.Cmd {
	return m.releaseWhere(func(*imagePreview) bool { return true })
}

func (m *Model) markAutoTried(file string) {
	if m.autoTried == nil {
		m.autoTried = map[string]bool{}
	}
	m.autoTried[file] = true
}

func (m *Model) previewByRequest(request uint64) *imagePreview {
	for _, p := range m.previews {
		if p.request == request {
			return p
		}
	}
	return nil
}

// previewUpdate handles the host's capability and replies. For a message the
// rest of the model also needs it returns handled false, with any command to
// run as well.
func (m *Model) previewUpdate(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	// Observed, not consumed: the rest of the model sees these too. A
	// reduced colour profile, a lost connection or lost membership of the
	// image's channel collapses the preview to its chip.
	case tea.ColorProfileMsg:
		m.trueColor = msg.Profile == colorprofile.TrueColor
		if !m.trueColor {
			return m.releasePreview(), false
		}
		return nil, false
	case ConnectionMsg:
		if !msg.Connected {
			return m.releasePreview(), false
		}
		return nil, false
	case PreviewShownMsg:
		// The host said the pane is shown again after answering hidden:
		// the newest image in view may be asked for now.
		if m.autoWaitShown {
			m.autoWaitShown = false
			m.touch()
		}
		return nil, true
	case MembershipMsg:
		if msg.State != "joined" {
			return m.releaseWhere(func(p *imagePreview) bool { return strings.EqualFold(msg.Channel, p.channel) }), false
		}
		return nil, false
	case DownloadResultMsg:
		if msg.Err != nil {
			m.say(levelWarn, msg.Err.Error())
		} else {
			m.say(levelInfo, msg.Text)
		}
		return nil, true
	case PreviewCapabilityMsg:
		if msg.Supported && m.opts.PreviewsRefused != "" && !m.refusalSaid {
			// Previews are off by a refused setting: said once, plainly.
			m.refusalSaid = true
			m.say(levelWarn, "Image previews are off: "+m.opts.PreviewsRefused)
		}
		changed := msg.Generation != m.previewCap.Generation || !msg.Supported
		if msg.Supported != m.previewCap.Supported || msg.Downloads != m.previewCap.Downloads {
			m.touch() // chips gain or lose their Show button on the next frame
		}
		m.previewCap = msg
		if changed {
			return m.releaseWhere(func(p *imagePreview) bool { return p.generation != msg.Generation }), true
		}
		return nil, true
	case PreviewReadyMsg:
		if msg.Request == m.previewRefit {
			m.previewRefit = 0
		}
		p := m.previewByRequest(msg.Request)
		if p == nil || p.token != "" || msg.Generation != p.generation {
			// A stale or unknown result: free it at once.
			if m.opts.ReleasePreview != nil && msg.Token != "" {
				return m.opts.ReleasePreview(msg.Token), true
			}
			return nil, true
		}
		refit := p.order != 0
		p.token, p.id, p.cols, p.rows, p.format, p.animated = msg.Token, msg.ID, msg.Cols, msg.Rows, msg.Format, msg.Animated
		if msg.Order != 0 {
			p.order = msg.Order
			p.hostPlaced = true
		}
		if p.order == 0 {
			p.order = m.previewOrder + 1
		}
		m.previewOrder = max(m.previewOrder, p.order)
		slices.SortStableFunc(m.previews, func(a, b *imagePreview) int {
			switch {
			case a.order == 0 && b.order != 0:
				return 1
			case a.order != 0 && b.order == 0:
				return -1
			}
			return cmp.Compare(a.order, b.order)
		})
		m.touch()
		if p.hostPlaced {
			return nil, true // host eviction names the displaced placement
		}
		var oldest *imagePreview
		shown := 0
		for _, other := range m.previews {
			if other.token == "" {
				continue
			}
			shown++
			// A fresh Ready can arrive after its own placement was
			// evicted. A refit already had its order before this read.
			if oldest == nil && (!refit || other != p) {
				oldest = other
			}
		}
		if shown > m.previewLimit() {
			return m.releaseOne(oldest), true
		}
		// The name guessed the format: Update's resizePreview refits once
		// if the decoded one leaves a different number of rows (a GIF under
		// another name, or a PNG named .gif).
		return nil, true
	case PreviewErrorMsg:
		if msg.Request == m.previewRefit {
			m.previewRefit = 0
		}
		p := m.previewByRequest(msg.Request)
		if p == nil {
			return nil, true
		}
		if msg.Code == "evicted" {
			if p.token == "" || p.token == msg.Token {
				m.forgetPreview(p)
			}
			return nil, true
		}
		if p.token != "" {
			return nil, true
		}
		if p.posted != nil {
			m.previews = slices.DeleteFunc(m.previews, func(q *imagePreview) bool { return q == p })
			switch msg.Code {
			case "busy", "hidden", "stale", "unsupported":
				m.touch()
				m.say(levelWarn, "Image preview unavailable: "+previewReason(msg.Code))
			default:
				m.failPostedPicture(p.key, p.chip, p.posted.locator)
			}
			return nil, true
		}
		if msg.Code == "not_png" {
			// The host decoded the verified bytes and refused them: this file
			// is no image, so it offers no preview again here. Other
			// failures (a read, a busy host) stay retryable by a click.
			if m.notImage == nil {
				m.notImage = map[string]bool{}
			}
			m.notImage[p.file] = true
		}
		m.previews = slices.DeleteFunc(m.previews, func(q *imagePreview) bool { return q == p })
		m.touch()
		if p.auto {
			switch msg.Code {
			case "hidden":
				// Not asked, as far as the person can tell: asked again when
				// the host says the pane is shown.
				delete(m.autoTried, p.file)
				m.autoWaitShown = true
				return nil, true
			case "busy":
				// Not asked either: again at the chat's next change (never at
				// once, so a busy host is not asked in a loop).
				delete(m.autoTried, p.file)
				m.autoLooked = m.autoLook()
				return nil, true
			}
			// What the chat did by itself fails quietly: the chip says why,
			// nothing in the status line, and it is not asked again.
			if msg.Code != "not_png" {
				if m.autoFailed == nil {
					m.autoFailed = map[string]string{}
				}
				m.autoFailed[p.file] = chipFailure(msg.Code)
			}
			return nil, true
		}
		delete(m.autoFailed, p.file)
		m.say(levelWarn, "Image preview unavailable: "+previewReason(msg.Code))
		return nil, true
	}
	return nil, false
}

// chipFailure is the chip's short word for an automatic preview that failed.
func chipFailure(code string) string {
	switch code {
	case "too_large":
		return "too large to preview"
	case "denied":
		return "not readable"
	}
	return "no preview"
}

func previewReason(code string) string { return chatimage.Reason(code) }

// previewChip is where the chip of msg's shown preview ends: its display
// line and the byte offset after its label in that line. ok is false when no
// line holds its button (a literal chip in a table): the preview then
// follows the text.
func (m *Model) previewChip(msg *Message, lines []displayLine, k int) (line, end int, ok bool) {
	want := chipAction(msg.ID, k)
	for n, dl := range lines {
		for _, piece := range dl.Pieces {
			if piece.Act == want {
				line, end, ok = n, piece.End, true
			}
		}
		if ok {
			return line, end, true
		}
	}
	return 0, 0, false
}

// previewRow is the index in rows of the displayed row the preview follows:
// the row holding the end of its chip (the chip's last row when it wraps),
// or the last row when no row holds it.
func (m *Model) previewRow(msg *Message, lines []displayLine, rows []bodyRow, k int) int {
	if line, end, ok := m.previewChip(msg, lines, k); ok {
		for n, br := range rows {
			if br.Line == line && br.Start < end && end <= br.End {
				return n
			}
		}
	}
	return len(rows) - 1
}

// previewStride separates the transcript line numbers of one message's
// previews: chip k's rows start at linePreview + k*previewStride (after the
// body's lines), so a row says which preview it belongs to.
const previewStride = chatimage.MaxPreviewCells + 4

// previewOfRow is the chip whose preview row is row, given the message's
// body line count.
func previewOfRow(row transcriptRow, bodyLines int) int {
	return max(row.line-linePreview-bodyLines, 0) / previewStride
}

// shownPreviews are msg's previews with an image, in chip order.
func (m *Model) shownPreviews(key string) []*imagePreview {
	var out []*imagePreview
	for _, p := range m.previews {
		if p.key == key && p.token != "" {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b *imagePreview) int { return a.chip - b.chip })
	return out
}

// previewRows are msg's shown preview p in its frame: a top border with ✕,
// the placeholder rows (each cell is U+10EEEE with its row and column marks,
// drawn in the image ID's colour, so the host's image appears exactly there)
// between side borders, and a bottom border with a GIF's caption.
func (m *Model) previewRows(msg *Message, key string, line int, indent []run, p *imagePreview) []transcriptRow {
	if p == nil || p.token == "" || p.key != key {
		return nil
	}
	return m.drawFramedPreview(msg, key, line+linePreview+p.chip*previewStride, indent, p)
}

// drawFramedPreview is the frame's whole layout (leogr's P2, round 4).
func (m *Model) drawFramedPreview(msg *Message, key string, base int, indent []run, p *imagePreview) []transcriptRow {
	t, wm := m.theme, m.widthMethod
	border := spaceview.Style{FG: t.Frame}
	act := chipAction(msg.ID, p.chip) // ✕ hides the picture
	caption := ""
	if p.isGIF() {
		// An animated GIF shows its first frame and says so, widening the
		// frame for it where the text column allows; a narrower pane or a
		// one-frame GIF says GIF.
		caption = "GIF"
		if p.animated && wm.StringWidth(gifCaption)+2+frameCols <= m.textWidth() {
			caption = gifCaption
		}
	}
	cells := spaceview.Style{FG: spaceview.RGB(uint8(p.id>>16), uint8(p.id>>8), uint8(p.id))}
	var rows []transcriptRow
	for n, segments := range chatimage.FramedRows(p.cols, p.rows, caption, wm.StringWidth(caption)) {
		runs := slicesCloneRuns(indent)
		for _, seg := range segments {
			switch seg.Kind {
			case chatimage.SegmentClose:
				runs = append(runs, run{Text: seg.Text, Style: spaceview.Style{FG: t.Label, Bold: true}, Act: act})
			case chatimage.SegmentCells:
				runs = append(runs, deco(seg.Text, cells))
			case chatimage.SegmentCaption:
				runs = append(runs, deco(seg.Text, spaceview.Style{FG: t.Dim}))
			default:
				runs = append(runs, deco(seg.Text, border))
			}
		}
		rows = append(rows, transcriptRow{key: key, line: base + n, kind: rowDecor, runs: runs})
	}
	return rows
}

// File chips are placed after Markdown parsing, so a file name shows
// literally and only the generated chip carries an action: chipText puts one
// token per chip into the text, each a private-use rune the message does not
// contain, and placeChips replaces each token with its literal label.

// chipText is the text the body parses: the message with each file chip as
// its token, and the chips' labels in token order. A message without chips
// keeps its text.
func chipText(msg *Message) (string, []rune, []string) {
	refs := chipRefs(msg)
	if refs == nil {
		return msg.Text, nil, nil
	}
	labels := make([]string, len(refs))
	for i := range refs {
		labels[i] = artifactLabel(&refs[i])
	}
	tokens := make([]rune, 0, len(labels))
	for r := rune(0x100000); len(tokens) < len(labels) && r <= 0x10fffd; r++ {
		if r != kitty.Placeholder && !strings.ContainsRune(msg.Text, r) {
			tokens = append(tokens, r)
		}
	}
	if msg.Artifact != nil {
		return string(tokens[0]), tokens, labels
	}
	return attachmentTextWith(msg, func(i int, _ *AttachmentRef) string { return string(tokens[i]) }), tokens, labels
}

// chipRefs are a message's file chips in token order, or nil.
func chipRefs(msg *Message) []ArtifactRef {
	switch {
	case msg.Artifact != nil:
		return []ArtifactRef{*msg.Artifact}
	case len(msg.Attachments) > 0 && attachmentText(msg) != msg.Text:
		out := make([]ArtifactRef, len(msg.Attachments))
		for i := range msg.Attachments {
			out[i] = msg.Attachments[i].ArtifactRef
		}
		return out
	}
	return nil
}

// placeChips replaces each token with its styled chip (chipParts): the
// token's own place holds the type mark and the other pieces follow it. Each
// chip's name toggles its own preview of the message with server ID
// previewID, when set and show, and image chips add a Show button. Each chip
// is one copy range that yields its label. A refused chip (the host found
// no image in its bytes) is a plain file chip. A token in a table, or one not
// seen exactly once, reports false: the caller then shows the chips as plain
// text.
func placeChips(lines []displayLine, tokens []rune, refs []ArtifactRef, labels []string, previewID string, show, save bool, states []chipState, t spaceview.Theme, wm ansi.Method, maxW int) ([]displayLine, bool) {
	index := map[rune]int{}
	for k, r := range tokens {
		index[r] = k
	}
	seen := make([]int, len(tokens))
	replacements := make([][]markdownview.Replacement, len(lines))
	copies := make([][]string, len(lines))
	for n, dl := range lines {
		for at, r := range dl.Text {
			k, ok := index[r]
			if !ok {
				continue
			}
			if dl.Table != nil {
				return nil, false
			}
			seen[k]++
			end := at + utf8.RuneLen(r)
			// Every piece passes the same placeholder filter as message text.
			var st chipState
			if k < len(states) {
				st = states[k]
			}
			for j, part := range chipParts(t, wm, refs[k], previewID, k, show, st, maxW, save) {
				replacement := markdownview.Replacement{Start: at, End: at, Text: chatimage.NeutralizeText(part.text), Style: part.style, Act: part.act}
				copied := ""
				if j == 0 { // the token's own place: copy keeps the plain label
					replacement.End = end
					copied = chatimage.NeutralizeText(labels[k])
				} else {
					replacement.Start = end
				}
				replacement.End = max(replacement.End, replacement.Start)
				replacements[n] = append(replacements[n], replacement)
				copies[n] = append(copies[n], copied)
			}
		}
	}
	for _, c := range seen {
		if c != 1 {
			return nil, false
		}
	}
	// Replacements take whole pieces: cut each piece at its tokens' edges.
	for n := range lines {
		for _, r := range replacements[n] {
			lines[n].Pieces = cutPieces(lines[n].Pieces, r.Start)
			lines[n].Pieces = cutPieces(lines[n].Pieces, r.End)
		}
	}
	out := markdownview.ApplyReplacements(lines, replacements)
	// One chip is one copy range: its pieces keep their own click targets,
	// but a selection anywhere on it copies the plain label once.
	for n := range out {
		var merged []markdownview.TextSub
		for j := 0; j < len(out[n].Subs); {
			sub := out[n].Subs[j]
			sub.Copy = copies[n][j]
			k := j + 1
			for ; k < len(out[n].Subs) && copies[n][k] == "" && out[n].Subs[k].Start == sub.End; k++ {
				sub.End = out[n].Subs[k].End
			}
			merged = append(merged, sub)
			j = k
		}
		out[n].Subs = merged
	}
	return out, true
}

// cutPieces splits the piece spanning at, if any, into two at at.
func cutPieces(pieces []piece, at int) []piece {
	for i, p := range pieces {
		if p.Start < at && at < p.End {
			left, right := p, p
			left.End, right.Start = at, at
			return append(pieces[:i:i], append([]piece{left, right}, pieces[i+1:]...)...)
		}
	}
	return pieces
}

// literalChipLines renders a message whose chips cannot be placed (a chip in
// a table, whose column widths are fixed when parsed). Each chip enters the
// parsed text as a run of its token as wide as its label, so the table is
// laid out for the label; the run is then swapped for the literal label in
// its line, shifting only later byte offsets. No Markdown sees the file name
// and nothing is renamed. Such chips carry no action; the footer action
// still applies. It reports false if a run is not seen exactly once.
func literalChipLines(msg *Message, tokens []rune, labels []string, parse func(text, source string) []displayLine, wm ansi.Method) ([]displayLine, bool) {
	shown := make([]string, len(labels))
	runs := make([]string, len(labels))
	for k := range labels {
		shown[k] = chatimage.NeutralizeText(labels[k])
		runs[k] = strings.Repeat(string(tokens[k]), max(wm.StringWidth(shown[k]), 1))
	}
	text := runs[0]
	if msg.Artifact == nil {
		text = attachmentTextWith(msg, func(i int, _ *AttachmentRef) string { return runs[i] })
	}
	// Command fences are decided on this widened text, so their places
	// move with the widened tokens.
	lines := parse(chatimage.NeutralizeText(text), text)
	seen := make([]int, len(labels))
	for n := range lines {
		for k := range runs {
			for {
				s := strings.Index(lines[n].Text, runs[k])
				if s < 0 {
					break
				}
				seen[k]++
				lines[n] = swapText(lines[n], s, s+len(runs[k]), shown[k])
			}
		}
	}
	for _, c := range seen {
		if c != 1 {
			return nil, false
		}
	}
	return lines, true
}

// swapText replaces dl.Text[s:e] with text, moving pieces and cells after it
// and stretching those around it.
func swapText(dl displayLine, s, e int, text string) displayLine {
	delta := len(text) - (e - s)
	start := func(p int) int {
		switch {
		case p < s:
			return p
		case p >= e:
			return p + delta
		}
		return s
	}
	end := func(p int) int {
		switch {
		case p <= s:
			return p
		case p >= e:
			return p + delta
		}
		return s + len(text)
	}
	dl.Text = dl.Text[:s] + text + dl.Text[e:]
	var pieces []piece
	for _, p := range dl.Pieces {
		p.Start, p.End = start(p.Start), end(p.End)
		if p.End > p.Start && (len(pieces) == 0 || pieces[len(pieces)-1].Start != p.Start || pieces[len(pieces)-1].End != p.End) {
			pieces = append(pieces, p)
		}
	}
	dl.Pieces = pieces
	cells := make([][2]int, len(dl.Cells))
	for c, r := range dl.Cells {
		cells[c] = [2]int{start(r[0]), end(r[1])}
	}
	if dl.Cells != nil {
		dl.Cells = cells
	}
	return dl
}

// autoBatch is what the newest image message shows by itself: the image
// chips of that message that were in view when it became the newest image
// message, newest first, at most the preview limit, each attachment once.
// They are kept by position, so a tall picture that pushes the others out of
// view does not drop them; a chip that was off screen then stays manual.
type autoBatch struct {
	key, channel string
	chips        []int
}

// autoPreview shows the newest image message's pictures by itself, once per
// file in this view, one request at a time: the autoBatch, recorded when
// its message appears (even while a request is out) and asked from its last
// picture to its first. In view means on the frame about to be drawn
// while the person reads the latest messages (following, no window or Your
// call view over them): someone reading older messages gets no automatic
// preview and no rows move under them, and leaving the latest messages ends
// the batch. Never a ≡ chip, a refused file, a file the person hid or one
// already asked for. A newer image message ends the older batch: an answer
// already on its way still opens, and the older message's other pictures keep
// Show; no new automatic request is made for an older message. At the limit,
// a successful arrival replaces the oldest shown preview. The host refuses it
// from a chat in a background tab.
func (m *Model) autoPreview() tea.Cmd {
	if b := m.autoBatch; b != nil && (!m.follow || m.cur == nil || !strings.EqualFold(b.channel, m.cur.name)) {
		// Leaving the latest messages, or another channel, ends the batch
		// before anything else is looked at.
		m.endAutoBatch()
	}
	if m.opts.PreviewImage == nil || !m.previewCap.Supported || !m.trueColor || m.source ||
		!m.follow || m.cur.win != nil || m.yourCall != nil || m.overlay != nil || m.linkPrompt != nil ||
		m.autoWaitShown || len(m.lastTranscript) == 0 {
		// A window, prompt or other view over the messages hides them; a
		// pane the host said is hidden waits until the host says shown.
		return nil
	}
	// The frame about to be drawn, not the last one: a message that just
	// arrived is in view now. Built again only when something changed.
	if look := m.autoLook(); look == m.autoLooked {
		return nil
	} else {
		m.autoLooked = look
	}
	rows := m.built.rows
	if tw := m.transcriptWidth(); m.built.generation != m.generation || m.built.width != tw {
		rows = m.transcript(tw)
	}
	top := max(len(rows)-m.lastBodyHeight, 0)
	b := m.autoBatch
	if b != nil && (m.indexOf(b.key) < 0 || !slices.ContainsFunc(rows[top:], func(r transcriptRow) bool { return r.key == b.key })) {
		// The message is gone, or none of its rows is in view any more:
		// what was shown stays, the rest stays manual.
		m.endAutoBatch()
		b = nil
	}
	key, chips := m.newestImageChips(rows, top)
	if key != "" && !m.autoEnded[key] && (b == nil || m.indexOf(key) > m.indexOf(b.key)) {
		// A newer image message in view: its pictures in view now, at most
		// the limit. An older one never starts a batch over a newer one.
		m.endAutoBatch()
		b = &autoBatch{key: key, channel: m.cur.name, chips: chips[:min(len(chips), m.previewLimit())]}
	}
	m.autoBatch = b
	// One automatic request at a time, limited here and not before: a
	// newer image message's pictures in view are recorded when it arrives,
	// also while an older one's answer is on its way, so the pane changing
	// before that answer changes nothing (each answer touches the view, so
	// the next pass asks).
	if b == nil || slices.ContainsFunc(m.previews, func(p *imagePreview) bool { return p.auto && p.token == "" }) {
		return nil
	}
	for _, k := range b.chips {
		switch cmd, state := m.autoChip(b.key, k); state {
		case autoAsked:
			return cmd
		case autoWait:
			return nil
		}
	}
	return nil
}

// endAutoBatch ends the current batch: its message never starts another
// one in this view, so its pictures not yet asked for keep Show (it opens
// them) and coming back to the message starts nothing.
func (m *Model) endAutoBatch() {
	if b := m.autoBatch; b != nil {
		if m.autoEnded == nil {
			m.autoEnded = map[string]bool{}
		}
		m.autoEnded[b.key] = true
	}
	m.autoBatch = nil
}

// answersAutomatic reports a host answer to a request the chat made by
// itself.
func (m *Model) answersAutomatic(msg tea.Msg) bool {
	var request uint64
	switch msg := msg.(type) {
	case PreviewReadyMsg:
		request = msg.Request
	case PreviewErrorMsg:
		request = msg.Request
	default:
		return false
	}
	return slices.ContainsFunc(m.previews, func(p *imagePreview) bool { return p.request == request && p.auto })
}

// newestImageChips is the newest message with an image chip in rows from
// top down, and its image chips there: attachment indexes, newest first,
// each attachment once however many runs (name, Show) carry it.
func (m *Model) newestImageChips(rows []transcriptRow, top int) (string, []int) {
	var key string
	var chips []int
	for i := len(rows) - 1; i >= top; i-- {
		row := rows[i]
		if key != "" && row.key != key {
			break // the message's rows end here; an older message is next
		}
		if row.kind != rowBody {
			continue
		}
		for j := len(row.runs) - 1; j >= 0; j-- {
			act := row.runs[j].Act
			if act.Kind != actPreview || key != "" && row.key != key {
				continue
			}
			k, ok := m.imageChip(row.key, act)
			if !ok || slices.Contains(chips, k) {
				continue
			}
			key = row.key
			chips = append(chips, k)
		}
	}
	return key, chips
}

// imageChip is the attachment index of an image chip act of the message key.
func (m *Model) imageChip(key string, act action) (int, bool) {
	k, err := strconv.Atoi(act.Extra)
	i := m.indexOf(key)
	if err != nil || i < 0 {
		return 0, false
	}
	msg := &m.messages[i]
	arts := previewArtifacts(msg)
	if k < 0 || k >= len(arts) || msg.ID != act.Value || chipKind(arts[k]) == fileOther || m.isNotImage(arts[k]) {
		return 0, false
	}
	return k, true
}

// autoLook is what auto-show last looked at: the model's state and the
// pane's size; anything else is a change worth another look.
func (m *Model) autoLook() [3]uint64 {
	return [3]uint64{m.generation, uint64(m.transcriptWidth()), uint64(m.lastBodyHeight)}
}

type autoState int

const (
	autoDone  autoState = iota // shown, asked, hidden, refused or no longer an image
	autoWait                   // every place in use and one still pending
	autoAsked                  // asked now
)

// autoChip asks for picture k of the message key by itself, when it may.
func (m *Model) autoChip(key string, k int) (tea.Cmd, autoState) {
	i := m.indexOf(key)
	if i < 0 {
		return nil, autoDone
	}
	msg := &m.messages[i]
	arts := previewArtifacts(msg)
	if k < 0 || k >= len(arts) || chipKind(arts[k]) == fileOther || m.isNotImage(arts[k]) {
		return nil, autoDone
	}
	if !m.canPreview(msg) || m.autoTried[notImageKey(arts[k])] || m.previewOf(key, k) != nil {
		return nil, autoDone
	}
	// With every place in use, wait for pending work to settle so the
	// ready path can replace the oldest shown preview. The host also keeps
	// its placements bounded and evicts on success.
	if len(m.previews) >= m.previewLimit() && slices.ContainsFunc(m.previews, func(p *imagePreview) bool { return p.token == "" }) {
		return nil, autoWait
	}
	m.markAutoTried(notImageKey(arts[k]))
	return m.requestPreview(msg, k, chipKind(arts[k]) == fileAnimation, true, 0), autoAsked
}
