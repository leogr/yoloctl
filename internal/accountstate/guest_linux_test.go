package accountstate

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// The account-storage actions on disposable directories. Only the mount
// check, root ownership, the bind mount and the mountpoint test are
// substituted: no mounts or privilege are needed. Disk ownership and the
// real bind are covered by the live agent-state smoke.

const guestSessionID = "7c9e6679-7425-40de-944b-e07fc1f90ae7"

type guestFixture struct {
	t     *testing.T
	disk  string
	root  string
	req   Request
	fs    parityFS
	owned [][3]any // name or "fd", uid, gid as requested
	binds [][2]string
	// mountpoint answers the mountpoint test for any target.
	mountpoint bool
}

func newGuestFixture(t *testing.T) *guestFixture {
	t.Helper()
	f := &guestFixture{t: t, fs: parityFS{FSType: "ext4", UUID: "native-uuid"}}
	f.disk = t.TempDir()
	f.root = filepath.Join(f.disk, "account-state")
	oldMount, oldChown, oldFchown, oldBind, oldPoint := nativeMountedExt4At, nativeChown, guestFchown, guestBindMount, guestMountpoint
	t.Cleanup(func() {
		nativeMountedExt4At, nativeChown, guestFchown, guestBindMount, guestMountpoint = oldMount, oldChown, oldFchown, oldBind, oldPoint
	})
	nativeMountedExt4At = func(int, string) (string, error) {
		if f.fs.FSType != "ext4" || f.fs.UUID == "" {
			return "", errNativeNotExt4
		}
		return f.fs.UUID, nil
	}
	// Tests run unprivileged: ownership is recorded as requested and given
	// to the test's own user.
	nativeChown = func(fd int, name string, uid, gid, flags int) error {
		f.owned = append(f.owned, [3]any{name, uid, gid})
		return unix.Fchownat(fd, name, os.Getuid(), os.Getgid(), flags)
	}
	guestFchown = func(fd, uid, gid int) error {
		f.owned = append(f.owned, [3]any{"fd", uid, gid})
		return unix.Fchown(fd, os.Getuid(), os.Getgid())
	}
	guestBindMount = func(source, target string) error {
		f.binds = append(f.binds, [2]string{source, target})
		return nil
	}
	guestMountpoint = func(string) (bool, error) { return f.mountpoint, nil }
	f.req = Request{Action: "initialize", Mount: f.disk, Root: f.root, ID: strings.Repeat("a", 32), UID: 1234, GID: 5678}
	if got, err := runGuest(f.req); err != nil || got.UUID != "native-uuid" {
		t.Fatalf("initialize: %+v, %v", got, err)
	}
	f.req.UUID, f.req.Account, f.req.Agent = "native-uuid", "personal", "codex"
	f.owned, f.binds = nil, nil
	return f
}

// run runs one action on the fixture's request, changed by edit.
func (f *guestFixture) run(action string, edit ...func(*Request)) (Result, error) {
	req := f.req
	req.Action = action
	for _, e := range edit {
		e(&req)
	}
	return runGuest(req)
}

func (f *guestFixture) must(action string, edit ...func(*Request)) Result {
	f.t.Helper()
	got, err := f.run(action, edit...)
	if err != nil {
		f.t.Fatalf("%s: %v", action, err)
	}
	return got
}

func (f *guestFixture) refuse(action string, edit ...func(*Request)) error {
	f.t.Helper()
	got, err := f.run(action, edit...)
	if err == nil {
		f.t.Fatalf("%s succeeded: %+v", action, got)
	}
	return err
}

func withPath(p string) func(*Request)      { return func(r *Request) { r.Path = p } }
func withData(d []byte) func(*Request)      { return func(r *Request) { r.Data = d } }
func withRoot(root string) func(*Request)   { return func(r *Request) { r.Root = root } }
func withAgent(agent string) func(*Request) { return func(r *Request) { r.Agent = agent } }

func (f *guestFixture) put(relative string, data any) {
	f.t.Helper()
	raw, ok := data.([]byte)
	if !ok {
		var err error
		if raw, err = json.Marshal(data); err != nil {
			f.t.Fatal(err)
		}
	}
	f.must("write", withPath(relative), withData(raw))
}

func (f *guestFixture) leaf() string { return filepath.Join(f.root, "personal", "codex") }

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names
}

// A first initialize writes the disk's marker, root-owned, and its
// account-state directory; a retry finds both and changes nothing; another
// space's marker is refused, and a missing one is written only while the
// disk has no declared UUID.
func TestGuestInitializeWritesTheMarkerOnceAndRetries(t *testing.T) {
	g := newGuestFixture(t)
	disk := g.disk
	marker, err := os.ReadFile(filepath.Join(disk, ownerMarker))
	if err != nil || string(marker) != strings.Repeat("a", 32) {
		t.Fatalf("marker %q, %v", marker, err)
	}
	if info, err := os.Stat(filepath.Join(disk, ownerMarker)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("marker mode", info, err)
	}
	init := func(r *Request) { r.UUID, r.Account, r.Agent = "", "", "" }
	if got := g.must("initialize", init); got.UUID != "native-uuid" {
		t.Fatal(got)
	}
	if len(g.owned) != 0 || len(g.binds) != 0 {
		t.Fatalf("a retry changed ownership or binds: %v %v", g.owned, g.binds)
	}
	_ = g.refuse("initialize", init, func(r *Request) { r.ID = strings.Repeat("b", 32) })
	if err := os.Remove(filepath.Join(disk, ownerMarker)); err != nil {
		t.Fatal(err)
	}
	if err := g.refuse("initialize"); !strings.Contains(err.Error(), "ownership marker is missing") {
		t.Fatal(err)
	}
	g.must("initialize", init)
	if !slices.Equal(g.owned, [][3]any{{"fd", 0, 0}}) {
		t.Fatalf("the marker is owned by root: %v", g.owned)
	}
}

// The private action's wire form: one strict request on stdin, a verify
// reply that is exactly its UUID, and the full result otherwise.
func TestGuestServesOneStrictRequest(t *testing.T) {
	f := newGuestFixture(t)
	serve := func(req any) (string, error) {
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err = ServeGuest(bytes.NewReader(raw), &out)
		return out.String(), err
	}
	verify := f.req
	verify.Action = "verify"
	out, err := serve(verify)
	if err != nil || out != "{\"uuid\":\"native-uuid\"}\n" {
		t.Fatalf("verify %q, %v", out, err)
	}
	if got, err := decodeAccountVerification([]byte(out)); err != nil || got.UUID != "native-uuid" {
		t.Fatal(got, err)
	}
	list := f.req
	list.Action = "list"
	f.must("mkdir")
	out, err = serve(list)
	var result Result
	if err != nil || json.Unmarshal([]byte(out), &result) != nil || !slices.Equal(result.Leaves, []string{"codex"}) {
		t.Fatalf("list %q, %v", out, err)
	}
	for _, bad := range []string{`{"action":"verify","extra":1}`, `{"action":"verify"} {}`, `[]`, `{"action":"format"}`} {
		var out bytes.Buffer
		if err := ServeGuest(strings.NewReader(bad), &out); err == nil || out.Len() != 0 {
			t.Fatalf("%s: %q, %v", bad, out.String(), err)
		}
	}
}

func TestGuestVerifyNeverCreatesOrRepairsABind(t *testing.T) {
	f := newGuestFixture(t)
	missing := filepath.Join(f.disk, "missing-bind")
	_ = f.refuse("verify", withRoot(missing))
	if exists(missing) || len(f.binds) != 0 {
		t.Fatal("verify created or bound the missing root")
	}
	wrong := filepath.Join(f.disk, "wrong-bind")
	if err := os.Mkdir(wrong, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := f.refuse("verify", withRoot(wrong)); !strings.Contains(err.Error(), "mount is unavailable") {
		t.Fatal(err)
	}
	if len(entries(t, wrong)) != 0 || len(f.binds) != 0 {
		t.Fatal("verify changed another directory")
	}
}

// Prepare binds the disk's own directory over an empty public root, once;
// an exact bind is left alone; another mount there is refused, as are a
// wrong disk and a missing marker, before anything is mounted.
func TestGuestPrepareBindsOnlyTheVerifiedDisk(t *testing.T) {
	f := newGuestFixture(t)
	if got := f.must("prepare"); got.UUID != "native-uuid" || len(f.binds) != 0 {
		t.Fatalf("the exact bind is kept: %+v %v", got, f.binds)
	}
	target := filepath.Join(f.disk, "var", "lib", "reboot-empty-bind")
	if got := f.must("prepare", withRoot(target)); got.UUID != "native-uuid" {
		t.Fatal(got)
	}
	if !slices.Equal(f.binds, [][2]string{{f.root, target}}) {
		t.Fatalf("binds %v", f.binds)
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatal("the public root is a private directory", info, err)
	}
	umask := unix.Umask(0)
	unix.Umask(umask)
	if parent, err := os.Stat(filepath.Dir(target)); err != nil || parent.Mode().Perm() != 0o777&^os.FileMode(umask) {
		t.Fatal("parents keep the usual mode", parent, err)
	}
	f.binds = nil
	f.mountpoint = true
	if err := f.refuse("prepare", withRoot(target)); !strings.Contains(err.Error(), "already mounts different storage") || len(f.binds) != 0 {
		t.Fatal(err, f.binds)
	}
	f.mountpoint = false
	for name, edit := range map[string]func(*Request){
		"uuid": func(r *Request) { r.UUID = "wrong" },
		"id":   func(r *Request) { r.ID = strings.Repeat("b", 32) },
	} {
		_ = f.refuse("prepare", withRoot(target), edit)
		if len(f.binds) != 0 {
			t.Fatal(name, "mounted", f.binds)
		}
	}
	if err := os.Remove(filepath.Join(f.disk, ownerMarker)); err != nil {
		t.Fatal(err)
	}
	if err := f.refuse("prepare", withRoot(target)); !strings.Contains(err.Error(), "ownership marker is missing") || len(f.binds) != 0 {
		t.Fatal(err, f.binds)
	}
	if exists(filepath.Join(f.disk, ownerMarker)) || len(entries(t, target)) != 0 {
		t.Fatal("prepare repaired the marker or wrote into the root")
	}
}

func TestGuestImportStatusRemove(t *testing.T) {
	f := newGuestFixture(t)
	if f.must("exists", withPath("auth.json")).Present {
		t.Fatal("present before import")
	}
	payload := []byte(`{"token":"never-log-this"}`)
	f.put("sub/auth.json", payload)
	file := filepath.Join(f.leaf(), "sub", "auth.json")
	if raw, err := os.ReadFile(file); err != nil || !bytes.Equal(raw, payload) {
		t.Fatal("written as supplied", err)
	}
	for path, mode := range map[string]os.FileMode{file: 0o600, f.leaf(): 0o700, filepath.Dir(file): 0o700, filepath.Join(f.root, "personal"): 0o700} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Fatal(path, info, err)
		}
	}
	if !f.must("exists", withPath("sub/auth.json")).Present {
		t.Fatal("absent after import")
	}
	if got := f.must("list").Leaves; !slices.Equal(got, []string{"codex"}) {
		t.Fatal(got)
	}
	f.must("remove")
	if exists(filepath.Join(f.root, "personal")) {
		t.Fatal("the account survived its removal")
	}
	f.must("remove") // a retry after a partial destroy
	if got := f.must("list"); got.Leaves == nil || len(got.Leaves) != 0 || got.Present {
		t.Fatal("a missing account lists nothing", got)
	}
}

// The account, its leaf and the directories below are root's, the box
// user's and the box user's; every file is the box user's.
func TestGuestImportOwnership(t *testing.T) {
	f := newGuestFixture(t)
	f.put("anthropic/configs/default.json", map[string]any{"authentication": map[string]any{"type": "user_oauth"}})
	f.put("anthropic/credentials/default.json", map[string]any{"type": "oauth_token", "access_token": "synthetic-access"})
	want := [][3]any{{"personal", 0, 0}, {"codex", 1234, 5678}, {"anthropic", 1234, 5678}, {"configs", 1234, 5678}, {"fd", 1234, 5678},
		{"credentials", 1234, 5678}, {"fd", 1234, 5678}}
	if !reflect.DeepEqual(f.owned, want) {
		t.Fatalf("ownership %v", f.owned)
	}
}

func (f *guestFixture) auth(format, profiles string) []AuthFinding {
	f.t.Helper()
	path := ".credentials.json"
	if format == "codex" {
		path = "auth.json"
	}
	spec, _ := json.Marshal(AuthStatusSpec{Format: format, ProfilesDir: profiles})
	return f.must("auth-status", withPath(path), withData(spec)).Auth
}

func outcomes(findings []AuthFinding) []string {
	var out []string
	for _, x := range findings {
		out = append(out, x.Outcome)
	}
	return out
}

func TestGuestAuthMaterialIsClassifiedWithoutValues(t *testing.T) {
	f := newGuestFixture(t)
	if got := outcomes(f.auth("claude", "anthropic")); !slices.Equal(got, []string{"missing", "missing"}) {
		t.Fatal("a missing leaf", got)
	}
	for _, tc := range []struct {
		format, file string
		good         any
	}{
		{"claude", ".credentials.json", map[string]any{"claudeAiOauth": map[string]any{"accessToken": "synthetic-access"}}},
		{"codex", "auth.json", map[string]any{"tokens": map[string]any{"access_token": "synthetic-access"}}},
		{"codex", "auth.json", map[string]any{"OPENAI_API_KEY": "synthetic-api"}},
	} {
		for _, body := range []struct {
			data any
			want string
		}{
			{[]byte(`{}`), "invalid"}, {[]byte(` `), "invalid"}, {[]byte(`not-json`), "invalid"}, {[]byte(`[]`), "invalid"},
			{map[string]any{"unknown": "synthetic-access"}, "unverified"}, {tc.good, "credentials-present"},
		} {
			f.put(tc.file, body.data)
			result := f.auth(tc.format, "")
			raw, _ := json.Marshal(result)
			if len(result) != 1 || result[0].Outcome != body.want || bytes.Contains(raw, []byte("synthetic")) {
				t.Fatalf("%s %v: %s", tc.format, body.data, raw)
			}
		}
		doc, err := json.Marshal(tc.good)
		if err != nil {
			t.Fatal(err)
		}
		atLimit := append(bytes.Repeat([]byte(" "), (1<<20)-len(doc)), doc...)
		f.put(tc.file, atLimit)
		if got := f.auth(tc.format, "")[0].Outcome; got != "credentials-present" {
			t.Fatal("credential at the 1 MiB limit", got)
		}
		f.put(tc.file, append(atLimit, '\n'))
		if got := f.auth(tc.format, "")[0].Outcome; got != "invalid" {
			t.Fatal("oversized material", got)
		}
	}
	f.put("auth.json", []byte(`{"OPENAI_API_KEY":"synthetic-api","OPENAI_API_KEY":""}`))
	if got := f.auth("codex", "")[0].Outcome; got != "invalid" {
		t.Fatal("a duplicate key", got)
	}
	// Without a format only presence is read.
	if got := f.auth("", ""); !slices.Equal(outcomes(got), []string{"file-present"}) || got[0].Source != ".credentials.json" {
		t.Fatal(got)
	}
	if err := f.refuse("auth-status", withPath("auth.json"), withData([]byte(`{"format":"unknown"}`))); !strings.Contains(err.Error(), "unsupported native auth format") {
		t.Fatal(err)
	}
}

func TestGuestAnthropicActiveProfileAndConfigAreRequired(t *testing.T) {
	f := newGuestFixture(t)
	f.put(".credentials.json", map[string]any{})
	f.put("anthropic/active_config", []byte("work\n"))
	f.put("anthropic/configs/work.json", map[string]any{"version": "1", "authentication": map[string]any{"type": "user_oauth"}})
	f.put("anthropic/credentials/work.json", map[string]any{"version": "1", "type": "oauth_token", "access_token": "synthetic-access"})
	if got := f.auth("claude", "anthropic"); !slices.Equal(outcomes(got), []string{"invalid", "credentials-present"}) || got[1].Source != "anthropic" {
		t.Fatal(got)
	}
	f.put("anthropic/configs/work.json", map[string]any{"authentication": map[string]any{"type": "workload_identity"}})
	if got := f.auth("claude", "anthropic")[1].Outcome; got != "external" {
		t.Fatal(got)
	}
	// External identity configuration is still external without a cached token.
	if err := os.Remove(filepath.Join(f.leaf(), "anthropic/credentials/work.json")); err != nil {
		t.Fatal(err)
	}
	if got := f.auth("claude", "anthropic")[1].Outcome; got != "external" {
		t.Fatal(got)
	}
	for selector, want := range map[string]string{"missing\n": "missing", "../outside": "invalid", "": "invalid", "a\tb": "invalid"} {
		f.put("anthropic/active_config", []byte(selector))
		if got := f.auth("claude", "anthropic"); got[1].Outcome != want || strings.Contains(got[1].Source, "outside") {
			t.Fatalf("%q: %v", selector, got)
		}
	}
	// No selector is the default profile.
	if err := os.Remove(filepath.Join(f.leaf(), "anthropic/active_config")); err != nil {
		t.Fatal(err)
	}
	f.put("anthropic/configs/default.json", map[string]any{"authentication": map[string]any{"type": "user_oauth"}})
	f.put("anthropic/credentials/default.json", map[string]any{"type": "oauth_token", "access_token": " "})
	if got := f.auth("claude", "anthropic")[1].Outcome; got != "invalid" {
		t.Fatal(got)
	}
	f.put("anthropic/credentials/default.json", map[string]any{"type": "api_key"})
	if got := f.auth("claude", "anthropic")[1].Outcome; got != "unverified" {
		t.Fatal(got)
	}
	f.put("anthropic/configs/default.json", map[string]any{"authentication": "user_oauth"})
	if got := f.auth("claude", "anthropic")[1].Outcome; got != "unverified" {
		t.Fatal(got)
	}
}

func TestGuestAuthReadsFailOnLinksAndAccessErrors(t *testing.T) {
	f := newGuestFixture(t)
	f.put("anthropic/configs/default.json", map[string]any{})
	if info, err := os.Stat(filepath.Join(f.leaf(), "anthropic/configs")); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal(info, err)
	}
	outside := filepath.Join(f.disk, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.leaf(), "anthropic/credentials")); err != nil {
		t.Fatal(err)
	}
	_ = f.refuse("write", withPath("anthropic/credentials/default.json"), withData([]byte("{}")))
	spec := withData([]byte(`{"format":"claude","profiles_dir":"anthropic"}`))
	if err := f.refuse("auth-status", withPath(".credentials.json"), spec); !errors.Is(err, errCredentialStorage) {
		t.Fatal(err)
	}
	if len(entries(t, outside)) != 0 {
		t.Fatal("a write followed the link")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission fixture requires unprivileged execution")
	}
	if err := os.Remove(filepath.Join(f.leaf(), "anthropic/credentials")); err != nil {
		t.Fatal(err)
	}
	f.put(".credentials.json", []byte("synthetic-private-material"))
	secret := filepath.Join(f.leaf(), ".credentials.json")
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}
	if err := f.refuse("auth-status", withPath(".credentials.json"), spec); !errors.Is(err, errCredentialStorage) {
		t.Fatal("an access error echoed its name", err)
	}
}

func TestGuestRemoveTakesTheLeafAndFollowsNoLink(t *testing.T) {
	f := newGuestFixture(t)
	f.put(".credentials.json", []byte("legacy-bytes"))
	f.put("anthropic/credentials/default.json", []byte("synthetic-new-bytes"))
	outside := filepath.Join(f.disk, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.leaf(), "anthropic", "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "keep"), filepath.Join(f.leaf(), "file-link")); err != nil {
		t.Fatal(err)
	}
	f.must("remove")
	if exists(filepath.Join(f.root, "personal")) {
		t.Fatal("the account survived")
	}
	if raw, err := os.ReadFile(filepath.Join(outside, "keep")); err != nil || string(raw) != "preserve" {
		t.Fatal("a removal followed a link", err)
	}
}

func TestGuestDiskIdentityFailsClosed(t *testing.T) {
	f := newGuestFixture(t)
	for _, edit := range []func(*Request){func(r *Request) { r.UUID = "wrong" }, func(r *Request) { r.ID = strings.Repeat("b", 32) }} {
		_ = f.refuse("mkdir", edit)
	}
	if exists(filepath.Join(f.root, "personal")) {
		t.Fatal("a refused disk was written")
	}
	if err := os.Remove(filepath.Join(f.disk, ownerMarker)); err != nil {
		t.Fatal(err)
	}
	_ = f.refuse("prepare")
	if exists(filepath.Join(f.disk, ownerMarker)) {
		t.Fatal("prepare recreated the marker")
	}
	for _, fs := range []parityFS{{FSType: "9p", UUID: "native-uuid"}, {FSType: "ext4"}} {
		f.fs = fs
		_ = f.refuse("mkdir")
	}
	if exists(filepath.Join(f.root, "personal")) {
		t.Fatal("a wrong filesystem was written")
	}
}

func TestGuestBindMustBeTheDeclaredDisk(t *testing.T) {
	f := newGuestFixture(t)
	other := filepath.Join(f.disk, "empty-fallback")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = f.refuse("write", withRoot(other), withPath("auth.json"), withData([]byte("x")))
	if len(entries(t, other)) != 0 || exists(filepath.Join(f.root, "personal")) {
		t.Fatal("a fallback directory was written")
	}
}

func TestGuestAccountAndNestedLinksAreNotFollowed(t *testing.T) {
	f := newGuestFixture(t)
	outside := filepath.Join(f.disk, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(outside, "auth.json")
	if err := os.WriteFile(victim, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	acct := filepath.Join(f.root, "personal")
	if err := os.Symlink(outside, acct); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"remove", "mkdir", "list"} {
		_ = f.refuse(action)
	}
	if err := os.Remove(acct); err != nil {
		t.Fatal(err)
	}
	f.must("mkdir")
	if err := os.Symlink(outside, filepath.Join(acct, "codex", "nested")); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"write", "exists"} {
		_ = f.refuse(action, withPath("nested/auth.json"), withData([]byte("x")))
	}
	if err := os.Symlink(victim, filepath.Join(acct, "codex", "auth.json")); err != nil {
		t.Fatal(err)
	}
	_ = f.refuse("exists", withPath("auth.json"))
	// Atomic replacement may replace the link itself; never its target.
	f.must("write", withPath("auth.json"), withData([]byte("x")))
	f.must("remove")
	if raw, err := os.ReadFile(victim); err != nil || string(raw) != "preserve" {
		t.Fatal("a link was followed", err)
	}
}

func TestGuestTraversalIsRejected(t *testing.T) {
	f := newGuestFixture(t)
	for _, p := range []string{"../auth.json", "/auth.json", "sub/../../auth.json", "sub//auth.json", "./auth.json"} {
		if err := f.refuse("write", withPath(p), withData([]byte("x"))); !strings.Contains(err.Error(), "invalid native file path") {
			t.Fatal(p, err)
		}
	}
	if exists(filepath.Join(f.root, "auth.json")) || exists(filepath.Join(f.disk, "auth.json")) {
		t.Fatal("a traversal wrote")
	}
}

func (f *guestFixture) resumeFile(edit ...func(*Request)) (Result, error) {
	edit = append([]func(*Request){withPath("projects/*/{{session_id}}.jsonl"), withData([]byte(guestSessionID))}, edit...)
	return f.run("resume-file", edit...)
}

func (f *guestFixture) mustResume() string {
	f.t.Helper()
	got, err := f.resumeFile()
	if err != nil {
		f.t.Fatal(err)
	}
	return got.Outcome
}

func TestGuestResumeFileMissingLeafIsUnavailableNotAbsent(t *testing.T) {
	f := newGuestFixture(t)
	if _, err := f.resumeFile(); err == nil || !strings.Contains(err.Error(), "account leaf unavailable") {
		t.Fatal(err)
	}
	if exists(filepath.Join(f.root, "personal")) {
		t.Fatal("a search created the account")
	}
	f.must("mkdir")
	if _, err := f.resumeFile(withAgent("missing-agent")); err == nil || !strings.Contains(err.Error(), "agent leaf unavailable") {
		t.Fatal(err)
	}
	if _, err := f.resumeFile(withAgent("")); err == nil {
		t.Fatal("no agent is no leaf")
	}
}

func TestGuestResumeFileSearchesOneLevelReadOnly(t *testing.T) {
	f := newGuestFixture(t)
	f.must("mkdir")
	if got := f.mustResume(); got != "absent" || len(entries(t, f.leaf())) != 0 {
		t.Fatal("absence is read-only", got)
	}
	f.put("projects/other/other-id.jsonl", []byte("private-transcript-canary"))
	f.put("projects/nested/subagents/"+guestSessionID+".jsonl", []byte("private-transcript-canary"))
	if got := f.mustResume(); got != "absent" {
		t.Fatal("search is one level", got)
	}
	f.put("projects/saved/"+guestSessionID+".jsonl", []byte("private-transcript-canary"))
	got, err := f.resumeFile()
	raw, _ := json.Marshal(got)
	if err != nil || got.Outcome != "present" || bytes.Contains(raw, []byte("private-transcript")) || bytes.Contains(raw, []byte("saved")) {
		t.Fatal(string(raw), err)
	}
	// Presence is metadata, not validation of content or uniqueness.
	if err := os.Remove(filepath.Join(f.leaf(), "projects/saved", guestSessionID+".jsonl")); err != nil {
		t.Fatal(err)
	}
	f.put("projects/empty/"+guestSessionID+".jsonl", []byte{})
	f.put("projects/duplicate/"+guestSessionID+".jsonl", []byte("x"))
	if got := f.mustResume(); got != "present" {
		t.Fatal(got)
	}
	// A missing prefix is absence.
	if got, err := f.resumeFile(withPath("other/*/{{session_id}}.jsonl")); err != nil || got.Outcome != "absent" {
		t.Fatal(got, err)
	}
}

func TestGuestResumeFileRefusesLinksAndSpecialCandidates(t *testing.T) {
	f := newGuestFixture(t)
	f.must("mkdir")
	outside := filepath.Join(f.disk, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	projects := filepath.Join(f.leaf(), "projects")
	if err := os.Symlink(outside, projects); err != nil {
		t.Fatal(err)
	}
	if _, err := f.resumeFile(); err == nil || !errors.Is(err, errConversation) {
		t.Fatal("a linked prefix", err)
	}
	if err := os.Remove(projects); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(projects, 0o700); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(projects, "linked")
	if err := os.Symlink(outside, linked); err != nil {
		t.Fatal(err)
	}
	if _, err := f.resumeFile(); err == nil || !strings.Contains(err.Error(), "linked entry") {
		t.Fatal("a linked project", err)
	}
	if err := os.Remove(linked); err != nil {
		t.Fatal(err)
	}
	candidate := filepath.Join(projects, "real", guestSessionID+".jsonl")
	if err := os.Mkdir(filepath.Dir(candidate), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "file"), candidate); err != nil {
		t.Fatal(err)
	}
	if _, err := f.resumeFile(); err == nil || !errors.Is(err, errConversation) {
		t.Fatal("a linked candidate", err)
	}
	if err := os.Remove(candidate); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(candidate, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.resumeFile(); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatal("a fifo candidate", err)
	}
}

func TestGuestResumeFilePermissionErrorsRefuse(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission fixture requires unprivileged execution")
	}
	f := newGuestFixture(t)
	f.put("projects/private/"+guestSessionID+".jsonl", []byte("x"))
	for relative, mode := range map[string]os.FileMode{"projects/private": 0o700, "projects/private/" + guestSessionID + ".jsonl": 0o600} {
		path := filepath.Join(f.leaf(), relative)
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		_, err := f.resumeFile()
		if chmodErr := os.Chmod(path, mode); chmodErr != nil {
			t.Fatal(chmodErr)
		}
		if err == nil || !errors.Is(err, errConversation) {
			t.Fatal(relative, err)
		}
	}
}

func TestGuestResumeFileIncompleteSearchAndBadRequestsRefuse(t *testing.T) {
	f := newGuestFixture(t)
	f.put("projects/a/other.jsonl", []byte("x"))
	f.put("projects/b/other.jsonl", []byte("x"))
	old := resumeScanEntries
	resumeScanEntries = 1
	_, err := f.resumeFile()
	resumeScanEntries = old
	if err == nil || !strings.Contains(err.Error(), "search limit exceeded") {
		t.Fatal(err)
	}
	for _, pattern := range []string{"../*/{{session_id}}.jsonl", "/projects/*/{{session_id}}.jsonl", "projects/**/{{session_id}}.jsonl",
		"projects/*/bad.jsonl", "*/{{session_id}}.jsonl", "projects/*/{{session_id}}", "projects/*/{{session_id}}{{session_id}}.jsonl", "pro jects/*/{{session_id}}.jsonl"} {
		if _, err := f.resumeFile(withPath(pattern)); err == nil || !strings.Contains(err.Error(), "invalid native resume") {
			t.Fatal(pattern, err)
		}
	}
	for _, id := range []string{"not-a-uuid", strings.ToUpper(guestSessionID), "{" + guestSessionID + "}"} {
		if _, err := f.resumeFile(withData([]byte(id))); err == nil || !strings.Contains(err.Error(), "invalid native conversation ID") {
			t.Fatal(id, err)
		}
	}
}

const agyStatusLine = "/usr/local/libexec/yoloctl/agent-statusline-agy"

func (f *guestFixture) statusLine(enable bool) (string, error) {
	spec, _ := json.Marshal(StatusLine{Enable: enable, Command: agyStatusLine})
	got, err := f.run("statusline", withAgent("agy"), withPath("antigravity-cli/settings.json"), withData(spec))
	return got.Outcome, err
}

func (f *guestFixture) mustStatusLine(enable bool) string {
	f.t.Helper()
	got, err := f.statusLine(enable)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func jsonEqual(t *testing.T, raw []byte, want string) {
	t.Helper()
	var got, expected any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("got %s, want %s", raw, want)
	}
}

func TestGuestStatusLineIsSetAndRestoredKeepingOtherKeys(t *testing.T) {
	f := newGuestFixture(t)
	settings := filepath.Join(f.root, "personal/agy/antigravity-cli/settings.json")
	stash := filepath.Join(filepath.Dir(settings), statusLineStash)
	read := func(path string) []byte {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	write := func(content string) {
		if err := os.WriteFile(settings, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// No settings yet: nothing is created, not even the leaf; the launcher
	// seeds the account with its defaults at the first start.
	if got := f.mustStatusLine(true); got != "absent" || exists(filepath.Join(f.root, "personal")) {
		t.Fatal(got)
	}
	f.must("write", withAgent("agy"), withPath("antigravity-cli/settings.json"), withData([]byte("{}")))
	if got := f.mustStatusLine(true); got != "enabled" {
		t.Fatal(got)
	}
	jsonEqual(t, read(settings), `{"statusLine":{"type":"command","command":"`+agyStatusLine+`","stack_with_default":true}}`)
	jsonEqual(t, read(stash), `{"v":1,"previous":null}`)
	if info, err := os.Stat(settings); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info, err)
	}
	if got := f.mustStatusLine(true); got != "unchanged" {
		t.Fatal(got)
	}
	if got := f.mustStatusLine(false); got != "removed" || exists(stash) {
		t.Fatal(got)
	}
	jsonEqual(t, read(settings), `{}`)
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if got := f.mustStatusLine(true); got != "absent" || exists(settings) || exists(stash) {
		t.Fatal("a missing file is never created", got)
	}
	if got := f.mustStatusLine(false); got != "unchanged" {
		t.Fatal(got)
	}
	// The user's own line: replaced with its layout, saved verbatim,
	// restored; every other key keeps its place and its text.
	theirs := `{"type":"command","command":"~/bin/line.sh","padding":1,"stack_with_default":false}`
	write(`{"model":"gemini","statusLine":` + theirs + `,"trustedWorkspaces":["/w"],"limit":123456789012345678901234567890,"ratio":1.50}`)
	if got := f.mustStatusLine(true); got != "enabled" {
		t.Fatal(got)
	}
	enabled := read(settings)
	jsonEqual(t, enabled, `{"model":"gemini","statusLine":{"type":"command","command":"`+agyStatusLine+`","padding":1,"stack_with_default":false},"trustedWorkspaces":["/w"],"limit":123456789012345678901234567890,"ratio":1.50}`)
	if !bytes.Contains(enabled, []byte("123456789012345678901234567890")) || !bytes.Contains(enabled, []byte("1.50")) ||
		bytes.Index(enabled, []byte(`"model"`)) > bytes.Index(enabled, []byte(`"statusLine"`)) ||
		bytes.Index(enabled, []byte(`"statusLine"`)) > bytes.Index(enabled, []byte(`"trustedWorkspaces"`)) {
		t.Fatalf("other keys keep their order and their numbers: %s", enabled)
	}
	jsonEqual(t, read(stash), `{"v":1,"previous":`+theirs+`}`)
	if got := f.mustStatusLine(false); got != "restored" {
		t.Fatal(got)
	}
	jsonEqual(t, read(settings), `{"model":"gemini","statusLine":`+theirs+`,"trustedWorkspaces":["/w"],"limit":123456789012345678901234567890,"ratio":1.50}`)
	// A disabled user line is kept but not chained: agy's line stays.
	off := `{"command":"x","enabled":false}`
	write(`{"statusLine":` + off + `}`)
	f.mustStatusLine(true)
	var doc struct {
		StatusLine map[string]any `json:"statusLine"`
	}
	if err := json.Unmarshal(read(settings), &doc); err != nil || doc.StatusLine["stack_with_default"] != true {
		t.Fatal(doc, err)
	}
	f.mustStatusLine(false)
	jsonEqual(t, read(settings), `{"statusLine":`+off+`}`)
	// A line changed by hand since enabling is the user's: not ours to restore.
	f.mustStatusLine(true)
	write(`{"statusLine":{"command":"mine"}}`)
	if got := f.mustStatusLine(false); got != "unchanged" {
		t.Fatal(got)
	}
	jsonEqual(t, read(settings), `{"statusLine":{"command":"mine"}}`)
	for _, owned := range f.owned {
		if owned[0] == "fd" && (owned[1] != 1234 || owned[2] != 5678) {
			t.Fatal("a written file is not the box user's", owned)
		}
	}
}

func TestGuestStatusLineRefusesWhatItCannotKeep(t *testing.T) {
	f := newGuestFixture(t)
	f.must("write", withAgent("agy"), withPath("antigravity-cli/settings.json"), withData([]byte("{}")))
	f.mustStatusLine(true)
	settings := filepath.Join(f.root, "personal/agy/antigravity-cli/settings.json")
	before, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{`{"a":1,"a":2}`, `{"a":{"b":1,"b":2}}`, `[]`, `{"a":NaN}`, `{"synthetic-private-value":`, `{} {}`} {
		if err := os.WriteFile(settings, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		var refusal *StatusLineFileError
		if _, err := f.statusLine(false); !errors.As(err, &refusal) || refusal.Saved || strings.Contains(err.Error(), "synthetic-private-value") {
			t.Fatalf("malformed settings diagnostic: %v", err)
		}
		if raw, _ := os.ReadFile(settings); string(raw) != content {
			t.Fatal("a refused file was rewritten")
		}
	}
	if err := os.WriteFile(settings, before, 0o600); err != nil {
		t.Fatal(err)
	}
	stash := filepath.Join(filepath.Dir(settings), statusLineStash)
	for _, saved := range []string{`{"v":2}`, `{"v":1}`, `{"previous":null}`, `{"synthetic-private-value":`} {
		if err := os.WriteFile(stash, []byte(saved), 0o600); err != nil {
			t.Fatal(err)
		}
		var refusal *StatusLineFileError
		if _, err := f.statusLine(false); !errors.As(err, &refusal) || !refusal.Saved || !refusal.EditSettings || !strings.Contains(err.Error(), "restore statusLine by hand") || strings.Contains(err.Error(), "synthetic-private-value") {
			t.Fatalf("damaged backup diagnostic: %v", err)
		}
		if raw, _ := os.ReadFile(settings); !bytes.Equal(raw, before) {
			t.Fatal("an unreadable stash rewrote the settings")
		}
	}
	// Links are never followed, for the settings or the saved line.
	outside := filepath.Join(f.disk, "outside.json")
	if err := os.WriteFile(outside, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, settings); err != nil {
		t.Fatal(err)
	}
	if _, err := f.statusLine(true); err == nil {
		t.Fatal("a linked settings file was read")
	}
	if raw, _ := os.ReadFile(outside); string(raw) != "{}" {
		t.Fatal("a link was written through")
	}
	// An account that never existed changes nothing either way.
	f.req.Account = "other"
	for _, enable := range []bool{false, true} {
		if got := f.mustStatusLine(enable); got != "absent" {
			t.Fatal(got)
		}
	}
	if exists(filepath.Join(f.root, "other")) {
		t.Fatal("a statusline created the account")
	}
}

func TestGuestStatusLineRefusalTraversesGuestReply(t *testing.T) {
	f := newGuestFixture(t)
	const private = "synthetic-private-value"
	writeStatusLineFixture(t, f, `{"`+private+`":`)
	req := f.req
	req.Action, req.Agent, req.Path = "statusline", "agy", fixtureSettingsPath
	req.Data = []byte(`{"enable":true,"command":"` + agyStatusLine + `"}`)
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var reply bytes.Buffer
	if err := ServeGuest(bytes.NewReader(body), &reply); err != nil || strings.Contains(reply.String(), private) || strings.Contains(reply.String(), req.Path) {
		t.Fatalf("guest refusal %q, err=%v", reply.String(), err)
	}
	old := accountStateCommand
	t.Cleanup(func() { accountStateCommand = old })
	accountStateCommand = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", `printf '%s' "$1"`, "sh", reply.String())
	}
	_, err = ExecuteForDisk(t.Context(), "fixture", req.ID, req.UUID, req.UID, req.GID, req)
	var refusal *StatusLineFileError
	if !errors.As(err, &refusal) || refusal.Saved || refusal.Reason != "file is not strict JSON" {
		t.Fatalf("decoded refusal: %v", err)
	}
}

func TestStatusLineEntryTypes(t *testing.T) {
	f := newGuestFixture(t)
	const original = `{"statusLine":{"command":"printf kept"}}`
	settings, stash := writeStatusLineFixture(t, f, original)
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Dir(settings))
	socket, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Base(settings), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.statusLine(false)
	if closeErr := socket.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	var refusal *StatusLineFileError
	if !errors.As(err, &refusal) || refusal.Saved || !strings.Contains(refusal.Reason, "socket") || !strings.Contains(refusal.Repair, "regular") {
		t.Errorf("settings socket: %v", err)
	}

	writeStatusLineFixture(t, f, original)
	if err := os.Mkdir(stash, 0700); err != nil {
		t.Fatal(err)
	}
	_, err = f.statusLine(true)
	if !errors.As(err, &refusal) || !refusal.Saved || !strings.Contains(refusal.Reason, "directory") || !strings.Contains(refusal.Repair, "move") {
		t.Errorf("backup directory: %v", err)
	}
	assertStatusLineFile(t, settings, original)
	if err := os.Rename(stash, stash+".old"); err != nil {
		t.Fatal(err)
	}
	f.mustStatusLine(true)
	if got := f.mustStatusLine(false); got != "restored" {
		t.Fatal(got)
	}
	assertStatusLineFile(t, settings, original+"\n")
}

// Request data never appears in an error: a failed write names no bytes.
func TestGuestErrorsCarryNoRequestData(t *testing.T) {
	f := newGuestFixture(t)
	secret := []byte("synthetic-secret-value")
	for _, edit := range [][]func(*Request){
		{withRoot(filepath.Join(f.disk, "missing")), withPath("auth.json"), withData(secret)},
		{withPath("../x"), withData(secret)},
		{withPath("auth.json"), withData(secret), func(r *Request) { r.UUID = "wrong" }},
	} {
		err := f.refuse("write", edit...)
		if strings.Contains(err.Error(), string(secret)) || strings.Contains(err.Error(), base64.StdEncoding.EncodeToString(secret)) {
			t.Fatal(err)
		}
	}
	f.must("write", withAgent("agy"), withPath("s.json"), withData([]byte("{}")))
	if err := f.refuse("statusline", withAgent("agy"), withPath("s.json"), withData(secret)); strings.Contains(err.Error(), string(secret)) {
		t.Fatal(err)
	}
}

// The mountpoint test: a mount's root is one, a directory within a mount is
// not.
func TestGuestMountpointTest(t *testing.T) {
	if mounted, err := isMountpoint("/proc"); err != nil || !mounted {
		t.Fatal("/proc", mounted, err)
	}
	if mounted, err := isMountpoint(t.TempDir()); err != nil || mounted {
		t.Fatal("a temporary directory", mounted, err)
	}
	if _, err := isMountpoint(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing root")
	}
}

// A failed write to a selected Anthropic profile (the destination is a
// directory, so the rename fails) reports the operation and its reason,
// never the selector or the credential bytes; so does the action's whole
// stderr line through ServeGuest.
func TestGuestWriteFailureHidesPrivateNames(t *testing.T) {
	f := newGuestFixture(t)
	const selector = "synthetic-private-selector"
	secret := []byte(`{"access_token":"synthetic-secret-token"}`)
	f.must("mkdir")
	if err := os.MkdirAll(filepath.Join(f.leaf(), "anthropic/credentials", selector+".json", "occupied"), 0o700); err != nil {
		t.Fatal(err)
	}
	req := f.req
	req.Action, req.Path, req.Data = "write", "anthropic/credentials/"+selector+".json", secret
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = ServeGuest(bytes.NewReader(raw), &out)
	if err == nil || out.Len() != 0 {
		t.Fatalf("a write over a directory: %q, %v", out.String(), err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "replace file") || strings.Contains(msg, selector) || strings.Contains(msg, "synthetic-secret") ||
		strings.Contains(msg, base64.StdEncoding.EncodeToString(secret)) {
		t.Fatalf("diagnostic %q", msg)
	}
	if !errors.Is(err, unix.EISDIR) && !errors.Is(err, unix.ENOTEMPTY) && !errors.Is(err, unix.EEXIST) {
		t.Fatalf("the filesystem reason is kept: %v", err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(f.leaf(), "anthropic/credentials/.yoloctl-*"))
	if len(leftovers) != 0 {
		t.Fatal("the temporary file was left", leftovers)
	}
}

// check-write tells what write would refuse, and changes nothing: a directory
// at the name, or a parent that is no directory. A link would be replaced and a
// missing folder created, so both pass.
func TestGuestCheckWriteFindsWhatWriteCannotReplace(t *testing.T) {
	f := newGuestFixture(t)
	f.must("check-write", withPath("anthropic/credentials/work.json"))
	if exists(filepath.Join(f.root, "personal")) {
		t.Fatal("the check created the account")
	}
	f.must("mkdir")
	credentials := filepath.Join(f.leaf(), "anthropic/credentials")
	if err := os.MkdirAll(filepath.Join(credentials, "folder.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(credentials, "file.json"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("folder.json", filepath.Join(credentials, "link.json")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"file.json", "link.json", "new.json", "missing/new.json"} {
		f.must("check-write", withPath("anthropic/credentials/"+name))
	}
	before := entries(t, credentials)
	for path, want := range map[string]error{
		"anthropic/credentials/folder.json":        unix.EISDIR,
		"anthropic/credentials/file.json/new.json": unix.ENOTDIR,
	} {
		if err := f.refuse("check-write", withPath(path)); !errors.Is(err, want) || strings.Contains(err.Error(), ".json") {
			t.Errorf("%s: %v", path, err)
		}
		_ = f.refuse("write", withPath(path), withData([]byte("new")))
	}
	if after := entries(t, credentials); !slices.Equal(before, after) {
		t.Fatalf("the check changed the folder: %q, then %q", before, after)
	}
	if got, err := os.ReadFile(filepath.Join(credentials, "file.json")); err != nil || string(got) != "kept" {
		t.Fatalf("the check changed a file: %q, %v", got, err)
	}
}

// A removal that fails below the account names no entry it met.
func TestGuestRemoveFailureHidesPrivateNames(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission fixture requires unprivileged execution")
	}
	f := newGuestFixture(t)
	const project = "synthetic-private-project"
	f.put("projects/"+project+"/session.jsonl", []byte("x"))
	locked := filepath.Join(f.leaf(), "projects", project)
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	err := f.refuse("remove")
	if strings.Contains(err.Error(), project) || strings.Contains(err.Error(), "session.jsonl") || !errors.Is(err, unix.EACCES) {
		t.Fatalf("diagnostic %q", err)
	}
}

// The parser takes up to 10000 nested containers, a scalar inside the
// deepest one included, as the library does; one container more is
// refused.
func TestParseStrictObjectNestingLimit(t *testing.T) {
	doc := func(containers int, leaf string) []byte { // the object plus containers-1 arrays
		return []byte(`{"deep":` + strings.Repeat("[", containers-1) + leaf + strings.Repeat("]", containers-1) + `}`)
	}
	for _, leaf := range []string{"1", `"x"`, ""} {
		if _, err := parseStrictObject(doc(strictJSONDepth, leaf)); err != nil {
			t.Fatalf("%d containers around %q: %v", strictJSONDepth, leaf, err)
		}
		if _, err := parseStrictObject(doc(strictJSONDepth+1, leaf)); err == nil {
			t.Fatalf("%d containers around %q accepted", strictJSONDepth+1, leaf)
		}
	}
}

func TestGuestStatusLineKeepsRawValuesCompact(t *testing.T) {
	f := newGuestFixture(t)
	deep := strings.Repeat("[", 750) + "1.50" + strings.Repeat("]", 750)
	const retained = `"z":{"b":"\u0061", "a":2.00},"a":`
	original := "{" + retained + deep + "}\n"
	settings, stash := writeStatusLineFixture(t, f, original)
	f.mustStatusLine(true)
	if got := f.mustStatusLine(false); got != "removed" || exists(stash) {
		t.Fatal(got)
	}
	assertStatusLineFile(t, settings, original)
	f.mustStatusLine(true)
	assertStatusLineFile(t, settings, "{"+retained+deep+`,`+fixtureReporterMember+"}\n")

	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(original), "", "  "); err != nil || pretty.Len() <= 1<<20 {
		t.Fatalf("previous-format fixture: %d bytes, %v", pretty.Len(), err)
	}
	old, err := parseStrictObject(pretty.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	writeStatusLineFixture(t, f, pretty.String())
	f.mustStatusLine(true)
	f.mustStatusLine(false)
	assertStatusLineFile(t, settings, string(old.compact())+"\n")
}

const fixtureSettingsPath = "antigravity-cli/settings.json"
const fixtureReporterMember = `"statusLine":{"type":"command","command":"` + agyStatusLine + `","stack_with_default":true}`

func writeStatusLineFixture(t *testing.T, f *guestFixture, raw string) (string, string) {
	t.Helper()
	f.must("write", withAgent("agy"), withPath(fixtureSettingsPath), withData([]byte(raw)))
	settings := filepath.Join(f.root, "personal", "agy", fixtureSettingsPath)
	return settings, filepath.Join(filepath.Dir(settings), statusLineStash)
}

func assertStatusLineFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s: expected %d bytes with the original content, got %d bytes, err=%v", filepath.Base(path), len(want), len(got), err)
	}
}

func TestGuestStatusLineChecksFinishedBackupBeforeWriting(t *testing.T) {
	const maxBackup = 1 << 20
	const head, tail = `{"command":"printf kept","metadata":"`, `"}`
	const backupHead = `{"v":1,"previous":`
	const settingsHead = `{"statusLine":`
	for _, tc := range []struct {
		name string
		size int
	}{
		{"exact backup limit", maxBackup},
		{"one byte over backup limit", maxBackup + 1},
		{"exact old settings limit", maxBackup + len(backupHead) - len(settingsHead)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGuestFixture(t)
			previous := head + strings.Repeat("x", tc.size-len(backupHead)-len(head)-len(tail)-1) + tail
			original := settingsHead + previous + "}"
			settings, stash := writeStatusLineFixture(t, f, original)
			const prior = `{"v":1,"previous":null}`
			if err := os.WriteFile(stash, []byte(prior), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.size > maxBackup {
				var refusal *StatusLineFileError
				if _, err := f.statusLine(true); !errors.As(err, &refusal) || !refusal.Saved || !refusal.EditSettings || !strings.Contains(err.Error(), "shorten") {
					t.Errorf("oversized backup: %v", err)
				}
				assertStatusLineFile(t, settings, original)
				assertStatusLineFile(t, stash, prior)
				return
			}
			f.mustStatusLine(true)
			assertStatusLineFile(t, stash, backupHead+previous+"}")
			f.mustStatusLine(false)
			assertStatusLineFile(t, settings, original+"\n")
		})
	}
}

func TestGuestStatusLineChecksFinishedSettingsBeforeWriting(t *testing.T) {
	const limit = 10 << 20
	f := newGuestFixture(t)
	const prefix = `{"value":"`
	const tail = `",` + fixtureReporterMember + "}\n"
	value := strings.Repeat("x", limit-len(prefix)-len(tail))
	before := prefix + value + `x"}`
	settings, stash := writeStatusLineFixture(t, f, before)
	if _, err := f.statusLine(true); err == nil || !strings.Contains(err.Error(), "would exceed 10 MiB") {
		t.Errorf("oversized settings output: %v", err)
	}
	assertStatusLineFile(t, settings, before)
	if exists(stash) {
		t.Fatal("enable wrote the backup before checking settings")
	}
	tooLarge := strings.Repeat(" ", limit+1-len("{}")) + "{}"
	writeStatusLineFixture(t, f, tooLarge)
	if _, err := f.statusLine(true); err == nil || !strings.Contains(err.Error(), "file exceeds 10 MiB") {
		t.Errorf("oversized settings input: %v", err)
	}
	assertStatusLineFile(t, settings, tooLarge)
	writeStatusLineFixture(t, f, prefix+value+`"}`)
	f.mustStatusLine(true)
	assertStatusLineFile(t, settings, prefix+value+tail)
	if got := f.mustStatusLine(false); got != "removed" {
		t.Fatal(got)
	}
	assertStatusLineFile(t, settings, prefix+value+"\"}\n")
}

func TestGuestStatusLineRestoresOlderLargeBackupAfterRepair(t *testing.T) {
	const limit = 10 << 20
	const head, tail = `{"v":1,"previous":{"command":"printf kept","metadata":"`, `"}}`
	saved := head + strings.Repeat("x", limit-len(head)-len(tail)) + tail
	f := newGuestFixture(t)
	const before = `{"another":1,` + fixtureReporterMember + `}`
	settings, stash := writeStatusLineFixture(t, f, before)
	for _, tc := range []struct{ content, want string }{
		{saved + "\n", "exceeds 10 MiB"},
		{saved, "would exceed 10 MiB"},
	} {
		if err := os.WriteFile(stash, []byte(tc.content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := f.statusLine(false); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("disable: %v, want %s", err, tc.want)
		}
		assertStatusLineFile(t, settings, before)
		assertStatusLineFile(t, stash, tc.content)
	}
	writeStatusLineFixture(t, f, "{"+fixtureReporterMember+"}")
	if got := f.mustStatusLine(false); got != "restored" || exists(stash) {
		t.Fatal(got)
	}
	assertStatusLineFile(t, settings, `{"statusLine":`+strings.TrimPrefix(saved, `{"v":1,"previous":`)+"\n")
}
