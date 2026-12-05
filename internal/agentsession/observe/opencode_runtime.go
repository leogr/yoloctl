package observe

import (
	"bytes"
	"encoding/json"
	"math"
	"time"

	"github.com/leogr/yoloctl/internal/agentfailure"
	"github.com/leogr/yoloctl/internal/agentprofile"
)

const OpenCodeRuntime = "opencode_runtime"

// ValidOpenCodeModelSource is the selection that supplied the provider and model.
func ValidOpenCodeModelSource(source string) bool {
	switch source {
	case "execution", "submitted", "saved":
		return true
	}
	return false
}

// ValidOpenCode checks the sidebar calculation against the two token counts.
// Match the sidebar's floating-point division and multiplication before rounding.
func (c Context) ValidOpenCode() bool {
	if c.Size == 0 {
		return c.Valid()
	}
	return c.Size > 0 && c.Size <= ContextTokens && c.Used >= 0 && c.Used <= ContextTokens &&
		c.Percent == int(math.Round(float64(c.Used)/float64(c.Size)*100))
}

func parseOpenCodeRuntime(line []byte, gen, k uint64, end int64, readAt time.Time) (Observation, bool) {
	var w struct {
		Version     int             `json:"v"`
		Event       string          `json:"event"`
		PID         int             `json:"pid"`
		Time        string          `json:"ts"`
		SessionID   string          `json:"session_id"`
		Sample      uint64          `json:"sample"`
		Duration    float64         `json:"dur_ms"`
		Model       string          `json:"model"`
		ModelSource string          `json:"model_source"`
		Effort      string          `json:"effort"`
		Running     string          `json:"version"`
		State       string          `json:"state"`
		ErrorCode   string          `json:"error_code"`
		Used        json.RawMessage `json:"ctx_used"`
		Size        json.RawMessage `json:"ctx_size"`
		Percent     json.RawMessage `json:"ctx_pct"`
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if dec.Decode(&w) != nil || dec.InputOffset() != int64(len(line)-1) {
		return Observation{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, w.Time)
	if err != nil || at.IsZero() || len(w.Time) > 40 || w.Version != 1 || w.Event != OpenCodeRuntime ||
		w.PID < 1 || w.Sample == 0 || w.Duration < 0 || w.Duration > 60_000 ||
		w.ErrorCode != "" && (w.State != StateFailed || !agentfailure.ValidCode(w.ErrorCode)) ||
		!agentprofile.ValidSessionID(agentprofile.SessionIDFormatOpenCode, w.SessionID) {
		return Observation{}, false
	}
	o := Observation{Generation: gen, K: k, Offset: end, PID: w.PID, Event: w.Event, SessionID: w.SessionID,
		AgentTS: at, ReadAt: readAt, OpenCodeSample: w.Sample, ErrorCode: w.ErrorCode}
	if ValidModel(w.Model) && ValidOpenCodeModelSource(w.ModelSource) {
		o.Model, o.Source = w.Model, w.ModelSource
		if ValidEffort(w.Effort) {
			o.Effort = w.Effort
		}
	}
	if ValidVersion(w.Running) {
		o.Version = w.Running
	}
	if ValidState(w.State) {
		o.State = w.State
	}
	o.Context = openCodeContext(w.Used, w.Size, w.Percent)
	return o, true
}

func openCodeContext(used, size, percent json.RawMessage) *Context {
	var tokens, limit *int64
	var pct *int
	if json.Unmarshal(used, &tokens) != nil || tokens == nil {
		return nil
	}
	c := Context{Used: *tokens, Percent: -1}
	if len(size) != 0 || len(percent) != 0 {
		if json.Unmarshal(size, &limit) != nil || limit == nil || *limit < 1 ||
			json.Unmarshal(percent, &pct) != nil || pct == nil {
			return nil
		}
		c.Size, c.Percent = *limit, *pct
	}
	if !c.ValidOpenCode() {
		return nil
	}
	return &c
}
