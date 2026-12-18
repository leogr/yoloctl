package agentplan

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/timefmt"
)

// Reports says whether a profile with this adapter reports its plan usage
// (its status line, or its own server for Codex); the others have no plan
// reading to wait for.
func Reports(adapter string) bool {
	switch adapter {
	case "claude", "codex", "agy":
		return true
	}
	return false
}

// AgentLines are an account view's plan lines, one per agent by name: each
// agent with a reading or in agents (those with state on the account), its
// reading and when and by which box it was observed, or why there is none.
func AgentLines(agents []string, plans []Shared, now time.Time) [][2]string {
	byAgent := map[string]Shared{}
	names := slices.Clone(agents)
	for _, p := range plans {
		byAgent[p.Agent] = p
		names = append(names, p.Agent)
	}
	slices.Sort(names)
	var out [][2]string
	for _, agent := range slices.Compact(names) {
		text := "not reported by this agent"
		if p, ok := byAgent[agent]; ok {
			text = p.Observed(now)
			if line := p.Line(now, true); line != "" {
				text = line + " · " + text
			}
		} else if Reports(agentprofile.AdapterOf(agent)) {
			text = "no plan report yet"
		}
		out = append(out, [2]string{agent, text})
	}
	return out
}

// Line is the reading as views show it, in now's time zone: "included usage
// blocked" when the reading said so, the plan name, each window's used
// percent with its reset, the credits and the earned reset credits, such as
// "pro · 5h 29% (resets 21:20) · week 16% (2026-12-01 09:00) · credits 12.5 ·
// 2 reset credits". withResets false leaves the resets out, for narrow views.
func (r Reading) Line(now time.Time, withResets bool) string {
	return strings.Join(r.Parts(now, withResets), " · ")
}

// Parts are Line's parts, for views that put one per line.
func (r Reading) Parts(now time.Time, withResets bool) []string {
	var parts []string
	if r.UsageBlocked() {
		parts = append(parts, UsageBlockedText)
	}
	if r.Name != "" {
		parts = append(parts, r.Name)
	}
	for i, w := range r.Windows {
		s := w.UsageText()
		if withResets {
			s += w.ResetNote(now, i == 0)
		}
		parts = append(parts, s)
	}
	if credits := r.Credits.UsageText(""); credits != "" {
		parts = append(parts, credits)
	}
	if text := ResetCreditsText(r.ResetCredits); text != "" {
		parts = append(parts, text)
	}
	return parts
}

// UsageBlockedText leads a reading whose provider did not allow ordinary
// included usage at that moment. It does not say whether paid usage or
// another action lets work continue.
const UsageBlockedText = "included usage blocked"

// ResetCreditsText counts earned reset credits, "2 reset credits", or is
// empty at zero.
func ResetCreditsText(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n == 1:
		return "1 reset credit"
	}
	return fmt.Sprintf("%d reset credits", n)
}

// UsageText gives the generic usage text for one window.
func (w Window) UsageText() string {
	return fmt.Sprintf("%s %d%%", w.Name, w.Used)
}

// ResetNote adds the generic reset annotation, with an initial space so it
// can follow either the generic window text or an agent's own wording.
func (w Window) ResetNote(now time.Time, first bool) string {
	if w.ResetsAt.IsZero() {
		return ""
	}
	when := clock(w.ResetsAt, now)
	switch {
	case !w.ResetsAt.After(now):
		// The percent is from the last report, even after a reset.
		return " (reset " + when + " passed)"
	case first:
		return " (resets " + when + ")"
	default:
		return " (" + when + ")"
	}
}

// UsageText formats a known credit balance. An empty label uses the
// generic reading format.
func (c *Credits) UsageText(label string) string {
	if c == nil {
		return ""
	}
	prefix, unlimited := "credits ", "unlimited"
	if label != "" {
		prefix, unlimited = label+": ", "Unlimited"
	}
	switch {
	case c.Unlimited != nil && *c.Unlimited:
		return prefix + unlimited
	case c.Balance != "":
		return prefix + c.Balance
	default:
		return ""
	}
}

// Owner names the agent and account a reading belongs to, "claude
// @first", when they differ from the box's declared ones: a declaration
// edited before a recreate describes another box than the running
// container that observed it. Empty when they agree.
func (s Shared) Owner(agent, account string) string {
	if s.Agent == agent && s.Account == account {
		return ""
	}
	return s.Agent + " @" + s.Account
}

// Observed says when and by which box a shared reading was observed:
// "observed 14:02 by opus" today, else its age, "observed 2 h ago by opus",
// since the same plan is also used outside these boxes.
func (s Shared) Observed(now time.Time) string {
	return "observed " + s.When(now)
}

// When is Observed without its verb, "14:02 by opus", for narrow views.
func (s Shared) When(now time.Time) string {
	return when(s.At, now) + " by " + s.ObservedBy
}

// when is at's time of day when it is today in now's zone, else its age.
func when(at, now time.Time) string {
	at = at.In(now.Location())
	if y, m, d := at.Date(); y == now.Year() && m == now.Month() && d == now.Day() && !at.After(now) {
		return at.Format("15:04")
	}
	age := now.Sub(at)
	switch {
	case age < 0:
		return timefmt.ClockWithToday(at, now, "15:04", "Mon 15:04")
	case age < time.Minute:
		return "just now"
	case age < time.Hour:
		return fmt.Sprintf("%d min ago", int(age/time.Minute))
	case age < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(age/time.Hour))
	}
	return fmt.Sprintf("%d days ago", int(age/(24*time.Hour)))
}

// clock displays a reset in the viewer's time zone.
func clock(t, now time.Time) string {
	return timefmt.Clock(t.In(now.Location()), now, "15:04")
}
