package followview

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// countingFile counts the bytes read and the status calls of an open file.
// during runs once before the first read, to change the file under it;
// status, when set, is the status it reports, as a cached one would.
type countingFile struct {
	*os.File
	read, stats int
	during      func()
	status      os.FileInfo
}

func (f *countingFile) ReadAt(p []byte, off int64) (int, error) {
	if f.during != nil {
		f.during()
		f.during = nil
	}
	n, err := f.File.ReadAt(p, off)
	f.read += n
	return n, err
}
func (f *countingFile) Stat() (os.FileInfo, error) {
	f.stats++
	if f.status != nil {
		return f.status, nil
	}
	return f.File.Stat()
}

// atRest writes data to a file last modified a minute ago.
func atRest(t *testing.T, path string, data []byte) {
	t.Helper()
	writeFixture(t, path, data)
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

// openRead opens path and reads it with q through a counting file.
func openRead(t *testing.T, path string, q Query, info os.FileInfo) (Snapshot, *countingFile) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if info == nil {
		if info, err = f.Stat(); err != nil {
			t.Fatal(err)
		}
	}
	c := &countingFile{File: f}
	s, err := snapshotOpen(c, info, q, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return s, c
}

// A stable read is reused by the next check of the same window: no byte is
// read or hashed and no final status is taken, on a small file, the exact
// threshold, just above it and an 8 MiB file's head and tail windows.
func TestReuseReadsNoBytesWhileTheFileRests(t *testing.T) {
	for _, tc := range []struct {
		name  string
		size  int
		query Query
	}{
		{"8 KiB", 8 << 10, Query{}},
		{"2 MiB", WholeBytes, Query{}},
		{"2 MiB + 1", WholeBytes + 1, Query{}},
		{"8 MiB head", 8 << 20, Query{}},
		{"8 MiB tail", 8 << 20, Query{Tail: true}},
		{"8 MiB middle", 8 << 20, Query{Offset: 3 << 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(fixtureDir(t), "file")
			atRest(t, path, bytes.Repeat([]byte("a quiet line\n"), tc.size/13+1)[:tc.size])
			q := tc.query
			q.Reusable = true
			first, c := openRead(t, path, q, nil)
			want := min(tc.size, WholeBytes)
			if first.Large {
				want = WindowBytes
			}
			if !first.Changed || !first.Stable || first.Reused || c.read != want || c.stats != 1 {
				t.Fatalf("first read: changed=%v stable=%v reused=%v read=%d stats=%d", first.Changed, first.Stable, first.Reused, c.read, c.stats)
			}
			q.Previous, q.Reuse = first.Key, first.reuse()
			again, c := openRead(t, path, q, nil)
			if !again.Reused || !again.Stable || again.Changed || again.Data != nil || again.Key != first.Key || c.read != 0 || c.stats != 0 {
				t.Fatalf("check: reused=%v stable=%v changed=%v read=%d stats=%d", again.Reused, again.Stable, again.Changed, c.read, c.stats)
			}
			if again.Start != first.Start || again.End != first.End || again.Size != first.Size {
				t.Fatalf("check answered %d–%d/%d, not %d–%d/%d", again.Start, again.End, again.Size, first.Start, first.End, first.Size)
			}
		})
	}
}

// Only a read that began more than two seconds after the file's last change
// arms reuse; one exactly two seconds after, or of a future timestamp, reads
// again on the next check, however late that check comes.
func TestReuseNeedsTheFileAtRestBeforeTheRead(t *testing.T) {
	path := filepath.Join(fixtureDir(t), "file")
	writeFixture(t, path, []byte("saved\n"))
	mtime := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	defer func(clock func() time.Time) { readClock = clock }(readClock)
	for _, tc := range []struct {
		name   string
		began  time.Time
		stable bool
	}{
		{"future", mtime.Add(-time.Second), false},
		{"same second", mtime.Add(500 * time.Millisecond), false},
		{"exactly two seconds", mtime.Add(reuseMargin), false},
		{"just over two seconds", mtime.Add(reuseMargin + time.Nanosecond), true},
		{"an hour later", mtime.Add(time.Hour), true},
	} {
		readClock = func() time.Time { return tc.began }
		s, c := openRead(t, path, Query{Reusable: true}, nil)
		if s.Stable != tc.stable {
			t.Errorf("%s: stable=%v, want %v", tc.name, s.Stable, tc.stable)
		}
		if wantStats := map[bool]int{true: 1, false: 0}[tc.stable]; c.stats != wantStats {
			t.Errorf("%s: %d final status calls, want %d", tc.name, c.stats, wantStats)
		}
	}
}

// A read whose file changed while it was read, or that came back short,
// does not arm reuse.
func TestReuseNeedsACompleteReadOfAnUnchangedFile(t *testing.T) {
	path := filepath.Join(fixtureDir(t), "file")
	atRest(t, path, []byte("0123456789\n"))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	changed := &countingFile{File: f, during: func() { appendFixture(t, path, "more\n") }}
	if s, err := snapshotOpen(changed, info, Query{Reusable: true}, time.Now()); err != nil || s.Stable {
		t.Fatalf("a file appended to during the read armed reuse: %+v %v", s, err)
	}
	atRest(t, path, []byte("0123456789\n"))
	fresh, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, path, []byte("01234\n")) // shrinks after the status
	short, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = short.Close() }()
	// Even with a status that still says nothing changed.
	if s, err := snapshotOpen(&countingFile{File: short, status: fresh}, fresh, Query{Reusable: true}, time.Now()); err != nil || s.Stable {
		t.Fatalf("a short read armed reuse: %+v %v", s, err)
	}
}

// Any change in the file's status or the asked window reads again: the
// size, even with the same window bytes, the identity, the times, the mode,
// the window before its trim, or another accepted read.
func TestReuseReadsAgainOnAnyMismatch(t *testing.T) {
	dir := fixtureDir(t)
	path := filepath.Join(dir, "file")
	atRest(t, path, []byte("a quiet line\n"))
	first, _ := openRead(t, path, Query{Reusable: true}, nil)
	check := func(name string, q Query) {
		t.Helper()
		s, c := openRead(t, path, q, nil)
		if s.Reused || c.read == 0 {
			t.Errorf("%s: reused=%v after reading %d bytes", name, s.Reused, c.read)
		}
	}
	for name, change := range map[string]func(*Reuse){
		"device":       func(h *Reuse) { h.Device++ },
		"inode":        func(h *Reuse) { h.Inode++ },
		"no identity":  func(h *Reuse) { h.Inode, h.Device = 0, 0 },
		"size":         func(h *Reuse) { h.Size++ },
		"mtime":        func(h *Reuse) { h.MtimeNS++ },
		"ctime":        func(h *Reuse) { h.CtimeNS++ },
		"mode":         func(h *Reuse) { h.Mode ^= 0o004 },
		"raw window":   func(h *Reuse) { h.RawEnd++ },
		"another hash": func(h *Reuse) { h.Hash = strings.Repeat("0", 64) },
		"range":        func(h *Reuse) { h.Start++ },
	} {
		h := first.reuse()
		change(h)
		check(name, Query{Reusable: true, Previous: first.Key, Reuse: h})
	}
	check("another previous read", Query{Reusable: true, Previous: "0:1:0:" + strings.Repeat("0", 64), Reuse: first.reuse()})
	check("no hint", Query{Reusable: true, Previous: first.Key})
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	check("chmod", Query{Reusable: true, Previous: first.Key, Reuse: first.reuse()})

	atRest(t, path, []byte("a quiet line\n"))
	first, _ = openRead(t, path, Query{Reusable: true}, nil)
	replaceFixture(t, path, "a quiet line\n")
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	check("rotation with identical bytes", Query{Reusable: true, Previous: first.Key, Reuse: first.reuse()})

	atRest(t, path, bytes.Repeat([]byte("x"), WholeBytes))
	first, _ = openRead(t, path, Query{Reusable: true}, nil)
	appendFixture(t, path, "y")
	rest(t, path)
	crossed, _ := openRead(t, path, Query{Reusable: true, Previous: first.Key, Reuse: first.reuse()}, nil)
	if crossed.Reused || !crossed.Large || first.Large {
		t.Fatalf("growth across 2 MiB: reused=%v large %v→%v", crossed.Reused, first.Large, crossed.Large)
	}
}

// A large file's window: growth outside it reads again although the window's
// bytes are the same, and two raw starts that trim to the same start are
// different windows.
func TestReuseOfALargeWindow(t *testing.T) {
	path := filepath.Join(fixtureDir(t), "large")
	data := bytes.Repeat([]byte("x"), 3<<20)
	copy(data[1<<20:], "😀") // four bytes: a start inside them trims to the next rune
	atRest(t, path, data)
	first, _ := openRead(t, path, Query{Reusable: true, Offset: 1<<20 + 1}, nil)
	if first.Start != 1<<20+4 || first.RawStart != 1<<20+1 || !first.Stable {
		t.Fatalf("window %d (raw %d), stable=%v", first.Start, first.RawStart, first.Stable)
	}
	other, c := openRead(t, path, Query{Reusable: true, Offset: 1<<20 + 2, Previous: first.Key, Reuse: first.reuse()}, nil)
	if other.Reused || c.read == 0 {
		t.Fatal("another raw start reused the window")
	}
	appendFixture(t, path, "tail\n")
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	grown, c := openRead(t, path, Query{Reusable: true, Offset: 1<<20 + 1, Previous: first.Key, Reuse: first.reuse()}, nil)
	if grown.Reused || c.read == 0 || grown.Changed || grown.Size != first.Size+5 {
		t.Fatalf("growth outside the window: reused=%v read=%d changed=%v size=%d", grown.Reused, c.read, grown.Changed, grown.Size)
	}
}

// The limit: an equal-length edit after which the filesystem reports every
// field as before is not seen until a read without the hint (r).
func TestReuseCannotSeeAnEditThatKeepsEveryField(t *testing.T) {
	path := filepath.Join(fixtureDir(t), "file")
	atRest(t, path, []byte("- [ ] ship\n"))
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := openRead(t, path, Query{Reusable: true}, before)
	writeFixture(t, path, []byte("- [x] ship\n"))
	hidden, c := openRead(t, path, Query{Reusable: true, Previous: first.Key, Reuse: first.reuse()}, before)
	if !hidden.Reused || hidden.Key != first.Key || c.read != 0 {
		t.Fatalf("with every field restored the check read %d bytes: %+v", c.read, hidden)
	}
	refreshed, _ := openRead(t, path, Query{Reusable: true, Previous: first.Key}, nil)
	if !refreshed.Changed || string(refreshed.Data) != "- [x] ship\n" {
		t.Fatalf("a read without the hint missed the edit: %+v", refreshed)
	}
}

// A reader asked without Reusable answers as before: no status fields, so an
// older host's strict decoder still accepts the reply.
func TestReuseFieldsOnlyWhenAsked(t *testing.T) {
	path := filepath.Join(fixtureDir(t), "file")
	atRest(t, path, []byte("text\n"))
	s, _ := openRead(t, path, Query{}, nil)
	encoded, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"ctime_ns", "mode", "raw_start", "raw_end", "stable", "reused"} {
		if bytes.Contains(encoded, []byte(`"`+field+`"`)) {
			t.Errorf("unasked reply carries %s: %s", field, encoded)
		}
	}
}

// Through both VM routes the hint crosses the wire and the companion answers
// it; a hint from another disk is dropped before sending; a companion that
// predates it never arms reuse; a hint that would push a valid request over
// its limit is left out while the read still happens.
func TestReuseOverTheWire(t *testing.T) {
	for _, backend := range []string{"lima", "firecracker"} {
		t.Run(backend, func(t *testing.T) {
			root := fixtureDir(t)
			path := filepath.Join(root, "file")
			atRest(t, path, []byte("quiet\n"))
			requests := filepath.Join(fixtureDir(t), "requests")
			disk, roots := "disk", []string{root}
			newReader := func(fx guestFixture) Reader {
				fx.Requests = requests
				r := VMReader{Path: path, ReadBudget: readerFailSafe, Command: guestCommandWith(fx), Authority: func(context.Context) (VMAccess, error) {
					return VMAccess{Roots: roots, Disk: disk, Backend: backend}, nil
				}}.ForView()
				t.Cleanup(r.Close)
				return r
			}
			sent := func() Query { t.Helper(); return lastGuestQuery(t, requests) }
			r := newReader(guestFixture{})
			first, err := r.Read(t.Context(), Query{Reusable: true})
			if err != nil || !first.Stable || first.Route == "" {
				t.Fatalf("first: %+v %v", first, err)
			}
			again, err := r.Read(t.Context(), Query{Reusable: true, Previous: first.Key, Reuse: first.reuse()})
			if err != nil || !again.Reused || sent().Reuse == nil {
				t.Fatalf("check: %+v %v", again, err)
			}
			disk = "other"
			moved, err := r.Read(t.Context(), Query{Reusable: true, Previous: first.Key, Reuse: first.reuse()})
			if err != nil || moved.Reused || sent().Reuse != nil || moved.Route == first.Route {
				t.Fatalf("another disk: reused=%v sent=%+v err=%v", moved.Reused, sent().Reuse, err)
			}
			disk, roots = "disk", []string{root, "/another-grant"}
			granted, err := r.Read(t.Context(), Query{Reusable: true, Previous: first.Key, Reuse: first.reuse()})
			if err != nil || granted.Reused || sent().Reuse != nil {
				t.Fatalf("another grant set: reused=%v sent=%+v err=%v", granted.Reused, sent().Reuse, err)
			}
			roots = []string{root}
			old := newReader(guestFixture{Old: true})
			before, err := old.Read(t.Context(), Query{Reusable: true})
			if err != nil || before.Stable || before.CtimeNS != 0 {
				t.Fatalf("old companion: %+v %v", before, err)
			}
			// Grants that leave the request just under its limit only
			// without the hint.
			disk = "disk"
			roots = []string{root, ""}
			plain, err := json.Marshal(guestRequest{Number: 1 << 40, Query: Query{Reusable: true, Previous: first.Key}, Op: "read", Path: path, Roots: roots})
			if err != nil {
				t.Fatal(err)
			}
			roots[1] = "/" + strings.Repeat("g", (1<<20)-len(plain)-8)
			full := newReader(guestFixture{})
			hint := first.reuse()
			hint.Route = routeOf(VMAccess{Roots: roots, Disk: disk, Backend: backend}) // this route's: only the size drops it
			near, err := full.Read(t.Context(), Query{Reusable: true, Previous: first.Key, Reuse: hint})
			if err != nil || near.Reused || sent().Reuse != nil || near.Route != hint.Route {
				t.Fatalf("near the limit: reused=%v sent=%+v err=%v", near.Reused, sent().Reuse, err)
			}
		})
	}
}

// lastGuestQuery is the query of the last request a guest fixture recorded
// in requests.
func lastGuestQuery(t *testing.T, requests string) Query {
	t.Helper()
	f, err := os.Open(requests)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var last guestRequest
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 2<<20)
	for lines.Scan() {
		last = guestRequest{}
		if err := json.Unmarshal(lines.Bytes(), &last); err != nil {
			t.Fatal(err)
		}
	}
	return last.Query
}

// The optional fields never fail a read that fits without them. With
// grants that leave room for the request's sequence number but not for
// "reusable", a read (no hint) and a timer check (with its hint) both go
// without the optional fields; a read too large without them is refused.
func TestReuseFieldsNeverPushAReadOverItsLimit(t *testing.T) {
	for _, backend := range []string{"lima", "firecracker"} {
		t.Run(backend, func(t *testing.T) {
			root := fixtureDir(t)
			path := filepath.Join(root, "file")
			atRest(t, path, []byte("quiet\n"))
			requests := filepath.Join(fixtureDir(t), "requests")
			roots := []string{root}
			r := VMReader{Path: path, ReadBudget: readerFailSafe, Command: guestCommandWith(guestFixture{Requests: requests}), Authority: func(context.Context) (VMAccess, error) {
				return VMAccess{Roots: roots, Disk: "disk", Backend: backend}, nil
			}}.ForView()
			t.Cleanup(r.Close)
			first, err := r.Read(t.Context(), Query{Reusable: true})
			if err != nil || !first.Stable {
				t.Fatalf("first: %+v %v", first, err)
			}
			// 12 bytes under the limit without the sequence number and the
			// optional fields: `,"number":N` (Firecracker) still fits,
			// `,"reusable":true` does not.
			roots = append(roots, "")
			plain, err := json.Marshal(guestRequest{Query: Query{Previous: first.Key}, Op: "read", Path: path, Roots: roots})
			if err != nil {
				t.Fatal(err)
			}
			roots[1] = "/" + strings.Repeat("g", (1<<20)-12-len(plain)-1)
			read, err := r.Read(t.Context(), Query{Reusable: true, Previous: first.Key})
			if err != nil || read.Stable || lastGuestQuery(t, requests).Reusable {
				t.Fatalf("a read at the limit: stable=%v sent=%+v err=%v", read.Stable, lastGuestQuery(t, requests), err)
			}
			hint := first.reuse()
			hint.Route = routeOf(VMAccess{Roots: roots, Disk: "disk", Backend: backend}) // this route's: only the size drops it
			check, err := r.Read(t.Context(), Query{Reusable: true, Previous: first.Key, Reuse: hint})
			if q := lastGuestQuery(t, requests); err != nil || check.Reused || q.Reuse != nil || q.Reusable {
				t.Fatalf("a check at the limit: reused=%v sent=%+v err=%v", check.Reused, q, err)
			}
			roots[1] += strings.Repeat("g", 13)
			if _, err := r.Read(t.Context(), Query{Previous: first.Key}); !errors.Is(err, errRequestTooLarge) {
				t.Fatalf("a read over the limit: %v", err)
			}
		})
	}
}

// The host refuses a reply that claims reuse it did not ask for, or of
// another read than its hint.
func TestReuseReplyChecks(t *testing.T) {
	path := filepath.Join(fixtureDir(t), "file")
	atRest(t, path, []byte("quiet\n"))
	first, _ := openRead(t, path, Query{Reusable: true}, nil)
	hit := first
	hit.Changed, hit.Data, hit.Reused = false, nil, true
	q := Query{Reusable: true, Previous: first.Key, Reuse: first.reuse()}
	if err := checkSnapshot(hit, q); err != nil {
		t.Fatalf("a matching reuse was refused: %v", err)
	}
	if err := checkSnapshot(hit, Query{Reusable: true, Previous: first.Key}); err == nil {
		t.Fatal("a reuse without a hint was accepted")
	}
	grown := hit
	grown.Size++
	if err := checkSnapshot(grown, q); err == nil {
		t.Fatal("a reuse of another size was accepted")
	}
}
