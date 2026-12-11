package chatui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func referenceLookupModel(t *testing.T) (*Model, *[]HistoryRequest) {
	t.Helper()
	m, _ := readyModel()
	m.Update(CatalogMsg{Generation: 2, Default: "#space", Applied: true, Channels: []ChannelInfo{
		{Name: "#space"}, {Name: "#yolo-skill"}, {Name: "#third"}, {Name: "#left"},
	}})
	for _, name := range []string{"#space", "#yolo-skill", "#third"} {
		m.Update(MembershipMsg{Channel: name, State: "joined"})
	}
	m.switchTo("#yolo-skill")
	var requests []HistoryRequest
	m.opts.LookupReference = func(r HistoryRequest) tea.Cmd {
		requests = append(requests, r)
		return nil
	}
	m.opts.LoadWindow = m.opts.LookupReference
	return m, &requests
}

func TestUnloadedReferenceJumpsAcrossJoinedChannels(t *testing.T) {
	m, calls := referenceLookupModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.Update(IncomingMsg{Message: Message{ID: "referrer", Channel: m.name, Nick: "peer", Text: "selected text and " + sharedMissing}})
	paste(m, "draft to preserve")
	m.follow = false
	dragOver(t, m, "referrer", 0, "selected text")
	if m.sel == nil {
		t.Fatal("expected a text highlight")
	}
	highlight, ok := m.selectedText(*m.sel)
	if !ok || strings.TrimSpace(highlight) != "selected text" {
		t.Fatalf("fixture highlighted %q", highlight)
	}
	m.View()
	cells := targetCells(m, actRef, refMissing)
	if len(cells) == 0 {
		t.Fatal("reference is not clickable")
	}
	m.Update(tea.MouseMotionMsg{X: cells[0][0], Y: cells[0][1]})
	m.View()
	if len(*calls) != 0 {
		t.Fatal("hover made a request")
	}
	scroll := m.scroll
	clickCell(m, cells[0])
	if len(*calls) != 1 || (*calls)[0].Channel != "#yolo-skill" || (*calls)[0].Lookup != refMissing {
		t.Fatalf("first request: %+v", *calls)
	}
	id := (*calls)[0].ID
	m.Update(ReferenceLookupMsg{ID: "stale", Channel: "#yolo-skill"})
	m.Update(ReferenceLookupMsg{ID: id, Channel: "#space"})
	if len(*calls) != 1 {
		t.Fatal("an uncorrelated result advanced the search")
	}
	m.Update(ReferenceLookupMsg{ID: id, Channel: "#yolo-skill"})
	if len(*calls) != 2 || (*calls)[1].Channel != "#space" || (*calls)[1].Lookup != refMissing {
		t.Fatalf("second request: %+v", *calls)
	}
	m.Update(ReferenceLookupMsg{ID: id, Channel: "#space", Message: Message{
		ID: refMissing, Channel: "#space", Nick: "reader", Text: "older exact message",
	}})
	if len(*calls) != 3 || !(*calls)[2].Window || (*calls)[2].Around != refMissing || (*calls)[2].Channel != "#space" {
		t.Fatalf("a hit should ask for the page around it: %+v", *calls)
	}
	page := (*calls)[2]
	if m.overlay != nil || m.name != "#yolo-skill" || m.scroll != scroll || m.sel == nil {
		t.Fatal("the source view changed before the page arrived")
	}
	m.Update(WindowPageMsg{ID: page.ID, Channel: "#space", Messages: []Message{
		{ID: "before-target", Channel: "#space", Nick: "reader", Text: "the message before"},
		{ID: refMissing, Channel: "#space", Nick: "reader", Text: "older exact message\n\x1b]52;c;inert\a"},
	}})
	if m.overlay != nil || m.name != "#space" || !m.picked || m.messages[m.selected].ID != refMissing || len(*calls) != 3 {
		t.Fatalf("the page should show #space at the target: %q", m.name)
	}
	rendered := view(m)
	if strings.Contains(rendered, "Message from") || !strings.Contains(rendered, "older exact message") ||
		!strings.Contains(rendered, "the message before") || strings.Contains(m.View().Content, "\x1b]52;") {
		t.Fatalf("missing or unsafe jump:\n%s", rendered)
	}
	press(m, tea.KeyEscape, 0)
	if m.overlay != nil || m.name != "#yolo-skill" || m.Draft() != "draft to preserve" ||
		m.follow || !m.picked || m.selected != 0 ||
		len(m.messages) != 1 || m.win != nil || m.historyAtStart() || m.unread != 0 {
		t.Fatal("Esc did not return to the source channel as it was")
	}
	if m.sel == nil {
		t.Fatal("lookup discarded the source highlight")
	}
	if got, ok := m.selectedText(*m.sel); !ok || got != highlight {
		t.Fatalf("highlight after lookup is %q, want %q", got, highlight)
	}
	m.quoteSelection()
	if !strings.Contains(m.Draft(), "> selected text") {
		t.Fatalf("highlight is no longer available to Quote: %q", m.Draft())
	}
}

func TestReferenceSearchCancelsWhenAnOverlayOpens(t *testing.T) {
	m, calls := referenceLookupModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.showMessage(refMissing)
	m.View()
	m.openHelp() // any panel opened over the view stops the search
	if m.notice != "" {
		t.Fatalf("opening the picker left a notice: %q", m.notice)
	}
	if len(*calls) != 1 || m.overlay == nil || m.overlay.kind != overlayHelp || m.reference != nil {
		t.Fatalf("picker did not cancel the request: %+v", *calls)
	}
	r := (*calls)[0]
	m.Update(ReferenceLookupMsg{ID: r.ID, Channel: r.Channel})
	m.Update(ReferenceLookupMsg{ID: r.ID, Channel: r.Channel, Message: Message{ID: r.Lookup, Channel: r.Channel}})
	if len(*calls) != 1 || m.overlay == nil || m.overlay.kind != overlayHelp {
		t.Fatal("a canceled result advanced the lookup or displaced the picker")
	}
	press(m, tea.KeyEscape, 0)
	if m.overlay != nil || strings.Contains(m.notice, noticeOpening) {
		t.Fatalf("picker left stale progress: %q", m.notice)
	}
}

func TestReferenceSearchMissesOnlyAcrossCapturedChannels(t *testing.T) {
	m, calls := referenceLookupModel(t)
	m.showMessage(refMissing)
	m.Update(MembershipMsg{Channel: "#left", State: "joined"})
	for i, name := range []string{"#yolo-skill", "#space", "#third"} {
		if len(*calls) != i+1 || (*calls)[i].Channel != name {
			t.Fatalf("query %d: %+v", i, *calls)
		}
		if strings.Contains(m.notice, noticeMissing) {
			t.Fatal("claimed absence before all misses")
		}
		m.Update(ReferenceLookupMsg{ID: (*calls)[i].ID, Channel: name})
	}
	if len(*calls) != 3 || m.overlay != nil || m.notice != "Message not found in your joined channels." {
		t.Fatalf("all misses: %+v, %q", *calls, m.notice)
	}
}

func TestReferenceSearchStopsOnFailureOrInvalidatedSource(t *testing.T) {
	for _, test := range []struct {
		name string
		end  func(*Model, HistoryRequest)
	}{
		{"refused", func(m *Model, r HistoryRequest) {
			m.Update(ReferenceLookupMsg{ID: r.ID, Channel: r.Channel, Err: errors.New("request refused")})
		}},
		{"wrong ID", func(m *Model, r HistoryRequest) {
			m.Update(ReferenceLookupMsg{ID: r.ID, Channel: r.Channel, Message: Message{ID: refTarget, Channel: r.Channel}})
		}},
		{"switch and return", func(m *Model, _ HistoryRequest) {
			m.switchTo("#space")
			m.switchTo("#yolo-skill")
		}},
		{"source leaves", func(m *Model, r HistoryRequest) {
			m.Update(MembershipMsg{Channel: r.Channel, State: "left"})
		}},
		{"disconnect", func(m *Model, _ HistoryRequest) {
			m.Update(ConnectionMsg{})
		}},
		{"next channel left", func(m *Model, r HistoryRequest) {
			m.Update(MembershipMsg{Channel: "#space", State: "left"})
			m.Update(ReferenceLookupMsg{ID: r.ID, Channel: r.Channel})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, calls := referenceLookupModel(t)
			m.showMessage(refMissing)
			if len(*calls) != 1 {
				t.Fatalf("first request: %+v", *calls)
			}
			r := (*calls)[0]
			test.end(m, r)
			m.Update(ReferenceLookupMsg{ID: r.ID, Channel: r.Channel, Message: Message{ID: refMissing, Channel: r.Channel}})
			if len(*calls) != 1 || m.reference != nil || m.overlay != nil || strings.Contains(m.notice, noticeMissing) {
				t.Fatalf("failed lookup leaked or claimed absence: %+v, %q", *calls, m.notice)
			}
		})
	}
}
