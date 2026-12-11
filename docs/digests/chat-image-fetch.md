# Chat image fetch

Verification: `982646ba0416196f9de2dce6667e2ae5709a4664` and accompanying changes for the preview and export relay. Save reuse verified at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes. Earlier verification on `fc48bca38d7777c07e13bb1610611f9a15c8c17d` and accompanying changes; preview area on `e05d46a47654617a90ab791905dafbf7f8a9b000` and accompanying changes. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes; linked pictures on `9f7b734e0dce17d8902111bed1cb659e47c0305d`.

[FACT] The confined chat server box runs the static Rust relay from its read-only
program set. The relay runs `airc artifact download --config CONFIG UUID PATH`
into a new private `/tmp` directory, as its one child in a new process group
under an 8 MiB file-size limit. Standard input is cancel-only (end of input
means cancel). The download and reply each have a two-minute fail-safe.
The relay sends TERM then KILL to a stuck download group and reaps its child.
It collects up to 8 KiB each from stdout and stderr. It replies with a 4-byte length and the bytes only after exit 0, a JSON reply naming the
expected size and hash, an owned no-follow regular 0600 file of exactly those
bytes, and removal of its exact file and directory. A failure before the
reply writes no frame. A reply cut off in transit is rejected by the reader.
The relay names failures and any residue it kept. VM service rooms translate the
fixed relay argv into typed guest downloads. When the verified server box lacks the relay, a click in standalone Chat or
a TUI pane shows its recreate command and warns that recreation removes files
stored only in the container.
[1](#source-1) [7](#source-7) [8](#source-8)

[FACT] `chat.artifact.read` is a host-only, read-only controller operation (no
effect gate, not box- or operator-allowed). It accepts only typed metadata of
at most 2 KiB: room, disk, human and channel identities, channel name, message
ID and the artifact UUID, explicit numeric byte count and SHA-256 (preview
accepts 1 B–8 MiB). Under the request context
it opens the verified managed chat connection, requires the room, disk and human
to match and the human to be a current member of that channel, requires the
client's `artifact-cli` feature, re-verifies the peer and the room, then runs
the relay once with a dedicated pipe as its input: the write end stays open
until the run returns and cancellation closes it. Output is bounded to the
frame, notices to 8 KiB. For a preview, only exactly one frame of the requested size and hash,
with nothing after it, is accepted; its bytes are the operation's output. A
relay failure is reported with its one printable line. It never stages,
uploads, joins or retries. [2](#source-2)

[FACT] An export read adds `--report-unavailable` to the authorized AIRC
download. If the client reports an unavailable artifact and leaves no
destination, successful completion returns no frame. A found file retains
its length prefix, including four zero bytes for a verified empty upload.
Both readers require an explicit matching byte count and file digest for a
found file. The controller checks completion before interpreting either
result and rejects partial frames and trailing data. [1](#source-1)
[2](#source-2) [7](#source-7) [9](#source-9)

[FACT] [Save](chat-downloads.md) reuses the bounded export read for one posted
file. The host checks the same export frame and writes the verified bytes to
the selected Downloads directory. [10](#source-10)

[FACT] In the TUI, a preview request from a chat pane (which also carries its
chip text, one printable line of at most 512 bytes, and the area it may
fill, 1–256 cells wide and 1–256 rows tall) starts the single fetch
job of the whole TUI when previews are supported. Meanwhile the same file at
the same size joins that read (its own placement), a person's request (also
one the cache answers) ends an automatic one (answered `busy`), and anything
else gets `busy`; an automatic request from a pane not shown (another tab, or
under a zoomed sibling) gets `hidden`, with no read, and that pane is sent
`shown` once it is visible. The job has a two-minute fail-safe and ends when its pane closes.
The reader that `cmd/yoloctl` installs resolves the pane's space like the CLI (its `--space`, else the TUI's pinned
space, else the default) and runs `chat.artifact.read` with the job context
and output bounded to the requested size, accepting only those exact bytes. `chatimage.Prepare`
then decodes PNG, JPEG or a GIF's first frame, size checked first (at most 16 Mi pixels)
and fits the image, aspect kept, inside that area at the measured cell size
and inside its own pixel size, so it is never enlarged (a Kitty diacritic
names each cell's row and column, hence at most 256 of each). Its cells are
the scaled picture rounded up. It re-encodes it by area averaging at that
size, with fewer pixels until the PNG is at most 2 MiB.
[3](#source-3) [4](#source-4)

[FACT] Back on the event loop a result is dropped if its pane is gone, and
answered `stale` if the generation, support or cell size changed; decode
failures answer `not_png` or `too_large`, others `failed`. Otherwise the host
allocates an ID, registers the placement and chip for that pane (deleting
the oldest past `seams.image_previews`), writes one Kitty sequence through Bubble Tea's raw output
(direct PNG, `a=T`, virtual placement `U=1`, quiet, 4 KiB base64 chunks) and
answers `ready` with a fresh token, the ID, the cell size and the decoded format, only after the
transmit has been written (the two are sequenced). A release with that token or
the pane's end deletes exactly that ID; a pane's end also cancels its in-flight
job, and the TUI deletes every image it still owns when it exits.
[3](#source-3) [4](#source-4)

[FACT] Each prepared PNG is kept in an in-memory LRU (`chatimage.Cache`, one
per image host) of at most 8 entries and 16 MiB, keyed by the artifact ID and hash, the room, disk, human and channel
IDs, the cell size and the requested area. [Local pictures](markdown-images.md)
and [Markdown references to posted images](markdown-posted-images.md) are
read afresh and kept out of this cache. A later request with the same key, still current and
supported, is transmitted again from the cache under a new ID and token without
another read, even while a job runs. The end of any chat pane with an image
channel and every new capability generation empty it; it lives only as long as
the TUI. A hit is not re-checked by the controller: the requesting pane's
connected and joined state is the gate, so a removal the chat stream has not
reported yet can re-show an image this human already opened in this TUI.
[4](#source-4) [5](#source-5) [6](#source-6)

## Sources

1. <a id="source-1"></a> [main.rs](../../helpers/chat-artifact-relay/src/main.rs#L17-L357) — request, subprocess, verification, cleanup and reply. The relay tests run the compiled fixture against fake clients (success, mismatches, symlink, mode, failure, output flood, cancel, deadline with a TERM-ignoring child, invalid arguments).
2. <a id="source-2"></a> [chat_artifact_read.go](../../cmd/yoloctl/chat_artifact_read.go#L1) — `chatArtifactReadRequest`, `decodeChatArtifactReadRequest`, `matchesRoom`, `runControllerChatArtifactRead`, `executeChatArtifactRead`, `runChatArtifactRelay`, `verifyChatArtifactFrame`; registry and dispatch in controller_internal.go; chat_artifact_read_test.go.
3. <a id="source-3"></a> [prepare.go](../../internal/chatimage/prepare.go#L1) — `Prepare`, `fit`, `downscale`, `TransmitSequence`, `DeleteSequence`; prepare_test.go.
4. <a id="source-4"></a> [image_broker.go](../../internal/tui/image_broker.go#L1) — `ReadChatArtifact`, `answerPreview`, `finishImageJob`, `showPrepared`, `endImagePane`, `flushImageDeletes`, `chatPaneSpace`; chat_artifact_host.go `readChatArtifactForPreview`; image_broker_test.go.
5. <a id="source-5"></a> [preview_image.go](../../internal/chatui/preview_image.go#L1) — `canPreview` (truecolor, `connected`, `canSend`), `previewUpdate` collapse on disconnect or membership loss; preview_image_test.go.
6. <a id="source-6"></a> [cache.go](../../internal/chatimage/cache.go#L1) — `Cache`, `CacheKey`, `CacheEntries`, `CacheBytes`; cache_test.go.
7. <a id="source-7"></a> [chat_service_connection.go](../../cmd/yoloctl/chat_service_connection.go#L103-L114) — fixed argv to typed guest download.
8. <a id="source-8"></a> [chat_artifact_host.go](../../cmd/yoloctl/chat_artifact_host.go#L23-L63) — only the controller's known recreation remedy becomes a host notice.
9. <a id="source-9"></a> [Guest download](../../internal/vmguest/chat_client_linux.go#L236-L297) — `runChatDownload` and `finishChatDownload`.
10. <a id="source-10"></a> [Save export fetch](../../cmd/yoloctl/chat_artifact_host.go#L65-L89).
