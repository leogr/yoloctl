# Chat quick replies

Verification: `7902b51f738497843021b1df3223424229044350` for the parser. Direct replies and outcome fences were re-read at `a5aee59742bfa7a3c3feb49f18c61194e5f94374` and accompanying changes. Earlier reply actions were re-read at `cbd356bff3994348af6b36b96c160a856aefba16` and accompanying changes. Choice colors were checked at `d6ae1fc96b750a1a35fc8feb9612ac88b5190141` and accompanying changes. The close mark was added on `e5e5f0bd5323fb846da35a1d492e2a5f0c7d91e8` and accompanying changes. Answered choices were checked at `6261e476b92c80c7e0adcefc968cb58925750dd5` and accompanying changes. Compound outcomes and a final question were checked at `e1a17226ff4f92ed9f763d15d89321e6ee78cc3d` and accompanying changes. Reference definitions in question contexts rechecked on staged tree `fbaf9f243b18fe1dbcb90347032f792b94f52e5a` with accompanying changes.

[FACT] A message whose last visible block is one closed top-level `choices`
fence (at most three spaces of indentation, outside list items and quotes) is
a quick-reply question. The fence's first nonblank line is the prompt; each
further nonblank line must be `- label`. Text before the fence, as the parser's
plain text holds it (CRLF included), is its context. A second unquoted `choices` fence,
any visible block after it (a rule counts; a hidden comment does not), an
unclosed one, or any other line inside it leaves the message ordinary Markdown.
Recognition uses the same parser and reference admissions as the view. It
caches the result (including absence) by message text and, for messages with
reference definitions, their current admissions in the message’s source channel. Text without the word
`choices` needs no parse. Quick-reply recognition applies to text-only messages.
A definition after the fence can be hidden when its reference acts;
a refused reference keeps its definition visible, so the fence is no longer
the last visible block. [1](#source-1) [2](#source-2) [5](#source-5) [15](#source-15)

[FACT] Each valid `choices:<type>` outcome can close its own earlier question.
Outcomes may precede the final question. Quoted examples stay code and
leave a final top-level question eligible. An outcome after the question leaves the question as ordinary
Markdown. See [closing a question](chat-your-call-closing.md).
[1](#source-1) [10](#source-10) [11](#source-11) [14](#source-14)

[FACT] The transcript shows the context, then the full prompt wrapped to
the text width. One chip per label and `Write a reply` follow the prompt.
Confirmed answers use the steel-blue primary
dialog style. `Write a reply` keeps the neutral surface. A wrapped label makes one full-width button spanning
its rows. The next button starts on a fresh row. Source view and copying keep the original Markdown, and Quote maps
a highlight in the context. The transcript, Your call detail and Quote all
resolve that context with the original message's definitions, including used
definitions after the question. [15](#source-15) The message actions bar keeps Reply, Copy,
Copy reference and Thread where applicable. When a message is selected,
Tab and the left/right arrow keys can focus its choices below the question.
A redraw keeps that choice bound to the question and label. Mouse and keyboard
activation use the button's cells after panels and popups are drawn. A repeated
size notification with unchanged dimensions preserves those cells. Holding
Enter sends a choice once. After a rejection, a fresh activation can retry it. A question awaiting its own echo shows inert chips. [2](#source-2)
[3](#source-3) [4](#source-4) [6](#source-6) [9](#source-9) [13](#source-13)

[FACT] The first known confirmed reply from the local account to the question
disables all its answer buttons. The matching label keeps the primary face.
A freeform answer with no matching label leaves all choices dim. Confirmation
comes from the local send receipt or an authenticated reply in live or replayed
history, including the other list of a history window or a matching fetched
reference preview. Within the
open chat, the answer stays known after display eviction and when returning
to its sending account and room. The buttons have no send target or keyboard
focus. `Write a reply` remains available.
[2](#source-2) [4](#source-4) [12](#source-12)

[FACT] An answer chip sends a literal threaded reply directly from the
transcript or Your call. The draft's text, reply target, cursor, undo and images
stay untouched on success, refusal or unresolved delivery. Connection,
membership and message limits still apply. Choices, Close and Dismiss use the
same image readiness check as Enter in the question's channel. They leave ready
images in the draft and can send while another channel has an uncertain image.
A second press on the same cell in a double-click cannot send another answer or
close a different request after the first receipt. [2](#source-2) [4](#source-4)
[6](#source-6) [8](#source-8)

[FACT] Write a reply opens an empty reply with the cursor in the composer.
An existing draft, image or different reply target is kept. While the reply
still targets the question, slash text stays literal, including through edits
that empty the draft. Changing or cancelling the reply ends that state. See
[Your call](chat-your-call.md) for the request list.
[2](#source-2) [4](#source-4) [6](#source-6)

[FACT] The controller-delivered `yolo-team` skill carries the format and an
example under **Every chat message** in `SKILL.md`. The tests read the
shipped question and closing examples and pass them to the chat parsers.
The chat feature installs AIRC's own skill. [7](#source-7) [11](#source-11)

## Sources

1. <a id="source-1"></a> [Recognition](../../internal/markdownview/choices.go#L27-L96) — `ParseChoices`, `ParseChoicesWithPolicy`, `Choices`.
2. <a id="source-2"></a> [Chat choices](../../internal/chatui/choices.go#L109) — `choiceRows`, `wrapButtons`, cached `messageChoicesFor`, `literalDraft`, `activateChoice`, `hasChoiceDraft`, `prepareReply`, `heldDraftKey`.
3. <a id="source-3"></a> [Rendering](../../internal/chatui/transcript.go#L142) — `messageBody` (context only), `transcript` (choice rows); `replyRow` and the cursor in view.go.
4. <a id="source-4"></a> [Keys and literal drafts](../../internal/chatui/model.go#L1388) — `key`, `escape`, `slashCommand`, `sendChoiceReply`, `draftSendBlock`, `delivery`; `refreshSuggest`/`acceptSuggestion` in suggest.go; `channelView.prepared`, `held`, `literalFor` and `choices` in channels.go; `quoteSource` and `insertQuote` in quote.go.
5. <a id="source-5"></a> [Recognition regressions](../../internal/markdownview/choices_test.go#L9) — `TestParseChoicesRecognizesOnlyTheFinalTopLevelBlock`.
6. <a id="source-6"></a> [Chat regressions](../../internal/chatui/choices_test.go#L1) — rendering and copy, immediate threaded sends, the message actions bar, typing and paste, literal `/part` through switches, a cancelled reply, conflicting and oversized choices, Quote in the context, the cache, pending then confirmed questions, narrow views.
7. <a id="source-7"></a> [Skill packaging](box-skills.md) — team skill and AIRC delivery.
8. <a id="source-8"></a> [Mouse gestures](../../internal/chatui/mouse.go#L15) — `sameAnswerClick`, `recordAnswerClick`, `mouseDown` and `mouseUp`; regressions in choice_review_test.go.

9. <a id="source-9"></a> [Visible buttons](../../internal/chatui/choices.go#L387-L436) — `recordPaintedActions`, `coverTranscriptActions`, `replyButtonDrawn`; `paintOverlayRow` in overlay.go; `TestQuickReplyParticipantsPanelUsesVisibleButtons` and `TestQuickReplySameSizeNotificationKeepsButtons` in choice_focus_test.go.
10. <a id="source-10"></a> [Close mark](../../internal/markdownview/choice_outcome.go#L1) — `ParseChoiceOutcomes`, `IsChoiceOutcomeFence`.
11. <a id="source-11"></a> [Close mark and skill tests](../../internal/markdownview/choice_outcome_test.go#L1) — the recognition table, ordinary code-block rendering, `TestTeamSkillCloseExampleIsAnOutcome` and `TestTeamSkillQuestionExampleParsesChoices`.
12. <a id="source-12"></a> [Answered choices](../../internal/chatui/choice_answered_test.go#L12) — rendered faces and cells, reply after an answer, live and replayed replies, leaving and returning to the sending account or room, jumps after eviction, both Your call layouts and exact reference previews.

13. <a id="source-13"></a> [Long question regressions](../../internal/chatui/choices_wrap_test.go#L28) — narrow and wide transcript prompts, wrapped actions, original Markdown copy and closed questions.
14. <a id="source-14"></a> [Quoted examples](../../internal/chatui/quote_markdown_test.go#L60) — real choice buttons and outcomes alongside quoted examples.

15. <a id="source-15"></a> [Definition regression tests](../../internal/chatui/choices_definition_test.go#L15) — admitted and refused references, local admission, Your call context, transcript click and response, full and partial Quote, and cross-channel picture admission; `ReferenceContext` in internal/markdownview/document.go (L87–131).
