package followview

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// GuestReaderArgument selects the VM Follow reader in the yoloctl companion
// installed in the VM: `yoloctl follow --internal-vm-reader [--stream]`. It
// is matched exactly before ordinary CLI setup and is never a public flag.
// An older companion without it rejects the flag in Follow's read-only
// startup, without creating anything.
const (
	GuestReaderCommand  = "follow"
	GuestReaderArgument = "--internal-vm-reader"
	guestStreamArgument = "--stream"
)

// GuestReaderArgs are the companion's arguments for one finite reader
// request, or with stream for the reader a Firecracker Follow pane keeps.
func GuestReaderArgs(stream bool) []string {
	if stream {
		return []string{GuestReaderCommand, GuestReaderArgument, guestStreamArgument}
	}
	return []string{GuestReaderCommand, GuestReaderArgument}
}

// IsGuestReader reports whether args (without the program name) are exactly
// one of the reader's two forms.
func IsGuestReader(args []string) bool {
	return len(args) >= 2 && len(args) <= 3 && args[0] == GuestReaderCommand && args[1] == GuestReaderArgument &&
		(len(args) == 2 || args[2] == guestStreamArgument)
}

// guestRequestBytes is the most one finite request may hold; the host never
// sends more (requestBytes).
const guestRequestBytes = 1 << 20

// The guest's own fail-safe for one request: a read or a listing gets the
// poll's short try; a link probe and a picture get the two-minute fail-safe
// of a single wait no client can end. A retained reader waiting for its
// next request has none.
const (
	guestShortTry = 5 * time.Second
	guestFailSafe = 2 * time.Minute
)

func guestBudget(op string) time.Duration {
	if op == "probe" || op == "read-image" {
		return guestFailSafe
	}
	return guestShortTry
}

// guestExit ends a reader whose request outlived its fail-safe; a test
// replaces it.
var guestExit = func(op string, budget time.Duration) {
	_, _ = fmt.Fprintf(os.Stderr, "follow reader: %s did not finish within %s\n", op, budget)
	os.Exit(124)
}

// watchdog ends the process when an armed request does not finish. Go
// does not die on SIGALRM, so it is a timer that exits.
type watchdog struct {
	mu    sync.Mutex
	gen   uint64
	timer *time.Timer
	scale time.Duration // tests shrink the budgets; zero means real ones
}

func (w *watchdog) arm(op string) {
	budget := guestBudget(op)
	wait := budget
	if w.scale > 0 {
		wait = w.scale
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.gen++
	gen := w.gen
	if w.timer != nil {
		w.timer.Stop()
	}
	w.timer = time.AfterFunc(wait, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.gen == gen {
			guestExit(op, budget)
		}
	})
}

func (w *watchdog) disarm() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.gen++
	if w.timer != nil {
		w.timer.Stop()
	}
}

// GuestMain runs the reader with args after GuestReaderArgument: no
// argument answers one request read from stdin; --stream answers one
// request per line until stdin ends.
func GuestMain(args []string) int {
	return serveGuest(os.Stdin, os.Stdout, len(args) == 1 && args[0] == guestStreamArgument, &watchdog{})
}

func serveGuest(in io.Reader, out io.Writer, stream bool, dog *watchdog) int {
	w := bufio.NewWriter(out)
	if !stream {
		dog.arm("read") // the request itself arrives within the short try
		data, err := io.ReadAll(io.LimitReader(in, guestRequestBytes))
		if err != nil {
			return 1
		}
		_, _ = w.Write(guestReply(data, false, dog))
		if w.Flush() != nil {
			return 1
		}
		dog.disarm()
		return 0
	}
	lines := bufio.NewReader(in)
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 0 {
			reply := append(guestReply(line, true, dog), '\n')
			if _, werr := w.Write(reply); werr != nil || w.Flush() != nil {
				return 1
			}
			dog.disarm()
		}
		if err == io.EOF {
			return 0
		}
		if err != nil {
			return 1
		}
	}
}

// guestReply answers one request; a test's guest fixture replaces it.
var guestReply = guestAnswer

// guestAnswer handles one request. Unknown fields are ignored, so a newer
// host may add some; an unknown operation is a refusal. Each refusal names
// the direct-path remedy; a framed reply echoes the request's number.
func guestAnswer(data []byte, numbered bool, dog *watchdog) []byte {
	var req guestRequest
	var result any
	err := json.Unmarshal(data, &req)
	if err == nil {
		dog.arm(req.Op)
		result, err = handleGuest(req)
	}
	if err != nil {
		text := err.Error()
		if !errors.As(err, new(*container.FolderError)) {
			text += "; use the direct path within a current grant (symlink components are refused)"
		}
		result = struct {
			Error string `json:"error"`
		}{text}
	}
	encoded, err := json.Marshal(result)
	if err == nil && numbered {
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(encoded, &fields); err == nil {
			fields["number"], _ = json.Marshal(req.Number)
			encoded, err = json.Marshal(fields)
		}
	}
	if err != nil {
		return fmt.Appendf(nil, `{"number":%d,"error":"follow reader reply could not be encoded"}`, req.Number)
	}
	return encoded
}

func handleGuest(req guestRequest) (any, error) {
	switch req.Op {
	case "read":
		return guestRead(req)
	case "probe":
		return guestProbe(req)
	case "list":
		return guestList(req)
	case "read-image":
		return guestReadImage(req)
	}
	return nil, errors.New("unknown follow operation")
}

func cleanAbsolute(p string) bool { return filepath.IsAbs(p) && filepath.Clean(p) == p }

// inside is the reader's own component-wise containment: p is root or
// below it.
func inside(p, root string) bool {
	return p == root || strings.HasPrefix(p, strings.TrimRight(root, "/")+"/")
}

// guestOpen opens req.Path below the place of its longest containing grant, and
// inside the navigation root when one is given, by pinned descriptors that
// refuse every symlink component. Only a listing may open a directory, the
// grant itself included.
func guestOpen(req guestRequest, directory bool) (*os.File, error) {
	path, boundary := req.Path, req.NavigationRoot
	if boundary != "" && (!cleanAbsolute(boundary) || !inside(path, boundary)) {
		return nil, errors.New("path leaves its navigation root")
	}
	if !cleanAbsolute(path) {
		return nil, errors.New("an absolute, clean path is required")
	}
	root := ""
	for _, r := range req.Roots {
		if cleanAbsolute(r) && inside(path, r) && len(r) > len(root) {
			root = r
		}
	}
	if root == "" {
		return nil, errors.New("path is outside the current space grants")
	}
	// Search-only directory handles: an execute-only ancestor still works.
	fd, err := unix.Open("/", navigationDirectoryFlags(), 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: "/", Err: err}
	}
	walk := func(name string, flags int) error {
		next, err := unix.Openat(fd, name, flags, 0)
		_ = unix.Close(fd)
		fd = -1
		if err != nil {
			return &os.PathError{Op: "open", Path: name, Err: err}
		}
		fd = next
		return nil
	}
	defer func() {
		if fd >= 0 {
			_ = unix.Close(fd)
		}
	}()
	for _, part := range strings.Split(vmapi.GuestPath(req.Roots, root), "/") {
		if part != "" {
			if err := walk(part, navigationDirectoryFlags()); errors.Is(err, unix.ENOENT) {
				missing := &container.FolderError{Space: req.Space, Label: "file", Path: path, Share: root, NotLive: true}
				if directory {
					missing.Label = "folder"
				}
				return nil, missing
			} else if err != nil {
				return nil, err
			}
		}
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(path, root), "/")
	if rest == "" {
		if !directory {
			return nil, errors.New("select a regular file, not the grant directory")
		}
		if err := walk(".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC); err != nil {
			return nil, err
		}
	} else {
		parts := strings.Split(rest, "/")
		for _, part := range parts[:len(parts)-1] {
			if err := walk(part, navigationDirectoryFlags()); err != nil {
				return nil, err
			}
		}
		flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
		if directory {
			flags |= unix.O_DIRECTORY
		}
		if err := walk(parts[len(parts)-1], flags); err != nil {
			return nil, err
		}
	}
	f := os.NewFile(uintptr(fd), path)
	fd = -1
	return f, nil
}

// ReadSharedDir lists path, a folder of the computer in one of shares, below its
// share's place in the VM. It follows no symlink.
func ReadSharedDir(shares []string, path string) ([]os.DirEntry, error) {
	f, err := guestOpen(guestRequest{Path: path, Roots: shares}, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return f.ReadDir(-1)
}

// guestRegular opens req.Path as a regular file.
func guestRegular(req guestRequest) (*os.File, os.FileInfo, error) {
	f, err := guestOpen(req, false)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("select a readable regular file")
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

func guestRead(req guestRequest) (any, error) {
	started := time.Now()
	f, info, err := guestRegular(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return snapshotOpen(f, info, req.Query, started)
}

func guestReadImage(req guestRequest) (any, error) {
	f, _, err := guestRegular(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, imageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > imageBytes {
		return nil, errImageTooLarge
	}
	sum := sha256.Sum256(data)
	return struct {
		Image string `json:"image"`
		Size  int    `json:"size"`
		Hash  string `json:"hash"`
	}{base64.StdEncoding.EncodeToString(data), len(data), hex.EncodeToString(sum[:])}, nil
}

// guestListLimit is the most entries a listing returns, as the host accepts.
const guestListLimit = 512

func guestList(req guestRequest) (any, error) {
	f, err := guestOpen(req, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	entries, err := guestListEntries(f, req.Prefix)
	if err != nil {
		return nil, err
	}
	return struct {
		Entries []string `json:"entries"`
	}{entries}, nil
}

func guestListEntries(f *os.File, prefix string) ([]string, error) {
	entries := []string{}
	for len(entries) < guestListLimit {
		batch, err := f.ReadDir(guestListLimit)
		if err != nil && err != io.EOF {
			return nil, err
		}
		for _, e := range batch {
			name := e.Name()
			switch {
			case !strings.HasPrefix(name, prefix),
				strings.ContainsAny(name, "\t\r\n"),
				strings.HasPrefix(name, ".") && !strings.HasPrefix(prefix, "."),
				e.Type()&os.ModeSymlink != 0:
				continue
			case e.IsDir():
				entries = append(entries, name+"/")
			case e.Type().IsRegular():
				entries = append(entries, name)
			default:
				continue
			}
			if len(entries) >= guestListLimit {
				break
			}
		}
		if err == io.EOF || len(batch) == 0 {
			break
		}
	}
	sort.Strings(entries)
	return entries, nil
}

// guestProbeLimit is the most navigation targets one probe measures.
const guestProbeLimit = 64

// guestProbe checks each path on its own, against the grants and the
// navigation root, by opening it as a regular file; it reads no content.
func guestProbe(req guestRequest) (any, error) {
	if len(req.Paths) > guestProbeLimit {
		return nil, errors.New("too many navigation targets")
	}
	probes := make(map[string]string, len(req.Paths))
	for _, path := range req.Paths {
		one := req
		one.Path = path
		f, _, err := guestRegular(one)
		if err != nil {
			probes[path] = err.Error()
			continue
		}
		_ = f.Close()
		probes[path] = ""
	}
	return struct {
		Probes map[string]string `json:"probes"`
	}{probes}, nil
}
