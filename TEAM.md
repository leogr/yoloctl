Team skill: yolo-team fcc9cede38e0 · adopted 2026-12-04

The coordinator also keeps a copy of that skill version in `.yolo-team/skill-snapshot/yolo-team/` (it is
outside commits like the rest of the folder) so it can compare a later version with it.

# yoloctl development team

The person can change these project defaults while the project is running.
The private board and progress files hold current assignments, actual box
names, channels and quota decisions.

## Default team preset

Use this roster as the default when setting up this team; a different team or
model assignment overrides it explicitly. It defines roles and intended model/
effort, not runtime proof or authority. Verify the current CLI's model support
and observe the launched session; never copy shared account settings to force
these choices. The box's model and effort arguments seed a new conversation.
A tracked Codex resume can omit the box's `-m`/`--model` so the saved
thread supplies both settings. Use `--` before a positional prompt in the
box arguments so the model option can be omitted. Claude carries reported
values and uses box defaults for missing ones. agy carries its reported model
label. Set or change the values with `/model` in the session, verify `box show`
after each restart or recreate, and use `--new-session` (`box start`, `restart` or
`attach`) for a clean start from the box args. Keep current membership and
quota in team tracking, not here.

Ask the user for box names; if none are supplied, use `model-role`, adding a
numeric suffix for multiple boxes with the same model and role. The bracketed
names below are role placeholders, not literal CLI arguments. Keep actual box
names in private team tracking; do not publish them in this skill or examples.

| Role | Box/member | Agent | Model | Effort |
|---|---|---|---|---|
| Coordinator | `<coordinator-box>` | claude | claude-opus-5-5 | medium |
| Architect | `<claude-architect-box>` | claude | claude-fable-5-2 | xhigh |
| Architect | `<codex-architect-box>` | codex | gpt-6.2-astra | xhigh |
| Dev | `<claude-dev-box-1>`, `<claude-dev-box-2>`, `<claude-dev-box-3>` | claude | claude-opus-5-5 | xhigh |
| Dev | `<codex-dev-box>` | codex | gpt-6.2-sol | xhigh |
| DevOps / QA | `<claude-devops-box>` | claude | claude-opus-5-5 | high |
| DevOps / QA | `<codex-devops-box>` | codex | gpt-6.2-sol | high |
| Researcher | `<researcher-box>` | agy | Gemini 4 Argon | medium |

The agy model is a display name; resolve its supported selector through the
installed harness before launching. These defaults select neither an account
nor an authentication method. "Another Opus" refers to box names, not to a
role: with boxes named by the `model-role` scheme, such as `opus-dev`, it means
another box like them, with their role and an Opus model. Read such a request
in its context; the box names usually decide its meaning. Extra capacity still
needs an assignment and the shared participant setup checks.

Infrastructure is separate: `<chat-server-box>` is the chat server;
`<privileged-dev-box>` is the agentless/accountless privileged QA executor.
Ask the user for those names too; without supplied names, use `chat-server`
and `privileged-dev`, respectively. Personal boxes and retired members are
not part of this default worker roster. Recheck membership rather than
reviving a retired box from an old example.


## Coordination practices

- For this project's chat boxes, declare `--unconfined-network` before first
  materialization, independently of operator authority. Dev and architect
  boxes also declare `fs.pty.allocate` so local PTY checks run. These
  defaults apply to the worker roster. Confined fixtures choose grants for
  their tests, and changes to existing boxes need separate authorization.
- Route user-facing choices to the agreed UX channel. The coordinator carries
  decisions and release instructions from the owner to the team.
- Before a new design, preserve the architect's handoff, wait for idle and
  verify any supported compaction completed. Before a new developer
  assignment, verify the requested fresh conversation and its one listener.
  Use the applicable recipe and preserve native account state.
- After an approved rebuild, recreate affected workers in turn after each
  has saved its handoff. Rejoin the agreed channels and verify one listener.
- Keep current quota thresholds and runtime slot limits in team tracking.
  The coordinator's current dispatch governs those limits.
- DevOps runs nested VM checks in the assigned privileged QA box. For a live
  attach or use check, use the command’s supported wait controls and inspect
  an interrupted result before retrying.
- When a confirmed AIRC receipt carries the result, the private turn can
  close with `←` unless the person needs a separate answer.
- Reply to a chat event only in chat; the private session stays empty or `←`
  unless the person writes there.
- Before asking or closing, reread chat.md for the `choices` and close syntax
  of the build the person runs.
- A dispatch is recorded with its receipt; the board shows Build only after
  the owner confirms. A `box use` send is followed by a screen check, never
  discarded.
- Check a fact on the exact target right before stating it, or mark it
  unverified. Quota comes only from `box show/list --json`.
- The former Claude auto memory (shared by the Claude boxes) is in
  `.yolo-team/MEMORY-TO-REVIEW.md`, outside git; every entry is To be reviewed
  (leogr, 2026-12-03).
- Archive rule: a Done row moves to ARCHIVED.md once its commit is pushed (leogr, 2026-12-01).
- Team process changes only with leogr's explicit approval (skill rule 8).
- Plans: one architect writes, the other challenges; devs build the accepted
  plan. Restored 2026-12-02 for tickets opened from then on; plans already
  written by devs before that finish as they are. A ticket in Plan names an architect as Owner;
  the coordinator checks it at every dispatch, and the architects do not review
  a plan written by a dev unless this note lists an exception.
- An exception to these roles (for example for capacity) needs leogr's approval
  first and is listed here with its end date; at that date the rule applies again.
  Exceptions: none.
