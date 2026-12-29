package agentboximage

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/imagename"
	"github.com/leogr/yoloctl/internal/ocifeature"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// ComposedImageRepo is the repository every on-demand feature-composed image is
// tagged under. Cleanup checks both this namespace and the inspected provenance label.
const ComposedImageRepo = imagename.Composed

// builderVersion salts the composed-image content hash. Bump it whenever the
// composition wiring or GenerateDockerfile/InstallPlan output changes in a way
// that should invalidate every previously-built composed image globally. A unit
// test asserts it participates in the hash.
const builderVersion = "4"

const preparedBaseStage = "yoloctl-prepared-base"

// ComposedImageRef returns the content-addressed runtime image ref for
// composing `candidates` (the features to install) onto `base`, the generated
// Dockerfile, and whether any candidate actually installs something.
//
// When hasInstall is false the caller should run `base` as-is — there is
// nothing to compose, so no image is built and the returned ref is empty.
//
// The ref is `localhost/yoloctl/agentbox-composed:<12 hex>` where the hash covers the
// builderVersion, the base ref, and the generated Dockerfile, including the
// space owner's UID/GID. The controller's root identity is never used. Policy-
// only features render no fragment, so they do not change the ref. Resolution
// is offline and deterministic within the space's immutable execution context,
// so ResolvedImage (drift) and PrepareComposed (build) agree.
func ComposedImageRef(base string, candidates []string, plans ...ocifeature.Plan) (ref, dockerfile string, hasInstall bool, err error) {
	uid, gid := spaceenv.Identity()
	return composedImageRef(base, candidates, uid, gid, plans...)
}

func composedImageRef(base string, candidates []string, uid, gid int, plans ...ocifeature.Plan) (ref, dockerfile string, hasInstall bool, err error) {
	// Resolve against a prepared base stage so the small identity change runs
	// before feature installers populate the sandbox home. Keep this wiring out
	// of feature definitions, including user-provided Dockerfile fragments.
	dockerfile, installing, hasInstall, err := features.InstallPlan(preparedBaseStage, candidates, plans...)
	if err != nil {
		return "", "", false, err
	}
	if !hasInstall {
		return "", dockerfile, false, nil
	}
	if base == "" {
		return "", "", false, fmt.Errorf("base image is required")
	}
	if len(installing) == 1 && features.IsAgentStateParentsRuntime(installing[0]) {
		// This base used to run directly. Keep its existing files and identity
		// setup as-is, and assign only the new parents to the launch UID/GID.
		setup, err := features.OwnedAgentStateParentsDockerfile(installing[0], uid, gid)
		if err != nil {
			return "", "", false, err
		}
		dockerfile = fmt.Sprintf("FROM %s\nARG %s\n%s\n", base, imageRefreshArg, setup)
	} else {
		dockerfile = fmt.Sprintf("FROM %s AS %s\nARG %s\n", base, preparedBaseStage, imageRefreshArg) + composedIdentitySetup(uid, gid) + "\n" + dockerfile
		// Custom installers can still write root-owned home files. Repair only
		// mismatches, without copying up correctly-owned npm/native package trees.
		dockerfile += fmt.Sprintf("\nRUN find /home/sandbox -xdev \\( ! -user sandbox -o ! -group sandbox \\) -exec chown -h sandbox:sandbox {} + \\\n"+
			"    && YOLOCTL_HOST_UID=%d YOLOCTL_HOST_GID=%d /usr/local/bin/yoloctl-entrypoint /bin/true\n", uid, gid)
	}
	sum := sha256.Sum256([]byte(builderVersion + "\x00" + base + "\x00" + dockerfile))
	return ComposedImageRepo + ":" + hex.EncodeToString(sum[:])[:12], dockerfile, true, nil
}

// Prepare identity before feature installs so their ownership uses the final
// UID/GID, rather than copying a populated home into another layer to remap it.
// No account or workdir mounts are present here. The entrypoint remains the
// runtime fallback for images built for a different identity, and bases used
// without install features. Its root-group/collision checks apply here too.
func composedIdentitySetup(uid, gid int) string {
	// A custom base can acquire the sandbox identity/entrypoint from a feature.
	// Preserve that path: prepare early when available, and verify again after
	// installation in the final ownership layer.
	return fmt.Sprintf("RUN if [ -x /usr/local/bin/yoloctl-entrypoint ] && id -u sandbox >/dev/null 2>&1 && getent group sandbox >/dev/null; then \\\n"+
		"    YOLOCTL_HOST_UID=%d YOLOCTL_HOST_GID=%d /usr/local/bin/yoloctl-entrypoint /bin/true; fi\n", uid, gid)
}

// Cleanup inspects these provenance labels in addition to the repository.
// They are constant for a given base and builder version, already in the hash.
func composedLabels(base string) string {
	return fmt.Sprintf(
		"\nLABEL yoloctl.kind=\"composed\" yoloctl.base=%q yoloctl.builder_version=%q\n",
		base, builderVersion)
}
