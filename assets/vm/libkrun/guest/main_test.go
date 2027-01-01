//go:build libkrun

package main

import (
	"archive/tar"
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	backendfile "github.com/diskfs/go-diskfs/backend/file"
	"github.com/diskfs/go-diskfs/filesystem/ext4"
	"github.com/leogr/yoloctl/internal/guestbinary"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestPackagerStaleController(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "host")
	h := elf.Header64{Type: uint16(elf.ET_EXEC), Machine: uint16(elf.EM_AARCH64), Version: 1, Ehsize: 64, Phentsize: 56, Shentsize: 64}
	copy(h.Ident[:], "\x7fELF\x02\x01\x01")
	raw, err := binary.Append(nil, binary.LittleEndian, h)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"host", "yoloctl-vm-init-linux-arm64", "yoloctl-linux-arm64"} {
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	initPin, pin := guestbinary.InitARM64SHA256, guestbinary.ARM64SHA256
	t.Cleanup(func() { guestbinary.InitARM64SHA256, guestbinary.ARM64SHA256 = initPin, pin })
	guestbinary.InitARM64SHA256, guestbinary.ARM64SHA256 = digest(raw), digest([]byte("other build"))
	if _, _, _, err := companions(self, "arm64"); err == nil || err.Error() != "missing matching Linux/arm64 controller, run make build-libkrun" {
		t.Fatalf("stale controller: %v", err)
	}
	guestbinary.ARM64SHA256 = digest(raw)
	if _, _, _, err := companions(self, "arm64"); err != nil {
		t.Fatal(err)
	}
}

func sampleTar(t *testing.T, entries map[string]string) string {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "guest-*.tar")
	if err != nil {
		t.Fatal(err)
	}
	w := tar.NewWriter(file)
	for name, body := range entries {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return file.Name()
}

func TestRootReceipts(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		var status strings.Builder
		for _, p := range strings.Fields(requiredPackages) {
			fmt.Fprintf(&status, "Package: %s\nStatus: install ok installed\nVersion: 1.2\nArchitecture: %s\n\n", p, arch)
		}
		status.WriteString("Package: extra\nStatus: install ok installed\nVersion: 7\nArchitecture: all\n\n")
		file := sampleTar(t, map[string]string{"./usr/lib/os-release": "ID=ubuntu\nVERSION_ID=\"24.04\"\n", "var/lib/dpkg/status": status.String()})
		tree := guestTree{}
		if err := tree.addArchive("ubuntu.tar", file); err != nil {
			t.Fatal(err)
		}
		got, err := tree.packages(arch)
		if err != nil || !slices.IsSorted(got) || !slices.Contains(got, "extra:all=7") || !slices.Contains(got, "bash:"+arch+"=1.2") {
			t.Fatalf("%v %v", got, err)
		}
		other := map[string]string{"amd64": "arm64", "arm64": "amd64"}[arch]
		if _, err := tree.packages(other); err == nil {
			t.Fatal("accepted wrong architecture")
		}
		tree["usr/lib/os-release"] = entry{data: []byte("ID=ubuntu\nVERSION_ID=22.04\n")}
		if _, err := tree.packages(arch); err == nil {
			t.Fatal("accepted older release")
		}
	}
}

func TestOfflineImages(t *testing.T) {
	archive := map[string]string{
		"manifest.json": `[{"Config":"config.json","RepoTags":["local/box:trial"],"Layers":["layer.tar"]}]`,
		"config.json":   `{"os":"linux","architecture":"arm64"}`,
		"layer.tar":     "test layer",
	}
	file := sampleTar(t, archive)
	if err := checkImages(file, "arm64"); err != nil {
		t.Fatal(err)
	}
	if err := checkImages(file, "amd64"); err == nil {
		t.Fatal("accepted wrong platform")
	}
	delete(archive, "layer.tar")
	if err := checkImages(sampleTar(t, archive), "arm64"); err == nil {
		t.Fatal("accepted missing layer")
	}
	archive["manifest.json"] = "[]"
	if err := checkImages(sampleTar(t, archive), "arm64"); err == nil {
		t.Fatal("accepted empty archive")
	}
}

func TestArchiveLocations(t *testing.T) {
	tree := guestTree{}
	file := sampleTar(t, map[string]string{"bin/airc": "client", "bin/aircd": "server", "LICENSE": "license", "bin/unused": "unused"})
	if err := tree.addArchive("airc.tgz", file); err != nil {
		t.Fatal(err)
	}
	if len(tree) != 3 {
		t.Fatal(tree)
	}
	for name, want := range map[string]string{vmwire.GuestAIRCClient: "client", vmwire.GuestAIRCServer: "server", "/usr/local/share/airc/LICENSE": "license"} {
		path := strings.TrimPrefix(name, "/")
		got, err := tree.read(path)
		mode := os.FileMode(0755)
		if want == "license" {
			mode = 0644
		}
		if err != nil || string(got) != want || tree[path].mode != mode {
			t.Fatalf("%s: %q, %v", path, got, err)
		}
	}
	file = sampleTar(t, map[string]string{"bin/nerdctl": "nerdctl", "libexec/cni/bridge": "bridge", "bin/buildg": "unused"})
	if err := tree.addArchive("nerdctl.tgz", file); err != nil {
		t.Fatal(err)
	}
	if len(tree) != 5 || tree["usr/local/bin/nerdctl"].size != 7 || tree["opt/cni/bin/bridge"].size != 6 {
		t.Fatal(tree)
	}
}

func TestGuestExt4(t *testing.T) {
	const size = 64 << 20
	dest := filepath.Join(t.TempDir(), "rootfs.ext4")
	tree := guestTree{
		"sbin":                  {mode: os.ModeSymlink | 0777, link: "usr/sbin"},
		"usr":                   {mode: os.ModeDir | 0755},
		"usr/sbin":              {mode: os.ModeDir | 0755},
		"usr/sbin/yoloctl-init": {mode: 0755, data: []byte("linked init")},
	}
	file := sampleTar(t, map[string]string{"usr/sbin/from-tar": "archive contents"})
	if err := tree.addArchive("ubuntu.tar", file); err != nil {
		t.Fatal(err)
	}
	if err := tree.writeExt4(dest, size); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	disk, err := ext4.Read(backendfile.New(f, true), size, 0, 512)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = disk.Close() }()
	if link, err := disk.ReadLink("sbin"); err != nil || link != "usr/sbin" {
		t.Fatalf("sbin: %q, %v", link, err)
	}
	for name, want := range map[string]string{"usr/sbin/yoloctl-init": "linked init", "usr/sbin/from-tar": "archive contents"} {
		if b, err := disk.ReadFile(name); err != nil || string(b) != want {
			t.Fatalf("%s: %q, %v", name, b, err)
		}
	}
}

func TestCheckedCopy(t *testing.T) {
	source := t.TempDir()
	body := []byte("local root input")
	if err := os.WriteFile(filepath.Join(source, "ubuntu.tar"), body, 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkedCopy(source, t.TempDir(), "ubuntu.tar", digest(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkedCopy(source, t.TempDir(), "ubuntu.tar", digest(nil), 0600); err == nil {
		t.Fatal("ignored supplied digest")
	}
}

func TestHostSelectionPreservesLinuxRecipeBytes(t *testing.T) {
	const original = `{"arch":"arm64","ubuntu_sha256":"u","kernel_sha256":"k","launcher_sha256":"l","box_images_sha256":"b"}`
	for _, host := range []string{"", "linux", "darwin"} {
		raw := original
		if host != "" {
			raw = strings.TrimSuffix(original, "}") + `,"host_os":"` + host + `"}`
		}
		var in inputs
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			t.Fatal(err)
		}
		wantHost, wantBytes := "linux", original
		if host == "darwin" {
			wantHost, wantBytes = host, raw
		}
		if got, err := in.normalizeHost(); err != nil || got != wantHost {
			t.Fatalf("host %q produced %q, %v", host, got, err)
		}
		if got, err := json.Marshal(in); err != nil || string(got) != wantBytes {
			t.Fatalf("host %q produced %s, %v", host, got, err)
		}
	}
	for _, in := range []inputs{{Arch: "amd64", HostOS: "darwin"}, {Arch: "arm64", HostOS: "other"}} {
		if _, err := in.normalizeHost(); err == nil {
			t.Fatalf("accepted %s/%s", in.HostOS, in.Arch)
		}
	}
}

func TestDarwinLauncherWithLinuxArmKernel(t *testing.T) {
	// Minimal file headers exercise format selection only.
	launcher := make([]byte, 32)
	binary.LittleEndian.PutUint32(launcher, macho.Magic64)
	binary.LittleEndian.PutUint32(launcher[4:], uint32(macho.CpuArm64))
	binary.LittleEndian.PutUint32(launcher[12:], uint32(macho.TypeExec))
	kernel := make([]byte, 60)
	copy(kernel[56:], "ARM\x64")
	check := func(host string, wantOK bool) {
		t.Helper()
		dir := t.TempDir()
		for name, data := range map[string][]byte{"kernel": kernel, "launcher": launcher} {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := checkBootFiles(dir, host, "arm64"); (err == nil) != wantOK {
			t.Fatalf("host %s, want success %t, got %v", host, wantOK, err)
		}
	}
	check("darwin", true)
	check("linux", false)
	kernel[56] = 0
	check("darwin", false)
	kernel[56] = 'A'
	binary.LittleEndian.PutUint32(launcher[4:], uint32(macho.CpuAmd64))
	check("darwin", false)
	binary.LittleEndian.PutUint32(launcher[4:], uint32(macho.CpuArm64))
	binary.LittleEndian.PutUint32(launcher[12:], uint32(macho.TypeDylib))
	check("darwin", false)
}

func TestRecipeIdentityAndPublication(t *testing.T) {
	encode := func(r recipe) string {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return digest(data)
	}
	base := recipe{Version: 1, Engine: "libkrun", Inputs: inputs{Arch: "arm64", Ubuntu: "root", Images: "images"}, Packages: []string{"bash:arm64=1"}, Init: "init", Controller: "controller"}
	for _, change := range []func(*recipe){
		func(r *recipe) { r.Inputs.Ubuntu += "2" },
		func(r *recipe) { r.Inputs.Images += "2" },
		func(r *recipe) { r.Inputs.Launcher += "2" },
		func(r *recipe) { r.Inputs.HostOS = "darwin" },
		func(r *recipe) { r.Packages = []string{"bash:arm64=2"} },
		func(r *recipe) { r.Init += "2" },
		func(r *recipe) { r.Controller += "2" },
		func(r *recipe) { r.AIRC.SHA256 += "2" },
		func(r *recipe) { r.NerdctlSHA256 += "2" },
	} {
		other := base
		change(&other)
		if encode(base) == encode(other) {
			t.Fatal("unchanged recipe")
		}
	}
	parent := t.TempDir()
	dir, err := os.MkdirTemp(parent, ".build-")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"kernel", "launcher", "rootfs.ext4"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := vmapi.LibkrunImage{
		Schema: vmapi.LibkrunImageVersion, Engine: base.Engine, Recipe: encode(base),
		HostOS: "linux", HostArch: "arm64", GuestArch: "arm64",
		GuestProtocol: vmwire.Protocol, DataDiskGrow: vmapi.LibkrunDataDiskGrowVersion,
		KernelSHA256: digest([]byte("kernel")), RootfsSHA256: digest([]byte("rootfs.ext4")),
		LauncherSHA256: digest([]byte("launcher")), InitSHA256: digest([]byte("init")),
	}
	dest, err := publish(dir, parent, m)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dest, "image.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got vmapi.LibkrunImage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got != m || got.ID() != filepath.Base(dest) {
		t.Fatal(got)
	}
	if err := got.Validate("linux", "arm64", vmwire.Protocol); err != nil {
		t.Fatal(err)
	}
}
