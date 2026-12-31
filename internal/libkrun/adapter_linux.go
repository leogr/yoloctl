//go:build libkrun && (amd64 || arm64)

package libkrun

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"

	"github.com/leogr/yoloctl/internal/vmapi"
)

func (Driver) ResolveImage(ctx context.Context, source string) (string, error) {
	return ResolveImage(ctx, source)
}

// An older launcher cannot take this setting and its host cannot read it back.
func (d Driver) CheckSharedFileMemory(name, image string) error {
	dir, err := d.InstanceDir(name)
	if err != nil {
		return err
	}
	c, err := readConfig(dir)
	if err != nil {
		return err
	}
	if c.Image.Schema != ImageVersion || c.Spec.Image != image {
		return errors.New("incompatible recorded VM image. Nothing changed. Use the original build without --shared-file-memory")
	}
	return nil
}

// CheckRetainedImage verifies the saved selection before removing the old VM.
// Plain recreation neither installs media nor changes the selected ID.
func (Driver) CheckRetainedImage(ctx context.Context, dir string) error {
	files, err := openImage(ctx, dir, filepath.Base(dir))
	if err != nil {
		return err
	}
	return files.Close()
}

// FolderLimit is an interrupt ceiling for this Linux launcher, including
// catalogues. Actual device discovery can still fail below it.
func (Driver) FolderLimit() int {
	if runtime.GOARCH == "amd64" {
		return 12 // 18 lines, less four disks, vsock and random
	}
	return 56 // 64 routed lines, less those six, the console and RTC
}

// CheckBootFolders uses the same opener and order as the helper, with no VM.
func (Driver) CheckBootFolders(mounts []vmapi.Mount) error {
	files, err := openFolders(mounts)
	if err != nil {
		return err
	}
	closeFiles(files)
	return nil
}
