import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { watch } from "node:fs";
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
  const reportWriter = join(dir, "report-writer");
  const reports = join(dir, "reports");
  process.env.PI_TEST_REPORTS = reports;
  await writeFile(reports, "");
  await writeFile(reportWriter, `#!/usr/bin/env node
const fs = require("node:fs");
fs.appendFileSync(process.env.PI_TEST_REPORTS, fs.readFileSync(0, "utf8") + "\\n");
`, { mode: 0o700 });
  const observer = join(dir, "pi-recipe-observe.mjs");
  await writeFile(observer, source.replace(guestPath, JSON.stringify(snapshot)).replace(guestWriter, JSON.stringify(writer)).replace('"/usr/local/libexec/yoloctl/agent-observe-pi"', JSON.stringify(reportWriter)));
  const listener = await readFile(process.argv[2] ?? new URL("../pi-airc-listener.mjs", import.meta.url), "utf8");
  const sink = join(dir, "sink.mjs");
  const lease = join(dir, "lease");
  const selector = join(dir, "selected-store");
  const airc = join(dir, "airc");
  await writeFile(sink, await readFile(new URL("../opencode-delivery-sink.mjs", import.meta.url), "utf8"));
  const listenerModule = join(dir, "pi-airc-listener.mjs");
  await writeFile(listenerModule, listener.replace(
    '"/usr/local/share/yoloctl/opencode-chat-delivery/sink.mjs"', JSON.stringify(sink)).replace(
    '"/usr/local/lib/airc/bin/airc"', JSON.stringify(airc)));
  await writeFile(airc, await readFile(new URL("./pi-airc-fake.cjs", import.meta.url), "utf8"), { mode: 0o700 });
  process.env.PI_FAKE_AIRC_DIR = dir;
  process.env.PATH = dir + ":" + process.env.PATH;
  process.env.YOLOCTL_CHAT_CONFIG = "/var/lib/yoloctl/box-data/chat-member/client.toml";
  process.env.YOLOCTL_PI_RECIPE_BINDING = "a".repeat(64);
  process.env.YOLOCTL_AGENT_GEN = "7";
  delete process.env.YOLOCTL_AGENT_LAUNCH;
  delete process.env.YOLOCTL_PI_RESUME_ID;
  delete process.env.YOLOCTL_PI_RESUME_FLAG;
  const handlers = new Map();
  const commands = new Map();
  const sent = [];
  const pi = {
    on(event, handler) {
      if (!handlers.has(event)) handlers.set(event, []);
      handlers.get(event).push(handler);
    },
    registerCommand(name, command) { commands.set(name, command); },
    sendUserMessage(text, options) {
      sent.push({ text, options });
      void writeFile(join(dir, "delivered"), "");
    },
  };
  (await import(pathToFileURL(observer))).default(pi);
  const context = id => ({ sessionManager: { getSessionId: () => id } });
  const requested = "0f8fad5b-d9cb-469f-a165-70867728950e";
  const substitute = spawnSync(process.execPath, ["--input-type=module", "-e", `
    import observe from ${JSON.stringify(pathToFileURL(observer).href)};
    const starts = [];
    observe({
      on(event, handler) { if (event === "session_start") starts.push(handler); },
      registerFlag(name) {
        if (name !== "yoloctl-pi-resume-fixture" || starts.length === 0) throw new Error("Pi validator was not registered");
      },
    });
    for (const start of starts) await start({ reason: "startup" }, {
      sessionManager: { getSessionId: () => process.env.YOLOCTL_PI_RESUME_ID + "-manual" },
    });
  `], { env: { ...process.env, YOLOCTL_PI_RESUME_ID: requested, YOLOCTL_PI_RESUME_FLAG: "yoloctl-pi-resume-fixture", YOLOCTL_PI_RECIPE_BINDING: "" }, encoding: "utf8" });
  assert.ifError(substitute.error);
  assert.equal(substitute.status, 1, substitute.stderr);
  assert.ok(substitute.stderr.split("\n").includes(
    "yoloctl: could not verify the saved Pi conversation. Use yoloctl box restart with --agent-session=new to request a new one.",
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
  await emit("agent_end", { messages: [refusal] });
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
  await emit("agent_end", { messages: [refusal] });
  await emit("session_tree", { oldLeafId: "failed", newLeafId: null });
  await emit("agent_settled", { aborted: false });
  assert.equal((await report()).failure, undefined, "late settlement cannot restore a departed branch's failure");

  await emit("agent_start");
  await emit("turn_start");
  await emit("agent_end", { messages: [refusal] });
  await emit("agent_settled", { aborted: false });
  assert.equal((await report()).failure?.code, "anthropic_refusal");
  await emit("agent_start");
  assert.equal((await report()).failure, undefined, "fresh activity clears the failure");
  await emit("turn_start");
  await emit("agent_end", { messages: [refusal] });
  await emit("turn_start");
  await emit("agent_end", { messages: [refusal, { ...refusal, stopReason: "stop", rawStopReason: "end_turn" }] });
  await emit("agent_settled", { aborted: false });
  assert.equal((await report()).failure, undefined, "a successful retry supersedes the failed attempt");

  await emit("agent_start");
  await emit("turn_start");
  await emit("agent_end", { messages: [refusal] });
  await emit("agent_settled", { aborted: true });
  assert.equal((await report()).failure, undefined, "cancellation does not carry a refusal");

  await emit("agent_start");
  await emit("turn_start");
  await emit("agent_end", { messages: [{ ...refusal, api: "openai-responses" }] });
  await emit("agent_settled", { aborted: false });
  row = await report();
  assert.ok(row.failure?.at, "an unclassified error has failure evidence");
  assert.equal(row.failure.code, undefined, "only the qualified provider path carries the code");

  await emit("agent_start");
  await emit("turn_start");
  await emit("agent_end", { messages: [refusal] });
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
  const a = { model: { id: "picker-model", provider: "anthropic" }, thinkingLevel: "high", sessionManager: { getSessionId: () => idA, getSessionFile: () => pathA } };
  const b = { sessionManager: { getSessionId: () => idB, getSessionFile: () => pathB } };
  async function starts() {
    return (await readFile(events, "utf8")).split("\n").filter(Boolean).map(line => JSON.parse(line));
  }
  await emit("session_start", { reason: "startup" }, a);
  await emit("context", {}, a);
  assert.deepEqual(await starts(), [], "an in-memory launch has no saved ID");
  const readReports = async () => (await readFile(reports, "utf8")).split("\n").filter(Boolean).map(line => JSON.parse(line));
  assert.deepEqual((await readReports()).at(-1), { event: "statusline", session_id: idA, provider: "anthropic", model: "picker-model", effort: "high" });
  a.thinkingLevel = "off";
  await emit("thinking_level_select", {}, a);
  assert.deepEqual((await readReports()).at(-1), { event: "statusline", session_id: idA, provider: "anthropic", model: "picker-model", effort: "off" });
  await emit("agent_start", {}, a);
  const executed = { ...refusal, model: "executed-model", stopReason: "stop", rawStopReason: "end_turn" };
  await emit("turn_start", {}, a);
  await emit("turn_end", { message: refusal }, a);
  await emit("agent_end", { messages: [refusal, executed] }, a);
  await emit("agent_settled", { aborted: false }, a);
  assert.deepEqual((await readReports()).at(-1), { event: "pi_settled", session_id: idA, state: "idle", turn_model: "executed-model", turn_provider: "anthropic" });
  assert.ok(!(await readFile(reports, "utf8")).includes("private"));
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
  const noticeWaiters = new Set();
  let editorText = "";
  // What Pi shows an extension: compacting is busy without a run's signal.
  const piState = { model: {}, idle: true, signal: undefined, onIdle: undefined };
  const askers = new Set();
  const ask = () => { for (const asked of askers) asked(); };
  const untilAsked = times => new Promise(resolve => {
    const asked = () => {
      if (--times > 0) return;
      askers.delete(asked);
      resolve();
    };
    askers.add(asked);
  });
  const terminalInputs = new Set();
  const listen = commands.get("airc-listen").handler;
  const listening = id => ({
    ...context(id),
    get model() {
      ask();
      return piState.model;
    },
    get signal() { return piState.signal; },
    isIdle: () => {
      ask();
      piState.onIdle?.();
      return piState.idle;
    },
    hasPendingMessages: () => false,
    ui: {
      notify: message => {
        notices.push(message);
        for (const wake of noticeWaiters) wake();
      },
      onTerminalInput: handler => {
        terminalInputs.add(handler);
        return () => terminalInputs.delete(handler);
      },
      getEditorText: () => editorText,
    },
  });
  const untilNotice = text => new Promise(resolve => {
    const check = () => {
      if (notices.at(-1) !== text) return;
      noticeWaiters.delete(check);
      resolve();
    };
    noticeWaiters.add(check);
    check();
  });
  // The shipped sink run by someone other than this subscriber or store.
  const foreignSink = (socket, env, text) => new Promise(resolve => {
    const child = spawn(process.execPath, [sink, socket], { stdio: ["pipe", "ignore", "pipe"], env: { ...process.env, ...env } });
    let stderr = "";
    child.stderr.on("data", chunk => stderr += chunk);
    child.stdin.end(text);
    child.on("close", code => resolve({ code, stderr }));
  });
  const calls = async name => (await readFile(join(dir, name), "utf8").catch(() => "")).split("\n").filter(Boolean);
  // Resolves once check passes, rechecking on each change in the fixture's
  // directory; no timed polling. The watch does not keep Node running: when the
  // subscriber has ended and check can no longer pass, Node names this wait and
  // exits instead of hanging.
  const until = check => new Promise((resolve, reject) => {
    const settle = () => void check().then(ok => {
      if (!ok) return;
      watcher.close();
      resolve();
    }, reject);
    const watcher = watch(dir, { persistent: false }, settle);
    settle();
  });
  // Each status read since `from`, the preflight and every poll, uses the
  // store the installed extension selected.
  const statusReads = async () => (await calls("status-calls")).length;
  const verifyWake = async (mode, from) => {
    const live = JSON.parse(await readFile(lease, "utf8"));
    assert.deepEqual(live.args.slice(0, -1), ["subscribe", "space", "--wake", mode, "--sink-timeout", "0", "--", "node", sink]);
    const store = process.argv[2] ? await readFile(selector, "utf8") : undefined;
    assert.equal(live.store, store);
    const reads = (await calls("status-calls")).slice(from);
    assert.ok(reads.length >= 2, "a preflight and a registration poll");
    assert.deepEqual(reads, reads.map(() => `status ${store ?? "default"}`));
    const row = await report();
    assert.equal(row.listener_pid, live.pid);
    assert.equal(row.listener_since, live.since);
    assert.match(notices.at(-1), new RegExp("wake=" + mode));
    return live.pid;
  };

  // The same status cases as the Codex resume helper and the recipe.
  const { parseAIRCStatus } = await import(pathToFileURL(listenerModule));
  const P = "7e9f4b0d-505d-497b-8547-86c2f887dca6";
  const N = "22222222-2222-4222-8222-222222222222";
  const pendingRow = id => `delivery: cursor=7 pending=${id} since=2026-12-17T10:00:00.000Z events=8..10 last=none`;
  const skippedRow = `delivery: cursor=7 pending=${N} since=2026-12-17T10:00:01.000Z events=8..10 last=${P} skipped=2026-12-17T10:00:01.000Z`;
  const header = "connected; pi(test); epoch=fixture; unread=0\nconnected; no automatic reconnect or resend\n";
  const status = (delivery, waiter = "none", consumer = "none") =>
    `${header}${delivery}\nwaiter: ${waiter}\ndelivery consumer: ${consumer}\n`;
  const live = "subscribe pid=51 since=2026-12-11T00:00:00.001Z last_request=2026-12-11T00:00:00.001Z wake=mentions max-bytes=8192 wrap=off min-interval=0";
  for (const [delivery, pending] of [
    ["delivery: unused", false],
    ["delivery: cursor=3 pending=none last=none", false],
    [pendingRow(P), true],
    [skippedRow, true],
    [`delivery: cursor=10 pending=none last=${N} accepted=2026-12-17T10:00:02.000Z`, false],
    [`delivery: cursor=7 pending=${P} since=2026-12-17T10:00:00.000Z events=8..10 receipt-scope=${N} received=none last=none\n` +
      `delivery receipt: hold=none last=${N} released=accepted at=2026-12-17T09:00:00.000Z received=none`, true],
  ]) {
    assert.deepEqual(parseAIRCStatus(status(delivery)),
      { state: "connected", account: "test", pending, waiter: false, consumer: null }, delivery);
  }
  assert.deepEqual(parseAIRCStatus(status(pendingRow(P), "none", live)).consumer,
    { kind: "subscribe", pid: 51, since: "2026-12-11T00:00:00.001Z", wake: "mentions" }, "an occupied client keeps its owner");
  assert.equal(parseAIRCStatus(status(pendingRow(P), "armed wake=mentions since=2026-12-11T00:00:00.000Z deadline=2026-12-11T00:01:00.000Z")).waiter, true);
  const stopped = "stopped; pi(test); epoch=fixture; unread=0\nPrevious connection ended without a recorded shutdown; inspect pending send receipts before retrying.\n" +
    pendingRow(P) + "\nReconnect explicitly: airc connect SESSION --config FILE. Nothing will be resent.\nwaiter: unknown (worker not running)\n";
  assert.deepEqual(parseAIRCStatus(stopped), { state: "stopped", account: "test" });
  const good = "delivery: cursor=1 pending=none last=none";
  for (const text of [
    ...[
      "cursor=1 pending=batch", "cursor=1 pending=held last=none", "cursor=1 pending= last=none",
      `cursor=1 pending=${P.toUpperCase()}`, `cursor=1 pending=none pending=${P}`, `cursor=1 pending=${P} pending=none`,
      `cursor=1 pending=${P} pending=${P}`, "cursor=1 xpending=none last=none", `cursor=1 pending_id=${P} last=none`,
      "cursor=1 last=pending=none", "cursor=1 last=none", "unused cursor=1 pending=none", "cursor=1 pending=none unused",
      "pending=none cursor=1", "cursor=x pending=none", "cursor=1 cursor=1 pending=none", "cursor=1  pending=none", "",
    ].map(delivery => status("delivery: " + delivery)),
    status(`delivery: cursor=1 pending=batch\n${good}`),
    status(`${good}\n${good}`),
    status(good, "unknown (worker unavailable)"),
    status(good, "none\nwaiter: none"),
    status(good, "none", "none\ndelivery consumer: none"),
    status(good, "none", live.replace("pid=51", "pid=51 pid=52")),
    status(good, "none", live.replace(" last_request=", " since=2026-12-11T00:00:00.002Z last_request=")),
    status(good, "none", live.replace("wake=mentions", "wake=mentions wake=messages")),
    status(good, "none", live.replace("pid=51", "pid=unknown")),
    `${header}${good}\nwaiter: none\n`,
    `${header}waiter: none\ndelivery consumer: none\n`,
    status(good).replace("pi(test)", "pi()"),
    status(good).split("\n").slice(1).join("\n"),
    "! Session is starting/stopping or unavailable; saved state follows.\nunavailable; pi(test); epoch=fixture; unread=0\nwaiter: unknown (worker unavailable)\n",
    "",
    // A second identity, or a malformed listener row before a good one.
    ...["stopped; pi(other); epoch=other; unread=0", "connected; pi(other); epoch=other; unread=0",
      "connected; pi(test); epoch=again; unread=0", "unavailable; pi(test); epoch=other; unread=0",
      "delivery:", "delivery:pending=broken", "waiter:none", "delivery consumer:none",
    ].map(line => `${header}${line}\n${pendingRow(P)}\nwaiter: none\ndelivery consumer: none\n`),
    // The listener reports this time unchanged; it must be a real time.
    ...["1", "2026-02-31T12:00:00Z", "2025-02-29T00:00:00Z", "2026-12-17T24:00:00Z", "2026-12-17T21:43:45+24:00",
      "2026-12-17 21:43:45Z", "2026-12-17T21:43:45", ""].map(since =>
      status(good, "none", live.replace("since=2026-12-11T00:00:00.001Z", "since=" + since))),
  ]) {
    assert.deepEqual(parseAIRCStatus(text), { state: "invalid" }, text);
  }
  for (const since of ["2026-12-17T21:43:45Z", "2024-02-29T00:00:00.123456789Z", "2026-12-17T21:43:45+02:00"]) {
    assert.equal(parseAIRCStatus(status(good, "none", live.replace("since=2026-12-11T00:00:00.001Z", "since=" + since))).consumer.since, since);
  }

  const occupiedClient = "another listener owns this client. Leave it running.";
  const stoppedClient = 'the client is stopped. Run airc connect space --config "$YOLOCTL_CHAT_CONFIG" in this box.';
  const invalidStatus = "the client returned invalid listener status. Ask the space operator to restore the enrolled client.";
  await emit("session_shutdown");
  process.env.AIRC_DELIVERY_WAKE = "mentions";
  const original = listening("original");
  await emit("session_start", {}, original);
  try {
    if (process.argv[2]) {
      // The selector's own diagnostic stays out of the notice.
      await listen("", original);
      assert.equal(notices.at(-1), "AIRC listener could not start: " + invalidStatus);
      await assert.rejects(readFile(lease), { code: "ENOENT" });
      await writeFile(selector, join(dir, "first-member"));
    }
    const refused = async message => {
      await listen("", original);
      assert.equal(notices.at(-1), "AIRC listener could not start: " + message);
      await assert.rejects(readFile(lease), { code: "ENOENT" });
      assert.deepEqual(await calls("subscribe-calls"), [], message);
    };
    // A malformed pending value is never reduced to a boolean.
    for (const delivery of ["delivery: cursor=1 pending=held", "delivery: cursor=1 pending=batch"]) {
      await writeFile(join(dir, "delivery"), delivery);
      await refused(invalidStatus);
    }
    // Stopped or occupied takes precedence over a pending batch.
    await writeFile(join(dir, "delivery"), pendingRow(P));
    for (const [mode, message] of [
      ["stopped", stoppedClient], ["fail-stopped", stoppedClient], ["fail-stopped-stderr", invalidStatus],
      ["fail", invalidStatus], ["unknown-waiter", invalidStatus], ["occupied", occupiedClient], ["waiter", occupiedClient],
    ]) {
      await writeFile(join(dir, "mode"), mode);
      await refused(message);
    }
    await unlink(join(dir, "mode"));
    await listen("all", original);
    assert.match(notices.at(-1), /Use \/airc-listen/);
    await assert.rejects(readFile(lease), { code: "ENOENT" });

    // With P pending, the subscriber starts once and its first notice N
    // reaches Pi before the registration poll returns.
    const notice = `[airc id=${N} session=space events=0]\n` +
      "! delivery settings: account=test nick=pi wake=mentions max-bytes=8192 wrap=off min-interval=0\n" +
      `! Skipped pending batch ${P}. Use airc show space REF for each reference. m:fixtureNoticeRef000001\n`;
    await writeFile(join(dir, "first"), notice);
    await writeFile(join(dir, "first-delivery"), skippedRow);
    await writeFile(join(dir, "hold"), "");
    let from = await statusReads();
    await listen("", original);
    const pid = await verifyWake("mentions", from);
    assert.equal((await calls("subscribe-calls")).length, 1);
    assert.deepEqual(sent, [{ text: notice, options: { deliverAs: "followUp" } }]);
    // While N waits for Pi, its editor-restoration hook stays installed; it
    // is removed only when the hand-off settles. Each check runs after every
    // queued continuation of the event, so an early release would show.
    const settled = () => new Promise(resolve => setImmediate(resolve));
    assert.equal(terminalInputs.size, 1, "N is waiting for Pi");
    for (const [message, ctx] of [
      [{ role: "assistant", content: notice }, original],
      [{ role: "user", content: notice + "edited" }, original],
      [{ role: "user", content: notice }, listening("other")],
    ]) {
      await emit("message_start", { message }, ctx);
      await settled();
      assert.equal(terminalInputs.size, 1, `${message.role} event released N`);
    }
    await listen("messages", original);
    assert.match(notices.at(-1), /already has an AIRC listener/);
    assert.deepEqual(await calls("sink-exits"), [], "N stays unacknowledged");
    await emit("message_start", { message: { role: "user", content: [{ type: "text", text: notice }] } }, original);
    await until(async () => (await calls("sink-exits")).length === 1);
    assert.equal(terminalInputs.size, 0, "the matching event settled N");
    assert.deepEqual(await calls("sink-exits"), [`${N} 0`]);
    // A later mention uses the same subscription.
    const mentionID = "33333333-3333-4333-8333-333333333333";
    const mention = `[airc id=${mentionID} session=space]\nm:fixtureMentionRef00001 #dev lead(mlead): @pi next\n`;
    await writeFile(join(dir, "next"), mention);
    process.kill(pid, "SIGUSR1");
    await until(async () => sent.length === 2);
    assert.equal(sent[1].text, mention);
    await emit("message_start", { message: { role: "user", content: mention } }, original);
    await until(async () => (await calls("sink-exits")).length === 2);
    assert.deepEqual(await calls("sink-exits"), [`${N} 0`, `${mentionID} 0`]);
    const running = JSON.parse(await readFile(lease, "utf8"));
    assert.equal(running.pid, pid);
    assert.equal((await calls("subscribe-calls")).length, 1);
    assert.ok(!notices.some(n => n.includes("private") || n.includes(P)), "no client output reaches a notice");

    // Only this subscriber, for this store, can hand Pi a batch.
    const leaf = join(running.store ?? "/var/lib/yoloctl/box-data/airc", "space");
    const socket = running.args.at(-1);
    const foreign = `[airc id=44444444-4444-4444-8444-444444444444 session=space]\nforeign\n`;
    for (const env of [
      { AIRC_SUBSCRIBER_PID: "1", AIRC_DELIVERY_STATE_DIR: leaf },
      { AIRC_SUBSCRIBER_PID: String(pid), AIRC_DELIVERY_STATE_DIR: "/elsewhere/space" },
    ]) {
      const { code, stderr } = await foreignSink(socket, env, foreign);
      assert.equal(code, 1);
      assert.match(stderr, /no longer owns this AIRC delivery/);
    }
    assert.equal(sent.length, 2, "a foreign hand-off never reaches Pi");

    // Editor restoration fails the hand-off; the subscriber then ends, keeps
    // the batch pending and is not restarted.
    const restoredID = "55555555-5555-4555-8555-555555555555";
    const restored = `[airc id=${restoredID} session=space]\nm:fixtureRestoreRef00001 #dev lead(mlead): @pi again\n`;
    await writeFile(join(dir, "next"), restored);
    process.kill(pid, "SIGUSR1");
    await until(async () => sent.length === 3);
    editorText = restored;
    for (const handler of terminalInputs) handler();
    await untilNotice("AIRC listener ended. Inspect airc status space before calling /airc-listen again.");
    editorText = "";
    assert.deepEqual(await calls("sink-exits"), [`${N} 0`, `${mentionID} 0`, `${restoredID} 1`]);
    await assert.rejects(readFile(lease), { code: "ENOENT" });
    assert.equal((await calls("subscribe-calls")).length, 1, "no restart loop");
    assert.equal((await report()).listener_pid, undefined);

    // A registration with this PID and wake but no real time is not success.
    for (const name of ["first", "first-delivery", "hold"]) await unlink(join(dir, name));
    for (const [at, since] of ["1", "2026-02-31T12:00:00Z"].entries()) {
      await writeFile(join(dir, "since"), since);
      const shown = notices.length;
      await listen("", original);
      assert.deepEqual(notices.slice(shown), ["AIRC listener could not start: the named AIRC client changed while arming"], since);
      assert.equal((await calls("subscribe-calls")).length, 2 + at, "one subscriber, then stopped");
      await assert.rejects(readFile(lease), { code: "ENOENT" });
      assert.equal((await report()).listener_pid, undefined);
    }
    await unlink(join(dir, "since"));
    // The same account must answer every status sample while arming.
    await writeFile(join(dir, "mode"), "account");
    await listen("", original);
    assert.equal(notices.at(-1), "AIRC listener could not start: the named AIRC client changed while arming");
    await assert.rejects(readFile(lease), { code: "ENOENT" });
    await unlink(join(dir, "mode"));

    // Losing the session fails an in-flight hand-off.
    from = await statusReads();
    await listen("", original);
    const second = await verifyWake("mentions", from);
    const lostID = "66666666-6666-4666-8666-666666666666";
    await writeFile(join(dir, "next"), `[airc id=${lostID} session=space]\nlost\n`);
    process.kill(second, "SIGUSR1");
    await until(async () => sent.length === 4);
    await emit("session_shutdown");
    assert.ok(!(await calls("sink-exits")).includes(`${lostID} 0`), "a lost session cannot acknowledge");
  } finally {
    await emit("session_shutdown");
  }
  await assert.rejects(readFile(lease), { code: "ENOENT" });
  const replacement = listening("replacement");
  const settledTurn = () => new Promise(resolve => setImmediate(resolve));
  notices.push("before /new");
  await emit("session_start", { reason: "new" }, replacement);
  try {
    // The listener of the old conversation started again by itself, in its mode.
    await untilNotice("Listening for AIRC in this conversation (wake=mentions).");
    await listen("mentions", replacement);
    assert.match(notices.at(-1), /already has an AIRC listener/);
    // Another mode replaces it, even one that differs from the launch setting.
    if (process.argv[2]) await writeFile(selector, join(dir, "second-member"));
    const from = await statusReads();
    await listen("messages", replacement);
    await verifyWake("messages", from);
    const subscriber = async () => JSON.parse(await readFile(lease, "utf8")).pid;

    // Pi refuses a prompt while it compacts or has no model. The batch waits,
    // reaches Pi once and leaves the subscriber ready for the next one.
    const before = sent.length;
    const reaches = (count, why) => Promise.race([
      until(async () => sent.length === count), untilAsked(50).then(() => assert.fail(why)),
    ]);
    const hand = async (digit, state) => {
      const id = `${digit.repeat(8)}-${digit.repeat(4)}-4${digit.repeat(3)}-8${digit.repeat(3)}-${digit.repeat(12)}`;
      const text = `[airc id=${id} session=space]\nbatch ${digit}\n`;
      Object.assign(piState, state);
      await writeFile(join(dir, "next"), text);
      process.kill(await subscriber(), "SIGUSR1");
      return { id, text };
    };
    const free = { model: {}, idle: true, signal: undefined };
    for (const [at, [digit, state, held]] of [
      ["1", { idle: false }, true],
      ["7", { model: undefined }, true],
      ["8", { idle: false, signal: {} }, false], // A running turn queues it.
      ["9", free, false],
    ].entries()) {
      const { id, text } = await hand(digit, state);
      if (held) {
        await Promise.race([untilAsked(3), until(async () => sent.length > before + at)]);
        assert.equal(sent.length, before + at, `batch ${digit} was sent while Pi refuses it`);
        // The same text from someone else cannot acknowledge a waiting batch.
        await emit("message_start", { message: { role: "user", content: text } }, replacement);
        assert.ok(!(await calls("sink-exits")).some(line => line.startsWith(id)));
        Object.assign(piState, free);
      }
      await reaches(before + at + 1, `batch ${digit} did not reach Pi`);
      assert.deepEqual(sent.at(-1), { text, options: { deliverAs: "followUp" } });
      await emit("message_start", { message: { role: "user", content: text } }, replacement);
      await until(async () => (await calls("sink-exits")).at(-1) === `${id} 0`);
      Object.assign(piState, free);
    }
    // A conversation that ends while its batch waits never hands it on.
    const { id: lostWaiting } = await hand("a", { idle: false });
    await untilAsked(3);
    await emit("session_shutdown");
    Object.assign(piState, free);
    await settledTurn();
    assert.equal(sent.length, before + 4, "a waiting batch outlived its conversation");
    // It can also end just as Pi becomes free.
    notices.push("before the last conversation");
    await emit("session_start", { reason: "new" }, replacement);
    await untilNotice("Listening for AIRC in this conversation (wake=messages).");
    let ended;
    const { id: lostAtEnd } = await hand("b", { onIdle: () => { ended ??= emit("session_shutdown"); } });
    await untilAsked(1);
    await settledTurn();
    await ended;
    piState.onIdle = undefined;
    assert.equal(sent.length, before + 4, "a batch reached Pi after its conversation ended");
    const exits = await calls("sink-exits");
    for (const id of [lostWaiting, lostAtEnd]) assert.ok(!exits.includes(`${id} 0`));
  } finally {
    await emit("session_shutdown");
  }
  await assert.rejects(readFile(lease), { code: "ENOENT" });
  // A new Pi process has no listener to keep.
  delete globalThis[Symbol.for("yoloctl.airc-listen")];
  process.env.AIRC_DELIVERY_WAKE = "messages";
  await emit("session_start", { reason: "startup" }, replacement);
  try {
    const from = await statusReads();
    await listen("", replacement);
    await verifyWake("messages", from);
  } finally {
    await emit("session_shutdown");
  }
  await assert.rejects(readFile(lease), { code: "ENOENT" });

  // A status read between the subscriber's first row and its registration
  // sees one complete row: the old one until the rename, then the new one,
  // and no owner until the lease is published.
  const exists = name => readFile(join(dir, name)).then(() => true, () => false);
  const statusNow = () => {
    const { stdout } = spawnSync(airc, ["status", "space"], { encoding: "utf8" });
    return { rows: stdout.split("\n").filter(line => line.startsWith("delivery: ")), parsed: parseAIRCStatus(stdout) };
  };
  const pendingNoOwner = { state: "connected", account: "test", pending: true, waiter: false, consumer: null };
  await writeFile(join(dir, "delivery"), pendingRow(P));
  await writeFile(join(dir, "first-delivery"), skippedRow);
  for (const name of ["row-written", "row-published"]) await writeFile(join(dir, `pause-${name}`), "");
  const subscriber = spawn(airc, ["subscribe", "space", "--wake", "mentions", "--", process.execPath, sink], { stdio: ["ignore", "ignore", "pipe"] });
  subscriber.stderr.pipe(process.stderr); // Not inherited: a child that outlives this driver must not hold its output open.
  const closed = new Promise(resolve => subscriber.on("close", resolve));
  try {
    for (const [point, row] of [["row-written", pendingRow(P)], ["row-published", skippedRow]]) {
      await until(async () => await exists(`paused-${point}`) || await exists("lease"));
      assert.ok(await exists(`paused-${point}`) && !(await exists("lease")), `the subscriber did not stop ${point}`);
      assert.deepEqual(statusNow(), { rows: [row], parsed: pendingNoOwner }, point);
      await unlink(join(dir, `pause-${point}`));
    }
    await until(() => exists("lease"));
    const registered = statusNow();
    assert.deepEqual(registered.rows, [skippedRow]);
    assert.equal(registered.parsed.consumer?.pid, subscriber.pid);
  } finally {
    subscriber.kill("SIGTERM");
    await closed;
  }
  await assert.rejects(readFile(lease), { code: "ENOENT" });
} finally {
  await rm(dir, { recursive: true, force: true });
}
