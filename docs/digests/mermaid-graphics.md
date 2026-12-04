# Inline Mermaid images

Verification: `42da96f4c28672f69b027632c6e3a1d684e31abb` and accompanying changes.

[FACT] Chat and Markdown Follow start with the text drawing. **Image**
appears on an admitted drawing when the pane's terminal owner has positively
qualified Kitty graphics and measured cell pixels. Standalone views own that
probe. Tabs use their private image channel. A view without a qualified host
keeps the text drawing and its usual source fallback. [1](#source-1) [2](#source-2) [9](#source-9)

[FACT] **Image** opens a fitted tile and focuses its canvas. Arrows, wheel,
Shift-wheel and drag pan. The zoom controls, **Fit** and **Actual size**
change its scale. With Pan focused, `+` or `=`, `-`, `0` and `1`
act on the viewport center. Ctrl-wheel zooms toward the pointer. Esc and
a press outside the canvas return to the view's usual handling.
**Text** and **Source** release the tile. Preview failure restores the text
drawing. [3](#source-3) [10](#source-10) [11](#source-11)

[FACT] The pane sends source as digest-checked chunks in the image channel's
existing frames. The terminal owner sends it to the private Mermaid worker
with measured pixel dimensions and crop. The worker rechecks admission,
instantiates the pinned graphical WASI command with its embedded font and
renders the crop only. No external image or filesystem resolver is supplied.
The worker sends a request-correlated header followed by a PNG up to 2 MiB.
The client verifies the byte length, crop dimensions and PNG before the host
transmits it through the ordinary preview path. Text replies keep their
existing framing. [5](#source-5) [6](#source-6) [7](#source-7)

[FACT] An image and an attachment share the pane's preview limit. Replacement
requires the host-issued placement token and matching source digest. It updates
the tile's image ID and copy mapping in the placement's existing order.
A new cell measurement in either host refits its visible diagram using the
retained crop and scale. A refit of a visible placement waits while the host
worker is busy. The latest request for a pane supersedes its older request.
Fit refits the current area. Standalone hosts request cell pixels on window
resize and focus-in after qualification. Follow keeps the fence of an open
image in the layout while it checks the new text width. The view clips the
previous tile to the available area until its replacement arrives.
[2](#source-2) [3](#source-3) [9](#source-9) [14](#source-14)
[15](#source-15) [16](#source-16)

[FACT] Chat sizes the tile against the current draft's visible transcript.
The tab broker checks visibility again before publishing a transmitted tile.
[12](#source-12) [13](#source-13)

[FACT] Native placeholder copy uses a printable representation of the Mermaid
source. **Copy** on the fence keeps its full source. Whole-fence Quote can
recover the fence including its boundaries. [4](#source-4) [8](#source-8) [9](#source-9)

## Sources

1. <a id="source-1"></a> [Terminal qualification](../../internal/chatimage/detect.go#L1).
2. <a id="source-2"></a> [Standalone image host](../../cmd/yoloctl/chat_image_standalone.go#L1).
3. <a id="source-3"></a> [Shared view and crop controls](../../internal/markdownview/diagram_images.go#L1).
4. <a id="source-4"></a> [Image display rows and source mapping](../../internal/markdownview/body.go#L1).
5. <a id="source-5"></a> [Diagram transfer](../../internal/chatimage/diagram.go#L1).
6. <a id="source-6"></a> [Worker raster exchange](../../internal/mermaid/raster.go#L1).
7. <a id="source-7"></a> [WASI crop and embedded font](../../third_party/mermaid-graphics/src/main.rs#L1).
8. <a id="source-8"></a> [Placement ownership and order](../../internal/chatimage/filter.go#L1).
9. <a id="source-9"></a> [Tab image broker](../../internal/tui/diagram_image.go#L1).
10. <a id="source-10"></a> [Chat inputs](../../internal/chatui/diagram_input.go#L1).
11. <a id="source-11"></a> [Follow inputs](../../internal/followview/diagram_input.go#L1).
12. <a id="source-12"></a> [Chat transcript layout](../../internal/chatui/view.go#L145-L193).
13. <a id="source-13"></a> [Tab ready handoff](../../internal/tui/image_broker.go#L488-L504).
14. <a id="source-14"></a> [Standalone refit scheduling](../../cmd/yoloctl/diagram_image_standalone.go#L42-L86).
15. <a id="source-15"></a> [Standalone focus and resize measurement](../../cmd/yoloctl/chat_image_standalone.go#L134-L166).
16. <a id="source-16"></a> [Follow width relayout](../../internal/followview/mermaid.go#L83-L161).
