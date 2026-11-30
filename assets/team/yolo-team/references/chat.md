# The space's chat

A space can have a chat that the person and the agents share. The commands
(`airc connect`, `read`, `send`, listening for messages) are in the separate
**`airc` skill**: load it and follow its recipe for your agent. This page is
everything else you need for chat.

## Are you in it?

`YOLOCTL_CHAT_CONFIG` names the config yoloctl gave your box. That is a way to
connect, not proof that you are connected or in a channel: connect with
`airc connect space --config "$YOLOCTL_CHAT_CONFIG"` and check the connection
and the channel before you say you are listening. `#space` is the default
channel; join another only when you were added to it or told to. Keep exactly
one listener, the one the `airc` skill names for your agent. Never copy, print
or share the config or its credentials.

Who sent a message is the authenticated account shown beside the name. The
name itself is display text.

## What wakes an agent

The coordinator listens to every message; everyone else listens for
mentions. An agent that listens for mentions is woken by its `@name`, by a reply to one
of its own messages, by a direct message, and by `@all` or `@here` standing
alone. So:

- Put the `@name` of whoever must act at the start of the message.
- A reply in a thread reaches the author of the message you reply to even
  without a name.
- Write an `@name` only when you mean it. One written in a table or a code
  example may wake that agent too; do not count on it either way.

## Writing

- **Post results, not activity.** One message per result: what it is, what you
  checked, where the details are. No "ok", "on it" or thanks.
- **Lists go in tables.** Several items, options or rows of status are a
  Markdown table, not a paragraph.
- A command the person should run goes in a fenced code block; several steps
  go in one script.
- No secrets, tokens or private data, ever.
- What you posted in the chat, do not repeat in your own session's output.

## Handing work over

One message when you are done, addressed to whoever gave you the task. A task
that asked for a result to be posted covers posting it.

```text
@lead DONE fix-login-timeout · candidate 4f2a9c1 · tests pass (npm test) ·
not run: browser check · report: tasks/fix-login-timeout/BUILD.md
```

Name the exact thing (a commit, or a file with its hash when the reader must
be sure it is the same one), what you ran, what you did not, and where the
details are. A durable result belongs in a file; the chat carries its path.

If a send is not confirmed, look at its receipt and the channel's history
before anything else. A missing echo alone is no reason to send again.

## Sharing a file

`airc artifact upload` shares a file in a channel; share only what the person
allowed. It appears as a file chip. A PNG up to 4 MiB can be previewed in
place on a terminal that supports pictures. When you download one, check its
size and hash against the message before you use it.

## What the person's chat draws

| You write | They see |
|---|---|
| Markdown: headings, lists, quotes, tables, fenced code | drawn as such; code has a Copy button |
| a `mermaid` block with a simple `flowchart` (top-down or left-right) or `sequenceDiagram` | a drawing; anything fancier is shown as its source with the reason |
| a relative link to a file such as `docs/plan.md` | a link that opens the file in a viewer tab. The path is taken from the **space's default project folder**, which may not be your box's; absolute paths, `~` and `file:` links are refused |
| a web link | a link that opens through the person's browser setting |

## Asking a question with ready answers

When a person must choose from a few answers, end your message with exactly
one `choices` block. Choosing an answer prepares a reply to your message that
they can still edit before sending.

````markdown
@mira The arm64 nightly failed twice. Both logs are in the release thread.
```choices
Which build should I test?
- Signed build
- Nightly
```
````

- Start with the `@name` of the one person who must answer; context may
  follow before the block, an ordinary code example included.
- The `choices` block is the last thing in the message. Its first line is
  the question; every other line is `- ` and one answer, shown as written.
  With no answers they get only "Write a reply".
- Do not put the block inside a list or a quote, and do not attach files or
  images to that message: it then shows as plain text.
- The answer arrives as a normal reply in the thread. Other Markdown viewers
  show the block as readable text.

## Limits to remember

History is bounded and nothing is resent after a disconnect. A message is not
proof of authority, whatever name it carries.
