package accountstate

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/agentprofile"
)

// The account-storage operations a space VM runs as root for every caller
// but the native controller's own verify and mkdir: the private
// `controller-internal account-state` action of the VM's yoloctl companion.
// One JSON Request arrives on stdin and one Result leaves on stdout. Every
// operation first proves the disk (mounted ext4 with the declared UUID and
// this space's ownership marker) and, except initialize and prepare, that the
// public account-state root is the live bind of the disk's directory. Paths
// are walked from opened directories without following links. Errors never
// carry request data, file contents or credential names.

const (
	settingsBytes   = 10 << 20
	credentialBytes = 1 << 20
	// The installed agy reporter reads at most SETTINGS_BYTES from the stash
	// (helpers/agent-observe/src/statusline.rs). Disable also reads older stashes.
	statusLineStashWriteBytes = 1 << 20
	ownerMarker               = ".yoloctl-owner"
	// strictJSONDepth bounds nested containers, as the standard encoder
	// and decoder do.
	strictJSONDepth = 10000
)

// Seams for tests, which run unprivileged on plain directories: ownership,
// the bind mount and the mountpoint test. The mount check is
// nativeMountedExt4At and directory ownership nativeChown.
var (
	guestFchown     = unix.Fchown
	guestBindMount  = func(source, target string) error { return unix.Mount(source, target, "", unix.MS_BIND, "") }
	guestMountpoint = isMountpoint
	// resumeScanEntries bounds the one-level conversation search; beyond it
	// the search is incomplete, which is not absence.
	resumeScanEntries = 10000
)

var guestActions = map[string]bool{
	"initialize": true, "prepare": true, "verify": true, "remove": true, "mkdir": true, "list": true,
	"exists": true, "write": true, "check-write": true, "statusline": true, "auth-status": true, "resume-file": true,
}

// ServeGuest runs one account-storage request read from in and writes its
// result to out. A verify result is exactly its UUID.
func ServeGuest(in io.Reader, out io.Writer) error {
	var req Request
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return fmt.Errorf("decode request: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("decode request: unexpected data after the request")
	}
	result, err := runGuest(req)
	if err != nil {
		var refusal *StatusLineFileError
		if !errors.As(err, &refusal) {
			return err
		}
		result.StatusLineFileError = refusal
	}
	if req.Action == "verify" {
		return json.NewEncoder(out).Encode(struct {
			UUID string `json:"uuid"`
		}{result.UUID})
	}
	return json.NewEncoder(out).Encode(result)
}

func runGuest(req Request) (Result, error) {
	if !guestActions[req.Action] {
		return Result{}, errors.New("unknown native-state operation")
	}
	disk, uuid, err := openAccountDisk(req)
	if err != nil {
		return Result{}, err
	}
	root, err := openGuestAccountState(disk, req)
	_ = unix.Close(disk)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = unix.Close(root) }()
	if req.Action == "initialize" || req.Action == "prepare" {
		if err := bindAccountState(root, req); err != nil {
			return Result{}, err
		}
		return Result{UUID: uuid}, nil
	}
	// All operations require the managed bind to be live, never a fallback dir.
	if err := checkLiveBind(root, req.Root); err != nil {
		return Result{}, err
	}
	if req.Action == "verify" {
		return Result{UUID: uuid}, nil
	}
	if req.Action == "remove" {
		return Result{}, removeAccount(root, req.Account)
	}
	return accountOperation(root, req)
}

// openGuestAccountState checks the disk's ownership marker, which only a
// first initialize (no declared UUID yet) may write when it is missing, and
// opens the disk's account-state directory, which only initialize creates.
func openGuestAccountState(disk int, req Request) (int, error) {
	err := checkNativeOwner(disk, req.ID)
	if errors.Is(err, errNativeOwnerMissing) && req.Action == "initialize" && req.UUID == "" {
		err = guestWrite(disk, ownerMarker, []byte(req.ID), 0, 0)
	}
	if err != nil {
		return -1, err
	}
	return openDirectory(disk, "account-state", req.Action == "initialize", 0, 0)
}

// bindAccountState makes the public root (created 0700 when missing, its
// parents as usual) the bind of the disk's account-state directory: kept when
// it already is, refused when another mount is there.
func bindAccountState(root int, req Request) error {
	target := req.Root
	if err := os.MkdirAll(path.Dir(target), 0o777); err != nil {
		return fmt.Errorf("create account root parent: %w", err)
	}
	if err := unix.Mkdir(target, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("create account root: %w", err)
	}
	fd, err := unix.Open(target, nativeDirFlags, 0)
	if err != nil {
		return fmt.Errorf("open account root: %w", err)
	}
	_ = unix.Close(fd)
	var public, opened unix.Stat_t
	if err := unix.Stat(target, &public); err != nil {
		return fmt.Errorf("check account root: %w", err)
	}
	if err := unix.Fstat(root, &opened); err != nil {
		return err
	}
	// A bind to the exact disk directory preserves one superblock/cache.
	if public.Dev == opened.Dev && public.Ino == opened.Ino {
		return nil
	}
	mounted, err := guestMountpoint(target)
	if err != nil {
		return fmt.Errorf("check account root: %w", err)
	}
	if mounted {
		return errors.New("account root already mounts different storage")
	}
	if err := guestBindMount(path.Join(req.Mount, "account-state"), target); err != nil {
		return fmt.Errorf("bind account root: %w", err)
	}
	return nil
}

// isMountpoint reports whether target is the root of a mount: its mount
// differs from its parent's.
func isMountpoint(target string) (bool, error) {
	var self, parent unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, target, 0, unix.STATX_MNT_ID, &self); err != nil {
		return false, err
	}
	if err := unix.Statx(unix.AT_FDCWD, path.Join(target, ".."), 0, unix.STATX_MNT_ID, &parent); err != nil {
		return false, err
	}
	if self.Mask&unix.STATX_MNT_ID == 0 || parent.Mask&unix.STATX_MNT_ID == 0 {
		return false, errors.New("mount identity is unavailable")
	}
	return self.Mnt_id != parent.Mnt_id, nil
}

// removeAccount removes one account's directory and everything below it,
// without following links, then syncs the account-state directory. An
// account already absent is removed.
func removeAccount(root int, name string) error {
	acct, err := openDirectory(root, name, false, 0, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	_ = unix.Close(acct)
	if err := removeTree(root, name); err != nil {
		return err
	}
	return unix.Fsync(root)
}

// removeTree removes directory name in parent and its contents, each entry
// looked up without following links.
func removeTree(parent int, name string) error {
	fd, err := unix.Openat(parent, name, nativeDirFlags, 0)
	if err != nil {
		return storageErr("open directory", err)
	}
	dir := os.NewFile(uintptr(fd), "directory")
	entries, err := dir.ReadDir(-1)
	if err == nil {
		for _, entry := range entries {
			if err = removeEntry(fd, entry.Name()); err != nil {
				break
			}
		}
	}
	_ = dir.Close()
	if err != nil {
		return storageErr("remove directory contents", err)
	}
	if err := unix.Unlinkat(parent, name, unix.AT_REMOVEDIR); err != nil {
		return storageErr("remove directory", err)
	}
	return nil
}

func removeEntry(dir int, name string) error {
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return storageErr("inspect entry", err)
	}
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		return removeTree(dir, name)
	}
	if err := unix.Unlinkat(dir, name, 0); err != nil {
		return storageErr("remove entry", err)
	}
	return nil
}

// accountOperation runs the actions below one account: list, mkdir, exists,
// write, check-write, statusline, auth-status and resume-file. Only mkdir and write
// create; a missing account, leaf or directory is absence for the others.
func accountOperation(root int, req Request) (Result, error) {
	create := req.Action == "mkdir" || req.Action == "write"
	pathError := func(err error) error {
		if req.Action == "statusline" {
			return statusLineAccessError(err, false)
		}
		return err
	}
	// A missing account, leaf or directory is a missing settings file.
	var absent Result
	var auth AuthStatusSpec
	switch req.Action {
	case "statusline":
		absent.Outcome = "absent"
	case "auth-status":
		var err error
		if auth, err = authSpec(req.Data); err != nil {
			return Result{}, err
		}
		if absent, err = authStatus(-1, req.Path, auth); err != nil {
			return Result{}, err
		}
	}
	missing := func() Result {
		return Result{Leaves: []string{}, Auth: absent.Auth, Outcome: absent.Outcome}
	}
	acct, err := openDirectory(root, req.Account, create, 0, 0)
	if errors.Is(err, unix.ENOENT) {
		if req.Action == "resume-file" {
			return Result{}, errors.New("native conversation account leaf unavailable")
		}
		return missing(), nil
	}
	if err != nil {
		return Result{}, pathError(err)
	}
	defer func() { _ = unix.Close(acct) }()
	if req.Action == "list" {
		leaves, err := directoryLeaves(acct)
		return Result{Leaves: leaves}, err
	}
	if req.Agent == "" {
		if req.Action == "resume-file" {
			return Result{}, errors.New("native conversation agent leaf unavailable")
		}
		return Result{}, nil
	}
	leaf, err := openDirectory(acct, req.Agent, create, req.UID, req.GID)
	if errors.Is(err, unix.ENOENT) {
		if req.Action == "resume-file" {
			return Result{}, errors.New("native conversation agent leaf unavailable")
		}
		return Result{Auth: absent.Auth, Outcome: absent.Outcome}, nil
	}
	if err != nil {
		return Result{}, pathError(err)
	}
	defer func() { _ = unix.Close(leaf) }()
	switch req.Action {
	case "resume-file":
		present, err := resumeFilePresent(leaf, req.Path, req.Data)
		if err != nil {
			return Result{}, err
		}
		if present {
			return Result{Outcome: "present"}, nil
		}
		return Result{Outcome: "absent"}, nil
	case "auth-status":
		return authStatus(leaf, req.Path, auth)
	case "mkdir":
		return Result{}, nil
	}
	parts := strings.Split(req.Path, "/")
	if slices.ContainsFunc(parts, func(p string) bool { return p == "" || p == "." || p == ".." }) {
		return Result{}, errors.New("invalid native file path")
	}
	dir := leaf
	for _, part := range parts[:len(parts)-1] {
		next, err := openDirectory(dir, part, create, req.UID, req.GID)
		if errors.Is(err, unix.ENOENT) {
			return Result{Auth: absent.Auth, Outcome: absent.Outcome}, nil
		}
		if err != nil {
			return Result{}, pathError(err)
		}
		defer func() { _ = unix.Close(next) }()
		dir = next
	}
	name := parts[len(parts)-1]
	switch req.Action {
	case "write":
		return Result{}, guestWrite(dir, name, req.Data, req.UID, req.GID)
	case "check-write":
		return Result{}, guestCheckWrite(dir, name)
	case "statusline":
		var spec StatusLine
		if err := json.Unmarshal(req.Data, &spec); err != nil {
			return Result{}, errors.New("invalid status line request")
		}
		outcome, err := statusLine(dir, name, spec, req.UID, req.GID)
		return Result{Outcome: outcome}, err
	default: // exists
		f, err := openRegular(dir, name)
		if errors.Is(err, unix.ENOENT) {
			return Result{}, nil
		}
		if err != nil {
			return Result{}, err
		}
		_ = f.Close()
		return Result{Present: true}, nil
	}
}

// directoryLeaves lists the directories in dir, sorted; links and files are
// not leaves.
func directoryLeaves(dir int) ([]string, error) {
	fd, err := unix.Dup(dir)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "account")
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, storageErr("list account", err)
	}
	leaves := []string{}
	for _, entry := range entries {
		var st unix.Stat_t
		if err := unix.Fstatat(dir, entry.Name(), &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, storageErr("inspect entry", err)
		}
		if st.Mode&unix.S_IFMT == unix.S_IFDIR {
			leaves = append(leaves, entry.Name())
		}
	}
	slices.Sort(leaves)
	return leaves, nil
}

// openRegular opens regular file name in dir without following a link or
// blocking on a special file.
func openRegular(dir int, name string) (*os.File, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, storageErr("open file", err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = unix.Close(fd)
		return nil, errNotRegular
	}
	return os.NewFile(uintptr(fd), "file"), nil
}

// guestWrite replaces name in dir with data, as written: a private exclusive
// temporary file owned by uid:gid and synced, renamed over name (a link
// there is replaced, never written through), then the directory synced.
func guestWrite(dir int, name string, data []byte, uid, gid int) error {
	var suffix [16]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := ".yoloctl-" + hex.EncodeToString(suffix[:])
	fd, err := unix.Openat(dir, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return storageErr("create temporary file", err)
	}
	defer func() { _ = unix.Unlinkat(dir, tmp, 0) }()
	f := os.NewFile(uintptr(fd), "temporary file")
	_, err = f.Write(data)
	if err == nil {
		err = guestFchown(fd, uid, gid)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return storageErr("write file", err)
	}
	if err := unix.Renameat(dir, tmp, dir, name); err != nil {
		return storageErr("replace file", err)
	}
	if err := unix.Fsync(dir); err != nil {
		return storageErr("sync directory", err)
	}
	return nil
}

// guestCheckWrite refuses, without changing anything, the destination that
// guestWrite can't replace: a directory. A link is replaced, so it is fine.
func guestCheckWrite(dir int, name string) error {
	var st unix.Stat_t
	err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR {
		err = unix.EISDIR
	}
	if err != nil {
		return storageErr("replace file", err)
	}
	return nil
}

// storageErr names a failed operation and its filesystem reason, never a
// path: a component may be private (an Anthropic profile selector, a
// project name). A wrapped errno still matches errors.Is.
func storageErr(op string, err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return fmt.Errorf("%s: %w", op, err)
}

// readBounded reads at most limit+1 bytes, so a longer file shows as one.
func readBounded(f *os.File, limit int) ([]byte, error) {
	return io.ReadAll(io.LimitReader(f, int64(limit)+1))
}

// jsonMember is one member of a JSON object, its value kept verbatim.
type jsonMember struct {
	key   string
	value json.RawMessage
}

// jsonObject is a JSON object in its member order.
type jsonObject []jsonMember

func (o jsonObject) get(key string) (json.RawMessage, bool) {
	for _, m := range o {
		if m.key == key {
			return m.value, true
		}
	}
	return nil, false
}

// set replaces key's value in place, or adds it last.
func (o *jsonObject) set(key string, value json.RawMessage) {
	for i := range *o {
		if (*o)[i].key == key {
			(*o)[i].value = value
			return
		}
	}
	*o = append(*o, jsonMember{key, value})
}

func (o *jsonObject) del(key string) {
	*o = slices.DeleteFunc(*o, func(m jsonMember) bool { return m.key == key })
}

func (o jsonObject) compact() []byte {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, _ := json.Marshal(m.key)
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(m.value)
	}
	buf.WriteByte('}')
	return buf.Bytes()
}

var (
	errJSONDuplicate = errors.New("duplicate key")
	errJSONNotObject = errors.New("not a JSON object")
)

// parseStrictObject reads one strict JSON object: valid JSON with no
// duplicate key at any depth and nothing after it.
func parseStrictObject(raw []byte) (jsonObject, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("not UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := strictValue(dec, 0); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("data after the JSON value")
	}
	return objectMembers(raw)
}

// objectMembers splits an already validated JSON value into its members.
func objectMembers(raw json.RawMessage) (jsonObject, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errJSONNotObject
	}
	obj := jsonObject{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		obj = append(obj, jsonMember{tok.(string), value})
	}
	return obj, nil
}

// strictValue walks one value whose enclosing containers number depth; at
// most strictJSONDepth containers may nest, the encoder's own limit, and a
// scalar inside the deepest one is accepted.
func strictValue(dec *json.Decoder, depth int) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if (tok == json.Delim('{') || tok == json.Delim('[')) && depth >= strictJSONDepth {
		return errors.New("JSON nesting is too deep")
	}
	switch tok {
	case json.Delim('{'):
		seen := map[string]bool{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			if seen[key.(string)] {
				return errJSONDuplicate
			}
			seen[key.(string)] = true
			if err := strictValue(dec, depth+1); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for dec.More() {
			if err := strictValue(dec, depth+1); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = dec.Token() // the closing delimiter
	return err
}

// loadSettings reads a JSON object file in dir; present is false when it is
// absent. Anything but a strict object of at most settingsBytes fails.
func loadSettings(dir int, name string, saved bool) (jsonObject, bool, error) {
	f, err := openRegular(dir, name)
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		// Linux rejects an open of a Unix socket before openRegular can stat
		// its descriptor. Confirm the entry type without following links.
		if errors.Is(err, unix.ENXIO) {
			var st unix.Stat_t
			if unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFSOCK {
				return nil, false, &StatusLineFileError{Saved: saved, Reason: "file is a Unix socket", Repair: "replace the socket with a readable, regular account-owned file and retry"}
			}
		}
		return nil, false, statusLineAccessError(err, saved)
	}
	raw, err := readBounded(f, settingsBytes)
	_ = f.Close()
	if err != nil {
		return nil, false, storageErr("read file", err)
	}
	if len(raw) > settingsBytes {
		return nil, false, statusLineReadRefusal(saved, "file exceeds 10 MiB", "compact or reduce the settings file to 10 MiB or less and retry")
	}
	obj, err := parseStrictObject(raw)
	reason := "file is not strict JSON"
	switch {
	case err == nil:
		return obj, true, nil
	case errors.Is(err, errJSONDuplicate):
		reason = "file has a duplicate key"
	case errors.Is(err, errJSONNotObject):
		reason = "file is not a JSON object"
	}
	return nil, false, statusLineReadRefusal(saved, reason, "repair the settings as a strict JSON object and retry")
}

func statusLineReadRefusal(saved bool, reason, repair string) *StatusLineFileError {
	if saved {
		repair = "restore statusLine by hand"
	}
	return &StatusLineFileError{Saved: saved, EditSettings: saved, Reason: reason, Repair: repair}
}

func statusLineAccessError(err error, saved bool) error {
	switch {
	case errors.Is(err, errNotRegular), errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENOTDIR),
		errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return &StatusLineFileError{Saved: saved, Reason: err.Error(), Repair: "restore a readable, regular account-owned file through real directories and retry"}
	default:
		return err
	}
}

func statusLineWriteError(err error, saved bool) error {
	if errors.Is(err, unix.EISDIR) {
		return &StatusLineFileError{Saved: saved, Reason: err.Error(), Repair: "move the directory aside and retry"}
	}
	return err
}

func prepareSettings(settings jsonObject) ([]byte, error) {
	data := append(settings.compact(), '\n')
	if len(data) > settingsBytes {
		return nil, &StatusLineFileError{Reason: "updated settings would exceed 10 MiB", Repair: "reduce the settings file to leave room for statusLine and retry"}
	}
	return data, nil
}

// stringMember is a member of a JSON object value that is a string.
func stringMember(value json.RawMessage, key string) (string, bool) {
	obj, err := objectMembers(value)
	if err != nil {
		return "", false
	}
	raw, ok := obj.get(key)
	var s string
	if !ok || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// runsCommand reports whether a statusLine value runs a command: the writer
// chains only these.
func runsCommand(line json.RawMessage) bool {
	obj, err := objectMembers(line)
	if err != nil {
		return false
	}
	if raw, ok := obj.get("type"); ok {
		var kind string
		if json.Unmarshal(raw, &kind) != nil || kind != "command" {
			return false
		}
	}
	if raw, ok := obj.get("enabled"); ok && string(bytes.TrimSpace(raw)) != "true" {
		return false
	}
	command, ok := stringMember(line, "command")
	return ok && strings.TrimSpace(command) != ""
}

// statusLine sets or restores the reporter's statusLine in settings file
// name, keeping every other key; the replaced statusLine is saved verbatim
// in statusLineStash. A missing file is never created: the agent's launcher
// seeds a new account. A line changed since it was enabled is the user's.
func statusLine(dir int, name string, spec StatusLine, uid, gid int) (string, error) {
	settings, present, err := loadSettings(dir, name, false)
	if err != nil {
		return "", err
	}
	current, hasCurrent := settings.get("statusLine")
	ours := false
	if hasCurrent {
		command, ok := stringMember(current, "command")
		ours = ok && command == spec.Command
	}
	if spec.Enable {
		if !present {
			return "absent", nil
		}
		if ours {
			return "unchanged", nil
		}
		previous := json.RawMessage("null")
		if hasCurrent {
			previous = current
		}
		command, _ := json.Marshal(spec.Command)
		line := jsonObject{{"type", json.RawMessage(`"command"`)}, {"command", command}}
		if runsCommand(previous) {
			kept, _ := objectMembers(previous)
			for _, key := range []string{"padding", "stack_with_default"} {
				if value, ok := kept.get(key); ok {
					line.set(key, value)
				}
			}
		} else {
			// The reporter prints nothing of its own: keep agy's line.
			line.set("stack_with_default", json.RawMessage("true"))
		}
		stash := jsonObject{{"v", json.RawMessage("1")}, {"previous", previous}}
		saved := stash.compact()
		if len(saved) > statusLineStashWriteBytes {
			return "", &StatusLineFileError{Saved: true, EditSettings: true, Reason: "saved status line would exceed 1 MiB", Repair: "shorten the existing statusLine, then retry"}
		}
		settings.set("statusLine", line.compact())
		updated, err := prepareSettings(settings)
		if err != nil {
			return "", err
		}
		if err := guestWrite(dir, statusLineStash, saved, uid, gid); err != nil {
			return "", statusLineWriteError(err, true)
		}
		if err := guestWrite(dir, name, updated, uid, gid); err != nil {
			return "", statusLineWriteError(err, false)
		}
		return "enabled", nil
	}
	if !ours {
		return "unchanged", nil
	}
	saved, stashed, err := loadSettings(dir, statusLineStash, true)
	if err != nil {
		return "", err
	}
	previous, hasPrevious := saved.get("previous")
	if stashed {
		var version float64
		raw, ok := saved.get("v")
		if !ok || json.Unmarshal(raw, &version) != nil || version != 1 || !hasPrevious {
			return "", statusLineReadRefusal(true, "the saved status line is unreadable", "")
		}
	}
	restored := stashed && string(bytes.TrimSpace(previous)) != "null"
	if restored {
		settings.set("statusLine", previous)
	} else {
		settings.del("statusLine")
	}
	updated, err := prepareSettings(settings)
	if err != nil {
		return "", err
	}
	if err := guestWrite(dir, name, updated, uid, gid); err != nil {
		return "", statusLineWriteError(err, false)
	}
	if err := unix.Unlinkat(dir, statusLineStash, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return "", fmt.Errorf("remove the saved status line: %w", err)
	}
	if err := unix.Fsync(dir); err != nil {
		return "", err
	}
	if restored {
		return "restored", nil
	}
	return "removed", nil
}

func authSpec(data []byte) (AuthStatusSpec, error) {
	var spec AuthStatusSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		return spec, errors.New("invalid native auth request")
	}
	if spec.Format != "" && spec.Format != agentprofile.AuthFormatClaude && spec.Format != agentprofile.AuthFormatCodex {
		return spec, errors.New("unsupported native auth format")
	}
	return spec, nil
}

var errCredentialStorage = errors.New("native credential storage unavailable")

// authRead reads relative below leaf, at most limit+1 bytes; a negative
// limit reads nothing and reports presence only. present is false when any
// part of the path is missing. Any other failure is reported without the
// path: a selector or file name never leaks.
func authRead(leaf int, relative string, limit int) (raw []byte, present bool, err error) {
	parts := strings.Split(relative, "/")
	if slices.ContainsFunc(parts, func(p string) bool {
		return p == "" || p == "." || p == ".." || strings.ContainsAny(p, "\\\x00")
	}) {
		return nil, false, errors.New("invalid native auth path")
	}
	dir := leaf
	defer func() {
		if dir != leaf {
			_ = unix.Close(dir)
		}
	}()
	for _, part := range parts[:len(parts)-1] {
		next, err := openDirectory(dir, part, false, 0, 0)
		if errors.Is(err, unix.ENOENT) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, errCredentialStorage
		}
		if dir != leaf {
			_ = unix.Close(dir)
		}
		dir = next
	}
	f, err := openRegular(dir, parts[len(parts)-1])
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errCredentialStorage
	}
	defer func() { _ = f.Close() }()
	if limit < 0 {
		return []byte{}, true, nil
	}
	raw, err = readBounded(f, limit)
	if err != nil {
		return nil, false, errCredentialStorage
	}
	return raw, true, nil
}

// authObject classifies credential material: missing, invalid (too large,
// not a strict non-empty JSON object) or the object.
func authObject(raw []byte, present bool) (map[string]any, string) {
	if !present {
		return nil, "missing"
	}
	if len(raw) > credentialBytes {
		return nil, "invalid"
	}
	if _, err := parseStrictObject(raw); err != nil {
		return nil, "invalid"
	}
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&doc) != nil || len(doc) == 0 {
		return nil, "invalid"
	}
	return doc, ""
}

func material(value any) bool {
	s, ok := value.(string)
	return ok && strings.TrimSpace(s) != ""
}

// authStatus classifies the native login material below leaf without
// returning any of it. Unknown provider formats are not evidence of a valid
// login. A negative leaf is an absent one: everything is missing.
func authStatus(leaf int, relative string, spec AuthStatusSpec) (Result, error) {
	read := func(name string, limit int) ([]byte, bool, error) {
		if leaf < 0 {
			return nil, false, nil
		}
		return authRead(leaf, name, limit)
	}
	finding := func(source, outcome string) AuthFinding { return AuthFinding{Source: source, Outcome: outcome} }
	limit := credentialBytes
	if spec.Format == "" {
		limit = -1
	}
	raw, present, err := read(relative, limit)
	if err != nil {
		return Result{}, err
	}
	var results []AuthFinding
	if spec.Format == "" {
		outcome := "missing"
		if present {
			outcome = "file-present"
		}
		results = append(results, finding(relative, outcome))
	} else {
		doc, outcome := authObject(raw, present)
		if doc != nil {
			var credentials bool
			if spec.Format == agentprofile.AuthFormatClaude {
				oauth, _ := doc["claudeAiOauth"].(map[string]any)
				credentials = oauth != nil && material(oauth["accessToken"])
			} else {
				tokens, _ := doc["tokens"].(map[string]any)
				credentials = material(doc["OPENAI_API_KEY"]) || tokens != nil && material(tokens["access_token"])
			}
			outcome = "unverified"
			if credentials {
				outcome = "credentials-present"
			}
		}
		results = append(results, finding(relative, outcome))
	}
	profiles := spec.ProfilesDir
	if profiles == "" {
		return Result{Auth: results}, nil
	}
	// Do not expose selector contents as diagnostics, including malformed input.
	active, selected, err := read(profiles+"/active_config", 256)
	if err != nil {
		return Result{}, err
	}
	name := "default"
	if selected {
		name = ""
		if utf8.Valid(active) {
			name = strings.TrimSpace(string(active))
		}
		if len(active) > 256 || name == "" || name == "." || name == ".." || len(name) > 250 || strings.ContainsAny(name, "/\\\x00\r\n\t") {
			return Result{Auth: append(results, finding(profiles, "invalid"))}, nil
		}
	}
	cfgRaw, cfgPresent, err := read(profiles+"/configs/"+name+".json", credentialBytes)
	if err != nil {
		return Result{}, err
	}
	credsRaw, credsPresent, err := read(profiles+"/credentials/"+name+".json", credentialBytes)
	if err != nil {
		return Result{}, err
	}
	cfg, cfgOutcome := authObject(cfgRaw, cfgPresent)
	creds, credsOutcome := authObject(credsRaw, credsPresent)
	authentication, _ := cfg["authentication"].(map[string]any)
	var outcome string
	switch {
	case cfg == nil:
		outcome = "missing"
		if cfgOutcome == "invalid" || credsOutcome == "invalid" {
			outcome = "invalid"
		}
	case authentication == nil || !material(authentication["type"]):
		outcome = "unverified"
	case authentication["type"] != "user_oauth":
		outcome = "external"
	case creds == nil:
		outcome = credsOutcome
	case creds["type"] != "oauth_token":
		outcome = "unverified"
	case material(creds["access_token"]):
		outcome = "credentials-present"
	default:
		outcome = "invalid"
	}
	return Result{Auth: append(results, finding(profiles, outcome))}, nil
}

const sessionPlaceholder = "{{session_id}}"

var (
	resumeLiteral   = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	canonicalUUID   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	errConversation = errors.New("native conversation storage unavailable")
)

// resumeFilePresent reports whether a conversation file exists for session
// ID rawID one directory level below the pattern's literal prefix
// (PREFIX/*/NAME, NAME holding {{session_id}} once). It inspects metadata
// only: a file is not proof that the agent can resume it. A missing prefix
// is absence; an incomplete or unsafe search fails, never absence. Project
// names and file contents never leave it.
func resumeFilePresent(leaf int, pattern string, rawID []byte) (bool, error) {
	parts := strings.Split(pattern, "/")
	if len(parts) < 3 || parts[len(parts)-2] != "*" || strings.Count(pattern, "*") != 1 ||
		strings.Count(pattern, sessionPlaceholder) != 1 ||
		slices.ContainsFunc(parts[:len(parts)-2], func(p string) bool { return p == "." || p == ".." || !resumeLiteral.MatchString(p) }) {
		return false, errors.New("invalid native resume file pattern")
	}
	filename := parts[len(parts)-1]
	before, after, found := strings.Cut(filename, sessionPlaceholder)
	if !found || after == "" || !resumeLiteral.MatchString(before+after) {
		return false, errors.New("invalid native resume filename")
	}
	sessionID := string(rawID)
	if !canonicalUUID.MatchString(sessionID) {
		return false, errors.New("invalid native conversation ID")
	}
	filename = before + sessionID + after
	dir := leaf
	defer func() {
		if dir != leaf {
			_ = unix.Close(dir)
		}
	}()
	for _, part := range parts[:len(parts)-2] {
		next, err := openDirectory(dir, part, false, 0, 0)
		if errors.Is(err, unix.ENOENT) {
			return false, nil
		}
		if err != nil {
			return false, errConversation
		}
		if dir != leaf {
			_ = unix.Close(dir)
		}
		dir = next
	}
	fd, err := unix.Dup(dir)
	if err != nil {
		return false, errConversation
	}
	listing := os.NewFile(uintptr(fd), "projects")
	defer func() { _ = listing.Close() }()
	count := 0
	for {
		entries, err := listing.ReadDir(256)
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, errConversation
		}
		for _, entry := range entries {
			if count++; count > resumeScanEntries {
				return false, errors.New("native conversation search limit exceeded")
			}
			found, err := projectHolds(dir, entry.Name(), filename)
			if err != nil || found {
				return found, err
			}
		}
	}
}

// projectHolds reports whether directory project in dir holds regular file
// filename. A link in the search is refused, a non-directory skipped.
func projectHolds(dir int, project, filename string) (bool, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(dir, project, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return false, errConversation
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFLNK:
		return false, errors.New("native conversation search contains a linked entry")
	case unix.S_IFDIR:
	default:
		return false, nil
	}
	fd, err := openDirectory(dir, project, false, 0, 0)
	if err != nil {
		return false, errConversation
	}
	defer func() { _ = unix.Close(fd) }()
	f, err := openRegular(fd, filename)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		if errors.Is(err, errNotRegular) {
			return false, errors.New("native conversation candidate is not a regular file")
		}
		return false, errConversation
	}
	_ = f.Close()
	return true, nil
}
