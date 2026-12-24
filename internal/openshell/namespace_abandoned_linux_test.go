package openshell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// abandonedWorld is the inventory fixture's real files: records[0] and
// records[1] reserved, records[2] with a no-init marker.
type abandonedWorld struct {
	root, inc string
	lock      *namespacePinLock
	records   []RuntimeRecord
	cid       string
}

func newAbandonedWorld(t *testing.T) abandonedWorld {
	t.Helper()
	root, lock, records, cid := namespaceInventoryFixture(t)
	return abandonedWorld{root: root, inc: filepath.Join(root, "namespace-pins", lock.incarnation), lock: lock, records: records, cid: cid}
}

func (w abandonedWorld) origin(n int) string {
	return filepath.Join(w.inc, "origins", w.records[n].Generation+".json")
}
func (w abandonedWorld) folder(n int) string {
	return filepath.Join(w.inc, "pins", w.records[n].Generation)
}
func (w abandonedWorld) noinit() string { return filepath.Join(w.inc, noInitializationDirectory) }

func pinTemporaryName(n int) string { return fmt.Sprintf(".pin-%032x", n+1) }

func writeFile(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func removePath(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// abandonedShapes leave records[0] as each class N shape. The fixture's
// folder holds namespace and state.json; its origin is present.
var abandonedShapes = []struct {
	name    string
	folder  bool // the folder remains
	shape   func(*testing.T, abandonedWorld)
	noInitT bool // N4: a no-init temporary
}{
	{"N1", false, func(t *testing.T, w abandonedWorld) {
		removePath(t, filepath.Join(w.folder(0), "state.json"))
		removePath(t, filepath.Join(w.folder(0), "namespace"))
		removePath(t, w.folder(0))
		removePath(t, w.origin(0))
	}, false},
	{"N2-empty", true, func(t *testing.T, w abandonedWorld) {
		removePath(t, filepath.Join(w.folder(0), "state.json"))
		removePath(t, filepath.Join(w.folder(0), "namespace"))
		removePath(t, w.origin(0))
	}, false},
	{"N2-placeholder", true, func(t *testing.T, w abandonedWorld) {
		removePath(t, filepath.Join(w.folder(0), "state.json"))
		removePath(t, w.origin(0))
	}, false},
	{"N3", true, func(t *testing.T, w abandonedWorld) {
		removePath(t, filepath.Join(w.folder(0), "state.json"))
	}, false},
	{"N4", false, func(t *testing.T, w abandonedWorld) {
		removePath(t, filepath.Join(w.folder(0), "state.json"))
		removePath(t, filepath.Join(w.folder(0), "namespace"))
		removePath(t, w.folder(0))
		removePath(t, w.origin(0))
		writeFile(t, filepath.Join(w.noinit(), pinTemporaryName(9)), []byte(`{"schema"`))
	}, true},
}

// abandonedKernel scripts the owner hooks and the current mount table. Only
// the native base is mounted unless extra adds a line.
type abandonedKernel struct {
	*recoveryKernel
	extra string
	boot  string // the current boot settleAbandoned passes
}

func newAbandonedKernel() *abandonedKernel {
	return &abandonedKernel{boot: abandonedBoot, recoveryKernel: &recoveryKernel{native: 10, bind: 20, pin: 21, fail: map[string]error{}, failNth: map[string]int{}, lost: map[string]bool{}}}
}

func (k *abandonedKernel) bare(context.Context) error {
	if err := k.step("bare"); err != nil {
		return err
	}
	mounts, err := parseNativePinMounts([]byte("10 1 8:16 / /mnt/native rw - ext4 /dev/vdb rw\n" + k.extra))
	if err != nil {
		return err
	}
	return validateNoInitializationMounts(mounts, recoveryTarget, pinFileIdentity{unix.Mkdev(8, 16), 0, 10})
}

const abandonedBoot = "22222222-3333-4444-8555-666666666666"

// fixtureBoot is the boot the inventory fixture's origins record.
const fixtureBoot = "11111111-2222-4333-8444-555555555555"

// settleAbandoned runs the start/stop branch on records[0], with the real
// no-init publisher. The current boot differs from the origin's.
func settleAbandoned(t *testing.T, w abandonedWorld, k *abandonedKernel) (pinRetirementProgress, error) {
	t.Helper()
	a, found, err := observeAbandonedReservation(t.Context(), w.lock, w.records[0], w.cid, k.boot)
	if err != nil {
		return pinRetirementProgress{}, err
	}
	if !found {
		return pinRetirementProgress{}, errors.New("not an abandoned reservation")
	}
	defer func() { _ = a.Close() }()
	return stopAbandonedReservation(t.Context(), k.owner(), a, k.bare, func(p pinRetirementProgress) error {
		if err := k.step("publish"); err != nil {
			return err
		}
		return publishNoInitializationAt(w.lock, w.records[0], w.cid, abandonedBoot, namespaceIdentity{Device: 7, Inode: 92}, p)
	})
}

func assertSettled(t *testing.T, w abandonedWorld) {
	t.Helper()
	if exists(t, w.origin(0)) || exists(t, w.folder(0)) {
		t.Fatal("settled generation kept its origin or folder")
	}
	marker, found, err := readNoInitializationAt(w.lock, w.records[0], w.cid)
	if err != nil || !found {
		t.Fatal("settled generation has no no-init marker", found, err)
	}
	defer func() { _ = marker.Close() }()
	if marker.marker.KernelBootID != abandonedBoot {
		t.Fatal("marker does not name the current boot", marker.marker)
	}
}

// snapshotTree records every name, mode, size and content under the
// incarnation, to show that a refusal changed nothing.
func snapshotTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		entry := fmt.Sprint(info.Mode(), info.Size())
		if info.Mode().IsRegular() {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += " " + string(raw)
		}
		tree[strings.TrimPrefix(path, dir)] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestAbandonedReservationPinTemporaryName(t *testing.T) {
	for name, want := range map[string]bool{
		pinTemporaryName(0):                      true,
		".pin-" + strings.Repeat("a", 32):        true,
		".pin-" + strings.Repeat("a", 31):        false,
		".pin-" + strings.Repeat("a", 33):        false,
		".pin-" + strings.Repeat("A", 32):        false,
		".pin-" + strings.Repeat("g", 32):        false,
		".pid-" + strings.Repeat("a", 32):        false,
		"pin-" + strings.Repeat("a", 33):         false,
		".pin-" + strings.Repeat("a", 30) + "/x": false,
	} {
		if pinWriterTemporary(name) != want {
			t.Fatal("temporary predicate differs", name, want)
		}
	}
}

func TestAbandonedReservationStartSettlesEveryShape(t *testing.T) {
	for _, shape := range abandonedShapes {
		for _, temporaries := range []bool{false, true} {
			t.Run(fmt.Sprint(shape.name, "/temporaries=", temporaries), func(t *testing.T) {
				w := newAbandonedWorld(t)
				shape.shape(t, w)
				originTemporary := filepath.Join(w.inc, "origins", pinTemporaryName(7))
				if temporaries {
					if shape.folder {
						writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(0)), nil)
						writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(1)), []byte(`{"phase":`))
					}
					writeFile(t, originTemporary, []byte("{"))
				}
				k := newAbandonedKernel()
				p, err := settleAbandoned(t, w, k)
				if err != nil || !p.completed || k.count("stop") != 1 {
					t.Fatal("abandoned reservation did not settle with one Stop", p, err, k.events)
				}
				assertSettled(t, w)
				// Start leaves temporaries that it cannot tie to this generation.
				if temporaries && !exists(t, originTemporary) {
					t.Fatal("start removed an origin temporary")
				}
				if shape.noInitT && !exists(t, filepath.Join(w.noinit(), pinTemporaryName(9))) {
					t.Fatal("start removed a no-init temporary")
				}
				// Nothing is removed before the Stop's acknowledgement.
				stop := slices.Index(k.events, "stop")
				if stop < 0 || slices.Index(k.events, "publish") < stop {
					t.Fatal("settlement order differs", k.events)
				}
			})
		}
	}
}

func TestAbandonedReservationRunningContainerStopsOnceThenSettles(t *testing.T) {
	// The Start acknowledgement precedes the reservation, so the cut can leave
	// the container running: box stop settles it with its one Stop, after which
	// a fresh-generation start finds the generation settled.
	for _, shape := range abandonedShapes[:4] {
		t.Run(shape.name, func(t *testing.T) {
			w := newAbandonedWorld(t)
			shape.shape(t, w)
			k := newAbandonedKernel()
			running := true
			k.onStop = func() { running = false }
			p, err := settleAbandoned(t, w, k)
			if err != nil || !p.completed || running || k.count("stop") != 1 || k.count("inactive") != 1 {
				t.Fatal("running container was not stopped once and settled", p, err, k.events)
			}
			assertSettled(t, w)
			if _, found, err := observeAbandonedReservation(t.Context(), w.lock, w.records[0], w.cid, abandonedBoot); err != nil || found {
				t.Fatal("settled generation is still an abandoned reservation", found, err)
			}
		})
	}
}

func TestAbandonedReservationFailedOrLostStopChangesNothing(t *testing.T) {
	for _, mode := range []string{"failed", "lost"} {
		for _, shape := range abandonedShapes {
			t.Run(mode+"/"+shape.name, func(t *testing.T) {
				w := newAbandonedWorld(t)
				shape.shape(t, w)
				if shape.folder {
					writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(0)), []byte("x"))
				}
				before := snapshotTree(t, w.inc)
				k := newAbandonedKernel()
				k.fail["stop"] = errors.New("scripted " + mode + " Stop")
				_, err := settleAbandoned(t, w, k)
				var uncertain *NativeEffectsUncertain
				if !errors.As(err, &uncertain) {
					t.Fatal("failed Stop was not uncertain", err)
				}
				if !reflect.DeepEqual(before, snapshotTree(t, w.inc)) || k.count("publish") != 0 {
					t.Fatal("failed Stop changed files", k.events)
				}
			})
		}
	}
}

func TestAbandonedReservationRefusesBeforeStop(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup func(*testing.T, abandonedWorld, *abandonedKernel)
	}{
		{"mount-on-folder", func(_ *testing.T, _ abandonedWorld, k *abandonedKernel) {
			k.extra = fmt.Sprintf("30 10 8:16 / %s rw - ext4 /dev/vdb rw\n", recoveryTarget)
		}},
		{"mount-under-folder", func(_ *testing.T, _ abandonedWorld, k *abandonedKernel) {
			k.extra = fmt.Sprintf("31 10 0:4 net:[9001] %s/namespace rw - nsfs nsfs rw\n", recoveryTarget)
		}},
		{"unknown-member", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			writeFile(t, filepath.Join(w.folder(0), "unexpected"), nil)
		}},
		{"uppercase-temporary", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			writeFile(t, filepath.Join(w.folder(0), ".pin-"+strings.Repeat("A", 32)), nil)
		}},
		{"short-temporary", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			writeFile(t, filepath.Join(w.folder(0), ".pin-"+strings.Repeat("a", 31)), nil)
		}},
		{"temporary-mode", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			path := filepath.Join(w.folder(0), pinTemporaryName(0))
			writeFile(t, path, nil)
			if err := os.Chmod(path, 0644); err != nil {
				t.Fatal(err)
			}
		}},
		{"temporary-symlink", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			if err := os.Symlink(w.origin(1), filepath.Join(w.folder(0), pinTemporaryName(0))); err != nil {
				t.Fatal(err)
			}
		}},
		{"temporary-directory", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			if err := os.Mkdir(filepath.Join(w.folder(0), pinTemporaryName(0)), 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"temporary-hard-link", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			path := filepath.Join(w.folder(0), pinTemporaryName(0))
			writeFile(t, path, nil)
			if err := os.Link(path, filepath.Join(w.folder(0), pinTemporaryName(1))); err != nil {
				t.Fatal(err)
			}
		}},
		{"temporary-over-bound", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(0)), make([]byte, 4<<20+1))
		}},
		{"placeholder-not-empty", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			writeFile(t, filepath.Join(w.folder(0), "namespace"), []byte("x"))
		}},
		{"origin-other-folder", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			// N3's origin binds the folder it was written with. The new
			// folder exists before the old one goes, so its inode differs.
			if err := os.Mkdir(w.folder(0)+"-new", 0700); err != nil {
				t.Fatal(err)
			}
			removePath(t, filepath.Join(w.folder(0), "namespace"))
			removePath(t, w.folder(0))
			if err := os.Rename(w.folder(0)+"-new", w.folder(0)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newAbandonedWorld(t)
			removePath(t, filepath.Join(w.folder(0), "state.json")) // N3
			k := newAbandonedKernel()
			test.setup(t, w, k)
			before := snapshotTree(t, w.inc)
			_, err := settleAbandoned(t, w, k)
			if err == nil || k.count("stop") != 0 {
				t.Fatal("unsafe abandoned reservation was settled", err, k.events)
			}
			t.Log("refused:", err)
			var uncertain *NativeEffectsUncertain
			if errors.As(err, &uncertain) {
				t.Fatal("refusal before the Stop is uncertain", err)
			}
			if !reflect.DeepEqual(before, snapshotTree(t, w.inc)) {
				t.Fatal("refusal changed files")
			}
		})
	}
}

func TestAbandonedReservationLeavesOtherShapesToTodaysPaths(t *testing.T) {
	w := newAbandonedWorld(t)
	// A recorded generation, a no-init completion, and an origin without its
	// folder are not abandoned reservations.
	for _, n := range []int{0, 2} {
		if _, found, err := observeAbandonedReservation(t.Context(), w.lock, w.records[n], w.cid, abandonedBoot); err != nil || found {
			t.Fatal("non-abandoned generation was selected", n, found, err)
		}
	}
	writeFile(t, filepath.Join(w.folder(1), pinTemporaryName(0)), nil) // T in a recorded folder
	if _, found, err := observeAbandonedReservation(t.Context(), w.lock, w.records[1], w.cid, abandonedBoot); err != nil || found {
		t.Fatal("recorded generation with a temporary was selected", found, err)
	}
	removePath(t, filepath.Join(w.folder(0), "state.json"))
	removePath(t, filepath.Join(w.folder(0), "namespace"))
	removePath(t, w.folder(0))
	if _, found, err := observeAbandonedReservation(t.Context(), w.lock, w.records[0], w.cid, abandonedBoot); err != nil || found {
		t.Fatal("origin without its folder was selected", found, err)
	}
}

func TestAbandonedReservationRefusesChangesAcrossTheStop(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*testing.T, abandonedWorld, *abandonedKernel)
	}{
		{"name-appears", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(3)), nil)
		}},
		{"size-changes", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(0)), []byte("longer"))
		}},
		{"mount-appears", func(_ *testing.T, _ abandonedWorld, k *abandonedKernel) {
			k.extra = fmt.Sprintf("30 10 8:16 / %s rw - ext4 /dev/vdb rw\n", recoveryTarget)
		}},
		{"origin-appears", func(t *testing.T, w abandonedWorld, _ *abandonedKernel) {
			raw, err := os.ReadFile(w.origin(1))
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, w.origin(0), raw)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newAbandonedWorld(t)
			abandonedShapes[2].shape(t, w) // N2 with its placeholder
			writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(0)), []byte("x"))
			k := newAbandonedKernel()
			k.onStop = func() { test.change(t, w, k) }
			_, err := settleAbandoned(t, w, k)
			var uncertain *NativeEffectsUncertain
			if !errors.As(err, &uncertain) || k.count("publish") != 0 {
				t.Fatal("change across the Stop was accepted", err, k.events)
			}
			after := snapshotTree(t, w.inc)
			for _, name := range []string{"/pins/" + w.records[0].Generation + "/namespace", "/pins/" + w.records[0].Generation + "/" + pinTemporaryName(0)} {
				if _, ok := after[name]; !ok {
					t.Fatal("refused settlement removed a member", name)
				}
			}
		})
	}
}

// Every cut after the Stop leaves a shape the branch accepts, and the next
// call settles it with exactly one Stop more. The removals are replayed one
// by one in the branch's order, and every check and the marker write fails
// once in turn.
func TestAbandonedReservationNextCallConvergesAfterEveryCut(t *testing.T) {
	prepare := func(t *testing.T) abandonedWorld {
		w := newAbandonedWorld(t)
		abandonedShapes[3].shape(t, w) // N3: origin, folder, placeholder
		writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(0)), []byte("x"))
		writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(1)), nil)
		return w
	}
	order := func(w abandonedWorld) []string {
		return []string{w.origin(0), filepath.Join(w.folder(0), pinTemporaryName(0)), filepath.Join(w.folder(0), pinTemporaryName(1)), filepath.Join(w.folder(0), "namespace"), w.folder(0)}
	}
	for cut := 0; cut <= len(order(abandonedWorld{records: newAbandonedWorld(t).records})); cut++ {
		t.Run(fmt.Sprint("removed-", cut), func(t *testing.T) {
			w := prepare(t)
			for _, path := range order(w)[:cut] {
				removePath(t, path)
			}
			k := newAbandonedKernel()
			if p, err := settleAbandoned(t, w, k); err != nil || !p.completed || k.count("stop") != 1 {
				t.Fatal("next call did not settle the cut shape", cut, err, k.events)
			}
			assertSettled(t, w)
		})
	}
	t.Run("marker-temporary", func(t *testing.T) {
		w := prepare(t)
		for _, path := range order(w) {
			removePath(t, path)
		}
		writeFile(t, filepath.Join(w.noinit(), pinTemporaryName(4)), []byte("{"))
		k := newAbandonedKernel()
		if p, err := settleAbandoned(t, w, k); err != nil || !p.completed || k.count("stop") != 1 {
			t.Fatal("next call did not settle after a cut marker write", err, k.events)
		}
		assertSettled(t, w)
	})
	for _, step := range []string{"owner", "bare", "stop", "inactive", "publish"} {
		for nth := 1; nth <= 3; nth++ {
			t.Run(fmt.Sprint("fail-", step, "-", nth), func(t *testing.T) {
				w := prepare(t)
				k := newAbandonedKernel()
				k.failNth[step] = nth
				_, first := settleAbandoned(t, w, k)
				if k.count(step) < nth {
					return // the step does not run this often
				}
				if first == nil {
					t.Fatal("scripted failure did not end the call", step, nth)
				}
				stops := k.count("stop")
				delete(k.failNth, step)
				if p, err := settleAbandoned(t, w, k); err != nil || !p.completed || k.count("stop") != stops+1 {
					t.Fatal("next call did not settle with one Stop more", step, nth, err, k.events)
				}
				assertSettled(t, w)
			})
		}
	}
}

func TestAbandonedReservationNeedsItsLock(t *testing.T) {
	w := newAbandonedWorld(t)
	abandonedShapes[1].shape(t, w)
	if err := w.lock.Close(); err != nil {
		t.Fatal(err)
	}
	if _, found, err := observeAbandonedReservation(t.Context(), w.lock, w.records[0], w.cid, abandonedBoot); err == nil || found {
		t.Fatal("observation ran without its incarnation lock", found, err)
	}
}

type abandonedRemoval struct {
	err      error
	stops    int
	removes  int
	retained []string
	kernel   *abandonedKernel
}

// runAbandonedRemoval drives the actual container removal protocol, as
// runRecoveredRemoval does, with records[0] shaped by shape (class N, or a
// recorded generation at phases[0]) and records[1] recorded at phases[1].
func runAbandonedRemoval(t *testing.T, phases [2]namespacePinPhase, configure [2]func(*recoveryKernel), shape func(*testing.T, abandonedWorld), onStop func(abandonedWorld, *abandonedKernel)) abandonedRemoval {
	t.Helper()
	w := newAbandonedWorld(t)
	out := abandonedRemoval{kernel: newAbandonedKernel()}
	kernels := map[string]*recoveryKernel{}
	for n, record := range w.records[:2] {
		f, err := w.lock.read(record, w.cid)
		if err != nil {
			t.Fatal(err)
		}
		k := newRecoveryKernel(f)
		if configure[n] != nil {
			configure[n](k)
		}
		setRecoveryPhase(t, f, phases[n], k)
		_ = f.Close()
		kernels[record.Generation] = k
	}
	if shape != nil {
		shape(t, w)
	}
	original, err := snapshotNamespaceGenerations(t.Context(), w.lock, w.records, w.cid)
	if err != nil {
		out.err = err
		return out
	}
	t.Cleanup(original.Close)
	nativeMount := w.lock.directories[4].identity.mount
	var entries []*nativeContainerRetirementEntry
	stage := func(c context.Context, active *nativeContainerRetirementEntry, p pinRetirementProgress) error {
		return compareCurrentRetirementNamespaceStage(c, original, entries, active, p, nativeMount)
	}
	pins, cut := map[string]*namespacePinFiles{}, map[string]*abandonedReservation{}
	for _, f := range original.pins {
		pins[f.record.Generation] = f
	}
	for _, a := range original.abandoned {
		cut[a.record.Generation] = a
	}
	for _, record := range original.records {
		e := &nativeContainerRetirementEntry{record: cloneRuntimeRecord(record)}
		switch {
		case pins[record.Generation] != nil:
			f := pins[record.Generation]
			e.pin, e.sameBoot, e.origin, e.initialState = f, true, bytes.Clone(f.origin), bytes.Clone(f.current)
			k := kernels[record.Generation]
			prepared, err := preparePinRetirementWith(t.Context(), f, k.owner(), k.kernel())
			if err != nil {
				out.err = err
				return out
			}
			t.Cleanup(func() { _ = prepared.Close() })
			e.action = prepared
		case cut[record.Generation] != nil:
			e.abandoned = cut[record.Generation]
			prepared, err := prepareAbandonedObservation(t.Context(), e.abandoned, out.kernel.owner(), out.kernel.bare)
			if err != nil {
				out.err = err
				return out
			}
			e.action = prepared
		default:
			e.action = recoveryNoInitAction{cloneRuntimeRecord(record), w.cid}
		}
		entries = append(entries, e)
		installRetirementStageCheck(e, stage)
	}
	file, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	records := w.records
	full := &NativeContainerInventory{root: file, current: cloneRuntimeRecord(records[len(records)-1]), records: records}
	scope := nativeContainerRemovalScope{cid: w.cid, currentGeneration: records[len(records)-1].Generation, records: records}
	var cleanup *nativeNamespaceCleanup
	a, removes := refreshProtocolActions(t, scope, func(context.Context, *nativeContainerStopACK) error { return nil })
	a.stop = func(context.Context) error {
		out.stops++
		if onStop != nil {
			onStop(w, out.kernel)
		}
		return nil
	}
	a.retire = func(ctx context.Context, ack *nativeContainerStopACK) error {
		if err := retireEntriesAfterStop(ctx, ack, entries, stage); err != nil {
			return err
		}
		current, err := original.readCurrent(ctx)
		if err != nil {
			return err
		}
		defer current.Close()
		if err := compareRetirementNamespaceStage(original, current, entries, nil, pinRetirementProgress{}, nativeMount); err != nil {
			return err
		}
		observed, err := inventoryNamespaceCleanup(ctx, w.lock, records)
		if err != nil {
			return err
		}
		if err := compareCleanupToComplete(observed, current); err != nil {
			return err
		}
		cleanup = &nativeNamespaceCleanup{retirement: &nativeContainerRetirement{full: full, retired: true}, lock: w.lock, records: full.Records(), cid: w.cid, expected: observed, flexibleSize: map[string]bool{}}
		return populateNamespaceCleanupSteps(cleanup, entries, original)
	}
	a.namespaceMetadata = func(ctx context.Context, ack *nativeContainerRemoveACK) error {
		return cleanup.removeWithCurrentVerifier(ctx, ack, func(context.Context) error { return nil })
	}
	out.err = completeNativeContainerRemoval(t.Context(), scope, a)
	out.removes = *removes
	for _, parent := range []string{"origins", "pins", noInitializationDirectory} {
		names, err := os.ReadDir(filepath.Join(w.inc, parent))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			out.retained = append(out.retained, parent+"/"+name.Name())
		}
	}
	return out
}

func TestAbandonedReservationRemovalDeletesEveryShapeAfterItsStop(t *testing.T) {
	for _, shape := range abandonedShapes {
		for _, temporaries := range []bool{false, true} {
			t.Run(fmt.Sprint(shape.name, "/temporaries=", temporaries), func(t *testing.T) {
				got := runAbandonedRemoval(t, [2]namespacePinPhase{pinPlanned, pinPlanned}, [2]func(*recoveryKernel){}, func(t *testing.T, w abandonedWorld) {
					shape.shape(t, w)
					if !temporaries {
						return
					}
					if shape.folder {
						writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(0)), []byte("x"))
					}
					writeFile(t, filepath.Join(w.inc, "origins", pinTemporaryName(1)), []byte("{"))
					writeFile(t, filepath.Join(w.noinit(), pinTemporaryName(2)), nil)
					writeFile(t, filepath.Join(w.folder(1), pinTemporaryName(3)), []byte("{}"))
				}, nil)
				if got.err != nil || got.stops != 1 || got.removes != 1 || len(got.retained) != 0 {
					t.Fatal("removal did not delete every leftover after its Stop and rm", got.err, got.stops, got.removes, got.retained)
				}
				if got.kernel.count("bare") != 2 || got.kernel.count("inactive") != 1 {
					t.Fatal("abandoned entry lacks its observation before and after the Stop", got.kernel.events)
				}
			})
		}
	}
}

func TestAbandonedReservationRemovalCarriesTemporariesThroughRetirement(t *testing.T) {
	for _, test := range []struct {
		name      string
		phase     namespacePinPhase
		configure func(*recoveryKernel)
	}{
		// The unfinished phase write on the directory bind.
		{"directory-private", pinDirectoryPrivate, func(k *recoveryKernel) { k.bound = true }},
		// The namespace bind succeeded and the pin-present write was cut.
		{"both-mounts", pinNamespaceBindAttempt, func(k *recoveryKernel) { k.bound, k.pinned = true, true }},
		{"present", pinPolicyReadback, func(k *recoveryKernel) { k.bound, k.pinned = true, true }},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := runAbandonedRemoval(t, [2]namespacePinPhase{test.phase, pinPlanned}, [2]func(*recoveryKernel){test.configure}, func(t *testing.T, w abandonedWorld) {
				writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(0)), []byte(`{"phase":"`))
			}, nil)
			if got.err != nil || got.stops != 1 || got.removes != 1 || len(got.retained) != 0 {
				t.Fatal("recorded generation with a temporary was not retired and removed", got.err, got.stops, got.removes, got.retained)
			}
		})
	}
}

func TestAbandonedReservationRemovalRefusesBeforeItsStop(t *testing.T) {
	n3 := func(t *testing.T, w abandonedWorld) { removePath(t, filepath.Join(w.folder(0), "state.json")) }
	for _, test := range []struct {
		name  string
		shape func(*testing.T, abandonedWorld)
		want  string // today's message, where the plan keeps it
	}{
		{"unknown-abandoned-member", func(t *testing.T, w abandonedWorld) {
			n3(t, w)
			writeFile(t, filepath.Join(w.folder(0), "unexpected"), nil)
		}, ""},
		{"temporary-in-pins", func(t *testing.T, w abandonedWorld) {
			writeFile(t, filepath.Join(w.inc, "pins", pinTemporaryName(0)), nil)
		}, ""},
		{"temporary-in-incarnation", func(t *testing.T, w abandonedWorld) {
			writeFile(t, filepath.Join(w.inc, pinTemporaryName(0)), nil)
		}, ""},
		{"uppercase-origin-temporary", func(t *testing.T, w abandonedWorld) {
			writeFile(t, filepath.Join(w.inc, "origins", ".pin-"+strings.Repeat("A", 32)), nil)
		}, ""},
		{"no-init-temporary-mode", func(t *testing.T, w abandonedWorld) {
			path := filepath.Join(w.noinit(), pinTemporaryName(0))
			writeFile(t, path, nil)
			if err := os.Chmod(path, 0640); err != nil {
				t.Fatal(err)
			}
		}, ""},
		{"recorded-temporary-over-bound", func(t *testing.T, w abandonedWorld) {
			writeFile(t, filepath.Join(w.folder(1), pinTemporaryName(0)), make([]byte, 4<<20+1))
		}, ""},
		{"recorded-temporary-hard-link", func(t *testing.T, w abandonedWorld) {
			path := filepath.Join(w.folder(1), pinTemporaryName(0))
			writeFile(t, path, nil)
			if err := os.Link(path, filepath.Join(w.inc, "origins", pinTemporaryName(1))); err != nil {
				t.Fatal(err)
			}
		}, ""},
		{"origin-temporary-mode", func(t *testing.T, w abandonedWorld) {
			path := filepath.Join(w.inc, "origins", pinTemporaryName(0))
			writeFile(t, path, nil)
			if err := os.Chmod(path, 0640); err != nil {
				t.Fatal(err)
			}
		}, "invalid namespace origin inventory name"},
		{"origin-without-folder", func(t *testing.T, w abandonedWorld) {
			n3(t, w)
			removePath(t, filepath.Join(w.folder(0), "namespace"))
			removePath(t, w.folder(0))
		}, "namespace inventory has conflicting or incomplete origin/pin/no-init evidence"},
		{"folder-with-state-without-origin", func(t *testing.T, w abandonedWorld) {
			removePath(t, w.origin(0))
		}, "namespace inventory has conflicting or incomplete origin/pin/no-init evidence"},
		{"orphan-generation", func(t *testing.T, w abandonedWorld) {
			if err := os.Mkdir(filepath.Join(w.inc, "pins", "g"+strings.Repeat("f", 48)), 0700); err != nil {
				t.Fatal(err)
			}
		}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := runAbandonedRemoval(t, [2]namespacePinPhase{pinPlanned, pinPlanned}, [2]func(*recoveryKernel){}, test.shape, nil)
			if got.err == nil || got.stops != 0 || got.removes != 0 {
				t.Fatal("unsafe leftover reached the Stop", got.err, got.stops)
			}
			if test.want != "" && got.err.Error() != test.want {
				t.Fatalf("refusal = %q, want today's %q", got.err, test.want)
			}
			t.Log("refused:", got.err)
		})
	}
}

// The mount case needs its mount scripted before preparation: run it alone.
func TestAbandonedReservationRemovalRefusesAMountBeforeItsStop(t *testing.T) {
	w := newAbandonedWorld(t)
	removePath(t, filepath.Join(w.folder(0), "state.json"))
	original, err := snapshotNamespaceGenerations(t.Context(), w.lock, w.records, w.cid)
	if err != nil {
		t.Fatal("N3 was not admitted by the removal inventory", err)
	}
	defer original.Close()
	if len(original.abandoned) != 1 {
		t.Fatal("N3 is not one abandoned entry", len(original.abandoned))
	}
	k := newAbandonedKernel()
	k.extra = fmt.Sprintf("31 10 0:4 net:[9001] %s/namespace rw - nsfs nsfs rw\n", recoveryTarget)
	if _, err := prepareAbandonedObservation(t.Context(), original.abandoned[0], k.owner(), k.bare); err == nil || k.count("stop") != 0 {
		t.Fatal("mounted abandoned generation was prepared for retirement", err)
	}
}

func TestAbandonedReservationRemovalRefusesChangesAcrossItsStop(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(abandonedWorld, *abandonedKernel)
	}{
		{"name-appears", func(w abandonedWorld, _ *abandonedKernel) {
			_ = os.WriteFile(filepath.Join(w.folder(0), pinTemporaryName(5)), nil, 0600)
		}},
		{"size-changes", func(w abandonedWorld, _ *abandonedKernel) {
			_ = os.WriteFile(filepath.Join(w.folder(0), pinTemporaryName(0)), []byte("longer"), 0600)
		}},
		{"origin-temporary-changes", func(w abandonedWorld, _ *abandonedKernel) {
			_ = os.WriteFile(filepath.Join(w.inc, "origins", pinTemporaryName(1)), []byte("}"), 0600)
		}},
		{"mount-appears", func(_ abandonedWorld, k *abandonedKernel) {
			k.extra = fmt.Sprintf("30 10 8:16 / %s rw - ext4 /dev/vdb rw\n", recoveryTarget)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := runAbandonedRemoval(t, [2]namespacePinPhase{pinPlanned, pinPlanned}, [2]func(*recoveryKernel){}, func(t *testing.T, w abandonedWorld) {
				removePath(t, filepath.Join(w.folder(0), "state.json"))
				writeFile(t, filepath.Join(w.folder(0), pinTemporaryName(0)), []byte("x"))
				writeFile(t, filepath.Join(w.inc, "origins", pinTemporaryName(1)), []byte("{"))
			}, test.change)
			if got.err == nil || got.stops != 1 || got.removes != 0 {
				t.Fatal("change across the Stop was accepted", got.err, got.stops, got.removes)
			}
			t.Log("refused:", got.err)
			if !slices.Contains(got.retained, "origins/"+pinTemporaryName(1)) {
				t.Fatal("refused removal deleted a leftover", got.retained)
			}
		})
	}
}

func TestAbandonedReservationStageMovesTemporaryWithItsBind(t *testing.T) {
	w := newAbandonedWorld(t)
	f, err := w.lock.read(w.records[0], w.cid)
	if err != nil {
		t.Fatal(err)
	}
	var state namespacePinRecord
	if err := json.Unmarshal(f.current, &state); err != nil {
		t.Fatal(err)
	}
	state.Phase, state.DirectoryMountID, state.PinMountID = pinPresent, 122, 123
	if err := f.writeObservation(state); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	temporary := pinTemporaryName(0)
	writeFile(t, filepath.Join(w.folder(0), temporary), []byte("{"))
	original, err := snapshotNamespaceGenerations(t.Context(), w.lock, w.records, w.cid)
	if err != nil {
		t.Fatal("recorded generation with a temporary was refused", err)
	}
	t.Cleanup(original.Close)
	byGeneration := map[string]*namespacePinFiles{}
	for _, f := range original.pins {
		byGeneration[f.record.Generation] = f
	}
	var entries []*nativeContainerRetirementEntry
	for _, record := range original.records {
		e := &nativeContainerRetirementEntry{record: cloneRuntimeRecord(record), sameBoot: true, pin: byGeneration[record.Generation]}
		if e.pin != nil {
			e.origin, e.initialState = bytes.Clone(e.pin.origin), bytes.Clone(e.pin.current)
		}
		entries = append(entries, e)
	}
	e := entries[0]
	state.Phase, state.PinMountID = pinPartialUnmounted, 0
	if err := e.pin.writeObservation(state); err != nil {
		t.Fatal(err)
	}
	native := original.lock.directories[4].identity.mount
	start := pinRecoveryStart{row: pinRecoveryRow{continuation: recoverPartial, policyByOrder: true, schema: 2}, pinAbsent: true, view: pinRecoveryView{directoryMount: native + 1000, directoryBound: true, directoryPrivate: true}}
	p := pinRetirementProgress{stopAttempted: true, stopAcknowledged: true, directoryUnmountAttempted: true, directoryUnmountAcknowledged: true}
	if err := e.pin.publishRecoveredRetired(start, p, nativePinMountView{directoryMount: native}, native); err != nil {
		t.Fatal(err)
	}
	p.completed = true
	e.start = start
	oldMount := native + 1000
	prefix := "pins/" + e.record.Generation
	script := func(temporaryMount uint64) {
		for _, name := range []string{prefix, prefix + "/state.json", prefix + "/namespace"} {
			m := original.members[name]
			m.identity.mount = oldMount
			original.members[name] = m
		}
		m := original.members[prefix+"/"+temporary]
		m.identity.mount = temporaryMount
		original.members[prefix+"/"+temporary] = m
	}
	script(oldMount)
	if err := compareStageFixture(t, original, entries, e, p); err != nil {
		t.Fatal("directory unmount did not move the temporary to the native base", err)
	}
	// A temporary on another mount than its bind does not move with it.
	script(oldMount + 1)
	if err := compareStageFixture(t, original, entries, e, p); err == nil {
		t.Fatal("temporary on a foreign mount was accepted")
	}
	// A temporary whose bytes changed is refused.
	script(oldMount)
	writeFile(t, filepath.Join(w.folder(0), temporary), []byte("}"))
	if err := compareStageFixture(t, original, entries, e, p); err == nil {
		t.Fatal("changed temporary was accepted")
	}
}

// With the container gone, the scaffold inventory and the payload reader
// accept the writer's temporaries from their normal read-only entry. That
// entry has no Stop, and every file remains.
func TestAbandonedReservationContainerAbsentReadAcceptsTemporaries(t *testing.T) {
	for _, test := range []struct {
		name  string
		write func(nativeNamespacePayloadFixture) (string, os.FileMode, int)
		ok    bool
	}{
		{"origins", func(f nativeNamespacePayloadFixture) (string, os.FileMode, int) {
			return filepath.Join(f.path, "origins", pinTemporaryName(0)), 0600, 1
		}, true},
		{"no-init", func(f nativeNamespacePayloadFixture) (string, os.FileMode, int) {
			return filepath.Join(f.path, noInitializationDirectory, pinTemporaryName(1)), 0600, 0
		}, true},
		{"generation-folder", func(f nativeNamespacePayloadFixture) (string, os.FileMode, int) {
			return filepath.Join(f.path, "pins", f.f.current.Generation, pinTemporaryName(2)), 0600, 3
		}, true},
		{"origins-wrong-mode", func(f nativeNamespacePayloadFixture) (string, os.FileMode, int) {
			return filepath.Join(f.path, "origins", pinTemporaryName(0)), 0644, 1
		}, false},
		{"folder-wrong-mode", func(f nativeNamespacePayloadFixture) (string, os.FileMode, int) {
			return filepath.Join(f.path, "pins", f.f.current.Generation, pinTemporaryName(2)), 0640, 1
		}, false},
		{"folder-uppercase", func(f nativeNamespacePayloadFixture) (string, os.FileMode, int) {
			return filepath.Join(f.path, "pins", f.f.current.Generation, ".pin-"+strings.Repeat("A", 32)), 0600, 1
		}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newNativeNamespacePayloadFixture(t)
			path, mode, size := test.write(f)
			writeFile(t, path, make([]byte, size))
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			before := snapshotTree(t, f.path)
			var observed error
			err := f.use(t, nativeOriginAncestryCurrentFixture, f.f.resolve, func(scope *nativeOriginScope, s *nativeNamespaceScaffolds, r *nativeOriginRecords) error {
				p, err := observeNativeNamespacePayload(t.Context(), scope, s, r)
				observed = err
				if err != nil {
					return nil
				}
				defer func() { _ = p.Close() }()
				got, err := p.Observation(t.Context())
				if err != nil {
					return err
				}
				if len(got.generations) != 2 {
					t.Fatal("temporary changed the retained generations", got.generations)
				}
				return p.CheckOriginal(t.Context())
			})
			if test.ok && (err != nil || observed != nil) {
				t.Fatal("container-absent read refused the writer's temporary", err, observed)
			}
			if !test.ok && err == nil && observed == nil {
				t.Fatal("container-absent read accepted a file that is not the writer's", test.name)
			}
			if !reflect.DeepEqual(before, snapshotTree(t, f.path)) {
				t.Fatal("container-absent read changed files")
			}
		})
	}
}

func TestAbandonedReservationTemporaryMemberIsTheWritersFile(t *testing.T) {
	good := namespaceInventoryMember{identity: pinFileIdentity{device: 1, inode: 2, mount: 3}, mode: unix.S_IFREG | 0600, uid: 7, gid: 8, links: 1, size: 4 << 20}
	if err := writerTemporaryMember(good, 7, 8, 3); err != nil {
		t.Fatal("the writer's file was refused", err)
	}
	for name, change := range map[string]func(*namespaceInventoryMember, *uint64){
		"mode":      func(m *namespaceInventoryMember, _ *uint64) { m.mode = unix.S_IFREG | 0640 },
		"directory": func(m *namespaceInventoryMember, _ *uint64) { m.mode = unix.S_IFDIR | 0600 },
		"links":     func(m *namespaceInventoryMember, _ *uint64) { m.links = 2 },
		"uid":       func(m *namespaceInventoryMember, _ *uint64) { m.uid = 0 },
		"gid":       func(m *namespaceInventoryMember, _ *uint64) { m.gid = 0 },
		"size":      func(m *namespaceInventoryMember, _ *uint64) { m.size = 4<<20 + 1 },
		"mount":     func(m *namespaceInventoryMember, _ *uint64) { m.identity.mount = 4 },
		"no-mount":  func(_ *namespaceInventoryMember, mount *uint64) { *mount = 0 },
	} {
		m, mount := good, uint64(3)
		change(&m, &mount)
		if writerTemporaryMember(m, 7, 8, mount) == nil {
			t.Fatal("a file that is not the writer's was accepted", name)
		}
	}
}

func TestAbandonedReservationRemoveRefusesAChangedMember(t *testing.T) {
	for _, change := range []string{"member", "origin"} {
		t.Run(change, func(t *testing.T) {
			w := newAbandonedWorld(t)
			abandonedShapes[3].shape(t, w) // N3
			path := filepath.Join(w.folder(0), pinTemporaryName(0))
			writeFile(t, path, []byte("x"))
			a, found, err := observeAbandonedReservation(t.Context(), w.lock, w.records[0], w.cid, abandonedBoot)
			if err != nil || !found {
				t.Fatal(found, err)
			}
			defer func() { _ = a.Close() }()
			if change == "origin" {
				path = w.origin(0)
			}
			writeFile(t, path, []byte("changed size"))
			if err := a.remove(); err == nil {
				t.Fatal("removal deleted a member that changed after its observation")
			}
			if !exists(t, path) {
				t.Fatal("changed member was deleted")
			}
		})
	}
}

func TestAbandonedReservationCleanupStepsRefuseAForeignSelection(t *testing.T) {
	w := newAbandonedWorld(t)
	removePath(t, filepath.Join(w.folder(0), "state.json")) // N3
	original, err := snapshotNamespaceGenerations(t.Context(), w.lock, w.records, w.cid)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	observed, err := inventoryNamespaceCleanup(t.Context(), w.lock, w.records)
	if err != nil {
		t.Fatal(err)
	}
	buildWith := func(inventory *namespaceGenerationInventory, mutate func([]*nativeContainerRetirementEntry)) error {
		var entries []*nativeContainerRetirementEntry
		for _, record := range original.records {
			e := &nativeContainerRetirementEntry{record: cloneRuntimeRecord(record)}
			for _, f := range original.pins {
				if f.record.Generation == record.Generation {
					e.pin = f
				}
			}
			for _, a := range original.abandoned {
				if a.record.Generation == record.Generation {
					e.abandoned = a
				}
			}
			entries = append(entries, e)
		}
		mutate(entries)
		p := &nativeNamespaceCleanup{lock: w.lock, records: original.records, cid: w.cid, expected: observed, flexibleSize: map[string]bool{}}
		return populateNamespaceCleanupSteps(p, entries, inventory)
	}
	build := func(mutate func([]*nativeContainerRetirementEntry)) error { return buildWith(original, mutate) }
	if err := build(func([]*nativeContainerRetirementEntry) {}); err != nil {
		t.Fatal("complete selection was refused", err)
	}
	// Another record's abandoned reservation, alone or beside its own pin.
	if err := build(func(e []*nativeContainerRetirementEntry) { e[1].pin, e[1].abandoned = nil, e[0].abandoned }); err == nil {
		t.Fatal("cleanup accepted another record's abandoned reservation")
	}
	if err := build(func(e []*nativeContainerRetirementEntry) { e[1].abandoned = e[0].abandoned }); err == nil {
		t.Fatal("cleanup accepted two selections for one record")
	}
	if err := build(func(e []*nativeContainerRetirementEntry) { e[0].abandoned = nil }); err == nil {
		t.Fatal("cleanup accepted a record without its selection")
	}
	// A pin and a no-init marker for one record (the inventory refuses that
	// shape; the step plan must refuse it on its own too).
	marker := *original.noInitialization[0]
	marker.marker.RecordSHA256 = recordIdentity(w.records[1])
	both := *original
	both.noInitialization = append(slices.Clone(original.noInitialization), &marker)
	if err := buildWith(&both, func([]*nativeContainerRetirementEntry) {}); err == nil {
		t.Fatal("cleanup accepted a pin and a no-init marker for one record")
	}
}

// renumberOrigin rewrites records[0]'s origin as if the disk had another
// device number when it was written (ordinary files; no VM boot is claimed).
func renumberOrigin(t *testing.T, w abandonedWorld, change func(*namespacePinOrigin)) {
	t.Helper()
	raw, err := os.ReadFile(w.origin(0))
	if err != nil {
		t.Fatal(err)
	}
	origin, err := decodeNamespacePinOrigin(raw, w.records[0], w.cid)
	if err != nil {
		t.Fatal(err)
	}
	change(&origin)
	raw, err = json.Marshal(origin)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, w.origin(0), raw)
}

func TestAbandonedReservationFolderOriginBindingFollowsTheBoot(t *testing.T) {
	var origin namespacePinOrigin
	origin.Record.Scope.KernelBootID = fixtureBoot
	origin.Directory = namespacePinPlaceholder{Device: 5, Inode: 40}
	native := pinFileIdentity{device: 9, inode: 1, mount: 30}
	folder := pinFileIdentity{device: 9, inode: 40, mount: 30}
	if err := abandonedFolderMatchesOrigin(origin, abandonedBoot, native, folder); err != nil {
		t.Fatal("renumbered disk after a verified different boot was refused", err)
	}
	same := origin
	same.Directory.Device = 9
	if err := abandonedFolderMatchesOrigin(same, fixtureBoot, native, folder); err != nil {
		t.Fatal("same-boot exact binding was refused", err)
	}
	if err := abandonedFolderMatchesOrigin(same, "", native, folder); err != nil {
		t.Fatal("metadata-only exact binding was refused", err)
	}
	for name, test := range map[string]struct {
		origin      namespacePinOrigin
		boot        string
		native, dir pinFileIdentity
	}{
		"same-boot-renumbered":     {origin, fixtureBoot, native, folder},
		"metadata-only-renumbered": {origin, "", native, folder},
		"invalid-boot":             {origin, "not-a-boot", native, folder},
		"changed-inode":            {origin, abandonedBoot, native, pinFileIdentity{device: 9, inode: 41, mount: 30}},
		"foreign-device":           {origin, abandonedBoot, native, pinFileIdentity{device: 8, inode: 40, mount: 30}},
		"foreign-mount":            {origin, abandonedBoot, native, pinFileIdentity{device: 9, inode: 40, mount: 31}},
		"zero-native":              {origin, abandonedBoot, pinFileIdentity{}, folder},
		"zero-origin-inode":        {namespacePinOrigin{Record: origin.Record}, abandonedBoot, native, pinFileIdentity{device: 9, mount: 30}},
	} {
		if err := abandonedFolderMatchesOrigin(test.origin, test.boot, test.native, test.dir); err == nil {
			t.Fatal("unsafe folder binding was accepted", name)
		}
	}
}

func TestAbandonedReservationN3RenumberedAfterABootSettlesThroughStart(t *testing.T) {
	for _, test := range []struct {
		name   string
		boot   string
		change func(*namespacePinOrigin)
		settle bool
	}{
		{"different-boot-renumbered", abandonedBoot, func(o *namespacePinOrigin) { o.Directory.Device++ }, true},
		{"same-boot-renumbered", fixtureBoot, func(o *namespacePinOrigin) { o.Directory.Device++ }, false},
		{"different-boot-changed-inode", abandonedBoot, func(o *namespacePinOrigin) { o.Directory.Inode++ }, false},
		{"same-boot-unchanged", fixtureBoot, func(*namespacePinOrigin) {}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newAbandonedWorld(t)
			removePath(t, filepath.Join(w.folder(0), "state.json")) // N3
			renumberOrigin(t, w, test.change)
			before := snapshotTree(t, w.inc)
			k := newAbandonedKernel()
			k.boot = test.boot
			p, err := settleAbandoned(t, w, k)
			if !test.settle {
				if err == nil || k.count("stop") != 0 || !reflect.DeepEqual(before, snapshotTree(t, w.inc)) {
					t.Fatal("unsafe N3 binding reached the Stop or changed files", err, k.events)
				}
				return
			}
			if err != nil || !p.completed || k.count("stop") != 1 {
				t.Fatal("N3 on the same native disk was not settled", err, k.events)
			}
			if exists(t, w.origin(0)) || exists(t, w.folder(0)) {
				t.Fatal("settled N3 kept its origin or folder")
			}
		})
	}
}

// The removal inventory takes the current boot from its admitted readers.
func TestAbandonedReservationN3RenumberedAfterABootReachesTheRemoval(t *testing.T) {
	for _, test := range []struct {
		name   string
		boot   string
		change func(*namespacePinOrigin)
		admit  bool
	}{
		{"different-boot-renumbered", abandonedBoot, func(o *namespacePinOrigin) { o.Directory.Device++ }, true},
		{"same-boot-renumbered", fixtureBoot, func(o *namespacePinOrigin) { o.Directory.Device++ }, false},
		{"different-boot-changed-inode", abandonedBoot, func(o *namespacePinOrigin) { o.Directory.Inode++ }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newAbandonedWorld(t)
			removePath(t, filepath.Join(w.folder(0), "state.json")) // N3
			renumberOrigin(t, w, test.change)
			readers := &namespaceInventoryReaders{
				pin: func(_ context.Context, l *namespacePinLock, r RuntimeRecord, cid string) (*namespacePinFiles, error) {
					return l.read(r, cid)
				},
				retired: func(_ context.Context, f *namespacePinFiles) (bool, error) { return f.readRetired() },
				boot:    func(context.Context) (string, error) { return test.boot, nil },
			}
			s, err := readNamespaceGenerationInventoryWith(t.Context(), w.lock, w.records, w.cid, readers)
			if s != nil {
				defer s.Close()
			}
			if test.admit != (err == nil) {
				t.Fatal("removal inventory admission differs", test.name, err)
			}
			if test.admit {
				if len(s.abandoned) != 1 || s.abandoned[0].boot != test.boot {
					t.Fatal("N3 is not one abandoned entry bound to the current boot", len(s.abandoned))
				}
				if err := s.check(t.Context()); err != nil {
					t.Fatal("repeated read changed", err)
				}
			}
		})
	}
	w := newAbandonedWorld(t)
	failed := errors.New("scripted boot read failure")
	readers := &namespaceInventoryReaders{
		pin: func(_ context.Context, l *namespacePinLock, r RuntimeRecord, cid string) (*namespacePinFiles, error) {
			return l.read(r, cid)
		},
		retired: func(_ context.Context, f *namespacePinFiles) (bool, error) { return f.readRetired() },
		boot:    func(context.Context) (string, error) { return "", failed },
	}
	if s, err := readNamespaceGenerationInventoryWith(t.Context(), w.lock, w.records, w.cid, readers); !errors.Is(err, failed) {
		if s != nil {
			s.Close()
		}
		t.Fatal("unavailable current boot did not refuse the admitted read", err)
	}
}

// N4 alone with the container gone: a lone no-init temporary is not
// generation metadata, so the incarnation stays a bare scaffold.
func TestAbandonedReservationContainerAbsentN4AloneStaysBare(t *testing.T) {
	disk := nativeOriginAncestryRootFixture(t, 2, 0755)
	control := filepath.Join(disk, "runtime", "openshell")
	path := namespaceScaffoldFixture(t, control, strings.Repeat("c", 32), true)
	writeFile(t, filepath.Join(path, noInitializationDirectory, pinTemporaryName(0)), []byte("{"))
	writeFile(t, filepath.Join(path, "origins", pinTemporaryName(1)), nil)
	before := snapshotTree(t, path)
	err := withNamespaceScaffoldFixture(t, disk, nativeOriginAncestryCurrentFixture, func(scope *nativeOriginScope) error {
		p, err := observeNativeNamespaceScaffolds(t.Context(), scope)
		if err != nil {
			return err
		}
		defer func() { _ = p.Close() }()
		got, err := p.Observation(t.Context())
		if err != nil {
			return err
		}
		if len(got.entries) != 1 || !got.entries[0].bareMetadata {
			t.Fatal("lone temporaries made the incarnation non-bare", got.entries)
		}
		return nil
	})
	if err != nil {
		t.Fatal("lone temporaries were refused by the read-only scaffold", err)
	}
	if !reflect.DeepEqual(before, snapshotTree(t, path)) {
		t.Fatal("scaffold read changed files")
	}
}

// The three checks below guard against a change between two reads under the
// lock; each is shown by handing it the changed observation directly.
func TestAbandonedReservationReadTemporaryRefusesAnotherFile(t *testing.T) {
	w := newAbandonedWorld(t)
	name := pinTemporaryName(0)
	writeFile(t, filepath.Join(w.folder(1), name), []byte("x"))
	folder, err := os.Open(w.folder(1))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = folder.Close() }()
	member, err := namespaceInventoryMemberAt(int(folder.Fd()), name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readWriterTemporary(folder, name, member, w.lock.uid, w.lock.gid, member.identity.mount); err != nil {
		t.Fatal("listed temporary was refused", err)
	}
	for change, m := range map[string]namespaceInventoryMember{
		"inode": func() namespaceInventoryMember { m := member; m.identity.inode++; return m }(),
		"size":  func() namespaceInventoryMember { m := member; m.size++; return m }(),
	} {
		if _, err := readWriterTemporary(folder, name, m, w.lock.uid, w.lock.gid, member.identity.mount); err == nil {
			t.Fatal("temporary read accepted a file other than the listed one", change)
		}
	}
}

func TestAbandonedReservationJoinRefusesAnotherListing(t *testing.T) {
	w := newAbandonedWorld(t)
	removePath(t, filepath.Join(w.folder(0), "state.json")) // N3
	for _, key := range []string{"pins/" + w.records[0].Generation, "origins/" + w.records[0].Generation + ".json"} {
		a, found, err := observeAbandonedReservation(t.Context(), w.lock, w.records[0], w.cid, abandonedBoot)
		if err != nil || !found {
			t.Fatal(found, err)
		}
		listed := map[string]namespaceInventoryMember{}
		for k, m := range a.members {
			listed[k] = m
		}
		m := listed[key]
		m.identity.inode++
		listed[key] = m
		s := &namespaceGenerationInventory{lock: w.lock, members: listed, temporaries: map[string][]byte{}}
		for k := range a.members {
			if k != key && k != "pins/"+w.records[0].Generation && k != "origins/"+w.records[0].Generation+".json" {
				delete(s.members, k)
			}
		}
		if err := s.addAbandoned(a); err == nil {
			t.Fatal("abandoned reservation joined a listing of another file", key)
		}
		_ = a.Close()
	}
}

func TestAbandonedReservationRepeatedReadRefusesChangedOriginBytes(t *testing.T) {
	w := newAbandonedWorld(t)
	removePath(t, filepath.Join(w.folder(0), "state.json")) // N3
	// On a verified different boot the origin's device is not compared, so a
	// same-length change of it leaves a valid origin whose bytes alone differ.
	readers := &namespaceInventoryReaders{
		pin: func(_ context.Context, l *namespacePinLock, r RuntimeRecord, cid string) (*namespacePinFiles, error) {
			return l.read(r, cid)
		},
		retired: func(_ context.Context, f *namespacePinFiles) (bool, error) { return f.readRetired() },
		boot:    func(context.Context) (string, error) { return abandonedBoot, nil },
	}
	s, err := readNamespaceGenerationInventoryWith(t.Context(), w.lock, w.records, w.cid, readers)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.check(t.Context()); err != nil {
		t.Fatal("unchanged repeated read refused", err)
	}
	renumberOrigin(t, w, func(o *namespacePinOrigin) {
		next := o.Directory.Device + 1
		if len(fmt.Sprint(next)) != len(fmt.Sprint(o.Directory.Device)) {
			next = o.Directory.Device - 1
		}
		o.Directory.Device = next
	})
	err = s.check(t.Context())
	if err == nil || err.Error() != "abandoned reservation changed since its original observation" {
		t.Fatal("repeated read did not refuse the changed origin bytes", err)
	}
}

// A box that an upgrade recreated while it was stopped has never run: only an
// activation writes its namespace folder. Its first start stops "the previous
// run" as every start does, which must settle it and not end with a bare
// "no such file or directory".
func TestStartOfABoxThatNeverRanSettlesItsMissingNamespaceFolder(t *testing.T) {
	for name, left := range map[string]func(*testing.T, abandonedWorld){
		"no unconfined box ran in this space": func(t *testing.T, w abandonedWorld) {
			if err := os.RemoveAll(filepath.Join(w.root, "namespace-pins")); err != nil {
				t.Fatal(err)
			}
		},
		"only other boxes ran": func(t *testing.T, w abandonedWorld) {
			if err := os.RemoveAll(w.inc); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, k := newAbandonedWorld(t), newAbandonedKernel()
			left(t, w)
			control, err := os.Open(w.root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = control.Close() }()
			// The second start may follow one that was cut after this step.
			for range 2 {
				if err := stopNamespaceBeneath(t.Context(), control, w.lock.incarnation, os.Geteuid(), os.Getegid(), func(lock *namespacePinLock) (pinRetirementProgress, error) {
					w.lock = lock
					marker, settled, err := readNoInitializationAt(lock, w.records[0], w.cid)
					if err != nil || !settled {
						return settleAbandoned(t, w, k)
					}
					return pinRetirementProgress{completed: true}, marker.Close()
				}); err != nil {
					t.Fatal(err)
				}
			}
			if !exists(t, filepath.Join(w.noinit(), w.records[0].Generation+".json")) {
				t.Fatal("the generation that never ran has no completion marker")
			}
		})
	}
}
