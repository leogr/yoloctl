package chatui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestYourCallReviewAnswerFromLoadNewerInTranscript(t *testing.T) {
	for _, tc := range []struct {
		account string
		stage   callStage
		sends   int
	}{
		{"mh", stageResolving, 0}, {"peer", stageOpen, 1},
	} {
		t.Run(tc.account, func(t *testing.T) {
			m, requests := holeModel(t)
			var sent []Outgoing
			m.opts.Send = func(o Outgoing) tea.Cmd { sent = append(sent, o); return nil }
			m.openYourCall()
			x, y := screenCell(t, m, "Load newer messages")
			runCmd(click(m, x+1, y))
			if len(*requests) != 1 {
				t.Fatalf("history requests %d", len(*requests))
			}
			answer := Message{ID: "confirmed-no", Channel: "#space", Account: tc.account, Nick: "respondent", ReplyTo: "q", Text: "No", Time: t0.Add(time.Minute)}
			page(m, (*requests)[0], answer, m.views["#space"].liveMessages()[0])
			if got := stageOfRow(m); got != tc.stage {
				t.Fatalf("stage %v, want %v", got, tc.stage)
			}
			press(m, tea.KeyEscape, 0)
			x, y = screenCell(t, m, " Yes ")
			runCmd(click(m, x+1, y))
			if len(sent) != tc.sends {
				t.Fatalf("after confirmed %s No, transcript Yes sent %d: %+v", tc.account, len(sent), sent)
			}
			if len(sent) > 0 && (sent[0].ReplyTo != "q" || sent[0].Text != "Yes") {
				t.Fatal(sent)
			}
		})
	}
}

func TestYourCallReviewImageReplyIsOrdinaryDiscussion(t *testing.T) {
	reviewRealRefs(t)
	for _, tc := range []struct {
		name, account string
		image         bool
		want          callStage
	}{
		{"own image", "mh", true, stageResolving}, {"asker image", "sol", true, stageOpen}, {"own text", "mh", false, -1}, {"asker text", "sol", false, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := yourCallModel(t)
			arriveIn(m, "#space", reviewRoot, "sol", "sol", question("human", "Go?"), t0)
			msg := Message{ID: reviewSecond, Account: tc.account, Nick: tc.account, Channel: "#space", ReplyTo: reviewRoot, Text: doneFor(reviewRoot), Time: t0.Add(time.Minute)}
			if tc.image {
				msg.Text = "[Image #1]\n\n" + msg.Text
				msg.Attachments = []AttachmentRef{{At: 0, ArtifactRef: ArtifactRef{ID: stagedA, Name: "result.png", Bytes: 125}}}
			}
			m.Update(IncomingMsg{Message: msg})
			frame := view(m)
			rows, _ := m.yourCallRows()
			got := callStage(-1)
			for _, r := range rows {
				if r.key.id == reviewRoot {
					got = r.stage
				}
			}
			if got != tc.want || strings.Contains(frame, "✓ Done") == tc.image {
				t.Fatalf("image=%t own=%t observed stage %v (closed=-1), want %v; Done chip=%t", tc.image, tc.account == m.opts.Account, got, tc.want, strings.Contains(frame, "✓ Done"))
			}
		})
	}
}

func TestYourCallReviewFirstDeliveredCloseKeepsItsLabel(t *testing.T) {
	reviewRealRefs(t)
	earlierID := "0b5b807d-264e-4204-a8c0-227cff002003"
	laterID := "0b5b807d-264e-4204-a8c0-227cff002004"
	for _, tc := range []struct {
		name, first, second string
		delta               time.Duration
	}{
		{"same server millisecond, lower second UUID", laterID, earlierID, 0},
		{"same server millisecond, higher second UUID", earlierID, laterID, 0},
		{"different server milliseconds", laterID, earlierID, time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := yourCallModel(t)
			arriveIn(m, "#space", reviewRoot, "sol", "sol", question("human", "Go?"), t0)
			reply(m, tc.first, "sol", "sol", "", doneFor(reviewRoot), t0.Add(time.Minute))
			if !strings.Contains(view(m), "✓ Done") {
				t.Fatal("first close was never displayed")
			}
			reply(m, tc.second, "mh", "human", "", closeMarkText("dismissed", refFor(reviewRoot)), t0.Add(time.Minute+tc.delta))
			frame := view(m)
			done, dismissed := strings.Contains(frame, "✓ Done"), strings.Contains(frame, "— Dismissed")
			if !done || dismissed {
				t.Fatalf("after the second confirmed message: Done chip=%t, Dismissed chip=%t", done, dismissed)
			}
		})
	}
}
