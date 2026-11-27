package session

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// ownerReader checks, from the VM and outside the box's sandbox, whether the
// program that ran `open-url --callback-port P` holds the port's listener and
// a given accepted connection. It reads only the pinned box run's processes:
// stat, status, cgroup, ns links, net/tcp* and the names of fd entries. It
// never opens what a descriptor points to, writes, signals or traces.
type ownerReader struct {
	proc    string // "/proc"; tests use a stand-in tree
	procFS  bool   // require a real procfs at proc
	run     RunIdentity
	runTick uint64
}

func newOwnerReader(run RunIdentity) *ownerReader {
	return &ownerReader{proc: "/proc", procFS: true, run: run}
}

func outcomeOf(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, os.ErrPermission):
		return "refused"
	case errors.Is(err, os.ErrNotExist), errors.Is(err, unix.ESRCH):
		return "gone"
	}
	return "error"
}

func (r *ownerReader) path(parts ...string) string {
	return filepath.Join(append([]string{r.proc}, parts...)...)
}

func (r *ownerReader) entry(pid int) (procEntry, error) {
	raw, err := os.ReadFile(r.path(strconv.Itoa(pid), "stat"))
	if err != nil {
		return procEntry{}, err
	}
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

func (r *ownerReader) nspid(pid int) ([]int, error) {
	f, err := os.Open(r.path(strconv.Itoa(pid), "status"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	s := bufio.NewScanner(f)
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

// pinRun checks the run's task is still that container's task: its cgroup
// names the container ID, and its start tick has not changed since pinning.
func (r *ownerReader) pinRun() error {
	if !r.run.Valid() {
		return errors.New("run identity unavailable")
	}
	if r.procFS {
		var st unix.Statfs_t
		if err := unix.Statfs(r.proc, &st); err != nil || st.Type != unix.PROC_SUPER_MAGIC {
			return errors.New("not a procfs")
		}
	}
	e, err := r.entry(r.run.PID)
	if err != nil {
		return err
	}
	if r.runTick != 0 && e.tick != r.runTick {
		return os.ErrNotExist
	}
	cgroup, err := os.ReadFile(r.path(strconv.Itoa(r.run.PID), "cgroup"))
	if err != nil {
		return err
	}
	if !bytes.Contains(cgroup, []byte(r.run.ContainerID)) {
		return errors.New("task is not in the box container")
	}
	r.runTick = e.tick
	return nil
}

// descendants lists the run task and every process below it. Only these are
// ever candidates, so a process of another box is never read further, even
// when its PIDs and start time match.
func (r *ownerReader) descendants() (map[int]procEntry, error) {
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
		e, err := r.entry(pid)
		if err != nil {
			continue // exited while listing
		}
		all[pid] = e
		children[e.ppid] = append(children[e.ppid], pid)
	}
	out := make(map[int]procEntry)
	queue := []int{r.run.PID}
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

// find selects the run's process that the box sees as p, optionally in the
// PID namespace named by nsLink; start reports whether the views' start
// times agree.
func (r *ownerReader) find(procs map[int]procEntry, p boxProcess, nsLink string) (procEntry, string, string) {
	var candidates []procEntry
	for pid, e := range procs {
		ns, err := r.nspid(pid)
		if err != nil || ns[len(ns)-1] != p.PID {
			continue
		}
		if nsLink != "" {
			if link, err := os.Readlink(r.path(strconv.Itoa(pid), "ns", "pid")); err != nil || link != nsLink {
				continue
			}
		}
		e.nspid = ns
		candidates = append(candidates, e)
	}
	if len(candidates) > 1 {
		var same []procEntry
		for _, e := range candidates {
			if e.tick == p.Start {
				same = append(same, e)
			}
		}
		candidates = same
	}
	switch len(candidates) {
	case 0:
		return procEntry{}, "absent", ""
	case 1:
		start := "differ"
		if candidates[0].tick == p.Start {
			start = "match"
		}
		return candidates[0], "ok", start
	}
	return procEntry{}, "ambiguous", ""
}

// checkListener runs, after a person chose to receive the reply, the helper,
// caller, namespace and listener reads for port.
func (r *ownerReader) checkListener(bridge, helper boxProcess, port int) ownerReport {
	rep := ownerReport{Run: "unavailable"}
	if err := r.pinRun(); err != nil {
		if r.run.Valid() {
			rep.Run = outcomeOf(err)
		}
		return rep
	}
	rep.Run = "ok"
	procs, err := r.descendants()
	if err != nil {
		rep.Bridge = outcomeOf(err)
		return rep
	}
	b, found, _ := r.find(procs, bridge, "")
	if rep.Bridge = found; found != "ok" {
		return rep
	}
	rep.bridge = b
	pidns, err := os.Readlink(r.path(strconv.Itoa(b.pid), "ns", "pid"))
	if err != nil {
		rep.Helper = outcomeOf(err)
		return rep
	}
	h, found, start := r.find(procs, helper, pidns)
	if rep.Helper, rep.Start, rep.Levels = found, start, len(h.nspid); found != "ok" {
		return rep
	}
	c, ok := procs[h.ppid]
	if !ok {
		rep.Caller = "absent"
		return rep
	}
	rep.Caller, rep.caller = "ok", c
	rep.NetNS = r.sameNetNS(b.pid, c.pid)
	if rep.NetNS != "ok" {
		return rep
	}
	table, err := r.table(c.pid)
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
	held, err := r.holds(c.pid, inodes[0])
	if rep.Files = outcomeOf(err); err != nil {
		return rep
	}
	rep.Listen = held
	return rep
}

func (r *ownerReader) sameNetNS(a, b int) string {
	la, err := os.Readlink(r.path(strconv.Itoa(a), "ns", "net"))
	if err != nil {
		return outcomeOf(err)
	}
	lb, err := os.Readlink(r.path(strconv.Itoa(b), "ns", "net"))
	if err != nil {
		return outcomeOf(err)
	}
	if la != lb {
		return "mismatch"
	}
	return "ok"
}

// still reports whether a pinned process is the same one.
func (r *ownerReader) still(e procEntry) bool {
	now, err := r.entry(e.pid)
	return err == nil && now.tick == e.tick
}

// holds reports ok when inode is one of pid's descriptors, by fd entry names.
func (r *ownerReader) holds(pid int, inode uint64) (string, error) {
	dir := r.path(strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	want := fmt.Sprintf("socket:[%d]", inode)
	for _, e := range entries {
		link, err := os.Readlink(filepath.Join(dir, e.Name()))
		if err == nil && link == want {
			return "ok", nil
		}
		if errors.Is(err, os.ErrPermission) {
			return "", err
		}
	}
	return "mismatch", nil
}

// checkConnection verifies, before the bridge writes, that the bridge holds
// the client socket from local port and that the caller holds the accepted
// server side of exactly that connection. Until the caller accepts it keeps
// rechecking; it ends when the caller exits or ctx ends.
func (r *ownerReader) checkConnection(ctx context.Context, rep *ownerReport, port, local int) {
	rep.Client, rep.Accepted = "error", "error"
	for {
		if err := r.pinRun(); err != nil || !r.still(rep.caller) || !r.still(rep.bridge) {
			rep.Accepted = "gone"
			return
		}
		table, err := r.table(rep.caller.pid)
		if err != nil {
			rep.Table = outcomeOf(err)
			return
		}
		client := table.connection(local, port)
		if client == 0 {
			rep.Client = "absent"
			return
		}
		held, err := r.holds(rep.bridge.pid, client)
		if err != nil {
			rep.Files = outcomeOf(err)
			return
		}
		if rep.Client = held; held != "ok" {
			return
		}
		if server := table.connection(port, local); server != 0 {
			held, err := r.holds(rep.caller.pid, server)
			if err != nil {
				rep.Files = outcomeOf(err)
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

func (r *ownerReader) table(pid int) (tcpTable, error) {
	var out tcpTable
	for _, name := range []string{"tcp", "tcp6"} {
		raw, err := os.ReadFile(r.path(strconv.Itoa(pid), "net", name))
		if err != nil {
			if name == "tcp6" && errors.Is(err, os.ErrNotExist) {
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
