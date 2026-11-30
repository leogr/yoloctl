package vmguest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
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
	"time"

	"github.com/leogr/yoloctl/internal/managedchat"
	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

const (
	chatProbeID     = 1000
	chatProbeMarker = "synthetic-chat-probe"
)

func TestChatSandboxSocketFilter(t *testing.T) {
	var program []bpf.RawInstruction
	for _, entry := range chatSandboxSyscallFilter() {
		program = append(program, bpf.RawInstruction{Op: entry.Code, Jt: entry.Jt, Jf: entry.Jf, K: entry.K})
	}
	instructions, ok := bpf.Disassemble(program)
	if !ok {
		t.Fatal("cannot decode syscall filter")
	}
	vm, err := bpf.NewVM(instructions)
	if err != nil {
		t.Fatal(err)
	}
	const denied = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
	for _, tc := range []struct {
		name string
		arch uint32
		call uint32
		arg  uint32
		want uint32
	}{
		{"Unix socket", unix.AUDIT_ARCH_X86_64, unix.SYS_SOCKET, unix.AF_UNIX, unix.SECCOMP_RET_ALLOW},
		{"Unix socketpair", unix.AUDIT_ARCH_X86_64, unix.SYS_SOCKETPAIR, unix.AF_UNIX, unix.SECCOMP_RET_ALLOW},
		{"IPv4", unix.AUDIT_ARCH_X86_64, unix.SYS_SOCKET, unix.AF_INET, denied},
		{"IPv6", unix.AUDIT_ARCH_X86_64, unix.SYS_SOCKET, unix.AF_INET6, denied},
		{"netlink", unix.AUDIT_ARCH_X86_64, unix.SYS_SOCKET, unix.AF_NETLINK, denied},
		{"non-Unix socketpair", unix.AUDIT_ARCH_X86_64, unix.SYS_SOCKETPAIR, unix.AF_INET, denied},
		{"thread", unix.AUDIT_ARCH_X86_64, unix.SYS_CLONE, unix.CLONE_THREAD | unix.CLONE_VM, unix.SECCOMP_RET_ALLOW},
		{"user namespace", unix.AUDIT_ARCH_X86_64, unix.SYS_CLONE, unix.CLONE_NEWUSER, denied},
		{"clone3 fallback", unix.AUDIT_ARCH_X86_64, unix.SYS_CLONE3, 0, unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)},
		{"setns", unix.AUDIT_ARCH_X86_64, unix.SYS_SETNS, 0, denied},
		{"unshare", unix.AUDIT_ARCH_X86_64, unix.SYS_UNSHARE, 0, denied},
		{"io_uring", unix.AUDIT_ARCH_X86_64, unix.SYS_IO_URING_SETUP, 0, denied},
		{"ancillary descriptor receive", unix.AUDIT_ARCH_X86_64, unix.SYS_RECVMSG, 0, denied},
		{"batched ancillary receive", unix.AUDIT_ARCH_X86_64, unix.SYS_RECVMMSG, 0, denied},
		{"x32 ABI", unix.AUDIT_ARCH_X86_64, 0x40000000 | unix.SYS_SOCKET, unix.AF_UNIX, denied},
		{"foreign ABI", unix.AUDIT_ARCH_I386, unix.SYS_SOCKET, unix.AF_UNIX, unix.SECCOMP_RET_KILL_PROCESS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sample [64]byte
			// The interpreter decodes words in network order. Seccomp loads
			// these same 32-bit fields in native order inside the guest.
			binary.BigEndian.PutUint32(sample[0:4], tc.call)
			binary.BigEndian.PutUint32(sample[4:8], tc.arch)
			binary.BigEndian.PutUint32(sample[16:20], tc.arg)
			got, err := vm.Run(sample[:])
			if err != nil || uint32(got) != tc.want {
				t.Fatalf("filter returned %#x, %v; want %#x", got, err, tc.want)
			}
		})
	}
}

// Run the static test binary as root in a disposable Firecracker guest.
// An explicitly requested probe fails if the shipped kernel refuses setup.
func TestChatSandboxFirecracker(t *testing.T) {
	if os.Getenv("YOLOCTL_CHAT_FIRECRACKER_PROBE") != "1" {
		t.Skip("requires a disposable Firecracker guest")
	}
	if os.Geteuid() != 0 {
		t.Fatal("the Firecracker probe requires guest root")
	}
	t.Run("filesystem", func(t *testing.T) { runChatSandboxProbe(t, "filesystem") })
	t.Run("network", func(t *testing.T) { runChatSandboxProbe(t, "network") })
}

func runChatSandboxProbe(t *testing.T, probe string) {
	t.Helper()
	ctx := chatProbeContext(t)
	root, err := os.MkdirTemp("/tmp", "yolo-chat-probe-")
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
	stage := filepath.Join(root, "stage")
	if err := os.Mkdir(stage, 0o700); err != nil {
		t.Fatal(err)
	}

	// All projected data and both forbidden files have the workload's
	// identity. The unconstrained sibling proves it can read them.
	config := makeChatProbeDir(t, root, "config")
	data := makeChatProbeDir(t, root, "data")
	endpoint := makeChatProbeDir(t, root, "endpoint")
	control := makeChatProbeDir(t, root, "control")
	outside := makeChatProbeFile(t, filepath.Join(makeChatProbeDir(t, root, "outside"), "marker"))
	human := makeChatProbeFile(t, filepath.Join(makeChatProbeDir(t, root, "human"), "marker"))
	configFile := makeChatProbeFile(t, filepath.Join(config, "server.toml"))

	transport, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(endpoint, "probe.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transport.Close() }()
	if err := os.Chown(transport.Addr().String(), chatProbeID, chatProbeID); err != nil {
		t.Fatal(err)
	}
	deadline, _ := ctx.Deadline()
	if err := transport.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}

	positiveArgs := []string{"positive", configFile, outside, human}
	var listenerFDs []*os.File
	if probe == "network" {
		for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
			address, err := net.ResolveTCPAddr("tcp", addr)
			if err != nil {
				t.Fatal(err)
			}
			listener, err := net.ListenTCP("tcp", address)
			if err != nil {
				t.Fatalf("positive TCP listener %s: %v", addr, err)
			}
			defer func() { _ = listener.Close() }()
			positiveArgs = append(positiveArgs, listener.Addr().String())
			file, err := listener.File()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()
			listenerFDs = append(listenerFDs, file)
		}
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	positive := exec.CommandContext(ctx, binary, chatSandboxProbeArgs(positiveArgs...)...)
	positive.Env = []string{"LANG=C"}
	positive.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: chatProbeID, Gid: chatProbeID}}
	if output, err := positive.CombinedOutput(); err != nil {
		t.Fatalf("same-identity positive control: %v\n%s", err, output)
	}

	// Deliberately inherit a nonprojected file and the TCP listeners before
	// setup. They must disappear across the confined exec.
	var files []*os.File
	for _, path := range []string{binary, config, data, endpoint, control, outside} {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = file.Close() }()
		files = append(files, file)
	}
	sources := files[:len(chatSandboxMounts)]
	mounts, err := cloneChatSandboxMounts(sources)
	if err != nil {
		t.Fatal(err)
	}
	for _, mount := range mounts {
		defer func() { _ = mount.Close() }()
	}
	inherited := append(mounts, files[len(chatSandboxMounts):]...)
	inherited = append(inherited, listenerFDs...)
	args := append([]string{"launch", probe, outside, human}, positiveArgs[4:]...)
	cmd := chatSandboxCommand(ctx, stage, binary, chatSandboxProbeArgs(args...), inherited)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start private namespaces: %v", err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	reader := bufio.NewReader(output)
	if line, err := reader.ReadString('\n'); err != nil || line != "ready\n" {
		remaining, readErr := io.ReadAll(reader)
		waitErr := cmd.Wait()
		t.Fatalf("confined probe startup: %v, read remainder: %v, exit: %v\n%s%s%s", err, readErr, waitErr, line, remaining, stderr.String())
	}
	verifyChatProbeProcess(t, cmd.Process.Pid, sources, inherited)

	// The process is held at its Unix exchange while inspected. This proves
	// that the pathname socket works across the private network namespace.
	conn, err := transport.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, chatProbeMarker); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("confined %s probe: %v\n%s", probe, err, stderr.String())
	}
	if probe == "filesystem" {
		content, err := os.ReadFile(filepath.Join(data, "probe.sqlite"))
		if err != nil || string(content) != chatProbeMarker {
			t.Fatalf("private data write was not persisted: %v", err)
		}
	}
}

func chatProbeContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func makeChatProbeDir(t *testing.T, root, name string) string {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, chatProbeID, chatProbeID); err != nil {
		t.Fatal(err)
	}
	return path
}

func makeChatProbeFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(chatProbeMarker), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, chatProbeID, chatProbeID); err != nil {
		t.Fatal(err)
	}
	return path
}

func chatSandboxProbeArgs(args ...string) []string {
	return append([]string{"-test.run=^TestChatSandboxProbeChild$", "--"}, args...)
}

func TestChatSandboxProbeChild(t *testing.T) {
	var fields []string
	for i, arg := range os.Args {
		if arg == "--" {
			fields = os.Args[i+1:]
			break
		}
	}
	if len(fields) == 0 {
		return
	}
	switch fields[0] {
	case "positive":
		for _, name := range fields[1:4] {
			content, err := os.ReadFile(name)
			if err != nil || string(content) != chatProbeMarker {
				t.Fatalf("positive file control: %v", err)
			}
		}
		file, err := os.OpenFile(fields[1], os.O_WRONLY, 0)
		if err != nil {
			t.Fatalf("positive config write control: %v", err)
		}
		_ = file.Close()
		for _, addr := range fields[4:] {
			conn, err := (&net.Dialer{}).DialContext(chatProbeContext(t), "tcp", addr)
			if err != nil {
				t.Fatalf("positive TCP control %s: %v", addr, err)
			}
			_ = conn.Close()
		}
	case "launch":
		t.Fatal(execChatSandbox(chatProbeID, chatProbeID, chatSandboxProbeArgs(append([]string{"confined"}, fields[1:]...)...)))
	case "confined":
		if err := checkConfinedChatProbe(t, fields[1], fields[2:4], fields[4:]); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("unknown probe role")
	}
}

func checkChatSocketFamilies() error {
	for _, family := range []int{unix.AF_INET, unix.AF_INET6} {
		fd, err := unix.Socket(family, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
		if err == nil {
			_ = unix.Close(fd)
		}
		if !errors.Is(err, unix.EPERM) {
			return fmt.Errorf("TCP family %d returned %v, want EPERM", family, err)
		}
	}
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("Unix socket control: %w", err)
	}
	_ = unix.Close(fds[0])
	_ = unix.Close(fds[1])
	return nil
}

func checkConfinedChatProbe(t *testing.T, probe string, outside, listeners []string) error {
	t.Helper()
	if os.Getpid() != 1 || os.Getuid() != chatProbeID || os.Getgid() != chatProbeID {
		return errors.New("wrong confined identity")
	}
	if probe == "filesystem" {
		config := filepath.Join(managedchat.ServerConfigMount, "server.toml")
		content, err := os.ReadFile(config)
		if err != nil || string(content) != chatProbeMarker {
			return fmt.Errorf("projected config: %v", err)
		}
		file, err := os.OpenFile(config, os.O_WRONLY, 0)
		if err == nil {
			_ = file.Close()
		}
		if !errors.Is(err, unix.EROFS) {
			return fmt.Errorf("config write returned %v, want EROFS", err)
		}
		for _, name := range append(outside, managedchat.HumanMount, "/proc/1/root") {
			if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("nonprojected path %s is visible: %v", name, err)
			}
		}
		if err := os.WriteFile(filepath.Join(managedchat.ServerDataMount, "probe.sqlite"), content, 0o600); err != nil {
			return err
		}
		if err := os.WriteFile("/tmp/probe", content, 0o600); err != nil {
			return err
		}
	} else {
		if err := checkChatSocketFamilies(); err != nil {
			return err
		}
		for _, addr := range listeners {
			conn, err := (&net.Dialer{}).DialContext(chatProbeContext(t), "tcp", addr)
			if err == nil {
				_ = conn.Close()
			}
			if !errors.Is(err, unix.EPERM) {
				return fmt.Errorf("TCP dial to verified listener %s returned %v, want EPERM", addr, err)
			}
		}
	}
	conn, err := (&net.Dialer{}).DialContext(chatProbeContext(t), "unix", filepath.Join(managedchat.EndpointMount, "probe.sock"))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if _, err := fmt.Fprintln(os.Stdout, "ready"); err != nil {
		return err
	}
	var payload [len(chatProbeMarker)]byte
	if _, err := io.ReadFull(conn, payload[:]); err != nil {
		return err
	}
	if string(payload[:]) != chatProbeMarker {
		return errors.New("wrong Unix socket peer response")
	}
	return nil
}

func verifyChatProbeProcess(t *testing.T, pid int, sources, inheritedFiles []*os.File) {
	t.Helper()
	proc := "/proc/" + strconv.Itoa(pid)
	status, err := os.ReadFile(filepath.Join(proc, "status"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for line := range strings.SplitSeq(string(status), "\n") {
		key, value, _ := strings.Cut(line, ":")
		seen[key] = strings.Join(strings.Fields(value), " ")
	}
	for _, key := range []string{"Uid", "Gid"} {
		if seen[key] != "1000 1000 1000 1000" {
			t.Fatalf("%s: %s", key, seen[key])
		}
	}
	for _, key := range []string{"CapEff", "CapPrm", "CapInh", "CapBnd", "CapAmb"} {
		if value, err := strconv.ParseUint(seen[key], 16, 64); err != nil || value != 0 {
			t.Fatalf("%s: %s", key, seen[key])
		}
	}
	if seen["Groups"] != "" || seen["NoNewPrivs"] != "1" || seen["Seccomp"] != "2" {
		t.Fatal("workload retained groups or did not enter the confined syscall profile")
	}
	for _, name := range []string{"mnt", "pid", "net"} {
		parent, err := os.Readlink("/proc/self/ns/" + name)
		if err != nil {
			t.Fatal(err)
		}
		child, err := os.Readlink(filepath.Join(proc, "ns", name))
		if err != nil || parent == child {
			t.Fatalf("%s namespace is not private: %v", name, err)
		}
	}
	mounts, err := os.ReadFile(filepath.Join(proc, "mountinfo"))
	if err != nil {
		t.Fatal(err)
	}
	required := map[string]string{"/": "ro,nosuid,nodev,noexec", "/tmp": "rw,nosuid,nodev,noexec"}
	for index, projection := range chatSandboxMounts {
		source, err := sources[index].Stat()
		if err != nil {
			t.Fatal(err)
		}
		mounted, err := os.Stat(filepath.Join(proc, "root", projection.path))
		if err != nil || !os.SameFile(source, mounted) {
			t.Fatalf("wrong projection source for %s: %v", projection.path, err)
		}
		mode := "rw"
		if projection.flags&unix.MS_RDONLY != 0 {
			mode = "ro"
		}
		mode += ",nosuid,nodev"
		if projection.flags&unix.MS_NOEXEC != 0 {
			mode += ",noexec"
		}
		required[projection.path] = mode
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(mounts)), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || !strings.HasPrefix(fields[5], required[fields[4]]) || required[fields[4]] == "" {
			t.Fatalf("unexpected confined mount: %s", line)
		}
		delete(required, fields[4])
	}
	if len(required) != 0 {
		t.Fatalf("missing confined mounts: %v", required)
	}
	for fd := range 3 {
		target, err := os.Readlink(filepath.Join(proc, "fd", strconv.Itoa(fd)))
		if err != nil || strings.HasPrefix(target, "socket:") {
			t.Fatalf("unexpected standard descriptor %d: %s %v", fd, target, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(proc, "fd"))
	if err != nil {
		t.Fatal(err)
	}
	inherited := make(map[string]bool)
	for _, file := range inheritedFiles {
		target, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", file.Fd()))
		if err != nil {
			t.Fatal(err)
		}
		inherited[target] = true
	}
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join(proc, "fd", entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || inherited[target] {
			t.Fatalf("inherited descriptor %s: %s %v", entry.Name(), target, err)
		}
	}
}
