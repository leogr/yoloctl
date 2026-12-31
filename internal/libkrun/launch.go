//go:build libkrun

package libkrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/resources"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

const LaunchVersion = 2

// Launch is one JSON line on the child's stdin. The helper keeps the pipe
// open thereafter. FDs name the child's inherited files, never host paths.
type Launch struct {
	Schema   int           `json:"schema"`
	VCPUs    int           `json:"vcpus"`
	RAMMiB   uint64        `json:"ram_mib"`
	UID      int           `json:"uid"`
	GID      int           `json:"gid"`
	KernelFD int           `json:"kernel_fd"`
	Cmdline  string        `json:"cmdline"`
	Disks    [4]LaunchDisk `json:"disks"`
	Ports    [3]LaunchPort `json:"ports"`
	Shares   []LaunchShare `json:"shares"`

	RefuseSharedFileMemory bool `json:"refuse_shared_file_memory"`
}

type LaunchDisk struct {
	Role     string `json:"role"`
	FD       int    `json:"fd"`
	Writable bool   `json:"writable"`
}

type LaunchPort struct {
	Port         int    `json:"port"`
	Socket       string `json:"socket"`
	FromComputer bool   `json:"from_computer"`
}

type LaunchShare struct {
	Tag      string `json:"tag"`
	FD       int    `json:"fd"`
	ReadOnly bool   `json:"read_only"`
}

// Sockets are private to the instance. The helper listens for Network.
// The child listens for SSH and Forward.
type Sockets struct {
	Network, SSH, Forward string
}

// LaunchLine assigns ExtraFiles in order: kernel, root, data, system, boot,
// then each open folder in Boot.Mounts order. Keep the disk locks across exec.
// The helper reads both UUIDs from the locked disks after formatting. Init
// needs them before its first writable mount, before it can read boot.json.
func LaunchLine(spec vmapi.Spec, uid, gid int, sockets Sockets, now time.Time, dataUUID, systemUUID string, refuse bool) ([]byte, error) {
	return launchLine(spec, uid, gid, sockets, now, dataUUID, systemUUID, runtime.GOARCH, refuse)
}

func launchLine(spec vmapi.Spec, uid, gid int, sockets Sockets, now time.Time, dataUUID, systemUUID, arch string, refuse bool) ([]byte, error) {
	memory, err := resources.VMBytes(spec.Memory)
	if err != nil {
		return nil, err
	}
	if err := vmapi.ValidateLibkrunSize(spec.CPUs, memory); err != nil {
		return nil, err
	}
	if uid < 1 || gid < 1 || uint64(uid) >= math.MaxUint32 || uint64(gid) >= math.MaxUint32 {
		return nil, errors.New("libkrun requires a non-root owner and group")
	}
	var console string
	switch arch {
	case "amd64":
		console = "ttyS0"
	case "arm64":
		console = "hvc0"
	default:
		return nil, fmt.Errorf("unsupported libkrun architecture %q", arch)
	}
	line := Launch{
		Schema: LaunchVersion, VCPUs: spec.CPUs, RAMMiB: memory >> 20,
		UID: uid, GID: gid, KernelFD: 3,
		// Match Firecracker's guest policy to avoid compaction for huge
		// pages on ordinary allocations without explicit advice.
		Cmdline: fmt.Sprintf("console=%s panic=1 root=/dev/vda ro init=/sbin/yoloctl-init random.trust_cpu=on "+
			"yoloctl.microvm=1 yoloctl.virtiofs=1 yoloctl.data_uuid=%s yoloctl.system_uuid=%s yoloctl.boot_unix_ns=%d "+
			"transparent_hugepage=madvise",
			console, dataUUID, systemUUID, now.UnixNano()),
		Disks: [4]LaunchDisk{
			{"root", 4, false}, {"data", 5, true}, {"system", 6, true}, {"boot", 7, false},
		},
		Ports: [3]LaunchPort{
			{vmwire.NetworkPort, sockets.Network, false},
			{vmwire.SSHPort, sockets.SSH, true},
			{vmwire.ForwardPort, sockets.Forward, true},
		},
		Shares:                 make([]LaunchShare, len(spec.Mounts)),
		RefuseSharedFileMemory: refuse,
	}
	for i, p := range line.Ports {
		// The engine passes a NUL-terminated sun_path to the OS.
		if len(p.Socket) >= len(unix.RawSockaddrUnix{}.Path) || !filepath.IsAbs(p.Socket) || filepath.Clean(p.Socket) != p.Socket ||
			strings.IndexByte(p.Socket, 0) >= 0 || !utf8.ValidString(p.Socket) {
			return nil, fmt.Errorf("invalid private socket for port %d", p.Port)
		}
		for _, other := range line.Ports[:i] {
			if p.Socket == other.Socket {
				return nil, errors.New("libkrun needs distinct network, SSH and forwarding sockets")
			}
		}
	}
	for i, m := range spec.Mounts {
		line.Shares[i] = LaunchShare{vmwire.ShareTag(i), 8 + i, !m.Writable}
	}
	raw, err := json.Marshal(line)
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}
