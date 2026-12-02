package main

import (
	"encoding/json"
	"strings"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
)

// chatActivity is the trust check of one SYSTEM record. Only a record the
// room server took from its private control socket (origin local), under
// yoloctl's source name, of the activity kind, whose data is version 1 and
// decodes strictly with a valid operation ID, becomes an Activity line. Any
// other record, including one a granted account posts with the same name
// and kind, and every record from a client that cannot report its origin,
// is a plain event row (nil). The sentence is the record's own text; the
// data only selects the mark and the chip.
func chatActivity(s *chatstream.SystemRecord, text string) *chatui.Activity {
	if s.Origin != "local" || s.Publisher != chatstream.ActivitySource || s.Kind != chatstream.ActivityKind || s.Data == nil {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(s.Data, &fields) != nil {
		return nil
	}
	for name, value := range fields {
		switch name {
		case "operation", "method", "target", "outcome", "exit":
		default:
			return nil
		}
		if string(value) == "null" {
			return nil
		}
	}
	var data struct {
		Operation string  `json:"operation"`
		Method    string  `json:"method"`
		Target    *string `json:"target"`
		Outcome   string  `json:"outcome"`
		Exit      *int64  `json:"exit"`
	}
	if json.Unmarshal(s.Data, &data) != nil || !chatActivityMethod(data.Method) {
		return nil
	}
	if (controller.Request{ID: data.Operation, Dash: -1}).Validate() != nil {
		return nil
	}
	if t := data.Target; t != nil && (*t == "" || len(*t) > 64 || strings.ContainsFunc(*t, func(r rune) bool { return r <= ' ' || r == 0x7f })) {
		return nil
	}
	outcome, ok := map[string]chatui.ActivityOutcome{
		"done": chatui.ActivityDone, "failed": chatui.ActivityFailed,
		"running": chatui.ActivityRunning, "interrupted": chatui.ActivityInterrupted,
	}[data.Outcome]
	if !ok {
		return nil
	}
	return &chatui.Activity{Outcome: outcome, Sentence: text, Operation: data.Operation}
}

// chatActivityMethod: a controller method name, such as box.restart: dot
// separated lowercase segments that start with a letter.
func chatActivityMethod(method string) bool {
	if method == "" || len(method) > 64 || !strings.Contains(method, ".") {
		return false
	}
	for _, segment := range strings.Split(method, ".") {
		if segment == "" || segment[0] < 'a' || segment[0] > 'z' {
			return false
		}
		for i := 0; i < len(segment); i++ {
			if c := segment[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
				return false
			}
		}
	}
	return true
}

func chatSystemSeverity(severity string) chatui.SystemSeverity {
	switch severity {
	case "warning":
		return chatui.SystemWarning
	case "error":
		return chatui.SystemError
	}
	return chatui.SystemInfo
}
