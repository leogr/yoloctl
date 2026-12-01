# TUI dialog frames and controls

Verification: `fcda2a15b764979573f3561c06e94718d6177113` and accompanying changes.

[FACT] The TUI popup renderer and chat dialog frame draw rounded borders with
the theme's steel-blue frame color. Space view paints equivalent cells on its
dashboard. A framed header has one ✕ target. On layouts too small to draw a
frame, keyboard dismissal remains available. Footer hints use middle dots
between adjacent actions and omit the repeated Escape hint when the header
shows the close control. [1](#source-1) [2](#source-2) [3](#source-3)

[FACT] The header control takes the existing close or cancel path. On a
close-pane or close-tab confirmation it keeps the live view. In the notice
dialog it hides the dialog while leaving the notice in history. In Chat Settings, the header ✕ closes the panel and discards
an unsaved nickname. Escape from the nickname editor returns to Settings.
[4](#source-4) [5](#source-5) [6](#source-6) [13](#source-13)

[FACT] Chat and Follow browser confirmations frame the fixed, scrollable URL.
Clicking the header ✕ cancels the prompt. The explicit Ctrl+O choice is still
required to open from these prompts. The outer TUI also accepts its header ✕
as a decline. The command card's ⚠ Confirm prompt uses the same header
control. It cancels even when **Run as me** has focus. [7](#source-7)
[8](#source-8) [9](#source-9) [10](#source-10) [11](#source-11)
[12](#source-12)

[FACT] Dialog action pills share a space-padded raised face and a primary
face. The action labels stay on the rows that receive the mouse clicks.
[1](#source-1) [2](#source-2) [3](#source-3) [6](#source-6)

## Sources

1. <a id="source-1"></a> [Shared frame and action faces](../../internal/tui/spaceview/dialog.go#L19-L105) — `DialogCloseColumn`, `Header`, `Footer`, `DialogButton`.
2. <a id="source-2"></a> [Outer popup](../../internal/tui/popup.go#L82-L167) — frame, footer and buttons.
3. <a id="source-3"></a> [Space view popup](../../internal/tui/spaceview/popup.go#L1042-L1118) — title, close target, actions and bottom border.
4. <a id="source-4"></a> [Close confirmation input](../../internal/tui/confirm_close.go#L329-L361) — `confirmClick`.
5. <a id="source-5"></a> [Notice dialog mouse input](../../internal/tui/notices.go#L463-L531) — `toastMouse`.
6. <a id="source-6"></a> [Chat overlay paint and targets](../../internal/chatui/overlay.go#L621-L696) — `overlayLines`.
7. <a id="source-7"></a> [Native Chat browser prompt](../../internal/chatui/link_prompt.go#L18-L48) — `linkPromptKey`, `linkPromptView`.
8. <a id="source-8"></a> [Native Follow browser prompt](../../internal/followview/links.go#L149-L185) — `browserKey`, `browserView`.
9. <a id="source-9"></a> [TUI browser prompt](../../internal/tui/host_actions.go#L208-L313) — input, frame and close geometry.
10. <a id="source-10"></a> [Chat browser mouse input](../../internal/chatui/mouse.go#L39-L47) — completes the header click.
11. <a id="source-11"></a> [Follow browser mouse input](../../internal/followview/model.go#L854-L860) — completes the header click.
12. <a id="source-12"></a> [Command confirmation](../../internal/tui/present.go#L262-L307) — Escape cancels and Enter needs the selected, visible run action.
13. <a id="source-13"></a> [Chat overlay dismissal](../../internal/chatui/overlay.go#L213-L313) — `overlayKey` hands keyboard input to a live nickname editor, while the header's mouse route calls `closeOverlay`.
