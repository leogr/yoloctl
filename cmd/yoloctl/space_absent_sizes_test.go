package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

// A space whose VM does not exist (creation or `space recreate` failed after
// the bootstrap was saved) is listed as Absent from its bootstrap. Its row
// and `space show` give the saved memory, and the list the saved system disk,
// instead of 0B.
func TestAbsentSpaceShowsItsSavedSizes(t *testing.T) {
	fakeLima(t)
	cfg, err := spaceconfig.New("gone", t.TempDir(), "personal")
	if err != nil {
		t.Fatal(err)
	}
	cfg.AccountDiskUUID = "fixture-gone"
	boot, _, err := spaceconfig.Split(cfg, 1000, 1000, "list-fixture")
	if err != nil {
		t.Fatal(err)
	}
	boot.Bundle = "list-fixture"
	boot.VM.Backend, boot.VM.CPUs, boot.VM.Memory, boot.VM.Disk, boot.VM.DataDisk = "lima", 6, "8GiB", "40GiB", "12GiB"
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := newSpaceListCmd()
		var out bytes.Buffer
		cmd.SetArgs(args)
		cmd.SetOut(&out)
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	var row []string
	table := run()
	for _, line := range strings.Split(table, "\n") {
		if fields := strings.Fields(line); len(fields) >= 6 && fields[0] == "gone" {
			row = fields
		}
	}
	// NAME STATUS CPUS MEMORY SYSTEM-DISK DATA-DISK DIR
	if row == nil || row[1] != "Absent" {
		t.Fatalf("no Absent row for the space:\n%s", table)
	}
	// Control: the row is built from the bootstrap.
	if row[2] != "6" || row[5] != "12.0GiB" {
		t.Fatalf("control: saved CPUs and data disk not shown:\n%s", table)
	}
	if row[3] != "8.0GiB" || row[4] != "40.0GiB" {
		t.Errorf("space list shows memory %s and system disk %s for a space saved with 8GiB and 40GiB:\n%s", row[3], row[4], table)
	}
	var rows []struct {
		Name   string `json:"name"`
		CPUs   int    `json:"cpus"`
		Memory uint64 `json:"memory_bytes"`
		Disk   uint64 `json:"disk_bytes"`
	}
	if err := json.Unmarshal([]byte(run("--json")), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("%v %+v", err, rows)
	}
	if rows[0].CPUs != 6 {
		t.Fatalf("control: JSON cpus %d", rows[0].CPUs)
	}
	if rows[0].Memory != 8*diskGiB || rows[0].Disk != 40*diskGiB {
		t.Errorf("space list --json reports memory_bytes %d and disk_bytes %d for a space saved with 8GiB and 40GiB", rows[0].Memory, rows[0].Disk)
	}

	// space show: the saved memory, and the system disk keeps its saved label.
	show := &cobra.Command{Use: "show", RunE: controllerSpaceShow}
	show.Flags().Bool("json", false, "")
	var out bytes.Buffer
	show.SetArgs([]string{"gone"})
	show.SetOut(&out)
	show.SetErr(&bytes.Buffer{})
	if err := show.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if text := out.String(); !strings.Contains(text, "Memory:     8.0GiB\n") || !strings.Contains(text, "Disk:       40GiB (saved)\n") {
		t.Errorf("space show of a space without a VM:\n%s", text)
	}
}
