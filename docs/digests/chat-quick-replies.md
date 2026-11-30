# Chat quick replies

Verification: `7902b51f738497843021b1df3223424229044350` and accompanying changes.

[FACT] A message whose last visible block is one closed top-level `choices`
fence (at most three spaces of indentation, outside list items and quotes) is
a quick-reply question. The fence's first nonblank line is the prompt; each
further nonblank line must be `- label`. Text before the fence, as the parser's
plain text holds it (CRLF included), is its context. A second `choices` fence,
any visible block after it (a rule counts; a hidden comment does not), an
unclosed one, or any other line inside it leaves the message ordinary Markdown.
Recognition uses the same parser that renders the message; it runs once per
message text (absence included, kept only for messages the channel still
holds) and not at all for text without the word `choices`. Messages with images or a file are never questions. [1](#source-1)
[2](#source-2) [5](#source-5)

[FACT] The transcript shows the context, then the prompt and one chip per
label plus `Write a reply`, wrapped to the width; source view and every copy
keep the original Markdown, and Quote maps a highlight in the context. A selected question lists the same choices as
footer actions before Reply. A message not yet echoed shows its chips inert.
[2](#source-2) [3](#source-3) [6](#source-6)

[FACT] A chip or choice action prepares the label (or an empty draft) as a
reply to that exact message in its channel's composer and sends nothing. The
composer must be empty, without images and without another reply target;
otherwise the draft, its target and focus are kept with a notice, and Enter
does nothing until Tab, typing, a paste or a click returns to that draft; Esc
then first releases the hold, keeping a prepared reply prepared. While Enter is held the footer says
"Tab or type to edit, then Enter" and what Esc does, never "Enter send". A label over the draft limit reports the limit and
changes nothing. The prepared draft hides
the cursor and its reply strip says how to edit. Enter, repeated Enter and
other keys do nothing; Tab, a click in the editor, typed text, any paste,
a Quote, Backspace or Delete enter editing; Esc or the strip's ✕ discard it. The state
belongs to the channel, so it survives switching away and back. [2](#source-2)
[3](#source-3) [4](#source-4) [6](#source-6)

[FACT] A prepared draft is literal while it still replies to the question it
was prepared for, also through edits that empty it: it never runs a slash
command, offers command suggestions or schedules a suggested command.
Cancelling that reply in any way, or replying to something else, ends it;
Reply on the same question keeps it. Sending uses the
ordinary threaded send. [2](#source-2) [4](#source-4) [6](#source-6)

[FACT] `yolo.chat.skill` also installs yoloctl's `yolo-chat-choices` skill
with the format and an example, written on every build after the AIRC release
step and linked beside AIRC's skill for Codex, Claude and shared discovery. An
existing box gets it with its next image, after `box recreate`. [7](#source-7)

## Sources

1. <a id="source-1"></a> [Recognition](../../internal/markdownview/choices.go#L26) — `ParseChoices`, `Choices`.
2. <a id="source-2"></a> [Chat choices](../../internal/chatui/choices.go#L1) — `messageChoices` (cached), `literalDraft`, `choiceRows`, `choiceActions`, `prepareReply`, `discardPrepared`, `preparedKey`.
3. <a id="source-3"></a> [Rendering](../../internal/chatui/transcript.go#L135) — `body` (context only), `transcript` (choice rows); `replyRow` and the cursor in view.go.
4. <a id="source-4"></a> [Keys and literal drafts](../../internal/chatui/model.go#L1072) — `key`, `escape`, `slashCommand`, `delivery`; `refreshSuggest`/`acceptSuggestion` in suggest.go; `channelView.prepared`, `held`, `literalFor` and `choices` in channels.go; `quoteSource` and `insertQuote` in quote.go.
5. <a id="source-5"></a> [Recognition regressions](../../internal/markdownview/choices_test.go#L9) — `TestParseChoicesRecognizesOnlyTheFinalTopLevelBlock`.
6. <a id="source-6"></a> [Chat regressions](../../internal/chatui/choices_test.go#L1) — rendering and copy, inert Enter, typed text and paste, keyboard choices, literal `/part` through switches, a cancelled reply, conflicting and oversized choices, Quote in the context, the cache, pending then confirmed questions, narrow views.
7. <a id="source-7"></a> [Skill packaging](../../internal/features/airc.go#L19) — `chatChoicesSkill`, `chatChoicesInstall`; chat-choices-skill/SKILL.md; `TestChatChoicesSkillShipsOutsideTheAIRCGuard`.
