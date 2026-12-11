# Box templates and roles

Verification: `b7fc61300fb6833eb94e5a30f28d3031c71e3516` and accompanying S4 implementation.

[FACT] Host libraries store user templates at `box-templates/NAME/manifest.yaml`,
with an optional sibling `role.md`, and standalone roles at
`box-roles/NAME/role.md`. Template references are qualified as `builtin/NAME`
or `user/NAME`. `box template list/show/copy` inspect the library or copy an
entry to the host catalog. `box role import NAME FILE` copies the selected
Markdown into the host library. Publication holds the common host catalog lock;
replacement exchanges the complete directory and retains the old group at the
stage for recovery. The worker snapshots a selected group through one
no-follow directory descriptor. [1](#source-1) [2](#source-2)

[FACT] New deployments add the two narrow read-only catalog mounts. A stopped
space started with the new controller can receive the mounts; box commands
never widen host grants. A same-space operator uses the controller's catalogs
without a host config bind. Template settings take precedence over ordinary
defaults. Explicit flags win, including false and cleared collections.
A lone `--session-command=` clears the template's startup argv. After an
executable, the same flag supplies an empty argument.
An explicit `--triggers` list replaces the template's entire trigger list,
including `[]` to clear it. Preview and its digest include the effective list.
[16](#source-16)
Stored host paths are absolute; the existing grant rules still apply. The
template role can be kept, replaced with `--role REF`, or cleared with
`--no-role`. [3](#source-3) [4](#source-4) [5](#source-5)

[FACT] `box create NAME --template REF --preview --json` is read-only and
returns the target and resolved settings, grant origins, network mode, role
and digest. Each feature lists its origins, including the template, explicit
override, operator preset, agent profile or default. Open networking from
`--operator` is credited to the preset. Confined egress lists each effective
capability's policy, host
patterns, ports and applicable binaries. With the same settings,
`--expect-preview DIGEST` checks the
current resolution under the box lock before saving. A stale digest refuses
the write and returns the fresh review. For a declaration without a container,
pass `--manifest-only` to both calls. Starting remains a separate command.
A template does not give the operator a privileged launch route.
[4](#source-4) [5](#source-5) [6](#source-6) [13](#source-13) [15](#source-15)

[FACT] A default role freezes its source, digest and Markdown in the native
box declaration. Creation binds its own read-only role directory at
`/usr/local/share/yoloctl/role`. Supported startup routes point to the role
through the new session's per-box prompt. On a new managed process in a
reused role-bearing container, the controller verifies the current role
bind and retires its obsolete `AGENTS.md`, keeping the role directory and
`role.md`. If inspection does not report the mounts, it directs the operator
to inspect and retry. A reported mismatch gives the recreation remedy.
The startup prompt and team skill have separate opt-outs.
Actual grants govern access. [6](#source-6) [7](#source-7) [8](#source-8)

[FACT] `box role assign` uses current host or same-space operator authority.
It verifies the applied channel ACL and exact channel, member and declaration
IDs under the native space lock. The private room record stores the role apart
from participant bootstrap and keeps the ACL generation unchanged. An absent
container does not bar assignment after the server proves the ACL. Each member
reads its own active roles in the read-only member bind at
`/var/lib/yoloctl/box-data/chat-member/channel-roles.json`, or the legacy
member directory until migration. `box role show` distinguishes the
channel assignment from the default role and reports delivery. A saved role
with pending delivery can be repaired by `chat ensure`. Removing membership
clears the affected role and leaves other channel assignments in place.
[9](#source-9) [10](#source-10) [14](#source-14)

[FACT] Independent import remaps the channel, member and declaration IDs while
retaining frozen role bytes and digests. The imported space can deliver them
without the source role library. The VM chat service reads the strict
room document from its VM start program, so new role-aware declarations need
the matching VM image. [11](#source-11) [12](#source-12) [14](#source-14)

## Sources

1. <a id="source-1"></a> [Qualified library selection](../../internal/boxtemplate/catalog.go#L132).
2. <a id="source-2"></a> [Whole-item publication](../../internal/boxtemplate/publish.go#L19).
3. <a id="source-3"></a> [Catalog mounts](../../cmd/yoloctl/controller_deploy.go#L30).
4. <a id="source-4"></a> [Template settings and overrides](../../cmd/yoloctl/box_template.go#L146).
5. <a id="source-5"></a> [Preview grants and digest](../../cmd/yoloctl/box_template.go#L326).
6. <a id="source-6"></a> [Locked create](../../cmd/yoloctl/agentbox.go#L1997).
7. <a id="source-7"></a> [Default role bind and legacy prompt retirement](../../internal/agentbox/skills.go#L114-L149).
8. <a id="source-8"></a> [Per-box prompt with role path](../../cmd/yoloctl/box_prompt.go#L27-L77).
9. <a id="source-9"></a> [Exact channel role assignment](../../cmd/yoloctl/box_role.go#L194).
10. <a id="source-10"></a> [Private per-member delivery](../../internal/managedchat/channel_roles.go#L202).
11. <a id="source-11"></a> [Independent import](../../internal/managedchat/model.go#L204).
12. <a id="source-12"></a> [Guest chat service reads the room](../../internal/vmguest/chat_service_linux.go#L83).
13. <a id="source-13"></a> [Create preview and stale apply test](../../cmd/yoloctl/box_template_test.go#L27).
14. <a id="source-14"></a> [Channel role lifecycle test](../../internal/managedchat/channel_roles_test.go#L14).
15. <a id="source-15"></a> [Operator preset](../../cmd/yoloctl/agentbox_operator.go#L16).
16. <a id="source-16"></a> [Lifecycle trigger overrides and preview](../../cmd/yoloctl/box_template.go#L146).
