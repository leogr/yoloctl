# Upgrading a space

Verification: `b54fc365f39f3319e9fd680789ed8318d84e45bb` and accompanying changes; VM replacement check `e3b21585fc6a31b400f01455a70838d8ebdbabb7` and accompanying changes. Box review and selected-build messages re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes. Environment redesign source verified at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes. Updated lifecycle behavior verified at `7fc8530fa9815fd7f871dc7ec58d44464543e4af` and accompanying changes. Restart extraction anchors re-read at `df91933d7` and accompanying changes.
Consent output verified at `4a7f243c50b789b0b5dc67363c924b07fc097ca0` and accompanying changes.
Helper family and source drift verified at `95999f36` and accompanying changes.
Grouped recreation consent verified at `f6875dff5535607cef2c90008104a62fed9d493f` and accompanying changes.
Changed-declaration remedy verified at `63b6cc1b` and accompanying changes.
Host replacement review verified on `e1b039dc` and accompanying changes.
Compatibility-repair upload sentence verified on `821761474` and accompanying changes.
Image comparison, replacement completion, diagnostics and chat retirement checked at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.
Detached startup during chat data replacement checked on `e8d8ec2b74f57cc36d2b076a5fd7f7a36b24e2e7` and accompanying changes.
Lifecycle anchors re-checked at `ae8cc5a2` and accompanying changes.
The chat move on both adapters and the reserved server name's row verified at `017926b0a` and accompanying changes.
Lima chat retirement advice verified at `7aad61197cc4` and accompanying changes.
Failed Lima VM replacement advice verified at `37110f51262c` and accompanying changes.

Paired invitation upgrade verified at `3394ea212` and accompanying changes.

Stopped-space upgrade verified at `c8c93f5c935f88c305dd02f6f83f8f71aa9870e8` and accompanying changes.
Chat room check before the controller update verified at `e1b039dc9` and accompanying changes. Applicable VM remedy verified at `df91933d7` and accompanying changes; comparison diagnostic visibility verified at `0af62275` and accompanying changes.

Stopped recreation and detached startup checked on `e8d8ec2b` and accompanying changes, including chat data startup tree `8c4c7a53`.

Older-controller drain verified at `cc47f7f92e43347b68d4856b4315b0ee93ec0bc6` and accompanying changes. A drain without its own bound verified on `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes.
Stable text declaration upgrade and final stops verified on `df91933d70c1c43e769e7f112271a3415307ebf3` and the accompanying foundation and upgrade changes.

[FACT] Host-only `space upgrade [SPACE]` resolves the space like `space start`.
It selects the invoking build, with the existing VM compatibility, separate VM
recreation consent and controller startup checks. The host lifecycle lock is
released before box planning, prompts or requests. [1](#source-1) [6](#source-6)

[FACT] An older yoloctl put the shares at their paths on the computer: in the VM's
saved settings (Lima's `lima.yaml`, Firecracker's specification) such a mount has
no mount point, or one equal to its location. This build gives them
[places of their own](folder-mounts.md). So upgrade first offers a new VM, with the
question and the replacement of the VM compatibility repair. No second VM question
follows. Any end but a yes leaves the space as it was, with a nonzero result.
`space start --update-controller` ends with the same sentence before it starts or
selects anything. After a yes a stopped VM boots once more with the shares at the
old places, for the chat check: its controller and containers need them there. An
unfinished VM image update is named first, as for every command. [59](#source-59)

[FACT] After the VM compatibility check and before the controller update,
upgrade and install advice use the same read-only comparison of images
and container-stack pins. Upgrade also checks the Lima chat profile. A Firecracker VM matches when its recorded image is this build's
published default image. A Lima VM matches when its effective container-stack
archives and declared chat profile match this build's template pins. Upgrade
reports unproved archives and other Lima template differences as not detectable. It
compares without booting, preparing or downloading media. For a mismatch,
upgrade shows the reason and recreate command and asks once, default No, on
terminal input and stderr. After consent and chat review, it runs the ordinary
VM replacement (with `--update-vm-image` on Firecracker) and continues with box
review. A no warns with the command and keeps success unless the retained-room
check below returns an error. No terminal, EOF or another answer leaves it
outstanding with a nonzero result.
The answer is read byte by byte, so later box answers stay unread. This
question, the one asked for a chat room below and the VM compatibility repair
warn before the answer that the database may change for uploads and access.
The copy command uses `space export --stop` from the space's selected build.
[9](#source-9) [10](#source-10) [38](#source-38)

[FACT] Before a controller switch, upgrade inspects the retained native chat
room with the selected controller handshake and the build's read-only reader.
On either adapter the guest checks the installed server and client and
reports the service writer when present. On Lima the reader asks
systemd itself: the installed program can be of an earlier yoloctl that has no
answer. After returning to v0.5.0 on Lima, this read can succeed and the
upgrade can still stop later when it tries to retire chat for VM replacement.
That refusal retains the old VM and names `space stop`, `space recreate` and
`space upgrade`, in that order. Once the old Lima VM is gone, a new one that
fails names `space start --update-controller`; an upgrade then names
`space upgrade` again. [26](#source-26) A Lima VM recorded as
provisioned before the chat profile counts as predecessor media without a
probe. A room still on its old server box, or with a recorded move, is a move:
its old container is observed only for ownership (stopped or absent is valid)
and its socket is never used. A Firecracker VM whose image has no chat programs,
as in v0.5.0, counts as predecessor media too. A missing program from an
installed Lima profile fails inspection. A known predecessor without invitation support,
and every move, require the existing VM choice; a move's reason is "this
space's chat room moves to the VM service, which needs this build's VM". A
saved channel lifecycle must settle on the retained build before controller
selection or VM removal, except in a move, which carries it to the service.
Both checks read the pending state from the native ledger. An unverified writer or distribution ends the switch. An active room
with matching media can continue without another VM question. A prepared,
enabled room with invitations and upload IDs keeps the current build with a
nonzero result when the VM comparison did not establish this build's media.
If replacement was offered, the remedy is to rerun upgrade in a terminal and
accept VM recreation. If the comparison failed, the remedy is to resolve the
reported comparison problem before retrying upgrade. At this refusal, quiet
and error-only output shows the comparison problem once at error level. A
space without a VM skips the retained check. The original bundle and generation remain
selected on a decline, missing answer or failed read. [38](#source-38)
[39](#source-39) [41](#source-41) [43](#source-43)

[FACT] While the space runs another build, the first retained read asks the
installed companion for its `version --json`. The answer only names the program
in the refusal of a blocked member; without it the upgrade goes on. The source
selection is rechecked under the lifecycle lock. [48](#source-48)

[FACT] While the space runs another build, the retained member check reports an
active member without any box of its name, or whose box uses the removed
Gemini agent. A custom agent named `gemini` is not reported. The host ends the
upgrade with one command, `chat revoke` or `box edit`, for the installed copy
of the space's own build, or for its release to download. The general refusal
stays for a development build that is not installed, a space already on this
build, an unreadable declaration and another box with the member's name.
[58](#source-58)

[FACT] Before chat migration, the selected controller projects stored box YAML
into schema 2, dropping unknown settings and unknown explicit feature
names after a successful catalog read. A declaration still in schema 1 that
names `yolo.chat.skill` gets `yolo.team` in the same write, after any way to this
build; one in schema 2 never does. The base image's earlier name is stored as
the current one, without a line of its own. The reserved server
is left to its existing move. One locked, strictly validated write per
changed box publishes the result and reports the box and changed feature names.
Ordinary reads and imports remain strict. A failed validation retains the
original and names its corrective edit. The host reads every custom feature,
then every custom capability and agent, before upgrade selection. The first
file that cannot be read, or the first feature or capability that uses a
built-in name, stops the upgrade with its host path and its remedy. An agent
file with a built-in name is ignored. Agents come last because the previous
build cannot read one that is already corrected. The selected controller
repeats the check of the features.
[49](#source-49) [50](#source-50) [56](#source-56)

[FACT] Only upgrade converts `agent_session.resume` to `agent_session.default`.
It maps `last` to `keep`, `never` to `new` and `manual` to `unmanaged`.
Omission stays unset. Import refuses an archive with a schema 1 box.
A controller update skips the restart offer if any box needs conversion.
Standalone recreation checks the same inventory before advising starts.
[54](#source-54)

[FACT] For Pi and OpenCode, new saves require `provider/model` for a
nonempty model. Upgrade and import preserve a bare key and report its
correction. With `keep` or `new`, upgrade defers a restart or leaves an
approved replacement stopped. An unmanaged launch ignores the stored
request. [55](#source-55)

[FACT] The upgrade's retained chat inventory uses the typed view without the
prospective team addition. It observes old folder moves even when the new
Codex requirements constraint prevents publication. Proof-only VM retirement
uses this view, and conversion strictly reloads its target. After declaration
publication and service/access work, a kept declaration whose identity matches
a conversion target blocks that batch before consent reuse or movement. The
worker keeps other readable declarations available to the independent service
move. A selected host corrective edit validates the replacement and preserves
the original name, space, agent and declaration ID or its absence, without
applying runtime changes. Only the removed Gemini agent may be replaced, by an
agent that validates. Conflicting identities require the original
declaration and matching data from a consistent backup.
[49](#source-49) [50](#source-50) [51](#source-51)

[FACT] With the selected pair, upgrade backs up the retained room with the
writer stopped or uses the backend migration's verified backup. It checks
schema 12, the exact applied generation, digest and channel identities, and
authenticates the retained human. The native ledger then stops rendering
channel member lists. Existing IDs and grants are retained, and continuing
participants receive the previous seed hint. After applying and verifying the
new ledger, upgrade can carry the approved folder targets across its own
one-generation change on the same room and disk. Cold service starts and
explicit service restarts of continuing legacy rooms require this upgrade.
Plain ensure checks before publishing roles or a new file limit. An existing
writer can still settle authorized lifecycle work. Fresh rooms and
independent imports keep their first-start paths. [42](#source-42) [44](#source-44) [45](#source-45) [46](#source-46)

[FACT] On Firecracker and Lima, the chat migration moves a room still on its
old server box to the VM service before the box review (see
[VM chat service](chat-service.md) for the move). A moved room reports that
chat now runs as a VM service and its pre-migration backup was retained; a
room that never ran reports only that it now uses the VM service. After chat
migration succeeds, upgrade announces the box review for the space. The full
selected controller build appears at debug level. [6](#source-6) [47](#source-47)

[FACT] The controller update drains the running controller before installing
this build, also after a No. A released protocol-2 controller (v0.1.0 to
v0.3.0) refuses this build's hello with exit 2 before reading any request; only
then the host sends that one drain again in protocol 2, with the same bundle,
space and generation, `MatchHello`'s identity checks and no protocol-3 request
field. The old controller answers once its drain has finished, so its
operations end first. This build's controller drains for as long as the
upgrade waits, and Ctrl+C leaves the space open. Every released controller
(v0.1.0 to v0.5.0: `control.drain` in `internal/controller/server.go` at each
tag) instead ends its own drain after two minutes and stays in maintenance.
Its answer to the next upgrade's first ping is then "controller is in
maintenance". That upgrade ends there and advises `space stop` and
`space upgrade` once running work is done. Every other request keeps the exact
protocol-3 handshake. [14](#source-14) [15](#source-15) [58](#source-58)

[FACT] The upgrade combines the controller's box inventory, managed room status
and full drift in groups of at most 64 declared boxes. Each group's drift
view has one partial-data minute on one shared inventory, and reads each box's
upgrade target as soon as that box's own drift is resolved, so a slow box
cannot hide a healthy one. A box not resolved within the minute remains
outstanding with its evidence unavailable; the others keep their rows. The plan leaves
missing containers unmaterialized and reports unavailable state and orphans.
[2](#source-2) [3](#source-3)

[FACT] Upgrade treats a verified older runtime, helper or installed allocation
as a build migration, including on stopped boxes. It reads typed reasons even
when saved settings account for the leading drift. For native helpers, omission
selects Rust, a family change shows both helpers, and older source or dependency
identity within a family explains replacement. Compiler-only changes keep the
existing allocation. Boxes declaring `yolo.chat.skill` and created before the fixed chat layout
are reviewed even without a membership or a room. Unavailable evidence leaves
the box outstanding. [2](#source-2) [3](#source-3) [11](#source-11) [12](#source-12)
[13](#source-13) [24](#source-24)

[FACT] Invocation authorizes holder-bound restarts for compatible stale
sessions. Replacement and policy restart consent require terminal input and
stderr. The first replacement question lists all eligible rows, including
their loss and privilege effects. The review stays visible when ordinary
notices are filtered. `all` approves that displayed set and Yes
approves the named box. A build migration question warns the named box might
fail to work. A saved edit alone uses the neutral question on a running box.
For a stopped box with only saved edits, upgrade gives a follow-up command.
Running boxes with only port drift get the named reconcile command.
[2](#source-2) [7](#source-7)

[FACT] A pre-native box goes straight to the replacement decision, even with a
stale holder. Declining a replacement keeps its container; a running one is
stopped at the end of the upgrade.
The host matches the declaration shown to the drift target and rechecks every
approved row before dispatch. It binds the shown sibling names and native
directory identities for any ordinary chat folders that need to move.
A changed declaration or run leaves the action
outstanding with `yoloctl space upgrade SPACE`. VM replacement, chat data
retirement and policy restart consent remain separate. A completed chat move
owns the listed names for that invocation, including a name reused after the
move. An ordinary restart can create a container that vanishes after the last
read. [2](#source-2) [7](#source-7) [18](#source-18)

[FACT] The inspected creation revision supplies migration evidence even when a
launcher capability probe fails. Replacement applies the current workload
environment defaults. [11](#source-11) [24](#source-24)

[FACT] On a damaged copy of the VM's box programs, a row that would show or
run a box recreate shows the damage sentence and `yoloctl space recreate
SPACE`. The action remains outstanding. [17](#source-17)

[FACT] Upgrade rechecks each approved target and uses the ordinary explicit
recreate path with a worker-side declaration, container and mode binding.
Editing the helper selector after consent changes the declaration hash.
Replacement loses container-only files and keeps workdir, account state and the
separate cache. Privileged
launches retain host-only authority. A stopped replacement completes at
creation and skips session preflight, startup and reporting. [7](#source-7)
Review for a running agent box’s restart or replacement describes unattended
session startup and its saved agent session default. A known detached session failure counts that box
outstanding once, reports its cause and lets approved actions continue.
Upgrade ends nonzero. The chat data migration does the same: it continues with
the other participants, and the review lists each box whose agent did not
start once. A box that is [refused for a shared folder](folder-mounts.md) counts
in the same way in both. Any other migration error still ends it at once. [57](#source-57)
Running agent targets report startup evidence from
the worker, including under quiet and after grouped approval.
A restart without a prior holder also requests that report. [34](#source-34) [35](#source-35) [36](#source-36)
A previously active managed workload runs
again. The exact reserved server declaration is excluded from ordinary recreation
review. An ordinary box with the same server argv is reviewed normally.
[2](#source-2) [4](#source-4) [5](#source-5) [7](#source-7) [8](#source-8) [16](#source-16)

[FACT] A submitted No or blank default-No answer declines replacement. At the
end of a selected upgrade, every verified running old target still requiring
recreation stops through the session-aware stop with its bound declaration,
mode, container ID, start time and PID. This ends its running sessions,
port forwards and tmpfs contents, retaining its conversations and the old
container. A concurrent stop, changed run or
absence permits no retargeting. The service and completed replacements stay
running. Kept declarations need independent runtime evidence before stopping.
For an invalid kept declaration, a successful container list with no matching
container settles absence for the final-stop check while the declaration view
retains its invalid and unknown runtime states. A failed read during inventory
or the locked recheck leaves that run alone
and reports the unresolved stop once. A successful recheck that rules out
recreation leaves the run alone without a stop error.
The output reports confirmed stops separately from completed actions, counts
replacement declines, and names recreation or the applicable stronger remedy.
EOF, unrecognized answers and lack of a terminal leave consent unanswered.
Definite failures retain their original result and allow independent final
stops. Uncertainty, loss of a controller connection or cancellation ends
dispatch without retry. A preselection decline performs no final stops.
[2](#source-2) [52](#source-52) [53](#source-53)

[FACT] After consent to replace a VM, upgrade checks the retained VM under
the host lifecycle lock. It starts a confirmed stopped VM with its saved
settings, initialized disk and selected controller before checking chat.
A running VM keeps its controller. If the ordinary upgrade boot discovers an
OpenShell mismatch, the interactive repair route brings the selected
controller online before offering replacement. When that deployment fails
because the VM already has the program of another build, upgrade names
`space start --update-controller` as the way out. [25](#source-25) [26](#source-26)

[FACT] The retained chat inventory pings the selected controller before
reading the native disk. With a different selected bundle, upgrade runs the
invoking build's verified Linux companion from a private temporary directory.
The read checks both build identities, the selected generation and native
disk under the native space lock. A room still on its old server box omits
the backend in the companion response, matching its native manifest, and
reports the move. A VM-service room reports its saved backend. Upgrade reads the room source before reviewing
participant runtime, declaration and folder identities. Questions run
outside the locks. The approved room generation, runs and folder identities
are rechecked before teardown. Chat No or EOF defers replacement
with exit zero and leaves the old VM running. [18](#source-18) [27](#source-27)
[41](#source-41)

[FACT] Upgrade filters the matching Lima stopped-instance fatal from its
subprocess diagnostics through box review. An eligible connection failure
or a selected deployment failure checks the same disk and deployment for
a confirmed stop. A lost read reply keeps its method, request ID and cause.
Only an uncertain mutation points to its operation receipt. A connection
lost before the first retained inventory request on a verified running VM
gives conditional stop-and-upgrade advice.
[25](#source-25) [28](#source-28) [29](#source-29) [30](#source-30) [31](#source-31)
[32](#source-32) [33](#source-33)

[FACT] A retry keeps the approved running or stopped intent only with a
record of the exact approved container retired by the migration or consumed by its
verified VM replacement. The record lives in the VM's private run directory.
An independent VM replacement leaves no such record. The planner reviews a
missing runtime without proof as already absent, and the worker requires the
same proof before resuming an approved retirement. A participant whose data
is moved and whose approved replacement is present is omitted from a partial
retry. When an upgrade will
resume a retired running participant, it starts the same room's chat service
on either adapter and verifies readiness before applying chat data migration.
Stopped participants stay stopped. A failure keeps its approval for an
explicit retry. Both creation
paths consume the retirement record at dispatch, after preparing the replacement.
[23](#source-23)
After effect admission, the worker qualifies every replacement with the
prepared image and future policy before retiring a runtime. It rechecks the
approved state under the box guard before preserving ordinary folders at the
approved sibling names, moving the legacy member directory and preparing the
AIRC store. Before retirement the worker prepares the session binary for an
approved running agent or active managed workload. A workload that
ended since consent is refused for a new review before its container is removed. Reconcile records its
replacement run and attempts one chat connection. The worker releases the box
session lock, keeps the space lock and starts that session, bound to the
recorded run. A stop before startup leaves it stopped. Stopped replacements finish after verified
creation and preparation. Already absent boxes stay absent. This invocation excludes the
handled names from the later box review. Membership, credentials and server
history are kept. [18](#source-18) [19](#source-19)
[20](#source-20) [21](#source-21) [22](#source-22) [37](#source-37) [40](#source-40)

[FACT] The old client's list of joined channels goes with its container. Before
the worker moves a member's directory it adds the member to
`.controller/chat-invite-moved.json`. The next `chat.ensure`, which the upgrade
calls once after the migration and which opening the chat calls too, invites the
noted members to the channels they have a grant for. A failed invitation is a
warning and stays noted. A member whose declaration is invalid stays noted
without a warning. One without a declaration, membership or grant
drops off, and one moved earlier is never noted again. [23](#source-23) [60](#source-60)

## Sources

1. <a id="source-1"></a> [controller_lifecycle.go](../../cmd/yoloctl/controller_lifecycle.go#L77) — `hostControllerLifecycle`.
2. <a id="source-2"></a> [space_upgrade.go](../../cmd/yoloctl/space_upgrade.go#L236) — `readSpaceUpgradePlan`, `classifySpaceUpgradeBox` (declaration match checked before classifying drift), `runSpaceUpgrade`, `recheckSpaceUpgradeRow`, `confirmSpaceUpgrade`. Tests in `space_upgrade_test.go` include `TestSpaceUpgradeGroupedRecreationConsent` and `TestSpaceUpgradeSkipsChatHandledBoxes`.
3. <a id="source-3"></a> [session_remedy.go](../../cmd/yoloctl/session_remedy.go#L167) — `collectBoxDriftView`.
4. <a id="source-4"></a> [controller_sessions.go](../../cmd/yoloctl/controller_sessions.go#L96) — `ensureControllerChat`, `sessionRestartRequest`, `startRestartedWorkload`.
5. <a id="source-5"></a> [space_upgrade_target.go](../../cmd/yoloctl/space_upgrade_target.go#L124-L163) — `readUpgradeRecreateBinding`, `checkUpgradeRecreateTarget`.
6. <a id="source-6"></a> [space_upgrade.go](../../cmd/yoloctl/space_upgrade.go#L109) — `finishRepairedSpaceUpgrade` and `finishSpaceUpgrade` (migration, box review and debug build selection).
7. <a id="source-7"></a> [agentbox.go](../../cmd/yoloctl/agentbox.go#L3383-L3389) — the stopped recreate returns before the session tail. `recreateAgentbox` records the create-only intent and skips detached session preparation (L3429–3437, L3484–3488, L3504–3506).
8. <a id="source-8"></a> [managed_applier.go](../../cmd/yoloctl/managed_applier.go#L131) — `Recreate`.
9. <a id="source-9"></a> [Upgrade offer](../../cmd/yoloctl/space_upgrade_vm.go#L46-L170) — `compareSpaceVM`, `offerSpaceUpgradeVMRecreate` and `confirmSpaceUpgradeVM`.
   [UpgradeDifference](../../internal/vm/image_comparison.go#L73-L187) uses `firecrackerImageState` and `readLimaStackState`. See `hostControllerLifecycle` in controller_lifecycle.go and `runSpaceUpgrade` in space_upgrade.go.
10. <a id="source-10"></a> [space_upgrade_vm_test.go](../../cmd/yoloctl/space_upgrade_vm_test.go#L1) — Firecracker/Lima selection cases, consent matrix, exit status, and the order before the controller update.
11. <a id="source-11"></a> [space_upgrade_target.go](../../cmd/yoloctl/space_upgrade_target.go#L55-L101) — `readUpgradeTarget` binds the helper check and runtime revision to the inspected container.
12. <a id="source-12"></a> [openshell_native_linux.go](../../internal/agentbox/openshell_native_linux.go#L55) — `OpenShellHelperRecreateReason` checks the inspected release and compares it with the saved choice.
13. <a id="source-13"></a> [helper_pins.go](../../internal/openshell/helper_pins.go#L118) — `EarlierHelper` compares source and dependency identity within the installed family.
14. <a id="source-14"></a> [older_drain.go](../../internal/controller/older_drain.go#L10-L92) — `OlderProtocol`, `RefusedAsOlder`, `DrainOlder`; host use `drainBeforeDeployment` in cmd/yoloctl/controller_deploy.go, called by `startControllerSpaceImpl` through `drainControllerForDeployment`.
15. <a id="source-15"></a> [older_drain_test.go](../../internal/controller/older_drain_test.go#L17-L241) — v0.3.0 wire fixture (strict frame decoding, its `MatchHello`), `TestUpgradeDrainsAReleasedProtocol2Controller`, `TestOlderDrainKeepsTheExactHandshake`, `TestRefusedAsOlderMatchesOnlyTheReleasedRefusal`.
16. <a id="source-16"></a> [Reserved server name](../../cmd/yoloctl/space_upgrade.go#L314-L334) — the room server branch of `classifySpaceUpgradeBox`. Covered by `TestSpaceUpgradeLeavesTheChatServerNameAndRestartsWorkload`.
17. <a id="source-17"></a> [Damaged copy](../../cmd/yoloctl/space_upgrade.go#L367) — `classifySpaceUpgradeBox`. Covered by `TestSpaceUpgradeRowOnADamagedCopy`.
18. <a id="source-18"></a> [Host consent and inventory](../../cmd/yoloctl/space_chat_data_upgrade.go#L90-L368).
19. <a id="source-19"></a> [Controller retirement and replacement](../../cmd/yoloctl/controller_chat_data_upgrade.go#L31-L65) — `runControllerChatDataUpgrade` holds the space lock.
    [`migrateOneChatDataBox`](../../cmd/yoloctl/controller_chat_data_upgrade.go#L258-L344) shares the expected run from allocation through the session start. `TestChatDataUpgradeStartsOnlyTheReplacementSession` covers running agents and workloads, ended workloads (refused when they end after consent), stopped and absent targets and a stop before startup.
20. <a id="source-20"></a> [Verified no-replace directory move](../../internal/managedchat/projection_move_linux.go#L18).
21. <a id="source-21"></a> [VM-local retirement records](../../internal/managedchat/upgrade_retirement.go#L13). `forgetChatRetirementBeforeCreation` clears them at container create dispatch in internal/agentbox/live.go and openshell_create_linux.go.
22. <a id="source-22"></a> [Replacement completion](../../cmd/yoloctl/space_image_update.go#L102-L113). `hostControllerLifecycle` in cmd/yoloctl/controller_lifecycle.go records retirement after Lima replacement.
23. <a id="source-23"></a> [Chat service readiness](../../cmd/yoloctl/space_chat_data_upgrade.go#L448-L501) — `applySpaceChatDataUpgrade` and `TestSpaceUpgradeStartsTheChatServiceBeforeMigratingRunningParticipant`.
24. <a id="source-24"></a> [Runtime recreation advice](../../cmd/yoloctl/session_remedy.go#L193-L272) — `collectBoxDriftView` carries a verified older runtime record into the existing recreate action.
25. <a id="source-25"></a> [Retained boot](../../cmd/yoloctl/space_upgrade_retained.go#L51-L163) — `prepareRetainedUpgradeVM`, `deployRetainedUpgradeController`; `retainedCompanionDiffers` with `TestSpaceUpgradeNamesTheWayOutOfAnEarlierInterruption`.
26. <a id="source-26"></a> [Compatibility repair after boot](../../cmd/yoloctl/controller_lifecycle.go#L185-L208) — `hostControllerLifecycle`. The failed replacement at L354–356 calls `vmReplacementError` (`cmd/yoloctl/space_vm_compatibility.go`), covered by `TestAFailedVMReplacementNamesCommandsThatWork`.
    [Chat retirement](../../internal/vm/chat.go#L41-L62) preserves upgrade refusals and [recovery advice](../../internal/vm/chat.go#L114-L120), covered by `TestLimaChatRetirementRemedy`.
27. <a id="source-27"></a> [Deferred outcome](../../cmd/yoloctl/cli_logging.go#L141-L170) — `cliOperation`.
28. <a id="source-28"></a> [Diagnostic rule](../../internal/vm/controller_stderr.go#L42-L51) — `WithUpgradeDiagnostics`.
29. <a id="source-29"></a> [Lima pipe](../../internal/lima/stderr.go#L129-L163) — `AttachFilteredStderrContext`, `AttachDiagnosticStderr`.
30. <a id="source-30"></a> [Connection recovery](../../cmd/yoloctl/space_upgrade_retained.go#L222-L285) — `spaceUpgradeRequestError`, `spaceUpgradeConnectionError`, `observeSpaceUpgradeFailure`.
31. <a id="source-31"></a> [Request boundary](../../internal/controller/client.go#L176-L227) — `Call`.
32. <a id="source-32"></a> [Same-disk observation](../../cmd/yoloctl/view_space_status.go#L62-L75) — `lookupSpaceStateOnDisk`.
33. <a id="source-33"></a> [Receipt creation during admission](../../internal/controller/server.go#L273-L289).
34. <a id="source-34"></a> [Agent review](../../cmd/yoloctl/space_upgrade.go#L708) — `spaceUpgradeSpecificEffects`; `reportSpaceUpgradeRow` and `confirmSpaceUpgrade` show it before approval.
35. <a id="source-35"></a> [Lifecycle session tail](../../cmd/yoloctl/agentbox.go#L336-L417) — a known detached session failure returns its cause and typed result after the box action.
36. <a id="source-36"></a> [Restart report flag](../../cmd/yoloctl/controller_sessions.go#L131-L147) — also sent without a previous holder.
    [`upgradeRecreateRequest`](../../cmd/yoloctl/space_upgrade_target.go#L103-L114) requests the report for running agent targets.
37. <a id="source-37"></a> [Create-only finish](../../internal/agentbox/openshell_create_transaction.go#L178-L189) — preparation and inactive verification,
    with the [inactive check](../../internal/agentbox/openshell_create_linux.go#L400-L412), [shared predicate](../../internal/agentbox/stopped_creation.go#L24-L32) and [privileged creator](../../internal/agentbox/live.go#L488-L509).
38. <a id="source-38"></a> [Chat room check](../../cmd/yoloctl/space_upgrade_chat_room.go#L15-L128) — `checkSpaceUpgradeChatRoom` (the move reason and applicable VM remedy), `keptSpaceUpgrade` and `chatUploadsVMSentence`.
39. <a id="source-39"></a> [Chat room decision tests](../../cmd/yoloctl/space_upgrade_chat_room_test.go#L42-L296) — predecessor, matched pair, failed read, exact VM remedies on decline, EOF, no terminal and comparison failure (cause visible once at normal, quiet and error levels), and `TestSpaceUpgradeRetainedRC5BoxReachesVMReplacement`.
40. <a id="source-40"></a> [Folder preservation](../../internal/managedchat/participant_folders_move.go#L19) — `PreviewParticipantFolderMoves`, `CheckParticipantFolderMoves`, `PreserveParticipantFolders` and `VerifyLegacyFolderMoves`. `internal/boxdata/preserve_linux.go` moves to the approved sibling without replacing it. Verified against `e1b039dc` and accompanying changes.
41. <a id="source-41"></a> [Retained chat reader](../../cmd/yoloctl/space_upgrade_chat_inventory.go#L46-L185) — backend encoding and `Move`, selected handshake, private inspector and native inventory identity checks;
    [`collectRetainedChatInventory`](../../cmd/yoloctl/space_upgrade_chat_inventory.go#L335-L471), [guest profile and unit inspection](../../internal/vm/guest/chat.go#L39-L60), [`inspectRetainedChatWriter`](../../cmd/yoloctl/space_upgrade_chat_inventory.go#L494-L552) and [`requireSettledRetainedChat`](../../cmd/yoloctl/space_upgrade_chat_inventory.go#L554-L559). `TestRC5LegacyRoomJourney` in chat_rc5_journey_test.go runs the real encoder and host selection for an AIRC rc.5 room on both adapters.
    [Missing program](../../internal/vm/guest/chat_test.go#L14-L34) checks the two outcomes.
42. <a id="source-42"></a> [Verified access switch](../../cmd/yoloctl/chat_access_upgrade.go#L100) — `upgradeManagedChat`, `publishChatAccessUpgrade` and `advanceApproval`.
43. <a id="source-43"></a> [Installed program probe](../../internal/vmguest/chat_invite_probe_linux.go#L16) — `InstalledChatFeatures`.
44. <a id="source-44"></a> [Ledger transition](../../internal/managedchat/access_upgrade.go#L8) — `UpgradeInviteAccess`.
45. <a id="source-45"></a> [Service ensure and start](../../cmd/yoloctl/chat_service.go#L152-L260) — `guardContinuingChatEnsure` checks before settings publication. `startManagedChatService` checks before rendering or starting the writer.
46. <a id="source-46"></a> [Explicit restart](../../cmd/yoloctl/chat_restart.go#L105) — `restartManagedChatService` checks the upgrade requirement before the service preflight and retirement.
47. <a id="source-47"></a> [Move result](../../cmd/yoloctl/chat_access_upgrade.go#L100-L172) — `upgradeManagedChat` returns `ServiceMoved` or `Reservation` from `migrateChatRoom`; `finishSpaceUpgrade` in space_upgrade.go prints the notices.

48. <a id="source-48"></a> [Source selection](../../cmd/yoloctl/space_upgrade_declarations.go#L29-L91) — `observeSource`, `bindUpgradeSelection`; `TestSpaceUpgradeGoesOnWithoutTheEarlierProgramsAnswer`. installed handshake and private inspector in space_upgrade_chat_inventory.go (`cmd/yoloctl/space_upgrade_chat_inventory.go:L110-L163`).
49. <a id="source-49"></a> [Typed upgrade projection](../../internal/agentbox/upgrade.go#L53-L163) — `ProjectUpgradeManifest`, `LoadUpgradeView`; `TestEveryWayToThisBuildEndsWithTheSameBoxes`.
    [Trigger action projection](../../internal/trigger/trigger.go#L283-L357) — `ProjectUpgradeManifestTriggers` through `projectUpgradeInputs`.
50. <a id="source-50"></a> [Declaration worker and publication](../../cmd/yoloctl/controller_declarations_upgrade.go#L47-L249) — `runControllerDeclarationUpgrade`, `upgradeOneDeclaration`, `publishUpgradedDeclaration`. corrective host editor (`cmd/yoloctl/controller_declarations_repair.go:L21`).
51. <a id="source-51"></a> [Participant preview](../../cmd/yoloctl/space_upgrade_chat_inventory.go#L318-L471) — `readRetainedChatSnapshot`, `collectRetainedChatInventoryWithRetirements`. kept-target check (`cmd/yoloctl/space_chat_data_upgrade.go:L108-L140`), proof and strict conversion (`cmd/yoloctl/controller_chat_data_upgrade.go:L59-L173, L233-L311`). `TestRetainedUpgradeFrozenCodexParticipants`.
52. <a id="source-52"></a> [Final upgrade stops](../../cmd/yoloctl/space_upgrade_stop.go#L98-L367) — `runControllerUpgradeStop`, `boundUpgradeStop`, `finishUpgradeStops`. selected continuation and review (`cmd/yoloctl/space_upgrade.go:L120-L243`), `runSpaceUpgrade` (L454 onward). Bound stop steps in `cmd/yoloctl/box_stop_result.go:L115-L188`.
53. <a id="source-53"></a> [Kept declarations](../../cmd/yoloctl/space_upgrade_declarations.go#L269-L374) — `runUpgradeReviewInventory` and `readUpgradeReviewInventory`. See runtime evidence and locked recheck in `cmd/yoloctl/space_upgrade_stop.go:L371-L409, L162-L187` and `TestUpgradeStopWorker`, `TestUpgradeKeptInvalidDeclarationFinalStopAbsence` in `cmd/yoloctl/space_upgrade_worker_linux_test.go`. Verified on `2c77ef47dfce1702bd9252861516443cf093f3c7` and accompanying changes.
54. <a id="source-54"></a> [Box conversion](../../internal/agentbox/session_schema.go#L69-L135) — `upgradeSchema` and `ParseUpgradeManifest`. See `internal/spacearchive/state.go:L311-L339`, `cmd/yoloctl/controller_sessions.go:L261-L324` and `recreationAdvice` in that file. Verified on `017c060ea` and accompanying changes.
55. <a id="source-55"></a> [Provider requirement](../../internal/agentbox/model_request.go#L26-L64) — `ValidateModelProvider` and `ModelNotice`. See `upgradeOneDeclaration` in `cmd/yoloctl/controller_declarations_upgrade.go:L117`, `prepareImportedSpaceWith` in `cmd/yoloctl/space_archive.go:L521` and `cmd/yoloctl/space_upgrade.go:L312-L435`. Verified on `017c060ea` and accompanying changes.
56. <a id="source-56"></a> [Custom file check](../../cmd/yoloctl/space_upgrade_declarations.go#L93-L154) — `checkUpgradeCatalogs`, `loadUpgradeFeatures` and `upgradeFileRepair`, called first by the host upgrade in `cmd/yoloctl/controller_lifecycle.go:L117`. See `TestSpaceUpgradeRefusesUnusableCustomFilesFirst` and `TestSpaceUpgradeNamesCustomAgentsLast`.
57. <a id="source-57"></a> [Agents not started](../../cmd/yoloctl/controller_chat_data_upgrade.go#L70-L214) — `runChatDataUpgradeLocked` and `migrateChatData` collect them; `runSpaceUpgrade` lists them. See `TestChatDataUpgradeContinuesAfterOneAgentCannotStart` and `TestSpaceUpgradeListsMigratedAgentThatDidNotStart`.
58. <a id="source-58"></a> [Member block and maintenance advice](../../cmd/yoloctl/space_upgrade_member_block.go#L20-L100) — `findUpgradeMemberBlock`, `selectedProgram`, `memberBlockError` and `maintenanceAdvice`, used by `readRetainedChatInventory` and `retainedChatReadError`; the controller's words are `InMaintenance` in internal/controller/older_drain.go. See `TestSpaceUpgradeMemberBlockNamesTheBuildOfTheSpace`, `TestSpaceUpgradeMemberBlockRevokesTheMemberItNames`, `TestSpaceUpgradeSaysTheMemberBlockOfTheVM`, `TestSpaceUpgradeNamesTheWayOutOfMaintenance` and `TestRetainedChatUpgradeReviewsOrdinaryFoldersBeforeRemoval`. Verified on `4870cc3db` and accompanying changes.
59. <a id="source-59"></a> [Shares at old places](../../cmd/yoloctl/space_vm_compatibility.go#L31-L138) — `renewVMAtOldPlaces` and `offerSpaceVMRecreate`.
    [SharesAtOldPlaces](../../internal/vm/compatibility.go#L21-L28) reads `InstanceMounts` in internal/vm/vm.go. See `prepareRetainedUpgradeVMFor` in space_upgrade_retained.go and tests in space_old_places_test.go.
60. <a id="source-60"></a> [Invitations of moved boxes](../../cmd/yoloctl/chat_import_invites.go#L36-L93) — `noteMovedInvite`, called by `migrateOneChatDataBox`, and `inviteMovedMembers`, called at the end of `chat.ensure`. See `TestMovedBoxesAreInvitedOnce`, `TestMovedBoxesThatCannotBeInvitedDropOff`, `TestInvitationWaitsForAnUnreadableBox`, `TestInvitationTakesOneReadingOfTheBoxes`, `TestChatEnsureInvitesImportedBoxesLast` and `TestChatDataUpgradeStartsOnlyTheReplacementSession`. Verified on `7b500c775e5b` and accompanying changes.
