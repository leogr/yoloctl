// Package chatdownload writes an explicitly selected chat artifact on the host.
package chatdownload

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/leogr/yoloctl/internal/chatstream"
)

var ErrContents = errors.New("its contents do not match what was posted")

// Directory resolves the host's Downloads directory. The downloaded file's
// metadata supplies neither a path nor any part of the directory choice.
func Directory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Downloads")
	if runtime.GOOS == "linux" {
		if chosen := linuxDownloads(home); chosen != "" {
			dir = chosen
		}
	}
	return filepath.Join(dir, "yoloctl"), nil
}

func linuxDownloads(home string) string {
	if dir := absoluteDownloadPath(os.Getenv("XDG_DOWNLOAD_DIR")); dir != "" {
		return dir
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(config, "user-dirs.dirs"))
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), `XDG_DOWNLOAD_DIR="`); ok {
			if value, ok := strings.CutSuffix(value, `"`); ok {
				return downloadPath(value, home)
			}
		}
	}
	return ""
}

// user-dirs.dirs stores a double-quoted shell path. Decode its escapes
// without evaluating shell syntax or expanding variables other than the
// leading $HOME supplied by the file format.
var downloadDirUnescape = strings.NewReplacer(`\\`, `\`, `\$`, "$", "\\`", "`", `\"`, `"`)

func downloadPath(value, home string) string {
	if suffix, ok := strings.CutPrefix(value, "$HOME/"); ok {
		return filepath.Join(home, downloadDirUnescape.Replace(suffix))
	}
	if value == "$HOME" {
		return home
	}
	return absoluteDownloadPath(downloadDirUnescape.Replace(value))
}

func absoluteDownloadPath(value string) string {
	if !filepath.IsAbs(value) {
		return ""
	}
	return filepath.Clean(value)
}

// Save streams into an owner-only sibling, verifies the complete read and
// publishes with an exclusive hard link. A competing writer cannot replace
// any existing name, including a symlink.
func Save(ctx context.Context, dir, name string, size int64, digest string, fetch func(io.Writer) error) (string, error) {
	if !chatstream.ValidArtifactName(name) || size < 0 || !chatstream.ValidArtifactHash(digest) {
		return "", errors.New("invalid posted file metadata")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	staged := ".download-" + rand.Text()
	file, err := root.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Remove(staged) }()
	defer func() { _ = file.Close() }()
	if err := file.Chmod(0o600); err != nil {
		return "", err
	}
	hash := sha256.New()
	writer := &checkedWriter{out: io.MultiWriter(file, hash), remaining: size}
	if err := fetch(writer); err != nil {
		return "", err
	}
	if writer.remaining != 0 || writer.overflow || hex.EncodeToString(hash.Sum(nil)) != digest {
		return "", ErrContents
	}
	if err := quarantine(file); err != nil {
		return "", fmt.Errorf("cannot mark the download for macOS: %w", err)
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return publish(ctx, root, staged, name)
}

type checkedWriter struct {
	out       io.Writer
	remaining int64
	overflow  bool
}

func (w *checkedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		w.overflow = true
		return 0, ErrContents
	}
	n, err := w.out.Write(p)
	w.remaining -= int64(n)
	return n, err
}

func publish(ctx context.Context, root *os.Root, staged, name string) (string, error) {
	name = strings.TrimLeft(name, ".-")
	if name == "" {
		name = "file"
	}
	ext := filepath.Ext(name)
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		target := name
		if n > 1 {
			target = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext)
		}
		err := root.Link(staged, target)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return filepath.Join(root.Name(), target), nil
	}
}
