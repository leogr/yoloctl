# box use v1 stream

Use `yoloctl box use BOX batch --stdin` for a finite list of actions, or
`yoloctl box attach BOX --box-use` for an ongoing interaction. Both write
one UTF-8 JSON object per stdout line. Read diagnostics on stderr and collect
the process exit status separately.

| Validate | Schema |
|---|---|
| One request object | [request.schema.json](request.schema.json) |
| One stdout record with a known v1 type | [response.schema.json](response.schema.json) |

The `ready` record identifies v1 even while yoloctl itself is pre-1.0.
Requests to v1 use the published fields. Readers can ignore unfamiliar fields
on known response types, including within nested objects. A breaking change
requires a new stream version. The schemas validate decoded objects. The
framing, byte limits, ordering and terminal-dependent checks below also apply.

## Requests and responses

Wait for `ready` with `version: 1` and nonempty `session` and `client` before
sending persistent-mode requests. Those IDs are opaque. The finite caller
checks them before it dispatches any action. It can relay an incompatible
initial record before returning an error. A startup refusal can leave stdout
empty.

| Request | Successful response |
|---|---|
| `screen` with optional `since` | `screen` with the current observation |
| `wait` with optional `since`, `timeout_ms` (default 30000) and `settle_ms` (default 100) | `wait` with the observed screen, including on timeout. Only a timeout includes `timed_out: true`. |
| `history` with optional `offset` (default 0) and `limit` (default 100) | `history` with `total`, the selected start index, `lines` (possibly empty), and `truncated` |
| `text` with `text`, or `key` with `key` and optional `modifiers` | `sent` once the holder queues all the input for that action |
| `detach` | `detached`. Closing stdin can also cause `detached`, with no action ID. |

Correlate replies by request `id`. Use a distinct ID for each action. IDs do
not deduplicate requests. Text enters data without an implicit Enter. Multiline
text and tabs require bracketed paste support in the current terminal.
`sent` confirms holder queueing. Observe the application separately to tell
whether it received or acted on the input.

A request line must contain one object and fit below 64 KiB. The final line
may end at EOF. Use UTF-8, unique object keys, no nulls, and integer tokens
without decimal points or exponents in integer fields. Decoded IDs must fit
1–128 UTF-8 bytes and text 1–16,384 UTF-8 bytes. JSON escapes count toward
the line bound. Text controls other than CR, LF and tab are refused.
The finite batch reads and validates all 1–32 requests before it attaches, with
a total input bound of 256 KiB. IDs must be unique across that batch. An explicit
detach must be last.

## Observations

Revisions belong to one attachment. For a persistent request, omitted
`since` means zero. A finite wait with omitted `since` uses the last
screen/wait observation in that attachment. With no prior observation, the
batch requests a baseline and prints that extra `screen` under a generated
`yoloctl-baseline-N` ID. Explicit `since: 0` sends zero in either mode.
Use an integer-preserving JSON decoder for `since`, `revision`, `sequence`,
`last_non_focus` and `peer_revision`. They can exceed the exact range of a float64.

Replace the local screen on `full: true`. Apply a `full: false` delta to
the immediately preceding observation of that attachment and replace the
metadata. A metadata-only delta can omit both `lines` and `changed`. The
row coordinates in changed entries and the cursor are zero-based screen
coordinates. The first returned full row has index `start_row`. `holding`
indicates that synchronized output is being held. `input.sequence`,
`input.last_non_focus`, `input.peer_revision` and optional `input.last_peer`
report advisory input activity, including when no text changes. A packet
containing only complete terminal focus reports advances `input.sequence`
alone. When present, `input.last_non_focus` includes input from the observing
attachment and its peers. It is zero before the holder queues any real input.
The first screen retains the revision and source of the last real input. A packet
with other bytes, or an incomplete focus sequence, still counts as peer input
when it comes from another attachment.

A screen can include `cursor_suffix_style` with a uniform rendition from the
visible cursor through the last retained glyph on its row. Its `row`, `start`
and exclusive `end` are zero-based screen coordinates. `pending_wrap` reports
the cursor's wrap state. `style: {}` is the default rendition. An explicit color
is an `index:0` through `index:255` string or a lowercase `#rrggbb` string.
Replace this metadata with each screen, including a delta or final screen.
An absent field clears it. A rendition change alone can advance the revision.

A full observation keeps at most the last 200 screen rows and may also trim
text to 32 KiB. The text budget counts decoded UTF-8 bytes after trimming
trailing ASCII spaces, plus one byte per row. The producer can omit trailing
rows and trims a partial row at a UTF-8 boundary, up to three bytes short of
the available text budget. `truncated` covers both a top crop and byte
trimming. For example, a 201-row screen can have `start_row: 1` and all
200 remaining rows, or it can have an incomplete last returned row owing
to the byte cap. Treat truncated content as incomplete when matching text.
History selects up to 200 lines, oldest first, from up to 10,000 retained
lines. `offset` skips newer lines. `history.truncated` means older retained
lines precede the selection or the text budget trimmed it.

## Ending the stream

- A request rejection returns `error`, with the ID when available. The
  persistent attachment can continue after a rejected request. A finite
  batch stops dispatching at the first rejection.
- `input_uncertain` means input may have been partially delivered. A missing
  reply can also leave delivery unknown. Observe the session before deciding
  whether to send more input. Neither path automatically replays the action.
- `exit` has a final full screen and explicit `status`, including zero.
  `disconnected` has a final full screen and an error. Neither carries an
  action ID. Transport or output failure can end either stream with a valid
  prefix of records.
- `detached` is the frontend's detach record. For example, a finite run can
  return `ready` → `sent` → `detached` and still exit nonzero if the worker
  receipt fails. Keep the earlier `sent` result and handle the CLI failure
  separately.

## Examples

The [finite request](finite-requests.jsonl) and [finite stdout](finite-stdout.jsonl)
show an implicit wait baseline followed by EOF detach.

```sh
yoloctl box use coder batch --stdin < finite-requests.jsonl
```

The [persistent requests](persistent-requests.jsonl) and
[persistent stdout](persistent-stdout.jsonl) show a full screen, a wait
satisfied by peer activity alone, and explicit detach. Send each request
after reading its preceding response, starting with `ready`.

```sh
yoloctl box attach coder --box-use
```

[CLI behavior](../../../specs/cli.md) · [Implementation evidence](../../../digests/box-use.md)
