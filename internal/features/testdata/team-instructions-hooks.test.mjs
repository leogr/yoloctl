import assert from "node:assert/strict";
import childProcess from "node:child_process";
import { copyFileSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { syncBuiltinESMExports } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { test } from "node:test";

import loadOpenCodeFacts from "../../../assets/team/instructions-v1/hooks/opencode.mjs";

const hooks = new URL("../../../assets/team/instructions-v1/hooks/", import.meta.url);

const reminder = [
  '<reminder source="yolo-team">',
  "Team files changed since you last read them:",
  "- .yolo-team/TEAM.md",
  "Read each one before your next action.",
  "</reminder>",
].join("\n");

function factsFixture(t, adapter) {
  const selector = process.env.YOLOCTL_TEAM_SELECTOR;
  process.env.YOLOCTL_TEAM_SELECTOR = "/usr/local/share/yoloctl/prompt/coder/facts.json";
  const fixture = { revision: 1, calls: [], next: undefined };
  const helper = t.mock.method(childProcess, "spawnSync", (program, argv, options) => {
    assert.equal(program, "/opt/yoloctl/box-programs/yolo-team");
    assert.deepEqual(argv, ["facts", "--hook", adapter]);
    assert.deepEqual(options.stdio, ["pipe", "pipe", "ignore"]);
    const input = JSON.parse(options.input);
    assert.deepEqual(Object.keys(input), ["session", "memory"]);
    fixture.calls.push(input);
    if (fixture.next) {
      const result = fixture.next;
      fixture.next = undefined;
      return result;
    }
    const memory = { opaque: [input.session, fixture.revision] };
    const text = input.memory?.opaque[1] === fixture.revision ? "" : reminder;
    return { status: 0, stdout: JSON.stringify({ memory, text }) };
  });
  syncBuiltinESMExports();
  t.after(() => {
    helper.mock.restore();
    syncBuiltinESMExports();
    if (selector === undefined) delete process.env.YOLOCTL_TEAM_SELECTOR;
    else process.env.YOLOCTL_TEAM_SELECTOR = selector;
  });
  return fixture;
}

test("OpenCode keeps user parts and appends reminders only when due", async t => {
  const fixture = factsFixture(t, "opencode");
  const home = "ses_0123456789abCdEf0123456789";
  const other = "ses_0123456789abCdEf0123456780";
  const msg = "msg_0123456789abCdEf0123456789";
  const plugin = await loadOpenCodeFacts();
  const part = Object.freeze({ id: "prt_0123456789abCdEf0123456789", messageID: msg, sessionID: home, type: "text", text: "[airc id=fixture] @coder" });
  const parts = Object.freeze([part]);
  function submit(sessionID = home, message = { id: msg, system: "Earlier system text" }, target = plugin) {
    target["chat.message"]({ sessionID, messageID: msg }, { message, parts });
    return message.system;
  }

  assert.equal(submit(), "Earlier system text\n\n" + reminder);
  assert.equal(submit(other, { id: msg }), reminder);
  assert.equal(submit(home, { id: msg }), undefined);
  assert.deepEqual(fixture.calls.slice(0, 3), [
    { session: home, memory: null },
    { session: other, memory: null },
    { session: home, memory: { opaque: [home, 1] } },
  ]);

  plugin.event({ event: { type: "session.compacted", properties: { sessionID: other } } });
  assert.equal(submit(home, { id: msg }), undefined);
  assert.equal(submit(other, { id: msg }), reminder);
  assert.equal(submit(other, { id: msg }), undefined);

  plugin.event({ event: { type: "tui.session.select", properties: { sessionID: home } } });
  assert.equal(submit(other, { id: msg }), undefined);
  assert.equal(submit(home, { id: msg }), reminder);
  assert.equal(submit(home, { id: msg }), undefined);

  fixture.revision++;
  fixture.next = { status: 1, stdout: JSON.stringify({ memory: "must not adopt", text: "ignored" }) };
  assert.equal(submit(home, { id: msg }), undefined);
  fixture.next = { status: 0, stdout: "malformed output" };
  assert.equal(submit(home, { id: msg }), undefined);
  assert.equal(submit(home, Object.freeze({ id: msg })), undefined);
  assert.deepEqual(fixture.calls.at(-1), { session: home, memory: { opaque: [home, 1] } });
  assert.equal(submit(home, { id: msg }), reminder);

  fixture.next = { status: 0, stdout: JSON.stringify({ memory: { opaque: [home, 3] }, text: "" }) };
  assert.equal(submit(home, { id: msg }), undefined);
  fixture.revision++;
  assert.equal(submit(home, { id: msg }), undefined);
  assert.deepEqual(fixture.calls.at(-1), { session: home, memory: { opaque: [home, 3] } });

  assert.equal(submit(home, { id: msg }, await loadOpenCodeFacts()), reminder);

  const calls = fixture.calls.length;
  assert.equal(submit("", { id: msg }), undefined);
  assert.equal(submit("invalid", { id: msg }), undefined);
  delete process.env.YOLOCTL_TEAM_SELECTOR;
  assert.equal(submit(home, { id: msg }), undefined);
  assert.equal(fixture.calls.length, calls);
  assert.strictEqual(parts[0], part);
});

test("Pi appends stable text on user and custom starts and resets the selected session", async t => {
  const fixture = factsFixture(t, "pi");
  const dir = mkdtempSync(join(tmpdir(), "yoloctl-team-pi-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const extension = join(dir, "pi.mjs");
  const stable = "team-text fixture\n";
  copyFileSync(new URL("pi.mjs", hooks), extension);
  writeFileSync(join(dir, "AGENTS.md"), stable);
  const { default: load } = await import(pathToFileURL(extension).href);
  const handlers = new Map();
  load({ on: (event, handler) => handlers.set(event, handler) });
  const home = { sessionManager: { getSessionId: () => "b025745b-fec1-4d96-b835-447178c6b891" } };
  const other = { sessionManager: { getSessionId: () => "b025745b-fec1-4d96-b835-447178c6b892" } };
  const reminderResult = { message: { customType: "team-facts", content: reminder, display: false } };
  function start(ctx = home, messageType = "user", previous = "Project and personal text") {
    const systemPromptOptions = { appendSystemPrompt: previous, forceSystemPrompt: undefined };
    const result = handlers.get("before_agent_start")({ messageType, systemPromptOptions }, ctx);
    assert.deepEqual(systemPromptOptions, {
      appendSystemPrompt: previous ? previous + "\n\n" + stable : stable,
      forceSystemPrompt: undefined,
    });
    return result;
  }

  assert.equal(start(home, "custom"), undefined);
  assert.equal(fixture.calls.length, 0);
  assert.deepEqual(start(home, "user", ""), reminderResult);
  assert.equal(start(), undefined);
  assert.deepEqual(start(other), reminderResult);
  assert.equal(start(), undefined);
  handlers.get("session_compact")({}, other);
  assert.equal(start(), undefined);
  assert.deepEqual(start(other), reminderResult);
  handlers.get("session_start")({ reason: "resume" }, home);
  assert.equal(start(home, "custom"), undefined);
  fixture.next = { status: 0, stdout: "" };
  assert.equal(start(), undefined);
  assert.deepEqual(start(), reminderResult);
  assert.equal(start(), undefined);

  const calls = fixture.calls.length;
  assert.equal(start({ sessionManager: { getSessionId: () => "invalid" } }), undefined);
  delete process.env.YOLOCTL_TEAM_SELECTOR;
  assert.equal(start(), undefined);
  assert.equal(fixture.calls.length, calls);
});

test("Antigravity registers native start and pre-invocation hooks", () => {
  const config = JSON.parse(readFileSync(new URL("agy-hooks.json", hooks), "utf8"));
  const invoke = [{ type: "command", command: "exec /opt/yoloctl/box-programs/yolo-team facts --hook agy" }];
  assert.deepEqual(Object.values(config), [{ SessionStart: invoke, PreInvocation: invoke }]);
});
