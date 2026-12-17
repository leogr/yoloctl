# Saving a file from chat

Verification: `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes. Service-only reader re-read at `017926b0a` and accompanying changes.

[FACT] The file chip and its message actions offer Save for a confirmed
publication in a joined channel. The native chat pane sends the room, disk,
human, channel, message and artifact identities, byte count and hash over
its private host channel. The file name and poster label come from the chat
view's publication. Native chat is the only pane with Save authority.
Standalone human chat can run the same save itself.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4) [5](#source-5)

[FACT] `seams.downloads` defaults to `ask`. The host asks with the file
name, size, poster, channel and destination. Yes starts the read. Enter,
No and Esc dismiss the prompt. `on` saves on a click and `off` hides the
action. Save works with `seams.images: false`. When the host's control inbox
is full, it tells the person to choose Save again.
[4](#source-4) [5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8)

[FACT] Save uses the existing export attachment operation for files from
zero bytes through 8 MiB. For a larger file, clicking Save shows the limit
and asks for the file to be reposted in parts of 8 MiB or less. The host
makes that check before resolving the destination, opening a confirmation
or requesting the file. This read limit also covers retained 8 MiB files
after a room lowers its upload cap. [9](#source-9) [10](#source-10) [11](#source-11)

[FACT] The existing host-only `chat.artifact.read` rechecks room identity
and membership and runs the confined artifact reader with the bound human
client. The host buffers the bounded, length-prefixed reply and verifies
the advertised size and SHA-256. A verified empty file has a zero-length
frame. When the client reports an unavailable artifact, the missing frame
becomes a Save error. On Firecracker the guest image must advertise the
export capability; Lima runs the controller's companion. [12](#source-12) [13](#source-13) [14](#source-14) [15](#source-15)

[FACT] The destination is `yoloctl/` under the host's Linux XDG Downloads
directory or `~/Downloads`. The host decodes escapes in quoted
`user-dirs.dirs` paths and uses a direct `XDG_DOWNLOAD_DIR` path literally.
Save writes the verified bytes to a temporary file with mode 0600, checks
completion, size and SHA-256, then publishes with an exclusive hard link.
Name collisions produce `file (2).ext` and later suffixes. Leading dots and
dashes are removed, with `file` as the fallback. Cancellation and failed
verification remove the temporary file. The Darwin writer sets
`com.apple.quarantine` before publication.
[16](#source-16) [17](#source-17) [18](#source-18) [19](#source-19)

## Sources

1. <a id="source-1"></a> [Save action admission and selected attachment](../../internal/chatui/download.go#L17-L35).
2. <a id="source-2"></a> [Publication frame](../../cmd/yoloctl/chat_image_preview.go#L142-L154).
3. <a id="source-3"></a> [Typed channel request validation](../../internal/chatimage/protocol.go#L135-L159).
4. <a id="source-4"></a> [Host Save admission and dialog](../../internal/tui/chat_download.go#L35-L104).
5. <a id="source-5"></a> [Standalone confirmation](../../cmd/yoloctl/chat_download_standalone.go#L28-L57).
6. <a id="source-6"></a> [Download policy default](../../internal/config/tui.go#L359-L366).
7. <a id="source-7"></a> [Host prompt scope](../../internal/chatdownload/request.go#L36-L40).
8. <a id="source-8"></a> [Save inbox refusal](../../internal/tui/image_broker.go#L183-L192).
9. <a id="source-9"></a> [Size check before choosing a destination](../../internal/chatdownload/request.go#L24-L34).
10. <a id="source-10"></a> [Managed room artifact settings](../../internal/managedchat/render.go#L253-L257).
11. <a id="source-11"></a> [AIRC rc.6 server attachment default](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/config.rs#L132-L149).
12. <a id="source-12"></a> [Save export adapter](../../cmd/yoloctl/chat_artifact_host.go#L55-L79).
13. <a id="source-13"></a> [Bounded single-file export fetch](../../cmd/yoloctl/chat_export_zip.go#L69-L88).
14. <a id="source-14"></a> [Controller authorization and guest reader](../../cmd/yoloctl/chat_artifact_read.go#L83-L230) — `matchesRoom`, `checkArtifactReader`, `executeChatArtifactRead`, `runChatArtifactDownload`.
15. <a id="source-15"></a> [Existing service export capability](../../internal/vmservice/chat.go#L122-L130).
16. <a id="source-16"></a> [Destination selection](../../internal/chatdownload/save.go#L21-L81).
17. <a id="source-17"></a> [Temporary file and verification](../../internal/chatdownload/save.go#L85-L129).
18. <a id="source-18"></a> [Unique final name](../../internal/chatdownload/save.go#L146-L167).
19. <a id="source-19"></a> [Darwin quarantine attribute](../../internal/chatdownload/quarantine_darwin.go#L11-L14).
