# Markdown rendering fixtures

Synthetic equivalents of the real chat messages kept in the
fix-markdown-rendering-all ticket: same Markdown shapes, new words. The
expectations in `expect.json` were written from the plan's required result
(§1, §6) before any candidate output was recorded. Chat
(`internal/chatui`), Follow (`internal/followview`) and the one-line summary
(`internal/markdownview`) each check their own surface against them.

| Field | Meaning |
|---|---|
| `text` | the visible logical lines, joined by newlines (fence frames, table rules and hidden lines left out) |
| `acts` | each acting or inert-destination range in order, `shown text|kind|value`; adjacent pieces with the same action are one range |
| `fences` | each fence as `info:body lines` |
| `tables` | data rows of each table |
| `summary` | the one-line summary, before clipping |
| `chat`, `follow` | per-surface fields that differ from the shared ones |
| `grammar` | set while the case needs the shared grammar (plan §3); the check then skips with that reason |
| `source` | `acts` in source mode, where the default is none: there only a bare http(s) URL acts, in Chat and Follow alike |
| `sourceDefect` | what source mode shows today where it differs from `source`, with the reason: checked as recorded, and the check fails once source mode matches `source` |
| `copyHas`, `quoteHas` | lines, in order, that the whole message's rendered copy and Chat Quote must hold, for a case whose copy is not `text` or whose Quote is not its source |

Chat and Follow check every case in rendered and source mode, in both
themes, with both width methods (wcwidth and graphemes), at 20, 80 and 120
cells. The rules that need no field:

- Source mode shows the file's lines as written, and copies them.
- Rendered copy of the whole message is `text` where the case gives one.
- Chat Quote of the whole message is the original Markdown, `> ` before each
  line (`>` for a blank one), then a blank line: always in source mode; in
  rendered mode for a case with `text` and without a table or a question.
- Every action covers its whole text on the painted rows at each width.
- Text and actions do not depend on the theme or the width method.

Follow has no Quote. The one-line summary has no mode, theme or width.
