package openshell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/layout"
)

// A create killed after its container exists and before its first
// current.json leaves the reservation (origin.json, the launcher record) and
// none, part or all of the first generation, with no selection. Only create's
// own call holds the reservation handle its cleanup uses. An abandoned first
// start is admitted here instead, from what the folder holds, so that an
// explicit destroy or recreate can perform that cleanup.

// AbandonedFirstStartIdentity is what the caller verified on the container:
// its space, disk and box, its fixed PID 1 launch, and the box user.
type AbandonedFirstStartIdentity struct {
	Space, DiskID, DiskUUID, Box string
	Launch                       HelperLaunch
	UID, GID                     int
}

// NativeAbandonedFirstStart is the read-only admission of one abandoned first
// start. It is observation only: it grants no container effect, and its
// removal runs only after the caller removed the exact container.
type NativeAbandonedFirstStart struct {
	control, parent, directory, origin *os.File
	controlID, directoryID, originID   pinFileIdentity
	identity                           unix.Stat_t
	tree                               *reservationNode
	owners                             runtimeOwners
	name                               string
	box                                string
}

func (*NativeAbandonedFirstStart) String() string {
	return "OpenShell abandoned first start [metadata only]"
}
func (a *NativeAbandonedFirstStart) GoString() string { return a.String() }

// AdmitAbandonedFirstStart admits the box's runtime folder as an abandoned
// first start, or refuses before any effect. The caller has already read
// current.json as missing; this admission reads it again.
func AdmitAbandonedFirstStart(ctx context.Context, id AbandonedFirstStartIdentity, release QualifiedRelease) (*NativeAbandonedFirstStart, error) {
	if os.Geteuid() != 0 || os.Getegid() != 0 {
		return nil, errors.New("abandoned first start admission requires native VM-root infrastructure")
	}
	control, err := layout.OpenShellControlDir()
	if err != nil {
		return nil, err
	}
	return admitAbandonedFirstStartAt(ctx, control, id, release, runtimeOwners{0, 0, id.UID, id.GID, int(SupervisorUID), int(SupervisorGID)})
}

func admitAbandonedFirstStartAt(ctx context.Context, controlPath string, id AbandonedFirstStartIdentity, release QualifiedRelease, owners runtimeOwners) (_ *NativeAbandonedFirstStart, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	incarnation := id.Launch.Incarnation
	if !lowerHex(incarnation, 16) {
		return nil, errors.New("abandoned first start lacks a valid incarnation")
	}
	a := &NativeAbandonedFirstStart{owners: owners, name: incarnation, box: id.Box}
	defer func() {
		if err != nil {
			_ = a.Close()
			err = refusalForBox(err, id.Box)
		}
	}()
	open := func(parent int, name string) (*os.File, error) {
		fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), name), nil
	}
	if a.control, err = openNativeGenerationDirectory(controlPath); err != nil {
		return nil, err
	}
	if a.controlID, err = pinIdentity(int(a.control.Fd()), owners.rootUID, owners.rootGID, true); err != nil {
		return nil, err
	}
	if a.parent, err = open(int(a.control.Fd()), "containers"); err != nil {
		return nil, err
	}
	if a.directory, err = open(int(a.parent.Fd()), incarnation); err != nil {
		return nil, err
	}
	if a.directoryID, err = pinIdentity(int(a.directory.Fd()), owners.rootUID, owners.rootGID, true); err != nil {
		return nil, err
	}
	if a.directoryID.device != a.controlID.device || a.directoryID.mount != a.controlID.mount {
		return nil, errors.New("abandoned first start crossed the native control mount")
	}
	if err := unix.Fstat(int(a.directory.Fd()), &a.identity); err != nil {
		return nil, err
	}
	// The origin this box's create reserved, held open like the creator's.
	fd, err := unix.Openat(int(a.directory.Fd()), "origin.json", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, runtimeFolderRefusalCause("origin.json", "cannot be read as this box's origin", err)
	}
	a.origin = os.NewFile(uintptr(fd), "origin.json")
	if a.originID, err = pinIdentity(fd, owners.rootUID, owners.rootGID, false); err != nil {
		return nil, runtimeFolderRefusalCause("origin.json", "is not this box's private origin", err)
	}
	expected, err := json.Marshal(containerOrigin{id.Space, id.DiskID, id.DiskUUID, id.Box, incarnation, id.Launch.Qualification, id.Launch.HelperSHA256})
	if err != nil {
		return nil, err
	}
	raw, err := runtimeReadAt(a.directory, "origin.json", owners.rootUID, owners.rootGID, 4096)
	if err != nil || !bytes.Equal(raw, expected) {
		return nil, runtimeFolderRefusalCause("origin.json", "does not belong to this box's container", err)
	}
	if err := a.verify(); err != nil {
		return nil, err
	}
	remaining := 1024
	if a.tree, err = inventoryContainer(ctx, a.directory, "", a.identity.Dev, owners, &remaining); err != nil {
		return nil, err
	}
	if err := verifyContainerInventoryMounts(a.tree); err != nil {
		return nil, err
	}
	if err := a.preparationOnly(release, id); err != nil {
		return nil, err
	}
	return a, nil
}

// verify re-reads the retained identities: the control, the folder and its
// origin are the admitted ones, the folder still has no current.json, and no
// namespace state exists for the incarnation. Namespace state is first
// written at activation, after the first selection, so none of the shapes
// an abandoned first start leaves can have it.
func (a *NativeAbandonedFirstStart) verify() error {
	if a == nil || a.control == nil || a.parent == nil || a.directory == nil || a.origin == nil {
		return errors.New("abandoned first start handle is closed")
	}
	if id, err := pinIdentity(int(a.directory.Fd()), a.owners.rootUID, a.owners.rootGID, true); err != nil || id != a.directoryID {
		return errors.New("abandoned first start folder identity changed")
	}
	if id, err := pinIdentity(int(a.origin.Fd()), a.owners.rootUID, a.owners.rootGID, false); err != nil || id != a.originID {
		return errors.New("abandoned first start origin identity changed")
	}
	var named unix.Stat_t
	if err := unix.Fstatat(int(a.parent.Fd()), a.name, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !sameReservationNode(named, a.identity) {
		return errors.New("abandoned first start folder was replaced")
	}
	var current unix.Stat_t
	if err := unix.Fstatat(int(a.directory.Fd()), "current.json", &current, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return runtimeFolderRefusalCause("current.json", "appeared or could not be read as absent", err)
	}
	if err := verifyConfinedNamespaceAbsenceAt(a.control, a.controlID, a.name, a.owners.rootUID, a.owners.rootGID); err != nil {
		return fmt.Errorf("box %s has namespace state for its incarnation, which only a started box has (%s); it was left in place; yoloctl has no automatic action for this yet", a.box, strconv.Quote(err.Error()))
	}
	return nil
}

// verifyFolder is verify for after the folder's members are gone: the
// retained folder is still the one named in the containers directory.
func (a *NativeAbandonedFirstStart) verifyFolder() error {
	if id, err := pinIdentity(int(a.directory.Fd()), a.owners.rootUID, a.owners.rootGID, true); err != nil || id != a.directoryID {
		return errors.New("abandoned first start folder identity changed")
	}
	var named unix.Stat_t
	if err := unix.Fstatat(int(a.parent.Fd()), a.name, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !sameReservationNode(named, a.identity) {
		return errors.New("abandoned first start folder was replaced")
	}
	return nil
}

// preparationOnly requires that the folder holds only what create's
// reservation and a first preparation write. create's cleanup is then
// complete for it: no session, forward or namespace was ever made.
func (a *NativeAbandonedFirstStart) preparationOnly(release QualifiedRelease, id AbandonedFirstStartIdentity) error {
	for _, name := range a.tree.names {
		switch {
		case name == "origin.json" || name == "generations" || runtimeAtomicTemporary(name) || issuerTemporary(name):
		case name == LauncherCapabilityName:
			raw, err := runtimeReadAt(a.directory, name, a.owners.rootUID, a.owners.rootGID, 16)
			if err != nil || string(raw) != "1\n" {
				return runtimeFolderRefusalCause(name, "is not the launcher record a new box gets", err)
			}
		default:
			return runtimeFolderRefusal(name, "is not written before a box's first start")
		}
	}
	generations := childNamed(a.tree, "generations")
	if generations == nil {
		return nil
	}
	expected := map[string][]string{"": {"boundary", "record.json", "status", "supervisor"}, "status": {"activation.key"}}
	for _, file := range preparationFiles {
		role, name, _ := strings.Cut(file, "/")
		if role != "status" {
			expected[role] = append(expected[role], name)
		}
	}
	for _, generation := range generations.children {
		path := "generations/" + generation.name
		if generation.interrupted {
			continue // the classifier admitted only a preparation prefix
		}
		for directory, names := range expected {
			node, member := generation, path
			if directory != "" {
				node, member = childNamed(generation, directory), path+"/"+directory
			}
			want := slices.Sorted(slices.Values(names))
			if node == nil || !slices.Equal(node.names, want) {
				return runtimeFolderRefusal(member, "holds more than a first preparation writes")
			}
		}
		raw, err := runtimeReadAt(generation.file, "record.json", a.owners.rootUID, a.owners.rootGID, 1<<20)
		if err != nil {
			return runtimeFolderRefusalCause(path+"/record.json", "cannot be read as this generation's record", err)
		}
		record, err := decodeRuntimeRecord(raw, release, id.Launch)
		if err != nil {
			return runtimeFolderRefusalCause(path+"/record.json", "is not a valid record for this box", err)
		}
		b := record.Launch.Binding
		if record.Generation != generation.name || b.Space != id.Space || b.DiskID != id.DiskID || b.DiskUUID != id.DiskUUID || b.Box != id.Box ||
			record.Launch.UID != uint32(id.UID) || record.Launch.GID != uint32(id.GID) {
			return runtimeFolderRefusal(path+"/record.json", "belongs to another box, disk or generation")
		}
	}
	return nil
}

// Verify re-checks the admission's retained identities and absences.
// Verify is the check before the container's removal and before the
// folder's: the retained identities hold and the folder's complete inventory
// is still the admitted one.
func (a *NativeAbandonedFirstStart) Verify(ctx context.Context) error {
	next, err := a.unchanged(ctx)
	if next != nil {
		next.close()
	}
	return err
}

// unchanged re-reads the folder and returns its inventory when it is still
// exactly the admitted one.
func (a *NativeAbandonedFirstStart) unchanged(ctx context.Context) (*reservationNode, error) {
	if err := a.verify(); err != nil {
		return nil, refusalForBox(err, a.box)
	}
	remaining := 1024
	next, err := inventoryContainer(ctx, a.directory, "", a.identity.Dev, a.owners, &remaining)
	if err != nil {
		return nil, refusalForBox(err, a.box)
	}
	if err := verifyContainerInventoryMounts(next); err != nil {
		next.close()
		return nil, refusalForBox(err, a.box)
	}
	if !sameContainerInventory(a.tree, next) || !sameListing(a.tree, next) {
		next.close()
		return nil, fmt.Errorf("box %s: its runtime folder changed after it was checked; it was left in place", a.box)
	}
	if err := a.verify(); err != nil {
		next.close()
		return nil, refusalForBox(err, a.box)
	}
	return next, nil
}

// Generations names the generations the removal deletes, in listing order.
func (a *NativeAbandonedFirstStart) Generations() []string {
	if a == nil || a.tree == nil {
		return nil
	}
	if generations := childNamed(a.tree, "generations"); generations != nil {
		return slices.Clone(generations.names)
	}
	return nil
}

// RemoveAfterContainerRemoval deletes the admitted folder, only after the
// caller removed the exact container it was admitted for. The folder must
// still be exactly the admitted one; any change refuses before an unlink.
func (a *NativeAbandonedFirstStart) RemoveAfterContainerRemoval(ctx context.Context) error {
	next, err := a.unchanged(ctx)
	if err != nil {
		return err
	}
	defer next.close()
	if err := next.remove(ctx); err != nil {
		return err
	}
	if err := a.verifyFolder(); err != nil {
		return err
	}
	if err := unix.Unlinkat(int(a.parent.Fd()), a.name, unix.AT_REMOVEDIR); err != nil {
		return err
	}
	return a.parent.Sync()
}

func (a *NativeAbandonedFirstStart) Close() error {
	if a == nil {
		return nil
	}
	if a.tree != nil {
		a.tree.close()
		a.tree = nil
	}
	var err error
	for _, file := range []**os.File{&a.origin, &a.directory, &a.parent, &a.control} {
		if *file != nil {
			err = errors.Join(err, (*file).Close())
			*file = nil
		}
	}
	return err
}
