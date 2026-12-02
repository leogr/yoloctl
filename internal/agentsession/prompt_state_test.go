package agentsession

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

const (
	promptBefore = "ea17b26b-0777-4318-9c22-0fd629cfac00"
	promptNext   = "ea17b26b-0777-4318-9c22-0fd629cfac01"
	promptAfter  = "ea17b26b-0777-4318-9c22-0fd629cfac02"
)

func claudePromptLine(event, id, kind, code string, at, offset int64) observe.Observation {
	return line(3, offset, event, func(o *observe.Observation) {
		o.SessionID, o.PromptID, o.State, o.ErrorCode = convA, id, kind, code
		o.AgentTS = time.Unix(at, 0).UTC()
	})
}

func TestDeferredClaudeFailureMatchesItsSubmitAcrossReads(t *testing.T) {
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	rule := FoldFor(profile)
	failed := claudePromptLine("StopFailure", promptNext, observe.StateFailed, "authentication_failed", 40, 30)
	laterResult := claudePromptLine("StopFailure", promptAfter, observe.StateFailed, "rate_limit", 60, 40)
	submit := claudePromptLine("UserPromptSubmit", promptNext, observe.StateWorking, "", 30, 60)
	lateNotice := claudePromptLine("Notification", promptNext, observe.StateWaitingPermission, "", 42, 50)

	for _, separate := range []bool{false, true} {
		t.Run(fmt.Sprintf("separate_reads_%t", separate), func(t *testing.T) {
			r := resuming()
			r.Apply(result(3, observe.HealthOK,
				line(3, 10, "SessionStart", start(convA, "resume")),
				claudePromptLine("UserPromptSubmit", promptBefore, observe.StateWorking, "", 10, 20),
			), rule)
			if separate {
				r.Apply(result(3, observe.HealthOK, failed, laterResult, lateNotice), rule)
				if got := r.Observed.State; got.Kind != observe.StateWorking || got.Category != "" {
					t.Fatalf("unpaired final changed the visible prompt: %+v", got)
				}
				raw, err := strictyaml.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				r = new(Record)
				if err := strictyaml.Decode(raw, r); err != nil {
					t.Fatal(err)
				}
				if err := r.Validate(); err != nil {
					t.Fatal(err)
				}
				r.Apply(result(3, observe.HealthOK, submit), rule)
			} else {
				r.Apply(result(3, observe.HealthOK, failed, laterResult, lateNotice, submit), rule)
			}
			if got := r.Observed.State; got.Kind != observe.StateFailed || got.Category != "authentication" || !got.At.Equal(failed.AgentTS) {
				t.Fatalf("matching submission lost its final report: %+v", got)
			}
			r.Apply(result(3, observe.HealthOK,
				claudePromptLine("UserPromptSubmit", promptAfter, observe.StateWorking, "", 50, 70),
			), rule)
			if got := r.Observed.State; got.Category != "rate_limit" || !got.At.Equal(laterResult.AgentTS) {
				t.Fatalf("second pending prompt lost its final report: %+v", got)
			}
		})
	}
}

func TestClaudeNoticesStayWithTheirPrompt(t *testing.T) {
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	rule := FoldFor(profile)
	r := resuming()
	failed := claudePromptLine("StopFailure", promptBefore, observe.StateFailed, "authentication_failed", 30, 40)
	r.Apply(result(3, observe.HealthOK,
		line(3, 10, "SessionStart", start(convA, "resume")),
		claudePromptLine("UserPromptSubmit", promptBefore, observe.StateWorking, "", 10, 20),
		claudePromptLine("Notification", promptBefore, observe.StateIdle, "", 35, 30),
		failed,
		claudePromptLine("Notification", promptBefore, observe.StateIdle, "", 40, 50),
		claudePromptLine("Notification", "", observe.StateIdle, "", 45, 60),
		claudePromptLine("Notification", promptNext, observe.StateWaitingInput, "", 60, 70),
	), rule)
	if got := r.Observed.State; got.Category != "authentication" || !got.At.Equal(failed.AgentTS) {
		t.Fatalf("a reminder or a different prompt hid the failure: %+v", got)
	}
	r.Apply(result(3, observe.HealthOK,
		claudePromptLine("UserPromptSubmit", promptNext, observe.StateWorking, "", 50, 80),
	), rule)
	if got := r.Observed.State; got.Kind != observe.StateWaitingInput || got.Category != "" {
		t.Fatalf("new prompt lost the pending input wait: %+v", got)
	}
}

func TestUnmatchedPromptReportsBoundRecordSize(t *testing.T) {
	o := new(Observed)
	state := ObservedState{Kind: observe.StateFailed, Source: SourceHook, At: time.Unix(1, 0)}
	for i := range maxDeferredPrompts + 4 {
		state.At = state.At.Add(time.Second)
		id := fmt.Sprintf("ea17b26b-0777-4318-9c22-%012x", i)
		o.foldPromptReport(id, deferredPromptState{State: state, Final: true})
	}
	if len(o.DeferredPrompts) != maxDeferredPrompts || !o.validPromptState("") {
		t.Fatalf("unbounded or invalid deferred reports: %+v", o.DeferredPrompts)
	}
	if _, found := o.DeferredPrompts["ea17b26b-0777-4318-9c22-000000000000"]; found {
		t.Fatal("oldest unmatched report survived eviction")
	}
	o.resetPrompt()
	if len(o.DeferredPrompts) != 0 {
		t.Fatal("deferred reports survived a new conversation")
	}
}

func TestClaudeScopedWaitAfterAnUnscopedSubmit(t *testing.T) {
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	r := resuming()
	r.Apply(result(3, observe.HealthOK,
		line(3, 10, "SessionStart", start(convA, "resume")),
		claudePromptLine("UserPromptSubmit", "", observe.StateWorking, "", 10, 20),
		claudePromptLine("Notification", promptNext, observe.StateWaitingInput, "", 20, 30),
	), FoldFor(profile))
	if got := r.Observed.State; got.Kind != observe.StateWaitingInput || got.Category != "" {
		t.Fatalf("an unscoped submit hid the prompt's wait: %+v", got)
	}
}

func TestClaudePreviousPromptNoticeCannotInventACurrentWait(t *testing.T) {
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	r := resuming()
	submit := claudePromptLine("UserPromptSubmit", promptNext, observe.StateWorking, "", 30, 30)
	r.Apply(result(3, observe.HealthOK,
		line(3, 10, "SessionStart", start(convA, "resume")),
		claudePromptLine("UserPromptSubmit", promptBefore, observe.StateWorking, "", 20, 20),
		submit,
		claudePromptLine("Notification", promptBefore, observe.StateWaitingPermission, "", 40, 40),
	), FoldFor(profile))
	if got := r.Observed.State; got.Kind != observe.StateWorking || !got.At.Equal(submit.AgentTS) {
		t.Fatalf("a previous prompt's notice created a wait: %+v", got)
	}
}

func TestClaudeConversationSwitchResetsPromptEvidence(t *testing.T) {
	for _, event := range []string{"SessionStart", observe.StatusLine} {
		t.Run(event, func(t *testing.T) {
			p, err := agentprofile.Lookup("claude")
			if err != nil {
				t.Fatal(err)
			}
			if event == observe.StatusLine {
				p.Session.Observe.Identity = agentprofile.IdentityStatusLine
			}
			if err := p.Validate(); err != nil {
				t.Fatal(err)
			}
			rule := FoldFor(p)
			r := resuming()
			r.Apply(result(3, observe.HealthOK,
				line(3, 1, "SessionStart", start(convA, "resume")),
				claudePromptLine("UserPromptSubmit", promptBefore, observe.StateWorking, "", 10, 2),
				claudePromptLine("StopFailure", promptBefore, observe.StateFailed, "authentication_failed", 20, 3),
				claudePromptLine("StopFailure", promptNext, observe.StateFailed, "rate_limit", 40, 4),
			), rule)
			if len(r.Observed.DeferredPrompts) != 1 || r.Observed.State.Category != "authentication" {
				t.Fatal("fixture lacks both kinds of prompt evidence")
			}
			r.Apply(result(3, observe.HealthOK, line(3, 5, event, start(convA, ""))), rule)
			if state := observedView(r.Observed).State; state == nil || state.Category != "authentication" {
				t.Fatalf("an observation of the same conversation changed its failure: %+v", state)
			}

			r.Apply(result(3, observe.HealthOK, line(3, 6, event, start(convB, ""))), rule)
			o := r.Observed
			if r.currentConversation() != convB || observedView(o).State != nil ||
				o.PromptID != "" || !o.PromptStartedAt.IsZero() || !o.PromptFinalAt.IsZero() || len(o.DeferredPrompts) != 0 {
				t.Fatalf("conversation switch retained the old prompt evidence: %+v", o)
			}

			r.Apply(result(3, observe.HealthOK,
				line(3, 7, event, start(convA, "")),
				claudePromptLine("UserPromptSubmit", promptNext, observe.StateWorking, "", 30, 8),
			), rule)
			if state := o.State; state == nil || state.Kind != observe.StateWorking || state.Category != "" {
				t.Fatalf("the old outcome was applied after switching back: %+v", state)
			}
		})
	}
}

func TestClaudeGuardedFailureUsesCurrentLaunchVersionAcrossReads(t *testing.T) {
	p, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	rule := FoldFor(p)
	version := line(3, 0, observe.StatusLine, func(o *observe.Observation) {
		o.SessionID, o.Version, o.AgentTS = convA, "2.1.267", time.Unix(25, 0).UTC()
	})
	failure := claudePromptLine("StopFailure", promptNext, observe.StateFailed, "server_error", 40, 0)
	submit := claudePromptLine("UserPromptSubmit", promptNext, observe.StateWorking, "", 30, 0)
	for _, tc := range []struct {
		name   string
		events []observe.Observation
	}{
		{"version_before_failure", []observe.Observation{version, submit, failure}},
		{"version_before_late_submit", []observe.Observation{failure, version, submit}},
		{"version_after_matched_failure", []observe.Observation{submit, failure, version}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := resuming()
			r.Apply(result(3, observe.HealthOK,
				line(3, 10, "SessionStart", start(convA, "resume")),
				claudePromptLine("UserPromptSubmit", promptBefore, observe.StateWorking, "", 10, 20),
			), rule)
			for i, ob := range tc.events {
				ob.Offset = int64(30 + i*10)
				r.Apply(result(3, observe.HealthOK, ob), rule)
				raw, err := strictyaml.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				r = new(Record)
				if err := strictyaml.Decode(raw, r); err != nil {
					t.Fatal(err)
				}
				if err := r.Validate(); err != nil {
					t.Fatal(err)
				}
			}

			state := observedView(r.Observed).State
			if state == nil || state.Category != "server_error" || !state.At.Equal(failure.AgentTS) || !state.ReadAt.Equal(failure.ReadAt) {
				t.Fatalf("version and final yielded %+v", state)
			}
			raw, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "error_code") {
				t.Fatalf("private symbolic code entered the public view: %s", raw)
			}
		})
	}
}

func TestClaudeStatusLineSwitchDropsUnclassifiedFailure(t *testing.T) {
	p, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	p.Session.Observe.Identity = agentprofile.IdentityStatusLine
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	rule := FoldFor(p)
	r := resuming()
	r.Apply(result(3, observe.HealthOK,
		line(3, 1, "SessionStart", start(convA, "resume")),
		claudePromptLine("UserPromptSubmit", promptBefore, observe.StateWorking, "", 10, 2),
		claudePromptLine("StopFailure", promptBefore, observe.StateFailed, "server_error", 20, 3),
	), rule)
	if s := r.Observed.State; s == nil || s.Kind != observe.StateFailed || s.Category != "" || s.ErrorCode != "server_error" {
		t.Fatalf("fixture should record an unclassified failure: %+v", s)
	}
	r.Apply(result(3, observe.HealthOK, line(3, 4, observe.StatusLine, func(o *observe.Observation) {
		o.SessionID, o.Version = convB, "2.1.311"
	})), rule)
	if state := observedView(r.Observed).State; r.currentConversation() != convB || state != nil {
		t.Fatalf("a version reported after the switch classified the old failure: %+v", state)
	}
}
