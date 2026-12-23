# Team board and ticket tool

Verification: `df91933d70c1c43e769e7f112271a3415307ebf3` and accompanying changes; ticket record and commands re-verified at `d44613d04d1f39ae90bdb26406ff45897d4d4562` and accompanying changes.

[FACT] `yolo-team` is a standalone Rust program linked into the box PATH by
`yolo.team`. The box-program build produces static musl executables for
Linux amd64 and arm64 and records their hashes. A current companion requires
its verified program. Bound older sets continue to verify against their own
receipts. Upgrade the controller and explicitly recreate a box for the new
program set. [1](#source-1) [2](#source-2) [3](#source-3) [10](#source-10)

[FACT] Run the tool under a project to use the nearest enclosing `.yolo-team/`,
or pass `--project DIR`. Managed directories/files open without following
symlinks. An atomic `.board-lock` directory serializes writers. Remove a stale
empty lock only after verifying its writer exited. Files are staged in the same
directory with their source mode before publication. [4](#source-4) [5](#source-5)
[12](#source-12)

[FACT] `ticket new`, `set` and `done` store fields in a fenced record in
`tasks/NAME/TASK.md`, preserving the body. `board --pushed REV` sets the header.
After verifying inclusion, `ticket set NAME --commit REV --pushed-in PUSH`
records the actual landed commit and push. A new commit clears the prior marker.
`ticket done NAME --no-commit --notes RESULT` archives a report, audit or
measurement with `—` in the commit cell. Cancellation remains a separate
completion. Reopening retains frozen history. Done prints references in other
tickets' Next or Waits on fields. [6](#source-6) [7](#source-7)

[FACT] The record is the first code block of `TASK.md`; the next ticket command
moves it above a title. An inconsistent record, such as a push receipt on a To do
ticket, stops every command except `ticket set` or `done` on that ticket.
[6](#source-6) [7](#source-7)

[FACT] `board --adopt` compares the current board, archive, existing records
and any old adoption snapshots. Report every conflicting current board row
and unrepresentable line before saving. Manually reconcile all conflicts
between records and the board before rendering, then run `board --adopt`
once. Existing task bodies survive. Adopted archive rows become history with
original commit, date and notes, without an invented push receipt; duplicate
visible rows collapse. A live ticket retains its live row. Unknown archive
rows remain verbatim and are reported. Snapshot-only board rows without a
record are reported unresolved. Records publish before archive, then board,
so retries recognize already covered rows. Ordinary render never reads or
creates snapshots, carries unclaimed archive rows forward and names adoption
as the remedy. Legacy month/day dates on the current board move into Notes.
[8](#source-8) [9](#source-9) [11](#source-11)

[FACT] `board` warns about active tickets without owner, orphan task folders,
closed-ticket worktrees, unexpected top-level names and Git worktrees outside
`worktrees/`. It reads `git worktree list --porcelain` if available. The layout
exempts transient lock/temp files, two old snapshots, and exact names listed
in `Layout exceptions:` in TEAM.md. [20](#source-20) [23](#source-23)

[FACT] `facts --hook AGENT` uses the selector `YOLOCTL_TEAM_SELECTOR`, for the
matching adapter and manager/coordinator role. If present, `prompt.mode`
must be team. A single block contains independently due changes to TEAM,
DIRECTIVES, STANDING and `channels/*.md`; overdue entries (strictly before
local date); installed/recorded skill mismatch; installed/offered startup
version mismatch (manager); changed findings; and largest handwritten team
file on first prompt/reset. The skill hash uses sorted sha256sum lines.
[14](#source-14) [15](#source-15) [21](#source-21)

[FACT] Findings cover unlinked archived ticket names, locally resolved commit
IDs in handwritten prose, missing/unreadable relative link targets, closed
worktrees and unexpected entries. Board scans only Next, Waits on, Notes and
Why cells. Git config is checked before one local batch object lookup; a
promisor/partial-clone setting or unavailable Git/config skips that check.
The hook returns early if file statuses, directory listings, skill files,
known link targets, date and selector are unchanged. Git lookup occurs on a
changed handwritten text digest with candidate tokens. [14](#source-14)
[21](#source-21) [22](#source-22)

[FACT] Claude, Codex and agy `SessionStart` removes conversation memory.
Claude/Codex `UserPromptSubmit` returns additional context; agy injects a
system message step at explicit `PreInvocation` 0. A changed agy process or
newest transcript CHECKPOINT also resets. Native memory is private under
`$HOME/.yoloctl-team-facts`, one record per box, root, adapter and conversation,
written after output flush. Missing/invalid conversation IDs never reuse,
advance or clear memory. OpenCode and Pi exchange opaque memory in JSON.
A failed reset is surfaced within the hook contract. Other errors exit 1
silently. [13](#source-13) [16](#source-16) [17](#source-17) [18](#source-18)
[19](#source-19)

## Sources

1. <a id="source-1"></a> [Team-feature link](../../internal/features/team_skill.go#L26-L28) — `teamSkillInstallDockerfile` installs the box PATH link.
2. <a id="source-2"></a> [Box-program build](../../helpers/browser-bridge/build.py#L103-L123) — packages `yolo-team` and its hash for both targets.
3. <a id="source-3"></a> [Companion selection](../../internal/browserbridge/pair.go#L116-L123) — the current companion requires the member.
4. <a id="source-4"></a> [Project and safe reads](../../helpers/yolo-team/src/storage.rs#L38-L168) — `project`, `open`, `stat`, `folder`, `ticket_ids`, `read_file`.
5. <a id="source-5"></a> [Atomic publication and lock](../../helpers/yolo-team/src/storage.rs#L209-L264) — `publish`, `lock`, `Lock::drop`.
6. <a id="source-6"></a> [Command lifecycle](../../helpers/yolo-team/src/main.rs#L152-L343) — `update`, `complete` and `execute`.
7. <a id="source-7"></a> [Ticket record](../../helpers/yolo-team/src/ticket.rs#L59-L314) — fields, `freeze_completion`, `split` and `validate`.
8. <a id="source-8"></a> [View rendering](../../helpers/yolo-team/src/board.rs#L231-L345) — `covered`, `history`, `normal`, `render`, `publish`; rendering (L514–556).
9. <a id="source-9"></a> [Adoption](../../helpers/yolo-team/src/board.rs#L349-L481) — `adopt`; complete board inspection (L51–146).
10. <a id="source-10"></a> [Bound verification](../../internal/browserbridge/install_linux.go#L184-L194) — older receipts can omit the member.
11. <a id="source-11"></a> [Legacy dates](../../helpers/yolo-team/src/board.rs#L710-L722) — `legacy_date` for current board rows.
12. <a id="source-12"></a> [Stage permissions](../../helpers/yolo-team/src/storage.rs#L170-L187) — source access bits set before the first write.
13. <a id="source-13"></a> [Facts hook](../../helpers/yolo-team/src/facts.rs#L1055-L1202) — `run`; reset removal (L1013–1033), `ResetFailed` (L139–193).
14. <a id="source-14"></a> [Input observation](../../helpers/yolo-team/src/facts.rs#L609-L851) — `observe_project`, `reminder`.
15. <a id="source-15"></a> [Selector](../../helpers/yolo-team/src/facts.rs#L195-L244) — `Selector`, `Prompt`, `load`.
16. <a id="source-16"></a> [Memory record](../../helpers/yolo-team/src/facts.rs#L285-L343) — `Memory`, `accept`, `memory_key`; cause state (L451–475).
17. <a id="source-17"></a> [agy signals](../../helpers/yolo-team/src/facts.rs#L867-L965) — `Transcript`, `transcript`, `agy_signals`.
18. <a id="source-18"></a> [Facts tests](../../helpers/yolo-team/tests/facts.rs#L180-L733) — real-binary adapter coverage; reminder fixtures in `facts.rs`.
19. <a id="source-19"></a> [agy hook file](../../assets/instructions-v1/hooks/agy-hooks.json#L3-L14) — registers `SessionStart` and `PreInvocation`.
20. <a id="source-20"></a> [Board warnings](../../helpers/yolo-team/src/board.rs#L725-L792) — `warnings`, `warn_worktrees`.
21. <a id="source-21"></a> [Skill hash and prompt](../../helpers/yolo-team/src/facts.rs#L526-L597) — `skill_files`, `skill_digest`, `skill_pair`, `prompt_pair`.
22. <a id="source-22"></a> [Findings](../../helpers/yolo-team/src/findings.rs#L19-L376) — `prose`, `closed_names`, `links`, `stale`, `commits`, `overdue`.
23. <a id="source-23"></a> [Layout](../../helpers/yolo-team/src/layout.rs#L5-L62) — directory names and exemptions.
