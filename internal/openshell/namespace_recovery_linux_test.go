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
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// recoveryKernel is a synthetic kernel for owned-file fixtures. Every
// observation goes through the actual mount-inventory validator over a
// synthetic kernel-format inventory; every effect only changes that state.
// No mount, NSFS descriptor, policy table or engine Stop is exercised.
type recoveryKernel struct {
	native, bind, pin     uint64
	bound, shared, pinned bool
	stacked               bool
	events                []string
	fail                  map[string]error
	failNth               map[string]int  // fail only the Nth call of a step, before its effect
	lost                  map[string]bool // apply the effect, then lose its reply
	onStop                func()
}

const recoveryTarget = "/mnt/native/runtime/openshell/namespace-pins/incarnation/pins/generation"

func newRecoveryKernel(files *namespacePinFiles) *recoveryKernel {
	native := files.lock.directories[4].identity.mount
	return &recoveryKernel{native: native, bind: native + 100, pin: native + 101, fail: map[string]error{}, failNth: map[string]int{}, lost: map[string]bool{}}
}

func (k *recoveryKernel) step(name string) error {
	k.events = append(k.events, name)
	if n, ok := k.failNth[name]; ok && k.count(name) == n {
		return errors.New("scripted failure of " + name)
	}
	return k.fail[name]
}

func (k *recoveryKernel) lostReply(name string) error {
	if k.lost[name] {
		return errors.New("scripted lost reply of " + name)
	}
	return nil
}

func (k *recoveryKernel) count(name string) int {
	n := 0
	for _, event := range k.events {
		if event == name {
			n++
		}
	}
	return n
}

func (k *recoveryKernel) observeView() (*nativePinMountView, error) {
	raw := fmt.Sprintf("%d 1 8:16 / /mnt/native rw - ext4 /dev/vdb rw\n", k.native)
	directory := pinFileIdentity{unix.Mkdev(8, 16), 101, k.native}
	leaf := pinFileIdentity{unix.Mkdev(8, 16), 102, k.native}
	if k.bound {
		optional := ""
		if k.shared {
			optional = " shared:1"
		}
		raw += fmt.Sprintf("%d %d 8:16 %s %s rw%s - ext4 /dev/vdb rw\n", k.bind, k.native, strings.TrimPrefix(recoveryTarget, "/mnt/native"), recoveryTarget, optional)
		directory.mount, leaf.mount = k.bind, k.bind
	}
	if k.stacked {
		raw += fmt.Sprintf("%d %d 8:16 / %s rw - ext4 /dev/vdb rw\n", k.bind+50, k.native, recoveryTarget)
	}
	if k.pinned {
		raw += fmt.Sprintf("%d %d 0:4 net:[9001] %s/namespace rw - nsfs nsfs rw\n", k.pin, k.bind, recoveryTarget)
		leaf = pinFileIdentity{unix.Mkdev(0, 4), 9001, k.pin}
	}
	mounts, err := parseNativePinMounts([]byte(raw))
	if err != nil {
		return nil, err
	}
	view, err := validateNativePinMountView(mounts, recoveryTarget, k.native, directory, leaf, k.pinned)
	if err != nil {
		return nil, err
	}
	if k.pinned {
		// Stand-in for the observer's retained NSFS descriptor.
		file, err := os.Open(os.DevNull)
		if err != nil {
			return nil, err
		}
		view.namespace = file
	}
	return &view, nil
}

func (k *recoveryKernel) kernel() pinKernel {
	return pinKernel{
		observe: func(c context.Context, files *namespacePinFiles) (*nativePinMountView, error) {
			if err := k.step("observe"); err != nil {
				return nil, err
			}
			if err := c.Err(); err != nil {
				return nil, err
			}
			// The actual observer first refuses changed metadata the same way.
			if err := files.checkUnchanged(); err != nil {
				return nil, err
			}
			return k.observeView()
		},
		retire: func(_ context.Context, namespace *os.File, plan nativeEgressPlan) ([]byte, error) {
			if namespace == nil {
				return nil, errors.New("retire without the retained namespace")
			}
			if err := k.step("retire"); err != nil {
				return nil, err
			}
			raw, err := json.Marshal(nativeEgressRetirement{Schema: BootstrapSchema, Namespace: plan.Namespace, RulesSHA256: plan.RulesSHA256, TableAbsent: true})
			if err != nil {
				return nil, err
			}
			return raw, k.lostReply("retire")
		},
		makePrivate: func(*os.File) error {
			if err := k.step("make-private"); err != nil {
				return err
			}
			k.shared = false
			return k.lostReply("make-private")
		},
		unmountPin: func(*os.File) error {
			if err := k.step("unmount-pin"); err != nil {
				return err
			}
			k.pinned = false
			return k.lostReply("unmount-pin")
		},
		unmountDirectory: func(*os.File, string) error {
			if err := k.step("unmount-directory"); err != nil {
				return err
			}
			k.bound, k.shared = false, false
			return k.lostReply("unmount-directory")
		},
	}
}

func (k *recoveryKernel) owner() nativePinStopHooks {
	return nativePinStopHooks{
		owner: func(context.Context) error { return k.step("owner") },
		stop: func(context.Context) error {
			if err := k.step("stop"); err != nil {
				return err
			}
			if k.onStop != nil {
				k.onStop()
			}
			return nil
		},
		inactive: func(context.Context) error { return k.step("inactive") },
	}
}

func recoveryPhaseHasDirectory(phase namespacePinPhase) bool {
	return phase != pinPlanned && phase != pinDirectoryBindAttempt
}

func recoveryPhaseHasPin(phase namespacePinPhase) bool {
	switch phase {
	case pinPresent, pinPolicyApplyAttempt, pinPolicyReadback, pinRetiring, pinTableAbsent, pinUnmountAttempt, pinUnmounted, pinDirectoryUnmountAttempt, pinDirectoryUnmounted:
		return true
	}
	return false
}

// recoveryState gives phase the mount IDs its record must hold.
func recoveryState(state namespacePinRecord, phase namespacePinPhase, directory, pin uint64) namespacePinRecord {
	state.Phase, state.DirectoryMountID, state.PinMountID, state.ReadbackSHA256 = phase, 0, 0, ""
	if recoveryPhaseHasDirectory(phase) {
		state.DirectoryMountID = directory
	}
	if recoveryPhaseHasPin(phase) {
		state.PinMountID = pin
	}
	if phase == pinPolicyReadback {
		state.ReadbackSHA256 = state.Plan.RulesSHA256
	}
	return state
}

func setRecoveryPhase(t *testing.T, files *namespacePinFiles, phase namespacePinPhase, k *recoveryKernel) {
	t.Helper()
	var state namespacePinRecord
	if err := json.Unmarshal(files.current, &state); err != nil {
		t.Fatal(err)
	}
	if err := files.writeObservation(recoveryState(state, phase, k.bind, k.pin)); err != nil {
		t.Fatal(err)
	}
}

// recoveryFilesAt returns a cold read of one generation at phase, as the
// same-boot branch reads it under the incarnation lock.
func recoveryFilesAt(t *testing.T, phase namespacePinPhase, configure func(*recoveryKernel)) (*namespacePinLock, *namespacePinFiles, *recoveryKernel, RuntimeRecord, string) {
	t.Helper()
	_, _, lock, files, pin, record := namespacePinFilesFixture(t)
	k := newRecoveryKernel(files)
	if configure != nil {
		configure(k)
	}
	setRecoveryPhase(t, files, phase, k)
	cid := pin.Scope.ContainerID
	cold, err := lock.read(record, cid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cold.Close() })
	return lock, cold, k, record, cid
}

func recoveryMarkerSchema(t *testing.T, files *namespacePinFiles) int {
	t.Helper()
	raw, _, err := readPinFileAt(int(files.directory.Fd()), "retired.json", files.lock.uid, files.lock.gid, 4096)
	if err != nil {
		t.Fatal("recovered marker missing", err)
	}
	var marker namespacePinRetired
	if err := json.Unmarshal(raw, &marker); err != nil {
		t.Fatal(err)
	}
	if err := validateRetiredPinMarker(raw, files); err != nil {
		t.Fatal("recovered marker differs from its exact binding", err)
	}
	return marker.Schema
}

func recoveryPhase(t *testing.T, files *namespacePinFiles) namespacePinPhase {
	t.Helper()
	var state namespacePinRecord
	if err := json.Unmarshal(files.current, &state); err != nil {
		t.Fatal(err)
	}
	return state.Phase
}

var allPinPhases = []namespacePinPhase{
	pinPlanned, pinDirectoryBindAttempt, pinDirectoryBound, pinDirectoryPrivateAttempt, pinDirectoryPrivate,
	pinNamespaceBindAttempt, pinPresent, pinPolicyApplyAttempt, pinPolicyReadback, pinRetiring, pinTableAbsent,
	pinUnmountAttempt, pinUnmounted, pinDirectoryUnmountAttempt, pinDirectoryUnmounted, pinPartialPrivateAttempt,
	pinPartialPrivate, pinPartialUnmountAttempt, pinPartialUnmounted,
}

func recoveryObservedStates() map[string]func(*recoveryKernel) {
	return map[string]func(*recoveryKernel){
		"bare":    func(k *recoveryKernel) {},
		"shared":  func(k *recoveryKernel) { k.bound, k.shared = true, true },
		"private": func(k *recoveryKernel) { k.bound = true },
		"pinned":  func(k *recoveryKernel) { k.bound, k.pinned = true, true },
	}
}

type recoveryRowWant struct {
	continuation pinRecoveryContinuation
	next         namespacePinPhase
	schema       int
}

// The plan's stage table, written independently of selectPinRecoveryRow.
var recoveryStageTable = map[namespacePinPhase]map[string]recoveryRowWant{
	pinPlanned:                 {"bare": {recoverCompletion, "", 2}},
	pinDirectoryBindAttempt:    {"bare": {recoverCompletion, "", 2}, "shared": {recoverPartial, pinDirectoryBound, 2}, "private": {recoverPartial, pinDirectoryBound, 2}},
	pinDirectoryBound:          {"shared": {recoverPartial, "", 2}, "private": {recoverPartial, "", 2}},
	pinDirectoryPrivateAttempt: {"shared": {recoverPartial, "", 2}, "private": {recoverPartial, pinDirectoryPrivate, 2}},
	pinPartialPrivateAttempt:   {"shared": {recoverPartial, "", 2}, "private": {recoverPartial, pinPartialPrivate, 2}},
	pinDirectoryPrivate:        {"private": {recoverPartial, "", 2}},
	pinPartialPrivate:          {"private": {recoverPartial, "", 2}},
	pinNamespaceBindAttempt:    {"private": {recoverPartial, "", 2}, "pinned": {recoverFull, pinPresent, 1}},
	pinRetiring:                {"pinned": {recoverFull, "", 1}},
	pinTableAbsent:             {"pinned": {recoverFull, "", 1}},
	pinUnmountAttempt:          {"pinned": {recoverFull, "", 1}, "private": {recoverDirectoryUnmount, pinUnmounted, 1}},
	pinUnmounted:               {"private": {recoverDirectoryUnmount, "", 1}},
	pinDirectoryUnmountAttempt: {"private": {recoverDirectoryUnmount, "", 1}, "bare": {recoverCompletion, pinDirectoryUnmounted, 1}},
	pinDirectoryUnmounted:      {"bare": {recoverCompletion, "", 1}},
	pinPartialUnmountAttempt:   {"private": {recoverPartial, "", 2}, "bare": {recoverCompletion, pinPartialUnmounted, 2}},
	pinPartialUnmounted:        {"bare": {recoverCompletion, "", 2}},
}

func TestNamespaceRecoverySelectsExactlyTheStageTable(t *testing.T) {
	base, record := namespacePinRecordFixture(t)
	cid := base.Scope.ContainerID
	k := &recoveryKernel{native: 10, bind: 20, pin: 21}
	for _, phase := range allPinPhases {
		for name, configure := range recoveryObservedStates() {
			*k = recoveryKernel{native: 10, bind: 20, pin: 21}
			configure(k)
			view, err := k.observeView()
			if err != nil {
				t.Fatal(name, err)
			}
			_ = view.Close()
			state := recoveryState(base, phase, 20, 21)
			if err := state.validate(record, cid, base.OriginSHA256); err != nil {
				t.Fatal("fixture state invalid", phase, err)
			}
			start, ok := selectPinRecoveryRow(state, *view, 10)
			want, row := recoveryStageTable[phase][name]
			if ok != row {
				t.Fatalf("%s observed %s: selected=%v, table row=%v", phase, name, ok, row)
			}
			if !ok {
				if start != (pinRecoveryStart{}) {
					t.Fatal("refused pair returned a verified start", phase, name)
				}
				continue
			}
			if start.row.continuation != want.continuation || start.row.next != want.next || start.row.schema != want.schema {
				t.Fatalf("%s observed %s: got %+v, want %+v", phase, name, start.row, want)
			}
			if start.pinAbsent != !k.pinned || start.directoryAbsent != !k.bound || start.view != recoveryViewOf(*view) {
				t.Fatal("verified start differs from its observation", phase, name, start)
			}
			if start.row.policyByOrder != start.pinAbsent {
				t.Fatal("policy covered by order on a row with a pin", phase, name)
			}
			if start.row.next != "" {
				next, err := start.nextState(state)
				if err != nil {
					t.Fatal(err)
				}
				if err := next.validate(record, cid, base.OriginSHA256); err != nil {
					t.Fatal("published next phase is not a valid record", phase, name, err)
				}
				if start.row.recordDirectory && next.DirectoryMountID != 20 || start.row.recordPin && next.PinMountID != 21 {
					t.Fatal("published next phase lost the observed mount ID", phase, next)
				}
			}
		}
	}
	// Today's present phases keep today's path and never reach selection.
	for _, phase := range []namespacePinPhase{pinPresent, pinPolicyApplyAttempt, pinPolicyReadback} {
		if !presentPinPhase(recoveryState(base, phase, 20, 21)) {
			t.Fatal("present phase left today's path", phase)
		}
	}
	for _, phase := range allPinPhases {
		if _, present := recoveryStageTable[phase]; present == presentPinPhase(recoveryState(base, phase, 20, 21)) {
			t.Fatal("phase is both or neither a recovery row and today's path", phase)
		}
	}
	// Where the record holds a mount ID, the observed one must equal it.
	for phase, states := range recoveryStageTable {
		for name := range states {
			if name == "bare" || !recoveryPhaseHasDirectory(phase) {
				continue
			}
			*k = recoveryKernel{native: 10, bind: 20, pin: 21}
			recoveryObservedStates()[name](k)
			view, err := k.observeView()
			if err != nil {
				t.Fatal(err)
			}
			_ = view.Close()
			if _, ok := selectPinRecoveryRow(recoveryState(base, phase, 30, 21), *view, 10); ok {
				t.Fatal("mismatched directory mount ID selected", phase, name)
			}
			if name == "pinned" && recoveryPhaseHasPin(phase) {
				if _, ok := selectPinRecoveryRow(recoveryState(base, phase, 20, 31), *view, 10); ok {
					t.Fatal("mismatched pin mount ID selected", phase, name)
				}
			}
		}
	}
	// A record whose IDs collide with the native base is refused.
	*k = recoveryKernel{native: 20, bind: 30, pin: 31}
	view, err := k.observeView()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := selectPinRecoveryRow(recoveryState(base, pinPartialUnmounted, 20, 0), *view, 20); ok {
		t.Fatal("record naming the native base as its directory selected")
	}
}

func TestNamespaceRecoveryRefusalsKeepTheirTextAndMakeNoEffect(t *testing.T) {
	// A pair outside the table keeps the guard's text and gains the remedy.
	_, files, k, record, _ := recoveryFilesAt(t, pinDirectoryBound, nil)
	prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
	if prepared != nil || err == nil || !strings.HasPrefix(err.Error(), "namespace retirement refuses incomplete or previously interrupted cleanup without independent completion evidence; ") {
		t.Fatal("unlisted pair did not keep the guard's text", err)
	}
	space := record.Launch.Binding.Space
	if !strings.Contains(err.Error(), "yoloctl space stop "+space+", then yoloctl space start "+space+" (this ends every session in the space)") {
		t.Fatal("refusal lacks its cold-boot remedy", err)
	}
	if !reflect.DeepEqual(k.events, []string{"observe"}) {
		t.Fatal("refused recovery went beyond its one observation", k.events)
	}
	// The validator's own refusals keep their text and get no remedy.
	for name, configure := range map[string]func(*recoveryKernel){
		"stacked":         func(k *recoveryKernel) { k.bound, k.stacked = true, true },
		"pin-under-share": func(k *recoveryKernel) { k.bound, k.shared, k.pinned = true, true, true },
	} {
		_, files, k, _, _ := recoveryFilesAt(t, pinRetiring, configure)
		want := ""
		if _, err := k.observeView(); err != nil {
			want = err.Error()
		}
		k.events = nil
		prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
		if prepared != nil || err == nil || want == "" || err.Error() != want {
			t.Fatal("validator refusal changed its text", name, err, want)
		}
		if k.count("stop") != 0 || len(k.events) != 1 {
			t.Fatal("validator refusal made an effect", name, k.events)
		}
	}
}

func TestNamespaceRecoveryBareDirectoryUnmountedThroughStartPath(t *testing.T) {
	lock, files, k, record, cid := recoveryFilesAt(t, pinDirectoryUnmounted, nil)
	before := bytes.Clone(files.current)
	prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = prepared.Close() }()
	if !prepared.start.recovering() || !prepared.start.pinAbsent || !prepared.start.directoryAbsent {
		t.Fatal("bare directory-unmounted record has no verified start", prepared.start)
	}
	// The same call stopNativeNamespacePin makes after its kernel adapter.
	p, err := prepared.stopAndRetire(t.Context())
	if err != nil || p != (pinRetirementProgress{stopAttempted: true, stopAcknowledged: true, completed: true}) {
		t.Fatal("bare recovery did not complete with only this call's Stop", p, err)
	}
	if k.count("stop") != 1 || k.count("unmount-pin")+k.count("unmount-directory")+k.count("retire")+k.count("make-private") != 0 {
		t.Fatal("bare recovery made effects beyond its Stop", k.events)
	}
	if recoveryMarkerSchema(t, files) != 1 || !bytes.Equal(before, files.current) {
		t.Fatal("bare directory-unmounted recovery wrote the wrong marker or changed its state")
	}
	if _, err := prepared.stopAndRetire(t.Context()); err == nil {
		t.Fatal("prepared recovery ran twice")
	}
	// A later start takes today's already-retired path: a fresh Stop, no effect.
	again, err := lock.read(record, cid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	k.events = nil
	next, err := preparePinRetirementWith(t.Context(), again, k.owner(), k.kernel())
	if err != nil || next.start.recovering() || !next.completed {
		t.Fatal("retired generation did not take today's completed path", err)
	}
	defer func() { _ = next.Close() }()
	if p, err := next.stopAndRetire(t.Context()); err != nil || !p.completed || k.count("stop") != 1 {
		t.Fatal("repeated Stop after recovery", p, err, k.events)
	}
}

// recoveryNoInitAction stands in for the existing no-init retirement, which
// needs the actual kernel. It consumes only the original container Stop ACK.
type recoveryNoInitAction struct {
	record RuntimeRecord
	cid    string
}

func (a recoveryNoInitAction) afterContainerStop(_ context.Context, ack *nativeContainerStopACK) (pinRetirementProgress, error) {
	if err := ack.covers(a.record, a.cid); err != nil {
		return pinRetirementProgress{}, err
	}
	return pinRetirementProgress{stopAttempted: true, stopAcknowledged: true, completed: true}, nil
}
func (recoveryNoInitAction) Close() error { return nil }

type recoveredRemoval struct {
	err      error
	stops    int
	removes  int
	kernels  []*recoveryKernel
	schemas  []int
	phases   []namespacePinPhase
	inc      string
	retained []string
}

// runRecoveredRemoval drives the actual container removal protocol, the
// actual stage-check wrapper and loop, and the real inventory check over
// owned files, up to the namespace metadata removal after rm. The two pin
// generations are recovered from phases with the given synthetic mappings.
func runRecoveredRemoval(t *testing.T, phases [2]namespacePinPhase, configure [2]func(*recoveryKernel)) recoveredRemoval {
	t.Helper()
	root, lock, records, cid := namespaceInventoryFixture(t)
	out := recoveredRemoval{inc: filepath.Join(root, "namespace-pins", lock.incarnation)}
	kernels := map[string]*recoveryKernel{}
	for n, record := range records[:2] {
		f, err := lock.read(record, cid)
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
		out.kernels = append(out.kernels, k)
	}
	original, err := snapshotNamespaceGenerations(t.Context(), lock, records, cid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(original.Close)
	nativeMount := lock.directories[4].identity.mount
	var entries []*nativeContainerRetirementEntry
	stage := func(c context.Context, active *nativeContainerRetirementEntry, p pinRetirementProgress) error {
		return compareCurrentRetirementNamespaceStage(c, original, entries, active, p, nativeMount)
	}
	byGeneration := map[string]*namespacePinFiles{}
	for _, f := range original.pins {
		byGeneration[f.record.Generation] = f
	}
	for _, record := range original.records {
		e := &nativeContainerRetirementEntry{record: cloneRuntimeRecord(record)}
		if f := byGeneration[record.Generation]; f != nil {
			e.pin, e.sameBoot, e.origin, e.initialState = f, true, bytes.Clone(f.origin), bytes.Clone(f.current)
			k := kernels[record.Generation]
			prepared, err := preparePinRetirementWith(t.Context(), f, k.owner(), k.kernel())
			if err != nil {
				t.Fatal("recovery preparation refused", record.Generation, err)
			}
			t.Cleanup(func() { _ = prepared.Close() })
			e.action = prepared
		} else {
			e.action = recoveryNoInitAction{cloneRuntimeRecord(record), cid}
		}
		entries = append(entries, e)
		installRetirementStageCheck(e, stage)
	}
	file, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	full := &NativeContainerInventory{root: file, current: cloneRuntimeRecord(records[len(records)-1]), records: records}
	scope := nativeContainerRemovalScope{cid: cid, currentGeneration: records[len(records)-1].Generation, records: records}
	var cleanup *nativeNamespaceCleanup
	a, removes := refreshProtocolActions(t, scope, func(context.Context, *nativeContainerStopACK) error { return nil })
	a.stop = func(context.Context) error { out.stops++; return nil }
	a.retire = func(ctx context.Context, ack *nativeContainerStopACK) error {
		if err := retireEntriesAfterStop(ctx, ack, entries, stage); err != nil {
			return err
		}
		for _, record := range records[:2] {
			f := byGeneration[record.Generation]
			out.schemas = append(out.schemas, recoveryMarkerSchema(t, f))
			out.phases = append(out.phases, recoveryPhase(t, f))
		}
		// What prepareNativeNamespaceCleanup reads after the retirement.
		current, err := original.readCurrent(ctx)
		if err != nil {
			return err
		}
		defer current.Close()
		if err := compareRetirementNamespaceStage(original, current, entries, nil, pinRetirementProgress{}, nativeMount); err != nil {
			return err
		}
		observed, err := inventoryNamespaceCleanup(ctx, lock, records)
		if err != nil {
			return err
		}
		if err := compareCleanupToComplete(observed, current); err != nil {
			return err
		}
		cleanup = &nativeNamespaceCleanup{retirement: &nativeContainerRetirement{full: full, retired: true}, lock: lock, records: full.Records(), cid: cid, expected: observed, flexibleSize: map[string]bool{}}
		return populateNamespaceCleanupSteps(cleanup, entries, original)
	}
	a.namespaceMetadata = func(ctx context.Context, ack *nativeContainerRemoveACK) error {
		return cleanup.removeWithCurrentVerifier(ctx, ack, func(context.Context) error { return nil })
	}
	out.err = completeNativeContainerRemoval(t.Context(), scope, a)
	out.removes = *removes
	for _, parent := range []string{"origins", "pins"} {
		names, err := os.ReadDir(filepath.Join(out.inc, parent))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			out.retained = append(out.retained, parent+"/"+name.Name())
		}
	}
	return out
}

func TestNamespaceRecoveryBarePinPlannedThroughRecreate(t *testing.T) {
	got := runRecoveredRemoval(t, [2]namespacePinPhase{pinPlanned, pinPlanned}, [2]func(*recoveryKernel){})
	if got.err != nil {
		t.Fatal("recreate refused bare pin-planned generations", got.err)
	}
	if got.stops != 1 || got.removes != 1 || len(got.retained) != 0 {
		t.Fatal("recreate did not make one Stop, one rm and the metadata removal", got.stops, got.removes, got.retained)
	}
	for n, k := range got.kernels {
		if k.count("stop") != 0 || k.count("unmount-pin")+k.count("unmount-directory")+k.count("retire")+k.count("make-private") != 0 {
			t.Fatal("bare generation made its own Stop or an effect", n, k.events)
		}
	}
	if !reflect.DeepEqual(got.schemas, []int{2, 2}) || !reflect.DeepEqual(got.phases, []namespacePinPhase{pinPlanned, pinPlanned}) {
		t.Fatal("bare pin-planned markers or phases differ", got.schemas, got.phases)
	}
}

func TestNamespaceRecoveryDirectoryPrivateThroughRecreate(t *testing.T) {
	// The owned files cannot show a bind mount ID (unit tests make no mount),
	// so here the file world's directory and native base share one mount ID.
	// The placeholder's move to the native base is checked separately below.
	got := runRecoveredRemoval(t, [2]namespacePinPhase{pinDirectoryPrivate, pinPlanned}, [2]func(*recoveryKernel){func(k *recoveryKernel) { k.bound = true }})
	if got.err != nil {
		t.Fatal("recreate refused a directory-private generation", got.err)
	}
	if got.stops != 1 || got.removes != 1 || len(got.retained) != 0 {
		t.Fatal("recreate did not make one Stop, one rm and the metadata removal", got.stops, got.removes, got.retained)
	}
	k := got.kernels[0]
	if k.count("stop") != 0 || k.count("unmount-directory") != 1 || k.count("unmount-pin") != 0 || k.count("retire") != 0 || k.count("make-private") != 0 {
		t.Fatal("directory-private recovery made the wrong effects", k.events)
	}
	if !reflect.DeepEqual(got.schemas, []int{2, 2}) || !reflect.DeepEqual(got.phases, []namespacePinPhase{pinPartialUnmounted, pinPlanned}) {
		t.Fatal("directory-private marker or phase differs", got.schemas, got.phases)
	}
}

func TestNamespaceRecoveryStageMovesPlaceholderToNativeBase(t *testing.T) {
	original, entries, _ := containerRetirementStageFixture(t)
	e := entries[0]
	// The fixture's records are at pin-present; this generation becomes a
	// recovered directory-private one that the partial suffix took to
	// partial-unmounted on the real files.
	var state namespacePinRecord
	if err := json.Unmarshal(e.pin.current, &state); err != nil {
		t.Fatal(err)
	}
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
	// Script the original snapshot as the directory bind held it: the
	// directory and its members on the bind mount, the placeholder unchanged.
	oldMount := native + 1000
	prefix := "pins/" + e.record.Generation
	for _, name := range []string{prefix, prefix + "/state.json", prefix + "/namespace"} {
		m := original.members[name]
		m.identity.mount = oldMount
		original.members[name] = m
	}
	e.start = start
	if err := compareStageFixture(t, original, entries, e, p); err != nil {
		t.Fatal("recovered directory unmount did not move the original placeholder to the native base", err)
	}
	// Without the verified start, today's check refuses the same readback.
	e.start = pinRecoveryStart{}
	if err := compareStageFixture(t, original, entries, e, p); err == nil {
		t.Fatal("zero verified start accepted a directory unmount without a pin unmount")
	}
	// The bind must have held the original placeholder, not another file.
	e.start = start
	m := original.members[prefix+"/namespace"]
	m.identity.inode++
	original.members[prefix+"/namespace"] = m
	if err := compareStageFixture(t, original, entries, e, p); err == nil {
		t.Fatal("recovered directory unmount adopted a replaced placeholder")
	}
}

func TestNamespaceRecoveryWiringReachesEachFamilyThroughStartAndRecreate(t *testing.T) {
	for _, test := range []struct {
		family    string
		phase     namespacePinPhase
		configure func(*recoveryKernel)
		effects   map[string]int
		final     namespacePinPhase
		schema    int
	}{
		{"creation", pinDirectoryBindAttempt, func(k *recoveryKernel) { k.bound, k.shared = true, true }, map[string]int{"make-private": 1, "unmount-directory": 1}, pinPartialUnmounted, 2},
		{"retirement", pinTableAbsent, func(k *recoveryKernel) { k.bound, k.pinned = true, true }, map[string]int{"retire": 1, "unmount-pin": 1, "unmount-directory": 1}, pinDirectoryUnmounted, 1},
		{"partial", pinPartialPrivateAttempt, func(k *recoveryKernel) { k.bound, k.shared = true, true }, map[string]int{"make-private": 1, "unmount-directory": 1}, pinPartialUnmounted, 2},
	} {
		effects := func(k *recoveryKernel) map[string]int {
			got := map[string]int{}
			for _, name := range []string{"make-private", "retire", "unmount-pin", "unmount-directory"} {
				if n := k.count(name); n != 0 {
					got[name] = n
				}
			}
			return got
		}
		t.Run(test.family+"/start", func(t *testing.T) {
			_, files, k, _, _ := recoveryFilesAt(t, test.phase, test.configure)
			prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = prepared.Close() }()
			p, err := prepared.stopAndRetire(t.Context())
			if err != nil || !p.completed || k.count("stop") != 1 {
				t.Fatal("start path did not settle the pin", p, err, k.events)
			}
			if !reflect.DeepEqual(effects(k), test.effects) || recoveryPhase(t, files) != test.final || recoveryMarkerSchema(t, files) != test.schema {
				t.Fatal("start path effects, phase or marker differ", effects(k), recoveryPhase(t, files))
			}
			if k.bound || k.pinned {
				t.Fatal("start path left a mount", k)
			}
		})
		t.Run(test.family+"/recreate", func(t *testing.T) {
			got := runRecoveredRemoval(t, [2]namespacePinPhase{test.phase, pinPlanned}, [2]func(*recoveryKernel){test.configure})
			if got.err != nil || got.stops != 1 || got.removes != 1 || len(got.retained) != 0 {
				t.Fatal("recreate did not settle and remove", got.err, got.stops, got.removes, got.retained)
			}
			if k := got.kernels[0]; k.count("stop") != 0 || !reflect.DeepEqual(effects(k), test.effects) {
				t.Fatal("recreate path effects differ", k.events)
			}
			if got.phases[0] != test.final || got.schemas[0] != test.schema {
				t.Fatal("recreate path phase or marker differ", got.phases, got.schemas)
			}
		})
	}
}

func TestNamespaceRecoveryTodaysPresentPinPathIsUnchanged(t *testing.T) {
	_, files, k, _, _ := recoveryFilesAt(t, pinPolicyReadback, func(k *recoveryKernel) { k.bound, k.pinned = true, true })
	prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = prepared.Close() }()
	if prepared.start.recovering() {
		t.Fatal("present pin took the recovery path")
	}
	p, err := prepared.stopAndRetire(t.Context())
	want := pinRetirementProgress{stopAttempted: true, stopAcknowledged: true, policyAttempted: true, policyAcknowledged: true, pinUnmountAttempted: true, pinUnmountAcknowledged: true, directoryUnmountAttempted: true, directoryUnmountAcknowledged: true, completed: true}
	if err != nil || p != want || recoveryMarkerSchema(t, files) != 1 {
		t.Fatal("today's full retirement changed", p, err)
	}
}

func TestNamespaceRecoveryStartIsNeverAnAcknowledgement(t *testing.T) {
	_, files, k, _, _ := recoveryFilesAt(t, pinPlanned, nil)
	prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = prepared.Close() }()
	start := prepared.start
	stopped := pinRetirementProgress{stopAttempted: true, stopAcknowledged: true}
	native := files.lock.directories[4].identity.mount
	bare := nativePinMountView{directoryMount: native}
	// Both existing writers refuse what they refuse today.
	if err := files.publishRetired(stopped); err == nil {
		t.Fatal("full writer accepted a recovered progress")
	}
	if err := (&nativeUnboundPinRetirement{}).publishKnownUnboundRetired(); err == nil {
		t.Fatal("known-unbound writer accepted no original token")
	}
	for name, test := range map[string]struct {
		start pinRecoveryStart
		p     pinRetirementProgress
		view  nativePinMountView
	}{
		"zero-start":               {pinRecoveryStart{}, stopped, bare},
		"no-stop":                  {start, pinRetirementProgress{}, bare},
		"not-bare":                 {start, stopped, nativePinMountView{directoryMount: native + 100, directoryBound: true}},
		"wrong-schema":             {pinRecoveryStart{row: pinRecoveryRow{continuation: recoverCompletion, policyByOrder: true, schema: 1}, pinAbsent: true, directoryAbsent: true}, stopped, bare},
		"pin-uncovered":            {pinRecoveryStart{row: start.row, directoryAbsent: true}, stopped, bare},
		"policy-by-order-with-pin": {pinRecoveryStart{row: pinRecoveryRow{continuation: recoverCompletion, policyByOrder: true, schema: 2}, directoryAbsent: true}, pinRetirementProgress{stopAttempted: true, stopAcknowledged: true, pinUnmountAttempted: true, pinUnmountAcknowledged: true}, bare},
	} {
		if err := files.publishRecoveredRetired(test.start, test.p, test.view, native); err == nil {
			t.Fatal("recovery writer accepted", name)
		}
	}
	p, err := prepared.stopAndRetire(t.Context())
	if err != nil || p != (pinRetirementProgress{stopAttempted: true, stopAcknowledged: true, completed: true}) {
		t.Fatal("verified start appeared as an acknowledgement", p, err)
	}
	// The inventory check reads the start beside the progress, never in it.
	original, entries, _ := containerRetirementStageFixture(t)
	e := entries[0]
	var state namespacePinRecord
	if err := json.Unmarshal(e.pin.current, &state); err != nil {
		t.Fatal(err)
	}
	state.Phase, state.DirectoryMountID, state.PinMountID = pinPlanned, 0, 0
	if err := e.pin.writeObservation(state); err != nil {
		t.Fatal(err)
	}
	stageNative := original.lock.directories[4].identity.mount
	recovered := pinRecoveryStart{row: pinRecoveryRow{continuation: recoverCompletion, policyByOrder: true, schema: 2}, pinAbsent: true, directoryAbsent: true, view: pinRecoveryView{directoryMount: stageNative}}
	if err := e.pin.publishRecoveredRetired(recovered, stopped, nativePinMountView{directoryMount: stageNative}, stageNative); err != nil {
		t.Fatal(err)
	}
	e.progress = pinRetirementProgress{stopAttempted: true, stopAcknowledged: true, completed: true}
	if err := compareStageFixture(t, original, entries, nil, pinRetirementProgress{}); err == nil {
		t.Fatal("zero verified start accepted a known-unbound marker")
	}
	e.start = recovered
	if err := compareStageFixture(t, original, entries, nil, pinRetirementProgress{}); err != nil {
		t.Fatal("recovered known-unbound marker refused", err)
	}
	// A recovered entry that completes without its marker is refused.
	other := entries[1]
	other.start, other.progress = recovered, pinRetirementProgress{stopAttempted: true, stopAcknowledged: true, completed: true}
	if err := compareStageFixture(t, original, entries, nil, pinRetirementProgress{}); err == nil {
		t.Fatal("recovered completion without its marker accepted")
	}
	other.start, other.progress = pinRecoveryStart{}, pinRetirementProgress{}
	// A verified start belongs only to a same-boot pin, never to a no-init entry.
	noinit := entries[2]
	if noinit.pin != nil {
		t.Fatal("fixture's third generation is not a no-init entry")
	}
	noinit.start = recovered
	if err := compareStageFixture(t, original, entries, nil, pinRetirementProgress{}); err == nil {
		t.Fatal("verified start accepted on a no-init entry")
	}
	noinit.start = pinRecoveryStart{}
	e.sameBoot = false
	if err := compareStageFixture(t, original, entries, nil, pinRetirementProgress{}); err == nil {
		t.Fatal("verified start accepted outside a same-boot pin")
	}
}

func recoveryScript(fail string, events *[]string, cause error) (pinRetirementHooks, pinRecoveryHooks) {
	step := func(name string) error {
		*events = append(*events, name)
		if name == fail {
			return cause
		}
		return nil
	}
	h := namespaceRetireScript(fail, events, cause)
	h.complete = func(pinRetirementProgress) error { return errors.New("full writer used by a recovery") }
	return h, pinRecoveryHooks{
		publishNext:   func() error { return step("publish-next") },
		makePrivate:   func() error { return step("make-private") },
		verifyPrivate: func(context.Context) error { return step("verify-private") },
		complete:      func(context.Context, pinRetirementProgress) error { return step("recovered-complete") },
	}
}

func TestNamespaceRecoveryProtocolOrderForEachContinuation(t *testing.T) {
	k := &recoveryKernel{}
	startFor := func(phase namespacePinPhase, configure func(*recoveryKernel)) pinRecoveryStart {
		base, _ := namespacePinRecordFixture(t)
		*k = recoveryKernel{native: 10, bind: 20, pin: 21}
		configure(k)
		view, err := k.observeView()
		if err != nil {
			t.Fatal(err)
		}
		_ = view.Close()
		start, ok := selectPinRecoveryRow(recoveryState(base, phase, 20, 21), *view, 10)
		if !ok {
			t.Fatal("no row", phase)
		}
		return start
	}
	bare := func(*recoveryKernel) {}
	shared := func(k *recoveryKernel) { k.bound, k.shared = true, true }
	private := func(k *recoveryKernel) { k.bound = true }
	pinned := func(k *recoveryKernel) { k.bound, k.pinned = true, true }
	unmount := []string{"unmount-directory", "verify-directory-gone"}
	for _, test := range []struct {
		name  string
		start pinRecoveryStart
		want  []string
	}{
		{"completion", startFor(pinPlanned, bare), []string{"before-stop", "stop", "check-1", "recovered-complete"}},
		{"completion-next", startFor(pinPartialUnmountAttempt, bare), []string{"before-stop", "stop", "check-1", "publish-next", "check-2", "recovered-complete"}},
		{"partial-shared", startFor(pinDirectoryBound, shared), append(append([]string{"before-stop", "stop", "check-1", "check-2", "persist:partial-private-attempt", "check-3", "make-private", "verify-private", "persist:partial-private", "check-4", "persist:partial-unmount-attempt", "check-5"}, unmount...), "persist:partial-unmounted", "check-6", "recovered-complete")},
		{"partial-next", startFor(pinDirectoryBindAttempt, private), append(append([]string{"before-stop", "stop", "check-1", "publish-next", "check-2", "check-3", "persist:partial-unmount-attempt", "check-4"}, unmount...), "persist:partial-unmounted", "check-5", "recovered-complete")},
		{"directory-unmount", startFor(pinUnmountAttempt, private), append(append([]string{"before-stop", "stop", "check-1", "publish-next", "check-2", "persist:directory-unmount-attempt", "check-3"}, unmount...), "persist:directory-unmounted", "check-4", "recovered-complete")},
		{"full", startFor(pinNamespaceBindAttempt, pinned), append(append([]string{"before-stop", "stop", "check-1", "publish-next", "check-2", "check-3", "persist:retiring", "check-4", "retire", "verify-table", "persist:table-absent", "check-5", "persist:pin-unmount-attempt", "check-6", "unmount-pin", "verify-pin-gone", "persist:unmounted", "check-7", "persist:directory-unmount-attempt", "check-8"}, unmount...), "persist:directory-unmounted", "check-9", "recovered-complete")},
	} {
		t.Run(test.name, func(t *testing.T) {
			var events []string
			h, r := recoveryScript("", &events, nil)
			p, err := runPinRecovery(t.Context(), test.start, h, r)
			if err != nil || !p.completed || !reflect.DeepEqual(events, test.want) {
				t.Fatalf("sequence: %v, %v\n got %v\nwant %v", p, err, events, test.want)
			}
			// The check hook runs immediately before every effect.
			for n, event := range events {
				switch event {
				case "publish-next", "make-private", "retire", "unmount-pin", "unmount-directory", "recovered-complete":
					if !strings.HasPrefix(events[n-1], "check-") {
						t.Fatal("effect without a check right before it", event, events[:n])
					}
				}
			}
			// A failure at any step ends the attempt there: no retry, no later
			// effect, no marker; a failure before the Stop ACK is not uncertain.
			cause := errors.New("scripted failure")
			for n, failed := range test.want {
				var events []string
				h, r := recoveryScript(failed, &events, cause)
				p, err := runPinRecovery(t.Context(), test.start, h, r)
				var uncertain *NativeEffectsUncertain
				if !errors.Is(err, cause) || p.completed || !reflect.DeepEqual(events, test.want[:n+1]) {
					t.Fatal("failed step continued, retried or completed", failed, events, p, err)
				}
				if (n >= 1) != errors.As(err, &uncertain) {
					t.Fatal("wrong uncertainty for a failure at", failed, err)
				}
				if n <= 1 && p.stopAcknowledged {
					t.Fatal("failed Stop was acknowledged", failed)
				}
			}
		})
	}
}

func TestNamespaceRecoveryFailedStopWritesNothing(t *testing.T) {
	for _, phase := range []namespacePinPhase{pinPlanned, pinDirectoryPrivate} {
		configure := func(k *recoveryKernel) {
			if phase == pinDirectoryPrivate {
				k.bound = true
			}
			k.fail["stop"] = errors.New("lost Stop reply")
		}
		_, files, k, _, _ := recoveryFilesAt(t, phase, configure)
		before := bytes.Clone(files.current)
		prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
		if err != nil {
			t.Fatal(err)
		}
		p, err := prepared.stopAndRetire(t.Context())
		_ = prepared.Close()
		var uncertain *NativeEffectsUncertain
		if !errors.As(err, &uncertain) || p.stopAcknowledged || p.completed {
			t.Fatal("failed Stop was not uncertain", phase, p, err)
		}
		if ok, err := files.readRetired(); ok || err != nil || !bytes.Equal(before, files.current) {
			t.Fatal("failed Stop wrote bookkeeping", phase, ok, err)
		}
		if k.count("unmount-directory")+k.count("unmount-pin")+k.count("make-private")+k.count("retire") != 0 {
			t.Fatal("failed Stop was followed by an effect", phase, k.events)
		}
	}
}

func TestNamespaceRecoveryRefusesChangesAcrossTheStop(t *testing.T) {
	for name, test := range map[string]struct {
		phase     namespacePinPhase
		configure func(*recoveryKernel)
		change    func(*testing.T, *namespacePinLock, RuntimeRecord, string, *recoveryKernel)
	}{
		"mount-appears": {pinPlanned, nil, func(_ *testing.T, _ *namespacePinLock, _ RuntimeRecord, _ string, k *recoveryKernel) {
			k.bound, k.shared = true, true
		}},
		"pin-appears": {pinDirectoryPrivate, func(k *recoveryKernel) { k.bound = true }, func(_ *testing.T, _ *namespacePinLock, _ RuntimeRecord, _ string, k *recoveryKernel) {
			k.pinned = true
		}},
		"metadata-changes": {pinDirectoryPrivate, func(k *recoveryKernel) { k.bound = true }, func(t *testing.T, lock *namespacePinLock, record RuntimeRecord, cid string, k *recoveryKernel) {
			other, err := lock.read(record, cid)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = other.Close() }()
			setRecoveryPhase(t, other, pinPartialPrivate, k)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			lock, files, k, record, cid := recoveryFilesAt(t, test.phase, test.configure)
			before := bytes.Clone(files.current)
			prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = prepared.Close() }()
			k.onStop = func() { test.change(t, lock, record, cid, k) }
			p, err := prepared.stopAndRetire(t.Context())
			var uncertain *NativeEffectsUncertain
			if !errors.As(err, &uncertain) || p.completed {
				t.Fatal("change across the Stop was not refused", p, err)
			}
			if k.count("unmount-directory")+k.count("unmount-pin")+k.count("make-private")+k.count("retire") != 0 {
				t.Fatal("refused recovery made an effect", k.events)
			}
			if name != "metadata-changes" && !bytes.Equal(before, files.current) {
				t.Fatal("refused recovery wrote a phase")
			}
			if raw, _, err := readPinFileAt(int(files.directory.Fd()), "retired.json", files.lock.uid, files.lock.gid, 4096); !errors.Is(err, unix.ENOENT) {
				t.Fatal("refused recovery wrote a marker", len(raw), err)
			}
		})
	}
}

func TestNamespaceRecoveryWaitsForTheIncarnationLockUnderTheCallerDeadline(t *testing.T) {
	_, control, lock, files, _, _ := namespacePinFilesFixture(t)
	k := newRecoveryKernel(files)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	// The lock the stop and recreate entries take before any observation.
	other, err := lockExistingNamespacePinsAt(ctx, control, lock.incarnation, os.Geteuid(), os.Getegid())
	if other != nil {
		_ = other.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("second holder did not wait for the held lock until the caller's deadline", err)
	}
	if len(k.events) != 0 {
		t.Fatal("observation without the lock", k.events)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := lockExistingNamespacePinsAt(t.Context(), control, lock.incarnation, os.Geteuid(), os.Getegid())
	if err != nil {
		t.Fatal("released lock was not acquired", err)
	}
	_ = next.Close()
}

func TestNamespaceRecoveryNextCallSettlesAFailedOrLostStep(t *testing.T) {
	cause := errors.New("scripted failed step")
	shared := func(k *recoveryKernel) { k.bound, k.shared = true, true }
	private := func(k *recoveryKernel) { k.bound = true }
	pinned := func(k *recoveryKernel) { k.bound, k.pinned = true, true }
	for _, test := range []struct {
		name      string
		phase     namespacePinPhase
		configure func(*recoveryKernel)
		cut       func(*recoveryKernel)
		after     namespacePinPhase // the phase the cut call leaves
		final     namespacePinPhase
		schema    int
	}{
		// Six observations: selection, two before the Stop (one in preparation,
		// one in the call), after the Stop, after the publication, the writer's
		// own. The cut fails the fifth, the check after directory-unmounted is
		// published.
		{"completion-publication-check", pinDirectoryUnmountAttempt, nil, func(k *recoveryKernel) { k.failNth["observe"] = 5 }, pinDirectoryUnmounted, pinDirectoryUnmounted, 1},
		{"partial-unmount-failed", pinDirectoryPrivate, private, func(k *recoveryKernel) { k.fail["unmount-directory"] = cause }, pinPartialUnmountAttempt, pinPartialUnmounted, 2},
		{"partial-unmount-lost", pinDirectoryPrivate, private, func(k *recoveryKernel) { k.lost["unmount-directory"] = true }, pinPartialUnmountAttempt, pinPartialUnmounted, 2},
		{"partial-private-lost", pinDirectoryBound, shared, func(k *recoveryKernel) { k.lost["make-private"] = true }, pinPartialPrivateAttempt, pinPartialUnmounted, 2},
		{"directory-unmount-lost", pinUnmounted, private, func(k *recoveryKernel) { k.lost["unmount-directory"] = true }, pinDirectoryUnmountAttempt, pinDirectoryUnmounted, 1},
		{"full-retire-lost", pinTableAbsent, pinned, func(k *recoveryKernel) { k.lost["retire"] = true }, pinRetiring, pinDirectoryUnmounted, 1},
		{"full-pin-unmount-failed", pinTableAbsent, pinned, func(k *recoveryKernel) { k.fail["unmount-pin"] = cause }, pinUnmountAttempt, pinDirectoryUnmounted, 1},
		{"full-pin-unmount-lost", pinTableAbsent, pinned, func(k *recoveryKernel) { k.lost["unmount-pin"] = true }, pinUnmountAttempt, pinDirectoryUnmounted, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			lock, files, k, record, cid := recoveryFilesAt(t, test.phase, test.configure)
			test.cut(k)
			prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
			if err != nil {
				t.Fatal(err)
			}
			p, err := prepared.stopAndRetire(t.Context())
			_ = prepared.Close()
			var uncertain *NativeEffectsUncertain
			if !errors.As(err, &uncertain) || p.completed {
				t.Fatal("cut recovery did not end uncertain", p, err)
			}
			// The next command reads the generation afresh, as a new start does.
			again, err := lock.read(record, cid)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = again.Close() }()
			if ok, err := again.readRetired(); ok || err != nil || recoveryPhase(t, again) != test.after {
				t.Fatal("cut recovery left another phase or a marker", recoveryPhase(t, again), ok, err)
			}
			k.fail, k.failNth, k.lost = map[string]error{}, map[string]int{}, map[string]bool{}
			next, err := preparePinRetirementWith(t.Context(), again, k.owner(), k.kernel())
			if err != nil {
				t.Fatal("next call refused the cut recovery's leftover", err)
			}
			defer func() { _ = next.Close() }()
			p, err = next.stopAndRetire(t.Context())
			if err != nil || !p.completed || k.count("stop") != 2 {
				t.Fatal("next call did not settle the leftover", p, err, k.events)
			}
			if recoveryPhase(t, again) != test.final || recoveryMarkerSchema(t, again) != test.schema || k.bound || k.pinned {
				t.Fatal("next call's phase, marker or mapping differ", recoveryPhase(t, again), k)
			}
		})
	}
}

// A busy unmount follows this call's Stop ACK and inactivity check. Only the
// unmount syscall's own bare EBUSY is marked; it keeps its uncertainty, text
// and errno, makes no later effect and leaves the recorded attempt, which the
// next call settles with its own Stop once the mount is no longer busy.
func TestNamespaceRetirementMarksOnlyABusyUnmountAfterTheStop(t *testing.T) {
	pinned := func(k *recoveryKernel) { k.bound, k.pinned = true, true }
	private := func(k *recoveryKernel) { k.bound = true }
	effects := []string{"retire", "make-private", "unmount-pin", "unmount-directory"}
	for _, test := range []struct {
		name      string
		phase     namespacePinPhase
		configure func(*recoveryKernel)
		busy      string // the kernel unmount that returns EBUSY
		after     namespacePinPhase
		final     namespacePinPhase
		schema    int
	}{
		{"present-pin", pinPresent, pinned, "unmount-pin", pinUnmountAttempt, pinDirectoryUnmounted, 1},
		{"present-directory", pinPresent, pinned, "unmount-directory", pinDirectoryUnmountAttempt, pinDirectoryUnmounted, 1},
		{"recovered-pin", pinTableAbsent, pinned, "unmount-pin", pinUnmountAttempt, pinDirectoryUnmounted, 1},
		{"recovered-directory", pinUnmounted, private, "unmount-directory", pinDirectoryUnmountAttempt, pinDirectoryUnmounted, 1},
		{"recovered-partial", pinDirectoryPrivate, private, "unmount-directory", pinPartialUnmountAttempt, pinPartialUnmounted, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			lock, files, k, record, cid := recoveryFilesAt(t, test.phase, test.configure)
			k.fail[test.busy] = unix.EBUSY
			prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
			if err != nil {
				t.Fatal(err)
			}
			p, err := prepared.stopAndRetire(t.Context())
			_ = prepared.Close()
			var uncertain *NativeEffectsUncertain
			var busy *StoppedRunMountBusy
			if !errors.As(err, &uncertain) || !errors.As(uncertain.Cause, &busy) || busy.Cause != unix.EBUSY || p.completed {
				t.Fatal("busy unmount was not marked inside its uncertainty", p, err)
			}
			if err.Error() != "native runtime operation interrupted: device or resource busy" || !errors.Is(err, unix.EBUSY) {
				t.Fatal("marked busy unmount changed its text or errno", err)
			}
			if k.count("stop") != 1 || k.events[len(k.events)-1] != test.busy {
				t.Fatal("busy unmount was not this call's last step after one Stop", k.events)
			}
			again, err := lock.read(record, cid)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = again.Close() }()
			if ok, err := again.readRetired(); ok || err != nil || recoveryPhase(t, again) != test.after {
				t.Fatal("busy unmount left another phase or a marker", recoveryPhase(t, again), ok, err)
			}
			// The mount is no longer busy; the next stop or start settles it.
			k.fail = map[string]error{}
			next, err := preparePinRetirementWith(t.Context(), again, k.owner(), k.kernel())
			if err != nil {
				t.Fatal("next call refused the busy unmount's record", err)
			}
			defer func() { _ = next.Close() }()
			if p, err := next.stopAndRetire(t.Context()); err != nil || !p.completed || k.count("stop") != 2 {
				t.Fatal("next call did not settle the busy unmount with its own Stop", p, err, k.events)
			}
			if recoveryPhase(t, again) != test.final || recoveryMarkerSchema(t, again) != test.schema || k.bound || k.pinned {
				t.Fatal("next call's phase, marker or mapping differ", recoveryPhase(t, again), k)
			}
		})
	}
	// The same errno anywhere else, or wrapped at an unmount, is not marked.
	for _, phase := range []namespacePinPhase{pinPresent, pinTableAbsent} {
		for name, control := range map[string]struct {
			step string
			err  error
		}{
			"stop":            {"stop", unix.EBUSY},
			"inactive":        {"inactive", unix.EBUSY},
			"wrapped-unmount": {"unmount-pin", fmt.Errorf("scripted: %w", unix.EBUSY)},
		} {
			_, files, k, _, _ := recoveryFilesAt(t, phase, pinned)
			k.fail[control.step] = control.err
			prepared, err := preparePinRetirementWith(t.Context(), files, k.owner(), k.kernel())
			if err != nil {
				t.Fatal(err)
			}
			p, err := prepared.stopAndRetire(t.Context())
			_ = prepared.Close()
			var uncertain *NativeEffectsUncertain
			var busy *StoppedRunMountBusy
			if !errors.As(err, &uncertain) || !errors.Is(err, unix.EBUSY) || errors.As(err, &busy) || p.completed {
				t.Fatal("busy errno outside the unmount syscall was marked", phase, name, p, err)
			}
			if k.count("stop") != 1 {
				t.Fatal("control repeated or skipped the Stop", phase, name, k.events)
			}
			if control.step != "unmount-pin" {
				for _, effect := range effects {
					if k.count(effect) != 0 {
						t.Fatal("failed Stop or inactivity check was followed by an effect", phase, name, k.events)
					}
				}
			}
		}
	}
}
