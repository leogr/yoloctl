package observe

import (
	"encoding/json"
	"testing"
	"time"
)

func TestFinalReportReadsOnlyScopedSymbolicError(t *testing.T) {
	const session = "0f8fad5b-d9cb-469f-a165-70867728950e"
	const prompt = "ea17b26b-0777-4318-9c22-0fd629cfac00"
	for _, tc := range []struct {
		name string
		edit map[string]any
		ok   bool
	}{
		{"known", nil, true},
		{"Codex failed turn", map[string]any{"event": CodexTurnFinal, "error_code": "cyberPolicy"}, true},
		{"Codex completed or interrupted turn", map[string]any{"event": CodexTurnFinal, "state": StateIdle, "error_code": ""}, true},
		{"Codex turn still in progress", map[string]any{"event": CodexTurnFinal, "state": StateWorking, "error_code": ""}, false},
		{"Codex final without turn", map[string]any{"event": CodexTurnFinal, "prompt_id": "", "error_code": ""}, false},
		{"Codex final with child id", map[string]any{"event": CodexTurnFinal, "subagent": true}, false},
		{"Codex attempt with code", map[string]any{"event": "PostModelRequest", "prompt_id": "", "error_code": "cyberPolicy"}, false},
		{"unknown symbolic code", map[string]any{"error_code": "future_code"}, true},
		{"unknown final outcome", map[string]any{"error_code": ""}, true},
		{"legacy", map[string]any{"prompt_id": "", "error_code": ""}, true},
		{"old source", map[string]any{"event": "Stop"}, false},
		{"scoped notice", map[string]any{"event": "Notification", "state": StateWaitingInput, "error_code": ""}, true},
		{"notice with an error code", map[string]any{"event": "Notification", "state": StateWaitingInput}, false},
		{"foreign agent", map[string]any{"subagent": true}, false},
		{"unattributed", map[string]any{"session_id": ""}, false},
		{"no prompt", map[string]any{"prompt_id": ""}, false},
		{"not a UUID", map[string]any{"prompt_id": "prompt"}, false},
		{"not a failed turn", map[string]any{"state": StateWorking}, false},
		{"provider string", map[string]any{"error_code": "Too Many Requests"}, false},
		{"raw provider details", map[string]any{"error_details": "private"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := map[string]any{"v": 1, "pid": 9, "ts": "2026-11-30T14:02:00.123456789Z",
				"event": "StopFailure", "state": StateFailed, "session_id": session,
				"prompt_id": prompt, "error_code": "rate_limit"}
			for key, value := range tc.edit {
				wire[key] = value
			}
			line, err := json.Marshal(wire)
			if err != nil {
				t.Fatal(err)
			}
			line = append(line, '\n')
			got, ok := parseLine(line, 3, 0, int64(len(line)), time.Time{})
			if ok != tc.ok {
				t.Fatalf("parse ok = %t, want %t", ok, tc.ok)
			}
			if ok && (got.PromptID != wire["prompt_id"] || got.ErrorCode != wire["error_code"]) {
				t.Fatalf("wrong prompt or code: %+v", got)
			}
		})
	}
}
