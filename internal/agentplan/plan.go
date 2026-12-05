// Package agentplan is the public shape of an agent's plan reading: the
// usage windows, plan name and credits a box observed, as the box views, the
// space telemetry and the account view carry it, and the reading every box
// of one space, creating account and agent shares.
package agentplan

import (
	"cmp"
	"slices"
	"time"
)

// Window is one usage window: its name (5h, week, or a length such as
// 1.5h), the used percent (a reading may exceed 100) and its reset time when
// reported.
type Window struct {
	Name     string    `json:"name"`
	Used     int       `json:"used"`
	ResetsAt time.Time `json:"resets_at,omitzero"`
}

// Credits is a plan's credits (Codex): unlimited, and the balance as the
// provider's decimal text.
type Credits struct {
	Unlimited *bool  `json:"unlimited,omitempty"`
	Balance   string `json:"balance,omitempty"`
}

// Reading is one box's plan report: At is when the box observed it (the
// agent's report time), which a later read never advances, so freshness is
// At; ReadAt is when the controller read the report, later on a view's
// reread of a report not yet folded into the record. ResetCredits is the
// number of reset credits the account has earned (Codex), present above
// zero; UsageAllowed is present only when false: the provider did not allow
// ordinary included usage at the reading (Codex).
type Reading struct {
	Windows      []Window  `json:"windows,omitempty"`
	Name         string    `json:"name,omitempty"`
	Credits      *Credits  `json:"credits,omitempty"`
	ResetCredits int64     `json:"reset_credits,omitempty"`
	UsageAllowed *bool     `json:"usage_allowed,omitempty"`
	Source       string    `json:"source,omitempty"`
	At           time.Time `json:"at"`
	ReadAt       time.Time `json:"read_at"`
}

// UsageBlocked says the reading reported ordinary included usage as not
// allowed. It describes the moment of the reading only.
func (r Reading) UsageBlocked() bool { return r.UsageAllowed != nil && !*r.UsageAllowed }

// Key is what a reading counts for: the space, the account the box's
// container was created with, and the agent the reading describes.
type Key struct {
	Space, Account, Agent string
}

// Report is one box's own reading and the key it counts for.
type Report struct {
	Key     Key
	Box     string
	Reading Reading
}

// Shared is the newest reading for one key and the box that observed it:
// Agent and Account are the key's, those of the observing containers.
type Shared struct {
	Agent   string `json:"agent"`
	Account string `json:"account"`
	Reading
	ObservedBy string `json:"observed_by"`
}

// Fold returns the newest reading per key: the latest observed time, and
// on equal times the first box by name.
func Fold(reports []Report) map[Key]Shared {
	out := map[Key]Shared{}
	for _, r := range reports {
		prev, ok := out[r.Key]
		if ok && (prev.At.After(r.Reading.At) || prev.At.Equal(r.Reading.At) && prev.ObservedBy <= r.Box) {
			continue
		}
		out[r.Key] = Shared{Agent: r.Key.Agent, Account: r.Key.Account, Reading: r.Reading, ObservedBy: r.Box}
	}
	return out
}

// ForAccount lists the shared readings of one space and account, one per
// agent, by agent name.
func ForAccount(shared map[Key]Shared, space, account string) []Shared {
	out := []Shared{}
	for k, s := range shared {
		if k.Space == space && k.Account == account {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Shared) int { return cmp.Compare(a.Agent, b.Agent) })
	return out
}
