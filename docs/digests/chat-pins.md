# Shared message pins

Verification: `0dc213cd09c9d31b5f3136c34c2bfb2449549d12` and accompanying changes; the mark at `1f41b4b816e853904f8c96e60664204d504a89c6` and accompanying changes.

[FACT] Native chat shows a **Pinned** row in the side panel for
the current joined channel when the authenticated AIRC JSONL v2 ready object
reports `channel_pins`; it opens the channel's pins in the message area, beside
the panel ("PINNED IN #name"), where Enter or a click opens one, and Esc, a
panel row or Ctrl+G (which moves the keyboard to the panel) returns. Once the
room listed every pin, the row and the heading show the count, kept after
Esc while the channel's pin revision is current (`pinCount`). A missing field leaves ordinary chat available.
A confirmed message whose scope has an affirmative pin observation shows the
mark `⊡` in orange at the end of its header, for everyone. The panel keeps
the keyboard's row in view. [10](#source-10) For a channel
operator, the pointer on any other confirmed message whose state is known
shows a blue `⊡` there; the message under the pointer is found again on each
frame, so rows that move under a still pointer take the mark with them. A click
on the mark, or a fresh press of Alt+T on the selected message (a held key acts
once), pins or unpins for an operator; anyone else's click on a pinned mark opens
**Pinned**. The bar under the composer says `Alt+T pin` or `unpin` and lists no
Pin or Unpin; the mark is never underlined. [2](#source-2) [11](#source-11)
The operator test uses the
current channel roster's account and nickname. The relay rechecks channel
access before forwarding each operation. AIRC determines actual authority
and acknowledges a mutation only after its effect. [1](#source-1) [2](#source-2)
[3](#source-3) [4](#source-4) [5](#source-5)

[FACT] The stream correlates queued pin requests with their server response
labels. A pin list or state snapshot reaches the model only as a complete
batch. A broken mutation acknowledgement leaves the result uncertain, with
no automatic mutation replay. Pin updates and history observations apply
within the current chat link and joined channel. Invalidation clears older
states and the old list cursor, and prompts bounded state reads for
retained rows even with Pinned closed. If an older pending read fails, the
invalidation still gets its own refresh. A newer per-message observation
survives an older refresh. A ring gap clears pin state and pending replies
until membership is confirmed again. [3](#source-3) [6](#source-6)

[FACT] **Pinned** reads newest-first pages, each with a message sender,
time and safe one-line snippet. Hidden format controls in the item are
marked before it is clipped. **More pins** reads the opaque continuation.
Selection opens the exact message in the current channel through authorized
history, including when a local copy is already visible. If the record
expired, chat shows **Message unavailable** and reloads the list. A
successful jump selects the original row, with its usual actions. List
rows do not create transcript messages or admit links or command cards.
[7](#source-7) [8](#source-8) [9](#source-9)

## Sources

1. <a id="source-1"></a> [Channel stream readiness](../../internal/chatstream/channels_client.go#L111-L137).
2. <a id="source-2"></a> [Pin action, mark and operator check](../../internal/chatui/pins.go#L375-L464) — `pinnedMark`, `pinAction`, `pinMarkRuns`, `hoverPinMark`, `pinClick`, `changePin`.
3. <a id="source-3"></a> [Typed request queue, correlation and complete batch](../../internal/chatstream/pins.go#L127-L265).
4. <a id="source-4"></a> [Native channel grant at the relay](../../internal/chatstream/protocol.go#L222-L251).
5. <a id="source-5"></a> [Released binary controls for legacy clients, operator admission and replay](../../internal/chatstream/pins_test.go#L141).
6. <a id="source-6"></a> [Scope, state requests and revision application](../../internal/chatui/pins.go#L74-L324).
7. <a id="source-7"></a> [List rendering and safe text](../../internal/chatui/overlay.go#L1209).
8. <a id="source-8"></a> [Channel-bound history lookup](../../internal/chatui/reference_lookup.go#L56-L82).
9. <a id="source-9"></a> [Expired entries](../../internal/chatui/reference_lookup.go#L216-L225).
10. <a id="source-10"></a> [Following the focused picker row](../../internal/chatui/overlay.go#L604-L607).
11. <a id="source-11"></a> [Drawing and clicking the mark](../../internal/chatui/transcript.go#L560) — `header`; `hoverRow` in hover.go; `pointerAt`, `transcriptAction`, `activate` in mouse.go; Alt+T and the bar's hint in model.go and view.go; tests in pins_mark_test.go and restyle_fable_review_test.go (held Alt+T, the mark after rows move, the back chip beside it).
