# Agent maintenance and the managed npm prefix

Verification: `8a5e840af94251837f9ad6e9bded0b026b458070` and accompanying changes; old-box install message `6fa0a8ced0566ecd2f18066a0fe3a442946b632b` and accompanying changes. Release discovery and status waits re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Bulk update selection verified at `356b1af` and accompanying changes. Auto-update skip notices re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes. npm release discovery re-read at `049aeb07` and accompanying changes. Agentless status rows re-read at `a7b08d73` and accompanying changes; launch-only Codex changes verified at `c449b6f58` and accompanying changes. Receipt digest and recapture diagnostics re-read at `3cf969c09` and accompanying changes.
Model publication verified at `3166b4a4f86c4f2182b2ae2b5aa86dad6ddc1dae` and accompanying changes.

[FACT] npm is split by role. The package a box's agent profile names
(`npm_package`, built-in or custom) is installed in `/opt/yoloctl/npm`, owned by
the system user `yoloctl-maint`, whose private home `/var/lib/yoloctl-maint`
(mode 0700) holds the runtime update's start folder, temporary files and cache.
Every other npm install — npm features, the `npm` development feature, an agent
feature on a box whose agent is something else, manual installs — keeps
`/home/sandbox/.npm-global`. Profile validation accepts any name in npm's
URL-safe name set (optionally scoped; published uppercase and `~'!()*` names
included), and the recipe single-quotes it and both installs pass it after
`--`, so the package stays one data word that neither the shell nor npm reads
as anything else. [1](#source-1) [2](#source-2) [3](#source-3)
[19](#source-19)

[FACT] `RuntimeFeatures` appends the internal `yoloctl:agent-npm:<escaped
package>` installer for that package, so build and drift share one recipe and
the same features with and without that agent yield different images. Only
the composer resolves that name (`LookupRuntime`); public lookups and a
standalone `image build` reject it. The renderer installs the package once, at
the first feature that installs it, or after every feature and OCI plan when
none does (an OCI Feature may supply Node.js and npm); later copies of it
render nothing. That step creates or verifies the user (free system numbers, exact
home/shell/group shape, never root or sandbox), creates the folders, runs
`npm install -g PKG@latest` as `yoloctl-maint` with the shared per-UID build
cache, and puts `/opt/yoloctl/npm/bin` on PATH for later build steps; PATH puts
it first once more after every feature and OCI plan. Without an npm agent the
recipes render exactly as before; a pinned custom npm feature that is the agent's
package installs `@latest`. OpenCode's executable check follows the prefix in
use. [1](#source-1) [4](#source-4) [5](#source-5) [6](#source-6) [7](#source-7)

[FACT] The managed Codex image recipe runs `codex debug models --bundled`
once immediately after npm. The capture uses the maintenance user, a fresh
temporary home, EOF on stdin and a build step without networking. The managed
prefix holds the raw catalog and a copy of the package manifest taken at
capture. Extraction compares the captured version with the final image's
installed version. A failed Codex capture leaves the catalog absent so the
image can still pass unmapped requests literally. The unmanaged Codex tool
recipe does not capture it. [30](#source-30) [31](#source-31)

[FACT] The managed Pi image exposes its installed pi-ai provider data for
offline extraction from the read-only snapshot. An update invalidates
the old container selection before npm runs. The worker checks the run,
reads the installed provider files and records the result for that container
and platform. A failed capture after a successful update gives a command
to retry. [36](#source-36) [37](#source-37)

[FACT] Runtime npm installs (lifecycle autoupdate and `agent update`) run
`nerdctl exec --user yoloctl-maint --workdir /var/lib/yoloctl-maint` with the
fixed system PATH, that HOME and TMPDIR, the managed prefix and cache, and the
user and global npmrc files bypassed. Version reads use the managed package's
`package.json`; a copy in the user prefix never counts, and an unreadable file
skips the automatic update. A skip from an unavailable profile, release
source, installed version or final box inspection gives the cause and says
the operation continues without an update. Caller cancellation during the version read
or before the install ends the automatic update. Explicit updates reinstall even at the same
version, which also repairs a cut-off install. npm moves the installed package
to a fixed hidden name beside it and refuses to install while both folders
exist, as a killed npm leaves them. So the install command first removes that
one folder, only while the package's own folder is there and neither is a
link. npm then holds a lock on the maintenance home until it exits, also when
its caller is gone. A busy lock, or any other process of `yoloctl-maint` (an
npm from before the lock), ends the install before npm starts, with a sentence
that names the agent and the box. The script reports this on stdout, because
`nerdctl exec` ends with 1 for every failure in the container. An image
without `flock` runs npm alone.
[38](#source-38) The native installer, metadata
reads and the process probe still run as sandbox with the fixed PATH. The
probe prints the status of `pgrep` on stdout: when `pgrep` fails or is missing,
an explicit update warns and goes on. Install
errors propagate with `--no-autoupdate` guidance for npm; when a follow-up
`test ! -d /opt/yoloctl/npm` succeeds (the image predates the managed folder),
the error instead says so and names `yoloctl box recreate NAME --space SPACE`
with the box name the caller passes; a probe that fails keeps the npm error. [8](#source-8) [9](#source-9) [10](#source-10)
[11](#source-11) [12](#source-12)

[FACT] For a Codex container using projected requirements, runtime install
first invalidates the selected runtime catalog in the controller receipt.
Maintenance verifies the run, installation, mount and receipt metadata.
The published model, effort, version, requirements bytes and owner stay
as they were until allocation or managed launch.
After npm succeeds,
the exact managed executable captures its bundled catalog over confined
SSH as sandbox, with neutral temporary state and EOF. It reads the
installed package manifest in the same capture. Matching-version automatic
updates skip npm and capture. Explicit reinstalls capture again. Before
publication the worker rechecks the selected run. On install failure it
keeps npm's error and restores the former catalog selection only when the package
metadata, launcher and selected executable still match and both programs
remain executable as sandbox. Successful capture records the new table and
runtime version separately from the published version. Inspect uses the
selected catalog to suppress the earlier capture remedy after successful
recapture, including older receipts with a populated published version.
Still-applicable advice about the saved request and verified published fields
remain visible. When capture fails,
inspect gives the explicit update command and the next launch omits generated
model defaults without falling back to the image catalog. When an
active projection's receipt is unavailable, explicit update refuses before npm and
gives the rebuild-and-recreate command. A conflicting mount must first
be removed or moved. Human and JSON
inspect show the same command and the container-local data warning even
when the declaration has no model or effort request. Automatic update
shows the same repair and continues with the installed agent.
[24](#source-24) [32](#source-32) [33](#source-33) [34](#source-34) [35](#source-35)

[FACT] Native maintenance verifies the mounted installer in the exact
container's program set. When the reported mounts show no installer (no set,
a receipt that predates it, or another mount at the set's place), automatic
update warns once and continues with the installed agent. Explicit update gives
the box recreation command and explains the loss of files stored only in the
container. Inspection, receipt and installer failures, including an inspect
without a mount list, fail automatic and explicit update with their own
diagnostics; a cancellation stays a cancellation. [9](#source-9) [10](#source-10)

[FACT] Bulk `agent update AGENT` selects the exact agent label from one
container inventory. It reports matching boxes confirmed stopped by the
inventory and skips their update. The accepted statuses are `Created`,
`Stopped` and `Exited`, including the engine's formatted exit status.
Unknown, empty and transitional statuses keep the existing update attempt.
Targets run in name order and the first update error ends the command.
An all-stopped match succeeds with a notice. An empty match keeps the
existing error. Explicit `--agentbox` selection checks the label, refuses a
confirmed stopped box with its space-qualified start command, and attempts
the named box for other statuses. A named container without an agent label is
refused with the `box recreate` that adds it, or with `box destroy` and a new
create when its settings are missing. [12](#source-12) [25](#source-25) [26](#source-26)
[27](#source-27)

[FACT] An agent profile with an npm package adds `fs.agent-npm.read`
(read-only `/opt/yoloctl/npm`) with origin `agent`, the one capability not
reached through features; `box inspect` prints that origin. `network.anthropic`,
`network.openai` and `network.opencode` name their programs under both prefixes.
For such a box, the native container plan refuses mount targets equal to,
inside or above the managed prefix or the maintenance home. The OCI Feature
alias check leaves the managed paths to the existing `/opt/yoloctl` protection,
so boxes without an npm agent keep their image names. [13](#source-13)
[14](#source-14) [15](#source-15) [16](#source-16) [20](#source-20)

[FACT] The image smoke checks the managed owner, no group/other write,
`command -v` for the agent and a feature tool, a refused write from the box,
the forced update and the maintenance cache owner. [17](#source-17)
[18](#source-18)

[FACT] npm lifecycle autoupdate reads the tagged release's version from
`/<package>/latest` in both prepared and inline lookups. `agent status` and
`agent versions` still read the package metadata with publish times.
Autoupdate allows one minute for optional release discovery. An unanswered
lookup produces the existing skip notice and the lifecycle operation
continues. In `agent status`, installed rows are collected first; running
agentless boxes (`agent: none`) have no profile and are not listed [29](#source-29).
Latest lookups start together and share a one-minute budget, with one lookup
per distribution. The reply retains installed rows and completed latest
values. `--no-check-latest` skips those lookups. The request context
governs registry dial, TLS and response reads. [21](#source-21)
[22](#source-22) [23](#source-23) [24](#source-24) [28](#source-28)

## Sources

1. <a id="source-1"></a> [internal/agentnpm/agentnpm.go](../../internal/agentnpm/agentnpm.go#L1-L51) — `Prefix`, `User`, `Home`, `Cache`, `PackageJSON`.
2. <a id="source-2"></a> [internal/features/features.go](../../internal/features/features.go#L86-L90) — `NPMGlobalPrefix`, the box user's prefix.
3. <a id="source-3"></a> [internal/agentbox/compose.go](../../internal/agentbox/compose.go#L128-L147) — `AgentNpmPackage`.
4. <a id="source-4"></a> [internal/agentbox/privileged.go](../../internal/agentbox/privileged.go#L31-L74) — `RuntimeFeatures`.
5. <a id="source-5"></a> [internal/features/agentnpm.go](../../internal/features/agentnpm.go#L1-L145) — runtime feature name, `LookupRuntime`, `npmInstaller`, `recipe`, `agentNpmInstallDockerfile`, `agentNpmFinalPath`.
6. <a id="source-6"></a> [internal/features/features.go](../../internal/features/features.go#L424-L497) — `renderDockerfile`.
7. <a id="source-7"></a> [Rendering regressions](../../internal/features/agentnpm_test.go#L1-L152) — tool vs agent, first supplier, appended/pinned/duplicate, OpenCode check, names.
8. <a id="source-8"></a> [cmd/yoloctl/autoupdate.go](../../cmd/yoloctl/autoupdate.go#L124-L195) — `agentMaintenanceExecArgs`, `npmInstallGlobalAtLatest`, `predatesAgentNpm`, `npmInstallGlobalAtLatestArgs`, `fetchInstalledNpmVersion`.
9. <a id="source-9"></a> [Native install argv](../../cmd/yoloctl/agent_distribution.go#L116-L201) — `nativeInstallArgs` uses the shared exec builder.
10. <a id="source-10"></a> [Maintenance argv regression](../../cmd/yoloctl/autoupdate_test.go#L19-L76) — `TestNpmAgentMaintenanceUsesExplicitConfigPaths`, `TestNpmAgentMaintenanceEndsOptionsBeforeThePackage`.
11. <a id="source-11"></a> [Target and failure regressions](../../cmd/yoloctl/container_target_test.go#L72-L237) — `TestMaintenanceExecsUseSystemPathAndExactlySelectedContainer`, `TestNpmMaintenanceFailureExplainsSystemPathAndAutoupdateOptOut`, `TestNpmMaintenanceOnABoxWithoutTheManagedFolderNamesRecreate`.
12. <a id="source-12"></a> [Explicit update](../../cmd/yoloctl/agent.go#L137-L173) — selected ID, probe and same-version install.
13. <a id="source-13"></a> [internal/capabilities/capabilities.go](../../internal/capabilities/capabilities.go#L98-L102) — `AgentNpmReadCapability`;
    [`OriginAgent`](../../internal/capabilities/capabilities.go#L483) in the `Origin` constants.
14. <a id="source-14"></a> [Origin regression](../../internal/agentbox/compose_capabilities_test.go#L201-L228) — `TestEffectiveCapabilitiesAgentNpmRead`.
15. <a id="source-15"></a> [Mount guard](../../internal/agentbox/openshell_container_plan_linux.go#L103-L135) — `agentNpmProtected`, `mountOverlaps`; regression `TestNativeContainerPlanProtectsTheAgentNpmFolders`.
16. <a id="source-16"></a> [Image regression](../../internal/agentbox/resolved_image_test.go#L112-L197) — `TestResolvedImage_AgentNpmPackageSelectsTheManagedPrefix`, `TestResolvedImage_UnsuppliedAgentNpmInstallFollowsOCIFeatures`.
17. <a id="source-17"></a> [scripts/smoke/image-ensure.sh](../../scripts/smoke/image-ensure.sh#L23-L27) — managed and user package paths, write refusal and forced update.
18. <a id="source-18"></a> [scripts/smoke/common.sh](../../scripts/smoke/common.sh#L105-L128) — `smoke_check_image_identity` managed-prefix owner and mode.
19. <a id="source-19"></a> [Package names](../../internal/agentnpm/agentnpm.go#L120-L140) — `ValidatePackage`, `ShellQuote`; used by `Profile.Validate` and the runtime-name parser; regressions in agentnpm_test.go and profile_test.go `TestValidate`.
20. <a id="source-20"></a> [OCI alias check](../../internal/ocifeature/runtime_env.go#L318-L344) — `networkToolPrefixes`; regression `TestAliasGuardLeavesTheManagedNpmPrefixToLinkGuard`.
21. <a id="source-21"></a> [Prepared lookups](../../cmd/yoloctl/autoupdate_prepare.go#L50) — optional npm preparation and fallback.
22. <a id="source-22"></a> [Status rows and shared latest budget](../../cmd/yoloctl/agent_status.go#L119).
23. <a id="source-23"></a> [Registry transport](../../internal/callerhttp/transport.go#L1) — request ownership and cancellation; `agentRegistryTransport` in cmd/yoloctl/agent_distribution.go.
24. <a id="source-24"></a> [Autoupdate skip](../../cmd/yoloctl/autoupdate.go#L27-L122) — soft lookup errors and caller cancellation.
25. <a id="source-25"></a> [Bulk and explicit selection](../../cmd/yoloctl/agent.go#L189-L244).
26. <a id="source-26"></a> [Agent update regression](../../cmd/yoloctl/agent_update_test.go#L76) — stopped boxes, uncertain statuses, no-op, explicit target and failure paths.
27. <a id="source-27"></a> [Affirmative stopped status](../../cmd/yoloctl/box_cache.go#L131-L149).
28. <a id="source-28"></a> [npm registry lookups](../../cmd/yoloctl/agent.go#L480-L516) — version-only lifecycle reply and metadata with publish times.
29. <a id="source-29"></a> [Agentless rows skipped](../../cmd/yoloctl/agent_status.go#L137-L141) — covered by `TestAgentStatusSkipsAgentlessBoxes`.
30. <a id="source-30"></a> [Codex capture recipe](../../internal/features/codex.go#L47-L63) — `codexCatalogDockerfile`.
31. <a id="source-31"></a> [Managed install and capture](../../internal/features/agentnpm.go#L105-L139) — the managed Codex package alone adds the capture after npm and before returning to root.
32. <a id="source-32"></a> [Runtime Codex update](../../cmd/yoloctl/codex_catalog.go#L36-L178) — shared install sequence, invalidation, old-installation comparison and restore.
33. <a id="source-33"></a> [Confined Codex capture](../../cmd/yoloctl/codex_catalog.go#L200-L264) — run gate, managed executable and catalog decoding.
34. <a id="source-34"></a> [Installed catalog selection and requirements writer](../../internal/agentbox/codex_projection.go#L674-L835).
35. <a id="source-35"></a> [Inspect Codex runtime diagnostics](../../cmd/yoloctl/agentbox_inspect.go#L254-L286) — publication verification and `inspectPublishedCodexDefaults`;
    [`buildInspectReport`](../../cmd/yoloctl/agentbox_inspect.go#L509-L525) reports it without a declared model request.
36. <a id="source-36"></a> [Image selection](../../internal/controller/image_agent_models.go#L49-L98) — marked Pi installations.
37. <a id="source-37"></a> [Maintenance](../../cmd/yoloctl/pi_catalog.go#L33-L96) — `installPiWithCatalog`.
38. <a id="source-38"></a> [Install after a cut](../../internal/agentnpm/agentnpm.go#L57-L122) — `installScript`, `InstallCommand`, `Busy`, `retiredFolder`; install_test.go runs a real npm killed after the move, the leftover rules, a running first install, npm's own status and an image without `flock`. `Client.ShellUnless` in internal/container reads the answer; `errNpmInstallRunning` in cmd/yoloctl/autoupdate.go, its sentence in `installAgentLatest`; `TestInstallWhileAnotherRunsSaysSo` with a stand-in that ends like nerdctl.
