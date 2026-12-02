package observe

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
)

const (
	OpenCodeCandidate  = "opencode_candidate"
	OpenCodeForeground = "opencode_foreground"
)

func IsOpenCodePromptEvent(event string) bool {
	return event == OpenCodeCandidate || event == OpenCodeForeground
}

// A prompt line contains IDs and the native creation time. An empty session
// ID represents an imported ID which cannot be stored or used for resume.
func parseOpenCodePrompt(line []byte, gen, k uint64, end int64, readAt time.Time) (Observation, bool) {
	var w struct {
		Version   int     `json:"v"`
		Event     string  `json:"event"`
		PID       int     `json:"pid"`
		Time      string  `json:"ts"`
		SessionID string  `json:"session_id"`
		PromptID  string  `json:"prompt_id"`
		Duration  float64 `json:"dur_ms"`
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if dec.Decode(&w) != nil || dec.InputOffset() != int64(len(line)-1) {
		return Observation{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, w.Time)
	const format = agentprofile.SessionIDFormatOpenCode
	if err != nil || at.IsZero() || len(w.Time) > 40 || w.Version != 1 || w.PID < 1 ||
		w.Duration < 0 || w.Duration > 60_000 || !agentprofile.ValidPromptID(format, w.PromptID) ||
		w.SessionID != "" && !agentprofile.ValidSessionID(format, w.SessionID) {
		return Observation{}, false
	}
	return Observation{
		Generation: gen, K: k, Offset: end, PID: w.PID, Event: w.Event,
		SessionID: w.SessionID, PromptID: w.PromptID, AgentTS: at, ReadAt: readAt,
	}, true
}
