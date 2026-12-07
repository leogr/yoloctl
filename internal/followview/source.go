// Package followview owns file reads and the live file viewer. It never
// boots a VM or grants access; the CLI supplies the current grant authority.
package followview

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const WholeBytes = 2 << 20
const WindowBytes = 1 << 20

type Query struct {
	Offset   int64  `json:"offset"`
	Tail     bool   `json:"tail"`
	Previous string `json:"previous"`
}

type Snapshot struct {
	ReadNS        int64  `json:"read_ns"`
	ReceivedBytes int    `json:"-"`
	Size          int64  `json:"size"`
	Start         int64  `json:"start"`
	End           int64  `json:"end"`
	Large         bool   `json:"large"`
	Device        uint64 `json:"device"`
	Inode         uint64 `json:"inode"`
	MtimeNS       int64  `json:"mtime_ns"`
	Hash          string `json:"hash"`
	Key           string `json:"key"`
	Changed       bool   `json:"changed"`
	Data          []byte `json:"data,omitempty"`
	// Disk is the space disk the read was routed to ("" for a host file):
	// a ▶ Run chip in it binds to that disk.
	Disk string `json:"-"`
}

type Reader interface {
	Read(context.Context, Query) (Snapshot, error)
}

// HostReader follows the pinned absolute name, permitting ordinary host
// symlinks while refusing nonregular leaves without blocking on a FIFO.
type HostReader struct {
	Path string
	Root string
}

func (r HostReader) Read(ctx context.Context, q Query) (Snapshot, error) {
	started := time.Now()
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	var f *os.File
	var err error
	if r.Root != "" {
		f, err = openBounded(r.Path, r.Root)
	} else {
		f, err = os.OpenFile(r.Path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	}
	if err != nil {
		return Snapshot{}, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return Snapshot{}, err
	}
	if !info.Mode().IsRegular() {
		return Snapshot{}, errors.New("select a readable regular file")
	}
	s, err := snapshotOpen(f, info, q, started)
	if err != nil {
		return Snapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	return s, nil
}

// snapshotOpen reads the window q asks for from an opened regular file:
// the whole file up to WholeBytes, else one WindowBytes window at the
// clamped offset or the tail, trimmed to UTF-8 edges. Its key names exactly
// the bytes returned; only a changed read carries them. Both the host and
// the VM reader use it.
func snapshotOpen(f *os.File, info os.FileInfo, q Query, started time.Time) (Snapshot, error) {
	s := Snapshot{Size: info.Size(), Large: info.Size() > WholeBytes, MtimeNS: info.ModTime().UnixNano()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		s.Device, s.Inode = uint64(st.Dev), uint64(st.Ino)
	}
	count := WholeBytes
	if s.Large {
		count = WindowBytes
		s.Start = min(max(q.Offset, 0), max(0, s.Size-WindowBytes))
		if q.Tail {
			s.Start = max(0, s.Size-WindowBytes)
		}
	}
	data := make([]byte, min(int64(count), max(0, s.Size-s.Start)))
	n, err := f.ReadAt(data, s.Start)
	if err != nil && err != io.EOF {
		return Snapshot{}, err
	}
	data = data[:n]
	if s.Large {
		data, s.Start = trimWindow(data, s.Start, s.Size)
	}
	s.End = s.Start + int64(len(data))
	sum := sha256.Sum256(data)
	s.Hash = hex.EncodeToString(sum[:])
	s.Key = fmt.Sprintf("%d:%d:%d:%s", s.Start, s.End, boolInt(s.Large), s.Hash)
	s.Changed = s.Key != q.Previous
	if s.Changed {
		s.Data = data
	}
	s.ReadNS = time.Since(started).Nanoseconds()
	return s, nil
}
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
func trimWindow(data []byte, start, total int64) ([]byte, int64) {
	if start > 0 {
		skip := 0
		for skip < min(3, len(data)) && data[skip]&0xc0 == 0x80 {
			skip++
		}
		start += int64(skip)
		data = data[skip:]
	}
	if start+int64(len(data)) < total {
		i := max(0, len(data)-utf8.UTFMax)
		for i < len(data) {
			if !utf8.FullRune(data[i:]) {
				data = data[:i]
				break
			}
			_, n := utf8.DecodeRune(data[i:])
			i += n
		}
	}
	return data, start
}

// VMAccess describes the one space record selected for this operation.
// Remedy, when set, resolves the selected-build remedy after an attempt
// without a valid reply. It returns an empty string if no mismatch is known.
type VMAccess struct {
	Roots   []string
	Disk    string
	Backend string
	Remedy  func() string
}

// withRemedy adds access's build remedy to a reader attempt that ended
// without a valid reply. A caller's cancellation stays itself.
func withRemedy(ctx context.Context, err error, access VMAccess) error {
	if err == nil || access.Remedy == nil || ctx.Err() != nil {
		return err
	}
	if remedy := access.Remedy(); remedy != "" && ctx.Err() == nil {
		return fmt.Errorf("%w; %s", err, remedy)
	}
	return err
}

type Authority func(context.Context) (VMAccess, error)
type Command func(context.Context, ...string) *exec.Cmd

type VMReader struct {
	Root      string
	Path      string
	Authority Authority
	Command   Command
	session   *viewSession
	// ReadBudget bounds one Read; zero means readTry. Tests that make single
	// reads under load give it their own fail-safe instead.
	ReadBudget time.Duration
}

// readTry bounds one Read. Follow rechecks on its next poll even when a try
// fails, so a slow try costs one refresh, not the view.
const readTry = 7 * time.Second

type guestRequest struct {
	Number uint64 `json:"number,omitempty"`
	Query
	Op             string   `json:"op"`
	Path           string   `json:"path"`
	Roots          []string `json:"roots"`
	Prefix         string   `json:"prefix,omitempty"`
	NavigationRoot string   `json:"navigation_root,omitempty"`
	Paths          []string `json:"paths,omitempty"`
}
type guestResponse struct {
	Number uint64 `json:"number,omitempty"`
	Snapshot
	Image   string            `json:"image,omitempty"` // read-image: the picture's bytes, base64
	Entries []string          `json:"entries"`
	Probes  map[string]string `json:"probes,omitempty"`
	Error   string            `json:"error"`
}

func (r VMReader) Read(ctx context.Context, q Query) (Snapshot, error) {
	budget := r.ReadBudget
	if budget <= 0 {
		budget = readTry
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if r.session != nil {
		r.session.mu.Lock()
		defer r.session.mu.Unlock()
		if r.session.closed {
			return Snapshot{}, os.ErrClosed
		}
	}
	snapshot, retry, err := r.readOnce(ctx, q)
	if retry && ctx.Err() == nil {
		snapshot, _, err = r.readOnce(ctx, q)
	}
	return snapshot, err
}

func (r VMReader) readOnce(ctx context.Context, q Query) (Snapshot, bool, error) {
	access, err := r.Authority(ctx)
	if err != nil {
		if r.session != nil {
			r.session.drop(ctx)
		}
		return Snapshot{}, false, err
	}
	conn := r.session
	if conn != nil && conn.process != nil && (access.Backend != "firecracker" || access.Disk != conn.disk) {
		conn.drop(ctx)
	}
	req := guestRequest{Op: "read", Path: r.Path, Query: q}
	kept := conn != nil && access.Backend == "firecracker"
	reused := kept && conn.process != nil
	if kept {
		conn.number++
		req.Number = conn.number
	}
	input, err := r.requestBytes(req, access.Roots)
	if err != nil {
		return Snapshot{}, false, err
	}
	var result guestResponse
	if kept {
		if !reused {
			conn.process, err = startViewProcess(r.Command, ctx)
			if err != nil {
				return Snapshot{}, false, err
			}
			conn.disk = access.Disk
		}
		result, err = conn.process.exchange(ctx, input, req.Number)
	} else {
		result, err = r.finite(ctx, input, replyLimit)
	}
	if err == nil && result.Error != "" {
		return Snapshot{}, false, errors.New(result.Error)
	}
	if err == nil {
		err = checkSnapshot(result.Snapshot, q)
	}
	if err != nil {
		if kept {
			process := conn.process
			conn.drop(ctx)
			if detail := strings.TrimSpace(process.diagnostic.String()); detail != "" && ctx.Err() == nil {
				err = fmt.Errorf("%w: %s", err, detail)
			}
		}
		return Snapshot{}, reused, withRemedy(ctx, err, access)
	}
	result.Disk = access.Disk
	return result.Snapshot, false, nil
}

func checkSnapshot(s Snapshot, q Query) error {
	expectedKey := fmt.Sprintf("%d:%d:%d:%s", s.Start, s.End, boolInt(s.Large), s.Hash)
	digest, decodeErr := hex.DecodeString(s.Hash)
	if decodeErr != nil || len(digest) != sha256.Size || s.Key != expectedKey || (!s.Changed && s.Key != q.Previous) {
		return errors.New("invalid follow change signature")
	}
	if s.Size < 0 || s.Start < 0 || s.End < s.Start || s.End > s.Size || s.End-s.Start > WholeBytes || (s.Large && s.End-s.Start > WindowBytes) {
		return errors.New("invalid follow file bounds")
	}
	if s.Changed {
		sum := sha256.Sum256(s.Data)
		if s.End-s.Start != int64(len(s.Data)) || hex.EncodeToString(sum[:]) != s.Hash {
			return errors.New("follow payload hash/bounds mismatch")
		}
	} else if len(s.Data) != 0 {
		return errors.New("unchanged follow response carried data")
	}
	return nil
}
func (r VMReader) List(ctx context.Context, path, prefix string) ([]string, error) {
	result, access, err := r.call(ctx, guestRequest{Op: "list", Path: path, Prefix: prefix}, replyLimit)
	if err != nil {
		return nil, err
	}
	if len(result.Entries) > 512 {
		return nil, withRemedy(ctx, errors.New("too many follow completion entries"), access)
	}
	for _, entry := range result.Entries {
		if entry == "" || strings.ContainsAny(strings.TrimSuffix(entry, "/"), "/\t\r\n") || !strings.HasPrefix(entry, prefix) {
			return nil, withRemedy(ctx, errors.New("invalid follow completion entry"), access)
		}
	}
	sort.Strings(result.Entries)
	return result.Entries, nil
}

const replyLimit = 3 << 20

// call returns the grant lookup with a decoded reply so the operation can
// use the same remedy if its payload validation fails.
func (r VMReader) call(ctx context.Context, req guestRequest, limit int) (guestResponse, VMAccess, error) {
	access, err := r.Authority(ctx)
	if err != nil {
		return guestResponse{}, VMAccess{}, err
	}
	input, err := r.requestBytes(req, access.Roots)
	if err != nil {
		return guestResponse{}, VMAccess{}, err
	}
	result, err := r.finite(ctx, input, limit)
	if err != nil {
		return guestResponse{}, VMAccess{}, withRemedy(ctx, err, access)
	}
	if result.Error != "" {
		return guestResponse{}, VMAccess{}, errors.New(result.Error)
	}
	return result, access, nil
}

func (r VMReader) requestBytes(req guestRequest, roots []string) ([]byte, error) {
	allowed := false
	paths := []string{req.Path}
	if req.Op == "probe" {
		paths = req.Paths
	}
	for _, path := range paths {
		for _, root := range roots {
			if Within(path, root) {
				allowed = true
				break
			}
		}
	}
	if !allowed {
		return nil, errors.New("path is outside the current space grants")
	}
	if r.Root != "" {
		req.NavigationRoot = r.Root
	}
	if req.NavigationRoot != "" && (!Within(req.Path, req.NavigationRoot)) {
		return nil, errors.New("path is outside its navigation root")
	}
	req.Roots = roots
	input, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if len(input) > 1<<20 {
		return nil, errors.New("follow request too large")
	}
	return input, nil
}

func (r VMReader) finite(ctx context.Context, input []byte, limit int) (guestResponse, error) {
	var result guestResponse
	cmd := r.Command(ctx, GuestReaderArgs(false)...)
	ownReaderGroup(cmd)
	output := &boundedBuffer{limit: limit}
	diagnostic := &boundedBuffer{limit: 4096}
	err := runVMReaderCommand(ctx, cmd, input, output, diagnostic, vmReaderDrainFailSafe)
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err != nil {
		return result, fmt.Errorf("VM file reader: %w: %s", err, strings.TrimSpace(diagnostic.String()))
	}
	if output.overflow {
		return result, errors.New("VM file reader response too large")
	}
	return decodeResponse(output.text)
}

func decodeResponse(data []byte) (guestResponse, error) {
	var result guestResponse
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&result); err != nil {
		return result, fmt.Errorf("VM file reader response: %w", err)
	}
	result.ReceivedBytes = len(data)
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return result, errors.New("extra VM file reader response")
	}
	return result, nil
}

func ownReaderGroup(cmd *exec.Cmd) {
	// Own the shell/SSH client group; cancellation must not leave its
	// reader descendants holding the response pipes after this view closes.
	attr := syscall.SysProcAttr{}
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
	}
	attr.Setpgid, attr.Pgid = true, 0
	cmd.SysProcAttr = &attr
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		if errors.Is(err, unix.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
func Within(path, root string) bool {
	if !filepath.IsAbs(path) || !filepath.IsAbs(root) {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type boundedBuffer struct {
	text     []byte
	limit    int
	overflow bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	left := max(0, b.limit-len(b.text))
	b.text = append(b.text, p[:min(left, n)]...)
	b.overflow = b.overflow || n > left
	return n, nil
}
func (b *boundedBuffer) String() string { return string(b.text) }
