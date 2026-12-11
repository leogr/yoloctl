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
	OpenCodeCompacted  = "opencode_compacted"
)

func IsOpenCodePromptEvent(event string) bool {
	return event == OpenCodeCandidate || event == OpenCodeForeground
}

// A prompt can have an empty session ID for an imported ID. A compaction
// must name its native session and carries no prompt ID.
func parseOpenCodeEvidence(line []byte, gen, k uint64, end int64, readAt time.Time) (Observation, bool) {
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
		w.Duration < 0 || w.Duration > 60_000 {
		return Observation{}, false
	}
	validSession := agentprofile.ValidSessionID(format, w.SessionID)
	if w.Event == OpenCodeCompacted {
		if !validSession || w.PromptID != "" {
			return Observation{}, false
		}
	} else if !agentprofile.ValidPromptID(format, w.PromptID) || w.SessionID != "" && !validSession {
		return Observation{}, false
	}
	return Observation{
		Generation: gen, K: k, Offset: end, PID: w.PID, Event: w.Event,
		SessionID: w.SessionID, PromptID: w.PromptID, AgentTS: at, ReadAt: readAt,
	}, true
}
