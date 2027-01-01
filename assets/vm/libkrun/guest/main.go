//go:build libkrun

// Command yoloctl-libkrun-image prepares one explicit offline trial image.
// It does not install it or update the selected image of any space.
package main

import (
	"compress/gzip"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/aircrelease"
	"github.com/leogr/yoloctl/internal/guestbinary"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// Inputs from the separate, architecture-specific preparation jobs. These
// are receipts from those jobs, not checksums inferred from the files here.
type inputs struct {
	Arch     string `json:"arch"`
	Ubuntu   string `json:"ubuntu_sha256"`
	Kernel   string `json:"kernel_sha256"`
	Launcher string `json:"launcher_sha256"`
	Images   string `json:"box_images_sha256"`
	HostOS   string `json:"host_os,omitempty"`
}

// The Linux recipe predates host selection. Omit the field for both
// Linux spellings so the recipe in the root and its digest stay identical.
func (in *inputs) normalizeHost() (string, error) {
	switch in.HostOS {
	case "", "linux":
		in.HostOS = ""
		return "linux", nil
	case "darwin":
		if in.Arch == "arm64" {
			return "darwin", nil
		}
	}
	return "", errors.New("set host_os in inputs.json to linux, or to darwin for arm64")
}

// Same two nerdctl-full release pins as assets/lima/yoloctl.yaml.tmpl.
var nerdctl = map[string]string{
	"amd64": "b1469806059d46646877fe02981a943d41a35c99cf87d1fc18966ac893bcf9b1",
	"arm64": "e2636e401c24b35f5bd918bc233c5a018717c2531f72e4b323f8fe79ffae715e",
}

type recipe struct {
	Version                       int
	Engine                        string
	GuestProtocol                 int
	Inputs                        inputs
	Packages                      []string
	Init, Controller              string
	AIRC                          aircrelease.Asset
	NerdctlVersion, NerdctlSHA256 string
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: yoloctl-libkrun-image INPUT_DIR OUTPUT_PARENT")
		os.Exit(2)
	}
	self, err := os.Executable()
	if err == nil {
		var dir string
		dir, err = assemble(self, os.Args[1], os.Args[2])
		if err == nil {
			fmt.Println(dir)
			return
		}
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Pair the PID 1 bytes placed in the root with the controller that B puts
// on the boot disk. A native packager must never stand in for that binary.
func companions(self, arch string) ([]byte, string, string, error) {
	init, err := guestbinary.ResolveInitFor(self, arch)
	if err != nil {
		return nil, "", "", err
	}
	b, err := os.ReadFile(init.Path)
	if err != nil {
		return nil, "", "", err
	}
	if digest(b) != init.Sum {
		return nil, "", "", errors.New("VM init changed while building the image")
	}
	expected := guestbinary.AMD64SHA256
	if arch == "arm64" {
		expected = guestbinary.ARM64SHA256
	}
	if expected == "" {
		return nil, "", "", fmt.Errorf("no linked Linux/%s controller, run make build-libkrun", arch)
	}
	controller, err := guestbinary.Resolve(self, arch)
	if err != nil || controller.Sum != expected || controller.Dynamic {
		return nil, "", "", fmt.Errorf("missing matching Linux/%s controller, run make build-libkrun", arch)
	}
	return b, init.Sum, expected, nil
}

func assemble(self, source, parent string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(source, "inputs.json"))
	if err != nil {
		return "", err
	}
	var in inputs
	if err = json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	hostOS, err := in.normalizeHost()
	if err != nil {
		return "", err
	}
	init, initSum, controller, err := companions(self, in.Arch)
	if err != nil {
		return "", err
	}
	r := recipe{Version: 1, Engine: "libkrun", GuestProtocol: vmwire.Protocol, Inputs: in, Init: initSum, Controller: controller,
		AIRC: aircrelease.Pinned().Assets[in.Arch], NerdctlVersion: "2.4.5", NerdctlSHA256: nerdctl[in.Arch]}
	temp, err := os.MkdirTemp(parent, ".guest-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	out := filepath.Join(temp, "media")
	if err = os.Mkdir(out, 0700); err != nil {
		return "", err
	}
	// Snapshot the checked inputs privately. Nothing in the input directory
	// can change between verification and use in the filesystem writer.
	for _, file := range []struct{ name, sum string }{
		{"kernel", in.Kernel}, {"launcher", in.Launcher}, {"ubuntu.tar", in.Ubuntu},
		{"nerdctl.tgz", r.NerdctlSHA256}, {"airc.tgz", r.AIRC.SHA256}, {"box-images.tar", in.Images},
	} {
		dir, mode := temp, os.FileMode(0600)
		switch file.name {
		case "kernel":
			dir = out
		case "launcher":
			dir, mode = out, 0500
		}
		if err := checkedCopy(source, dir, file.name, file.sum, mode); err != nil {
			return "", fmt.Errorf("check %s: %w", file.name, err)
		}
	}
	if err = checkBootFiles(out, hostOS, in.Arch); err != nil {
		return "", err
	}
	images := filepath.Join(temp, "box-images.tar")
	if err = checkImages(images, in.Arch); err != nil {
		return "", fmt.Errorf("box-images.tar: %w", err)
	}
	tree := guestTree{}
	for _, name := range []string{"ubuntu.tar", "nerdctl.tgz", "airc.tgz"} {
		src := filepath.Join(temp, name)
		if name != "ubuntu.tar" {
			if err := unpack(src); err != nil {
				return "", err
			}
			src += ".tar"
		}
		if err := tree.addArchive(name, src); err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
	}
	r.Packages, err = tree.packages(in.Arch)
	if err != nil {
		return "", err
	}
	record, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	if err = tree.configure(init, record, images); err != nil {
		return "", err
	}
	root := filepath.Join(out, "rootfs.ext4")
	if err = tree.writeRoot(root); err != nil {
		return "", err
	}
	sum, err := guestbinary.SHA256File(root)
	if err != nil {
		return "", err
	}
	m := vmapi.LibkrunImage{
		Schema: vmapi.LibkrunImageVersion, Engine: r.Engine, Recipe: digest(record),
		HostOS: hostOS, HostArch: in.Arch, GuestArch: in.Arch,
		GuestProtocol: r.GuestProtocol, DataDiskGrow: vmapi.LibkrunDataDiskGrowVersion,
		KernelSHA256: in.Kernel, LauncherSHA256: in.Launcher,
		RootfsSHA256: sum, InitSHA256: r.Init,
	}
	if err = m.Validate(hostOS, in.Arch, vmwire.Protocol); err != nil {
		return "", err
	}
	return publish(out, parent, m)
}

func checkedCopy(src, dir, name, want string, mode os.FileMode) error {
	in, err := os.Open(filepath.Join(src, name))
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
		return err
	}
	if n == 0 || hex.EncodeToString(h.Sum(nil)) != want {
		return errors.New("empty input or wrong SHA-256, supply the matching file and receipt")
	}
	return nil
}

func checkBootFiles(dir, hostOS, arch string) error {
	machine := elf.EM_X86_64
	if arch == "arm64" {
		machine = elf.EM_AARCH64
	}
	launcher := filepath.Join(dir, "launcher")
	if hostOS == "darwin" {
		// link-mac.sh verifies the signature before issuing the digest
		// that checkedCopy matched. Here we check the executable format.
		f, err := macho.Open(launcher)
		if err != nil {
			return fmt.Errorf("supply the signed Mac launcher: %w", err)
		}
		defer func() { _ = f.Close() }()
		if f.Magic != macho.Magic64 || f.ByteOrder != binary.LittleEndian || f.Cpu != macho.CpuArm64 || f.Type != macho.TypeExec {
			return errors.New("supply the signed arm64 Mach-O executable from link-mac.sh")
		}
	} else if _, err := guestbinary.LinuxExecutable(launcher, machine, true); err != nil {
		return fmt.Errorf("launcher: %w", err)
	}
	kernel := filepath.Join(dir, "kernel")
	if arch == "amd64" {
		_, err := guestbinary.LinuxExecutable(kernel, machine, false)
		return err
	}
	f, err := os.Open(kernel)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var magic [4]byte
	if _, err = f.ReadAt(magic[:], 56); err != nil || string(magic[:]) != "ARM\x64" {
		return errors.New("expected a Linux arm64 Image")
	}
	return nil
}

func unpack(src string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	defer func() { _ = gz.Close() }()
	out, err := os.OpenFile(src+".tar", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, gz)
	return errors.Join(err, out.Close())
}

func publish(dir, parent string, m vmapi.LibkrunImage) (string, error) {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(filepath.Join(dir, "image.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(append(raw, '\n'))
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return "", err
	}
	if err = syncDir(dir); err != nil {
		return "", err
	}
	dest := filepath.Join(parent, m.ID())
	if err = os.Rename(dir, dest); err != nil {
		return "", err
	}
	return dest, syncDir(parent)
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
