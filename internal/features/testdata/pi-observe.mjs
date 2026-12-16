import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtemp, readFile, rm, unlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const dir = await mkdtemp(join(tmpdir(), "pi-observe-"));
try {
  const snapshot = join(dir, "session.json");
  const source = await readFile(new URL("../pi-recipe-observe.mjs", import.meta.url), "utf8");
  const guestPath = '"/run/yoloctl/agent/pi-recipe/session.json"';
  const guestWriter = '"/usr/local/libexec/yoloctl/agent-observe"';
  assert.ok(source.includes(guestPath));
  assert.ok(source.includes(guestWriter));
  const writer = join(dir, "writer");
  const events = join(dir, "events");
  await writeFile(events, "");
  process.env.PI_TEST_EVENTS = events;
  await writeFile(writer, `#!/usr/bin/env node
const fs = require("node:fs");
fs.appendFileSync(process.env.PI_TEST_EVENTS, fs.readFileSync(0, "utf8") + "\\n");
`, { mode: 0o700 });
  const observer = join(dir, "pi-recipe-observe.mjs");
  await writeFile(observer, source.replace(guestPath, JSON.stringify(snapshot)).replace(guestWriter, JSON.stringify(writer)));
  const listener = await readFile(process.argv[2] ?? new URL("../pi-airc-listener.mjs", import.meta.url), "utf8");
  const sink = join(dir, "sink.mjs");
  const lease = join(dir, "consumer");
  const pending = join(dir, "pending");
  const selector = join(dir, "selected-store");
  const airc = join(dir, "airc");
  await writeFile(sink, "");
  await writeFile(join(dir, "pi-airc-listener.mjs"), listener.replace(
    '"/usr/local/share/yoloctl/opencode-chat-delivery/sink.mjs"', JSON.stringify(sink)).replace(
    '"/usr/local/lib/airc/bin/airc"', JSON.stringify(airc)));
  await writeFile(airc, `#!/usr/bin/env node
const fs = require("node:fs");
const args = process.argv.slice(2);
const selector = ${JSON.stringify(selector)};
if (args[0] === "--managed-state-dir") {
  if (!fs.existsSync(selector)) process.exit(24);
  console.log(fs.readFileSync(selector, "utf8"));
  process.exit(0);
}
const store = args[0] === "--state-dir" ? args.splice(0, 2)[1] : undefined;
const lease = ${JSON.stringify(lease)};
const pending = ${JSON.stringify(pending)};
if (args.length === 2 && args[0] === "status" && args[1] === "space") {
  const live = fs.existsSync(lease) ? JSON.parse(fs.readFileSync(lease)) : undefined;
  console.log("connected; pi(test); epoch=fixture; unread=0");
  console.log("delivery: cursor=1 pending=" + (fs.existsSync(pending) ? "held" : "none"));
  console.log("waiter: none");
  console.log("delivery consumer: " + (live ?
    "subscribe pid=" + live.pid + " since=2026-12-11T00:00:00Z wake=" + live.args[3] : "none"));
} else {
  fs.writeFileSync(lease, JSON.stringify({ pid: process.pid, args, store }), { flag: "wx" });
  process.on("SIGTERM", () => { fs.unlinkSync(lease); process.exit(0); });
  setInterval(() => {}, 60000);
}
`, { mode: 0o700 });
  process.env.PATH = dir + ":" + process.env.PATH;
  process.env.YOLOCTL_CHAT_CONFIG = "/var/lib/yoloctl/box-data/chat-member/client.toml";
  process.env.YOLOCTL_PI_RECIPE_BINDING = "a".repeat(64);
  process.env.YOLOCTL_AGENT_GEN = "7";
  const handlers = new Map();
  const commands = new Map();
  const pi = {
    on(event, handler) {
      if (!handlers.has(event)) handlers.set(event, []);
      handlers.get(event).push(handler);
    },
    registerCommand(name, command) { commands.set(name, command); },
  };
  (await import(pathToFileURL(observer))).default(pi);
  const context = id => ({ sessionManager: { getSessionId: () => id } });
  const requested = "0f8fad5b-d9cb-469f-a165-70867728950e";
  const substitute = spawnSync(process.execPath, ["--input-type=module", "-e", `
    import observe from ${JSON.stringify(pathToFileURL(observer).href)};
    let start;
    observe({
      on(event, handler) { if (event === "session_start") start = handler; },
      registerFlag(name) {
        if (name !== "yoloctl-pi-resume-fixture" || !start) throw new Error("Pi validator was not registered");
      },
    });
    await start({ reason: "startup" }, {
      sessionManager: { getSessionId: () => process.env.YOLOCTL_PI_RESUME_ID + "-manual" },
    });
  `], { env: { ...process.env, YOLOCTL_PI_RESUME_ID: requested, YOLOCTL_PI_RESUME_FLAG: "yoloctl-pi-resume-fixture", YOLOCTL_PI_RECIPE_BINDING: "" }, encoding: "utf8" });
  assert.ifError(substitute.error);
  assert.equal(substitute.status, 1, substitute.stderr);
  assert.ok(substitute.stderr.split("\n").includes(
    "yoloctl: could not verify the saved Pi conversation. Use yoloctl box restart with --new-session to start fresh.",
  ));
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

  const idA = "0f8fad5b-d9cb-469f-a165-70867728950e";
  const idB = "7c9e6679-7425-40de-944b-e07fc1f90ae7";
  const pathA = join(dir, "a.jsonl");
  const pathB = join(dir, "b.jsonl");
  const a = { sessionManager: { getSessionId: () => idA, getSessionFile: () => pathA } };
  const b = { sessionManager: { getSessionId: () => idB, getSessionFile: () => pathB } };
  async function starts() {
    return (await readFile(events, "utf8")).split("\n").filter(Boolean).map(line => JSON.parse(line));
  }
  await emit("session_start", { reason: "startup" }, a);
  await emit("context", {}, a);
  assert.deepEqual(await starts(), [], "an in-memory launch has no saved ID");
  const hashA = (await report()).session;
  await writeFile(pathA, "private user message\n");
  await emit("context", {}, a);
  const savedA = { hook_event_name: "SessionStart", session_id: idA, source: "startup" };
  assert.deepEqual(await starts(), [savedA], "the first saved user message is enough");
  await emit("context", {}, a);
  await emit("session_shutdown", {}, a);
  await emit("session_start", { reason: "new" }, b);
  assert.notEqual((await report()).session, hashA, "an empty /new immediately updates the foreground");
  assert.deepEqual(await starts(), [savedA], "the empty /new leaves the saved target alone");
  await writeFile(pathB, "another private message\n");
  await emit("context", {}, a);
  assert.deepEqual(await starts(), [savedA], "an old callback cannot publish the new session");
  await emit("context", {}, b);
  const savedB = { hook_event_name: "SessionStart", session_id: idB, source: "clear" };
  assert.deepEqual(await starts(), [savedA, savedB]);
  await emit("session_shutdown", {}, b);
  await emit("session_start", { reason: "resume" }, a);
  assert.deepEqual(await starts(), [savedA, savedB, { ...savedA, source: "resume" }], "saved selections stay ordered");
  assert.ok(!(await readFile(events, "utf8")).includes("private"));
  assert.ok(!JSON.stringify(await report()).includes(idA), "the recipe snapshot keeps the fingerprint");

  const notices = [];
  const listen = commands.get("airc-listen").handler;
  const listening = id => ({ ...context(id), ui: { notify: message => notices.push(message) } });
  const verifyWake = async mode => {
    const live = JSON.parse(await readFile(lease, "utf8"));
    assert.deepEqual(live.args.slice(0, -1), ["subscribe", "space", "--wake", mode, "--sink-timeout", "0", "--", "node", sink]);
    if (process.argv[2]) assert.equal(live.store, await readFile(selector, "utf8"));
    assert.equal((await report()).listener_pid, live.pid);
    assert.match(notices.at(-1), new RegExp("wake=" + mode));
    return live.pid;
  };
  await emit("session_shutdown");
  process.env.AIRC_DELIVERY_WAKE = "mentions";
  const original = listening("original");
  await emit("session_start", {}, original);
  try {
    if (process.argv[2]) {
      await listen("", original);
      assert.match(notices.at(-1), /AIRC listener could not start/);
      await assert.rejects(readFile(lease), { code: "ENOENT" });
      await writeFile(selector, join(dir, "first-member"));
    }
    await writeFile(pending, "");
    await listen("", original);
    assert.match(notices.at(-1), /pending delivery/);
    await assert.rejects(readFile(lease), { code: "ENOENT" });
    await unlink(pending);
    await listen("all", original);
    assert.match(notices.at(-1), /Use \/airc-listen/);
    await assert.rejects(readFile(lease), { code: "ENOENT" });
    await listen("", original);
    const pid = await verifyWake("mentions");
    await listen("messages", original);
    assert.match(notices.at(-1), /already has an AIRC listener/);
    assert.equal(JSON.parse(await readFile(lease, "utf8")).pid, pid);
  } finally {
    await emit("session_shutdown");
  }
  await assert.rejects(readFile(lease), { code: "ENOENT" });
  const replacement = listening("replacement");
  await emit("session_start", { reason: "new" }, replacement);
  try {
    if (process.argv[2]) await writeFile(selector, join(dir, "second-member"));
    // The existing process still has its worker default after /new.
    await listen("messages", replacement);
    await verifyWake("messages");
  } finally {
    await emit("session_shutdown");
  }
  await assert.rejects(readFile(lease), { code: "ENOENT" });
  process.env.AIRC_DELIVERY_WAKE = "messages";
  await emit("session_start", { reason: "startup" }, replacement);
  try {
    await listen("", replacement);
    await verifyWake("messages");
  } finally {
    await emit("session_shutdown");
  }
  await assert.rejects(readFile(lease), { code: "ENOENT" });
} finally {
  await rm(dir, { recursive: true, force: true });
}
