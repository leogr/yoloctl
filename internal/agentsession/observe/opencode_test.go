package observe

import (
	"fmt"
	"testing"
	"time"
)

func TestOpenCodePromptWireUsesNativeIDs(t *testing.T) {
	const session = "ses_0123456789abCdEf0123456789"
	const prompt = "msg_0123456789abCdEf0123456789"
	at := time.Date(2026, 12, 2, 0, 0, 0, 123000000, time.UTC)
	for _, tc := range []struct {
		event, session, prompt, extra string
		want                          bool
	}{
		{OpenCodeCandidate, session, prompt, "", true},
		{"opencode_explicit", session, prompt, "", false},
		{OpenCodeForeground, "", prompt, "", true},
		{"opencode_delivery", session, prompt, "", false},
		{OpenCodeForeground, "--continue", prompt, "", false},
		{OpenCodeCandidate, session, "12345678-9abc-4def-b012-3456789abcde", "", false},
		{OpenCodeForeground, session, prompt, `,"model":"private"`, false},
		{OpenCodeForeground, session, prompt, `,"subagent":true`, false},
		{"SessionStart", session, "", "", false},
	} {
		line := fmt.Appendf(nil, "{\"v\":1,\"event\":%q,\"pid\":13,\"ts\":%q,\"session_id\":%q,\"prompt_id\":%q%s}\n",
			tc.event, at.Format(time.RFC3339Nano), tc.session, tc.prompt, tc.extra)
		got, ok := parseLine(line, 5, 0, int64(len(line)), at.Add(time.Second))
		if ok != tc.want {
			t.Errorf("parse %s = %v, want %v", line, ok, tc.want)
		}
		if ok && (got.SessionID != tc.session || got.PromptID != tc.prompt || got.PID != 13 || !got.AgentTS.Equal(at) || got.Generation != 5) {
			t.Errorf("wrong decoded evidence: %+v", got)
		}
	}
}
func TestOpenCodeCompactionEvidence(t *testing.T) {
	const root = "ses_0123456789abAbCdEfGhIjKlMn"
	line := []byte(fmt.Sprintf(`{"v":1,"event":"opencode_compacted","pid":14,"ts":"2026-12-11T00:00:00Z","session_id":"%s"}`+"\n", root))
	got, ok := ParseLine(line)
	if !ok || got.Event != "opencode_compacted" || got.SessionID != root || got.AgentTS.IsZero() {
		t.Fatalf("compaction: %+v, accepted=%v", got, ok)
	}
	for _, invalid := range []string{
		`{"v":1,"event":"opencode_compacted","pid":14,"ts":"2026-12-11T00:00:00Z","session_id":""}`,
		`{"v":1,"event":"opencode_compacted","pid":14,"ts":"2026-12-11T00:00:00Z","session_id":"ses_0123456789abAbCdEfGhIjKlMn","prompt_id":"msg_0123456789abAbCdEfGhIjKlMn"}`,
	} {
		if _, ok := ParseLine([]byte(invalid + "\n")); ok {
			t.Fatalf("accepted malformed compaction: %s", invalid)
		}
	}
}
