# Markdown file and browser navigation

Verification: `c002090eddcdca313757a08ecf853fbffc5779d6` and accompanying changes. Follow click lifetime rechecked on `fbaf9f243b18fe1dbcb90347032f792b94f52e5a` with accompanying changes.

[FACT] Native Chat resolves an ordinary relative Markdown file link against
the space’s pinned default workdir while covered by a current grant, then
against current host mount sources and covered declared host workdirs, longest first and ties lexically. Relative batches read the declaration-only host controller projection once, including stopped boxes. A failed discovery leaves the search incomplete. A strict workdir inventory identifies an unreadable box in its typed reply, and Chat hover preserves the full-path remedy. Discovery calls keep controller stderr away from the live terminal. [14](#source-14)
Read-only and nested grants participate. Exact repeats are skipped;
each absolute file path keeps its first origin. Search uses the displayed
space and message text, so history works after the sender leaves.
A failed settings lookup shows the local navigation notice.
[1](#source-1) [2](#source-2) [11](#source-11)

[FACT] A literal `/workdir/` link in Chat names one path. The resolver strips
`/workdir` once after decoding and probes the clean absolute path under the
first covering root. Other absolute paths, home, schemes
(`file:`), authority, query, controls, backslashes and escaping traversal are
ineligible. Raw control-bearing destinations are denied before display
sanitization. A file-plus-fragment opens the file. A fragment alone stays
inert. [1](#source-1) [9](#source-9) [11](#source-11)

[FACT] VM Follow searches from the document directory within its pinned root before the space bases. Upward links search solely within that document root. Explicit host Follow uses the document directory within its inherited host root. Pictures use the same search. VM Show and direct Follow use literal operands and space bases; fragments and percent escapes have file meaning in those operands. Each selected file retains its root and origin kind. [1](#source-1) [2](#source-2)
[6](#source-6) [12](#source-12)

[FACT] Admission takes up to 64 visible destinations per batch off the input
loop. Chat groups their paths by root, probes every participating group, then
later batches. A cleared admission cache rebuilds retained channel
bodies, so visible links are measured again. The VM reader checks grants and opens regular
leaves by a descriptor-based no-follow walk. A missing measurement or
failed reader call leaves that search incomplete. A measured refusal only
rules out the named path. Linked host reads refuse symlink components
and nonregular leaves and normalize macOS's `/tmp` alias.
[1](#source-1) [3](#source-3) [6](#source-6) [11](#source-11)

[FACT] A miss keeps the destination visible and names the searched roots
on hover. Re-entering a missed or incomplete link or Show chip probes afresh using the same typed input. A completed exact refusal shows the direct Follow shared-folder remedy. An incomplete lookup admits no partial results and gives the retry hint when a root disappears or the measurement fails; an unreadable workdir declaration gives its full-path remedy. A
click searches again and uses the same retry hint if a search root disappears during that lookup. One readable match opens in the TUI; a
tie shows the full paths in **Choose a file**. On selection Chat and Follow recheck only the chosen file and its current origin. A Follow chooser keeps the displayed choices through resize and document edits; after a deliberate choice it checks that exact target even if the document refreshes again. A direct Follow click likewise keeps its typed destination through document edits, with the original view generation and the exact target check. [15](#source-15) A picture choice also retains its occurrence group count from Show and drops the preview if a render changes that count or removes the reference. A lost choice closes the
picker with the remedy to click the link again. A failed measurement
reports the reader’s diagnostic and any remedy it supplies, including when checking a selected origin. Standalone Chat
gives the TUI remedy on hover and on click for readable matches; standalone
Follow gives it on click, without a chooser for a tie. Pictures keep theirs. A stale message,
channel or view cannot open a file from its old result.
[2](#source-2) [4](#source-4) [6](#source-6) [12](#source-12) [13](#source-13) [14](#source-14)

[FACT] The pure renderer receives admission metadata, never reader authority.
Clickable explicit links display the label once in prose and tables; action
metadata retains the destination. Inert destinations keep their target text;
bare HTTP URLs and source mode, their visible bytes. Message URIs stay outside
file admission; a matching explicit message reference is one inert token in
Follow. Copy uses displayed
text; whole-link Quote retains original Markdown through a replacement source
map and matching re-render. Drag release copies; a completed unchanged click
activates. [5](#source-5) [6](#source-6) [8](#source-8)

[FACT] Trusted native panes register one immutable navigation context on
their private tab channel. Typed local-file and picture requests from VM Chat and Follow can derive a context for the same space. The receiver checks the exact selected origin kind and covered root against current grants or declarations. A VM Follow registration carries its pinned space default when it differs from its document root. Host requests retain their registered boundary. The TUI checks launch mode and space, source liveness and generation.
A local file opens a new bounded Follow tab or reuses an identical live
mode, space, path and root. Reopen keeps that boundary. [2](#source-2)
[7](#source-7)

[FACT] HTTP(S) activation in follow (host/VM/standalone) uses chat's host URL
validation and seams.browser callback. On opens explicitly; ask validates and
snapshots the URL, so a refused one shows its refusal and no question, and requires deliberate Ctrl+O with a visible destination; off never
calls the opener. Esc or the header ✕ cancels. Paste, committed text and repeat events cannot
approve, and browser policy does not govern local file opening. Follow lays a
view out again for links only when the visible-destination probe admits a new
target, reusing the current Mermaid drawing outcome. Pictures and Show:
[Markdown pictures](markdown-images.md); chat resolves
[posted-image locators](markdown-posted-images.md) through its joined channels. [2](#source-2) [4](#source-4) [6](#source-6)

[FACT] Rendered blocks recognize bare HTTP(S) addresses in literal text, including
inside unmatched brackets and visible reference definitions. The GFM linkifier
and literal-text scanner share the trailing punctuation trim. When the
first inline parse splits a literal address at Markdown punctuation, the
affected document or cell is parsed again with those bytes treated as text.
The original address bytes and source offsets are used for display and
admission. The first parse's explicit links and images are preserved. A bare HTTP(S)
address reaches admission only when its visible run does not extend past
the parsed address after markup removal or escape decoding. `TrimURL` distinguishes ordinary closing
punctuation from an extension of the address. Chat’s first-link action and
source-view URL scanner retain their whitespace-word scan and trimming.
[5](#source-5) [10](#source-10)

## Sources

1. <a id="source-1"></a> [Navigation context](../../internal/filelink/navigation.go#L20) — `Context`, `Resolve`, `Accept`, `AdmitDestinations`.
2. <a id="source-2"></a> [CLI binding](../../cmd/yoloctl/file_navigation.go#L22) — `fileNavigation`, `registerFileNavigation`, `chatFileSearch`; `chat_view.go:174–205` (Chat binding), `follow.go:191–209` (bounded reader).
3. <a id="source-3"></a> [Linked readers](../../internal/followview/navigation.go#L17) — `openBounded`, `HostProbe`, `VMReader.ProbeBatch`; `source.go:341–389` (grant lookup, call); `guest.go` `guestOpen`, `guestProbe`.
4. <a id="source-4"></a> [Follow actions](../../internal/followview/links.go#L120) — `activateLink`, `findFile`, `finishFileSearch`, `checkSearchFile`, `browserKey`, `browserView`; model.go `work`, `Update`, `mouse`, `View`; pictures.go `pictureChoiceCurrent`, `keepDrawnPictures`.
5. <a id="source-5"></a> [Pure link mapping](../../internal/markdownview/gm_walk.go#L2219) — `link`, `autolink`, `emitPlainText`, `visibleLinkLabel`, `protectBareAddresses`; links.go `linkShape`; document.go `ParseOptions.Links` and `ShowLinks`; gm_addresses.go `gmLiteralAddresses`, `sameParsedLinks`.
6. <a id="source-6"></a> [Chat admission and click](../../internal/chatui/file_links.go#L86) — `linkPolicy`, `settleFileLinks`, `clearFileAdmissions`, `checkedFile`, `chooseFile`; quote.go `quoteSource`, `rendered` and mouse.go `mouseUp`.
7. <a id="source-7"></a> [Typed parent routing](../../internal/tui/tab_requests.go#L32) — `tabRequestHandler`, `chatFollowOrigin`, `handleFollowRequest`, `pinFollowSource`, `navigationForSource`; `tui.go:1231–1260` (generations), `termio/tabrequest.go:338–354` (target).
8. <a id="source-8"></a> [Admission adapter](../../internal/linkview/policy.go#L10) — `Policy`.
9. <a id="source-9"></a> [Raw destination analysis](../../internal/markdownview/unsafe_links.go#L16) — `UnsafeDestinations`.
10. <a id="source-10"></a> [Bare URL scan](../../internal/markdownview/document.go#L431) — `URLAt`, `TrimURL`, `underscoreOpeners`; `chatui/render.go` `firstLink`.
11. <a id="source-11"></a> [Shared path search](../../internal/filelink/search.go#L140) — `Origins`, `AcceptOrigin`, `FindInputs`, `Check`, `ExactTarget`.
12. <a id="source-12"></a> [Separate Show policy](../../internal/markdownview/document.go#L339) — `Parse`; `chatui/pictures.go:24–60` (pictures), `chatui/hover.go:334–354` (file hints).
13. <a id="source-13"></a> [Chooser and scrolling rows](../../internal/chatui/overlay.go#L541) — `overlayLines`; `mouse.go:268–281` (re-entry probe).

14. <a id="source-14"></a> [Declaration-only projection](../../cmd/yoloctl/controller_views.go#L354-L364) — `space.workdirs`; strict grouping in space.go `workdirsForSpaceShowMode`, host-only registry in controller_internal.go, client in file_navigation.go `followWorkdirs`, follow.go `followDefault` and file_navigation_test.go.

15. <a id="source-15"></a> [Direct click regression](../../internal/followview/direct_click_edit_test.go#L25) — content changes during search and exact-target checks; stale view generation remains refused.
