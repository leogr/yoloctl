package openshell

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/safepath"
)

// bug-first-prepare-cut-box-stuck (D2). A create killed during its first
// preparation leaves the created container, its reservation (origin.json and
// the launcher record) and part or all of the first generation, but no
// current.json. Destroy and recreate admit and remove it as an abandoned
// first start; anything a started box writes refuses before any effect.

var firstPreparationCuts = []string{"killed after the reservation", "killed during the first preparation",
	"killed between the record and current.json", "killed during the current.json write"}

type abandonedFixture struct {
	materialFixture
	control, folder string
	id              AbandonedFirstStartIdentity
}

// firstPreparationCut builds the runtime folder as create leaves it, under
// control/containers/<incarnation>: a real first generation and its origin,
// then one shape of the cut.
func firstPreparationCut(t *testing.T, shape string, unconfined bool) abandonedFixture {
	t.Helper()
	f := newMaterialFixture(t)
	if unconfined {
		f.record.Launch.UnconfinedNetwork = true
		f.writeRecords(t)
	}
	b := f.record.Launch.Binding
	a := abandonedFixture{materialFixture: f, control: t.TempDir(), id: AbandonedFirstStartIdentity{
		Space: b.Space, DiskID: b.DiskID, DiskUUID: b.DiskUUID, Box: b.Box, Launch: f.record.Launch.HelperLaunch(),
		UID: int(f.record.Launch.UID), GID: int(f.record.Launch.GID)}}
	if err := os.Chmod(a.control, 0o700); err != nil {
		t.Fatal(err)
	}
	makeFixtureDirectory(t, filepath.Join(a.control, "containers"))
	a.folder = filepath.Join(a.control, "containers", b.Incarnation)
	if err := os.Rename(f.root.Name(), a.folder); err != nil {
		t.Fatal(err)
	}
	origin, err := json.Marshal(generationOrigin(f.record))
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, body []byte) {
		if err := os.WriteFile(filepath.Join(a.folder, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("origin.json", origin)
	write(LauncherCapabilityName, []byte("1\n"))
	removeFixture(t, filepath.Join(a.folder, "current.json"))
	switch shape {
	case "killed after the reservation":
		if err := os.RemoveAll(filepath.Join(a.folder, "generations")); err != nil {
			t.Fatal(err)
		}
	case "killed during the first preparation":
		if err := os.RemoveAll(filepath.Join(a.folder, "generations", f.record.Generation)); err != nil {
			t.Fatal(err)
		}
		writeFixtureFile(t, filepath.Join(partialGeneration(t, a.folder, 4), "supervisor", writerTemporary))
	case "killed between the record and current.json":
	case "killed during the current.json write":
		write(writerTemporary, []byte("partial"))
	default:
		t.Fatal("unknown shape", shape)
	}
	return a
}

func (a abandonedFixture) admit(t *testing.T) (*NativeAbandonedFirstStart, error) {
	t.Helper()
	admitted, err := admitAbandonedFirstStartAt(t.Context(), a.control, a.id, a.release, a.owners)
	if admitted != nil {
		t.Cleanup(func() { _ = admitted.Close() })
	}
	return admitted, err
}

// What start and destroy read first: agentbox's readRuntimeMetadata reads
// current.json through safepath.ReadFileInfo before any effect.
func TestFirstPreparationCutHasNoSelection(t *testing.T) {
	for _, shape := range firstPreparationCuts {
		t.Run(shape, func(t *testing.T) {
			a := firstPreparationCut(t, shape, false)
			if _, _, err := safepath.ReadFileInfo(a.folder, "current.json", 1<<20); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("selection read: %v", err)
			}
		})
	}
}

func TestAbandonedFirstStartIsRemovedWhole(t *testing.T) {
	for _, unconfined := range []bool{false, true} {
		for _, shape := range firstPreparationCuts {
			t.Run(shape, func(t *testing.T) {
				a := firstPreparationCut(t, shape, unconfined)
				admitted, err := a.admit(t)
				if err != nil {
					t.Fatalf("admission (unconfined %v): %v", unconfined, err)
				}
				if err := admitted.Verify(t.Context()); err != nil {
					t.Fatalf("the check before the container's removal: %v", err)
				}
				if err := admitted.RemoveAfterContainerRemoval(t.Context()); err != nil {
					t.Fatalf("removal: %v", err)
				}
				if _, err := os.Lstat(a.folder); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("the folder remains: %v", err)
				}
			})
		}
	}
}

// Anything a started box writes, or anything foreign, refuses before any
// unlink: the folder is left exactly as it was.
func TestAbandonedFirstStartRefusesWhatOnlyAStartedBoxHas(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(t *testing.T, a abandonedFixture)
	}{
		{"activation evidence", "more than a first preparation", func(t *testing.T, a abandonedFixture) {
			writeFixtureFile(t, filepath.Join(a.folder, "generations", a.record.Generation, "status", "runtime.json"))
		}},
		{"a forwards directory", "more than a first preparation", func(t *testing.T, a abandonedFixture) {
			makeFixtureDirectory(t, filepath.Join(a.folder, "generations", a.record.Generation, "status", "forwards"))
		}},
		{"namespace state", "namespace state", func(t *testing.T, a abandonedFixture) {
			makeFixtureDirectory(t, filepath.Join(a.control, "namespace-pins"))
			makeFixtureDirectory(t, filepath.Join(a.control, "namespace-pins", a.id.Launch.Incarnation))
		}},
		{"a selection", "current.json", func(t *testing.T, a abandonedFixture) {
			raw, _ := json.Marshal(a.record)
			if err := os.WriteFile(filepath.Join(a.folder, "current.json"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"another box's origin", "origin.json", func(t *testing.T, a abandonedFixture) {
			a.id.Box = "other"
			raw, _ := json.Marshal(containerOrigin{a.id.Space, a.id.DiskID, a.id.DiskUUID, "other", a.id.Launch.Incarnation, a.id.Launch.Qualification, a.id.Launch.HelperSHA256})
			if err := os.WriteFile(filepath.Join(a.folder, "origin.json"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"an unknown entry", "not an entry yoloctl writes", func(t *testing.T, a abandonedFixture) {
			writeFixtureFile(t, filepath.Join(a.folder, "unexpected"))
		}},
		{"a changed launcher record", LauncherCapabilityName, func(t *testing.T, a abandonedFixture) {
			if err := os.WriteFile(filepath.Join(a.folder, LauncherCapabilityName), []byte("2\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := firstPreparationCut(t, "killed between the record and current.json", false)
			tc.change(t, a)
			before := folderListing(t, a.folder)
			if _, err := a.admit(t); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("admitted, or refused without its reason: %v", err)
			}
			if after := folderListing(t, a.folder); !slices.Equal(before, after) {
				t.Fatalf("a refusal changed the folder: %v -> %v", before, after)
			}
		})
	}
}

// The folder must still be the admitted one before the container's removal
// (archyNino r1 2) and before its own. A change the classifier refuses is
// refused by it; a change it would admit is refused because it differs from
// what was admitted.
func TestAbandonedFirstStartRefusesAChangeAfterAdmission(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(t *testing.T, a abandonedFixture)
	}{
		{"activation evidence", "is not an interrupted start", func(t *testing.T, a abandonedFixture) {
			writeFixtureFile(t, filepath.Join(a.folder, "generations", interruptedName, "status", "runtime.json"))
		}},
		{"a new writer temporary", "changed after it was checked", func(t *testing.T, a abandonedFixture) {
			writeFixtureFile(t, filepath.Join(a.folder, writerTemporary))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := firstPreparationCut(t, "killed during the first preparation", false)
			admitted, err := a.admit(t)
			if err != nil {
				t.Fatal(err)
			}
			tc.change(t, a)
			before := folderListing(t, a.folder)
			if err := admitted.Verify(t.Context()); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("the check before the container's removal passed a changed folder: %v", err)
			}
			if err := admitted.RemoveAfterContainerRemoval(t.Context()); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("a changed folder was removed: %v", err)
			}
			if after := folderListing(t, a.folder); !slices.Equal(before, after) {
				t.Fatalf("a refused removal changed the folder: %v -> %v", before, after)
			}
		})
	}
}

func folderListing(t *testing.T, root string) []string {
	t.Helper()
	var names []string
	if err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		names = append(names, path)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return names
}
