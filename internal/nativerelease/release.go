// Package nativerelease describes managed native CLI distributions. The catalog
// contains data, not agent launch commands: maintenance never executes an agent.
package nativerelease

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	AgyBinary       = "/home/sandbox/.local/share/yoloctl/agy/agy"
	AgyVersionLabel = "io.yoloctl.agent.agy-installed-version"
)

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

// imageInstaller is where the image build binds the context file, only for
// the RUN that installs; the image keeps no copy.
const imageInstaller = "/tmp/yoloctl-native-release-install"

// InstallArgs invokes the mounted program using only the reviewed distribution data.
func (r Release) InstallArgs(installer string) []string {
	body, _ := json.Marshal(r)
	return []string{installer, string(body)}
}

// Dockerfile runs the installer from the image build context. It is static
// text, so a feature can be shown and copied; the renderer adds the selected
// installer's digest (DigestLine) wherever a recipe names the context file.
func (r Release) Dockerfile() string {
	argv, _ := json.Marshal(r.InstallArgs(imageInstaller))
	return fmt.Sprintf("RUN --mount=type=bind,source=%s,target=%s,ro %s\nRUN chown -R sandbox:sandbox /home/sandbox/.local\n",
		InstallerContextFile, imageInstaller, argv)
}

// NeedsInstaller reports whether a Dockerfile names the installer's context
// file, whatever the feature that wrote it is called.
func NeedsInstaller(dockerfile string) bool {
	return strings.Contains(dockerfile, InstallerContextFile)
}

// DigestLine records the selected installer in a recipe, so its identity, and
// the composed image name hashed from it, change with the installer bytes.
func DigestLine(digest string) string {
	return "# native release installer sha256: " + digest + "\n"
}
