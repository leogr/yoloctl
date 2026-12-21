package chatui

import (
	"crypto/rand"
	"slices"

	tea "charm.land/bubbletea/v2"
)

type referencePreviewRequest struct {
	id, target, origin, channel string
	tried                       []string
	invalid                     bool
}

type referencePreviews struct {
	active  *referencePreviewRequest
	results map[string]crossRef  // a zero entry is a completed miss or refusal
	frame   *[]paintedActionSpan // collection is enabled only during a dispatch check
}

func (m *Model) resetReferencePreviews() {
	if len(m.referencePreviews.results) > 0 {
		m.eachView(m.touch)
	}
	m.referencePreviews = referencePreviews{}
}

func (m *Model) referencePreviewMembership(event MembershipMsg) {
	p := &m.referencePreviews
	if event.State != "joined" {
		if a := p.active; a != nil && a.channel == event.Channel {
			a.invalid = true
		}
	}
	changed := false
	for id, result := range p.results {
		if result.channel == event.Channel && event.State != "joined" ||
			result.msg == nil && event.State == "joined" {
			delete(p.results, id)
			changed = changed || result.msg != nil
		}
	}
	if changed {
		m.eachView(m.touch)
	}
}

func (m *Model) fetchedReference(id string) crossRef {
	p := m.referencePreviews.results[id]
	if v := m.views[p.channel]; p.msg == nil || v == nil || v.deleted || v.membership != "joined" {
		return crossRef{}
	}
	if p.channel == m.name {
		p.channel = ""
	}
	return p
}

func isReference(act action) bool { return act.Kind == actRef }

func transcriptReferences(rows []transcriptRow, ids []string) []string {
	for _, row := range rows {
		if row.kind == rowBody {
			for _, run := range row.runs {
				if isReference(run.Act) {
					ids = append(ids, run.Act.Value)
				}
			}
		}
	}
	return ids
}

// referenceFrame draws the current model with the normal renderer. The
// same paint and overlay paths that determine reply button visibility
// leave only the reference cells that can justify a read.
func (m *Model) referenceFrame() []paintedActionSpan {
	var cells []paintedActionSpan
	m.referencePreviews.frame = &cells
	defer func() { m.referencePreviews.frame = nil }()
	m.View()
	return slices.DeleteFunc(cells, func(cell paintedActionSpan) bool { return cell.covered })
}

func (m *Model) settleReferencePreviews() tea.Cmd {
	p := &m.referencePreviews
	if m.opts.FetchReference == nil || p.active != nil && p.active.id != "" {
		return nil
	}
	if m.reference != nil || m.source || m.yourCall != nil ||
		!m.connected || m.deleted || m.membership != "joined" || m.width < 20 || m.height < 7 || len(m.messages) == 0 {
		p.active = nil
		return nil
	}
	m.buildTranscript(m.transcriptWidth())
	if p.active == nil && !slices.ContainsFunc(m.built.references, m.needsReferencePreview) {
		return nil
	}
	cells := m.referenceFrame()
	if a := p.active; a != nil {
		if a.origin == m.name && m.needsReferencePreview(a.target) &&
			slices.ContainsFunc(cells, func(cell paintedActionSpan) bool { return cell.act.Value == a.target }) {
			if cmd, sent := m.fetchReferencePreview(); sent {
				return cmd
			}
			m.finishReferencePreview(crossRef{}) // all currently joined channels missed
		} else {
			p.active = nil // a partial search does not prove absence
		}
	}
	if len(p.results) >= maxMessages {
		m.pruneReferencePreviews(cells)
	}
	for _, cell := range cells {
		if id := cell.act.Value; m.needsReferencePreview(id) {
			p.active = &referencePreviewRequest{target: id, origin: m.name}
			cmd, _ := m.fetchReferencePreview()
			return cmd
		}
	}
	return nil
}

func (m *Model) needsReferencePreview(id string) bool {
	_, tried := m.referencePreviews.results[id]
	return !tried && !m.holdsReference(id)
}

// Keep the currently drawn references when pruning, so a large page
// cannot make the view repeatedly fetch entries it has just discarded.
func (m *Model) pruneReferencePreviews(cells []paintedActionSpan) {
	visible := map[string]bool{}
	for _, cell := range cells {
		visible[cell.act.Value] = true
	}
	changed := false
	for id, result := range m.referencePreviews.results {
		if !visible[id] {
			delete(m.referencePreviews.results, id)
			changed = changed || result.msg != nil
		}
	}
	if changed {
		m.eachView(m.touch)
	}
}

func (m *Model) holdsReference(id string) bool {
	if m.cur.holds(id) {
		return true
	}
	_, held := m.channelHolding(id)
	return held
}

func (m *Model) fetchReferencePreview() (tea.Cmd, bool) {
	p := m.referencePreviews.active
	for _, channel := range m.joinedReferenceChannels() {
		if slices.Contains(p.tried, channel) {
			continue
		}
		p.id, p.channel = rand.Text(), channel
		p.tried = append(p.tried, channel)
		return m.opts.FetchReference(HistoryRequest{ID: p.id, Channel: channel, Lookup: p.target, Preview: true}), true
	}
	return nil, false
}

func (m *Model) referencePreviewResult(msg ReferenceLookupMsg) (tea.Cmd, bool) {
	p := &m.referencePreviews
	a := p.active
	if a == nil || msg.ID != a.id {
		return nil, false
	}
	channel := a.channel
	if a.invalid {
		p.active = nil
		return nil, true
	}
	var result crossRef
	v := m.views[channel]
	if msg.Err == nil && msg.Channel == channel && v != nil && !v.deleted && v.membership == "joined" {
		switch {
		case msg.Message.ID == a.target && msg.Message.Channel == channel:
			m.within(channel, func() { m.observeAnswer(msg.Message) })
			// Keep the verified display fields used by the summary and hover.
			result = crossRef{channel: channel, msg: &Message{
				Channel: channel, Account: msg.Message.Account, Nick: msg.Message.Nick, Text: msg.Message.Text,
				Artifact: msg.Message.Artifact, Attachments: slices.Clone(msg.Message.Attachments),
			}}
		case msg.Message.ID == "":
			// The next read, if any, is chosen after Update finishes
			// and can paint the new state.
			a.id = ""
			return nil, true
		}
	}
	m.finishReferencePreview(result)
	return nil, true
}

func (m *Model) finishReferencePreview(result crossRef) {
	p := &m.referencePreviews
	target := p.active.target
	p.active = nil
	if p.results == nil {
		p.results = map[string]crossRef{}
	}
	p.results[target] = result
	if result.msg != nil {
		m.eachView(m.touch)
	}
}
