import { execFile, spawn } from "node:child_process";
import { randomBytes, randomUUID } from "node:crypto";
import { once } from "node:events";
import { mkdir, mkdtemp, open, readFile, realpath, rename, rmdir, unlink } from "node:fs/promises";
import { createServer } from "node:net";
import { dirname, join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { promisify } from "node:util";
import { fileURLToPath } from "node:url";
import { contract } from "./contract.js";

const run = promisify(execFile);
const storeRoot = process.env.YOLOCTL_CHAT_CONFIG === "@legacy-airc-member-config@" ?
  "@legacy-airc-state-dir@" : "@managed-airc-state-dir@";
const clientState = join(storeRoot, "space");
const recipe = "/usr/local/share/yoloctl/opencode-chat-delivery/README.md";
const sink = fileURLToPath(new URL("./sink.mjs", import.meta.url));
const aircArgs = ["--state-dir", storeRoot];
const observationRoot = "/run/yoloctl/agent";

// The launch wrapper names one private folder: a generation, or the launch of
// an unmanaged session.
function observationFile() {
  const { YOLOCTL_AGENT_GEN: generation, YOLOCTL_AGENT_LAUNCH: launch } = process.env;
  let folder;
  if (launch === undefined && /^[1-9][0-9]*$/.test(generation)) folder = `gen-${generation}`;
  if (generation === undefined && /^[0-9a-f]{64}$/.test(launch)) folder = `launch-${launch}`;
  return folder && join(observationRoot, folder, "opencode-airc.json");
}

async function observeBinding(file, state, job) {
  if (!file || (job && !job.registeredSince)) return;
  const report = JSON.stringify(job ? {
    root: job.root, directory: job.directory, pid: job.child.pid, since: job.registeredSince, state,
  } : { state });
  const temporary = job ? `${file}.${process.pid}.${randomUUID()}` : file;
  let created = false;
  try {
    const handle = await open(temporary, "wx", 0o600);
    created = true;
    try {
      await handle.writeFile(report);
    } finally {
      await handle.close();
    }
    if (job) await rename(temporary, file);
  } catch {
    // The recipe needs positive evidence. An optional report cannot change
    // the result of Listen or Stop.
    if (created) await unlink(temporary).catch(() => {});
  }
}
// The chosen conversation survives restart and recreate on the box's own
// cache mount; a copied, destroyed or cleared box has none.
const savedChoice = join("@box-cache-dir@", "opencode-airc-listener.json");
const connect = 'airc connect space --config "$YOLOCTL_CHAT_CONFIG"';
const guide = "Chat messages go to the conversation where you started the listener, even when another conversation is on screen. " +
  "OpenCode can read them during its current task and chooses the model and effort. " +
  "Chat counts a message as delivered when OpenCode confirms it saved the message. " +
  "It still counts if you cancel the message or start a new conversation before the agent reads it. " +
  "The new conversation does not get it. Without confirmation, the listener stops and the message stays pending.";
const unverified = "OpenCode could not verify the conversation saved for Chat. " +
  "In the conversation you want to use, ask the agent to call `airc_listen_here`.";

// messageID returns a new ID in OpenCode's own form: the low 48 bits of the
// time in milliseconds times 4096, in hex, then 14 random characters.
function messageID() {
  const digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz";
  const time = BigInt.asUintN(48, BigInt(Date.now()) * 4096n).toString(16).padStart(12, "0");
  return `msg_${time}${Array.from(randomBytes(14), byte => digits[byte % 62]).join("")}`;
}

// explain renders a failure as the text the agent sees: AIRC's own
// diagnostic (printed as "! …") when there is one, with its remedy.
// A stopped client: AIRC's "! session space is stopped" diagnostic, or the
// status of an explicitly disconnected client, which starts "stopped;".
function explain(error) {
  const output = `${error?.stdout ?? ""}\n${error?.stderr ?? ""}`;
  const diagnostic = [...output.matchAll(/^! (.+)$/gm)].at(-1)?.[1];
  if (error?.stopped || /session space is stopped/.test(diagnostic ?? "")) {
    return `The AIRC client space is stopped. Run ${connect}, then call airc_listen_here again.`;
  }
  const reason = diagnostic ?? (error instanceof Error ? error.message : String(error));
  return `${reason} Then call airc_listen_here again.`;
}

// Every read, compare and write of the saved choice holds one exclusive
// flock on a lock file beside it, across all OpenCode workers in the box.
// Node has no flock, so a util-linux flock process holds it: once cat echoes
// the probe byte, the lock is held; closing cat's input releases it, and so
// does the end of this process.
const choiceLock = `${savedChoice}.lock`;

async function withChoiceLock(action) {
  await mkdir(dirname(savedChoice), { recursive: true, mode: 0o700 });
  const holder = spawn("flock", ["--exclusive", choiceLock, "cat"], { stdio: ["pipe", "pipe", "pipe"] });
  const exited = new Promise(resolve => holder.once("close", (code, signal) => resolve({ code, signal })));
  holder.on("error", () => {});
  let stderr = "";
  holder.stderr.setEncoding("utf8").on("data", chunk => { stderr = (stderr + chunk).slice(-1024); });
  const locked = new Promise(resolve => holder.stdout.once("data", () => resolve(true)));
  holder.stdin.write("x");
  const acquired = await Promise.race([locked, exited.then(() => false)]);
  try {
    if (!acquired) {
      const { code, signal } = await exited;
      throw new Error(`The saved listener choice could not be locked (${signal ? `signal ${signal}` : `exit code ${code}`}${stderr ? `: ${stderr.trim()}` : ""}).`);
    }
    return await action();
  } finally {
    holder.stdin.end();
    await exited;
  }
}

async function loadChoice() {
  let text;
  try {
    text = await readFile(savedChoice, "utf8");
  } catch (error) {
    if (error.code === "ENOENT") return undefined;
    throw error;
  }
  let saved;
  try {
    saved = JSON.parse(text);
  } catch {
    saved = undefined;
  }
  if (typeof saved?.root !== "string" || !saved.root || typeof saved.directory !== "string" || !saved.directory) {
    throw Object.assign(new Error(`${savedChoice} does not name a conversation and a directory.`), { malformed: true });
  }
  return saved;
}

// saveChoice publishes this binding as the box's saved choice, under the lock.
async function saveChoice(job) {
  await withChoiceLock(async () => {
    const temporary = `${savedChoice}.${process.pid}.tmp`;
    await unlink(temporary).catch(error => { if (error.code !== "ENOENT") throw error; });
    const file = await open(temporary, "wx", 0o600);
    try {
      await file.writeFile(JSON.stringify({ root: job.root, directory: job.directory }) + "\n");
      await file.sync();
    } finally {
      await file.close();
    }
    await rename(temporary, savedChoice);
  });
}

// forgetChoice removes the saved choice, under the lock, only when it names
// this root and directory, and reports whether it did. No saved choice
// returns false. A malformed choice can restore nothing and is removed; a
// read error is thrown.
async function forgetChoice(root, directory) {
  return withChoiceLock(async () => {
    let saved;
    try {
      saved = await loadChoice();
    } catch (error) {
      if (!error.malformed) throw error;
      await unlink(savedChoice);
      return true;
    }
    if (!saved || saved.root !== root || saved.directory !== directory) return false;
    await unlink(savedChoice);
    return true;
  });
}

async function setup(ctx) {
  // OpenCode runs one instance of this plugin for each directory.
  const directory = ctx.location.directory;
  let binding;
  let disposed = false;

  // The conversation must be a root of this directory.
  async function verify(root, signal) {
    let info;
    try {
      info = await ctx.session.get({ sessionID: root }, { signal });
    } catch {
      signal.throwIfAborted();
    }
    if (!info) throw Object.assign(new Error("OpenCode could not read this conversation."), { unverified: true });
    if (info.id !== root || info.parentID || info.location?.directory !== directory) {
      throw Object.assign(new Error("Run this tool in the intended OpenCode root conversation."), { unverified: true });
    }
  }

  // dispatch returns once OpenCode confirms that it saved this very message.
  // The agent can read it at its next step, and nothing here waits for that.
  async function dispatch(job, text) {
    await verify(job.root, job.signal);
    const id = messageID();
    const saved = await ctx.session.prompt({ sessionID: job.root, id, text, delivery: "steer" }, { signal: job.signal });
    if (saved?.type !== "user" || saved.sessionID !== job.root || saved.id !== id) {
      throw new Error("OpenCode did not confirm the AIRC batch.");
    }
  }

  async function accept(job, socket) {
    const chunks = [];
    try {
      socket.on("data", chunk => chunks.push(chunk));
      await once(socket, "end", { signal: job.signal });
      const packet = JSON.parse(Buffer.concat(chunks).toString("utf8"));
      job.signal.throwIfAborted();
      if (packet.subscriber !== String(job.child?.pid) ||
          packet.stateDir !== await realpath(clientState) || typeof packet.text !== "string" || !packet.text) {
        throw new Error("The AIRC sink did not match this box's delivery consumer.");
      }
      if (job.receiving) throw new Error("The AIRC receiver already has a batch in progress.");
      job.receiving = dispatch(job, packet.text);
      try {
        await job.receiving;
        socket.end("ok\n");
      } finally {
        job.receiving = undefined;
      }
    } catch (error) {
      if (!socket.destroyed) socket.end(`OpenCode delivery failed: ${error}\n`);
    }
  }

  function close(job) {
    if (job.closing) return job.closing;
    job.abort.abort();
    job.closing = (async () => {
      await job.ready.catch(() => {});
      for (const socket of job.sockets) socket.destroy();
      if (job.server) await new Promise(resolve => job.server.close(resolve));
      if (job.child) {
        if (job.child.exitCode === null && job.child.signalCode === null) job.child.kill("SIGTERM");
        await job.exited;
      }
      await job.receiving?.catch(() => {});
      if (job.socketDir) {
        try {
          await unlink(join(job.socketDir, "sink.sock"));
        } catch (error) {
          if (error.code !== "ENOENT") throw error;
        }
        await rmdir(job.socketDir);
      }
    })().finally(() => { if (binding === job) binding = undefined; });
    return job.closing;
  }

  const observation = observationFile();
  const canListen = ["get", "prompt"].every(name => typeof ctx.session?.[name] === "function");

  async function start(job) {
    await verify(job.root, job.signal);
    job.socketDir = await mkdtemp("/tmp/airc-opencode-");
    const filename = join(job.socketDir, "sink.sock");
    job.server = createServer({ allowHalfOpen: true }, socket => {
      job.sockets.add(socket);
      socket.on("close", () => job.sockets.delete(socket));
      void accept(job, socket);
    });
    job.server.listen(filename);
    await once(job.server, "listening");
    job.signal.throwIfAborted();
    const wake = process.env.AIRC_DELIVERY_WAKE === "messages" ? "messages" : "mentions";
    job.child = spawn("airc", [...aircArgs, "subscribe", "space", "--wake", wake, "--sink-timeout", "0",
      "--", "node", sink, filename], { stdio: ["ignore", "pipe", "pipe"] });
    // Keep the subscriber's last diagnostic lines for an arming failure.
    job.output = "";
    for (const stream of [job.child.stdout, job.child.stderr]) {
      stream.setEncoding("utf8").on("data", chunk => { job.output = (job.output + chunk).slice(-4096); });
    }
    job.exited = new Promise(resolve => job.child.once("close", (code, signal) => resolve({ code, signal })));
    job.child.on("error", () => {});
    void job.exited.then(({ code, signal }) => {
      if (!job.signal.aborted) {
        const outcome = signal ? `signal ${signal}` : code == null ? "failed to start" : `exit code ${code}`;
        if (job.listening) {
          toast(`AIRC listening ended (${outcome}). Check airc status space and use airc deliveries space --show ID to read any pending batch.`);
        } else {
          job.armingError = Object.assign(new Error(`The AIRC subscriber ended before arming (${outcome}). Check airc status space.`),
            { stdout: job.output });
        }
      }
      return close(job);
    }).catch(() => {});
    for (;;) {
      job.signal.throwIfAborted();
      let stdout;
      try {
        ({ stdout } = await run("airc", [...aircArgs, "status", "space"], { signal: job.signal }));
      } catch (error) {
        job.signal.throwIfAborted();
        if (/^! session space is stopped;/m.test(`${error.stdout}\n${error.stderr}`)) throw error;
        // The client can miss its own short limit on a busy machine. The
        // subscriber runs, and its own end ends this wait.
        await sleep(1000, undefined, { signal: job.signal });
        continue;
      }
      if (stdout.startsWith("stopped;")) throw Object.assign(new Error("The AIRC client space is stopped."), { stopped: true });
      const consumer = /^delivery consumer: (.+)$/m.exec(stdout)?.[1];
      if (!consumer) throw new Error("Check that the box is enrolled and that airc status space works.");
      if (consumer.startsWith(`subscribe pid=${job.child.pid} `)) {
        const since = /(?:^| )since=(\S+)/.exec(consumer)?.[1];
        if (since && Number.isFinite(Date.parse(since))) job.registeredSince = since;
        break;
      }
      if (consumer !== "none") throw new Error(`Another AIRC consumer already holds this client (${consumer}).`);
      await sleep(100, undefined, { signal: job.signal });
    }
    job.signal.throwIfAborted();
    job.listening = true;
    await observeBinding(observation, "armed", job);
    let kept = "";
    try {
      await saveChoice(job);
    } catch (error) {
      kept = ` This choice could not be saved for a restart (${error.message}).`;
    }
    return `Listening in ${job.root}.${kept} ${guide} Recipe ${recipe}`;
  }

  async function listen(root, cancel) {
    if (disposed || !root) throw new Error("OpenCode delivery is unavailable in this conversation.");
    cancel?.throwIfAborted();
    if (!canListen) {
      throw new Error("This OpenCode worker lacks the chat delivery API. Use the installed AIRC skill to check chat.");
    }
    if (binding) {
      if (binding.closing || binding.signal.aborted) {
        throw new Error("The AIRC listener is stopping. Try once it has stopped.");
      }
      if (binding.root === root) return binding.ready;
      throw new Error("Stop the current AIRC binding before starting another.");
    }
    const abort = new AbortController();
    const job = { root, directory, abort, signal: abort.signal, sockets: new Set() };
    binding = job;
    job.ready = start(job);
    const abortArming = () => abort.abort();
    cancel?.addEventListener("abort", abortArming, { once: true });
    try {
      return await job.ready;
    } catch (error) {
      await close(job).catch(() => toast("The AIRC listener stopped, but its local socket folder could not be removed."));
      throw job.armingError ?? error;
    } finally {
      cancel?.removeEventListener("abort", abortArming);
    }
  }

  // A resumed launch names its root. The listener chosen before the restart
  // returns once, when that root, in this directory, is open on the screen. A
  // fresh launch names none and stays disarmed.
  const resumed = process.env.YOLOCTL_OPENCODE_RESUME_ID;
  let restoreDone = !resumed;
  let restoring = false;
  async function foreground(root) {
    if (restoreDone || root !== resumed) return;
    restoreDone = true;
    // An explicit Stop or Listen supersedes a restore still pending.
    restoring = true;
    let saved;
    try {
      saved = await withChoiceLock(loadChoice);
    } catch (error) {
      warnRestore(`The saved AIRC listener choice could not be read (${error.message}). Call airc_listen_here in the conversation that should receive chat deliveries.`);
      return;
    }
    if (!restoring || !saved || saved.root !== root || saved.directory !== directory || disposed || binding) return;
    try {
      await listen(root);
    } catch (error) {
      warnRestore(error.unverified ? unverified : `AIRC listening was not restored in ${root}. ${explain(error)}`);
    }
  }
  function warnRestore(message) {
    if (restoring && !disposed) toast(message);
  }

  async function stop(root) {
    if (root === resumed) {
      restoreDone = true;
      restoring = false;
    }
    try {
      if (binding && binding.root !== root) {
        return `AIRC listening continues. Stop it from the bound conversation ${binding.root}.`;
      }
      const listening = binding;
      if (listening) await close(listening);
      let forgotten;
      try {
        forgotten = await forgetChoice(root, directory);
      } catch (error) {
        return `${listening ? "AIRC listening stopped, but" : "This OpenCode worker has no AIRC listener, and"} the saved listener choice could not be checked (${error instanceof Error ? error.message : String(error)}). It may be restored after a restart; remove ${savedChoice} if it should not be.`;
      }
      if (!listening) {
        return forgotten ? "This OpenCode worker has no AIRC listener. No listener is restored after a restart." :
          "This OpenCode worker has no AIRC listener.";
      }
      return "AIRC listening stopped and is not restored after a restart. Check airc deliveries space for a pending batch.";
    } catch (error) {
      return `AIRC listening could not be stopped cleanly: ${error instanceof Error ? error.message : String(error)}`;
    }
  }

  const screen = await ctx.rpc.register(contract, {
    async foreground({ sessionID }) {
      void foreground(sessionID);
      return {};
    },
  });
  function toast(message) {
    void screen.events.emit("notice", { message }).catch(() => {});
  }

  const input = { type: "object", properties: {}, additionalProperties: false };
  await ctx.tool.transform(editor => {
    editor.add({
      name: "airc_listen_here",
      description: "Listen for AIRC deliveries in this OpenCode root conversation.",
      input,
      options: { codemode: false },
      async execute(_input, context) {
        try {
          const content = await listen(context.sessionID, context.signal);
          restoring = false;
          return { content };
        } catch (error) {
          return { content: `AIRC listening is not active. ${explain(error)}` };
        }
      },
    });
    editor.add({
      name: "airc_stop_listening",
      description: "Stop the AIRC listener in this conversation. Leave any pending batch in AIRC.",
      input,
      options: { codemode: false },
      execute: async (_input, context) => ({ content: await stop(context.sessionID) }),
    });
  });
  if (canListen) void observeBinding(observation, "ready");

  return async () => {
    disposed = true;
    if (binding) await close(binding);
  };
}

export default { id: "yoloctl.airc-delivery", setup };
