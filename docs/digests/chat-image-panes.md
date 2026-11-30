# Chat image panes

Verification: `fc48bca38d7777c07e13bb1610611f9a15c8c17d` and accompanying changes; preview area and hover on `e05d46a47654617a90ab791905dafbf7f8a9b000` and accompanying changes. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes; standalone Follow on `9f7b734e0dce17d8902111bed1cb659e47c0305d`.

[FACT] A native chat pane claims the TUI's image channel first thing. Its
bridge relays the host's capability, ready and error frames to the chat model
and, when the channel ends, withdraws support. A message offers Show image only
while the host advertises support and the pane's colour profile is truecolor
(a reduced profile would rewrite the placeholder colour that names the image)
and the pane is connected and may send to its channel, and only for a message with a server
message ID and a server artifact or published attachments, each previewed on
its own. Asking captures the room, disk, human and channel identities at
that moment and sends one preview request with the artifact tuple, the
`[file NAME · SIZE]` chip text and the area the host fits the image in
without enlarging it: the text width and the transcript's steady height (a
one-line draft, no reply or notice), less the chip row, each at most 256.
On resize, the pane refits one preview at a time, checking the current
dimensions again after the pending result. [1](#source-1) [2](#source-2)

[FACT] A pane keeps up to `seams.image_previews` previews (default 5).
At capacity, the host retires the oldest preview when it places the new
one, including a picture opened by hand. A pending read uses no display
place. The host names each retired request and token, and refitting an image
keeps its original placement order. A late reply cannot restore a retired
placement. On a ready reply for its own request and generation the pane
draws the preview right under the displayed row holding its chip (the chip's
last row when it wraps; after the text when no line holds the chip's button) as
decor rows of placeholder cells (U+10EEEE with row and column marks) in the
image ID's 24-bit colour; a press on them snaps a selection to the end of that
row. Clicking ✕ releases the image by its token. While previews apply,
each of the message's own image chips (its name and Show button,
[chat file chips](chat-file-chips.md)) opens its own image. The footer action, for the
keyboard, shows the first image, then each next one ("Show image 2 of 3"),
then hides it. A shown preview is requested again, the old image released,
when it no longer fits the area or the bound that held it changed; one held
only by its own size keeps its cells. A pending request is not repeated; its
answer is checked in turn. Hovering never underlines the image's rows. The body cache key includes the chips' message ID, so own
chips become buttons on the echo. File
chips enter the parsed body as one-rune private-use tokens the message does
not contain and are then replaced with their literal labels, filtered for
placeholder characters like message text, so a file name is never read as
Markdown, a typed look-alike stays text, copy yields the label and a wrapped
chip keeps the action on every row. A chip inside a table, whose column
widths are fixed when parsed, enters as a run of its token as wide as its
label, so the table is laid out for the label, and the run is then swapped
for the literal label; it shows exactly, inside code or emphasis too, but
without the click action, and the footer action still applies (scope
accepted by the coordinator). Rows drop the action where no preview applies. An error reply
collapses it with a short reason. A ready reply for another request, or after
the request was replaced, is released at once. A new capability generation or
withdrawn support collapses a shown preview, and so do a reduced colour
profile, a lost connection and any membership state other than joined for the
image's channel; collapsing releases a shown image. [1](#source-1) [3](#source-3)

[FACT] Literal placeholder characters in message text display as spaces, so
only a pane's own preview rows draw image cells; copy, Quote and the source
copy keep the original text. [1](#source-1) [3](#source-3)

[FACT] Standalone `yoloctl chat` is its own image host when it has no TUI
image channel, `YOLOCTL_TUI` is not `1` and `seams.images` is on; inside a TUI
without a channel it shows chips and never probes its tab's emulated terminal.
Standalone `yoloctl follow` uses the same host for its
[linked local pictures](markdown-images.md). A chat reference to a
[posted image](markdown-posted-images.md) uses the source channel for both
the read and membership-loss cleanup.
At start it sends the same version, non-storing graphics and CSI 16t queries
(again on focus) and advertises the outcome as generation 1. It answers
requests like the TUI broker: stale, unsupported, a cache hit, busy while its
single read/decode job runs for another file, then `not_png`, `too_large` or
`failed`; it keeps up to `seams.image_previews` shown too.
The job uses the view context with a two-minute fail-safe. It
reads through the same host controller reader for the view's space, prepares
for the requested area, deletes its previous image, transmits and replies ready only
after the transmit is written. A changed cell size starts a new generation and
empties the cache; a release with the shown token or exit deletes the image.
Every frame passes the TUI's placeholder filter, so only the shown preview's
cells display. [4](#source-4)

## Sources

1. <a id="source-1"></a> [preview_image.go](../../internal/chatui/preview_image.go#L1) — `PreviewCapabilityMsg`, `PreviewReadyMsg`, `PreviewErrorMsg`, `previewArtifacts`, `chipAction`, `previewWidth`, `previewSpace`, `imageRowsFor`, `fits`, `canPreview`, `nextPreview`, `imageActionLabel`, `stepPreview`, `togglePreview`, `requestPreview`, `resizePreview`, `releasePreview`, `previewUpdate`, `previewChip`, `previewRow`, `previewRows`, `chipText`, `placeChips`, `literalChipLines`, `swapText`; the `trueColor` field, message action, `actPreview`, the body cache key, preview placement in `transcript`, `pointAt` in selection.go, `transcriptWidth`/`textWidth`/`steadyBodyHeight` in view.go, `isPreviewRow`, hover.go, model.go, mouse.go.
2. <a id="source-2"></a> [chat_image_preview.go](../../cmd/yoloctl/chat_image_preview.go#L1) — `claimChatPreviews`, `configure`, `relay`; chat_view.go wiring; chat_image_preview_test.go.
3. <a id="source-3"></a> [preview_image_test.go](../../internal/chatui/preview_image_test.go#L1) — action gating, request fields, area following, no hover underline, placeholder rows and colour, hide, errors, stray ready, capability change, reduced colour profile, lost connection or membership, image and caption clicks keep the preview open, close button releases, and the chip offers Show where previews apply, an own echoed message's chip clicked through SGR input in a running program, per-chip previews under their chip rows (wrapped paragraphs and wrapped chips), footer stepping, width following, generated chip only (not a typed look-alike), literal file names, copy and wrapping, label placeholder filter, literal inert table chips (plain, code, emphasis; column alignment), literal placeholders.
4. <a id="source-4"></a> [chat_image_standalone.go](../../cmd/yoloctl/chat_image_standalone.go#L1) — `ownsTerminalImages`, `standaloneImages` (`start`, `update`, `checkProbe`, `advertise`, `acceptCellSize`, `answer`, `finish`, `show`, `release`, `filter`, `close`), `standaloneChat`; chat_view.go wiring; chat_image_standalone_test.go.
