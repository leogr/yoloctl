package chatui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Draft is the unsent composer text and its reply behavior.
type Draft struct {
	Text      string `json:"text"`
	ReplyTo   string `json:"reply_to,omitempty"`
	Literal   bool   `json:"literal,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
}

// DraftOptions carries remembered unsent drafts for the current room and
// account, plus the host callback that persists changes off the UI loop.
// Draft text is private user input: it is never sent over the chat transport
// or written to logs.
type DraftOptions struct {
	Scope        string           // room + "\x00" + account; binds writes to this scope
	BindChannels bool             // managed chats save non-default drafts with a catalog identity
	Drafts       map[string]Draft // saved drafts by canonical channel name
	Save         func(channel string, draft Draft) tea.Cmd
}

func (m *Model) seedDrafts(opts DraftOptions) {
	m.opts.Drafts = opts
	m.savedDrafts = map[string]Draft{}
	m.lastSavedDraft = map[string]Draft{}
	for ch, draft := range opts.Drafts {
		key, ok := canonicalChannel(ch)
		if !ok || strings.TrimSpace(draft.Text) == "" {
			continue
		}
		m.savedDrafts[key] = draft
	}
	for _, name := range m.order {
		if v := m.views[name]; v != nil {
			m.restoreDraft(v)
		}
	}
}

func (m *Model) setDrafts(opts DraftOptions) {
	if opts.Scope != "" && opts.Scope == m.opts.Drafts.Scope {
		m.opts.Drafts.Save = opts.Save
		return
	}
	// A different login or replacement room owns separate composers.
	// Old edits have already been queued through the prior scope's callback.
	for _, v := range m.views {
		v.editor = editor{limit: v.editor.limit, revision: v.editor.revision + 1}
		v.replyTo, v.literalFor, v.held = "", "", false
		v.replyRevision++
	}
	m.imageRead, m.imageUpload, m.late, m.sentImages = nil, nil, nil, nil
	m.inflight, m.inflightChannel, m.sentText, m.sentDraft, m.resume = "", "", "", "", ""
	m.sentFromDraft = false
	m.suggest, m.livePaste = nil, ""
	m.seedDrafts(opts)
}

// restoreDraft puts a remembered draft for v into its composer when the
// composer is still empty, never overwriting text the person already typed.
func (m *Model) restoreDraft(v *channelView) {
	if v == nil || len(m.savedDrafts) == 0 {
		return
	}
	draft, ok := m.savedDrafts[v.name]
	if !ok {
		return
	}
	id := v.channelID
	if draft.ChannelID != "" && id == "" {
		return // wait for the channel's trusted catalog identity
	}
	delete(m.savedDrafts, v.name)
	if v.editor.text != "" || draft.ChannelID != "" && draft.ChannelID != id {
		return
	}
	cleaned, err := cleanInput(draft.Text)
	if err != nil || cleaned == "" {
		return
	}
	if err := v.editor.replace(0, 0, cleaned); err != nil {
		return
	}
	v.replyTo = draft.ReplyTo
	if draft.Literal {
		v.literalFor = v.replyTo
	}
	m.lastSavedDraft[v.name] = rememberedDraft(v)
}

// saveableDraft returns the textual draft of e without in-memory staged image
// placeholders, which cannot survive a process restart. Collapsed text pastes
// stay intact because their bytes live in e.text.
func saveableDraft(e *editor) string {
	if e == nil || e.text == "" {
		return ""
	}
	hasImg := false
	for _, f := range e.folds {
		if f.img != nil {
			hasImg = true
			break
		}
	}
	if !hasImg {
		return e.text
	}
	var b strings.Builder
	pos := 0
	for _, f := range e.folds {
		if f.img == nil {
			continue
		}
		if f.start > pos && f.start <= len(e.text) {
			b.WriteString(e.text[pos:f.start])
		}
		if f.end > pos {
			pos = min(f.end, len(e.text))
		}
	}
	if pos < len(e.text) {
		b.WriteString(e.text[pos:])
	}
	return b.String()
}

func rememberedDraft(v *channelView) Draft {
	text := saveableDraft(&v.editor)
	if strings.TrimSpace(text) == "" {
		return Draft{}
	}
	return Draft{Text: text, ReplyTo: v.replyTo, Literal: v.literalFor != "" && v.literalFor == v.replyTo}
}

// syncDrafts persists any channel whose unsent draft changed during this
// update, clearing channels whose draft was sent or emptied.
func (m *Model) syncDrafts() tea.Cmd {
	if m.opts.Drafts.Save == nil {
		return nil
	}
	if m.lastSavedDraft == nil {
		m.lastSavedDraft = map[string]Draft{}
	}
	var cmds []tea.Cmd
	for _, name := range m.order {
		v := m.views[name]
		if v == nil {
			continue
		}
		if v.channelID == "" && m.opts.Drafts.BindChannels && v.name != m.opts.Channel {
			continue // the managed view has not received this channel's identity
		}
		// Do not overwrite an unapplied saved draft for a channel we haven't
		// restored yet.
		if _, pending := m.savedDrafts[v.name]; pending {
			continue
		}
		draft := rememberedDraft(v)
		if draft == m.lastSavedDraft[v.name] {
			continue
		}
		m.lastSavedDraft[v.name] = draft
		draft.ChannelID = v.channelID
		if cmd := m.opts.Drafts.Save(v.name, draft); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}
