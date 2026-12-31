//go:build linux && libkrun

package guest

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

// SeedImageIDs follows PID 1's media selection. The first boot loads the
// archive once, but its images remain references on every boot.
func SeedImageIDs(ctx context.Context) ([]string, error) {
	native := spaceenv.Current()
	if native == nil || native.ServiceManager != "microvm" {
		return nil, nil
	}
	return bootSeedImageIDs(ctx, native.Space, "/proc/cmdline", vmwire.OfflineImages)
}

func bootSeedImageIDs(ctx context.Context, space, cmdline, archive string) ([]string, error) {
	line, err := os.ReadFile(cmdline)
	if err != nil {
		return nil, err
	}
	ids, err := seedImageIDs(ctx, string(line), archive)
	if cause := ctx.Err(); cause != nil {
		return nil, cause
	}
	if err != nil {
		return nil, fmt.Errorf("%w. After saving any files kept only in the VM, run `yoloctl space recreate %s --vm-image DIR` on the host with DIR pointing to a different, verified VM image for this build.", err, space) //nolint:staticcheck // shown to the person as written
	}
	return ids, nil
}

func seedImageIDs(ctx context.Context, line, archive string) ([]string, error) {
	if !slices.Contains(strings.Fields(line), "yoloctl.virtiofs=1") {
		return nil, nil
	}
	f, err := os.OpenFile(archive, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	// The packager checks a plain single-platform nerdctl save. Index
	// regular entries by offset so tar can seek over the layer payloads
	// and the manifest can come after its configs.
	type entry struct{ offset, size int64 }
	files := make(map[string]entry)
	tr := tar.NewReader(f)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if _, exists := files[name]; exists {
			return nil, fmt.Errorf("duplicate archive entry %q", name)
		}
		offset, err := f.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, err
		}
		files[name] = entry{offset, h.Size}
	}
	m, ok := files["manifest.json"]
	if !ok {
		return nil, errors.New("missing offline image manifest")
	}
	raw, err := io.ReadAll(io.NewSectionReader(f, m.offset, m.size))
	if err != nil {
		return nil, err
	}
	var manifest []struct{ Config string }
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, err
	}
	if len(manifest) == 0 {
		return nil, errors.New("empty offline image manifest")
	}
	var ids []string
	for _, image := range manifest {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		config, ok := files[image.Config]
		if !ok || config.size == 0 {
			return nil, fmt.Errorf("missing offline image config %q", image.Config)
		}
		// Hash the original config bytes, never the tag or manifest digest.
		hash := sha256.New()
		if _, err := io.CopyN(hash, io.NewSectionReader(f, config.offset, config.size), config.size); err != nil {
			return nil, err
		}
		ids = append(ids, fmt.Sprintf("sha256:%x", hash.Sum(nil)))
	}
	return ids, nil
}
