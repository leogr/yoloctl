//go:build linux

package observe_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
)

// The writer keeps two files. Three rotations lose nothing if the position is
// saved between them, and end in a gap if it isn't.
func TestAPositionSavedBetweenRotationsLosesNoReport(t *testing.T) {
	for _, tc := range []struct {
		name    string
		between bool
		health  observe.Health
		lines   int
	}{{"saved between", true, observe.HealthOK, 8}, {"saved once", false, observe.HealthGap, 5}} {
		t.Run(tc.name, func(t *testing.T) {
			profile, err := agentprofile.Lookup("claude")
			if err != nil {
				t.Fatal(err)
			}
			at := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
			rec := agentsession.NewRecord(agentsession.Scope{BoxID: "box-id", Account: "main", Provider: "claude", IDFormat: profile.Session.RecordIDFormat()})
			if err := rec.Allocate(agentsession.KindAssign, at); err != nil {
				t.Fatal(err)
			}
			gen := rec.Launch.Generation
			if err := rec.Dispatch(gen, rec.Launch.Token, "req", "inc", at); err != nil {
				t.Fatal(err)
			}
			if err := rec.Bind(rec.Launch.Token, "7@x", at); err != nil {
				t.Fatal(err)
			}
			rec.BeginObservation(gen, observe.HealthNoReport, "")
			dir, uid := observe.PreparedRoot(t, gen)
			file := func(k int) string {
				return filepath.Join(dir, fmt.Sprintf("gen-%d", gen), fmt.Sprintf("events.%d.jsonl", k))
			}
			seen, stamp := map[string]int{}, 0
			save := func() {
				res, err := observe.Read(dir, gen, rec.ObservationCursor(gen), uid, at)
				if err != nil {
					t.Fatal(err)
				}
				for _, o := range res.Observations {
					seen[fmt.Sprintf("%d:%d", o.K, o.Offset)]++
				}
				rec.Apply(res, agentsession.FoldFor(profile))
			}
			for k := range 4 {
				var lines strings.Builder
				for range 2 {
					stamp++
					fmt.Fprintf(&lines, `{"v":1,"event":"Stop","pid":42,"ts":"2026-12-25T12:00:%02dZ","effort":"high"}`+"\n", stamp)
				}
				if err := os.WriteFile(file(k), []byte(lines.String()), 0o600); err != nil {
					t.Fatal(err)
				}
				if k >= 2 {
					if err := os.Remove(file(k - 2)); err != nil {
						t.Fatal(err)
					}
				}
				if tc.between || k == 0 {
					save()
				}
			}
			save()
			for place, n := range seen {
				if n != 1 {
					t.Errorf("the line at %s was applied %d times", place, n)
				}
			}
			if rec.Observed.Health != string(tc.health) || tc.between && len(seen) != tc.lines {
				t.Fatalf("health %s after %d lines, want %s and %d", rec.Observed.Health, len(seen), tc.health, tc.lines)
			}
		})
	}
}
