# TUI re-attach and view reopen

Verification: `5ab92ee7f49123d5581438727083e6934618565f` and accompanying changes; follow's context channel on `9adb7f8cca6334f45fd0291c4058eb27df226787` and accompanying changes. Ended close buttons checked against `ca5bf102bdbb658d2f41b8ead982c005ed2b2218` and accompanying changes. Ended-key ownership checked on tree `fbaf9f243b18` and accompanying changes.

[FACT] Ended panes offer explicit actions:
- `attach`/`box attach`: **Re-attach**, regardless of exit status.
- Lifecycle auto-attach: Re-attach when a validated host target was retained.
- Interactive chat/space view, followed box/space logs, `follow PATH`
  (one nonempty path, a known `--format`, `--host` never with `--space`),
  interactive `space ssh/shell` without a remote command, and `box exec` of
  plain sh/bash/zsh/fish with interactive/login flags: **Reopen**.
- Help, `--box-use`, suppressed lifecycle attachment, finite/remote commands,
  shell scripts/`-c`/stdin modes, editors, secret prompts and standalone views
  cannot resume in place. Running followers are not restarted. [1](#source-1)
  [10](#source-10)

[FACT] A running space view retries telemetry without booting a VM.
Still-live IRC chat instead has its own explicit
[disconnected action](chat-interaction.md). A reopened shell is new, not
restoration of its process/cwd/history; logs may repeat their normal initial tail.
[10](#source-10) [11](#source-11)

[FACT] Every pane privately copies its launch argv (`Pane.Args`), never parsing
`Pane.Command`. Eligible implicit spaces are pinned once: trusted native context,
then this TUI's pinned space (the same target as its child environment), with
the existing context/default resolver for an unpinned model. The target is inserted as the
proper positional or `--space` before `--`, passed to the child and recorded.
`follow --host` names a host file, so it receives no space and replays as launched.
Reopen never resolves it again. Context errors preserve the initial CLI error
path without offering unbound replay. Direct re-attach strips only the `--agent-session` override.
For the next launch the saved default applies. The selected
space, passthrough and chat identity/start-consent guards remain.
Verified at `b2a4c8191` and accompanying changes.
[1](#source-1) [2](#source-2) [10](#source-10)

[FACT] Lifecycle create/copy/start/restart/recreate retains an ordinary attach
target, not lifecycle argv. After local preparation/recreate offers, host
dispatch publishes resolved space, validated destination (copy NEWNAME), and
applicable no-autoupdate/passthrough. Operator/noninteractive routes publish
none. This means “try box attach”, not “setup succeeded”: remote errors and
uncertainty remain visible; no lifecycle operation is replayed. [7](#source-7)

[FACT] Typed `resume-target` uses the same-binary private request framing,
separate from open-tab actions. Startup claims the descriptor into command
context, marks it close-on-exec and clears its environment variable before
helpers run; chat, space view and follow read it from that context. Session
retains its first valid class-matching target through
completion. Only metadata readers join Done; ordinary callbacks stay asynchronous
to avoid pane-close/UI-loop deadlock. Metadata launches nothing; replacements
have separate Sessions. PTY output is not metadata. [8](#source-8) [9](#source-9)

[FACT] **Close** on the last row dismisses an ended tab or pane through the
same path as Enter and Ctrl+W. A fresh Enter, Ctrl+W or `r` starts the action, and a taken key stays consumed
through reported repeats and release, even after focus moves or a replacement
starts. A repeat arriving from a live pane cannot start an ended-pane action. [12](#source-12) Closing an unfocused pane leaves the focused
pane in scrollback if it was scrolled up. Close appears before **Re-attach**
or **Reopen**, or alone when there is no resume action. If both buttons
cannot fit, the resume button has priority when it fits. Each button requires
an on-screen row and its full width. Palette clipping can hide it, popups stay above it, and button presses
remain chrome-owned through release. Standalone views have no buttons. Pressing
`r` or the resume button calls `reattachPane`. Caps/Num Lock are ignored on `r`.
Scroll and tab navigation remain available, and other keys are inert. [1](#source-1) [2](#source-2)
[3](#source-3) [4](#source-4)

[FACT] Replacement preserves rectangle, split and zoom, focuses the new pane,
drops old gesture owners and closes its Session. Local start failure keeps the
old pane and reports why; stale exits match no replacement. No timer retries.
The end banner says `Press Enter to close` and appends any `EndHint`
(`r to re-attach to api` or `r to reopen`).
[1](#source-1) [2](#source-2) [5](#source-5) [6](#source-6)

## Sources

1. <a id="source-1"></a> [Re-attach](../../internal/tui/reattach.go#L1) — `reattachArgs`, `viewEndAction`, `viewActionForPane`, `reattachHint`, `reattachable`, `reattachPane`, `endedButtonSlots`, `applyEndedButtons`, `endedButtonAt` (shared with the pane swap drag), `endedButtonClick`, `closeEndedPane`.
2. <a id="source-2"></a> [Pane start and keys](../../internal/tui/tui.go#L1853) — `handleExitedTabKey`. `startPane` (L943) sets `Args` and `EndHint`. See `Pane.Args` in panes/layout.go.
3. <a id="source-3"></a> [Mouse routing](../../internal/tui/mouse.go#L306-L309) — `handleMouse` calls `endedButtonClick` after popups and before chrome.
4. <a id="source-4"></a> [Drawing order](../../internal/tui/tui.go#L2125-L2126) — `applyEndedButtons` before `applyOverlay`.
5. <a id="source-5"></a> [Tests](../../internal/tui/reattach_test.go#L17) — `TestReattachArgs`, `TestEndedAttachReattachesInPlace`, `TestReattachOnlyEndedAttachViews`, `TestReattachButton`, `TestCloseEndedViewButton`, `TestReattachKeyIgnoresLockModifiers`; `reopen_test.go`, `reopen_launch_test.go` and `reopen_args_test.go` cover non-box actions, actual child argv/context changes, exclusions and clipping.
6. <a id="source-6"></a> [End banner](../../internal/tui/term/session.go#L473) — `writeExitBanner`, `ExitCloseHint`; `TestExitBannerEndHint` in term_test.go; `attachedSetupOutput` in attach.go.

7. <a id="source-7"></a> [Host publication](../../cmd/yoloctl/resume_target.go#L35) — `publishControllerResumeTarget`, `publishResumeTarget`; `callControllerTerminal` in controller_client.go publishes before dispatch; `TestHostLifecycleResumeTargetThroughClientRoot` in resume_target_test.go.
8. <a id="source-8"></a> [Typed framing](../../internal/termio/tabrequest.go#L40) — `TabRequest`, `ValidateResumeTarget`, `ReadTabRequests`; `claimTabRequests` in cmd/yoloctl/resume_target.go and startup in main.go; chat_view.go, space_view.go and follow.go consume that context channel; `TestFollowOpensFileLinksThroughTheClaimedChannel` in follow_test.go.
9. <a id="source-9"></a> [Retained target](../../internal/tui/term/session.go#L138) — `Start`, `pump`, `ResumeTarget`; `resumeTargetKind` and `reattachArgsForPane` in internal/tui/resume_target.go; resume_target_test.go in term and tui, and reattach_completion_test.go.

10. <a id="source-10"></a> [View classification and target pinning](../../internal/tui/reopen_args.go#L1) — `parseReopenView`, `plainInteractiveShell`, `pinReopenArgs`; `reopenSpace` in reopen_space.go preserves trusted native scope and the per-TUI pin; `startPane` passes and records pinned argv. Regressions in reopen_args_test.go, reopen_space_test.go and reopen_launch_test.go.
11. <a id="source-11"></a> [Space view reconnect](../../internal/tui/spaceview/run.go#L17) — `Run`, `keepConnected` retry an unavailable stream without booting a VM.
12. <a id="source-12"></a> [Ended key routing](../../internal/tui/tui.go#L1859-L1869) — `handleExitedTabKey` calls `consumeKey`; `prefixLayer`, `prefixRoute` and `takeConsumedRelease` in internal/tui/pane_prefix.go preserve ownership through the repeat and release. Tests in internal/tui/ended_key_repeat_test.go cover Enter, Ctrl+W and `r` with a raw PTY peer, including a held key from a different pane.
