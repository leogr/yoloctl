package features

import (
	"fmt"
	"path"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/sandbox"
)

// Codex checks for bwrap on PATH at startup, even when the managed profile
// delegates confinement to OpenShell. Install the distro package in the image
// to make the helper available without enabling a nested sandbox.
func codexInstall(npm *npmInstaller) string {
	return joinDockerfileFragments(aptInstallDockerfile("bubblewrap"), npm.install(agentnpm.CodexPackage, "latest"))
}

// Keep the image's original system requirements active unless the controller
// has published a complete projection before creating this container.
func codexRequirementsDockerfile() string {
	shim := sandbox.EntrypointShimPath
	projected := path.Join(layout.BoxDataGuestRoot, agentnpm.CodexDataFolder, agentnpm.CodexRequirementsFile)
	return fmt.Sprintf(`RUN <<'YOLOCTL_CODEX_SETUP'
#!/bin/sh
set -eu
install -d -m 0755 /etc/codex
if [ ! -e %[1]s.base ]; then
    mv -- %[1]s %[1]s.base
fi
cat >%[1]s <<'YOLOCTL_CODEX_ENTRYPOINT'
#!/bin/sh
set -eu
if [ "${%[2]s:-}" = 1 ]; then
    ln -sfn -- %[3]s %[4]s
fi
exec %[1]s.base "$@"
YOLOCTL_CODEX_ENTRYPOINT
chmod 0755 %[1]s
YOLOCTL_CODEX_SETUP
LABEL %[5]s=1
`, shim, agentnpm.CodexRequirementsEnv, projected, agentnpm.CodexRequirementsPath, agentnpm.CodexRequirementsLabel)
}

// The maintenance user runs the just-installed program with disposable state.
// Native defaults still work if this version cannot export a catalog.
func codexCatalogDockerfile() string {
	return fmt.Sprintf(`RUN --network=none set -eu; \
    state="$(mktemp -d %[1]s/codex-models.XXXXXX)"; \
    trap 'rm -r -- "$state"' EXIT; \
    mkdir -p -- %[2]s/share/yoloctl; \
    rm -f -- %[3]s %[4]s; \
    if cp -- %[5]s "$state/package.json" && \
        HOME="$state" CODEX_HOME="$state" %[2]s/bin/codex debug models --bundled </dev/null >"$state/models.json"; then \
        mv -- "$state/package.json" %[4]s; \
        mv -- "$state/models.json" %[3]s; \
    else \
        echo "yoloctl: bundled Codex model catalog unavailable" >&2; \
    fi
LABEL %[6]s=1
`, agentnpm.Home, agentnpm.Prefix, agentnpm.CodexArtifact, agentnpm.CodexCaptureManifest,
		agentnpm.PackageJSON(agentnpm.CodexPackage), agentnpm.CodexCatalogLabel)
}
