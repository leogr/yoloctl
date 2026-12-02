Screens recorded with `yoloctl box use … batch` by the team's usage checks
(Claude Code `/usage` opened and closed, Codex 0.164.0 `/status`), reduced to
the agents' own interface lines. Transcript lines are replaced by
`● transcript line HASH` (the same text gives the same placeholder in every
frame), and the account, directory, thread and session values by examples.
Rows, columns and cursor positions are unchanged.

`claude-usage-weekly-only.jsonl` captures Claude Code 2.1.332 after Escape
and with `/usage` open on 2026-11-30. Its panel contains the all-model
and model-specific weekly sections, with no session section.

`codex-status-clipped.jsonl` and `claude-usage-current.jsonl` use the idle
and result screens captured on 2026-12-02 at 80×24. Codex shows the status
body through Weekly limit, with the title and command above the viewport.
Claude shows Usage with all-model and Fable weekly sections. Transcript
and account details are replaced by examples. The tests supply each
recipe's own draft before Enter.
