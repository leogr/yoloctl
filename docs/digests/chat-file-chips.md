# Chat file chips

Verification: `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes.

[FACT] A posted file (a server artifact, or each published attachment) shows
as a chip in its message: a type mark, the name in bold, its size and kind
(the name's extension, `2048 B · PDF`) on a raised background, then its
buttons. The kind comes from the name and size only: a `.png`, `.jpg` or
`.jpeg` name is an image (▣), `.gif` an animation (▶), each up to the host's
fetch bound (`chatimage.MaxArtifactBytes`, 4 MiB); anything else, or larger,
is a document (≡). Whether a file is an image is still decided by the host's
decode. [1](#source-1)

[FACT] Every chip's name toggles its own preview while a preview can be shown
(the body is cached with that state, and a change of host support redraws at
once); it is also where a preview opened from the message's actions is
placed, under its chip. Image chips add a Show button; document chips have
none yet (Save comes later). The message's actions keep Show image for any
file and Copy file id. Each chip is one copy range: a selection anywhere on it copies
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

[FACT] The pane captions a GIF `GIF · first frame` when it is animated and
the text width holds that, otherwise `GIF`. A GIF leaves one row of pane
space for that caption (the host's image cap bounds the picture alone), so
chip, picture and caption fit together. Before the host decodes it only the
name hints at a GIF; once the ready reply names the format, the fit check
refits a wrong guess once (a GIF named `.png`, a PNG named `.gif`). After a `not_png` refusal the view marks that file (artifact ID
and digest): its chip says `not an image`, has no Show, and neither it nor
Actions asks again; other failures stay retryable. [5](#source-5)

[FACT] Tests cover the kinds by name and size, a document chip without Show,
the label beside a message reference, a preview from the actions under its
chip, Show following host support, and the image chip tests updated for the
new chip [3](#source-3); each format, a GIF's frame count and background, the
caption and refusal rules [4](#source-4) [5](#source-5); and the format
reaching the pane from each producer: the TUI host, the standalone chat and
the pane relay [6](#source-6).

## Sources

1. <a id="source-1"></a> [file_chips.go](../../internal/chatui/file_chips.go#L28) — `chipKind`, `chipParts`.
2. <a id="source-2"></a> [placeChips](../../internal/chatui/preview_image.go#L489) — the chip's pieces and copy label; transcript.go body cache key.
3. <a id="source-3"></a> [file_chips_test.go](../../internal/chatui/file_chips_test.go#L15) — kinds, document chip, reference, actions, support; preview_image_test.go for image chips.
4. <a id="source-4"></a> [prepare.go](../../internal/chatimage/prepare.go#L61) — `Prepare`, `decoderFor`, `FormatGIF`; protocol.go `Format`, `Animated`, `validFormat`; `gifFrames`, `gifBackground`; formats_test.go.
5. <a id="source-5"></a> [previewRows](../../internal/chatui/preview_image.go#L406) — the caption row; `imageRows`, `previewSpace`, `notImage`; `TestGIFPreviewCaption`, `TestGIFLeavesARowForItsCaption`, `TestRefusedFileOffersNoPreviewAgain`.
6. <a id="source-6"></a> [image_broker_gif_test.go](../../internal/tui/image_broker_gif_test.go#L35) — the TUI host's ready frame; `TestStandaloneReadyNamesAGIFsFormat` and `TestChatPreviewBridge` in cmd/yoloctl for the standalone chat and the pane relay.
