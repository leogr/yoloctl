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
	"testing"
	"time"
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

	if _, err := os.Stat(filepath.Join(source, "additional-program")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the old set gained the new program: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root.Name(), second.identity, "additional-program")); err != nil {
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
		added := member{"additional-program", 0o555, []byte("new program")}
		second := browserPairFixture(t, bridge, shim, map[string]string{added.name: digest(added.data)})
		stage, err := os.MkdirTemp(root.Name(), ".new-set-")
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range append(second.members(), added) {
			if err := writeMember(stage, entry); err != nil {
				t.Fatal(err)
			}
		}
		next := filepath.Join(root.Name(), second.identity)
		if err := os.Rename(stage, next); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(next, 0o700) })
		if err := os.Chmod(next, 0o555); err != nil {
			t.Fatal(err)
		}
		return second
	}
}

func browserPairFixture(t *testing.T, bridge, shim []byte, extra map[string]string) pair {
	t.Helper()
	target := map[string]string{"amd64": "x86_64-unknown-linux-musl", "arm64": "aarch64-unknown-linux-musl"}[runtime.GOARCH]
	if target == "" {
		t.Skip("browser peers are packaged for Linux amd64 and arm64")
	}
	observe := []byte("reporter")
	receipt := map[string]any{
		"compiler": "rust fixture",
		"artifacts": map[string]artifact{runtime.GOARCH: {
			Target: target, Bridge: digest(bridge), Shim: digest(shim), Observe: digest(observe),
		}},
	}
	if extra != nil {
		receipt["additional_programs"] = extra
	}
	record, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	_, identity, err := readReceipt(record, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	return pair{identity: identity, bridge: bridge, shim: shim, observe: observe, record: record}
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
