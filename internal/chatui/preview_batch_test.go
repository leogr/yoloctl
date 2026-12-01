package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// manyImages is one message holding n pasted images, p1.png to pn.png, each
// on its own line after head lines of text.
func manyImages(id string, n, head int) Message {
	var text strings.Builder
	for i := range head {
		fmt.Fprintf(&text, "line %d before the pictures\n", i+1)
	}
	msg := Message{ID: id, Channel: "#space", Account: "mother", Nick: "other"}
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&text, "picture %d: ", i)
		at := text.Len()
		fmt.Fprintf(&text, "[Image #%d]\n", i)
		msg.Attachments = append(msg.Attachments, AttachmentRef{
			ArtifactRef: ArtifactRef{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i), Name: fmt.Sprintf("p%d.png", i), Bytes: 2048},
			At:          at,
		})
	}
	msg.Text = strings.TrimSuffix(text.String(), "\n")
	return msg
}

func requested(h *previewHost) []string {
	var names []string
	for _, r := range h.requests {
		if !r.Auto {
			names = append(names, "manual "+r.Artifact.Name)
			continue
		}
		names = append(names, r.Artifact.Name)
	}
	return names
}

func wantAsked(t *testing.T, h *previewHost, names ...string) {
	t.Helper()
	if got := strings.Join(requested(h), " "); got != strings.Join(names, " ") {
		t.Fatalf("asked %q, want %q", got, strings.Join(names, " "))
	}
}

// leogr's case: one message holding three images at limit 5 shows all
// three by itself, the last first, one at a time, each asked when the host
// answers the one before (no key, mouse or resize in between).
func TestOneMessageShowsItsPicturesOneAtATime(t *testing.T) {
	m, h := autoModel(t, 5)
	m.Update(IncomingMsg{Message: manyImages("b1eb4b77-cfbd-4b90-aec6-538014c4108d", 3, 0)})
	wantAsked(t, h, "p3.png")
	ready(m, h.requests[0], "t3")
	wantAsked(t, h, "p3.png", "p2.png")
	m.Update(PreviewErrorMsg{Request: h.requests[1].Request, Code: "too_large"})
	wantAsked(t, h, "p3.png", "p2.png", "p1.png")
	ready(m, h.requests[2], "t1")
	wantAsked(t, h, "p3.png", "p2.png", "p1.png")
}

// The limit caps a message's pictures, counted from its last: limit 1 is
// today's behaviour; seven images at limit 5 leave the first two on Show.
func TestTheLimitCapsOneMessagesPictures(t *testing.T) {
	for _, c := range []struct {
		limit, images int
		want          []string
	}{
		{1, 3, []string{"p3.png"}},
		{2, 3, []string{"p3.png", "p2.png"}},
		{5, 7, []string{"p7.png", "p6.png", "p5.png", "p4.png", "p3.png"}},
	} {
		t.Run(fmt.Sprintf("limit%d-images%d", c.limit, c.images), func(t *testing.T) {
			m, h := autoModel(t, c.limit)
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 60})
			m.View()
			m.Update(IncomingMsg{Message: manyImages("b2eb4b77-cfbd-4b90-aec6-538014c4108d", c.images, 0)})
			for i := 0; i < len(h.requests) && i < 10; i++ {
				ready(m, h.requests[i], fmt.Sprint("t", i))
			}
			wantAsked(t, h, c.want...)
		})
	}
}

// A picture the person hid is not asked again, and does not let one more
// of the message in.
func TestAHiddenPictureLetsNoOtherIn(t *testing.T) {
	m, h := autoModel(t, 2)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 60})
	m.View()
	msg := manyImages("b3eb4b77-cfbd-4b90-aec6-538014c4108d", 3, 0)
	m.Update(IncomingMsg{Message: msg})
	wantAsked(t, h, "p3.png")
	ready(m, h.requests[0], "t3")
	wantAsked(t, h, "p3.png", "p2.png")
	ready(m, h.requests[1], "t2")
	runCmd(m.togglePreview(&m.messages[len(m.messages)-1], 2)) // the person hides p3
	m.Update(tea.WindowSizeMsg{Width: 99, Height: 60})
	m.View()
	m.Update(IncomingMsg{Message: Message{ID: "plain-after", Channel: "#space", Account: "mother", Nick: "other", Text: "a line"}})
	m.View()
	wantAsked(t, h, "p3.png", "p2.png")
}

// A tall last picture that fills a short pane does not drop the pictures
// that were in view when the message arrived; one that was off screen then
// stays manual.
func TestATallPictureKeepsTheOthersInTheBatch(t *testing.T) {
	m, h := autoModel(t, 5)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 16})
	m.View()
	// p1, twenty lines of text, then p2 to p4: p1 is above the view when the
	// message arrives, p2 to p4 are in it.
	msg := manyImages("b4eb4b77-cfbd-4b90-aec6-538014c4108d", 4, 0)
	gap := strings.Repeat("a line between the pictures\n", 20)
	cut := strings.Index(msg.Text, "picture 2: ")
	msg.Text = msg.Text[:cut] + gap + msg.Text[cut:]
	for i := 1; i < len(msg.Attachments); i++ {
		msg.Attachments[i].At += len(gap)
	}
	m.Update(IncomingMsg{Message: msg})
	inView := m.newestImageChipsInView()
	if strings.Join(inView, " ") != "3 2 1" {
		t.Fatalf("in view at arrival: %v (the test needs p1 off screen)", inView)
	}
	wantAsked(t, h, "p4.png")
	// p4 is as tall as the pane allows: the other pictures leave the view.
	r := h.requests[0]
	m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "t4", ID: 1, Cols: 10, Rows: r.Rows})
	m.View()
	if strings.Contains(view(m), "p2.png") {
		t.Fatalf("p2's chip is still in view; the test needs it pushed out:\n%s", view(m))
	}
	wantAsked(t, h, "p4.png", "p3.png")
	ready(m, h.requests[1], "t3")
	wantAsked(t, h, "p4.png", "p3.png", "p2.png")
	ready(m, h.requests[2], "t2")
	wantAsked(t, h, "p4.png", "p3.png", "p2.png")
}

// newestImageChipsInView is newestImageChips on the frame about to be drawn,
// as attachment indexes.
func (m *Model) newestImageChipsInView() []string {
	rows := m.transcript(m.transcriptWidth())
	_, chips := m.newestImageChips(rows, max(len(rows)-m.lastBodyHeight, 0))
	var out []string
	for _, k := range chips {
		out = append(out, fmt.Sprint(k))
	}
	return out
}

// Scrolling up to older messages ends the batch, and so does another
// channel: the rest of the message's pictures stay on Show.
func TestLeavingTheLatestMessagesEndsTheBatch(t *testing.T) {
	for _, leave := range []string{"scroll", "channel"} {
		t.Run(leave, func(t *testing.T) {
			m, h := autoModel(t, 5)
			m.Update(CatalogMsg{Generation: 1, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}}, Applied: true})
			m.Update(MembershipMsg{Channel: "#space", State: "joined"})
			m.Update(MembershipMsg{Channel: "#build", State: "joined"})
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
			for i := range 30 {
				m.Update(IncomingMsg{Message: Message{ID: fmt.Sprintf("earlier-%02d", i), Channel: "#space", Account: "mother", Nick: "other", Text: "an earlier line"}})
			}
			m.View()
			m.Update(IncomingMsg{Message: manyImages("b5eb4b77-cfbd-4b90-aec6-538014c4108d", 3, 0)})
			wantAsked(t, h, "p3.png")
			switch leave {
			case "scroll":
				press(m, tea.KeyPgUp, 0)
				if m.follow {
					t.Fatal("PgUp did not leave the latest messages")
				}
			case "channel":
				alt(m, '2')
				view(m)
				alt(m, '1')
				if m.name != "#space" {
					t.Fatalf("back on %s", m.name)
				}
			}
			ready(m, h.requests[0], "t3")
			m.follow = true
			m.Update(IncomingMsg{Message: Message{ID: "plain-after", Channel: "#space", Account: "mother", Nick: "other", Text: "a line"}})
			m.View()
			wantAsked(t, h, "p3.png")
		})
	}
}

// archyAstra (plan r2 review): message A asks its pictures one at a time;
// a newer image message B ends A's batch. A2, already asked, still opens;
// B1 is asked next; A1 stays on Show.
func TestANewerImageMessageTakesOverAfterTheOutstandingReply(t *testing.T) {
	m, host := autoModel(t, 5)
	a := twoImages()
	a.Text += "\nthird [Image #3]"
	a.Attachments = append(a.Attachments, AttachmentRef{
		ArtifactRef: ArtifactRef{ID: "00000000-0000-4000-8000-000000000003", Name: "three.png", Bytes: 2048},
		At:          strings.Index(a.Text, "[Image #3]"),
	})
	b := imageMsg("bbeb4b77-cfbd-4b90-aec6-538014c41077", "new.png", strings.Repeat("b", 64))

	m.Update(IncomingMsg{Message: a})
	wantAsked(t, host, "three.png")
	ready(m, host.requests[0], "a3")
	wantAsked(t, host, "three.png", "two.png")
	m.Update(IncomingMsg{Message: b})
	wantAsked(t, host, "three.png", "two.png")
	ready(m, host.requests[1], "a2")
	wantAsked(t, host, "three.png", "two.png", "new.png")
	ready(m, host.requests[2], "b1")
	wantAsked(t, host, "three.png", "two.png", "new.png")
	if p := m.previewOf(messageKey(a), 1); p == nil || p.token != "a2" {
		t.Fatal("late A2 did not open")
	}
	if p := m.previewOf(messageKey(a), 0); p != nil {
		t.Fatal("A1 should remain manual")
	}
}

// An older message with pictures above the newest image message gets no
// new automatic request.
func TestAnOlderImageMessageGetsNothing(t *testing.T) {
	// Both messages are in the room before the host says it can show
	// images, so neither was ever the newest one alone.
	m, h := previewModel(t)
	m.opts.PreviewLimit = 5
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 60})
	m.Update(IncomingMsg{Message: manyImages("b6eb4b77-cfbd-4b90-aec6-538014c4108d", 2, 0)})
	m.Update(IncomingMsg{Message: imageMsg("b7eb4b77-cfbd-4b90-aec6-538014c4108d", "newest.png", strings.Repeat("7", 64))})
	m.View()
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	wantAsked(t, h, "newest.png")
	ready(m, h.requests[0], "n")
	wantAsked(t, h, "newest.png")
}
