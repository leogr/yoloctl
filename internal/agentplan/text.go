package agentplan

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Reports says whether agent reports its plan usage (its status line, or
// its own server for Codex); the others have no plan reading to wait for.
func Reports(agent string) bool {
	switch agent {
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
		} else if Reports(agent) {
			text = "no plan report yet"
		}
		out = append(out, [2]string{agent, text})
	}
	return out
}

// Line is the reading as views show it, in now's time zone: the plan name,
// each window's used percent with its reset, and the credits, such as
// "pro · 5h 29% (resets 21:20) · week 16% (Tue 09:00) · credits 12.5".
// withResets false leaves the resets out, for narrow views.
func (r Reading) Line(now time.Time, withResets bool) string {
	return strings.Join(r.Parts(now, withResets), " · ")
}

// Parts are Line's parts, for views that put one per line.
func (r Reading) Parts(now time.Time, withResets bool) []string {
	var parts []string
	if r.Name != "" {
		parts = append(parts, r.Name)
	}
	for i, w := range r.Windows {
		s := fmt.Sprintf("%s %d%%", w.Name, w.Used)
		if withResets && !w.ResetsAt.IsZero() {
			when := clock(w.ResetsAt, now)
			switch {
			case !w.ResetsAt.After(now):
				// The window has reset since this reading: its percent is
				// the old one until a new report comes.
				s += " (reset " + when + " passed)"
			case i == 0:
				s += " (resets " + when + ")"
			default:
				s += " (" + when + ")"
			}
		}
		parts = append(parts, s)
	}
	if c := r.Credits; c != nil {
		switch {
		case c.Unlimited != nil && *c.Unlimited:
			parts = append(parts, "credits unlimited")
		case c.Balance != "":
			parts = append(parts, "credits "+c.Balance)
		}
	}
	return parts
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
		return at.Format("Mon 15:04")
	case age < time.Minute:
		return "just now"
	case age < time.Hour:
		return fmt.Sprintf("%d min ago", int(age/time.Minute))
	case age < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(age/time.Hour))
	}
	return fmt.Sprintf("%d days ago", int(age/(24*time.Hour)))
}

// clock is a time as a reset shows it in now's zone: the time alone today,
// with the weekday within six days, else with the date.
func clock(t, now time.Time) string {
	t = t.In(now.Location())
	ty, tm, td := t.Date()
	if ty == now.Year() && tm == now.Month() && td == now.Day() {
		return t.Format("15:04")
	}
	if d := t.Sub(now); d > -6*24*time.Hour && d < 6*24*time.Hour {
		return t.Format("Mon 15:04")
	}
	return t.Format("Mon 2 Jan 15:04")
}
