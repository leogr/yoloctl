# Native chat composer image drafts

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited sources when changing behavior. Show image action on `292d87b9ed18f1b1a1b05a68d6cf5ba71957139d` and accompanying changes. Paste snapshots checked at `f9691f73a453136416b4f99968d5e430feb96fab` and accompanying changes. Whole-draft sends verified at `e1b039dc9` and accompanying changes.

[FACT] Ctrl+V asks the host's `ReadImage` callback for one clipboard PNG; with
no callback (`seams.clipboard` off or unsupported) nothing is read. One read
is outstanding, answered by its ID. Each successful host read gives its
placeholder an owned copy of that capture and binds the send token to its
size and digest. Later pastes can use another clipboard image without changing
the preceding capture. The draft keeps the capture during composition on the
current connection. [9](#source-9) Ctrl+V first inserts an `[Image #n]`
placeholder at the cursor of that channel's draft, so text typed while the
host reads stays after it; the answer fills it, and a failure removes it,
keeping the text around it. Nothing is sent while an image is being read.
[1](#source-1) [2](#source-2)

[FACT] A placeholder is an editor fold whose bytes are only its label and
whose undo snapshots share one payload pointer. It moves and deletes as one
unit like a collapsed paste but never expands, undo/redo restore or remove that
same image, and kills never yank its label as text. Images and pastes are
numbered separately within a draft, and each channel keeps its own. At most 8
images within the room’s upload cap (up to 8 MiB) are held across drafts, including ones only undo could
restore; those give way first to a new paste. The chip is styled by state
(italic while read or sent, yellow while uncertain); a click puts the cursor
after it and describes it. [3](#source-3) [1](#source-1) [4](#source-4)

[FACT] Enter, with the usual send checks, sends the whole draft as one
message. A draft with images stages them first and needs a room whose AIRC
client has `message-attachments` (see [staged images](chat-staged-images.md));
without it the draft is refused whole, nothing is sent and it stays. A draft
holding an image or a collapsed paste is a message, never a slash command. No
edit, kill or undo removes an image in flight; a refused or spent image leaves
undo history. Text edited during its send stays in the draft without
automatic continuation, as for ordinary messages. [5](#source-5)
[3](#source-3) [1](#source-1)

[FACT] The host spends a token per attempt, so Rejected drops the image (paste
again to retry) and keeps the rest. Uncertain, or a disconnect during the
staging, keeps its placeholder, blocks sending in that channel, names the host
operation to inspect (`yoloctl space operation`) when known, says that staging
makes no announcement and asks to delete the image and paste it again; nothing
is retried or continued. Channel announcements never resolve an image. The
guidance is kept as a wrapped note in its channel and shown even from a
hidden one. Artifact messages render as a file chip
(see the chat file chips digest) with Copy file id (and Show image when the host supports previews, see the chat image panes
digest); source view keeps the
original text but no link target. [1](#source-1) [6](#source-6)

[FACT] Regressions cover reads and their bounds, inline order with typed text
and pastes, undo/redo and cuts, per-channel drafts with a hidden channel
continuing, whole-draft sends, in-flight protection, edits and refusals
mid-send, command suppression, history boundaries, rejection, uncertainty, disconnects, late
outcomes and artifact chips. They use fake host callbacks; real clipboard reads
and publication need a host check. The host regression presses Ctrl+V twice through the
composer with a reusable clipboard buffer. It checks an immediate send and
six captures sent together after eleven virtual minutes of composing. [6](#source-6) [7](#source-7) [8](#source-8)

## Sources

1. <a id="source-1"></a> [Image drafts](../../internal/chatui/attachments.go#L20-L429) — `pasteImage`, `roomForImage`, `imagePrepared`, `dropImage`, `settleImages`, `imageUploaded`, `uncertainImage`, `imageUnresolved`, `lostImage`, `imageChipStyle`; wrapped notes in presence.go `presenceRows`.
2. <a id="source-2"></a> [Image contract](../../internal/chatui/images.go#L1) — `ImageRequest`, `ImagePreparedMsg`, `ImageUpload`, `ImageUploadedMsg`, `ArtifactRef`; host wiring in `cmd/yoloctl/chat_image_host.go` (`configureChatImages`).
3. <a id="source-3"></a> [Image folds](../../internal/chatui/editor.go#L23-L524) — `fold`, `replace`, `remove`, `kill`, `restore`, `expandFold`, `insertImage`, `held`, `commit`, `forget`.
4. <a id="source-4"></a> [Chips and clicks](../../internal/chatui/view.go#L904-L944) — `inputRow`; `chipLabel` in render.go, `hitFold` in mouse.go `clickHit`, `hoverHint` in hover.go.
5. <a id="source-5"></a> [Whole-draft sends](../../internal/chatui/model.go#L802) — `Update` (settle), `submit`, `sendDraft`, `slashCommand`, `delivery`.
6. <a id="source-6"></a> [Image regressions](../../internal/chatui/attachments_test.go#L85) — reads, bounds, whole-draft refusal, in-flight protection, edits mid-send, uncertainty, artifact chips.
7. <a id="source-7"></a> [Composer regressions](../../internal/chatui/composer_test.go#L13) — inline order, undo/redo and cuts, per-channel drafts, history boundaries.
8. <a id="source-8"></a> [Host snapshot regression](../../cmd/yoloctl/chat_image_host_test.go#L240) — `TestChatPasteStagesEachClipboardSnapshot`.
9. <a id="source-9"></a> [Host clipboard snapshot and token](../../cmd/yoloctl/chat_image_host.go#L33-L120) — `configureChatImages`.
