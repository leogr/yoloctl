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

[FACT] An image chip's name and its Show button toggle its own preview, and
appear only while a preview can be shown (the body is cached with that
state). A document chip has a Copy download command button and no Show;
the message's actions keep Show image for any file, as before, so an image
with an unusual name can still be tried. Copying a message keeps each chip's
plain `[file NAME · SIZE]` label. [1](#source-1) [2](#source-2)

[FACT] Copy download command (the chip's button, or the message action for
every file, one per line) copies a command for a box enrolled in the chat:
`airc artifact download --config /run/yoloctl/chat/member/client.toml ID
./NAME`, by the file's ID, into that box's current directory. The name loses
its leading dots and dashes (`..profile` → `./profile`, `-rf` → `./rf`,
`file` when nothing is left); a posted name has only letters, digits, `.`,
`_` and `-`. It goes through `seams.clipboard`; with the clipboard off
nothing is copied and the status line says why. [1](#source-1)

[FACT] Tests cover the kinds by name and size, the command's names, a
document chip's button, its copy and the clipboard policy, and the image
chip tests updated for the new chip. [3](#source-3)

## Sources

1. <a id="source-1"></a> [file_chips.go](../../internal/chatui/file_chips.go#L35) — `chipKind`, `chipParts`, `downloadCommand`, `copyDownload`.
2. <a id="source-2"></a> [placeChips](../../internal/chatui/preview_image.go#L416) — the chip's pieces and copy label; transcript.go body cache key.
3. <a id="source-3"></a> [file_chips_test.go](../../internal/chatui/file_chips_test.go#L12) — kinds, names, document chip; preview_image_test.go for image chips.
