package chatui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFetchedReferencePreviewsInProseAndTable(t *testing.T) {
	m, _, _ := filterModel(t)
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	var calls []HistoryRequest
	m.opts.FetchReference = func(r HistoryRequest) tea.Cmd {
		calls = append(calls, r)
		return nil
	}
	m.Update(IncomingMsg{Message: Message{ID: "source", Channel: "#space", Account: "mo", Nick: "opus",
		Text: "Read " + sharedTarget + "\n\n| Link | Status |\n|---|---|\n| " + sharedTarget + " | Ready |"}})
	before := view(m)
	if strings.Count(before, sharedTarget) != 2 || len(calls) != 1 {
		t.Fatalf("expected two visible tokens and one lookup, got %v\n%s", calls, before)
	}
	request := calls[0]
	if !request.Preview || request.Lookup != refTarget || request.Channel != "#space" ||
		request.Before != "" || request.After != "" || request.Around != "" || request.Window {
		t.Fatalf("not an exact preview request: %+v", request)
	}
	m.Update(ReferenceLookupMsg{ID: request.ID, Channel: request.Channel, Message: Message{
		ID: refTarget, Channel: request.Channel, Account: "mq", Nick: "qa",
		Text: "older record to preview only", ReplyTo: refMissing,
	}})
	after := view(m)
	if !strings.Contains(after, "Read ↗ qa: older record") || strings.Count(after, "↗ qa: older record") != 2 ||
		strings.Contains(after, sharedTarget) || len(calls) != 1 {
		t.Fatalf("expected both previews without another read, got %v\n%s", calls, after)
	}
	if len(strings.Split(after, "\n")) != len(strings.Split(before, "\n")) || !strings.Contains(after, "Ready") {
		t.Fatal("the preview changed the rendered table's rows")
	}
	if got := m.Messages(); len(got) != 1 || got[0].ID != "source" || m.win != nil {
		t.Fatalf("the preview entered the transcript: %+v", got)
	}
	var prose, cell bool
	for _, line := range m.body(&m.messages[0], m.lastTextWidth).lines {
		if len(line.Subs) != 1 || !strings.Contains(line.CopyText(0, len(line.Text)), sharedTarget) {
			continue
		}
		if line.Table == nil {
			prose = true
		} else {
			cell = line.Subs[0].Atomic
		}
	}
	if !prose || !cell {
		t.Fatal("the prose or table preview lost its copyable reference")
	}
	m.source = true
	m.touch()
	if got := view(m); strings.Count(got, sharedTarget) != 2 {
		t.Fatalf("source view should show both tokens\n%s", got)
	}
}

func TestFetchedReferenceFailureKeepsLink(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  Message
		err  error
	}{
		{name: "missing"},
		{name: "denied", err: errors.New("permission denied")},
		{name: "wrong record", msg: Message{ID: refMissing, Channel: "#space", Nick: "qa", Text: "wrong record"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, calls := referenceLookupModel(t)
			m.opts.FetchReference = m.opts.LookupReference
			m.switchTo("#space")
			// A definite miss is final once all joined channels were checked.
			m.Update(MembershipMsg{Channel: "#yolo-skill", State: "left"})
			m.Update(MembershipMsg{Channel: "#third", State: "left"})
			m.Update(IncomingMsg{Message: Message{ID: "source", Channel: "#space", Nick: "peer",
				Text: "Read " + sharedTarget}})
			if len(*calls) != 1 {
				t.Fatalf("expected one preview request: %+v", *calls)
			}
			req := (*calls)[0]
			m.Update(ReferenceLookupMsg{ID: req.ID, Channel: req.Channel, Message: tc.msg, Err: tc.err})
			m.Update(tea.WindowSizeMsg{Width: 90, Height: 24})
			if got := view(m); !strings.Contains(got, sharedTarget) || strings.Contains(got, "↗ qa:") || len(*calls) != 1 {
				t.Fatalf("failed lookup changed the frame or retried: %+v\n%s", *calls, got)
			}
			cells := targetCells(m, actRef, refTarget)
			if len(cells) == 0 {
				t.Fatal("the fallback token lost its click action")
			}
			clickCell(m, cells[0])
			if len(*calls) != 2 || (*calls)[1].Preview || (*calls)[1].Lookup != refTarget {
				t.Fatalf("the explicit jump lost its existing lookup: %+v", *calls)
			}
		})
	}
}

func TestFetchedReferencePreviewAcrossJoinedChannels(t *testing.T) {
	m, calls := referenceLookupModel(t)
	m.opts.FetchReference = m.opts.LookupReference
	catalog := CatalogMsg{Generation: 3, Default: "#space", Applied: true, Channels: []ChannelInfo{
		{Name: "#space", ID: "main"}, {Name: "#yolo-skill", ID: "skill"}, {Name: "#third", ID: "third"},
	}}
	m.Update(catalog)
	m.switchTo("#space")
	m.Update(IncomingMsg{Message: Message{ID: "source", Channel: m.name, Nick: "peer", Text: sharedTarget}})
	if len(*calls) != 1 || (*calls)[0].Channel != "#space" {
		t.Fatalf("first lookup: %+v", *calls)
	}
	first := (*calls)[0]
	m.Update(ReferenceLookupMsg{ID: first.ID, Channel: first.Channel})
	if len(*calls) != 2 || (*calls)[1].Channel != "#yolo-skill" || (*calls)[1].Lookup != first.Lookup || (*calls)[1].ID == first.ID {
		t.Fatalf("the next joined channel must get its own exact request: %+v", *calls)
	}
	second := (*calls)[1]
	m.Update(ReferenceLookupMsg{ID: second.ID, Channel: second.Channel, Message: Message{
		ID: refTarget, Channel: second.Channel, Nick: "old-timer", Text: "in another channel",
	}})
	if got := view(m); !strings.Contains(got, "↗ #yolo-skill · old-timer: in another channel") || len(*calls) != 2 {
		t.Fatalf("cross-channel preview missing: %+v\n%s", *calls, got)
	}
	if m.views["#yolo-skill"].holds(refTarget) {
		t.Fatal("the fetched reference was inserted in the other channel")
	}
	// The catalog can retire a channel even without a transport membership event.
	catalog.Generation++
	catalog.Channels[1].ID = "replacement"
	m.Update(catalog)
	if got := view(m); !strings.Contains(got, sharedTarget) || strings.Contains(got, "in another channel") {
		t.Fatalf("retired channel's fetched preview survived\n%s", got)
	}
}

func TestFetchedReferenceIgnoresResultFromPreviousLink(t *testing.T) {
	m, calls := referenceLookupModel(t)
	m.opts.FetchReference = m.opts.LookupReference
	m.Update(RefreshLinkMsg{Link: 1})
	m.Update(IncomingMsg{Message: Message{ID: "source", Channel: m.name, Nick: "peer", Text: sharedTarget}})
	first := (*calls)[0]
	m.Update(RefreshLinkMsg{Link: 2})
	m.Update(ReferenceLookupMsg{ID: first.ID, Channel: first.Channel, Message: Message{
		ID: refTarget, Channel: first.Channel, Nick: "stale", Text: "old connection",
	}})
	if got := view(m); !strings.Contains(got, sharedTarget) || strings.Contains(got, "old connection") {
		t.Fatalf("the replaced link's reply changed the preview\n%s", got)
	}
}

func TestFetchedReferenceAdmitsNewJoinedChannel(t *testing.T) {
	for _, joinFirst := range []bool{false, true} {
		name := "miss before join"
		if joinFirst {
			name = "join before miss"
		}
		t.Run(name, func(t *testing.T) {
			r := newJumpRig(t, "#space")
			m := r.m
			m.Update(CatalogMsg{Generation: 3, Default: "#space", Applied: true, Channels: []ChannelInfo{{Name: "#space"}, {Name: "#work"}}})
			m.opts.FetchReference = m.opts.LookupReference
			arrive(m, "source", "writer", "writer", "Read "+sharedTarget)
			if len(r.calls) != 1 || r.calls[0].Channel != "#space" {
				t.Fatalf("first read: %v", r.calls)
			}
			join := MembershipMsg{Channel: "#work", State: "joined"}
			if joinFirst {
				m.Update(join)
			}
			m.Update(ReferenceLookupMsg{Channel: "#space", ID: r.calls[0].ID})
			if !joinFirst {
				m.Update(join)
			}
			for i := 1; i < len(r.calls) && i < 5; i++ {
				q := r.calls[i]
				msg := ReferenceLookupMsg{Channel: q.Channel, ID: q.ID}
				if q.Channel == "#work" {
					msg.Message = Message{ID: refTarget, Channel: "#work", Nick: "qa", Text: "found after joining"}
				}
				m.Update(msg)
			}
			if !strings.Contains(view(m), "found after joining") {
				t.Fatalf("no preview after join; requests %v", r.calls)
			}
		})
	}
}

func TestReferencePreviewFromSetAsideLiveMessages(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.opts.FetchReference = m.opts.LookupReference
	arrive(m, refTarget, "qa", "qa", "held in live history")
	older := Message{ID: refMissing, Channel: "#space", Nick: "peer", Text: "Read " + sharedTarget}
	r.jump(refMissing, "#space", []Message{older})
	if m.win == nil || len(m.win.live.messages) != 1 || m.win.live.messages[0].ID != refTarget {
		t.Fatal("expected the live list behind the history window")
	}
	for _, q := range r.calls {
		if q.Preview {
			t.Fatalf("a held message should use no preview lookup: %+v", q)
		}
	}
	if !strings.Contains(view(m), "↗ qa: held in live history") {
		t.Fatalf("history window kept its raw token; calls: %+v", r.calls)
	}
}

func TestFetchedReferenceWaitsForBrowserPrompt(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.opts.FetchReference = m.opts.LookupReference
	m.opts.ConfirmLinks = true
	m.opts.OpenLink = func(string) tea.Cmd { return nil }
	m.openLink("https://example.com")
	if m.linkPrompt == nil {
		t.Fatal("expected browser prompt")
	}
	arrive(m, "source", "writer", "writer", sharedTarget)
	if strings.Contains(view(m), sharedTarget) {
		t.Fatal("fixture drew hidden message")
	}
	if len(r.calls) != 0 {
		t.Fatalf("requested an invisible reference behind the browser prompt: %+v", r.calls)
	}
	press(m, tea.KeyEscape, 0)
	if len(r.calls) != 1 || r.calls[0].Lookup != refTarget {
		t.Fatalf("expected one read after closing prompt: %+v", r.calls)
	}
}

func TestFetchedReferenceStopsWhenItLeavesTheViewport(t *testing.T) {
	r := newJumpRig(t, "#space", "#work")
	m := r.m
	m.opts.FetchReference = m.opts.LookupReference
	arrive(m, "source", "writer", "writer", sharedTarget)
	if len(r.calls) != 1 || r.calls[0].Lookup != refTarget {
		t.Fatalf("expected a visible preview to start: %v", r.calls)
	}
	r.arrive("#space", 1, 35)
	if strings.Contains(view(m), sharedTarget) {
		t.Fatal("fixture still shows the reference")
	}
	first := r.calls[0]
	m.Update(ReferenceLookupMsg{Channel: first.Channel, ID: first.ID})
	if len(r.calls) != 1 {
		t.Fatalf("asked another channel after the reference left the screen: %v", r.calls)
	}
	r.scrollTo("source")
	m.Update(tea.MouseMotionMsg{})
	for i := 1; i < len(r.calls) && i < 6; i++ {
		q := r.calls[i]
		msg := ReferenceLookupMsg{Channel: q.Channel, ID: q.ID}
		if q.Channel == "#work" {
			msg.Message = Message{Channel: "#work", ID: refTarget, Nick: "qa", Text: "visible again"}
		}
		m.Update(msg)
	}
	if !strings.Contains(view(m), "visible again") {
		t.Fatal("returning to the reference never displayed its preview")
	}
}

// Someone quotes a recent #yolo-skill message in #space after the reader
// opened an older page of #yolo-skill. Each channel remembers its position.
func TestReferencePreviewFromOtherChannelLiveList(t *testing.T) {
	for _, history := range []bool{false, true} {
		label := "live"
		if history {
			label = "older-page"
		}
		t.Run(label, func(t *testing.T) {
			m, calls := referenceLookupModel(t)
			m.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
			m.Update(IncomingMsg{Message: Message{ID: refTarget, Channel: m.name, Nick: "qa", Text: "recent release"}})
			if history {
				m.showMessage(refMissing)
				req := (*calls)[0]
				m.Update(ReferenceLookupMsg{ID: req.ID, Channel: req.Channel, Message: Message{ID: refMissing, Channel: req.Channel, Nick: "qa", Text: "older release"}})
				page := (*calls)[1]
				m.Update(WindowPageMsg{ID: page.ID, Channel: page.Channel, Messages: []Message{{ID: refMissing, Channel: page.Channel, Nick: "qa", Text: "older release"}}})
				if m.win == nil {
					t.Fatal("earlier page did not open")
				}
			}
			m.switchTo("#space")
			*calls = nil
			m.opts.FetchReference = m.opts.LookupReference
			m.Update(IncomingMsg{Message: Message{ID: "source", Channel: m.name, Nick: "reader", Text: "See " + sharedTarget}})
			if len(*calls) != 0 {
				t.Fatalf("a held message should use no preview lookup: %+v", *calls)
			}
			frame := view(m)
			if !strings.Contains(frame, "↗ #yolo-skill · qa: recent release") {
				t.Fatalf("older page=%v, preview lookups=%d, visible raw link=%v", history, len(*calls), strings.Contains(frame, sharedTarget))
			}
		})
	}
}

func TestFetchedReferenceWaitsForParticipantsPanel(t *testing.T) {
	m, calls := referenceLookupModel(t)
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 18})
	press(m, 'p', tea.ModCtrl)
	if !m.rosterOverlay {
		t.Fatal("panel not open")
	}
	m.opts.FetchReference = m.opts.LookupReference
	m.Update(IncomingMsg{Message: Message{ID: "source", Channel: m.name, Nick: "reader", Text: sharedTarget}})
	frame := view(m)
	if strings.Contains(frame, sharedTarget) || !strings.Contains(frame, "PARTICIPANTS") {
		t.Fatalf("fixture didn't cover reference: %s", frame)
	}
	if len(*calls) > 0 {
		t.Errorf("preview issued %d request(s) behind full-width Participants", len(*calls))
	}
	press(m, 'p', tea.ModCtrl)
	if len(*calls) != 1 || !strings.Contains(view(m), sharedTarget) {
		t.Fatalf("expected one after revealing reference, got %d", len(*calls))
	}
}

func TestFetchedReferenceStopsInCompactChat(t *testing.T) {
	m, calls := referenceLookupModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.opts.FetchReference = m.opts.LookupReference
	m.Update(IncomingMsg{Message: Message{ID: "source", Channel: m.name, Nick: "reader", Text: sharedTarget}})
	if len(*calls) != 1 {
		t.Fatal("no visible lookup")
	}
	req := (*calls)[0]
	m.Update(tea.WindowSizeMsg{Width: 19, Height: 12})
	if strings.Contains(view(m), sharedTarget) {
		t.Fatal("visible reference in compact chat")
	}
	m.Update(ReferenceLookupMsg{ID: req.ID, Channel: req.Channel})
	if len(*calls) != 1 {
		t.Fatalf("after hidden, issued next lookup in %s", (*calls)[1].Channel)
	}
}

func TestFetchedReferencePreservesVerifiedFileSummary(t *testing.T) {
	file := ArtifactRef{ID: "00000000-0000-4000-8000-000000000002", Name: "a.png", Bytes: 2048, SHA256: strings.Repeat("a", 64)}
	const body = "[Image #1] Hold release."
	const choices = "\n\n```choices\nShip?\n- Yes\n- No\n```"
	for _, tc := range []struct {
		name, text, summary string
		artifact            *ArtifactRef
		attachments         []AttachmentRef
	}{
		{name: "attachment and question fence", text: body + choices, summary: artifactLabel(&file) + " Hold release.", attachments: []AttachmentRef{{ArtifactRef: file, At: 0}}},
		{name: "attachment", text: body, summary: artifactLabel(&file) + " Hold release.", attachments: []AttachmentRef{{ArtifactRef: file, At: 0}}},
		{name: "artifact", text: "file announcement", summary: artifactLabel(&file), artifact: &file},
		{name: "typed placeholder", text: body, summary: body},
		{name: "typed placeholder and question fence", text: body + choices, summary: "Ship?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := filterModel(t)
			m.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
			m.Update(MembershipMsg{Channel: "#space", State: "joined"})
			var calls []HistoryRequest
			m.opts.FetchReference = func(r HistoryRequest) tea.Cmd {
				calls = append(calls, r)
				return nil
			}
			m.Update(IncomingMsg{Message: Message{ID: "source", Channel: "#space", Account: "mo", Nick: "opus",
				Text: "Read " + sharedTarget + "\n\n| Link | Status |\n|---|---|\n| " + sharedTarget + " | Ready |"}})
			if len(calls) != 1 || !calls[0].Preview || calls[0].Lookup != refTarget {
				t.Fatalf("expected exact preview lookup: %+v", calls)
			}
			parent := Message{ID: refTarget, Channel: "#space", Account: "mq", Nick: "qa", Text: tc.text, Artifact: tc.artifact, Attachments: tc.attachments}
			m.Update(ReferenceLookupMsg{ID: calls[0].ID, Channel: calls[0].Channel, Message: parent})
			previewLines := func() []string {
				var labels []string
				for _, line := range m.body(&m.messages[m.indexOf("server:source")], m.lastTextWidth).lines {
					if len(line.Subs) == 0 {
						continue
					}
					labels = append(labels, line.Text)
					for _, p := range line.Pieces {
						if p.Act.Kind != actNone && (p.Act.Kind != actRef || p.Act.Value != refTarget) {
							t.Errorf("preview acquired another action: %+v", p.Act)
						}
					}
				}
				return labels
			}
			view(m)
			fetched := previewLines()
			if got := m.fetchedReference(refTarget); got.msg == nil || m.messageSummary(got.msg) != tc.summary {
				if got.msg == nil {
					t.Fatal("lookup failed")
				}
				t.Errorf("fetched summary %q, want %q", m.messageSummary(got.msg), tc.summary)
			}
			if len(fetched) != 2 || len(targetCells(m, actRef, refTarget)) != 2 || len(m.Messages()) != 1 {
				t.Fatalf("expected inline and table references only: %q", fetched)
			}
			m.Update(IncomingMsg{Message: parent})
			view(m)
			if loaded := previewLines(); !slices.Equal(fetched, loaded) {
				t.Errorf("fetched previews %q differ from loaded %q", fetched, loaded)
			}
		})
	}
}
