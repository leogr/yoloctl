package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/pkg/prettylog"
)

// While a browser reply waits (for instance during MFA), its notice keeps a
// Cancel in the full and the compact layout; it cannot be dismissed, and Esc
// only hides it. Cancel frees the port; the outcome replaces the notice.
func TestWaitingBrowserReplyKeepsItsCancel(t *testing.T) {
	for _, size := range []struct {
		name          string
		width, height int
	}{{"full", 120, 30}, {"compact", 20, 30}} {
		t.Run(size.name, func(t *testing.T) {
			m := newTestModel(t, size.width, size.height)
			s, host, _ := startTestCallback(t, true)
			m.replyWaiting(replyWaitingMsg{id: s.id, server: s, box: "gh"})
			waiting := func() int {
				n := 0
				for _, notice := range m.notices {
					if notice.reply == s.id {
						n++
					}
				}
				return n
			}
			actions := func() []string {
				var out []string
				for _, c := range m.toastChoices() {
					out = append(out, c.action)
				}
				return out
			}
			got := strings.Join(actions(), " ")
			if waiting() != 1 || !strings.Contains(got, "cancel-reply") || strings.Contains(got, "dismiss") {
				t.Fatalf("waiting notices %d, actions %q", waiting(), got)
			}
			if size.name == "compact" {
				o := m.toastLayout()
				if len(o.buttons) != 1 || o.buttons[0].action != "cancel-reply" || !strings.Contains(o.rows[0], "[Cancel]") {
					t.Fatalf("compact controls %+v rows %q", o.buttons, o.rows)
				}
			}
			// Neither Dismiss nor Esc loses the Cancel.
			m.toastAction("dismiss")
			m.dismissToast()
			m.closeToast()
			m.postNotice(prettylog.KindNotice, "something else")
			if waiting() != 1 {
				t.Fatal("the waiting notice was removed")
			}
			for i := range m.notices {
				if m.notices[i].reply == s.id {
					m.noticeIndex = i
				}
			}
			if got := strings.Join(actions(), " "); !strings.Contains(got, "cancel-reply") {
				t.Fatalf("reopened notice offers %q", got)
			}
			m.toastAction("cancel-reply")
			o := <-s.done
			if o.kind != "cancelled" || host.cancelled != 1 {
				t.Fatalf("%+v cancelled=%d", o, host.cancelled)
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				ln, err := bindCallback(s.intent.Port)
				if err == nil {
					_ = ln.Close()
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("port kept after Cancel: %v", err)
				}
				time.Sleep(10 * time.Millisecond)
			}
			m.replyEnded(replyEndedMsg{id: s.id, box: "gh", outcome: o})
			if waiting() != 0 || m.notices[len(m.notices)-1].text != "Browser reply for box gh cancelled." {
				t.Fatalf("after the end: waiting %d, last %q", waiting(), m.notices[len(m.notices)-1].text)
			}
			if m.notices[m.noticeIndex].text == "" {
				t.Fatal("selection points at a removed notice")
			}
		})
	}
}

// Each end says what is known: delivered, delivered without its page, outcome
// unknown, or not delivered.
func TestBrowserReplyOutcomeNotices(t *testing.T) {
	for _, tc := range []struct {
		outcome callbackOutcome
		want    string
	}{
		{callbackOutcome{kind: "delivered"}, "Browser reply delivered to box gh."},
		{callbackOutcome{kind: "unshown", reason: "the program redirected in a loop"}, "Browser reply delivered to box gh; its page could not be shown: the program redirected in a loop."},
		{callbackOutcome{kind: "unknown", reason: "the program's answer could not be read"}, "Browser reply to box gh: outcome unknown, the program's answer could not be read."},
		{callbackOutcome{kind: "refused", reason: "not verified"}, "Browser reply not delivered to box gh: not verified."},
	} {
		m := newTestModel(t, 120, 30)
		m.replyEnded(replyEndedMsg{id: "0123456789abcdefg", box: "gh", outcome: tc.outcome})
		if got := m.notices[len(m.notices)-1].text; got != tc.want {
			t.Fatalf("%s: %q, want %q", tc.outcome.kind, got, tc.want)
		}
	}
}
