import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { chmod, mkdir, mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { basename, dirname, join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath, pathToFileURL } from "node:url";

const stage = await realpath(await mkdtemp("/tmp/oc-delivery-fixture-"));
const store = join(stage, "store");
const state = join(store, "space");
const source = fileURLToPath(new URL("../", import.meta.url));
const rawAPI = JSON.stringify(store);
for (const name of ["server", "sink"]) {
  const text = await readFile(join(source, `opencode-delivery-${name}.mjs`), "utf8");
  await writeFile(join(stage, `${name}.mjs`), text.replace('"@managed-airc-state-dir@"', rawAPI));
}
await mkdir(state, { recursive: true });
const env = { ...process.env, PATH: stage + ":" + process.env.PATH };
process.env.PATH = env.PATH;
const fake = join(stage, "airc");
await writeFile(fake, `#!/usr/bin/env node
const fs = require('node:fs');
const input = process.argv.slice(2);
const store = ${rawAPI};
if (input[0] !== '--state-dir' || input[1] !== store) process.exit(21);
const lease = store + '/consumer';
if (input[2] === 'status') {
  console.log('delivery consumer: ' + (fs.existsSync(lease) ? 'subscribe pid=' + JSON.parse(fs.readFileSync(lease)).pid + ' since=t' : 'none'));
} else if (input[2] === 'subscribe') {
  if (!input.includes('mentions') || input[input.indexOf('--sink-timeout') + 1] !== '0') process.exit(22);
  if (fs.existsSync(store + '/exit-while-arming')) process.exit(17);
  fs.writeFileSync(lease, JSON.stringify({pid:process.pid,args:input}), { flag: 'wx' });
  const finish = () => { fs.unlinkSync(lease); process.exit(0); };
  process.on('SIGTERM', finish);
  process.on('SIGUSR1', finish);
  setInterval(() => {}, 60000);
} else process.exit(23);
`);
await chmod(fake, 0o700);
const root = "ses_working";
const context = { sessionID: root, directory: stage };
const calls = [];
const notices = [];
let variant = "low";
let prompt = () => ({});
const { default: createPlugin } = await import(pathToFileURL(join(stage, "server.mjs")));
const client = { tui: { async showToast({ body }) { notices.push(body.message); } }, session: {
  async get({ path }) {
    return { data: { id: path.id, directory: stage, agent: "build",
      model: { id: "m1", providerID: "fixture", variant } } };
  },
  async messages() { return { data: [] }; },
  async prompt({ path, query, body, signal }) {
    assert.equal(path.id, root);
    assert.equal(query.directory, stage);
    calls.push(body);
    return prompt(signal);
  },
} };
const plugin = await createPlugin({ client });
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
  const unsupported = await createPlugin({ client: {} });
  await assert.rejects(unsupported.tool.airc_listen_here.execute({}, context), /lacks the chat delivery API/);
  assert.match(await call("airc_listen_here"), /variant low/);
  const originalLease = await readFile(join(store, "consumer"), "utf8");
  assert.match(await call("airc_listen_here"), /Listening in/);
  assert.equal(await readFile(join(store, "consumer"), "utf8"), originalLease);
  await assert.rejects(call("airc_listen_here", { ...context, sessionID: "ses_other" }), /Stop the current/);

  variant = "high";
  const text = "[airc batch]\nFirst message\nSecond message\n";
  const delivered = await send(text);
  assert.equal(delivered.code, 0, delivered.stderr);
  assert.deepEqual(calls, [{ agent: "build", model: { providerID: "fixture", modelID: "m1" },
    variant: "high", parts: [{ type: "text", text }] }]);

  variant = "default";
  prompt = () => ({ data: { info: { error: { name: "ProviderAuthError" } } } });
  const replyWithError = await send("A normal API return containing a provider error");
  assert.equal(replyWithError.code, 0, replyWithError.stderr);
  assert.deepEqual(calls[1], { agent: "build", model: { providerID: "fixture", modelID: "m1" },
    parts: [{ type: "text", text: "A normal API return containing a provider error" }] });

  let finish;
  prompt = () => new Promise(resolve => { finish = resolve; });
  const lateError = send("Wait for the prompt call");
  await eventually(() => finish, "the submitted prompt did not reach OpenCode");
  finish({ error: { name: "RequestFailed" } });
  const rejected = await lateError;
  assert.equal(rejected.code, 1, rejected.stderr);
  assert.match(rejected.stderr, /OpenCode could not submit the AIRC batch/);
  assert.equal(calls.length, 3);

  prompt = () => { throw new Error("ok"); };
  const failed = await send("A rejected prompt");
  assert.equal(failed.code, 1, failed.stderr);
  assert.match(failed.stderr, /OpenCode delivery failed: Error: ok/);

  let started = false;
  prompt = signal => new Promise((_, reject) => {
    signal.addEventListener("abort", () => reject(signal.reason), { once: true });
    started = true;
  });
  const interrupted = send("Stop during the prompt");
  await eventually(() => started, "the interrupted prompt did not start");
  const old = JSON.parse(originalLease);
  const stopped = call("airc_stop_listening");
  const overlapping = assert.rejects(call("airc_listen_here"), /listener is stopping/);
  await Promise.all([stopped, overlapping]);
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
  await writeFile(join(store, "exit-while-arming"), "");
  await assert.rejects(call("airc_listen_here"), /ended before arming.*exit code 17/);
  await plugin.dispose();
  await assert.rejects(readFile(join(store, "consumer")), { code: "ENOENT" });
  assert.equal(calls.length, 5);
  console.log("PASS: direct AIRC prompt, saved settings, prompt errors, Stop and re-arm, subscriber exit and disposal");
} finally {
  await plugin.dispose();
  await rm(stage, { recursive: true, force: true });
}
