# Declarations, ownership and workdirs

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited sources when changing behavior. Per-box secret references verified on `7ebfb55569107f56773798c76f68c515e0cf609d` and accompanying changes. Native settings fields and source symbols re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`.
Lifecycle anchors re-checked at `ae8cc5a2` and accompanying changes.
Stable text declaration upgrade and final stops verified on `df91933d70c1c43e769e7f112271a3415307ebf3` and the accompanying foundation and upgrade changes.
Trial bootstrap checked at `46756643c08eb659155d2325d70e7a7b4a9c5590` and accompanying changes.

[FACT] A space owns a selected-adapter VM and an independent ext4 data disk. Host
`spaces/<space>/space.yaml` is schema-3 bootstrap only: identity, disk ID/UUID,
initialization, developer UID/GID, host grants, VM boot settings, selected bundle
and generation, with a temporary checkpoint during explicit VM-image replacement.
Native `config/space.yaml` is schema-1 settings: name, default
account and default workdir, plus optional `storage` and `audit` sections. `space create` and `space import` refuse to run as root before they write anything; the import preview and `--abandon` stay available. VM workers refuse host bootstrap reads, so those
settings are never decoded as a bootstrap. Native `config/boxes` and `config/accounts` hold
entity declarations. Normal clients never fall back to host entity files.
Schema-2 records are rejected with a previous-build recovery hint. [1](#source-1)
[2](#source-2) [3](#source-3)

[FACT] Declarations, manifests and other YAML records are encoded by
`strictyaml.Marshal`, which proves the bytes read back as the same YAML before
any write. yaml.v3 v3.0.1 can emit a multi-line string starting with a newline or an
indented line as a block scalar it cannot parse, so such strings are then written
double-quoted; an encoding that still does not read back is an error. [28](#source-28)

[FACT] Normal declaration decoding remains strict. Explicit `space upgrade`
alone uses a typed projection to discard unknown saved fields and unresolvable
explicit feature names after reading the current catalog. It preserves current
schema fields, typed map data, identity and mount-field presence checks. A
changed declaration is validated before encoding and strictly reopened before
the controller publishes it. A corrective host edit can repair an incompatible
original with one readable identity, preserving its name, space, agent and
ID or its absence, with the original revision and catalog digest checked.
It writes the validated replacement without reconcile or membership changes.
[41](#source-41) [42](#source-42)

[FACT] Layout helpers scope VM workers to the verified native store and native
lock paths. Global catalogs/context/TUI preferences remain host-owned; only
five catalog directories are mounted read-only into the VM. Agents, features
and capabilities are snapshotted per operation; the other two hold box
templates and recipes. The Lima adapter delegates its hypervisor, architecture
and mount transport to Lima, preserving Linux/macOS/Rosetta selection. The
bootstrap persists the selected backend and optional `vm.lima_home`;
[Lima storage](lima-storage.md) records new macOS placement and legacy fallback. New Linux amd64 spaces default to
Firecracker; other platforms and empty legacy records select Lima. [2](#source-2)
[4](#source-4) [5](#source-5) [20](#source-20) [21](#source-21)

[FACT] The Linux trial records `vm.backend: libkrun` and a clean absolute
`vm.image` path to `vm-images/libkrun/ID`. It rejects `vm.lima_home`
and host grants intersecting the installed image. Archive validation
checks the layout and lowercase hexadecimal ID. Live load and save also
bind the selection and both pending replacement paths to the local
store. An untagged build refuses to save this record.
[51](#source-51) [52](#source-52)

[FACT] The schema-3 host record can include `vm.shared_file_memory`.
An empty value is omitted on save. Absence follows the boot default
(`allow`), while explicit `allow` or `refuse` survives unrelated edits.
Correct an unknown value in the host's `space.yaml`. The flag to change
it requires a stopped libkrun space with compatible recorded media.
[51](#source-51) [53](#source-53) [54](#source-54)

[FACT] The Lima template pins official Ubuntu Minimal 24.04 release-20261211 images
and SHA256 digests for x86_64/aarch64. Provisioning runs apt only when a required
package lacks dpkg's installed status or `ca-certificates` predates Ubuntu's
trust fix ([CA trust stores](trust-stores.md)). It no longer downloads or
provisions OpenShell: the native runtime executables, helper and Rego are
embedded in yoloctl and installed per box, and the VM-side `/opt/openshell`
installation is retired. [22](#source-22)
[23](#source-23) [26](#source-26) Script tests simulate package/network commands
and failures, not real VM boots or performance. [24](#source-24) [25](#source-25)

[FACT] Lima also selects SHA256-pinned nerdctl-full 2.4.5 for both guest
architectures. The stack digest records empty-archive drift, overrides and
mixed-stack privilege-evidence limits. [27](#source-27)

[FACT] Box desired state includes agent/account, base image, workdir, features,
capabilities, literal environment, account secret references, ports, mounts, resources, network mode,
extra agent arguments and agentless session argv. Real agents require an existing
account; agentless boxes use `none`. Creating a space initializes its required first account; later
account creation is explicit. Same-name accounts across spaces are independent.
[3](#source-3) [6](#source-6)

[FACT] Box `secret_injection` stores only extra mappings, each with an
account key and an optional environment alias. Create and edit save validated
references. Set appends new pairs and copy inherits or replaces the list.
Show displays the requested names, independent of runtime availability.
Values are resolved when making a container. [29](#source-29) [30](#source-30)
[31](#source-31) [32](#source-32)

[FACT] Saving a box or resolving its runtime image requires a nonempty, parseable
image reference. Invalid references report the box name. Loading remains
permissive so invalid existing declarations can be inspected and repaired;
storage cleanup fails closed until their image references are corrected.
[17](#source-17) [18](#source-18) [19](#source-19)

[FACT] Explicit space flags/positionals precede the context pin and `default`.
Host selection happens before dispatch/default-account lookup; operator callers
are fixed to their own space. Host paths expand on the caller; operator-relative
paths translate through actual container binds. [7](#source-7) [8](#source-8)

[FACT] Host space creation rejects empty or whitespace-only `--workdir` before
creating a project or allocating VM storage. An explicit `.` selects the
current directory. [3](#source-3)

[FACT] On the computer, host workdirs canonicalize existing ancestors, including
symlinks, even when the final path does not exist. The VM only cleans the name:
it has the folder at [another place](folder-mounts.md). Container destinations mirror the canonical
host path under `/workdir`. Ephemeral workdirs are disposable VM-local storage
at `/workdir`. Ordinary binds need a compatible most-specific host grant and a
live shared directory: writable for a writable mount and for the workdir of a
box with `fs.workdir.write`, else read-only is enough. Box commands never widen
grants. Managed account binds
are derived separately. Host grant/bind checks cover intersections with config, the host VM build cache,
Lima homes, account disk aliases and controller infrastructure. Before new Lima
storage is placed, the [placement check](lima-storage.md) also rejects overlaps
with previously saved grants, including during pending-allocation recovery. [9](#source-9)
[10](#source-10) [11](#source-11) [39](#source-39)
On a Mac, whose volume opens `~/Code` and `~/code` as one folder, a typed path
also takes the disk's spelling, or the spelling of the grant that covers it.
The check of a new folder against yoloctl's own compares both spellings; a
saved grant is compared by its text, so it can start and be removed.
[14](#source-14)

[FACT] Before each create, start, restart, recreate and apply the controller
opens the workdir and every further bind [below its share](folder-mounts.md), at
the saved path, which stays as it is. A relative symlink that stays inside the
share is followed. Any other symlink, a missing folder and a share that is not
mounted refuse the operation, before anything is saved, built or stopped. `box
rebuild` opens them once more after its image build. Only the saving commands
(`box create`, `box set`, `box edit`) resolve a typed bind and save its target;
a host `box edit` does so for a source that it names anew.
[50](#source-50)

[FACT] `canonical` decides which folder a box gets. When an edit changes the
workdir and leaves `canonical` out or as it was, `box edit` resolves `source`
again before the preview and every check: on the host for a host caller, whose
links and aliases the VM cannot follow, otherwise in the controller. An
unchanged workdir and a `canonical` changed by hand stay as written. A changed
workdir that is missing is [made](folder-mounts.md) before the save. This also
holds when other fields of the saved declaration cannot be read. [48](#source-48)

[FACT] A bind at the agent's state folder, in any spelling, is refused in
create, copy, set and edit, because the account's own mount replaces it.
The box's own mount there and one the declaration already had are kept.
When an edit changes the agent, the last agent's own mount leaves the
declaration; a changed one stays and is checked like any other bind. This
includes the removed Gemini agent, whose profile is gone. [48](#source-48)

[FACT] Host RPC path expansion checks canonical mount/workdir arguments against
the same managed roots as host space grants, using the selected bootstrap's
disk identity. This rejects host aliases such as macOS `/private/var` before
forwarding, including declaration-only create/copy arguments.
The worker independently checks its native paths and live grants; ordinary
ungranted project declarations may still defer grant checks. [10](#source-10)
[11](#source-11) [14](#source-14) [15](#source-15) [16](#source-16)

[FACT] Every box port is served as TCP on 127.0.0.1. A template or an ordinary
edit refuses a `ports` entry with another `protocol` or `host_ip`; an unchanged
entry of a saved declaration stays, and explicit defaults are allowed. `box
copy` inherits the source's ports unchecked, and so does the host edit that
corrects an invalid declaration. Create reads a `devcontainer.json` and follows a
relative symlink to it that stays inside the share; behind any other symlink there
is none. It skips a `forwardPorts` entry that isn't a port from 1 to 65535, with a
warning, and keeps the others. [49](#source-49)

[FACT] A `mounts` entry is a host bind unless it says `type: tmpfs`; an
absent type and `type: bind` mean the same thing, and existing bind YAML and
controller JSON are unchanged. A tmpfs has a clean absolute `target` and a
positive `size` whose spelling is kept, and never a `source` or `read_only`
(present even as `""`, null or false). Decoding checks key presence, merged keys
included, with the strict decoder's unknown, duplicate and trailing-document
refusals. Save, create, set, edit and runtime preflight refuse a tmpfs that
masks or is masked by the workdir, another mount, the agent's account-state
destination or yoloctl's own infrastructure. A tmpfs has no host path: host
and operator requests forward `tmpfs:TARGET:size=8g` unchanged, and grant,
canonicalization, import remap and copy's account-root checks skip it. A path
inside an operator's own tmpfs is not mapped to a same-named granted host
folder. `box set --mount` appends a target or resizes a tmpfs in place; box
edit changes or removes the rest. [36](#source-36) [37](#source-37)
[38](#source-38) [39](#source-39) [40](#source-40)

[FACT] A workdir without a mode selects no folder, even when it names a path.
An ephemeral workdir is stored as its mode only. `Config.WorkdirSource`
derives the VM folder from the box name for creation, ownership, both mount
plans, drift, role lookup and views, so no path in a declaration, archive or
in-memory config selects another one. Builds up to `c002090ed` also stored
`source`: every decoder of stored declarations drops it (and `canonical`), reads
rewrite nothing, and the next real save or import omits it. When it names a
folder other than the box's own, a box command, an import, a corrective save or
an upgrade that rewrites the box says once that it is ignored, so the path is
shown before a save drops it. An edited declaration with a `source` key on an ephemeral workdir,
whatever its value, is refused before preview or save with the line to remove;
editors open a copy without it, also of an otherwise unreadable box.
A container created with another folder keeps it until it is recreated, which
its drift asks for. Those older builds cannot read a declaration without the
line. [45](#source-45) [46](#source-46)

Ephemeral workdirs verified on `c002090ed` and accompanying changes.

Tmpfs mounts verified on `a95644f7856d929890704d80f6652933cad1ff4e` and accompanying changes.

[FACT] `box copy` copies settings, not project contents, account state or runtime.
Cross-space copy reads a source snapshot and selects the destination's account
of that name unless overridden. Ephemeral storage is derived for the new box.
Both controllers must be running; no distributed write transaction is needed.
[8](#source-8) [12](#source-12)

[FACT] Agent profiles describe launch/auth/state conventions, image defaults and
required features. Built-ins take precedence over custom names. They describe
adapters, not identities. Optional `state_archive_excludes` lists literal
state-relative paths/subtrees omitted by export; roots, traversal and globs are
rejected. This does not delete native state or change credential import.
[13](#source-13)

[FACT] For a profile without a `session` block, the launch rule is as follows.
This profile has no conversation tracking. With --agent-session=unmanaged,
yoloctl also leaves out the saved model and effort. [13](#source-13) [47](#source-47)

[FACT] Managed arguments come first. The launcher passes your extra arguments
unchanged at the end. The old profile keys reserved_args,
resume_omit_value_args and omit_value_args no longer affect them. [13](#source-13) [47](#source-47)

[FACT] A real agent box may save `model` and `effort` requests for a new
conversation. Existing declarations can omit them. Edit the manifest or use
`box set` to change them. Copy inherits the request and a destination
launch resolves it for the destination. Explicit empty flags clear the
fields on create, copy and set. For Pi and OpenCode a saved change leaves a running
holder's launch arguments intact. The next eligible fresh launch uses
the current request. [43](#source-43) [44](#source-44) To copy an agent box as a generic shell,
pass `--agent none --model= --effort=` when the source declares a request.
[33](#source-33) [34](#source-34) [35](#source-35)

Model-request fields verified on `e8308768` and accompanying changes.

## Sources

1. <a id="source-1"></a> [internal/spaceconfig/bootstrap.go](../../internal/spaceconfig/bootstrap.go#L28) — Bootstrap, Settings, strict schema parsing and `LoadBootstrap`.
2. <a id="source-2"></a> [internal/layout/layout.go](../../internal/layout/layout.go#L118) — native/host path construction.
3. <a id="source-3"></a> [cmd/yoloctl/controller_lifecycle.go](../../cmd/yoloctl/controller_lifecycle.go#L382) — `rootSpaceRefusal`, used by `newSpaceImportCmd` too, with `TestRootLeavesNothingBehind`; `createControllerSpace`: required default workdir and initial account (L399-L406), initialization seed (L488-L491); `saveControllerSeed` private write (L519-L529).
4. <a id="source-4"></a> [cmd/yoloctl/controller_deploy.go](../../cmd/yoloctl/controller_deploy.go#L31-L69) — host grants and narrow read-only catalog mounts.
5. <a id="source-5"></a> [internal/lima/template.go](../../internal/lima/template.go#L32) — template boot settings, Lima-selected backend/architecture.
6. <a id="source-6"></a> [internal/agentbox/agentbox.go](../../internal/agentbox/agentbox.go#L58) — box schema and validation.
7. <a id="source-7"></a> [cmd/yoloctl/context.go](../../cmd/yoloctl/context.go#L14) — shared space selection.
8. <a id="source-8"></a> [cmd/yoloctl/controller_client.go](../../cmd/yoloctl/controller_client.go#L50-L111) — host/operator target and path selection, copy snapshots.
9. <a id="source-9"></a> [internal/agentbox/workdir.go](../../internal/agentbox/workdir.go#L28) — workdir identity and canonicalization.
10. <a id="source-10"></a> [cmd/yoloctl/space.go](../../cmd/yoloctl/space.go#L850-L915) — grant classification and live bind checks.
11. <a id="source-11"></a> [cmd/yoloctl/space_lifecycle.go](../../cmd/yoloctl/space_lifecycle.go#L31-L63) — protected root rejection.
12. <a id="source-12"></a> [cmd/yoloctl/agentbox_copy.go](../../cmd/yoloctl/agentbox_copy.go#L28) — copy merge and destination validation.
13. <a id="source-13"></a> [internal/agentprofile/profile.go](../../internal/agentprofile/profile.go#L54) — adapter schema and lookup.
14. <a id="source-14"></a> [cmd/yoloctl/controller_client.go](../../cmd/yoloctl/controller_client.go#L279) — `expandControllerPaths` validates and canonicalizes host path flags.
15. <a id="source-15"></a> [cmd/yoloctl/agentbox.go](../../cmd/yoloctl/agentbox.go#L2642) — `rejectAccountRootBinds` checks the native worker's path namespace.
16. <a id="source-16"></a> [cmd/yoloctl/controller_client_test.go](../../cmd/yoloctl/controller_client_test.go#L18) — host alias, disk identity, project-path and pre-dispatch command regressions.
17. <a id="source-17"></a> [resolved_image.go](../../internal/agentbox/resolved_image.go#L12) — image validation at resolution.
18. <a id="source-18"></a> [agentbox_reconcile_test.go](../../cmd/yoloctl/agentbox_reconcile_test.go#L71) — reject invalid changes; repair a missing image.
19. <a id="source-19"></a> [agentbox.go](../../internal/agentbox/agentbox.go#L806-L809) — image validation at persistence.
20. <a id="source-20"></a> [internal/vm/vm.go](../../internal/vm/vm.go#L1) — `Driver`, `ForSpace`
21. <a id="source-21"></a> [bootstrap](../../internal/spaceconfig/bootstrap.go#L66) — `VMSettings`, `Validate`.
22. <a id="source-22"></a> [assets/lima/yoloctl.yaml.tmpl](../../assets/lima/yoloctl.yaml.tmpl#L6) — image pins and system provisioning.
23. <a id="source-23"></a> [assets/embed.go](../../assets/embed.go#L37-L40) — `SandboxVersion` v0.1.13; executable/Rego bytes come from the compiled qualification and embedded artifacts, not a VM-side download.
24. <a id="source-24"></a> [internal/lima/template_test.go](../../internal/lima/template_test.go#L67) — `TestTemplatePinsMinimalImagesForBothGuestArchitectures`.
25. <a id="source-25"></a> [internal/lima/provision_test.go](../../internal/lima/provision_test.go#L55) — `TestVMRuntimePackageProvisioning`, `TestCACertificatesProvisioningUpgrade` at L125 and `TestTemplateDoesNotProvisionRetiredOpenShell`, package reuse, CA upgrade, corruption and retry coverage.
26. <a id="source-26"></a> [Canonical release checksums](https://cloud-images.ubuntu.com/minimal/releases/noble/release-20261211/SHA256SUMS) — pinned amd64/arm64 Minimal images.
27. <a id="source-27"></a> [Lima stack](lima-stack.md) — archive selection and privilege evidence.
28. <a id="source-28"></a> [internal/strictyaml/marshal.go](../../internal/strictyaml/marshal.go#L1) — `Marshal`; marshal_test.go and agentbox session_command_test.go `TestSaveLoadsBackMultilineStrings`.
29. <a id="source-29"></a> [Box declaration](../../internal/agentbox/agentbox.go#L155) — `Config.SecretInjection` and `Save`.
30. <a id="source-30"></a> [Box create/show](../../cmd/yoloctl/agentbox.go#L1070) — create flags, Config construction and requested-name views.
31. <a id="source-31"></a> [Copy declarations](../../cmd/yoloctl/agentbox_copy.go#L287-L293) — inherit or replace reference pairs.
32. <a id="source-32"></a> [Set declarations](../../cmd/yoloctl/agentbox_reconcile.go#L925) — append pairs with `applySetOptions`.
33. <a id="source-33"></a> [Model request validation](../../internal/agentbox/model_request.go#L12-L25).
34. <a id="source-34"></a> [Copy](../../cmd/yoloctl/agentbox_copy.go#L274-L286).
35. <a id="source-35"></a> [Set](../../cmd/yoloctl/agentbox_reconcile.go#L907-L939).
36. <a id="source-36"></a> [Mount schema and checks](../../internal/agentbox/mount.go#L39-L261) — `Mount`, `SizeBytes`, `SameMount`, `ValueProblem`, `CheckMountFieldPresence`, `checkManifestMountFields` (called by `ParseManifest`), `infrastructureTargets`, `validateMountPlacement`, `ValidateTmpfsTarget`; tests in mount_test.go.
37. <a id="source-37"></a> [Mount flags](../../cmd/yoloctl/agentbox.go#L1527-L1604) — `mountFlagHelp`, `tmpfsMountPrefix`, `parseTmpfsMountSpec`; common validation in `requireResolvableManifestWithGrants` (L2660) and runtime preflight `validateAgentboxRuntime` (L2479).
38. <a id="source-38"></a> [Set mounts](../../cmd/yoloctl/agentbox_reconcile.go#L1387-L1420) — `setMounts`; flag at L696; tests in tmpfs_mount_test.go.
39. <a id="source-39"></a> [Host paths](../../cmd/yoloctl/agentstate.go#L116-L257) — tmpfs skipped by account-slot normalization, `canonicalizeUserMountSources` and `agentboxHostMounts` (which says what needs write access, read_only_grant_test.go); also skipped in copy's `stripManagedStateMounts`, import remap and `validateImportedGrants`, and trigger path checks.
40. <a id="source-40"></a> [Operator paths](../../cmd/yoloctl/controller_operator.go#L439-L520) — `mapOperatorPath`, `translateOperatorRequest`; the host's `expandControllerPaths` forwards the token the same way.

41. <a id="source-41"></a> [Upgrade projection](../../internal/agentbox/upgrade.go#L53-L163) — `ProjectUpgradeManifest`, `LoadUpgradeView`. nested trigger projection (`internal/trigger/trigger.go:L260`) and identity repair (`internal/agentbox/identity.go:L65`).
42. <a id="source-42"></a> [Explicit declaration publication](../../cmd/yoloctl/controller_declarations_upgrade.go#L115-L249) — `upgradeOneDeclaration`, `publishUpgradedDeclaration`. host corrective edit (`cmd/yoloctl/controller_declarations_repair.go:L21`), revision and dispatch (`cmd/yoloctl/controller_documents.go:L184-L252`).
43. <a id="source-43"></a> [Pi declaration changes](../../cmd/yoloctl/session_identity_test.go#L1095-L1172) — `TestTrackedLaunchPiModelOnlyOnFreshConversation` exercises `applySetOptions`, save, reload, reattach, resume and explicit fresh launch. Verified at `3cf969c09` and accompanying changes.
44. <a id="source-44"></a> [OpenCode holder changes](../../cmd/yoloctl/opencode_test.go#L346) — `TestOpenCodeResumeThroughTrackedLaunch`. Verified at `311d6eb1e` and accompanying changes.
45. <a id="source-45"></a> [Ephemeral workdir](../../internal/agentbox/workdir.go#L36-L249) — `Config.WorkdirSource`, `NewEphemeralWorkdir`, `EphemeralSourceError`, `ParseEditedManifest`, `EditableManifest`, `dropEphemeralPaths`; ephemeral_workdir_test.go with declarations `c002090ed` wrote.
46. <a id="source-46"></a> [Edit, notice and import](../../cmd/yoloctl/ephemeral_workdir_test.go#L1) — `noticeIgnoredWorkdirSource` and `prepareEphemeralWorkdir` (agentbox.go), `prepareImportedSpaceWith` (space_archive.go), with an archive `c002090ed` wrote; `reportDeclarationUpgrade` and `correctiveBoxEdit` name the path in space_upgrade_worker_linux_test.go and space_upgrade_declarations_test.go.
47. <a id="source-47"></a> [Launch policy](../../cmd/yoloctl/session_identity.go#L58-L90) — `trackingForLaunch`, `untrackedArgv` in cmd/yoloctl/session_client.go and profile keys in internal/agentprofile/profile.go L153–184. Verified at `b2a4c8191` and accompanying changes.
48. <a id="source-48"></a> [Edited binds](../../cmd/yoloctl/box_edit_binds.go#L1) — `resolveEditedWorkdir` (called by `editThroughController`), `settleEditedBinds` (called by `runControllerDocument` and `runEdit`); `Workdir.Unresolved` in internal/agentbox/workdir.go; `ValidateBindTarget` in internal/agentbox/mount.go, called also by `buildAgentboxConfig` and `applySetOptions`; `generatedStateMount` knows the folder of the removed Gemini agent; box_edit_binds_test.go, bind_at_state_folder_test.go. Verified at `4870cc3db` and accompanying changes.
49. <a id="source-49"></a> [Box ports](../../internal/agentbox/port_binding.go#L1) — `CheckPortBindings`; `checkEditedPorts` (agentbox_reconcile.go), `buildTemplatePreview` (box_template.go), `warnSkippedDevcontainerPorts` (agentbox.go) and `Parse` in internal/devcontainer; tests in port_binding_test.go and cmd/yoloctl/agentbox_ports_test.go.
50. <a id="source-50"></a> [Folders opened first](../../cmd/yoloctl/space.go#L865-L915) — `requireBindGrant`, `requireBoxFolders`, called by `validateAgentboxRuntime` (agentbox.go) and `runRebuild` (agentbox_reconcile.go); `canonicalizeUserMountSources` (agentstate.go) for the saving commands; box_folders_test.go.
51. <a id="source-51"></a> [VM fields and constraints](../../internal/spaceconfig/bootstrap.go#L20-L204) — `VMSettings` and `Bootstrap.Validate`.
52. <a id="source-52"></a> [Image paths](../../internal/spaceconfig/bootstrap.go#L220-L324) — `checkImagePaths`, `checkLocalImageStore`, load and `Save`.
53. <a id="source-53"></a> [Space settings](../../cmd/yoloctl/space_resources.go#L226-L313) — `changeSpaceResources`.
54. <a id="source-54"></a> [Recorded image](../../internal/libkrun/adapter_linux.go#L18-L32) — `CheckSharedFileMemory`.
