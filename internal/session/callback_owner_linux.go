package session

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// ownerReader checks, from the VM and outside the box's sandbox, whether the
// program that ran `open-url --callback-port P` holds the port's listener and
// a given accepted connection. It reads only the pinned box run's processes,
// each through a handle opened on its /proc directory: stat, status, cgroup,
// ns links, net/tcp* and the names of fd entries. It never opens what a
// descriptor points to, writes, signals or traces.
type ownerReader struct {
	proc   string // "/proc"; tests use a stand-in tree
	procFS bool   // require a real procfs at proc
	run    RunIdentity
}

// errReplaced reports a pinned process whose start tick changed.
var errReplaced = errors.New("process replaced")

func newOwnerReader(run RunIdentity) *ownerReader {
	return &ownerReader{proc: "/proc", procFS: true, run: run}
}

func outcomeOf(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, errReplaced):
		return "replaced"
	case errors.Is(err, os.ErrPermission):
		return "refused"
	case errors.Is(err, os.ErrNotExist), errors.Is(err, unix.ESRCH):
		return "gone"
	}
	return "error"
}

// gone reports evidence that a pinned process exited or was replaced.
func gone(err error) bool {
	return errors.Is(err, errReplaced) || errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH)
}

func (r *ownerReader) path(parts ...string) string {
	return filepath.Join(append([]string{r.proc}, parts...)...)
}

func parseStat(pid int, raw []byte) (procEntry, error) {
	i := bytes.LastIndexByte(raw, ')')
	if i < 0 {
		return procEntry{}, errors.New("invalid process stat")
	}
	fields := strings.Fields(string(raw[i+1:]))
	if len(fields) < 20 {
		return procEntry{}, errors.New("short process stat")
	}
	ppid, err1 := strconv.Atoi(fields[1])
	tick, err2 := strconv.ParseUint(fields[19], 10, 64)
	if err1 != nil || err2 != nil {
		return procEntry{}, errors.New("invalid process stat")
	}
	return procEntry{pid: pid, ppid: ppid, tick: tick}, nil
}

func parseNSpid(pid int, raw []byte) ([]int, error) {
	s := bufio.NewScanner(bytes.NewReader(raw))
	for s.Scan() {
		if rest, ok := strings.CutPrefix(s.Text(), "NSpid:"); ok {
			var out []int
			for _, v := range strings.Fields(rest) {
				n, err := strconv.Atoi(v)
				if err != nil {
					return nil, errors.New("invalid NSpid")
				}
				out = append(out, n)
			}
			if len(out) == 0 || out[0] != pid {
				return nil, errors.New("invalid NSpid")
			}
			return out, nil
		}
	}
	return nil, errors.New("no NSpid")
}

// procHandle is a process pinned by an open handle on its /proc directory and
// its start tick; every read goes through the handle, so a reused PID never
// answers for it.
type procHandle struct {
	pid  int
	dir  int
	tick uint64
}

// pin opens pid's /proc directory and checks that it is still the process
// seen with tick.
func (r *ownerReader) pin(pid int, tick uint64) (*procHandle, error) {
	fd, err := unix.Open(r.path(strconv.Itoa(pid)), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: strconv.Itoa(pid), Err: err}
	}
	h := &procHandle{pid: pid, dir: fd, tick: tick}
	if err := h.still(); err != nil {
		h.close()
		return nil, err
	}
	return h, nil
}

func (h *procHandle) close() {
	if h != nil && h.dir >= 0 {
		_ = unix.Close(h.dir)
		h.dir = -1
	}
}

func (h *procHandle) read(name string) ([]byte, error) {
	fd, err := unix.Openat(h.dir, name, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, 8<<20))
}

func (h *procHandle) readlink(name string) (string, error) {
	buf := make([]byte, 512)
	n, err := unix.Readlinkat(h.dir, name, buf)
	if err != nil {
		return "", &os.PathError{Op: "readlink", Path: name, Err: err}
	}
	return string(buf[:n]), nil
}

func (h *procHandle) entry() (procEntry, error) {
	raw, err := h.read("stat")
	if err != nil {
		return procEntry{}, err
	}
	return parseStat(h.pid, raw)
}

// still reports nil while the pinned process is the same one.
func (h *procHandle) still() error {
	e, err := h.entry()
	if err != nil {
		return err
	}
	if e.tick != h.tick {
		return errReplaced
	}
	return nil
}

// holds reports ok when inode is one of the process's descriptors, by the
// names of its fd entries only.
func (h *procHandle) holds(inode uint64) (string, error) {
	fd, err := unix.Openat(h.dir, "fd", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", &os.PathError{Op: "open", Path: "fd", Err: err}
	}
	dir := os.NewFile(uintptr(fd), "fd")
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return "", err
	}
	want := fmt.Sprintf("socket:[%d]", inode)
	buf := make([]byte, 128)
	for _, name := range names {
		n, err := unix.Readlinkat(fd, name, buf)
		if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
			return "", &os.PathError{Op: "readlink", Path: "fd", Err: err}
		}
		if err == nil && string(buf[:n]) == want {
			return "ok", nil
		}
	}
	return "mismatch", nil
}

// pinnedProcesses are the handles one approved check keeps until its verdict.
type pinnedProcesses struct {
	run, bridge, caller *procHandle
}

func (p *pinnedProcesses) close() {
	for _, h := range []*procHandle{p.run, p.bridge, p.caller} {
		h.close()
	}
	*p = pinnedProcesses{}
}

// clockTicks is USER_HZ, the unit of a /proc stat start time.
const clockTicks = 100

// pinRun pins the run's task and checks that it is this container's task
// started when the starter's inspect said: its cgroup names the container
// ID, and its start (boot time + tick) is within two seconds of StartedAt.
func (r *ownerReader) pinRun() (*procHandle, string) {
	if !r.run.Valid() {
		return nil, "unavailable"
	}
	if r.procFS {
		var st unix.Statfs_t
		if err := unix.Statfs(r.proc, &st); err != nil || st.Type != unix.PROC_SUPER_MAGIC {
			return nil, "error"
		}
	}
	raw, err := os.ReadFile(r.path(strconv.Itoa(r.run.PID), "stat"))
	if err != nil {
		return nil, outcomeOf(err)
	}
	e, err := parseStat(r.run.PID, raw)
	if err != nil {
		return nil, "error"
	}
	h, err := r.pin(r.run.PID, e.tick)
	if err != nil {
		return nil, outcomeOf(err)
	}
	cgroup, err := h.read("cgroup")
	if err != nil || !bytes.Contains(cgroup, []byte(r.run.ContainerID)) {
		h.close()
		if err != nil {
			return nil, outcomeOf(err)
		}
		return nil, "mismatch"
	}
	started, err := time.Parse(time.RFC3339Nano, r.run.StartedAt)
	boot, berr := r.bootTime()
	if err != nil || berr != nil {
		h.close()
		return nil, "inconclusive"
	}
	task := boot.Add(time.Duration(e.tick) * time.Second / clockTicks)
	if d := task.Sub(started); d > 2*time.Second || d < -2*time.Second {
		h.close()
		return nil, "mismatch"
	}
	return h, "ok"
}

func (r *ownerReader) bootTime() (time.Time, error) {
	raw, err := os.ReadFile(r.path("stat"))
	if err != nil {
		return time.Time{}, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			secs, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return time.Time{}, err
			}
			return time.Unix(secs, 0), nil
		}
	}
	return time.Time{}, errors.New("no btime")
}

// descendants lists the run task and every process below it. Only these are
// ever candidates, so a process of another box is never read further, even
// when its PIDs and start time match.
func (r *ownerReader) descendants(run *procHandle) (map[int]procEntry, error) {
	dirs, err := os.ReadDir(r.proc)
	if err != nil {
		return nil, err
	}
	all := make(map[int]procEntry)
	children := make(map[int][]int)
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(r.path(d.Name(), "stat"))
		if err != nil {
			continue // exited while listing
		}
		e, err := parseStat(pid, raw)
		if err != nil {
			continue
		}
		all[pid] = e
		children[e.ppid] = append(children[e.ppid], pid)
	}
	out := make(map[int]procEntry)
	if e, ok := all[run.pid]; !ok || e.tick != run.tick {
		return nil, errReplaced
	}
	queue := []int{run.pid}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if e, ok := all[pid]; ok {
			if _, seen := out[pid]; seen {
				continue
			}
			out[pid] = e
			queue = append(queue, children[pid]...)
		}
	}
	return out, nil
}

// find pins the run's process that the box sees as p, in the PID namespace
// named by nsLink when given. The innermost NSpid and the start tick must
// both match; a PID match with another start time is inconclusive.
func (r *ownerReader) find(procs map[int]procEntry, p boxProcess, nsLink string) (*procHandle, []int, string) {
	var byPID, both []procEntry
	for pid, e := range procs {
		raw, err := os.ReadFile(r.path(strconv.Itoa(pid), "status"))
		if err != nil {
			continue
		}
		ns, err := parseNSpid(pid, raw)
		if err != nil || ns[len(ns)-1] != p.PID {
			continue
		}
		if nsLink != "" {
			if link, err := os.Readlink(r.path(strconv.Itoa(pid), "ns", "pid")); err != nil || link != nsLink {
				continue
			}
		}
		e.nspid = ns
		byPID = append(byPID, e)
		if e.tick == p.Start {
			both = append(both, e)
		}
	}
	switch {
	case len(byPID) == 0:
		return nil, nil, "absent"
	case len(both) == 0:
		return nil, nil, "inconclusive" // same PID, start times not comparable or different
	case len(both) > 1:
		return nil, nil, "ambiguous"
	}
	h, err := r.pin(both[0].pid, both[0].tick)
	if err != nil {
		return nil, nil, outcomeOf(err)
	}
	return h, both[0].nspid, "ok"
}

// checkListener runs, after a person chose to receive the reply, the run,
// bridge, helper, caller, namespace and listener reads for port. The run,
// bridge and caller stay pinned in the report for the connection check.
func (r *ownerReader) checkListener(bridge, helper boxProcess, port int) ownerReport {
	var rep ownerReport
	run, outcome := r.pinRun()
	if rep.Run = outcome; run == nil {
		return rep
	}
	rep.pins.run = run
	procs, err := r.descendants(run)
	if err != nil {
		rep.Bridge = outcomeOf(err)
		return rep
	}
	b, _, found := r.find(procs, bridge, "")
	if rep.Bridge = found; b == nil {
		return rep
	}
	rep.pins.bridge = b
	pidns, err := b.readlink("ns/pid")
	if err != nil {
		rep.Helper = outcomeOf(err)
		return rep
	}
	h, nspid, found := r.find(procs, helper, pidns)
	if rep.Helper, rep.Levels = found, len(nspid); h == nil {
		return rep
	}
	defer h.close()
	rep.Start = "match"
	he, err := h.entry()
	if err == nil {
		err = h.still()
	}
	if err != nil {
		rep.Caller = "inconclusive"
		return rep
	}
	ce, ok := procs[he.ppid]
	if !ok {
		rep.Caller = "absent"
		return rep
	}
	c, err := r.pin(ce.pid, ce.tick)
	if err != nil {
		rep.Caller = outcomeOf(err)
		return rep
	}
	rep.Caller, rep.pins.caller = "ok", c
	// The helper still waits for its answer, so its parent cannot have
	// changed while it was read.
	if err := h.still(); err != nil {
		rep.Caller = "inconclusive"
		return rep
	}
	rep.NetNS = sameNetNS(b, c)
	if rep.NetNS != "ok" {
		return rep
	}
	table, err := c.table()
	if rep.Table = outcomeOf(err); err != nil {
		return rep
	}
	inodes := table.listeners(port)
	switch {
	case len(inodes) == 0:
		rep.Listen = "absent"
		return rep
	case len(inodes) > 1:
		rep.Listen = "ambiguous"
		return rep
	}
	held, err := c.holds(inodes[0])
	if rep.Files = outcomeOf(err); err != nil {
		return rep
	}
	rep.Listen = held
	if err := r.continuity(&rep); err != "" {
		rep.Listen = err
	}
	return rep
}

// continuity re-checks the pins after a read: "" when all are unchanged.
func (r *ownerReader) continuity(rep *ownerReport) string {
	if err := rep.pins.run.still(); err != nil {
		rep.Run = outcomeOf(err)
		return "inconclusive"
	}
	if err := rep.pins.bridge.still(); err != nil {
		rep.Bridge = outcomeOf(err)
		return "inconclusive"
	}
	if err := rep.pins.caller.still(); err != nil {
		if gone(err) {
			return "gone"
		}
		rep.Caller = outcomeOf(err)
		return "inconclusive"
	}
	return ""
}

func sameNetNS(a, b *procHandle) string {
	la, err := a.readlink("ns/net")
	if err != nil {
		return outcomeOf(err)
	}
	lb, err := b.readlink("ns/net")
	if err != nil {
		return outcomeOf(err)
	}
	if la != lb {
		return "mismatch"
	}
	return "ok"
}

// checkConnection verifies, before the bridge writes, that the bridge holds
// the client socket from local port and that the caller holds the accepted
// server side of exactly that connection, then re-checks every pin. Until
// the caller accepts it keeps rechecking. "gone" means the caller exited or
// was replaced; a run or bridge that cannot be read is inconclusive.
func (r *ownerReader) checkConnection(ctx context.Context, rep *ownerReport, port, local int) {
	for {
		if v := r.continuity(rep); v != "" {
			rep.Accepted = v
			return
		}
		table, err := rep.pins.caller.table()
		if err != nil {
			rep.Table, rep.Accepted = outcomeOf(err), "inconclusive"
			return
		}
		client := table.connection(local, port)
		if client == 0 {
			rep.Client, rep.Accepted = "absent", "inconclusive"
			return
		}
		held, err := rep.pins.bridge.holds(client)
		if err != nil {
			rep.Files, rep.Accepted = outcomeOf(err), "inconclusive"
			return
		}
		if rep.Client = held; held != "ok" {
			rep.Accepted = "inconclusive"
			return
		}
		if server := table.connection(port, local); server != 0 {
			held, err := rep.pins.caller.holds(server)
			if err != nil {
				rep.Files, rep.Accepted = outcomeOf(err), "inconclusive"
				return
			}
			if v := r.continuity(rep); v != "" {
				rep.Accepted = v
				return
			}
			rep.Accepted = held
			return
		}
		select {
		case <-ctx.Done():
			rep.Accepted = "timeout"
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

type tcpEntry struct {
	local, remote string // hex address:port as in /proc/net/tcp*
	state         string
	inode         uint64
}

type tcpTable []tcpEntry

// table reads the TCP tables of the pinned process's network namespace.
func (h *procHandle) table() (tcpTable, error) {
	var out tcpTable
	for _, name := range []string{"net/tcp", "net/tcp6"} {
		raw, err := h.read(name)
		if err != nil {
			if name == "net/tcp6" && errors.Is(err, os.ErrNotExist) {
				continue // IPv6 disabled
			}
			return nil, err
		}
		lines := strings.Split(string(raw), "\n")
		for _, line := range lines[1:] {
			f := strings.Fields(line)
			if len(f) < 10 {
				continue
			}
			inode, err := strconv.ParseUint(f[9], 10, 64)
			if err != nil {
				continue
			}
			out = append(out, tcpEntry{local: f[1], remote: f[2], state: f[3], inode: inode})
		}
	}
	return out, nil
}

const (
	loopback4   = "0100007F"
	any4        = "00000000"
	loopback4v6 = "0000000000000000FFFF00000100007F"
	any6        = "00000000000000000000000000000000"
)

// listeners lists the LISTEN sockets that can receive a connection to
// 127.0.0.1:port: bound to it, to all IPv4 addresses, or to all IPv6
// addresses or the IPv4-mapped loopback (which may accept IPv4).
func (t tcpTable) listeners(port int) []uint64 {
	suffix := fmt.Sprintf(":%04X", port)
	seen := map[uint64]bool{}
	var out []uint64
	for _, e := range t {
		if e.state != "0A" || !strings.HasSuffix(e.local, suffix) || seen[e.inode] {
			continue
		}
		switch strings.TrimSuffix(e.local, suffix) {
		case loopback4, any4, loopback4v6, any6:
			seen[e.inode] = true
			out = append(out, e.inode)
		}
	}
	return out
}

// connection returns the inode of the ESTABLISHED loopback socket with that
// local and remote port (0 when absent or not yet accepted). A connection to
// 127.0.0.1 accepted by an IPv6 listener on all addresses is listed in tcp6
// with IPv4-mapped addresses.
func (t tcpTable) connection(local, remote int) uint64 {
	for _, addr := range []string{loopback4, loopback4v6} {
		l := fmt.Sprintf("%s:%04X", addr, local)
		r := fmt.Sprintf("%s:%04X", addr, remote)
		for _, e := range t {
			if e.state == "01" && e.local == l && e.remote == r {
				return e.inode
			}
		}
	}
	return 0
}
