//go:build libkrun && ((linux && (amd64 || arm64)) || (darwin && arm64))

package libkrun

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"

	"github.com/leogr/yoloctl/internal/vmapi"
)

// CheckRetainedImage verifies the saved selection before removing the old VM.
// Plain recreation neither installs media nor changes the selected ID.
func (Driver) CheckRetainedImage(ctx context.Context, dir string) error {
	files, err := openImage(ctx, dir, filepath.Base(dir))
	if err != nil {
		return err
	}
	return files.Close()
}

// FolderLimit includes the read-only catalogues. It rejects impossible
// device counts before save. Discovery can still fail below this ceiling.
func (Driver) FolderLimit() int {
	return folderLimit(runtime.GOOS, runtime.GOARCH)
}

func folderLimit(goos, arch string) int {
	if goos == "darwin" {
		// libkrun 2.0.0 HVF allocates lines 32 through 159 inclusive.
		// Four disks, vsock, console, RNG and the automatic RTC use eight.
		return (159 - 32 + 1) - 8
	}
	if arch == "amd64" {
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
