package lima

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/leogr/yoloctl/internal/aircrelease"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

// PrepareChatMedia verifies the archive on the host before VM replacement.
// A verified cache hit needs no network. Lima chooses the native architecture
// even if this command runs translated on an Apple Silicon Mac.
func PrepareChatMedia(ctx context.Context) error {
	arch, err := nativeChatArchitecture(ctx)
	if err != nil {
		return err
	}
	f, err := openChatArchive(ctx, arch)
	if err != nil {
		return err
	}
	return f.Close()
}

func nativeChatArchitecture(ctx context.Context) (string, error) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" {
		return runtime.GOARCH, nil
	}
	// hw.machine follows Rosetta's advertised architecture. This hardware
	// flag reports arm64 support on the actual Mac instead.
	raw, err := exec.CommandContext(ctx, "/usr/sbin/sysctl", "-n", "hw.optional.arm64").CombinedOutput()
	switch s := strings.TrimSpace(string(raw)); {
	case err == nil && s == "1":
		return "arm64", nil
	case err == nil && s == "0", strings.Contains(s, "unknown oid 'hw.optional.arm64'"):
		return "amd64", nil
	default:
		return "", fmt.Errorf("cannot determine native Lima chat architecture: %w", errors.Join(errors.New(s), err))
	}
}

// ProvisionChat completes a fresh Lima template's profile after the fixed
// guest companion is installed. A controller-only update of an existing guest
// never introduces a profile. Pending fresh provisioning can resume. The
// pending callback runs before the archive is fetched: a pending profile is
// that of a new VM whose first deployment has not finished.
func ProvisionChat(ctx context.Context, space string, pending func() error, notice io.Writer) error {
	cmd := ShellCommand(ctx, space, "sudo", vmwire.GuestBinary, vmwire.LimaChatCommand, "provision-state")
	flush := AttachDiagnosticStderr(ctx, cmd, notice)
	raw, err := cmd.Output()
	flush()
	if err != nil {
		return fmt.Errorf("read Lima chat provisioning state: %w", err)
	}
	switch state := strings.TrimSpace(string(raw)); state {
	case "absent", "installed":
		return nil
	case "pending-amd64", "pending-arm64":
		if err := pending(); err != nil {
			return err
		}
		f, err := openChatArchive(ctx, strings.TrimPrefix(state, "pending-"))
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		cmd := ShellCommand(ctx, space, "sudo", vmwire.GuestBinary, vmwire.LimaChatCommand, "provision")
		cmd.Stdin = f
		return RunWithDiagnosticOutput(ctx, cmd, notice)
	default:
		return errors.New("unrecognized Lima chat provisioning state")
	}
}

func openChatArchive(ctx context.Context, arch string) (*os.File, error) {
	asset, ok := aircrelease.Pinned().Assets[arch]
	if !ok {
		return nil, fmt.Errorf("no pinned Lima chat archive for %s", arch)
	}
	root, err := layout.CacheRoot()
	if err != nil {
		return nil, err
	}
	return cachedChatArchive(ctx, filepath.Join(root, "lima-chat"), asset)
}

func cachedChatArchive(ctx context.Context, dir string, asset aircrelease.Asset) (*os.File, error) {
	path := filepath.Join(dir, asset.SHA256+".tar.gz")
	if f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0); err == nil {
		err := verifyChatArchive(f, asset.SHA256)
		if err == nil {
			return f, nil
		}
		_ = f.Close()
		// The verified download below replaces a damaged copy.
		if !errors.Is(err, errChatArchiveDigest) {
			return nil, fmt.Errorf("invalid Lima chat cache entry %s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != "https" {
		return nil, errors.New("pinned Lima chat archive requires HTTPS")
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return errors.New("invalid redirect for pinned Lima chat archive")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch pinned Lima chat archive: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch pinned Lima chat archive: %s", resp.Status)
	}
	f, err := os.CreateTemp(dir, ".airc-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	publish := func() error {
		if _, err := io.Copy(f, resp.Body); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := verifyChatArchive(f, asset.SHA256); err != nil {
			return err
		}
		if err := f.Sync(); err != nil {
			return err
		}
		return os.Rename(f.Name(), path)
	}
	if err := publish(); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

var errChatArchiveDigest = errors.New("pinned Lima chat archive digest mismatch")

func verifyChatArchive(f *os.File, want string) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("cached Lima chat archive must be a regular file")
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return errChatArchiveDigest
	}
	_, err = f.Seek(0, io.SeekStart)
	return err
}
