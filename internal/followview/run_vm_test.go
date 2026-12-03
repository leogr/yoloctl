package followview

import (
	"context"
	"path/filepath"
	"testing"
)

func TestVMSnapshotKeepsTheGrantsDisk(t *testing.T) {
	for _, change := range []bool{false, true} {
		root := fixtureDir(t)
		path := filepath.Join(root, "steps.md")
		disk := "D1"
		reader := pythonReader(path, nil)
		reader.Authority = func(context.Context) (VMAccess, error) {
			if change {
				disk = "D2"
			}
			writeFixture(t, path, []byte("steps from "+disk))
			return VMAccess{Roots: []string{root}, Disk: disk}, nil
		}
		s, err := reader.Read(t.Context(), Query{})
		if err == nil && string(s.Data) != "steps from "+s.Disk {
			t.Fatalf("document %q labelled %q", s.Data, s.Disk)
		}
		if !change && err != nil {
			t.Fatal(err)
		}
	}
}
