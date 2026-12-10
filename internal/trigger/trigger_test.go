package trigger

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/strictyaml"
)

func TestStrictTriggerList(t *testing.T) {
	const entry = "{name: wait, on: session.started, run: {recipe: sample, inputs: {filter: '', target: {from: box.name}}}}"
	good, err := Parse("[" + entry + "]")
	if err != nil {
		t.Fatal(err)
	}
	empty, err := Parse("[]")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("explicit empty: %v, %v", empty, err)
	}
	for _, tc := range []struct{ raw, problem string }{
		{"", "list"},
		{"null", "list"},
		{"[" + entry + "," + entry + "]", "duplicate"},
		{"[" + strings.Replace(entry, "session.started", "unknown", 1) + "]", "unknown event"},
		{"[" + strings.Replace(entry, "box.name", "hook.source", 1) + "]", "cannot bind"},
		{"[" + strings.Replace(entry, "run:", "when: {chat.enrolled: true}, run:", 1) + "]", "literal strings"},
		{"[" + strings.Replace(entry, "target: {from: box.name}", "target: {from: box.name, extra: yes}", 1) + "]", "single from"},
		{"[" + strings.Replace(entry, "run:", "extra: true, run:", 1) + "]", "field extra"},
		{"[{name: bad, on: box.started, run: {command: [box], recipe: sample}}]", "one recipe"},
		{"[{name: bad, on: box.started, run: {command: [box, 1]}}]", "argv strings"},
		{"[{name: bad, on: box.stopped, run: {recipe: sample}}]", "RUNNING_PEER"},
	} {
		if _, err := Parse(tc.raw); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("%s: got %v, want %q", tc.raw, err, tc.problem)
		}
	}
	for _, codec := range []struct {
		marshal   func(any) ([]byte, error)
		unmarshal func([]byte, any) error
	}{{strictyaml.Marshal, strictyaml.Decode}, {json.Marshal, json.Unmarshal}} {
		data, err := codec.marshal(good)
		if err != nil {
			t.Fatal(err)
		}
		var decoded List
		if err := codec.unmarshal(data, &decoded); err != nil || !reflect.DeepEqual(good, decoded) {
			t.Fatalf("round trip: %s, %+v, %v", data, decoded, err)
		}
	}
}
