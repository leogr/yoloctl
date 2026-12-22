# Session persistence boundaries

[FACT] Linux and macOS hosts install a Linux build of the full CLI into the
VM as the session holder. Bundles verify the guest-selected amd64/arm64 artifact
against hashes linked into the host. Standalone Linux builds can use themselves
when compatible with the guest; macOS uses the Linux companions. Explicit space start/update installs the selected bundle before the controller
admits commands. Every attach requires that matching controller; active holders
keep their own executable inode and independent lifetime.
[1](#source-1)

[FACT] A VM-side holder owns the managed agent SSH child and PTY independently
of attach clients. On an agent box, start, restart and direct recreate try
to start the session even with `--no-attach` or without a terminal. Detached
launch failure exits nonzero with its cause when the box action succeeded. Public reconcile, `box set`, `box edit`, port commands and the pre-native recreation remedy request a detached session after successful agent container allocation. Create and copy
start a new agent box's session detached with `--no-attach` or without a
terminal; at a terminal the attach owns the only start. The
restart and upgrade loops report the worker’s startup evidence per agent.
Holder state and wake listening are separate observations. [35](#source-35)
Detaching a client preserves a living holder/session; later
attachment restores native terminal state and joins ordered live events. Holder loss cannot
adopt the existing child. Markers/tombstones distinguish known completion from
uncertain loss. [1](#source-1) Once an attach's setup is authorized, a client
that leaves or is signalled cannot cancel it: the holder may finish starting
afterwards, and a client timeout is no proof of a failed launch; inspect
`box session` or the request ID instead of retrying. When owned setup starts
a stopped native box or creates a missing container, each forward inventory
read during start or create preflight has a two-minute fail-safe. Expiry
fails qualification before engine start or creation. After the attachment
starts, one signal is forwarded to it and ends it (the ordinary detach,
status 0); a second ends the client unconditionally. [16](#source-16)
[FACT] Inside a box the bundled sandbox's signal broker delivers a mediated
`kill` before answering it, and its listener lets a signal interrupt and
restart that call, so one `kill` can arrive twice; both copies name the broker
as sender. A second copy ends an attach client with status 2 instead of the
forwarded detach. The product is unchanged; the signal regressions send their
one signal as a thread-directed `tgkill`, which arrives once. The mechanism and the unpatched
listener flags are recorded in [22](#source-22).

[FACT] When an ordinary box omits its helper selector and still runs Go, a new
interactive managed session offers recreation with the saved declaration.
Declining continues the request. Joining the live holder skips the question.
An accepted recreation carries the launch override to its worker.
An agentless override or a tracked override on a profile without a session block
skips both the helper and ordinary drift offers. [20](#source-20) [22](#source-22)

[FACT] A fresh session in an existing container refuses verified recipe-image
drift before launch, with explicit inspect/recreate guidance. Existing live
holders remain attachable; inspection failure is not evidence of stale image,
and genuine agent exit statuses are preserved. A managed attach refused by an older holder shows the controller’s drift-specific remedy in its pane. [20](#source-20)

[FACT] `box attach --exec ID` watches an already running exec named by
`box session`. Shared exec replay and live-only viewing use the initiating
client’s mirror. When the exec has no PTY, its terminal viewer starts a new
line at the first column on LF. Redirection preserves the original bytes.
This path does not start a holder or change managed session state. [30](#source-30)

[FACT] New sessions receive the launching host's bounded terminal name/version
for application preferences. Reattaching preserves the running process's original
environment; terminal identity does not change VT capability/query ownership.
For `box exec`, forwarding that identity preserves command lookup and literal
argument boundaries, including for shell builtins. [10](#source-10)

[FACT] Multiple attachments remain interactive; any client's resize applies.
Each viewer has a bounded output queue and independent writer. A slow or
disconnected viewer cannot hold the output lock or stall healthy viewers;
overflow closes its transport rather than silently dropping terminal bytes.
Final output precedes the known exit status within a shared shutdown budget.
[5](#source-5)

[FACT] With --agent-session-default=keep, yoloctl asks for the box’s conversation when
available and requests a new one otherwise. With --agent-session-default=new,
it requests a new conversation on each launch. With
--agent-session-default=unmanaged, the agent chooses the conversation, model
and effort. Your extra arguments do not change the setting. Use
--agent-session=keep, --agent-session=new or --agent-session=unmanaged to
override any default for one launch. Start and attach leave a running box up.
They join a live session without applying or saving the override. Set
agent_session.default to keep, new or unmanaged. A box without this setting
uses keep. A template or copy can supply a default. Use
--agent-session-default= to clear it. A launch override changes neither the
declaration nor any copies.
Claude assigns an ID on a new tracked launch. Codex, Antigravity, OpenCode and
Pi learn their IDs from the agent. Pi reports its saved transcript UUID.
[12](#source-12) [33](#source-33)

[FACT] Launches bind to their holder by a launch token. A dispatch without matching evidence
stays dispatched until a holder, exit or proven end resolves it. A new request
retires the previous target as part of the fresh reservation. Before a keep
resume allocation, confirmed absence of the saved Claude file selects a fresh
ID with a recorded reason and notice. Unavailable storage refuses the request.
A retry can reuse an eligible undispatched fresh allocation. A proven in-app
switch changes the eligible target. A nonzero resume exit without a matching
report does not itself select a fresh conversation. The saved default applies
after a policy restart or container replacement. [12](#source-12) [17](#source-17)
[21](#source-21) [23](#source-23)

[FACT] Claude can carry both fields of its last complete
selection for that conversation. Codex restores a thread natively. Its
allocation writes base and team content. A managed launch refreshes that
file after target selection, contributing the box settings only for
fresh requests. Package updates defer publication until launch. Claude
and Pi pass fresh settings as native options. Pi sends the provider and
remaining model ID separately. Personal arguments follow all managed
arguments for these adapters and agy, without filtering.
The agent chooses the effective values. Reattaching and resuming a saved
Pi UUID leave new requests for a fresh launch. [25](#source-25)

[FACT] The built-in OpenCode 2 profile starts `opencode --standalone --auto`.
A resume inserts `--session ID` before these defaults. OpenCode chooses
the model on resume. [29](#source-29)

[FACT] Show, session, inspect and Chat use the same verified launch attribution.
Untracked launches also collect available reports. A stopped box can retain
its last-launch sample with each group’s time. A complete model and effort
read compares independently with the originating request and the current
saved settings. The resulting reasons appear in views and do not affect
lifecycle. Inspect shows the saved request, the holder’s launch selection
and later reports. Clearing saved settings leaves the attributable report
visible. [14](#source-14) [25](#source-25)

[FACT] A shared account can have several conversations. A model report alone does not
identify a conversation to resume.
Records stay on the space disk across space recreate but are not exported.
An imported box has no previous record, and a fresh tracked launch assigns
or learns its own ID. `box session NAME` reads the record without changing
it. An undecidable holder probe shows as unknown. [12](#source-12) [25](#source-25)
[17](#source-17) [21](#source-21) [23](#source-23)

[FACT] Starting or resuming a managed agent verifies its installed solo
or team prompt and uses the installed role. Attaching to an existing
holder keeps that process. A legacy container supplies no new prompt.
[32](#source-32)

[FACT] A team manager or coordinator launch publishes a selector with the
box, project root, role, adapter and prompt versions. Its reminder hook
combines changed team files (including channel notes), overdue entries, skill
and startup version mismatches, findings and the largest file in one block
with independent memory for each cause. Any
`SessionStart`, and for agy a changed process or checkpoint, resets that
conversation's memory. [32](#source-32) [36](#source-36) [37](#source-37)

[DERIVED] The reminder skips its scan while file status, known link targets,
folder listings, selector and local date match the stored inputs. An in-place
edit keeping size and every timestamp can leave the change unseen until
another observed input changes or a reset. A Firecracker host
share reports whole-second modification times, so a same-size edit within the
second of the last read can match; the change time each mount reports is
unverified. [37](#source-37) [38](#source-38)

[FACT] Default interactive attachment uses the shared renderer, including a
standalone view without tabs/palette. Full native snapshots preserve screen,
history and input state; only the holder answers terminal queries. Effects
such as bells and clipboard writes occur live, never from snapshot restoration.
`--passthrough` offers a limited, query-filtered UTF-8 transcript using the host's
renderer. Its bounded replay cannot reconstruct a complete old screen; opaque
extensions are omitted. Both modes can coexist without duplicate query replies.
Both report a locally invalid zero-sized grid with its measured dimensions and
advice to set a nonzero terminal size and attach again; they preserve received
exit statuses and distinguish genuine holder-stream loss.
[5](#source-5) [6](#source-6)

[FACT] `box attach --box-use` adds a structured managed frontend alongside
interactive and passthrough viewers. Agents request bounded text observations,
wait for changes and send text/keys into the same session. Advisory peer-input
activity supports collaboration without ownership locks or priorities.
Complete focus reports in a focus-only packet do not count as peer input. This
view follows canonical geometry and exposes no desktop integrations.
[8](#source-8)

[FACT] `box use` opens the same structured attachment for finite requests and
batches, preserving session/client identity and peer observations before
detaching. Observation revisions belong to an attachment; finite waits obtain
a local baseline instead of borrowing a revision from an earlier invocation.
The replica can report the rendition of the text suffix at a visible cursor,
and a change in that evidence advances the attachment's revision.
`sent` means the holder queued all of that attachment's input bytes, not that
the application read or executed them. [8](#source-8)

[FACT] Session control sockets/state are outside agent-mounted paths. The holder
rewrites titles for all clients and filters clipboard writes out of replay.
Title templates and agent icons are chosen at holder start. Templates containing
`{agent-icon}` remove a matching leading agent icon before composition.
An initial title uses the template with an empty `{title}` before output or
attachment; later agent updates replace it. `{title}` alone disables this seed.
[1](#source-1)

[FACT] A read-only stats request reports the holder's PTY output and accepted
input counters for `space view`. It requires the exact build and admits no
viewer, so sampling never changes the session. [11](#source-11)

[FACT] The private protocol also carries bounded user-initiated PNG uploads
and single-view browser requests. The holder uses confined SSH to create guest temporary files and helpers.
An image operation has its own connection to the holder's sandbox endpoint,
so ending the operation leaves the terminal connected. The session socket
stays outside the workload. Host approval/clipboard reads stay in the managed frontend, outside
VT replay and snapshots. Passthrough remains terminal-only. [7](#source-7)

[FACT] It also carries one approved browser reply: the view's submission,
the box's answer in bounded chunks and a cancel. The approval belongs to
the view that chose Receive and ends with it. [27](#source-27)

[FACT] Runtime stop/recreate must clean holder and session artifacts consistently.
A TUI tab owns a local CLI subprocess; closing an attach tab detaches, while
an arbitrary exec/editor tab does not inherit a persistent-agent guarantee.
[2](#source-2) [3](#source-3)

[DERIVED] Three observations establish different things: container running,
holder/agent live, and persisted history readable by a new process. Do not use
successful replay as proof of storage integrity. The native-state smoke has a
separate fresh-process history oracle. [1](#source-1) [4](#source-4)

[FACT] An agentless session runs `session_command` when configured, otherwise
the login shell. Changes take effect on a subsequent session start. Normal
yoloctl detach preserves such a workload, for example `aircd`, through the
existing holder.
[9](#source-9)

[FACT] A new OpenShell holder resuming the tracked thread of an enrolled box
with the Codex adapter arms the packaged AIRC subscriber for that saved UUID by default.
The box can opt out or override the installed role's default wake mode. A valid
pending batch alone does not prevent it. Fresh sessions
and the new-session recipe keep their own
arming. [34](#source-34)

[FACT] The packaged AIRC Codex adapter delivers batches through one persistent
subscriber. Its default queues input for a later turn; a separately selected
app-server mode starts idle input or steers the exact active turn, preserving
submission uncertainty without replay. Approval routing remains untested. Plain
wait/read remain available.
[9](#source-9)

[FACT] Agent boxes bind a capped per-box tmpfs at `/run/yoloctl/agent`, with one
sandbox-owned directory for each tracked generation or holder-scoped untracked
launch. Hook and status line reports
written there are agent-reported evidence read without following links, with
health shown separately; container creation binds it and old containers stay
unobserved. [13](#source-13)

[DERIVED] A report under `gen-N` means "written into launch N's directory",
not "written by launch N's agent": the generation is a copyable environment
string and the directory is writable by every sandbox-UID process.
[13](#source-13)

[FACT] A tracked launch carries its generation. Untracked reports bind to
the matching holder without creating a conversation target. Reports are read
against that scope and retain model and effort together when both are
available. Main-session tracked reports can decide the resume outcome once
and update the last observed conversation. A divergence appears as a switch.
A missing optional report does not block launch, but an unverifiable bound
root or foreign bind refuses it.
In a drained space shutdown, the controller also attempts to save each
box’s remaining reports to the native disk, including those from previously
stopped boxes. Views read observations without mutation. The Pi extension reports the
current model and thinking level together when available. Tracked launches
also report conversation details.
After a stop, the time beside a report tells you when the agent supplied it. A
past request for input is no longer active. yoloctl records model and effort
together. It shows the selected level or, when the agent uses its default, the
level from the agent’s model list if known. If a full report gives a model but
no level is available, you see `default`. That word alone says nothing about
the effort used for a turn. After a change it can take another report to show
both. Activity and plan usage can still appear separately. [14](#source-14) [33](#source-33)

[FACT] A box's views also show its own plan and session reports. The chat's
inventory, the space view and `account show --json` carry one plan reading per
space, container account and agent: the newest that any existing container
observed, named by its box. No view asks a provider for it. [26](#source-26)

[FACT] A profile's reporter (`session.observe.push`) is one of its required
features, so every box of that agent composes it and an existing box gains it
with its next recreate; Claude's is a managed status line, which also runs the
user's own status line, plus async identity and state hooks. The main status
line can identify the conversation after earlier start reports rotate out. Claude reports
working/idle, permission/input/dialog waits and API failures through those
hooks. A matched AskUserQuestion reports waiting for input. A final failure for the
current user prompt can carry a cause classified by the profile. Reminders
leave that failure in place. Unknown notifications report nothing. Print-mode Claude sessions
report no model, effort or context [15](#source-15). agy's reporter is the status line in the
account's own settings; its profile learns the conversation from that line and
requests a resume with `--conversation`. A verified complete
selection can supply one combined model label before personal arguments.
[25](#source-25) A
reported ID does not verify the resume [17](#source-17) [18](#source-18). Codex's
daemon refresh can classify the exact tracked turn after it fails. An
attempt or a retry supplies no cause. [28](#source-28)

[FACT] OpenCode 2's full TUI pairs a user prompt accepted into the inbox
with the confirmed foreground root. Both reports carry the same TUI process
ID, message ID and event time. A bare picker change keeps the last saved target.
The next launch with `keep` requests that target by exact ID. The managed TUI
also reports available state, selected model, effort, context and running
version. [12](#source-12) [29](#source-29) [31](#source-31)

[FACT] A managed launch reads its box's start mode from the box's record. A
box created by this version runs a fixed launcher as its supervisor's main
process; the holder attaches to it and hands it the launch once, and the
launched command becomes the main process (its exit is the box's). A
privileged box's main session is marked on its endpoint. A box created before
warns and is offered recreation; a stopped box with a marker and no holder
records its lost launch before a fresh start. The agent daemon reaper is
gone. [19](#source-19) A pre-native box's live session can still be attached,
but its revival or any new run is refused with the recreation remedy and,
at a terminal, one recreation question only for that typed known refusal with
a read showing it stopped (never after a lost or uncertain result).
[24](#source-24)

## Sources

1. <a id="source-1"></a> [Holder, protocol and replay evidence](../digests/sessions.md).
2. <a id="source-2"></a> [Session-aware teardown](../digests/lifecycle.md).
3. <a id="source-3"></a> [Local terminal child lifecycle](../digests/terminal-rendering.md).
4. <a id="source-4"></a> [Persisted-history regression](../digests/account-storage.md).
5. <a id="source-5"></a> [Authoritative terminal and compatibility limits](../digests/session-replay.md).

6. <a id="source-6"></a> [Managed frontend and private transport](../digests/session-views.md).
7. <a id="source-7"></a> [Host integration boundary](../digests/host-integrations.md).
8. <a id="source-8"></a> [Collaborative box-use interface](../digests/box-use.md).
9. <a id="source-9"></a> [AIRC session lifecycle](../digests/airc.md).

10. <a id="source-10"></a> [Terminal identity and selection preferences](../digests/terminal-selection.md).
11. <a id="source-11"></a> [Observed box activity](../digests/box-activity.md).
12. <a id="source-12"></a> [Agent conversation identity](../digests/agent-conversations.md).
13. <a id="source-13"></a> [Agent observation substrate](../digests/agent-observation.md).
14. <a id="source-14"></a> [Agent reports in conversation tracking](../digests/agent-reports.md).
15. <a id="source-15"></a> [Claude status line and hook reporter](../digests/claude-reporter.md).
16. <a id="source-16"></a> [Owned attach setup and client loss](../digests/attach-setup.md).
17. <a id="source-17"></a> [Following agent conversation switches](../digests/conversation-following.md).
18. <a id="source-18"></a> [Antigravity status line reporter](../digests/agy-observation.md).
19. <a id="source-19"></a> [Stop-box start modes](../digests/stop-box.md).

20. <a id="source-20"></a> [Session remedies](../digests/session-remedies.md) — fresh-session image guard.
21. <a id="source-21"></a> [Tracked agent launches and settlement](../digests/agent-launches.md).
22. <a id="source-22"></a> [OpenShell compatibility](../digests/openshell-compatibility.md) — mediated signal delivery and listener flags.
23. <a id="source-23"></a> [Saved conversation presence](../digests/resume-file-presence.md).
24. <a id="source-24"></a> [Pre-native boxes](../digests/pre-native-boxes.md).
25. <a id="source-25"></a> [Model and effort on resume](../digests/resume-model-effort.md).
26. <a id="source-26"></a> [Shared plan readings](../digests/plan-sharing.md).
27. <a id="source-27"></a> [Browser reply relay](../digests/browser-reply.md).
28. <a id="source-28"></a> [Agent state and failure labels](../digests/agent-state.md).

29. <a id="source-29"></a> [OpenCode conversation resume](../digests/opencode-resume.md).
30. <a id="source-30"></a> [Running exec attachment](../digests/exec-attach.md).
31. <a id="source-31"></a> [OpenCode foreground observation](../digests/opencode-observation.md).
32. <a id="source-32"></a> [Per-box startup instructions](../digests/box-skills.md).
33. <a id="source-33"></a> [Pi managed resume](../digests/pi.md) — saved UUID, startup evidence and image rollout.

34. <a id="source-34"></a> [Codex resume listener](../digests/codex-resume-listener.md).
35. <a id="source-35"></a> [Agent conversations and detached startup](../digests/agent-conversations.md).
36. <a id="source-36"></a> [Team roles](../digests/box-templates-roles.md) — built-in role bodies and the facts selector.
37. <a id="source-37"></a> [Team file reminder](../digests/team-board.md) — selector checks, status comparison, events and resets.
38. <a id="source-38"></a> [Share attributes](../../internal/vmshare/share.go#L74-L83) — `attributes` sends the modification time in whole seconds; verified at `1f405f25`.
