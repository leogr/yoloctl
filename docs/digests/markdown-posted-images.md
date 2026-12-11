# Markdown references to posted images

Verification: `1cf7d61d546e0cbb1e64bbf5a6ac91e47d0da0b3` and the Slice 1 wrap and Slice 2 changes.

[FACT] A confirmed posted image offers **Copy Markdown image** in the message
actions. With several image attachments each action names its file. It uses
the existing `seams.clipboard` policy and copies, for example:

```markdown
![flow.png](yoloctl://artifact/ROOM/CHANNEL/MESSAGE/FILE)
```

The first two IDs are canonical native identities and the last two are
canonical AIRC UUIDs. The locator carries no bytes or credentials. Its room,
channel and publication IDs go into any file where the text is pasted,
including files committed to a project. The copy action takes them from the
verified stream and reserved artifact or attachment metadata. For the sender,
the receipt resolves delivery and the matching authenticated echo enables
Copy Markdown image. Typed lookalike announcements have no copy action.
A noncanonical locator stays literal. [1](#source-1) [2](#source-2) [7](#source-7)

[FACT] Chat draws a canonical reference as a caption, with **Posted image**
for empty alt text. Outside tables it offers Show when the current connection
has joined the channel with the exact ID in the current room, previews
are supported, and the referencing message has its server ID. A different room,
unjoined channel or replaced identity reads
“posted image unavailable”. Drawing, scrolling and replay perform no lookup
or image fetch. Markdown Follow shows the caption alone on either backend
and with `--host`. Source views keep the original Markdown. Chat attaches
each Show action to the final display lines, including when an earlier file
chip in a table or comment falls back to text. [3](#source-3) [4](#source-4)
[8](#source-8)

[FACT] Show checks the publication held in the source channel or sends an
exact message lookup to that channel. A lookup never joins a channel, opens
a history window or changes the reader's channel. Its result must still name
the exact channel, message and artifact on this connection. A definite history
miss or a file absent from the message's validated metadata shows the unavailable
caption. A refused lookup reports its error and leaves Show available for a
fresh click. The read uses the publication's verified identity,
size and digest through the existing private artifact relay. Fresh linked
reads do not use the ordinary chip's prepared-image cache or join an in-progress
read. Each occurrence has its own placement, which the reader can hide
independently subject to the configured preview limit. Show keeps the
caption and close control in view when needed. The anchoring follows
the original click through lookup and lets go if the reader scrolls or
a newer message arrives. A pane resize
refits these placements one at a time. Hiding a picture during its refit
releases any late placement, and the next refit waits for that read's reply.
Source membership loss,
replacement or disconnect releases open placements and retires pending lookups;
a late placement is released on arrival. [3](#source-3) [5](#source-5)
[6](#source-6) [9](#source-9)

## Sources

1. <a id="source-1"></a> [Locator](../../internal/markdownview/artifact.go#L22) — `ParseArtifactLocator`; picture classification in inline.go. artifact_test.go covers canonical round trip and inert malformed forms.
2. <a id="source-2"></a> [Copy](../../internal/chatui/posted_pictures.go#L251) — `copyPostedMarkdown`, `postedMarkdown`; actions in model.go and provenance in the host's cmd/yoloctl chat_view.go `chatViewMessage`.
3. <a id="source-3"></a> [Source and lookup](../../internal/chatui/posted_pictures.go#L47) — `syncPostedPictures`, `showPostedPicture`, `postedPictureResult`; `requestArtifactPreview` in preview_image.go; posted_pictures_test.go covers the held and exact-lookup paths, scope and late replies.
4. <a id="source-4"></a> [Follow caption](../../internal/followview/pictures.go#L161) — `imagePolicy`; posted_picture_test.go checks supported and unsupported hosts.
5. <a id="source-5"></a> [Transport provenance](../../cmd/yoloctl/chat_view.go#L1196) — `viewEvent`, `chatViewEventFor`, `chatViewMessage`; exact correlation in chatstream/channel_history.go; `chatPreviewFrame` in chat_image_preview.go checks the publication against the current header.
6. <a id="source-6"></a> [Fresh artifact reads](../../internal/tui/image_broker.go#L323) — `answerPreview`, `finishImageJob`; standalone equivalents in cmd/yoloctl/chat_image_standalone.go; `readChatArtifactForPreview` in chat_artifact_host.go.
7. <a id="source-7"></a> [Publication merge](../../internal/chatui/model.go#L2461) — `incoming` retains the matching echo's scope and attachments after delivery has settled.
8. <a id="source-8"></a> [Body layout](../../internal/chatui/transcript.go#L136) — `body` maps picture actions after chip placement or the fallback parse.
9. <a id="source-9"></a> [Preview refit](../../internal/chatui/preview_image.go#L504) — `resizePreview`, `previewUpdate`; regressions cover two open occurrences and a hidden refit with a late ready or error.
