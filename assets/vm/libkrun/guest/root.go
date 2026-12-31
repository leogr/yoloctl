//go:build libkrun

package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	backendfile "github.com/diskfs/go-diskfs/backend/file"
	"github.com/diskfs/go-diskfs/filesystem/ext4"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// Archive paths are names in the guest only. Entries refer to ranges of
// the private tar snapshots, so even large image archives need no RAM copy.
type entry struct {
	mode         fs.FileMode
	link, file   string
	offset, size int64
	data         []byte
}
type guestTree map[string]entry

func (t guestTree) read(name string) ([]byte, error) {
	e, ok := t[name]
	if !ok {
		return nil, fmt.Errorf("archive lacks %s", name)
	}
	var b bytes.Buffer
	if err := e.copyTo(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (e entry) copyTo(w io.Writer) error {
	if !e.mode.IsRegular() {
		return errors.New("expected a regular file")
	}
	if e.file == "" {
		_, err := w.Write(e.data)
		return err
	}
	f, err := os.Open(e.file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = io.CopyN(w, io.NewSectionReader(f, e.offset, e.size), e.size)
	return err
}

func (t guestTree) addArchive(archive, filename string) error {
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if name == "." || name == "" {
			continue
		}
		if !fs.ValidPath(name) {
			return fmt.Errorf("invalid guest path %q", h.Name)
		}
		for key := range h.PAXRecords {
			if strings.HasPrefix(key, "GNU.sparse.") {
				return fmt.Errorf("supply %s in a non-sparse tar", name)
			}
		}
		switch archive {
		case "box-images.tar":
			if h.Typeflag != tar.TypeReg {
				continue
			}
		case "ubuntu.tar":
			// The local root is an unbooted, merged-/usr Ubuntu installation.
			// These are populated from this boot or from the pinned archives.
			first, _, _ := strings.Cut(name, "/")
			if slices.Contains([]string{"dev", "proc", "sys", "run", "tmp", "mnt"}, first) ||
				name == "etc/machine-id" || name == "etc/resolv.conf" || name == "etc/hosts" ||
				strings.HasPrefix(name, "etc/ssh/ssh_host_") || strings.HasPrefix(name, "root/.ssh/") {
				continue
			}
		case "airc.tgz":
			switch name {
			case "bin/aircd":
				name = strings.TrimPrefix(vmwire.GuestAIRCServer, "/")
			case "bin/airc":
				name = strings.TrimPrefix(vmwire.GuestAIRCClient, "/")
			case "LICENSE":
				name = "usr/local/share/airc/LICENSE"
			default:
				continue
			}
			if h.Typeflag != tar.TypeReg || h.Size == 0 {
				return fmt.Errorf("invalid AIRC entry %s", name)
			}
			h.Mode = 0755
			if name == "usr/local/share/airc/LICENSE" {
				h.Mode = 0644
			}
		case "nerdctl.tgz":
			switch {
			case name == "bin/buildg":
				continue
			case path.Dir(name) == "bin":
				name = "usr/local/" + name
			case path.Dir(name) == "libexec/cni":
				name = "opt/cni/bin/" + path.Base(name)
			default:
				continue
			}
		default:
			return fmt.Errorf("unknown archive %s", archive)
		}
		if _, ok := t[name]; ok {
			return fmt.Errorf("duplicate guest path %s", name)
		}
		pos, err := f.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		e := entry{mode: h.FileInfo().Mode(), offset: pos, size: h.Size, file: filename}
		switch h.Typeflag {
		case tar.TypeReg, tar.TypeDir:
		case tar.TypeSymlink:
			e.link = h.Linkname
		case tar.TypeLink:
			// The supplied tar must store the regular file before its links.
			original, ok := t[strings.TrimPrefix(h.Linkname, "./")]
			if !ok || !original.mode.IsRegular() {
				return fmt.Errorf("unresolved hard link %s", name)
			}
			e = original
		default:
			return fmt.Errorf("unsupported guest entry %s", name)
		}
		t[name] = e
	}
}

// A single-platform nerdctl save includes a Docker manifest and the image
// configurations. Check those before publishing, without reading layer data.
func checkImages(archive, arch string) error {
	index := guestTree{}
	if err := index.addArchive("box-images.tar", archive); err != nil {
		return err
	}
	raw, err := index.read("manifest.json")
	if err != nil {
		return err
	}
	var manifest []struct {
		Config   string
		RepoTags []string
		Layers   []string
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return err
	}
	if len(manifest) == 0 {
		return errors.New("empty image manifest")
	}
	for _, image := range manifest {
		if len(image.RepoTags) == 0 || image.RepoTags[0] == "" {
			return errors.New("save offline images by tag")
		}
		raw, err := index.read(image.Config)
		if err != nil {
			return err
		}
		var config struct{ OS, Architecture string }
		if err := json.Unmarshal(raw, &config); err != nil {
			return err
		}
		if config.OS != "linux" || config.Architecture != arch {
			return fmt.Errorf("save %s for linux/%s", image.RepoTags[0], arch)
		}
		for _, layer := range image.Layers {
			if _, ok := index[layer]; !ok {
				return fmt.Errorf("missing layer %s", layer)
			}
		}
	}
	return nil
}

const requiredPackages = "base-files bash ca-certificates curl e2fsprogs iproute2 iptables nftables openssh-client openssh-server socat sudo util-linux"

// Record the installed versions from the verified root itself. Do not
// substitute the builder's architecture or its own package list.
func (t guestTree) packages(arch string) ([]string, error) {
	release, err := t.read("usr/lib/os-release")
	if err != nil {
		return nil, err
	}
	var id, versionID string
	for _, line := range strings.Split(string(release), "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "ID":
			id = strings.Trim(value, "\"")
		case "VERSION_ID":
			versionID = strings.Trim(value, "\"")
		}
	}
	if id != "ubuntu" || versionID != "24.04" {
		return nil, errors.New("supply an Ubuntu 24.04 root")
	}
	status, err := t.read("var/lib/dpkg/status")
	if err != nil {
		return nil, err
	}
	var packages []string
	installed := map[string]bool{}
	for _, para := range strings.Split(string(status), "\n\n") {
		fields := map[string]string{}
		for _, line := range strings.Split(para, "\n") {
			if key, value, ok := strings.Cut(line, ": "); ok {
				fields[key] = value
			}
		}
		if !strings.HasSuffix(fields["Status"], " ok installed") {
			continue
		}
		name, version, a := fields["Package"], fields["Version"], fields["Architecture"]
		if name == "" || version == "" || (a != "all" && a != arch) {
			return nil, fmt.Errorf("unexpected package %s:%s for %s", name, a, arch)
		}
		installed[name] = true
		packages = append(packages, name+":"+a+"="+version)
	}
	for _, p := range strings.Fields(requiredPackages) {
		if !installed[p] {
			return nil, fmt.Errorf("supply an Ubuntu root with %s installed", p)
		}
	}
	slices.Sort(packages)
	return packages, nil
}

func (t guestTree) configure(init, record []byte, images string) error {
	for _, name := range []string{"bin", "sbin", "lib"} {
		if t[name].link != "usr/"+name {
			return fmt.Errorf("expected merged /usr link %s", name)
		}
	}
	for _, name := range strings.Fields("dev proc sys run tmp mnt var opt/yoloctl etc/yoloctl etc/openshell-tls etc/ssh etc/sudoers.d etc/containerd etc/cni/net.d opt/cni/bin usr/local/bin home/yolo") {
		if _, ok := t[name]; !ok {
			t[name] = entry{mode: fs.ModeDir | 0755}
		}
	}
	required := []string{
		"etc/passwd", "etc/group", "etc/shadow", "etc/ssl/certs/ca-certificates.crt",
		"usr/sbin/sshd", "usr/bin/sudo", "usr/sbin/e2fsck", "usr/sbin/resize2fs",
		"usr/local/bin/containerd", "usr/local/bin/nerdctl", "usr/local/bin/buildkitd",
		"usr/local/bin/buildctl", "usr/local/bin/runc", "opt/cni/bin/bridge",
		"usr/local/share/airc/LICENSE", strings.TrimPrefix(vmwire.GuestAIRCServer, "/"),
		strings.TrimPrefix(vmwire.GuestAIRCClient, "/"),
	}
	for _, name := range required {
		if e, ok := t[name]; !ok || !e.mode.IsRegular() || e.size == 0 {
			return fmt.Errorf("missing required file %s in guest inputs", name)
		}
	}
	sudo := t["usr/bin/sudo"]
	sudo.mode = 0755 | fs.ModeSetuid
	t["usr/bin/sudo"] = sudo
	t["usr/sbin/yoloctl-init"] = entry{mode: 0755, data: init}
	t["etc/containerd/config.toml"] = entry{mode: 0644, data: []byte(containerdConfig)}
	t["etc/ssh/sshd_microvm_config"] = entry{mode: 0644, data: []byte(sshConfig)}
	t["usr/local/share/yoloctl/guest-recipe.json"] = entry{mode: 0644, data: record}
	info, err := os.Stat(images)
	if err != nil {
		return err
	}
	t[strings.TrimPrefix(vmwire.OfflineImages, "/")] = entry{mode: 0600, file: images, size: info.Size()}
	return nil
}

const containerdConfig = `version = 2
root = "/var/lib/containerd"
state = "/run/containerd"
disabled_plugins = ["io.containerd.grpc.v1.cri", "io.containerd.cri.v1.runtime", "io.containerd.cri.v1.images"]
`

const sshConfig = `Port 2222
ListenAddress 127.0.0.1
HostKey /run/ssh/host_ed25519
AuthorizedKeysFile /run/ssh/authorized_keys
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin no
AllowUsers yolo
UsePAM no
StrictModes yes
PidFile /run/ssh/sshd.pid
Subsystem sftp internal-sftp
`

func (t guestTree) writeRoot(dest string) error {
	// Include explicit parents and refuse a file or link as an ancestor.
	// Paths inside the guest must never be resolved on the build computer.
	var payload int64
	for name, e := range t {
		payload += e.size + int64(len(e.data))
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if d, ok := t[parent]; !ok {
				t[parent] = entry{mode: fs.ModeDir | 0755}
			} else if !d.mode.IsDir() {
				return fmt.Errorf("expected directory at %s", parent)
			}
		}
	}
	// The offline archive stays on the read-only disk, outside containerd.
	// Leave room for inode tables, metadata and partial blocks per file.
	const gib = 1 << 30
	size := (payload/gib + 2) * gib
	return t.writeExt4(dest, size)
}

func (t guestTree) writeExt4(dest string, size int64) error {
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err = f.Truncate(size); err != nil {
		return err
	}
	disk, err := ext4.Create(backendfile.New(f, false), size, 0, 512, &ext4.Params{
		SectorsPerBlock: 8, InodeRatio: 16384,
		Features: []ext4.FeatureOpt{ext4.WithFeatureReservedGDTBlocksForExpansion(false), ext4.WithFeatureHasJournal(false)},
	})
	if err != nil {
		return err
	}
	writeEntry := func(name string, e entry) error {
		switch {
		case e.mode.IsDir():
			if err := disk.Mkdir(name); err != nil {
				return err
			}
		case e.mode&fs.ModeSymlink != 0:
			return disk.Symlink(e.link, name)
		default:
			w, err := disk.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR)
			if err != nil {
				return err
			}
			if err = errors.Join(e.copyTo(w), w.Close()); err != nil {
				return err
			}
		}
		if err := disk.Chmod(name, e.mode); err != nil {
			return err
		}
		return disk.Chown(name, 0, 0)
	}
	for _, name := range slices.Sorted(maps.Keys(t)) {
		if err = writeEntry(name, t[name]); err != nil {
			return fmt.Errorf("write guest %s: %w", name, err)
		}
	}
	return errors.Join(disk.Close(), f.Sync())
}
