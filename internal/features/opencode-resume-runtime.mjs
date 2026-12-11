const efforts = new Set(["none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"]);
const sessionID = /^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$/;

const providerModel = (api, selection) => api.state.provider
  ?.find((provider) => provider.id === selection?.providerID)?.models?.[selection?.modelID];

function modelValues(api, execution, submitted, saved) {
  for (const [source, selection] of [["execution", execution], ["submitted", submitted], ["saved", saved]]) {
    if (!selection?.providerID || !selection.modelID) continue;
    const variant = selection.variant;
    const settings = variant && variant !== "default" && providerModel(api, selection)?.variants?.[variant];
    const thinkingLevel = settings?.thinkingConfig?.thinkingLevel;
    const effort = settings?.reasoningEffort ?? settings?.effort ?? settings?.reasoning?.effort ??
      settings?.reasoningConfig?.maxReasoningEffort ??
      (typeof thinkingLevel === "string" ? thinkingLevel.toLowerCase() : undefined);
    return {
      model: `${selection.providerID}/${selection.modelID}`,
      model_source: source,
      effort: efforts.has(effort) ? effort : undefined,
    };
  }
  return {};
}

function contextValues(api, messages) {
  const assistant = messages.findLast((message) => message.role === "assistant" && message.tokens?.output > 0);
  if (!assistant) return {};
  const t = assistant.tokens;
  const counts = [t.input, t.output, t.reasoning, t.cache?.read, t.cache?.write];
  if (!counts.every((count) => Number.isSafeInteger(count) && count >= 0)) return {};
  const used = counts.reduce((total, count) => total + count, 0);
  if (!Number.isSafeInteger(used)) return {};
  const size = providerModel(api, assistant)?.limit?.context;
  return { ctx_used: used, ctx_size: Number.isSafeInteger(size) && size > 0 ? size : undefined };
}

function rootStatus(status) {
  switch (status?.type) {
    case "busy":
    case "retry":
      return "working";
    case "idle":
      return "idle";
  }
}

function terminalFailure(error) {
  return typeof error?.name === "string" && error.name !== "MessageAbortedError";
}

// Keep only symbolic fields from the completed assistant's error.
function failureCode(error) {
  switch (error.name) {
    case "ContextOverflowError": return "contextOverflow";
    case "ContentFilterError": return "contentFilter";
    case "ProviderAuthError": return "providerAuth";
    case "APIError": break;
    default: return;
  }
  const data = error.data;
  if (typeof data?.responseBody === "string") {
    let details;
    try {
      details = JSON.parse(data.responseBody)?.error;
    } catch {
      // A body without a structured provider code can still have an HTTP status.
    }
    switch (details?.code) {
      case "insufficient_quota": return "insufficientQuota";
      case "usage_not_included": return "usageNotIncluded";
    }
    if (details?.type === "FreeUsageLimitError" || details?.type === "GoUsageLimitError") {
      return "opencodeUsageLimit";
    }
  }
  switch (data?.metadata?.code) {
    case "ProviderHeaderTimeoutError": return "headerTimeout";
    case "ECONNRESET": return "connectionReset";
  }
  const status = data?.statusCode;
  if (!Number.isInteger(status)) return;
  if (status >= 400 && status < 500) return `http${status}`;
  if (status >= 500 && status < 600) return "http5xx";
}

// The route and event sequence fence the one asynchronous workspace read.
// Store changes supply display fields, but an empty local status map cannot
// establish idle until a successful read or an explicit event.
export function runtimeObserver(api, report, now = Date.now) {
  let visit;
  let sample = 0;
  let disposed = false;

  function selection() {
    const route = api.route.current;
    const id = route.name === "session" ? route.params?.sessionID : undefined;
    const home = route.name === "home";
    const session = id && sessionID.test(id) ? api.state.session.get(id) : undefined;
    const workspace = session?.workspaceID;
    if (!visit || visit.id !== id || visit.workspace !== workspace || visit.home !== home) {
      visit = { id, workspace, home, sequence: 0 };
    }
    return visit;
  }

  function root(current) {
    if (!current.id || !sessionID.test(current.id)) return;
    const session = api.state.session.get(current.id);
    if (session?.id === current.id && !session.parentID) return session;
  }

  async function readStatus(current, sequence) {
    try {
      const result = await api.client.session.status({ workspace: current.workspace }, { throwOnError: true });
      if (disposed || selection() !== current || current.sequence !== sequence || !root(current)) return;
      const data = result.data;
      if (!data || typeof data !== "object" || Array.isArray(data)) return;
      const status = Object.hasOwn(data, current.id) ? data[current.id] : { type: "idle" };
      current.status = rootStatus(status);
      // A map read can supply status, while a later turn or live busy
      // event is what clears a completed failure.
      refresh();
    } catch {
      // Keep other observations when the workspace's status is unavailable.
    }
  }

  function refresh(forceID) {
    if (disposed) return;
    const current = selection();
    const session = root(current);
    if (!session) {
      // Leaving a root or selecting a row that is not yet resolved must
      // retire the previous foreground before a recipe can read it.
      if (current.fingerprint !== "no-root") {
        current.fingerprint = "no-root";
        report({ event: "opencode_runtime", session_id: "", created: now(), sample: ++sample, route_verified: true, ...(current.home ? { route_home: true } : {}) });
      }
      return;
    }
    if (!current.requested) {
      current.requested = true;
      if (!current.sequence) void readStatus(current, current.sequence);
    }

    const messages = (api.state.session.messages(current.id) ?? []).filter((msg) => msg.sessionID === current.id);
    const user = messages.findLast((msg) => msg.role === "user");
    const assistant = messages.findLast((msg) => msg.role === "assistant" && (!user || msg.parentID === user.id));
    if (user && current.user !== user.id) {
      if (current.user) current.failure = undefined;
      current.user = user.id;
    }
    if (assistant?.time?.completed && assistant.id !== current.failedAssistant && terminalFailure(assistant.error)) {
      current.failedAssistant = assistant.id;
      current.failure = { code: failureCode(assistant.error) };
    }

    let state = current.failure ? "failed" : current.status;
    if (api.state.session.permission(current.id)?.length) state = "waiting_permission";
    else if (api.state.session.question(current.id)?.length) state = "waiting_input";
    const values = {
      directory: session.directory,
      ...modelValues(api, assistant, user?.model, session.model && { ...session.model, modelID: session.model.id }),
      ...contextValues(api, messages),
      version: api.app.version,
      state,
      error_code: state === "failed" ? current.failure.code : undefined,
    };
    const fingerprint = JSON.stringify(values);
    if (current.fingerprint === fingerprint && forceID !== current.id) return;
    current.fingerprint = fingerprint;
    report({ event: "opencode_runtime", session_id: current.id, created: now(), sample: ++sample, route_verified: true, ...values });
  }

  const stopStatus = api.event.on("session.status", ({ properties }) => {
    const current = selection();
    if (properties.sessionID !== current.id || !root(current)) return;
    const status = rootStatus(properties.status);
    if (!status) return;
    current.sequence++;
    current.status = status;
    if (status === "working") current.failure = undefined;
    refresh();
  });

  return {
    refresh,
    dispose: () => {
      disposed = true;
      stopStatus();
    },
  };
}
