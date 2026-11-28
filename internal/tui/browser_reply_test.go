package tui

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/session"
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

// A standalone attachment has no notice history: the waiting reply's Cancel
// stays on screen through expiry, Esc and another notice, and a click on it
// frees the port with the attachment still open (archyAstra's control).
func TestStandaloneWaitingReplyKeepsCancelOnScreen(t *testing.T) {
	old := clock
	now := time.Unix(1000, 0)
	clock = func() time.Time { return now }
	t.Cleanup(func() { clock = old })
	for _, width := range []int{20, 120} {
		m := newTestModel(t, width, 30)
		m.standalone = true
		s, host, _ := startTestCallback(t, true)
		m.replyWaiting(replyWaitingMsg{id: s.id, server: s, box: "gh"})
		hasCancel := func(when string) toastButton {
			t.Helper()
			if !m.noticeVisible || !m.waitingReply(m.currentToast()) {
				t.Fatalf("width %d, %s: the waiting notice is not on screen", width, when)
			}
			for _, b := range m.toastLayout().buttons {
				if b.action == "cancel-reply" {
					return b
				}
			}
			t.Fatalf("width %d, %s: no Cancel on screen", width, when)
			return toastButton{}
		}
		hasCancel("at first")
		now = now.Add(noticeAutoTime)
		m.Update(noticeExpireMsg(m.noticeEpoch))
		hasCancel("after expiry")
		m.noticeFocused = true
		m.Update(key(tea.KeyEscape, 0, ""))
		m.Update(tea.KeyReleaseMsg{Code: tea.KeyEscape})
		hasCancel("after Esc")
		m.postNotice(prettylog.KindNotice, "another")
		now = now.Add(noticeAutoTime)
		m.Update(noticeExpireMsg(m.noticeEpoch))
		b := hasCancel("after another notice expired")
		m.Update(click(b.x, b.y))
		m.Update(releaseAt(b.x, b.y))
		var o callbackOutcome
		select {
		case o = <-s.done:
		case <-time.After(3 * time.Second):
			t.Fatalf("width %d: the click on Cancel did nothing", width)
		}
		if o.kind != "cancelled" || host.cancelled != 1 || !m.standalone {
			t.Fatalf("width %d: %+v cancelled=%d", width, o, host.cancelled)
		}
		m.replyEnded(replyEndedMsg{id: s.id, box: "gh", outcome: o})
		for _, n := range m.notices {
			if n.reply == s.id {
				t.Fatalf("width %d: the waiting notice stayed after the end", width)
			}
		}
	}
}

// A program that answers 101 has the reply: the browser gets the "reached
// box" page, never 101, and the notice says delivered (archyAstra's control).
func TestInformationalAnswerIsDeliveredWithoutAPage(t *testing.T) {
	s, _, _ := startTestCallback(t, true)
	w := httptest.NewRecorder()
	s.respond(w, session.CallbackReply{Done: true, Kind: "page", Status: 101}, nil)
	outcome := <-s.done
	m := newTestModel(t, 120, 30)
	m.replyEnded(replyEndedMsg{id: s.id, box: "gh", outcome: outcome})
	notice := m.notices[len(m.notices)-1].text
	if outcome.kind != "unshown" || w.Code != 200 || !strings.Contains(w.Body.String(), "The reply reached box gh") || !strings.HasPrefix(notice, "Browser reply delivered to box gh") {
		t.Fatalf("browser %d %q, notice %q", w.Code, w.Body.String(), notice)
	}
}
