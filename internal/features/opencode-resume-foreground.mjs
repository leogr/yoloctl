// Route observation is separate from the SDK event source so a read started
// by an earlier selection can never confirm a later visit to the same root.
export function foreground(api, report, now = Date.now) {
  let route;
  let homeRoot;
  let lastPromptID;
  let disposed = false;

  function refresh() {
    const current = api.route.current;
    const id = current.name === "session" ? current.params?.sessionID : undefined;
    if (route?.name === current.name && route.id === id) return route;
    const createdFromHome = route?.name === "home" && id && id === homeRoot?.id;
    const beforeRoute = createdFromHome ? homeRoot.prompts.values() : [];
    route = { name: current.name, id, since: createdFromHome ? homeRoot.created - 1 : now() };
    homeRoot = undefined;
    lastPromptID = undefined;
    for (const prompt of beforeRoute) accept(prompt, route);
    return route;
  }

  async function fromRoot(message, selection) {
    try {
      const result = await api.client.session.get({ sessionID: message.sessionID }, { throwOnError: true });
      if (disposed || refresh() !== selection) return;
      if (result.data?.id !== selection.id || result.data.parentID) return;
      report("opencode_foreground", message);
    } catch {
      // The exact session lookup is evidence only. Leave the saved target alone.
    }
  }

  function promptEvidence(message) {
    return { id: message.id, sessionID: message.sessionID, time: { created: message.time.created } };
  }

  function accept(message, selection) {
    if (lastPromptID === message.id) return;
    lastPromptID = message.id;
    // Compaction can also publish a user message. The controller orders
    // prompts after matching both reports, including the server hook.
    void fromRoot(promptEvidence(message), selection);
  }

  const stopCreated = api.event.on("session.created", ({ properties: { info } }) => {
    const selection = refresh();
    if (selection.name !== "home" || info.parentID || info.time.created < selection.since) return;
    if (homeRoot?.id === info.id) return;
    homeRoot = { id: info.id, created: info.time.created, prompts: new Map() };
  });
  const stopUpdated = api.event.on("message.updated", ({ properties: { info } }) => {
    if (info.role !== "user" || !Number.isSafeInteger(info.time.created)) return;
    const selection = refresh();
    if (selection.id === info.sessionID && info.time.created > selection.since) {
      accept(info, selection);
    } else if (selection.name === "home" && homeRoot?.id === info.sessionID && info.time.created >= homeRoot.created) {
      homeRoot.prompts.set(info.id, promptEvidence(info));
    }
  });

  return {
    refresh,
    dispose: () => {
      disposed = true;
      stopCreated();
      stopUpdated();
    },
  };
}
