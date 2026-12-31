//go:build libkrun

package main

import (
	"bytes"
	"strings"
	"testing"

	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestTrialLabelKeepsOrdinarySpaceColumns(t *testing.T) {
	render := func(rows ...vmhost.Instance) string {
		t.Helper()
		var out bytes.Buffer
		if err := printInstances(&out, rows, nil); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	first := vmhost.Instance{Name: "aa", VMType: "vz", Status: "Running", CPUs: 4, Memory: 8 << 30, Disk: 40 << 30, Dir: "/a"}
	middle, last := first, first
	middle.Name, middle.VMType, middle.Dir = "bb", "libkrun", "/b"
	last.Name, last.VMType, last.Dir = "cc", "firecracker", "/c"

	ordinary := render(first, last)
	mixed := render(first, middle, last)
	if !strings.Contains(mixed, "/b\n  VM type: libkrun (trial)\ncc ") {
		t.Fatalf("misplaced trial label:\n%s", mixed)
	}
	middle.StatusDetail = "reason"
	withDetail := render(first, middle, last)
	if !strings.Contains(withDetail, "libkrun (trial)\n  reason\ncc ") {
		t.Fatalf("lost trial detail:\n%s", withDetail)
	}
	for _, line := range strings.Split(strings.TrimSuffix(ordinary, "\n"), "\n") {
		if !strings.Contains(mixed, line+"\n") || !strings.Contains(withDetail, line+"\n") {
			t.Fatalf("ordinary row %q moved after a same-width insertion:\n%s", line, mixed)
		}
	}
}
