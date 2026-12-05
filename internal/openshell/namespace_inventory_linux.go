package openshell

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"

	"golang.org/x/sys/unix"
)

// namespaceGenerationInventory is structural observation under the caller's
// continuously held incarnation lock. Its input records must come from the
// complete qualified runtime inventory, not container labels or a best-effort
// listing. It supplies no kernel handle, retirement, Stop/rm ACK or deletion
// authority; namespace phases and old completion markers remain metadata.
// No public/effect caller is wired by this slice.
type namespaceGenerationInventory struct {
	lock             *namespacePinLock          // borrowed; Close never releases the caller's lock
	readers          *namespaceInventoryReaders // nil for strict metadata-only reads
	cid              string
	records          []RuntimeRecord
	members          map[string]namespaceInventoryMember
	pins             []*namespacePinFiles
	noInitialization []*noInitializationFiles
	// Reservations cut before their state record, and the writer's
	// temporaries with their bytes. Neither is a pin or a completion.
	abandoned   []*abandonedReservation
	temporaries map[string][]byte
	noinitDir   *os.File // kept only while no-init/ holds a temporary
}
type namespaceInventoryMember struct {
	identity pinFileIdentity
	mode     uint32
	uid, gid uint32
	links    uint64
	size     int64
}

func (s *namespaceGenerationInventory) Close() {
	if s == nil {
		return
	}
	for _, f := range s.pins {
		_ = f.Close()
	}
	for _, f := range s.noInitialization {
		_ = f.Close()
	}
	for _, a := range s.abandoned {
		_ = a.Close()
	}
	if s.noinitDir != nil {
		_ = s.noinitDir.Close()
	}
	s.pins = nil
	s.noInitialization = nil
	s.abandoned = nil
	s.noinitDir = nil
	s.lock = nil
	s.readers = nil
}
func snapshotNamespaceGenerations(ctx context.Context, lock *namespacePinLock, records []RuntimeRecord, cid string) (*namespaceGenerationInventory, error) {
	s, err := readNamespaceGenerationInventory(ctx, lock, records, cid)
	if err != nil {
		return nil, err
	}
	if err := s.check(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}
func (s *namespaceGenerationInventory) check(ctx context.Context) error {
	if s == nil || s.lock == nil {
		return errors.New("namespace generation inventory is closed")
	}
	next, err := s.readCurrent(ctx)
	if err != nil {
		return err
	}
	defer next.Close()
	if !reflect.DeepEqual(s.members, next.members) {
		return errors.New("namespace generation inventory members changed")
	}
	if len(s.pins) != len(next.pins) || len(s.noInitialization) != len(next.noInitialization) {
		return errors.New("namespace generation inventory coverage changed")
	}
	for n, f := range s.pins {
		current := next.pins[n]
		if f.record.Generation != current.record.Generation || !bytes.Equal(f.origin, current.origin) || !bytes.Equal(f.current, current.current) {
			return errors.New("namespace generation immutable origin/state changed")
		}
	}
	for n, f := range s.noInitialization {
		current := next.noInitialization[n]
		if f.marker != current.marker || !bytes.Equal(f.raw, current.raw) {
			return errors.New("namespace generation no-initialization marker changed")
		}
	}
	if err := sameAbandonedAndTemporaries(s, next); err != nil {
		return err
	}
	return ctx.Err()
}
func (s *namespaceGenerationInventory) readCurrent(ctx context.Context) (*namespaceGenerationInventory, error) {
	if s == nil || s.lock == nil {
		return nil, errors.New("namespace generation inventory is closed")
	}
	return readNamespaceGenerationInventoryWith(ctx, s.lock, s.records, s.cid, s.readers)
}
func readNamespaceGenerationInventory(ctx context.Context, lock *namespacePinLock, records []RuntimeRecord, cid string) (*namespaceGenerationInventory, error) {
	return readNamespaceGenerationInventoryWith(ctx, lock, records, cid, nil)
}
func readNamespaceGenerationInventoryWith(ctx context.Context, lock *namespacePinLock, records []RuntimeRecord, cid string, readers *namespaceInventoryReaders) (_ *namespaceGenerationInventory, err error) {
	if readers != nil && (readers.pin == nil || readers.retired == nil || readers.boot == nil) {
		return nil, errors.New("incomplete admitted namespace inventory readers")
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if lock == nil || len(records) == 0 || len(records) > 1024 || !lowerHex(cid, 32) {
		return nil, errors.New("namespace generation inventory lacks bounded records/CID/lock")
	}
	if err := lock.check(); err != nil {
		return nil, err
	}
	s := &namespaceGenerationInventory{lock: lock, cid: cid, members: map[string]namespaceInventoryMember{}, temporaries: map[string][]byte{}, readers: readers}
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	known := map[string]RuntimeRecord{}
	origin := generationOrigin(records[0])
	for _, record := range records {
		if err := record.Launch.Validate(); err != nil {
			return nil, err
		}
		first := records[0].Launch
		if record.Launch.HelperLaunch() != first.HelperLaunch() || record.Launch.UID != first.UID || record.Launch.GID != first.GID || record.Launch.WorkspaceReadOnly != first.WorkspaceReadOnly {
			return nil, errors.New("namespace generation inventory changed immutable launch intent")
		}
		if !reservationGeneration(record.Generation) || !record.Launch.UnconfinedNetwork || record.Launch.Binding.Incarnation != lock.incarnation || generationOrigin(record) != origin {
			return nil, errors.New("namespace generation inventory contains incompatible runtime scope")
		}
		if _, exists := known[record.Generation]; exists {
			return nil, errors.New("namespace generation inventory repeats an immutable generation")
		}
		known[record.Generation] = cloneRuntimeRecord(record)
		s.records = append(s.records, cloneRuntimeRecord(record))
	}
	// All per-incarnation names are authoritative, including optional no-init.
	// Enumerating just the runtime records would miss orphan origin/pin names.
	inc, err := namespaceInventoryNames(ctx, lock.directories[2].file, "", s.members)
	if err != nil {
		return nil, err
	}
	for _, name := range inc {
		if name != ".lock" && name != "origins" && name != "pins" && name != noInitializationDirectory {
			return nil, errors.New("namespace generation inventory contains unknown incarnation member")
		}
	}
	origins, err := namespaceInventoryNames(ctx, lock.directories[3].file, "origins/", s.members)
	if err != nil {
		return nil, err
	}
	pins, err := namespaceInventoryNames(ctx, lock.directories[4].file, "pins/", s.members)
	if err != nil {
		return nil, err
	}
	groups := map[string]uint8{}
	for _, name := range origins {
		if pinWriterTemporary(name) {
			if err := s.addTemporary(lock.directories[3].file, "origins/", name, lock.directories[3].identity.mount); err != nil {
				return nil, err
			}
			continue
		}
		generation := strings.TrimSuffix(name, ".json")
		if generation+".json" != name || !reservationGeneration(generation) {
			return nil, errors.New("invalid namespace origin inventory name")
		}
		groups[generation] |= 1
	}
	for _, generation := range pins {
		if !reservationGeneration(generation) {
			return nil, errors.New("invalid namespace pin inventory name")
		}
		groups[generation] |= 2
	}
	noinit, noinitID, err := openNoInitializationDirectory(lock, false)
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return nil, err
	}
	if noinit != nil {
		defer func() {
			if s.noinitDir != noinit {
				_ = noinit.Close()
			}
		}()
		names, err := namespaceInventoryNames(ctx, noinit, noInitializationDirectory+"/", s.members)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if pinWriterTemporary(name) {
				if err := s.addTemporary(noinit, noInitializationDirectory+"/", name, noinitID.mount); err != nil {
					return nil, err
				}
				s.noinitDir = noinit
				continue
			}
			generation := strings.TrimSuffix(name, ".json")
			if generation+".json" != name || !reservationGeneration(generation) {
				return nil, errors.New("invalid no-initialization inventory name")
			}
			groups[generation] |= 4
		}
	}
	for generation, kind := range groups {
		if _, found := known[generation]; !found {
			return nil, orphanGenerationRefusal(generation, kind)
		}
		if kind != 2 && kind != 3 && kind != 4 {
			return nil, errors.New("namespace inventory has conflicting or incomplete origin/pin/no-init evidence")
		}
	}
	currentBoot := ""
	if readers != nil {
		if currentBoot, err = readers.boot(ctx); err != nil {
			return nil, err
		}
	}
	for _, record := range s.records {
		// A generation without its state record is an abandoned reservation;
		// every other shape keeps today's kinds and messages.
		if kind := groups[record.Generation]; kind != 4 {
			a, found, err := observeAbandonedReservation(ctx, lock, record, cid, currentBoot)
			if err != nil {
				return nil, err
			}
			if found {
				err = s.addAbandoned(a)
				if err != nil {
					_ = a.Close()
					return nil, err
				}
				continue
			}
			switch kind {
			case 0:
				return nil, errors.New("namespace inventory omits a retained runtime generation")
			case 2:
				return nil, errors.New("namespace inventory has conflicting or incomplete origin/pin/no-init evidence")
			}
		}
		if groups[record.Generation] == 4 {
			f, found, err := readNoInitializationAt(lock, record, cid)
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, errors.New("namespace no-initialization inventory disappeared")
			}
			s.noInitialization = append(s.noInitialization, f)
			if err := verifyNoInitializationEntries(lock, record); err != nil {
				return nil, err
			}
			continue
		}
		var f *namespacePinFiles
		var err error
		if readers == nil {
			f, err = lock.read(record, cid)
		} else {
			f, err = readers.pin(ctx, lock, record, cid)
		}
		if err != nil {
			return nil, err
		}
		s.pins = append(s.pins, f)
		names, err := namespaceInventoryNames(ctx, f.directory, "pins/"+record.Generation+"/", s.members)
		if err != nil {
			return nil, err
		}
		present := map[string]bool{}
		for _, name := range names {
			if pinWriterTemporary(name) {
				if err := s.addTemporary(f.directory, "pins/"+record.Generation+"/", name, f.identity.mount); err != nil {
					return nil, err
				}
				continue
			}
			if name != "namespace" && name != "state.json" && name != "retired.json" {
				return nil, errors.New("namespace generation contains unknown bookkeeping member")
			}
			present[name] = true
		}
		if !present["namespace"] || !present["state.json"] {
			return nil, errors.New("namespace generation lacks placeholder/state")
		}
		if readers == nil {
			_, err = f.readRetired()
		} else {
			_, err = readers.retired(ctx, f)
		}
		if err != nil {
			return nil, err
		} // structural binding only; admitted stale mapping is independent

	}
	if err := lock.check(); err != nil {
		return nil, err
	}
	return s, nil
}

// A name that is not the writer's own file keeps its parent's refusal.
func (s *namespaceGenerationInventory) addTemporary(parent *os.File, prefix, name string, mount uint64) error {
	key := prefix + name
	raw, err := readWriterTemporary(parent, name, s.members[key], s.lock.uid, s.lock.gid, mount)
	if err != nil {
		switch prefix {
		case "origins/":
			return errors.New("invalid namespace origin inventory name")
		case noInitializationDirectory + "/":
			return errors.New("invalid no-initialization inventory name")
		}
		return errors.New("namespace generation contains unknown bookkeeping member")
	}
	s.temporaries[key] = raw
	return nil
}

// addAbandoned joins one abandoned reservation's observation to the complete
// listing: its origin and folder must be the listed ones, and its folder's
// members join the members every later comparison uses.
func (s *namespaceGenerationInventory) addAbandoned(a *abandonedReservation) error {
	gen := a.record.Generation
	for key, member := range a.members {
		listed, exists := s.members[key]
		switch {
		case key == "origins/"+gen+".json" || key == "pins/"+gen:
			if !exists || listed != member {
				return errors.New("abandoned reservation differs from its complete listing")
			}
		case exists:
			return errors.New("duplicate namespace inventory member")
		default:
			s.members[key] = member
			if name := strings.TrimPrefix(key, "pins/"+gen+"/"); pinWriterTemporary(name) {
				if err := s.addTemporary(a.folder, "pins/"+gen+"/", name, member.identity.mount); err != nil {
					return err
				}
			}
		}
	}
	s.abandoned = append(s.abandoned, a)
	return nil
}

func sameAbandonedAndTemporaries(original, next *namespaceGenerationInventory) error {
	if len(original.abandoned) != len(next.abandoned) {
		return errors.New("namespace generation inventory coverage changed")
	}
	for n, a := range original.abandoned {
		if !sameAbandonedReservation(a, next.abandoned[n]) {
			return errors.New("abandoned reservation changed since its original observation")
		}
	}
	if len(original.temporaries) != len(next.temporaries) {
		return errors.New("namespace pin temporaries changed")
	}
	for key, raw := range original.temporaries {
		current, exists := next.temporaries[key]
		if !exists || !bytes.Equal(raw, current) {
			return errors.New("namespace pin temporaries changed")
		}
	}
	return nil
}

// This retains observed identities even for a mounted namespace leaf. It does
// not open/adopt that leaf as a kernel namespace: the effect wrapper must use
// the independent typed NSFS/persistent-infrastructure/actual-plan checks.
func namespaceInventoryNames(ctx context.Context, directory *os.File, prefix string, members map[string]namespaceInventoryMember) ([]string, error) {
	return namespaceInventoryNamesBounded(ctx, directory, prefix, members, namespaceListingBudget)
}

// namespaceListingBudget bounds the names of one namespace listing. Each
// listing has its own bound, so an unconfined box started many times stays
// removable while no single listing is read without a limit.
const namespaceListingBudget = 1024

func namespaceInventoryNamesBounded(ctx context.Context, directory *os.File, prefix string, members map[string]namespaceInventoryMember, budget int) ([]string, error) {
	if directory == nil || members == nil {
		return nil, errors.New("namespace inventory lacks its protected parent")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(directory.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	read := os.NewFile(uintptr(fd), "namespace-inventory")
	defer func() { _ = read.Close() }()
	remaining := budget
	names, err := read.Readdirnames(remaining + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(names) > remaining {
		return nil, &RemovalInventoryBound{text: "namespace inventory exceeds member bound"}
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
			return nil, errors.New("invalid namespace inventory member")
		}
		key := prefix + name
		if _, found := members[key]; found {
			return nil, errors.New("duplicate namespace inventory member")
		}
		// One kernel observation binds mount/inode/type/owner/mode/size;
		// do not combine an lstat of one mapping with a statx of a replacement.
		member, err := namespaceInventoryMemberAt(fd, name)
		if err != nil {
			return nil, err
		}
		members[key] = member
	}
	return names, nil
}

// One kernel observation binds every member field; callers never combine a
// name read from one inode with a different object's owner/mount metadata.
func namespaceInventoryMemberAt(parent int, name string) (namespaceInventoryMember, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return namespaceInventoryMember{}, errors.New("invalid namespace member component")
	}
	var sx unix.Statx_t
	const needed = unix.STATX_MNT_ID | unix.STATX_INO | unix.STATX_TYPE | unix.STATX_MODE | unix.STATX_UID | unix.STATX_GID | unix.STATX_NLINK | unix.STATX_SIZE
	if err := unix.Statx(parent, name, unix.AT_SYMLINK_NOFOLLOW, needed, &sx); err != nil {
		return namespaceInventoryMember{}, err
	}
	device := unix.Mkdev(sx.Dev_major, sx.Dev_minor)
	if sx.Mask&needed != needed || sx.Mnt_id == 0 || device == 0 || sx.Ino == 0 {
		return namespaceInventoryMember{}, errors.New("namespace inventory lacks complete member identity")
	}
	if sx.Mode&unix.S_IFMT == unix.S_IFLNK {
		return namespaceInventoryMember{}, errors.New("namespace inventory refuses symlink member")
	}
	return namespaceInventoryMember{pinFileIdentity{device, sx.Ino, sx.Mnt_id}, uint32(sx.Mode), sx.Uid, sx.Gid, uint64(sx.Nlink), int64(sx.Size)}, nil
}
