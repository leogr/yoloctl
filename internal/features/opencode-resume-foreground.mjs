// Match live durable user admission to a confirmed root on this TUI visit.
// A cache row can be optimistic; only the server's session reply authorizes
// the identity/time report. No prompt text or metadata is used.
const sessionID = /^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$/;
const promptID = /^msg_[0-9a-f]{12}[0-9A-Za-z]{14}$/;
const validTime = n => Number.isSafeInteger(n) && n > 0 && n <= 253402300799999;

export function foreground(context, report, now = Date.now, changed = () => {}) {
  let visit, disposed = false;
  const off = [];
  function route() {
    const r = context.ui.router.current();
    return r.type === "session" ? r.sessionID : r.type === "home" ? "" : undefined;
  }
  function live(event, id) {
    return event.durable?.aggregateID === id && Number.isSafeInteger(event.durable.seq) &&
      event.durable.seq >= 0 && validTime(event.created);
  }
  function flush() {
    if (!visit?.root || disposed || route() !== visit.id) return;
    for (const [id, at] of visit.pending) {
      const root = visit.root;
      // An existing root selected from Home does not inherit Home's time.
      // Only a positively matching creation can admit an earlier Home event.
      if (at < visit.since && !(visit.created === root.time?.created && at >= visit.created)) {
        continue;
      }
      visit.pending.delete(id);
      const fields = { session_id: sessionID.test(root.id) ? root.id : "", prompt_id: id, created: at };
      if (fields.session_id && validTime(root.time?.created)) {
        fields.created_at = root.time.created;
        if (visit.created === root.time.created) {
          fields.fresh = true;
          visit.freshConfirmed = true;
        }
      }
      // Both halves describe committed admission on this same foreground
      // visit. They share native IDs/time and the writer's TUI parent PID.
      report({ event: "opencode_candidate", ...fields });
      report({ event: "opencode_foreground", ...fields });
    }
  }
  function refresh(force = false) {
    if (disposed) return;
    const id = route();
    if (!force && visit && id === visit.id) return;
    const old = visit;
    const fromHome = !force && old?.id === "" && !!id;
    const home = fromHome ? old.home.get(id) : undefined;
    const since = now();
    const next = { id, fromHome, since, homeSince: fromHome ? old.since : undefined, root: undefined,
      created: home?.created, homeRuntime: home?.runtime, home: new Map(), pending: home?.pending ?? new Map(), lastAdmission: home?.lastAdmission ?? -1 };
    visit = next;
    changed();
    if (!id) return;
    // As with the previous observer, this is a single root identity lookup
    // per visit, never a history fetch or a condition for prompt admission.
    void Promise.resolve().then(() => context.client.session.get({ sessionID: id })).then(root => {
      if (disposed || visit !== next || route() !== id) return;
      if (root?.id !== id || root.parentID) return;
      next.root = root;
      flush();
      changed();
    }).catch(() => {});
  }
  function on(type, fn) { off.push(context.data.on(type, fn)); }
  on("session.created", event => {
    const id = event.data?.sessionID;
    if (!live(event, id) || event.data.parentID) return;
    // The local router and event callbacks can run in either order. The
    // foreground refresh below transfers only the matching Home root.
    if (visit?.id === "" && event.created >= visit.since) {
      visit.home.set(id, { created: event.created, pending: new Map(), lastAdmission: -1 });
    }
    refresh();
    if (visit?.id === id && visit.fromHome && event.created >= visit.homeSince) {
      visit.created = event.created;
      flush();
      changed();
    }
  });
  on("session.inbox.enqueued", event => {
    const { sessionID: id, inboxID, item } = event.data ?? {};
    if (!live(event, id) || !promptID.test(inboxID ?? "") || item?.type !== "user") return;
    refresh();
    if (visit?.id === id && (event.created >= visit.since ||
        visit.fromHome && event.created >= visit.homeSince) && event.durable.seq > visit.lastAdmission) {
      visit.lastAdmission = event.durable.seq;
      visit.pending.set(inboxID, event.created);
      flush();
    } else if (visit?.id === "") {
      const home = visit.home.get(id);
      if (home && event.created >= home.created && event.durable.seq > home.lastAdmission) {
        home.lastAdmission = event.durable.seq;
        home.pending.set(inboxID, event.created);
      }
    }
  });
  on("session.deleted", event => {
    const id = event.data?.sessionID;
    if (!live(event, id)) return;
    if (visit?.id === id && event.created >= visit.since) {
      // A lookup for the deleted visit can still be in flight. Replace the
      // object without starting another lookup until the route changes.
      const since = now();
      visit = { id, since, home: new Map(), pending: new Map(), lastAdmission: -1 };
      changed();
    } else visit?.home.delete(id);
  });
  on("server.connected", () => refresh(true));
  return {
    refresh,
    current() { return visit?.id === route() ? visit : undefined; },
    dispose() {
      disposed = true;
      visit = undefined;
      for (const stop of off) stop();
    },
  };
}
