# Shared message pins

Verification: `0dc213cd09c9d31b5f3136c34c2bfb2449549d12` and accompanying changes.

[FACT] Native chat shows **Pinned** in the Channels picker (Ctrl+G) for
the current joined channel when the authenticated AIRC JSONL v2 ready object
reports `channel_pins`. A missing field leaves ordinary chat available.
A confirmed message has a Pinned marker once its scope has an affirmative
pin observation. The picker scrolls with the focused row during keyboard
navigation. [10](#source-10) Operators get **Pin** or **Unpin** in the selected
message's action bar when its state is known. The operator test uses the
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

1. <a id="source-1"></a> [Channel stream readiness](../../internal/chatstream/channels_client.go#L111-L136).
2. <a id="source-2"></a> [Selected message pin action and operator check](../../internal/chatui/pins.go#L360-L398).
3. <a id="source-3"></a> [Typed request queue, correlation and complete batch](../../internal/chatstream/pins.go#L127-L265).
4. <a id="source-4"></a> [Native channel grant at the relay](../../internal/chatstream/protocol.go#L218-L247).
5. <a id="source-5"></a> [Released binary controls for legacy clients, operator admission and replay](../../internal/chatstream/pins_test.go#L141).
6. <a id="source-6"></a> [Scope, state requests and revision application](../../internal/chatui/pins.go#L62-L312).
7. <a id="source-7"></a> [List rendering and safe text](../../internal/chatui/overlay.go#L1256).
8. <a id="source-8"></a> [Channel-bound history lookup](../../internal/chatui/reference_lookup.go#L54-L79).
9. <a id="source-9"></a> [Expired entries](../../internal/chatui/reference_lookup.go#L201-L210).
10. <a id="source-10"></a> [Following the focused picker row](../../internal/chatui/overlay.go#L642-L645).
