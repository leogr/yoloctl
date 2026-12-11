package features

import "github.com/leogr/yoloctl/internal/nativerelease"

func agyInstallDockerfile() string {
	release, err := nativerelease.Lookup("antigravity")
	if err != nil {
		panic(err)
	}
	return release.Dockerfile() + `
RUN ln -sf /opt/yoloctl/box-programs/agy-launch /usr/local/bin/agy
LABEL ` + nativerelease.AgyVersionLabel + `=1`
}
