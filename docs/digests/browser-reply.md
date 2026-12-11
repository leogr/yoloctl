# Browser reply relay

Verification: `fba88ccbf70801091a84e0bc54fccd75dc095cb6` and accompanying changes. Shim and response handling checked on `982646ba` with the accompanying cleanup.

[FACT] A page a box program opens can ask for one reply back on its own
loopback port, as sign-ins do (Codex, AWS SSO). The window decides from the
page: an explicit `open-url --callback-port P URL`, or a `redirect_uri` naming
`http://127.0.0.1:P` or `http://localhost:P`. IPv6, https, a missing port,
two addresses or a port differing from the flag cannot be received; those
prompts offer only Open or Cancel. The shim accepts ASCII decimal ports from 1 through 65535. [1](#source-1) [2](#source-2)

[FACT] Such a page always asks, also with `seams.browser: on`. The prompt
shows the site origin, never the URL; localhost and no-state warnings come
right under it. Ctrl+O receives, Ctrl+N only opens, Esc cancels; Ctrl+O is
offered only in a frame that shows the whole prompt. [2](#source-2)
[3](#source-3)

[FACT] Receive runs verify, bind, open, confirm. The holder, root in the VM,
reads the box run once per request: the run task's start tick and cgroup
are read once when the holder starts, before any choice. It finds the
bridge and the helper by innermost `NSpid` and start tick, takes the
caller as the helper's parent, and requires exactly one eligible listener
for `127.0.0.1:P` (all-address and IPv4-mapped included) among the caller's
fd names. Uncertain reads are inconclusive and refuse. Only after a
verified answer does the view bind `127.0.0.1:P` on the host and open the
page; a busy port opens nothing. Open only, Esc and no view log
`reads=0`. [4](#source-4) [5](#source-5) [6](#source-6) [7](#source-7)

[FACT] The approval lives with its view, the session, a newer request or one
use; no clock ends it. The host listener (keep-alives off, 16 KiB headers)
answers a non-matching request with its own page and sends nothing to the
box; the first matching request claims it and closes every other
connection. The holder consumes the one-time ID before the bridge sees the
request, and sends the request only after the bridge has the approval line:
a submission that comes sooner waits for it. Ending an approval (Cancel,
its view gone, a newer request) removes exactly that one and releases each
of its view and holder watches. While a reply waits, its notice offers
Cancel in place of Dismiss, also in the compact layout, and stays on screen
until the reply ends: expiry, Esc and another notice's close return to it,
and while it is not focused a click elsewhere reaches its usual target.
Private frames carry the
view's submission (`k`), the holder's verified, body (8 KiB chunks) and done
answers (`K`) and a cancel (`y`). [3](#source-3) [8](#source-8)
[9](#source-9) [14](#source-14) [15](#source-15)

[FACT] The bridge opens each connection to `127.0.0.1:P` without a byte and
reports it. The holder checks that the bridge holds the client side and the
caller the accepted side, re-checking every pinned process, and only then
lets it write the GET. The end says what is known and nothing is sent
again: refused before any write is not delivered; written without an answer
(the program closed, Cancel or the window gone after that) is "outcome
unknown" on the page and in the notice; once the program answered, a later
failure is delivered with its page not shown. A replaced listener is refused with zero bytes
written; an exited caller gets no delivery. Plain-HTTP redirects to the same
`127.0.0.1:P` are followed in the box (ten hops, no loops), so a local
redirect URL stays in the box. An intermediate response’s Content-Type does
not affect its redirect. On a final page, opaque bytes in a quoted parameter
do not prevent the browser from receiving the body and its media type.
Before sending an outward Location to the holder, the bridge checks that
it fits the 8,192-byte printable-ASCII URL field.
The host validates the destination. A relative path preserves semicolons and
empty segments. An explicit port zero never selects the approved port. A page over 1 MiB is withheld (the
reply still reached the program); others return with `Cache-Control:
no-store` and a sandbox Content-Security-Policy. The bridge reads past 100 Continue.
Any other 1xx response is delivered with its page withheld. A malformed field
after a final status also withholds the page. [9](#source-9) [10](#source-10)
[11](#source-11)

[FACT] Tests cover parsing and matching, the holder's reads against fake
`/proc` trees, the decision and relay frames, the bridge's delivery lines,
the host listener and the real TUI's choices against a stand-in holder. The
isolated `smoke-browser-reply` drives the real TUI, holder, bridge and
OpenShell transport with Codex- and AWS-shaped pages and the refusal cases;
its presence does not prove a live pass. Real sign-in needs separate
acceptance. [12](#source-12) [13](#source-13)

## Sources

1. <a id="source-1"></a> [callback.go](../../internal/hostintegration/callback.go#L41) — `ParseCallbackIntent`, `MatchCallback`, `CallbackResponseHeader`.
   [Shim port argument](../../helpers/browser-bridge/src/bin/open-url.rs#L37), `parse_port`.
2. <a id="source-2"></a> [host_actions.go](../../internal/tui/host_actions.go#L71) — `browserRequest`, `browserKey`, `browserPopup`.
3. <a id="source-3"></a> [browser_reply.go](../../internal/tui/browser_reply.go#L70) — `verifyBrowserReply` and its notices.
4. <a id="source-4"></a> [holder.go](../../internal/session/holder.go#L158) — run tick read at holder start.
5. <a id="source-5"></a> [callback_owner_linux.go](../../internal/session/callback_owner_linux.go#L218) — `runTick`, `find`, `checkListener`, `checkConnection`, `tcpTable`.
6. <a id="source-6"></a> [callback_owner.go](../../internal/session/callback_owner.go#L132) — `callbackVerify`, `callbackDecision`.
7. <a id="source-7"></a> [host_actions.go](../../internal/session/host_actions.go#L108) — `openBrowserRequest`, `ReplyBrowserVerify`, `ReplyBrowserCallback`.
8. <a id="source-8"></a> [callback_server.go](../../internal/tui/callback_server.go#L65) — `bindCallback`, `ServeHTTP`, `respond`.
9. <a id="source-9"></a> [callback_relay.go](../../internal/session/callback_relay.go#L92) — `bridgeLine`, `callbackSubmit`, `callbackVerdict`, `callbackForward`.
10. <a id="source-10"></a> [callback.rs](../../helpers/browser-bridge/src/bin/browser-bridge/callback.rs#L178) — `Transfer::get` and `exchange`.
    [Local redirect resolution](../../helpers/browser-bridge/src/bin/browser-bridge/redirect.rs#L36) and [response header parsing](../../helpers/browser-bridge/src/bin/browser-bridge/response.rs#L32).
11. <a id="source-11"></a> [host.go](../../internal/hostintegration/host.go#L39) — `ValidateURL`, the rule an outward Location passes.
12. <a id="source-12"></a> [callback_owner_linux_test.go](../../internal/session/callback_owner_linux_test.go#L1) — reader tests; also callback_decision_test.go, callback_relay_linux_test.go, host_bridge_callback_linux_test.go, callback_server_test.go and `TestBrowserCallbackDialogChoices`.
13. <a id="source-13"></a> [browser-reply.sh](../../scripts/smoke/browser-reply.sh#L1) — the relay cases through a confined box.
14. <a id="source-14"></a> [protocol.go](../../internal/session/protocol.go#L67) — `frameCallbackSubmit`, `frameCallbackReply`, `frameCallbackCancel`.
15. <a id="source-15"></a> [notice_popup.go](../../internal/tui/notice_popup.go#L31) — `allToastChoices`, `waitingReply`, `closeToast`; notices.go `dismissToast`, compact `[Cancel]`.
