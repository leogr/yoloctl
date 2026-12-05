import assert from "node:assert/strict";
import { runtimeObserver } from "../opencode-resume-runtime.mjs";

const root = "ses_0123456789abAbCdEfGhIjKlMn";
const child = "ses_0123456789acAbCdEfGhIjKlMn";
const sessions = {
  [root]: { id: root, workspaceID: "workspace", version: "old", model: { providerID: "test", id: "saved" } },
  [child]: { id: child, parentID: root },
};
const messages = [];
const reads = [];
const reports = [];
const listeners = new Map();
let route = { name: "session", params: { sessionID: root } };
let permission = [];
let question = [];
let now = 1_793_136_000_123;
const api = {
  route: { get current() { return route; } },
  event: {
    on(event, listen) {
      listeners.set(event, listen);
      return () => listeners.delete(event);
    },
  },
  client: { session: {
    status(params) {
      assert(listeners.has("session.status"), "subscribe before the workspace read");
      assert.deepEqual(params, { workspace: "workspace" });
      return new Promise((resolve, reject) => reads.push({ resolve, reject }));
    },
  } },
  app: { version: "1.19.6" },
  state: {
    ready: true,
    session: {
      get: (id) => sessions[id],
      messages: () => messages,
      permission: () => permission,
      question: () => question,
    },
    provider: [{
      id: "test",
      models: {
        saved: {},
        submitted: { variants: { custom: { temperature: 0.3 } } },
        executed: { limit: { context: 1000 }, variants: { focused: { reasoningEffort: "high" } } },
      },
    }],
  },
};
const observer = runtimeObserver(api, (report) => reports.push(JSON.parse(JSON.stringify(report))), () => now++);
const current = () => reports.at(-1);
const status = (type, sessionID = root) => listeners.get("session.status")({ properties: { sessionID, status: { type } } });
const navigate = (id) => {
  route = id ? { name: "session", params: { sessionID: id } } : { name: "home" };
  observer.refresh();
};

observer.refresh();
assert.deepEqual(current(), {
  event: "opencode_runtime", session_id: root, created: 1_793_136_000_123, sample: 1,
  model: "test/saved", model_source: "saved", version: "1.19.6",
});
status("busy");
status("idle", child);
reads[0].resolve({ data: {} });
await Promise.resolve();
assert.equal(current().state, "working", "a late map cannot overwrite an event");
status("retry");
assert.equal(reports.length, 2, "equivalent working reports deduplicate");

permission = [{ id: "first" }, { id: "second" }];
question = [{ id: "q" }];
observer.refresh();
assert.equal(current().state, "waiting_permission");
permission.shift();
observer.refresh();
assert.equal(reports.length, 3, "the second permission is still outstanding");
permission = [];
observer.refresh();
assert.equal(current().state, "waiting_input");
question = [];
observer.refresh();
assert.equal(current().state, "working");

const submitted = { id: "user", role: "user", sessionID: root, model: { providerID: "test", modelID: "submitted", variant: "custom" } };
messages.push(submitted);
observer.refresh();
assert.equal(current().model, "test/submitted");
assert.equal(current().model_source, "submitted");
assert.equal(current().effort, undefined);

const assistant = {
  id: "assistant", parentID: submitted.id, role: "assistant", sessionID: root, providerID: "test", modelID: "executed",
  variant: "focused", time: {},
  tokens: { input: 1000, output: 20, reasoning: 15, cache: { read: 10, write: 5 } },
};
messages.push(assistant);
observer.refresh();
assert.equal(current().model, "test/executed");
assert.equal(current().model_source, "execution");
assert.equal(current().effort, "high");
assert.equal(current().ctx_used, 1050);
assert.equal(current().ctx_size, 1000);
const integratedEnvelope = current();
messages.push({ ...assistant, id: "child", sessionID: child, tokens: { ...assistant.tokens, input: 3 } });
observer.refresh();
assert.equal(current(), integratedEnvelope);
delete api.state.provider[0].models.executed.limit;
observer.refresh();
assert.equal(current().ctx_used, 1050);
assert.equal(current().ctx_size, undefined);
assert.equal(current().model, "test/executed");
messages.shift();
observer.refresh();
assert.equal(current().model_source, "execution", "an assistant can be loaded without its submitted message");
messages.unshift(submitted);

api.state.provider.push({
  id: "amazon-bedrock",
  models: { adaptive: { variants: { high: { reasoningConfig: { maxReasoningEffort: "high" } } } } },
});
assistant.providerID = "amazon-bedrock";
assistant.modelID = "adaptive";
assistant.variant = "high";
observer.refresh();
assert.equal(current().model, "amazon-bedrock/adaptive");
assert.equal(current().effort, "high", "Bedrock's adaptive variant exposes its maximum reasoning effort");
assistant.providerID = "test";
assistant.modelID = "executed";
assistant.variant = "focused";
observer.refresh();

assert(!listeners.has("session.error"), "a transient overflow event does not establish a terminal failure");
assistant.error = { name: "ApiError" };
observer.refresh();
assert.equal(current().state, "working", "the assistant has not completed");
assistant.time.completed = 3;
observer.refresh();
status("idle");
assert.equal(current().state, "failed");
status("busy");
assert.equal(current().state, "working");
messages.push({ ...submitted, id: "next" }, {
  ...assistant, id: "aborted", parentID: "next", error: { name: "MessageAbortedError" },
});
observer.refresh();
status("idle");
assert.equal(current().state, "idle", "aborted is not a terminal failure");

navigate();
navigate(root);
const pendingAtFailure = reads.at(-1);
messages.push({
  ...assistant, id: "failed-after-read", parentID: "next", error: { name: "ApiError" },
});
observer.refresh();
assert.equal(current().state, "failed");
pendingAtFailure.resolve({ data: { [root]: { type: "busy" } } });
await Promise.resolve();
assert.equal(current().state, "failed", "an earlier busy snapshot cannot erase a completed failure");
status("idle");
assert.equal(current().state, "failed", "idle preserves the completed failure");
status("busy");
assert.equal(current().state, "working", "a live busy event clears the old failure");
messages.pop();

navigate();
navigate(root);
const oldVisit = reads.at(-1);
const beforeChild = reports.length;
navigate(child);
assert.equal(reports.length, beforeChild, "child routes publish nothing");
navigate(root);
const newVisit = reads.at(-1);
assert.notEqual(newVisit, oldVisit);
oldVisit.resolve({ data: { [root]: { type: "busy" } } });
await Promise.resolve();
assert.equal(current().state, undefined, "a prior visit cannot equip the new visit with status");
newVisit.resolve({ data: {} });
await Promise.resolve();
assert.equal(current().state, "idle");
navigate();
navigate(root);
reads.at(-1).reject(new Error("offline"));
await Promise.resolve();
assert.equal(current().state, undefined, "a read error does not look idle");
assert.equal(current().version, "1.19.6");
const beforeForce = reports.length;
observer.refresh(root);
assert.equal(reports.length, beforeForce + 1, "the prompt pair can republish unchanged fields");
observer.dispose();
assert.equal(listeners.size, 0);
assert.deepEqual(reports.map((report) => report.sample), reports.map((_, index) => index + 1));

if (process.argv.includes("--envelope")) console.log(JSON.stringify(integratedEnvelope));
