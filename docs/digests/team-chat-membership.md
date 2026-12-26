# Team-mode chat membership

Verification: `b2f297bed451d60fb132cc93b90ac8c72e03cbfa` and accompanying review fixes; launch-only Codex changes verified at `c449b6f58` and accompanying changes.

[FACT] Only a real agent in effective `yolo.team` mode automatically enrolls
when created, copied or edited into team mode, including an agent-kind change. The same creation path handles
manifest-only requests. Start, restart, recreate, reconcile, upgrade and an
unchanged mode never enroll or invite. A previous revocation for the same box
ID wins over automatic enrollment until an explicit `chat enroll`. An active
member with that ID is reused. A stale active name gives the exact member-ID
remedy. A saved trigger cannot create a member or invitation, even through a
profile's required features. [1](#source-1) [2](#source-2)

[FACT] The interactive host asks to start managed chat only after the read-only
box request resolves and validates. The setup request's absent-room expectation
is checked under the room mutation guard. The follow-up box request binds the
new room, disk, generation and reviewed declaration, plus the old declaration
and runtime for a mode change. Unattended requests need explicit `chat ensure`
first. Template previews show enrollment and the default invitation or the room
prerequisite, in the preview digest. [3](#source-3) [4](#source-4) [5](#source-5)

[FACT] The locked team switch plans replacement before changing membership.
Entering with an existing container saves the declaration, removes the old
container, confirms absence, enrolls through the shared enrollment function,
and recomposes the policy before creating the replacement. Entering with no
container enrolls directly after save and stays declaration-only. Leaving team mode, including an edit to agentless,
validates the proposed policy without the exact member that will be revoked,
applies that revocation while the old declaration exists, saves the new
settings, then replaces once. [1](#source-1) [6](#source-6) [7](#source-7)

[FACT] Enrollment keeps its saved member, publication and invitation outcomes
through failures. Box operations report their reached effects, including
separate membership save/application, invitation and container/session/client
state. The session start report marks the listener unknown when it selected a
starter, including for a reused member. Otherwise the listener is skipped.
An unconfirmed invitation or a failed observation after a completed invitation
requires inspection. Pending publication names `chat ensure` followed by the
missing `chat channel add` grant. A failed release of the former Codex projection after a committed
declaration write keeps the declaration effect done and gives the missing
explicit enrollment step if a first membership was planned. A retained Codex
declaration saves without consulting its requirements publication. A failure before
retirement keeps the warning about permissions the previous container can
still use, with the team recovery remedy. [8](#source-8)
[6](#source-6) [9](#source-9) [12](#source-12) [13](#source-13) [14](#source-14) [15](#source-15)

[FACT] Manage's team-template creation receives the saved box ID, new member
ID and default invitation result. A further selected channel gets a request
only if its reviewed identity remains current and the grant is missing. A
pending invitation, an existing grant and a joined session are shown separately.
No container is created during this declaration-only flow. [10](#source-10)
[11](#source-11)

## Sources

1. <a id="source-1"></a> [Mode switch and enrollment](../../cmd/yoloctl/chat_team_membership.go#L30) — `planTeamMembership`, `teamMembershipFor`, `enrollSaved`, `revokeBeforeSave`, `prepareTeamBoxChange`.
2. <a id="source-2"></a> [Revocation query](../../internal/managedchat/model.go#L93) — `RevokedOnly`.
3. <a id="source-3"></a> [Host setup and binding](../../cmd/yoloctl/chat_team_setup.go#L116) — `prepareTeamBoxWorker`, `reviewTeamBoxSetup`, `checkTeamChangeBinding`.
4. <a id="source-4"></a> [Room setup dispatcher](../../cmd/yoloctl/chat_runtime.go#L67) — `runControllerChatRuntime`, `ExpectAbsent` checked after acquiring the space guard.
5. <a id="source-5"></a> [Resolved template preview](../../cmd/yoloctl/box_template.go#L492) — `buildTemplatePreview`, `requireTemplatePreview`.
6. <a id="source-6"></a> [One replacement](../../cmd/yoloctl/agentbox_reconcile.go#L1053) — `applyBoxChange` and membership hook.
7. <a id="source-7"></a> [Replacement hook](../../cmd/yoloctl/managed_applier.go#L101) — `createReplacement` checks absence before calling the request's hook.
8. <a id="source-8"></a> [Durable member outcome](../../cmd/yoloctl/chat_runtime.go#L370) — `enrollOutcome`, `enrollBox`.
9. <a id="source-9"></a> [Effect status](../../cmd/yoloctl/chat_team_result.go#L21) — `teamBoxOutcome`; `teamEffectStatus`, `declaration`, `enrollment`, `listenerStarted`.
10. <a id="source-10"></a> [Manage creation receipt](../../cmd/yoloctl/chat_manage_access.go#L104) — `manageManifestReceipt`, `runManageCreateStep`.
11. <a id="source-11"></a> [Manage follow-up](../../internal/chatui/manage_template.go#L119) — `confirmCreateBox`.
12. <a id="source-12"></a> [Team recovery](../../cmd/yoloctl/chat_team_membership.go#L270) — `teamEnrollmentFailure` uses recorded invitation outcomes.
13. <a id="source-13"></a> [Declaration write](../../internal/agentbox/agentbox.go#L794-L863) — `SavedDeclarationError`, `Config.Save` separates completed YAML from later projection-release failure.
14. <a id="source-14"></a> [Session start report](../../cmd/yoloctl/lifecycle_events.go#L137) — `reportSessionStarted` records the selected listener starter.
15. <a id="source-15"></a> [Retained permissions](../../cmd/yoloctl/chat_team_membership.go#L443-L483) — `warnRetainedTeamPermissions`, `teamAllocationFailure`.
