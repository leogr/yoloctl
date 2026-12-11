# Chat file chips

Verification: `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes; the tall-text case at `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes; the automatic batch at `08bd139efd6de369dd7085adbe30bda7253fa085` and accompanying changes. Save at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes.

[FACT] A posted file (a server artifact, or each published attachment) shows
as a chip in its message: a type mark, the name in bold, its size and kind
(the name's extension, `2048 B · PDF`) on a raised background, then its
buttons. The kind comes from the name and size only: a `.png`, `.jpg` or
`.jpeg` name is an image (▣), `.gif` an animation (▣ too: it shows still), each up to the host's
fetch bound (`chatimage.MaxArtifactBytes`, 4 MiB); anything else, or larger,
is a document (≡). Whether a file is an image is still decided by the host's
decode. [1](#source-1)

[FACT] Every chip's name toggles its own preview while a preview can be shown
(the body is cached with that state, and a change of host support redraws at
once); it is also where a preview opened from the message's actions is
placed, under its chip. Image chips add a Show button. A host-enabled
[Save](chat-downloads.md) button applies to any posted file. The message's actions keep Show image for any
file and Copy file id. Confirmed images also offer [Copy Markdown image](markdown-posted-images.md). Each chip is one copy range: a selection anywhere on it copies
its plain `[file NAME · SIZE]` label once, also beside an expanded message
reference.
[1](#source-1) [2](#source-2)

[FACT] The host decodes PNG, JPEG and GIF, chosen by the file's own
signature, never its name, each after reading its size (16 Mi pixels at
most). A GIF shows its first frame (no animation) drawn on its logical
screen, filled with its declared background unless the frame has a
transparent colour. The ready reply names the decoded format (`png`, `jpeg`,
`gif`) and, for a GIF with a second frame, `animated`: the host finds that
frame by walking the GIF's blocks, decoding none. A file that is none of
them answers "not a PNG, JPEG or GIF image". [4](#source-4)

[FACT] A shown image is drawn in a rounded frame in the frame colour
(leogr's layout P2, round 4). Click ✕ in the top border to hide it.
An animated GIF's `GIF · first frame` (else `GIF`) is in the
bottom border, widening the frame where the text column allows. While shown,
its chip has a row of its own at the frame's left edge, with its name in the
frame colour and no button: the layout lays its line out in slices (before,
chip, after) and maps their rows back, so the text, copy and tables
are unchanged (a chip in a table keeps its cell). The request leaves 4 columns
and 2 rows for the frame, and the message's rows after the chip counted in
that same layout, shown or not, so chip, frame and that text stay on screen
together and a shown image is never asked for again by itself. When those
rows alone fill the pane, the image takes the whole space. A picture the
person opened, or one on screen when the pane changes size, keeps its chip
line in view while the view follows the latest and no newer message came:
the line goes to the top. An automatic preview moves nothing. GIFs use ▣ as images do. A chip never breaks across
lines (non-breaking spaces); wider than the line, its name is shortened, then
its kind and size drop, while copy keeps the whole label (Quote of a
message with file chips stays refused outside source view, Alt+Y, as before). After a
`not_png` refusal the view marks that file (artifact ID and digest): its chip
says `not an image`, has no Show, and nothing asks again; other failures stay
retryable by a click. [5](#source-5)

[FACT] The newest image message in view shows its pictures by itself, once
per file in the view (any request counts), from its last: the image chips of
it in view when it became the newest image message (recorded then, also
while an older request is out), at most
`seams.image_previews`, each attachment once, kept by position (a tall picture
that pushes the others out keeps them; one off screen then keeps Show). The
host's answer asks the next. In view means on the frame about to be drawn while
the person follows the latest messages, with no window, prompt or Your call
view over them. Leaving them, another channel or the message leaving the view
ends its batch for good. A newer image message ends the older batch: an answer
on its way still opens; an older message gets no new automatic request. Never
a ≡ chip, a refused file or one the person hid; one automatic request at a
time. At the limit a successful read replaces the
oldest shown preview, including one opened by hand. `hidden` and `busy` answers do not count as asked:
after `hidden` the chat waits for the host's `shown`, after `busy` for its
next change. Other failures are quiet: the chip says why (`no preview`, `too
large to preview`), nothing in the status line, no retry until a click.
Previews of another channel are released, so a switch leaves none. A refused
`seams.image_previews` turns previews off and says so once. [5](#source-5) [7](#source-7)

[FACT] Tests cover the kinds by name and size, a document chip without Show,
the label beside a message reference, a preview from the actions under its
chip, Show following host support, and the image chip tests updated for the
new chip [3](#source-3); each format, a GIF's frame count and background, the
caption and refusal rules [4](#source-4) [5](#source-5); and the format
reaching the pane from each producer: the TUI host, the standalone chat and
the pane relay [6](#source-6).

## Sources

1. <a id="source-1"></a> [file_chips.go](../../internal/chatui/file_chips.go#L31) — `chipKind`, `chipParts`.
2. <a id="source-2"></a> [placeChips](../../internal/chatui/preview_image.go#L938) — the chip's pieces and copy label; transcript.go body cache key.
3. <a id="source-3"></a> [file_chips_test.go](../../internal/chatui/file_chips_test.go#L16) — kinds, document chip, reference, actions, support; preview_image_test.go for image chips.
4. <a id="source-4"></a> [prepare.go](../../internal/chatimage/prepare.go#L62) — `Prepare`, `decoderFor`, `FormatGIF`; protocol.go `Format`, `Animated`, `validFormat`; `gifFrames`, `gifBackground`; formats_test.go.
5. <a id="source-5"></a> [previewRows](../../internal/chatui/preview_image.go#L843) — `drawFramedPreview`, `imageRowsFor`, `showPreview`, `openedChipOnScreen`, `keepOpenedChip` (tests in preview_tall_test.go), `autoPreview`, `autoBatch`, `newestImageChips`, `endAutoBatch`, `answersAutomatic` (with `updateView` in model.go), `autoChip`, `chipFailure`, `notImage` (batch tests in preview_batch_test.go; the arrival frame while a request is out in preview_arrival_test.go); `chipParts`, `chipState` in file_chips.go; `chipLayout`, `chipSpan`, `sliceLine` in transcript.go; `TestGIFPreviewCaption`, `TestGIFLeavesARowForItsCaption`, `TestRefusedFileOffersNoPreviewAgain`.
6. <a id="source-6"></a> [image_broker_gif_test.go](../../internal/tui/image_broker_gif_test.go#L35) — the TUI host's ready frame; `TestStandaloneReadyNamesAGIFsFormat` (cmd/yoloctl chat_image_standalone_test.go) and `TestChatPreviewBridge` (chat_image_preview_test.go) for the standalone chat and the pane relay.
7. <a id="source-7"></a> [preview_auto_test.go](../../internal/chatui/preview_auto_test.go#L1) — auto-show, limits, the frame at 20–100 columns; image_broker_n_test.go and chat_image_standalone_n_test.go for the hosts.
