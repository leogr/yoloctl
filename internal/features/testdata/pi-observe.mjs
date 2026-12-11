import assert from "node:assert/strict";
import { copyFile, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const dir = await mkdtemp(join(tmpdir(), "pi-observe-"));
try {
  const snapshot = join(dir, "session.json");
  const source = await readFile(new URL("../pi-recipe-observe.mjs", import.meta.url), "utf8");
  const guestPath = '"/run/yoloctl/agent/pi-recipe/session.json"';
  assert.ok(source.includes(guestPath));
  const observer = join(dir, "pi-recipe-observe.mjs");
  await writeFile(observer, source.replace(guestPath, JSON.stringify(snapshot)));
  await copyFile(new URL("../pi-airc-listener.mjs", import.meta.url), join(dir, "pi-airc-listener.mjs"));
  process.env.YOLOCTL_PI_RECIPE_BINDING = "a".repeat(64);
  const handlers = new Map();
  const pi = {
    on(event, handler) {
      if (!handlers.has(event)) handlers.set(event, []);
      handlers.get(event).push(handler);
    },
    registerCommand() {},
  };
  (await import(pathToFileURL(observer))).default(pi);
  const context = id => ({ sessionManager: { getSessionId: () => id } });
  const first = context("first session");
  const second = context("second session");
  async function emit(event, payload = {}, ctx = first) {
    for (const handler of handlers.get(event) || []) await handler(payload, ctx);
  }
  async function report() {
    return JSON.parse(await readFile(snapshot, "utf8"));
  }

  const refusal = {
    role: "assistant", provider: "anthropic", api: "anthropic-messages",
    stopReason: "error", rawStopReason: "refusal", errorMessage: "private provider message",
    content: [{ type: "text", text: "private assistant text" }],
  };
  await emit("session_start");
  const firstFingerprint = (await report()).session;
  await emit("agent_start");
  await emit("turn_start");
  await emit("turn_end", { message: refusal });
  assert.equal((await report()).failure, undefined, "a completed attempt alone should stay private");
  await emit("agent_settled", { aborted: false });
  let row = await report();
  assert.equal(row.failure?.code, "anthropic_refusal");
  assert.ok(Number.isFinite(Date.parse(row.failure.at)));
  assert.equal(row.session, firstFingerprint);
  assert.ok(!JSON.stringify(row).includes("private"));
  await emit("session_compact");
  row = await report();
  assert.ok(Number.isFinite(Date.parse(row.compacted_at)));
  assert.equal(row.failure?.code, "anthropic_refusal");

  await emit("session_tree", { oldLeafId: "failed", newLeafId: "failed" });
  assert.equal((await report()).failure?.code, "anthropic_refusal", "the same branch keeps its failure");
  await emit("session_tree", { oldLeafId: "failed", newLeafId: "successful" });
  row = await report();
  assert.equal(row.failure, undefined, "a branch switch clears the departed branch's failure");
  assert.equal(row.session, firstFingerprint, "tree navigation keeps the session identity");
  assert.ok(row.compacted_at, "tree navigation keeps the Compact evidence");

  await emit("agent_start");
  await emit("turn_start");
  await emit("turn_end", { message: refusal });
  await emit("session_tree", { oldLeafId: "failed", newLeafId: null });
  await emit("agent_settled", { aborted: false });
  assert.equal((await report()).failure, undefined, "late settlement cannot restore a departed branch's failure");

  await emit("agent_start");
  await emit("turn_start");
  await emit("turn_end", { message: refusal });
  await emit("agent_settled", { aborted: false });
  assert.equal((await report()).failure?.code, "anthropic_refusal");
  await emit("agent_start");
  assert.equal((await report()).failure, undefined, "fresh activity clears the failure");
  await emit("turn_start");
  await emit("turn_end", { message: refusal });
  await emit("turn_start");
  await emit("turn_end", { message: { ...refusal, stopReason: "stop", rawStopReason: "end_turn" } });
  await emit("agent_settled", { aborted: false });
  assert.equal((await report()).failure, undefined, "a successful retry supersedes the failed attempt");

  await emit("agent_start");
  await emit("turn_start");
  await emit("turn_end", { message: refusal });
  await emit("agent_settled", { aborted: true });
  assert.equal((await report()).failure, undefined, "cancellation does not carry a refusal");

  await emit("agent_start");
  await emit("turn_start");
  await emit("turn_end", { message: { ...refusal, api: "openai-responses" } });
  await emit("agent_settled", { aborted: false });
  row = await report();
  assert.ok(row.failure?.at, "an unclassified error has failure evidence");
  assert.equal(row.failure.code, undefined, "only the qualified provider path carries the code");

  await emit("agent_start");
  await emit("turn_start");
  await emit("turn_end", { message: refusal });
  await emit("session_shutdown");
  await emit("session_start", {}, second);
  await emit("agent_settled", { aborted: false }, first);
  row = await report();
  assert.notEqual(row.session, firstFingerprint);
  assert.equal(row.failure, undefined, "an earlier session cannot publish into the current one");
} finally {
  await rm(dir, { recursive: true, force: true });
}
