// A listener that runs in a Pi conversation must run again after the person
// starts, resumes or forks a conversation, or reloads Pi, in the same process.
// Pi 1.10.0 and 1.11.0 end the old extension instance (session_shutdown) and
// load a new one (session_start) for each of these.
// argv: the installed listener module.
import assert from "node:assert/strict";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { pathToFileURL } from "node:url";

const dir = await mkdtemp(join(tmpdir(), "pi-switch-"));
const at = name => join(dir, name);
let live;
try {
  const fixture = name => readFile(new URL(name, import.meta.url), "utf8");
  await writeFile(at("sink.mjs"), await fixture("../opencode-delivery-sink.mjs"));
  await writeFile(at("airc"), await fixture("./pi-airc-fake.cjs"), { mode: 0o700 });
  await writeFile(at("selected-store"), at("store"));
  const observer = (await fixture("../pi-recipe-observe.mjs"))
    .replace('"/run/yoloctl/agent/pi-recipe/session.json"', JSON.stringify(at("session.json")))
    .replace('"/usr/local/libexec/yoloctl/agent-observe"', '"/bin/true"');
  const listener = (await readFile(process.argv[2], "utf8"))
    .replace('"/usr/local/share/yoloctl/opencode-chat-delivery/sink.mjs"', JSON.stringify(at("sink.mjs")))
    .replace('"/usr/local/lib/airc/bin/airc"', JSON.stringify(at("airc")));
  Object.assign(process.env, {
    PI_FAKE_AIRC_DIR: dir, PATH: dir + ":" + process.env.PATH, AIRC_DELIVERY_WAKE: "mentions",
    YOLOCTL_CHAT_CONFIG: "/var/lib/yoloctl/box-data/chat-member/client.toml",
    YOLOCTL_PI_RECIPE_BINDING: "a".repeat(64), YOLOCTL_AGENT_GEN: "7",
  });

  let loads = 0;
  // Loads a new instance of the installed extension, as Pi does.
  async function open(reason, id) {
    if (reason === "startup") delete globalThis[Symbol.for("yoloctl.airc-listen")]; // A new process.
    const name = `listener-${++loads}.mjs`;
    await writeFile(at(name), listener);
    await writeFile(at(`observer-${loads}.mjs`), observer.replace("./pi-airc-listener.mjs", "./" + name));
    const handlers = new Map(), commands = new Map(), notices = [];
    (await import(pathToFileURL(at(`observer-${loads}.mjs`)))).default({
      on(event, handler) { handlers.set(event, [...handlers.get(event) ?? [], handler]); },
      registerCommand(command, { handler }) { commands.set(command, handler); },
      registerFlag() {}, sendUserMessage() {},
    });
    const ctx = {
      sessionManager: { getSessionId: () => id }, hasPendingMessages: () => false,
      model: {}, isIdle: () => true, signal: undefined,
      ui: { notify: text => notices.push(text), onTerminalInput: () => () => {}, getEditorText: () => "" },
    };
    const emit = async (event, payload) => { for (const h of handlers.get(event) ?? []) await h(payload, ctx); };
    await emit("session_start", { reason });
    return { notices, listen: args => commands.get("airc-listen")(args, ctx), close: why => emit("session_shutdown", { reason: why }) };
  }
  const reported = async () => JSON.parse(await readFile(at("session.json"), "utf8"));
  const calls = async name => (await readFile(at(name), "utf8").catch(() => "")).split("\n").length - 1;
  // Does not keep Node running: once no listener works any more, Node ends the
  // fixture as an unsettled await instead of polling for a lost listener.
  const poll = ms => sleep(ms, undefined, { ref: false });
  // The live conversation has read the ended subscriber's registration.
  async function waitsForOld(reads) {
    while (await calls("status-calls") < reads + 2) {
      assert.deepEqual(live.notices, [], "the old registration stopped the new listener");
      await poll(20);
    }
  }
  // The live subscriber's mode, once the extension's report names it.
  async function listening() {
    for (let i = 0; i < 600; i++) {
      const lease = JSON.parse(await readFile(at("lease"), "utf8").catch(() => "null"));
      const report = await reported();
      if (lease && report.listener_pid === lease.pid) return lease.args[3];
      await poll(100);
    }
    return "none";
  }

  const seen = {};
  for (const reason of ["resume", "fork", "reload", "new"]) {
    const subscribers = await calls("subscribe-calls");
    live = await open("startup", "original");
    await live.listen("messages");
    assert.equal(await listening(), "messages", `before ${reason}: ${live.notices}`);
    const ended = await readFile(at("lease"), "utf8");
    await live.close(reason);
    // The client can still list the ended subscriber for a moment.
    const slow = reason === "new" || reason === "fork";
    if (slow) await writeFile(at("lease"), ended);
    let reads = await calls("status-calls");
    live = await open(reason, reason === "reload" ? "original" : "other");
    if (slow) await waitsForOld(reads);
    if (reason === "fork") {
      // A second switch during that moment keeps the listener too.
      await live.close(reason);
      reads = await calls("status-calls");
      live = await open(reason, "third");
      await waitsForOld(reads);
    }
    if (slow) await rm(at("lease"));
    seen[reason] = await listening();
    assert.equal(await calls("subscribe-calls"), subscribers + 2, `${reason}: one subscriber before and one after`);
    await live.close("quit");
  }
  assert.deepEqual(seen, { resume: "messages", fork: "messages", reload: "messages", new: "messages" }, "the listener's mode after each switch");

  const unusable = () => writeFile(at("mode"), "unavailable");
  const usable = () => rm(at("mode"));
  // The live conversation has read more unusable answers and goes on.
  async function asksAgain() {
    const reads = await calls("status-calls");
    while (await calls("status-calls") < reads + 2) {
      assert.deepEqual(live.notices, [], "an unusable answer ended the listener");
      await sleep(20);
    }
  }
  async function listens() {
    live = await open("startup", "original");
    await live.listen("messages");
    assert.equal(await listening(), "messages", `before a switch: ${live.notices}`);
    return calls("subscribe-calls");
  }

  // The client gives no usable answer for a while: before the new subscriber
  // starts, also across a second switch.
  let subscribers = await listens();
  await live.close("new");
  await unusable();
  live = await open("new", "other");
  await asksAgain();
  await live.close("resume");
  live = await open("resume", "third");
  await asksAgain();
  await usable();
  assert.equal(await listening(), "messages");
  assert.equal(await calls("subscribe-calls"), subscribers + 1, "one subscriber after the unusable answers");
  await live.close("quit");

  // And while the new subscriber registers.
  subscribers = await listens();
  await live.close("new");
  await writeFile(at("pause-row-published"), "");
  live = await open("new", "other");
  while (!(await readFile(at("paused-row-published"), "utf8").then(() => true, () => false))) await poll(20);
  await unusable();
  await asksAgain();
  await usable();
  await rm(at("pause-row-published"));
  assert.equal(await listening(), "messages");
  assert.equal(await calls("subscribe-calls"), subscribers + 1, "the same subscriber after the unusable answers");
  await live.close("quit");

  // Without a switch, a status that only failed does not end /airc-listen
  // once its subscriber runs.
  subscribers = await calls("subscribe-calls");
  await rm(at("paused-row-published"));
  await writeFile(at("pause-row-published"), "");
  live = await open("startup", "original");
  const asked = live.listen("messages");
  while (!(await readFile(at("paused-row-published"), "utf8").then(() => true, () => false))) await poll(20);
  await writeFile(at("mode"), "fail");
  await asksAgain();
  await usable();
  await rm(at("pause-row-published"));
  await asked;
  assert.equal(await listening(), "messages");
  assert.equal(await calls("subscribe-calls"), subscribers + 1, "one subscriber for /airc-listen");
  await live.close("quit");

  // Before its subscriber runs, it reports an unusable answer at once.
  await unusable();
  live = await open("startup", "original");
  await live.listen("messages");
  assert.deepEqual(live.notices.map(text => text.startsWith("AIRC listener could not start: the client returned invalid listener status")), [true], `${live.notices}`);
  assert.equal(await calls("subscribe-calls"), subscribers + 1, "a subscriber after an unusable answer");
  await usable();
  await live.close("quit");

  // A withdrawn membership ends the asking. So does a usable answer from a
  // stopped or occupied client, and no subscriber starts.
  const ends = async (reason, act, store = at("store")) => {
    subscribers = await listens();
    await live.close("new");
    await unusable();
    live = await open("new", "other");
    await asksAgain();
    await act();
    for (let i = 0; i < 100 && !live.notices.length; i++) await sleep(50);
    assert.deepEqual(live.notices.map(text => text.startsWith(`AIRC listener could not start: ${reason}`)), [true], `${reason}: ${live.notices}`);
    await usable();
    await writeFile(at("selected-store"), store);
    const reads = await calls("status-calls");
    await sleep(1500);
    assert.equal(await calls("status-calls"), reads, `${reason}: the listener still asks`);
    assert.equal(await calls("subscribe-calls"), subscribers, `${reason}: a new subscriber`);
    // The person can listen again in the same conversation.
    await live.listen("messages");
    assert.equal(await listening(), "messages", `${reason}: ${live.notices}`);
    assert.equal(JSON.parse(await readFile(at("lease"), "utf8")).store, store);
    await live.close("quit");
  };
  await ends("the client returned invalid listener status", () => rm(at("selected-store")));
  for (const [mode, reason] of [["stopped", "the client is stopped"], ["occupied", "another listener owns this client"]]) {
    await ends(reason, () => writeFile(at("mode"), mode));
  }

  // A new membership has a store of its own. The old one is not asked again.
  await ends("the client returned invalid listener status",
    () => writeFile(at("selected-store"), at("new-store")), at("new-store"));
  await writeFile(at("selected-store"), at("store"));

  // A switch that cannot listen again says so.
  live = await open("startup", "original");
  await live.listen("messages");
  await live.close("new");
  await rm(at("sink.mjs"));
  live = await open("new", "other");
  assert.equal(live.notices.length, 1, `without the chat feature: ${live.notices}`);
  await live.close("quit");
  await writeFile(at("sink.mjs"), await fixture("../opencode-delivery-sink.mjs"));

  // A conversation that never listened starts nothing.
  live = await open("startup", "original");
  await live.close("resume");
  live = await open("resume", "other");
  await sleep(500);
  assert.equal(await readFile(at("lease"), "utf8").catch(() => "none"), "none", "a listener nobody asked for");
} finally {
  await live?.close("quit");
  await rm(dir, { recursive: true, force: true });
}
