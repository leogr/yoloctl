package openshell

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// RuntimeFolderRefusal is a refusal about one entry of a box's runtime
// folder: removal left that entry in place. It is returned before removal's
// first effect and also by the reads after the container's removal, so it
// states only what holds at every stage; the caller's error and notices
// report the stage's own outcome. The path can hold a name chosen inside the
// box (the folder is mounted into the container), so it is only ever
// rendered quoted, and never inside a command.
type RuntimeFolderRefusal struct {
	Box    string // filled by the reader that knows the selected box
	Member string // relative to the box's runtime folder
	Reason string // fixed text; any box-chosen name in it is quoted
	Cause  error  // the underlying error, when there is one
}

func (r *RuntimeFolderRefusal) Error() string {
	text := "runtime folder entry " + strconv.Quote(r.Member) + " " + r.Reason
	if r.Box != "" {
		text = "box " + r.Box + ": " + text
	}
	if r.Cause != nil {
		text += " (" + strconv.Quote(r.Cause.Error()) + ")"
	}
	return text + ". The entry was left in place; yoloctl has no automatic action for this yet"
}

func (r *RuntimeFolderRefusal) Unwrap() error { return r.Cause }

func runtimeFolderRefusal(member, reason string) error {
	return &RuntimeFolderRefusal{Member: member, Reason: reason}
}

func runtimeFolderRefusalCause(member, reason string, cause error) error {
	return &RuntimeFolderRefusal{Member: member, Reason: reason, Cause: cause}
}

// openRuntimeFolderDirectoryForTest replaces the walk's directory open in
// tests only; it is nil in production.
var openRuntimeFolderDirectoryForTest func(fd int, name string) (int, error)

// refusalForBox names the selected box in a runtime folder refusal.
func refusalForBox(err error, box string) error {
	var refusal *RuntimeFolderRefusal
	if errors.As(err, &refusal) && refusal.Box == "" {
		named := *refusal
		named.Box = box
		return &named
	}
	return err
}

func recordlessGenerationNotice(box, generation string) string {
	return fmt.Sprintf("Box %s removed unselected runtime generation %s. Its record was missing and its history is unknown.", box, generation)
}

// nativeRemovedRecordlessGeneration reports one recordless generation after
// removal has unlinked it and synced its parent.
var nativeRemovedRecordlessGeneration = func(box, generation string) {
	slog.Warn(recordlessGenerationNotice(box, generation), slog.String("actor", "box"), slog.String("executor", "openshell"))
}

// preparationFiles is the order prepareNative writes a generation's files,
// after the generation directory and its role directories boundary,
// supervisor and status (prepareNative's lists, written in order by
// writeGeneration). Each write creates a writer temporary in the file's
// directory, then renames it after its chown; record.json follows them.
var preparationFiles = []string{"boundary/bootstrap.json", "boundary/server.crt", "boundary/server.key",
	"supervisor/runtime-descriptor.json", "supervisor/auth.json", "supervisor/policy.yaml", "supervisor/sandbox-policy.rego",
	"status/activation.key"}

var preparationRoles = []string{"boundary", "supervisor", "status"}

// issuerTemporary is publishPrivateOnceObserved's exact temporary name:
// ".issuer-" and its 16-byte nonce in lower hex.
func issuerTemporary(name string) bool {
	const prefix, suffix = ".issuer-", ".tmp"
	return len(name) == len(prefix)+32+len(suffix) && strings.HasPrefix(name, prefix) && strings.HasSuffix(name, suffix) && lowerHex(name[len(prefix):len(prefix)+32], 16)
}

func generationPath(path string) bool {
	parts := strings.Split(path, "/")
	return len(parts) == 2 && parts[0] == "generations" && reservationGeneration(parts[1])
}

// preparationTemporaryMember admits the writer temporaries an interrupted
// preparation can leave outside status/ (which already admits them): the
// origin offer's and current.json's in the runtime folder itself, record.json's
// in a generation, and the role files' in boundary/ and supervisor/. Which of
// them may stand where is decided per generation.
func preparationTemporaryMember(path string) bool {
	parts := strings.Split(path, "/")
	switch len(parts) {
	case 1:
		return runtimeAtomicTemporary(path) || issuerTemporary(path)
	case 3:
		return parts[0] == "generations" && reservationGeneration(parts[1]) && runtimeAtomicTemporary(parts[2])
	case 4:
		return parts[0] == "generations" && reservationGeneration(parts[1]) && (parts[2] == "boundary" || parts[2] == "supervisor") && runtimeAtomicTemporary(parts[3])
	}
	return false
}

// preparationRootOwned is a boundary/ or supervisor/ directory, or a writer
// temporary in one, still owned by root because the writer had not reached
// its chown (privateDirectoryDeferSync: mkdir then fchown;
// writeFileOwnedDeferDirectorySync: create as root, chmod, chown, rename). A
// renamed file never qualifies.
func preparationRootOwned(path string, st unix.Stat_t, owners runtimeOwners) bool {
	parts := strings.Split(path, "/")
	if len(parts) < 3 || len(parts) > 4 || parts[0] != "generations" || !reservationGeneration(parts[1]) || (parts[2] != "boundary" && parts[2] != "supervisor") {
		return false
	}
	if st.Uid != uint32(owners.rootUID) || st.Gid != uint32(owners.rootGID) {
		return false
	}
	if len(parts) == 3 {
		return st.Mode&unix.S_IFMT == unix.S_IFDIR && st.Mode&0o7777 == 0o700
	}
	return runtimeAtomicTemporary(parts[3]) && st.Mode&unix.S_IFMT == unix.S_IFREG && st.Mode&0o7777 == 0o600 && st.Nlink == 1
}

func roleOwner(role string, owners runtimeOwners) (int, int) {
	switch role {
	case "boundary":
		return owners.boundaryUID, owners.boundaryGID
	case "supervisor":
		return owners.supervisorUID, owners.supervisorGID
	}
	return owners.rootUID, owners.rootGID
}

// notHandedOver is a role member still owned by root although its role is not.
func notHandedOver(role string, node *reservationNode, owners runtimeOwners) bool {
	uid, gid := roleOwner(role, owners)
	if uid == owners.rootUID && gid == owners.rootGID {
		return false
	}
	return node.identity.Uid == uint32(owners.rootUID) && node.identity.Gid == uint32(owners.rootGID)
}

func childNamed(node *reservationNode, name string) *reservationNode {
	for _, child := range node.children {
		if child.name == name {
			return child
		}
	}
	return nil
}

// classifyGeneration checks one generation of a box's runtime folder. A
// published one (with record.json) holds no preparation leftovers; a
// recordless one must be an exact interrupted preparation and is marked for
// removal. Whether it is the selected generation is checked by the caller.
func classifyGeneration(path string, node *reservationNode, owners runtimeOwners) error {
	if !slices.Contains(node.names, "record.json") {
		if err := classifyRecordlessGeneration(path, node, owners); err != nil {
			return err
		}
		node.interrupted = true
		return nil
	}
	for _, name := range node.names {
		if runtimeAtomicTemporary(name) {
			return runtimeFolderRefusal(path+"/"+name, "is a writer's temporary file in a published runtime generation")
		}
	}
	for _, role := range []string{"boundary", "supervisor"} {
		directory := childNamed(node, role)
		if directory == nil {
			continue
		}
		if notHandedOver(role, directory, owners) {
			return runtimeFolderRefusal(path+"/"+role, "is owned by root in a published runtime generation")
		}
		for _, name := range directory.names {
			if runtimeAtomicTemporary(name) {
				return runtimeFolderRefusal(path+"/"+role+"/"+name, "is a writer's temporary file in a published runtime generation")
			}
		}
	}
	return nil
}

// classifyRecordlessGeneration accepts exactly what prepareNative leaves when
// it is cut: its role directories and files as a prefix of their creation
// order, and at most one writer temporary, in the directory of the next file
// (or the generation itself once every file exists, for record.json). It
// reads names from the complete listings, so a skipped observation file such
// as status/runtime.json still shows that a generation ran.
func classifyRecordlessGeneration(path string, node *reservationNode, owners runtimeOwners) error {
	refuse := func(detail string) error {
		return runtimeFolderRefusal(path, "has no record and is not an interrupted start: "+detail)
	}
	roles := map[string]*reservationNode{}
	var temporaries []string // relative to the generation
	for _, name := range node.names {
		switch {
		case slices.Contains(preparationRoles, name):
			child := childNamed(node, name)
			if child == nil || child.identity.Mode&unix.S_IFMT != unix.S_IFDIR {
				return refuse(strconv.Quote(name) + " is not a directory")
			}
			roles[name] = child
		case runtimeAtomicTemporary(name):
			temporaries = append(temporaries, name)
		default:
			return refuse("it holds " + strconv.Quote(name))
		}
	}
	created := 0 // role directories, in creation order
	for created < len(preparationRoles) && roles[preparationRoles[created]] != nil {
		created++
	}
	if created != len(roles) {
		return refuse("its role directories are not a prefix of boundary, supervisor and status")
	}
	present := map[string]bool{}
	for role, directory := range roles {
		for _, name := range directory.names {
			member := role + "/" + name
			switch {
			case slices.Contains(preparationFiles, member):
				present[member] = true
			case runtimeAtomicTemporary(name):
				temporaries = append(temporaries, member)
			default:
				return refuse("it holds " + strconv.Quote(member))
			}
		}
	}
	written := 0
	for written < len(preparationFiles) && present[preparationFiles[written]] {
		written++
	}
	if written != len(present) {
		for _, file := range preparationFiles[written:] {
			if present[file] {
				return refuse("it holds " + strconv.Quote(file) + " without the files written before it")
			}
		}
	}
	complete := created == len(preparationRoles)
	if written > 0 && !complete {
		return refuse("it holds files before all three role directories")
	}
	switch len(temporaries) {
	case 0:
	case 1:
		if !complete {
			return refuse("it holds a writer temporary before all three role directories")
		}
		due := "" // record.json's, in the generation itself
		if written < len(preparationFiles) {
			due = preparationFiles[written][:strings.IndexByte(preparationFiles[written], '/')]
		}
		parent := ""
		if at := strings.IndexByte(temporaries[0], '/'); at >= 0 {
			parent = temporaries[0][:at]
		}
		if parent != due {
			return refuse("it holds a writer temporary where no write was due")
		}
	default:
		return refuse("it holds more than one writer temporary")
	}
	// Only the last role directory created can still be root's, and only
	// before any file or temporary exists.
	for index, role := range preparationRoles[:created] {
		if notHandedOver(role, roles[role], owners) && (index != created-1 || written > 0 || len(temporaries) > 0) {
			return refuse(strconv.Quote(role) + " is still owned by root beside later entries")
		}
	}
	return nil
}

// orphanGenerationRefusal names namespace evidence for a generation that has
// no runtime record. Its retirement needs that record, so nothing is done.
// The generation name was validated by its reader.
func orphanGenerationRefusal(generation string, kind uint8) error {
	var found []string
	for _, evidence := range []struct {
		bit  uint8
		name string
	}{{1, "origin record"}, {2, "pin folder"}, {4, "no-initialization record"}} {
		if kind&evidence.bit != 0 {
			found = append(found, evidence.name)
		}
	}
	return fmt.Errorf("namespace inventory has an orphan generation %s outside runtime records (found: %s); it was left in place; yoloctl has no automatic action for this yet", generation, strings.Join(found, ", "))
}
