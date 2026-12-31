//go:build linux && libkrun

package vmguest

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

type guestMedia struct{ virtio bool }

func bootMedia(line string) (guestMedia, error) {
	return detectMedia(line, os.ReadFile, func(path string) (string, error) {
		sb, _, err := deviceState(path)
		return sb.UUID, err
	})
}

func detectMedia(line string, read func(string) ([]byte, error), uuid func(string) (string, error)) (guestMedia, error) {
	var m guestMedia
	for _, word := range strings.Fields(line) {
		if v, ok := strings.CutPrefix(word, "yoloctl.virtiofs="); ok {
			if v != "1" || m.virtio {
				return m, errors.New("invalid VirtioFS boot selection")
			}
			m.virtio = true
		}
	}
	if m.virtio {
		if err := checkDiskOrder(read); err != nil {
			return m, err
		}
		if err := checkDiskUUIDs(line, uuid); err != nil {
			return m, err
		}
	}
	return m, nil
}

// Check the launcher's read-only root and seed around the two writable
// drives before mounting either writable drive.
func checkDiskOrder(read func(string) ([]byte, error)) error {
	for _, d := range []struct{ path, ro string }{{"/dev/vda", "1"}, {dataDiskDevice, "0"}, {systemDiskDevice, "0"}, {bootDiskDevice, "1"}} {
		b, err := read("/sys/class/block/" + filepath.Base(d.path) + "/ro")
		if err != nil {
			return fmt.Errorf("discover %s: %w", d.path, err)
		}
		if strings.TrimSpace(string(b)) != d.ro {
			return fmt.Errorf("unexpected disk access on %s, check root, data, system and boot order", d.path)
		}
	}
	return nil
}

// Both middle disks are writable ext4. Check the identities from the locked
// host disks here, before writableRoot can create the overlay on /dev/vdc.
func checkDiskUUIDs(line string, uuid func(string) (string, error)) error {
	var data, system string
	for _, word := range strings.Fields(line) {
		key, value, _ := strings.Cut(word, "=")
		var target *string
		switch key {
		case "yoloctl.data_uuid":
			target = &data
		case "yoloctl.system_uuid":
			target = &system
		default:
			continue
		}
		if *target != "" || value == "" || value == "00000000-0000-0000-0000-000000000000" {
			return fmt.Errorf("invalid %s in the trial boot arguments", key)
		}
		*target = value
	}
	if data == "" || system == "" || data == system {
		return errors.New("the trial launcher must supply distinct data and system disk UUIDs")
	}
	for _, d := range []struct{ path, want string }{{dataDiskDevice, data}, {systemDiskDevice, system}} {
		got, err := uuid(d.path)
		if err != nil {
			return fmt.Errorf("read filesystem UUID on %s: %w", d.path, err)
		}
		if got != d.want {
			return fmt.Errorf("unexpected filesystem on %s, check data and system disk order", d.path)
		}
	}
	return nil
}

func (m guestMedia) mountShares(mounts []vmapi.Mount) error {
	if !m.virtio {
		return mountSSHFSShares(mounts)
	}
	var system unix.Utsname
	if err := unix.Uname(&system); err != nil {
		return err
	}
	if release := unix.ByteSliceToString(system.Release[:]); release != "7.4.0-folder-locks" {
		return fmt.Errorf("shared folders need the guest kernel 7.4.0-folder-locks, this is %s: build it with assets/vm/libkrun/kernel/build.py without --plain and make the VM image again", release)
	}
	// The folder server takes a write of 2 MiB and 17 bytes in one piece. The
	// kernel reads its own limit, by default 256 pages, at each mount.
	if err := os.WriteFile("/proc/sys/fs/fuse/max_pages_limit", []byte("514\n"), 0644); err != nil {
		return fmt.Errorf("raise the request size for shared folders: %w", err)
	}
	return mountVirtioFS(mounts, unix.Mount)
}

type mountCall func(source, target, fstype string, flags uintptr, data string) error

func mountVirtioFS(mounts []vmapi.Mount, attach mountCall) error {
	// Never derive a guest path from Location. The host supplies the exact
	// places and orders parents before children, including read-only grants.
	for i, grant := range mounts {
		p := grant.MountPoint
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" {
			return fmt.Errorf("invalid place for %s", vmwire.ShareTag(i))
		}
		nested := false
		for _, prev := range mounts[:i] {
			if prev.MountPoint == p || strings.HasPrefix(prev.MountPoint, p+"/") {
				return fmt.Errorf("duplicate or out-of-order share %s", p)
			}
			if strings.HasPrefix(p, prev.MountPoint+"/") {
				nested = true
			}
		}
		if !nested {
			if err := os.MkdirAll(p, 0755); err != nil {
				return err
			}
		}
		flags := uintptr(unix.MS_NODEV | unix.MS_NOSUID)
		if !grant.Writable {
			flags |= unix.MS_RDONLY
		}
		if err := mountAtPlace(attach, vmwire.ShareTag(i), p, flags); err != nil {
			return fmt.Errorf("mount %s at %s: %w", vmwire.ShareTag(i), p, err)
		}
	}
	return nil
}

// A nested place must already exist beneath the mounted parent. Keep the
// opened directory across mount so a rename cannot redirect the operation.
func mountAtPlace(attach mountCall, tag, p string, flags uintptr) error {
	fd, err := unix.Openat2(unix.AT_FDCWD, p, &unix.OpenHow{Flags: unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	return attach(tag, fmt.Sprintf("/proc/self/fd/%d", fd), "virtiofs", flags, "")
}

func (m guestMedia) loadImages() error {
	if !m.virtio {
		return nil
	}
	return seedBoxImages("/var/lib/containerd/yoloctl-seeded", os.Stdout, (*exec.Cmd).Run)
}

// Seed only the disposable containerd store. Keep the archive in the
// immutable root. A later start must preserve updated tags and removals.
func seedBoxImages(marker string, console io.Writer, invoke func(*exec.Cmd) error) error {
	return seedBoxImagesWithSync(marker, console, invoke, unix.Syncfs)
}

func seedBoxImagesWithSync(marker string, console io.Writer, invoke func(*exec.Cmd) error, syncfs func(int) error) error {
	_, _ = fmt.Fprintln(console, "yoloctl: containerd probe succeeded")
	if _, err := os.Stat(marker); err == nil {
		_, _ = fmt.Fprintln(console, "yoloctl: skipping offline box image load (marker present)")
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Open before load so syncfs also reports writeback errors during unpacking.
	fd, err := unix.Open(filepath.Dir(marker), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open containerd store: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()
	// Before SSH is ready the host watches the console for boot progress.
	cmd := exec.Command("nerdctl", "load", "--input", vmwire.OfflineImages)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	_, _ = fmt.Fprintln(console, "yoloctl: loading offline box images")
	err = invoke(cmd)
	_, _ = fmt.Fprintln(console, "yoloctl: nerdctl load returned")
	if err != nil {
		return fmt.Errorf("load offline box images: %w", err)
	}
	if err := syncfs(fd); err != nil {
		return fmt.Errorf("flush offline box images: %w", err)
	}
	if err := writeFile(marker, []byte("1\n"), 0600); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(console, "yoloctl: offline box images seeded")
	return nil
}
