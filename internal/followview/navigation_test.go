package followview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/filelink"
)

func TestLinkedReadersRejectReplacementAndRevokedGrants(t *testing.T) {
	root := fixtureDir(t)
	other := fixtureDir(t)
	path := filepath.Join(root, "a.md")
	outside := filepath.Join(other, "secret")
	writeFixture(t, path, []byte("inside"))
	writeFixture(t, outside, []byte("outside"))
	for _, mode := range []string{"host", "vm"} {
		target := filelink.Target{Mode: mode, Path: path, Root: root}
		var probe filelink.Probe = HostProbe
		grants := []string{root}
		vm := guestReader(path, func() []string { return grants })
		vm.Root = root
		var reader Reader = HostReader{Path: path, Root: root}
		if mode == "vm" {
			target.Space = "dev"
			probe = vm.Probe
			reader = vm
		}
		if e := probe(context.Background(), []filelink.Target{target})[target]; e != nil {
			t.Fatal(mode, e)
		}
		if e := os.Rename(path, path+".saved"); e != nil {
			t.Fatal(e)
		}
		if e := os.Symlink(outside, path); e != nil {
			t.Fatal(e)
		}
		if e := probe(context.Background(), []filelink.Target{target})[target]; e == nil {
			t.Fatal(mode, "symlink admitted")
		}
		if _, e := reader.Read(context.Background(), Query{}); e == nil {
			t.Fatal(mode, "replacement read escaped root")
		}
		// Ordinary explicit host follow retains its existing symlink behavior.
		if mode == "host" {
			s, e := (HostReader{Path: path}).Read(context.Background(), Query{})
			if e != nil || string(s.Data) != "outside" {
				t.Fatal(s, e)
			}
		}
		if e := os.Remove(path); e != nil {
			t.Fatal(e)
		}
		if e := os.Rename(path+".saved", path); e != nil {
			t.Fatal(e)
		}
		if mode == "vm" {
			grants = nil
			if _, e := reader.Read(context.Background(), Query{}); e == nil {
				t.Fatal("revoked grant read")
			}
		}
	}
	for _, path := range []string{root, filepath.Join(root, "missing")} {
		target := filelink.Target{Mode: "host", Root: root, Path: path}
		if HostProbe(context.Background(), []filelink.Target{target})[target] == nil {
			t.Fatal("nonregular/missing admitted")
		}
	}
}

func TestVMProbeKeepsOtherGrantedTargetsWhenFirstWasRevoked(t *testing.T) {
	root := fixtureDir(t)
	left, right := filepath.Join(root, "left"), filepath.Join(root, "right")
	for _, p := range []string{left, right} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(p, "a.md"), []byte("file"))
	}
	first := filelink.Target{Mode: "vm", Space: "dev", Root: root, Path: filepath.Join(left, "a.md")}
	second := first
	second.Path = filepath.Join(right, "a.md")
	reader := guestReader(first.Path, func() []string { return []string{right} })
	got := reader.Probe(context.Background(), []filelink.Target{first, second})
	if got[first] == nil || got[second] != nil {
		t.Fatalf("mixed current grant results: %v", got)
	}
}

func TestVMProbeBatchDistinguishesMissingMeasurementFromRefusal(t *testing.T) {
	root := fixtureDir(t)
	paths := []string{filepath.Join(root, "ok.md"), filepath.Join(root, "denied.md"), filepath.Join(root, "unknown.md")}
	targets := make([]filelink.Target, 0, len(paths))
	for _, path := range paths {
		targets = append(targets, filelink.Target{Mode: "vm", Space: "work", Path: path, Root: root})
	}
	reader := VMReader{
		Authority: func(context.Context) (VMAccess, error) {
			return VMAccess{Roots: []string{root}, Remedy: func() string { return "select the current build" }}, nil
		},
		Command: guestCommandWith(guestFixture{Reply: fmt.Sprintf(`{"probes":{%q:"",%q:"file refused"}}`, paths[0], paths[1])}),
	}
	results, err := reader.ProbeBatch(t.Context(), targets)
	if err == nil || !strings.Contains(err.Error(), "select the current build") {
		t.Fatalf("missing measurement lost remedy: %v", err)
	}
	if ok, measured := results[targets[0]]; !measured || ok != nil {
		t.Errorf("success = %v, measured %t", ok, measured)
	}
	if refusal := results[targets[1]]; refusal == nil || refusal.Error() != "file refused" {
		t.Errorf("refusal = %v", refusal)
	}
	if _, measured := results[targets[2]]; measured {
		t.Error("missing measurement was flattened into a refusal")
	}
}
