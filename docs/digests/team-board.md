# Team board and ticket tool

Verification: `53018e0698203de9fb5e4bb099bf75be1d2acc01` and accompanying changes.

[FACT] `yolo-team` is a standalone Rust program linked into the box PATH by
`yolo.team.skill`. The box-program build produces static musl executables for
Linux amd64 and arm64 and records their hashes. A current companion requires
its verified program. Bound older sets continue to verify against their own
receipts. Upgrade the controller and explicitly recreate a box to pick up the
new program set and feature recipe. [1](#source-1) [2](#source-2) [3](#source-3) [10](#source-10)

[FACT] Run the tool under a project to use the nearest enclosing `.yolo-team/`,
or pass `--project DIR` for `DIR/.yolo-team/`. The command runs with the box
user's existing filesystem grants. It resolves ticket IDs as single path
components, opens managed directories and files without following symlinks,
and serializes reads and writes with an atomic `.board-lock` directory.
Remove a stale empty lock only after verifying its writer exited. Files are
staged and published within the same directory. Edits and snapshots apply
the source access mode before writing staged bytes. [4](#source-4) [5](#source-5)
[12](#source-12)

[FACT] `ticket new`, `ticket set` and `ticket done` store fields in a
`yolo-team-ticket` fence at the top of `tasks/NAME/TASK.md` while preserving the
Markdown body. Explicit `ticket set` can register an existing task outside the
initial adoption, including an archive-only ticket. Its historical archive row
stays in place. Successful edits regenerate `BOARD.md` and `ARCHIVED.md`.
`board --main REV --pushed REV` records the header tips supplied by the caller.
Commit and push information comes from the caller's Git workflow. The tool
renders full `YYYY-MM-DD` dates. `ticket done` defaults to the current local
calendar date. [6](#source-6) [7](#source-7)

[FACT] `ticket set --pushed-in REV` confirms the current completion was in a
push. That command and `ticket done --cancelled REASON` freeze the completion
in `archive_history` in the same atomic ticket write as the current marker.
Reopening clears the current marker and keeps the frozen row. Repeating a
push or rerendering adds no duplicate. A replacement commit needs its own
confirmation. A render failure after the ticket write names the saved file.
`yolo-team board` derives both views again from the saved ticket records.
[6](#source-6) [7](#source-7) [8](#source-8)

[FACT] Explicit `board --adopt` takes snapshots of the old board and archive,
imports the board's registered rows, and skips existing ticket blocks. It
keeps historical archive rows in their original order after the new frozen
rows. Legacy dates without a year render as `—` with the original date in
Notes. Existing full dates carry through. Retries reuse the snapshots.
[8](#source-8) [9](#source-9) [11](#source-11)

## Sources

1. <a id="source-1"></a> [Team-feature link](../../internal/features/team_skill.go#L26-L28) — `teamSkillInstallDockerfile` installs the box PATH link.
2. <a id="source-2"></a> [Box-program build](../../helpers/browser-bridge/build.py#L104-L135) — packages `yolo-team` and its hash for both targets.
3. <a id="source-3"></a> [Companion selection](../../internal/browserbridge/pair.go#L126-L133) — the current companion requires the member.
4. <a id="source-4"></a> [Project and safe reads](../../helpers/yolo-team/src/storage.rs#L38-L130) — `project`, `folder`, `ticket_ids`, `read_file`.
5. <a id="source-5"></a> [Atomic publication and lock](../../helpers/yolo-team/src/storage.rs#L172-L227) — `publish`, `lock`, `Lock::drop`.
6. <a id="source-6"></a> [Command lifecycle](../../helpers/yolo-team/src/main.rs#L132-L291) — `update`, `complete` and `execute`.
7. <a id="source-7"></a> [Ticket record](../../helpers/yolo-team/src/ticket.rs#L154-L248) — `freeze_completion`, `encode`, `split` and `validate`.
8. <a id="source-8"></a> [View rendering](../../helpers/yolo-team/src/board.rs#L334-L415) — ordered board sections, frozen completions and historical archive rows.
9. <a id="source-9"></a> [Adoption](../../helpers/yolo-team/src/board.rs#L233-L310) — source snapshots and resumable ticket writes.
10. <a id="source-10"></a> [Bound verification](../../internal/browserbridge/install_linux.go#L200-L210) — older receipts can omit the member.
11. <a id="source-11"></a> [Legacy dates](../../helpers/yolo-team/src/board.rs#L541) — month-day values survive in Notes.
12. <a id="source-12"></a> [Stage permissions](../../helpers/yolo-team/src/storage.rs#L133-L150) — source access bits set before the first write.
