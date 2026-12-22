# Markdown pictures of local files

Verification: `9ab39bd2608c860aff19de02b54a721a738f0df7` and accompanying changes.

See [posted images](markdown-posted-images.md) for `yoloctl://artifact/…`.

[FACT] With an image policy, a picture reference

```markdown
![Build flow](docs/img/flow.png)
```

renders as "▣ Build flow" (an empty alt reads "Image"), followed by " [Show]" when the policy admits the destination
as a local file. The underline and click target cover the bracketed label.
While the picture is shown, its caption stays visible. The caption stands
for the whole reference, so copy and Quote
give the Markdown back. The parser recognizes the image's own label and
destination, including escapes and references. An unfinished `![draft]`
keeps a following separate link independent. A picture inside strong or
emphasis keeps that style, while a struck picture stays literal. A picture
inside a link shows its caption as that link's label, with the outer link's
action. Standalone references outside tables are numbered in order, whatever
the policy answers. A table cell shows the caption alone, without Show.
For standalone pictures a view without a policy, or a destination the policy
calls no picture, keeps link rendering. Follow and Chat call web addresses
no picture, so `![chart](https://…)` is a link. [1](#source-1) [2](#source-2)

[FACT] Follow and chat classify a picture as they admit a link: a file the
link check admits offers Show where the view can show pictures, one not yet
checked waits as a link would, and any other shows its caption alone.
After an incomplete shared-root search, re-entering the pending Chat caption
with the pointer retries admission; in Follow, `r` refreshes admission.
The restored Show opens the surviving file through the picture preview.
[3](#source-3) [6](#source-6)

[FACT] Show reads the admitted file afresh, at most 4 MiB
(`chatimage.MaxArtifactBytes`): a host file through the bounded no-follow
open, a VM file through the guest reader's `read-image` operation, which has
its own reply bound (the picture in base64 plus 4 KiB) and a two-minute guest
watchdog. A larger file ("too large", through both readers), a link, a
directory, and a path outside the root or the space's live grants are
refused. [4](#source-4)

[FACT] The image channel carries such a request as the `file` source with the
absolute path and selected root and origin kind. The TUI gives the channel to Follow panes as to chat panes and rechecks the selected origin against the registered context and current grants or declarations at each Show or refit. Host-file reads stay inside the registered host context. It never answers one from cached pixels, never stores it,
never joins it to another read, and ends an automatic read for it; a Follow
pane's request for a posted file is denied without a reader call, and a file
request marked automatic is refused. [5](#source-5)

[FACT] In Follow a shown picture sits in the shared frame (`chatimage.FramedRows`)
under the last row of its reference's line. Click ✕ to hide it, Tab then Enter
to use the focused control, or Esc to abandon a picture still being read. A
GIF says so on the frame, as in chat. An occurrence is its destination, alt
text and place among the references with both; it remembers how many there
were at Show, including through file choice and selected-file verification.
A render with another number drops a pending choice before requesting
a preview or collapses a displayed picture, even if a later render restores
the count. Resize and unrelated edits preserve the chosen occurrence.
After an edit Follow rechecks shown pictures even when their captions are
off screen. It hides a picture while the check is pending and releases it
if the check fails.
A reference that leaves releases its picture, a late reply for a hidden
request is released at once, and a new capability generation collapses all.
A new area asks again, one at a time, for a picture it would place
differently (chat's fit rule), a late reply included. A failure note wraps
with its Show and the surrounding text. Drag-copy skips the note, and Show
can retry. Busy or stale is only said. Show
first releases the oldest pictures beyond `seams.image_previews`; a refused
value turns pictures off (no Show), said once. [3](#source-3)

[FACT] Chat and VM Follow admit local pictures through the same file search as ordinary links. Show searches freshly, offers full paths on a tie, and retains the selected file and origin for refits. An admitted picture's Show is one more preview chip of its
message, numbered by its reference after the posted files, so a later
admission never renumbers a shown one. It is placed under its line, limited,
refitted when the pane changes size, and released as a posted image is; the
message's Show image action steps through them too, and the request names
the file instead of an artifact. The sender's row offers Show once delivery
supplies the server message ID and the body rebuilds its chip action.
Show keeps the caption and close control in view if the preview would scroll
them away, while the reader follows the same latest message. Scrolling or a
new arrival lets go. A linked picture is never shown by itself. Quote's
re-render and the diagram parse use the same policy. [6](#source-6)

[FACT] Standalone `yoloctl chat` and `yoloctl follow` outside a TUI are their
own image host, under the same ownership rule. A linked picture is read inside the selected navigation boundary, after rechecking the origin, afresh, uncached and unjoined; Follow's host has no reader for posted files,
and Follow deletes its pictures from the terminal when it exits.
[7](#source-7)

## Sources

1. <a id="source-1"></a> [Picture syntax](../../internal/markdownview/gm_walk.go#L2316) — `image`, `picture`; document.go `Picture`, `ImagePolicy`, `numberPictures`, `cellPictures`; body.go `tableLines`, `tableCell`.
2. <a id="source-2"></a> [Syntax regressions](../../internal/markdownview/images_test.go#L35) — `TestPictureReferences`, `TestPictureReferenceMapsToItsSource`, `TestPictureReferencesInADocument` (numbering, tables, emphasis), `TestPictureShownOffersNoShow`; pictures_parse_test.go (emphasis, an unfinished label).
3. <a id="source-3"></a> [Follow pictures](../../internal/followview/pictures.go#L161) — `imagePolicy`, `pictureKey`, `ambiguous`, `pictureFailureNotes`, `placePictures`, `framedPicture`, `pictureArea`, `fits`, `togglePicture`, `refitPictures`, `cancelPicture`, `pictureState`, `makePictureRoom`, `picturesUpdate`, `keepDrawnPictures`; the hooks in model.go (`renderFileTables`, `work`, `acceptLinkBatch`, resize, Esc, footer hints, `Options.PictureLimit` and `PicturesRefused`); `GIFCaption` and `Reason` in chatimage/frame.go; pictures_test.go, pictures_cases_test.go, pictures_refused_test.go, refit_abandoned_test.go, picture_failure_layout_test.go, picture_refresh_test.go `TestFollowRechecksShownPictureAfterUnrelatedEdit`, links_test.go `TestFollowClickInterruptedByLostSearchRootCanRefresh` and `TestFollowPictureChoicePreservesOccurrence`.
4. <a id="source-4"></a> [Bounded reads](../../internal/followview/image_read.go#L35) — `HostReader.ReadImage`, `VMReader.ReadImage`, `imageReplyBytes`, `errImageTooLarge` (a `chatimage.ErrTooLarge`); `guestReadImage` and `guestBudget` in guest.go; image_read_test.go, `TestGuestPictureLimit` in guest_test.go.
5. <a id="source-5"></a> [TUI file source](../../internal/tui/image_broker.go#L613) — `answerLinkedImage`, `paneImageHandler`, `imageHandlerFor`, `ReadLinkedImage`, the cache guard in `finishImageJob`; the pane's `nav` in tui.go and tab_requests.go; `SourceFile` and its fields in chatimage/protocol.go (protocol_test.go `TestFilePreviewFrames`); `readLinkedImage` in cmd/yoloctl/linked_image_host.go; linked_image_test.go.
6. <a id="source-6"></a> [Chat pictures](../../internal/chatui/pictures.go#L26) — `canShowPictures`, `imagePolicy`, `shownPictureMarks`, `linkedPictureChips`, `localPicture`, `previewChips`; `requestLocalPreview`, `resizePreview`, `nextPreview`, `imageActionLabel` and `PreviewRequest.Path` in preview_image.go; `chatPreviewFrame` in cmd/yoloctl/chat_image_preview.go; pictures_test.go, pictures_identity_test.go, picture_anchor_test.go, file_search_test.go `TestChatClickInterruptedByLostSearchRootCanRefresh`.
7. <a id="source-7"></a> [Standalone hosts](../../cmd/yoloctl/chat_image_standalone.go#L313) — `answerFile`, `endJob`, `startJob`, the cache guard in `finish`; `newFollowImages`, `configureFollow`, `followPictureMsg` in follow_image_standalone.go; `followFrameMsg` in follow_image_preview.go; the wiring in follow.go and chat_view.go; follow_image_standalone_test.go.
