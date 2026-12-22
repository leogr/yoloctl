//go:build linux && amd64

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One space that can't be read is a row that says why; the healthy one stays
// listed.
func TestSpaceListShowsAnUnreadableSpaceBesideTheOthers(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		damage       func(*testing.T, string)
	}{
		{"interrupted launch", "VM launch interrupted", interruptLaunch},
		{"no configuration", "no such file", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "vm.json")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shortYoloctlHome(t)
			stoppedFirecrackerSpace(t, "work", workDisk)
			tc.damage(t, stoppedFirecrackerSpace(t, "trial", trialDisk))
			run := func(args ...string) string {
				t.Helper()
				root := newClientRootCmd()
				var out bytes.Buffer
				root.SetOut(&out)
				root.SetErr(&out)
				root.SetArgs(append([]string{"space", "list"}, args...))
				if err := root.ExecuteContext(t.Context()); err != nil {
					t.Fatalf("space list %v: %v\n%s", args, err, out.String())
				}
				return out.String()
			}
			var rows []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
				Detail string `json:"status_detail"`
			}
			if err := json.Unmarshal([]byte(run("--json")), &rows); err != nil {
				t.Fatal(err)
			}
			if len(rows) != 2 || rows[0].Name != "trial" || rows[0].Status != "Unavailable" || !strings.Contains(rows[0].Detail, tc.reason) ||
				rows[1].Name != "work" || rows[1].Status != "Stopped" || rows[1].Detail != "" {
				t.Errorf("rows %+v", rows)
			}
			table := run()
			for _, want := range []string{"Unavailable", tc.reason, "Stopped"} {
				if !strings.Contains(table, want) {
					t.Errorf("the table lacks %q:\n%s", want, table)
				}
			}
		})
	}
}
