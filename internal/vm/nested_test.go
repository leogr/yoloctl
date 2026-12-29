package vm

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestNestedBootNoticeReasonsAndSuppression(t *testing.T) {
	for _, tt := range []struct{ os, backend, driver, arch, chip, version, reason string }{
		{"linux", "lima", "qemu", "aarch64", "", "", "yoloctl does not manage it for Lima on this system"},
		{"darwin", "lima", "vz", "aarch64", "Apple M2", "15", "this Mac needs Apple M3 or later and macOS 15 or later (found Apple M2, macOS 15)"},
		{"darwin", "lima", "vz", "aarch64", "", "", "yoloctl could not tell whether this Mac supports it; --nested-virtualization on makes Lima decide"},
		{"darwin", "lima", "vz", "", "Apple M3", "15", "yoloctl manages this setting only for Lima vz instances with a native aarch64 guest (found driver vz, guest unknown); the VM type is fixed at creation"},
	} {
		result, err := vmapi.ResolveNestedVirtualization("auto", tt.backend, vmapi.Instance{VMType: tt.driver, Arch: tt.arch}, vmapi.NestedHostFacts{OS: tt.os, Chip: tt.chip, Version: tt.version})
		if err != nil || result.Reason != tt.reason {
			t.Fatalf("%+v: %+v %v", tt, result, err)
		}
		want := "nested virtualization is not enabled by yoloctl for space fixture: " + tt.reason + ". To silence this: yoloctl space set fixture --nested-virtualization off"
		if got := nestedBootNotice("fixture", tt.backend, "", result); got != want {
			t.Fatalf("notice: %s", got)
		}
		for _, pref := range []string{"on", "off"} {
			if got := nestedBootNotice("fixture", tt.backend, pref, result); got != "" {
				t.Fatal(got)
			}
		}
	}
	if got := nestedBootNotice("fixture", "lima", "auto", vmapi.NestedResolution{Enabled: true}); got != "" {
		t.Fatal(got)
	}
}

func TestNestedCreateRejectsUnsupportedOnBeforeAllocation(t *testing.T) {
	for _, route := range []struct{ backend, os string }{{"lima", "linux"}, {"firecracker", "darwin"}, {"firecracker", "linux"}} {
		err := ValidateNestedCreateRequest("on", route.backend, vmapi.NestedHostFacts{OS: route.os})
		if err == nil || !strings.Contains(err.Error(), "create with --nested-virtualization off or auto") {
			t.Fatalf("%+v: %v", route, err)
		}
		for _, preference := range []string{"auto", "off", ""} {
			if err := ValidateNestedCreateRequest(preference, route.backend, vmapi.NestedHostFacts{OS: route.os}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := ValidateNestedCreateRequest("on", "lima", vmapi.NestedHostFacts{OS: "darwin"}); err != nil {
		t.Fatal("must defer actual-instance and VZ runtime checks", err)
	}
}
