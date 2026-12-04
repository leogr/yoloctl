package openshell

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func networkFixturePeer(t *testing.T) string {
	t.Helper()
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	return peer
}

func TestRustLoopbackInventory(t *testing.T) {
	peer := networkFixturePeer(t)
	flags := uint32(unix.IFF_LOOPBACK | unix.IFF_UP)
	lo := runtimeLinkFixture("lo", flags|unix.IFF_RUNNING)
	missingName := runtimeLinkFixture("lo", flags)
	missingName.Data = missingName.Data[:syscall.SizeofIfInfomsg]
	duplicateName := runtimeLinkFixture("lo", flags)
	duplicateName.Data = append(duplicateName.Data, lo.Data[syscall.SizeofIfInfomsg:]...)
	badIndex := runtimeLinkFixture("lo", flags)
	binary.NativeEndian.PutUint32(badIndex.Data[4:8], 0)
	damagedAttribute := runtimeLinkFixture("lo", flags)
	binary.NativeEndian.PutUint16(damagedAttribute.Data[syscall.SizeofIfInfomsg:], 3)
	done := syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: syscall.NLMSG_DONE}}
	for _, tc := range []struct {
		name  string
		links []syscall.NetlinkMessage
	}{
		{"loopback", []syscall.NetlinkMessage{lo}},
		{"empty", nil},
		{"two-loopbacks", []syscall.NetlinkMessage{lo, lo}},
		{"extra-interface", []syscall.NetlinkMessage{lo, runtimeLinkFixture("eth0", unix.IFF_UP)}},
		{"inactive", []syscall.NetlinkMessage{runtimeLinkFixture("lo", unix.IFF_LOOPBACK)}},
		{"not-loopback", []syscall.NetlinkMessage{runtimeLinkFixture("lo", unix.IFF_UP)}},
		{"unexpected-name", []syscall.NetlinkMessage{runtimeLinkFixture("eth0", flags)}},
		{"missing-name", []syscall.NetlinkMessage{missingName}},
		{"duplicate-name", []syscall.NetlinkMessage{duplicateName}},
		{"invalid-index", []syscall.NetlinkMessage{badIndex}},
		{"bad-attribute", []syscall.NetlinkMessage{damagedAttribute}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			messages := append(tc.links, done)
			var frames []byte
			for _, m := range messages {
				size := syscall.NLMSG_HDRLEN + len(m.Data)
				frame := make([]byte, (size+3)&^3)
				binary.NativeEndian.PutUint32(frame[:4], uint32(size))
				binary.NativeEndian.PutUint16(frame[4:6], m.Header.Type)
				binary.NativeEndian.PutUint32(frame[8:12], 1)
				binary.NativeEndian.PutUint32(frame[12:16], 428)
				copy(frame[syscall.NLMSG_HDRLEN:], m.Data)
				frames = append(frames, frame...)
			}
			if err := os.WriteFile(filepath.Join(dir, "links.bin"), frames, 0600); err != nil {
				t.Fatal(err)
			}
			want := verifyRuntimeLoopbackOnly(messages) == nil
			got := rustLibraryFixture(t, peer, dir, "network::tests::controller_links", "")
			if got != strconv.FormatBool(want) || want != (tc.name == "loopback") {
				t.Fatalf("loopback inventory: Rust %s, reference %t", got, want)
			}
		})
	}
}

func TestRustResolverTargets(t *testing.T) {
	peer := networkFixturePeer(t)
	for _, target := range []string{
		"/etc/resolv.conf", "/run/systemd/resolve/resolv.conf", "/workdir/project-other/resolv.conf",
		"/", "relative", "/etc/../etc/resolv.conf", "/etc/resolv.conf\n",
		"/workdir", "/workdir/project", "/workdir/project/resolv.conf", "/home/sandbox/resolv.conf",
		"/.openshell/native/current.json", "/opt/yoloctl/resolv.conf", "/proc/self/fd/0",
		"/sys/kernel", "/dev/null", "/run/yoloctl/peer", "/run/openshell",
	} {
		t.Run(target, func(t *testing.T) {
			want := validateRuntimeResolverTarget(target, "/workdir/project") == nil
			got := rustLibraryFixture(t, peer, t.TempDir(), "resolver::tests::controller_target", "YOLOCTL_TEST_RESOLVER="+target)
			if got != strconv.FormatBool(want) {
				t.Fatalf("resolver target %q: Rust %s, reference %t", target, got, want)
			}
		})
	}
}

func TestRustResolverFiles(t *testing.T) {
	peer := networkFixturePeer(t)
	for _, kind := range []string{"direct", "absolute-link", "relative-link", "missing", "directory", "occupied-private", "wrong-inode", "changed-bytes"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			for _, sub := range []string{"image/etc", "image/run", "private"} {
				if err := os.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
					t.Fatal(err)
				}
			}
			target := filepath.Join(dir, "image/etc/resolv.conf")
			switch kind {
			case "absolute-link", "relative-link":
				link := "/run/resolver.conf"
				if kind == "relative-link" {
					link = "../run/resolver.conf"
				}
				if err := os.Symlink(link, target); err != nil {
					t.Fatal(err)
				}
				target = filepath.Join(dir, "image/run/resolver.conf")
			case "directory":
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if kind != "missing" && kind != "directory" {
				if err := os.WriteFile(target, []byte("image resolver"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			source := filepath.Join(dir, "private/resolv.conf")
			if kind == "occupied-private" {
				if err := os.WriteFile(source, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got := rustLibraryFixture(t, peer, dir, "resolver::tests::image_resolver", "YOLOCTL_TEST_RESOLVER="+kind)
			want := kind == "direct" || kind == "absolute-link" || kind == "relative-link"
			if got != strconv.FormatBool(want) {
				t.Fatalf("resolver setup: got %s, want %t", got, want)
			}
			if kind == "occupied-private" {
				raw, err := os.ReadFile(source)
				if err != nil || string(raw) != "keep" {
					t.Fatalf("occupied resolver changed: %q, %v", raw, err)
				}
			}
			if want {
				raw, err := os.ReadFile(target)
				if err != nil || string(raw) != confinedResolver {
					t.Fatalf("workload resolver: %q, %v", raw, err)
				}
				a, err := os.Stat(target)
				if err != nil {
					t.Fatal(err)
				}
				b, err := os.Stat(source)
				if err != nil || !os.SameFile(a, b) || a.Mode().Perm() != 0444 {
					t.Fatal("the workload did not see the selected read-only resolver", err)
				}
			}
		})
	}
}

func TestRustPortFloorValue(t *testing.T) {
	peer := networkFixturePeer(t)
	for _, tc := range []struct {
		name, input, want string
	}{
		{"zero", "0\n", "true true"}, {"nonzero", "9\n", "false true"},
		{"two-digits", "00", "false true"}, {"nonnumeric", "x\n", "false true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "floor")
			if err := os.WriteFile(filepath.Join(dir, "floor-input"), []byte(tc.input), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
			got := rustLibraryFixture(t, peer, dir, "network::tests::scalar_value", "")
			if got != tc.want {
				t.Fatalf("readback before and after the write: %s, want %s", got, tc.want)
			}
			raw, err := os.ReadFile(path)
			if err != nil || strings.TrimSpace(string(raw)) != "0" {
				t.Fatalf("port-floor write: %q, %v", raw, err)
			}
		})
	}
}
