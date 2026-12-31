package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestSpaceListWithUnavailableFirecracker(t *testing.T) {
	_, reason := vmhost.Driver("firecracker")
	if reason == nil {
		t.Skip("this build includes Firecracker")
	}
	fakeLima(t)
	saveSpaceLookupFixture(t, "dev")
	lab := saveSpaceLookupFixture(t, "lab")
	lab.VM.Backend, lab.VM.Image = "firecracker", t.TempDir()
	if err := lab.Save(); err != nil {
		t.Fatal(err)
	}
	out, err := executeSpaceLookupCLI(t, "space", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Name, Status string
		Detail       string `json:"status_detail"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 2 || rows[0].Name != "dev" ||
		rows[0].Status != "Absent" || rows[1].Name != "lab" || rows[1].Status != "Unavailable" || rows[1].Detail != reason.Error() {
		t.Fatalf("list %q: %v", out, err)
	}
}

func TestTrialRecordKeepsOrdinarySpaceVisible(t *testing.T) {
	for _, tool := range []string{"with-limactl", "without-limactl"} {
		t.Run(tool, func(t *testing.T) {
			fakeLima(t)
			firecracker := vmhost.DefaultBackend() == "firecracker"
			if tool == "without-limactl" {
				t.Setenv("PATH", t.TempDir())
			}
			// A declared Lima space itself needs limactl. Without it
			// use Firecracker where linked, or just the trial elsewhere.
			if firecracker || tool == "with-limactl" {
				dev := saveSpaceLookupFixture(t, "dev")
				if firecracker {
					dev.VM.Backend, dev.VM.Image = "firecracker", t.TempDir()
					if err := dev.Save(); err != nil {
						t.Fatal(err)
					}
				}
			}
			list := func() []json.RawMessage {
				t.Helper()
				out, err := executeSpaceLookupCLI(t, "space", "list", "--json")
				if err != nil {
					t.Fatal(err)
				}
				var rows []json.RawMessage
				if err := json.Unmarshal([]byte(out), &rows); err != nil {
					t.Fatal(err)
				}
				return rows
			}
			before := list()
			if (firecracker || tool == "with-limactl") && len(before) != 1 {
				t.Fatalf("no ordinary row: %v", before)
			}
			// Model a bootstrap saved by the trial program in the same home.
			lab := saveSpaceLookupFixture(t, "lab")
			root, err := layout.VMImagesDir("libkrun")
			if err != nil {
				t.Fatal(err)
			}
			lab.VM.Backend, lab.VM.Image = "libkrun", filepath.Join(root, strings.Repeat("a", 64))
			raw, err := strictyaml.Marshal(lab)
			if err != nil {
				t.Fatal(err)
			}
			dir, err := layout.SpaceBundleDir(lab.Name)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "space.yaml"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			owner, err := spaceconfig.BootstrapForDiskStrict(lab.DiskID)
			if err != nil || owner == nil || owner.Name != lab.Name {
				t.Fatalf("lost trial disk owner: %v %v", owner, err)
			}
			if !vmapi.KnownBackend("libkrun") {
				const want = "This build cannot save settings for trial space lab. Its saved settings are unchanged. Retry with the libkrun trial build for this computer."
				if err := owner.Save(); err == nil || err.Error() != want {
					t.Fatalf("ordinary save: %v", err)
				}
				if got, err := os.ReadFile(filepath.Join(dir, "space.yaml")); err != nil || string(got) != string(raw) {
					t.Fatalf("trial settings changed or unreadable: %v", err)
				}
			}
			owner.VM.Image = filepath.Join(t.TempDir(), "vm-images", "libkrun", strings.Repeat("a", 64))
			other, err := strictyaml.Marshal(owner)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := spaceconfig.ParseBootstrap(other); err == nil {
				t.Fatal("accepted a trial from a different image store")
			}
			after := list()
			if len(after) != len(before)+1 || len(before) == 1 && string(after[0]) != string(before[0]) {
				t.Fatalf("lost row: %v -> %v", before, after)
			}
			if _, err := vmhost.Driver("libkrun"); err != nil {
				last := after[len(after)-1]
				var row struct {
					Name, Status string
					Detail       string `json:"status_detail"`
					Type         string `json:"vm_type"`
				}
				if err := json.Unmarshal(last, &row); err != nil {
					t.Fatal(err)
				}
				if row.Name != "lab" || row.Status != "Unavailable" || row.Type != "libkrun" || row.Detail != err.Error() {
					t.Fatalf("wrong unavailable row: %s", last)
				}
				out, listErr := executeSpaceLookupCLI(t, "space", "list")
				if listErr != nil || !strings.Contains(out, "Unavailable") || !strings.Contains(out, row.Detail) ||
					(len(before) == 1 && !strings.Contains(out, "dev")) {
					t.Fatalf("text output %q: %v", out, listErr)
				}
			}
		})
	}
}
