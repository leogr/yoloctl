# Live file view

Verification: `9ab39bd2608c860aff19de02b54a721a738f0df7` and accompanying changes.

[FACT] Host-only `yoloctl follow PATH [--space SPACE] [--format auto|text|markdown]`
opens one live pane. Default mode pins the selected space and absolute VM path;
relative paths search the pinned default workdir, covered declared host workdirs and space grant roots. A unique match pins its path and root; a tie shows full paths. An unresolved command searches again on the one-second cadence or refresh. A literal parent-relative operand outside every grant returns an explicit refusal with the shared-folder remedy. Losing a grant during a multi-root lookup keeps the unresolved view available for refresh; on a link click it asks for a link refresh and opens nothing. A completed search with no bases displays “No shared folders to search”. A lost explicit choice waits for refresh. After selection, refresh reads the same pinned file. [18](#source-18) A literal `~name` is
workdir-relative. The forms `~` and `~/...` expand to the host user's home.
Each read or completion rechecks the running VM and current bootstrap grants. It never boots a VM,
changes mounts, updates a controller or falls back to host reads. `--host`
explicitly reads an ordinarily readable host regular file, relative to launch
cwd, without a VM; it rejects an explicit `--space`. In-box and operator
invocations are refused. The pane title and standalone window title show a
path relative inside the space default workdir (launch cwd for `--host`) or
absolute outside. This display
base is pinned at launch; the reader keeps its absolute path. The file name is
not repeated inside the view: body row zero starts the file viewport, all but
the footer row are available to it, and pointer hits use that same origin.
Only drawn document rows are targets: not the space below a short document,
not the start-command rows. A resting pointer's hint survives a refresh.
[4](#source-4) [10](#source-10) If the base is
unavailable, an absolute or home-expanded target keeps its absolute title; a
relative VM target still requires its default workdir. [12](#source-12)
Auto mode recognizes `.md` and `.markdown` regardless
of case. [1](#source-1) [2](#source-2)

[FACT] The VM reader is the installed companion, `/opt/yoloctl/bin/yoloctl
follow --internal-vm-reader [--stream]`, run through `vm.ShellCommand` as the
ordinary VM user without sudo, with the request as JSON on stdin. Only those
two exact forms are dispatched, before any CLI setup; the flag is not public.
A companion of another build without the reader rejects the flag in
Follow's read-only startup and creates nothing. When a reader attempt ends
without a valid reply and the space's bootstrap selects another bundle than
this CLI, the error adds the selected-build remedy (`yoloctl space start
SPACE --update-controller`). Follow first resolves the CLI identity on a
failed-reply path with a known selected bundle. It compares with the bundle
from that attempt's grant lookup. Reply failures include invalid snapshot,
picture, listing or probe payloads. Successful replies, structured refusals
and caller cancellation skip identity resolution. Matching or unknown identities
carry only the original diagnostic.
The reader ignores unknown request fields and
refuses an unknown operation. Its own watchdog ends it when one request
outlives five seconds (read, listing) or two minutes (link probe, picture);
the Python reader it replaces stopped every non-picture request at five
seconds, so a link check on a stalled mount now waits up to two minutes. A
retained reader waiting for its next request has none.
[3](#source-3) [16](#source-16) A Firecracker Follow pane keeps one such
`--stream` reader. Each poll rechecks VM status and takes grants, disk and backend from
the current space record. A different disk or backend retires the command.
Requests and replies carry matching numbers. An invalid reply or transport
failure retires the reader. A previously answering connection gets one fresh
attempt within the poll budget, starting with VM and grant selection. A file
refusal keeps the connection. Lima reads, completion, file-link checks and
picture reads each use a finite command. [14](#source-14) [15](#source-15) Directory
handles walk the grant and selected path with no-follow opens; every symlink
component and nonregular leaf is refused. Linux ancestors use search-only
handles, while listing opens only the selected directory for reading. A refusal
suggests a direct path within a current grant. Host mode uses ordinary symlink
semantics but refuses nonregular files. VM completion with an empty token offers merged relative children of the same search bases, followed by the absolute grant roots. Typed
relative prefixes keep their spelling, and a leading dot in the current
component reveals hidden names. Selecting an absolute grant root lists
its guest children. A directory read error fails the listing. Completion uses
up to 512 guest directory entries, a
two-second timeout and `NoFileComp` on success or error. Workdir resolution
when starting the command follows its caller. VM polling uses short attempts
and retries. A file-link check can wait up to two minutes, canceled with
its view. Inherited subprocess pipes drain for up to two minutes after the
leader exits, with earlier caller cancellation. If workdir settings or
listing are unavailable, empty-token completion can still show the known
grant roots. Only explicit host mode uses host enumeration. [1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Files through 2 MiB are read completely. Above that, only one active
1 MiB window is kept and shown as plain text, even for forced Markdown; the
footer names its byte range and omitted bytes. Page keys browse earlier/later
windows. If a paused file grows past 2 MiB, the first window includes
the current reading position, including a scroll during the first poll. Later
polls refresh that window, also after a large-file replacement clamps it. UTF-8 edges
are trimmed without scanning for a newline. Returning
below the threshold restores the selected format. Every refresh hashes the
complete small file or active window, even with unchanged size/mtime. Unchanged
VM bytes return metadata only; a changed response carries the same hashed
buffer. Offset/length/mode join the hash in the comparison key. This is a live
view, not lossless logging or an atomic concurrent-write snapshot.
[2](#source-2) [3](#source-3) [4](#source-4)

[FACT] One-second polling and manual `r` share a single background read/render
job. Resizes coalesce, obsolete results are ignored, and close cancels and
joins owned work. When the view returns normally, it kills and reaps its reader group. A TUI tab close kills the Follow process itself. Its input pipe closes, the SSH client sends EOF, and the guest reader exits.
Initial display follows the end; scrolling up pauses end-follow while refreshing
the active bytes. `f`/End resumes. An accepted render keeps the paused top row
if its source origin and laid-out text and ranges still match at that position.
This preserves overlapping table subrows and rows adjacent to separators across
refreshes. Other renders restore the source-byte anchor. Line starts use file bytes,
so a window overlap counts both bytes of CRLF even when the display
uses one newline. Wrapped rows map through the Markdown or tab expansion
back to the file, including skipped controls and replaced invalid bytes.
A picture failure note adds no file bytes. A byte at
a shared wrap boundary selects the row starting there. Positions remain best-effort and clamp
after rewrites. Rename-save follows the pinned name. Failures keep the last
display marked unavailable until an actual successful read. A confirmed
stopped VM labels retained content in the footer and puts the pinned space’s
start command on separate rows when needed to fit the pane. Cached resize/source/theme rendering does not clear that state. Changed content clears
selection. File-link checks can finish after publication. An unfinished link
stays inert, and a successful reply survives a refresh or resize of the same
snapshot. Rewrites and manual refresh discard the previous checks. Manual
refresh also clears the stale file-link refresh advice, preserving other notices
and source-read failure status.
[2](#source-2) [4](#source-4) [13](#source-13)

[FACT] Markdown parsing/layout/copy geometry comes from `markdownview`, with
unlimited document rows for this caller; chat retains its default row bound.
A `choices` fence in a followed file wraps the full question and answer lines
as code and keeps the original text available for copy. [17](#source-17)
Admitted `mermaid` fences are drawn as described in [Mermaid views](mermaid-views.md),
and linked local pictures as in [Markdown pictures](markdown-images.md).
[References to posted images](markdown-posted-images.md) show their caption.
Ctrl+S toggles source below the size threshold. Wide tables use the shared
[counted fallback ladder](markdown-renderer.md): labelled rows when even compact columns cannot fit, or an explicit limit notice with bounded text.
Columns that hold their longest unbreakable runs wrap open without a gutter or controls. Otherwise clipped rows start closed: ▸ toggles one, `w` toggles all. Refresh retains
state by table/columns/first-cell/duplicate occurrence; source mode and the control-free wrapped layout preserve it.
Budget refusal is visible. Cross-cell copy includes hidden reached cells;
within-cell drags stay partial. [11](#source-11)
Labels/notices do not enter drag-copy text. As in chat, releasing a drag
(the pointer left the pressed cell) copies the selection's displayed text,
table cells as laid out, through the host `seams.clipboard` callback, with chat's
notices (copied characters/lines, clipboard off, over 1 MiB). A click alone copies
nothing; `y` or Ctrl+Shift+C copies the selection again; clearing the highlight
mid-drag (Esc, Ctrl+S) ends that gesture without a copy. [10](#source-10) In the
TUI an ended follow pane offers [Reopen](tui-reattach.md) with its exact launch
argv (absolute path, `--host`/`--space`, `--format`, original navigation root and actual reader mode); an implicit space is the one pinned
at launch. Code-copy controls
use the same policy; Tab, Enter and Esc work [command cards](tui-command-chips.md) and their [▶ Run](tui-command-run.md) chips. Terminal controls are sanitized; relative Markdown file links and HTTP(S) use the explicit bounded
[navigation actions](markdown-navigation.md). There are no chat identities,
Quote actions or implicit effects. Close
ends the local follow view. Component tests cover current-grant refusal,
changed/unchanged wire payloads, edits/replacement/shrink, complete 2 MiB
Markdown beyond chat's row limit, window browsing, slow reads and cancellation.
These establish component behavior, not native terminal or live backend parity.
[4](#source-4) [5](#source-5) [6](#source-6) [9](#source-9)

[FACT] Body rows keep the terminal background behind and after their text, as
chat transcript rows do. Prose, headings, pipe text and tables have no row fill;
only code cards (and a selection) carry their own background. Only the footer
keeps its status-row fill. A cell-level regression checks the default, dark
and light themes. [7](#source-7) [8](#source-8)

## Sources

1. <a id="source-1"></a> [CLI and completion](../../cmd/yoloctl/follow.go#L76) — `newFollowCmd`, `absoluteFollowPath`, `currentFollowGrants`, `completeFollowPaths`. `TestFollowCompletionOpensWorkdirRelativePath` in cmd/yoloctl/follow_test.go covers the Cobra reply and opening its relative result.
2. <a id="source-2"></a> [Sources and transport](../../internal/followview/source.go#L26) — limits, `HostReader.Read`, `VMReader.readOnce`, `VMReader.call`, `Within`.
3. <a id="source-3"></a> [VM descriptor reader](../../internal/followview/guest.go#L1) — `IsGuestReader`, `guestBudget`, `watchdog`, `serveGuest`, `guestAnswer`, `guestOpen`, `guestList`, `guestProbe`; `snapshotOpen` in source.go is shared with `HostReader.Read`; dispatch in cmd/yoloctl/main.go; guest_test.go.
4. <a id="source-4"></a> [View and job ownership](../../internal/followview/model.go#L182) — `renderFile`, `jobs`, `Model.work`, `Model.Update`, paused_growth_test.go, `scroll`, `sameTopRow`, `fileLineStarts`, `anchorOffset`, `captureAnchor`, `placeAnchor`, window_anchor_test.go, wrapped_anchor_test.go, `View`, `Run`. Wheel and reflow regressions in `internal/followview/wheel_test.go`.
5. <a id="source-5"></a> [Source regressions](../../internal/followview/source_test.go#L44) — temporary-file and fixed-reader transport tests; model_test.go covers rendering/input/state and cmd/yoloctl/follow_test.go covers selection/completion.
6. <a id="source-6"></a> [Shared layout option](../../internal/markdownview/document.go#L1) — `LayoutOptions.UnlimitedRows`; internal/tui/confirm_close.go `closeEffect` and tui.go `opensLiveSurface` own pane routing/closing.
7. <a id="source-7"></a> [Body row painting](../../internal/followview/model.go#L1425) — `View`, body `Paint` fill.
8. <a id="source-8"></a> [Background regression](../../internal/followview/background_test.go#L18) — `TestBodyRowsKeepTerminalBackground`.
9. <a id="source-9"></a> [Reopen classification](../../internal/tui/reopen_args.go#L29) — `parseReopenView` `follow` case, `pinReopenArgs`; `viewEndAction` in reattach.go; follow cases in reopen_args_test.go, reopen_test.go and reopen_launch_test.go.
10. <a id="source-10"></a> [Copy on release](../../internal/followview/model.go#L1298) — `copyText`, `clearSelection`, `mouse`; `TestDragCopiesOnReleaseAndControlsStayInert`, `TestReleaseCopyFollowsChatPolicy`, `TestClearingMidDragEndsTheGesture` in model_test.go; host callback in cmd/yoloctl/follow.go applies `seams.clipboard` and OSC 52 evaluation.

11. <a id="source-11"></a> [Compact follow rows](../../internal/followview/table_compact.go#L1) — `toggleTableRows`, `followKey`; table_compact_test.go.

12. <a id="source-12"></a> [Path title](../../internal/followview/model.go#L1425) — `Options.Workdir`, `Model.View`, `Within`; cmd/yoloctl/follow.go `newFollowCmd` pins the title base. Header-free viewport/scroll/copy/footer cases in row_layout_test.go; title cases in internal/followview/title_test.go and CLI base/path checks in cmd/yoloctl/follow_test.go.
13. <a id="source-13"></a> [Link admission](../../internal/followview/model.go#L674) — `acceptLinkBatch`, `recordLinkAdmissions` and snapshot checks in `Update`; overlapping refresh, resize and rewrite in publish_test.go.
14. <a id="source-14"></a> [Firecracker reader lifetime](../../internal/followview/session.go#L15) — `ForView`, `exchange`, `stop`.
15. <a id="source-15"></a> [Connection regressions](../../internal/followview/session_test.go#L19) — reselection, retry, reply framing and cleanup.
16. <a id="source-16"></a> [Build remedy](../../cmd/yoloctl/follow.go#L342) — `currentFollowGrants` captures a known selected bundle for the lazy `VMAccess.Remedy`; `withRemedy` and `VMReader.call` in internal/followview/source.go; `TestReaderRemedyOnlyWithoutAValidReply` and `TestReaderRemedyForRejectedPayload` in guest_test.go.

17. <a id="source-17"></a> [Choices fence regression](../../internal/followview/choices_test.go#L11) — all question and answer bytes at narrow and wide widths.

18. <a id="source-18"></a> [Initial resolution](../../internal/linkview/picker.go#L155) — `ResolveInitial`, `Picker`; shared candidates and checks in internal/filelink/search.go.
