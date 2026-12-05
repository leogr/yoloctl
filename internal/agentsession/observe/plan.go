package observe

import (
	"regexp"
	"time"
)

// Plan and session report bounds, the writer's (helpers/agent-observe/src/plan.rs).
const (
	// PercentLimit bounds a plan window's used percent: a reading may exceed
	// 100 (Codex reports usage past the limit).
	PercentLimit = 100_000
	// EpochLimit bounds a reported Unix time in seconds: before year 10000,
	// the last time a box record can store and load (9999-12-31T23:59:59Z).
	EpochLimit = 253_402_300_800
	// CostLimit bounds a reported session cost in USD.
	CostLimit = 1_000_000.0
	// LinesLimit bounds a reported count of changed lines.
	LinesLimit = 1_000_000_000
)

// PlanWindow is one plan usage window an agent reported: its name (5h,
// week, or a duration), the used percent (a reading may exceed 100), and the
// time it resets when the report gave one.
type PlanWindow struct {
	Name     string
	Used     int
	ResetsAt time.Time
}

// Plan is an agent's report of its account's plan: usage windows, the
// plan's name and its credits (Codex). Any may be absent. ResetCredits is
// the number of reset credits the account has earned (Codex), reported only
// above zero; UsageBlocked says the provider did not allow ordinary
// included usage at the reading (Codex ordinaryUsageAllowed false).
type Plan struct {
	Windows      []PlanWindow
	Name         string
	Credits      *Credits
	ResetCredits int64
	UsageBlocked bool
}

// Credits is a plan's credit report: whether it is unlimited and the
// balance as the provider's decimal text, either possibly absent.
type Credits struct {
	Unlimited *bool
	Balance   string
}

var balance = regexp.MustCompile(`^-?[0-9]{1,12}(\.[0-9]{1,6})?$`)

// ValidBalance reports whether s is a credit balance the reader accepts.
func ValidBalance(s string) bool { return balance.MatchString(s) }

// Session is an agent's own totals for the running conversation. Each field
// is nil (or zero) when the report did not carry it. CostEstimate is nil
// when the report does not say whether the cost is an estimate at API
// prices: unknown, never proof of a charge. (The writer marks every Claude
// cost an estimate and passes agy's own flag.)
type Session struct {
	CostUSD      *float64
	CostEstimate *bool
	LinesAdded   *int64
	LinesRemoved *int64
	CacheWarm    *bool
	CacheExpires time.Time
}

// Plan and session fields come only on reports that read them from the
// agent: a status line, a query of the agent's own server, or the Codex
// writer's plan line.
var planEvents = []string{StatusLine, Query, PlanLine}

var windowName = regexp.MustCompile(`^[0-9a-z][0-9a-z. ]{0,15}$`)

// ValidWindowName reports whether s is a plan window name the reader accepts.
func ValidWindowName(s string) bool { return windowName.MatchString(s) }

// ValidPlanName reports whether s is a plan name the reader accepts.
func ValidPlanName(s string) bool { return printable(s, 32) }

// wireCredits is the writer's credits object.
type wireCredits struct {
	Unlimited *bool  `json:"unlimited"`
	Balance   string `json:"balance"`
}

// wirePlanWindow is one window of the writer's plan list.
type wirePlanWindow struct {
	W     string `json:"w"`
	Pct   *int64 `json:"pct"`
	Reset *int64 `json:"reset"`
}

// hasPlan reports whether w carries any plan field.
func (w wireEvent) hasPlan() bool {
	return w.Plan != nil || w.PlanName != "" || w.Credits != nil || w.ResetCredits != nil || w.UsageAllowed != nil
}

// hasSession reports whether w carries any session field.
func (w wireEvent) hasSession() bool {
	return w.CostUSD != nil || w.CostEst != nil || w.LinesAdded != nil || w.LinesRemoved != nil ||
		w.CacheWarm != nil || w.CacheExpires != nil
}

// plan is the line's plan report: nil without one, ok false when it is
// malformed (an empty or duplicated window, a value out of bounds).
func (w wireEvent) plan() (p *Plan, ok bool) {
	if !w.hasPlan() {
		return nil, true
	}
	if w.PlanName != "" && !ValidPlanName(w.PlanName) || w.Plan != nil && len(w.Plan) == 0 {
		return nil, false
	}
	// The writer sends the reset credits only above zero (Codex's count is an
	// i64, so the int64 decode holds any of them) and the usage permission
	// only when it is false.
	if w.ResetCredits != nil && *w.ResetCredits < 1 || w.UsageAllowed != nil && *w.UsageAllowed {
		return nil, false
	}
	p = &Plan{Name: w.PlanName, UsageBlocked: w.UsageAllowed != nil}
	if w.ResetCredits != nil {
		p.ResetCredits = *w.ResetCredits
	}
	if c := w.Credits; c != nil {
		if c.Unlimited == nil && c.Balance == "" || c.Balance != "" && !ValidBalance(c.Balance) {
			return nil, false
		}
		p.Credits = &Credits{Unlimited: c.Unlimited, Balance: c.Balance}
	}
	seen := map[string]bool{}
	for _, win := range w.Plan {
		if !windowName.MatchString(win.W) || seen[win.W] || win.Pct == nil || *win.Pct < 0 || *win.Pct > PercentLimit {
			return nil, false
		}
		seen[win.W] = true
		pw := PlanWindow{Name: win.W, Used: int(*win.Pct)}
		pw.ResetsAt = epoch(win.Reset)
		p.Windows = append(p.Windows, pw)
	}
	return p, true
}

// session is the line's session report: nil without one, ok false when a
// value is out of bounds or a cost label comes without a cost.
func (w wireEvent) session() (s *Session, ok bool) {
	if !w.hasSession() {
		return nil, true
	}
	switch {
	case w.CostUSD != nil && (*w.CostUSD < 0 || *w.CostUSD > CostLimit),
		w.CostEst != nil && w.CostUSD == nil,
		w.LinesAdded != nil && (*w.LinesAdded < 0 || *w.LinesAdded > LinesLimit),
		w.LinesRemoved != nil && (*w.LinesRemoved < 0 || *w.LinesRemoved > LinesLimit):
		return nil, false
	}
	s = &Session{CostUSD: w.CostUSD, CostEstimate: w.CostEst, LinesAdded: w.LinesAdded,
		LinesRemoved: w.LinesRemoved, CacheWarm: w.CacheWarm, CacheExpires: epoch(w.CacheExpires)}
	if s.CostUSD == nil && s.LinesAdded == nil && s.LinesRemoved == nil && s.CacheWarm == nil && s.CacheExpires.IsZero() {
		// Only a time left out alone: no session report, so the stored
		// group and its time stay.
		return nil, true
	}
	return s, true
}

// epoch is a reported optional time a box record can store; anything else
// (absent, not positive, year 10000 or later) is left out alone, keeping the
// rest of the report.
func epoch(seconds *int64) time.Time {
	if seconds == nil || *seconds <= 0 || *seconds >= EpochLimit {
		return time.Time{}
	}
	return time.Unix(*seconds, 0).UTC()
}

// StorableTime reports whether t is zero or a time a box record can store.
func StorableTime(t time.Time) bool { return t.IsZero() || t.Unix() > 0 && t.Unix() < EpochLimit }
