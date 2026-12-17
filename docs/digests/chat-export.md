# Chat export

Verification: `fc48bca38d7777c07e13bb1610611f9a15c8c17d` and accompanying changes. SYSTEM record filter re-read at `dd108cb94f3e1b02c179cc1cde1d66cddd6395ab` and accompanying changes.
Caller and request deadlines re-read at `c6eca54e3cbaaba438bc3cd130a6d19e115ff5c5` and accompanying changes. ZIP behavior verified on `982646ba0416196f9de2dce6667e2ae5709a4664` and accompanying changes. Service-only download path and the old room's remedy re-read at `017926b0a` and accompanying changes.

[FACT] `yoloctl chat export` is host only: an operator endpoint is refused.
It reads `chat.status` and refuses unless the room exists and its server is
ready; it never runs `chat.ensure`. A room still on its old server box gets
only the `space upgrade` remedy, before the generic offline refusal. It then opens one human stream through the
existing `chat.stream` operation, as the chat view does, so the server's
access rules apply unchanged. A chat view of the same human holds the
nickname: the command then stops and names closing the view or `--take-over`,
which closes it. [1](#source-1)

[FACT] Before connecting, the command uses the room catalog to check the flags and
fix every target. The catalog supplies #space for a schema-1 room:
- every catalog channel by default, or the named ones (`--channel` is repeatable and a
  leading `#` may be omitted). Repeated names are included once. An unknown
  channel is an error; [5](#source-5)
- `--format text|jsonl`;
- `--since` and `--until` as RFC 3339 or `YYYY-MM-DD` at 00:00 UTC, selecting
  `since ≤ time < until`;
- one file per channel, `chat-<space>-<channel>-<UTC time>.txt|.jsonl` in the
  current directory, or `-o` (a file for one channel, an existing directory for
  several, `-` for standard output of one channel);
- `--attachments` selects one ZIP per channel instead. Directory targets use
  the same generated names with `.zip`. A single file target uses the supplied
  name. ZIP output requires a file or directory target;
- an existing target is refused before reading unless `--force`. [1](#source-1)

[FACT] `chatstream.Export` drives the stream as its only consumer:
- The current human stream registers with no channels, then joins each
  selected channel for the read and parts it afterwards. On an older stream
  that joins the default at registration, export waits for that channel's
  initial page and parts only the channels it joined itself. A join or part refused only for pending setup
  (`setup-pending`) was not sent and is repeated after 100 ms. The command's
  context ends that wait, as it does for the stream's replies.
- A channel's history is its LATEST page, which the driver now reports as
  `history-latest` when it finishes or fails, then BEFORE pages from the oldest
  received message ID until a page holds zero messages. Live messages are not
  collected.
- A gap, a refused or failed page, a page whose count differs from its
  messages, a repeated message ID or losing the channel fails that channel.
  Later channels continue; a closed connection or interrupt fails the rest.
  A failed part is reported, never assumed undone. [2](#source-2) [3](#source-3)

[FACT] Each channel is written as soon as it completes, with mode 0600, from a
flushed sibling temporary file, so a channel whose history read fails
publishes no file; a directory sync failure after publication can leave the
published file, as `atomicfile`'s `CommitError` states. Without
`--force` it is published with `atomicfile.Create`: a hard link that fails if
anything exists at the target, even a file that appeared during the export,
which is then reported and kept; the target directory must support hard links.
With `--force`, `atomicfile.Write` replaces the target by rename. Standard output receives a channel only once
it is complete. Reports and failure summaries go to standard error. Any failed
channel makes the command exit nonzero. The SYSTEM records the stream reads
are dropped before a channel is written ([SYSTEM records](chat-system-records.md)). [1](#source-1)

[FACT] `chatexport` writes both formats from the same records. Text has a
header with the space, channel, export time, received count with oldest and
newest times, the selected count and range, and the packaged retention policy
(10,000 messages and 30 days per channel), stated as policy. Each entry follows
as `TIME  nick: text`, continuation lines indented. A reply shows its parent's
sender and first words when the parent is in the file, otherwise its ID.
Published files show as `[file NAME, SIZE]` instead of an artifact
announcement or at each staged marker. Control characters become U+FFFD.
JSON lines keep every record field exactly: channel, id, RFC 3339 UTC time,
account, nick, text, reply_to, the artifact and the attachments with their
offsets. Plain exports fetch no attachment bytes. [4](#source-4)

[FACT] A ZIP contains `transcript.txt` or `transcript.jsonl` and the selected
messages' stored files under `attachments/UUID-NAME`. A saved file gets its
relative path in the text label or JSONL `path` field. A successful read with
no frame leaves out the attachment and keeps the original message text.
Only files written to the ZIP count in the report. A verified empty upload
still gets a named entry. Entries use their first reference time and the
transcript uses the export time. Other read failures or mismatched lengths
and hashes fail the channel. [6](#source-6) [7](#source-7)

[FACT] The ZIP writer checks the stream's room, disk, human and channel
identities against the export plan. If it temporarily joined the channel,
it requires confirmation of the PART before downloading any file. The host-only artifact operation checks the saved
membership and the confined AIRC client checks the HTTP ACL. An installed
client without the required download feature reports its upgrade path when a
selected file needs a download: use a compatible build and run
`yoloctl space upgrade` to check what the space needs. The host includes the
worker's bounded printable diagnostic on a failed read.
If closing the transport accompanies cancellation, the host retains the
cancellation reason. The export keeps reading the shared stream during a save so connection loss or Ctrl+C
can cancel the active ZIP, with previously published ZIPs kept. The failed
channel distinguishes an ended connection from caller interruption. Each archive
is staged privately and published only after its contents, close and sync
succeed, using the same hard-link or rename choices as plain exports.
[2](#source-2) [6](#source-6) [7](#source-7) [8](#source-8)

## Sources

1. <a id="source-1"></a> [chat_export.go](../../cmd/yoloctl/chat_export.go#L1) — `newChatExportCmd`, `planChatExport`, `runChatExport` (with `legacychat.FromStatus`), `exportChat`, `writeChatExport`; chat.go registration; chat_export_test.go; atomicfile.go `Create`, `Write`, atomicfile_test.go.
2. <a id="source-2"></a> [export.go](../../internal/chatstream/export.go#L1) — `Export`, `ExportWithSave`, `SetupPendingCode`, `exporter.connect`, `control`, `channel`, `read`; export_test.go (fake stream); export_airc_integration_test.go (real aircd, `YOLOCTL_TEST_AIRC_BIN_DIR`).
3. <a id="source-3"></a> [channel_history.go](../../internal/chatstream/channel_history.go#L1) — `emitLatest` from `requestHistory`, `finishHistory`, `historyGap`, `cancelChannelHistory`; channels_client.go `endPending`; channel_events.go setup-pending refusal code.
4. <a id="source-4"></a> [chatexport.go](../../internal/chatexport/chatexport.go#L1) — `Select`, `Span`, `WriteText`, `writeJSONL`, `Retention`; chatexport_test.go.
5. <a id="source-5"></a> [Legacy channel catalog](../../internal/managedchat/channels.go#L127-L141) and export planner regression in chat_export_test.go.
6. <a id="source-6"></a> [ZIP command](../../cmd/yoloctl/chat_export_zip.go#L20-L88) — stream identity, typed download and per-channel report.
7. <a id="source-7"></a> [ZIP writer](../../internal/chatexport/zip.go#L33-L149) — staged publication, transcript and verified attachment members.
8. <a id="source-8"></a> [Artifact read](../../cmd/yoloctl/chat_artifact_read.go#L83-L261) — saved membership, host-only authorization, client feature probe and typed download frame.
