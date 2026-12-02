package vmguest

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
	"golang.org/x/sys/unix"
)

type limaProbeInvocation struct {
	id    string
	group string
	pid   int
}

func readLimaProbeInvocation(ctx context.Context, unit string) (limaProbeInvocation, error) {
	out, err := exec.CommandContext(ctx, "systemctl", "show",
		"--property=ActiveState,InvocationID,MainPID,ControlGroup", unit).Output()
	if err != nil {
		return limaProbeInvocation{}, err
	}
	fields := make(map[string]string)
	for line := range strings.SplitSeq(string(out), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			fields[key] = value
		}
	}
	pid, err := strconv.Atoi(fields["MainPID"])
	group := fields["ControlGroup"]
	if err != nil || pid <= 1 || fields["ActiveState"] != "active" ||
		len(fields["InvocationID"]) != 32 || !strings.HasPrefix(group, "/system.slice/") ||
		filepath.Clean(group) != group || filepath.Base(group) != unit {
		return limaProbeInvocation{}, errors.New("cannot establish the live probe unit invocation")
	}
	return limaProbeInvocation{id: fields["InvocationID"], group: group, pid: pid}, nil
}

func limaProbeProcessGroup(pid int, group string) error {
	got, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(got)) != "0::"+group {
		return fmt.Errorf("process %d is outside the verified probe unit", pid)
	}
	return nil
}

// TestChatLimaAdmission is an opt-in feasibility check on an owned disposable
// Lima guest. It uses synthetic files, one test-owned unit and the actual
// daemon/client projection and namespace setup.
func TestChatLimaAdmission(t *testing.T) {
	if os.Getenv("YOLOCTL_CHAT_LIMA_PROBE") != "1" {
		t.Skip("requires a disposable systemd Lima guest")
	}
	if os.Geteuid() != 0 {
		t.Fatal("the Lima probe requires guest root")
	}
	ctx := t.Context()
	root, err := os.MkdirTemp("/tmp", "ycl-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(root, 0o711); err != nil {
		t.Fatal(err)
	}
	config := makeChatProbeDir(t, root, "config")
	data := makeChatProbeDir(t, root, "data")
	endpoints := makeChatProbeDir(t, root, "endpoint")
	control := makeChatProbeDir(t, root, "control")
	human := makeChatProbeDir(t, root, "human")
	token := makeChatProbeFile(t, filepath.Join(human, "token"))
	serverConfig := makeChatProbeFile(t, filepath.Join(config, "server.toml"))
	outside := makeChatProbeFile(t, filepath.Join(root, "outside"))
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var addresses []string
	for _, address := range []string{"127.0.0.1:0", "[::1]:0"} {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			t.Fatalf("positive TCP listener %q: %v", address, err)
		}
		defer func() { _ = listener.Close() }()
		addresses = append(addresses, listener.Addr().String())
	}
	positiveArgs := append([]string{"positive", serverConfig, token, outside}, addresses...)
	positive := exec.CommandContext(ctx, binary, chatSandboxProbeArgs(positiveArgs...)...)
	positive.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: chatProbeID, Gid: chatProbeID}}
	if output, err := positive.CombinedOutput(); err != nil {
		t.Fatalf("same-identity positive control: %v\n%s", err, output)
	}

	unit := "yoloctl-chat-" + filepath.Base(root) + ".service"
	start := func() limaProbeInvocation {
		t.Helper()
		args := []string{"--quiet", "--collect", "--unit=" + unit, "--property=Type=notify",
			"--property=NotifyAccess=all", "--property=KillMode=control-group", "--", binary}
		args = append(args, limaProbeArgs(append([]string{"supervisor", root, config, data, endpoints, control}, addresses...)...)...)
		if out, err := exec.CommandContext(ctx, "systemd-run", args...).CombinedOutput(); err != nil {
			log, _ := exec.CommandContext(ctx, "journalctl", "--no-pager", "-u", unit).CombinedOutput()
			t.Fatalf("start probe unit: %v\n%s\n%s", err, out, log)
		}
		invocation, err := readLimaProbeInvocation(ctx, unit)
		if err != nil {
			t.Fatal(err)
		}
		if err := limaProbeProcessGroup(invocation.pid, invocation.group); err != nil {
			t.Fatal(err)
		}
		return invocation
	}
	stop := func(ctx context.Context) error {
		out, err := exec.CommandContext(ctx, "systemctl", "stop", unit).CombinedOutput()
		if err != nil {
			return fmt.Errorf("stop probe unit: %w\n%s", err, out)
		}
		return nil
	}
	t.Cleanup(func() {
		if err := stop(context.Background()); err != nil {
			t.Error(err)
		}
	})

	old := start()
	daemonSources := limaProbeSources(t, []string{binary, config, data, endpoints, control})
	defer closeChatFiles(daemonSources)
	verifyChatProbeProcess(t, old.pid, chatSandboxMounts[:], daemonSources, daemonSources)
	groupPath := "/sys/fs/cgroup" + old.group
	group, err := openChatProjection(groupPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = group.Close() }()
	admit := func() (*exec.Cmd, *os.File, *bufio.Reader) {
		t.Helper()
		stage, err := os.MkdirTemp(root, "client-")
		if err != nil {
			t.Fatal(err)
		}
		mounts := limaProbeMounts(t, []string{binary, human, endpoints}, chatClientProjection[:])
		defer closeChatFiles(mounts)
		gateRead, gateWrite, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = gateRead.Close() }()
		t.Cleanup(func() { _ = gateWrite.Close() })
		args := limaProbeArgs(append([]string{"client-start", outside}, addresses...)...)
		cmd := chatSandboxCommand(ctx, stage, binary, args, append(mounts, gateRead))
		if os.Getenv("YOLOCTL_CHAT_LIMA_OUTSIDE_CGROUP") != "1" {
			cmd.SysProcAttr.UseCgroupFD = true
			cmd.SysProcAttr.CgroupFD = int(group.Fd())
		}
		// Relay through an exec-owned pipe instead of sharing the caller’s stderr.
		cmd.Stderr = io.MultiWriter(os.Stderr)
		output, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		// The production Lima controller starts its clients with UMask=0077.
		oldMask := unix.Umask(0o077)
		err = cmd.Start()
		unix.Umask(oldMask)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		})
		if err := limaProbeProcessGroup(cmd.Process.Pid, old.group); err != nil {
			t.Fatal(err)
		}
		return cmd, gateWrite, bufio.NewReader(output)
	}

	client, release, output := admit()
	if err := verifyLimaProbeAdmission(ctx, unit, old); err != nil {
		t.Fatal(err)
	}
	if _, err := release.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	_ = release.Close()
	if line, err := output.ReadString('\n'); err != nil || line != "client-ready\n" {
		t.Fatalf("confined client readiness: %q, %v", line, err)
	}

	clientSources := limaProbeSources(t, []string{binary, human, endpoints})
	defer closeChatFiles(clientSources)
	verifyChatProbeProcess(t, client.Process.Pid, chatClientProjection[:], clientSources, clientSources)

	pending, pendingGate, pendingOutput := admit()
	if err := stop(ctx); err != nil {
		t.Fatal(err)
	}
	assertLimaProbeGroupEmpty(t, group)
	// The admitted reader may see socket EOF before the stop signal. Either
	// exit is valid once the original cgroup has no processes.
	_ = client.Wait()
	if out, err := io.ReadAll(pendingOutput); err != nil || len(out) != 0 {
		t.Fatalf("unreleased client produced output: %q, %v", out, err)
	}
	if err := pending.Wait(); err == nil {
		t.Fatal("unreleased client was not stopped with its unit")
	}

	successor := start()
	if successor.id == old.id {
		t.Fatal("replacement reused the original invocation identity")
	}
	if err := verifyLimaProbeAdmission(ctx, unit, old); err == nil {
		t.Fatal("stale client was admitted to a replacement unit")
	}
	if _, err := pendingGate.Write([]byte{1}); !errors.Is(err, unix.EPIPE) {
		t.Fatalf("old client's admission gate is still open: %v", err)
	}
}

func verifyLimaProbeAdmission(ctx context.Context, unit string, expected limaProbeInvocation) error {
	current, err := readLimaProbeInvocation(ctx, unit)
	if err != nil {
		return err
	}
	if current != expected {
		return errors.New("probe unit invocation changed")
	}
	return limaProbeProcessGroup(current.pid, current.group)
}

func assertLimaProbeGroupEmpty(t *testing.T, group *os.File) {
	t.Helper()
	fd, err := unix.Openat(int(group.Fd()), "cgroup.events", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENODEV) {
		return // systemd removed the captured cgroup
	}
	if err != nil {
		t.Fatal(err)
	}
	file := os.NewFile(uintptr(fd), "cgroup.events")
	defer func() { _ = file.Close() }()
	events, err := io.ReadAll(file)
	if errors.Is(err, unix.ENODEV) {
		return // systemd removed the captured cgroup while it was open
	}
	if err != nil || !strings.Contains(string(events), "populated 0\n") {
		t.Fatalf("old unit still populated: %q, %v", events, err)
	}
}

func limaProbeArgs(args ...string) []string {
	return append([]string{"-test.run=^TestChatLimaProbeChild$", "--"}, args...)
}

func limaProbeSources(t *testing.T, paths []string) []*os.File {
	t.Helper()
	var sources []*os.File
	for i, path := range paths {
		f, err := openChatProjection(path, i > 0)
		if err != nil {
			closeChatFiles(sources)
			t.Fatal(err)
		}
		sources = append(sources, f)
	}
	return sources
}

func limaProbeMounts(t *testing.T, paths []string, projections []chatSandboxMount) []*os.File {
	t.Helper()
	sources := limaProbeSources(t, paths)
	defer closeChatFiles(sources)
	mounts, err := cloneChatProjections(sources, projections)
	if err != nil {
		t.Fatal(err)
	}
	return mounts
}

func TestChatLimaProbeChild(t *testing.T) {
	var args []string
	for i, arg := range os.Args {
		if arg == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	if len(args) == 0 {
		return
	}
	switch args[0] {
	case "supervisor":
		limaProbeSupervisor(t, args[1:])
	case "daemon-start":
		t.Fatal(execChatSandbox(chatProbeID, chatProbeID, limaProbeArgs(append([]string{"daemon"}, args[1:]...)...)))
	case "daemon":
		limaProbeDaemon(t, args[1:])
	case "client-start":
		gate := os.NewFile(uintptr(3+len(chatClientProjection)), "admission")
		var granted [1]byte
		_, err := io.ReadFull(gate, granted[:])
		_ = gate.Close()
		if err != nil || granted[0] != 1 {
			t.Fatalf("client admission: %v", err)
		}
		if err := enterChatSandbox(chatProbeID, chatProbeID, chatClientProjection[:]); err != nil {
			t.Fatal(err)
		}
		t.Fatal(unix.Exec(chatSandboxProgram, append([]string{chatSandboxProgram}, limaProbeArgs(append([]string{"client"}, args[1:]...)...)...), os.Environ()))
	case "client":
		limaProbeClient(t, args[1], args[2:])
	default:
		t.Fatal("unknown Lima probe role")
	}
}

func limaProbeSupervisor(t *testing.T, paths []string) {
	t.Helper()
	stage, err := os.MkdirTemp(paths[0], "daemon-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(stage) }()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mounts := limaProbeMounts(t, append([]string{binary}, paths[1:5]...), chatSandboxMounts[:])
	defer closeChatFiles(mounts)
	cmd := chatSandboxCommand(t.Context(), stage, binary, limaProbeArgs(append([]string{"daemon-start"}, paths[5:]...)...), mounts)
	// Keep systemd’s journal socket in the trusted supervisor. With a
	// non-file Writer, os/exec gives the confined child a pipe.
	cmd.Stderr = io.MultiWriter(os.Stderr)
	ready, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	reader := bufio.NewReader(ready)
	if line, err := reader.ReadString('\n'); err != nil || line != "daemon-ready\n" {
		t.Fatalf("confined daemon readiness: %q, %v", line, err)
	}
	notify, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: os.Getenv("NOTIFY_SOCKET"), Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = notify.Close() }()
	if _, err := fmt.Fprintf(notify, "MAINPID=%d\nREADY=1", cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func limaProbeDaemon(t *testing.T, addresses []string) {
	t.Helper()
	limaProbeSandbox(t, filepath.Join(managedchat.ServerConfigMount, "server.toml"), addresses)
	if err := os.WriteFile(filepath.Join(managedchat.ServerDataMount, "probe.sqlite"), []byte(chatProbeMarker), 0o600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(managedchat.EndpointMount, "lima-probe.sock")
	if err := os.Remove(sock); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	fmt.Println("daemon-ready")
	for {
		client, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			defer func() { _ = client.Close() }()
			if _, err := io.WriteString(client, chatProbeMarker); err != nil {
				t.Error(err)
				return
			}
			_, _ = io.Copy(io.Discard, client)
		}()
	}
}

func limaProbeClient(t *testing.T, outside string, addresses []string) {
	t.Helper()
	limaProbeSandbox(t, filepath.Join(managedchat.HumanMount, "token"), addresses)
	for _, path := range []string{outside, managedchat.ServerDataMount, managedchat.ServerConfigMount, managedchat.ControlMount} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("client can see nonprojected path %q: %v", path, err)
		}
	}
	sock := filepath.Join(managedchat.EndpointMount, "lima-probe.sock")
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	data := make([]byte, len(chatProbeMarker))
	if _, err := io.ReadFull(conn, data); err != nil || string(data) != chatProbeMarker {
		t.Fatalf("client could not read the daemon marker: %v", err)
	}
	fmt.Println("client-ready")
	// The systemd stop must end this live reader before its replacement starts.
	_, _ = io.Copy(io.Discard, conn)
}

func limaProbeSandbox(t *testing.T, file string, addresses []string) {
	t.Helper()
	if os.Getpid() != 1 || os.Getuid() != chatProbeID || os.Getgid() != chatProbeID {
		t.Fatal("wrong sandbox identity")
	}
	raw, err := os.ReadFile(file)
	if err != nil || string(raw) != chatProbeMarker {
		t.Fatalf("projected marker unavailable: %v", err)
	}
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err == nil {
		_ = f.Close()
	}
	if !errors.Is(err, unix.EROFS) {
		t.Fatalf("projected marker write: %v, want EROFS", err)
	}
	if err := checkChatSocketFamilies(); err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		conn, err := (&net.Dialer{}).DialContext(chatProbeContext(t), "tcp", address)
		if err == nil {
			_ = conn.Close()
		}
		if !errors.Is(err, unix.EPERM) {
			t.Fatalf("dial to verified listener %s: %v, want EPERM", address, err)
		}
	}
}
