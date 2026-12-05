package openshell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"golang.org/x/sys/unix"
)

// GenerationTarget is a current engine observation from the admitted caller's
// fixed-CID verifier. It is not proof of any earlier stop/start result. Unknown
// outcomes must remain fenced by the enclosing controller, never cleared here.
type GenerationTarget struct {
	ContainerID string
	Status      string
	Running     bool
	PID         int
	// EmptyTaskStateObserved carries the actual adapter's explicit no-process
	// shape. It is neither proof of past execution nor a Stop acknowledgement.
	// Missing/unknown state must not be normalized to an inactive status.
	EmptyTaskStateObserved bool
}

// NativeGeneration preserves the selected container's private create-time
// environment and rollback policy across fresh generation preparation. It is
// read before destructive session/runtime cleanup, under existing admission.
// No account lookup, original activation replay, launch or cleanup authority
// is supplied by this checkpoint or its metadata. Close deletes no disk state.
type NativeGeneration struct {
	root        *os.File
	cid         string
	release     QualifiedRelease
	current     RuntimeRecord
	environment map[string]string
	policy      []byte
	rego        []byte
	owners      runtimeOwners
	poisoned    bool
	uncertainty error
}

func (NativeGeneration) String() string     { return "OpenShell generation checkpoint [redacted]" }
func (g NativeGeneration) GoString() string { return g.String() }
func (g *NativeGeneration) Close() error {
	if g == nil {
		return nil
	}
	clear(g.environment)
	g.environment = nil
	clear(g.rego)
	g.rego = nil
	clear(g.policy)
	g.policy = nil
	if g.root == nil {
		return nil
	}
	err := g.root.Close()
	g.root = nil
	return err
}
func (g *NativeGeneration) OriginalPolicy() []byte {
	if g == nil {
		return nil
	}
	return bytes.Clone(g.policy)
}

// SnapshotNativeGeneration checks current native identity/source qualification
// and the exact selected root/private files. The caller independently verifies
// storage, actual CID/launch/binds and admission before and after this read.
func SnapshotNativeGeneration(ctx context.Context, selected RuntimeRecord, release QualifiedRelease, containerID string) (*NativeGeneration, error) {
	if !spaceenv.Native() || os.Geteuid() != 0 || os.Getegid() != 0 {
		return nil, errors.New("generation checkpoint requires admitted native VM-root infrastructure")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := release.checkExistingBoxHelper(selected.Launch.Binding.Box); err != nil {
		return nil, err
	}
	if err := nativeGenerationIdentity(selected, release); err != nil {
		return nil, err
	}
	control, err := layout.OpenShellControlDir()
	if err != nil {
		return nil, err
	}
	root, err := openNativeGenerationDirectory(filepath.Join(control, "containers", selected.Launch.Binding.Incarnation))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	owners := runtimeOwners{0, 0, int(selected.Launch.UID), int(selected.Launch.GID), int(SupervisorUID), int(SupervisorGID)}
	return snapshotGenerationAt(root, selected, release, containerID, owners)
}
func nativeGenerationIdentity(record RuntimeRecord, release QualifiedRelease) error {
	current := spaceenv.Current()
	if current == nil || os.Geteuid() != 0 || os.Getegid() != 0 {
		return errors.New("generation mutation requires current native root identity")
	}
	helper, err := release.Helper(runtime.GOARCH)
	if err != nil {
		return err
	}
	if err := record.Validate(release, helper.BinarySHA256); err != nil {
		return err
	}
	binding := record.Launch.Binding
	if binding.Space != current.Space || binding.DiskID != current.DiskID || binding.DiskUUID != current.DiskUUID || record.Launch.UID != uint32(current.UID) || record.Launch.GID != uint32(current.GID) {
		return errors.New("generation belongs to another native disk/space/identity")
	}
	// An old controller generation is valid observation of a retained container.
	// PrepareNext supplies the CURRENT controller generation for fresh authority.
	return nil
}
func openNativeGenerationDirectory(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("invalid native generation directory")
	}
	anchor, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(anchor) }()
	fd, err := unix.Openat2(anchor, strings.TrimPrefix(path, "/"), &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
func cloneRuntimeRecord(record RuntimeRecord) RuntimeRecord {
	record.Files = maps.Clone(record.Files)
	return record
}
func generationOrigin(record RuntimeRecord) containerOrigin {
	b := record.Launch.Binding
	return containerOrigin{b.Space, b.DiskID, b.DiskUUID, b.Box, b.Incarnation, b.Qualification, record.Launch.HelperSHA256}
}
func verifyGenerationSelection(root *os.File, selected RuntimeRecord, owners runtimeOwners) error {
	if err := runtimeDirectoryOwner(root, owners.rootUID, owners.rootGID); err != nil {
		return err
	}
	origin, err := runtimeReadAt(root, "origin.json", owners.rootUID, owners.rootGID, 4096)
	if err != nil {
		return err
	}
	expected, _ := json.Marshal(generationOrigin(selected))
	if !bytes.Equal(origin, expected) {
		return errors.New("native generation origin differs from its selected container")
	}
	raw, err := runtimeReadAt(root, "current.json", owners.rootUID, owners.rootGID, 1<<20)
	if err != nil {
		return err
	}
	expected, _ = json.Marshal(selected)
	if !bytes.Equal(raw, expected) {
		return errors.New("native generation selection changed")
	}
	return nil
}

// Owner parameters model the three protected roles in ordinary project tests.
// Production always supplies root, the actual workload and reserved supervisor.
func snapshotGenerationAt(root *os.File, selected RuntimeRecord, release QualifiedRelease, cid string, owners runtimeOwners) (*NativeGeneration, error) {
	if !lowerHex(cid, 32) {
		return nil, errors.New("generation checkpoint requires the full inspected container ID")
	}
	if err := verifyGenerationSelection(root, selected, owners); err != nil {
		return nil, err
	}
	material, err := readRuntimeMaterialAt(root, release, selected.Launch.HelperLaunch(), owners)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, body := range material.files {
			clear(body)
		}
	}()
	if recordIdentity(material.record) != recordIdentity(selected) {
		return nil, errors.New("private generation differs from selected runtime")
	}

	environment, err := generationEnvironment(selected, material.files["boundary/bootstrap.json"])
	if err != nil {
		return nil, err
	}

	fd, err := unix.Openat(int(root.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return &NativeGeneration{root: os.NewFile(uintptr(fd), root.Name()), cid: cid, release: release, current: cloneRuntimeRecord(selected), environment: environment, policy: bytes.Clone(material.files["supervisor/policy.yaml"]), rego: bytes.Clone(material.files["supervisor/sandbox-policy.rego"]), owners: owners}, nil
}
func generationEnvironment(selected RuntimeRecord, raw []byte) (map[string]string, error) {

	if err := checkJSONKeys(raw); err != nil {
		return nil, err
	}
	var boundary boundaryConfig
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&boundary); err != nil {
		return nil, errors.New("selected private bootstrap has an invalid schema")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("selected private bootstrap has trailing data")
	}
	digest, err := selected.Launch.Binding.digest()
	if err != nil {
		return nil, err
	}
	identity := boundary.WorkloadIdentity
	if boundary.BoundaryID != selected.Launch.Binding.Box || boundary.Generation != selected.Generation || boundary.SessionID != selected.SessionID || boundary.SessionRotation != 1 || boundary.AuthEpoch != 1 || boundary.GatewayID != issuerID || identity.UID != selected.Launch.UID || identity.GID != selected.Launch.GID || len(identity.SupplementaryGIDs) != 0 || identity.Source != "yoloctl" || identity.ResourceDigest != "sha256:"+digest || boundary.ProvisioningEvidence.Generation != selected.Generation || boundary.ProvisioningEvidence.Digest != digest {
		return nil, errors.New("selected bootstrap belongs to another runtime generation/identity")
	}
	input := BootstrapInput{Binding: selected.Launch.Binding, UID: selected.Launch.UID, GID: selected.Launch.GID, Workdir: selected.Launch.Workdir, ReadOnlyWorkdir: selected.Launch.WorkspaceReadOnly, Environment: boundary.ChildEnv}
	if err := input.validate(); err != nil {
		return nil, err
	}
	for key := range boundary.ChildEnv {
		if strings.HasPrefix(key, "OPENSHELL_") {
			return nil, errors.New("selected child environment contains a reserved bootstrap control")
		}
	}
	if _, ok := boundary.ChildEnv["HOME"]; !ok {
		return nil, errors.New("selected bootstrap lacks its explicit workload home")
	}
	if _, ok := boundary.ChildEnv["USER"]; !ok {
		return nil, errors.New("selected bootstrap lacks its explicit workload user")
	}
	return maps.Clone(boundary.ChildEnv), nil
}

func (g *NativeGeneration) verifyRoot() error {
	if err := g.usable(); err != nil {
		return err
	}
	selected, err := openNativeGenerationDirectory(g.root.Name())
	if err != nil {
		return err
	}
	defer func() { _ = selected.Close() }()
	oldInfo, oldErr := g.root.Stat()
	newInfo, newErr := selected.Stat()
	if oldErr != nil || newErr != nil || !os.SameFile(oldInfo, newInfo) {
		return errors.New("native checkpoint directory was replaced")
	}
	return runtimeDirectoryOwner(g.root, g.owners.rootUID, g.owners.rootGID)
}

func (g *NativeGeneration) usable() error {
	if g == nil {
		return errors.New("generation checkpoint is missing")
	}
	if g.poisoned {
		return &NativeEffectsUncertain{Cause: g.uncertainty}
	}
	if g.root == nil {
		return errors.New("generation checkpoint is closed")
	}
	return nil
}

func (g *NativeGeneration) nextInput(controller string, policy []byte) (BootstrapInput, error) {
	if err := g.usable(); err != nil {
		return BootstrapInput{}, err
	}

	launch := g.current.Launch
	binding := launch.Binding
	binding.ControllerGeneration = controller
	binding.PolicySHA256 = sha256Hex(policy)
	input := BootstrapInput{Binding: binding, UID: launch.UID, GID: launch.GID, Workdir: launch.Workdir, ReadOnlyWorkdir: launch.WorkspaceReadOnly, Environment: maps.Clone(g.environment)}
	if err := input.validate(); err != nil {
		return BootstrapInput{}, err
	}
	next, err := NewLaunchConfig(input, g.release, launch.HelperSHA256, launch.UnconfinedNetwork)
	if err != nil {
		return BootstrapInput{}, err
	}
	if err := next.ValidateWorkspacePolicy(policy); err != nil {
		return BootstrapInput{}, err
	}
	return input, nil
}

// ValidatePolicy is a read-only prerequisite for the enclosing lifecycle's
// preflight, before it ends a holder/session or stops an existing container.
func (g *NativeGeneration) ValidatePolicy(policy []byte) error {
	if err := g.usable(); err != nil {
		return err
	}
	if err := g.verifyRoot(); err != nil {
		return err
	}
	if err := verifyGenerationSelection(g.root, g.current, g.owners); err != nil {
		return err
	}
	_, err := g.nextInput(g.current.Launch.Binding.ControllerGeneration, policy)
	return err
}

// PrepareNext reuses only the original private environment/identity, minting
// entirely new per-start credentials via PrepareNative. The admitted verifier
// must bind the actual same CID, launch, live mounts and current native storage
// and prove it is inactive. It cannot reinterpret any prior unknown outcome.
// Successful preparation updates this same-call checkpoint for an authorized
// later rollback using OriginalPolicy; no old activation credentials are used.
func (g *NativeGeneration) PrepareNext(ctx context.Context, policy []byte, verifyInactive func(context.Context) (GenerationTarget, error)) (PreparedRuntime, error) {
	if err := g.usable(); err != nil {
		return PreparedRuntime{}, err
	}
	if verifyInactive == nil {
		return PreparedRuntime{}, errors.New("generation checkpoint lacks its inactive verifier")
	}
	if err := ctx.Err(); err != nil {
		return PreparedRuntime{}, err
	}
	if err := nativeGenerationIdentity(g.current, g.release); err != nil {
		return PreparedRuntime{}, err
	}
	if err := g.release.checkExistingBoxHelper(g.current.Launch.Binding.Box); err != nil {
		return PreparedRuntime{}, err
	}
	return g.prepareNext(ctx, spaceenv.Current().Generation, policy, verifyInactive, func(prepare context.Context, input BootstrapInput, rego []byte) (PreparedRuntime, error) {
		// The existing box keeps its installed, hash-pinned helper.
		return prepareNative(prepare, input, g.release, g.current.Launch.HelperSHA256, g.current.Launch.UnconfinedNetwork, policy, rego, false)
	})
}

// The same bounded/file-verified pipeline runs in ordinary current-owner
// project fixtures with a terminal preparation callback. Only PrepareNext
// supplies native identity/source checks and the real root preparation effect.
func (g *NativeGeneration) prepareNext(ctx context.Context, controller string, policy []byte, verifyInactive func(context.Context) (GenerationTarget, error), prepare func(context.Context, BootstrapInput, []byte) (PreparedRuntime, error)) (PreparedRuntime, error) {
	if err := g.usable(); err != nil {
		return PreparedRuntime{}, err
	}
	if verifyInactive == nil || prepare == nil {
		return PreparedRuntime{}, errors.New("generation preparation requires complete wiring")
	}
	if err := ctx.Err(); err != nil {
		return PreparedRuntime{}, err
	}
	verify := func() error {
		target, err := verifyInactive(ctx)
		if err != nil {
			return err
		}
		if target.ContainerID != g.cid || target.Running || target.PID != 0 || (target.Status != "created" && target.Status != "exited" && target.Status != "stopped" && (target.Status != "" || !target.EmptyTaskStateObserved)) {
			return errors.New("fresh generation requires the same verified inactive container")
		}
		return nil
	}
	if err := verify(); err != nil {
		return PreparedRuntime{}, err
	}

	if err := g.verifyRoot(); err != nil {
		return PreparedRuntime{}, err
	}

	if err := verifyGenerationSelection(g.root, g.current, g.owners); err != nil {
		return PreparedRuntime{}, err
	}
	input, err := g.nextInput(controller, policy)
	if err != nil {
		return PreparedRuntime{}, err
	}
	// No account resolution or image ENV reread: those creation-time values
	// change only on explicit container recreation, not policy reload/start.
	if sha256Hex(g.rego) != g.release.pins.RegoSHA256 {
		return PreparedRuntime{}, errors.New("generation Rego differs from its qualified pair")
	}
	if err := verify(); err != nil {
		return PreparedRuntime{}, err
	}
	if err := ctx.Err(); err != nil {
		return PreparedRuntime{}, err
	}
	prepared, err := prepare(ctx, input, bytes.Clone(g.rego))

	if err != nil {
		g.poisoned = true
		g.uncertainty = fmt.Errorf("native generation preparation may have selected private state; do not retry automatically: %w", err)
		return PreparedRuntime{}, &NativeEffectsUncertain{Cause: g.uncertainty}
	}
	expected, validationErr := NewLaunchConfig(input, g.release, g.current.Launch.HelperSHA256, g.current.Launch.UnconfinedNetwork)
	// A box's main process (the launcher or "sleep infinity") is fixed by its
	// creation record and never changes across generations: the fresh
	// generation must carry the current one's (stop-box route M-b).
	expected.MainLauncher = g.current.Launch.MainLauncher
	if validationErr == nil {
		validationErr = prepared.Record.Validate(g.release, g.current.Launch.HelperSHA256)
	}
	if validationErr == nil && (prepared.ContainerRoot != g.root.Name() || prepared.GenerationRoot != filepath.Join(g.root.Name(), "generations", prepared.Record.Generation) || prepared.Record.Launch != expected || prepared.Record.Generation == g.current.Generation || prepared.Record.SessionID == g.current.SessionID || prepared.Record.SSHHostPublicKey == g.current.SSHHostPublicKey || prepared.Record.Files["status/activation.key"] == g.current.Files["status/activation.key"]) {
		validationErr = errors.New("generation preparation did not acknowledge fresh bound runtime material")
	}
	if validationErr == nil {
		validationErr = verifyGenerationSelection(g.root, prepared.Record, g.owners)
	}
	if validationErr == nil {
		validationErr = g.verifyRoot()
	}
	if validationErr == nil {
		material, readErr := readRuntimeMaterialAt(g.root, g.release, prepared.Record.Launch.HelperLaunch(), g.owners)
		validationErr = readErr
		if validationErr == nil {
			environment, envErr := generationEnvironment(material.record, material.files["boundary/bootstrap.json"])
			validationErr = envErr
			if validationErr == nil && (recordIdentity(material.record) != recordIdentity(prepared.Record) || !maps.Equal(environment, g.environment)) {
				validationErr = errors.New("prepared generation changed the original private environment")
			}
		}
		for _, body := range material.files {
			clear(body)
		}
	}

	if validationErr != nil {
		g.poisoned = true
		g.uncertainty = validationErr
		return PreparedRuntime{}, &NativeEffectsUncertain{Cause: g.uncertainty}
	}

	g.current = cloneRuntimeRecord(prepared.Record)
	return prepared, nil
}

// retiredFolder is where a start moves the generations it retires, inside
// the box's own runtime folder, before it deletes them.
const retiredFolder = "retired"

// nativeRetirementWarning reports one thing a start's or a destroy's cleanup
// found or could not do. The worker's log reaches the person who ran the
// command, as every other box warning does. (A function, not a variable: an
// initialized package variable would change the VM init's bytes.)
func nativeRetirementWarning(box, text string) {
	slog.Warn(fmt.Sprintf("Box %s: %s", box, text), slog.String("actor", "box"), slog.String("executor", "openshell"))
}

// RetireSupersededGenerations is a start's cleanup of the generations it supersedes. It
// runs after the previous run is stopped and settled and before the new
// generation is prepared, so the selected generation is still the one of the
// run that just ended and it stays as the previous one. It deletes retired/,
// cleans every other generation's namespace entries (unconfined boxes), moves
// each such generation into retired/ with one rename, and deletes retired/
// again. Anything unexpected gets one warning and is cleaned all the same;
// a system call that fails gets one warning and the start goes on. Only a
// cancelled start ends here, and then nothing new exists yet.
//
// settle is the start's own stop entry for its predecessor: it retires the
// policy of an old pin of this boot that has no retired marker.
//
// It is a function, not a method of NativeGeneration: a new method name
// would change the VM init's type data, which links that type.
func RetireSupersededGenerations(ctx context.Context, g *NativeGeneration, settle NativeNamespaceStop) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	box := ""
	if g != nil {
		box = g.current.Launch.Binding.Box
	}
	warn := func(text string) { nativeRetirementWarning(box, text) }
	if err := g.verifyRoot(); err != nil {
		warn("old generations were not cleaned: " + err.Error())
		return ctx.Err()
	}
	if err := verifyGenerationSelection(g.root, g.current, g.owners); err != nil {
		warn("old generations were not cleaned: " + err.Error())
		return ctx.Err()
	}
	err := withNativeKernelInfrastructure(ctx, func(kernel *kernelInfrastructure) error {
		control, err := layout.OpenShellControlDir()
		if err != nil {
			return err
		}
		r := &generationRetirer{
			root:     g.root,
			rootPath: filepath.Join(control, "containers", g.current.Launch.Binding.Incarnation),
			selected: g.current,
			release:  g.release,
			cid:      g.cid,
			owners:   g.owners,
			mounts:   func(c context.Context) ([]nativePinMount, error) { return readNativePinMountInventory(c, kernel) },
			detach:   detachMountAt,
			warn:     warn,
		}
		if g.current.Launch.UnconfinedNetwork {
			r.namespace = &namespaceRetirer{retirer: r, kernel: kernel, control: control, hooks: nativePinStopHooks{owner: settle.VerifyOwned, stop: settle.Stop, inactive: settle.VerifyInactive}}
		}
		r.run(ctx)
		return nil
	})
	if err != nil && ctx.Err() == nil {
		warn("old generations were not cleaned: " + err.Error())
	}
	return ctx.Err()
}

// generationRetirer holds one start's cleanup. Every effect goes through a
// descriptor of the box's runtime folder; rootPath only matches the mount
// inventory, which names mounts by path.
type generationRetirer struct {
	root      *os.File
	rootPath  string
	selected  RuntimeRecord
	release   QualifiedRelease
	cid       string
	owners    runtimeOwners
	mounts    func(context.Context) ([]nativePinMount, error)
	detach    func(base *os.File, basePath, point string, found map[uint64]bool) error
	warn      func(string)
	onFailure func(string)      // a call that failed; warn when unset
	namespace *namespaceRetirer // unconfined boxes only
	warned    map[uint64]bool   // mounts already named in a warning
	// The mount inventory is read once and again only after an unmount.
	cached []nativePinMount
	fresh  bool
}

// failure reports a system call that failed on a unit, which stays.
func (r *generationRetirer) failure(text string) {
	if r.onFailure != nil {
		r.onFailure(text)
		return
	}
	r.warn(text)
}

// invalidate makes the next detach read the mount inventory again.
func (r *generationRetirer) invalidate() { r.fresh = false }

func (r *generationRetirer) inventory(ctx context.Context) ([]nativePinMount, error) {
	if r.fresh {
		return r.cached, nil
	}
	mounts, err := r.mounts(ctx)
	if err != nil {
		return nil, err
	}
	r.cached, r.fresh = mounts, true
	return mounts, nil
}

func (r *generationRetirer) run(ctx context.Context) {
	// Step 1: a start cut before step 4 left retired/.
	r.removeUnit(ctx, r.root, r.rootPath, retiredFolder, "")
	if ctx.Err() != nil {
		return
	}
	names, err := listDirectoryAt(r.root, "generations")
	if err != nil {
		r.warn("old generations were not cleaned: list generations: " + err.Error())
		return
	}
	listed := map[string]bool{}
	for _, name := range names {
		listed[name] = true
	}
	if r.namespace != nil {
		if !r.namespace.open(ctx) {
			// Without the namespace lock nothing tells whether an old
			// generation still has entries there: none is moved.
			r.removeUnit(ctx, r.root, r.rootPath, retiredFolder, "")
			return
		}
		defer r.namespace.close()
	}
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		if name == r.selected.Generation {
			continue
		}
		r.retireGeneration(ctx, name)
	}
	if r.namespace != nil && ctx.Err() == nil {
		r.namespace.removeOrphans(ctx, listed)
	}
	if ctx.Err() != nil {
		return
	}
	// Step 4: nothing stays in retired/ between starts.
	r.removeUnit(ctx, r.root, r.rootPath, retiredFolder, "")
}

// retireGeneration cleans one old entry of generations/ and moves it into
// retired/, in the plan's order: the settle of an old pin, the detach of every
// mount at or below the generation folder and its pin folder, the checks
// (they only decide whether a warning is printed), the chain of namespace
// deletes, and then the rename.
func (r *generationRetirer) retireGeneration(ctx context.Context, name string) {
	member := "generations/" + name
	record, recordErr := r.readRecord(name)
	namespace := r.namespace != nil && reservationGeneration(name)
	var ns namespaceEntries
	if namespace {
		var ok bool
		if ns, ok = r.namespace.settle(ctx, name, record); !ok {
			return
		}
	}
	if ctx.Err() != nil || !r.detachUnder(ctx, r.root, r.rootPath, member) {
		return
	}
	if namespace && ns.any() && !r.detachUnder(ctx, r.namespace.incarnation(), r.namespace.folder, "pins/"+name) {
		return
	}
	judgement := recordErr
	if judgement == nil {
		judgement = r.classify(ctx, name)
	}
	if ctx.Err() != nil {
		return
	}
	if judgement != nil {
		r.warn(retirementFinding(judgement) + "; it is deleted")
	}
	if namespace && ns.any() {
		if left := r.namespace.finish(ctx, name, record, ns); left {
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	if err := r.moveToRetired(name); err != nil {
		r.warn(err.Error())
	}
}

// retirementFinding renders what a check found for a warning. A runtime
// folder refusal is shown without its "left in place" tail: here the entry
// is cleaned.
func retirementFinding(err error) string {
	var refusal *RuntimeFolderRefusal
	if !errors.As(err, &refusal) {
		return err.Error()
	}
	text := "runtime folder entry " + strconv.Quote(refusal.Member) + " " + refusal.Reason
	if refusal.Cause != nil {
		text += " (" + strconv.Quote(refusal.Cause.Error()) + ")"
	}
	return text
}

// readRecord reads one old generation's record with the checks removal uses.
// A missing record is no error: that is a cut preparation, which classify
// judges.
func (r *generationRetirer) readRecord(name string) (*RuntimeRecord, error) {
	member := "generations/" + name
	if !reservationGeneration(name) {
		return nil, runtimeFolderRefusal(member, "is not a generation yoloctl writes")
	}
	directory, err := openDirectoryBeneath(r.root, member)
	if err != nil {
		return nil, runtimeFolderRefusalCause(member, "cannot be opened as a generation folder", err)
	}
	defer func() { _ = directory.Close() }()
	raw, err := runtimeReadAt(directory, "record.json", r.owners.rootUID, r.owners.rootGID, 1<<20)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, runtimeFolderRefusalCause(member+"/record.json", "cannot be read as this generation's record", err)
	}
	decoded, err := decodeRuntimeRecord(raw, r.release, r.selected.Launch.HelperLaunch())
	if err != nil {
		return nil, runtimeFolderRefusalCause(member+"/record.json", "is not a valid record for this box", err)
	}
	if decoded.Generation != name || generationOrigin(decoded) != generationOrigin(r.selected) || decoded.Launch.UID != r.selected.Launch.UID || decoded.Launch.GID != r.selected.Launch.GID || decoded.Launch.UnconfinedNetwork != r.selected.Launch.UnconfinedNetwork {
		return nil, runtimeFolderRefusal(member+"/record.json", "belongs to another origin or launch intent")
	}
	return &decoded, nil
}

// classify is removal's walk of one generation folder and its classifier: a
// published generation holds no preparation leftovers, a recordless one is
// an exact cut preparation.
func (r *generationRetirer) classify(ctx context.Context, name string) error {
	member := "generations/" + name
	directory, err := openDirectoryBeneath(r.root, member)
	if err != nil {
		return runtimeFolderRefusalCause(member, "cannot be opened as a generation folder", err)
	}
	defer func() { _ = directory.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(int(directory.Fd()), &st); err != nil {
		return runtimeFolderRefusalCause(member, "cannot be read", err)
	}
	budget := containerGenerationBudget
	node, err := inventoryReservationView(ctx, directory, member, st.Dev, r.owners, &budget, reservationView{container: true})
	if err != nil {
		return err
	}
	defer node.close()
	return classifyGeneration(member, node, r.owners)
}

// moveToRetired is step 3: one rename of generations/<name> to retired/<name>.
func (r *generationRetirer) moveToRetired(name string) error {
	if err := unix.Mkdirat(int(r.root.Fd()), retiredFolder, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("generation %s was not retired: mkdir %s: %w", strconv.Quote(name), path.Join(r.rootPath, retiredFolder), err)
	}
	generations, err := openDirectoryBeneath(r.root, "generations")
	if err != nil {
		return fmt.Errorf("generation %s was not retired: open %s: %w", strconv.Quote(name), path.Join(r.rootPath, "generations"), err)
	}
	defer func() { _ = generations.Close() }()
	retired, err := openDirectoryBeneath(r.root, retiredFolder)
	if err != nil {
		return fmt.Errorf("generation %s was not retired: open %s: %w", strconv.Quote(name), path.Join(r.rootPath, retiredFolder), err)
	}
	defer func() { _ = retired.Close() }()
	if err := unix.Renameat2(int(generations.Fd()), name, int(retired.Fd()), name, unix.RENAME_NOREPLACE); err != nil {
		return fmt.Errorf("generation %s was not retired: rename %s: %w", strconv.Quote(name), path.Join(r.rootPath, "generations", name), err)
	}
	return nil
}

// removeUnit deletes base/<member> whole after detaching every mount at or
// below it. A missing member is nothing to do. note, when set, is a warning
// printed when the member exists.
func (r *generationRetirer) removeUnit(ctx context.Context, base *os.File, basePath, member, note string) bool {
	var st unix.Stat_t
	if err := unix.Fstatat(int(base.Fd()), member, &st, unix.AT_SYMLINK_NOFOLLOW); errors.Is(err, unix.ENOENT) {
		return true
	} else if err != nil {
		r.failure(fmt.Sprintf("stat %s: %v", path.Join(basePath, member), err))
		return false
	}
	if note != "" {
		r.warn(note)
	}
	if !r.detachUnder(ctx, base, basePath, member) {
		return false
	}
	if err := removeTreeAt(ctx, base, basePath, member); err != nil {
		if ctx.Err() == nil {
			r.failure(err.Error())
		}
		return false
	}
	return true
}

// detachUnder detaches every mount at or below base/<member>, deepest first,
// each named in one warning, and reads the inventory again until none is
// left. Stacked mounts on one point go one per round. A round in which
// every detach found its mount already gone is followed by a fresh read;
// only a second such round in a row leaves the unit in place.
func (r *generationRetirer) detachUnder(ctx context.Context, base *os.File, basePath, member string) bool {
	unit := path.Join(basePath, member)
	idle := false
	for {
		if ctx.Err() != nil {
			return false
		}
		mounts, err := r.inventory(ctx)
		if err != nil {
			if ctx.Err() == nil {
				r.failure(fmt.Sprintf("%s was left in place: read the mount inventory: %v", unit, err))
			}
			return false
		}
		found := map[uint64]bool{}
		var points []nativePinMount
		for _, m := range mounts {
			if m.point == unit || strings.HasPrefix(m.point, unit+"/") {
				found[m.id] = true
				points = append(points, m)
			}
		}
		if len(points) == 0 {
			return true
		}
		// Deepest first; on one point the inventory's later entry is on top.
		slices.SortStableFunc(points, func(a, b nativePinMount) int {
			return strings.Count(b.point, "/") - strings.Count(a.point, "/")
		})
		progress := false
		for _, m := range points {
			if r.warned == nil {
				r.warned = map[uint64]bool{}
			}
			if !r.warned[m.id] {
				r.warned[m.id] = true
				r.warn(fmt.Sprintf("a %s mount of %s is at %s; it is detached", m.filesystem, strconv.Quote(m.source), strconv.Quote(m.point)))
			}
			err := r.detach(base, basePath, m.point, found)
			r.invalidate()
			switch {
			case err == nil:
				progress = true
			case errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOENT):
				// Already gone; the next read settles it.
			default:
				r.failure(fmt.Sprintf("%s was left in place: %v", unit, err))
				return false
			}
		}
		if !progress {
			if idle {
				r.failure(fmt.Sprintf("%s was left in place: a mount below it could not be detached", unit))
				return false
			}
			idle = true
			continue
		}
		idle = false
	}
}

// detachMountAt makes the mount at point private with its submounts, so the
// unmount does not reach a shared copy outside the unit, and detaches it. The
// point is opened beneath base without following a link, and the calls go
// through that descriptor: only a mount the inventory showed below the unit
// is touched.
func detachMountAt(base *os.File, basePath, point string, found map[uint64]bool) error {
	relative, err := filepath.Rel(basePath, point)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, "../") {
		return fmt.Errorf("mount %s is outside %s", strconv.Quote(point), basePath)
	}
	fd, err := unix.Openat2(int(base.Fd()), relative, &unix.OpenHow{Flags: unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return fmt.Errorf("open %s: %w", point, err)
	}
	defer func() { _ = unix.Close(fd) }()
	var sx unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID|unix.STATX_TYPE, &sx); err != nil {
		return fmt.Errorf("statx %s: %w", point, err)
	}
	if sx.Mode&unix.S_IFMT == unix.S_IFLNK || sx.Mask&unix.STATX_MNT_ID == 0 || !found[sx.Mnt_id] {
		// Not a mount the inventory listed below the unit: already gone.
		return unix.EINVAL
	}
	target := fmt.Sprintf("/proc/thread-self/fd/%d", fd)
	if err := unix.Mount("", target, "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("mount MS_PRIVATE %s: %w", point, err)
	}
	if err := unix.Unmount(target, unix.MNT_DETACH); err != nil {
		if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOENT) {
			return err
		}
		return fmt.Errorf("umount2 MNT_DETACH %s: %w", point, err)
	}
	return nil
}

// removeTreeAt deletes base/<member> and everything below it through
// descriptors, never through a link and never into another mount. It goes on
// past a failed delete and returns the first failure with its call and path.
func removeTreeAt(ctx context.Context, base *os.File, basePath, member string) error {
	var first error
	note := func(call, at string, err error) {
		if first == nil {
			first = fmt.Errorf("%s %s: %w", call, at, err)
		}
	}
	var remove func(parent int, name, at string)
	remove = func(parent int, name, at string) {
		if ctx.Err() != nil {
			note("remove", at, ctx.Err())
			return
		}
		var st unix.Stat_t
		if err := unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if !errors.Is(err, unix.ENOENT) {
				note("stat", at, err)
			}
			return
		}
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			if err := unix.Unlinkat(parent, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
				note("unlink", at, err)
			}
			return
		}
		fd, err := unix.Openat2(parent, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
		if err != nil {
			if !errors.Is(err, unix.ENOENT) {
				note("open", at, err)
			}
			return
		}
		directory := os.NewFile(uintptr(fd), at)
		names, err := directory.Readdirnames(-1)
		if err != nil {
			note("getdents", at, err)
		}
		for _, child := range names {
			remove(fd, child, at+"/"+child)
		}
		_ = directory.Close()
		if err := unix.Unlinkat(parent, name, unix.AT_REMOVEDIR); err != nil && !errors.Is(err, unix.ENOENT) {
			note("rmdir", at, err)
		}
	}
	remove(int(base.Fd()), member, path.Join(basePath, member))
	return first
}

// listDirectoryAt returns every name of base/<member>, read to the end.
func listDirectoryAt(base *os.File, member string) ([]string, error) {
	directory, err := openDirectoryBeneath(base, member)
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	names, err := directory.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	return names, nil
}

func openDirectoryBeneath(base *os.File, member string) (*os.File, error) {
	fd, err := unix.Openat2(int(base.Fd()), member, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), member), nil
}

// namespaceRetirer cleans the namespace entries of an unconfined box's old
// generations under the incarnation's namespace lock.
type namespaceRetirer struct {
	retirer *generationRetirer
	kernel  *kernelInfrastructure
	control string
	hooks   nativePinStopHooks
	lock    *namespacePinLock
	folder  string // namespace-pins/<incarnation>, for the mount inventory
	absent  bool   // the box has no namespace folder
	// judge and settleOld are the existing readers and the stop entry; tests
	// replace them.
	judge     func(context.Context, RuntimeRecord) error
	settleOld func(context.Context, RuntimeRecord) error
}

func (n *namespaceRetirer) open(ctx context.Context) bool {
	r := n.retirer
	incarnation := r.selected.Launch.Binding.Incarnation
	n.folder = filepath.Join(n.control, "namespace-pins", incarnation)
	if n.lock != nil {
		return true
	}
	control, err := openNativeGenerationDirectory(n.control)
	if err != nil {
		r.warn("old generations were not cleaned: open the runtime control folder: " + err.Error())
		return false
	}
	defer func() { _ = control.Close() }()
	n.lock, err = lockExistingNamespacePinsAt(ctx, control, incarnation, 0, 0)
	if err != nil && ctx.Err() == nil && n.repairRoots(ctx, control, incarnation) {
		// origins/ or pins/ was not a folder and is gone: the lock is taken
		// again and recreates both, as activation does. A missing origins/
		// beside a pins/ that is not a folder (a repair cut between its two
		// deletes) is repaired too; with no incarnation folder, nothing is.
		n.lock, err = lockNamespacePinsAt(ctx, control, incarnation, 0, 0)
	}
	if errors.Is(err, unix.ENOENT) {
		n.absent = true
		return true
	}
	if err != nil {
		if ctx.Err() == nil {
			r.warn("old generations were not cleaned: take the namespace lock " + n.folder + ": " + err.Error())
		}
		return false
	}
	// A no-init/ that is not a folder holds no marker: it goes, and the
	// markers' absence is read as usual.
	n.removeNonFolder(n.incarnation(), n.folder, noInitializationDirectory)
	if n.judge == nil {
		n.judge = n.judgeExisting
	}
	if n.settleOld == nil {
		n.settleOld = n.settleExisting
	}
	return true
}

func (n *namespaceRetirer) close() {
	if n.lock != nil {
		_ = n.lock.Close()
		n.lock = nil
	}
}

// repairRoots deletes an origins/ or pins/ of the incarnation that is not
// a folder, each with one warning, under the incarnation's lock. It reports
// whether one went.
func (n *namespaceRetirer) repairRoots(ctx context.Context, control *os.File, incarnation string) bool {
	pins, err := openDirectoryBeneath(control, "namespace-pins")
	if err != nil {
		return false
	}
	defer func() { _ = pins.Close() }()
	folder, err := openDirectoryBeneath(pins, incarnation)
	if err != nil {
		return false
	}
	defer func() { _ = folder.Close() }()
	lock, err := unix.Openat(int(folder.Fd()), ".lock", unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(lock) }()
	for {
		err := unix.Flock(lock, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return false
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
	repaired := false
	for _, name := range []string{"origins", "pins"} {
		if n.removeNonFolder(folder, n.folder, name) {
			repaired = true
		}
	}
	return repaired
}

// removeNonFolder deletes parent/name when it exists and is not a folder,
// with one warning, and reports whether it went.
func (n *namespaceRetirer) removeNonFolder(parent *os.File, parentPath, name string) bool {
	var st unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil || st.Mode&unix.S_IFMT == unix.S_IFDIR {
		return false
	}
	at := path.Join(parentPath, name)
	if err := unix.Unlinkat(int(parent.Fd()), name, 0); err != nil {
		n.retirer.warn(fmt.Sprintf("%s is not a folder and could not be deleted: unlink: %v", at, err))
		return false
	}
	n.retirer.warn(fmt.Sprintf("%s was not a folder; it is deleted", at))
	return true
}

func (n *namespaceRetirer) origins() *os.File { return n.lock.directories[3].file }
func (n *namespaceRetirer) pins() *os.File    { return n.lock.directories[4].file }
func (n *namespaceRetirer) incarnation() *os.File {
	return n.lock.directories[2].file
}

func existsAt(parent *os.File, name string) (bool, error) {
	var st unix.Stat_t
	err := unix.Fstatat(int(parent.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	return err == nil, err
}

// entries reports which namespace entries carry generation g's name.
func (n *namespaceRetirer) entries(g string) (origin, pin, marker bool, err error) {
	origin, err = existsAt(n.origins(), g+".json")
	if err != nil {
		return
	}
	pin, err = existsAt(n.pins(), g)
	if err != nil {
		return
	}
	marker, err = existsAt(n.incarnation(), noInitializationDirectory+"/"+g+".json")
	return
}

// namespaceEntries records which namespace entries carry a generation's name.
type namespaceEntries struct {
	origin, pin, marker bool
	warned              bool // a warning about them was already printed
}

func (e namespaceEntries) any() bool { return e.origin || e.pin || e.marker }

// settle is the first step for generation g's namespace entries: a pin of
// this boot without its retired marker is settled by the stop entry, which
// retires its policy and unmounts it. If the settle fails, the entries are
// cleaned all the same. ok is false when the cleanup cannot go on for g.
func (n *namespaceRetirer) settle(ctx context.Context, g string, record *RuntimeRecord) (e namespaceEntries, ok bool) {
	if n.absent {
		return e, true
	}
	r := n.retirer
	var err error
	if e.origin, e.pin, e.marker, err = n.entries(g); err != nil {
		r.warn(fmt.Sprintf("generation %s was not retired: stat its namespace entries in %s: %v", g, n.folder, err))
		return e, false
	}
	if !e.any() {
		return e, true
	}
	if record == nil {
		r.warn(fmt.Sprintf("namespace entries of generation %s in %s have no readable record; they are deleted", g, n.folder))
		e.warned = true
		return e, true
	}
	if e.pin && !e.marker && n.ownedUnretiredPin(g) {
		err := n.settleOld(ctx, *record)
		r.invalidate()
		if ctx.Err() != nil {
			return e, false
		}
		if err != nil {
			r.warn(fmt.Sprintf("the namespace of generation %s could not be settled (%v); its files are deleted", g, err))
			e.warned = true
		}
	}
	return e, true
}

// finish runs the checks for generation g's entries, unless a warning was
// already printed for them, and then the chain of deletes. It reports whether
// any entry is left, so that the generation is not moved.
func (n *namespaceRetirer) finish(ctx context.Context, g string, record *RuntimeRecord, e namespaceEntries) (left bool) {
	r := n.retirer
	if !e.warned && record != nil {
		if err := n.judge(ctx, *record); err != nil {
			if ctx.Err() != nil {
				return true
			}
			r.warn(fmt.Sprintf("namespace entries of generation %s in %s: %s; they are deleted", g, n.folder, retirementFinding(err)))
		}
	}
	n.removeChain(ctx, g)
	origin, pin, marker, err := n.entries(g)
	return err != nil || origin || pin || marker
}

// ownedUnretiredPin is a pin folder with a state record and without its
// retired marker: the fifth row, settled by the stop entry first.
func (n *namespaceRetirer) ownedUnretiredPin(g string) bool {
	state, err := existsAt(n.pins(), g+"/state.json")
	if err != nil || !state {
		return false
	}
	retired, err := existsAt(n.pins(), g+"/retired.json")
	return err == nil && !retired
}

// removeChain deletes generation g's entries in the chain's order: retired
// marker, state record, origin, placeholder, pin folder (whole, with anything
// else it holds), then the no-initialization marker. No flush.
func (n *namespaceRetirer) removeChain(ctx context.Context, g string) {
	r := n.retirer
	unlink := func(parent *os.File, parentPath, name string) bool {
		if err := unix.Unlinkat(int(parent.Fd()), name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			r.warn(fmt.Sprintf("unlink %s: %v", path.Join(parentPath, name), err))
			return false
		}
		return true
	}
	pins := path.Join(n.folder, "pins")
	// The pin folder is opened beneath pins/ without following a link, and
	// its names are unlinked one by one through it. When it is missing or
	// is not a folder, its names are skipped and the whole delete below
	// takes what is there.
	pin, err := openDirectoryBeneath(n.pins(), g)
	if err != nil {
		pin = nil
	}
	defer func() {
		if pin != nil {
			_ = pin.Close()
		}
	}()
	if pin != nil {
		for _, name := range []string{"retired.json", "state.json"} {
			if !unlink(pin, path.Join(pins, g), name) {
				return
			}
		}
	}
	if !unlink(n.origins(), path.Join(n.folder, "origins"), g+".json") {
		return
	}
	if pin != nil && !unlink(pin, path.Join(pins, g), "namespace") {
		return
	}
	if !r.removeUnit(ctx, n.pins(), pins, g, "") {
		return
	}
	markers, err := openDirectoryBeneath(n.incarnation(), noInitializationDirectory)
	if err != nil {
		if !errors.Is(err, unix.ENOENT) {
			r.warn(fmt.Sprintf("open %s: %v", path.Join(n.folder, noInitializationDirectory), err))
		}
		return
	}
	unlink(markers, path.Join(n.folder, noInitializationDirectory), g+".json")
	_ = markers.Close()
}

// removeOrphans deletes every entry of origins/, pins/ and no-init/ whose
// generation is not in generations/ (one warning each), and the writers'
// temporary files there (no warning). The selected generation is listed, so
// its entries are never touched.
func (n *namespaceRetirer) removeOrphans(ctx context.Context, listed map[string]bool) {
	if n.absent {
		return
	}
	r := n.retirer
	for _, folder := range []string{"origins", "pins", noInitializationDirectory} {
		names, err := listDirectoryAt(n.incarnation(), folder)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			r.warn(fmt.Sprintf("list %s: %v", path.Join(n.folder, folder), err))
			continue
		}
		base, err := openDirectoryBeneath(n.incarnation(), folder)
		if err != nil {
			r.warn(fmt.Sprintf("open %s: %v", path.Join(n.folder, folder), err))
			continue
		}
		basePath := path.Join(n.folder, folder)
		for _, name := range names {
			if ctx.Err() != nil {
				_ = base.Close()
				return
			}
			generation := name
			if folder != "pins" {
				if pinWriterTemporary(name) {
					r.removeUnit(ctx, base, basePath, name, "")
					continue
				}
				generation = strings.TrimSuffix(name, ".json")
				if generation+".json" != name {
					generation = ""
				}
			}
			if generation != "" && listed[generation] {
				continue
			}
			r.removeUnit(ctx, base, basePath, name, fmt.Sprintf("%s belongs to no generation; it is deleted", strconv.Quote(path.Join(basePath, name))))
		}
		_ = base.Close()
	}
}

// judgeExisting runs the readers stop and removal use for one recorded
// generation, in stop's order. It only decides whether a warning is printed.
func (n *namespaceRetirer) judgeExisting(ctx context.Context, record RuntimeRecord) error {
	cid := n.retirer.cid
	noinit, found, err := readNoInitializationAt(n.lock, record, cid)
	if err != nil {
		return err
	}
	if found {
		_ = noinit.Close()
		return verifyNoInitializationEntries(n.lock, record)
	}
	abandoned, found, err := observeAbandonedReservation(ctx, n.lock, record, cid, n.kernel.bootID)
	if err != nil {
		return err
	}
	if found {
		_ = abandoned.Close()
		return verifyAbandonedReservationKernel(ctx, n.kernel, n.lock, record)
	}
	files, err := selectNamespaceRemovalFiles(ctx, n.kernel, n.lock, record, cid)
	if err != nil {
		return err
	}
	defer func() { _ = files.Close() }()
	if err := verifyNamespaceRemovalMapping(ctx, n.kernel, files, nil); err != nil {
		return err
	}
	_, err = inventoryNamespaceBookkeeping(files)
	return err
}

// settleExisting is the start's stop entry for an old pin of this boot
// without its marker: it retires the namespace's policy, unmounts the pin
// and its folder and writes the marker, under the lock this cleanup holds.
func (n *namespaceRetirer) settleExisting(ctx context.Context, record RuntimeRecord) error {
	if n.hooks.owner == nil || n.hooks.stop == nil || n.hooks.inactive == nil {
		return errors.New("the start supplied no stop entry")
	}
	raw, _, err := readPinFileAt(int(n.origins().Fd()), record.Generation+".json", 0, 0, 4<<20)
	if err != nil {
		return err
	}
	origin, err := decodeNamespacePinOrigin(raw, record, n.retirer.cid)
	if err != nil {
		return err
	}
	if relation, err := origin.Record.Scope.classifyBoot(n.kernel.bootID); err != nil || relation != pinSameBoot {
		// A pin of an earlier boot is stale: nothing to settle.
		return err
	}
	progress, err := stopOwnedNativeNamespace(ctx, n.kernel, n.lock, record, n.retirer.cid, n.hooks)
	if err != nil {
		return err
	}
	if !progress.completed {
		return errors.New("the namespace retirement did not complete")
	}
	return nil
}
