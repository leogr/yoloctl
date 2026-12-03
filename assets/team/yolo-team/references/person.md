# Working with the person

## Who you talk to

- **Alone with one person:** your own session; they read what you write there.
- **In a team:** the coordinator speaks to the person. Send the coordinator
  the fact, the question or the correction; answer the person directly only
  when they address you by name, or in an emergency.

## What they see of you, and what they do not

yoloctl can show the person which model you run, how full your context is and
whether you work, are idle, or wait for a permission, an answer or a dialog.
How much of that appears depends on your agent and on how fresh its last
report is. Do not build on it:

- A question written at the end of your answer usually shows you as **idle**,
  not as waiting. When their decision blocks you, address them by name (in
  chat) or ask plainly and say that you are blocked (alone).
- In chat, a question with ready answers
  ([chat.md](chat.md#asking-a-question-with-ready-answers)) is listed for them
  on its own; prefer it when a few answers cover the choice.
- A permission prompt or an open dialog of your own agent does show, and it
  takes whatever is typed to you: do not leave one open while you wait for
  work.
- Your session keeps running when nobody is looking at it, and more than one
  person or agent may be attached and typing. Text that arrives in your input
  is not always from the person.
- Every operation you ask the space's controller for (a box start, stop or
  exec, a channel change) is recorded with your box as the asker. The person
  watches them live in `yoloctl activity SPACE`: what was asked, on what, and
  how it ended, as far as the record proves. An operator box can open it too,
  but only in a terminal; your command shell has none. Report an outcome from
  your own command's result, not from what you expect the view to show.

## Asking for a decision

- Plain words, their terms, no internal names.
- Show the difference: a before/after, or one row per option with the same
  real case in each. Give your recommendation separately; the choice is
  theirs.
- One question at a time.
- A command for them goes in a fenced code block; several steps go in one
  script they can run as it is.

## Opening a web page for them

`open-url https://…` (also `xdg-open`; `$BROWSER` points to it unless the
project already set its own) asks the person's computer to open the page.

- Only `http` and `https`; no credentials in the address.
- Their setting decides: open, ask first, or never. One request at a time; it
  expires after two minutes and is never retried, so do not loop on it.
- It works only while a person has your session open in yoloctl's own view.
- Nothing carries the page's answer back into your box: a sign-in that ends
  on `http://localhost:…` in the box will not complete. Prefer a flow where
  the person pastes a code.

## Pictures and the clipboard

- When the person pastes a picture into your session you receive a file
  path: sometimes the file's own place in the project, sometimes a temporary
  copy. Use the path you were given; copy the file into the project if it
  must last.
- You cannot read their clipboard. A terminal program may place text **on**
  it when their setting allows.

## What you must leave to them

- Starting, stopping, recreating or changing boxes, accounts and the space,
  unless your box was given that authority (then: the `yolo-space-operator`
  skill). Accounts and the space itself always stay with them.
- Anything that publishes or cannot be undone, until they said yes to that
  thing. A yes for one case is not a yes for the next.
- Priorities. You recommend; they decide.
