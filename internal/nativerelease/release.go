// Package nativerelease describes managed native CLI distributions. The catalog
// contains data, not agent launch commands: maintenance never executes an agent.
package nativerelease

import (
	"encoding/json"
	"fmt"
)

const AgyBinary = "/home/sandbox/.local/share/yoloctl/agy/agy"

// Release identifies a reviewed distribution with an architecture-specific
// JSON manifest containing version, url and sha512. Custom profiles may select
// a distribution, but cannot supply an arbitrary maintenance command or URL.
type Release struct {
	ManifestBase string `json:"manifest_base"`
	ArtifactBase string `json:"artifact_base"`
	Member       string `json:"member"`
	Binary       string `json:"binary"`
}

func Lookup(name string) (Release, error) {
	switch name {
	case "antigravity":
		return Release{
			ManifestBase: "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_",
			ArtifactBase: "https://storage.googleapis.com/antigravity-public/antigravity-cli/",
			Member:       "antigravity", Binary: AgyBinary,
		}, nil
	default:
		return Release{}, fmt.Errorf("unknown native_release %q", name)
	}
}

func (r Release) ManifestURL(arch string) (string, error) {
	if arch != "amd64" && arch != "arm64" {
		return "", fmt.Errorf("native release does not support Linux architecture %q", arch)
	}
	return r.ManifestBase + arch + ".json", nil
}

func (r Release) MetadataPath() string { return r.Binary + ".json" }

const InstallerContextFile = "yoloctl-native-release-install"

const imageInstaller = "/usr/local/libexec/yoloctl/native-release-install"

// InstallArgs invokes the mounted program using only the reviewed distribution data.
func (r Release) InstallArgs(installer string) []string {
	body, _ := json.Marshal(r)
	return []string{installer, string(body)}
}

// Dockerfile includes the selected context file's digest in the recipe identity.
func (r Release) Dockerfile(digest string) string {
	argv, _ := json.Marshal(r.InstallArgs(imageInstaller))
	return fmt.Sprintf("# native release installer sha256: %s\nCOPY --chmod=0755 %s %s\nRUN %s\nRUN chown -R sandbox:sandbox /home/sandbox/.local\n",
		digest, InstallerContextFile, imageInstaller, argv)
}
