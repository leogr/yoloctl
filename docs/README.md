# yoloctl knowledge base

Start with the relevant spec, then follow its numbered citations to a digest
or source. Code and tests establish current behavior; this KB records contracts,
implemented constraints and investigation boundaries. It contains no roadmap
or session history. Repository working rules are in [AGENTS.md](../AGENTS.md).

The root README.md describes the latest tagged release; change it only when preparing a release. Everything under docs/ describes the current main and changes with the code.

## Investigation map

| Question | Entry spec | Implementation evidence |
|---|---|---|
| How does a native box stop, and how does PID 1 retain a main exit code? | [Lifecycle](specs/lifecycle.md), [Confinement](specs/confinement.md) | [Native shutdown and main-exit observation](digests/openshell-main-exit.md) |
| Which OpenShell helper will a box use, and which readiness and signal records appear in its logs? | [Confinement](specs/confinement.md) | [Native readiness logging](digests/openshell-main-exit.md), [OpenShell compatibility](digests/openshell-compatibility.md) |
| How can I recover files from a running or stopped retained box without starting it? | [CLI](specs/cli.md), [Lifecycle](specs/lifecycle.md) | [Host box-file recovery](digests/box-files.md) |
| How can the host enable Falco on Lima/Firecracker, inspect health/dated events and export an interval? | [CLI](specs/cli.md), [Controller](specs/controller.md) | [VM-native auditing](digests/audit.md), [concise event output/mandatory fields and folded presentation](digests/audit-output.md), [metadata extraction](digests/audit-metadata.md), [rule paths/escape candidates/container recognition](digests/audit-rules.md), [selection framing and validator qualification](digests/audit-rule-validation.md), [native rule management](digests/audit-rule-management.md) |
| How is the pinned Mermaid WASI artifact regenerated and checked? | [TUI](specs/tui.md) | [Mermaid artifact](digests/mermaid-renderer.md) |
| How does the host run Mermaid diagrams (worker process, limits, failure reasons, cache)? | [TUI](specs/tui.md) | [Mermaid worker](digests/mermaid-worker.md) |
| Which Mermaid fences are drawn (admitted syntax, caps, refusal reasons, fidelity corpus)? | [TUI](specs/tui.md) | [Mermaid admission](digests/mermaid-admission.md) |
| How do follow and chat publish, fit and display Mermaid diagrams, including source fallback and Quote? | [TUI](specs/tui.md) | [Mermaid views](digests/mermaid-views.md) |
| How do I open, pan and zoom an inline Mermaid image? | [TUI](specs/tui.md) | [Mermaid graphics](digests/mermaid-graphics.md) |
| How are releases installed and verified, which home does each build use, how does install compare existing VMs, and how does it set up PATH and completion? | [Model](specs/model.md), [CLI](specs/cli.md) | [Build identity and installation](digests/installation.md), [install shell setup](digests/install-shell-setup.md); [installation guide](install.md) |
| How do guest tools and controller calls connect, where do commands execute, how are exec targets checked and input failures reported, and how are compatibility/recovery/operator authority enforced? | [Controller and storage diagram](specs/controller.md) | [Controller](digests/controller.md), [operator](digests/operator.md) |
| When does a crashed Firecracker controller restart, when does it stay failed, and how is that policy deployed? | [Controller](specs/controller.md), [Lifecycle](specs/lifecycle.md) | [Controller supervision](digests/controller-supervision.md) |
| How do CLI and TUI clocks show dates outside today? | [CLI](specs/cli.md), [TUI](specs/tui.md) | [Human display dates](digests/human-display-dates.md) |
| What did a space's operations do, who asked for them and how did each end, live? | [CLI](specs/cli.md), [Controller](specs/controller.md), [TUI](specs/tui.md) | [Activity view](digests/activity-view.md) |
| How does the controller close interrupted operations, observe current state and repair failed receipt storage? | [Controller](specs/controller.md) | [Interrupted-outcome recovery](digests/controller-recovery.md), [receipt recording](digests/controller-recording.md), [controller](digests/controller.md) |
| How can a person discover, watch or interact with a running exec? | [CLI](specs/cli.md), [Sessions](specs/sessions.md) | [Exec attachment](digests/exec-attach.md) |
| Why does an interrupted `box attach`/`box use` client not pause the space, and when may a session start after its client left? | [Controller](specs/controller.md), [Sessions](specs/sessions.md) | [Owned attach setup](digests/attach-setup.md) |
| Who owns declarations, identities and mounts, and which VM backends can a host recognize, configure or start? | [Model](specs/model.md) | [Declarations](digests/declarations.md), [VM adapters](digests/vm-adapters.md), [Firecracker host runtime](digests/firecracker-runtime.md), [Firecracker guest](digests/firecracker-guest.md), [VM images](digests/vm-images.md), [host shares](digests/vm-shares.md) |
| How do I select a disposable libkrun space on Linux or a Mac, verify its image and check whether my project needs shared file mappings? | [CLI](specs/cli.md), [Model](specs/model.md), [Lifecycle](specs/lifecycle.md) | [Linux libkrun trial](digests/libkrun.md), [explicit image manifest and replacement](digests/libkrun-image.md), [native box data](digests/box-data-mounts.md) |
| How do the Lima nested virtualization preference and Firecracker nested KVM affect boot notices and `space show`? | [CLI](specs/cli.md) | [Nested virtualization](digests/nested-virtualization.md) |
| Why are new space names capped at 16 characters, and how do new and legacy macOS Lima homes coexist? | [Model](specs/model.md), [CLI](specs/cli.md) | [Lima storage and space names](digests/lima-storage.md) |
| Where are credentials stored, how does one box request an additional secret, and what survives replacement? | [Accounts](specs/accounts.md) | [Native storage](digests/account-storage.md), [native account-storage route](digests/native-account-storage.md), [auth](digests/auth.md), [Claude profile storage](digests/claude-auth.md), [OpenCode](digests/opencode.md) |
| How do profile, Feature, box and account environment settings combine? | [Confinement](specs/confinement.md) | [Feature environment](digests/oci-features.md), [auth and required environment](digests/auth.md), [templates](digests/box-templates-roles.md) |
| How do I provide AWS credentials, install the AWS CLI and grant Bedrock egress? | [Accounts](specs/accounts.md), [CLI](specs/cli.md) | [AWS CLI and Bedrock setup](digests/bedrock.md) |
| When does a requested declaration change apply, require recreation or block, and how are runtime targets, legacy ports and VM image replacements managed? | [Lifecycle](specs/lifecycle.md) | [Reconcile, teardown and runtime targets](digests/lifecycle.md), [box stop and start results](digests/box-stop-start.md), [restart's completed native stop](digests/restart-retirement.md), [removal after an interrupted preparation](digests/interrupted-preparation.md), [removal of a box whose first start was cut](digests/abandoned-first-start.md), [removal of a long runtime history](digests/removal-history.md), [generation retirement](digests/generation-retirement.md), [namespace pin recovery](digests/namespace-pin-recovery.md), [expected run](digests/expected-run.md), [space archives](digests/space-archives.md), [VM image replacement](digests/vm-images.md), [cleanup after failed Firecracker creation](digests/firecracker-runtime.md) |
| What survives export/import, why can a native link be rejected, and how are host definitions reviewed? | [Lifecycle](specs/lifecycle.md) | [Space archives](digests/space-archives.md), [host-definition review](digests/space-host-definitions.md) |
| How are TUI, Space view, Chat and Follow dialogs drawn and dismissed? | [TUI](specs/tui.md) | [Dialog frames and controls](digests/tui-dialog-style.md) |
| How does Chat search shared folders, choose between matches and resolve a mirrored Markdown path? How do Follow and browser links open? | [TUI](specs/tui.md) | [Markdown navigation](digests/markdown-navigation.md) |
| How do I find, complete and follow a relative VM file across shared folders and declared workdirs, or an explicit host file? | [CLI](specs/cli.md), [TUI](specs/tui.md) | [Live file view](digests/follow-view.md) |
| How does a ```` ```yoloctl ```` fence in chat or Follow become a command card, which space does it name, and when can it show a file? | [TUI](specs/tui.md) | [Command cards](digests/tui-command-chips.md) |
| Which command cards can run on one click, and how is the click bound to the box it showed? | [TUI](specs/tui.md) | [Run chips](digests/tui-command-run.md) |
| Which box start, stop, restart, read, attach and space view lines run on one click, and how is each bound? | [TUI](specs/tui.md) | [Box lifecycle and read chips](digests/tui-command-lifecycle.md) |
| Which host commands and lines for another space ask first, and when does a confirmed space stop check the target disk? | [TUI](specs/tui.md) | [Host commands and other spaces](digests/tui-command-host.md) |
| Which command cards ask first, what does the popup bind, and when must the person decide again? | [TUI](specs/tui.md) | [Confirm chips](digests/tui-command-confirm.md) |
| How can the host prepare a box image before first start, and how do image jobs share work, report progress and publish? | [CLI](specs/cli.md), [Controller](specs/controller.md), [Lifecycle](specs/lifecycle.md) | [Image preparation](digests/image-preparation.md), [build progress](digests/image-progress.md) |
| How are unused images/cache collected, and why can cleanup or a low-disk build stop? | [Lifecycle](specs/lifecycle.md) | [Storage cleanup](digests/storage-gc.md), [disk reserve notices](digests/disk-reserve-warning.md), [per-box caches](digests/box-caches.md) |
| Why can a Firecracker VM pause while its guest disk still has space? | [Lifecycle](specs/lifecycle.md) | [Host backing storage](digests/host-storage.md) |
| Why can a box not be attached after a controller update, and how are its sessions restarted or recreated? | [Lifecycle](specs/lifecycle.md) | [Sessions after a controller update](digests/controller-update-sessions.md), [remedies for sessions of another build](digests/session-remedies.md) |
| How does a host upgrade a running or stopped space, validate older declarations, approve replacements and stop outdated runs? | [CLI](specs/cli.md), [Lifecycle](specs/lifecycle.md) | [Space upgrade](digests/space-upgrade.md) |
| How does Firecracker forward ports, and which images preserve TCP half-close replies? | [Model](specs/model.md) | [Port forwarding](digests/vm-ports.md) |
| How are VM memory and CPUs chosen, checked and applied to a stopped space? | [Model](specs/model.md), [CLI](specs/cli.md) | [VM resource settings](digests/resources.md), [automatic VM CPUs](digests/vm-cpus.md) |
| How big is a space's VM system disk, what does formatting it cost, and how does it grow? | [Model](specs/model.md), [CLI](specs/cli.md) | [VM system disk size](digests/vm-disk-size.md) |
| How big is the data disk, and how does it grow without risking accounts and declarations? | [Accounts](specs/accounts.md), [CLI](specs/cli.md) | [Data disk size and offline grow](digests/data-disk-grow.md) |
| Which image and provisioned dependencies does Lima use, and how is the container stack pinned/upgraded? | [Model](specs/model.md) | [Declarations and Lima provisioning](digests/declarations.md), [Lima stack and upgrades](digests/lima-stack.md) |
| Which CA roots and verifiers do VM registry clients, box images and AIRC use, and how do updates reach existing workloads? | [Lifecycle](specs/lifecycle.md), [model](specs/model.md) | [CA trust stores](digests/trust-stores.md) |
| How do boxes and builds share RAM, and where are OOM/peak counters shown? | [Model](specs/model.md) | [Workload memory](digests/workload-memory.md), [space view memory](digests/space-view-memory.md) |
| What grants access, installs tools, caches downloads, and selects update targets and the maintenance environment? | [Confinement](specs/confinement.md) | [Policy boundaries](digests/policy-images.md), [image composition](digests/image-composition.md), [agent maintenance](digests/agent-maintenance.md), [npm environment](digests/npm.md), [pip environment](digests/pip.md), [Go environment](digests/go.md), [Rust environment](digests/rust.md), [Antigravity launcher and adapter](digests/agy.md), [Gemini CLI removal](digests/gemini.md), [Pi adapter](digests/pi.md), [OpenCode and npm plugins](digests/opencode.md) |
| Which host wildcards can I use, and what lets `gh` download GitHub Actions logs and artifacts? | [Confinement](specs/confinement.md) | [Policy boundaries](digests/policy-images.md), [image composition](digests/image-composition.md) |
| What should I change in a copied OpenCode profile or my personal arguments before upgrading, and how do I sign in? | [CLI](specs/cli.md), [Accounts](specs/accounts.md) | [OpenCode 2 release notes and upgrade guide](releases/opencode-2.md), [OpenCode adapter](digests/opencode.md), [OpenCode conversation resume](digests/opencode-resume.md) |
| What changes for boxes in the OpenShell 0.1.6 upgrade, and which limits and known issues apply? | [Confinement](specs/confinement.md) | [OpenShell compatibility](digests/openshell-compatibility.md), [upgrade release notes](releases/openshell-0.1.6.md) |
| Why can cached DNS lead to `connect EACCES`, and how does OpenShell refresh the mapping, including the 0.1.6 `dns-mapping-refresh.patch` backport? | [Confinement](specs/confinement.md) | [Policy DNS](digests/policy-dns.md) |
| What does `box create --operator` enable, and who can operate other boxes? | [CLI](specs/cli.md), [confinement](specs/confinement.md) | [Operator preset and authority](digests/operator.md) |
| What does a privileged box (`privileged: true`) grant, how is its endpoint launched/verified, when does a marked main session stop it, and who may start or use it? | [Confinement](specs/confinement.md), [controller](specs/controller.md) | [Privileged development boxes](digests/privileged-boxes.md) |
| What does `box show` report about Landlock, and what does that prove? | [Confinement](specs/confinement.md) | [Landlock status](digests/landlock-status.md) |
| How do OCI Features, options, pinned artifacts and autocomplete work? | [Confinement](specs/confinement.md) | [OCI Features](digests/oci-features.md) |
| Which yoloctl skills and startup instructions does a box receive, and how do team reminders, tickets and adoption work? | [Confinement](specs/confinement.md), [Accounts](specs/accounts.md), [Sessions](specs/sessions.md) | [Box skills and startup prompt](digests/box-skills.md), [Team board tool](digests/team-board.md) |
| How do template variants, grants review and box roles work? | [CLI](specs/cli.md) | [Box templates and roles](digests/box-templates-roles.md) |
| Which box names and space/state/output contracts, including solo and team prompt views, are accepted? | [CLI](specs/cli.md) | [CLI and resolver](digests/cli-state.md), [missing box diagnostics](digests/missing-box.md) |
| How do live panes, native commands and logs report a stopped space? | [TUI](specs/tui.md), [CLI](specs/cli.md) | [Chat](digests/chat-ui.md), [space view](digests/space-view.md), [follow](digests/follow-view.md), [audit](digests/audit-output.md) |
| What does `space view` show, where do its live numbers and chat links come from, what does a click do, and how can I compare accounts in Usage? | [CLI](specs/cli.md), [TUI](specs/tui.md) | [Live space view](digests/space-view.md), [observed box activity](digests/box-activity.md), [account plan comparison](digests/space-account-plans.md) |
| What fills the VM's system disk, how are box caches counted, when does space view warn about either disk, and how does `space storage` report partial measurements? | [TUI](specs/tui.md), [Lifecycle](specs/lifecycle.md) | [VM disks](digests/space-view-disks.md), [per-box caches](digests/box-caches.md), [storage cleanup](digests/storage-gc.md) |
| How do I give a box a fixed-size tmpfs for builds, what memory does it use, and when is it emptied? | [Model](specs/model.md), [CLI](specs/cli.md), [Lifecycle](specs/lifecycle.md) | [Declarations](digests/declarations.md), [workload memory](digests/workload-memory.md), [lifecycle](digests/lifecycle.md), [policy boundaries](digests/policy-images.md) |
| How can a box or feature keep private files on the native data disk? | [Model](specs/model.md), [Lifecycle](specs/lifecycle.md) | [Per-box data mounts](digests/box-data-mounts.md) |
| How does a host folder get into a box, which symlinks are followed, and what does a refused start or copy say? | [Lifecycle](specs/lifecycle.md), [Confinement](specs/confinement.md) | [Mounting a box's host folders](digests/folder-mounts.md) |
| Which accounts and agents fill the data disk, how is a shared file counted, and what does `space storage --disk data` leave unknown? | [TUI](specs/tui.md), [Lifecycle](specs/lifecycle.md) | [Data disk usage](digests/data-disk-usage.md), [native data disk](digests/account-storage.md) |
| How do I reclaim a box's tool caches without discarding its other files? | [Lifecycle](specs/lifecycle.md) | [Cache remedies](digests/box-cache-remedy.md) |
| How much free disk space does an image build require, and how do I set the cap? | [Lifecycle](specs/lifecycle.md) | [Build admission reserve](digests/build-reserve.md) |
| What do space view's VM, pool and box memory numbers measure, what is the working-set estimate, and when is a reading current? | [TUI](specs/tui.md) | [Space view memory readings](digests/space-view-memory.md), [workload memory](digests/workload-memory.md) |
| How can the human use /away and /back, and how do participants show explicit IRC availability, registered listeners and box activity, and where does the space-view chat row come from? | [TUI](specs/tui.md) | [Managed chat presence](digests/chat-presence.md), [observed box activity](digests/box-activity.md) |
| How are host/guest builds matched, and what persists after detach or exit? | [Sessions](specs/sessions.md) | [Holder installation](digests/sessions.md), [canonical state and compatibility replay](digests/session-replay.md), [attachment frontends](digests/session-views.md), [native snapshot API](digests/terminal-snapshots.md) |
| When does a fresh launch apply the box model and effort, how do Pi and OpenCode handle native options, and how does a box choose a conversation after an interrupted start? | [CLI](specs/cli.md), [Sessions](specs/sessions.md) | [Agent conversation identity](digests/agent-conversations.md), [model and effort on resume](digests/resume-model-effort.md), [Antigravity model resolution](digests/agy-model-resolution.md), [tracked launches and settlement](digests/agent-launches.md), [Pi adapter](digests/pi.md) |
| How does a managed session become the box's main process (launcher, hand-over, start modes), and what happens to boxes created before it? | [Sessions](specs/sessions.md) | [Stop-box start modes](digests/stop-box.md) |
| Why is a box on the pre-native OpenShell runtime never started or restarted, and how is it stopped, refused and offered recreation? | [Lifecycle](specs/lifecycle.md), [Sessions](specs/sessions.md) | [Pre-native boxes](digests/pre-native-boxes.md) |
| Which conversation does a box resume after an in-app switch, a long session, when no saved file exists, or after a failed resume? | [Sessions](specs/sessions.md) | [Following agent conversation switches](digests/conversation-following.md), [saved conversation presence](digests/resume-file-presence.md) |
| How can agents observe and steer a session with finite `box use` requests or a persistent structured attachment? | [Sessions](specs/sessions.md), [CLI](specs/cli.md) | [Structured box-use frontend](digests/box-use.md), [v1 stream guide and schemas](api/box-use/v1/stream.md) |
| What can recipes do while an agent works, how do they recognize a composer hint, and how do I recover a stopped run? | [CLI](specs/cli.md) | [Recipes: format, catalog and check](digests/recipes.md), [recipe runs](digests/recipe-runs.md), [screen steps](digests/recipe-screens.md), [new-session](digests/recipe-new-session.md) |
| How do I declare and review lifecycle triggers? | [CLI](specs/cli.md) | [Lifecycle triggers](digests/lifecycle-triggers.md) |
| How do tracked and untracked agent boxes report selection, context and attention state, retain the last launch, and compare reported selection with saved or originating requests? | [Sessions](specs/sessions.md) | [Agent observation substrate](digests/agent-observation.md), [Claude status line and hook reporter](digests/claude-reporter.md), [Codex hook reporter](digests/codex-observation.md), [Codex refresh read](digests/codex-refresh-read.md), [Antigravity status line reporter](digests/agy-observation.md), [OpenCode conversation resume](digests/opencode-resume.md), [OpenCode foreground observation](digests/opencode-observation.md), [agent reports in conversation tracking](digests/agent-reports.md), [agent state and used-only context](digests/agent-state.md), [shared plan readings](digests/plan-sharing.md) |
| How is AIRC packaged and upgraded, and how do agents recover channels, receive chat deliveries and resolve file uploads? | [Model](specs/model.md), [Sessions](specs/sessions.md) | [AIRC packaging](digests/airc.md), [AIRC upstream contracts](digests/airc-upstream.md); [setup guide](airc.md) |
| How does managed chat reserve its endpoint, enroll a box in place and confine the human stream? | [Controller](specs/controller.md), [Model](specs/model.md) | [Native ownership and archives](digests/managed-chat.md), [runtime](digests/chat-runtime.md), [membership application](digests/chat-application.md), [human stream](digests/chat-stream.md), [VM chat service](digests/chat-service.md), [service restart](digests/chat-service-restart.md), [Lima chat profile](digests/lima-chat-service.md) |
| Which managed chat operations can a space operator perform, and how is the human server protected? | [Controller](specs/controller.md), [CLI](specs/cli.md) | [Operator chat administration](digests/operator-chat.md) |
| How do chat roles, stopped holders, nickname settings and identity-guarded attachment work? | [CLI](specs/cli.md), [Controller](specs/controller.md) | [Roles, settings and attachment](digests/chat-settings.md) |
| How do managed channel identities, per-agent access, reloads, stream refresh and channel lifecycle work? | [CLI](specs/cli.md), [Controller](specs/controller.md) | [Channel catalog and stream](digests/chat-channels.md), [Channel lifecycle](digests/chat-channel-lifecycle.md), [Active-channel deletion](digests/chat-channel-deletion.md) |
| How does Chat's Manage channels dialog add, archive, restore and purge channels and add, create or destroy boxes? | [TUI](specs/tui.md) | [Channel management in Chat](digests/chat-channel-management.md) |
| How is Markdown parsed, laid out and mapped for copy without a chat model? | [TUI](specs/tui.md) | [Shared Markdown renderer](digests/markdown-renderer.md) |
| Which grammar reads Markdown, how are blocks, tables and HTML displayed, and which deviations are approved? | [TUI](specs/tui.md) | [Markdown grammar and tolerant rules](digests/markdown-tolerant.md) |
| How is each CommonMark and GFM example compared with the shared renderer and Chat? | [TUI](specs/tui.md) | [Markdown conformance](digests/markdown-conformance.md) |
| How does native chat edit, match renderer widths, retain uncertain drafts and recover catalog refreshes? | [TUI](specs/tui.md) | [Chat UI component](digests/chat-ui.md), [composer](digests/chat-composer.md), [message display](digests/chat-display.md), [width methods](digests/chat-width.md) |
| How does each TUI keep its own space, switch it, and reopen saved tabs when the space is stopped? | [TUI](specs/tui.md), [CLI](specs/cli.md) | [Per-TUI space selection](digests/tui-space-switch.md), [layout restore](digests/tui-layout-restore.md), [named layouts](digests/tui-named-layouts.md) |
| How does the no-tabs screen choose a setup tip and fill its command? | [TUI](specs/tui.md) | [Welcome tips](digests/tui-welcome.md) |
| What wording, colours and marks do native views use for status and actions? | [TUI](specs/tui.md) | [UI rules](digests/ui-rules.md), [Persistent TUI notices](digests/tui-notice-toasts.md) |
| Where do view failures and notices appear, and how do I dismiss or browse notices? | [TUI](specs/tui.md) | [Attachment failures](digests/tui-input.md), [persistent TUI notices](digests/tui-notice-toasts.md), [shared notice rendering](digests/tui-log-notices.md) |
| How does a TUI tab split into panes, and which pane decides the cursor, title and keys? | [TUI](specs/tui.md) | [TUI panes](digests/tui-panes.md), [pane requests, attention and shared sessions](digests/tui-pane-requests.md), [pane chrome](digests/tui-pane-chrome.md), [pane prefix](digests/tui-pane-prefix.md), [pane menu](digests/tui-pane-menu.md), [empty panes, tab moves and docking](digests/tui-pane-moves.md), [close confirmation](digests/tui-close-confirm.md), [re-attach and view reopen](digests/tui-reattach.md), [palette reuse of open views](digests/tui-palette-reuse.md) |
| How does `chat export` read a room's retained history and write it as text, JSON lines or a ZIP with attachments? | [CLI](specs/cli.md) | [Chat export](digests/chat-export.md) |
| How are host clipboard PNGs published with bounded input and uncertain-result recovery? | [Controller](specs/controller.md) | [Chat image publication](digests/chat-images.md) |
| Which panes may display chat image preview cells, and what happens to other image placeholders in the TUI? | [TUI](specs/tui.md) | [Chat image previews](digests/chat-image-previews.md) |
| How does the host read a chat image artifact for a preview, and how is the guest reader bounded? | [TUI](specs/tui.md) | [Chat image fetch](digests/chat-image-fetch.md) |
| How does a chat pane ask for, draw and release an image preview? | [TUI](specs/tui.md) | [Chat image panes](digests/chat-image-panes.md) |
| How do Markdown pictures of local files and posted images show in Follow and chat? | [TUI](specs/tui.md) | [Local pictures](digests/markdown-images.md), [posted images](digests/markdown-posted-images.md) |
| How does a posted file show in chat, and which chips offer Show? | [TUI](specs/tui.md) | [Chat file chips](digests/chat-file-chips.md) |
| How do I save a posted file to this computer? | [TUI](specs/tui.md) | [Saving a file from chat](digests/chat-downloads.md) |
| How do chat selection, participants, quick replies, choice outcomes and other chat actions behave? | [TUI](specs/tui.md) | [Input and actions](digests/chat-interaction.md), [reading and selection](digests/chat-reading.md), [participants, settings and attachment](digests/chat-participants.md), [quick replies](digests/chat-quick-replies.md), [Your call](digests/chat-your-call.md), [closing a question](digests/chat-your-call-closing.md), [boxes outside the chat](digests/chat-your-call-outside.md), [exact-session attachment](digests/exact-session-attach.md), [remembered unsent drafts](digests/chat-drafts.md) |
| How does chat Quote turn a highlight into quoted original Markdown or table cell text, and when does it refuse? | [TUI](specs/tui.md) | [Chat Quote](digests/chat-quote.md) |
| How does the chat For me/participant filter choose messages and replies, and whom does an `@name` mean across live aliases? | [TUI](specs/tui.md) | [Message filter and mention identities](digests/chat-filter.md) |
| How does the chat Thread view pick a whole reply tree, and what happens when its start is not loaded? | [TUI](specs/tui.md) | [Chat thread view](digests/chat-thread-filter.md) |
| What selection, context, activity, historical samples and comparison reasons do chat participants show? | [TUI](specs/tui.md) | [Participant model and effort](digests/chat-participant-runtime.md), [agent state](digests/agent-state.md) |
| When does a tracked Codex resume arm the enrolled box's listener, how do I change its wake mode, and what happens to a pending batch? | [Sessions](specs/sessions.md), [Chat setup](airc.md) | [Codex resume listener](digests/codex-resume-listener.md) |
| How can optional AIRC delivery reach a busy Codex turn, and what prevents uncertain replay? | [Sessions](specs/sessions.md) | [AIRC packaging](digests/airc.md), [upstream delivery contracts](digests/airc-upstream.md) |
| How do I arm the current conversation’s chat listener, and which wake mode applies? | [Chat setup](airc.md), [Sessions](specs/sessions.md) | [Codex resume listener](digests/codex-resume-listener.md), [AIRC packaging](digests/airc.md), [recipe runs](digests/recipe-runs.md), [OpenCode chat delivery](digests/opencode-chat-delivery.md), [new-session](digests/recipe-new-session.md), [lifecycle triggers](digests/lifecycle-triggers.md) |
| When do box lifecycle and enrollment connect chat and start an agent without a viewer, and what does box copy say about chat? | [Chat setup](airc.md), [Lifecycle](specs/lifecycle.md) | [Team-mode membership](digests/team-chat-membership.md), [Chat connect at start and on copy](digests/chat-start-connect.md), [Agent conversations](digests/agent-conversations.md) |
| How do shared `m:` and `msgid:` references preview unloaded messages, and why is an `@N` number plain text? | [TUI](specs/tui.md) | [Chat message references](digests/chat-references.md) |
| What does a click on a message reference show when the message is older than the chat holds, and where does Esc return? | [TUI](specs/tui.md) | [Chat jumps to messages](digests/chat-jumps.md) |
| How do the chat's back and forward chips, keys and lists work after a jump? | [TUI](specs/tui.md) | [Chat back and forward](digests/chat-back-forward.md) |
| How does the chat draw yoloctl's Activity lines and other SYSTEM records, and filter them? | [TUI](specs/tui.md) | [Chat Activity lines](digests/chat-activity-lines.md) |
| Which failed operations reach Chat, and how does the human stream route and trust SYSTEM records? | [Controller](specs/controller.md), [TUI](specs/tui.md) | [Chat posts for failed Activity operations](digests/chat-activity-posts.md), [Chat SYSTEM records](digests/chat-system-records.md), [Managed chat runtime](digests/chat-runtime.md) |
| How are log lines rendered (levels, glyphs, colour, folding, steps), how do worker diagnostics and attachment warnings reach the host, and what do `--log-level`/`-q`/`--color` change? | [CLI](specs/cli.md) | [Log presentation](digests/log-presentation.md), [log steps](digests/log-steps.md), [place labels](digests/log-labels.md), [terminal detail wrapping](digests/log-wrapping.md), [TUI notices](digests/tui-log-notices.md), [CLI routing and outcomes](digests/cli-logging.md), [CLI output under the steps block](digests/cli-step-output.md) |
| How do I expand a running step, where is its full output, and in what order do finished steps print? | [TUI](specs/tui.md), [CLI](specs/cli.md) | [Expanding a running step](digests/step-expand.md), [log presentation](digests/log-presentation.md) |
| How does Chat list and open shared pins across readable channels, and who can change them? | [TUI](specs/tui.md) | [Shared message pins](digests/chat-pins.md) |
| How does chat restore joined channels and refresh desired identities without a runtime scan? | [TUI](specs/tui.md) | [Channels and live identities](digests/chat-channel-view.md) |
| Where do chat notices, progress and errors appear? | [TUI](specs/tui.md) | [Chat status line](digests/chat-status-line.md) |
| How do chat hover highlights and collapsed `[Pasted…]` chips work? | [TUI](specs/tui.md) | [Hover and pastes](digests/chat-hover-paste.md) |
| When does chat capture pasted images, and how does an inline `[Image #n]` draft send them? | [TUI](specs/tui.md) | [Composer image drafts](digests/chat-composer-images.md) |
| How does a draft with images become one message for people and agents? | [TUI](specs/tui.md) | [Text and images as one message](digests/chat-staged-images.md), [AIRC staged attachments](digests/airc-attachments.md) |
| Where do background logs live, how do they rotate, and how does `space logs` select a parser for Lima events and VM text? | [CLI](specs/cli.md) | [Background log storage](digests/background-logs.md), [stored log views](digests/log-views.md) |
| Which diagnostics reach the host log, which streams keep their bytes, and how does `space logs --host` select a space? | [TUI](specs/tui.md), [CLI](specs/cli.md) | [Host and Lima diagnostics](digests/host-diagnostics.md) |
| Why do input, display, titles, selection preferences, paste, console history or clipboard behave this way? | [TUI](specs/tui.md) | [Compatibility evidence](digests/terminal-compatibility.md), [input](digests/tui-input.md), [mouse](digests/terminal-mouse.md), [geometry and pixels](digests/terminal-geometry.md), [selection](digests/terminal-selection.md), [core and PTY](digests/terminal-rendering.md), [core compile cache](digests/terminal-core-cache.md), [display](digests/terminal-display.md), [colors and bells](digests/terminal-colors-bells.md), [open questions to the terminal](digests/terminal-answers.md), [titles](digests/sessions.md), [clipboard](digests/clipboard.md) |
| How do explicit image paste and guest browser requests reach the host? | [TUI](specs/tui.md) | [Host integrations](digests/host-integrations.md), [clipboard boundary](digests/clipboard.md) |
| How does a sign-in page's reply on a loopback port reach only the program in the box that opened it? | [TUI](specs/tui.md) | [Browser reply relay](digests/browser-reply.md) |

## Evidence conventions

- `[FACT]`: directly verified implementation, test contract or attributed source.
  A test's existence does not mean a live environment passed it.
- `[DERIVED]`: a conclusion with stated factual premises and citations.
- `[INFERENCE]`: uncertain interpretation, explicitly limited; never silently
  promoted to a contract.
- `[ASSUMPTION]`: unverified premise needing investigation, not implementation
  authority.

Digests contain verified facts; specs connect them and may state justified
deductions. Keep uncertain leads separate from contracts. Significant claims
have adjacent numbered links to a `Sources` entry. Local source entries identify
the file, symbol and relevant line span; external evidence identifies the exact
version when available. A reporter's claim is evidence of the report, not proof
of an unaudited implementation.

Each digest records a verification commit. It identifies the source baseline,
not a history narrative. For a change being committed with docs, use the parent
revision plus `and accompanying changes`; after an outside commit, use that
commit. Never try to embed a commit's own hash in itself. Re-read the current
symbol whenever it changes; line anchors alone do not prove a claim.

## Updating the KB

Immediately before a requested commit, review the intended diff, re-read affected
code/tests, update digest facts/citations, then dependent specs and this index.
Commit code and its documentation together. When a diff has no KB impact, state
that assessment without a token documentation edit. If a commit bypassed this
review, perform it promptly afterward as recovery. The complete working process
is in [AGENTS.md](../AGENTS.md#development-and-documentation-workflow).

Keep specs brief and digests focused, generally below 900 words including
sources. Split by investigation responsibility; avoid schema/help duplication
and one page per source file. Evidence flows spec → digest/code and digest →
code/test/upstream (or another digest), never back to a spec or index.

`make docs-check` validates local links/anchors, index coverage, numbered source
structure and evidence direction, and tests the checker. It joins `make check`.
It does not verify factual truth, upstream availability, or runtime behavior.
For runtime checks, use the [smoke guide](../scripts/smoke/README.md).
