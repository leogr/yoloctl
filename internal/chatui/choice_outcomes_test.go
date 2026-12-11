package chatui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestChoiceOutcomeCloseDoubleClickWithReceiptBetween(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, sends := yourCallModel(t)
		arriveIn(m, "#space", "first", "sol", "sol", question("human", "First?"), t0)
		arriveIn(m, "#space", "other", "sol", "sol", question("human", "Other?"), t0.Add(time.Second))
		m.openYourCall()
		x, y := screenCell(t, m, " Close ")
		runCmd(click(m, x+1, y))
		if len(*sends) != 1 || (*sends)[0].ReplyTo != "first" {
			t.Fatalf("first Close: %+v", *sends)
		}
		out := (*sends)[0]
		m.Update(DeliveryMsg{ID: out.ID, Channel: out.Channel, State: Confirmed, MessageID: "echo"})
		view(m)
		k, act, ok := m.yourCallAt(x+1, y)
		if !ok || k.id != "other" || act.Value != closeAction {
			t.Fatalf("expected the next Close at the same cell: key=%+v action=%+v", k, act)
		}
		runCmd(click(m, x+1, y))
		if len(*sends) != 1 || !slices.Contains(rowIDs(m), "#space/other") {
			t.Fatalf("second click acted on the next question: sends=%+v rows=%v", *sends, rowIDs(m))
		}
		m.answerClick.at = time.Now().Add(-answerDoubleClick)
		runCmd(click(m, x+1, y))
		if len(*sends) != 2 || (*sends)[1].ReplyTo != "other" {
			t.Fatalf("a deliberate later click should work: %+v", *sends)
		}
	})
}

func TestChoiceOutcomeShowsLabelAndQuestion(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Which build?"), t0)
	reply(m, "o", "sol", "sol", "", "```choices:ack\n"+refFor("q")+"\nOn it\n```", t0.Add(time.Minute))
	frame := view(m)
	for _, want := range []string{"✓ On it · Which build?", "closed · ✓ On it · sol"} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q:\n%s", want, frame)
		}
	}
	var links []string
	for _, row := range m.lastTranscript {
		if row.key != "server:o" {
			continue
		}
		for _, run := range row.runs {
			if run.Act.Kind == actCopyCode {
				t.Fatal("outcome offered fence Copy")
			}
			if run.Act.Kind == actReply && run.Act.Value == "q" {
				links = append(links, run.Text)
			}
		}
	}
	if strings.Join(links, "") != "Which build?" {
		t.Fatalf("question link: %q", links)
	}
}

func TestChoiceOutcomeWaitsForAuthenticatedEchoAndCountsOnePublication(t *testing.T) {
	m, sends := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship it?"), t0)
	m.openYourCall()
	x, y := screenCell(t, m, " Close ")
	runCmd(click(m, x+1, y))
	if len(*sends) != 1 {
		t.Fatalf("Close sends one mark: %+v", *sends)
	}
	out := (*sends)[0]
	m.Update(DeliveryMsg{ID: out.ID, Channel: out.Channel, State: Confirmed, MessageID: "confirmed"})
	m.closeYourCall()
	if frame := view(m); stageOf(m) != "closed" || strings.Contains(frame, "✓ Ack") || !strings.Contains(frame, "closed") {
		t.Fatalf("receipt should close without an authenticated outcome or actor:\n%s", frame)
	}
	close := Message{ID: "confirmed", ClientID: out.ID, Channel: out.Channel, Account: "mh", Nick: "human",
		ReplyTo: out.ReplyTo, Text: out.Text, Time: t0.Add(time.Minute)}
	m.Update(IncomingMsg{Message: close})
	if frame := view(m); !strings.Contains(frame, "closed · ✓ Ack · human") {
		t.Fatalf("echo did not supply the actor:\n%s", frame)
	}
	q := m.messages[0]
	close.ClientID = ""
	close.Delivery = Confirmed
	later := close
	later.ID, later.Time = "repeat", t0.Add(2*time.Minute)
	m.showWindow([]Message{q, close, later})
	frame := view(m)
	if !strings.Contains(frame, "✓ Ack · Ship it?") || strings.Count(frame, "Question already closed · Ship it?") != 1 {
		t.Fatalf("overlapping history changed the first close:\n%s", frame)
	}
}

func TestChoiceOutcomeKeepsTheLongLabelOnOneLine(t *testing.T) {
	m, _ := yourCallModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 32})
	press(m, 'p', tea.ModCtrl)
	label := "On it, I will verify the signed nightly before I post the build notes to the release room"
	arriveIn(m, "#space", "q", "sol", "yolo-cla", question("human", "Which build should I ship?"), t0)
	reply(m, "o", "sol", "yolo-cla", "", "```choices:ack\n"+refFor("q")+"\n"+label+"\n```", t0.Add(time.Minute))
	frame := view(m)
	for _, want := range []string{
		"✓ On it, I will verify the signed nightly before I post the build note… · …",
		"closed · ✓ On it, I will verify the signed nightly before I pos… · yolo-cla",
	} {
		if !strings.Contains(frame, want) {
			t.Fatalf("missing %q:\n%s", want, frame)
		}
	}
	cells := targetCells(m, actReply, "q")
	if len(cells) != 1 {
		t.Fatalf("only the preview ellipsis should link: %v", cells)
	}
	clickCell(m, cells[0])
	if msg := m.selectedMessage(); msg == nil || msg.ID != "q" {
		t.Fatalf("preview did not select the question: %+v", msg)
	}
}

func TestChoiceOutcomeUnloadedTargetReadsOnlyOnClick(t *testing.T) {
	reviewRealRefs(t)
	m, calls := referenceLookupModel(t)
	m.opts.FetchReference = m.opts.LookupReference
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	ref := refFor(reviewRoot)
	arriveIn(m, m.name, reviewSecond, "sol", "sol", "```choices:ack\n"+ref+"\nOn it\n```", t0)
	frame := view(m)
	if !strings.Contains(frame, ref) || !strings.Contains(frame, "On it") || strings.Contains(frame, "✓ On it") {
		t.Fatalf("unloaded outcome:\n%s", frame)
	}
	if len(*calls) != 0 {
		t.Fatalf("render fetched a reference: %+v", *calls)
	}
	cells := targetCells(m, actReply, reviewRoot)
	if len(cells) == 0 {
		t.Fatal("reference has no jump target")
	}
	clickCell(m, cells[0])
	if len(*calls) != 1 || (*calls)[0].Lookup != reviewRoot {
		t.Fatalf("click should request only the exact target: %+v", *calls)
	}
}

func TestChoiceOutcomeFenceBeforeCommandCard(t *testing.T) {
	m, _, opened := commandChatModel(t)
	var copied []string
	m.opts.Copy = func(text string) tea.Cmd { copied = append(copied, text); return nil }
	_, admit := m.Update(IncomingMsg{Message: Message{
		ID: "with-outcome", Text: "```choices:ack\nnot-a-reference\nKeep this output\n```\n\n" + chatSteps,
	}})
	drain(m, admit)
	frame := view(m)
	if !strings.Contains(frame, "Keep this output") || !strings.Contains(frame, "▤ Show notes.md") {
		t.Fatalf("literal outcome or command card is missing:\n%s", frame)
	}
	if !m.selectHeld("with-outcome") {
		t.Fatal("test message is missing")
	}
	runCmd(press(m, 'c', tea.ModAlt))
	var buttons int
	for _, row := range m.lastTranscript {
		if row.key != "server:with-outcome" {
			continue
		}
		for _, r := range row.runs {
			switch r.Act.Kind {
			case actCopyCode:
				buttons++
				runCmd(m.copyCode(r.Act.Value))
			case markdownview.IntentLocalFile:
				drain(m, m.openFileLink(r.Act))
			}
		}
	}
	const pinned = "follow --space trial -- /p/notes.md"
	want := []string{pinned, pinned}
	if buttons != 1 || !slices.Equal(copied, want) {
		t.Fatalf("expected Alt+C and only the command's Copy button: %d / %q", buttons, copied)
	}
	if len(*opened) != 1 || (*opened)[0].Path != "/p/notes.md" {
		t.Fatalf("Show opened %+v", *opened)
	}
}

func TestChoiceOutcomeWaitsForUncertainImageInTargetChannel(t *testing.T) {
	for _, tc := range []struct {
		name, uploadChannel, questionChannel, label, outcome string
		yourCall, staging                                    bool
	}{
		{name: "transcript option", uploadChannel: "#space", questionChannel: "#space", label: "Nightly"},
		{name: "Your call option", uploadChannel: "#build", questionChannel: "#build", label: "Nightly", yourCall: true},
		{name: "Your call close with uncertain staging", uploadChannel: "#build", questionChannel: "#build", label: "Close", outcome: "ack", yourCall: true, staging: true},
		{name: "Your call dismiss", uploadChannel: "#build", questionChannel: "#build", label: "Dismiss as not needed", outcome: "dismissed", yourCall: true},
		{name: "option in another channel", uploadChannel: "#build", questionChannel: "#space", label: "Nightly"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sent := yourCallModel(t)
			h := &imageHost{}
			m.opts.ReadImage = func(r ImageRequest) tea.Cmd { h.reads = append(h.reads, r); return nil }
			m.opts.UploadImage = func(u ImageUpload) tea.Cmd { h.uploads = append(h.uploads, u); return nil }
			m.attachments = tc.staging

			m.switchTo(tc.uploadChannel)
			image := pasteImg(t, m, h, "png")
			press(m, tea.KeyEnter, 0)
			if len(h.uploads) != 1 || h.uploads[0].Stage != tc.staging {
				t.Fatalf("image operation: %+v", h.uploads)
			}
			m.Update(ImageUploadedMsg{Channel: tc.uploadChannel, Token: image.token, RequestID: "REQ5", State: Uncertain})
			press(m, tea.KeyEnter, 0)
			if len(*sent) != 0 || !strings.Contains(m.notice, "REQ5") {
				t.Fatalf("Enter should keep the upload guidance: sent=%+v notice=%q", *sent, m.notice)
			}

			m.switchTo("#space")
			arriveIn(m, tc.questionChannel, "q", "sol", "sol", nightlyQuestion, t0)
			clickChoice := func() {
				t.Helper()
				if tc.yourCall {
					m.openYourCall()
					x, y := screenCell(t, m, tc.label)
					runCmd(click(m, x, y))
					return
				}
				clickChip(t, m, tc.label)
			}
			clickChoice()
			if tc.uploadChannel == tc.questionChannel {
				if len(*sent) != 0 || m.inflight != "" || !strings.Contains(m.notice, "REQ5") || image.state != "uncertain" {
					t.Fatalf("choice should keep the upload guidance: sent=%+v notice=%q image=%q", *sent, m.notice, image.state)
				}
				m.closeYourCall()
				m.switchTo(tc.uploadChannel)
				deleteImg(t, m, image)
				m.switchTo("#space")
				clickChoice()
			} else if image.state != "uncertain" || len(m.views[tc.uploadChannel].editor.images()) != 1 {
				t.Fatal("reply in another channel changed the uncertain draft")
			}
			want := tc.label
			if tc.outcome != "" {
				want = closeMarkText(tc.outcome, refFor("q"))
			}
			if len(*sent) != 1 || (*sent)[0].Channel != tc.questionChannel || (*sent)[0].ReplyTo != "q" || (*sent)[0].Text != want {
				t.Fatalf("expected one direct reply to the question: %+v", *sent)
			}
			if len(h.uploads) != 1 {
				t.Fatalf("choice retried the image operation: %+v", h.uploads)
			}
		})
	}
}

func TestChoiceOutcomesShareMessageWithFinalQuestion(t *testing.T) {
	m, _, opened := commandChatModel(t)
	m.opts.Account = "mh"
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 45})
	var copied []string
	m.opts.Copy = func(text string) tea.Cmd { copied = append(copied, text); return nil }
	arriveIn(m, "#space", "first", "sol", "sol", question("human", "Old build?"), t0)
	arriveIn(m, "#space", "second", "sol", "sol", question("human", "Package check?"), t0.Add(time.Second))
	text := strings.Join([]string{
		"@human I recorded the Linux build choice.",
		closeMarkText("recorded", refFor("first")),
		chatSteps,
		closeMarkText("done", refFor("second")),
		closeMarkText("dismissed", refFor("first")),
		"```go\n// retained code\n```",
		"```choices\nWhich build should I test next?\n- Signed build\n- Nightly\n```",
	}, "\n\n")
	drain(m, func() tea.Cmd {
		_, cmd := m.Update(IncomingMsg{Message: Message{
			ID: "compound", Channel: "#space", Account: "sol", Nick: "sol", Text: text, Time: t0.Add(time.Minute),
		}})
		return cmd
	}())
	frame := view(m)
	for _, want := range []string{"✓ Recorded · Old build?", "✓ Done · Package check?", "Question already closed · Old build?", "▤ Show notes.md", "Which build should I test next?", "Signed build", "Nightly"} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q:\n%s", want, frame)
		}
	}
	if got := rowIDs(m); !slices.Equal(got, []string{"#space/compound"}) {
		t.Fatalf("Your call = %v", got)
	}
	for _, id := range []string{"first", "second"} {
		if cells := targetCells(m, actReply, id); len(cells) == 0 {
			t.Fatalf("missing link to %s", id)
		}
	}
	if !m.selectHeld("compound") {
		t.Fatal("mixed publication is missing")
	}
	runCmd(press(m, 'y', tea.ModAlt))
	if !slices.Equal(copied, []string{text}) {
		t.Fatalf("whole-message copy = %q", copied)
	}
	runCmd(press(m, 'c', tea.ModAlt))
	if len(copied) != 2 || copied[1] != "follow --space trial -- /p/notes.md" {
		t.Fatalf("Alt+C = %q", copied)
	}
	var copyButtons int
	for _, row := range m.lastTranscript {
		if row.key != "server:compound" {
			continue
		}
		for _, r := range row.runs {
			switch r.Act.Kind {
			case actCopyCode:
				copyButtons++
			case markdownview.IntentLocalFile:
				drain(m, m.openFileLink(r.Act))
			}
		}
	}
	if copyButtons != 2 || len(*opened) != 1 || (*opened)[0].Path != "/p/notes.md" {
		t.Fatalf("copy buttons = %d, Show = %+v", copyButtons, *opened)
	}
	i := m.indexOf("server:compound")
	lines := m.body(&m.messages[i], m.lastTextWidth).lines
	for n, line := range lines {
		if line.Text == "// retained code" {
			highlight(m, "compound", n, 0, n, len(line.Text))
			runCmd(m.quoteSelection())
			if !strings.Contains(m.Draft(), "> // retained code") {
				t.Fatalf("Quote after the outcome fences = %q", m.Draft())
			}
			return
		}
	}
	t.Fatal("missing ordinary code body after outcomes")
}

func TestChoiceOutcomeReceiptsCloseEveryTargetWithoutThread(t *testing.T) {
	m, sends := yourCallModel(t)
	arriveIn(m, "#space", "first", "sol", "sol", question("human", "First?"), t0)
	arriveIn(m, "#space", "second", "agy", "agy", question("human", "Second?"), t0.Add(time.Second))
	text := closeMarkText("recorded", refFor("first")) + "\n\n" + doneFor("second")
	paste(m, text)
	runCmd(press(m, tea.KeyEnter, 0))
	if len(*sends) != 1 || (*sends)[0].ReplyTo != "" {
		t.Fatalf("send = %+v", *sends)
	}
	out := (*sends)[0]
	if got := rowIDs(m); len(got) != 2 {
		t.Fatalf("pending receipt changed open questions: %v", got)
	}
	m.Update(DeliveryMsg{ID: out.ID, Channel: out.Channel, State: Confirmed, MessageID: "confirmed"})
	if got := rowIDs(m); len(got) != 0 {
		t.Fatalf("confirmed receipt left questions open: %v", got)
	}
	for _, id := range []string{"first", "second"} {
		if got := m.yourCallClosed[questionKey{"#space", id}]; got.id != "confirmed" || got.account != "" {
			t.Fatalf("receipt for %s = %+v", id, got)
		}
	}
	m.Update(IncomingMsg{Message: Message{ID: "confirmed", ClientID: out.ID, Channel: out.Channel, Account: "mh", Nick: "human", Text: text, Time: t0.Add(time.Minute)}})
	frame := view(m)
	for _, want := range []string{"closed · ✓ Recorded · human", "closed · ✓ Done · human"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("authenticated echo missing %q:\n%s", want, frame)
		}
	}
}

func TestChoiceOutcomeEarlierWitnessSurvivesAWindowChange(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship it?"), t0)
	stamp := t0.Add(time.Minute)
	reply(m, "first", "sol", "sol", "", closeMarkText("recorded", refFor("q")), stamp)
	reply(m, "second", "sol", "sol", "", closeMarkText("done", refFor("q")), stamp)
	frame := view(m)
	if !strings.Contains(frame, "closed · ✓ Recorded · sol") || !strings.Contains(frame, "Question already closed · Ship it?") {
		t.Fatalf("same-time marks did not keep channel order:\n%s", frame)
	}
	// The first mark can leave the retained window while the question
	// comes back through an exact lookup.
	m.messages = []Message{m.messages[0], m.messages[2]}
	m.touch()
	frame = view(m)
	if !strings.Contains(frame, "closed · ✓ Recorded · sol") || !strings.Contains(frame, "Question already closed · Ship it?") {
		t.Fatalf("changed window replaced the remembered close:\n%s", frame)
	}
}

func TestChoiceOutcomeScanOrdersTiedClosesThroughOverlap(t *testing.T) {
	for _, tc := range []struct {
		name    string
		split   bool
		overlap bool
	}{
		{name: "shared row on the first page", overlap: true},
		{name: "shared row after the close's page", split: true, overlap: true},
		{name: "disjoint evidence", split: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, requests := holeModel(t)
			key := questionKey{"#space", "q"}
			v := m.views[key.channel]
			q := v.messages[0]
			bridge := v.liveMessages()[0]
			m.loadNewer(key)
			done := Message{ID: "done", Account: q.Account, Nick: q.Nick, Channel: key.channel, Time: bridge.Time,
				Text: closeMarkText("done", refFor(q.ID))}
			v.win.live.messages = append(v.win.live.messages, done)
			m.touch()
			if frame := view(m); !strings.Contains(frame, "closed · ✓ Done") {
				t.Fatalf("the loaded close was not witnessed:\n%s", frame)
			}
			first := Message{ID: "first", Account: q.Account, Nick: q.Nick, Channel: key.channel, Time: bridge.Time,
				Text: closeMarkText("recorded", refFor(q.ID))}
			read := (*requests)[0]
			rows := []Message{first, bridge, done}
			if tc.split {
				fullPage := make([]Message, 50)
				for i := range fullPage[:49] {
					fullPage[i] = Message{ID: fmt.Sprintf("filler-%d", i), Channel: key.channel, Text: "older message"}
				}
				fullPage[49] = first
				page(m, read, fullPage...)
				if len(*requests) != 2 || (*requests)[1].After != first.ID {
					t.Fatalf("continuation must begin after the first close: %+v", *requests)
				}
				read = (*requests)[1]
				rows = rows[1:]
			}
			if !tc.overlap {
				rows = nil
			}
			page(m, read, rows...)
			m.showWindow([]Message{q, bridge, done})
			frame := view(m)
			if tc.overlap {
				if !strings.Contains(frame, "closed · ✓ Recorded") || !strings.Contains(frame, "Question already closed") {
					t.Fatalf("overlap did not establish the earlier outcome:\n%s", frame)
				}
			} else if !strings.Contains(frame, "closed · ✓ Done") {
				t.Fatalf("disjoint scans must retain the known winner:\n%s", frame)
			}
		})
	}
}
