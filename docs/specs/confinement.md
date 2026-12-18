# Confinement and runtime composition

[FACT] Agent workloads run through OpenShell inside the selected space VM. The outer
container has elevated setup privileges; its `nerdctl exec` path bypasses the
inner policy. Package maintenance deliberately uses that path. Agent execution
and long-lived auxiliary workloads must preserve the sandbox boundary.
[1](#source-1) [18](#source-18)

[FACT] The native OpenShell integration (v0.1.10; existing boxes keep their
recorded runtime until recreated) refuses final images with
an inherited `ENTRYPOINT`; rebuild the base without it or move setup into a
feature/`RUN` step. It also removes private secret-provided proxy environment
settings, even for unconfined boxes. These accepted limits are documented
together; new ordinary boxes in a native space select v0.1.10, and the legacy
0.0.72 pins, Rego embed and `/opt/openshell` provisioning are retired.
[14](#source-14)

[FACT] Routine authenticated SSH readiness checks and completed replies
for confirmed missing `kill` targets are debug events on the current
runtime. User connections and broker failures keep their ordinary
logging. [14](#source-14) [16](#source-16)

[FACT] The patched canonical-main transport applies backpressure to a live
process when its input-owning attachment is slow. Other viewers and absent
readers retain bounded replay. After main exit the finite captured tail stays
paced; the supervisor releases it after two seconds without owner-cursor
progress, with a skip notice and retained exit event for a lagging owner.
PID 1's separate post-marker bound can still cut output.
This does not guarantee complete final output. [14](#source-14)

[FACT] Ordinary boxes select Rust by default. A declaration can select the
qualified Go OpenShell helper for the next allocation. An existing box
starts and restarts with its recorded helper. [14](#source-14)

[FACT] Policy comes from explicit positive capabilities plus requirements of
effective features. `unconfined_network` is a separate process-mode setting that
removes inner network/proxy confinement. UID/GID alignment makes host workdirs
writable without implementing user-namespace remapping. [1](#source-1)

[FACT] Host GIDs may already exist in the image. The entrypoint retains the
named `sandbox` group and permits it to share the numeric host GID with the
existing group, except GID zero, which is rejected before identity changes.
It does not change workdir ownership. [1](#source-1)

[FACT] Every box may write `/tmp` and `/var/tmp` (SQLite's default temporary
directory), its home, `/run`, `/dev/null` and `/dev/zero`. [1](#source-1)

[FACT] A declared tmpfs is writable for its box user only (mode 0700, the box
identity), allows executables, and is refused where it would mask or be masked
by the workdir, another mount or yoloctl's infrastructure. Under `/tmp` it
changes no policy; elsewhere it adds its own `read_write` entry. [1](#source-1)

[FACT] A box data mount grants the named leaf under
`/var/lib/yoloctl/box-data`. Its bind and Landlock grant both use the declared
read-only or writable mode. When data folders are selected, the shared mount
builder rejects a workdir or other bind that overlaps the box data root. [21](#source-21)

[FACT] The `fs.pty.allocate` capability grants writable `/dev/pts` and
`/dev/tty`. A box can get it from an explicit grant or an effective feature.
Policy composition rejects writable symlink paths such as `/dev/ptmx`.
Preserve policy goldens and the runtime feature smoke when changing grants.
[1](#source-1) [3](#source-3)

[FACT] `box show` reports Landlock from the VM kernel's ABI query in the
controller plus the retained OpenShell log. `available` names the kernel ABI and
does not claim per-process enforcement; only demonstrated kernel gaps or
reported sandbox failures print `DEGRADED`. Prove enforcement with a confined
allow/deny file test. [12](#source-12)

[FACT] Feature-composed images combine the base, installation recipe and space
owner's UID/GID. Available sandbox identities are prepared before feature
installation; npm ownership is set in the install layer to avoid duplicating
packages. Matching containers
skip home remapping at startup; images for different identities remain distinct.
Cached composed images are reused; rebuild refreshes feature layers separately
from base refresh. Apt index/deb caches stay outside image layers and refreshes
still validate signed metadata before installation. Agent packages track
`latest`; infrastructure dependencies have deliberate pins. [1](#source-1)
npm and base apt downloads use disposable BuildKit caches
outside the image, with metadata revalidation. Managed rebuilds retain downloads;
custom bases/raw Dockerfile features keep full cache invalidation.
Runtime agent maintenance execs use a fixed system PATH. The package an agent
profile names lives in `/opt/yoloctl/npm`, which the box user can read and run
but not write; it is installed and updated only as `yoloctl-maint`, from that
user's private home and cache, skipping both npmrc files. So no folder npm
searches while running an install script during an update is agent-writable.
Every other npm install keeps the sandbox-owned prefix. A custom base image needs
npm and Node.js on the system PATH for npm maintenance and root to create the
maintenance user. Use `--no-autoupdate` to skip lifecycle updates when the image
lacks system npm. Bulk `agent update` reports and skips boxes confirmed
stopped. A matching box with an unknown status still gets an update attempt.
[17](#source-17) [18](#source-18)

[FACT] The optional `npm` development feature uses the base's Node.js/npm/npx,
sets user-writable global installs and a separate development cache, and grants
scoped public-registry access. Custom bases must supply those runtime tools.
It neither replaces the base's Node version nor opens arbitrary package download
hosts. [4](#source-4)

[FACT] The optional `pip` development feature uses the base's Python 3.13,
verifies venv/pip availability, supplies matching pip commands and writable
user-install/cache directories, and includes the existing PyPI grant. Project
venvs remain explicit; registry-only `pypi` remains separate. [5](#source-5)

[FACT] The optional `go` feature keeps its image's Go (`GOTOOLCHAIN=local` in
Go's own `go.env`, read by every go process) and
grants the module proxy and checksum database to the resolved
`/usr/local/go/bin/go`; policy binaries name real files, never symlinks.
[13](#source-13) [DERIVED] Existing boxes get the grant through reconcile;
`GOTOOLCHAIN=local` is in the composed image and needs a recreate.

[FACT] The optional `rust` feature runs rustup from the per-box cache, so the
project's `rust-toolchain.toml` selects the toolchain, downloaded at first use
and kept across an ordinary recreate. Its `network.rust` grant names those
box-writable cache programs, by path and ancestry; `cargo` keeps its distro
install and grant. [24](#source-24) [DERIVED] Adding `rust` to a box changes
its image and needs a recreate.

[FACT] The Firecracker builder uses the runtime's containerd namespace so
composed builds can resolve locally built and imported base images. [8](#source-8)

[DERIVED] Investigate agent network denial through effective feature/capability
policy, but investigate install/update network behavior through the maintenance
path. They run in different enforcement contexts. [1](#source-1) [18](#source-18)

[FACT] Opt-in features can supply scoped egress. The GitHub feature grants
`gh` access to the first-label Actions storage pattern for log and artifact
downloads. [1](#source-1) [17](#source-17)

[FACT] Granted host names resolve in a box to synthetic addresses whose
mappings expire after at most 30 seconds. OpenShell's DNS mapping refresh
in v0.1.10 (upstream #5650) lets a later connect refresh an expired
policy-backed mapping. This serves clients that cache DNS, including
npm. `box logs` names the reason for a `NET:OPEN DENIED` event.
[19](#source-19)

[FACT] `yolo.space.operator` explicitly grants broad box authority in the current space:
other existing accounts, granted projects, stronger capabilities and delegation.
The VM controller validates the live caller's grant/incarnation at request and
pre-effect admission; in-flight commands are not periodically re-authorized.
Account, space and catalog administration remain outside that endpoint. [2](#source-2)

[FACT] A privileged box (`privileged: true`, `--privileged`) is the one
exception to the sandbox, and no capability or feature selects it: the box runs
as a privileged container (full VM devices and module loading) behind yoloctl's
own SSH endpoint, and the sandbox user has sudo. That is space-VM root;
OpenShell policy is recorded, not enforced. Only host-enforced share limits and
read-only drives remain. Only the host starts one; every space operator can use,
restart and recreate it while it runs. It switches mode only through an
explicit `box recreate` and adds no `/dev/kvm`, modules or kernel itself. The
retired `yolo.dev.privileged` capability is reserved and refused, including in
stored declarations; nothing converts it.
leogr reported the nine-stage host gate passing under the capability; the
`--privileged` gate has not been run. [10](#source-10)

[FACT] Its container receives the VM's devices and the bundled kernel builds KVM
in. On a reported AMD host run with nested virtualization, a privileged box
booted, executed in and attached to an inner Firecracker space. Restart-attach
input, inner teardown and Intel hosts remain open.
[10](#source-10) [11](#source-11)

[FACT] Codex includes distro `bubblewrap` in its feature image. Its managed
profile delegates confinement to OpenShell and disables Codex's nested sandbox.
Its OpenAI/ChatGPT grant includes the native Linux Codex executables and detached
daemon across package versions; it retains the existing HTTPS endpoint scope.
[1](#source-1) [17](#source-17)

[FACT] Antigravity (`agy`) uses verified native releases, executable-scoped
egress and OpenShell confinement with its nested sandbox disabled. Its built-in
profile grants PTY allocation for daemon tasks through a required feature.
Its static launcher runs from the mounted box program set. Existing
account settings survive launcher initialization. Native maintenance uses
the verified installer from the mounted program set. [3](#source-3)

[FACT] Pi uses Node-scoped grants for Anthropic, OpenAI/ChatGPT, Gemini API and
OpenRouter. Managed launches suppress automatic downloads and telemetry, while
explicit model requests remain enabled. Its image includes search tools and
adds no PTY grant. [6](#source-6)

[FACT] OpenCode uses an npm-installed native executable with provider-specific
HTTPS grants and npm plugin installation enabled, including scoped packages.
Registry access is restricted to that executable; custom registries need explicit
grants. It includes ripgrep and no extra PTY grant. Managed launch
disables CLI self-updates and sharing. Model-catalog fetching and automatic
LSP downloads are disabled by overridable workload defaults. [7](#source-7)

[FACT] OCI Dev Container Features install pinned tooling with typed options and
shell/palette completion. Their privilege, runtime and lifecycle requests are
ignored with a logged notice, and other unknown properties fail before
declaration persistence. Their declared folders join the box policy (homes
writable unless they hold a network-granted binary, protected places never) and
their declared environment overrides profile defaults and sits below box
`--env` and account values. [9](#source-9)

[FACT] Opt-in Falco auditing observes the space VM through modern eBPF and
performs no remediation. It is outside box confinement; access is host-only.
Filtered events omit raw argv/environment/buffers, and metadata availability
is not proof that a particular process is confined. Pinned rules report selected
runtime, infrastructure and kernel signals, with explicit noise exceptions;
unknown metadata remains visible. No syscall errno proves which policy denied it.
[15](#source-15)

[FACT] Native PID 1 can end on a supervisor-owned main-exit marker and retain
the known code in its generation-bound final observation. With a valid code,
it keeps existing relays alive until the attachment-ended marker or an overall
4 s bound; reaching that bound may cut a slow holder's remaining output. Its cleanup phase
still distinguishes stopped children from unproved cleanup; this mechanism
does not establish delivery of final SSH output. [16](#source-16)

[FACT] Agent boxes get a read-only yoloctl skill set and prompt mount.
Operator guidance is included only for boxes with the operator grant.
The team skill and startup prompt have independent opt-outs. The team skill
includes the board format and archive rule, plus coordinator and chat guidance.
A built-in Claude, Codex, OpenCode, Pi or agy box with the team skill also gets
a private, read-only team instructions installation at creation; the prompt
opt-out retires what a launch publishes from it, not the installation. Codex
reserves `/etc/codex/requirements.toml` only when both the team skill and the
default prompt are on. [20](#source-20) [22](#source-22) [23](#source-23)

[FACT] Personal allocations bind only the public chat endpoint and their own two
private chat folders. The human and server control leaves stay private.
[21](#source-21)

## Sources

1. <a id="source-1"></a> [Policy boundaries](../digests/policy-images.md).
2. <a id="source-2"></a> [Operator boundary evidence](../digests/operator.md).

3. <a id="source-3"></a> [Antigravity adapter](../digests/agy.md) — native installation, auth and runtime contracts.

4. <a id="source-4"></a> [npm environment](../digests/npm.md) — development configuration, image and egress contracts.

5. <a id="source-5"></a> [pip environment](../digests/pip.md) — Python aliases, venv, user installs and egress contracts.

6. <a id="source-6"></a> [Pi adapter](../digests/pi.md) — install, state, provider and runtime contracts.

7. <a id="source-7"></a> [OpenCode adapter](../digests/opencode.md) — native runtime, account and validation contracts.
8. <a id="source-8"></a> [Firecracker guest build service](../digests/firecracker-guest.md).
9. <a id="source-9"></a> [OCI Features](../digests/oci-features.md).
10. <a id="source-10"></a> [Privileged development boxes](../digests/privileged-boxes.md).
11. <a id="source-11"></a> [VM images](../digests/vm-images.md) — bundled kernel recipe and built-in KVM.
12. <a id="source-12"></a> [Landlock status](../digests/landlock-status.md) — `box show` probe, verdicts and limits.
13. <a id="source-13"></a> [Go environment](../digests/go.md) — resolved binary grant, local toolchain and smoke.
14. <a id="source-14"></a> [OpenShell compatibility](../digests/openshell-compatibility.md) — inherited entrypoints, private proxy environment and pending integration limits.

15. <a id="source-15"></a> [VM-native audit contracts](../digests/audit.md).

16. <a id="source-16"></a> [Native main-exit observation](../digests/openshell-main-exit.md) — PID 1 marker, result and cleanup boundary.
17. <a id="source-17"></a> [Image composition](../digests/image-composition.md).
18. <a id="source-18"></a> [Agent maintenance](../digests/agent-maintenance.md).
19. <a id="source-19"></a> [Policy DNS](../digests/policy-dns.md) — synthetic mappings, expiry and DNS refresh on connect.
20. <a id="source-20"></a> [Box skills and startup prompt](../digests/box-skills.md).
21. <a id="source-21"></a> [Native per-box data folders](../digests/box-data-mounts.md).
22. <a id="source-22"></a> [Team text eligibility](../../internal/agentbox/team_text.go#L87-L89) — `teamTextEligible`; opt-out in `publish` (L292-L359); verified at `1f405f25`.
23. <a id="source-23"></a> [Codex reservation](../../internal/agentbox/codex_projection.go#L61-L63) — `codexTeamReservesRequirements`; verified at `1f405f25`.
24. <a id="source-24"></a> [Rust environment](../digests/rust.md) — rustup layout, retained caches and the `network.rust` grant.
