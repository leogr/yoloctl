package openshell

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// pinWriterTemporary is the exact name writePinFileAtIdentity creates before
// its rename: ".pin-" and its 16-byte nonce in lowercase hex. No reader opens
// it; only a generation folder, origins/ and no-init/ admit it.
func pinWriterTemporary(name string) bool {
	const prefix = ".pin-"
	return len(name) == len(prefix)+32 && strings.HasPrefix(name, prefix) && lowerHex(name[len(prefix):], 16)
}

// writerTemporaryMember checks one observed temporary against what the writer
// creates: a regular 0600 file with one link, owned by the lock's owner, no
// larger than the writer's own bound, on the mount its parent's members use.
func writerTemporaryMember(m namespaceInventoryMember, uid, gid int, mount uint64) error {
	if m.mode != unix.S_IFREG|0600 || m.uid != uint32(uid) || m.gid != uint32(gid) || m.links != 1 || m.size < 0 || m.size > 4<<20 || mount == 0 || m.identity.mount != mount {
		return errors.New("namespace pin temporary differs from its writer's file")
	}
	return nil
}

// readWriterTemporary admits one listed temporary and reads its bytes, so a
// later step deletes only the same inode with the same content.
func readWriterTemporary(parent *os.File, name string, m namespaceInventoryMember, uid, gid int, mount uint64) ([]byte, error) {
	if parent == nil || !pinWriterTemporary(name) {
		return nil, errors.New("namespace pin temporary lacks its protected parent")
	}
	if err := writerTemporaryMember(m, uid, gid, mount); err != nil {
		return nil, err
	}
	raw, id, err := readPinFileAt(int(parent.Fd()), name, uid, gid, 4<<20)
	if err != nil {
		return nil, err
	}
	if id != m.identity || int64(len(raw)) != m.size {
		return nil, errors.New("namespace pin temporary changed while read")
	}
	return raw, nil
}

// abandonedReservation is one generation whose reservation stopped before its
// state record: no state.json, and no origin, or an origin bound to a folder
// that holds only the placeholder and writer temporaries. It is observation
// only; it holds no kernel handle and grants no Stop, removal or completion.
type abandonedReservation struct {
	lock    *namespacePinLock
	record  RuntimeRecord
	cid     string
	boot    string   // the current kernel boot; "" binds the origin's device as on its own boot
	origin  []byte   // nil without an origin
	folder  *os.File // nil without a folder
	members map[string]namespaceInventoryMember
}

func (a *abandonedReservation) Close() error {
	if a == nil || a.folder == nil {
		return nil
	}
	err := a.folder.Close()
	a.folder = nil
	return err
}

// observeAbandonedReservation reports found=false for every generation that
// is not an abandoned reservation, so today's readers keep their behavior:
// a recorded generation (state.json present), and an origin without a folder.
func observeAbandonedReservation(ctx context.Context, lock *namespacePinLock, record RuntimeRecord, cid, currentBoot string) (_ *abandonedReservation, found bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if lock == nil {
		return nil, false, errors.New("abandoned reservation lacks its incarnation lock")
	}
	if err := lock.check(); err != nil {
		return nil, false, err
	}
	if record.Launch.Binding.Incarnation != lock.incarnation || !namespacePinGenerationName(record.Generation) || !lowerHex(cid, 32) || !record.Launch.UnconfinedNetwork {
		return nil, false, errors.New("abandoned reservation has an invalid incarnation/generation/CID")
	}
	gen := record.Generation
	a := &abandonedReservation{lock: lock, record: cloneRuntimeRecord(record), cid: cid, boot: currentBoot, members: map[string]namespaceInventoryMember{}}
	defer func() {
		if !found {
			_ = a.Close()
		}
	}()
	// A generation with its no-init completion is settled, not abandoned.
	marker, completed, err := readNoInitializationAt(lock, record, cid)
	if err != nil {
		return nil, false, err
	}
	if completed {
		_ = marker.Close()
		return nil, false, nil
	}
	origins, pins := lock.directories[3], lock.directories[4]
	var origin namespacePinOrigin
	raw, _, readErr := readPinFileAt(int(origins.file.Fd()), gen+".json", lock.uid, lock.gid, 4<<20)
	switch {
	case errors.Is(readErr, unix.ENOENT):
	case readErr != nil:
		return nil, false, readErr
	default:
		if origin, err = decodeNamespacePinOrigin(raw, record, cid); err != nil {
			return nil, false, err
		}
		member, err := namespaceInventoryMemberAt(int(origins.file.Fd()), gen+".json")
		if err != nil {
			return nil, false, err
		}
		a.origin, a.members["origins/"+gen+".json"] = raw, member
	}
	fd, openErr := unix.Openat(int(pins.file.Fd()), gen, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(openErr, unix.ENOENT) {
		if a.origin != nil {
			return nil, false, nil // an origin without its folder: today's refusals
		}
		return a, true, nil
	}
	if openErr != nil {
		return nil, false, openErr
	}
	a.folder = os.NewFile(uintptr(fd), gen)
	var st unix.Stat_t
	// A state record (or a failed lookup) leaves the generation to today's readers.
	if statErr := unix.Fstatat(fd, "state.json", &st, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(statErr, unix.ENOENT) {
		return nil, false, statErr
	}
	identity, err := pinIdentity(fd, lock.uid, lock.gid, true)
	if err != nil {
		return nil, false, err
	}
	folder, err := namespaceInventoryMemberAt(int(pins.file.Fd()), gen)
	if err != nil {
		return nil, false, err
	}
	if folder.identity != identity || folder.mode != unix.S_IFDIR|0700 || identity.device != pins.identity.device || identity.mount != pins.identity.mount {
		return nil, false, errors.New("abandoned reservation folder is not its reservation's own folder")
	}
	if a.origin != nil {
		if err := abandonedFolderMatchesOrigin(origin, currentBoot, pins.identity, identity); err != nil {
			return nil, false, err
		}
	}
	a.members["pins/"+gen] = folder
	prefix := "pins/" + gen + "/"
	names, err := namespaceInventoryNames(ctx, a.folder, prefix, a.members)
	if err != nil {
		return nil, false, err
	}
	for _, name := range names {
		m := a.members[prefix+name]
		switch {
		case name == "namespace":
			if m.mode != unix.S_IFREG|0600 || m.uid != uint32(lock.uid) || m.gid != uint32(lock.gid) || m.links != 1 || m.size != 0 || m.identity.mount != identity.mount {
				return nil, false, errors.New("abandoned reservation placeholder differs from its reservation's file")
			}
		case pinWriterTemporary(name) && writerTemporaryMember(m, lock.uid, lock.gid, identity.mount) == nil:
		default:
			return nil, false, errors.New("namespace generation contains unknown bookkeeping member")
		}
	}
	return a, true, nil
}

// abandonedFolderMatchesOrigin is the readers' binding of a folder to its
// immutable origin. The inode is a filesystem identity; dev_t is the current
// kernel's. On the origin's own boot the device must also be the stored one, as
// the same-boot reader requires; only a verified different boot lets the same
// disk carry a new device number, as the different-boot reader allows. Without a
// current boot ("" from a metadata-only read) the same-boot rule applies.
func abandonedFolderMatchesOrigin(origin namespacePinOrigin, currentBoot string, native, folder pinFileIdentity) error {
	if native.device == 0 || native.mount == 0 || folder.device != native.device || folder.mount != native.mount {
		return errors.New("abandoned reservation folder is not its reservation's own folder")
	}
	if origin.Directory.Inode == 0 || folder.inode != origin.Directory.Inode {
		return errors.New("namespace generation directory differs from its external immutable origin")
	}
	relation := pinSameBoot
	if currentBoot != "" {
		var err error
		if relation, err = origin.Record.Scope.classifyBoot(currentBoot); err != nil {
			return err
		}
	}
	switch relation {
	case pinSameBoot:
		if folder.device != origin.Directory.Device {
			return errors.New("namespace generation directory differs from its external immutable origin")
		}
	case pinDifferentBoot:
	default:
		return errors.New("abandoned reservation has unknown kernel boot")
	}
	return nil
}

func sameAbandonedReservation(a, b *abandonedReservation) bool {
	return a != nil && b != nil && a.lock == b.lock && a.cid == b.cid && a.boot == b.boot && recordIdentity(a.record) == recordIdentity(b.record) && bytes.Equal(a.origin, b.origin) && (a.folder == nil) == (b.folder == nil) && reflect.DeepEqual(a.members, b.members)
}

// check observes the generation again and requires the same names and
// identities. It never refreshes what the original observation saw.
func (a *abandonedReservation) check(ctx context.Context) error {
	if a == nil || a.lock == nil {
		return errors.New("abandoned reservation observation is closed")
	}
	current, found, err := observeAbandonedReservation(ctx, a.lock, a.record, a.cid, a.boot)
	if err != nil {
		return err
	}
	defer func() { _ = current.Close() }()
	if !found || !sameAbandonedReservation(a, current) {
		return errors.New("abandoned reservation changed since its original observation")
	}
	return nil
}

// remove deletes the observed names, origin first, then the folder's members,
// then the folder. Each unlink matches the observed member and is followed by
// its parent's fsync. Its caller holds the lock and this call's Stop ACK.
func (a *abandonedReservation) remove() error {
	if a == nil || a.lock == nil {
		return errors.New("abandoned reservation observation is closed")
	}
	if err := a.lock.check(); err != nil {
		return err
	}
	gen := a.record.Generation
	unlink := func(parent *os.File, name, key string, directory bool) error {
		expected, ok := a.members[key]
		if !ok {
			return errors.New("abandoned reservation removal lacks its observed member")
		}
		observed, err := namespaceInventoryMemberAt(int(parent.Fd()), name)
		if err != nil {
			return err
		}
		flags := 0
		if directory {
			// Removing children may change a directory's size; nothing else.
			expected.size, flags = observed.size, unix.AT_REMOVEDIR
		}
		if observed != expected {
			return errors.New("abandoned reservation member changed before its removal")
		}
		if err := unix.Unlinkat(int(parent.Fd()), name, flags); err != nil {
			return err
		}
		return parent.Sync()
	}
	if a.origin != nil {
		if err := unlink(a.lock.directories[3].file, gen+".json", "origins/"+gen+".json", false); err != nil {
			return err
		}
	}
	if a.folder == nil {
		return nil
	}
	prefix := "pins/" + gen + "/"
	var names []string
	for key := range a.members {
		if strings.HasPrefix(key, prefix) {
			names = append(names, strings.TrimPrefix(key, prefix))
		}
	}
	slices.Sort(names)
	for _, name := range names {
		if err := unlink(a.folder, name, prefix+name, false); err != nil {
			return err
		}
	}
	return unlink(a.lock.directories[4].file, gen, "pins/"+gen, true)
}

// stopAbandonedReservation settles an abandoned reservation in this call: a
// fresh Stop, the inactive check, the same observation and a bare mapping,
// then the removal and the existing no-init completion. Nothing is written
// or removed before the Stop ACK; after it, failures are uncertain and stop.
func stopAbandonedReservation(ctx context.Context, owner nativePinStopHooks, selected *abandonedReservation, bare func(context.Context) error, publish func(pinRetirementProgress) error) (pinRetirementProgress, error) {
	if owner.owner == nil || owner.stop == nil || owner.inactive == nil || selected == nil || bare == nil || publish == nil {
		return pinRetirementProgress{}, errors.New("abandoned reservation Stop lacks complete admitted wiring")
	}
	check := func(c context.Context) error {
		if err := selected.check(c); err != nil {
			return err
		}
		return bare(c)
	}
	return runNoInitializationStop(ctx, noInitializationStopHooks{
		before: func(c context.Context) error {
			if err := owner.owner(c); err != nil {
				return err
			}
			return check(c)
		},
		stop: owner.stop,
		inactive: func(c context.Context) error {
			if err := owner.inactive(c); err != nil {
				return err
			}
			return runRuntimeWait(c, check)
		},
		// The shared protocol runs this only after this call's Stop ACK and the
		// inactive check; the marker writer requires the same ACK again.
		complete: func(_ context.Context, p pinRetirementProgress) error {
			if err := selected.remove(); err != nil {
				return err
			}
			return publish(p)
		},
	})
}

// verifyAbandonedReservationKernel is the current kernel's part: no mount at
// or under the generation's folder, on a writable native ext4 base. It reads
// the same inventory as the no-init check, without its absence of entries.
func verifyAbandonedReservationKernel(ctx context.Context, kernel *kernelInfrastructure, lock *namespacePinLock, record RuntimeRecord) error {
	if err := kernel.revalidate(ctx); err != nil {
		return err
	}
	target, err := nativeNamespaceGenerationPath(lock, record)
	if err != nil {
		return err
	}
	mounts, err := readNativePinMountInventory(ctx, kernel)
	if err != nil {
		return err
	}
	return validateNoInitializationMounts(mounts, target, lock.directories[4].identity)
}

// prepareNativeAbandonedRetirement is the removal entry's action: the
// original observation, then after the container's Stop the inactive check,
// the same observation and a bare mapping. It deletes nothing; the cleanup's
// steps do, after the container's removal.
func prepareNativeAbandonedRetirement(ctx context.Context, kernel *kernelInfrastructure, selected *abandonedReservation, owner nativePinStopHooks) (*nativePreparedObservationRetirement, error) {
	if kernel == nil || selected == nil || selected.lock == nil || selected.lock.uid != 0 || selected.lock.gid != 0 || owner.owner == nil || owner.inactive == nil {
		return nil, errors.New("abandoned reservation retirement requires actual native root selection/owner callbacks")
	}
	if err := owner.owner(ctx); err != nil {
		return nil, err
	}
	return prepareAbandonedObservation(ctx, selected, owner, func(c context.Context) error {
		return verifyAbandonedReservationKernel(c, kernel, selected.lock, selected.record)
	})
}

func prepareAbandonedObservation(ctx context.Context, selected *abandonedReservation, owner nativePinStopHooks, bare func(context.Context) error) (*nativePreparedObservationRetirement, error) {
	check := func(c context.Context) error {
		if err := selected.check(c); err != nil {
			return err
		}
		return bare(c)
	}
	if err := check(ctx); err != nil {
		return nil, err
	}
	return &nativePreparedObservationRetirement{record: cloneRuntimeRecord(selected.record), cid: selected.cid, ready: true, verify: func(c context.Context) error {
		return checkInactiveThenMapping(c, owner.inactive, check)
	}}, nil
}
