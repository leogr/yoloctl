package followview

import (
	"path/filepath"
	"testing"
)

func TestVMSnapshotKeepsTheGrantsDisk(t *testing.T) {
	for _, change := range []bool{false, true} {
		root := fixtureDir(t)
		path := filepath.Join(root, "steps.md")
		disk := "D1"
		reader := pythonReader(path, func() []string {
			if change {
				disk = "D2"
			}
			writeFixture(t, path, []byte("steps from "+disk))
			return []string{root}
		})
		reader.Disk = func() string { return disk }
		s, err := reader.Read(t.Context(), Query{})
		if err == nil && string(s.Data) != "steps from "+s.Disk {
			t.Fatalf("document %q labelled %q", s.Data, s.Disk)
		}
		if !change && err != nil {
			t.Fatal(err)
		}
	}
}
