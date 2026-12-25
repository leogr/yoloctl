import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { chmod, mkdir, mkdtemp, readFile, realpath, rm, stat, unlink, writeFile } from "node:fs/promises";
import { basename, dirname, join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath, pathToFileURL } from "node:url";

const stage = await realpath(await mkdtemp("/tmp/oc-delivery-fixture-"));
const store = join(stage, "store");
const state = join(store, "space");
const source = fileURLToPath(new URL("../", import.meta.url));
const rawAPI = JSON.stringify(store);
const server = process.argv[2] ?? join(source, "opencode-delivery-server.mjs");
const fake = join(stage, "airc");
const selector = join(stage, "selected-store");
const choiceDir = join(stage, "cache", "yoloctl");
const choice = join(choiceDir, "opencode-airc-listener.json");
const observations = join(stage, "agent");
const generation = "7";
const receipt = join(observations, "gen-" + generation, "opencode-airc.json");
await mkdir(dirname(receipt), { recursive: true });
process.env.YOLOCTL_AGENT_GEN = generation;
await writeFile(join(stage, "package.json"), '{"type":"module"}');
for (const [name, from] of [["server.js", server], ["sink.mjs", join(source, "opencode-delivery-sink.mjs")],
  ["contract.js", join(source, "opencode-delivery-contract.mjs")]]) {
  const text = await readFile(from, "utf8");
  await writeFile(join(stage, name), text.replace('"@managed-airc-state-dir@"', rawAPI)
    .replace('"/usr/local/lib/airc/bin/airc"', JSON.stringify(fake))
    .replace('"@box-cache-dir@"', JSON.stringify(choiceDir)).replace('"/run/yoloctl/agent"', JSON.stringify(observations)));
}
await mkdir(state, { recursive: true });
const env = { ...process.env, PATH: stage + ":" + process.env.PATH };
process.env.PATH = env.PATH;
await writeFile(fake, `#!/usr/bin/env node
import fs from 'node:fs';
const input = process.argv.slice(2);
const store = ${rawAPI};
if (input[0] === '--managed-state-dir') {
  const selector = ${JSON.stringify(selector)};
  if (!fs.existsSync(selector)) process.exit(24);
  console.log(fs.readFileSync(selector, 'utf8'));
  process.exit(0);
}
if (input[0] !== '--state-dir' || input[1] !== store) process.exit(21);
const lease = store + '/consumer';
if (fs.existsSync(store + '/stopped')) {
  console.log('! session space is stopped; run airc connect space --config FILE. No request was sent.');
  process.exit(1);
}
// An explicitly disconnected client: status succeeds and says so.
if (fs.existsSync(store + '/disconnected')) {
  if (input[2] === 'status') {
    console.log('stopped; oc(account); epoch=e; unread=0');
    console.log('explicitly disconnected');
    process.exit(0);
  }
  process.on('SIGTERM', () => process.exit(0));
  setInterval(() => {}, 60000);
} else
if (input[2] === 'status' && fs.existsSync(store + '/silent')) {
  // The client's worker did not answer in time, as on a busy machine.
  fs.appendFileSync(store + '/silent', '.');
  console.log('! deadline has elapsed; request was not retried; use read --again to recover a previous read');
  process.exit(1);
} else
if (input[2] === 'status') {
  console.log('delivery consumer: ' + (fs.existsSync(lease) ? 'subscribe pid=' + JSON.parse(fs.readFileSync(lease)).pid + ' since=2026-12-11T00:00:00.001Z' : 'none'));
} else if (input[2] === 'subscribe') {
  if (input.length !== 12 || input[3] !== 'space' || input[4] !== '--wake' ||
      !['mentions', 'messages'].includes(input[5]) || input[6] !== '--sink-timeout' ||
      input[7] !== '0' || input[8] !== '--' || input[9] !== 'node') process.exit(22);
  if (fs.existsSync(store + '/exit-while-arming')) process.exit(17);
  // Publish the complete registration at once, so a status call never reads
  // an empty one. The link fails while another subscriber is registered.
  fs.writeFileSync(lease + '.tmp', JSON.stringify({pid:process.pid,args:input}));
  fs.linkSync(lease + '.tmp', lease);
  fs.unlinkSync(lease + '.tmp');
  const finish = () => { fs.unlinkSync(lease); process.exit(0); };
  process.on('SIGTERM', finish);
  process.on('SIGUSR1', finish);
  setInterval(() => {}, 60000);
} else process.exit(23);
`);
await chmod(fake, 0o700);
const root = "ses_working";
const context = { sessionID: root };
const calls = [];
const notices = [];
const guide = "Chat messages go to the conversation where you started the listener, even when another conversation is on screen. OpenCode can read them during its current task and chooses the model and effort. Chat counts a message as delivered when OpenCode confirms it saved the message. It still counts if you cancel the message or start a new conversation before the agent reads it. The new conversation does not get it. Without confirmation, the listener stops and the message stays pending.";
const unverified = "OpenCode could not verify the conversation saved for Chat. In the conversation you want to use, ask the agent to call `airc_listen_here`.";
const saves = input => ({ type: "user", id: input.id, sessionID: input.sessionID, delivery: input.delivery,
  payload: { text: input.text }, time: { created: 1 } });
let prompt = saves;
// What OpenCode knows about a conversation. A test can replace it.
let info = sessionID => ({ id: sessionID, location: { directory: stage } });
const { default: definition } = await import(pathToFileURL(join(stage, "server.js")));
const { contract } = await import(pathToFileURL(join(stage, "contract.js")));

// A stand-in for OpenCode's plugin host. Every other session call is missing,
// so a plugin that reads history or selects a model fails here.
async function createPlugin(session, directory = stage) {
  const tool = {};
  let handlers;
  const cleanup = await definition.setup({
    location: { directory },
    session,
    rpc: { async register(registered, given) {
      assert.equal(registered, contract);
      handlers = given;
      return { events: { async emit(name, data) { assert.equal(name, "notice"); notices.push(data.message); } } };
    } },
    tool: { async transform(edit) {
      edit({ add(entry) {
        assert.equal(entry.options.codemode, false);
        tool[entry.name] = { execute: async (input, target) => (await entry.execute(input, target)).content };
      } });
    } },
  });
  return { tool, dispose: cleanup, foreground: sessionID => handlers.foreground({ sessionID }) };
}
const client = {
  async get({ sessionID }) { return info(sessionID); },
  async prompt(input, { signal }) {
    assert.equal(input.sessionID, root);
    calls.push(input);
    return prompt(input, signal);
  },
};
delete process.env.YOLOCTL_OPENCODE_RESUME_ID;
delete process.env.AIRC_DELIVERY_WAKE;
const plugin = await createPlugin(client);
const call = (name, target = context) => plugin.tool[name].execute({}, target);

async function send(text) {
  const lease = JSON.parse(await readFile(join(store, "consumer"), "utf8"));
  const socket = lease.args.at(-1);
  assert.equal(basename(socket), "sink.sock");
  const child = spawn(process.execPath, [join(stage, "sink.mjs"), socket], { env: {
    ...env, AIRC_DELIVERY_STATE_DIR: state, AIRC_SUBSCRIBER_PID: String(lease.pid),
  } });
  const result = once(child, "close");
  let stderr = "";
  child.stderr.setEncoding("utf8").on("data", chunk => { stderr += chunk; });
  child.stdin.end(text);
  return { code: (await result)[0], stderr };
}

async function eventually(observe, description) {
  const deadline = AbortSignal.timeout(120000);
  while (true) {
    const value = await observe();
    if (value) return value;
    try {
      await sleep(20, undefined, { signal: deadline });
    } catch (error) {
      throw new Error(description, { cause: error });
    }
  }
}

try {
  const unsupported = await createPlugin({});
  assert.match(await unsupported.tool.airc_listen_here.execute({}, context), /^AIRC listening is not active\. .*lacks the chat delivery API/);
  if (process.argv[2]) {
    assert.match(await call("airc_listen_here"), /^AIRC listening is not active\./);
    await assert.rejects(readFile(join(store, "consumer")), { code: "ENOENT" });
    await writeFile(selector, store);
  }
  await writeFile(join(store, "stopped"), "");
  assert.equal(await call("airc_listen_here"),
    'AIRC listening is not active. The AIRC client space is stopped. Run airc connect space --config "$YOLOCTL_CHAT_CONFIG", then call airc_listen_here again.');
  await unlink(join(store, "stopped"));
  await assert.rejects(readFile(choice), { code: "ENOENT" });
  const armed = await call("airc_listen_here");
  assert.equal(armed, `Listening in ${root}. ${guide} Recipe /usr/local/share/yoloctl/opencode-chat-delivery/README.md`);
  assert.doesNotMatch(armed, /could not be saved/, `the listening choice was not saved: ${armed}`);
  assert.deepEqual(JSON.parse(await readFile(choice, "utf8")), { root, directory: stage });
  assert.equal((await stat(choice)).mode & 0o777, 0o600);
  const originalLease = await readFile(join(store, "consumer"), "utf8");
  const live = JSON.parse(originalLease);
  assert.equal(live.args[5], "mentions");
  const armedReceipt = { root, directory: stage, pid: live.pid, since: "2026-12-11T00:00:00.001Z", state: "armed" };
  assert.deepEqual(JSON.parse(await readFile(receipt, "utf8")), armedReceipt);
  assert.equal((await stat(receipt)).mode & 0o777, 0o600);
  assert.match(await call("airc_listen_here"), /Listening in/);
  assert.equal(await readFile(join(store, "consumer"), "utf8"), originalLease);
  assert.match(await call("airc_listen_here", { ...context, sessionID: "ses_other" }), /not active\. Stop the current/);
  assert.match(await call("airc_stop_listening", { ...context, sessionID: "ses_other" }), /continues\. Stop it from the bound conversation ses_working/);
  assert.deepEqual(JSON.parse(await readFile(receipt, "utf8")), armedReceipt);
  assert.match(await call("airc_stop_listening"), /listening stopped and is not restored/);
  await assert.rejects(readFile(join(store, "consumer")), { code: "ENOENT" });
  assert.match(await call("airc_listen_here"), /Listening in/);

  // A busy conversation: OpenCode saves the message at once and the work goes
  // on. One batch is one call, and the sink does not wait for the work.
  const text = "[airc batch]\nFirst message\nSecond message\n";
  if (process.argv[2]) await writeFile(selector, join(stage, "later-member"));
  const delivered = await send(text);
  if (process.argv[2]) await writeFile(selector, store);
  assert.equal(delivered.code, 0, delivered.stderr);
  const [{ id, ...first }] = calls;
  assert.deepEqual(first, { sessionID: root, text, delivery: "steer" });
  assert.match(id, /^msg_[0-9a-f]{12}[0-9A-Za-z]{14}$/);
  assert.equal((await send("The next batch")).code, 0);
  assert.equal(calls.length, 2);
  assert.notEqual(calls[1].id, id);

  // Only the saved message itself is a confirmation.
  for (const other of [
    () => undefined,
    () => ({}),
    input => ({ ...saves(input), id }),
    input => ({ ...saves(input), sessionID: "ses_other" }),
    input => ({ ...saves(input), type: "synthetic" }),
  ]) {
    prompt = other;
    const before = calls.length;
    const refused = await send("Not confirmed");
    assert.equal(refused.code, 1, refused.stderr);
    assert.match(refused.stderr, /OpenCode did not confirm the AIRC batch/);
    assert.equal(calls.length, before + 1, "a batch without a confirmation was sent again");
  }
  // The conversation is checked again before each batch.
  prompt = saves;
  const known = info;
  for (const changed of [
    () => { throw new Error("Session not found"); },
    sessionID => ({ ...known(sessionID), parentID: "ses_parent" }),
    sessionID => ({ ...known(sessionID), location: { directory: join(stage, "elsewhere") } }),
  ]) {
    info = changed;
    const before = calls.length;
    assert.equal((await send("To a conversation that changed")).code, 1);
    assert.equal(calls.length, before, "a batch went to a conversation that changed");
  }
  info = known;

  prompt = () => { throw new Error("ok"); };
  const failed = await send("A rejected prompt");
  assert.equal(failed.code, 1, failed.stderr);
  assert.match(failed.stderr, /OpenCode delivery failed: Error: ok/);

  let started = false;
  prompt = (_input, signal) => new Promise((_, reject) => {
    signal.addEventListener("abort", () => reject(signal.reason), { once: true });
    started = true;
  });
  const interrupted = send("Stop during the prompt");
  await eventually(() => started, "the interrupted prompt did not start");
  const old = JSON.parse(originalLease);
  const stopped = call("airc_stop_listening");
  const overlapping = call("airc_listen_here");
  assert.match(await overlapping, /listener is stopping/);
  assert.match(await stopped, /not restored after a restart/);
  prompt = saves;
  await assert.rejects(readFile(choice), { code: "ENOENT" });
  const stoppedDelivery = await interrupted;
  assert.equal(stoppedDelivery.code, 1, stoppedDelivery.stderr);
  await assert.rejects(readFile(join(store, "consumer")), { code: "ENOENT" });
  await assert.rejects(readFile(dirname(old.args.at(-1))), { code: "ENOENT" });
  assert.match(await call("airc_listen_here"), /Listening in/);
  const rearmed = JSON.parse(await readFile(join(store, "consumer"), "utf8"));
  assert.notEqual(rearmed.pid, old.pid);

  process.kill(rearmed.pid, "SIGUSR1");
  await eventually(() => notices.some(notice => notice.includes("exit code 0")), "missing clean-exit notice");
  await eventually(async () => {
    const result = await call("airc_stop_listening");
    return result.includes("no AIRC listener");
  }, "binding survived subscriber exit");
  await assert.rejects(readFile(choice), { code: "ENOENT" });
  await writeFile(join(store, "exit-while-arming"), "");
  assert.match(await call("airc_listen_here"), /not active\. The AIRC subscriber ended before arming.*exit code 17/);
  await unlink(join(store, "exit-while-arming"));
  assert.match(await call("airc_listen_here"), /Listening in/);
  await plugin.dispose();
  await assert.rejects(readFile(join(store, "consumer")), { code: "ENOENT" });
  // Disposal keeps the choice for the next launch.
  assert.deepEqual(JSON.parse(await readFile(choice, "utf8")), { root, directory: stage });

  // Restore at startup: only a launch resuming the saved root, in its
  // directory, re-arms; a fresh or different launch stays disarmed.
  async function launch(resume, dir = stage) {
    if (resume === undefined) delete process.env.YOLOCTL_OPENCODE_RESUME_ID;
    else process.env.YOLOCTL_OPENCODE_RESUME_ID = resume;
    return createPlugin(client, dir);
  }
  // The screen names the open conversation.
  async function open(resume, dir) {
    const opened = await launch(resume, dir);
    await opened.foreground(resume || root);
    return opened;
  }
  process.env.AIRC_DELIVERY_WAKE = "messages";
  for (const [resume, dir] of [[undefined, stage], ["", stage], ["ses_other", stage], [root, join(stage, "elsewhere")]]) {
    const other = await open(resume, dir);
    await sleep(200);
    await assert.rejects(readFile(join(store, "consumer")), { code: "ENOENT" });
    // Stop from another root keeps this root's choice.
    assert.equal(await other.tool.airc_stop_listening.execute({}, { sessionID: "ses_other" }),
      "This OpenCode worker has no AIRC listener.");
    await other.dispose();
    assert.deepEqual(JSON.parse(await readFile(choice, "utf8")), { root, directory: stage });
  }
  // Only the open conversation counts. Home names none, and another
  // conversation changes nothing.
  const resumedPlugin = await launch(root);
  await resumedPlugin.foreground("ses_other");
  await sleep(200);
  await assert.rejects(readFile(join(store, "consumer")), { code: "ENOENT" });
  await resumedPlugin.foreground(root);
  const armedPid = await eventually(async () => {
    let lease;
    try { lease = JSON.parse(await readFile(join(store, "consumer"), "utf8")); } catch { return undefined; }
    assert.equal(lease.args[5], "messages");
    return lease.pid;
  }, "the resumed root was not re-armed");
  assert.match(await resumedPlugin.tool.airc_listen_here.execute({}, context), /Listening in ses_working/);
  // Two workers in one box: an unbound worker stopping from root B leaves
  // root A's listener and its saved choice alone.
  await resumedPlugin.foreground("ses_other");
  assert.equal(JSON.parse(await readFile(join(store, "consumer"), "utf8")).pid, armedPid);
  const unbound = await launch(undefined);
  assert.equal(await unbound.tool.airc_stop_listening.execute({}, { sessionID: "ses_other" }),
    "This OpenCode worker has no AIRC listener.");
  await unbound.dispose();
  assert.deepEqual(JSON.parse(await readFile(choice, "utf8")), { root, directory: stage });
  assert.equal(JSON.parse(await readFile(join(store, "consumer"), "utf8")).pid, armedPid);
  await resumedPlugin.dispose();
  assert.deepEqual(JSON.parse(await readFile(choice, "utf8")), { root, directory: stage });

  const manual = await launch("");
  assert.match(await manual.tool.airc_listen_here.execute({}, context), /Listening in/);
  assert.equal(JSON.parse(await readFile(join(store, "consumer"), "utf8")).args[5], "messages");
  await manual.dispose();
  process.env.AIRC_DELIVERY_WAKE = "mentions";
  const workerResume = await open(root);
  await eventually(async () => {
    let lease;
    try { lease = JSON.parse(await readFile(join(store, "consumer"), "utf8")); } catch { return false; }
    assert.equal(lease.args[5], "mentions");
    return true;
  }, "the resumed worker root was not re-armed");
  await workerResume.dispose();

  // A failed restore says why, once. The client is stopped (AIRC's
  // diagnostic) or explicitly disconnected (status succeeds and starts
  // "stopped;"), or OpenCode does not confirm the conversation.
  const stoppedLine = 'The AIRC client space is stopped. Run airc connect space --config "$YOLOCTL_CHAT_CONFIG", then call airc_listen_here again.';
  for (const [state, message, change] of [
    ["stopped", `AIRC listening was not restored in ses_working. ${stoppedLine}`],
    ["disconnected", `AIRC listening was not restored in ses_working. ${stoppedLine}`],
    ["unreadable", unverified, () => { throw new Error("Session not found"); }],
    ["child", unverified, sessionID => ({ ...known(sessionID), parentID: "ses_parent" })],
    ["moved", unverified, sessionID => ({ ...known(sessionID), location: { directory: join(stage, "elsewhere") } })],
  ]) {
    await writeFile(choice, JSON.stringify({ root, directory: stage }));
    const before = notices.length;
    await writeFile(join(store, state), "");
    info = change ?? known;
    const failedRestore = await launch(root);
    await sleep(100);
    assert.equal(notices.length, before, `a ${state} restore ran before the conversation was open`);
    await failedRestore.foreground(root);
    await eventually(() => notices.length > before, `a ${state} restore failed silently`);
    await failedRestore.foreground(root);
    await sleep(100);
    assert.deepEqual(notices.slice(before), [message]);
    await unlink(join(store, state));
    info = known;
    await assert.rejects(readFile(join(store, "consumer")), { code: "ENOENT" });
    // An explicit Stop clears the choice even after a failed restore.
    assert.match(await failedRestore.tool.airc_stop_listening.execute({}, context), /no AIRC listener\. No listener is restored/);
    await assert.rejects(readFile(choice), { code: "ENOENT" });
    await failedRestore.dispose();
  }

  // A client that does not answer for a while does not end a restore. The
  // subscriber that already runs goes on, and its own end is still reported.
  const silent = join(store, "silent");
  const asked = async count => (await readFile(silent, "utf8")).length >= count;
  // The client may be asked before the subscriber, started beside it, registers.
  const registered = () => eventually(() => readFile(join(store, "consumer"), "utf8").then(JSON.parse, () => undefined),
    "a restore did not start its subscriber");
  await writeFile(choice, JSON.stringify({ root, directory: stage }));
  await writeFile(silent, "");
  const patient = await launch(root);
  const quiet = notices.length;
  await patient.foreground(root);
  await eventually(() => asked(2), "a restore did not ask a silent client again");
  const waiting = (await registered()).pid;
  await unlink(silent);
  await eventually(async () => JSON.parse(await readFile(receipt, "utf8")).pid === waiting, "a restore did not listen once the client answered");
  assert.equal(notices.length, quiet, "a restore reported a silent client");
  await patient.dispose();

  await writeFile(silent, "");
  const ended = await launch(root);
  await ended.foreground(root);
  await eventually(() => asked(1), "a restore did not ask the client");
  process.kill((await registered()).pid, "SIGKILL");
  await eventually(() => notices.length > quiet, "a subscriber that ended while it registered was not reported");
  assert.match(notices.at(-1), /^AIRC listening was not restored in ses_working\. The AIRC subscriber ended before arming \(signal SIGKILL\)/);
  await unlink(silent);
  await unlink(join(store, "consumer"));
  await ended.dispose();

  // An unmanaged launch has a private folder of its own for the same report.
  // Two selectors name no folder.
  const selector64 = "0123456789abcdef".repeat(4);
  const launchReceipt = join(observations, "launch-" + selector64, "opencode-airc.json");
  // Like yoloctl's own reader: a report that cannot be read is no report yet.
  // The first one is created in place and filled afterwards, so hold it empty.
  const readReport = file => readFile(file, "utf8").then(JSON.parse).catch(() => undefined);
  const fs = (await import("node:fs/promises")).default;
  const { syncBuiltinESMExports } = await import("node:module");
  const originalOpen = fs.open;
  let fill;
  const filling = new Promise(resolve => { fill = resolve; });
  fs.open = async (file, ...args) => {
    const handle = await originalOpen(file, ...args);
    if (file === launchReceipt) {
      const write = handle.writeFile.bind(handle);
      handle.writeFile = async report => { await filling; await write(report); };
    }
    return handle;
  };
  syncBuiltinESMExports();
  await mkdir(dirname(launchReceipt), { recursive: true });
  await unlink(receipt);
  process.env.YOLOCTL_AGENT_LAUNCH = selector64;
  const twoSelectors = await launch(undefined);
  delete process.env.YOLOCTL_AGENT_GEN;
  const unmanaged = await launch(undefined);
  try {
    await eventually(() => stat(launchReceipt).catch(() => undefined), "an unmanaged launch created no report");
    assert.equal(await readReport(launchReceipt), undefined);
  } finally {
    fs.open = originalOpen;
    syncBuiltinESMExports();
    fill();
  }
  assert.deepEqual(await eventually(() => readReport(launchReceipt), "an unmanaged launch wrote no report"), { state: "ready" });
  assert.match(await unmanaged.tool.airc_listen_here.execute({}, context), /^Listening in ses_working\./);
  const { pid: unmanagedPid, ...bound } = await readReport(launchReceipt);
  assert.deepEqual(bound, { root, directory: stage, since: "2026-12-11T00:00:00.001Z", state: "armed" });
  assert.equal(unmanagedPid, JSON.parse(await readFile(join(store, "consumer"), "utf8")).pid);
  await assert.rejects(readFile(receipt), { code: "ENOENT" });
  await unmanaged.dispose();
  await twoSelectors.dispose();
  delete process.env.YOLOCTL_AGENT_LAUNCH;
  process.env.YOLOCTL_AGENT_GEN = generation;

  // A stopped client found by airc_listen_here gives the same line.
  await writeFile(join(store, "disconnected"), "");
  const unarmed = await launch(undefined);
  assert.equal(await unarmed.tool.airc_listen_here.execute({}, context), `AIRC listening is not active. ${stoppedLine}`);
  await unlink(join(store, "disconnected"));
  await unarmed.dispose();

  // Stop in the resumed root while its restore is still reading the saved
  // choice: Stop wins, and neither a subscriber nor the choice comes back.
  await writeFile(choice, JSON.stringify({ root, directory: stage }));
  const originalRead = fs.readFile;
  let observed, release;
  const reading = new Promise(resolve => { observed = resolve; });
  const held = new Promise(resolve => { release = resolve; });
  let holdOnce = true;
  fs.readFile = async (...args) => {
    const bytes = await originalRead(...args);
    if (args[0] === choice && holdOnce) { holdOnce = false; observed(); await held; }
    return bytes;
  };
  syncBuiltinESMExports();
  const racing = await launch(root);
  try {
    await racing.foreground(root);
    await reading;
    // The restore holds the lock for its read, so Stop waits for it; the
    // restore then sees the Stop and binds nothing.
    const stopping = racing.tool.airc_stop_listening.execute({}, context);
    await sleep(200);
    release();
    assert.match(await stopping, /^This OpenCode worker has no AIRC listener\. No listener is restored/);
    await sleep(300);
    await assert.rejects(readFile(choice), { code: "ENOENT" });
    await assert.rejects(readFile(join(store, "consumer")), { code: "ENOENT" });
    assert.match(await racing.tool.airc_stop_listening.execute({}, context), /^This OpenCode worker has no AIRC listener\.$/);
  } finally {
    release();
    fs.readFile = originalRead;
    syncBuiltinESMExports();
    await racing.dispose();
  }
  // Every access to the saved choice holds one lock across workers. Each
  // control holds one worker's locked read and starts the competing call:
  // it must wait, and the end state must be the one of either order.
  async function interleave(matches, competing, act, whileHeld) {
    const fs = (await import("node:fs/promises")).default;
    const { syncBuiltinESMExports } = await import("node:module");
    const original = fs.readFile;
    let observed, release;
    const reached = new Promise(resolve => { observed = resolve; });
    const held = new Promise(resolve => { release = resolve; });
    let once = true;
    fs.readFile = async (...args) => {
      let result, failure;
      try { result = await original(...args); } catch (error) { failure = error; }
      if (once && matches(String(args[0]))) { once = false; observed(); await held; }
      if (failure) throw failure;
      return result;
    };
    syncBuiltinESMExports();
    try {
      const pending = act();
      await reached;
      const other = competing();
      await sleep(200);
      await whileHeld();
      release();
      const [result] = await Promise.all([pending, other]);
      return result;
    } finally {
      release();
      fs.readFile = original;
      syncBuiltinESMExports();
    }
  }
  const current = () => readFile(choice, "utf8").then(text => JSON.parse(text).root, error => error.code);
  const leftovers = async () => (await import("node:fs/promises")).readdir(choiceDir)
    .then(names => names.filter(name => !["opencode-airc-listener.json", "opencode-airc-listener.json.lock"].includes(name)));
  const worker = await launch(undefined);
  const stopAs = sessionID => () => worker.tool.airc_stop_listening.execute({}, { sessionID });
  const isChoice = path => path === choice;

  // Stop/Listen: B's Stop finds no choice, or its own, while A arms and saves.
  for (const prior of ["absent", "owned by B"]) {
    await unlink(choice).catch(() => {});
    if (prior === "owned by B") await writeFile(choice, JSON.stringify({ root: "ses_other", directory: stage }));
    const before = await current();
    const aWorker = await launch(undefined);
    try {
      const stopReply = await interleave(isChoice,
        () => aWorker.tool.airc_listen_here.execute({}, context), stopAs("ses_other"),
        async () => assert.equal(await current(), before, "A saved while B held the lock"));
      assert.match(stopReply, /^This OpenCode worker has no AIRC listener\./);
      assert.equal(await current(), root);
      process.kill(JSON.parse(await readFile(join(store, "consumer"), "utf8")).pid, 0);
    } finally {
      await aWorker.dispose();
    }
  }

  // Stop/Stop in both orders: A's matching Stop always clears A's choice.
  for (const [held, other] of [["ses_other", root], [root, "ses_other"]]) {
    await writeFile(choice, JSON.stringify({ root, directory: stage }));
    const replies = {};
    replies[held] = await interleave(isChoice,
      async () => { replies[other] = await stopAs(other)(); }, stopAs(held),
      async () => assert.equal(await current(), root, "the competing Stop did not wait"));
    assert.equal(await current(), "ENOENT");
    assert.match(replies[root], /No listener is restored/);
    assert.equal(replies.ses_other, "This OpenCode worker has no AIRC listener.");
  }

  // A matching Stop's read held while another worker arms another root: the
  // Stop clears A's choice, then the new one is saved.
  await writeFile(choice, JSON.stringify({ root, directory: stage }));
  const cWorker = await launch(undefined);
  try {
    const published = { sessionID: "ses_published" };
    assert.match(await interleave(isChoice,
      () => cWorker.tool.airc_listen_here.execute({}, published), stopAs(root),
      async () => assert.equal(await current(), root, "C saved while A held the lock")), /No listener is restored/);
    assert.equal(await current(), "ses_published");
  } finally {
    await cWorker.dispose();
  }

  // A resumes while B's Stop holds the lock: A's restore waits, then re-arms.
  await writeFile(choice, JSON.stringify({ root, directory: stage }));
  let resumedA;
  const consumer = () => readFile(join(store, "consumer"), "utf8").then(text => JSON.parse(text).pid, () => undefined);
  assert.equal(await interleave(isChoice, async () => {
    resumedA = await open(root);
    await eventually(consumer, "A was not re-armed after B's Stop");
  }, stopAs("ses_other"), async () => assert.equal(await consumer(), undefined, "A armed while B held the lock")),
  "This OpenCode worker has no AIRC listener.");
  assert.equal(await current(), root);
  process.kill(await consumer(), 0);
  await resumedA.dispose();

  // A malformed choice can restore nothing: Stop removes it.
  await writeFile(choice, "not json");
  assert.match(await stopAs(root)(), /No listener is restored/);
  assert.equal(await current(), "ENOENT");
  assert.deepEqual(await leftovers(), []);
  await worker.dispose();


  console.log("PASS: one confirmed AIRC message for each batch, refused confirmations, changed conversations, readable tool failures, Stop and re-arm, subscriber exit, disposal and restore of the resumed root");
} finally {
  await plugin.dispose();
  await rm(stage, { recursive: true, force: true });
}
