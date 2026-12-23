// Run inside a disposable OpenShell box with OpenCode and yolo.space.operator.
// A deterministic loopback provider exercises the real CLI without real keys.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { readFileSync, readdirSync } from "node:fs";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { createInterface } from "node:readline";

const state = "/home/sandbox/.local/share/opencode";
const marker = "/workdir/opencode-shell-smoke";
const proof = `opencode-shell-ok-${randomUUID()}`;
const binary = process.env.YOLO_SMOKE_OPENCODE || "opencode";
await mkdir(state, { recursive: true });
// V2 supplies the plugin SDK. Load both the module and a real request hook.
const config = `${state}/config/opencode`;
const plugin = `${config}/plugins/yoloctl-smoke`;
await mkdir(plugin, { recursive: true });
await writeFile(`${plugin}/server.js`, `
import { Plugin } from "@opencode/plugin";
export default Plugin.define({
  id: "yoloctl-smoke",
  async setup(ctx) {
    await ctx.session.hook("context", (request) => {
      request.system.push({ type: "text", text: "yoloctl-plugin-ok" });
    });
  },
});
`);
let previousSession;
try {
  previousSession = await readFile(`${state}/yoloctl-smoke-session`, "utf8");
} catch (error) {
  if (error.code !== "ENOENT") throw error;
}
let requests = 0;
let sawSkill = false;
let sawPlugin = false;
let serverError;
const server = createServer(async (req, res) => {
  try {
    assert.equal(req.url, "/v1/chat/completions");
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const body = JSON.parse(Buffer.concat(chunks));
    assert.equal(body.model, "smoke-model");
    sawSkill ||= JSON.stringify(body).includes("yolo-space-operator");
    sawPlugin ||= body.messages.some(m => m.role === "system" && JSON.stringify(m.content).includes("yoloctl-plugin-ok"));
    requests++;
    note(`model request ${requests} arrived`);
    assert.ok(requests <= 2, "unexpected extra model request");
    if (requests === 1 && previousSession) {
      assert.ok(JSON.stringify(body.messages).includes("opencode-response-ok"), "previous session was not resumed");
    }
    if (requests === 2) {
      assert.ok(body.messages.some(m => m.role === "tool" && JSON.stringify(m.content).includes(proof)));
    }
    assert.ok(body.tools.some(tool => tool.function?.name === "shell"), "shell tool missing");
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    const delta = requests === 1 ? {
      role: "assistant",
      tool_calls: [{ index: 0, id: `call_smoke_${Date.now()}`, type: "function", function: {
        name: "shell", arguments: JSON.stringify({ command: `printf ${proof} | tee ${marker}` }),
      } }],
    } : { role: "assistant", content: "opencode-response-ok" };
    const send = (value, finish) => res.write(`data: ${JSON.stringify({
      id: "smoke", object: "chat.completion.chunk", created: 1, model: "smoke-model",
      choices: [{ index: 0, delta: value, finish_reason: finish }],
    })}\n\n`);
    send(delta, null);
    send({}, requests === 1 ? "tool_calls" : "stop");
    res.end("data: [DONE]\n\n");
  } catch (error) {
    serverError = error;
    res.writeHead(500);
    res.end();
  }
});
await new Promise((resolve, reject) => {
  server.once("error", reject);
  server.listen(0, "127.0.0.1", resolve);
});
const env = {
  ...process.env,
  XDG_DATA_HOME: "/home/sandbox/.local/share",
  XDG_CONFIG_HOME: `${state}/config`, XDG_CACHE_HOME: `${state}/cache`, XDG_STATE_HOME: `${state}/state`,
  NPM_CONFIG_CACHE: `${state}/cache/npm`,
  OPENCODE_DISABLE_AUTOUPDATE: "true", OPENCODE_DISABLE_MODELS_FETCH: "true",
  NO_PROXY: "localhost,127.0.0.1,::1",
  OPENCODE_CONFIG_CONTENT: JSON.stringify({ share: "disabled", providers: {
    "yolo-smoke": {
      package: "@opencode/ai/providers/openai-compatible", name: "Local smoke provider",
      settings: { baseURL: `http://127.0.0.1:${server.address().port}/v1`, apiKey: "synthetic-local-fixture" },
      models: { "smoke-model": { name: "Smoke model", limit: { context: 32000, output: 4096 },
        capabilities: { tools: true }, variants: [{ id: "high" }, { id: "low" }] } },
    },
  } }),
};
// Retain the disposable provider catalog for the later managed TUI launch.
// The server is a run-only fixture; that TUI receives no prompt.
const localConfig = JSON.parse(env.OPENCODE_CONFIG_CONTENT);
delete localConfig.providers["yolo-smoke"].settings.apiKey;
await writeFile(`${config}/opencode.json`, JSON.stringify(localConfig));
// A failed or slow check explains itself: OpenCode's log with the seconds since
// the start, and what its processes do. A quick good run prints one line.
let started = 0;
let log = [];
function note(text) {
  log.push(`[${((Date.now() - started) / 1000).toFixed(1)} s] ${text}`);
}
function show() {
  if (log.length) process.stderr.write(log.join("\n") + "\n");
  log = [];
}
function proc(name) {
  try {
    return readFileSync(`/proc/${name}`, "utf8").trim();
  } catch (error) {
    return error.code; // The process can end meanwhile.
  }
}
// How many processes the kernel ended for lack of memory since the VM started.
const memoryKills = () => /^oom_kill (\d+)/m.exec(proc("vmstat"))?.[1] ?? "unknown";
// Notes the machine and each process of this run. A slow run uses CPU time
// between two notes, a hanging one does not.
function processes(root) {
  note(`load ${proc("loadavg")}, ${/MemAvailable:.*/.exec(proc("meminfo"))?.[0]}, model requests ${requests}`);
  const all = readdirSync("/proc").filter(name => /^\d+$/.test(name)).map(pid => {
    const stat = proc(`${pid}/stat`);
    const fields = stat.slice(stat.lastIndexOf(")") + 2).split(" ");
    return { pid: Number(pid), state: fields[0], parent: Number(fields[1]), ticks: Number(fields[11]) + Number(fields[12]) };
  });
  const own = new Set([root]);
  for (let before = 0; before !== own.size;) {
    before = own.size;
    for (const row of all) if (own.has(row.parent)) own.add(row.pid);
  }
  for (const { pid, state, ticks } of all.filter(row => own.has(row.pid))) {
    note(`pid ${pid} ${proc(`${pid}/comm`)}: state ${state}, CPU ${ticks / 100} s, waits in ${proc(`${pid}/wchan`)}`);
  }
  return own;
}
async function run(args) {
  started = Date.now();
  note(`opencode ${args[0]} starts, memory kills so far ${memoryKills()}`);
  const child = spawn(binary, [...args, "--print-logs", "--log-level", "debug"], { env, stdio: ["ignore", "pipe", "pipe"] });
  const stdout = [];
  child.stdout.on("data", data => stdout.push(data));
  createInterface({ input: child.stderr }).on("line", line => note(`| ${line}`));
  const watch = setInterval(() => {
    processes(child.pid);
    show();
  }, 30000);
  const timeout = setTimeout(() => {
    note("the limit of 120 s is reached, OpenCode is ended now");
    // A child of OpenCode that stays would hold its output open.
    for (const pid of processes(child.pid)) {
      try { process.kill(pid, "SIGKILL"); } catch {}
    }
  }, 120000);
  try {
    const [status, signal] = await once(child, "close");
    note(`ended with exit status ${status}, signal ${signal}, model requests ${requests}, memory kills so far ${memoryKills()}`);
    if (status !== 0) note(`its output: ${Buffer.concat(stdout)}`);
    console.log(`opencode ${args[0]}: ${((Date.now() - started) / 1000).toFixed(1)} s`);
    assert.ifError(serverError);
    assert.equal(status, 0, `OpenCode ${args[0]} failed`);
    return Buffer.concat(stdout).toString();
  } finally {
    clearTimeout(timeout);
    clearInterval(watch);
  }
}
try {
  const output = await run(["run", "--standalone", "--auto", "--format", "json", "--model", "yolo-smoke/smoke-model", "--title", "yoloctl smoke",
    ...(previousSession ? ["--session", previousSession] : []), "Execute the requested shell tool, then stop."]);
  assert.equal(requests, 2);
  assert.ok(sawSkill, "operator skill was not advertised to the model");
  assert.ok(sawPlugin, "OpenCode plugin hook was not applied");
  assert.equal(await readFile(marker, "utf8"), proof);
  const events = output.trim().split("\n").map(line => JSON.parse(line));
  const answer = events.filter(event => event.type === "text");
  assert.ok(answer.map(event => event.part.text).join("").includes("opencode-response-ok"));
  const session = answer[0].sessionID;
  assert.match(session, /^ses_/);
  if (previousSession) assert.equal(session, previousSession);
  const history = JSON.parse(await run(["session", "--standalone", "export", session]));
  assert.equal(history.info.id, session);
  assert.ok(JSON.stringify(history.messages).includes(proof), "session export lost the current tool call");
  assert.ok(JSON.stringify(history.messages).includes("opencode-response-ok"), "session export lost the response");
  await writeFile(`${state}/yoloctl-smoke-session`, session);
  console.log("PASS: OpenCode 2 CLI, plugin hook, shell tool without PTYs, operator skill and persistent session (local model fixture)");
} catch (error) {
  show();
  throw error;
} finally {
  server.closeAllConnections();
  await new Promise(resolve => server.close(resolve));
}
