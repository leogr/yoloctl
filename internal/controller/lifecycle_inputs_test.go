package controller

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/leogr/yoloctl/internal/trigger"
)

// A bad literal in the second fact used to drop the entire batch or
// change the input before comparison with the saved entry.
func TestLifecycleCheckpointPreservesTriggerInputs(t *testing.T) {
	for name, value := range map[string]string{"plain": "ab", "del": `a\x7fb`, "nel": `a\x85b`} {
		t.Run(name, func(t *testing.T) {
			entries, err := trigger.Parse(`[{name: keys, on: session.started, run: {recipe: sample, inputs: {text: "` + value + `"}}}]`)
			if err != nil {
				t.Fatal(err)
			}
			want := []LifecycleFact{{Event: BoxStarted, Box: "first"}, {Event: SessionStarted, Box: "second", Entries: entries}}
			data, err := json.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.CreateTemp(t.TempDir(), "checkpoint")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()
			if _, err := file.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(data))), data...)); err != nil {
				t.Fatal(err)
			}
			if _, err := file.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			var got []LifecycleFact
			if err := readLifecycleCheckpoint(t.Context(), file, func(_ context.Context, fact LifecycleFact) error {
				got = append(got, fact)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("input %q: received %d of %d facts, want exact values: %+v", value, len(got), len(want), got)
			}
		})
	}
}
