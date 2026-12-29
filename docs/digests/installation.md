# Installation, releases and host homes

Verification: `62581f36477d3036d3883123b85e5f8570776066` and accompanying changes (CI runner/publication selection); `4bc09137374e91d374ba6454cd8cef3d3da44240` and accompanying changes (installer output and space advice); CLI log routing re-read at `58d3f37b76e6509d8587dec36a7a4b6814a42f10` and accompanying changes; checkout log parsing re-read at `351da19df8eb0c537435095db835d13678bc5372` and accompanying changes; other sections at `1d265df3`. Install update advice re-read at `7ad3dd8677b44567186c76221439bbe11e0d7f0d` and accompanying changes. Space advice waits re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Later-release warning verified at `baccd31f` and accompanying changes. Archive notices verified at `cf438cae7e03d2ab30246241b487dfb4dfba0a23` with accompanying changes. Helper build roots verified at `98fd14d8` with accompanying changes. Reproducibility proof, gate and CI citations verified at `9817080f121bde8e0154e9e8ca6f0e1c5a0f2de8` and accompanying changes.
Stable text declaration upgrade and final stops verified on `df91933d70c1c43e769e7f112271a3415307ebf3` and the accompanying foundation and upgrade changes.
Read-only VM comparisons, startup and version checks verified at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.

[FACT] Coordinated builds stamp hosts and Linux companions with one version and
random bundle. Only strict `vMAJOR.MINOR.PATCH[-PRERELEASE]` selects release;
other stamps remain dev. VM init stays separately hash-verified. [1](#source-1)

[FACT] Each Linux companion packages that architecture's static Rust browser
bridge and URL shim, with source, compiler and per-peer hashes.
The separate `make check-native-reproducible` target compares independent
builds for both architectures. Routine gates skip this comparison.
The controller can install this pair without replacing the VM image. [5](#source-5) [6](#source-6)

[FACT] Native `spaceenv` roots win. Otherwise an absolute, clean `YOLOCTL_HOME`
selects config and `<home>/cache`; without it every build uses `yoloctl` under
the XDG/OS bases, so existing development spaces stay visible and a separate
dev home is opt-in; never move a live Lima home. Selection is lexical: aliases and explicit shared homes are
not ownership boundaries. Long Lima socket paths can exceed macOS's 104 bytes.
A test binary drops an inherited `YOLOCTL_HOME` before any test (`layout`
init), so XDG-isolated fixtures and subprocesses never write a live home.
[2](#source-2)

[FACT] `version` reports channel/config/cache roots without creating directories;
its Lima probe is bounded. `install` also skips directory setup. Other commands retain normal setup. Infrastructure/native
dispatch and operator checks remain first; the palette adds no marker/version.
[3](#source-3)

[FACT] Smoke entries replace inherited `YOLOCTL_HOME` with their owned fixture;
common setup and the standalone Lima stack gate read actual roots from
`version --json`. Children inherit them.
Hostile-home script checks use a sentinel, without a VM. [4](#source-4)

[FACT] The build capability `yolo_team: true` appears in the version JSON.
An explicit upgrade checks the selected guest's installed companion
against the source bundle before choosing replacement or controller
deployment. The upgrade does not read the capability.
[14](#source-14)

## Bundles and publication

[FACT] `make dist VERSION=vX.Y.Z` produces four archives in one invocation,
named `yoloctl-<os>-<arch>.tar.gz` without the version (so
`releases/latest/download/<name>` resolves); each extracts to one
`yoloctl-<os>-<arch>/` folder containing both Linux companions, `LICENSE`,
`NOTICES`, `INSTALL.txt`, `MANIFEST.json` and host `yoloctl`. Linux/amd64
adds VM init. Main’s `native-embed` prepares
OpenShell helper/runtime archives inside every CLI. The Go helper builds from a private copy of `helpers/openshell-go/_src`,
with its original module paths. The controller embeds those sources and reads the
helper’s dependency versions and checksums from the producer’s `go.mod` and `go.sum`. Qualification
compares those pins with the modules linked into the helper executable.
The Rust crate and launcher live under `helpers/openshell-rust`. Manifest payload hashes exclude
itself; `SHA256SUMS` covers final archives. Verification rejects extra entries,
symlinks, missing files and linked identity/hash mismatches. Schema 2
requires `NOTICES` for new archives and install sources. The archive check
matches its bytes against the assembled source texts on every platform.
Verification of an existing schema 1 installation keeps its historical file
set. An installed bundle with a higher schema comes from a later release that
this build cannot verify: install says so, warns that older builds may not
understand newer state, then asks as for an unknown build and keeps its bundle
directory. [5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8)

[FACT] Both helper families ship. The controller selects Rust for a new ordinary
allocation when the declaration omits its helper. The selector-aware
Go-default controller at `95999f36` still reads both recorded families.
Before selecting a pre-selector controller, verify Go in every materialized
box (including stopped ones) and remove explicit selectors from declarations
and templates. On the Rust-default controller, select Go explicitly before recreating
ordinary boxes. Clear their selectors after verifying the installed family.
For a reserved chat server, switch to the Go-default controller first, leave
the selector omitted and review the room interruption before recreating. [13](#source-13)

[FACT] Archive assembly and offline verification read toolchain notices from
`go env GOROOT`. If `LICENSE` or `PATENTS` is missing, the error names the
path and directs the release operator to the official Go distribution matching
the build. [5](#source-5)

[FACT] Manual release runs are read-only QA. Strict tags gate the same commit
and host installer tests. Only publication has write/OIDC and Actions-read
permissions: it verifies artifact ID/run/digest and final manifests, attests
archives/checksums and creates a draft, never overwriting or retrying; the
human publishes. Attestation failure blocks drafting. CI build and install-smoke
jobs cache only `bin/openshell/<key>` (exact key plus OS, arch and toolchain-script
hash; qualify still runs); `dist` always builds OpenShell from source. [6](#source-6)

[FACT] CI build and Linux release install-smoke use Ubuntu 24.04
until the GNU-timeout test dependency is fixed and Ubuntu 26 is qualified.
The checked-main script requires passing `build (ubuntu-24.04)` and
`build (macos-latest)` jobs with matching checkout trees. Checkout evidence is
per job: an actual `[command]…git log -1 --format=%H` line followed by a full
40-hex commit line, with exactly one distinct commit after deduplication.
Display step names (including `UNKNOWN STEP`) do not select evidence; a bare
hash, unrelated prose or another job's hash cannot supply it. [6](#source-6)
[11](#source-11)

[FACT] Darwin bytes ship as linked; macOS CI requires arm64 `codesign -v`,
native execution and manifest equality. Intel execution, Gatekeeper and
notarization are outside this flow. [6](#source-6)

## Installer and space advice

[FACT] Hidden `install` refuses dev builds, native/controller context, operator
clients, `OPENSHELL_SANDBOX`, Linux container markers and invalid bundles before
writing. Absence of signals cannot prove host execution. Unknown executables are
fingerprinted, never executed. Non-TTY without `--yes` prints only; unknown
conflicts require terminal confirmation; `--yes` accepts managed upgrades only.
Result, warning and failure records use the shared process logger on stderr
(PATH shadowing, unknown build, later release and downgrade are warnings;
prerequisites are reported only on failure). Pretty/plain format and colour follow the common
policy; generated instructions keep their data writer without embedded palette
escapes. [7](#source-7) [12](#source-12)

[FACT] Shell setup (PATH and completion blocks) is in
[install shell setup](install-shell-setup.md). [10](#source-10)

[FACT] Publication rejects bin-directory overlap with source/store trees, including
aliases and missing descendants, before mutation. A symlinked prefix (a home or
`~/.local` behind a symlink) is resolved first (`CanonicalPath`); a store or
bin directory that is itself a symlink is still refused, never written through. It locks
`~/.local/share/yoloctl/install.lock` (creating it makes up to five open
attempts 10 ms apart on ENOENT, which two installs on a fresh store hit on
macOS CI), stages a complete
bundle through no-follow descriptor writes/fsync, publishes its immutable
`bundles/<version>-<os>-<arch>-<bundle>` key without replacement (without the
no-replace rename flag, e.g. FUSE replying EINVAL: an absence check and plain
rename under the lock, which could replace an empty directory created in
between; `publishDirectory`), then atomically
swaps `<bin-dir>/yoloctl` (default `~/.local/bin`). A bin directory whose
filesystem refuses symbolic links (EPERM/ENOTSUP) fails with an error naming it
and asking for a local-disk `--bin-dir`; the published bundle stays. Corrupt/different existing keys
fail; identical bytes are a no-op. Old bundles, failed stages and explicitly
replaced unknown regular executables are retained. Nothing is pruned or called
safe to delete. [8](#source-8)

[FACT] Install never runs a space command. A read-only inventory (no boot,
lock or write) prints a block per space needing something; commands use the
install link and an explicit `YOLOCTL_HOME`; print-only and `--dry-run` say the
link still selects the old build. Bundle mismatch advises
`space upgrade S`, which starts a stopped VM and asks before replacing a
container. A Lima VM
predating this build's OpenShell provisioning (`lima.CheckOpenShellVM`) gets
`space recreate S` instead. Proved Lima pin differences or an unpinned stack add
an optional recreate; unprovable configuration is `✗`. A Firecracker image
equal to this build's default needs nothing; an absent or known different
default adds an optional `space recreate S --update-vm-image`, never calling
the image current or obsolete; other read errors are `✗`. Pending checkpoints
show only recovery guidance. Each optional inventory read gets one minute.
If it expires, advice reports that space as unavailable. Earlier cancellation
ends the remaining advice walk. [9](#source-9)

## Sources

1. <a id="source-1"></a> [Identity](../../internal/buildinfo/buildinfo.go#L1-L47), `IsRelease`, `Channel`;
   [Make flags](../../Makefile#L12-L62).
2. <a id="source-2"></a> [Roots](../../internal/layout/layout.go#L117-L171), `ConfigRoot`, `CacheRoot`, `selectedHome`;
   [matrix](../../internal/layout/homes_test.go#L1-L92); test-binary isolation in [testhome.go](../../internal/layout/testhome.go#L1), sentinel regression in [home_isolation_test.go](../../internal/layout/home_isolation_test.go#L1).
3. <a id="source-3"></a> [Startup](../../cmd/yoloctl/main.go#L101-L139), `main`;
   [routing](../../cmd/yoloctl/main.go#L293-L310), `readOnlyStartup`;
   [host setup and bounded probe](../../internal/vm/compat.go#L18-L57) — `SetupHost`, `InspectHostTools`. [Version cases](../../cmd/yoloctl/version_test.go#L11-L37).
4. <a id="source-4"></a> [Smoke roots](../../scripts/smoke/common.sh#L170-L218), `smoke_init`;
   [sentinel regression](../../scripts/test_vm_smoke.py#L101-L130);
   [Lima gate](../../scripts/smoke/lima_stack.py#L392), `identity`, `setup`, `check`;
   [gate regressions](../../scripts/test_lima_stack.py#L1).
5. <a id="source-5"></a> [Manifest](../../internal/releasebundle/manifest.go#L28-L196), `Payload`, `Validate`, `Verify`, `VerifyCurrent`, `VerifyLinked`;
   [packager](../../scripts/dist.go#L27-L152), `run`;
   [notice assembler](../../internal/releasebundle/notices.go#L15-L122), `BuildNotices`, `goToolchainRoot`;
   [native preparation](../../Makefile#L52-L127), `native-embed` and `browser-embed`;
   [box program build](../../helpers/browser-bridge/build.py#L37), two browser peers, image-paste, the agent reporter, the agy launcher, the native release installer and the team board tool per Linux architecture;
   [reproducibility proof](../../Makefile#L140-L146), `check-native-reproducible`, outside the [`check` gate](../../Makefile#L260), and its [browser comparison](../../helpers/browser-bridge/build.py#L144-L161), `main` with `--check`;
   [Producer module pins](../../helperinputs.go#L155) and [linked helper check](../../internal/openshell/helper_producer.go#L34).
   [Go inputs](../../helpers/openshell-go/source.go#L13), [module staging](../../scripts/openshell_go_source.py#L15) and [Rust build](../../helpers/openshell-rust/build-release.py#L14).
6. <a id="source-6"></a> [Toolchain setup](../../scripts/ci-openshell-toolchain.sh#L1);
   [Workflow](../../.github/workflows/release.yml#L1-L214), OpenShell cache in `install-smoke`;
   [CI](../../.github/workflows/ci.yml#L16-L58), OpenShell cache in `build`, which also runs the [Rust release reproduction](../../.github/workflows/ci.yml#L57-L64) with a shared Cargo build directory configured;
   [publication](../../scripts/publish-release.py#L1-L199), `identity`, `verify_artifact`, `main`;
   [archive checks](../../scripts/check-dist.go#L30-L185), `run`, `extract`.
7. <a id="source-7"></a> [CLI](../../cmd/yoloctl/install.go#L1-L292), `newInstallCmd`, `existingWarning`, `installDecision`, `installPathHint`, `plainPathRune`; `installContainerSignal` in install_host_linux.go;
   [output](../../cmd/yoloctl/install_output.go#L1-L107), `installOut`, `installCommand`.
8. <a id="source-8"></a> [Publication engine](../../internal/installer/engine.go#L1-L502), `Inspect`, `Publish`, `lock`, `publishDirectory`
   (platform `renameNoReplace`/`noReplaceUnsupported` in rename_linux.go and rename_darwin.go);
   [no-replace fallback regressions](../../internal/installer/publish_fallback_test.go#L1);
   [destination boundary](../../internal/installer/paths.go#L1-L87), `ValidatePaths`;
   [publication regressions](../../internal/installer/engine_test.go#L96-L446), `TestPublishNoticesOverLegacySelection` and fault/concurrency tests;
   `TestLockRetriesOnlySpuriousENOENT` in lock_retry_test.go;
   [overlap regressions](../../internal/installer/paths_test.go#L1-L193).
9. <a id="source-9"></a> [Space advice](../../cmd/yoloctl/install_migration.go#L48-L189), `installSpaceAdvice`, `printSpaceAdvice` and `installImageAdvice`.
   [Image comparisons](../../internal/vm/image_comparison.go#L18-L216), `InstallPrerequisite`, `InstallDifference`, `firecrackerImageState` and `readLimaStackState`. The last two also serve `space upgrade`. See [recreate arguments](../../internal/vm/compatibility.go#L12-L19) and the [read-only inventory test](../../cmd/yoloctl/install_test.go#L89-L193).
   [inventory](../../cmd/yoloctl/install_inventory.go#L1-L45), `consentSnapshot`, `readInstallConsent`;
   [default metadata](../../internal/firecracker/recipe_linux.go#L61-L89), `ReadDefaultImage`.
10. <a id="source-10"></a> [Install shell setup](install-shell-setup.md).

11. <a id="source-11"></a> [Checked main publication](../../scripts/push-main-checked.sh#L157-L182) — required jobs and per-job checkout/tree verification; fixtures in scripts/test_push_main_checked.py.

12. <a id="source-12"></a> [CLI log routing](cli-logging.md) — installer presentation and data separation.

13. <a id="source-13"></a> [Ordinary helper selection](../../internal/agentbox/agentbox.go#L341) — `DeclaredHelperFamily`;
    [recorded family](../../internal/agentbox/openshell_native_linux.go#L55) — `OpenShellHelperRecreateReason`;
    [reserved server](../../internal/agentbox/chat.go#L280) — `ValidateChatServer`. Default selection verified at `95999f36` with accompanying changes.

14. <a id="source-14"></a> [Version JSON capability](../../cmd/yoloctl/version.go#L20-L81) — `versionInfo`, `collectVersions`. what the upgrade reads of it (`cmd/yoloctl/space_upgrade_declarations.go:L29-L35`).
