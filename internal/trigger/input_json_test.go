package trigger

import (
	"encoding/json"
	"testing"
)

// A lifecycle observation carries its matching entries from the worker to the
// controller as JSON. A literal recipe input that the declaration accepts and
// stores must survive that hop unchanged: otherwise the controller's strict
// decode drops every observation of the operation, or the entry digest never
// matches the saved entry again.
func TestTriggerLiteralInputSurvivesWorkerJSON(t *testing.T) {
	for name, tc := range map[string]struct{ escaped, want string }{
		"del":   {`a\x7fb`, "a\x7fb"},
		"nel":   {`a\x85b`, "a\u0085b"},
		"empty": {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			list, err := Parse(`[{name: keys, on: session.started, run: {recipe: sample, inputs: {text: "` + tc.escaped + `"}}}]`)
			if err != nil {
				t.Fatalf("declaration refused: %v", err)
			}
			saved := list[0].Run.Inputs["text"]
			if saved.Literal == nil || *saved.Literal != tc.want {
				t.Fatalf("saved literal = %v, want %q", saved.Literal, tc.want)
			}
			raw, err := json.Marshal(list)
			if err != nil {
				t.Fatal(err)
			}
			var received List
			if err := json.Unmarshal(raw, &received); err != nil {
				t.Fatalf("controller cannot decode the entries its worker sent: %v", err)
			}
			got := received[0].Run.Inputs["text"]
			if got.Literal == nil || *got.Literal != tc.want || got.From != "" {
				t.Fatalf("literal changed on the wire: got %+v, want %q (JSON %s)", got, tc.want, raw)
			}
		})
	}
}

func TestTriggerJSONInputAlternatives(t *testing.T) {
	var input Input
	if err := json.Unmarshal([]byte(`{"from":"event.name"}`), &input); err != nil || input.From != "event.name" || input.Literal != nil {
		t.Fatalf("from field: %+v, %v", input, err)
	}
	if err := json.Unmarshal([]byte(`""`), &input); err != nil || input.From != "" || input.Literal == nil || *input.Literal != "" {
		t.Fatalf("empty literal: %+v, %v", input, err)
	}
	for _, raw := range []string{`null`, `123`, `{}`, `{"from":""}`, `{"from":"a","from":"b"}`, `{"from":"a","extra":"b"}`, `{"bad":"a"}`} {
		if json.Unmarshal([]byte(raw), &input) == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
