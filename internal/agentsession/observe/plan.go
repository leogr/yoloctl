package observe

import (
	"regexp"
	"time"
)

// Plan and session report bounds, the writer's (internal/features/agent-observe.py).
const (
	// PercentLimit bounds a plan window's used percent: a reading may exceed
	// 100 (Codex reports usage past the limit).
	PercentLimit = 100_000
	// EpochLimit bounds a reported Unix time in seconds.
	EpochLimit = 1 << 40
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

// Plan is an agent's report of its account's plan: usage windows and the
// plan's name. Either may be absent.
type Plan struct {
	Windows []PlanWindow
	Name    string
}

// Session is an agent's own totals for the running conversation. Each field
// is nil (or zero) when the report did not carry it. CostEstimate is nil
// when the report does not say whether the cost is an estimate at API
// prices (a Claude status line without plan windows): unknown, not charged.
type Session struct {
	CostUSD      *float64
	CostEstimate *bool
	LinesAdded   *int64
	LinesRemoved *int64
	CacheWarm    *bool
	CacheExpires time.Time
}

// Plan and session fields come only on reports that read them from the
// agent: a status line, or a query of the agent's own server.
var planEvents = []string{StatusLine, Query}

var windowName = regexp.MustCompile(`^[0-9a-z][0-9a-z. ]{0,15}$`)

// ValidWindowName reports whether s is a plan window name the reader accepts.
func ValidWindowName(s string) bool { return windowName.MatchString(s) }

// ValidPlanName reports whether s is a plan name the reader accepts.
func ValidPlanName(s string) bool { return printable(s, 32) }

// wirePlanWindow is one window of the writer's plan list.
type wirePlanWindow struct {
	W     string `json:"w"`
	Pct   *int64 `json:"pct"`
	Reset *int64 `json:"reset"`
}

// hasPlan reports whether w carries any plan field.
func (w wireEvent) hasPlan() bool { return w.Plan != nil || w.PlanName != "" }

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
	p = &Plan{Name: w.PlanName}
	seen := map[string]bool{}
	for _, win := range w.Plan {
		if !windowName.MatchString(win.W) || seen[win.W] || win.Pct == nil || *win.Pct < 0 || *win.Pct > PercentLimit {
			return nil, false
		}
		seen[win.W] = true
		pw := PlanWindow{Name: win.W, Used: int(*win.Pct)}
		if win.Reset != nil {
			if *win.Reset <= 0 || *win.Reset >= EpochLimit {
				return nil, false
			}
			pw.ResetsAt = time.Unix(*win.Reset, 0).UTC()
		}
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
		w.LinesRemoved != nil && (*w.LinesRemoved < 0 || *w.LinesRemoved > LinesLimit),
		w.CacheExpires != nil && (*w.CacheExpires <= 0 || *w.CacheExpires >= EpochLimit):
		return nil, false
	}
	s = &Session{CostUSD: w.CostUSD, CostEstimate: w.CostEst, LinesAdded: w.LinesAdded,
		LinesRemoved: w.LinesRemoved, CacheWarm: w.CacheWarm}
	if w.CacheExpires != nil {
		s.CacheExpires = time.Unix(*w.CacheExpires, 0).UTC()
	}
	return s, true
}
