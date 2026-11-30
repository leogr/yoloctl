//go:build linux && amd64

package firecracker

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/leogr/yoloctl/internal/aircrelease"
	"github.com/leogr/yoloctl/internal/vmwire"
)

const aircImageArchive = "airc-linux-amd64.tgz"

func aircImagePin() imagePin {
	asset := aircrelease.Pinned().Assets["amd64"]
	return imagePin{URL: asset.URL, SHA256: asset.SHA256}
}

func (t imageTree) installAIRC(ctx context.Context, archive, stage string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer func() { _ = gz.Close() }()

	const license = "usr/local/share/airc/LICENSE"
	dest := map[string]string{
		"bin/aircd": strings.TrimPrefix(vmwire.GuestAIRCServer, "/"),
		"bin/airc":  strings.TrimPrefix(vmwire.GuestAIRCClient, "/"),
		"LICENSE":   license,
	}
	selected := imageTree{}
	duplicate := ""
	if err := selected.tar(ctx, gz, stage, func(name string) string {
		if _, exists := selected[dest[name]]; exists {
			duplicate = name
		}
		return dest[name]
	}); err != nil {
		return err
	}
	if duplicate != "" {
		return fmt.Errorf("duplicate pinned AIRC entry %s", duplicate)
	}
	for name, target := range dest {
		entry, ok := selected[target]
		if !ok || entry.header.Typeflag != tar.TypeReg || entry.header.Size == 0 {
			return fmt.Errorf("missing or invalid pinned AIRC entry %s", name)
		}
		entry.header.Mode = 0o755
		if target == license {
			entry.header.Mode = 0o644
		}
		selected[target] = entry
	}
	for target, entry := range selected {
		t.directory(path.Dir(path.Dir(target)))
		t.directory(path.Dir(target))
		t[target] = entry
	}
	return nil
}
