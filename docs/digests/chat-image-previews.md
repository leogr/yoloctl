# Chat image previews (host boundary)

Verification: `e1f1d5e998638a327cbce30e2a9bca11ea9ee387` and accompanying changes; image channel on `09260f88375983bd8b64cdeb08e88e1e2709415f` and accompanying changes; host probe on `9db70c2a200005f0afdd9156e802f65974a56e72` and accompanying changes; broker on `39eb0a8673de8270a8b0a91d90b3400937549f2a` and accompanying changes; broker conditions and channel identity on `4c2527aa7013f10159edf27819bb572d1ce11be9` and accompanying changes; fetch on `b3b2cf92659f79545ec4cc8d405d5f1b0a3c122e` and accompanying changes; images seam on `0c095e355ee1cd3de4aeb62b9c2d1d9373230d3f` and accompanying changes; per-pane writers on `e82157be32474cbcb252aaf143c81494edb67c04` and accompanying changes; chat one-line chrome re-read at `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes; Follow panes on `9f7b734e0dce17d8902111bed1cb659e47c0305d`. Save channel at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes.

[FACT] Previews use Kitty Unicode placeholder cells: U+10EEEE with a row and a
column diacritic, drawn in a 24-bit foreground colour that is the image ID.
`chatimage.Registry` records, per owning session (compared by identity), the
one placement it may display: ID, rows and columns. Activating a placement
replaces the session's earlier one and records its chip in the copy ledger;
release forgets it. A replaced or reopened session is a new owner and inherits
nothing. [1](#source-1)

[FACT] Every frame the TUI composes passes `chatimage.FilterLine`: a
placeholder cell stays only if it has exactly a row and a column mark, both
inside the owner's registered size, and its colour is that placement's ID.
Any other placeholder cell, including one forged by another pane or a stale
session, and every placeholder in the palette console, becomes one space, so
row width is kept. Well-formed escape sequences and other text are kept byte
for byte; the scanner is strict, so a bare ESC, an unfinished CSI or an
unterminated OSC never hides a cell. Rows without placeholders are not copied.
Workload-controlled chrome text, a session's title wherever it is drawn, a
link prompt's URL and chat's one-line chrome (topic, nicks, notices), passes `NeutralizeText`, which also turns each placeholder
cell into a space. [1](#source-1) [2](#source-2)
[3](#source-3)

[FACT] A session started with `term.Options.OnImage` gets a private
socket-pair channel named by `YOLOCTL_TUI_IMAGE_FD`; other sessions get neither
descriptor nor variable, which is removed even when the TUI's own environment
has it. Frames are a 4-byte length plus strict JSON of at most
16 KiB, version 1, with a closed set of operations: the host sends capability,
ready, error and shown. The child sends preview, diagram controls and
release (a host-issued token). A posted preview carries validated room, disk, human and channel
identities, channel name, message, artifact UUID, hash and 1 B–4 MiB size.
A linked file preview carries a clean absolute path and printable caption.
Either preview may carry the previous placement order for a refit. Fields of
another operation, unknown keys,
trailing data or the wrong direction close the channel; the session itself
continues, and closing it never joins a blocked handler. The child claims the
descriptor once and removes the variable. Frames carry no image bytes, URLs,
argv or terminal sequences. [4](#source-4) [5](#source-5)

[FACT] The outer TUI probes its own host terminal at most
once and never again after an outcome. It sends XTVERSION and a non-storing
Kitty graphics query (one pixel, action query) with an ID from its own
randomly seeded 24-bit sequence. Previews are supported only if, within 1 s,
the version reply names Kitty 0.28.0 or later or Ghostty 1.3.1 or later, the
reply to that query ID is `OK`, and cell pixels are measured; support is
withdrawn while the measurement is missing. A refusal, another terminal
(libghostty in a nested TUI included) or silence ends the probe unsupported; once the budget is over nothing late
counts, and a cell measurement re-checks the probe as soon as it arrives.
[6](#source-6) [7](#source-7) [8](#source-8)

[FACT] The TUI gives the channel to native chat panes for previews or
[Save](chat-downloads.md), and to Follow panes for
[linked pictures](markdown-images.md). `seams.images` (default on, read
when the TUI starts) allows previews;
`seams.image_previews` (default 5, below 1 refused) is how many a pane shows. Their frames
wait in a 16-frame inbox until the event loop drains it; frames to a pane
wait in that pane's own 64-frame queue, written in order by its own writer
with a 2-minute fail-safe per write, so a pane that stops reading (a chat
stopped with Ctrl+Z, say) holds only itself and keeps its previews when it
reads again; overflow is dropped and the pane keeps its chip, and a failed
write closes that pane's channel. The
first pane with the channel starts the probe; each live pane is sent the capability once
per generation (counted only when the frame was queued), which changes when support changes. Preview requests wait
(at most 8) for the probe, then get `stale` for an old generation,
`unsupported`, or are fetched (see the chat image fetch digest). A release
removes a preview only with its token. Ready carries the host's placement
order. Chat supplies the previous order on a refit. When the host replaces
a placement it reports `evicted` with that placement's request and token.
The view drops the matching pending request or frame, even when the frame
had already received Ready. Failure to queue a placement update closes the
image channel and releases that pane's placements. Ending a pane also
releases its registration. Chat and Follow claim the channel before starting
helpers and relay host replies to their view models. [9](#source-9)

[FACT] IDs route cells to images; they are not secrets. The filter changes
presentation only: native cells, history and copy keep the original
characters (copy maps them to chips, see the terminal selection digest).
[1](#source-1) [2](#source-2)

[FACT] Graphical Mermaid tiles use the same pane limit and 24-bit placeholder
filter. The host gives a tile's replacement the same token and order. The
private channel carries chunked source and crop controls. Raster bytes stay
with the terminal owner. [10](#source-10)

## Sources

1. <a id="source-1"></a> [filter.go](../../internal/chatimage/filter.go#L1-L292) — `Placement`, `Registry`, `diacriticIndex`, `FilterLine`, `escapeLen`, `NeutralizeText` (also chatui render.go `oneLine`); tests in filter_test.go and chatui chrome_cells_test.go.
2. <a id="source-2"></a> [frames.go](../../internal/tui/frames.go#L53-L122) — `consoleDisplayFrame`, `sessionFrame`, `filterImages`; `View` captures in tui.go.
3. <a id="source-3"></a> [image_filter_test.go](../../internal/tui/image_filter_test.go#L1) — owner, forging pane, console, composed view, release and a placeholder title; `emulator.Title` and the browser popup URL use `NeutralizeText`.
4. <a id="source-4"></a> [protocol.go](../../internal/chatimage/protocol.go#L1-L432) — `Frame`, `Validate`, `Conn.Send`/`Receive`, `ChannelPair`, `InheritedChannel`; tests in protocol_test.go.
5. <a id="source-5"></a> [session.go](../../internal/tui/term/session.go#L666-L698) — `Options.OnImage`, channel setup in `Start`, reader, close in `pump`, `SendImage`, `QueueImage` and the per-pane writer; image_channel_test.go with a real child.
6. <a id="source-6"></a> [detect.go](../../internal/chatimage/detect.go#L1) — `ParseTerminalVersion`, `Terminal.Supported`, `Probe`; ids.go `IDs`; detect_test.go.
7. <a id="source-7"></a> [image_probe.go](../../internal/tui/image_probe.go#L1) — `startImageProbe`, `imageProbeMsg`, `checkImageProbe`, `imagesSupported`; image_probe_test.go.
8. <a id="source-8"></a> [host_geometry.go](../../internal/tui/host_geometry.go#L40) — `acceptHostCellSize` re-checks the probe.
9. <a id="source-9"></a> [image_broker.go](../../internal/tui/image_broker.go#L1) — `paneImageHandler` (config/tui.go `ImagesEnabled`), `imageHandler`, `sendImage`, `syncImages`, `answerPreview`; `Registry.ReleaseToken`; `Session.SendImage` deadline; chat_view.go claim; image_broker_test.go.
10. <a id="source-10"></a> [Diagram broker](../../internal/tui/diagram_image.go#L1).
