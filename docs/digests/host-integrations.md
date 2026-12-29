# Explicit host image paste and browser requests

For the host's download prompt and file writer, see [Saving a file from chat](chat-downloads.md).
Chat CLI, runtime and service anchors re-checked at `7fc8530f` and accompanying changes. Program sets without chat programs verified at `017926b0a` and accompanying changes.

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; open-view fail-safes on `910bb54b2de768615ffda1dff1d11a236b77a04a` and accompanying changes; browser reply pointer on `fba88ccbf70801091a84e0bc54fccd75dc095cb6` and accompanying changes; mounted peers verified on `b467b7db` and accompanying changes; re-read cited sources when changing behavior.
The agent reporter in the set and mounted image paste verified at `353c7c89`
and accompanying changes.

[FACT] Managed tabs/standalone attachment offer local Ctrl+V PNG reads and
confined HTTP(S) requests. The private session protocol carries bounded image
frames and targeted browser requests/results outside canonical VT sequencing,
never via terminal output. Passthrough and ordinary exec exclude these actions.
[1](#source-1) [2](#source-2) [3](#source-3) [12](#source-12)

[FACT] The selected Linux companion supplies a static Rust bridge, URL shim,
`image-paste` helper and [agent reporter](agent-observation.md).
The controller installs the initial immutable set on the VM and binds it read-only at
`/opt/yoloctl/box-programs` in confined, privileged and agentless boxes. A holder
verifies the inspected read-only bind, the bound directory's receipt and its
declared programs. It starts the bridge through a second workload SSH channel as
the box user. Browser requests use the existing approval path.
The statically linked mount supplies the browser executables for custom
images as well. A change to the set selects a new digest directory. Existing
containers keep their selected source through holder restart and get the new
set at recreation. Start, diff, inspect and reconciliation preserve the
confined policy grant for a bound set verified against its own receipt. Inspect
shows the creation policy for a known-missing container and a policy error
when it cannot verify the policy inputs for an existing container. A holder
starts the browser bridge when
that set supplies the same verified browser executables as its companion.
[4](#source-4) [14](#source-14) [29](#source-29) [30](#source-30) [34](#source-34) [35](#source-35) [36](#source-36)

[FACT] The owner-private `/tmp/yoloctl-browser` stores the lock, socket and
two atomically published links, `open-url` and `xdg-open`, to the mounted shim.
Both names connect to the same fixed socket from any working directory.
The holder sets the PATH prefix and default BROWSER after readiness, preserving
an explicit BROWSER setting even when empty. EOF removes the socket and a
successor recovers a crashed endpoint. Cached paths keep working after holder
restart, and interrupted requests are never retried. Attachment proceeds when
the mount is missing or the optional SSH startup fails.
[4](#source-4) [5](#source-5) [13](#source-13) [16](#source-16) [33](#source-33)

[FACT] A missing or obsolete program set is a box recreation reason. The controller
checks the mount target and prepares the set before replacement. Move or
remove a conflicting declaration mount with `box edit`. Applying that mount
change retains the ordinary replacement behavior. A restart can keep the old
container and its files. Browser setup is skipped if its bound set cannot
supply the compatible peers. A new set carries no chat program: chat runs as
a VM service. A bound older set's `chat-artifact-relay` and
`chat-client-launch` hashes are still verified when its receipt names them.
[30](#source-30) [31](#source-31) [32](#source-32) [34](#source-34) [39](#source-39)

[FACT] The team board executable `yolo-team` joins the immutable program set
for both Linux architectures. Only the team skill feature links it into PATH.
New companions require it. A bound set whose receipt predates the member can
still supply the programs it verifies. [46](#source-46) [47](#source-47)

[FACT] A damaged copy of the box programs in the VM refuses `box create` and
`box recreate` with "This VM's copy of the box programs is damaged. Run yoloctl
space recreate SPACE on the host. Accounts, conversations, box settings and host
workdirs stay. Running sessions stop. Ephemeral workdirs, container images, each
box’s .cache, files in memory (tmpfs) and files stored only in containers are lost.
Every box then needs a start. Cause: …". Damage is what the installer's check observed: this
build's set is there with a wrong owner or mode, member count, member or
receipt; a name of the set or of the install path is not a folder; or a folder
of the install path has an untrusted owner or writer. A published set is never
replaced, so no box command puts it right; a new VM root disk has neither. An
absent folder is still installed, and a read that failed keeps its own error.
`box recreate` refuses before it stops or removes an existing container; with
no container, the session is ended before the create checks the set.
[40](#source-40) [41](#source-41)

[FACT] Before yoloctl creates or recreates a container, or advises a box
recreate, the controller runs the installer's own check, which installs
nothing, at most once per box resolution and only for a box that needs a new
container. An absent copy and a read that failed are not damage. On a damaged
copy, reconcile and the start checks refuse with the sentence before any other
refusal and before image work. Every reader then gives the sentence or
`yoloctl space recreate SPACE` in place of the box recreate: the reason
`program_set_damaged`, `box inspect` (its helper reason loses "Apply with"),
the dry-run plan, the interactive offer (one warning, no prompt, going on as
after no) and a new session with image drift. So do the stale-session and
update remedies, `space upgrade`, the native installer lines, the launcher
warning and the confined-to-privileged launch refusal. A restart remedy and a box that needs no new
container stay as they are.
[42](#source-42) [43](#source-43) [44](#source-44) [45](#source-45)

[FACT] A page that asks for one reply on its own loopback port (sign-ins)
follows the browser reply relay: the prompt always asks, and only Receive
makes the holder check the program from the VM before the host listens.
[28](#source-28)

[FACT] In a divided TUI tab a request is matched to its pane; an unfocused
pane is marked [24](#source-24).

[FACT] Browser routing chooses one accepting managed view with the latest input
activity; ties choose the last attached. One request can be pending per holder.
Only its chosen view can answer. Disconnection or a two-minute wait cancels it without
retry/rerouting. There is no replay. Host `seams.browser` defaults to `on`;
explicit `ask`/`off` persist; unknown values use `ask`. With no accepting
view, the refusal names attachment with `seams.browser` set to `ask` or `on`.
Ask immediately opens
the palette/dialog with source, URL and Ctrl+O Open / Esc Cancel. A shared popup
renderer supplies rounded borders, palette colors, cell-width padding and a
reserved action footer. Pending asks queue without changing tabs; dismissal
restores focus/drafts. Ordinary typing, paste and Enter cannot approve.
Requests reject credentials, non-web schemes, controls,
invisible characters and URLs beyond 8192 bytes. The host runs fixed argv for
`xdg-open` or macOS `/usr/bin/open`, with no shell interpolation, under a
2-minute fail-safe. Only an approved browser reply listens on a host port. [1](#source-1) [3](#source-3)
[6](#source-6) [7](#source-7) [23](#source-23)

[FACT] `seams.clipboard` defaults on and also gates copy-out/OSC 52 writes. Only a locally received Ctrl+V in a
managed surface starts the read: installed Wayland `wl-paste`, otherwise X11
`xclip` when DISPLAY is set, or fixed macOS AppleScript. Linux requests offered
targets, preferring a single local
PNG file URI, then PNG pixels, then an absolute PNG pathname. One URI that
names no local PNG leaves the pixels; several files paste nothing. macOS tries an
alias before PNG. Alias-query expiry ends the paste. Missing images/backends
preserve the encoded key pair.
Image paste requires a compatible helper verified against the bound set's
receipt. A holder on a set without it passes Ctrl+V through as ordinary
input without reading the clipboard. Browser readiness is independent.
There is no guest clipboard-read request. A successful image consumes its
press/release and inserts a guest path, quoted where necessary, bracketed when
requested, without Enter. Preparation reserves ordered input so later keys
cannot overtake it. Tool runs, their output waits and the upload's reply have
2-minute fail-safes. In panes and standalone attachments, the first Ctrl+C
cancels a waiting paste and consumes its repeats and release. The next fresh
interrupt reaches the guest in order, even while the clipboard tool unwinds.
[25](#source-25) Text paste preserves PNG paths literally; Ctrl+Shift+V does
not trigger image import. [3](#source-3) [6](#source-6) [8](#source-8)
[10](#source-10)
[15](#source-15) [20](#source-20) [34](#source-34)

[FACT] Copied files resolve to canonical host paths. Only descendants of this
box's declared host workdir qualify for reuse. A private probe sends path/size/
SHA-256; confined SSH opens the workdir and walks relative components without
following links with the mounted helper and checks a regular readable file and
matching bytes. A hit pastes the mirrored guest path without uploading or
consuming upload budget. A miss copies the validated PNG. Reused files can
subsequently change. Ephemeral
workdirs and unrelated mounts are not mapped. [1](#source-1) [4](#source-4)
[20](#source-20) [21](#source-21) [22](#source-22)

[FACT] PNGs decode within 16 MiB and 16 megapixels. The holder admits
one upload per view and 64 MiB cumulatively per session. The confined Rust helper
copies the exact byte count from stdin and requires EOF. It creates a random
`/tmp/yoloctl-image-…/clipboard.png`, directory 0700/file 0600,
with exclusive/no-follow writes and file/directory fsync. There is no supplied
destination. Caught partial-write failures are cleaned up; completed files remain in
the container until removed or the box is replaced. They are not account state.
Upload and reuse follow attachment cancellation and have a two-minute
fail-safe. Each operation opens a confined connection to the listener observed
when the holder attached. At most two image operations run at once. Expiry or
detach closes the operation's SSH transport and releases its slot. A file can
remain after cancellation. Each new paste needs its own user action, and the
holder's terminal and other views stay connected.
[1](#source-1) [5](#source-5) [26](#source-26) [27](#source-27) [37](#source-37)

[FACT] Local tests cover PTYs/private descriptors, image bytes/input ordering,
real TUI prompt rendering across repeated decisions/cancellation/disconnect,
and inherited BROWSER in a surviving process across clean/crashed bridges.
The Linux smoke checks reconnect, holder restart and ask/default opening through
VM/controller/holder/sandbox with substituted desktop reader/opener.
`SMOKE_IMAGE_PASTE_BASE` selects a Python-free custom base for the image cases.
Those cases use a compiled guest probe to check both shared and private paths
and their PNG bytes. Native clipboard, provider image recognition and
OAuth need separate acceptance; macOS decoding tests are synthetic.
[9](#source-9) [10](#source-10) [11](#source-11)
[16](#source-16) [17](#source-17) [18](#source-18) [19](#source-19) [38](#source-38)

## Sources

1. <a id="source-1"></a> [host_actions.go](../../internal/session/host_actions.go#L87) — routing, HostClient lifecycle and bounded imageReceiver.
2. <a id="source-2"></a> [view.go](../../internal/session/view.go#L108-L130) — private admission/delivery.
3. <a id="source-3"></a> [host_actions.go](../../internal/tui/host_actions.go#L30-L77) — prompts, approval and ordered image key ownership.
4. <a id="source-4"></a> [host_bridge.go](../../internal/session/host_bridge.go#L37) — startBrowserBridge and browserLaunch.
5. <a id="source-5"></a> [holder.go](../../internal/session/holder.go#L183-L216) — independent image and browser setup.
6. <a id="source-6"></a> [host.go](../../internal/hostintegration/host.go#L22) — validators, desktop dispatch, bounds and deadlines.
7. <a id="source-7"></a> [tui.go](../../internal/config/tui.go#L291-L372) — policies and commented defaults.
8. <a id="source-8"></a> [input.go](../../internal/tui/term/input.go#L66) — Transform reserves ordered input.
9. <a id="source-9"></a> [host_actions_test.go](../../internal/session/host_actions_test.go#L1) — protocol/cancellation tests.
10. <a id="source-10"></a> [host_actions_test.go](../../internal/tui/host_actions_test.go#L242) — TestBrowserPromptsSurviveRepeatedRequestsAndDisconnect and key/paste tests.
11. <a id="source-11"></a> [host-integration.py](../../scripts/smoke/host-integration.py#L1) — isolated transport driver.
12. <a id="source-12"></a> [protocol.go](../../internal/session/protocol.go#L40-L83) — version and action frames.
13. <a id="source-13"></a> [endpoint.rs](../../helpers/browser-bridge/src/bin/browser-bridge/endpoint.rs#L26) — directory, lock, links and socket.
14. <a id="source-14"></a> [OpenShell v0.0.72 ssh.rs](https://github.com/NVIDIA/OpenShell/blob/v0.0.72/crates/openshell-supervisor-process/src/ssh.rs#L899-L971) — pipe exec confinement; source rather than live evidence.
15. <a id="source-15"></a> [input_test.go](../../internal/tui/term/input_test.go#L1) — preparation ordering/cancellation.
16. <a id="source-16"></a> [host_bridge_test.go](../../internal/session/host_bridge_test.go#L156) — bridge restart and filesystem regressions.
17. <a id="source-17"></a> [host_test.go](../../internal/hostintegration/host_test.go#L1) — desktop boundary tests.
18. <a id="source-18"></a> [host-integration-probe.py](../../scripts/smoke/host-integration-probe.py#L1) — guest audit.
19. <a id="source-19"></a> [test_host_integration.py](../../scripts/test_host_integration.py#L1) — local probe tests.
20. <a id="source-20"></a> [image_file.go](../../internal/hostintegration/image_file.go#L17) — single-file parsing, canonical reading and shell quoting.
21. <a id="source-21"></a> [Image helper](../../helpers/image-paste/src/main.rs#L47-L72) — confined read-only content verification.
22. <a id="source-22"></a> [image_file_test.go](../../internal/hostintegration/image_file_test.go#L19) — file references, aliases, special files and quoting tests.
23. <a id="source-23"></a> [popup.go](../../internal/tui/popup.go#L16) — shared popup frame, wrapping and palette background.
24. <a id="source-24"></a> [TUI pane requests](tui-pane-requests.md) — requests matched to panes, attention marks.
25. <a id="source-25"></a> [host_failsafe_test.go](../../internal/tui/host_failsafe_test.go#L1) — paste cancel and fail-safes; hostintegration failsafe_test.go.
26. <a id="source-26"></a> [host_bridge.go](../../internal/session/host_bridge.go#L156) — image transport ownership and endpoint check.
27. <a id="source-27"></a> [host_actions_test.go](../../internal/session/host_actions_test.go#L305) — withheld exec acknowledgement, expiry and detach.
28. <a id="source-28"></a> [Browser reply relay](browser-reply.md) — the reply check and relay.
29. <a id="source-29"></a> [install_linux.go](../../internal/browserbridge/install_linux.go#L21) — verify and publish the companion programs; `readPair` in pair.go requires the reporter, and `TestBrowserBoundSetFromBeforeTheReporter` covers an older bound set.
30. <a id="source-30"></a> [browser.go](../../internal/agentbox/browser.go#L87-L107) — shared mount selection and runtime verification.
31. <a id="source-31"></a> [diff.go](../../internal/agentbox/diff.go#L437-L440) — browser mount recreation reason.
32. <a id="source-32"></a> [openshell_creation.go](../../internal/agentbox/openshell_creation.go#L54) — replacement preflight.
33. <a id="source-33"></a> [open-url.rs](../../helpers/browser-bridge/src/bin/open-url.rs#L118) — fixed socket and shim request.
34. <a id="source-34"></a> [install_linux.go](../../internal/browserbridge/install_linux.go#L71) — bound-set verification and holder compatibility.
35. <a id="source-35"></a> [compose.go](../../internal/agentbox/compose.go#L587) — `ComposePolicyForContainer` used by `planReconcile` in agentbox/reconcile.go L165, `printDryRun` in agentbox_reconcile.go L285 and `resolveDrift` in boxstate.go L606.
36. <a id="source-36"></a> [agentbox_inspect.go](../../cmd/yoloctl/agentbox_inspect.go#L474-L481) — report the resolved policy, creation preview or error.
37. <a id="source-37"></a> [Private image upload](../../helpers/image-paste/src/main.rs#L92-L137) — file and directory creation, writing and cleanup.
38. <a id="source-38"></a> [Python-free image smoke](../../scripts/smoke/host-integration.sh#L26-L35) — custom base and compiled guest probe selection.
39. <a id="source-39"></a> [Older chat programs](../../internal/browserbridge/install_linux.go#L166-L190) — `verifyBoundPeers` checks `chat-artifact-relay` and `chat-client-launch` only when the bound receipt names them; `readPair` in pair.go reads no chat program, and helpers/browser-bridge/build.py packages none.
40. <a id="source-40"></a> [Damage rule](../../internal/browserbridge/install_linux.go#L95-L116) — `observed` and `damage`, applied by `installPair` (also to a set published during its staging, `publishStage`), `openInstallPath` (`openInstallRoot`'s walk) and `currentSetError` (L102); `TestInstallerRefusesObservedDamageAsDamagedCurrentSet`, `TestInstallerChecksASetPublishedDuringStagingAsDamage`, `TestInstallerKeepsAFailedReadOfAPublishedSet` and `TestInstallPathDamage` in install_linux_test.go; verified at `ec491f18` and accompanying changes.
41. <a id="source-41"></a> [Refusal](../../internal/agentbox/browser.go#L32-L41) — `prepareBrowserMount` and its sentence `ProgramSetDamage` (L67-L85), reached by `PreflightRecreate` (openshell_creation.go L61) and `LiveApplier.Recreate` (live.go L469–L472) before teardown, and by both creates through `addBrowserMount`; `TestDamagedProgramSetRefusalNamesTheSpaceRecreate` in browser_damage_test.go; with no container, an explicit `managedApplier.Recreate` (cmd/yoloctl/managed_applier.go L201-L214) ends the session before `Create`; verified at `ec491f18` and accompanying changes.
42. <a id="source-42"></a> [Read-only check](../../internal/browserbridge/install_linux.go#L40-L71) — `CurrentSetDamage` and `setDamage`; `TestCurrentSetDamageIsTheInstallersDamage` in install_linux_test.go; verified at `5f61fa11` and accompanying changes.
43. <a id="source-43"></a> [One sentence](../../internal/agentbox/browser.go#L43-L85) — `DamagedProgramSet` and `ProgramSetDamage`; `newContainerDamage` and its two calls (reconcile.go L106-L129, L190); `RecreateWarningFor` (launcher.go L46-L55); `TestDamagedProgramSetIsTheOneSentence` and `TestReconcileNamesTheSpaceRecreateBeforeANewContainer` in program_set_damage_test.go; verified at `5f61fa11` and accompanying changes.
44. <a id="source-44"></a> [Reason](../../internal/boxstate/boxstate.go#L881-L922) — `ProgramSetDamage`, `needsNewContainer`, `addProgramSetDamage` and `ProgramSetDamageMessage`; `program_set_damaged` (L125-L128), asked once per resolution (L491-L498, L521) and after a helper change (session_summary.go L69); `TestProgramSetDamageIsOneMoreReason` in program_set_damage_test.go; verified at `5f61fa11` and accompanying changes.
45. <a id="source-45"></a> [Readers](../../cmd/yoloctl/program_set_damage.go#L5-L8) — `damagedProgramSetFn`, used by the dry-run plan (agentbox_reconcile.go L302-L315), the installer lines (agent_distribution.go L144-L165) and the launcher warning (launcher_warning.go L118, session_client.go L1234–L1240); the reason's readers in agentbox_inspect.go (`inspectDrift`, `buildInspectDrift`), recreate_offer.go L97-L112, session_remedy.go L118-L132, `collectBoxDriftView`, L308-L310 and L336-L344, controller_sessions.go L451 and space_upgrade.go L298-L299 and L554-L555; the tests in cmd/yoloctl/program_set_damage_test.go; verified at `5f61fa11` and accompanying changes.
46. <a id="source-46"></a> [New program member](../../internal/browserbridge/pair.go#L116-L123) — `readPair`, linked by `teamSkillInstallDockerfile` in `internal/features/team_skill.go`; verified at `53018e06` and accompanying changes.
47. <a id="source-47"></a> [Bound set verification](../../internal/browserbridge/install_linux.go#L184-L194) — `verifyBoundPeers` checks a board member only if its receipt names it.
