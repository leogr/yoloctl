//go:build linux && (amd64 || arm64)

package vmguest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/leogr/yoloctl/internal/managedchat"
	"golang.org/x/sys/unix"
)

const chatSandboxProgram = "/airc-program"

// The parent passes detached mounts of the verified executable and four
// pinned room directories. Each mount contains only its selected leaf.
type chatSandboxMount struct {
	path  string
	flags uintptr
	file  bool
}

var chatSandboxMounts = [...]chatSandboxMount{
	{chatSandboxProgram, unix.MS_RDONLY, true},
	{managedchat.ServerConfigMount, unix.MS_RDONLY | unix.MS_NOEXEC, false},
	{managedchat.ServerDataMount, unix.MS_NOEXEC, false},
	{managedchat.EndpointMount, unix.MS_NOEXEC, false},
	{managedchat.ControlMount, unix.MS_NOEXEC, false},
}

// Prepare the detached mounts before starting the child. A source descriptor
// keeps its original mount namespace across CLONE_NEWNS, where a legacy bind
// of that descriptor fails. The caller owns the returned descriptors.
func cloneChatSandboxMounts(sources []*os.File) ([]*os.File, error) {
	return cloneChatProjections(sources, chatSandboxMounts[:])
}

func cloneChatProjections(sources []*os.File, projections []chatSandboxMount) ([]*os.File, error) {
	if len(sources) != len(projections) {
		return nil, errors.New("chat sandbox requires all projection sources")
	}
	mounts := make([]*os.File, 0, len(projections))
	for index, projection := range projections {
		fd, err := unix.OpenTree(int(sources[index].Fd()), "", unix.AT_EMPTY_PATH|unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
		if err != nil {
			for _, mount := range mounts {
				_ = mount.Close()
			}
			return nil, fmt.Errorf("clone chat sandbox mount %s: %w", projection.path, err)
		}
		mounts = append(mounts, os.NewFile(uintptr(fd), projection.path))
	}
	return mounts, nil
}

// The command is a fixed internal child selected by the manager. Its input is
// /dev/null, and the manager owns the pipes for stdout and stderr.
func chatSandboxCommand(ctx context.Context, root, binary string, args []string, files []*os.File) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = root
	cmd.Env = []string{"HOME=/tmp", "TMPDIR=/tmp", "LANG=C"}
	cmd.ExtraFiles = files
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: unix.CLONE_NEWNS | unix.CLONE_NEWPID | unix.CLONE_NEWNET,
		Setsid:     true,
	}
	return cmd
}

// execChatSandbox is a one-shot transition. The child exits on every error.
// The locked thread owns the mount/credential transition and performs exec.
func execChatSandbox(uid, gid int, args []string) error {
	if err := enterChatSandbox(uid, gid, chatSandboxMounts[:]); err != nil {
		return err
	}
	return unix.Exec(chatSandboxProgram, append([]string{chatSandboxProgram}, args...), os.Environ())
}

func enterChatSandbox(uid, gid int, projections []chatSandboxMount) error {
	if os.Getuid() != 0 || os.Getpid() != 1 || uid <= 0 || gid < 0 {
		return errors.New("chat launch requires a private PID namespace and a non-root identity")
	}
	runtime.LockOSThread()
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	staging, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if root == "/" || !staging.IsDir() || staging.Mode().Perm() != 0o700 || staging.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("chat launch requires a private staging directory")
	}
	if err := mountChatSandbox(root, uid, gid, projections); err != nil {
		return fmt.Errorf("project chat sandbox: %w", err)
	}
	if err := unix.Chroot(root); err != nil {
		return err
	}
	if err := unix.Chdir("/"); err != nil {
		return err
	}
	unix.Umask(0o077)
	if err := dropChatSandboxPrivileges(uid, gid); err != nil {
		return fmt.Errorf("drop chat sandbox privileges: %w", err)
	}
	if err := restrictChatSandboxSyscalls(); err != nil {
		return fmt.Errorf("restrict chat sandbox syscalls: %w", err)
	}
	if err := unix.CloseRange(3, ^uint(0), unix.CLOSE_RANGE_CLOEXEC); err != nil {
		return fmt.Errorf("seal chat sandbox descriptors: %w", err)
	}
	for i := range projections {
		if err := unix.Close(3 + i); err != nil {
			return fmt.Errorf("close chat projection descriptor: %w", err)
		}
	}
	return nil
}

func mountChatSandbox(root string, uid, gid int, projections []chatSandboxMount) error {
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return err
	}
	baseFlags := uintptr(unix.MS_NODEV | unix.MS_NOSUID | unix.MS_NOEXEC)
	if err := unix.Mount("tmpfs", root, "tmpfs", baseFlags, "mode=0755"); err != nil {
		return err
	}
	for index, projection := range projections {
		fd := 3 + index
		target := filepath.Join(root, projection.path)
		var source unix.Stat_t
		if err := unix.Fstat(fd, &source); err != nil {
			return err
		}
		if projection.file {
			if source.Mode&unix.S_IFMT != unix.S_IFREG || source.Uid != 0 || source.Mode&0o022 != 0 {
				return errors.New("chat sandbox executable must be a protected regular file")
			}
			if err := os.WriteFile(target, nil, 0o600); err != nil {
				return err
			}
		} else {
			if source.Mode&unix.S_IFMT != unix.S_IFDIR || source.Uid != uint32(uid) || source.Gid != uint32(gid) || source.Mode&0o077 != 0 {
				return fmt.Errorf("chat sandbox projection has unsafe owner or mode: %s", projection.path)
			}
			if err := makeChatSandboxMountDirectory(target); err != nil {
				return err
			}
		}
		if err := unix.MoveMount(fd, "", unix.AT_FDCWD, target, unix.MOVE_MOUNT_F_EMPTY_PATH); err != nil {
			return fmt.Errorf("attach chat sandbox mount %s: %w", projection.path, err)
		}
		flags := uintptr(unix.MS_BIND|unix.MS_REMOUNT|unix.MS_NODEV|unix.MS_NOSUID) | projection.flags
		if err := unix.Mount("", target, "", flags, ""); err != nil {
			return fmt.Errorf("protect %s: %w", projection.path, err)
		}
	}
	temp := filepath.Join(root, "tmp")
	if err := os.Mkdir(temp, 0o700); err != nil {
		return err
	}
	if err := os.Chown(temp, uid, gid); err != nil {
		return err
	}
	if err := unix.Mount("tmpfs", temp, "tmpfs", baseFlags, fmt.Sprintf("mode=0700,uid=%d,gid=%d", uid, gid)); err != nil {
		return err
	}
	return unix.Mount("", root, "", unix.MS_REMOUNT|unix.MS_RDONLY|baseFlags, "")
}

func makeChatSandboxMountDirectory(target string) error {
	// Empty mount parents in the one-shot child's private root must be
	// traversable after dropping root, even under the controller's umask.
	mask := unix.Umask(0o022)
	defer unix.Umask(mask)
	return os.MkdirAll(target, 0o755)
}

func dropChatSandboxPrivileges(uid, gid int) error {
	// Query the kernel so a newer capability does not survive the transition.
	for capID := uintptr(0); ; capID++ {
		_, err := unix.PrctlRetInt(unix.PR_CAPBSET_READ, capID, 0, 0, 0)
		if errors.Is(err, unix.EINVAL) {
			break
		}
		if err != nil {
			return err
		}
		if err := unix.Prctl(unix.PR_CAPBSET_DROP, capID, 0, 0, 0); err != nil {
			return err
		}
	}
	if err := unix.Prctl(unix.PR_SET_KEEPCAPS, 0, 0, 0, 0); err != nil {
		return err
	}
	if err := unix.Setgroups(nil); err != nil {
		return err
	}
	if err := unix.Setresgid(gid, gid, gid); err != nil {
		return err
	}
	if err := unix.Setresuid(uid, uid, uid); err != nil {
		return err
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var capabilities [2]unix.CapUserData
	if err := unix.Capset(&header, &capabilities[0]); err != nil {
		return err
	}
	if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
		return err
	}
	return unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)
}

// The service exchanges bytes over pathname Unix sockets. Block ancillary
// descriptor receipt, namespace changes and io_uring. clone3 falls back to
// clone, where the flags are visible to seccomp. Ordinary threads still work.
func chatSandboxSyscallFilter() []unix.SockFilter {
	const load = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
	const equal = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
	const ret = unix.BPF_RET | unix.BPF_K
	const denied = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
	const newNamespace = unix.CLONE_NEWCGROUP | unix.CLONE_NEWIPC | unix.CLONE_NEWNET |
		unix.CLONE_NEWNS | unix.CLONE_NEWPID | unix.CLONE_NEWUSER | unix.CLONE_NEWUTS
	// struct seccomp_data uses offsets 0 for nr, 4 for arch, 16 for arg0.
	filter := []unix.SockFilter{
		{Code: load, K: 4},
		{Code: equal, K: chatAuditArchitecture, Jt: 1},
		{Code: ret, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: load, K: 0},
	}
	if chatAuditArchitecture == unix.AUDIT_ARCH_X86_64 {
		filter = append(filter,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: 0x40000000, Jf: 1}, // x32 syscall bit
			unix.SockFilter{Code: ret, K: denied},
		)
	}
	filter = append(filter,
		unix.SockFilter{Code: equal, K: unix.SYS_CLONE3, Jf: 1},
		unix.SockFilter{Code: ret, K: unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)},
		unix.SockFilter{Code: equal, K: unix.SYS_CLONE, Jf: 4},
		unix.SockFilter{Code: load, K: 16},
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: newNamespace, Jf: 1},
		unix.SockFilter{Code: ret, K: denied},
		unix.SockFilter{Code: ret, K: unix.SECCOMP_RET_ALLOW},
	)
	for _, call := range []uint32{unix.SYS_UNSHARE, unix.SYS_SETNS, unix.SYS_IO_URING_SETUP, unix.SYS_RECVMSG, unix.SYS_RECVMMSG} {
		filter = append(filter, unix.SockFilter{Code: equal, K: call, Jf: 1}, unix.SockFilter{Code: ret, K: denied})
	}
	return append(filter,
		unix.SockFilter{Code: equal, K: unix.SYS_SOCKET, Jt: 1},
		unix.SockFilter{Code: equal, K: unix.SYS_SOCKETPAIR, Jf: 3},
		unix.SockFilter{Code: load, K: 16},
		unix.SockFilter{Code: equal, K: unix.AF_UNIX, Jt: 1},
		unix.SockFilter{Code: ret, K: denied},
		unix.SockFilter{Code: ret, K: unix.SECCOMP_RET_ALLOW},
	)
}

func restrictChatSandboxSyscalls() error {
	filter := chatSandboxSyscallFilter()
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	_, _, err := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, uintptr(unsafe.Pointer(&program)))
	runtime.KeepAlive(filter)
	if err != 0 {
		return err
	}
	return nil
}
