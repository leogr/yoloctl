package features

import (
	_ "embed"
	"fmt"
)

const PiRecipeExtension = "/usr/local/share/yoloctl/pi-recipe-observe.mjs"

//go:embed pi-recipe-observe.mjs
var piRecipeObserve []byte

//go:embed pi-airc-listener.mjs
var piAIRCListener []byte

// Pi's offline startup uses image-provided search tools instead of downloading
// them into the account. Upstream accepts Ubuntu's fdfind executable directly.
// Use the same npm install path as runtime maintenance; no native installer or
// launcher is necessary. Verified against Pi v1.0.3.
func piInstall(npm *npmInstaller) string {
	return piInstallWithListener(npm, piAIRCListener)
}

func piInstallWithListener(npm *npmInstaller, listener []byte) string {
	installObserver := fmt.Sprintf(`RUN install -d /usr/local/share/yoloctl
RUN base64 -d > %s <<'PI_RECIPE_OBSERVE'
%sPI_RECIPE_OBSERVE
RUN base64 -d > /usr/local/share/yoloctl/pi-airc-listener.mjs <<'PI_AIRC_LISTENER'
%sPI_AIRC_LISTENER
`, PiRecipeExtension, aircBase64Lines(piRecipeObserve), aircBase64Lines(listener))
	return joinDockerfileFragments(
		piNodeCheckDockerfile,
		aptInstallDockerfile("ripgrep fd-find"),
		npm.install("@earendil-works/pi-coding-agent", "latest"),
		agentObserveLinks(nil, []string{agentObserveHook, "/usr/local/libexec/yoloctl/agent-observe-pi"}, ""),
		installObserver,
	)
}

const piNodeCheckDockerfile = `RUN node -e 'const [major, minor] = process.versions.node.split(".").map(Number); if (major < 22 || (major === 22 && minor < 19)) { console.error("Pi requires Node >=22.19; rebuild the base image"); process.exit(1); }'
`
