//go:build linux && (amd64 || arm64)

package vmguest

import (
	"encoding/binary"
	"testing"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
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
		{"Unix socket", chatAuditArchitecture, unix.SYS_SOCKET, unix.AF_UNIX, unix.SECCOMP_RET_ALLOW},
		{"Unix socketpair", chatAuditArchitecture, unix.SYS_SOCKETPAIR, unix.AF_UNIX, unix.SECCOMP_RET_ALLOW},
		{"IPv4", chatAuditArchitecture, unix.SYS_SOCKET, unix.AF_INET, denied},
		{"IPv6", chatAuditArchitecture, unix.SYS_SOCKET, unix.AF_INET6, denied},
		{"netlink", chatAuditArchitecture, unix.SYS_SOCKET, unix.AF_NETLINK, denied},
		{"non-Unix socketpair", chatAuditArchitecture, unix.SYS_SOCKETPAIR, unix.AF_INET, denied},
		{"thread", chatAuditArchitecture, unix.SYS_CLONE, unix.CLONE_THREAD | unix.CLONE_VM, unix.SECCOMP_RET_ALLOW},
		{"user namespace", chatAuditArchitecture, unix.SYS_CLONE, unix.CLONE_NEWUSER, denied},
		{"clone3 fallback", chatAuditArchitecture, unix.SYS_CLONE3, 0, unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)},
		{"setns", chatAuditArchitecture, unix.SYS_SETNS, 0, denied},
		{"unshare", chatAuditArchitecture, unix.SYS_UNSHARE, 0, denied},
		{"io_uring", chatAuditArchitecture, unix.SYS_IO_URING_SETUP, 0, denied},
		{"ancillary descriptor receive", chatAuditArchitecture, unix.SYS_RECVMSG, 0, denied},
		{"batched ancillary receive", chatAuditArchitecture, unix.SYS_RECVMMSG, 0, denied},
		{"x32 ABI", chatAuditArchitecture, 0x40000000 | unix.SYS_SOCKET, unix.AF_UNIX, denied},
		{"foreign ABI", unix.AUDIT_ARCH_I386, unix.SYS_SOCKET, unix.AF_UNIX, unix.SECCOMP_RET_KILL_PROCESS},
	} {
		if tc.name == "x32 ABI" && chatAuditArchitecture != unix.AUDIT_ARCH_X86_64 {
			continue
		}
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
