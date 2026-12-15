# Markdown file and browser navigation

Verification: `6c1a31b6c61afad0dcdd10225bacb573e3800cee` and accompanying changes.

[FACT] Native Chat resolves an ordinary relative Markdown file link against
the space’s pinned default workdir while covered by a current grant, then
against current host mount sources in decreasing length and lexical order
for ties. Read-only and nested grants participate. Exact repeats are skipped,
and each absolute file path keeps its first origin. Search uses the displayed
space and message text, so it also works in history after the sender leaves.
If the settings lookup fails, Chat shows the local navigation notice.
[1](#source-1) [2](#source-2) [11](#source-11)

[FACT] A literal `/workdir/` link in Chat names one path. The resolver strips
`/workdir` once after decoding and probes the clean absolute path under the
first covering root. For example, `/workdir/code/yoloctl/README.md` names
`/code/yoloctl/README.md`. Other absolute paths, home, schemes such as
`file:`, authority, query, controls, backslashes and escaping traversal are
ineligible. Raw control-bearing destinations are denied before display
sanitization. A file-plus-fragment opens the file. A fragment alone stays
inert. [1](#source-1) [9](#source-9) [11](#source-11)

[FACT] Follow resolves relative to the source file’s directory. Its root
is the pinned workdir if it contains the source, otherwise the source
directory. Explicit host Follow uses launch cwd by the same rule. Chained
links keep the original root and mode. Chat pictures and command-card Show
use the pinned default workdir for admission, including when a message has
an ordinary link to the same destination. [1](#source-1) [2](#source-2)
[6](#source-6) [12](#source-12)

[FACT] Admission takes up to 64 visible destinations at a time off the input
loop. Chat coalesces their paths by root, probes every participating group and
continues later batches. When the admission cache clears, retained channel
bodies rebuild so visible links are measured again. The VM reader checks the grants and opens regular
leaves by a descriptor-based no-follow walk. A missing measurement or
failed reader call leaves that search incomplete. A measured refusal only
rules out the named path. Linked host reads also refuse symlink components
and nonregular leaves and normalize the macOS system `/tmp` alias.
[1](#source-1) [3](#source-3) [6](#source-6) [11](#source-11)

[FACT] A miss keeps the destination visible and names the searched roots
on hover. Re-entering a missed or incomplete link schedules a fresh probe.
Click searches again. One readable match opens directly in the TUI and a
tie shows the full paths in **Choose a file**. On selection Chat rechecks
only the chosen file and its current origin. A lost choice closes the
picker with the remedy to click the link again. A failed measurement instead
reports the reader’s diagnostic and any remedy it supplies. Standalone Chat
gives the TUI remedy on hover and on click for readable matches. A stale message,
channel or view cannot open a file from its old result.
[2](#source-2) [6](#source-6) [12](#source-12) [13](#source-13)

[FACT] The pure renderer receives admission metadata, never reader authority.
Clickable explicit links display the label once in prose and tables; action
metadata retains the destination. Inert destinations retain their target text;
bare HTTP URLs and source mode retain their visible bytes. Copy uses displayed
text; whole-link Quote retains original Markdown through a replacement source
map and matching re-render. Drag release copies; a completed unchanged click
activates. [5](#source-5) [6](#source-6) [8](#source-8)

[FACT] Trusted native panes register one immutable navigation context on
their private tab channel. For a typed request from Chat only, the tab reader
can derive a context for the same VM space with a root that exactly matches a
current bootstrap mount source. The registered context still governs
pictures. The TUI checks launch mode and space, source liveness and generation.
A local file opens in a new bounded Follow tab or reuses an identical live
mode, space, path and root. Reopen keeps that boundary. [2](#source-2)
[7](#source-7)

[FACT] HTTP(S) activation in follow (host/VM/standalone) uses the same host URL
validation and seams.browser callback as chat. On opens explicitly; ask snapshots
the URL and requires deliberate Ctrl+O with a visible destination; off never
calls the opener. Esc or the header ✕ cancels. Paste, committed text and repeat events cannot
approve, and browser policy does not govern local file opening. Follow lays a
view out again for links only when the visible-destination probe admits a new
target; that relayout reuses the current Mermaid drawing outcome. See [Markdown pictures](markdown-images.md) for admission and Show.
[Posted-image locators](markdown-posted-images.md) are resolved through chat's
joined channels.
Clipboard behavior is unchanged. [2](#source-2) [4](#source-4) [6](#source-6)

[FACT] The bare URL scanner searches for the first ASCII space or TAB in
the original line suffix and uses the line end on a miss. The intent drops a
trailing `.,;:?!]>"'*~`, an unmatched `)`, and a `_` run closing one that
opens right before the URL or its `[label](`; the scan boundary stays.
Chat's first link trims alike. [10](#source-10)

## Sources

1. <a id="source-1"></a> [Navigation context](../../internal/filelink/navigation.go#L20) — `Context`, `Resolve`, `Accept`, `AdmitDestinations`.
2. <a id="source-2"></a> [CLI binding](../../cmd/yoloctl/file_navigation.go#L22) — `fileNavigation`, `registerFileNavigation`, `chatFileSearch`; `chat_view.go:174–205` binds Chat and `follow.go:191–209` selects the bounded reader.
3. <a id="source-3"></a> [Linked readers](../../internal/followview/navigation.go#L17) — `openBounded`, `HostProbe`, `VMReader.ProbeBatch`; `source.go:341–389` has the grant lookup and call, and `guest.go` has `guestOpen` and `guestProbe`.
4. <a id="source-4"></a> [Follow actions](../../internal/followview/links.go#L119) — `activateLink`, `browserKey`, `browserView`; model.go `work`, `Update`, `mouse`, `View`.
5. <a id="source-5"></a> [Pure link mapping](../../internal/markdownview/inline.go#L36) — `inlineMarkdownMap`; document.go `ParseOptions.Links` and body.go `parseLines`, `tableLines`.
6. <a id="source-6"></a> [Chat admission and click](../../internal/chatui/file_links.go#L74) — `linkPolicy`, `settleFileLinks`, `clearFileAdmissions`, `checkedFile`, `chooseFile`; quote.go `quoteSource`, `rendered` and mouse.go `mouseUp`.
7. <a id="source-7"></a> [Typed parent routing](../../internal/tui/tab_requests.go#L32) — `tabRequestHandler`, `chatFollowOrigin`, `handleFollowRequest`, `pinFollowSource`, `navigationForSource`; `tui.go:1231–1260` checks generations and `termio/tabrequest.go:338–354` parses the target.
8. <a id="source-8"></a> [Admission adapter](../../internal/linkview/policy.go#L10) — `Policy`.
9. <a id="source-9"></a> [Raw destination analysis](../../internal/markdownview/unsafe_links.go#L15) — `UnsafeDestinations` denies raw controls before display sanitization.
10. <a id="source-10"></a> [Bare URL scan](../../internal/markdownview/document.go#L372) — `URLAt`, `TrimURL`, `underscoreOpeners`; `chatui/render.go` `firstLink`.
11. <a id="source-11"></a> [Chat path search](../../internal/filelink/search.go#L28) — `AcceptRoot`, `roots`, `parseSearchPath`, `Find`, `Check`.
12. <a id="source-12"></a> [Separate Show policy](../../internal/markdownview/document.go#L298) — `Parse`; `chatui/pictures.go:24–60` classifies pictures and `chatui/hover.go:334–354` renders file hints.
13. <a id="source-13"></a> [Chooser and scrolling rows](../../internal/chatui/overlay.go#L539) — `overlayLines`; `mouse.go:268–281` requests a new observation on pointer re-entry.
