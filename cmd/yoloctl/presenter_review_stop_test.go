// archyAstra's and archyAstra2's review fixtures for B2b-2b 52e6f13b, kept as
// regression tests.

package main

import (
	"slices"
	"strings"
	"testing"
)

func TestLifecycleReviewBusyStopReportsTheFinalRead(t *testing.T) {
	for _, tc := range []struct {
		name         string
		observations []boxRead
		stopped      []string
		diagnostic   string
	}{
		{"replacement before effect", []boxRead{{besideC, true}}, nil, "Nothing was stopped"},
		{"same container stops", []boxRead{{besideT, true}, {besideT, false}}, []string{besideT}, ""},
		{"replacement running after effect", []boxRead{{besideT, true}, {besideC, true}}, []string{besideT}, "this stop targeted container"},
		{"replacement stopped after effect", []boxRead{{besideT, true}, {besideC, false}}, []string{besideT}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			box := &fakeBox{reads: tc.observations}
			steps := presentedBesideSteps(box.steps(), "work", "coder", besideT)
			err := stopTargetBeside(t.Context(), "coder", steps)
			if !slices.Equal(box.stops, tc.stopped) {
				t.Fatalf("engine stops %v, want %v", box.stops, tc.stopped)
			}
			if tc.diagnostic == "" && err != nil || tc.diagnostic != "" && (err == nil || !strings.Contains(err.Error(), tc.diagnostic)) {
				t.Fatalf("engine stops %v, result %v, want diagnostic %q", box.stops, err, tc.diagnostic)
			}
		})
	}
}
