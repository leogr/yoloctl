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
	OpenCodeDeleted    = "opencode_deleted"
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
		Created   uint64  `json:"created_at"`
		Fresh     bool    `json:"fresh"`
		Manual    *bool   `json:"manual"`
		Started   uint64  `json:"started_at"`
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
	if w.Created > 253402300799999 || w.Fresh && w.Created == 0 || w.Created != 0 && !validSession {
		return Observation{}, false
	}
	if w.Event == OpenCodeCompacted || w.Event == OpenCodeDeleted {
		if !validSession || w.PromptID != "" || w.Created != 0 || w.Fresh ||
			w.Started != 0 && (w.Manual == nil || w.Started > 253402300799999 || at.UnixMilli() < int64(w.Started)) ||
			w.Event == OpenCodeDeleted && (w.Manual != nil || w.Started != 0) {
			return Observation{}, false
		}
	} else if w.Manual != nil || w.Started != 0 || !agentprofile.ValidPromptID(format, w.PromptID) || w.SessionID != "" && !validSession {
		return Observation{}, false
	}
	return Observation{
		Generation: gen, K: k, Offset: end, PID: w.PID, Event: w.Event,
		SessionID: w.SessionID, PromptID: w.PromptID, AgentTS: at, ReadAt: readAt, OpenCodeCreated: w.Created, OpenCodeFresh: w.Fresh,
		OpenCodeCompactionManual: w.Manual != nil && *w.Manual, OpenCodeCompactionStarted: w.Started,
	}, true
}
