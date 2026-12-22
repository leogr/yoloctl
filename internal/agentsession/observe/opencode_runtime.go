package observe

import (
	"bytes"
	"encoding/json"
	"math"
	"path"
	"strings"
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

func parseOpenCodeRuntime(line []byte, gen, k uint64, end int64, readAt time.Time, untracked bool) (Observation, bool) {
	var w struct {
		Version        int              `json:"v"`
		ReportVersion  int              `json:"report_version"`
		Event          string           `json:"event"`
		PID            int              `json:"pid"`
		Time           string           `json:"ts"`
		SessionID      string           `json:"session_id"`
		Sample         uint64           `json:"sample"`
		Home           bool             `json:"route_home"`
		Directory      string           `json:"directory"`
		Route          bool             `json:"route_verified"`
		Duration       float64          `json:"dur_ms"`
		SelectionRead  bool             `json:"selection_read"`
		ModelProvider  string           `json:"model_provider"`
		EffortKind     string           `json:"effort_kind"`
		TurnProvider   string           `json:"turn_provider"`
		TurnModel      string           `json:"turn_model"`
		TurnEffort     string           `json:"turn_effort"`
		TurnEffortKind string           `json:"turn_effort_kind"`
		Created        uint64           `json:"created_at"`
		Fresh          bool             `json:"fresh"`
		Plan           []wirePlanWindow `json:"plan"`
		Model          string           `json:"model"`
		ModelSource    string           `json:"model_source"`
		Effort         string           `json:"effort"`
		Running        string           `json:"version"`
		State          string           `json:"state"`
		ErrorCode      string           `json:"error_code"`
		Used           json.RawMessage  `json:"ctx_used"`
		Size           json.RawMessage  `json:"ctx_size"`
		Percent        json.RawMessage  `json:"ctx_pct"`
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	offset := len(line) - 1
	if untracked {
		offset = len(line)
	}
	if dec.Decode(&w) != nil || dec.InputOffset() != int64(offset) {
		return Observation{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, w.Time)
	if err != nil || at.IsZero() || len(w.Time) > 40 || w.Version != 1 || w.Event != OpenCodeRuntime ||
		w.ReportVersion != 0 && w.ReportVersion != 2 || w.PID < 1 || w.Sample == 0 || w.Duration < 0 || w.Duration > 60_000 ||
		w.ErrorCode != "" && (w.State != StateFailed || !validOpenCodeError(w.ErrorCode, w.ReportVersion == 2)) {
		return Observation{}, false
	}
	if untracked && (w.SessionID != "" || w.Directory != "" || w.Created != 0 || w.Fresh || w.Route || w.Home) {
		return Observation{}, false
	}
	if w.SessionID != "" && !agentprofile.ValidSessionID(agentprofile.SessionIDFormatOpenCode, w.SessionID) ||
		w.Home && (w.SessionID != "" || !w.Route) ||
		w.Directory != "" && (w.SessionID == "" && !w.Home || !path.IsAbs(w.Directory) || strings.ContainsAny(w.Directory, "\x00\r\n")) ||
		w.Created > 253402300799999 || w.Created != 0 && (w.SessionID == "" || !w.Route) || w.Fresh && w.Created == 0 {
		return Observation{}, false
	}
	o := Observation{Generation: gen, K: k, Offset: end, PID: w.PID, Event: w.Event, SessionID: w.SessionID,
		AgentTS: at, ReadAt: readAt, OpenCodeSample: w.Sample, OpenCodeRouteVerified: w.Route, OpenCodeRouteHome: w.Home, OpenCodeDirectory: w.Directory,
		OpenCodeCreated: w.Created, OpenCodeFresh: w.Fresh, ErrorCode: w.ErrorCode, SelectionRead: w.SelectionRead}
	if w.SessionID == "" && !untracked && !w.Home {
		bare := w.Model == "" && w.ModelSource == "" && w.ModelProvider == "" && w.Effort == "" && w.EffortKind == "" &&
			w.TurnModel == "" && w.TurnProvider == "" && w.TurnEffort == "" && w.TurnEffortKind == "" && w.Running == "" &&
			w.State == "" && w.ErrorCode == "" && len(w.Used) == 0 && len(w.Size) == 0 && len(w.Percent) == 0 && w.Plan == nil
		return o, w.Route && bare
	}
	if w.SelectionRead {
		if validOpenCodePair(w.ModelProvider, w.Model, w.Effort, w.EffortKind) {
			o.ModelProvider, o.Model, o.Effort, o.EffortKind = w.ModelProvider, w.Model, w.Effort, w.EffortKind
		}
		// A whole read with an unusable pair invalidates the earlier pair.
	} else if w.ReportVersion == 0 && w.ModelProvider == "" && ValidModel(w.Model) && ValidOpenCodeModelSource(w.ModelSource) {
		// Older tracked reporters remain readable across an update.
		o.Model, o.Source = w.Model, w.ModelSource
		if ValidEffort(w.Effort) {
			o.Effort = w.Effort
		}
	}
	if validOpenCodePair(w.TurnProvider, w.TurnModel, w.TurnEffort, w.TurnEffortKind) {
		o.TurnProvider, o.TurnModel, o.TurnEffort, o.TurnEffortKind = w.TurnProvider, w.TurnModel, w.TurnEffort, w.TurnEffortKind
	}
	if plan, ok := (wireEvent{Plan: w.Plan}).plan(); ok {
		o.Plan = plan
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

func validOpenCodePair(provider, model, effort, kind string) bool {
	return ValidModel(provider) && !strings.ContainsAny(provider, "/#") && ValidModel(model) &&
		!strings.Contains(model, "#") && !strings.Contains(effort, "#") && ValidEffortResult(effort, kind)
}

func validOpenCodeError(code string, v2 bool) bool {
	// Legacy symbolic codes remain readable. The v2 writer emits only
	// known native symbols and synthetic model-error test symbols.
	return agentfailure.ValidOpenCodeCode(code) || !v2 && agentfailure.ValidCode(code)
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
