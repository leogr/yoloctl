# Team-mode chat membership

Verification: `df91933d70c1c43e769e7f112271a3415307ebf3` and accompanying changes through the stable-text-v1 implementation.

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
state. Listener registration is independently observed. An unconfirmed reply
requires inspection, and a pending publication names `chat ensure` while a
failed invitation names the missing `chat channel add` grant. [8](#source-8)
[9](#source-9)

[FACT] Manage's team-template creation receives the saved box ID, new member
ID and default invitation result. A further selected channel gets a request
only if its reviewed identity remains current and the grant is missing. A
pending invitation, an existing grant and a joined session are shown separately.
No container is created during this declaration-only flow. [10](#source-10)
[11](#source-11)

## Sources

1. <a id="source-1"></a> [Mode switch and enrollment](../../cmd/yoloctl/chat_team_membership.go#L31) — `planTeamMembership`, `teamMembershipFor`, `enrollSaved`, `revokeBeforeSave`, `prepareTeamBoxChange`.
2. <a id="source-2"></a> [Revocation query](../../internal/managedchat/model.go#L93) — `RevokedOnly`.
3. <a id="source-3"></a> [Host setup and binding](../../cmd/yoloctl/chat_team_setup.go#L116) — `prepareTeamBoxWorker`, `reviewTeamBoxSetup`, `checkTeamChangeBinding`.
4. <a id="source-4"></a> [Room setup dispatcher](../../cmd/yoloctl/chat_runtime.go#L67) — `runControllerChatRuntime`, `ExpectAbsent` checked after acquiring the space guard.
5. <a id="source-5"></a> [Resolved template preview](../../cmd/yoloctl/box_template.go#L492) — `buildTemplatePreview`, `requireTemplatePreview`.
6. <a id="source-6"></a> [One replacement](../../cmd/yoloctl/agentbox_reconcile.go#L1014) — `applyBoxChange` and membership hook.
7. <a id="source-7"></a> [Replacement hook](../../cmd/yoloctl/managed_applier.go#L96) — `createReplacement` checks absence before calling the request's hook.
8. <a id="source-8"></a> [Durable member outcome](../../cmd/yoloctl/chat_runtime.go#L360) — `enrollOutcome`, `enrollBox`.
9. <a id="source-9"></a> [Effect status](../../cmd/yoloctl/chat_team_result.go#L21) — `teamBoxOutcome`; recovery in `chat_team_membership.go` `teamEnrollmentFailure`.
10. <a id="source-10"></a> [Manage creation receipt](../../cmd/yoloctl/chat_manage_access.go#L104) — `manageManifestReceipt`, `runManageCreateStep`.
11. <a id="source-11"></a> [Manage follow-up](../../internal/chatui/manage_template.go#L119) — `confirmCreateBox`.
