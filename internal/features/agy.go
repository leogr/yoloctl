package features

import (
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/nativerelease"
)

func agyInstallDockerfile(_ *npmInstaller) string {
	release, err := nativerelease.Lookup("antigravity")
	if err != nil {
		panic(err)
	}
	return release.Dockerfile(browserbridge.NativeReleaseInstallerDigest()) + `
RUN ln -sf /opt/yoloctl/box-programs/agy-launch /usr/local/bin/agy`
}
