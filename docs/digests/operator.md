# Opt-in space operator authority

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited sources when changing behavior. Native bind startup re-read at `2c911fb23783c65f13488438858f36f873aaee09` and accompanying changes. Acknowledgment removal re-read at `433a380405cd3f5dc4b1b12b2ed06a6c4ed4a96e` and accompanying changes. Per-box secret selection verified on `7ebfb55569107f56773798c76f68c515e0cf609d` and accompanying changes. Admission-only authorization re-read at `0bfec5a3ac693f226a04d280634025bf35d66e1a` and accompanying changes. Recipe access verified on `51e53844b4b6ed04cdb543040b2430f0f811fe99` and accompanying changes. Exec view authority verified on `95999f3638861a27e429fe5bb3c6cb7cd0c8c5ae` and accompanying changes.

[FACT] Feature `yolo.space.operator` installs a `yoloctl` PATH symlink and requires the
same-name positive capability. That grant provides helper read access and the
Unix endpoint access needed to connect. It is absent by default. The executable
is the same CLI as the host, with the same box commands, aliases and flags;
there is no parallel reduced command parser. [1](#source-1) [2](#source-2)
[3](#source-3)

[FACT] Only `box create` accepts `--operator`: after agent defaults it merges
and deduplicates `yolo.space.operator` and `yolo.chat.skill` with explicit
features. Networking defaults to unconfined unless explicitly set, including
`--unconfined-network=false`. The ordinary space-default/explicit workdir and
agent/account validation paths remain. Manifests store expanded settings, so
later preset additions do not change existing boxes. The chat feature installs `airc`, `aircd` and `airc-codex`. The preset alone neither starts a chat room nor enrolls the box. Cobra exposes the
flag to shell and palette completion. [18](#source-18) [19](#source-19)
[20](#source-20)

[FACT] This is broad authority over every box in one running space, including
existing accounts and credentials, granted host projects, stronger capabilities,
delegated operators, destructive/self-targeted operations and managed chat
administration. The managed server's human identity and arbitrary execution/
terminal access remain host-only. [21](#source-21) Create/edit/set
and inspect report that authority. It does not expose space/account/catalog
administration or another space. Revocation does not undo previously created
boxes. The server registry explicitly authorizes operations; future commands
are not granted by a prefix wildcard. [3](#source-3) [4](#source-4)
[5](#source-5) Operators also manage privileged boxes (`privileged: true`) and
use a running one, gaining its space-VM root, but never launch one: only the host
creates or starts a privileged container, and an operator may only restart or
recreate one the same request proved running. [22](#source-22)

[FACT] Operators can run recipes for running boxes in their current space.
A run uses registered box inventory, exec and exact-session attach operations
through the operator endpoint. The stream and commands get the usual request
and pre-effect checks. `recipe ls`, `show` and `check` read the caller's local
catalog and files. Catalog editing requires the host CLI. [28](#source-28)
[29](#source-29) [4](#source-4) [5](#source-5)

[FACT] The guard also admits `activity`: an operator box watches every
operation record of its own space, notes and explanations included, and
another space is refused ([activity view](activity-view.md)). [28](#source-28)

[FACT] The standard box commands let an authorized operator request a key
from any existing account in its space. The value can reach a box it creates
or recreates. Per-box selection controls ordinary recipients. Account secret
administration remains host-only. [4](#source-4) [26](#source-26)

[FACT] Provisioning creates a random container-incarnation directory beneath
`/run/yoloctl/operators/`, mounted read-only at `/run/yoloctl/operator` in that
box. The socket listener supplies identity; client metadata only supplies
routing. Authorization checks the current declaration's effective grant, a
running container, identity/incarnation labels and its exact read-only endpoint
bind at request admission. Box and attach commands and box edit apply also
recheck the grant once the native mutation lock is held, before effects.
In-flight commands are not periodically re-authorized; ordinary stream,
controller and lifecycle cancellation still applies. A copied binary or
same-account peer inherits no endpoint. [4](#source-4) [5](#source-5) [6](#source-6)
[23](#source-23)

[FACT] Host and operator mutations use the same running reservations and recheck
them at the effect gate; ended interrupted outcomes hold nothing. Availability
never grants authority. Operator refusals omit other receipts and principals.
No option or method acknowledges an outcome. [24](#source-24) [5](#source-5)

[FACT] Replacement/removal retires old registrations. Fixed root controller startup
first restores the verified native account bind, including after a guest reboot;
workers and recovery verification never mount it. [25](#source-25) It reconstructs volatile endpoints from container labels, native boxes from their
incarnation and qualification labels; a box it cannot restore gets a notice and
never stops controller startup. Helpers are directory
binds, allowing an atomic executable replacement to appear in an existing box;
old executable copies still fail the exact-bundle handshake. No admin/session
socket, whole data disk or account-wide credential token is mounted into the
operator. [4](#source-4) [6](#source-6) [7](#source-7)

[FACT] Relative workdir/mount sources translate through the caller container's
actual binds to granted host paths. Ephemeral/private-account paths cannot be
promoted to host shares. The shared service verifies protected roots and live
grants; a symlink in the name stays as typed. Operators cannot copy across spaces; the host
can transfer a source declaration snapshot between running controllers.
[4](#source-4) [8](#source-8)

[FACT] The embedded guidance lives in the read-only yoloctl skill set of every
box with the operator grant. Discovery links are installed in Codex's
administrator skill location, Claude Code's managed skill location and
`/home/sandbox/.agents/skills/yolo-space-operator`.
[1](#source-1) These locations follow the cited upstream documentation;
the live smoke checks directory writes and read-only guidance, not that
every future agent release discovers or follows the skill. Guidance is advice;
server authorization is independent of it. [6](#source-6) [9](#source-9)
[10](#source-10) [11](#source-11) [27](#source-27)

[FACT] The guidance includes structured `--box-use` interaction with shared
agent sessions and the existing PTY/passthrough procedure. Peer activity is
advisory; installed guidance itself grants no session authority.
[9](#source-9) [17](#source-17)

[FACT] Tests cover the shared command inventory, flag fidelity, caller-path
mapping, stopped/replaced endpoint rejection, admitted-command survival after
grant changes, refusal of new requests and explicit cancellation. The
isolated live script exercises helper calls, denied scopes, concurrent writers,
controller restart, grant removal, offline errors and VM replacement.
[3](#source-3) [12](#source-12) [13](#source-13)

[FACT] The agy launcher links the mounted helper guidance into its global
`~/.gemini/antigravity-cli/skills/yolo-space-operator` location as the sandbox user.
After installing the renamed link, the launcher removes the old account
symlink if it points to the same managed guidance. The launcher is part of
every agy image recipe, so the change also affects agy boxes without the grant.
An absent helper after revocation leaves an inert link; it never grants authority.
[14](#source-14) [30](#source-30) [31](#source-31)

[FACT] Pi discovers the existing user `.agents/skills` mount. No Pi-specific
mount or account-directory mutation is needed. Its local-provider runtime
fixture checks that the operator skill is advertised in the actual CLI model context.
[15](#source-15)

[FACT] OpenCode discovers the operator skill through the existing .agents/skills
mount. Its local-provider smoke checks discovery by the real CLI; authorization
continues to come from the controller grant. [16](#source-16)

[FACT] The same operator exec target checks apply to running exec discovery,
completion and attachment. The protected managed chat server's exec inventory
and viewers are unavailable to operators. Interactive input to a privileged
box can act as VM root. [32](#source-32)

[FACT] A saved trigger uses ordinary same-space operator operations. Its
authority comes from the current disk, declaration and saved entry. The
inherited connection carries proof from the controller. A trigger can read
the receipts of its child admissions in that controller generation. [33](#source-33) [34](#source-34)

## Sources

1. <a id="source-1"></a> [internal/features/features.go](../../internal/features/features.go#L143) — built-in operator installation recipe.
2. <a id="source-2"></a> [internal/capabilities/capabilities.go](../../internal/capabilities/capabilities.go#L146) — operator filesystem grant.
3. <a id="source-3"></a> [cmd/yoloctl/controller_test.go](../../cmd/yoloctl/controller_test.go#L191) — CLI fidelity, authority and path tests.
4. <a id="source-4"></a> [cmd/yoloctl/controller_operator.go](../../cmd/yoloctl/controller_operator.go#L31) — authorization, provisioning support, warnings and path translation.
5. <a id="source-5"></a> [internal/controller/server.go](../../internal/controller/server.go#L340) — `ServeConn`: trusted principal, request admission and execution cancellation.
6. <a id="source-6"></a> [internal/agentbox/live.go](../../internal/agentbox/live.go#L389-L406) — operator mounts and incarnation labels.
7. <a id="source-7"></a> [internal/operator/endpoint.go](../../internal/operator/endpoint.go#L58) — registration lifecycle and endpoint provisioning.
8. <a id="source-8"></a> [cmd/yoloctl/controller_client.go](../../cmd/yoloctl/controller_client.go#L112) — shared frontend routing and cross-space copy.
9. <a id="source-9"></a> [assets/embed.go](../../assets/embed.go#L19) — embedded BoxOperatorSkill.
10. <a id="source-10"></a> [OpenAI skills documentation](https://learn.chatgpt.com/docs/build-skills) — administrator scope `/etc/codex/skills`, consulted 2026-09-30.
11. <a id="source-11"></a> [Claude Code skills documentation](https://code.claude.com/docs/en/skills) — managed Linux skills path, consulted 2026-09-30.
12. <a id="source-12"></a> [internal/controller/protocol_test.go](../../internal/controller/protocol_test.go#L491-L603) — admitted-command survival, new-request refusal and explicit cancellation regressions.
13. <a id="source-13"></a> [scripts/smoke/controller-operator.sh](../../scripts/smoke/controller-operator.sh#L3) — isolated runtime gate.

14. <a id="source-14"></a> [Antigravity adapter](agy.md) — native installation, auth and runtime contracts.

15. <a id="source-15"></a> [Pi adapter](pi.md) — install, state, provider and runtime contracts.

16. <a id="source-16"></a> [OpenCode adapter](opencode.md) — native runtime, account and validation contracts.
17. <a id="source-17"></a> [Box-use](box-use.md) — shared-agent interaction contract.
18. <a id="source-18"></a> [Creation preset](../../cmd/yoloctl/agentbox_operator.go#L5-L37) — maintained list and `applyOperatorCreatePreset`.
    [Chat feature](../../internal/features/airc_runtime.go#L11-L17), [AIRC installed binaries](../../internal/features/airc.go#L160-L165).
19. <a id="source-19"></a> [Create command](../../cmd/yoloctl/agentbox.go#L1182-L1394) — shared handler, validation, workdir and flag registration.
20. <a id="source-20"></a> [Preset regressions](../../cmd/yoloctl/agentbox_operator_test.go#L17) — decoded controller requests, saved settings, validation and real Cobra completion.
21. <a id="source-21"></a> [Operator chat boundary](operator-chat.md) — allowed administration, participation and protected human server.
22. <a id="source-22"></a> [Privileged development boxes](privileged-boxes.md) — host-started launch boundary.
23. <a id="source-23"></a> [cmd/yoloctl/controller_operator.go](../../cmd/yoloctl/controller_operator.go#L416-L426) — `revalidateOperator`, called under the lock by `registerSpaceOperations` and box edit apply.

24. <a id="source-24"></a> [internal/controller/holds.go](../../internal/controller/holds.go#L1) — `heldError`, `loadHolds` and dependency intersections.

25. <a id="source-25"></a> [Controller entry](../../cmd/yoloctl/controller_internal.go#L170) — `runControllerInternal`, `loadControllerActionRuntime`; internal/controller/runtime.go:`PrepareRuntimeForLifecycle` and `prepareRuntimeStorage`.
26. <a id="source-26"></a> [Box secret resolution](../../internal/agentbox/secret_injection.go#L146-L166) — request uses the selected account and profile.
27. <a id="source-27"></a> [Box skills](box-skills.md) — exact skill set, mount and discovery links.
28. <a id="source-28"></a> [Operator CLI command guard](../../cmd/yoloctl/controller_mounts.go#L200-L244) — local recipe and activity allowlist.
29. <a id="source-29"></a> [Registered box operations](../../cmd/yoloctl/controller_internal.go#L110-L118) — inventory, exec and attach.
30. <a id="source-30"></a> [Antigravity launcher](../../helpers/agy-launch/src/main.rs#L65-L97) — native-account discovery link and its rename.
31. <a id="source-31"></a> [Antigravity image recipe](../../internal/features/agy.go#L5-L13) — links the mounted launcher.
32. <a id="source-32"></a> [Exec view authorization](../../cmd/yoloctl/exec_view.go#L65) — `checkExecTarget` under the native lock for discovery, completion and subscription.
33. <a id="source-33"></a> [Private controller route](../../internal/controller/trigger_proof.go#L67).
34. <a id="source-34"></a> [Visibility per admission](../../internal/controller/operation_views.go#L17).
