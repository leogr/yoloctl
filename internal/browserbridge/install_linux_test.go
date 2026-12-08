package browserbridge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallBrowserPairKeepsBothSelectionsAndReusesPublishedBytes(t *testing.T) {
	root, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	first := pair{identity: "selection-a", bridge: []byte("bridge A"), shim: []byte("shim A"), observe: []byte("reporter A"), record: []byte("receipt A")}
	second := pair{identity: "selection-b", bridge: []byte("bridge B"), shim: []byte("shim B"), observe: []byte("reporter B"), image: []byte("image paste B"), record: []byte("receipt B")}
	install := func(p pair) error {
		return installPair(t.Context(), root, p, uint32(os.Geteuid()), uint32(os.Getegid()))
	}
	if err := install(first); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(root.Name(), first.identity, shimName)
	before, err := os.Stat(shim)
	if err != nil {
		t.Fatal(err)
	}
	if err := install(second); err != nil {
		t.Fatal(err)
	}
	if err := install(first); err != nil {
		t.Fatal(err)
	}
	receipt, err := os.ReadFile(filepath.Join(root.Name(), first.identity, "manifest.json"))
	if err != nil || string(receipt) != "receipt A" {
		t.Fatalf("new selection changed the original receipt: %q, %v", receipt, err)
	}
	after, err := os.Stat(shim)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("verified selection was replaced: %v", err)
	}
	if err := os.Chmod(shim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := install(first); err == nil {
		t.Fatal("reused a selected executable with an unexpected mode")
	}
	// The production controller leaves an invalid published pair in place.
	// Restore owner write permission so the fixture can remove its directory.
	t.Cleanup(func() {
		for _, p := range []pair{first, second} {
			_ = os.Chmod(filepath.Join(root.Name(), p.identity), 0o700)
		}
	})
}

// publishedSet installs one fixture set in a new root and returns its folder,
// left writable by its owner until the change under test is made.
func publishedSet(t *testing.T) (*os.File, pair, string) {
	t.Helper()
	root, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	p := browserPairFixture(t, []byte("bridge"), []byte("shim"), []byte("image-paste program"))
	if err := installPair(t.Context(), root, p, uint32(os.Geteuid()), uint32(os.Getegid())); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root.Name(), p.identity)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	return root, p, dir
}

// What the installer's check observes wrong in this build's set is damage: the
// installer refuses it as a DamagedCurrentSet and installs nothing over it.
func TestInstallerRefusesObservedDamageAsDamagedCurrentSet(t *testing.T) {
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	member := func(dir string) string { return filepath.Join(dir, ObserveName) }
	for _, tc := range []struct {
		name, cause string
		damage      func(dir string) error
	}{
		{"folder mode", "directory has unexpected ownership or mode", func(dir string) error { return os.Chmod(dir, 0o755) }},
		{"extra member", "missing or unexpected members", func(dir string) error {
			return errors.Join(os.WriteFile(filepath.Join(dir, "extra"), []byte("extra"), 0o444), os.Chmod(dir, 0o555))
		}},
		{"missing member", "missing or unexpected members", func(dir string) error {
			return errors.Join(os.Remove(member(dir)), os.Chmod(dir, 0o555))
		}},
		// The same count reaches the member's own open: its ENOENT must not
		// read as an absent set, which the installer would install.
		{"missing member, same count", "read installed program set member agent-observe: no such file or directory", func(dir string) error {
			return errors.Join(os.Remove(member(dir)), os.WriteFile(filepath.Join(dir, "other"), []byte("other"), 0o555), os.Chmod(dir, 0o555))
		}},
		{"member mode", "member agent-observe has unexpected ownership, type or mode", func(dir string) error {
			return errors.Join(os.Chmod(member(dir), 0o755), os.Chmod(dir, 0o555))
		}},
		{"member is a link", "member agent-observe: too many levels of symbolic links", func(dir string) error {
			return errors.Join(os.Remove(member(dir)), os.Symlink(filepath.Join(dir, shimName), member(dir)), os.Chmod(dir, 0o555))
		}},
		{"member is a folder", "member agent-observe has unexpected ownership, type or mode", func(dir string) error {
			return errors.Join(os.Remove(member(dir)), os.Mkdir(member(dir), 0o555), os.Chmod(dir, 0o555))
		}},
		{"member content", "member agent-observe differs from its build receipt", func(dir string) error {
			return errors.Join(os.Chmod(member(dir), 0o755), os.WriteFile(member(dir), []byte("REPORTER"), 0o755), os.Chmod(member(dir), 0o555), os.Chmod(dir, 0o555))
		}},
		{"member length", "member agent-observe has unexpected length", func(dir string) error {
			return errors.Join(os.Chmod(member(dir), 0o755), os.WriteFile(member(dir), []byte("reporter!"), 0o755), os.Chmod(member(dir), 0o555), os.Chmod(dir, 0o555))
		}},
		{"receipt", "member manifest.json differs from its build receipt", func(dir string) error {
			receipt := filepath.Join(dir, "manifest.json")
			data, err := os.ReadFile(receipt)
			if err != nil {
				return err
			}
			data[len(data)-1] = ' '
			return errors.Join(os.Chmod(receipt, 0o644), os.WriteFile(receipt, data, 0o644), os.Chmod(receipt, 0o444), os.Chmod(dir, 0o555))
		}},
		{"set is a file", "is not a folder", func(dir string) error {
			return errors.Join(os.RemoveAll(dir), os.WriteFile(dir, []byte("not a folder"), 0o444))
		}},
		{"set is a link", "is not a folder", func(dir string) error {
			other := dir + ".elsewhere"
			return errors.Join(os.Rename(dir, other), os.Chmod(other, 0o555), os.Symlink(other, dir))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, p, dir := publishedSet(t)
			if err := tc.damage(dir); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Lstat(dir)
			err := installPair(t.Context(), root, p, uid, gid)
			if !errors.As(err, new(DamagedCurrentSet)) || !strings.Contains(err.Error(), tc.cause) || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("installer refusal = %v, want a DamagedCurrentSet naming %q, not an absent set", err, tc.cause)
			}
			if after, _ := os.Lstat(dir); before == nil || after == nil || !os.SameFile(before, after) {
				t.Fatal("the installer replaced a published set")
			}
			if strings.HasPrefix(tc.name, "missing member") {
				if _, err := os.Lstat(member(dir)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("the installer installed over a set that is there: %v", err)
				}
			}
		})
	}
	// An absent set is installed, as before.
	root, p, dir := publishedSet(t)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := installPair(t.Context(), root, p, uid, gid); err != nil {
		t.Fatalf("an absent set was not installed: %v", err)
	}
	if err := verifyPair(int(root.Fd()), p.identity, p, uid, gid); err != nil {
		t.Fatalf("installed set: %v", err)
	}
}

// A set published under the same name while this installer staged its own is
// checked like the first check: damage there is a DamagedCurrentSet, and an
// intact one is kept, leaving the stage unpublished.
func TestInstallerChecksASetPublishedDuringStagingAsDamage(t *testing.T) {
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	stage := func(t *testing.T, root *os.File, p pair) string {
		t.Helper()
		dir, err := os.MkdirTemp(root.Name(), ".stage-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		for _, entry := range p.members() {
			if err := writeMember(dir, entry); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		return filepath.Base(dir)
	}
	root, p, dir := publishedSet(t)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	published, err := publishStage(int(root.Fd()), stage(t, root, p), p, uid, gid)
	if published || err != nil {
		t.Fatalf("an intact published set: published %v, %v", published, err)
	}
	root, p, dir = publishedSet(t)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for attempt := range 2 {
		var err error
		if attempt == 0 {
			_, err = publishStage(int(root.Fd()), stage(t, root, p), p, uid, gid)
		} else {
			err = installPair(t.Context(), root, p, uid, gid)
		}
		if !errors.As(err, new(DamagedCurrentSet)) || !strings.Contains(err.Error(), "unexpected ownership or mode") {
			t.Fatalf("attempt %d against the damaged set = %v, want a DamagedCurrentSet", attempt, err)
		}
	}
}

// A read that failed shows nothing that a new VM would fix: it keeps its own
// error, and the installer neither installs nor reports damage.
func TestInstallerKeepsAFailedReadOfAPublishedSet(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a folder without read permission")
	}
	root, p, dir := publishedSet(t)
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	err := installPair(t.Context(), root, p, uint32(os.Geteuid()), uint32(os.Getegid()))
	if err == nil || errors.As(err, new(DamagedCurrentSet)) || errors.Is(err, os.ErrNotExist) || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("failed read = %v, want its own permission error", err)
	}
	if err := currentSetError("/opt/yoloctl/box-program-sets/x", "/opt/yoloctl/box-program-sets/x", err); errors.As(err, new(DamagedCurrentSet)) {
		t.Fatalf("a failed read of the current set is damage: %v", err)
	}
}

// The install path is walked from base as the installer walks it from /: an
// absent folder is made (with create) or reported absent, a folder writable by
// others is A, and a file or a link in place of a folder is B.
func TestInstallPathDamage(t *testing.T) {
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	open := func(base string, create bool) error {
		root, err := openInstallPath(base, uid, gid, create)
		if err == nil {
			_ = root.Close()
		}
		return err
	}
	base := t.TempDir()
	if err := open(base, false); !errors.Is(err, os.ErrNotExist) || errors.As(err, new(DamagedCurrentSet)) {
		t.Fatalf("absent path without create = %v, want not-exist", err)
	}
	if err := open(base, true); err != nil {
		t.Fatalf("absent path with create = %v", err)
	}
	for _, dir := range []string{"opt", "opt/yoloctl", "opt/yoloctl/box-program-sets"} {
		info, err := os.Stat(filepath.Join(base, dir))
		if err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
			t.Fatalf("made folder %s: %v %v", dir, info, err)
		}
	}
	if err := open(base, false); err != nil {
		t.Fatalf("made path = %v", err)
	}
	yoloctl := filepath.Join(base, "opt", "yoloctl")
	if err := os.Chmod(yoloctl, 0o757); err != nil {
		t.Fatal(err)
	}
	for _, create := range []bool{false, true} {
		err := open(base, create)
		if !errors.As(err, new(DamagedCurrentSet)) || err.Error() != "browser peer install path "+yoloctl+" has an untrusted owner or writer" {
			t.Fatalf("A (create %v) = %v", create, err)
		}
		// A chat server on an older set reads the same path: still damage.
		if err := currentSetError("/opt/yoloctl/box-program-sets/older", "/opt/yoloctl/box-program-sets/current", err); !errors.As(err, new(DamagedCurrentSet)) {
			t.Fatalf("A for an older set = %v", err)
		}
	}
	for name, replace := range map[string]func(string) error{
		"file": func(path string) error { return os.WriteFile(path, []byte("not a folder"), 0o644) },
		"link": func(path string) error { return os.Symlink(t.TempDir(), path) },
	} {
		base := t.TempDir()
		if err := os.Mkdir(filepath.Join(base, "opt"), 0o755); err != nil {
			t.Fatal(err)
		}
		yoloctl := filepath.Join(base, "opt", "yoloctl")
		if err := replace(yoloctl); err != nil {
			t.Fatal(err)
		}
		for _, create := range []bool{false, true} {
			err := open(base, create)
			if !errors.As(err, new(DamagedCurrentSet)) || err.Error() != "browser peer install path "+yoloctl+" is not a folder" {
				t.Fatalf("B with a %s (create %v) = %v", name, create, err)
			}
			if err := currentSetError("/opt/yoloctl/box-program-sets/older", "/opt/yoloctl/box-program-sets/current", err); !errors.As(err, new(DamagedCurrentSet)) {
				t.Fatalf("B for an older set = %v", err)
			}
		}
	}
}
