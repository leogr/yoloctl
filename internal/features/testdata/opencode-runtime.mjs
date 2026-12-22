import assert from "node:assert/strict";
import { serverEvidence } from "../opencode-resume-writer.mjs";
import { foreground } from "../opencode-resume-foreground.mjs";
import { runtimeObserver, pickerValues, contextValues } from "../opencode-resume-runtime.mjs";

const X = "ses_0123456789abAbCdEfGhIjKlMn";
const Y = "ses_0123456789acAbCdEfGhIjKlMn";
const I = "msg_0123456789abAbCdEfGhIjKlMn";
const J = "msg_0123456789acAbCdEfGhIjKlMn";
const location = { directory: "/workdir" };
const roots = new Map();
const messages = [];
const events = new Map(), listeners = new Set(), records = [], lookups = [];
let stamp = 1793136000000, sequence = 0;
let route = { type: "home" }, picker = { providerID: "test", modelID: "team/m", variant: "low" };
let required = [], forms = [], active = "idle";
const models = [
  { providerID: "wrong", id: "team/m", experimental: { defaultVariant: "low" }, variants: [{ id: "low" }] },
  { providerID: "test", id: "team/m", experimental: { defaultVariant: "high" }, variants: [{ id: "high" }] },
  { providerID: "other", id: "executed", limit: { context: 1000 } },
];
const context = {
  location,
  app: { version: "2.6.6" },
  ui: { router: { current: () => route }, model: { current: () => picker } },
  client: { session: {
    get({ sessionID }) { return new Promise(resolve => lookups.push({ sessionID, resolve })); },
  } },
  data: {
    on(type, fn) { events.set(type, fn); return () => events.delete(type); },
    listen(fn) { listeners.add(fn); return () => listeners.delete(fn); },
    session: {
      get: id => roots.get(id), family: () => [X, Y], status: () => active,
      permission: { list: id => id === Y ? required : [] }, form: { list: id => id === X ? forms : [] },
      message: { list: () => messages },
    },
    location: { model: { list: where => { assert.equal(where, location); return models; } }, provider: { list: () => [] } },
  },
};
function emit(type, data, created = stamp++, seq = sequence++) {
  const event = { type, data, created, durable: { aggregateID: data.sessionID, seq } };
  events.get(type)?.(event);
  for (const listener of listeners) listener({ details: event });
}
const report = row => records.push(JSON.parse(JSON.stringify(row)));
let runtime;
const observer = foreground(context, report, () => stamp++, () => runtime?.refresh());
runtime = runtimeObserver(context, report, () => stamp++, observer);
const refresh = () => { observer.refresh(); runtime.refresh(); };
const current = () => records.filter(row => row.event === "opencode_runtime").at(-1);
const prompts = () => records.filter(row => ["opencode_candidate", "opencode_foreground"].includes(row.event));
async function resolve(id, info) {
  await Promise.resolve();
  const call = lookups.shift();
  assert.equal(call.sessionID, id);
  call.resolve(info);
  await new Promise(resolve => setImmediate(resolve));
}
refresh();
assert.equal(current().route_home, true);
assert.equal(current().directory, "/workdir");
assert.equal(current().effort, "low");
picker = { providerID: "test", modelID: "team/m" };
refresh();
assert.equal(current().effort_kind, "picker_default");
assert.equal(current().effort, "high");
models[1].variants = [];
refresh();
assert.equal(current().effort_kind, "default");
assert.equal(current().effort, undefined);
picker = undefined;
refresh();
assert.equal(current().selection_read, true);
assert.equal(current().model, undefined);

const born = stamp++;
const root = { id: X, time: { created: born }, location };
roots.set(X, root);
emit("session.created", { sessionID: X }, born);
const admission = stamp++;
const admissionSeq = sequence;
emit("session.inbox.enqueued", { sessionID: X, inboxID: I, item: { type: "user" } }, admission);
assert.equal(prompts().length, 0, "Home must wait for actual foreground and server root");
emit("session.execution.started", { sessionID: X });
emit("session.step.started", { sessionID: X, model: { providerID: "test", id: "early" } });
emit("session.execution.failed", { sessionID: X, error: { type: "provider.auth" } });
emit("session.execution.failed", { sessionID: Y, error: { type: "provider.transport" } });
assert.equal(current().state, undefined, "Home does not show a background failure");
route = { type: "session", sessionID: X };
picker = { providerID: "test", modelID: "team/m", variant: "low" };
refresh();
assert.equal(current().session_id, "");
await resolve(X, root);
assert.equal(prompts().length, 2);
assert.equal(current().state, "failed");
assert.equal(current().error_code, "provider.auth");
assert.equal(current().turn_model, "early");
for (const row of prompts()) {
  assert.equal(row.session_id, X);
  assert.equal(row.prompt_id, I);
  assert.equal(row.created, admission);
  assert.equal(row.created_at, born);
  assert.equal(row.fresh, true);
}
emit("session.inbox.enqueued", { sessionID: X, inboxID: I, item: { type: "user" } }, admission, admissionSeq);
emit("session.inbox.enqueued", { sessionID: X, inboxID: J, item: { type: "synthetic" } });
assert.equal(prompts().length, 2, "replayed and synthetic input must not learn a root");

// A server step may choose something else; it does not change the picker.
emit("session.execution.started", { sessionID: X });
emit("session.step.started", { sessionID: X, model: { providerID: "other", id: "executed", variant: "high" } });
messages.push({ id: "assistant", type: "assistant", model: { providerID: "other", id: "executed" }, tokens: { input: 700, output: 100, reasoning: 50, cache: { read: 100, write: 100 } } });
refresh();
assert.equal(current().model, "team/m");
assert.equal(current().effort, "low");
assert.equal(current().turn_provider, "other");
assert.equal(current().turn_model, "executed");
assert.equal(current().turn_effort, "high");
assert.equal(current().ctx_used, 1050);
assert.equal(current().ctx_size, 1000);
assert.equal(current().state, "working");
const envelope = current();
required = [{ metadata: { required: true } }]; forms = [{}]; refresh();
assert.equal(current().state, "waiting_permission");
required = []; refresh();
assert.equal(current().state, "waiting_input");
forms = []; refresh();
assert.equal(current().state, "working");
emit("session.execution.failed", { sessionID: Y, error: { type: "provider.auth" } });
assert.equal(current().state, "working");
emit("session.execution.failed", { sessionID: X, error: { type: "provider.rate-limit", message: "private fixture" } });
assert.equal(current().state, "failed");
assert.equal(current().error_code, "provider.rate-limit");
const failure = current();
assert(!JSON.stringify(records).includes("private fixture"));
active = "idle"; refresh();
assert.equal(current().state, "failed");
emit("session.execution.started", { sessionID: X });
assert.equal(current().state, "working");
assert.equal(current().error_code, undefined);
assert.equal(current().turn_model, undefined);
assert.equal(contextValues([...messages, { type: "compaction", status: "completed" }], models).ctx_used, undefined);
assert.equal(contextValues(messages, models, "missing").ctx_used, undefined);

// Late root lookups and background admissions cannot adopt a child or stale visit.
route = { type: "session", sessionID: Y }; refresh();
route = { type: "session", sessionID: X }; refresh();
await resolve(Y, { id: Y, parentID: X, location, time: { created: stamp } });
assert.equal(current().session_id, "");
await resolve(X, root);
assert.equal(current().session_id, X);
assert.equal(current().created_at, born);
assert.equal(current().fresh, undefined);
assert.equal(prompts().length, 2, "bare return is a route report, not a new identity contribution");
emit("session.inbox.enqueued", { sessionID: X, inboxID: J, item: { type: "user" } }, admission);
assert.equal(prompts().length, 2, "old admission after return is ignored");
route = { type: "home" }; refresh();
const delayed = stamp++;
route = { type: "session", sessionID: X }; refresh();
emit("session.inbox.enqueued", { sessionID: X, inboxID: J, item: { type: "user" } }, delayed);
await resolve(X, root);
assert.equal(prompts().length, 2, "an older root does not inherit Home's admission window");
// The route may arrive before the creation callback. An older inbox event
// stays pending through lookup, and only the matching creation releases it.
route = { type: "home" }; refresh();
const newBorn = stamp++;
const newAdmission = stamp++;
const newRoot = { id: Y, time: { created: newBorn }, location };
route = { type: "session", sessionID: Y }; refresh();
emit("session.inbox.enqueued", { sessionID: Y, inboxID: J, item: { type: "user" } }, newAdmission);
emit("session.execution.started", { sessionID: Y }, newAdmission);
emit("session.step.started", { sessionID: Y, model: { providerID: "test", id: "delayed" } }, newAdmission);
emit("session.execution.failed", { sessionID: Y, error: { type: "provider.auth" } }, newAdmission);
await resolve(Y, newRoot);
assert.equal(prompts().length, 2);
emit("session.created", { sessionID: Y }, newBorn);
assert.equal(prompts().length, 4);
assert.equal(prompts().at(-1).fresh, true);
assert.equal(prompts().at(-1).session_id, Y);
assert.equal(current().state, "failed");
assert.equal(current().error_code, "provider.auth");
assert.equal(current().turn_model, "delayed");
// Deletion while a root lookup is held must withdraw its proof permanently
// for this visit, even if the old lookup subsequently succeeds.
route = { type: "session", sessionID: X }; refresh();
emit("session.deleted", { sessionID: X });
await resolve(X, root);
assert.equal(current().session_id, "");
assert.equal(current().selection_read, true);
assert.equal(prompts().length, 4);
observer.dispose(); runtime.dispose();
assert.equal(listeners.size, 0);
assert.equal(events.size, 0);
// A manual compaction proof needs the matching observed start and outcome.
let privateRuntime;
const privateObserver = foreground(context, report, () => stamp++, () => privateRuntime?.refresh());
privateRuntime = runtimeObserver(context, report, () => stamp++, privateObserver, false);
const privateRefresh = () => { privateObserver.refresh(); privateRuntime.refresh(); };
route = { type: "session", sessionID: X };
privateRefresh();
await resolve(X, root);
const manualStart = stamp++;
emit("session.compaction.started", { sessionID: X, reason: "manual" }, manualStart);
emit("session.compaction.ended", { sessionID: X, reason: "manual" });
assert.equal(current().started_at, manualStart);
assert(current().compacted_at >= manualStart);
emit("session.compaction.started", { sessionID: X, reason: "manual" });
emit("session.compaction.failed", { sessionID: X, reason: "manual" });
assert.equal(current().started_at, undefined);
assert.equal(current().compacted_at, undefined);
privateObserver.dispose(); privateRuntime.dispose();
if (process.argv.includes("--envelope")) process.stdout.write(JSON.stringify(envelope));
else if (process.argv.includes("--failure-envelope")) process.stdout.write(JSON.stringify(failure));

const serverReports = [];
const server = serverEvidence(row => serverReports.push(row));
function serverEvent(type, sessionID, reason, seq) {
  server({ type, data: { sessionID, reason }, created: 1793136000000 + seq, durable: { aggregateID: sessionID, seq } });
}
serverEvent("session.compaction.started", X, "manual", 1);
serverEvent("session.compaction.started", Y, "auto", 2);
serverEvent("session.compaction.failed", Y, "auto", 3);
serverEvent("session.compaction.ended", X, "manual", 4);
serverEvent("session.compaction.started", X, "manual", 5);
serverEvent("session.execution.interrupted", X, undefined, 6);
serverEvent("session.deleted", Y, undefined, 7);
assert.equal(serverReports.length, 2);
assert.deepEqual(serverReports[0], { event: "opencode_compacted", session_id: X, created: 1793136000004, manual: true, started_at: 1793136000001 });
assert.deepEqual(serverReports[1], { event: "opencode_deleted", session_id: Y, created: 1793136000007 });
