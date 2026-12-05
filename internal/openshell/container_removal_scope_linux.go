package openshell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"golang.org/x/sys/unix"
)

// nativeRemovalReadScope composes actual native identity, persistent kernel
// infrastructure, immutable runtime ownership and complete namespace records.
// It still supplies NO Stop/rm/table/deletion ACK or automatic recovery. The
// admitted adapter must provide independent current storage/fixed-CID/process
// proof and separately acknowledged holder/forward prefix before effects.
// All use stays inside withNativeKernelInfrastructure's locked-thread callback.
type nativeRemovalReadScope struct {
	kernel          *kernelInfrastructure // borrowed; outer kernel callback owns close
	control         *os.File
	controlIdentity pinFileIdentity
	containers      *os.File
	// Borrowed from the lexical read callback's ORIGINAL open. That callback
	// alone closes/clears it; close() must never close this alias a second time.
	originalReadRoot   *os.File
	containersIdentity pinFileIdentity
	ownership          *nativeContainerOwnership
	lock               *namespacePinLock
	namespaces         *namespaceGenerationInventory
	selected           RuntimeRecord
	release            QualifiedRelease
	cid                string
	verifyOwned        func(context.Context) error
	closed             bool
}

func (s *nativeRemovalReadScope) close() error {
	if s == nil {
		return nil
	}
	s.closed = true
	if s.namespaces != nil {
		s.namespaces.Close()
		s.namespaces = nil
	}
	var err error
	if s.lock != nil {
		err = errors.Join(err, s.lock.Close())
		s.lock = nil
	}
	if s.ownership != nil {
		s.ownership.Close()
		s.ownership = nil
	}
	if s.containers != nil {
		err = errors.Join(err, s.containers.Close())
		s.containers = nil
	}
	if s.control != nil {
		err = errors.Join(err, s.control.Close())
		s.control = nil
	}
	s.kernel = nil
	s.verifyOwned = nil
	return err
}
func withNativeRemovalReadScope(ctx context.Context, selected RuntimeRecord, release QualifiedRelease, cid string, verifyOwned func(context.Context) error, use func(*nativeRemovalReadScope) error) error {
	if !spaceenv.Native() || os.Geteuid() != 0 || os.Getegid() != 0 || os.Getpid() == 1 || verifyOwned == nil || use == nil || !lowerHex(cid, 32) {
		return errors.New("native removal scope requires admitted VM-root ownership callbacks and full CID")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := nativeGenerationIdentity(selected, release); err != nil {
		return err
	}
	if err := verifyOwned(ctx); err != nil {
		return err
	}
	return withNativeKernelInfrastructure(ctx, func(kernel *kernelInfrastructure) (err error) {
		s := &nativeRemovalReadScope{kernel: kernel, selected: cloneRuntimeRecord(selected), release: release, cid: cid, verifyOwned: verifyOwned}
		defer func() { err = errors.Join(err, s.close()) }()
		path, err := layout.OpenShellControlDir()
		if err != nil {
			return err
		}
		s.control, err = openNativeGenerationDirectory(path)
		if err != nil {
			return err
		}
		s.controlIdentity, err = pinIdentity(int(s.control.Fd()), 0, 0, true)
		if err != nil {
			return err
		}
		s.containers, s.containersIdentity, err = openPinDirectory(int(s.control.Fd()), "containers", false, 0, 0)
		if err != nil {
			return err
		}
		if s.containersIdentity.device != s.controlIdentity.device || s.containersIdentity.mount != s.controlIdentity.mount {
			return errors.New("native containers parent is outside original control filesystem")
		}
		root, err := openNativeGenerationDirectory(filepath.Join(path, "containers", selected.Launch.Binding.Incarnation))
		if err != nil {
			return err
		}
		s.originalReadRoot = root
		defer func() { _ = root.Close(); s.originalReadRoot = nil }()
		// A start cut before its last step can leave retired/, which the
		// inventory below does not admit: it goes first, mounts detached.
		retired := &generationRetirer{
			mounts: func(c context.Context) ([]nativePinMount, error) { return readNativePinMountInventory(c, kernel) },
			detach: detachMountAt,
			warn:   func(text string) { nativeRetirementWarning(selected.Launch.Binding.Box, text) },
		}
		retired.removeUnit(ctx, root, filepath.Join(path, "containers", selected.Launch.Binding.Incarnation), retiredFolder, "")
		if err := ctx.Err(); err != nil {
			return err
		}
		owners := runtimeOwners{0, 0, int(selected.Launch.UID), int(selected.Launch.GID), int(SupervisorUID), int(SupervisorGID)}
		s.ownership, err = captureNativeContainerOwnershipAt(ctx, root, selected, release, owners)
		if err != nil {
			return err
		}
		identity := s.ownership.view.identity
		if identity.device != s.controlIdentity.device || identity.mount != s.controlIdentity.mount {
			return errors.New("native runtime ownership is outside its original control filesystem")
		}
		if selected.Launch.UnconfinedNetwork {
			s.lock, err = lockExistingNamespacePinsAt(ctx, s.control, selected.Launch.Binding.Incarnation, 0, 0)
			if err != nil {
				return err
			}
			s.namespaces, err = snapshotNativeNamespaceGenerations(ctx, s.kernel, s.lock, s.ownership.records(), cid)
			if err != nil {
				return err
			}
		} else if err := verifyConfinedNamespaceAbsence(s.control, s.controlIdentity, selected.Launch.Binding.Incarnation); err != nil {
			return err
		}
		if err := s.check(ctx); err != nil {
			return err
		}
		return use(s)
	})
}

// Repeated independently of namespace state transitions. This does not adopt
// new namespace inventory or grant any ACK/deletion authority.
func (s *nativeRemovalReadScope) checkRuntime(ctx context.Context) error {
	if s == nil {
		return errors.New("native removal read scope is closed/incomplete")
	}
	return s.checkInfrastructure(ctx, s.verifyOwned)
}

// The admitted caller supplies current storage plus the appropriate actor
// predicate: selected existing CID before removal, authoritative remaining
// consumers afterward. This read never creates/replaces a Stop/rm ACK. A
// post-removal caller must separately hold the distinct original Remove token.
func (s *nativeRemovalReadScope) checkInfrastructure(ctx context.Context, verifyCurrent func(context.Context) error) error {
	if err := s.checkKernelStorage(ctx, verifyCurrent); err != nil {
		return err
	}
	return s.ownership.check(ctx, s.release)
}

// Partial private cleanup cannot re-read already removed immutable records.
// Keep current admission/storage/actor, kernel, canonical control/parent and
// complete mount proofs independent of the expected remaining private tree.
func (s *nativeRemovalReadScope) checkKernelStorage(ctx context.Context, verifyCurrent func(context.Context) error) error {
	if s == nil || s.closed || s.kernel == nil || s.control == nil || s.containers == nil || s.ownership == nil || s.ownership.view == nil || verifyCurrent == nil {
		return errors.New("native removal read scope lacks original infrastructure/current verifier")
	}
	if err := s.kernel.revalidate(ctx); err != nil {
		return err
	}
	if err := verifyCurrent(ctx); err != nil {
		return err
	}
	current, err := openNativeGenerationDirectory(s.control.Name())
	if err != nil {
		return err
	}
	defer func() { _ = current.Close() }()
	id, err := pinIdentity(int(current.Fd()), 0, 0, true)
	if err != nil {
		return err
	}
	if id != s.controlIdentity {
		return errors.New("native removal control mapping changed")
	}
	parent, parentID, err := openPinDirectory(int(current.Fd()), "containers", false, 0, 0)
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	retainedID, err := pinIdentity(int(s.containers.Fd()), 0, 0, true)
	if err != nil {
		return err
	}
	if parentID != s.containersIdentity || retainedID != parentID {
		return errors.New("native removal containers parent changed")
	}
	// The pre-Stop view skips volatile files, so use the COMPLETE current
	// infrastructure mount inventory independently. The same unprojected native
	// ext4 condition as no-init applies to this entire private runtime path;
	// this observation supplies neither namespace completion nor an ACK.
	mounts, err := readNativePinMountInventory(ctx, s.kernel)
	if err != nil {
		return err
	}
	if err := validateNoInitializationMounts(mounts, s.ownership.view.root.Name(), s.ownership.view.identity); err != nil {
		return fmt.Errorf("native private runtime mount inventory: %w", err)
	}
	return nil
}

func (s *nativeRemovalReadScope) check(ctx context.Context) error {
	if err := s.checkRuntime(ctx); err != nil {
		return err
	}

	if s.selected.Launch.UnconfinedNetwork {
		if s.lock == nil || s.namespaces == nil {
			return errors.New("unconfined removal scope lacks complete namespace inventory")
		}
		if err := s.lock.check(); err != nil {
			return err
		}
		if s.lock.directories[0].identity != s.controlIdentity {
			return errors.New("namespace inventory has another native control root")
		}
		return s.namespaces.check(ctx)
	}
	if s.lock != nil || s.namespaces != nil {
		return errors.New("confined runtime acquired unexpected namespace cleanup scope")
	}
	return verifyConfinedNamespaceAbsence(s.control, s.controlIdentity, s.selected.Launch.Binding.Incarnation)
}

// Absence is a current precondition only, never completion of any old command.
// Confined generations do not own this native unmediated-network ledger. An
// existing same-incarnation ledger is incompatible, even if it looks retired.
func verifyConfinedNamespaceAbsence(control *os.File, native pinFileIdentity, incarnation string) error {
	return verifyConfinedNamespaceAbsenceAt(control, native, incarnation, 0, 0)
}

// Current-user ownership parameters are project filesystem fixtures only.
func verifyConfinedNamespaceAbsenceAt(control *os.File, native pinFileIdentity, incarnation string, uid, gid int) error {
	if control == nil || !lowerHex(incarnation, 16) || native.device == 0 || native.inode == 0 || native.mount == 0 {
		return errors.New("confined namespace check lacks original control/identity")
	}
	observed, err := pinIdentity(int(control.Fd()), uid, gid, true)
	if err != nil {
		return err
	}
	if observed != native {
		return errors.New("confined namespace check changed original control identity")
	}
	parent, id, err := openPinDirectory(int(control.Fd()), "namespace-pins", false, uid, gid)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	if id.device != native.device || id.mount != native.mount {
		return errors.New("namespace collection is outside native control filesystem")
	}
	var st unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), incarnation, &st, unix.AT_SYMLINK_NOFOLLOW); errors.Is(err, unix.ENOENT) {
		return nil
	} else if err != nil {
		return err
	}
	return errors.New("confined native incarnation has unexpected unmediated namespace bookkeeping")
}

// NativeIncarnationReferences is what the containers of the space reference:
// their incarnation labels and their bind sources, from two complete reads of
// every container, running, stopped or unlabelled, that showed the same
// containers. A folder either names is protected.
// The field names are unique on purpose: a field name shared with a type the
// VM init links ("Labels") would change the order of its type data.
type NativeIncarnationReferences struct {
	LabelledIncarnations []string
	BindSources          []string
}

// nativeSweepWarning reports one thing the sweep found or could not do.
func nativeSweepWarning(text string) {
	slog.Warn(text, slog.String("actor", "box"), slog.String("executor", "openshell"))
}

// SweepUnreferencedIncarnations deletes every box folder under the space's
// runtime folder (containers/<incarnation> and namespace-pins/<incarnation>)
// that no container references, whatever its origin says: only yoloctl
// writes there, and the caller holds the space's exclusive operation lock,
// which every command that creates a box's container takes. Each one gets a
// warning, its mounts are detached, and it is deleted: the namespace folder
// first, then the runtime folder with origin.json last. A source that cannot
// be compared skips the whole sweep with one warning. It returns only the
// caller's cancellation.
func SweepUnreferencedIncarnations(ctx context.Context, refs NativeIncarnationReferences) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := withNativeKernelInfrastructure(ctx, func(kernel *kernelInfrastructure) error {
		control, err := layout.OpenShellControlDir()
		if err != nil {
			return err
		}
		root, err := openNativeGenerationDirectory(control)
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()
		s := &incarnationSweep{
			control: root, controlPath: control,
			mounts: func(c context.Context) ([]nativePinMount, error) { return readNativePinMountInventory(c, kernel) },
			detach: detachMountAt, warn: nativeSweepWarning, owner: 0,
		}
		s.run(ctx, refs)
		return nil
	})
	if err != nil && ctx.Err() == nil {
		nativeSweepWarning("the space's unreferenced box folders were not cleaned: " + err.Error())
	}
	return ctx.Err()
}

type incarnationSweep struct {
	control     *os.File
	controlPath string
	mounts      func(context.Context) ([]nativePinMount, error)
	detach      func(base *os.File, basePath, point string, found map[uint64]bool) error
	warn        func(string)
	owner       uint32 // the expected owner of origin.json
}

type fileIdentity struct{ device, inode uint64 }

func identityOf(fd int) (fileIdentity, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fileIdentity{}, err
	}
	return fileIdentity{st.Dev, st.Ino}, nil
}

// sourceChain is a bind source and every folder above it, by identity, so
// that a source is matched by what it resolves to and not by its text (the
// data disk also has an alias path). A source that does not exist starts at
// its nearest existing folder: it cannot contain a folder that exists.
func sourceChain(source string) (chain []fileIdentity, missing bool, err error) {
	if !filepath.IsAbs(source) {
		return nil, false, fmt.Errorf("bind source %s is not absolute", strconv.Quote(source))
	}
	at := filepath.Clean(source)
	fd := -1
	for {
		fd, err = unix.Open(at, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err == nil {
			break
		}
		// ENOTDIR: a name on the way is a file, so the source does not
		// exist either.
		if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENOTDIR) || at == "/" {
			return nil, false, fmt.Errorf("open bind source %s: %w", strconv.Quote(source), err)
		}
		missing = true
		at = filepath.Dir(at)
	}
	// A file (or any source that is not a folder) has no "..": its own
	// identity comes first, then the chain of the folder that actually
	// holds it, found through the opened descriptor, so an alias resolves
	// to the real parent.
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, false, fmt.Errorf("stat bind source %s: %w", strconv.Quote(source), err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		chain = append(chain, fileIdentity{st.Dev, st.Ino})
		actual, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
		_ = unix.Close(fd)
		if err != nil || !filepath.IsAbs(actual) {
			return nil, false, fmt.Errorf("find the folder holding bind source %s: %v", strconv.Quote(source), err)
		}
		fd, err = unix.Open(filepath.Dir(actual), unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, false, fmt.Errorf("open the folder holding bind source %s: %w", strconv.Quote(source), err)
		}
	}
	for {
		id, err := identityOf(fd)
		if err != nil {
			_ = unix.Close(fd)
			return nil, false, fmt.Errorf("stat bind source %s: %w", strconv.Quote(source), err)
		}
		if slices.Contains(chain, id) {
			_ = unix.Close(fd)
			return chain, missing, nil
		}
		chain = append(chain, id)
		parent, err := unix.Openat(fd, "..", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		_ = unix.Close(fd)
		if err != nil {
			return nil, false, fmt.Errorf("open a folder above bind source %s: %w", strconv.Quote(source), err)
		}
		fd = parent
	}
}

func (s *incarnationSweep) run(ctx context.Context, refs NativeIncarnationReferences) {
	skip := func(reason string) {
		s.warn("the space's unreferenced box folders were not cleaned: " + reason)
	}
	protected := map[string]bool{}
	for _, label := range refs.LabelledIncarnations {
		protected[label] = true
	}
	// Every incarnation folder and its namespace folder, with its identity.
	type candidate struct {
		hasRuntime, hasNamespace bool
		identities               []fileIdentity // the folders themselves
	}
	candidates := map[string]*candidate{}
	var ancestors []fileIdentity // containers/, namespace-pins/ and above
	for _, collection := range []string{"containers", "namespace-pins"} {
		parent, err := openDirectoryBeneath(s.control, collection)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			skip(fmt.Sprintf("open %s: %v", path.Join(s.controlPath, collection), err))
			return
		}
		chain, _, err := sourceChain(path.Join(s.controlPath, collection))
		if err != nil {
			_ = parent.Close()
			skip(err.Error())
			return
		}
		ancestors = append(ancestors, chain...)
		names, err := parent.Readdirnames(-1)
		if err != nil {
			_ = parent.Close()
			skip(fmt.Sprintf("list %s: %v", path.Join(s.controlPath, collection), err))
			return
		}
		for _, name := range names {
			c := candidates[name]
			if c == nil {
				c = &candidate{}
				candidates[name] = c
			}
			if collection == "containers" {
				c.hasRuntime = true
			} else {
				c.hasNamespace = true
			}
			var st unix.Stat_t
			if err := unix.Fstatat(int(parent.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				_ = parent.Close()
				skip(fmt.Sprintf("stat %s: %v", path.Join(s.controlPath, collection, name), err))
				return
			}
			c.identities = append(c.identities, fileIdentity{st.Dev, st.Ino})
		}
		_ = parent.Close()
	}
	if len(candidates) == 0 {
		return
	}
	for _, source := range refs.BindSources {
		if ctx.Err() != nil {
			return
		}
		chain, missing, err := sourceChain(source)
		if err != nil {
			skip(err.Error())
			return
		}
		for name, c := range candidates {
			for _, id := range c.identities {
				if slices.Contains(chain, id) {
					protected[name] = true // the source is the folder or lies inside it
				}
			}
		}
		if !missing && len(chain) > 0 && slices.Contains(ancestors, chain[0]) {
			// The source contains every box folder.
			for name := range candidates {
				protected[name] = true
			}
		}
	}
	names := make([]string, 0, len(candidates))
	for name := range candidates {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		if protected[name] {
			continue
		}
		c := candidates[name]
		s.announce(name, c.hasRuntime)
		if err := s.removeIncarnation(ctx, name, c.hasRuntime, c.hasNamespace); err != nil && ctx.Err() == nil {
			s.warn(err.Error())
		}
	}
}

// removeIncarnation deletes one box folder whole: its namespace folder
// first, then its runtime folder with origin.json last, so that a cut delete
// finds the origin again. Every mount at or below them is detached first.
// It returns the first call that failed, with its path and error.
func (s *incarnationSweep) removeIncarnation(ctx context.Context, name string, runtime, namespace bool) error {
	var first error
	fail := func(text string) {
		if first == nil {
			first = errors.New(text)
		}
	}
	r := &generationRetirer{mounts: s.mounts, detach: s.detach, warn: s.warn, onFailure: fail}
	runtimePath := path.Join(s.controlPath, "containers", name)
	if namespace {
		// A space where no unconfined box ever ran has no namespace-pins/:
		// there is nothing to delete.
		pins, err := openDirectoryBeneath(s.control, "namespace-pins")
		if err != nil && !errors.Is(err, unix.ENOENT) {
			return fmt.Errorf("open %s: %w", path.Join(s.controlPath, "namespace-pins"), err)
		}
		if err == nil {
			ok := r.removeUnit(ctx, pins, path.Join(s.controlPath, "namespace-pins"), name, "")
			_ = pins.Close()
			if !ok {
				return errors.Join(first, ctx.Err())
			}
		}
	}
	if !runtime {
		return ctx.Err()
	}
	containers, err := openDirectoryBeneath(s.control, "containers")
	if errors.Is(err, unix.ENOENT) {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", path.Join(s.controlPath, "containers"), err)
	}
	defer func() { _ = containers.Close() }()
	if !r.detachUnder(ctx, containers, path.Join(s.controlPath, "containers"), name) {
		return errors.Join(first, ctx.Err())
	}
	folder, err := openDirectoryBeneath(containers, name)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
		// Not a folder (a file or a link): it goes as it is.
		return removeTreeAt(ctx, containers, path.Join(s.controlPath, "containers"), name)
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", runtimePath, err)
	}
	members, err := folder.Readdirnames(-1)
	if err != nil {
		_ = folder.Close()
		return fmt.Errorf("getdents %s: %w", runtimePath, err)
	}
	slices.Sort(members)
	for _, member := range members {
		if member == "origin.json" {
			continue
		}
		if err := removeTreeAt(ctx, folder, runtimePath, member); err != nil {
			fail(err.Error())
		}
	}
	_ = folder.Close()
	if first != nil || ctx.Err() != nil {
		return errors.Join(first, ctx.Err())
	}
	return removeTreeAt(ctx, containers, path.Join(s.controlPath, "containers"), name)
}

// RemoveNativeIncarnationFolders is destroy's plain path: after the engine
// confirmed the container's removal, every mount at or below the box's
// runtime folder and its namespace folder is detached and both are deleted
// whole, origin.json last. The folders are the ones named by the removed
// container's incarnation label. A call that fails is the error.
func RemoveNativeIncarnationFolders(ctx context.Context, incarnation string) error {
	if !lowerHex(incarnation, 16) {
		return errors.New("native folder removal requires the container's incarnation")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return withNativeKernelInfrastructure(ctx, func(kernel *kernelInfrastructure) error {
		control, err := layout.OpenShellControlDir()
		if err != nil {
			return err
		}
		root, err := openNativeGenerationDirectory(control)
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()
		s := &incarnationSweep{
			control: root, controlPath: control,
			mounts: func(c context.Context) ([]nativePinMount, error) { return readNativePinMountInventory(c, kernel) },
			detach: detachMountAt, warn: nativeSweepWarning,
		}
		return s.removeIncarnation(ctx, incarnation, true, true)
	})
}

// announce is the one warning that names an unreferenced folder, with the
// box its origin names when that can be read.
func (s *incarnationSweep) announce(name string, runtime bool) {
	where := strconv.Quote(path.Join(s.controlPath, "containers", name))
	if !runtime {
		where = strconv.Quote(path.Join(s.controlPath, "namespace-pins", name))
	}
	if box := s.originBox(name); box != "" {
		s.warn(fmt.Sprintf("Removing runtime bookkeeping left by an earlier run of box %s (%s).", box, where))
		return
	}
	s.warn(fmt.Sprintf("Removing runtime bookkeeping left by an earlier box (%s).", where))
}

// originBox is the box a folder's origin names, when it can be read.
func (s *incarnationSweep) originBox(name string) string {
	folder, err := openDirectoryBeneath(s.control, path.Join("containers", name))
	if err != nil {
		return ""
	}
	defer func() { _ = folder.Close() }()
	fd, err := unix.Openat(int(folder.Fd()), "origin.json", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return ""
	}
	file := os.NewFile(uintptr(fd), "origin.json")
	defer func() { _ = file.Close() }()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != s.owner {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return ""
	}
	var origin containerOrigin
	if json.Unmarshal(raw, &origin) != nil || origin.Box == "" {
		return ""
	}
	return strconv.Quote(origin.Box)
}
