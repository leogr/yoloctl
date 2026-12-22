package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// aircBoxFixture stands for one enrolled box's filesystem with the pinned
// client and a disposable room. Box paths are mapped under a short private
// root, the same way for the controller's argv and the image launcher, so
// both see the paths the box would.
type aircBoxFixture struct {
	t      *testing.T
	root   string
	bin    string
	paths  *strings.Replacer
	server *exec.Cmd
}

// aircWait is the fail-safe for one wait on the client or server, which
// nothing else ends.
const aircWait = 2 * time.Minute

const aircParityToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func newAIRCBoxFixture(t *testing.T, otherChannels ...string) *aircBoxFixture {
	t.Helper()
	bin := os.Getenv("YOLOCTL_TEST_AIRC_BIN_DIR")
	if bin == "" {
		t.Skip("set YOLOCTL_TEST_AIRC_BIN_DIR to the directory holding the pinned aircd and airc")
	}
	// Unix socket paths must stay short, also under a long TMPDIR such as
	// macOS's, so the root is under /tmp. The space checks that no path is
	// taken as shell text.
	root, err := os.MkdirTemp("/tmp", "yc oc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	f := &aircBoxFixture{t: t, root: root, bin: bin}
	f.paths = strings.NewReplacer(
		"/usr/local/bin/airc", filepath.Join(bin, "airc"),
		managedchat.IdentityMount, filepath.Join(root, "m"),
		managedchat.MemberDataMount, filepath.Join(root, "n"),
		managedchat.ClientDataMount, filepath.Join(root, "data"),
		"/home/sandbox", filepath.Join(root, "h"),
	)
	for _, dir := range []string{"m", "n", "h", "l", "srv/endpoint", "peer"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sum := sha256.Sum256([]byte(aircParityToken))
	hash := hex.EncodeToString(sum[:])
	serverConfig := fmt.Sprintf(`server_name = "airc.local"
listen_unix = "endpoint/irc.sock"
database = "airc.sqlite3"

[[accounts]]
name = "box"
token_sha256 = %q

[[accounts]]
name = "peer"
token_sha256 = %q

[[channels]]
name = "#space"
members = ["box", "peer"]
operators = ["peer"]
`, hash, hash)
	for _, channel := range otherChannels {
		serverConfig += fmt.Sprintf("\n[[channels]]\nname = %q\nmembers = [\"box\", \"peer\"]\noperators = [\"peer\"]\n", channel)
	}
	f.write("srv/server.toml", serverConfig)
	f.write("srv/token", aircParityToken)
	socket := filepath.Join(root, "srv/endpoint/irc.sock")
	token := filepath.Join(root, "srv/token")
	f.write("m/client.toml", fmt.Sprintf("unix = %q\naccount = \"box\"\nnick = \"box\"\ntoken_file = %q\nchannels = [\"#space\"]\n", socket, token))
	clientConfig, err := os.ReadFile(filepath.Join(root, "m/client.toml"))
	if err != nil {
		t.Fatal(err)
	}
	f.write("n/client.toml", string(clientConfig))
	f.write("n/store", "root\n")
	f.write("peer/client.toml", fmt.Sprintf("unix = %q\naccount = \"peer\"\nnick = \"peer\"\ntoken_file = %q\nchannels = [\"#space\"]\n", socket, token))

	t.Cleanup(f.stopServer)
	f.startServer()

	// The launcher is taken from the shipped recipe, byte for byte, with only
	// the box paths mapped.
	rendered, err := agentboximage.RenderComposed("base", []string{features.ChatRuntime}, agentboximage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(rendered.Rendered.Recipe.Dockerfile), "<<'AIRC_LAUNCHER'\n")
	encoded, _, ok2 := strings.Cut(rest, "AIRC_LAUNCHER\n")
	if !ok || !ok2 {
		t.Fatal("recipe has no launcher")
	}
	script, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(encoded, "\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "l/airc"), []byte(f.paths.Replace(string(script))), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, dir := range []string{"h/.local/state/airc", "h/.local/share/opencode/state/airc", "data", "peer/state"} {
			for _, session := range []string{"space", "peer"} {
				_ = exec.Command(filepath.Join(bin, "airc"), "disconnect", "--state-dir", filepath.Join(root, dir), session).Run()
			}
		}
	})
	return f
}

func (f *aircBoxFixture) startServer() {
	t := f.t
	t.Helper()
	f.server = exec.Command(filepath.Join(f.bin, "aircd"), "serve", "--config", filepath.Join(f.root, "srv/server.toml"))
	stderr, err := f.server.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.server.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan bool, 1)
	go func() {
		scan := bufio.NewScanner(stderr)
		for scan.Scan() {
			if strings.HasPrefix(scan.Text(), "aircd listening on unix:") {
				ready <- true
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("aircd exited before listening")
		}
	case <-time.After(aircWait):
		t.Fatal("aircd did not start")
	}

}

func (f *aircBoxFixture) stopServer() {
	if f.server == nil || f.server.Process == nil {
		return
	}
	_ = f.server.Process.Kill()
	_ = f.server.Wait()
	f.server = nil
	// The fixture owns this pathname. A forced stop can leave the old socket.
	if err := os.Remove(filepath.Join(f.root, "srv/endpoint/irc.sock")); err != nil && !os.IsNotExist(err) {
		f.t.Error(err)
	}
}

func (f *aircBoxFixture) write(name, text string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, name), []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// stockEnv is what a confined SSH child of an enrolled box gets: a cleared
// environment with the managed discovery values. The controller's commands
// run here.
func (f *aircBoxFixture) stockEnv() []string {
	return []string{
		"HOME=" + filepath.Join(f.root, "h"),
		"PATH=" + filepath.Join(f.root, "l") + ":/usr/bin:/bin",
		"YOLOCTL_CHAT_CONFIG=" + filepath.Join(f.root, "n/client.toml"),
	}
}

// openCodeEnv adds the OpenCode profile's launch environment, as
// applyRequiredEnv expands it for the agent and every tool it runs.
func (f *aircBoxFixture) openCodeEnv() []string {
	return append(f.stockEnv(), "XDG_STATE_HOME="+filepath.Join(f.root, "h/.local/share/opencode/state"))
}

func (f *aircBoxFixture) run(env []string, argv ...string) (string, error) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.t.Context(), aircWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.lookPath(env, argv[0]), argv[1:]...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// tree lists every path under dir with its size and change time.
func (f *aircBoxFixture) tree(dir string) []string {
	f.t.Helper()
	var paths []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		paths = append(paths, fmt.Sprintf("%s %d %d", path, info.Size(), info.ModTime().UnixNano()))
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return paths
}

// lookPath resolves a bare command name on the box's PATH in env, not on the
// test process's own.
func (f *aircBoxFixture) lookPath(env []string, name string) string {
	f.t.Helper()
	if strings.Contains(name, "/") {
		return name
	}
	for _, kv := range env {
		if path, ok := strings.CutPrefix(kv, "PATH="); ok {
			for _, dir := range filepath.SplitList(path) {
				candidate := filepath.Join(dir, name)
				if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
					return candidate
				}
			}
		}
	}
	f.t.Fatalf("%s is not on the box PATH", name)
	return ""
}

// exec runs the controller's participant argv in the box, as confined SSH
// would: absolute paths, the stock environment, no launch prefix.
func (f *aircBoxFixture) exec(_ context.Context, _ *agentbox.Config, argv []string, _ *os.File, out, notice io.Writer) error {
	mapped := make([]string, len(argv))
	for i, arg := range argv {
		mapped[i] = f.paths.Replace(arg)
	}
	cmd := exec.CommandContext(f.t.Context(), mapped[0], mapped[1:]...)
	cmd.Env = f.stockEnv()
	cmd.Stdout, cmd.Stderr = out, notice
	return cmd.Run()
}

var aircEpoch = regexp.MustCompile(`epoch=([0-9a-f-]+)`)

func epochOf(t *testing.T, status string) string {
	t.Helper()
	if !strings.HasPrefix(status, "connected;") {
		t.Fatalf("client is not connected:\n%s", status)
	}
	m := aircEpoch.FindStringSubmatch(status)
	if m == nil {
		t.Fatalf("status names no epoch:\n%s", status)
	}
	return m[1]
}

// Red before the fix: the controller's connect without a store and a bare
// airc in OpenCode's environment use two roots, so OpenCode sees a stopped
// session. With the fix both reach one worker.
func TestChatParticipationAndOpenCodeShareOneAIRCStore(t *testing.T) {
	f := newAIRCBoxFixture(t)
	pinned := filepath.Join(f.bin, "airc")
	member := filepath.Join(f.root, "m/client.toml")

	// The split as shipped: the old argv, and an old image with no launcher.
	if out, err := f.run(f.stockEnv(), pinned, "connect", "--config", member, "--", "space"); err != nil {
		t.Fatalf("old connect: %v\n%s", err, out)
	}
	if out, err := f.run(f.openCodeEnv(), pinned, "status", "space"); err == nil || !strings.Contains(out, "stopped") {
		t.Fatalf("the old split no longer reproduces: %v\n%s", err, out)
	}
	if out, err := f.run(f.stockEnv(), pinned, "disconnect", "--", "space"); err != nil {
		t.Fatalf("old disconnect: %v\n%s", err, out)
	}
	shared := filepath.Join(f.root, "h/.local/share/opencode/state")
	before := f.tree(shared)

	cfg := &agentbox.Config{Name: "oc"}
	configPath, stateDir := managedchat.MemberDataMount+"/"+managedchat.ClientConfigFile, managedchat.ClientDataMount
	connect := chatParticipationResult{Box: cfg.Name, Client: "space", Action: "connect"}
	if err := executeChatParticipation(t.Context(), cfg, connect, configPath, stateDir, f.exec, io.Discard); err != nil {
		t.Fatal(err)
	}
	managed := f.paths.Replace(stateDir)
	direct, err := f.run(f.stockEnv(), pinned, "--state-dir", managed, "status", "space")
	if err != nil {
		t.Fatalf("managed status: %v\n%s", err, direct)
	}
	epoch := epochOf(t, direct)
	for name, env := range map[string][]string{"OpenCode tool": f.openCodeEnv(), "box exec shell": f.stockEnv()} {
		status, err := f.run(env, "airc", "status", "space")
		if err != nil || epochOf(t, status) != epoch {
			t.Fatalf("%s sees another client: %v\n%s", name, err, status)
		}
		if out, err := f.run(env, "airc", "read", "space"); err != nil {
			t.Fatalf("%s read: %v\n%s", name, err, out)
		}
	}
	if after := f.tree(shared); !slices.Equal(after, before) {
		t.Fatalf("the candidate wrote AIRC state in the shared account folder: %q, was %q", after, before)
	}

	// One listener in OpenCode's environment. Its receiver keeps OpenCode's
	// XDG_STATE_HOME, learns the session store from AIRC and gets every
	// argument after the terminator verbatim.
	// The receipt path is data in the receiver's environment, never shell
	// text, so any temporary directory works.
	got := filepath.Join(f.root, "receiver.out")
	receiver := filepath.Join(f.root, "receiver")
	f.write("receiver", "#!/bin/sh\n{ printf 'XDG_STATE_HOME=%s\\n' \"$XDG_STATE_HOME\"; printf 'AIRC_DELIVERY_STATE_DIR=%s\\n' \"$AIRC_DELIVERY_STATE_DIR\"; for a do printf 'arg=%s\\n' \"$a\"; done; } > \"$RECEIVER_OUT.tmp\"\ncat > /dev/null\nmv \"$RECEIVER_OUT.tmp\" \"$RECEIVER_OUT\"\n")
	if err := os.Chmod(receiver, 0o700); err != nil {
		t.Fatal(err)
	}
	receiverArgs := []string{"two words", "--state-dir", "--state-dir=value", "--"}
	ctx, stop := context.WithCancel(t.Context())
	listener := exec.CommandContext(ctx, f.lookPath(f.openCodeEnv(), "airc"), append([]string{"subscribe", "space", "--wake", "messages", "--", receiver}, receiverArgs...)...)
	listener.Env = append(f.openCodeEnv(), "RECEIVER_OUT="+got)
	var listenerOut strings.Builder
	listener.Stdout, listener.Stderr = &listenerOut, &listenerOut
	if err := listener.Start(); err != nil {
		t.Fatal(err)
	}
	listening := true
	end := func() {
		if listening {
			stop()
			_ = listener.Wait()
			listening = false
		}
	}
	t.Cleanup(end)
	// Each wait has its own fail-safe; on a timeout the listener is stopped
	// before its output is read.
	waitFor := func(what string, done func() bool) {
		t.Helper()
		deadline := time.Now().Add(aircWait)
		for !done() {
			if time.Now().After(deadline) || t.Context().Err() != nil {
				end()
				t.Fatalf("%s:\n%s", what, listenerOut.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	peerState := filepath.Join(f.root, "peer/state")
	peerEnv := []string{"HOME=" + filepath.Join(f.root, "peer"), "PATH=/usr/bin:/bin"}
	if out, err := f.run(peerEnv, pinned, "--state-dir", peerState, "connect", "--config", filepath.Join(f.root, "peer/client.toml"), "peer"); err != nil {
		t.Fatalf("peer connect: %v\n%s", err, out)
	}
	waitFor("the listener did not register with the managed client", func() bool {
		status, _ := f.run(f.stockEnv(), "airc", "status", "space")
		return strings.Contains(status, "delivery consumer: subscribe")
	})
	if out, err := f.run(peerEnv, pinned, "--state-dir", peerState, "send", "peer", "#space", "hello box"); err != nil {
		t.Fatalf("peer send: %v\n%s", err, out)
	}
	var delivered []byte
	waitFor("no batch was delivered", func() bool {
		delivered, err = os.ReadFile(got)
		return err == nil
	})
	want := []string{
		"XDG_STATE_HOME=" + filepath.Join(f.root, "h/.local/share/opencode/state"),
		"AIRC_DELIVERY_STATE_DIR=" + filepath.Join(managed, "space"),
	}
	for _, arg := range receiverArgs {
		want = append(want, "arg="+arg)
	}
	if lines := strings.Split(strings.TrimSuffix(string(delivered), "\n"), "\n"); !slices.Equal(lines, want) {
		t.Fatalf("receiver saw\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	end()

	// The controller's disconnect stops that worker; a new connect uses the
	// same root again.
	disconnect := connect
	disconnect.Action = "disconnect"
	if err := executeChatParticipation(t.Context(), cfg, disconnect, configPath, stateDir, f.exec, io.Discard); err != nil {
		t.Fatal(err)
	}
	// The stopped session OpenCode sees is the one the controller ran.
	if out, err := f.run(f.openCodeEnv(), "airc", "status", "space"); err != nil || !strings.HasPrefix(out, "stopped;") || !strings.Contains(out, "explicitly disconnected") || !strings.Contains(out, "epoch="+epoch) {
		t.Fatalf("the controller's disconnect did not stop that worker: %v\n%s", err, out)
	}
	if err := executeChatParticipation(t.Context(), cfg, connect, configPath, stateDir, f.exec, io.Discard); err != nil {
		t.Fatal(err)
	}
	again, err := f.run(f.openCodeEnv(), "airc", "status", "space")
	if err != nil {
		t.Fatalf("reconnected status: %v\n%s", err, again)
	}
	if epochOf(t, again) == epoch {
		t.Fatal("the reconnect did not start a new connection")
	}
	if direct, err := f.run(f.stockEnv(), pinned, "--state-dir", managed, "status", "space"); err != nil || epochOf(t, direct) != epochOf(t, again) {
		t.Fatalf("the reconnect used another root: %v\n%s", err, direct)
	}
	if after := f.tree(shared); !slices.Equal(after, before) {
		t.Fatalf("the listener or reconnect wrote AIRC state in the shared account folder: %q, was %q", after, before)
	}
}

// The store the launcher names applies to named commands only: the feature
// probe, JSONL and artifact calls answer as the pinned client does, and none
// of them creates a store.
func TestAIRCLauncherUsesMountedClientStore(t *testing.T) {
	f := newAIRCBoxFixture(t)
	config := f.paths.Replace(managedchat.MemberDataMount + "/" + managedchat.ClientConfigFile)
	env := append(f.openCodeEnv(), "YOLOCTL_CHAT_CONFIG="+config)
	state := f.paths.Replace(features.ManagedAIRCStateDir)
	pinned := filepath.Join(f.bin, "airc")
	if out, err := f.run(f.stockEnv(), pinned, "connect", "--state-dir", state, "--config", config, "--", "space"); err != nil {
		t.Fatalf("connect mounted client: %v\n%s", err, out)
	}
	want, err := f.run(f.stockEnv(), pinned, "status", "--state-dir", state, "--", "space")
	if err != nil {
		t.Fatalf("direct mounted status: %v\n%s", err, want)
	}
	got, err := f.run(env, "airc", "status", "space")
	if err != nil || epochOf(t, got) != epochOf(t, want) {
		t.Fatalf("image launcher did not use the mounted store: %v\n%s", err, got)
	}
	if out, err := f.run(env, "airc", "disconnect", "space"); err != nil {
		t.Fatalf("disconnect mounted client: %v\n%s", err, out)
	}
}

func TestAIRCLauncherLeavesUnnamedCallsUnchanged(t *testing.T) {
	f := newAIRCBoxFixture(t)
	pinned := filepath.Join(f.bin, "airc")
	missing := filepath.Join(f.root, "missing.toml")
	for _, args := range [][]string{
		{"features"},
		{"artifact", "download", "--help"},
		{"--config", missing},
		{"artifact", "upload", "--config", missing, "--channel", "#space", "--name", "n", "--stdin"},
	} {
		want, wantErr := f.run(f.openCodeEnv(), append([]string{pinned}, args...)...)
		got, gotErr := f.run(f.openCodeEnv(), append([]string{"airc"}, args...)...)
		if got != want || (gotErr == nil) != (wantErr == nil) {
			t.Errorf("%q through the launcher: %v\n%s\nwant %v\n%s", args, gotErr, got, wantErr, want)
		}
	}
	for _, store := range []string{"h/.local/state/airc", "h/.local/share/opencode/state/airc"} {
		if _, err := os.Stat(filepath.Join(f.root, store)); !os.IsNotExist(err) {
			t.Errorf("%s was created: %v", store, err)
		}
	}
}

// Run the actual controller argv and image wrapper against the selected store.
// The fixture maps guest paths to private directories and substitutes confined
// SSH; the server and named client are the released binaries.
func TestChatParticipantReopensMountedAIRCFollowedChannels(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_AIRC_BIN_DIR") == "" {
		t.Skip("set YOLOCTL_TEST_AIRC_BIN_DIR to the directory holding the pinned aircd and airc")
	}
	const isolated = "YOLOCTL_TEST_MOUNTED_AIRC_NATIVE"
	if os.Getenv(isolated) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChatParticipantReopensMountedAIRCFollowedChannels$", "-test.v")
		cmd.Env = append(os.Environ(), isolated+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("mounted participant fixture: %v\n%s", err, out)
		}
		t.Logf("%s", out)
		return
	}
	f := newAIRCBoxFixture(t, "#build", "#ops", "#quiet")
	store, inventory := roomRuntimeFixture(t)
	if store.UID == 0 {
		store.UID = 1000
	}
	if store.GID == 0 {
		store.GID = 1000
	}
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	boxID := agentbox.NewIdentity()
	inventory.Declarations["box"] = boxID
	room, err = store.Enroll(managedchat.Box{Name: "box", ID: boxID}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"),
		UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	project := func() *agentbox.Config {
		t.Helper()
		cfg := &agentbox.Config{Name: "box", ID: boxID, Space: "work", Features: []string{"yolo.chat.skill"}}
		cfg.ObserveChatLayout(&container.Details{Labels: map[string]string{managedchat.LayoutLabel: managedchat.FixedLayout}})
		if err := agentbox.ValidateChatDeclaration(cfg); err != nil {
			t.Fatal(err)
		}
		config, state := agentbox.ChatClientPaths(cfg)
		if config != managedchat.MemberDataMount+"/"+managedchat.ClientConfigFile || !strings.HasPrefix(state, managedchat.ClientDataMount+"/") {
			t.Fatalf("controller selected %q and %q for the mounted member", config, state)
		}
		return cfg
	}
	current := project()
	config, state := agentbox.ChatClientPaths(current)
	f.write("n/store", filepath.Base(state)+"\n")
	t.Cleanup(func() {
		_, _ = f.run(f.stockEnv(), "airc", "disconnect", "space")
	})
	env := append(f.openCodeEnv(), "YOLOCTL_CHAT_CONFIG="+f.paths.Replace(config))
	command := func(args ...string) string {
		t.Helper()
		out, err := f.run(env, append([]string{"airc"}, args...)...)
		if err != nil {
			t.Fatalf("airc %q: %v\n%s", args, err, out)
		}
		return out
	}
	changeConnection := func(action string) {
		t.Helper()
		result := chatParticipationResult{Box: current.Name, MemberID: room.Members[0].ID, Client: "space", Action: action}
		var diagnostics strings.Builder
		if err := executeChatParticipation(t.Context(), current, result, config, state, f.exec, &diagnostics); err != nil {
			t.Fatalf("%s named participant: %v\n%s", action, err, diagnostics.String())
		}
	}
	verify := func(want ...string) string {
		t.Helper()
		if chatClientStatus(t.Context(), current, "space", state, f.exec) != chatClientIsConnected {
			t.Fatal("controller cannot see the worker the wrapper uses")
		}
		status := command("status", "space")
		for _, name := range []string{"#space", "#build", "#ops", "#quiet"} {
			joined := strings.Contains(status, "channel "+name+": followed; joined")
			if joined != slices.Contains(want, name) {
				t.Fatalf("unexpected followed channel %s, want %v:\n%s", name, want, status)
			}
		}
		return epochOf(t, status)
	}

	changeConnection("connect")
	first := verify("#space")
	command("join", "space", "#build")
	command("join", "space", "#ops")
	command("part", "space", "#ops")
	verify("#space", "#build")
	changeConnection("disconnect")
	f.stopServer()
	f.startServer()
	peer := func(args ...string) {
		t.Helper()
		argv := []string{filepath.Join(f.bin, "airc"), "--state-dir", filepath.Join(f.root, "peer/state")}
		out, err := f.run(f.stockEnv(), append(argv, args...)...)
		if err != nil {
			t.Fatalf("peer airc %q: %v\n%s", args, err, out)
		}
	}
	peer("connect", "peer", "--config", filepath.Join(f.root, "peer/client.toml"))
	peer("join", "peer", "#build")
	peer("send", "peer", "#build", "@box retained while offline")
	current = project()
	// The replacement client gets a new home but the same two data leaves.
	newHome := filepath.Join(f.root, "replacement-home")
	if err := os.Mkdir(newHome, 0700); err != nil {
		t.Fatal(err)
	}
	env = append(env, "HOME="+newHome, "XDG_STATE_HOME="+filepath.Join(newHome, "state"))
	changeConnection("connect")
	if replayed := verify("#space", "#build"); replayed == first {
		t.Fatal("reconnect reused the old connection epoch")
	}
	wait := []string{"wait", "space", "--wake", "mentions", "--deliver", "--timeout", "5"}
	catchup := command(wait...)
	if strings.Count(catchup, "! CATCHUP") != 1 || !strings.Contains(catchup, "#build: messages 1, mentions 1") || strings.Contains(catchup, "retained while offline") {
		t.Fatalf("expected one summary for the offline mention:\n%s", catchup)
	}
	peer("send", "peer", "#build", "@box new after reconnect")
	live := command(wait...)
	if strings.Count(live, "new after reconnect") != 1 || strings.Contains(live, "! CATCHUP") {
		t.Fatalf("expected one live delivery after catch-up:\n%s", live)
	}
	command("part", "space", "#build")
	command("part", "space", "#space")
	changeConnection("disconnect")
	changeConnection("connect")
	verify()
	changeConnection("disconnect")
	for _, alternate := range []string{f.paths.Replace(managedchat.LegacyClientState), filepath.Join(newHome, "state/airc")} {
		if _, err := os.Lstat(alternate); !os.IsNotExist(err) {
			t.Fatalf("the named client touched an alternate store %q: %v", alternate, err)
		}
	}
}
