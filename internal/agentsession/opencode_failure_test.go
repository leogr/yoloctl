package agentsession

import (
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
)

func TestOpenCodeFailureFollowsThePairedRoot(t *testing.T) {
	const session, other = "ses_0123456789abAbCdEfGhIjKlMn", "ses_0123456789acAbCdEfGhIjKlMn"
	const prompt = "msg_0123456789abAbCdEfGhIjKlMn"
	at := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	for _, mapped := range []bool{false, true} {
		name := "without mapping"
		if mapped {
			name = "stock mapping"
		}
		t.Run(name, func(t *testing.T) {
			useConfig(t)
			lock := lockFor(t, "open")
			r := NewRecord(Scope{Account: "shared", Provider: "opencode", IDFormat: agentprofile.SessionIDFormatOpenCode})
			if err := r.Allocate(KindLearn, at); err != nil {
				t.Fatal(err)
			}
			rule := FoldFor(profile)
			if !mapped {
				rule.Errors = nil
			}
			gen := r.Launch.Generation
			var offset int64
			apply := func(o observe.Observation) {
				t.Helper()
				offset++
				o.PID, o.Generation, o.Offset, o.AgentTS, o.ReadAt = 123, gen, offset, at, at
				r.Apply(observe.Result{Cursor: observe.Cursor{Generation: gen, Offset: offset}, Observations: []observe.Observation{o}}, rule)
				if err := Save(lock, r); err != nil {
					t.Fatal(err)
				}
				var ok bool
				r, ok, err = Load("work", "open")
				if err != nil || !ok {
					t.Fatalf("reload: %v, %v", ok, err)
				}
			}
			snapshot := func(id string, sample uint64, state, code string) {
				apply(observe.Observation{Event: observe.OpenCodeRuntime, SessionID: id, OpenCodeSample: sample, State: state, ErrorCode: code})
			}
			snapshot(session, 1, observe.StateFailed, "provider.rate-limit")
			if r.Target() != "" || r.Observed.State != nil {
				t.Fatal("snapshot published a state before the prompt pair")
			}
			for _, event := range []string{observe.OpenCodeForeground, observe.OpenCodeCandidate} {
				apply(observe.Observation{Event: event, SessionID: session, PromptID: prompt})
			}
			checkFailure := func(code string, classified bool) {
				t.Helper()
				s := r.Observed.State
				if s == nil || s.Kind != observe.StateFailed || s.ErrorCode != code ||
					(classified && s.Category != "rate_limit") || (!classified && s.Category != "") ||
					r.Target() != session || r.Observed.PromptID != "" {
					t.Fatalf("failure after prompt pair: %+v, target %q", s, r.Target())
				}
			}
			checkFailure("provider.rate-limit", mapped)
			snapshot(other, 2, observe.StateFailed, "provider.auth")
			snapshot(session, 1, observe.StateFailed, "provider.transport")
			checkFailure("provider.rate-limit", mapped)
			snapshot(session, 3, observe.StateWorking, "")
			if s := r.Observed.State; s == nil || s.Kind != observe.StateWorking || s.Category != "" || s.ErrorCode != "" {
				t.Fatalf("activity did not clear the label: %+v", s)
			}
			snapshot(session, 4, observe.StateFailed, "provider.quota")
			checkFailure("provider.quota", false)
			snapshot(session, 5, observe.StateFailed, "provider.no-route")
			checkFailure("provider.no-route", false)
		})
	}
}
