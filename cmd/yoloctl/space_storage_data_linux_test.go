package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

// dataDisk is a data disk in miniature: three accounts with four agent
// directories (one used by no box), the declarations, controller records,
// and entries that belong to no owner.
func dataDisk(t *testing.T) (string, dataStorageSource) {
	t.Helper()
	root := t.TempDir()
	write := func(rel string, size int) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("account-state/main/codex/sessions/2026/12/a.jsonl", 256<<10)
	write("account-state/main/claude/projects/b.jsonl", 128<<10)
	write("account-state/nino/codex/history.jsonl", 64<<10)
	if err := os.MkdirAll(filepath.Join(root, "account-state/idle/opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	write("account-state/main/stray-file", 4<<10)        // not an agent directory
	write("account-state/Not An Account/codex/x", 4<<10) // not an account name
	write("config/space.yaml", 1<<10)
	write("config/boxes/dev.yaml", 2<<10)
	write("config/accounts/main.yaml", 1<<10)
	write("config/state/boxes/dev.session.yaml", 8<<10) // a controller record
	write(".controller/receipts/r1", 16<<10)
	return root, dataStorageSource{
		mount: root, config: "config", declarations: []string{"space.yaml", "boxes", "accounts"},
		statfs: func(string) (spacetelemetry.Usage, error) {
			return spacetelemetry.Usage{Total: 10 * testGiB, Free: 9 * testGiB}, nil
		},
	}
}

// allocated is the existing system disk walk, as an independent measure.
func allocated(t *testing.T, path string) uint64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return uint64(st.Blocks) * 512
	}
	n, err := diskUsage(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func leafRow(t *testing.T, r *dataStorageReport, label string) dataStorageLeaf {
	t.Helper()
	for _, l := range r.Accounts {
		if l.label() == label {
			return l
		}
	}
	t.Fatalf("no row %s in %+v", label, r.Accounts)
	return dataStorageLeaf{}
}

func TestDataStorageRanksEveryOwner(t *testing.T) {
	root, src := dataDisk(t)
	r := collectDataStorage(t.Context(), src, time.Now())
	if len(r.Errors) != 0 || r.OtherReason != "" || r.Data == nil || r.Declarations == nil || r.Other == nil {
		t.Fatalf("incomplete report: %+v", r)
	}
	var labels []string
	sum := *r.Declarations
	for i, l := range r.Accounts {
		labels = append(labels, l.label())
		if l.Bytes == nil {
			t.Fatalf("%s unmeasured", l.label())
		}
		if want := allocated(t, filepath.Join(root, "account-state", l.Account, l.Agent)); *l.Bytes != want {
			t.Errorf("%s = %d, want %d", l.label(), *l.Bytes, want)
		}
		if i > 0 && (*l.Bytes > *r.Accounts[i-1].Bytes || *l.Bytes == *r.Accounts[i-1].Bytes && l.label() < r.Accounts[i-1].label()) {
			t.Errorf("rows not ranked: %v", labels)
		}
		sum += *l.Bytes
	}
	slices.Sort(labels)
	if want := []string{"@idle / opencode", "@main / claude", "@main / codex", "@nino / codex"}; !slices.Equal(labels, want) {
		t.Fatalf("owners %v, want %v (an idle leaf counts; stray entries do not)", labels, want)
	}
	decl := allocated(t, filepath.Join(root, "config/space.yaml")) + allocated(t, filepath.Join(root, "config/boxes")) + allocated(t, filepath.Join(root, "config/accounts"))
	if *r.Declarations != decl {
		t.Errorf("declarations = %d, want %d (controller records stay in the remainder)", *r.Declarations, decl)
	}
	if *r.Other != r.Data.Used-sum {
		t.Errorf("other = %d, want used %d minus owners %d", *r.Other, r.Data.Used, sum)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	if err := writeDataStorage(&text, "dev", r, r.MeasuredAt); err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"sessions", "a.jsonl", "projects", "history", "stray-file", "Not An Account", "dev.session"} {
		if bytes.Contains(raw, []byte(private)) || strings.Contains(text.String(), private) {
			t.Errorf("report names %q:\n%s\n%s", private, raw, text.String())
		}
	}
	for _, want := range []string{"@main / codex", "declarations", "other data and filesystem reserve", "measured "} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("text lacks %q:\n%s", want, text.String())
		}
	}
	if strings.Contains(text.String(), "images") || strings.Contains(text.String(), "build cache") {
		t.Errorf("data report shows the system disk:\n%s", text.String())
	}
}

// A file linked from two owners is credited once, to the first owner whose
// walk finished; a failed walk claims nothing (archyAstra's build note).
func TestDataStorageCreditsSharedFilesToTheFirstFinishedOwner(t *testing.T) {
	root, src := dataDisk(t)
	first := filepath.Join(root, "account-state/a/codex")
	second := filepath.Join(root, "account-state/b/codex")
	for _, dir := range []string{first, second} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(first, "shared"), bytes.Repeat([]byte("s"), 8<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(first, "shared"), filepath.Join(second, "shared")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first, "z-later"), []byte("z"), 0o600); err != nil {
		t.Fatal(err)
	}

	both := collectDataStorage(t.Context(), src, time.Now())
	a, b := leafRow(t, both, "@a / codex"), leafRow(t, both, "@b / codex")
	if a.Bytes == nil || b.Bytes == nil || *a.Bytes < 8<<20 || *b.Bytes >= 8<<20 || both.Other == nil {
		t.Fatalf("shared file not counted once, for the first owner: a=%v b=%v other=%v", a.Bytes, b.Bytes, both.Other)
	}

	// The first walk sees the shared file ("shared" sorts before "z-later"),
	// then fails.
	src.statAt = func(dirfd int, name string, flags int) (unix.Statx_t, error) {
		if name == "z-later" {
			return unix.Statx_t{}, unix.EIO
		}
		return dataStatAt(dirfd, name, flags)
	}
	failed := collectDataStorage(t.Context(), src, time.Now())
	a, b = leafRow(t, failed, "@a / codex"), leafRow(t, failed, "@b / codex")
	if a.Bytes != nil || a.Reason != "could not read it: input/output error" {
		t.Fatalf("failed owner: %+v", a)
	}
	if b.Bytes == nil || *b.Bytes < 8<<20 {
		t.Fatalf("the completed owner lost the file the failed walk saw: %v", b.Bytes)
	}
	if failed.Other != nil || failed.OtherReason != "not every part was measured" {
		t.Fatalf("remainder with an unmeasured owner: %v %q", failed.Other, failed.OtherReason)
	}
}

func TestDataStorageCountsAllocatedBlocksOfSparseFiles(t *testing.T) {
	root, src := dataDisk(t)
	f, err := os.Create(filepath.Join(root, "account-state/nino/codex/sparse"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("tail"), 64<<20); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	r := collectDataStorage(t.Context(), src, time.Now())
	if n := leafRow(t, r, "@nino / codex").Bytes; n == nil || *n >= 1<<20 {
		t.Fatalf("a 64 MiB sparse file counted by its apparent size: %v", n)
	}
}

func TestDataStorageNeverFollowsSymlinksOrLeavesTheDisk(t *testing.T) {
	root, src := dataDisk(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "big"), bytes.Repeat([]byte("o"), 4<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(root, "account-state/main/codex")
	if err := os.Symlink(filepath.Join(outside, "big"), filepath.Join(codex, "link-file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "account-state/main/claude"), filepath.Join(root, "account-state/nino/codex/link-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(codex, "mnt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codex, "mnt", "elsewhere"), bytes.Repeat([]byte("m"), 2<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	// "mnt" inside a leaf and the whole "opencode" leaf are other mounts.
	src.statAt = func(dirfd int, name string, flags int) (unix.Statx_t, error) {
		st, err := dataStatAt(dirfd, name, flags)
		if name == "mnt" || name == "opencode" {
			st.Mnt_id++
		}
		return st, err
	}
	r := collectDataStorage(t.Context(), src, time.Now())
	main := leafRow(t, r, "@main / codex")
	want := allocated(t, codex) - allocated(t, filepath.Join(codex, "mnt"))
	if main.Bytes == nil || *main.Bytes != want {
		t.Fatalf("@main / codex = %v, want %d: a symlink was followed or a mount crossed", main.Bytes, want)
	}
	if nino := leafRow(t, r, "@nino / codex"); nino.Bytes == nil || *nino.Bytes >= 128<<10 {
		t.Fatalf("a directory symlink was followed: %v", nino.Bytes)
	}
	if idle := leafRow(t, r, "@idle / opencode"); idle.Bytes != nil || idle.Reason != "another filesystem is mounted there" {
		t.Fatalf("a mounted-over leaf: %+v", idle)
	}
	if r.Other != nil {
		t.Fatal("the remainder absorbed a mounted-over leaf")
	}
}

// A directory replaced by a symlink after it was listed is never followed.
func TestDataStorageNeverFollowsAReplacedDirectory(t *testing.T) {
	root, src := dataDisk(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "big"), bytes.Repeat([]byte("o"), 4<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	swap := filepath.Join(root, "account-state/main/codex/swap")
	if err := os.MkdirAll(swap, 0o700); err != nil {
		t.Fatal(err)
	}
	swapped := false
	src.openAt = func(dirfd int, name string) (int, error) {
		if name == "swap" && !swapped {
			swapped = true
			if err := os.Rename(swap, swap+".old"); err != nil {
				t.Error(err)
			}
			if err := os.Symlink(outside, swap); err != nil {
				t.Error(err)
			}
		}
		return dataOpenAt(dirfd, name)
	}
	r := collectDataStorage(t.Context(), src, time.Now())
	main := leafRow(t, r, "@main / codex")
	if !swapped || main.Bytes == nil || *main.Bytes >= 4<<20 || len(r.Errors) != 0 {
		t.Fatalf("swapped %t, @main / codex = %v, errors %+v", swapped, main.Bytes, r.Errors)
	}
}

func TestDataStorageErrorsNeverNameFilesBelowALeaf(t *testing.T) {
	root, src := dataDisk(t)
	if err := os.WriteFile(filepath.Join(root, "account-state/main/codex/credentials-secret.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	src.statAt = func(dirfd int, name string, flags int) (unix.Statx_t, error) {
		if name == "credentials-secret.json" {
			return unix.Statx_t{}, fmt.Errorf("statx %s: %w", name, unix.EACCES)
		}
		return dataStatAt(dirfd, name, flags)
	}
	r := collectDataStorage(t.Context(), src, time.Now())
	if row := leafRow(t, r, "@main / codex"); row.Bytes != nil || row.Reason != "could not read it: permission denied" {
		t.Fatalf("%+v", row)
	}
	raw, _ := json.Marshal(r)
	var text bytes.Buffer
	_ = writeDataStorage(&text, "dev", r, r.MeasuredAt)
	if bytes.Contains(raw, []byte("credentials")) || strings.Contains(text.String(), "credentials") {
		t.Fatalf("a file name reached the report:\n%s\n%s", raw, text.String())
	}
}

func TestDataStorageSlowOwnerLeavesTimeForTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, src := dataDisk(t)
		src.openAt = func(dirfd int, name string) (int, error) {
			if name == "sessions" {
				time.Sleep(20 * time.Second) // past this owner's share of the minute
			}
			return dataOpenAt(dirfd, name)
		}
		r := collectDataStorage(t.Context(), src, time.Now())
		slow := leafRow(t, r, "@main / codex")
		if slow.Bytes != nil || slow.Reason != "not measured within its share of the one-minute budget" {
			t.Fatalf("slow owner: %+v", slow)
		}
		for _, label := range []string{"@idle / opencode", "@main / claude", "@nino / codex"} {
			if leafRow(t, r, label).Bytes == nil {
				t.Errorf("%s starved by the slow owner", label)
			}
		}
		if r.Declarations == nil || r.Other != nil || r.OtherReason != "not every part was measured" {
			t.Fatalf("declarations %v, other %v %q", r.Declarations, r.Other, r.OtherReason)
		}
		if r.Accounts[len(r.Accounts)-1].label() != "@main / codex" {
			t.Fatalf("an unmeasured owner ranks above measured ones: %+v", r.Accounts)
		}
	})
}

func TestDataStorageKeepsCompletedPartsOnFailure(t *testing.T) {
	t.Run("listing", func(t *testing.T) {
		_, src := dataDisk(t)
		src.statAt = func(dirfd int, name string, flags int) (unix.Statx_t, error) {
			if name == "nino" {
				return unix.Statx_t{}, unix.EIO
			}
			return dataStatAt(dirfd, name, flags)
		}
		r := collectDataStorage(t.Context(), src, time.Now())
		if len(r.Accounts) != 3 || r.Other != nil || r.OtherReason != "not every account could be listed" ||
			len(r.Errors) != 1 || r.Errors[0].Item != "accounts" {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("declarations", func(t *testing.T) {
		_, src := dataDisk(t)
		src.statAt = func(dirfd int, name string, flags int) (unix.Statx_t, error) {
			if name == "boxes" {
				return unix.Statx_t{}, unix.EIO
			}
			return dataStatAt(dirfd, name, flags)
		}
		r := collectDataStorage(t.Context(), src, time.Now())
		if len(r.Accounts) != 4 || r.Declarations != nil || r.Other != nil || len(r.Errors) != 1 || r.Errors[0].Item != "declarations" {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("disk size", func(t *testing.T) {
		_, src := dataDisk(t)
		src.statfs = func(string) (spacetelemetry.Usage, error) { return spacetelemetry.Usage{}, unix.EIO }
		r := collectDataStorage(t.Context(), src, time.Now())
		if r.Data != nil || len(r.Accounts) != 4 || r.Declarations == nil || r.Other != nil || r.OtherReason != "the disk's size could not be read" {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("changed while measured", func(t *testing.T) {
		_, src := dataDisk(t)
		src.statfs = func(string) (spacetelemetry.Usage, error) {
			return spacetelemetry.Usage{Total: 10 * testGiB, Free: 10*testGiB - 4096}, nil
		}
		r := collectDataStorage(t.Context(), src, time.Now())
		if r.Other != nil || r.OtherReason != "the disk changed while it was measured" || len(r.Accounts) != 4 {
			t.Fatalf("a negative remainder: %+v", r)
		}
	})
}

func TestDataStorageViewPreservesCallerCancellation(t *testing.T) {
	_, src := dataDisk(t)
	old := dataStorageSourceFor
	t.Cleanup(func() { dataStorageSourceFor = old })
	dataStorageSourceFor = func(string) dataStorageSource { return src }
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if err := runDataStorageView(ctx, "dev", &out); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatal(out.String(), err)
	}
	if err := runDataStorageView(t.Context(), "dev", io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestDataStorageWithoutAccountStateIsComplete(t *testing.T) {
	root, src := dataDisk(t)
	if err := os.RemoveAll(filepath.Join(root, "account-state")); err != nil {
		t.Fatal(err)
	}
	r := collectDataStorage(t.Context(), src, time.Now())
	if len(r.Accounts) != 0 || len(r.Errors) != 0 || r.Declarations == nil || r.Other == nil {
		t.Fatalf("a disk with no native account state yet: %+v", r)
	}
}

// The listing shares the minute: once it ends, no further read starts, what
// was listed is kept and the remainder is unknown (archyNino's review).
func TestDataStorageSlowListingStopsAtTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, src := dataDisk(t)
		start := time.Now()
		late := 0
		src.statAt = func(dirfd int, name string, flags int) (unix.Statx_t, error) {
			if time.Since(start) >= spaceStorageTimeout {
				late++
			}
			switch name {
			case "opencode", "claude", "codex":
				time.Sleep(25 * time.Second)
			}
			return dataStatAt(dirfd, name, flags)
		}
		src.openAt = func(dirfd int, name string) (int, error) {
			if time.Since(start) >= spaceStorageTimeout {
				late++
			}
			return dataOpenAt(dirfd, name)
		}
		r := collectDataStorage(t.Context(), src, start)
		if late != 0 || time.Since(start) > spaceStorageTimeout+25*time.Second {
			t.Fatalf("%d reads started after the minute; returned after %v", late, time.Since(start))
		}
		if len(r.Accounts) == 0 || r.Other != nil || r.OtherReason != "not every account could be listed" {
			t.Fatalf("listed rows lost or remainder known: %+v", r)
		}
		listed := false
		for _, e := range r.Errors {
			listed = listed || e == storageError{"accounts", "not every account was listed within the one-minute budget"}
		}
		if !listed {
			t.Fatalf("errors %+v", r.Errors)
		}
	})
}

// A canceled request starts no further read, wherever it was.
func TestDataStorageStartsNoReadAfterCancellation(t *testing.T) {
	for _, at := range []string{"idle", "sessions", "boxes"} { // listing, an owner, declarations
		t.Run(at, func(t *testing.T) {
			_, src := dataDisk(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var after []string
			src.statAt = func(dirfd int, name string, flags int) (unix.Statx_t, error) {
				if ctx.Err() != nil {
					after = append(after, "stat "+name)
				}
				if name == at {
					cancel()
				}
				return dataStatAt(dirfd, name, flags)
			}
			src.openAt = func(dirfd int, name string) (int, error) {
				if ctx.Err() != nil {
					after = append(after, "open "+name)
				}
				return dataOpenAt(dirfd, name)
			}
			collectDataStorage(ctx, src, time.Now())
			if ctx.Err() == nil || len(after) != 0 {
				t.Fatalf("canceled %t; reads after cancellation: %q", ctx.Err() != nil, after)
			}
		})
	}
}

// One unreadable entry leaves its account's other agents listed and measured;
// the listing is incomplete, so the remainder is unknown (archyAstra's review).
func TestDataStorageKeepsAnAccountsOtherAgentsWhenOneFails(t *testing.T) {
	root, src := dataDisk(t)
	if err := os.Mkdir(filepath.Join(root, "account-state/main/cm-fault"), 0o700); err != nil {
		t.Fatal(err)
	}
	src.statAt = func(dirfd int, name string, flags int) (unix.Statx_t, error) {
		if name == "cm-fault" {
			return unix.Statx_t{}, unix.EIO
		}
		return dataStatAt(dirfd, name, flags)
	}
	r := collectDataStorage(t.Context(), src, time.Now())
	for _, label := range []string{"@main / claude", "@main / codex", "@nino / codex"} {
		if leafRow(t, r, label).Bytes == nil {
			t.Errorf("%s lost to its sibling's error", label)
		}
	}
	if r.Other != nil || r.OtherReason != "not every account could be listed" ||
		len(r.Errors) != 1 || r.Errors[0] != (storageError{"accounts", "could not read it: input/output error"}) {
		t.Fatalf("%+v", r)
	}
}

// An owner's root on another filesystem is unknown whether the lookup or the
// opened directory shows it first (archyAstra's review).
func TestDataStorageOwnerRootOnAnotherMountIsUnknown(t *testing.T) {
	for _, opened := range []bool{false, true} {
		t.Run(fmt.Sprint("opened=", opened), func(t *testing.T) {
			_, src := dataDisk(t)
			leafFD := -1
			src.openAt = func(dirfd int, name string) (int, error) {
				fd, err := dataOpenAt(dirfd, name)
				if err == nil && name == "opencode" {
					leafFD = fd
				}
				return fd, err
			}
			src.statAt = func(dirfd int, name string, flags int) (unix.Statx_t, error) {
				st, err := dataStatAt(dirfd, name, flags)
				if (!opened && name == "opencode") || (opened && dirfd == leafFD && name == "") {
					st.Mnt_id++
				}
				return st, err
			}
			r := collectDataStorage(t.Context(), src, time.Now())
			if idle := leafRow(t, r, "@idle / opencode"); idle.Bytes != nil || idle.Reason != "another filesystem is mounted there" || r.Other != nil {
				t.Fatalf("row %+v, other %v", idle, r.Other)
			}
		})
	}
}

// A flat owner that outlasts its share yields it, so later owners and the
// declarations are still measured (archyAstra's review).
func TestDataStorageFlatOwnerYieldsItsShare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root, src := dataDisk(t)
		for i := range 70 {
			if err := os.WriteFile(filepath.Join(root, "account-state/idle/opencode", fmt.Sprintf("f-%02d", i)), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		src.statAt = func(dirfd int, name string, flags int) (unix.Statx_t, error) {
			if strings.HasPrefix(name, "f-") {
				time.Sleep(time.Second)
			}
			return dataStatAt(dirfd, name, flags)
		}
		start := time.Now()
		r := collectDataStorage(t.Context(), src, start)
		if slow := leafRow(t, r, "@idle / opencode"); slow.Bytes != nil || slow.Reason != "not measured within its share of the one-minute budget" {
			t.Fatalf("slow owner %+v", slow)
		}
		for _, label := range []string{"@main / claude", "@main / codex", "@nino / codex"} {
			if leafRow(t, r, label).Bytes == nil {
				t.Errorf("%s starved", label)
			}
		}
		if r.Declarations == nil || time.Since(start) > spaceStorageTimeout/4 {
			t.Fatalf("declarations %v after %v", r.Declarations, time.Since(start))
		}
	})
}
