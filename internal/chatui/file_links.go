package chatui

import (
	"context"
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
	searches     map[string]filelink.SearchResult
}
type fileOpenedMsg struct {
	key         linkCacheKey
	view        *channelView
	target      filelink.Target
	err         error
	epoch       uint64
	destination string
	search      *filelink.SearchResult
	unavailable bool
}

type fileOpenFinished struct {
	origin fileOpenedMsg
	result tea.Msg
}

type linkRefresh struct {
	key         linkCacheKey
	destination string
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
func (m *Model) defaultLinkPolicy(key, text string) markdownview.LinkPolicy {
	if m.opts.Navigation == nil && !m.opts.LinkActions {
		return nil
	}
	a := m.fileLinks[linkCacheKey{m.name, key, text}]
	return linkview.Policy(a, text)
}
func (m *Model) linkPolicy(key, text string) markdownview.LinkPolicy {
	if m.opts.FileSearch == nil {
		return m.defaultLinkPolicy(key, text)
	}
	a := filelink.Admissions{}
	for dest, result := range m.fileSearches[linkCacheKey{m.name, key, text}] {
		if len(result.Matches) > 0 {
			a[dest] = result.Matches[0]
		}
	}
	return linkview.Policy(a, text)
}

func (m *Model) settleFileLinks() tea.Cmd {
	if m.opts.Navigation == nil || m.linksBusy || m.source || m.layout.transcriptWidth == 0 || m.lastBodyHeight == 0 {
		return nil
	}
	rows := m.buildTranscript(m.layout.transcriptWidth)
	m.place(rows, m.lastBodyHeight)
	type pending struct {
		dest   string
		search bool
	}
	visible := map[string][]pending{}
	seen := map[string]map[pending]bool{}
	for _, r := range rows[min(m.scroll, len(rows)):min(m.scroll+m.lastBodyHeight, len(rows))] {
		for _, run := range r.runs {
			a := run.Act
			if a.Kind != markdownview.IntentNone || a.Value == "" {
				continue
			}
			target := pending{a.Value, m.opts.FileSearch != nil && a.Extra == ""}
			if seen[r.key] == nil {
				seen[r.key] = map[pending]bool{}
			}
			if !seen[r.key][target] {
				seen[r.key][target] = true
				visible[r.key] = append(visible[r.key], target)
			}
		}
	}
	for i := range m.messages {
		msg := &m.messages[i]
		key := linkCacheKey{m.name, messageKey(*msg), msg.Text}
		if msg.Artifact != nil {
			continue
		}
		var defaults, search []string
		for _, target := range visible[key.key] {
			if target.search {
				_, observed := m.fileSearches[key][target.dest]
				refresh := m.refreshFile
				if !observed || refresh != nil && refresh.key == key && refresh.destination == target.dest {
					if refresh != nil && refresh.key == key && refresh.destination == target.dest {
						m.refreshFile = nil
					}
					search = append(search, target.dest)
				}
			} else if !m.linksObserved[key][target.dest] {
				defaults = append(defaults, target.dest)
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
					result.searches = m.opts.FileSearch.Find(ctx, search)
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
	m.fileSearches = map[linkCacheKey]map[string]filelink.SearchResult{}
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

func (m *Model) cacheFileSearch(key linkCacheKey, dest string, result filelink.SearchResult) {
	if m.fileSearches[key] == nil {
		m.fileSearches[key] = map[string]filelink.SearchResult{}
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

func (m *Model) fileHoverResult(h hoverKey) filelink.SearchResult {
	key, _ := m.fileMessage(h.msg)
	return m.fileSearches[key][h.act.Value]
}

func (m *Model) fileSearchHint(result filelink.SearchResult) string {
	switch {
	case len(result.Matches) > 0:
		return ""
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
	message, hint := chipHint(a)
	key, ok := m.fileMessage(message)
	if !ok {
		return nil
	}
	origin := fileOpenedMsg{key: key, view: m.channelView, epoch: m.linkEpoch, destination: a.Value}
	if hint == "" && m.opts.FileSearch != nil {
		if len(m.fileSearches[key][a.Value].Matches) == 0 {
			return nil
		}
		return m.checkFile(func(ctx context.Context) fileOpenedMsg {
			result := m.opts.FileSearch.Find(ctx, []string{a.Value})[a.Value]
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
	if m.opts.OpenFile == nil {
		m.say(levelWarn, openFilesInTUI)
		return nil
	}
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
		m.cacheFileSearch(msg.key, msg.destination, *msg.search)
		delete(m.bodyCache, msg.key.key)
		m.touch()
		switch {
		case msg.search.Err != nil:
			m.say(levelWarn, msg.search.Err.Error())
			return nil
		case len(msg.search.Matches) == 0:
			m.say(levelInfo, "File unavailable. Hover over the link to retry.")
			return nil
		case m.opts.StandaloneFiles:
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
