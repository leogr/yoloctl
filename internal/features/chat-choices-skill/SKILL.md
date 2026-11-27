---
name: yolo-chat-choices
description: Ask a person in yoloctl chat a question with quick-reply choices. Use when a chat message to a human needs an answer from a short list of options.
---

# Quick-reply questions in yoloctl chat

yoloctl chat shows a question with clickable answers when a message ends
with a `choices` block. Choosing an answer prepares an editable reply to
your message; the person edits it if needed and sends it. The reply is a
normal threaded reply to your message, so read it as you read any reply.

Send it as one ordinary chat message, for example:

````markdown
@mira The arm64 nightly failed twice. Both logs are in the release thread.
```choices
Which build should I test?
- Signed build
- Nightly
```
````

- Start the message with `@name` of the one person who must answer. Context
  may follow on the same and the next lines.
- End the message with exactly one `choices` block. Its first line is the
  question; each further line is `- ` followed by one answer, shown as is.
  With no answer lines, the person gets only "Write a reply".
- Write nothing after the block, and use one block per message. Anything
  else shows as plain text.

Other Markdown viewers show the block as readable text, so the question
still makes sense outside yoloctl.
