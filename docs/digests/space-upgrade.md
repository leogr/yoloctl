# Upgrading a space

Verification: `b54fc365f39f3319e9fd680789ed8318d84e45bb` and accompanying changes; VM replacement check `e3b21585fc6a31b400f01455a70838d8ebdbabb7` and accompanying changes. Box review and selected-build messages re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes. Environment redesign source verified at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes. Updated lifecycle behavior verified at `7fc8530fa9815fd7f871dc7ec58d44464543e4af` and accompanying changes.
Consent output verified at `4a7f243c50b789b0b5dc67363c924b07fc097ca0` and accompanying changes.
Helper family and source drift verified at `95999f36` and accompanying changes.
Grouped recreation consent verified at `f6875dff5535607cef2c90008104a62fed9d493f` and accompanying changes.
Changed-declaration remedy verified at `63b6cc1b` and accompanying changes.
Chat retirement proof checked on `ff9a68e0` and accompanying changes.
Detached startup during chat data replacement checked on `e8d8ec2b74f57cc36d2b076a5fd7f7a36b24e2e7` and accompanying changes.
Lifecycle anchors re-checked at `ae8cc5a2` and accompanying changes.

Stopped-space upgrade verified at `c8c93f5c935f88c305dd02f6f83f8f71aa9870e8` and accompanying changes.

Older-controller drain verified at `cc47f7f92e43347b68d4856b4315b0ee93ec0bc6` and accompanying changes. A drain without its own bound verified on `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes.

[FACT] Host-only `space upgrade [SPACE]` resolves the space like `space start`.
It selects the invoking build, with the existing VM compatibility, separate VM
recreation consent and controller startup checks. The host lifecycle lock is
released before box planning, prompts or requests. [1](#source-1) [6](#source-6)

[FACT] After the VM compatibility check and before the controller update,
upgrade compares the VM with this build using install advice's read-only
selections. A Firecracker VM matches when its recorded image is this build's
published default image. A Lima VM matches when its effective container-stack
archives and declared chat profile match this build's template pins. Upgrade
reports unproved archives and other Lima template differences as not detectable. It
compares without booting, preparing or downloading media. For a mismatch,
upgrade shows the reason and recreate command and asks once, default No, on
terminal input and stderr. After consent and chat review, it runs the ordinary
VM replacement (with `--update-vm-image` on Firecracker) and continues with box
review. A no warns with the command and keeps success. No
terminal, EOF or another answer leaves it outstanding with a nonzero result.
The answer is read byte by byte, so later box answers stay unread.
[9](#source-9) [10](#source-10)

[FACT] After chat migration succeeds, upgrade announces the box review for
the space. The full selected controller build appears at debug level.
[6](#source-6)

[FACT] The controller update drains the running controller before installing
this build, also after a No. A released protocol-2 controller (v0.1.0 to
v0.3.0) refuses this build's hello with exit 2 before reading any request; only
then the host sends that one drain again in protocol 2, with the same bundle,
space and generation, `MatchHello`'s identity checks and no protocol-3 request
field. The old controller answers once its drain has finished, so its
operations end first. This build's controller drains for as long as the
upgrade waits, and Ctrl+C leaves the space open. Every released controller
(v0.1.0 to v0.5.0: `control.drain` in `internal/controller/server.go` at each
tag) instead ends its own drain after two minutes and stays in maintenance:
wait for its running operation to end, then run `space start` or the upgrade
again. Every other request keeps the exact protocol-3
handshake. [14](#source-14) [15](#source-15)

[FACT] The upgrade combines the controller's box inventory, managed room status
and full drift in groups of at most 64 declared boxes. Each group's drift
view has one partial-data minute on one shared inventory, and reads each box's
upgrade target as soon as that box's own drift is resolved, so a slow box
cannot hide a healthy one. A box not resolved within the minute remains
outstanding with its evidence unavailable; the others keep their rows. The plan leaves
missing containers unmaterialized and reports unavailable state and orphans.
[2](#source-2) [3](#source-3)

[FACT] For a native box, upgrade compares the helper family in the inspected
qualification with the saved choice. Omission selects Rust. The review explains that default when the recorded helper is Go. A family change names
the installed and selected helpers. Within a family, an earlier source or
dependency identity gives the existing earlier-build reason. A compiler-only
change gives neither reason. Both replacement reasons appear as `needs_recreate`
in the upgrade plan and at the named consent prompt. A stopped box gets its reason
and follow-up command. Unavailable helper evidence leaves the action outstanding.
[2](#source-2) [3](#source-3) [11](#source-11) [12](#source-12) [13](#source-13)

[FACT] Invocation authorizes holder-bound restarts for compatible stale
sessions. Terminal input and terminal stderr are required for replacement
and policy restart consent. When two or more replacements are planned, the first
recreation prompt lists them with their reasons, loss and retention, and any
privileged launch or chat effects. `all` approves the displayed replacements
for this run. A yes approves the named box. Other recreation questions use
the individual default-No prompt. VM replacement, chat data retirement and
policy restart consent remain separate. The CLI log format keeps the review
visible with ordinary notices filtered. Replacement review uses the saved
declaration only when its hash matches the drift target. A mismatch leaves
the box outstanding and names `yoloctl space upgrade SPACE`, which plans again
from the changed declaration. Answers precede the first
planned box action. Each approved row is rechecked before dispatch; one that
fails stays outstanding and names `yoloctl space upgrade SPACE`. For running
boxes with only port drift, upgrade prints the named reconcile command. Stopped
boxes with known drift stay stopped without a prompt. Upgrade prints the start
command for saved policy or port changes, or the recreate command if replacement is
required. When the only replacement reason is an old session launcher, upgrade
still restarts a matching stale session in the existing container after declined
or unanswered replacement consent. An ordinary restart can create a container
that vanishes after the last read. The pre-native restart still stops and
refuses the old run, reporting the separate recreation remedy.
[2](#source-2) [7](#source-7)

[FACT] Boxes whose creation record predates workload environment defaults need
recreation. A stopped one stays stopped and shows the recreate command. A
decline leaves the running holder and the existing recreation warning in place.
Upgrade uses the exact container's inspected revision even if its launcher
capability probe fails. The eventual replacement applies the new defaults.
[24](#source-24) [11](#source-11)

[FACT] On a damaged copy of the VM's box programs (the drift reason
`program_set_damaged`), a row that would show or run a box recreate shows the
reason's sentence and `yoloctl space recreate SPACE` instead. It asks no
consent and recreates nothing. A recreate that would restart its stale session
when declined still restarts it, as after no, and lists the space recreation
as outstanding. [17](#source-17)

[FACT] Upgrade rechecks each approved target and uses the ordinary explicit
recreate path with a worker-side declaration, container and mode binding.
Editing the helper selector after consent changes the declaration hash.
Replacement loses container-only files and keeps workdir, account state and the
separate cache. Privileged
launches retain host-only authority. Review for an agent restart or replacement
shows that the box will try to start its session unattended and describes
its conversation policy. A known detached session failure counts that box
outstanding once, reports its cause and lets approved actions continue.
Upgrade ends nonzero. Each actual agent action reports startup
evidence from the worker, including under quiet and after grouped approval.
A restart without a prior holder also requests that report. [34](#source-34) [35](#source-35) [36](#source-36)
A previously active managed workload runs
again. The selected room's server is handled last and restored with one
room-bound ensure that must report ready. Connected clients must reconnect and
re-arm delivery. The chat server's recreate row also says that chat does not
open until then if its program set predates the chat client launcher.
[2](#source-2) [4](#source-4) [5](#source-5) [7](#source-7) [8](#source-8) [16](#source-16)

[FACT] A submitted No or blank default-No answer leaves the action declined.
Upgrade warns and lists its follow-up command, and succeeds if there are no
unresolved actions or execution failures. EOF, unrecognized answers and lack
of a terminal leave consent unanswered. Those actions and unresolved running
box actions are reported separately and give a nonzero result. A lost reply
or other execution failure stops dispatch without retry and preserves the
operation error. An interrupted replacement image build ends the upgrade
without a retry prompt. A later explicit invocation reads state again.
[2](#source-2)

[FACT] After consent to replace a VM, upgrade checks the retained VM under
the host lifecycle lock. It starts a confirmed stopped VM with its saved
settings, initialized disk and selected controller before checking chat.
This adds one boot of the VM and its selected controller. The selected bundle
and generation serve inspection through replacement. A running VM keeps its controller. If the
ordinary upgrade boot discovers an OpenShell mismatch, the interactive
repair route brings the selected controller online before offering
replacement. The chat review runs outside the host lock. It uses exact
declarations and runtime binds, distinguishes absent participants and
rechecks the run and state before teardown. Chat No or EOF defers replacement
with exit zero and leaves the old VM running. [18](#source-18) [25](#source-25)
[26](#source-26) [27](#source-27)

[FACT] Upgrade filters the matching Lima stopped-instance fatal from its
subprocess diagnostics through box review. An eligible connection failure
or a selected deployment failure checks the same disk and deployment for
a confirmed stop. A lost read reply keeps its method, request ID and cause.
Only an uncertain mutation points to its operation receipt. A connection
lost before the first retained inventory request on a verified running VM
gives conditional stop-and-upgrade advice.
[25](#source-25) [28](#source-28) [29](#source-29) [30](#source-30) [31](#source-31)
[32](#source-32) [33](#source-33)

[FACT] A retry keeps running intent only with a
record of the exact approved run retired by the migration or consumed by its
verified VM replacement. The record lives in the VM's private run directory.
An independent VM replacement leaves no such record. The planner reviews a
missing runtime without proof as already absent, and the worker requires the
same proof before resuming an approved retirement. A completed stopped
participant is omitted from a partial retry. When a Lima upgrade will
resume a retired running participant, it ensures the same room and verifies
readiness before applying chat data migration. A failure keeps its approval
for an explicit retry. The legacy Lima room stays box-backed. Both creation
paths consume the retirement record at dispatch, after preparing the replacement.
[23](#source-23)
The worker checks for destination conflicts and prepares every running
replacement's image before retiring any runtime. It then moves the legacy
member directory without replacing the destination and
creates a fresh AIRC store. Replacement runs use the ordinary one-shot chat
connect. Before retirement the worker prepares the session binary for an
approved running agent. When reconcile creates or recreates its container,
the worker releases the box session lock, keeps the space lock, and requests
one detached session on the run reconcile recorded. If that run stops
before session startup, the worker leaves it stopped. Stopped or initially
absent participants keep their state. Membership,
credentials and server history are kept. [18](#source-18) [19](#source-19)
[20](#source-20) [21](#source-21) [22](#source-22)

## Sources

1. <a id="source-1"></a> [controller_lifecycle.go](../../cmd/yoloctl/controller_lifecycle.go#L78) — `hostControllerLifecycle`.
2. <a id="source-2"></a> [space_upgrade.go](../../cmd/yoloctl/space_upgrade.go#L178) — `readSpaceUpgradePlan`, `classifySpaceUpgradeDrift` (declaration match at L343–352), `runSpaceUpgrade`, `recheckSpaceUpgradeRow`, `confirmSpaceUpgrade`. Tests in `space_upgrade_test.go`: `TestSpaceUpgradeGroupedRecreationConsent` and `TestSpaceUpgradeGroupedConsentSkipsDeclarationChangedDuringPlanning`.
3. <a id="source-3"></a> [session_remedy.go](../../cmd/yoloctl/session_remedy.go#L167) — `collectBoxDriftView`.
4. <a id="source-4"></a> [controller_sessions.go](../../cmd/yoloctl/controller_sessions.go#L99) — `ensureControllerChat`, `sessionRestartRequest`, `startRestartedWorkload`.
5. <a id="source-5"></a> [space_upgrade_target.go](../../cmd/yoloctl/space_upgrade_target.go#L108) — `readUpgradeRecreateBinding`, `checkUpgradeRecreateTarget`.
6. <a id="source-6"></a> [space_upgrade.go](../../cmd/yoloctl/space_upgrade.go#L115) — `finishRepairedSpaceUpgrade` and `finishSpaceUpgrade` (migration, box review and debug build selection).
7. <a id="source-7"></a> [agentbox.go](../../cmd/yoloctl/agentbox.go#L2811) — `newAgentboxRestartCmd` and `recreateAgentbox` (L3118).
8. <a id="source-8"></a> [managed_applier.go](../../cmd/yoloctl/managed_applier.go#L79) — `Recreate`.
9. <a id="source-9"></a> [space_upgrade_vm.go](../../cmd/yoloctl/space_upgrade_vm.go#L40) — `readSpaceVMReplacement`, `offerSpaceUpgradeVMRecreate`, `confirmSpaceUpgradeVM`; install_migration.go `firecrackerImageState`, `readLimaStackState`; call site in controller_lifecycle.go `hostControllerLifecycle`; result reporting in space_upgrade.go `runSpaceUpgrade`.
10. <a id="source-10"></a> [space_upgrade_vm_test.go](../../cmd/yoloctl/space_upgrade_vm_test.go#L1) — Firecracker/Lima selection cases, consent matrix, exit status, and the order before the controller update.
11. <a id="source-11"></a> [space_upgrade_target.go](../../cmd/yoloctl/space_upgrade_target.go#L55-L88) — `readUpgradeTarget` binds the helper check and runtime revision to the inspected container.
12. <a id="source-12"></a> [openshell_native_linux.go](../../internal/agentbox/openshell_native_linux.go#L55) — `OpenShellHelperRecreateReason` checks the inspected release and compares it with the saved choice.
13. <a id="source-13"></a> [helper_pins.go](../../internal/openshell/helper_pins.go#L118) — `EarlierHelper` compares source and dependency identity within the installed family.
14. <a id="source-14"></a> [older_drain.go](../../internal/controller/older_drain.go#L10-L92) — `OlderProtocol`, `RefusedAsOlder`, `DrainOlder`; host use `drainBeforeDeployment` in cmd/yoloctl/controller_deploy.go, called by `startControllerSpaceImpl` through `drainControllerForDeployment`.
15. <a id="source-15"></a> [older_drain_test.go](../../internal/controller/older_drain_test.go#L17-L241) — v0.3.0 wire fixture (strict frame decoding, its `MatchHello`), `TestUpgradeDrainsAReleasedProtocol2Controller`, `TestOlderDrainKeepsTheExactHandshake`, `TestRefusedAsOlderMatchesOnlyTheReleasedRefusal`.
16. <a id="source-16"></a> [Chat server recreate notice](../../cmd/yoloctl/space_upgrade.go#L583-L587) — `chatServerRecreateNotice`, added by `spaceUpgradeSpecificEffects` to a chat server row whose action is recreate. Covered by `TestSpaceUpgradeRepeatsLoggedEffectsAtNamedPrompt`.
17. <a id="source-17"></a> [Damaged copy](../../cmd/yoloctl/space_upgrade.go#L258-L272) — `classifySpaceUpgradeBox`. Covered by `TestSpaceUpgradeRowOnADamagedCopy`.
18. <a id="source-18"></a> [Host consent and inventory](../../cmd/yoloctl/space_chat_data_upgrade.go#L62-L316).
19. <a id="source-19"></a> [Controller retirement and replacement](../../cmd/yoloctl/controller_chat_data_upgrade.go#L21) — `runControllerChatDataUpgrade` holds the space lock; `migrateOneChatDataBox` shares the expected run from allocation through detached startup. `TestChatDataUpgradeStartsOnlyTheReplacementAgent` covers startup after connect and a stop before startup.
20. <a id="source-20"></a> [Verified no-replace directory move](../../internal/managedchat/projection_move_linux.go#L18).
21. <a id="source-21"></a> [VM-local retirement records](../../internal/managedchat/upgrade_retirement.go#L13). `forgetChatRetirementBeforeCreation` clears them at container create dispatch in internal/agentbox/live.go and openshell_create_linux.go.
22. <a id="source-22"></a> [Replacement completion](../../cmd/yoloctl/space_image_update.go#L106). `hostControllerLifecycle` in cmd/yoloctl/controller_lifecycle.go records retirement after Lima replacement.
23. <a id="source-23"></a> [Lima room readiness](../../cmd/yoloctl/space_chat_data_upgrade.go#L316) — `applySpaceChatDataUpgrade` and `TestSpaceUpgradeRestoresLimaRoomBeforeMigratingRunningParticipant`.
24. <a id="source-24"></a> [Runtime recreation advice](../../cmd/yoloctl/session_remedy.go#L193-L238) — `collectBoxDriftView` carries a verified older runtime record into the existing recreate action.
25. <a id="source-25"></a> [Retained boot](../../cmd/yoloctl/space_upgrade_retained.go#L48-L122) — `prepareRetainedUpgradeVM`, `deployRetainedUpgradeController`.
26. <a id="source-26"></a> [Compatibility repair after boot](../../cmd/yoloctl/controller_lifecycle.go#L168-L191) — `hostControllerLifecycle`.
27. <a id="source-27"></a> [Deferred outcome](../../cmd/yoloctl/cli_logging.go#L150-L179) — `cliOperation`.
28. <a id="source-28"></a> [Diagnostic rule](../../cmd/yoloctl/controller_lima_stderr.go#L43-L50) — `withSpaceUpgradeDiagnostics`.
29. <a id="source-29"></a> [Lima pipe](../../internal/lima/stderr.go#L130-L164) — `AttachFilteredStderrContext`, `AttachDiagnosticStderr`.
30. <a id="source-30"></a> [Connection recovery](../../cmd/yoloctl/space_upgrade_retained.go#L161-L224) — `spaceUpgradeRequestError`, `spaceUpgradeConnectionError`, `observeSpaceUpgradeFailure`.
31. <a id="source-31"></a> [Request boundary](../../internal/controller/client.go#L172-L223) — `Call`.
32. <a id="source-32"></a> [Same-disk observation](../../cmd/yoloctl/view_space_status.go#L63-L76) — `lookupSpaceStateOnDisk`.
33. <a id="source-33"></a> [Receipt creation during admission](../../internal/controller/server.go#L271-L287).
34. <a id="source-34"></a> [Agent review](../../cmd/yoloctl/space_upgrade.go#L599-L628) — `spaceUpgradeSpecificEffects`; `reportSpaceUpgradeRow` and `confirmSpaceUpgrade` show it before approval.
35. <a id="source-35"></a> [Lifecycle session tail](../../cmd/yoloctl/agentbox.go#L340-L420) — a known detached session failure returns its cause and typed result after the box action.
36. <a id="source-36"></a> [Restart report flag](../../cmd/yoloctl/controller_sessions.go#L134-L150) — also sent without a previous holder. `upgradeRecreateRequest` in space_upgrade_target.go L90 includes the flag for agent replacements.
