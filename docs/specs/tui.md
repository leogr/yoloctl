# TUI and host terminal boundaries

See [UI wording, colour and marks](../digests/ui-rules.md) for native view feedback,
focus and button faces.

[FACT] `opensLiveSurface` owns routing to tabs versus palette results. The
palette uses CLI subprocesses and completion, not an independent command API.
Its editor keeps one row by converting whitespace to spaces and dropping other
terminal controls; this normalization does not apply to live child input.
Ctrl+D quits the idle palette even with an unsubmitted draft, without running it.
Keyboard encoding, mouse forwarding and bracketed paste depend on child mode
and focus. Live tabs reserve the palette chord and an explicit copy shortcut
when local text is selected.
[1](#source-1)

[FACT] Lima launcher diagnostics are captured in the private host log
`<config-root>/logs/host.log`, including successful warnings. Native chat
and telemetry callbacks retain private stderr captures and return failure
context to the view. Empty/absent Lima homes are skipped before listing;
foreground application streams retain their explicit destinations.
The log is bounded (1 MiB plus one previous generation), and a failure to
write it never fails an operation that succeeded.
[42](#source-42)

[FACT] Palette commands echo without PWD. A fixed-width ASCII wave replaces the
left brand while busy; bold `space ▾` is the rightmost status item. Each TUI pins its default
independently of global `space use`. The chip or pane-prefix `s` opens a local
space dropdown; switching asks before closing all tabs and clearing drafts,
and with `layout_restore` the host TUI keeps each space's tabs and splits and
brings them back closed, each with its button, plus Reopen all. When the
space is confirmed stopped, Reopen all offers to start it once and opens
the panes after a successful start. With automatic `reopen_all`, chat
opens only when its room is ready and otherwise offers Reopen chat.
[65](#source-65) The same dropdown lists each space's named layouts: a window is
on one, saved by the same rules; the person calls them views, and the popup's
View row offers Assign name or Rename, and Delete, for the window's own view.
[83](#source-83)
A successful palette `space create SPACE` switches to SPACE at once when the
TUI's own space does not exist and no tab is open; otherwise it asks the same
way. Explicit command targets still win, and a busy palette command must finish
or be interrupted before switching. [44](#source-44)
[1](#source-1)

[FACT] The host TUI's idle no-tabs screen shows the first confirmed setup
step for its selected space or one random tip when setup is complete. A missing
selected space beside other spaces names the space menu; after following a
created space, the next visit offers `space use SPACE` once. A chat room
still on its old server box shows the `space upgrade` remedy with
`space upgrade SPACE` to fill. It keeps its generic hint during an outstanding or inconclusive read. Checks run
at startup and on returning to the screen without polling or starting VMs.
On the no-tabs screen, clicking a tip's command fills an empty palette input.
Dragging over the tip selects text and copies it subject to the host clipboard setting.
[56](#source-56)

[FACT] A tab can be split into panes, each hosting one palette subprocess
as a tab does, with a 20×5 minimum and no fixed count. The focused pane of the
current tab is the single source of keys, title, cursor and focus reports;
other panes show no cursor. An undivided tab renders exactly as before.
[32](#source-32) A typed live command that shows the same thing each time
brings its open view forward, after the current tab's empty pane; prefix `c`
opens a second copy. [68](#source-68) An attach request reuses an identical pane, else fills its
tab's empty pane, else opens a new tab. One session in
two panes shares one size: the latest resize wins and the other pane shows a
short or clipped frame until it resizes. Unfocused panes with a bell, exit or
request are marked. [33](#source-33) The pane prefix (`Ctrl+Q`, configurable)
is the second key reserved inside a child: after it, single keys split, move
focus, resize, zoom, swap and detach panes and switch, pick, open or detach
tabs. It opens a menu at the focused pane's top-left listing them; a key or a
click on a row acts, a refusal stays in its footer for at least 3 s, and the
prefix pressed twice reaches the child. The tab picker and the close
confirmation open at their pane the same way. [36](#source-36) [38](#source-38) A split opens an empty pane at once, which a live command,
an attach from its tab or a whole tab fills; prefix `j` and a dock drag of a
tab label move a tab's whole layout into the current tab, prefix `!` breaks a
pane out, all-or-nothing against the 20×5 minimum. [37](#source-37) Every pane of a divided or zoomed tab has
a bar below it: a band, orange with `▸` on the focused pane and blue on the
others, with the title, its mark and the break-out (`↑`, as prefix `!`), zoom
and detach buttons. A bar above
another pane is the horizontal border. Vertical borders are blue, orange
beside the focused pane; where one crosses a bar row it stays off the band,
as a half block leaning toward the focused bar or a `│`.
Every tab label ends in ✕, which detaches the tab. Closing the active tab
selects its right neighbour, or its left neighbour if it was last, and clears
the newly selected tab's attention indicators. Strip, bar and border presses
are chrome gestures: a tab activates on release, a button acts only on a release
over itself, and a border or separator-bar drag previews and resizes the
sessions once on release. [34](#source-34) With Ctrl or Alt held at the
press, a bar's title or band (a separator bar included) instead drags its
pane: the other pane under the pointer is tinted whole and the release swaps
the two, neighbours or not; their slots keep their sizes and focus follows the
dragged pane. A terminal that keeps both chords for itself leaves the pane
menu's swaps and prefix `{`/`}`. [37](#source-37) Closing ends a pane's local client: an established
holder-backed view keeps its session running and closes at once, read-only
views (`space view`, `follow`, followed logs, `audit`) and `chat` also close at
once, while any other live command asks first in a popup bound to the commands
it lists.
[35](#source-35)

[FACT] Framed dialogs use rounded steel-blue borders and a single header ✕.
Dialog buttons use raised backgrounds. The header control takes the dialog's
close or cancel path. Key hints use middle-dot separators, and the visible
close control replaces the repeated Escape hint. [77](#source-77)

[FACT] A palette `box attach BOX --exec ID` opens a passive viewport for a
running exec. The viewer’s window does not resize the exec PTY. The view
accepts input only with `--interactive` and has no managed re-attach action.
[89](#source-89)

[FACT] Enter, Ctrl+W and **Close** dismiss an ended tab or pane. Ended-pane
keyboard actions require a fresh press. Its reported repeats and release stay
consumed through the same key lifecycle. An ended `attach`/`box attach` view can re-attach in place. Pressing `r` or clicking
**Re-attach** runs the same attach again (without the one-shot `--agent-session` override) in the
same pane slot. Nothing re-attaches on its own. Lifecycle auto-attach panes
also offer ordinary `box attach` for their retained resolved target, including
after a remote error. This does not prove lifecycle success or replay its
command. Suppressed and noninteractive lifecycle commands are excluded.
[41](#source-41)

[FACT] Ended chat, space-view, followed log, `follow` file-view and interactive VM/box-shell panes
use **Reopen**/`r` in the same slot. Arbitrary remote commands, shell scripts,
editors and secret/input prompts are excluded. Implicit spaces are pinned in
the initial child argv and reused unchanged; changing palette context cannot
redirect a reopened view. Running space view keeps its own telemetry reconnect.
[41](#source-41)

[FACT] A disconnected but still-running chat offers Reopen in its footer:
click, or Shift+Tab to focus then `r`/Enter; Tab/Esc returns to the draft.
It uses the existing explicit stream callback, retains draft/reply/history and
uncertain deliveries, never resends or automatically takes over a nickname,
and disables duplicate activation while reconnecting. Literal editor text,
paste and overlays keep priority. A failure remains visible and permits
explicit retry; telemetry-only loss does not request IRC reconnect.
The view holds sends and channel actions until saved channel setup settles.
[46](#source-46) [18](#source-18)

[FACT] Chat, space view, VM follow and audit show an exact start command
when the selected VM adapter confirms the space stopped. They never start
the space as part of a read. Chat shows Disconnected immediately and checks
with backoff until a stop is confirmed or the link is replaced. It uses
explicit Reopen. The other views retain last-seen content and resume
through their normal read loops. [15](#source-15) [14](#source-14) [45](#source-45) [51](#source-51)

[FACT] Private attachment failures use the palette's wrapped result area,
deferred while a palette command runs. Background failures leave another live
tab's input focus intact. If a holder stream ends without an exit status,
the ended tab or pane explains the reason in its banner without posting a notice
or adding a notice `!` to the tab. Standalone attachment shows a failure notice.
[1](#source-1)

[FACT] `activity` opens in a tab unless help is requested; the same typed
line brings its open tab forward. Running operations appear first with
START times. Finished operations follow with END times. Each section is
newest first by its displayed time. [84](#source-84)

[FACT] `space view` opens in a tab unless help is requested. Only that tab
and native `chat` tabs may request new attach tabs through the private channel. Through it, the view can
ask for a `box attach NAME --space SPACE` tab with validated names; chat may
ask for two kinds of attach, each with its own guards: a participant's,
guarded by its room, member and box identities, or the exact running
session of a box outside the chat, guarded by the space's disk, the
declaration ID when there is one, and the launch generation and holder. The
channel carries no other command line, except one visible
▶ Run line from native chat or Follow, which the TUI parses and checks itself
[74](#source-74). Outside the TUI, either
view hands the terminal to `box attach` and resumes after detach. Eligible
lifecycle panes use the same framing only for retained-target metadata, never
an open-tab action. [41](#source-41) [64](#source-64)
[14](#source-14) [39](#source-39)

[FACT] Space view shows the system disk (boxes, images, build caches) beside
the data disk (accounts and box settings, kept across VM rebuilds). Both use
one rule, warn under min(4 GiB, 15%) free or from 85% used and critical under
min(2 GiB, 10%) or from 95%, shown in the band, the title's warning slot and one toast per worse
crossing. Unknown usage is never shown as a healthy gauge. The system disk
popup runs `space storage --json` on demand, showing completed measurements
with unavailable sizes explicitly unknown when a walk exhausts its budget. [28](#source-28)
The account-count chip opens `data disk & accounts`. Opening it measures the
data disk once and ranks each account and agent's native state, the
declarations and the remainder by allocated size; account readings never wait
for that report. [91](#source-91) There the current space's
account and agent readings can be compared with their reset times, credits
and observation times where reported. The `Usage` chip and `u` open a
dedicated comparison with the agents' own wording from the same inventory.
[67](#source-67)

[FACT] Space view's VM memory fill uses only its labeled
`MemTotal − MemAvailable`. Box and pool charges (`memory.current`, file cache
included) are a different measure and need not add up to it. Box cards add a
labeled working-set estimate, `current − inactive_file`, as a display
convention rather than non-reclaimable memory, and name the cap, pool or VM
scale of their bar. Memory comes only from a current sample; a stopped,
failed or stale reading shows its reason instead. [27](#source-27)

[FACT] Markdown tables wrap open without an arrow column when each column can
hold its longest unbreakable run (space, `- / _`, adjacent wide grapheme breaks).
Otherwise clipped rows start compact: ▸ expands, ▾ closes; follow
also offers `w` for all rows. Copy includes hidden reached cells; within-cell
partial drags stay partial. Explicit compact choices survive resize through the
wrapped layout; its rows have no collapse action. Expansion limits leave a visible notice.
A wider pane retains a tighter admitted table allocation when needed.
Labelled rows appear only when compact columns cannot fit;
a counted limit notice replaces an unexplainable rendering failure. Existing
source/copy/Quote behavior and rendering limits remain. [43](#source-43)

[FACT] Markdown parsing, layout, copy geometry and optional source maps live in
`internal/markdownview`; chat retains identities, previews, model state and
effects. Rendered mode uses Goldmark v2.2.0's CommonMark grammar, GFM strikethrough
and autolinks, and the shared table rule. Lazy continuation and table rows
follow the spec. The renderer retains the approved HTML and terminal limits,
numbering and layout rules, shows unused reference definitions literally, and
shades code spans and fenced blocks. Source
view stays literal. Every numbered CommonMark and GFM example is compared
through the shared renderer and Chat, with each variance recorded.
[43](#source-43) [53](#source-53) [93](#source-93)

[FACT] In chat and Markdown Follow a closed top-level one-line ```` ```yoloctl ````
fence is a command card. The same fence in a quote renders as code. A card
shows and copies the command as the palette of that window
would run it, with the space written in, and offers **Show** for a file view
it can open. In a host TUI, `box list`, `box exec` on an ordinary running
box, `box start`, `box stop` and `box restart` of an ordinary box, and the
named reads (`box logs`, `show`, `inspect`, `session`, `diff`) of the pane's
space, and `box attach` of a running ordinary box and `space view`, which open
their live view as the palette does, also offer **▶ Run**, bound to the disk and box the chip shows [79](#source-79);
the controller checks both before the first effect. A lifecycle card for a
declaration without an ID resolves the box by name. `box destroy`, `box
recreate`, `box cache clear`, `box exec` on a privileged box or the chat
server, a start or restart that launches a stopped privileged box, and the
chat server's start or restart, the host commands `space list`, `box list
--all-spaces`, `space stop` and `box cp` (whose popup names the resolved host
path), and any line naming another space of the window offer **⚠ Confirm**.
The popup opens beside the clicked chip, names the effects and focuses Cancel.
Run as me runs the command once with those effects and the target bound by the
card. The host checks a confirmed `space stop` against the target's locked
bootstrap and refuses a different disk before any VM call. Other command cards
offer Copy. [66](#source-66)
[74](#source-74) [75](#source-75) [80](#source-80)

[FACT] `follow PATH` titles its pane with the path relative to its main workdir
(absolute outside), without a `follow` prefix. The path is not repeated as a
header inside the view; content begins on its first row and the status footer
remains. It uses the shared renderer for a live file pane, with source
toggle, drag selection copied on release as in chat (plus explicit `y`) and the
chat view's link handling (described below). It checks once per second,
reading no content while the file rests, refreshes off the input loop, opens at the top and follows the end only after
sustained appends or `f`/End, and retains a stale display on read failure. Page keys browse the active plain window for
large files; the footer identifies omitted bytes. [45](#source-45) It draws admitted
`mermaid` fences as text diagrams (default-on `markdown.mermaid`), with a reason
row for any it does not draw. An `LR` flowchart that fits only top-down shows
`drawn top-down to fit` below the drawing. Follow publishes prose while diagrams render
and shows a pending fence's source by its five-second publish point. Chat
shows source while its eligible diagrams render on the host. A finished
drawing can replace the source within the 20 s render budget. Oversized
drawings have a **Pan** control and show their visible row and column range.
Focus **Pan** with Tab and Enter in Follow, or Alt+D in Chat. Use arrows,
wheel, Shift-wheel or drag to pan, and Esc to exit. Choose **Source** to
read the fence and **Text** to return to its drawing position. When an editor
replaces the file on save, Follow keeps the view of each diagram whose
source and order stay the same. [52](#source-52)
On a qualified terminal, **Image** opens an inline Mermaid tile with Pan and
zoom. **Text** restores the drawing and **Source** opens the fence.
[90](#source-90)

[FACT] The native chat component supplies multiline editing, bounded block and
inline Markdown display, source/code copy, a sorted Participants panel with
trusted identities, presence and topic notices, live mention and command
suggestions, `/help` and `/settings`, Ctrl+P for Participants, a shared `◈`
chat icon and a dashboard-style header, click-drag selection with copy on release
(a human-authorized exception, shared with the follow view, that still honors `seams.clipboard`),
a Quote action (Alt+Q or a footer chip) that puts the original Markdown of a
highlight inside one message into the draft as quoted lines and replies to it,
omitting marked format controls in a partial highlight and refusing a part
it cannot map, using original reference definitions when needed and adjusting
list indentation and visible list numbering while preserving highlighted
text and code rows
(a rendered table contributes selected cell text with
TAB between cells and one line per row), without the clipboard [30](#source-30),
renderer-matched Unicode widths for layout and hits (wcwidth until a supported
mode-2027 report; grapheme widths thereafter),
scroll paging in both directions through retained history (the positive
`chat.history_window_messages` setting defaults to 256 ordered messages
per list, with byte and line bounds still applied), per-channel views
with typed join/part/topic actions, one-line rendered reply/reference previews,
explicit connection-wide `/away [reason]` and `/back` with confirmed own status
(shown beside For me on the composer's top line; pending/unknown/offline remain distinct, with no typing auto-back or reconnect
replay; see [chat presence](../digests/chat-presence.md)),
observed listener presence for enrolled boxes and independent IRC availability [21](#source-21),
channel navigation with unjoined names dimmed, clickable accessible channel
names in rendered message prose, including a one-row strip at
narrow widths when the side panel is hidden [17](#source-17),
restoring the personal view's joined channels on reconnect, including confirmed edits whose saves are pending or failed [18](#source-18),
a composer status line that takes the byte counter’s place while a notice is shown [81](#source-81),
a side panel at the left of the messages (channels with their counts, Your call
and Pinned rows that open in the message area, Manage where available, then
participants; Ctrl+G moves the keyboard to it, and no channel menu remains) under a
top bar of space, channel, topic and state [17](#source-17),
shared message pins in the panel's Pinned row, grouped across readable channels
when AIRC supports all-channel reads, with the current group first and
highlighted. Opening a pin can deliberately visit its channel. The mark `⊡`
on pinned messages and Alt+T retain the operator's pin and unpin actions
[78](#source-78),
quick-reply questions (a `choices` fence that is the last visible block, drawn with the full prompt
wrapped above transcript chips, where an answer sends a literal reply without changing the composer, the local account's confirmed reply
disables the choices, and Write a reply opens the composer)
[62](#source-62),
a Your call view (`/waiting` or the panel's row, in the message area; a list and the selected request side by side from 100 columns of screen and 91 of message area), of questions that mention the local
account across joined channels' loaded history (with answers sent from the view,
the question's context rendered like the transcript, Write a reply opening
the question's composer, an answered question kept In resolution until a
`choices:<type>` outcome closes it, and Status not known while newer messages are not
loaded. A message can close several earlier questions independently and still end with a new question [63](#source-63) [69](#source-69)), and terminal
waits (also of agent boxes outside the room [70](#source-70)) whose Attach joins only the observed running session, with a read-only
screen and, by default, Act here for answering in place (`chat.terminal_peek`),
with wheel panning over the screen frame in preview and during Act here
[64](#source-64),
explicit human channel selection that requests JOIN when needed (with drafts
kept and catalog/server ACL admission), and private per-channel draft
restoration on reopen [76](#source-76), while background updates and
explicit part never automatically rejoin [18](#source-18),
a Manage channels dialog whose every confirmed step runs as the CLI command a
person could type, bound by that command's expect flags and resumed from fresh
facts after each step [82](#source-82),
live trusted-identity refresh from one desired controller catalog by default
(`chat --catalog-read=single`), with captured diagnostics
and acceptance-owned warning recovery [18](#source-18), receipt-aware
draft retention, a safe highlight/drag reset on a late width-method change
while preserving draft and reading position [40](#source-40),
visible breaks between held ranges after a history gap and replay ordered
by the server's completed batch [40](#source-40),
hover highlights consistent with space view, long pastes
collapsed into chips that still send their full text, and Ctrl+V images as
inline `[Image #n]` placeholders that keep the bytes captured at each paste.
Images send in draft order as AIRC artifacts without retry. When the room's
AIRC stages images, they are sent with the text as one message
whose `[Image #k]` markers place them [22](#source-22). Participants show agent
boxes' observed model and effort when available and current. The details card
adds the reported context window and report provenance [23](#source-23).
When the agent reports that a model is unavailable, Chat shows “model error”
and Details shows “Model not available”. ! means the reported model or effort
differs from the original request for this conversation. ≠ means it differs
from the current box settings. Both can appear together. A missing warning does
not confirm which model answered. After a stop, the time beside a report tells
you when the agent supplied it. A past request for input is no longer active.
yoloctl records model and effort together. It shows the selected level or, when
the agent uses its default, the level from the agent’s model list if known. If
a full report gives a model but no level is available, you see `default`. That
word alone says nothing about the effort used for a turn. After a change it can
take another report to show both. Activity and plan usage can still appear
separately. [23](#source-23)
A stopped box’s last report includes its date. Comparison marks can appear
alongside a wait. Failed or stale reads withdraw those marks. Terminal wait
actions require their own exact launch proof. Historical waits never become
actions. [23](#source-23)
The card's State row shows the agent's reported state, or the box's activity
when it reported none. A wait is tagged beside the name. A failure shows a
short label on the Participants card and the explanation in Details. An
unknown cause shows `stopped`. For Pi, a settled Anthropic Messages refusal
shows `refused` for the current holder [31](#source-31). Copy reference puts a message's shared `m:`
reference on the clipboard; a click on one, or on `msgid:` and the full ID,
goes to its message in its channel and highlights it, also when the message is
older than the ones shown: it is fetched from the joined channels' history and
shown in context in place of the latest ones until the reader returns. Esc goes
back to where the click was [61](#source-61); going back keeps a way forward,
offered by chips on the messages and before Jump to latest and by the
mouse's side buttons [85](#source-85). An `@N` number is
plain text [24](#source-24). A reference to a message
loaded in the same channel shows in its place as `↗ author: text…` (from another
open channel `↗ #channel · author: text…`). If the target is unloaded,
an exact AIRC lookup can supply just the preview. No message is added to the
transcript, and a failed lookup keeps the original link. A table cell draws a
shorter preview at the reference's original width when the token is whole. Previews are still copied and quoted as the reference, and the
hover names the author [24](#source-24). Mentions resolve by account: suggestions insert a
trusted account's saved nick once across its live aliases, and the divider's
For me toggle beside the channel (Alt+M), the Alt+F picker, `/filter` or a card
shows only the loaded messages any selected account sent or that mention one,
and loaded replies to such a shown message, without changing messages, drafts
or paging
[25](#source-25). Known failures the controller publishes appear as yoloctl's
Activity records. SYSTEM records that pass the chat
view's trust check, draw as one dim line each, a failed one with an `Activity`
chip whose audit command is one click for the displayed space, and an
`Activity` chip beside For me shows only them; any other SYSTEM record is a
plain dim row, and neither kind counts as unread or enters For me or Your
call. A routed SYSTEM event appears once in each affected tab and keeps one
shared message ID across tabs and history [86](#source-86)
[87](#source-87). A selected message's Thread action or `/thread` shows
its whole loaded reply tree from the top-most loaded ancestor, replacing and
replaced by those filters, and says when the thread may start above the loaded
history without fetching it [29](#source-29). Its transport and
host effects are injected; queued acceptance never confirms delivery, and an
uncertain send is not retried. `chat` connects this component to a confined
structured AIRC client through the controller; finite chat subcommands remain in
the palette. Native Chat and Follow search the space’s source roots and covered declared host workdirs for relative file links, offer a chooser for ties and accept literal `/workdir/` mirror paths. Follow also searches within its document root and pins the chosen file and root. Its chooser stays available through layout changes and live document updates, and checks the selected path afresh. A file opens in a bounded Follow tab or
reuses an identical live target. Standalone views give the TUI remedy. Host browser policy also applies
to chat and follow HTTP(S) links (including standalone): `ask` presents the
fixed URL for a second Ctrl+O, Esc cancels, and modal input leaves the draft
untouched. See [Markdown navigation](../digests/markdown-navigation.md) for the local file
admission and link action boundaries. Fixture tests establish component/adapter behavior, not final
host/VM integration. [15](#source-15) [58](#source-58) [59](#source-59) [16](#source-16) [57](#source-57) [17](#source-17) [18](#source-18) [19](#source-19) [20](#source-20) [39](#source-39) [40](#source-40)
[FACT] Catalog refresh and pre-JOIN reads use the same fixed mode. Ending the
chat connection cancels its reads. Background refresh triggers coalesce per
connection, while each JOIN reads its own catalog. If the driver refuses that
snapshot, JOIN uses the last catalog it accepted. The side panel says server
application was not checked; `--catalog-read=observed`
retains observed application diagnostics without automatic fallback. Catalogs
grant no action authority. [18](#source-18)

[FACT] Box title templates and agent icons are selected when the holder starts.
The holder initializes the template with an empty application title, so quiet
agents still identify their box; `{title}` alone opts out of initialization.
With `{agent-icon}` in the template, the holder removes a matching leading icon
before composition. The window title shows `yoloctl⇢SPACE · TAB` using the
TUI’s current space and active tab title. In `default` it shows `yoloctl · TAB`.
With no tab title it shows `yoloctl⇢SPACE` or `yoloctl` for `default`.
Standalone managed attachment, chat and space view use their resolved space
in the same format.
Nested yoloctl titles collapse to one wrapper, and the tab
strip removes one leading wrapper for display. [1](#source-1) The TUI colors
the active tab's leading icon. Inactive icons retain their tab's foreground
and underline. [8](#source-8)

[FACT] The first row of each yoloctl-owned tab view is explicit RGB black
across the full width in every theme, with dark-palette text: chat's top band,
space view's title row, their resize hints and chat's browser-prompt border.
Space view's operator warning and privileged-box count there are colored
text, not red pills; its cards and compact rows mark a declared or evidenced
privileged box with a warning pill. The active
tab above keeps the terminal's default background. [14](#source-14)
[17](#source-17) [26](#source-26)

[DERIVED] The row therefore continues the active tab exactly on a black
terminal. Other surfaces `opensLiveSurface` routes to tabs draw guest or
external applications (attach, exec, SSH, editors) or are streams and prompts
(logs, secret input); none has a yoloctl header, so none is recolored.
[1](#source-1) [14](#source-14) [26](#source-26)

[FACT] A pinned libghostty-vt WebAssembly core owns parsing, screens,
scrollback, replies and modes. Its Go adapter serializes access; normal builds
do not need Zig or CGO. Typed input and
query replies use a bounded queue so PTY backpressure cannot block the model;
rejection and transport failures are visible. Terminal resets
retain final output, and process completion cannot wait forever for a grandchild
to close the PTY. [2](#source-2)

[FACT] The host CLI and the VM's session holders keep the compiled core in an
on-disk cache under paths grants already refuse, trusting whoever can write it.
Confined boxes and operator clients compile in memory, as after any cache error;
a privileged box without the operator grant uses its own config root.
[60](#source-60)

[FACT] `seams.clipboard` defaults on and controls yoloctl copy-out and explicit
image reads. Host-terminal copy/paste remains independent; native clipboard
reads inside a box are unsupported. [3](#source-3) [13](#source-13)
`seams.images` (default on, read at TUI start) independently allows chat image
previews and linked pictures. `seams.downloads` independently controls
saving files up to 8 MiB from chat. It defaults to `ask`; `on` saves on a click and
`off` hides Save. Follow uses the channel only for images. [92](#source-92)
`seams.image_previews` (default 5) is how many a chat or Follow view shows at
once; below 1 is refused and points to `seams.images: false`. [47](#source-47) [71](#source-71)

[FACT] OSC 52 writes are validated at the outer host boundary; OSC 52 reads
are denied and writes excluded from replay. Managed views separately handle
explicit host Ctrl+V: a copied workdir PNG is reused after confined content/access
verification; other PNGs are transferred. Its guest path is pasted in input
order. Ctrl+V accepts single file references; terminal text paste remains literal,
even for PNG paths. This does not emulate an agent's native image-attachment
API. [3](#source-3) [13](#source-13)

[FACT] A confined browser helper at a stable box-local path requests HTTP(S)
URLs through the live holder. Its path survives holder restarts so background
agents can retain it; interrupted requests fail without retry.
One accepting managed view receives each request;
the host opens automatically by default. Explicit `ask` opens a rounded
prompt on the palette background and restores the previous view afterward;
`off` disables registration. Requests expire and are
never replayed or rerouted after disconnect. No host daemon or administrative
authority is added. Passthrough and ordinary exec remain outside both host
integrations. [13](#source-13)

[FACT] A page that asks for one reply on its own loopback port, as sign-ins
do, always asks. Receive first has the holder check from the VM that the
program which opened the page holds the port; only then does the window
listen on the host port and open the page. It relays the one matching
request after checking each box connection, and returns the program's
answer. Local redirects stay in the box. A request written without a final
answer has an unknown outcome. If the program answers but its page cannot
be read, the view reports delivery. The bridge sends each request once. A
waiting reply keeps its Cancel. [73](#source-73)

[DERIVED] A clipboard image failure must be investigated separately from key
encoding and copy-out. A guest application's clipboard reader cannot receive
host pixels solely because the terminal forwards Ctrl+V. Version-specific agent
clipboard mechanisms remain evidence about those versions, not stable yoloctl
extension APIs. [1](#source-1) [3](#source-3)

[FACT] The strict 35-scenario core corpus runs in ordinary tests, with five
write-fragmentation schedules per scenario. Keyboard tests cover negotiated
events and modifiers across host decoding and child encoding. Display frames
capture styled rows and cursor state together, honor synchronized output with
a bounded hold, and anchor history through new output/reflow. Cursor style and
requested focus reports reach the child/host boundary. Indexed colors inherit
the host theme; application overrides stay local. Live bells reach the host,
while replay neutralizes old bells. These boundaries have separate regression
coverage. [1](#source-1) [2](#source-2) [9](#source-9)
[5](#source-5)

[FACT] The same fidelity gate includes real host-reader/PTY cases for legacy
fallback and committed Unicode/IME text, plus focus ownership and cursor/cell
placement. Kitty text-only events preserve their payload. Graphical IME
composition and font-specific rendering are outside that automated evidence.
[12](#source-12)

[FACT] Mouse gestures keep their application/chrome owner through tab and size
changes. Native encoding covers cell-based protocols, including busy palette
commands and buttons through 11. Focused child Shift-capture preferences reach
the host, with gesture ownership and exit cleanup; forced host policy still
wins. Pixel reports require measured cells and acknowledged host support;
managed views scale positions to canonical geometry. Passthrough cannot provide
that geometry or scaling. Mouse-reporting applications own their selection.
Other tab content supports plain-drag native selection and explicit copy; palette
selection stays host-owned. Yoloctl local selection never copies on release. Applications retain their own
copy preferences. Host terminal name/version reaches new session launches so
agents can recognize terminal-specific preferences; existing processes keep
their launch environment.
[6](#source-6) [7](#source-7)

[FACT] A plain click on a running step in a pane's steps block expands that
step to as many of its kept lines as fit, and a second click collapses it.
Recent successful and skipped children can share the block with running steps
and have no clickable rows. Their final lines follow the parent's in scrollback.
Failed and uncertain children enter scrollback as they end.
The TUI passes the click's row over a private inherited channel, never as
input, and only when the pane's program owns no mouse mode or alternate
screen. Nothing is saved. [54](#source-54)

[FACT] Image placeholder cells (Kitty U+10EEEE) reach the display only inside
the chat previews registered for that pane's session; any other placeholder
in any pane or the palette console is shown as a space. A native chat pane's
explicit copy turns preview cells into their attachment chip. On a host
terminal that passes the image probe, each image of a chat message offers a
preview while the pane draws truecolor. Click an image chip or its Show button
to open the image, then click ✕ to close it. The Show image action steps
through the images. A posted file shows as a styled chip (type mark, name, size and kind; Show on
image chips) [62](#source-62). The TUI reads it through the
controller and fits it, aspect kept and never enlarged, within the message
text's width and the transcript's steady height; the pane places it under the
line holding its chip and does not underline it on hover. Elsewhere the chip stays. A reduced colour profile, disconnect or lost channel membership
collapses it. The TUI keeps up to 8 prepared previews (16 MiB) in memory and
re-shows one without another read; a chat pane's end or a capability change
empties that cache. Standalone `yoloctl chat` outside a TUI is its own image
host with the same probe, bounds, cache and placeholder filter.
[7](#source-7) [47](#source-47) [49](#source-49) [50](#source-50)

[FACT] A Markdown picture of a local file (a link with `!` before it) reads "▣ alt"
and, once its file is admitted as a link would be and the view can show
pictures, offers Show. In Follow and chat, Show reads the file afresh (at most
4 MiB, never from the cache) inside the view's navigation context and draws it
under its line; while it is shown the caption stays without Show, and a
table cell shows the caption alone. In chat it is one more preview of its
message, refitted and stepped through as posted images are. Standalone
`yoloctl follow` is its own image host as chat is. A web address stays a link.
[71](#source-71)

[FACT] **Copy Markdown image** on a confirmed image chip copies a
`yoloctl://artifact/…` reference through the clipboard policy. Chat's Show
reads a verified publication in a channel this connection has joined,
using exact message lookup if the publication left the display. Follow
shows the caption. [72](#source-72)

[FACT] Where the host uses fallback width, rows containing Follow content
keep their composed columns around eligible two-column emoji, including
the other side of a split. The display adjustment preserves the layout
used for pane hit testing and applies only to the outer TUI. [12](#source-12)

[DERIVED] Passing these tests cannot establish native terminal equivalence.
Claims must name the tested terminal versions/configurations and distinguish
core scenarios from selection, frame rendering, reflow, replay and real agent
interaction. [1](#source-1) [2](#source-2) [5](#source-5)

Start with input/routing for misdirected keys or clicks, VT evidence for display
or query failures, session evidence for detach/replay, and clipboard evidence
for image/copy-out behavior. The holder owns canonical terminal/query state;
managed frontends restore snapshots while compatibility views use bounded
transcripts. [4](#source-4) Retain focused regressions
when changing each layer.

[FACT] Managed sessions use bounded, exact-build/core snapshots restored quietly
into isolated replicas. Standalone attach defaults to the same renderer without
chrome; `--passthrough` is an explicit compatibility option. Private inherited
channels separate native state from command output. These modes share query
ownership and remain interactive. The CLI owns process signals; frontend
cancellation restores terminal settings and reporting modes before returning.
A view gives the terminal back only when every question to it is answered, so no
answer lands in the shell. [94](#source-94)
After attachment ends, the completed view uses its own dimensions for the exit
banner and subsequent local resizing.
[10](#source-10) [11](#source-11)

[FACT] Chat participant availability is each participant's own IRC state:
connected, or an explicit AWAY with its reason. Listener settings, agent
sessions, box activity and telemetry freshness never change it. The
`space.telemetry` read, shared with the space-view chat row, maps box
participants to boxes from the verified server's connection counts. Their
observed box activity makes the dot breathe without changing its color,
through the same `ActiveTone` helper space view's RUNNING dots use. Humans
get no box evidence. A connection never promises that an agent wakes.
[14](#source-14) [21](#source-21)

[FACT] The isolated attach smoke combines all three frontends with changing
output, resizes, an unread viewer, detach/rejoin and final status. Its guest audit
checks transport behavior; it does not measure graphical parity. [4](#source-4)

[FACT] New outer notices auto-open an unfocused dialog for about eight
seconds (dashboard: top-right, below the header like the space switch), then
hide while retained in history. The top-bar badge before the space switch
counts unread warnings, errors and uncertain results, plus browser replies
with a live Cancel control. Viewed entries remain reachable through neutral
`Notices` when the count reaches zero. Click it or use Ctrl+N in
the palette to open focused history. Focused arrows/Tab
select buttons (including Dismiss), Enter runs the selection, and `‹`/`›` page
notices. Esc/outside click closes without erasing history; an auto-popup click
focuses it. Popup opening/closing shares space-switch focus restoration. New
arrivals do not disturb a focused review. Palette Ctrl+Left/Right and
Alt+Left/Right close the popup and switch tabs. The palette legend shows
`⌃⌥←/→` on macOS and `^←/→` elsewhere. [1](#source-1) Focused notices consume
the other keys and paste. Unfocused input stays with the pane. The old prefix
notice routes are removed.
Dialogs retain repeated counts, captured fields, body scrolling, fixed controls
and exact tab ownership. Standalone has auto-popup/click/expiry without a bell
or reopen shortcut; final results remain independent. [55](#source-55)

[FACT] Host notices, pane refusals and exit notices share the log glyphs and
semantic theme roles. Direct-action feedback remains visible at every log
level; command logs keep their own filter. The console shows one command at a
time and resets transient terminal/input state before the next prompt. Its
history keeps every command, with a blank line between commands, under the
`scrollback_lines` line ring; Ctrl+R in the idle palette toggles it, newest
last, over any completion menu and keeping the draft. An editing key, Esc,
focus changes and a new command return to the last command. Editing the line
hides that output below it: the area shows the completion menu or nothing, and
an empty line shows the last command again. Output that appears under a draft
shows until the next edit that changes the text; a Backspace or Delete that
changes nothing and earlier completion answers cannot cover it. Closing the idle palette clears that shown output,
so reopening shows none; history keeps it.
No disk log or row replay is added. [48](#source-48)

[FACT] The read-only audit view uses shared severity glyphs/theme roles and
consecutive repeat-summary rows. Enter on a summary shows its first displayed
event's retained fields, labelled explicitly; timer delivery cannot redirect it
to the next alert. Filter changes fence stale loads and emissions. Health/loss
state remains visible even when event verbosity hides alerts. [51](#source-51)

[FACT] Human clock-only displays include the date for times outside today in
the displayed timezone. [88](#source-88)

## Sources

1. <a id="source-1"></a> [Routing, keys, mouse and paste evidence](../digests/tui-input.md).
2. <a id="source-2"></a> [VT and PTY lifecycle evidence](../digests/terminal-rendering.md).
3. <a id="source-3"></a> [Clipboard output and image-input evidence](../digests/clipboard.md).
4. <a id="source-4"></a> [Input replay and continuation](../digests/session-replay.md).
5. <a id="source-5"></a> [Display snapshots, history and focus](../digests/terminal-display.md).
6. <a id="source-6"></a> [Mouse delivery and selection boundaries](../digests/terminal-mouse.md).
7. <a id="source-7"></a> [Native selection and explicit copy](../digests/terminal-selection.md).
8. <a id="source-8"></a> [Session titles and icon configuration](../digests/sessions.md).
9. <a id="source-9"></a> [Host colors and live terminal bells](../digests/terminal-colors-bells.md).
10. <a id="source-10"></a> [Native terminal snapshots](../digests/terminal-snapshots.md).

11. <a id="source-11"></a> [Attachment frontends and private transport](../digests/session-views.md).
12. <a id="source-12"></a> [Compatibility evidence and limits](../digests/terminal-compatibility.md).
13. <a id="source-13"></a> [Explicit host image paste and browser requests](../digests/host-integrations.md).
14. <a id="source-14"></a> [Live space view and its tab requests](../digests/space-view.md).
15. <a id="source-15"></a> [Native chat component and validation boundaries](../digests/chat-ui.md).
16. <a id="source-16"></a> [Managed human stream](../digests/chat-stream.md).
17. <a id="source-17"></a> [Native chat input and message actions](../digests/chat-interaction.md).
18. <a id="source-18"></a> [Native chat channels and live identities](../digests/chat-channel-view.md).
19. <a id="source-19"></a> [Native chat hover and collapsed pastes](../digests/chat-hover-paste.md).
20. <a id="source-20"></a> [Native chat composer image drafts](../digests/chat-composer-images.md).
21. <a id="source-21"></a> [Shared chat presence and activity](../digests/chat-presence.md).
22. <a id="source-22"></a> [Text and images as one message](../digests/chat-staged-images.md).
23. <a id="source-23"></a> [Participant model and effort](../digests/chat-participant-runtime.md).
24. <a id="source-24"></a> [Chat message references](../digests/chat-references.md).
25. <a id="source-25"></a> [Chat message filter and mention identities](../digests/chat-filter.md).
26. <a id="source-26"></a> [Tab strip](../../internal/tui/tui.go#L2863-L2931) — `tabStrip`: the active tab drops the surface background.
27. <a id="source-27"></a> [Space view memory readings](../digests/space-view-memory.md).
28. <a id="source-28"></a> [VM disks in space view and `space storage`](../digests/space-view-disks.md).
29. <a id="source-29"></a> [Chat thread view](../digests/chat-thread-filter.md).
30. <a id="source-30"></a> [Native chat Quote](../digests/chat-quote.md).
31. <a id="source-31"></a> [Agent state and used-only context](../digests/agent-state.md).
32. <a id="source-32"></a> [TUI panes](../digests/tui-panes.md).
33. <a id="source-33"></a> [TUI pane requests](../digests/tui-pane-requests.md).
34. <a id="source-34"></a> [TUI pane chrome](../digests/tui-pane-chrome.md).
35. <a id="source-35"></a> [TUI close confirmation](../digests/tui-close-confirm.md).
36. <a id="source-36"></a> [TUI pane prefix](../digests/tui-pane-prefix.md).
37. <a id="source-37"></a> [TUI empty panes, tab moves and docking](../digests/tui-pane-moves.md).
38. <a id="source-38"></a> [TUI pane menu](../digests/tui-pane-menu.md).
39. <a id="source-39"></a> [Chat participants, settings and attachment](../digests/chat-participants.md).
40. <a id="source-40"></a> [Chat reading and selection](../digests/chat-reading.md).
41. <a id="source-41"></a> [TUI re-attach and view reopen](../digests/tui-reattach.md).

42. <a id="source-42"></a> [Host and Lima diagnostics](../digests/host-diagnostics.md).

43. <a id="source-43"></a> [Shared Markdown renderer](../digests/markdown-renderer.md).

44. <a id="source-44"></a> [Per-TUI space selection](../digests/tui-space-switch.md).

45. <a id="source-45"></a> [Live file view](../digests/follow-view.md).

46. <a id="source-46"></a> [Disconnected chat input and reopen](../digests/chat-interaction.md).

47. <a id="source-47"></a> [Chat image previews](../digests/chat-image-previews.md).

48. <a id="source-48"></a> [TUI log notices](../digests/tui-log-notices.md).

49. <a id="source-49"></a> [Chat image panes](../digests/chat-image-panes.md).

50. <a id="source-50"></a> [Chat image fetch](../digests/chat-image-fetch.md).

51. <a id="source-51"></a> [Audit output and following](../digests/audit-output.md).

52. <a id="source-52"></a> [Mermaid views](../digests/mermaid-views.md).

53. <a id="source-53"></a> [Markdown grammar and tolerant rules](../digests/markdown-tolerant.md).

54. <a id="source-54"></a> [Expanding a running step](../digests/step-expand.md).

55. <a id="source-55"></a> [Persistent TUI notices](../digests/tui-notice-toasts.md) — queue, tab ownership, input precedence and standalone behavior.

56. <a id="source-56"></a> [Welcome tips](../digests/tui-welcome.md).
57. <a id="source-57"></a> [Managed chat runtime](../digests/chat-runtime.md).
58. <a id="source-58"></a> [Native chat composer](../digests/chat-composer.md).
59. <a id="source-59"></a> [Native chat message display](../digests/chat-display.md).
60. <a id="source-60"></a> [Terminal core compile cache](../digests/terminal-core-cache.md).
61. <a id="source-61"></a> [Chat jumps to messages](../digests/chat-jumps.md).
62. <a id="source-62"></a> [Chat quick replies](../digests/chat-quick-replies.md).
63. <a id="source-63"></a> [Chat Your call view](../digests/chat-your-call.md).
64. <a id="source-64"></a> [Exact-session chat attachment](../digests/exact-session-attach.md).
65. <a id="source-65"></a> [TUI layout restore](../digests/tui-layout-restore.md).
66. <a id="source-66"></a> [Command cards](../digests/tui-command-chips.md).
67. <a id="source-67"></a> [Account plan comparison](../digests/space-account-plans.md).
68. <a id="source-68"></a> [TUI palette reuse](../digests/tui-palette-reuse.md).
69. <a id="source-69"></a> [Your call: closing a question](../digests/chat-your-call-closing.md).
70. <a id="source-70"></a> [Your call: boxes outside the chat](../digests/chat-your-call-outside.md).
71. <a id="source-71"></a> [Markdown pictures of local files](../digests/markdown-images.md).
72. <a id="source-72"></a> [Markdown references to posted images](../digests/markdown-posted-images.md).
73. <a id="source-73"></a> [Browser reply relay](../digests/browser-reply.md).
74. <a id="source-74"></a> [Run chips](../digests/tui-command-run.md).
75. <a id="source-75"></a> [Confirm chips](../digests/tui-command-confirm.md).
76. <a id="source-76"></a> [Chat remembered unsent drafts](../digests/chat-drafts.md).
77. <a id="source-77"></a> [Dialog frames and controls](../digests/tui-dialog-style.md).
78. <a id="source-78"></a> [Shared message pins](../digests/chat-pins.md).
79. <a id="source-79"></a> [Box lifecycle and read chips](../digests/tui-command-lifecycle.md).
80. <a id="source-80"></a> [Host commands and other spaces in command cards](../digests/tui-command-host.md).
81. <a id="source-81"></a> [Chat status line](../digests/chat-status-line.md).
82. <a id="source-82"></a> [Channel management in Chat](../digests/chat-channel-management.md).
83. <a id="source-83"></a> [TUI named layouts](../digests/tui-named-layouts.md).
84. <a id="source-84"></a> [Activity view](../digests/activity-view.md).
85. <a id="source-85"></a> [Chat back and forward](../digests/chat-back-forward.md).
86. <a id="source-86"></a> [Chat Activity lines](../digests/chat-activity-lines.md).
87. <a id="source-87"></a> [Chat SYSTEM records](../digests/chat-system-records.md).
88. <a id="source-88"></a> [Human display dates](../digests/human-display-dates.md).
89. <a id="source-89"></a> [Running exec attachment](../digests/exec-attach.md).
90. <a id="source-90"></a> [Mermaid graphics](../digests/mermaid-graphics.md).
91. <a id="source-91"></a> [Data disk usage](../digests/data-disk-usage.md).
92. <a id="source-92"></a> [Saving a file from chat](../digests/chat-downloads.md).

93. <a id="source-93"></a> [Markdown conformance](../digests/markdown-conformance.md).
94. <a id="source-94"></a> [Open questions to the terminal](../digests/terminal-answers.md).
