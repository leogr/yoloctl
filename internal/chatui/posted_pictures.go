package chatui

import (
	"crypto/rand"
	"maps"
	"slices"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/markdownview"
)

const postedPictureUnavailable = "Posted image unavailable"

type postedPicture struct {
	locator  markdownview.ArtifactLocator
	channel  string
	artifact ArtifactRef
}

type postedPictureLookup struct {
	id, key, text, origin string
	chip                  int
	source                postedPicture
	wait                  uint64 // the "Looking up" message (endWait)
}

type postedPictureState struct {
	observed map[string]bool   // JOINs observed on this connection
	joined   map[string]string // current, joined channel IDs to names
	revision uint64            // invalidates reference captions when access changes
	lookup   *postedPictureLookup
	failed   map[string]map[int]string // displayed message, chip and locator
}

// postedChannel requires the current room, the exact catalog identity and
// observed JOIN. A name or a retained transcript alone proves no access.
func (m *Model) postedChannel(a markdownview.ArtifactLocator) string {
	if !m.connected || a.Room != m.opts.RoomID {
		return ""
	}
	return m.postedPictures.joined[a.Channel]
}

func (m *Model) syncPostedPictures(reset bool) tea.Cmd {
	state := &m.postedPictures
	if reset {
		state.observed = nil
	}
	joined := map[string]string{}
	if m.connected && m.opts.RoomID != "" {
		for name, ch := range m.catalogInfo {
			if v := m.views[name]; ch.ID != "" && state.observed[name] && v != nil && !v.deleted &&
				v.membership == "joined" && (v.channelID == ch.ID || name == m.opts.Channel && v.channelID == "") {
				joined[ch.ID] = name
			}
		}
	}
	if reset || !maps.Equal(joined, state.joined) {
		state.joined = joined
		state.revision++
		state.failed = nil
		m.eachView(m.touch)
	}
	if reset && state.lookup != nil {
		m.endWait(state.lookup.wait)
		state.lookup = nil
	}
	return m.releaseWhere(func(p *imagePreview) bool {
		return p.posted != nil && (reset || m.source || m.postedChannel(p.posted.locator) != p.posted.channel)
	})
}

func (m *Model) observePostedMembership(msg MembershipMsg) {
	name, ok := canonicalChannel(msg.Channel)
	if !ok {
		return
	}
	if msg.State != "joined" {
		delete(m.postedPictures.observed, name)
		return
	}
	if m.postedPictures.observed == nil {
		m.postedPictures.observed = map[string]bool{}
	}
	m.postedPictures.observed[name] = true
}

func (m *Model) cancelStalePostedLookup() {
	if p := m.postedPictures.lookup; p != nil &&
		(m.postedOrigin(p) == nil || m.postedChannel(p.source.locator) != p.source.channel) {
		m.endWait(p.wait)
		m.postedPictures.lookup = nil
	}
}

func (m *Model) postedOrigin(p *postedPictureLookup) *Message {
	if m.source || m.cur.name != p.origin {
		return nil
	}
	if i := m.indexOf(p.key); i >= 0 && m.messages[i].Text == p.text {
		return &m.messages[i]
	}
	return nil
}

func (m *Model) postedPictureAction(a markdownview.ArtifactLocator, key string, base, n int, inTable, show bool) markdownview.Action {
	if inTable {
		return markdownview.Action{}
	}
	uri := a.String()
	if m.postedChannel(a) == "" || m.postedPictures.failed[key][base+n] == uri {
		return markdownview.Action{Kind: markdownview.IntentImageUnavailable}
	}
	if !show {
		return markdownview.Action{}
	}
	kind := markdownview.IntentLocalFile
	if p := m.previewOf(key, base+n); p != nil && p.posted != nil && p.posted.locator == a && p.token != "" {
		kind = markdownview.IntentImage
	}
	return markdownview.Action{Kind: kind, Value: uri, Extra: strconv.Itoa(n)}
}

func (m *Model) failPostedPicture(key string, k int, a markdownview.ArtifactLocator) {
	if m.postedPictures.failed == nil {
		m.postedPictures.failed = map[string]map[int]string{}
	}
	if m.postedPictures.failed[key] == nil {
		m.postedPictures.failed[key] = map[int]string{}
	}
	m.postedPictures.failed[key][k] = a.String()
	m.dropBody(key)
	m.say(levelWarn, postedPictureUnavailable)
}

// postedPublication uses only the publication's server-derived file metadata.
func postedPublication(msg *Message, a markdownview.ArtifactLocator, channel string) (ArtifactRef, bool) {
	if msg.ID != a.Message || msg.Channel != channel || msg.RoomID != a.Room ||
		msg.ChannelID != a.Channel || msg.Delivery != Confirmed {
		return ArtifactRef{}, false
	}
	for _, art := range previewArtifacts(msg) {
		if art.ID == a.Artifact && chipKind(art) != fileOther && chatstream.ValidArtifactHash(art.SHA256) {
			return art, true
		}
	}
	return ArtifactRef{}, false
}

func (m *Model) showPostedPicture(msg *Message, k int, a markdownview.ArtifactLocator) tea.Cmd {
	key := messageKey(*msg)
	channel := m.postedChannel(a)
	if channel == "" || m.postedPictures.failed[key][k] == a.String() {
		m.say(levelWarn, postedPictureUnavailable)
		return nil
	}
	if m.source || !m.canShowPictures() || m.cur.name != msg.Channel {
		return nil
	}
	source := postedPicture{locator: a, channel: channel}
	v := m.views[channel]
	for _, list := range v.lists() {
		if i := slices.IndexFunc(list, func(msg Message) bool { return msg.ID == a.Message }); i >= 0 {
			art, ok := postedPublication(&list[i], a, channel)
			if !ok {
				m.failPostedPicture(key, k, a)
				return nil
			}
			source.artifact = art
			m.keepChip = m.openedChip(msg, k)
			return m.placePostedPicture(msg, k, &source)
		}
	}
	if m.opts.LookupReference == nil {
		m.failPostedPicture(key, k, a)
		return nil
	}
	if m.postedPictures.lookup != nil {
		m.say(levelInfo, "Still looking up the previous posted image")
		return nil
	}
	p := &postedPictureLookup{id: rand.Text(), key: key, text: msg.Text, origin: msg.Channel, chip: k, source: source}
	m.postedPictures.lookup = p
	m.keepChip = m.openedChip(msg, k)
	p.wait = m.sayWait("Looking up posted image…")
	return m.opts.LookupReference(HistoryRequest{ID: p.id, Channel: channel, Lookup: a.Message})
}

func (m *Model) postedPictureResult(msg ReferenceLookupMsg) (tea.Cmd, bool) {
	p := m.postedPictures.lookup
	if p == nil || p.id != msg.ID {
		return nil, false
	}
	m.postedPictures.lookup = nil
	m.endWait(p.wait) // the lookup ended; what follows says its outcome
	origin := m.postedOrigin(p)
	if origin == nil || m.postedChannel(p.source.locator) != p.source.channel || !m.canShowPictures() {
		return nil, true
	}
	if msg.Channel != p.source.channel {
		m.failPostedPicture(p.key, p.chip, p.source.locator)
		return nil, true
	}
	// An unsuccessful request (for example, another page is in flight)
	// says nothing about retention. Keep Show available for another click.
	if msg.Err != nil {
		m.say(levelWarn, postedPictureUnavailable+": "+msg.Err.Error())
		return nil, true
	}
	art, ok := postedPublication(&msg.Message, p.source.locator, p.source.channel)
	if !ok {
		m.failPostedPicture(p.key, p.chip, p.source.locator)
		return nil, true
	}
	if m.pictureDestination(origin, p.chip) != p.source.locator.String() {
		return nil, true
	}
	m.clearInfo()
	p.source.artifact = art
	return m.placePostedPicture(origin, p.chip, &p.source), true
}

func (m *Model) placePostedPicture(msg *Message, k int, source *postedPicture) tea.Cmd {
	return tea.Sequence(m.makePreviewRoom(), m.requestArtifactPreview(msg, k, source.artifact, false, source, 0))
}

func (m *Model) postedMarkdown(msg *Message, id string) (string, bool) {
	if msg.Delivery != Confirmed {
		return "", false
	}
	channel := m.catalogInfo[msg.Channel].ID
	if channel == "" || msg.RoomID != m.opts.RoomID || msg.ChannelID != channel ||
		m.postedPictures.joined[channel] != msg.Channel {
		return "", false
	}
	for _, art := range previewArtifacts(msg) {
		if art.ID != id || chipKind(art) == fileOther || !chatstream.ValidArtifactHash(art.SHA256) {
			continue
		}
		ref := markdownview.ArtifactLocator{Room: m.opts.RoomID, Channel: channel, Message: msg.ID, Artifact: art.ID}
		if _, ok := markdownview.ParseArtifactLocator(ref.String()); ok {
			return "![" + art.Name + "](" + ref.String() + ")", true
		}
	}
	return "", false
}

func (m *Model) copyPostedMarkdown(msg *Message, id string) tea.Cmd {
	text, ok := m.postedMarkdown(msg, id)
	if !ok {
		m.say(levelWarn, postedPictureUnavailable)
		return nil
	}
	if m.opts.Copy == nil || m.opts.Clipboard == "off" {
		m.say(levelWarn, "Host clipboard is off (seams.clipboard); nothing was copied")
		return nil
	}
	m.say(levelOK, "Copied Markdown image")
	return m.opts.Copy(text)
}
