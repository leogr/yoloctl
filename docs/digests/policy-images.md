# Policy boundaries

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; baseline writable paths at `e3b21585fc6a31b400f01455a70838d8ebdbabb7` and accompanying changes; agent npm grant `8a5e840af94251837f9ad6e9bded0b026b458070` and accompanying changes; re-read cited sources when changing behavior. First-label host wildcard rules verified at `76e717e28b4ab8df460dfd648de4b96bbc09b23d` and accompanying changes. Rust grant verified at `c5d2a96b433a6ee233a9647f625ae3239781038b` and accompanying changes. Tmpfs mounts verified on `a95644f7856d929890704d80f6652933cad1ff4e` and accompanying changes.

Image composition, build caches and built-in installers are in
[image composition](image-composition.md); agent updates in a running box are
in [agent maintenance](agent-maintenance.md).

[FACT] Effective features combine box selections and agent requirements;
effective capabilities combine box grants and feature requirements, plus one
agent-origin grant: read-only access to the managed npm prefix when the agent
profile names an npm package ([agent maintenance](agent-maintenance.md)). Features
install software and/or grant policy; agents do not declare capabilities.
Composition validates catalogs and policy. [1](#source-1) [2](#source-2)

[FACT] Policy selects sandbox user/group, best-effort Landlock, capability-based
workdir access and scoped network grants. Every box's baseline makes `/tmp`,
`/var/tmp`, `/home/sandbox`, `/run`, `/dev/null` and `/dev/zero` writable.
`/var/tmp` is there because SQLite, without `SQLITE_TMPDIR` or `TMPDIR`, sorts
through a temporary file in `/var/tmp`, whose mode passes its `access()` probe;
denied, Codex's index-building state upgrade failed and every Codex session
exited at launch (`baselineFilesystem`, `TestCompose_VarTmpReadWrite`). [22](#source-22) It rejects overlapping writable paths,
known `/dev` symlinks and invalid host patterns. PTY access grants `/dev/pts` and
`/dev/tty`, never `/dev/ptmx`. Each declared extra mount gets Landlock access
matching its bind (`read_only` for `:ro`, otherwise `read_write`) unless an
equal or broader entry already covers it, such as the account-state slot under
`/home/sandbox`. Tests include byte-exact policy goldens.
[1](#source-1) [3](#source-3) [8](#source-8) [10](#source-10) [20](#source-20)

[FACT] A declared tmpfs is a writable extra mount for policy and feature
overlap. The `/tmp` baseline covers `/tmp/yolo-ci`, so its policy bytes are
unchanged; any other target adds exactly its own `read_write` entry, and the
PATH-directory lint refuses one over a lookup directory. No capability is
added. Its runtime options include `exec`, so a build can run what it built.
[26](#source-26) [27](#source-27)

[FACT] Static tests compare explicit agentless GitHub/npm grants with existing
goldens and filesystem policy across network modes, and check that a read-only
extra mount receives only a read-only entry. These checks establish computed
policy, not live enforcement. [21](#source-21)

[FACT] A custom network egress grant names its hosts, ports and binaries; a
grant that lacks one of them is refused when the capability loads, as it could
never match. All custom capability files load together, so one that can't be used
also stops the start of a box that doesn't select it; the refusal names the file
on the host, also when the VM read its private copy. A refused custom feature or
agent file is named the same way. [13](#source-13)

[FACT] A network egress grant can opt into `allow_encoded_slash` for scoped npm
URLs. The compiler emits a REST endpoint with enforced full HTTP access and the
same host/port/binary scope. Copy preserves the opt-in per endpoint; show exposes
it in text/JSON. OpenShell v0.0.72 requires a protocol to read this flag and expands
the access preset before evaluation. Other endpoints retain strict parsing.
[13](#source-13) [14](#source-14) [15](#source-15) [16](#source-16) [17](#source-17)

[FACT] Host patterns accept exact names and put wildcards in the first DNS
label. A single `*` stays within that label, including after a literal prefix
or before a suffix. A whole-label `**` can span labels. The composer rejects
match-all, later-label, mixed `**` and TLD-only wildcards.
[3](#source-3) [23](#source-23) [24](#source-24)

[FACT] The outer container starts with elevated setup capabilities and
unconfined OCI seccomp/AppArmor settings; OpenShell establishes the inner
sandbox. `unconfined_network` selects process mode, removing inner netns/proxy
routing while retaining the process sandbox launch. Runtime commands must use
the sandbox endpoint, not substitute an outer `nerdctl exec` process.
[4](#source-4) [9](#source-9)

[FACT] When identities differ, the entrypoint aligns the named sandbox UID/GID
with the host developer and adjusts home ownership. It never chowns the workdir.
Nonunique GIDs retain existing groups (including macOS GID 20); policy still
names `sandbox`. GID zero is rejected before mutation. Tests cover rejection,
collisions, remapping and repeated startup. This changes numeric identity, not
user namespaces; home remains separate from workdir. [5](#source-5) [11](#source-11)

[FACT] Infrastructure pins are separate from agent `latest` installs. Changes
require matching policy/install/runtime validation. [3](#source-3) [6](#source-6) [7](#source-7)

[FACT] The optional operator feature installs the same CLI frontend and requires
its scoped-controller capability. Endpoint/helper/skill mounts are infrastructure
added by provisioning and excluded from ordinary extra-mount drift. Changing the
effective operator grant requires recreation of that infrastructure.
[12](#source-12)

[FACT] Codex's OpenAI HTTPS grant names Node, npm-vendored Linux x64/arm64
Codex under the managed and user prefixes, and its detached daemon. Daemon paths allow one version/target directory
under `app-server-daemon/releases`, ending in `bin/codex`; updates need no
version pin. OpenAI/ChatGPT hosts remain scoped to port 443. Unrelated binaries with no allowed ancestor, spoofed argv and unrelated
hosts gain no grant. Existing ancestor matching remains unchanged. [18](#source-18) [19](#source-19)

[FACT] `network.rust`, required by the `rust` feature, names box-writable
programs in the box cache: rustup for `static.rust-lang.org`, and one
toolchain level of cargo and rustc for the crates.io hosts. It grants by path
and ancestry, not by who supplied the bytes; `network.cargo` is unchanged.
[25](#source-25)

## Sources

1. <a id="source-1"></a> [internal/agentbox/compose.go](../../internal/agentbox/compose.go#L44-L320) — `ComposePolicy` through `compilePolicy`, including `AgentNpmPackage`.
2. <a id="source-2"></a> [internal/features/features.go](../../internal/features/features.go#L1-L167) — `Feature`, builtin install and capability declarations.
3. <a id="source-3"></a> [internal/agentbox/compose.go](../../internal/agentbox/compose.go#L344-L425) — `lintReadWriteDevSymlink` through `lintHostPattern`.
4. <a id="source-4"></a> [internal/agentbox/live.go](../../internal/agentbox/live.go#L656-L712) — runtime options, bind mounts and environment.
5. <a id="source-5"></a> [assets/containers/agentbox/yoloctl-entrypoint.sh](../../assets/containers/agentbox/yoloctl-entrypoint.sh#L26) — GID-zero guard and identity alignment.

6. <a id="source-6"></a> [assets/embed.go](../../assets/embed.go#L1) — embedded assets; the v0.0.72 `SandboxVersion` pins and legacy Rego embed are removed by the retirement (tree `3cc5e841`), the native runtime, its Rego and the generated qualification selection are embedded through `internal/nativeartifacts` (`embedded/selection/`, git-ignored, written by `make build`); `assets/native_openshell.go` keeps an empty default; `assets/sandbox/sandbox-policy.rego` stays only as a test fixture.
7. <a id="source-7"></a> [internal/features/features_test.go](../../internal/features/features_test.go#L187) — `TestGenerateDockerfile_AgentNpmFeaturesUseLatest`.
8. <a id="source-8"></a> [internal/capabilities/capabilities.go](../../internal/capabilities/capabilities.go#L88-L130) — `PTYAllocateCapability`, `ptyGrants`, `PTYGrants`.
9. <a id="source-9"></a> [internal/sandbox/sandbox.go](../../internal/sandbox/sandbox.go#L113-L139) — `EntrypointArgs` and process-mode selection.
10. <a id="source-10"></a> [internal/agentbox/policy_golden_test.go](../../internal/agentbox/policy_golden_test.go#L51-L141) — `policyGoldenCases`, `TestPolicyGolden`.
11. <a id="source-11"></a> [assets/entrypoint_test.go](../../assets/entrypoint_test.go#L11) — prepared-identity no-op, group collisions and rejection before mutation.
12. <a id="source-12"></a> [Operator implementation](operator.md).

13. <a id="source-13"></a> [Capability authoring](../../internal/capabilities/user.go#L59) — `EgressGrant`, `translate`, `toGrants`, `UserFileError`; starts in cmd/yoloctl/custom_file_start_test.go.
14. <a id="source-14"></a> [Endpoint compiler](../../internal/agentbox/compose.go#L511) — `toNetworkPolicyFromGrant`.
15. <a id="source-15"></a> [Capability display](../../cmd/yoloctl/capability.go#L99) — text and JSON grants.
16. <a id="source-16"></a> [OpenShell L7 config](https://github.com/NVIDIA/OpenShell/blob/v0.0.72/crates/openshell-supervisor-network/src/l7/mod.rs#L164) — `parse_l7_config`, `expand_access_presets` at L1460.
17. <a id="source-17"></a> [OpenShell policy preprocessing](https://github.com/NVIDIA/OpenShell/blob/v0.0.72/crates/openshell-supervisor-network/src/opa.rs#L722) — validation and access expansion.

18. <a id="source-18"></a> [OpenAI capability](../../internal/capabilities/capabilities.go#L173) — `network.openai` executable paths and endpoints.
19. <a id="source-19"></a> [Codex egress regressions](../../internal/agentbox/codex_egress_test.go#L19) — `TestCodexEgressGlobScope` checks composed binary paths with OPA glob.match; skips without the optional OPA tool.
20. <a id="source-20"></a> [Extra mount regressions](../../internal/agentbox/policy_golden_test.go#L420) — `TestPolicyGrantsDeclaredExtraMounts`; golden `extra_mounts`.
21. <a id="source-21"></a> [Static composition regressions](../../internal/agentbox/compose_surface_test.go#L1) — `TestComposeExplicitNetworkCapabilitiesMatchGoldens`, `TestComposeUnconfinedNetworkKeepsFilesystemPolicy`, `TestComposeExtraReadOnlyMountDesiredPolicy`; `ComposePolicy` and `compilePolicy` in compose.go L42-L300.
22. <a id="source-22"></a> [Baseline filesystem](../../internal/agentbox/compose.go#L474) — `baselineFilesystem`; `TestCompose_VarTmpReadWrite` in compose_var_tmp_test.go; the goldens in testdata/policy_golden.
23. <a id="source-23"></a> [Pinned OpenShell validator](https://github.com/ai-openshell/openshell/blob/18fae6bd0f145b6dcff94069478f2f5163e4f3de/crates/openshell-policy-runtime-interface/src/l7/mod.rs#L439-L480) — `validate_host_wildcard`.
24. <a id="source-24"></a> [Pinned OpenShell policy](../../third_party/openshell/sandbox-policy-0.1.13.rego#L107-L125) — `endpoint_allowed` uses dot-delimited matching.
25. <a id="source-25"></a> [Rust environment](rust.md) — `network.rust` grants and their limits.
26. <a id="source-26"></a> [Tmpfs policy regressions](../../internal/agentbox/policy_golden_test.go#L420-L477) — covered, uncovered, both orders, sibling prefix and PATH refusal in `TestPolicyGrantsDeclaredExtraMounts`.
27. <a id="source-27"></a> [Tmpfs argv](../../internal/container/container.go#L86-L94) — `tmpfsSpec`: `size`, `uid`, `gid`, `mode=0700`, `exec`, `nosuid`, `nodev`.
