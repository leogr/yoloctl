package observe

import (
	"fmt"
	"testing"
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
