import { execFile, spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { once } from "node:events";
import { mkdir, mkdtemp, open, readFile, realpath, rename, rmdir, unlink } from "node:fs/promises";
import { createServer } from "node:net";
import { dirname, join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { promisify } from "node:util";
import { fileURLToPath } from "node:url";

const run = promisify(execFile);
const storeRoot = process.env.YOLOCTL_CHAT_CONFIG === "@legacy-airc-member-config@" ?
  "@legacy-airc-state-dir@" : "@managed-airc-state-dir@";
const clientState = join(storeRoot, "space");
const recipe = "/usr/local/share/yoloctl/opencode-chat-delivery/README.md";
const sink = fileURLToPath(new URL("./sink.mjs", import.meta.url));
const aircArgs = ["--state-dir", storeRoot];
const observationRoot = "/run/yoloctl/agent";

function observationFile() {
  const generation = process.env.YOLOCTL_AGENT_GEN ?? "";
  if (!/^[1-9][0-9]*$/.test(generation)) return undefined;
  return join(observationRoot, `gen-${generation}`, "opencode-airc.json");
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
const picker = "After changing models in the picker, send one normal prompt in this conversation. " +
  "The next chat delivery uses its saved model.";

function settings(agent, providerID, modelID, variant) {
  if (typeof agent !== "string" || !agent || typeof providerID !== "string" || !providerID ||
      typeof modelID !== "string" || !modelID) return undefined;
  const selected = { agent, model: { providerID, modelID } };
  if (typeof variant === "string" && variant && variant !== "default") selected.variant = variant;
  return selected;
}

function describe(selected) {
  return `${selected.agent}, ${selected.model.providerID}/${selected.model.modelID}` +
    (selected.variant ? `, variant ${selected.variant}` : ", default variant");
}

function request(job) {
  return { path: { id: job.root }, query: { directory: job.directory }, signal: job.signal };
}

function data(reply, explanation) {
  if (reply?.data == null || reply.error) throw new Error(explanation);
  return reply.data;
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

export default async function ({ client, directory }) {
  let binding;
  let disposed = false;

  function toast(message) {
    Promise.resolve().then(() => client.tui?.showToast({ body: {
      title: "AIRC delivery", message, variant: "warning",
    }})).catch(() => {});
  }

  async function savedSettings(job) {
    const info = data(await client.session.get(request(job)), "OpenCode could not read this conversation.");
    if (info.id !== job.root || info.parentID || info.directory !== job.directory) {
      throw new Error("Run this tool in the intended OpenCode root conversation.");
    }
    const current = settings(info.agent, info.model?.providerID, info.model?.id, info.model?.variant);
    if (current) return current;
    const messages = data(await client.session.messages(request(job)), "OpenCode could not read this conversation's messages.");
    if (!Array.isArray(messages)) throw new Error("OpenCode returned an unsupported message list.");
    for (const { info: user } of [...messages].reverse()) {
      if (user?.role !== "user" || user.sessionID !== job.root) continue;
      const previous = settings(user.agent, user.model?.providerID, user.model?.modelID,
        user.model?.variant ?? user.variant);
      if (previous) return previous;
    }
    throw new Error("This conversation has no saved agent and model. Send a normal turn, then call airc_listen_here.");
  }

  async function dispatch(job, text) {
    const selected = await savedSettings(job);
    job.signal.throwIfAborted();
    const reply = await client.session.prompt({
      ...request(job), body: { ...selected, parts: [{ type: "text", text }] },
    });
    if (reply?.error) throw new Error("OpenCode could not submit the AIRC batch.");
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
  const canListen = ["get", "messages", "prompt"].every(name => typeof client?.session?.[name] === "function");
  if (canListen) void observeBinding(observation, "ready");

  async function start(job) {
    const selected = await savedSettings(job);
    job.signal.throwIfAborted();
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
      const { stdout } = await run("airc", [...aircArgs, "status", "space"], { signal: job.signal });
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
    return `Listening in ${job.root} (${describe(selected)}).${kept} ${picker} Recipe ${recipe}`;
  }

  async function listen(context) {
    if (disposed || !context.sessionID || !context.directory) throw new Error("OpenCode delivery is unavailable in this conversation.");
    context.abort?.throwIfAborted();
    if (!canListen) {
      throw new Error("This OpenCode worker lacks the chat delivery API. Use the installed AIRC skill to check chat.");
    }
    if (binding) {
      if (binding.closing || binding.signal.aborted) {
        throw new Error("The AIRC listener is stopping. Try once it has stopped.");
      }
      if (binding.root === context.sessionID && binding.directory === context.directory) return binding.ready;
      throw new Error("Stop the current AIRC binding before starting another.");
    }
    const abort = new AbortController();
    const job = { root: context.sessionID, directory: context.directory, abort, signal: abort.signal, sockets: new Set() };
    binding = job;
    job.ready = start(job);
    const abortArming = () => abort.abort();
    context.abort?.addEventListener("abort", abortArming, { once: true });
    try {
      return await job.ready;
    } catch (error) {
      await close(job).catch(() => toast("The AIRC listener stopped, but its local socket folder could not be removed."));
      throw job.armingError ?? error;
    } finally {
      context.abort?.removeEventListener("abort", abortArming);
    }
  }

  // A resumed launch names its root; only that root, in this directory,
  // gets the listener chosen before the restart back. A fresh launch names
  // none and stays disarmed.
  const resumed = process.env.YOLOCTL_OPENCODE_RESUME_ID;
  // An explicit Stop in the resumed root supersedes a restore still pending.
  let restoreStopped = false;
  // A startup restore runs before the TUI connects, and a toast sent then is
  // lost. Its warning is shown once both are known, in either order: the
  // restore failed, and the TUI showed an event (the first prompt or the
  // first idle session).
  let startupWarning;
  let tuiVisible = false;
  function warnAtStartup(message) {
    if (restoreStopped) return;
    startupWarning = message;
    if (tuiVisible) showStartupWarning();
  }
  function tuiShown() {
    tuiVisible = true;
    showStartupWarning();
  }
  function showStartupWarning() {
    if (startupWarning === undefined) return;
    const message = startupWarning;
    startupWarning = undefined;
    toast(message);
  }
  async function restore() {
    let saved;
    try {
      saved = await withChoiceLock(loadChoice);
    } catch (error) {
      warnAtStartup(`The saved AIRC listener choice could not be read (${error.message}). Call airc_listen_here in the conversation that should receive chat deliveries.`);
      return;
    }
    if (restoreStopped || !saved || saved.root !== resumed || saved.directory !== directory || disposed || binding) return;
    try {
      await listen({ sessionID: saved.root, directory: saved.directory });
    } catch (error) {
      warnAtStartup(`AIRC listening was not restored in ${saved.root}. ${explain(error)}`);
    }
  }
  if (resumed) void restore();

  return {
    tool: {
      airc_listen_here: {
        description: "Listen for AIRC deliveries in this OpenCode root conversation.",
        args: {},
        async execute(_args, context) {
          try {
            const reply = await listen(context);
            startupWarning = undefined;
            return reply;
          } catch (error) {
            return `AIRC listening is not active. ${explain(error)}`;
          }
        },
      },
      airc_stop_listening: {
        description: "Stop the AIRC listener in this conversation. Leave any pending batch in AIRC.",
        args: {},
        async execute(_args, context) {
          if (context.sessionID === resumed && context.directory === directory) {
            restoreStopped = true;
            startupWarning = undefined;
          }
          try {
            if (binding && (binding.root !== context.sessionID || binding.directory !== context.directory)) {
              return `AIRC listening continues. Stop it from the bound conversation ${binding.root}.`;
            }
            const listening = binding;
            if (listening) await close(listening);
            let forgotten;
            try {
              forgotten = await forgetChoice(context.sessionID, context.directory);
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
        },
      },
    },
    async event({ event }) {
      if (event?.type === "session.idle") tuiShown();
    },
    async "chat.message"() {
      tuiShown();
    },
    async dispose() {
      disposed = true;
      if (binding) await close(binding);
    },
  };
}
