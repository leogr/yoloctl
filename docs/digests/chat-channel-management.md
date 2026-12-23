# Channel management in Chat

Verification: `d483bbbde3441d5414b7229aa994f94891cb60cb` and accompanying changes; re-read cited symbols when changing behavior. Enrollment extraction anchors re-read at `df91933d7` and accompanying changes.
Live access re-read at `2b9b74d69` and accompanying changes.
Chat allocation and membership paths re-read at `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes.

[FACT] In a host TUI's chat view the side panel has a **Manage…** row under Your call and Pinned; a
box's TUI offers none, since one of its reads, `box.run-target`, is host-only. It opens one dialog that lists the active channels, then
the archived ones. A channel opens its **Team**: each member with
"coordinator" when it is a channel operator that also holds
`yolo.space.operator` (or which half it is missing), its declared box role
from `box role show`, whether it joined (unknown until this view has seen
that channel's roster, and again after this client leaves or is kicked), and the other channels it is in. A long detail wraps under its column. A
role read answers only the Team visit that asked. A member opens **Box
details**, which repeats its role.
An archived channel opens with its last readers picked, for **Restore** or
**Purge history**. #space offers no Archive, and an unfinished archive,
restore or purge is named with `chat ensure` as its remedy while no lifecycle
action is offered. [1](#source-1) [2](#source-2)

[FACT] In rooms using live access, Team shows joined session counts, grant
and pending invitation state separately. Invite is available for absent
grantees. Manage and CLI show the same grants, unlisted joined accounts and
other readers when opening or closing a channel. Confirmation binds the
disk, room, native channel ID and server lifecycle UUID. Add and Remove
also carry the member and declaration IDs. Create and Restore pass all
reviewed member/declaration pairs to the child. Manage reads the child’s
confirmed or partial result before refreshing current facts. [10](#source-10)

[FACT] Every effect first shows a confirmation that names it, with Cancel
focused; Esc, Cancel and a held Enter run nothing. Add box names the #space
access an enrollment gives and the box's other channels. Remove keeps the box
and its other channels. Destroy names every channel it leaves, each channel
left with no other coordinator, and the container data that is lost. Start of
a privileged box adds the host Start card's warning about root in the space
VM. A long confirmation scrolls with the keys while Cancel keeps focus, and
both Restore routes start from the archived channel's last readers. Readers
of a new or restored channel are boxes already in the room; the others are
named, to be added with Add box, which enrolls them. The affected box shows its chat layout remedy when needed. [2](#source-2) [9](#source-9)

[FACT] A confirmed action runs one step at a time and works out the next one
from facts read again after each, so a stopped setup resumes by the same
action: a declared box is enrolled first, then added at the fresh generation,
and an enrolled box is only added. [8](#source-8) The member must carry the box's
declaration ID. Added means the server's applied generation equals the
desired one with the member in the channel. A run is bound to the room,
channel ID and declaration the person confirmed (for a template box, the one
its create made); a fresh generation is accepted, but a replaced room, channel
or box gets no further step. Each reply carries its action's token, so a late
reply never finishes another action, and the dialog does not close while a
step runs. A step that succeeded runs once: when a later read shows someone
changed it, the dialog says so instead of repeating it. A template preview
reaches only the form that asked (its channel and form token); one for a form
left since is dropped. Buttons wrap onto more rows rather than drop off. The
list follows its selection after a key or a new page; the wheel moves only
the view. Review takes the highlighted box. A page whose channel or box is gone (after a purge or destroy)
gives way to the nearest page that still applies. A lost or unread outcome runs
nothing more until a fresh read. [3](#source-3) [2](#source-2)

[FACT] **Create box from template** previews the box with the host's `box
create … --manifest-only --preview --json` and lists every resolved setting
with its origin, including each egress grant with its hosts, ports, programs
and whether encoded slashes are allowed. It then declares the box with
`--expect-preview` (no container). Team templates include enrollment and the
default invitation in the create receipt. An extra selected channel receives a
separate grant only when the reviewed membership is still current and access
is missing. Starting it is its
own step, `box start BOX`, in Box details; the child has no terminal, so it
attaches to nothing. Start’s confirmation
describes unattended agent startup, account and quota use, session triggers
and the privilege warning when it applies. A detached agent startup failure
exits nonzero after the box action and reaches Chat as the child diagnostic. [2](#source-2)
[4](#source-4) [5](#source-5) [7](#source-7)

[FACT] For a failed or refused Start, Manage shows the child diagnostic and waits for a new read of current box state before allowing another action. No step is replayed. [2](#source-2) [5](#source-5) [7](#source-7)

[FACT] Each step runs as the CLI command a person could type, as a child of
the view's binary with the view's own authority, carrying the snapshot's
`--expect-room`, `--expect-generation` and, for an existing channel,
`--expect-channel`. Destroy carries the same ⚠ Confirm claim as a command
card's popup (declaration ID and destroy losses), so the worker's under-lock
check refuses a replaced box; it needs the host window's disk. Start carries
the claim of a command card's `box start` (by name, with the disk of the chat's
space): a box that would now start
privileged is refused unless the dialog showed that warning. A user-status
exit is a refusal; any other failure is an unknown outcome. [5](#source-5)

[FACT] The facts are `chat channel list --json`, `chat status --json` and
`box list --json`, run the same way, plus each declaration ID and privileged
fact from `box.run-target`, read 64 names at a time. A box is enrolled when an unrevoked member identity carries
its name; that identity's box ID is kept apart so a mismatch refuses the add.
A box counts as a space operator when it is a channel operator anywhere, as
channel operators are derived from that capability. [6](#source-6)

## Sources

1. <a id="source-1"></a> [Snapshot and coordinator](../../internal/chatui/manage.go#L213) — `ManageSnapshot`, `Coordinator`; the panel row in `viewRows` (roster.go), opened by `openPanelItem` (panel_focus.go); tests in manage_test.go.
2. <a id="source-2"></a> [Dialog](../../internal/chatui/manage_view.go#L834) — `manageView`, `manageButtons`, `confirmDestroy` and the other confirmations, `manageResult`; tests in manage_view_test.go.
3. <a id="source-3"></a> [Next step](../../internal/chatui/manage.go#L266) — `addProgress`, `nextAddStep`; tests in manage_test.go.
4. <a id="source-4"></a> [Template page](../../internal/chatui/manage_template.go#L114) — `confirmCreateBox`, `templatePreviewAsk`; `TestManageCreateFromTemplate`.
5. <a id="source-5"></a> [Host side](../../cmd/yoloctl/chat_manage.go#L28) — `manageStepArgv`, `manageStartClaim`, `manageDestroyClaim`, `manageOutcome`, `templatePreviewLines`; tests in chat_manage_test.go and chat_manage_start_test.go.
6. <a id="source-6"></a> [Facts](../../cmd/yoloctl/chat_manage_read.go#L48) — `readManageSnapshot`, `manageSnapshotOf`; the hooks in chat_view.go; `TestManageSnapshotRead`.
7. <a id="source-7"></a> [Lifecycle session tail](../../cmd/yoloctl/agentbox.go#L341-L416) — `maybeAutoAttachOrStartSession`.
8. <a id="source-8"></a> [Enrollment](../../cmd/yoloctl/chat_runtime.go#L376-L424) — `enrollBox` membership admission, publication, application and invitations.
9. <a id="source-9"></a> [Connect eligibility](../../cmd/yoloctl/chat_enroll_connect.go#L27-L101) — the explicit connection path. `manageRun` and `manageResult` carry the final stderr diagnostic for a failed step.
10. <a id="source-10"></a> [Manage child access results](../../cmd/yoloctl/chat_manage_access.go#L26) — `runManageAccessStep`; `cmd/yoloctl/chat_manage_read.go` (`manageSnapshotOf`) and `internal/chatui/manage_access.go` (`ChannelModePreview`, `confirmChannelAccessMode`).
