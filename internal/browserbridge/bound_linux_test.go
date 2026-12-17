package browserbridge

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestBrowserBoundSetAllowsCompatibleOldSelection(t *testing.T) {
	root, first, addProgram := additiveBrowserSets(t, []byte("bridge"), []byte("shim"))
	second := addProgram()
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	for _, set := range []pair{first, second} {
		peers, err := verifyBoundPeers(root, set.identity, runtime.GOARCH, uid, gid)
		if err != nil || !peers.matches(second) {
			t.Fatalf("same peers in set %s: %v", set.identity, err)
		}
		if got, want := peers.matchesImage(second), set.identity == second.identity; got != want {
			t.Fatalf("image compatibility for set %s = %t, want %t", set.identity, got, want)
		}
	}
	alias := filepath.Join(root.Name(), "lookalike")
	if err := os.Symlink(first.identity, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyBoundPeers(root, filepath.Base(alias), runtime.GOARCH, uid, gid); err == nil {
		t.Fatal("accepted a symlink as the bound set")
	}
	// The receipt alone is not sufficient. Take away the installed shim.
	if err := os.Chmod(filepath.Join(root.Name(), first.identity), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root.Name(), first.identity, shimName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root.Name(), first.identity), 0o555); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyBoundPeers(root, first.identity, runtime.GOARCH, uid, gid); err == nil {
		t.Fatal("accepted a set with a receipt but no shim")
	}
}

func TestBrowserBoundSetValiditySurvivesRebuiltShim(t *testing.T) {
	root, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	first := browserPairFixture(t, []byte("bridge"), []byte("old shim"), nil)
	second := browserPairFixture(t, first.bridge, []byte("rebuilt shim"), nil)
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	for _, set := range []pair{first, second} {
		if err := installPair(t.Context(), root, set, uid, gid); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(root.Name(), set.identity), 0o700) })
	}
	older, err := verifyBoundPeers(root, first.identity, runtime.GOARCH, uid, gid)
	if err != nil || !older.matches(first) {
		t.Fatalf("old selection must still verify under its own receipt: %v", err)
	}
	newer, err := verifyBoundPeers(root, second.identity, runtime.GOARCH, uid, gid)
	if err != nil || !newer.matches(second) {
		t.Fatalf("new selection must verify under its own receipt: %v", err)
	}
	if older.matches(second) {
		t.Fatal("a holder built for the new shim accepted the old peer")
	}
}

func TestBrowserBoundSetOpensBothNamesAfterAdditiveUpgrade(t *testing.T) {
	fixture := os.Getenv("YOLOCTL_BROWSER_FIXTURE_PAIR")
	if fixture == "" {
		t.Skip("run make test-browser-bridge to build the private Rust fixture peers")
	}
	read := func(name string) []byte {
		t.Helper()
		value, err := os.ReadFile(filepath.Join(fixture, name))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	root, first, addProgram := additiveBrowserSets(t, read(bridgeName), read(shimName))
	source := filepath.Join(root.Name(), first.identity)
	endpoint, err := os.MkdirTemp("/tmp", "yoloctl-browser-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(endpoint) })
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	peers, err := verifyBoundPeers(root, first.identity, runtime.GOARCH, uid, gid)
	if err != nil || !peers.matches(first) {
		t.Fatalf("first holder's peers: %v", err)
	}
	exerciseBoundBridge(t, source, endpoint)

	second := addProgram()
	peers, err = verifyBoundPeers(root, first.identity, runtime.GOARCH, uid, gid)
	if err != nil || !peers.matches(second) {
		t.Fatalf("replacement holder's peers: %v", err)
	}
	exerciseBoundBridge(t, source, endpoint)

	if _, err := os.Stat(filepath.Join(source, imageName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the old set gained the new program: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root.Name(), second.identity, imageName)); err != nil {
		t.Fatalf("the new set lacks its extra program: %v", err)
	}
}

// A set published before the reporter joined it has no agent-observe and no
// observe hash in its receipt. Boxes still bound to it keep their browser.
func TestBrowserBoundSetFromBeforeTheReporter(t *testing.T) {
	root, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	target := map[string]string{"amd64": "x86_64-unknown-linux-musl", "arm64": "aarch64-unknown-linux-musl"}[runtime.GOARCH]
	if target == "" {
		t.Skip("browser peers are packaged for Linux amd64 and arm64")
	}
	bridge, shim := []byte("bridge"), []byte("shim")
	record, err := json.Marshal(map[string]any{
		"compiler":  "rust fixture",
		"artifacts": map[string]artifact{runtime.GOARCH: {Target: target, Bridge: digest(bridge), Shim: digest(shim)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, identity, err := readReceipt(record, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root.Name(), identity)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []member{{bridgeName, 0o555, bridge}, {"manifest.json", 0o444, record}, {shimName, 0o555, shim}} {
		if err := writeMember(dir, entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	current := browserPairFixture(t, bridge, shim, nil)
	peers, err := verifyBoundPeers(root, identity, runtime.GOARCH, uint32(os.Geteuid()), uint32(os.Getegid()))
	if err != nil || !peers.matches(current) {
		t.Fatalf("a set without the reporter must keep its browser peers: %v", err)
	}
	if identity == current.identity {
		t.Fatal("adding the reporter must publish a new set")
	}
}

// The reporter's hash is checked like the peers' once the receipt lists it.
func TestBrowserBoundSetChecksTheReporter(t *testing.T) {
	root, first, _ := additiveBrowserSets(t, []byte("bridge"), []byte("shim"))
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	dir := filepath.Join(root.Name(), first.identity)
	if _, err := verifyBoundPeers(root, first.identity, runtime.GOARCH, uid, gid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ObserveName)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed!"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyBoundPeers(root, first.identity, runtime.GOARCH, uid, gid); err == nil {
		t.Fatal("accepted a set whose reporter differs from its receipt")
	}
}

// A set that fails its check is a damaged current set only when it is the set
// this build binds now and its folder is there: a box recreate would bind that
// one again. A damaged older set or an absent one keeps its error.
func TestBoundSetReportsADamagedCurrentSet(t *testing.T) {
	root, older, next := additiveBrowserSets(t, []byte("bridge"), []byte("shim"))
	current := next()
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	currentSource := filepath.Join(InstallRoot, current.identity)
	for _, set := range []pair{older, current} {
		dir := filepath.Join(root.Name(), set.identity)
		member := filepath.Join(dir, ObserveName)
		for _, step := range []func() error{
			func() error { return os.Chmod(dir, 0o700) },
			func() error { return os.Chmod(member, 0o755) },
			func() error { return os.WriteFile(member, []byte("damaged!"), 0o755) },
			func() error { return os.Chmod(member, 0o555) },
			func() error { return os.Chmod(dir, 0o555) },
		} {
			if err := step(); err != nil {
				t.Fatal(err)
			}
		}
		_, err := verifyBoundPeers(root, set.identity, runtime.GOARCH, uid, gid)
		if err == nil {
			t.Fatal("accepted a set whose reporter differs from its receipt")
		}
		err = currentSetError(filepath.Join(InstallRoot, set.identity), currentSource, err)
		if got, want := errors.As(err, new(DamagedCurrentSet)), set.identity == current.identity; got != want || err == nil {
			t.Fatalf("set %s: damaged current set %v, want %v (%v)", set.identity, got, want, err)
		}
	}
	if err := currentSetError(currentSource, currentSource, nil); err != nil {
		t.Fatalf("an intact current set is not damaged: %v", err)
	}
	// An absent folder is what the installer installs (installPair), so a box
	// recreate puts the set back: it keeps its plain error and the box line.
	absent := browserPairFixture(t, []byte("other bridge"), []byte("shim"), []byte("image-paste program"))
	_, err := verifyBoundPeers(root, absent.identity, runtime.GOARCH, uid, gid)
	absentSource := filepath.Join(InstallRoot, absent.identity)
	if err = currentSetError(absentSource, absentSource, err); !errors.Is(err, os.ErrNotExist) || errors.As(err, new(DamagedCurrentSet)) {
		t.Fatalf("an absent current set must keep its not-exist error: %v", err)
	}
	// A file removed from a set that is there is refused by the installer, so
	// only a new VM replaces the set: the space line.
	root, _, next = additiveBrowserSets(t, []byte("bridge"), []byte("shim"))
	current = next()
	dir := filepath.Join(root.Name(), current.identity)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, ObserveName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	_, err = verifyBoundPeers(root, current.identity, runtime.GOARCH, uid, gid)
	source := filepath.Join(InstallRoot, current.identity)
	if err = currentSetError(source, source, err); !errors.As(err, new(DamagedCurrentSet)) {
		t.Fatalf("a current set with a removed file must be damaged: %v", err)
	}
	if err := installPair(t.Context(), root, current, uid, gid); err == nil {
		t.Fatal("the installer replaced a published set")
	}
	// A companion that selects no set has no current source to match.
	if err := currentSetError("", "", errors.New("unreadable")); errors.As(err, new(DamagedCurrentSet)) {
		t.Fatal("an empty source matched an empty current set")
	}
}

func additiveBrowserSets(t *testing.T, bridge, shim []byte) (*os.File, pair, func() pair) {
	t.Helper()
	root, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	first := browserPairFixture(t, bridge, shim, nil)
	if err := installPair(t.Context(), root, first, uint32(os.Geteuid()), uint32(os.Getegid())); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root.Name(), first.identity), 0o700) })

	return root, first, func() pair {
		t.Helper()
		// Simulate a later companion publishing a complete set with one more box
		// program. The browser peer bytes and the original directory stay put.
		second := browserPairFixture(t, bridge, shim, []byte("image-paste program"))
		if err := installPair(t.Context(), root, second, uint32(os.Geteuid()), uint32(os.Getegid())); err != nil {
			t.Fatal(err)
		}
		next := filepath.Join(root.Name(), second.identity)
		t.Cleanup(func() { _ = os.Chmod(next, 0o700) })
		return second
	}
}

func browserPairFixture(t *testing.T, bridge, shim, image []byte) pair {
	t.Helper()
	target := map[string]string{"amd64": "x86_64-unknown-linux-musl", "arm64": "aarch64-unknown-linux-musl"}[runtime.GOARCH]
	if target == "" {
		t.Skip("browser peers are packaged for Linux amd64 and arm64")
	}
	observe := []byte("reporter")
	info := artifact{Target: target, Bridge: digest(bridge), Shim: digest(shim), Observe: digest(observe)}
	var teamTool []byte
	if len(image) > 0 {
		teamTool = []byte("board tool")
		info.TeamTool = digest(teamTool)
		info.ImagePaste = digest(image)
	}
	receipt := map[string]any{
		"compiler":  "rust fixture",
		"artifacts": map[string]artifact{runtime.GOARCH: info},
	}
	record, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	_, identity, err := readReceipt(record, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	return pair{teamTool: teamTool, identity: identity, bridge: bridge, shim: shim, image: image, observe: observe, record: record}
}

// A set an earlier build installed still carries the old chat server's relay
// and client launcher. Its receipt lists them, and a bound set is verified
// against every program its receipt lists.
func TestBoundOlderSetStillVerifiesItsRetiredChatPrograms(t *testing.T) {
	target := map[string]string{"amd64": "x86_64-unknown-linux-musl", "arm64": "aarch64-unknown-linux-musl"}[runtime.GOARCH]
	if target == "" {
		t.Skip("browser peers are packaged for Linux amd64 and arm64")
	}
	root, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	retired := map[string][]byte{relayName: []byte("chat relay"), chatLaunchName: []byte("chat client launcher")}
	bridge, shim, observe := []byte("bridge"), []byte("shim"), []byte("reporter")
	info := artifact{Target: target, Bridge: digest(bridge), Shim: digest(shim), Observe: digest(observe),
		Relay: digest(retired[relayName]), RelayMaxBytes: vmwire.ChatArtifactLimit, ChatClientLaunch: digest(retired[chatLaunchName])}
	record, err := json.Marshal(map[string]any{"compiler": "rust fixture", "artifacts": map[string]artifact{runtime.GOARCH: info}})
	if err != nil {
		t.Fatal(err)
	}
	_, identity, err := readReceipt(record, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	older := pair{identity: identity, bridge: bridge, shim: shim, observe: observe, record: record}
	if err := installPair(t.Context(), root, older, uid, gid); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root.Name(), identity)
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	write := func(name string, data []byte) {
		t.Helper()
		member := filepath.Join(dir, name)
		for _, step := range []func() error{
			func() error { return os.Chmod(dir, 0o700) },
			func() error { _ = os.Chmod(member, 0o755); return nil },
			func() error { return os.WriteFile(member, data, 0o555) },
			func() error { return os.Chmod(member, 0o555) },
			func() error { return os.Chmod(dir, 0o555) },
		} {
			if err := step(); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, data := range retired {
		write(name, data)
	}
	if _, err := verifyBoundPeers(root, identity, runtime.GOARCH, uid, gid); err != nil {
		t.Fatalf("an intact older set failed its check: %v", err)
	}
	for name := range retired {
		write(name, []byte("damaged!"))
		if _, err := verifyBoundPeers(root, identity, runtime.GOARCH, uid, gid); err == nil {
			t.Fatalf("an older set whose %s differs from its receipt was accepted", name)
		}
		write(name, retired[name])
	}
}

func exerciseBoundBridge(t *testing.T, source, endpoint string) {
	t.Helper()
	bridge := exec.CommandContext(t.Context(), filepath.Join(source, bridgeName), endpoint)
	bridge.Env = append(os.Environ(),
		"YOLOCTL_FIXTURE_SHIM="+filepath.Join(source, shimName),
		"YOLOCTL_FIXTURE_SOCKET="+filepath.Join(endpoint, "browser.sock"),
	)
	bridge.Stderr = os.Stderr
	requests, err := bridge.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	reply, err := bridge.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = reply.Close()
		if err := bridge.Wait(); err != nil {
			t.Errorf("bridge exit: %v", err)
		}
	}()
	reader := bufio.NewReader(requests)
	read := func() []byte {
		t.Helper()
		// A stalled fixture has no caller deadline for a single pipe read.
		if err := requests.(*os.File).SetReadDeadline(time.Now().Add(2 * time.Minute)); err != nil {
			t.Fatal(err)
		}
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		return line
	}
	var ready struct {
		Directory string `json:"directory"`
	}
	if line := read(); json.Unmarshal(line, &ready) != nil || ready.Directory != endpoint {
		t.Fatalf("unexpected readiness: %s", line)
	}
	for _, name := range []string{"open-url", "xdg-open"} {
		url := "https://example.test/" + name
		cmd := exec.CommandContext(t.Context(), filepath.Join(endpoint, name), url)
		cmd.Env = bridge.Env
		cmd.Dir = t.TempDir()
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Wait() })
		var request struct {
			URL string `json:"url"`
		}
		if line := read(); json.Unmarshal(line, &request) != nil || request.URL != url {
			t.Fatalf("unexpected request: %s", line)
		}
		if _, err := io.WriteString(reply, "{}\n"); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBrowserBoundSetVerifiesTeamToolOnlyWhenNamed(t *testing.T) {
	root, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	for _, current := range []bool{false, true} {
		var image []byte
		if current {
			image = []byte("image helper")
		}
		p := browserPairFixture(t, []byte("bridge"), []byte("shim"), image)
		if err := installPair(t.Context(), root, p, uid, gid); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(root.Name(), p.identity)
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		info, err := verifyBoundPeers(root, p.identity, runtime.GOARCH, uid, gid)
		if err != nil || (info.TeamTool != "") != current {
			t.Fatalf("bound set with team tool %t: %q, %v", current, info.TeamTool, err)
		}
		if current {
			if err := os.Chmod(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(dir, TeamToolName)); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o555); err != nil {
				t.Fatal(err)
			}
			if _, err := verifyBoundPeers(root, p.identity, runtime.GOARCH, uid, gid); err == nil || !strings.Contains(err.Error(), TeamToolName) {
				t.Fatalf("missing team tool: %v", err)
			}
		}
	}
}
