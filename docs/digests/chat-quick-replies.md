# Chat quick replies

Verification: `7902b51f738497843021b1df3223424229044350` for the parser. Reply actions were re-read at `cbd356bff3994348af6b36b96c160a856aefba16` and accompanying changes.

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
label plus `Write a reply`. A long label wraps across rows of the same
button. Source view and copying keep the original Markdown, and Quote maps
a highlight in the context. The message actions bar keeps Reply, Copy,
Copy reference and Thread where applicable. When a message is selected,
Tab and the left/right arrow keys can focus its choices below the question.
A redraw keeps that choice bound to the question and label. Mouse and keyboard
activation use the button's cells after panels and popups are drawn. A repeated
size notification with unchanged dimensions preserves those cells. Holding
Enter sends a choice once, including when the send is rejected and its draft
is retained. A question awaiting its own echo shows inert chips. [2](#source-2)
[3](#source-3) [4](#source-4) [6](#source-6) [9](#source-9)

[FACT] An answer chip sends its label immediately as a reply to the question
in its channel. Write a reply opens an empty reply with the cursor in the
composer. An existing draft, image or different reply target is kept.
A blocked send reports the reason and leaves the draft alone. If a choice
meets an existing draft, Enter is held until the person returns to that
draft by editing it, clicking in the editor, or pressing Esc. The footer
describes the hold. A label over the draft limit reports the limit and
leaves the composer alone. [2](#source-2) [3](#source-3) [4](#source-4) [6](#source-6)

[FACT] A quick reply stays literal while it still replies to its question,
including through edits that empty the draft. Slash text stays a message.
Cancelling the reply or choosing another target ends that state. Reply on the
same question keeps it. Sends use ordinary threaded delivery and retention on
rejection or uncertainty. A second press at the same cell in a double-click
cannot send another answer after a fast echo. See [Your call](chat-your-call.md)
for the request list. [2](#source-2) [4](#source-4) [6](#source-6) [8](#source-8)

[FACT] `yolo.chat.skill` also installs yoloctl's `yolo-chat-choices` skill
with the format and an example, written on every build after the AIRC release
step and linked beside AIRC's skill for Codex, Claude and shared discovery. An
existing box gets it with its next image, after `box recreate`. [7](#source-7)

## Sources

1. <a id="source-1"></a> [Recognition](../../internal/markdownview/choices.go#L26) — `ParseChoices`, `Choices`.
2. <a id="source-2"></a> [Chat choices](../../internal/chatui/choices.go#L1) — `messageChoices` (cached), `literalDraft`, `choiceRows`, `activateChoice`, `hasChoiceDraft`, `prepareReply`, `heldDraftKey`.
3. <a id="source-3"></a> [Rendering](../../internal/chatui/transcript.go#L135) — `body` (context only), `transcript` (choice rows); `replyRow` and the cursor in view.go.
4. <a id="source-4"></a> [Keys and literal drafts](../../internal/chatui/model.go#L1082) — `key`, `escape`, `slashCommand`, `delivery`; `refreshSuggest`/`acceptSuggestion` in suggest.go; `channelView.prepared`, `held`, `literalFor` and `choices` in channels.go; `quoteSource` and `insertQuote` in quote.go.
5. <a id="source-5"></a> [Recognition regressions](../../internal/markdownview/choices_test.go#L9) — `TestParseChoicesRecognizesOnlyTheFinalTopLevelBlock`.
6. <a id="source-6"></a> [Chat regressions](../../internal/chatui/choices_test.go#L1) — rendering and copy, immediate threaded sends, the message actions bar, typing and paste, literal `/part` through switches, a cancelled reply, conflicting and oversized choices, Quote in the context, the cache, pending then confirmed questions, narrow views.
7. <a id="source-7"></a> [Skill packaging](../../internal/features/airc.go#L19) — `chatChoicesSkill`, `chatChoicesInstall`; chat-choices-skill/SKILL.md; `TestChatChoicesSkillShipsOutsideTheAIRCGuard`.
8. <a id="source-8"></a> [Mouse gestures](../../internal/chatui/mouse.go#L14) — `sameAnswerClick`, `recordAnswerClick`, `mouseDown` and `mouseUp`; regressions in choice_review_test.go.

9. <a id="source-9"></a> [Visible buttons](../../internal/chatui/choices.go#L233) — `recordReplyButtons`, `coverReplyButtons`, `replyButtonDrawn`; `paintOverlayRow` in overlay.go; `TestQuickReplyParticipantsPanelUsesVisibleButtons` and `TestQuickReplySameSizeNotificationKeepsButtons` in choice_focus_test.go.
