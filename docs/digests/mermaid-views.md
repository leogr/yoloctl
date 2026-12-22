# Mermaid drawings in Markdown views

Verification: `c002090eddcdca313757a08ecf853fbffc5779d6` and accompanying changes.

Follow diagram identity verified on `f6c120cfff4bf851885c4befccc98669968f9671` and accompanying changes.

Text viewport verified on `94d5d5b4d421f6fa0248aa37749bb61f959b2e3d` and accompanying changes.

[FACT] `markdownview.Parse` takes an optional non-blocking `Diagrams` lookup,
called (in rendered mode only) with the source of each closed, unquoted fence whose info
string is exactly `mermaid`, case-insensitive. A drawing replaces that fence's
code rows with its rows: card-styled Code lines tagged with the fence number,
never highlighted or re-wrapped when requested at `DiagramWidth` (the layout
width minus both card paddings). The opener keeps the fence source in `Block`
for its copy control. A note adds one dim italic Decor row after the closer and is omitted from
copy. A pending diagram can suppress the code rows while keeping that note
and the opener’s original-source copy control.
Chat uses the same opener predicate when assigning rows to diagram occurrences.
[1](#source-1) [2](#source-2) [5](#source-5)

[FACT] Drag copy of a text drawing takes its visible text. With source maps, every drawing row
maps to the whole fence content as one unit: a Quote selection that covers the
whole uncropped drawing quotes the fence source. A clipped drawing requires
the opener and closer for an exact Quote. [3](#source-3) [5](#source-5)

[FACT] The views keep successful width fits. Width or worker row overflow
requests the authored natural layout. When a drawing exceeds the card width
or available body height, the viewport crops to the card interior and up to
half the body height. It reports the visible row and column range and keeps
wide glyphs whole. Each fence occurrence has its own offsets and Source mode.
The focused canvas owns arrow and wheel panning and a drag through release.
Ordinary drag copy uses the visible text and the host clipboard policy.
**Text** restores the drawing position. [12](#source-12) [13](#source-13) [14](#source-14)

[FACT] Follow keeps the pan position, Source mode and visible image when
an editor saves by renaming a file over the pinned path. The diagram key
uses the path, window start, occurrence and fence source. A changed
diagram gets its own view. [4](#source-4) [11](#source-11) [12](#source-12)
[16](#source-16) [17](#source-17)

[FACT] At a new card width, a retained natural grid stays visible while
the view checks the ordinary fit for that width. In Follow, an outside
press exits Pan and also starts the usual click or drag on that row.
[4](#source-4) [9](#source-9) [14](#source-14)

[FACT] An `LR` flowchart fitted as `TD` shows `drawn top-down to fit` in that
note row. Its drawing and note belong to the requested inner card width.
Resizing Follow or toggling the Chat participants panel can restore the
horizontal layout when it fits. The original source remains the basis for
Copy code and whole-diagram Quote. [2](#source-2) [4](#source-4)
[6](#source-6) [9](#source-9) [10](#source-10)

[FACT] Follow publishes Markdown with cached drawings independently of
worker replies. It admits fences in source order, counts repeated occurrences
toward the first 20, and gives later occurrences a reason note. Eligible
cache misses first show a pending card. At the original five-second publish
point, the source rows appear with `mermaid: drawing…`, even for queued
fences. A late placeholder layout or unchanged read keeps an overdue wake
pending until the installed view exposes the source. A still-wanted source,
card width and width method keep the same
attempt and deadline across file updates. The valid drawing or final reason
arrives as a view event. Link checks keep their own publish path and
unchecked links stay inert. A display-to-source map keeps a paused reading
position across replacements. A changed row at or above the selection's last
line clears it. A current transient reason can be retried with `r`.
[4](#source-4) [6](#source-6) [11](#source-11)

[FACT] `markdown.mermaid` in `tui.yaml` defaults on; `false` gives `follow` no
renderer, so fences stay code cards with no note. `follow` uses the process
client and closes it on exit. Chat gets the renderer only when the preference
is on and the process is on the host (`mermaid.OnHost`), so a box or VM keeps
code cards with no note. [7](#source-7) [8](#source-8)

[FACT] Chat parses on the UI goroutine and only looks drawings up
(`Client.Lookup`). After every update, `settleDiagrams` lays out the current
channel and counts the admitted fence occurrences whose code or drawing rows
are visible, top to bottom, repeats included: the first 20 may draw, the
visible ones past them show `mermaid: not drawn (too many diagrams)`, cached or
not. A new screen (width, height, follow, a user scroll or message selection,
a new message while following, filter) recounts from that one layout and
clears transient answers; layout changes from drawings never make a new
screen, and within one the counts only grow, so they settle. Each body records
its fences' class, pending and transient state; one built for another class,
waiting for a drawing now cached, or showing an earlier screen's transient
answer is rebuilt. Before that a paused view anchors its top row, and the
rebuild carries a reading position over: a line outside the fences keeps its
place among them, a fence's opener, closer or note stays that line, a content
row its row. A highlight in a rebuilt body clears. Pending chat fences show their source immediately. Quote replays a
body's outcomes, so a whole drawing quotes its fence. Image chips and the literal table fallback both use the same drawing-aware
parse and fence map. [9](#source-9) [10](#source-10)


[FACT] Both views pick the shortest source among their eligible queued fences,
with the original order breaking ties. An active render keeps the single
client slot while it is still wanted. Superseded widths, removed fences and
view closure cancel the work. A stale reply leaves the current attempt
alone. Transient results advance the queue and stay visible until an explicit
follow refresh or a new eligible chat screen. Smaller fences arriving after
a current slow one begins can still wait for it. [4](#source-4) [9](#source-9)


[FACT] Chat and Follow add **Image** to a drawn fence when their terminal
owner qualifies graphics. The text drawing keeps its position when an
image opens. **Source** or **Text** releases the tile. [15](#source-15)

## Sources

1. <a id="source-1"></a> [Mermaid fence eligibility](../../internal/markdownview/document.go#L330) — `MermaidFence`, `ParseOptions.Diagrams`, `Diagram`, `DiagramWidth`.
2. <a id="source-2"></a> [Drawing rows](../../internal/markdownview/gm_walk.go#L1206) — `fence`; body.go `drawDiagram`.
3. <a id="source-3"></a> [Quote mapping](../../internal/markdownview/quote.go#L110-L237) — `LineSource.Diagram`, `LineStart`, `LineEnd`.
4. <a id="source-4"></a> [Follow drawing](../../internal/followview/mermaid.go#L22) — `drawBudget`, eligibility, attempt lifetimes, fallback timer and queue.
5. <a id="source-5"></a> [Hook regressions](../../internal/markdownview/diagram_test.go#L1) — drawing rows and width, fallback note, lookup scope, whole/partial Quote; `FuzzDiagramSourceMap`.
6. <a id="source-6"></a> [Follow regressions](../../internal/followview/mermaid_test.go#L1) — occurrence limit, source and draw timing across appends, late fallback delivery, unchanged poll before a wake, stale cancellation, transient retry, anchor, selection and fit note on resize.
7. <a id="source-7"></a> [Preference](../../internal/config/tui.go#L112) — `TUIMarkdown`, `MermaidEnabled`, template; `newFollowCmd` in cmd/yoloctl/follow.go; `TestHostFollowNeverResolvesASpaceOrVM` in follow_test.go.
8. <a id="source-8"></a> [Chat wiring](../../cmd/yoloctl/chat_view.go#L1) — `configureChatDiagrams`; `TestChatDiagramsFollowPreferenceAndHost` in chat_browser_test.go; `Client.Lookup`, `OnHost` in internal/mermaid/client.go.
9. <a id="source-9"></a> [Chat drawing](../../internal/chatui/mermaid.go#L1) — `diagramFor`, `parseDiagrams`, `fenceLines`, `settleDiagrams`, `visibleFences`, `rebuildDiagramBodies`, `holdReadingPosition`, `carryLine`, `requestDiagram`, `diagramResult`; `body` in transcript.go, `buildTranscript` in view.go, Quote lookups in quote.go.
10. <a id="source-10"></a> [Chat regressions](../../internal/chatui/mermaid_test.go#L1) — drawing and Quote, twenty occurrences with repeats, scrolling, partly visible fences, tall drawings, resize, transient answers, reading position, fit with participants open/closed and no renderer; `FuzzCarryLine`.
11. <a id="source-11"></a> [Follow publication](../../internal/followview/model.go#L540-L658) — `request`, diagram owner and link admissions.
12. <a id="source-12"></a> [Viewport layout](../../internal/markdownview/diagram.go#L15) — `DiagramID`, `DiagramPosition.Crop`, `diagramCells` and the controls.
13. <a id="source-13"></a> [Chat pan input](../../internal/chatui/diagram_input.go#L1) — `diagramAction`, `diagramMouse`, `diagramKey`.
14. <a id="source-14"></a> [Follow pan input](../../internal/followview/diagram_input.go#L1) — `diagramAction`, `panDiagram`, `diagramMouse`, `diagramKey`.
15. <a id="source-15"></a> [Shared graphics state](../../internal/markdownview/diagram_images.go#L1).
16. <a id="source-16"></a> [Source and pan after a save](../../internal/followview/mermaid_test.go#L122-L138) — `TestFollowDiagramSourceSurvivesRenameSave`.
17. <a id="source-17"></a> [Image after a save](../../internal/followview/diagram_images_test.go#L12-L55) — `TestFollowDiagramGraphicsCapabilityAndRelease`.
