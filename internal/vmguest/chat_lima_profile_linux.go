//go:build linux && (amd64 || arm64)

package vmguest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/leogr/yoloctl/internal/aircrelease"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

var errLimaChatUnavailable = errors.New("the Lima guest has no supported chat service profile")

const limaChatArchiveLimit = 64 << 20 // limits unverified compressed input to the root provisioner

const limaChatLicense = "/usr/local/share/airc/LICENSE"

type limaChatReceipt struct {
	Version int    `json:"version"`
	Arch    string `json:"arch"`
	Asset   string `json:"asset_sha256"`
	Server  string `json:"aircd_sha256"`
	Client  string `json:"airc_sha256"`
}

func protectedLimaChatPath(path string, mode uint32) error {
	f, err := openChatProjection(path, mode&unix.S_IFMT == unix.S_IFDIR)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	if st.Uid != 0 || st.Gid != 0 || st.Mode != mode || mode&unix.S_IFMT == unix.S_IFREG && st.Size == 0 {
		return fmt.Errorf("invalid Lima chat profile path %s", path)
	}
	return nil
}

func LimaChatProvisionState() (string, error) {
	if err := protectedLimaChatPath(vmwire.LimaChatProvision, unix.S_IFREG|0o600); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "absent", nil
		}
		return "", err
	}
	if err := protectedLimaChatPath(vmwire.LimaChatReceipt, unix.S_IFREG|0o600); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "pending-" + runtime.GOARCH, nil
		}
		return "", err
	}
	return "installed", nil
}

func limaChatServiceAvailable() error {
	return verifyLimaChatProfile(true)
}

// Retirement verifies the installed profile, which can legitimately predate
// the controller after a controller-only update.
func verifyLimaChatProfile(currentPin bool) error {
	state, err := LimaChatProvisionState()
	if err != nil {
		return err
	}
	switch state {
	case "absent":
		return errLimaChatUnavailable
	case "installed":
	default:
		return errors.New("chat provisioning on Lima is incomplete. Finish explicit space start")
	}
	raw, err := safepath.ReadFile(filepath.Dir(vmwire.LimaChatReceipt), filepath.Base(vmwire.LimaChatReceipt), 4096)
	if err != nil {
		return err
	}
	receipt, err := parseLimaChatReceipt(raw)
	if err != nil {
		return err
	}
	for _, binary := range []struct{ path, digest string }{{vmwire.GuestAIRCServer, receipt.Server}, {vmwire.GuestAIRCClient, receipt.Client}} {
		if err := protectedLimaChatPath(binary.path, unix.S_IFREG|0o755); err != nil {
			return err
		}
		if err := verifyLimaChatFileDigest(binary.path, binary.digest); err != nil {
			return err
		}
	}
	if err := checkLimaChatPin(receipt, currentPin); err != nil {
		return err
	}
	return limaChatKernel()
}

func verifyLimaChatFileDigest(path, digest string) error {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != digest {
		return errors.New("installed Lima chat executable differs from its provisioning receipt")
	}
	return nil
}

func checkLimaChatPin(receipt limaChatReceipt, currentPin bool) error {
	if currentPin && receipt.Asset != aircrelease.Pinned().Assets[runtime.GOARCH].SHA256 {
		return fmt.Errorf("%w: installed AIRC pin differs from this build", errLimaChatUnavailable)
	}
	return nil
}

func parseLimaChatReceipt(raw []byte) (limaChatReceipt, error) {
	var receipt limaChatReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		return receipt, err
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(raw, canonical) || receipt.Version != 1 || receipt.Arch != runtime.GOARCH {
		return receipt, errors.New("invalid installed Lima chat profile receipt")
	}
	for _, digest := range []string{receipt.Asset, receipt.Server, receipt.Client} {
		decoded, err := hex.DecodeString(digest)
		if err != nil || len(decoded) != sha256.Size || digest != hex.EncodeToString(decoded) {
			return receipt, errors.New("invalid digest in the installed Lima chat profile receipt")
		}
	}
	return receipt, nil
}

// InstallLimaChatProfile runs only for a newly provisioned template without a
// published profile. It verifies the complete archive before installing files.
func InstallLimaChatProfile(input io.Reader) error {
	state, err := LimaChatProvisionState()
	if err != nil {
		return err
	}
	if state != "pending-"+runtime.GOARCH {
		return errors.New("installing the Lima chat profile requires a fresh pending provisioning marker")
	}
	marker, err := safepath.ReadFile(filepath.Dir(vmwire.LimaChatProvision), filepath.Base(vmwire.LimaChatProvision), 4096)
	if err != nil {
		return err
	}
	if string(marker) != aircrelease.Pinned().Revision+"\n" {
		return errors.New("the pending Lima chat profile belongs to another build")
	}
	archive, err := io.ReadAll(io.LimitReader(input, limaChatArchiveLimit+1))
	if err != nil {
		return err
	}
	pin := aircrelease.Pinned().Assets[runtime.GOARCH].SHA256
	if len(archive) > limaChatArchiveLimit || chatDigest(archive) != pin {
		return errors.New("the Lima chat archive differs from the guest architecture's pin")
	}
	entries, err := readLimaChatArchive(archive)
	if err != nil {
		return err
	}
	for _, dest := range []struct {
		name, path string
		mode       os.FileMode
	}{
		{"bin/aircd", vmwire.GuestAIRCServer, 0o755},
		{"bin/airc", vmwire.GuestAIRCClient, 0o755},
		{"LICENSE", limaChatLicense, 0o644},
	} {
		dir := filepath.Dir(dest.path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := protectedLimaChatPath(dir, unix.S_IFDIR|0o755); err != nil {
			return err
		}
		if err := atomicfile.Write(dest.path, entries[dest.name], dest.mode); err != nil {
			return err
		}
	}
	receipt := limaChatReceipt{Version: 1, Arch: runtime.GOARCH, Asset: pin,
		Server: chatDigest(entries["bin/aircd"]), Client: chatDigest(entries["bin/airc"])}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	return atomicfile.Create(vmwire.LimaChatReceipt, raw, 0o600)
}

func chatDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func readLimaChatArchive(raw []byte) (map[string][]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	t := tar.NewReader(gz)
	files := make(map[string][]byte, 3)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch h.Name {
		case "bin/aircd", "bin/airc", "LICENSE":
		default:
			continue
		}
		if files[h.Name] != nil || h.Typeflag != tar.TypeReg || h.Size <= 0 {
			return nil, fmt.Errorf("invalid pinned Lima chat archive entry %s", h.Name)
		}
		data, err := io.ReadAll(t)
		if err != nil {
			return nil, err
		}
		if h.Name != "LICENSE" {
			if err := verifyLimaChatELF(data); err != nil {
				return nil, fmt.Errorf("%s: %w", h.Name, err)
			}
		}
		files[h.Name] = data
	}
	if len(files) != 3 {
		return nil, errors.New("pinned Lima chat archive lacks an executable or its license")
	}
	return files, nil
}

func verifyLimaChatELF(data []byte) error {
	binary, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer func() { _ = binary.Close() }()
	want := elf.EM_X86_64
	if runtime.GOARCH == "arm64" {
		want = elf.EM_AARCH64
	}
	if binary.Machine != want || binary.Class != elf.ELFCLASS64 || binary.Data != elf.ELFDATA2LSB {
		return errors.New("the Lima chat executable has the wrong ELF architecture")
	}
	for _, program := range binary.Progs {
		if program.Type == elf.PT_INTERP {
			return errors.New("the Lima chat executable requires a dynamic interpreter")
		}
	}
	return nil
}
