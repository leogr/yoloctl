package observe

import (
	"fmt"
	"testing"
	"time"
)

func TestOpenCodeRuntimeKeepsIndependentFields(t *testing.T) {
	for _, tc := range []struct {
		name, context string
		want          *Context
	}{
		{"over limit", `,"ctx_used":1050,"ctx_size":1000,"ctx_pct":105`, &Context{Used: 1050, Size: 1000, Percent: 105}},
		{"sidebar rounding", `,"ctx_used":29000,"ctx_size":200000,"ctx_pct":14`, &Context{Used: 29000, Size: 200000, Percent: 14}},
		{"wrong sidebar rounding", `,"ctx_used":29000,"ctx_size":200000,"ctx_pct":15`, nil},
		{"used only", `,"ctx_used":1050`, &Context{Used: 1050, Percent: -1}},
		{"incorrect percent", `,"ctx_used":1050,"ctx_size":1000,"ctx_pct":104`, nil},
		{"malformed context", `,"ctx_used":"1050","ctx_size":1000,"ctx_pct":105`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := fmt.Sprintf(`{"v":1,"event":"opencode_runtime","pid":20,"ts":"2026-12-05T00:00:00Z","session_id":"ses_0123456789abCdEf0123456789","sample":1,"model":"test/model","model_source":"execution","state":"working"%s}`+"\n", tc.context)
			ob, ok := ParseLine([]byte(line))
			if !ok || ob.Model != "test/model" || ob.State != StateWorking {
				t.Fatalf("independent model and state missing: %+v, %v", ob, ok)
			}
			if tc.want == nil {
				if ob.Context != nil {
					t.Fatalf("invalid context admitted: %+v", ob.Context)
				}
			} else if ob.Context == nil || *ob.Context != *tc.want {
				t.Fatalf("context %+v, want %+v", ob.Context, tc.want)
			}
		})
	}
}

func TestOpenCodeRuntimeFailureCode(t *testing.T) {
	for _, tc := range []struct {
		state, code string
		accepted    bool
	}{
		{StateFailed, "", true},
		{StateFailed, "http429", true},
		{StateFailed, "futureCode", true},
		{StateFailed, "429", false},
		{StateFailed, "raw provider text", false},
		{StateFailed, "abcdefghijklmnopqrstuvwxyzABCDEFG", false},
		{StateWorking, "http429", false},
		{StateIdle, "http429", false},
	} {
		line := fmt.Sprintf(`{"v":1,"event":"opencode_runtime","pid":20,"ts":"2026-12-05T00:00:00Z","session_id":"ses_0123456789abCdEf0123456789","sample":1,"state":%q,"error_code":%q}`+"\n", tc.state, tc.code)
		ob, ok := ParseLine([]byte(line))
		if ok != tc.accepted || ok && ob.ErrorCode != tc.code {
			t.Errorf("state %q code %q: accepted %t, observation %+v", tc.state, tc.code, ok, ob)
		}
	}
}

func TestOpenCode2RuntimeSelectionAndExecution(t *testing.T) {
	const header = `{"v":1,"event":"opencode_runtime","pid":20,"ts":"2026-12-05T00:00:00Z","session_id":"ses_0123456789abCdEf0123456789","sample":1,"report_version":2,"route_verified":true,"created_at":1796947200000,"fresh":true,`
	for _, tc := range []struct {
		name, selection, model, effort, kind string
	}{
		{"default", `"model_provider":"provider","model":"team/model","effort_kind":"default"`, "team/model", "", EffortDefault},
		{"list", `"model_provider":"provider","model":"team/model","effort":"high","effort_kind":"picker_default"`, "team/model", "high", EffortPickerDefault},
		{"variant", `"model_provider":"provider","model":"team/model","effort":"fast","effort_kind":"variant"`, "team/model", "fast", EffortVariant},
		{"invalid default", `"model_provider":"provider","model":"team/model","effort_kind":"default","effort":"bad#v"`, "", "", ""},
		{"missing pair", `"model_provider":"provider","model":"team/model"`, "", "", ""},
		{"invalid model", `"model_provider":"provider","model":"team/model#fast","effort":"high"`, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := header + `"selection_read":true,` + tc.selection + `,"turn_provider":"other","turn_model":"m","turn_effort_kind":"unreported","state":"failed","error_code":"provider.auth"}` + "\n"
			o, ok := ParseLine([]byte(line))
			if !ok || !o.SelectionRead || o.Model != tc.model || o.Effort != tc.effort || o.EffortKind != tc.kind || o.TurnProvider != "other" || o.TurnModel != "m" || o.TurnEffortKind != EffortUnreported || o.OpenCodeCreated != 1796947200000 || !o.OpenCodeFresh || o.ErrorCode != "provider.auth" {
				t.Fatalf("selection and execution not independently preserved: %+v, %v", o, ok)
			}
		})
	}
}

func TestOpenCode2UntrackedSnapshotAndHomeSelection(t *testing.T) {
	const header = `{"v":1,"event":"opencode_runtime","pid":20,"ts":"2026-12-05T00:00:00Z","sample":1,`
	const pair = `"selection_read":true,"model_provider":"provider","model":"m","effort_kind":"default"}`
	o, ok := parseLineScoped([]byte(header+pair), 0, 0, 0, time.Time{}, true)
	if !ok || !o.SelectionRead || o.Model != "m" || o.EffortKind != EffortDefault || o.SessionID != "" {
		t.Fatalf("untracked sample: %+v, %v", o, ok)
	}
	if _, ok := parseLineScoped([]byte(header+`"session_id":"ses_0123456789abCdEf0123456789",`+pair), 0, 0, 0, time.Time{}, true); ok {
		t.Fatal("untracked sample admitted a session ID")
	}
	o, ok = ParseLine([]byte(header + `"route_home":true,"route_verified":true,"directory":"/workdir",` + pair + "\n"))
	if !ok || !o.OpenCodeRouteHome || o.OpenCodeDirectory != "/workdir" || !o.SelectionRead || o.Model != "m" {
		t.Fatalf("home selection: %+v, %v", o, ok)
	}
}

func TestOpenCode2DoesNotUseLegacyModelSource(t *testing.T) {
	line := []byte(`{"v":1,"event":"opencode_runtime","pid":20,"ts":"2026-12-05T00:00:00Z","session_id":"ses_0123456789abCdEf0123456789","sample":1,"report_version":2,"model":"test/model","model_source":"execution","effort":"high","state":"working"}` + "\n")
	o, ok := ParseLine(line)
	if !ok || o.Model != "" || o.Effort != "" || o.State != StateWorking {
		t.Fatalf("v2 legacy source: %+v, %v", o, ok)
	}
}

func TestOpenCodeRecipeForegroundValidity(t *testing.T) {
	at := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	base := launchWitness{OpenCodePID: 20, OpenCodeSample: 3, RecipeForeground: RecipeForeground{
		Session: "ses_0123456789abCdEf0123456789", Directory: "/workdir", ForegroundAt: at,
		State: StateIdle, StateAt: at.Add(time.Second),
	}}
	if !base.validOpenCodeForeground() || base.validForeground() {
		t.Fatal("OpenCode route must only pass the OpenCode holder check")
	}
	home := base
	home.Home, home.Session = true, ""
	if !home.validOpenCodeForeground() {
		t.Fatal("verified Home must pass")
	}
	compact := base
	compact.CompactionStartedAt, compact.CompactedAt = at.Add(-time.Second), at
	if !compact.validOpenCodeForeground() {
		t.Fatal("matching compaction must pass")
	}
	for _, invalid := range []launchWitness{
		{OpenCodePID: 20, OpenCodeSample: 1, RecipeForeground: RecipeForeground{Home: true, Directory: "/workdir"}},
		{OpenCodePID: 20, OpenCodeSample: 1, RecipeForeground: RecipeForeground{Home: true, Session: base.Session, Directory: "/workdir", ForegroundAt: at}},
		{OpenCodePID: 20, OpenCodeSample: 1, RecipeForeground: RecipeForeground{Session: base.Session, Directory: "/workdir", ForegroundAt: at, CompactedAt: at.Add(time.Second)}},
		{OpenCodePID: 20, OpenCodeSample: 1, RecipeForeground: RecipeForeground{Session: base.Session, Directory: "/workdir", ForegroundAt: at, CompactionStartedAt: at, CompactedAt: at.Add(time.Second)}},
	} {
		if invalid.validOpenCodeForeground() {
			t.Fatalf("invalid recipe foreground accepted: %+v", invalid)
		}
	}
}
