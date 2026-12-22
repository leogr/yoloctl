package chatui

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/linkview"
	"github.com/leogr/yoloctl/internal/markdownview"
)

type linkCacheKey struct{ channel, key, text string }
type linkAdmissionMsg struct {
	key          linkCacheKey
	view         *channelView
	admissions   filelink.Admissions
	epoch        uint64
	destinations []string
	searches     map[filelink.Input]filelink.SearchResult
}
type fileOpenedMsg struct {
	key         linkCacheKey
	view        *channelView
	target      filelink.Target
	err         error
	epoch       uint64
	destination string
	input       filelink.Input
	search      *filelink.SearchResult
	unavailable bool
	picture     *int
}

type fileOpenFinished struct {
	origin fileOpenedMsg
	result tea.Msg
}

type linkRefresh struct {
	key   linkCacheKey
	input filelink.Input
}
type linkJobs struct {
	mu     sync.Mutex
	closed bool
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func (j *linkJobs) run(fn func(context.Context) tea.Msg) tea.Msg {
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
func (m *Model) CloseLinks() {
	m.cancelDiagram()
	if m.linkJobs == nil {
		return
	}
	j := m.linkJobs
	j.mu.Lock()
	j.closed = true
	j.cancel()
	j.mu.Unlock()
	j.wg.Wait()
}
func (m *Model) defaultLinkPolicy(key linkCacheKey) markdownview.LinkPolicy {
	if m.opts.Navigation == nil && !m.opts.LinkActions {
		return nil
	}
	a := m.fileLinks[key]
	return linkview.Policy(a, key.text)
}
func (m *Model) linkPolicy(key, text string) markdownview.LinkPolicy {
	return m.linkPolicyFor(linkCacheKey{m.name, key, text})
}

func (m *Model) linkPolicyFor(key linkCacheKey) markdownview.LinkPolicy {
	policy := m.searchPolicy(key, false)
	if policy == nil {
		return nil
	}
	return messageLinks(policy)
}

func (m *Model) showLinkPolicy(key, text string) markdownview.LinkPolicy {
	return m.searchPolicy(linkCacheKey{m.name, key, text}, true)
}

func (m *Model) searchPolicy(key linkCacheKey, literal bool) markdownview.LinkPolicy {
	if m.opts.FileSearch == nil {
		return m.defaultLinkPolicy(key)
	}
	a := filelink.Admissions{}
	for dest, result := range m.fileSearches[key] {
		if dest.Literal == literal && len(result.Matches) > 0 {
			a[dest.Value] = result.Matches[0]
		}
	}
	if literal {
		return linkview.LiteralPolicy(a)
	}
	return linkview.Policy(a, key.text)
}

// messageLinks admits a canonical message reference as a Chat action. The
// existing policy still rejects destinations derived from raw control bytes.
func messageLinks(policy markdownview.LinkPolicy) markdownview.LinkPolicy {
	return func(destination string) action {
		act := policy(destination)
		if act.Value != "" {
			if id, ok := refID(destination); ok {
				return action{Kind: actRef, Value: id}
			}
		}
		return act
	}
}

func (m *Model) settleFileLinks() tea.Cmd {
	if m.opts.Navigation == nil || m.linksBusy || m.source || m.layout.transcriptWidth == 0 || m.lastBodyHeight == 0 {
		return nil
	}
	rows := m.buildTranscript(m.layout.transcriptWidth)
	m.place(rows, m.lastBodyHeight)
	visible := map[string][]filelink.Input{}
	seen := map[string]map[filelink.Input]bool{}
	for _, r := range rows[min(m.scroll, len(rows)):min(m.scroll+m.lastBodyHeight, len(rows))] {
		for _, run := range r.runs {
			a := run.Act
			if a.Kind != markdownview.IntentNone || a.Value == "" {
				continue
			}
			input := fileInput(a)
			if seen[r.key] == nil {
				seen[r.key] = map[filelink.Input]bool{}
			}
			if !seen[r.key][input] {
				seen[r.key][input] = true
				visible[r.key] = append(visible[r.key], input)
			}
		}
	}
	for i := range m.messages {
		msg := &m.messages[i]
		key := linkCacheKey{m.name, messageKey(*msg), msg.Text}
		if msg.Artifact != nil {
			continue
		}
		var defaults []string
		var search []filelink.Input
		for _, input := range visible[key.key] {
			if m.opts.FileSearch != nil {
				_, observed := m.fileSearches[key][input]
				refresh := m.refreshFile
				if !observed || refresh != nil && refresh.key == key && refresh.input == input {
					if refresh != nil && refresh.key == key && refresh.input == input {
						m.refreshFile = nil
					}
					search = append(search, input)
				}
			} else if !m.linksObserved[key][input.Value] {
				defaults = append(defaults, input.Value)
			}
			if len(defaults)+len(search) >= filelink.MaxTargets {
				break
			}
		}
		if len(defaults)+len(search) == 0 {
			continue
		}
		if len(m.fileLinks) >= maxMessages*2 || len(m.fileSearches) >= maxMessages*2 {
			m.clearFileAdmissions()
		}
		m.linksBusy = true
		view, epoch := m.channelView, m.linkEpoch
		return func() tea.Msg {
			return m.linkJobs.run(func(ctx context.Context) tea.Msg {
				result := linkAdmissionMsg{key: key, view: view, epoch: epoch, destinations: defaults}
				if len(defaults) > 0 {
					result.admissions = m.opts.Navigation.AdmitDestinations(ctx, defaults)
				}
				if len(search) > 0 {
					result.searches = m.opts.FileSearch.FindInputs(ctx, search)
				}
				return result
			})
		}
	}
	return nil
}

func (m *Model) clearFileAdmissions() {
	m.fileLinks = map[linkCacheKey]filelink.Admissions{}
	m.linksObserved = map[linkCacheKey]map[string]bool{}
	m.fileSearches = map[linkCacheKey]map[filelink.Input]filelink.SearchResult{}
	m.refreshFile = nil
	// Cached bodies can still contain active actions from the old admissions.
	// Rebuild them in retained channels too so visible links can be measured again.
	m.eachView(func() {
		m.captureAnchor()
		m.bodyCache = map[string]cachedBody{}
		m.built.rows = nil
		m.sel = nil
		m.touch()
	})
	m.drag, m.hover = dragState{}, hoverKey{}
}

func (m *Model) receiveFileLinks(msg linkAdmissionMsg) {
	m.linksBusy = false
	if !m.currentFileMessage(fileOpenedMsg{key: msg.key, view: msg.view, epoch: msg.epoch}) {
		return
	}
	layoutChanged := len(msg.admissions) > 0
	if len(msg.destinations) > 0 {
		if m.fileLinks[msg.key] == nil {
			m.fileLinks[msg.key] = filelink.Admissions{}
			m.linksObserved[msg.key] = map[string]bool{}
		}
		for _, s := range msg.destinations {
			m.linksObserved[msg.key][s] = true
		}
		for s, t := range msg.admissions {
			m.fileLinks[msg.key][s] = t
		}
	}
	for dest, result := range msg.searches {
		previous := m.fileSearches[msg.key][dest]
		layoutChanged = layoutChanged || (len(previous.Matches) > 0) != (len(result.Matches) > 0)
		m.cacheFileSearch(msg.key, dest, result)
	}
	if layoutChanged {
		m.captureAnchor()
		delete(m.bodyCache, msg.key.key)
		m.sel = nil
		m.touch()
	}
}

func (m *Model) cacheFileSearch(key linkCacheKey, dest filelink.Input, result filelink.SearchResult) {
	if m.fileSearches[key] == nil {
		m.fileSearches[key] = map[filelink.Input]filelink.SearchResult{}
	}
	m.fileSearches[key][dest] = result
}

func (m *Model) fileMessage(key string) (linkCacheKey, bool) {
	for _, msg := range m.messages {
		if messageKey(msg) == key && msg.Artifact == nil {
			return linkCacheKey{m.name, key, msg.Text}, true
		}
	}
	return linkCacheKey{}, false
}

func (m *Model) currentFileMessage(msg fileOpenedMsg) bool {
	key, ok := m.fileMessage(msg.key.key)
	return ok && key == msg.key && msg.view == m.channelView && msg.epoch == m.linkEpoch
}

func fileInput(a action) filelink.Input {
	return filelink.Input{Value: a.Value, Literal: markdownview.IsShowExtra(a.Extra)}
}

func (m *Model) fileHoverResult(h hoverKey) filelink.SearchResult {
	key, _ := m.fileMessage(h.msg)
	return m.fileSearches[key][fileInput(h.act)]
}

func (m *Model) fileSearchHint(result filelink.SearchResult) string {
	var unreadable filelink.WorkdirReadError
	switch {
	case len(result.Matches) > 0:
		return ""
	case errors.Is(result.Err, filelink.ErrSearchRootRefused):
		return filelink.ErrSearchRootRefused.Error()
	case errors.As(result.Err, &unreadable):
		return unreadable.Error()
	case result.Err != nil:
		return "Could not check the shared folders. Move the pointer away and back to retry."
	case result.Roots == nil:
		return ""
	case len(result.Roots) == 0:
		return "No shared folders to search"
	default:
		return "not found in: " + strings.Join(result.Roots, ", ")
	}
}

// stampFileAction is a local file action's Extra in the transcript: the key
// of its message, and for a command chip its hint after a NUL (message keys
// never hold one; a link's Extra is empty before it is stamped).
func stampFileAction(key, extra string) string {
	if extra == "" {
		return key
	}
	return key + "\x00" + extra
}

// chipHint splits a stamped local file action: its message key, and the
// hint of a command chip ("" for a link).
func chipHint(a action) (key, hint string) {
	key, hint, _ = strings.Cut(a.Extra, "\x00")
	return key, hint
}

const openFilesInTUI = "Open local files from the yoloctl TUI"
const refreshFileChoices = "File unavailable. Click the link again to refresh the list."

func (m *Model) openFileLink(a action) tea.Cmd {
	// A mouse release must still refer to the same message and action.
	if m.linksOpening {
		return nil
	}
	if m.opts.OpenFile == nil {
		m.say(levelWarn, openFilesInTUI)
		return nil
	}
	message, _ := chipHint(a)
	key, ok := m.fileMessage(message)
	if !ok {
		return nil
	}
	origin := fileOpenedMsg{key: key, view: m.channelView, epoch: m.linkEpoch, destination: a.Value}
	if m.opts.FileSearch != nil {
		input := fileInput(a)
		origin.input = input
		if len(m.fileSearches[key][input].Matches) == 0 {
			return nil
		}
		return m.checkFile(func(ctx context.Context) fileOpenedMsg {
			result := m.opts.FileSearch.FindInputs(ctx, []filelink.Input{input})[input]
			origin.search = &result
			return origin
		})
	}
	target, found := m.fileLinks[key][a.Value]
	if !found {
		return nil
	}
	origin.target = target
	return m.checkFile(func(ctx context.Context) fileOpenedMsg {
		origin.err = m.opts.Navigation.Check(ctx, target)
		return origin
	})
}

func (m *Model) checkFile(check func(context.Context) fileOpenedMsg) tea.Cmd {
	m.linksOpening = true
	return func() tea.Msg {
		return m.linkJobs.run(func(ctx context.Context) tea.Msg { return check(ctx) })
	}
}

func (m *Model) checkedFile(msg fileOpenedMsg) tea.Cmd {
	m.linksOpening = false
	if !m.currentFileMessage(msg) || m.overlay != nil || m.linkPrompt != nil || m.yourCall != nil || m.source {
		return nil
	}
	if msg.search != nil {
		m.captureAnchor()
		m.cacheFileSearch(msg.key, msg.input, *msg.search)
		delete(m.bodyCache, msg.key.key)
		m.touch()
		switch {
		case filelink.IsSearchRootLost(msg.search.Err):
			m.say(levelWarn, m.fileSearchHint(*msg.search))
			return nil
		case msg.search.Err != nil:
			m.say(levelWarn, msg.search.Err.Error())
			return nil
		case len(msg.search.Matches) == 0:
			m.say(levelInfo, "File unavailable. Hover over the link to retry.")
			return nil
		case m.opts.StandaloneFiles && msg.picture == nil:
			m.say(levelWarn, openFilesInTUI)
			return nil
		case len(msg.search.Matches) > 1:
			m.drag = dragState{}
			m.openOverlay(overlayState{kind: overlayFile, files: &msg, followSelection: true, fileSelectionDrawn: -1})
			return nil
		}
		msg.target = msg.search.Matches[0]
	}
	if msg.err != nil {
		if msg.unavailable {
			m.say(levelWarn, refreshFileChoices)
		} else {
			m.say(levelWarn, msg.err.Error())
		}
		return nil
	}
	if msg.picture != nil {
		i := m.indexOf(msg.key.key)
		if i < 0 || !m.canPreview(&m.messages[i]) || m.previewOf(msg.key.key, *msg.picture) != nil {
			return nil
		}
		message := &m.messages[i]
		m.keepChip = m.openedChip(message, *msg.picture)
		return tea.Sequence(m.makePreviewRoom(), m.requestLocalPreview(message, *msg.picture, msg.target, "▣ "+path.Base(msg.destination), 0))
	}
	open := m.opts.OpenFile(msg.target)
	if open == nil {
		return nil
	}
	m.linksOpening = true
	return func() tea.Msg { return fileOpenFinished{origin: msg, result: open()} }
}

func (m *Model) closeStaleFilePicker() {
	if o := m.overlay; o != nil && o.kind == overlayFile && !m.currentFileMessage(*o.files) {
		m.overlay = nil
		m.drag = dragState{}
	}
}

func (m *Model) chooseFile(index int) tea.Cmd {
	o := m.overlay
	if m.pasting || m.compact() || !slices.ContainsFunc(m.hits, func(h hit) bool { return h.area == hitOverlayRow && h.item == index }) {
		return nil
	}
	msg := *o.files
	m.overlay = nil
	if m.linksOpening || !m.currentFileMessage(msg) {
		return nil
	}
	msg.target, msg.search = msg.search.Matches[index], nil
	return m.checkFile(func(ctx context.Context) fileOpenedMsg {
		msg.unavailable, msg.err = m.opts.FileSearch.Check(ctx, msg.target)
		return msg
	})
}
