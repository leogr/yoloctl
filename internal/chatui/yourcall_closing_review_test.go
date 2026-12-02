package chatui

import (
	"strings"
	"testing"
	"time"
)

// Use the wire UUID-to-reference mapping; the package's usual fixtures use
// short names and install a test mapping in init.
func reviewRealRefs(t *testing.T) {
	t.Helper()
	saved := shareRefOf
	shareRefOf = compactRef
	t.Cleanup(func() { shareRefOf = saved })
}

const reviewRoot = "0b5b807d-264e-4204-a8c0-227cff002001"
const reviewSecond = "0b5b807d-264e-4204-a8c0-227cff002002"

func TestYourCallReviewFirstConfirmedCloseOwnsTranscriptChip(t *testing.T) {
	reviewRealRefs(t)
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", reviewRoot, "sol", "sol", question("human", "Ship it?"), t0)
	reply(m, "0b5b807d-264e-4204-a8c0-227cff002003", "sol", "sol", "", doneFor(reviewRoot), t0.Add(time.Minute))
	if len(rowIDs(m)) != 0 || !strings.Contains(view(m), "✓ Done") {
		t.Fatal("first close did not take effect")
	}
	reply(m, "0b5b807d-264e-4204-a8c0-227cff002004", "mh", "human", "", closeMarkText("dismissed", refFor(reviewRoot)), t0.Add(2*time.Minute))
	frame := view(m)
	if strings.Contains(frame, "— Dismissed") || !strings.Contains(frame, "Question already closed · Ship it?") {
		t.Fatalf("a later close should show the neutral outcome:\n%s", frame)
	}
}

func TestYourCallReviewCloseNamesOnlyOneOfTwoQuestions(t *testing.T) {
	reviewRealRefs(t)
	m, sends := yourCallModel(t)
	arriveIn(m, "#space", reviewRoot, "sol", "sol", question("human", "Ship it?"), t0)
	reply(m, reviewSecond, "sol", "sol", reviewRoot, question("human", "Publish too?"), t0.Add(time.Minute))
	reply(m, "0b5b807d-264e-4204-a8c0-227cff002003", "mh", "human", reviewRoot, doneFor(reviewSecond), t0.Add(2*time.Minute))
	rows, _ := m.yourCallRows()
	if len(rows) != 1 || rows[0].key.id != reviewRoot {
		t.Fatalf("unexpected rows %v", rowIDs(m))
	}
	m.openYourCall()
	frame := view(m)
	reviewClickRootYes(t, m)
	if rows[0].stage != stageOpen || len(*sends) != 1 || (*sends)[0].ReplyTo != reviewRoot {
		t.Fatalf("remaining question stage=%v (open=%v), Yes sent %d; frame:\n%s", rows[0].stage, stageOpen, len(*sends), frame)
	}
}

func TestYourCallReviewScannedCloseSurvivesJumpAwayAndBack(t *testing.T) {
	reviewRealRefs(t)
	m, requests := holeModel(t)
	v := m.views["#space"]
	q := v.messages[0]
	q.ID = reviewRoot
	m.showWindow([]Message{q})
	k := questionKey{"#space", reviewRoot}
	tk := func() string {
		rows, _ := m.yourCallRows()
		for _, r := range rows {
			if r.key == k {
				return map[callStage]string{stageOpen: "open", stageUnknown: "unknown", stageResolving: "in resolution"}[r.stage]
			}
		}
		return "closed"
	}
	if got := tk(); got != "unknown" {
		t.Fatal(got)
	}
	runCmd(m.loadNewer(k))
	close := Message{ID: reviewSecond, Channel: "#space", Account: q.Account, Nick: q.Nick, Time: t0.Add(time.Minute), Text: doneFor(q.ID)}
	page(m, (*requests)[0], close, v.liveMessages()[0])
	if got := tk(); got != "closed" {
		t.Fatal("first scan", got)
	}
	m.endWindow()
	arriveIn(m, "#space", "0b5b807d-264e-4204-a8c0-227cff002010", "sol", "sol", "fresh live traffic", t0.Add(time.Hour+time.Minute))
	m.openYourCall()
	_ = view(m)
	if rows := rowIDs(m); len(rows) != 0 {
		t.Fatal("live list unexpectedly holds old question", rows)
	}
	m.showWindow([]Message{q})
	if got := tk(); got != "closed" {
		t.Fatalf("return to same historical question: %s (%d scans)", got, len(*requests))
	}
}

func TestYourCallReviewFirstMarksForSeparateQuestions(t *testing.T) {
	reviewRealRefs(t)
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", reviewRoot, "sol", "sol", question("human", "Ship it?"), t0)
	arriveIn(m, "#space", reviewSecond, "sol", "sol", question("human", "Publish too?"), t0.Add(time.Minute))
	reply(m, "0b5b807d-264e-4204-a8c0-227cff002003", "sol", "sol", "", doneFor(reviewRoot), t0.Add(2*time.Minute))
	reply(m, "0b5b807d-264e-4204-a8c0-227cff002004", "mh", "human", "", closeMarkText("dismissed", refFor(reviewSecond)), t0.Add(3*time.Minute))
	frame := view(m)
	if len(rowIDs(m)) != 0 || !strings.Contains(frame, "✓ Done") || !strings.Contains(frame, "— Dismissed") {
		t.Fatal(frame)
	}
}

func TestYourCallReviewRootActionWhenStandaloneMarkClosesChild(t *testing.T) {
	reviewRealRefs(t)
	m, sends := yourCallModel(t)
	arriveIn(m, "#space", reviewRoot, "sol", "sol", question("human", "Ship it?"), t0)
	reply(m, reviewSecond, "sol", "sol", reviewRoot, question("human", "Publish too?"), t0.Add(time.Minute))
	reply(m, "0b5b807d-264e-4204-a8c0-227cff002003", "mh", "human", "", doneFor(reviewSecond), t0.Add(2*time.Minute))
	m.openYourCall()
	reviewClickRootYes(t, m)
	if len(*sends) != 1 || (*sends)[0].ReplyTo != reviewRoot {
		t.Fatal(*sends)
	}
}

func reviewClickRootYes(t *testing.T, m *Model) {
	t.Helper()
	frame := view(m)
	for y, line := range strings.Split(frame, "\n") {
		if !strings.Contains(line, "Write a reply") {
			continue
		}
		// The button is " Yes ", or "▸Yes " when focused: click its Y.
		for _, label := range []string{" Yes ", "▸Yes "} {
			if at := strings.Index(line, label); at >= 0 {
				x := m.widthMethod.StringWidth(line[:at])
				runCmd(click(m, x+1, y))
				return
			}
		}
	}
	t.Fatalf("no Yes button beside Write a reply in:\n%s", frame)
}

// archyAstra's fixture (S2 replay 164b3cfb): Close and Dismiss as not needed
// on a question answered in the transcript send the mark, as on an open one.
func TestYourCallReviewCloseFromAnsweredDetail(t *testing.T) {
	for _, a := range []struct{ label, outcome string }{
		{"Close", "ack"},
		{"Dismiss as not needed", "dismissed"},
	} {
		for _, stage := range []string{"open", "answered"} {
			t.Run(stage+"/"+a.outcome, func(t *testing.T) {
				m, sent := yourCallModel(t)
				arriveIn(m, "#space", "q", "sol", "sol", question("human", "Finished?"), t0)
				clickLabel := func(text string) {
					t.Helper()
					x, y := screenCell(t, m, text)
					runCmd(click(m, x, y))
				}
				confirm := func(o Outgoing, id string, at time.Time) {
					m.Update(IncomingMsg{Message: Message{
						ID: id, ClientID: o.ID, Channel: o.Channel, Account: "mh", Nick: "human",
						Text: o.Text, ReplyTo: o.ReplyTo, Time: at,
					}})
				}
				if stage == "answered" {
					clickLabel("Yes")
					if len(*sent) != 1 || (*sent)[0].Text != "Yes" || (*sent)[0].ReplyTo != "q" {
						t.Fatalf("clicking Yes sent %+v", *sent)
					}
					confirm((*sent)[0], "answer", t0.Add(time.Minute))
					if stageOf(m) != "in resolution" {
						t.Fatalf("confirmed Yes left stage %q", stageOf(m))
					}
				}
				m.openYourCall()
				before := len(*sent)
				clickLabel(a.label)
				if got := len(*sent) - before; got != 1 {
					t.Fatalf("%s on %s sent %d status marks; stage now %q", a.label, stage, got, stageOf(m))
				}
				mark := (*sent)[before]
				if mark.Channel != "#space" || mark.ReplyTo != "q" || mark.Text != closeMarkText(a.outcome, refFor("q")) {
					t.Fatalf("unexpected status message %+v", mark)
				}
				if stageOf(m) == "closed" {
					t.Fatal("row closed before the room confirmed the status mark")
				}
				confirm(mark, "closing", t0.Add(2*time.Minute))
				if stageOf(m) != "closed" || strings.Contains(view(m), "Finished?") {
					t.Fatalf("row still on screen after confirmation:\n%s", view(m))
				}
			})
		}
	}
}
