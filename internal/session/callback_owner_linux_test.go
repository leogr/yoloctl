package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// procTree builds a stand-in /proc: no real process is read.
type procTree struct {
	t    *testing.T
	root string
}

type fakeProc struct {
	pid, ppid int
	tick      uint64
	nspid     []int
	cgroup    string
	pidns     string
	netns     string
	fds       []uint64 // socket inodes
	tcp       string   // rows after the header, or "" for none
}

const tcpHeader = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

func tcpRow(local, remote, state string, inode uint64) string {
	return fmt.Sprintf("   0: %s %s %s 00000000:00000000 00:00000000 00000000  1000        0 %d 1 0 0 10 0\n", local, remote, state, inode)
}

func (p procTree) add(f fakeProc) {
	dir := filepath.Join(p.root, fmt.Sprint(f.pid))
	for _, d := range []string{"ns", "fd", "net"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			p.t.Fatal(err)
		}
	}
	stat := fmt.Sprintf("%d (x) S %d", f.pid, f.ppid) + strings.Repeat(" 0", 17) + fmt.Sprintf(" %d 0 0\n", f.tick)
	ns := make([]string, len(f.nspid))
	for i, n := range f.nspid {
		ns[i] = fmt.Sprint(n)
	}
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			p.t.Fatal(err)
		}
	}
	write("stat", stat)
	write("status", "Name:\tx\nNSpid:\t"+strings.Join(ns, "\t")+"\n")
	write("cgroup", "0::"+f.cgroup+"\n")
	write("net/tcp", tcpHeader+f.tcp)
	for name, target := range map[string]string{"pid": f.pidns, "net": f.netns} {
		if err := os.Symlink(target, filepath.Join(dir, "ns", name)); err != nil {
			p.t.Fatal(err)
		}
	}
	for i, inode := range f.fds {
		if err := os.Symlink(fmt.Sprintf("socket:[%d]", inode), filepath.Join(dir, "fd", fmt.Sprint(i+3))); err != nil {
			p.t.Fatal(err)
		}
	}
}

const (
	boxID   = "1111111111111111111111111111111111111111111111111111111111111111"
	otherID = "2222222222222222222222222222222222222222222222222222222222222222"
	port    = 0x2F40 // 12096
)

// box run 100 → supervisor 101 → bridge 110 (box pid 7) and caller 120 (box
// pid 5) → helper 121 (box pid 9). Another box 200 has a process with the
// same box PIDs, start ticks and a listener on the same port.
func boxTree(t *testing.T, callerFDs []uint64, extra ...fakeProc) (*ownerReader, procTree) {
	p := procTree{t: t, root: t.TempDir()}
	listen := tcpRow("0100007F:2F40", "00000000:0000", "0A", 900)
	cg := "/default/" + boxID
	for _, f := range append([]fakeProc{
		{pid: 100, ppid: 1, tick: 50, nspid: []int{100, 1}, cgroup: cg, pidns: "pid:[1]", netns: "net:[1]"},
		{pid: 101, ppid: 100, tick: 51, nspid: []int{101, 2}, cgroup: cg, pidns: "pid:[1]", netns: "net:[1]"},
		{pid: 110, ppid: 101, tick: 60, nspid: []int{110, 7}, cgroup: cg, pidns: "pid:[1]", netns: "net:[2]", tcp: listen},
		{pid: 120, ppid: 101, tick: 70, nspid: []int{120, 5}, cgroup: cg, pidns: "pid:[1]", netns: "net:[2]", fds: callerFDs, tcp: listen},
		{pid: 121, ppid: 120, tick: 71, nspid: []int{121, 9}, cgroup: cg, pidns: "pid:[1]", netns: "net:[2]", tcp: listen},
		// Same namespace links on purpose: only the run's process tree keeps
		// these out.
		{pid: 200, ppid: 1, tick: 50, nspid: []int{200, 1}, cgroup: "/default/" + otherID, pidns: "pid:[1]", netns: "net:[2]"},
		{pid: 210, ppid: 200, tick: 60, nspid: []int{210, 7}, cgroup: "/default/" + otherID, pidns: "pid:[1]", netns: "net:[2]", tcp: listen},
		{pid: 220, ppid: 200, tick: 70, nspid: []int{220, 5}, cgroup: "/default/" + otherID, pidns: "pid:[1]", netns: "net:[2]", fds: []uint64{900}, tcp: listen},
		{pid: 221, ppid: 220, tick: 71, nspid: []int{221, 9}, cgroup: "/default/" + otherID, pidns: "pid:[1]", netns: "net:[2]", tcp: listen},
	}, extra...) {
		p.add(f)
	}
	// Boot at 1700000000; the run task's tick 50 is half a second later.
	if err := os.WriteFile(filepath.Join(p.root, "stat"), []byte("cpu  0 0 0 0\nbtime 1700000000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	started := time.Unix(1700000000, 500_000_000).UTC().Format(time.RFC3339Nano)
	r := &ownerReader{proc: p.root, run: RunIdentity{ContainerID: boxID, PID: 100, StartedAt: started}}
	if r.run.Tick = r.runTick(); r.run.Tick != 50 {
		t.Fatalf("run tick %d", r.run.Tick)
	}
	return r, p
}

func TestOwnerReaderChecksOnlyItsOwnBox(t *testing.T) {
	bridge, helper := boxProcess{PID: 7, Start: 60}, boxProcess{PID: 9, Start: 71}

	r, _ := boxTree(t, []uint64{900})
	rep := r.checkListener(bridge, helper, port)
	defer rep.pins.close()
	if rep.Run != "ok" || rep.Bridge != "ok" || rep.Helper != "ok" || rep.Caller != "ok" || rep.NetNS != "ok" ||
		rep.Table != "ok" || rep.Files != "ok" || rep.Listen != "ok" || rep.Start != "match" || rep.Levels != 2 || rep.pins.caller.pid != 120 {
		t.Fatalf("own caller: %+v", rep)
	}

	// The other box's process 220 holds the listener and has the same box
	// PIDs and ticks; it is never chosen, so our caller's missing fd is a
	// mismatch, not a match borrowed from another box.
	r, _ = boxTree(t, nil)
	if rep := r.checkListener(bridge, helper, port); rep.Caller != "ok" || rep.pins.caller.pid != 120 || rep.Listen != "mismatch" {
		t.Fatalf("other box borrowed: %+v", rep)
	}

	// A helper that exists only in the other box is absent here.
	r, _ = boxTree(t, []uint64{900})
	if rep := r.checkListener(bridge, boxProcess{PID: 9, Start: 71}, port); rep.Helper != "ok" {
		t.Fatalf("setup: %+v", rep)
	}
	if rep := r.checkListener(bridge, boxProcess{PID: 33, Start: 71}, port); rep.Helper != "absent" {
		t.Fatalf("absent helper: %+v", rep)
	}

	// A run identity that names another container, or a task started at
	// another time, is never trusted.
	r, _ = boxTree(t, []uint64{900})
	r.run.ContainerID = otherID
	if rep := r.checkListener(bridge, helper, port); rep.Run != "mismatch" || rep.Helper != "" {
		t.Fatalf("wrong container: %+v", rep)
	}
	// A task other than the one the holder saw at start (restart, recreate)
	// is never the run, whatever the clock says.
	r, _ = boxTree(t, []uint64{900})
	r.run.Tick = 49
	if rep := r.checkListener(bridge, helper, port); rep.Run != "replaced" {
		t.Fatalf("another task: %+v", rep)
	}
	r.run.Tick = 0
	if rep := r.checkListener(bridge, helper, port); rep.Run != "unavailable" {
		t.Fatalf("no observed tick: %+v", rep)
	}
	r.run.ContainerID = otherID
	if r.runTick() != 0 {
		t.Fatal("a task outside the container gave a run tick")
	}

	// A sole PID match with another start time is not the named process.
	r, _ = boxTree(t, []uint64{900})
	if rep := r.checkListener(bridge, boxProcess{PID: 9, Start: 72}, port); rep.Helper != "inconclusive" || rep.Caller != "" {
		t.Fatalf("helper with another start: %+v", rep)
	}
	if rep := r.checkListener(boxProcess{PID: 7, Start: 61}, helper, port); rep.Bridge != "inconclusive" || rep.Helper != "" {
		t.Fatalf("bridge with another start: %+v", rep)
	}
	r.run = RunIdentity{}
	if rep := r.checkListener(bridge, helper, port); rep.Run != "unavailable" {
		t.Fatalf("no run: %+v", rep)
	}
}

func TestOwnerReaderListenerRules(t *testing.T) {
	bridge, helper := boxProcess{PID: 7, Start: 60}, boxProcess{PID: 9, Start: 71}
	for name, tc := range map[string]struct {
		tcp  string
		want string
	}{
		"all IPv4 addresses": {tcpRow("00000000:2F40", "00000000:0000", "0A", 900), "ok"},
		"second listener":    {tcpRow("0100007F:2F40", "00000000:0000", "0A", 900) + tcpRow("00000000:2F40", "00000000:0000", "0A", 901), "ambiguous"},
		"none":               {tcpRow("0100007F:1F40", "00000000:0000", "0A", 900), "absent"},
		"other address":      {tcpRow("0200007F:2F40", "00000000:0000", "0A", 900), "absent"},
	} {
		t.Run(name, func(t *testing.T) {
			r, p := boxTree(t, []uint64{900})
			if err := os.WriteFile(filepath.Join(p.root, "120", "net", "tcp"), []byte(tcpHeader+tc.tcp), 0o644); err != nil {
				t.Fatal(err)
			}
			if rep := r.checkListener(bridge, helper, port); rep.Listen != tc.want {
				t.Fatalf("%+v", rep)
			}
		})
	}
}

func TestOwnerReaderChecksTheVeryConnection(t *testing.T) {
	bridge, helper := boxProcess{PID: 7, Start: 60}, boxProcess{PID: 9, Start: 71}
	const local = 0xC350 // 50000
	listen := tcpRow("0100007F:2F40", "00000000:0000", "0A", 900)
	client := tcpRow("0100007F:C350", "0100007F:2F40", "01", 950)
	server := func(inode uint64) string { return tcpRow("0100007F:2F40", "0100007F:C350", "01", inode) }
	for name, tc := range map[string]struct {
		tcp        string
		bridgeFDs  []uint64
		callerFDs  []uint64
		wantClient string
		wantAccept string
	}{
		"accepted by the caller": {listen + client + server(960), []uint64{950}, []uint64{900, 960}, "ok", "ok"},
		"accepted by an IPv6 any listener": {listen + client +
			tcpRow("0000000000000000FFFF00000100007F:2F40", "0000000000000000FFFF00000100007F:C350", "01", 960), []uint64{950}, []uint64{900, 960}, "ok", "ok"},
		"accepted by someone else":  {listen + client + server(960), []uint64{950}, []uint64{900}, "ok", "mismatch"},
		"not the bridge's socket":   {listen + client + server(960), nil, []uint64{900, 960}, "mismatch", "inconclusive"},
		"no such connection":        {listen, []uint64{950}, []uint64{900}, "absent", "inconclusive"},
		"never accepted (deadline)": {listen + client + server(0), []uint64{950}, []uint64{900}, "ok", "timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			r, p := boxTree(t, []uint64{900})
			rep := r.checkListener(bridge, helper, port)
			defer rep.pins.close()
			if rep.Listen != "ok" {
				t.Fatalf("setup %+v", rep)
			}
			for _, pid := range []string{"110", "120"} {
				if err := os.WriteFile(filepath.Join(p.root, pid, "net", "tcp"), []byte(tcpHeader+tc.tcp), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			setFDs := func(pid string, fds []uint64) {
				dir := filepath.Join(p.root, pid, "fd")
				entries, _ := os.ReadDir(dir)
				for _, e := range entries {
					_ = os.Remove(filepath.Join(dir, e.Name()))
				}
				for i, inode := range fds {
					if err := os.Symlink(fmt.Sprintf("socket:[%d]", inode), filepath.Join(dir, fmt.Sprint(i+3))); err != nil {
						t.Fatal(err)
					}
				}
			}
			setFDs("110", tc.bridgeFDs)
			setFDs("120", tc.callerFDs)
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			r.checkConnection(ctx, &rep, port, local)
			if rep.Client != tc.wantClient || rep.Accepted != tc.wantAccept {
				t.Fatalf("%+v", rep)
			}
		})
	}

	// A caller that exits or is replaced before accepting is gone; a run or
	// bridge that can no longer be read is inconclusive, never "gone".
	for name, tc := range map[string]struct {
		change string
		want   string
		field  func(ownerReport) string
	}{
		"caller replaced": {"120", "gone", func(r ownerReport) string { return r.Caller }},
		"caller exited":   {"-120", "gone", func(r ownerReport) string { return r.Caller }},
		"bridge gone":     {"-110", "inconclusive", func(r ownerReport) string { return r.Bridge }},
		"run gone":        {"-100", "inconclusive", func(r ownerReport) string { return r.Run }},
	} {
		t.Run(name, func(t *testing.T) {
			r, p := boxTree(t, []uint64{900})
			rep := r.checkListener(bridge, helper, port)
			defer rep.pins.close()
			if rep.Listen != "ok" {
				t.Fatalf("setup %+v", rep)
			}
			if pid, removed := strings.CutPrefix(tc.change, "-"); removed {
				if err := os.RemoveAll(filepath.Join(p.root, pid)); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(filepath.Join(p.root, tc.change, "stat"), []byte(tc.change+" (x) S 101"+strings.Repeat(" 0", 17)+" 99 0 0\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			r.checkConnection(t.Context(), &rep, port, local)
			if rep.Accepted != tc.want {
				t.Fatalf("%+v", rep)
			}
			if tc.want == "inconclusive" && tc.field(rep) != "gone" {
				t.Fatalf("the unreadable process is not named: %+v", rep)
			}
		})
	}
}
