// The v2 TUI's current picker and the server's actual primary-step event are
// independent evidence. Only the former is a current model selection.
const levels = new Set(["none", "off", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"]);
const codes = new Set(["provider.auth", "provider.rate-limit", "provider.timeout", "provider.quota", "provider.no-route", "provider.invalid-request", "provider.transport", "model_not_found", "modelNotFound"]);
const nativeID = /^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$/;
const clean = value => typeof value === "string" && value.length > 0 && value.length <= 128 && !/[#\x00-\x1f\x7f]/.test(value);
const validTime = n => Number.isSafeInteger(n) && n > 0 && n <= 253402300799999;

function modelPair(ref, defaultKind) {
  const id = ref?.modelID ?? ref?.id;
  if (!clean(ref?.providerID) || ref.providerID.includes("/") || !clean(id)) return {};
  const pair = { model_provider: ref.providerID, model: id };
  if (ref.variant === undefined) return { ...pair, effort_kind: defaultKind };
  if (!clean(ref.variant)) return {};
  return { ...pair, effort: ref.variant, ...(levels.has(ref.variant) ? {} : { effort_kind: "variant" }) };
}

function modelRow(models, provider, id) {
  const matching = models?.filter(model => model.providerID === provider && model.id === id);
  return matching?.length === 1 ? matching[0] : undefined;
}

export function pickerValues(context, models) {
  const selection = context.ui.model.current();
  const pair = modelPair(selection, "default");
  if (pair.effort_kind === "default") {
    const row = modelRow(models, pair.model_provider, pair.model);
    const level = row?.experimental?.defaultVariant;
    if (clean(level) && row.variants?.some(variant => variant.id === level)) {
      pair.effort = level;
      pair.effort_kind = "picker_default";
    }
  }
  return { selection_read: true, ...pair };
}

function turnValues(ref) {
  const pair = modelPair(ref, "unreported");
  if (!pair.model) return {};
  return { turn_provider: pair.model_provider, turn_model: pair.model,
    ...(pair.effort === undefined ? {} : { turn_effort: pair.effort }),
    ...(pair.effort_kind === undefined ? {} : { turn_effort_kind: pair.effort_kind }) };
}

// The native sidebar uses the last eligible assistant after a completed
// compaction and before the revert boundary, using that step's own model.
export function contextValues(messages, models, boundary) {
  if (!Array.isArray(messages)) return {};
  const index = boundary ? messages.findIndex(message => message.id === boundary) : messages.length;
  if (index < 0) return {};
  for (let i = index - 1; i >= 0; i--) {
    const message = messages[i];
    if (message.type === "compaction" && message.status === "completed") return {};
    if (message.type !== "assistant" || !message.tokens) continue;
    const t = message.tokens;
    const counts = [t.input, t.output, t.reasoning, t.cache?.read, t.cache?.write];
    if (!counts.every(n => Number.isSafeInteger(n) && n >= 0)) return {};
    const used = counts.reduce((total, n) => total + n, 0);
    if (used <= 0 || !Number.isSafeInteger(used) || used > 1000000000) return {};
    const limit = modelRow(models, message.model?.providerID, message.model?.id)?.limit?.context;
    return { ctx_used: used, ...(Number.isSafeInteger(limit) && limit > 0 && limit <= 1000000000 ? { ctx_size: limit } : {}) };
  }
  return {};
}

function usageValues(context, location, selection) {
  if (!location || selection.model_provider !== "opencode-go") return {};
  const providers = context.data.location.provider.list(location);
  const matches = providers?.filter(p => p.id === "opencode-go" && p.integrationID === "opencode");
  if (matches?.length !== 1) return {};
  // The host's cache can expose usage when its own UI has loaded the
  // allowance. Do not fetch a plan or convert Console dollars to percent.
  const go = context.data.location.usage?.limits?.(location)?.go;
  if (!go) return {};
  const plan = [];
  for (const [field, w] of [["rolling", "5h"], ["weekly", "week"], ["monthly", "month"]]) {
    const meter = go[field];
    if (typeof meter?.percent !== "number" || !Number.isFinite(meter.percent) || meter.percent < 0 || meter.percent > 100 || !Number.isFinite(meter.resetsAt) || meter.resetsAt <= 0) continue;
    plan.push({ w, pct: Math.round(meter.percent), reset: Math.floor(meter.resetsAt / 1000) });
  }
  return plan.length ? { plan } : {};
}

function matchesLocation(root, location) {
  return location && root?.location && root.location.directory === location.directory &&
    (root.location.workspaceID ?? "") === (location.workspaceID ?? "");
}

function timeState(root) {
  if (validTime(root.time?.busy) && (!validTime(root.time?.idle) || root.time.busy > root.time.idle)) return "working";
  if (!validTime(root.time?.idle)) return undefined;
  return root.outcome === "failed" ? "failed" : "idle";
}

function newRun() {
  return { lastEvent: -1, state: undefined, failure: undefined, executed: undefined, compacting: false, manualStart: undefined, compacted: undefined };
}

function foldRun(run, event) {
  if (event.durable.seq <= run.lastEvent) return;
  run.lastEvent = event.durable.seq;
  switch (event.type) {
    case "session.execution.started": run.state = "working"; run.failure = undefined; run.executed = undefined; break;
    case "session.execution.succeeded": run.state = "idle"; run.failure = undefined; break;
    case "session.execution.interrupted":
      run.state = "idle"; run.failure = undefined; run.manualStart = run.compacted = undefined; break;
    case "session.execution.failed": run.state = "failed"; run.failure = event.data.error?.type; break;
    case "session.compaction.started":
      run.compacting = true;
      run.manualStart = event.data.reason === "manual" ? event.created : undefined;
      run.compacted = undefined;
      break;
    case "session.compaction.ended":
      run.compacting = false;
      if (event.data.reason === "manual" && run.manualStart && event.created >= run.manualStart) {
        run.compacted = { started_at: run.manualStart, compacted_at: event.created };
      }
      run.manualStart = undefined;
      break;
    case "session.compaction.failed":
      run.compacting = false; run.manualStart = run.compacted = undefined; break;
    case "session.step.started":
      if (!run.compacting && run.state !== "failed") {
        run.executed = event.data.model;
        run.state = "working";
      }
      break;
  }
}

export function runtimeObserver(context, report, now = Date.now, foreground, tracked = true) {
  let visit, sample = 0, last = "", disposed = false;
  let currentRun = newRun(), earlyRun;
  function updateVisit() {
    const next = foreground.current();
    if (next !== visit) {
      visit = next;
      currentRun = newRun();
      earlyRun = next?.fromHome ? next.homeRuntime ?? newRun() : undefined;
      last = "";
    }
  }
  function refresh() {
    if (disposed) return;
    updateVisit();
    if (!visit) return;
    const root = visit.root;
    const home = visit.id === "";
    const location = context.location;
    let fields = { event: "opencode_runtime", report_version: 2, session_id: "", route_verified: true };
    if (!home && (!root || tracked && !nativeID.test(root.id) || !matchesLocation(root, location))) {
      // A new route can be visible before its root/choice is ready. Don't
      // attach the old root's cached values to it.
      fields.selection_read = true;
    } else {
      const models = location ? context.data.location.model.list(location) : undefined;
      const selection = pickerValues(context, models);
      Object.assign(fields, selection, { version: context.app.version }, usageValues(context, location, selection));
      if (home) {
        fields.route_home = true;
        if (typeof location?.directory === "string") fields.directory = location.directory;
      } else {
        fields.session_id = nativeID.test(root.id) ? root.id : "";
        fields.directory = location.directory;
        if (validTime(root.time?.created)) fields.created_at = root.time.created;
        if (fields.created_at && visit.freshConfirmed) fields.fresh = true;
        const info = context.data.session.get(root.id);
        // Cache may update during the visit; never trust a replacement root
        // merely because its ID matches. Use confirmed root creation time.
        const same = info?.id === root.id && info.time?.created === root.time?.created && !info.parentID;
        const current = same ? info : root;
        const family = context.data.session.family(root.id) ?? [];
        const ids = new Set([root.id, ...family]);
        // The required flag is a positive wait even under --auto. The plugin
        // surface does not expose the active autoaccept mode for other requests.
        const permission = [...ids].some(id => context.data.session.permission.list(id)?.some(request => request.metadata?.required === true));
        const form = [...ids].some(id => context.data.session.form.list(id)?.length > 0);
        const active = context.data.session.status(root.id) === "running";
        // Only a positively confirmed Home creation can carry pre-pick
        // execution into the foreground. An existing root uses its visit.
        const actual = earlyRun && visit.created === root.time?.created && validTime(visit.created) ? earlyRun : currentRun;
        const state = permission ? "waiting_permission" : form ? "waiting_input" : actual.state ?? (active ? "working" : timeState(current));
        if (state) fields.state = state;
        if (state === "failed" && codes.has(actual.failure)) fields.error_code = actual.failure;
        if (actual.executed) Object.assign(fields, turnValues(actual.executed));
        if (!tracked && actual.compacted) Object.assign(fields, actual.compacted);
        Object.assign(fields, contextValues(context.data.session.message.list(root.id), models, current.revert?.messageID));
      }
    }
    const signature = JSON.stringify(fields);
    if (signature === last) return;
    last = signature;
    report({ ...fields, created: now(), sample: ++sample });
  }
  const stop = context.data.listen(({ details: event }) => {
    updateVisit();
    const id = event.data?.sessionID;
    if (!visit || !id || event.durable?.aggregateID !== id || !validTime(event.created) ||
        !Number.isSafeInteger(event.durable.seq) || event.durable.seq < 0) return;
    if (visit.id === "") {
      const candidate = visit.home.get(id);
      if (candidate && event.created >= candidate.created) {
        candidate.runtime ??= newRun();
        foldRun(candidate.runtime, event);
      }
      return;
    }
    if (id !== visit.id) return;
    if (earlyRun && event.created >= visit.homeSince) foldRun(earlyRun, event);
    if (event.created >= visit.since) foldRun(currentRun, event);
    refresh();
  });
  return { refresh, dispose() { disposed = true; stop(); } };
}
