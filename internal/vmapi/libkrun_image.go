//go:build libkrun

package vmapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	libkrunTrial               = true
	LibkrunImageVersion        = 2 // The launcher requires a shared file memory decision.
	LibkrunDataDiskGrowVersion = 1
)

// LibkrunImage is the image.json shared by the offline packager and host.
// Recipe identifies the assembly inputs. The launcher includes the engine,
// and rootfs.ext4 contains the verified init.
type LibkrunImage struct {
	Schema         int    `json:"schema"`
	Engine         string `json:"engine"`
	Recipe         string `json:"recipe"`
	HostOS         string `json:"host_os"`
	HostArch       string `json:"host_arch"`
	GuestArch      string `json:"guest_arch"`
	GuestProtocol  int    `json:"guest_protocol"`
	DataDiskGrow   int    `json:"data_disk_grow"`
	KernelSHA256   string `json:"kernel_sha256"`
	RootfsSHA256   string `json:"rootfs_sha256"`
	InitSHA256     string `json:"init_sha256"`
	LauncherSHA256 string `json:"launcher_sha256"`
}

// ID hashes the compact JSON representation in declaration order, without LF.
func (m LibkrunImage) ID() string {
	raw, _ := json.Marshal(m) // only strings and integers
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// Validate checks compatibility with a target, independent of today's recipe.
// An explicit selection keeps its own kernel, init and launcher.
func (m LibkrunImage) Validate(hostOS, hostArch string, guestProtocol int) error {
	if m.Schema != LibkrunImageVersion || m.Engine != "libkrun" ||
		m.GuestProtocol != guestProtocol || m.DataDiskGrow != LibkrunDataDiskGrowVersion {
		return errors.New("incompatible libkrun image, select a matching image with --vm-image")
	}
	supported := hostOS == "linux" && (hostArch == "amd64" || hostArch == "arm64") ||
		hostOS == "darwin" && hostArch == "arm64"
	if m.HostOS != hostOS || m.HostArch != hostArch || m.GuestArch != hostArch || !supported {
		return fmt.Errorf("use --vm-image DIR with the libkrun trial image for %s/%s and this build", hostOS, hostArch)
	}
	for _, field := range []struct{ name, sum string }{
		{"recipe", m.Recipe}, {"kernel", m.KernelSHA256}, {"rootfs.ext4", m.RootfsSHA256},
		{"init", m.InitSHA256}, {"launcher", m.LauncherSHA256},
	} {
		raw, err := hex.DecodeString(field.sum)
		if err != nil || len(raw) != sha256.Size || hex.EncodeToString(raw) != field.sum {
			return fmt.Errorf("invalid libkrun %s digest, select a verified image with --vm-image", field.name)
		}
	}
	return nil
}
