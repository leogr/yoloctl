# Model and effort on resume

Verification: `ffd5153aed3db8e29d362837407e24bdfacb5f7e` and accompanying changes; profile adapters at `df91933d7` and accompanying changes; agy label carry on `37fa8447df51ccbea03fea6ce802418e42e3f30e`, Codex arguments on `c6e67053e4fd40a8987dc6be1c3f34bb4d6b1380` and agy effort omission on `8041c3aaccfb5b4fe3d36eab77b16f410effbfe1`, each with accompanying changes; launch-only Codex changes verified at `c449b6f58` and accompanying changes. Receipt digest and recapture diagnostics re-read at `3cf969c09` and accompanying changes.

[FACT] Claude's opt-in `resume_carry` appends the resumed conversation's
reported effort/model after box arguments (Claude takes the last). Only values
attributed to that conversation apply: effort `low|medium|high|xhigh|max`,
plain model ID (no whitespace or leading `-`). agy carries only the model,
in the opt-in `label` format, which also allows inner single spaces and
parentheses. The label stays one argument. Capture precedes the new observation.
Fresh assignments and foreign/unattributed reports carry nothing. Carried
flags follow earlier box flags. `--new-session` on
start/restart/attach seeds a fresh conversation with box arguments instead.
Without eligible values, box arguments apply for profiles that declare
`resume_carry`. [1](#source-1) [2](#source-2)

[FACT] agy's `resume_carry.model.omit_value_args` drops the box's separable
`--effort VALUE` or `--effort=VALUE` only when the tracked resume carries its
model. With `--` before the prompt, the carry goes before that delimiter and
the prompt stays intact. If removing an effort would disturb a value boundary,
the launcher keeps the box arguments and warns that it skipped the model carry.
Fresh, manual and no-carry launches retain the box's effort. The override warning considers only native arguments that remain before yoloctl adds the carried values. [2](#source-2)
[3](#source-3) [21](#source-21)

[FACT — attributed] A 2026-12-10 headless probe with agy 1.5.25 passed
`--model gemini-3.8-flash-medium --effort medium --model "Gemini 4 Neon (Medium)"`.
agy used the last `--model`, rejected the separate `--effort` for that
display label, and exited 1. [21](#source-21)

[FACT] A tracked resume with the Codex adapter can omit the box's `-m`/`--model`
so Codex can restore the saved settings even without a fresh observation.
If a model option follows another box argument and a bare word follows its
value, the launcher keeps the original arguments to preserve the value boundary.
Put the model option first or use `--` before the prompt to allow omission.
First starts, `--new-session` and manual launches keep the model option.
Explicit Codex model, provider or effort configuration can override saved settings.
[3](#source-3) [4](#source-4) [5](#source-5)

[FACT] A box can request `model` and `effort` for its next new managed
conversation. The Claude adapter, also in a copied profile, passes each supplied value as a
native option, including aliases such as `opus`. The logged-in Claude
configuration resolves aliases and provider routes. A raw model or effort
option takes precedence over both fields. The launcher reports the override
once and leaves the native arguments and prompt boundary intact. Resuming
a conversation uses its existing selection and ordinary resume carry.
Attaching to a running holder does not apply the new request. On manual Claude and agy launches, a native resume or continue option in the profile defaults or box arguments makes yoloctl skip both box settings.
[6](#source-6) [7](#source-7) [10](#source-10)

[FACT] Pi takes fresh model and effort requests on its command line.
An explicit provider is a separate argument. The holder keeps the bare
name when no provider was supplied. A manual session selector can open
a new or existing conversation, so inspect records the supplied selector
as the reason for omission without claiming a resume. A tracked resume
uses its recorded ID. An in-memory Pi session takes fresh settings.
[6](#source-6) [7](#source-7) [10](#source-10) [25](#source-25)

[FACT] Box inspect distinguishes the declared request, the options sent by
the running holder's launch or its fallback reason, and later agent reports.
A holder writes its existing stats-session digest into the launch marker
alongside the selection. Inspect shows that selection only when the stats
handshake confirms the build and returns the same digest. A native option such as `--model opus` is a selector.
The model reported by the agent can be a resolved ID.
[8](#source-8) [9](#source-9) [11](#source-11) [12](#source-12)

Model-request paths verified on `e8308768` and accompanying changes.

[FACT] Native inspect reports the version and bundled catalog availability
for the exact image used by a Codex container when a model request is
present. This is image evidence. The declared request, holder's launch and
reported runtime version remain separate. If the catalog is unavailable,
the request keeps native defaults. Inspect names building a composed image
before first allocation, or `yoloctl box reconcile BOX --space SPACE --rebuild`
for a retained box whose image lacks a usable catalog. The catalog groups
visible numeric GPT IDs by family using numeric version order and a stable
exact-ID tie-break. Every visible exact ID is selectable and retains its
advertised efforts. This table is captured with the image.
[13](#source-13) [14](#source-14) [15](#source-15)

Image registration paths verified on `e8308768` and accompanying changes.
Prompt composition verified at `df91933d7` and accompanying changes.

[FACT] A compatible Codex image links `/etc/codex/requirements.toml` to the
box's read-only `model-resolution` leaf after publication. The writer
combines the pinned image's original requirements, the selected
`models.new_thread` defaults and the private prompt in one TOML
document. It keeps existing image instructions before adding the installed
solo or team text once. With neither contribution it uses the original bytes.
Initial allocation uses the replacement image even with `--no-autoupdate`.
When the prepared reply omits image inputs for the prompt, the worker loads the
same image and platform registration. Native arguments, unavailable
families and unsupported effort choices affect the model contribution. If the profile defaults or box arguments select a Codex model, effort or profile, yoloctl leaves both box settings out of the new-thread defaults.
Resuming keeps the native thread settings. Inspect reports the projected
pair and installed version separately from the holder's launch receipt
and later agent reports. Model and effort saves change only the manifest.
The verified defaults may still show the preceding selection. Inspect
includes request-specific advice only for the same saved request and
native override. Once the runtime catalog is recaptured, the previous
update remedy disappears, including from earlier receipts with a
nonempty published version. After clearing a request, inspect still shows a verified
model or effort from the preceding publication. A managed launch refreshes
the projection after verifying the installed text and uses the selected installation catalog.
Package updates persist that catalog separately until launch.
[16](#source-16) [17](#source-17) [18](#source-18) [19](#source-19) [20](#source-20) [22](#source-22) [23](#source-23) [24](#source-24)

[FACT] OpenCode forwards an eligible model unchanged, including a bare
name. Effort needs nonempty provider and model components and one eligible
`build` or `plan` agent. The model flag and generated agent config pair
are recorded as submitted values. Manual session options and managed resume
omit both; explicit native model or variant options override both.
The inline selected agent may be singular, plural or use deprecated mode
settings. Profile ownership preempts both inputs, including when generating
the pair would hide the selected plural agent’s settings. A reported variant
can differ from the launch default. [26](#source-26)

## Sources

1. <a id="source-1"></a> [profile.go](../../internal/agentprofile/profile.go#L166-L228) — `SessionSpec`, `ResumeCarry`, `CarryArgs`; `validateSession`.
2. <a id="source-2"></a> [Resume carry](../../internal/agentsession/policy.go#L227-L319) — `ArgvWithCarry`, `Carried`, `CarryArgs`, `plainModelID`, `modelLabel`; `ObservedValue.Session` set in apply.go `applyLine`; `trackedLaunch.launch` (cmd/yoloctl/session_identity.go L364-L418); tests carry_test.go, statusline_identity_test.go and `TestResumeCarriesTheConversationsLastEffortAndModel`. Verified at `680ccdde26f2` and accompanying changes.
3. <a id="source-3"></a> [policy.go](../../internal/agentsession/policy.go#L141-L216) — `Argv`, `withoutValueArgs`.
4. <a id="source-4"></a> [codex.yaml](../../internal/agentprofile/builtin/codex.yaml#L88-L110) — the Codex block, `resume_omit_value_args`.
5. <a id="source-5"></a> [Codex 0.170 resume configuration](https://github.com/openai/codex/blob/rust-v0.170.0/codex-rs/tui/src/app/config_persistence.rs#L31-L55) — native restore and explicit overrides.
6. <a id="source-6"></a> [Native selection](../../cmd/yoloctl/session_model.go#L16-L104) — `selectManagedModel` uses the selection contract of the profile's adapter, with `nativeResume` (cmd/yoloctl/session_model.go L132-L166). Verified at `680ccdde26f2` and accompanying changes.
7. <a id="source-7"></a> [Untracked launch](../../cmd/yoloctl/session_client.go#L972-L997) — `resolveSessionArgvWithPiBinding`.
8. <a id="source-8"></a> [Holder check](../../internal/boxstate/boxstate.go#L672-L690) — `probeHolderMarker` and `acceptHolderStats`.
9. <a id="source-9"></a> [Inspect projection](../../cmd/yoloctl/agentbox_inspect.go#L188-L212) — `buildInspectModelResolution`, `inspectModelObservation`, `buildInspectReport` (cmd/yoloctl/agentbox_inspect.go L507-L537) and `LiveLaunch` (internal/agentsession/status.go L475-L495). Verified at `680ccdde26f2` and accompanying changes.
10. <a id="source-10"></a> [Tracked launch](../../cmd/yoloctl/session_identity.go#L295-L418) — selection after the saved target check and before environment wrapping.
11. <a id="source-11"></a> [Marker publication](../../internal/session/holder.go#L283-L290) — the holder stores the same stats-session digest that it reports through its socket.
12. <a id="source-12"></a> [Real holder test](../../internal/session/stats_test.go#L410) — `TestModelSelectionMatchesRealHolderStats` compares the published marker and socket response.
13. <a id="source-13"></a> [Image lookup for inspect](../../cmd/yoloctl/agentbox_inspect.go#L214-L260) — `inspectCodexImageModels`.
14. <a id="source-14"></a> [Codex table normalization](../../internal/modelcatalog/catalog.go#L44-L92) — `NormalizeCodex`.
15. <a id="source-15"></a> [Installed catalog registration](../../internal/modelcatalog/registry.go#L104-L198) — `Registry.Save` and `Registry.Load`.
16. <a id="source-16"></a> [Codex image requirements path](../../internal/features/codex.go#L19-L44) — `codexRequirementsDockerfile`.
17. <a id="source-17"></a> [Initial projection](../../internal/agentbox/codex_projection.go#L335-L368) — prepared selection and registry fallback.
18. <a id="source-18"></a> [Family resolution and model updater](../../internal/modelcatalog/codex_requirements.go#L15-L60) — ResolveCodexModel and ApplyCodexNewThread.
19. <a id="source-19"></a> [Codex managed new-thread defaults](https://github.com/openai/codex/blob/e238de1bcd1053af0d24da373a37391f5dd4df63/codex-rs/tui/src/managed_new_thread_defaults.rs#L6-L33) — native CLI overrides take precedence over the managed pair.
20. <a id="source-20"></a> [Prepared model inputs](../../internal/modelcatalog/registry.go#L45-L68) — restored and passed to the image worker by digest and platform.
21. <a id="source-21"></a> [agy.yaml](../../internal/agentprofile/builtin/agy.yaml#L54-L62) — model label and conditional `omit_value_args`; `TestAgyLearnsFromItsStatusLineAndResumesWithItsModel` and `TestAgyFailedResumeRetriesWithTheBoxArguments` in cmd/yoloctl/agy_session_test.go. The native flag result is from the team's 2026-12-10 headless `-p "/effort"` probe on agy 1.5.25.
22. <a id="source-22"></a> [Managed launch refresh](../../internal/agentbox/codex_projection.go#L469-L496) — `RefreshCodexTeam`.
23. <a id="source-23"></a> [Writer and composition](../../internal/agentbox/codex_projection.go#L756-L899) — `writeCodexProjection`, `codexModelOption`, `renderCodexProjection` and `composeCodexRequirements`, with `CodexModelOption` (internal/modelcatalog/codex_options.go L5-L34). Verified at `680ccdde26f2` and accompanying changes.
24. <a id="source-24"></a> [Launch rendering and catalog selection](../../internal/agentbox/codex_projection.go#L618-L715) — `RepublishCodexProjection`, `CodexProjectionReason`, `PublishCodexUpdate` and `RestoreCodexUpdate`.
25. <a id="source-25"></a> [Pi launch and manual selectors](../../cmd/yoloctl/session_model.go#L176-L265) — `piModelArguments`, `piSubcommand` and `piModelOptions`. Verified at `680ccdde26f2` and accompanying changes.
26. <a id="source-26"></a> [OpenCode model and variant pair](../../cmd/yoloctl/opencode_launch.go#L129-L244) — selection and config merge, with `readOpenCodeModelOptions` in session_model.go. Verified at `2f2f3c8c6` and accompanying changes.
