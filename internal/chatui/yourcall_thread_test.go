package chatui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func replyIn(m *Model, channel, id, account, nick, text, parent string, at time.Time) {
	m.Update(IncomingMsg{Message: Message{ID: id, Channel: channel, Account: account, Nick: nick, Text: text, ReplyTo: parent, Time: at}})
}

// yourCallDetailLines is the detail's text, one line per row as last drawn.
func yourCallDetailLines(m *Model) []string {
	var out []string
	for _, r := range m.yourCall.detailRows {
		var b strings.Builder
		for _, x := range r.runs {
			b.WriteString(x.Text)
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return out
}

// threadLine is the first detail line holding text, or -1.
func threadLine(lines []string, text string) int {
	return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, text) })
}

// questionThreadRoom is a question in #space with its thread: two replies, one to
// the question and one to that reply, among messages that are not in it.
func questionThreadRoom(m *Model) {
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship it?"), t0)
	arriveIn(m, "#space", "other", "qa", "qa", "unrelated status", t0.Add(time.Minute))
	replyIn(m, "#space", "r1", "qa", "qa", "tests are green", "q", t0.Add(2*time.Minute))
	replyIn(m, "#space", "x", "qa", "qa", "a reply elsewhere", "other", t0.Add(3*time.Minute))
	replyIn(m, "#space", "r2", "sol", "sol", "then after the smoke", "r1", t0.Add(4*time.Minute))
	replyIn(m, "#space", "orphan", "qa", "qa", "a reply to a message not loaded", "gone", t0.Add(5*time.Minute))
	replyIn(m, "#space", "under", "sol", "sol", "under that reply", "orphan", t0.Add(6*time.Minute))
}

// A question's detail is its thread: the question, then each loaded message
// whose reply chain reaches it, oldest first; a reply to a reply names it.
// Messages outside the thread, and chains that stop at a message that is not
// loaded, are not in it. The actions follow the whole thread.
func TestYourCallDetailIsTheQuestionThread(t *testing.T) {
	for _, width := range []int{120, 80} { // at the split and below it
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, _ := yourCallModel(t)
			m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
			questionThreadRoom(m)
			m.openYourCall()
			if !m.yourCallSplit() {
				press(m, tea.KeyEnter, 0) // below the split the detail opens
			}
			view(m)
			lines := yourCallDetailLines(m)
			q, r1, r2 := threadLine(lines, "Ship it?"), threadLine(lines, "tests are green"), threadLine(lines, "then after the smoke")
			if q < 0 || r1 <= q || r2 <= r1 {
				t.Fatalf("thread order: question %d, reply %d, reply to it %d:\n%s", q, r1, r2, strings.Join(lines, "\n"))
			}
			if label := threadLine(lines, "↳ qa: tests are green"); label < r1 || label > r2 {
				t.Fatalf("the reply to a reply does not name it (label at %d):\n%s", label, strings.Join(lines, "\n"))
			}
			for _, out := range []string{"unrelated status", "a reply elsewhere", "a reply to a message not loaded", "under that reply"} {
				if threadLine(lines, out) >= 0 {
					t.Fatalf("%q is not in the thread:\n%s", out, strings.Join(lines, "\n"))
				}
			}
			if w := threadLine(lines, writeReplyLabel); w <= r2 || threadLine(lines, "Open message") <= w {
				t.Fatalf("the actions do not follow the thread:\n%s", strings.Join(lines, "\n"))
			}
			for _, l := range screen(m) {
				if m.widthMethod.StringWidth(l) > width {
					t.Fatalf("a line wider than %d: %q", width, l)
				}
			}
		})
	}
}

// questionThread leaves out a cycle and a chain to a message not loaded, and
// never loops on them.
func TestQuestionThreadIgnoresCyclesAndUnknownParents(t *testing.T) {
	m, _ := yourCallModel(t)
	questionThreadRoom(m)
	replyIn(m, "#space", "a", "qa", "qa", "cycle a", "b", t0.Add(7*time.Minute))
	replyIn(m, "#space", "b", "qa", "qa", "cycle b", "a", t0.Add(8*time.Minute))
	replyIn(m, "#space", "self", "qa", "qa", "self reply", "self", t0.Add(9*time.Minute))
	v := m.view("#space")
	q := v.messages[slices.IndexFunc(v.messages, func(msg Message) bool { return msg.ID == "q" })]
	msgs, hole := questionThread(v, q)
	var ids []string
	for _, msg := range msgs {
		ids = append(ids, msg.ID)
	}
	if !slices.Equal(ids, []string{"q", "r1", "r2"}) || hole {
		t.Fatalf("thread %v hole %v, want [q r1 r2] and no hole", ids, hole)
	}
}

// A question in a paged-back window whose end does not reach the live list:
// replies may be in the messages between, so one line says so, between the
// replies loaded in the window and those in the live list. A window joined
// to the live list has no such line.
func TestYourCallThreadNamesTheHoleBeforeTheLiveList(t *testing.T) {
	old := Message{ID: "old", Channel: "#build", Account: "sol", Nick: "sol", Text: question("human", "Old question?"), Time: t0, Delivery: Confirmed}
	early := Message{ID: "early", Channel: "#build", Account: "qa", Nick: "qa", Text: "early reply", ReplyTo: "old", Time: t0.Add(time.Minute), Delivery: Confirmed}
	for _, joined := range []bool{false, true} {
		t.Run(fmt.Sprint("joined=", joined), func(t *testing.T) {
			m, _ := yourCallModel(t)
			arriveIn(m, "#build", "current", "qa", "qa", "Latest", t0.Add(time.Hour))
			replyIn(m, "#build", "late", "qa", "qa", "late reply", "old", t0.Add(2*time.Hour))
			page := []Message{old, early}
			if joined {
				current := m.view("#build").messages[0]
				current.Delivery = Confirmed
				page = append(page, current)
			}
			m.within("#build", func() { m.showWindow(page) })
			v := m.view("#build")
			if _, hole := questionThread(v, old); hole == joined {
				t.Fatalf("hole %v with the window joined %v", hole, joined)
			}
			m.openYourCall()
			view(m)
			lines := yourCallDetailLines(m)
			q, e, l := threadLine(lines, "Old question?"), threadLine(lines, "early reply"), threadLine(lines, "late reply")
			gap := threadLine(lines, "Earlier replies are not loaded in #build")
			if q < 0 || e <= q || l <= e {
				t.Fatalf("thread order: question %d, early %d, late %d:\n%s", q, e, l, strings.Join(lines, "\n"))
			}
			switch {
			case joined && gap >= 0:
				t.Fatalf("a joined window shows the gap line:\n%s", strings.Join(lines, "\n"))
			case !joined && (gap <= e || gap >= l):
				t.Fatalf("the gap line is not between the window's and the live list's replies (%d):\n%s", gap, strings.Join(lines, "\n"))
			}
		})
	}
}

// A reply's link, author and command card do nothing in the thread, as in
// the question's context; the channel's own transcript keeps them.
func TestYourCallThreadIsInertAndLeavesTheTranscript(t *testing.T) {
	m, _ := yourCallModel(t)
	questionThreadRoom(m)
	replyIn(m, "#space", "link", "qa", "qa", "logs at https://example.org/run/7\n```yoloctl\nbox list\n```", "q", t0.Add(10*time.Minute))
	m.openYourCall()
	view(m)
	if threadLine(yourCallDetailLines(m), "https://example.org/run/7") < 0 {
		t.Fatalf("the reply with the link is not in the thread:\n%s", strings.Join(yourCallDetailLines(m), "\n"))
	}
	for _, r := range m.yourCall.detailRows {
		for _, x := range r.runs {
			if x.Act.Kind != actNone && x.Act.Kind != actYourCall {
				t.Fatalf("a live action in the detail: %q %+v", x.Text, x.Act)
			}
		}
	}
	press(m, tea.KeyEscape, 0)
	view(m)
	found := false
	for _, r := range m.lastTranscript {
		for _, x := range r.runs {
			if x.Act.Kind == actLink && strings.Contains(x.Act.Value, "example.org/run/7") {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("drawing the thread took the link out of the channel's transcript")
	}
}

// A long thread scrolls with the wheel over the detail, and the list stays.
func TestYourCallWheelScrollsTheThread(t *testing.T) {
	m, _ := yourCallModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 16})
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship it?"), t0)
	for i := range 12 {
		replyIn(m, "#space", fmt.Sprint("r", i), "qa", "qa", fmt.Sprint("reply number ", i), "q", t0.Add(time.Duration(i+1)*time.Minute))
	}
	m.openYourCall()
	view(m)
	if len(m.yourCall.detailRows) <= m.yourCall.height {
		t.Fatalf("the thread fits (%d rows in %d): no scroll to test", len(m.yourCall.detailRows), m.yourCall.height)
	}
	list := listPart(m)
	before := m.yourCall.detailScroll
	m.yourCallWheel(m.yourCall.left+yourCallListWidth+5, m.yourCall.top+2, false)
	view(m)
	if m.yourCall.detailScroll <= before {
		t.Fatalf("the wheel did not scroll the thread: %d then %d", before, m.yourCall.detailScroll)
	}
	if !slices.Equal(listPart(m), list) {
		t.Fatal("scrolling the thread moved the list")
	}
}

// drawThread opens Your call at width and returns the drawn view, with the
// detail open below the split.
func drawThread(m *Model, width int) string {
	m.Update(tea.WindowSizeMsg{Width: width, Height: 45})
	m.openYourCall()
	if !m.yourCallSplit() {
		press(m, tea.KeyEnter, 0)
	}
	return view(m)
}

// A reply that asks its own question shows its prompt and answers as text;
// the answer buttons stay those of the selected question.
func TestYourCallThreadShowsANestedQuestionAsText(t *testing.T) {
	for _, width := range []int{40, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, _ := yourCallModel(t)
			arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship?"), t0)
			replyIn(m, "#space", "p", "qa", "qa", "Deployment logistics\n```choices\nWhich region?\n- East\n- West\n```", "q", t0.Add(time.Minute))
			f := drawThread(m, width)
			for _, want := range []string{"Deployment logistics", "Which region?", "East", "West"} {
				if !strings.Contains(f, want) {
					t.Fatalf("%q missing from the thread:\n%s", want, f)
				}
			}
			lines := yourCallDetailLines(m)
			if region, write := threadLine(lines, "Which region?"), threadLine(lines, writeReplyLabel); region < 0 || write <= region {
				t.Fatalf("the nested question is not above the actions:\n%s", strings.Join(lines, "\n"))
			}
			for _, r := range m.yourCall.detailRows {
				for _, x := range r.runs {
					if x.Act.Kind == actYourCall && (strings.Contains(x.Act.Value, "East") || strings.Contains(x.Act.Value, "West")) {
						t.Fatalf("the nested answers are buttons: %+v", x.Act)
					}
				}
			}
		})
	}
}

// A reply to a reply names its parent wherever the parent is loaded: here
// the question is in a paged-back window and both replies in the live list.
func TestYourCallThreadNamesAParentInTheOtherList(t *testing.T) {
	for _, width := range []int{40, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			r := newJumpRig(t, "#space")
			m := r.m
			m.Update(SessionMsg{Account: "mh", Nick: "human"})
			q := Message{ID: mid(25), Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Ship?"), Time: t0}
			replyIn(m, "#space", mid(900), "qa", "qa", "green build", q.ID, t0.Add(time.Hour))
			replyIn(m, "#space", mid(901), "dev", "dev", "running the smoke", mid(900), t0.Add(2*time.Hour))
			r.jump(q.ID, "#space", []Message{q})
			f := drawThread(m, width)
			if !strings.Contains(f, "↳ qa: green build") || strings.Contains(f, "earlier message") {
				t.Fatalf("the reply to a reply does not name its loaded parent:\n%s", f)
			}
		})
	}
}

// An own reply in the live list and the same message in a history page that
// overlaps it are one message: the thread shows it once.
func TestYourCallThreadShowsAnOwnReplyOnce(t *testing.T) {
	for _, overlap := range []bool{false, true} {
		t.Run(fmt.Sprint("overlap=", overlap), func(t *testing.T) {
			r := newJumpRig(t, "#space")
			m := r.m
			m.Update(SessionMsg{Account: "mh", Nick: "human"})
			q := Message{ID: mid(1), Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Ship?"), Time: t0}
			p := Message{ID: mid(2), Channel: "#space", Account: "qa", Nick: "qa", Text: "verify the build", ReplyTo: q.ID, Time: t0.Add(time.Minute)}
			for _, msg := range []Message{q, p} {
				m.Update(IncomingMsg{Message: msg})
			}
			var sends []Outgoing
			m.opts.Send = func(o Outgoing) tea.Cmd { sends = append(sends, o); return nil }
			m.replyTo = p.ID
			paste(m, "ran the smoke")
			runCmd(press(m, tea.KeyEnter, 0))
			if len(sends) != 1 || sends[0].ReplyTo != p.ID {
				t.Fatalf("sends %+v", sends)
			}
			m.Update(DeliveryMsg{ID: sends[0].ID, MessageID: mid(3), State: Confirmed})
			own := Message{ID: mid(3), ClientID: sends[0].ID, Channel: "#space", Account: "mh", Nick: "human", Text: "ran the smoke", ReplyTo: p.ID, Time: t0.Add(2 * time.Minute)}
			m.Update(IncomingMsg{Message: own})
			r.arrive("#space", 4, maxMessages+1)
			if m.holds(q.ID) || !m.holds(p.ID) || !m.holds(own.ID) {
				t.Fatal("the question should have left the live list, the replies not")
			}
			own.ClientID = ""
			page := []Message{q, p}
			if overlap {
				page = append(page, own)
			}
			r.jump(q.ID, "#space", page)
			if n := strings.Count(drawThread(m, 120), "ran the smoke"); n != 1 {
				t.Fatalf("the own reply is drawn %d times", n)
			}
		})
	}
}

// A reply that was not sent, or whose delivery is uncertain, keeps the
// reason under it in the thread, as the transcript does, after the notice
// that first said it has cleared.
func TestYourCallThreadKeepsAReplyDeliveryReason(t *testing.T) {
	for _, width := range []int{40, 120} {
		for _, tc := range []struct {
			state         Delivery
			label, reason string
		}{
			{Rejected, "not sent", "Channel is read-only"},
			{Uncertain, "uncertain", "Connection lost before receipt"},
		} {
			t.Run(fmt.Sprint(width, "-", tc.label), func(t *testing.T) {
				m, sends := yourCallModel(t)
				m.Update(tea.WindowSizeMsg{Width: width, Height: 36})
				arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship?"), t0)
				m.openYourCall()
				if !m.yourCallSplit() {
					press(m, tea.KeyEnter, 0)
				}
				x, y := screenCell(t, m, writeReplyLabel)
				runCmd(click(m, x, y))
				paste(m, "Checked the build")
				runCmd(press(m, tea.KeyEnter, 0))
				if len(*sends) != 1 || (*sends)[0].ReplyTo != "q" {
					t.Fatalf("sends %+v", *sends)
				}
				m.Update(DeliveryMsg{ID: (*sends)[0].ID, Channel: "#space", State: tc.state, Err: errors.New(tc.reason)})
				m.clearNotice()
				if f := view(m); !strings.Contains(f, tc.reason) {
					t.Fatalf("the transcript lost the reason:\n%s", f)
				}
				f := drawThread(m, width)
				if !strings.Contains(f, "Checked the build") || !strings.Contains(f, tc.label) || !strings.Contains(f, tc.reason) {
					t.Fatalf("the thread lost the reply, its state or its reason:\n%s", f)
				}
				lines := yourCallDetailLines(m)
				if reply, reason := threadLine(lines, "Checked the build"), threadLine(lines, tc.reason); reason <= reply {
					t.Fatalf("the reason is not under the reply:\n%s", strings.Join(lines, "\n"))
				}
			})
		}
	}
}
