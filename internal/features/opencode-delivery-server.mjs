import { execFile, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, realpath, rmdir, unlink } from "node:fs/promises";
import { createServer } from "node:net";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { promisify } from "node:util";
import { fileURLToPath } from "node:url";

const run = promisify(execFile);
const storeRoot = "@managed-airc-state-dir@";
const clientState = join(storeRoot, "space");
const recipe = "/usr/local/share/yoloctl/opencode-chat-delivery/README.md";
const sink = fileURLToPath(new URL("./sink.mjs", import.meta.url));
const aircArgs = ["--state-dir", storeRoot];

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

export default async function ({ client }) {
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
    job.child = spawn("airc", [...aircArgs, "subscribe", "space", "--wake", "mentions", "--sink-timeout", "0",
      "--", "node", sink, filename], { stdio: "ignore" });
    job.exited = new Promise(resolve => job.child.once("close", (code, signal) => resolve({ code, signal })));
    job.child.on("error", () => {});
    void job.exited.then(({ code, signal }) => {
      if (!job.signal.aborted) {
        const outcome = signal ? `signal ${signal}` : code == null ? "failed to start" : `exit code ${code}`;
        if (job.listening) {
          toast(`AIRC listening ended (${outcome}). Check airc status space and use airc deliveries space --show ID to read any pending batch.`);
        } else {
          job.armingError = new Error(`The AIRC subscriber ended before arming (${outcome}). Check airc status space.`);
        }
      }
      return close(job);
    }).catch(() => {});
    for (;;) {
      job.signal.throwIfAborted();
      const { stdout } = await run("airc", [...aircArgs, "status", "space"], { signal: job.signal });
      const consumer = /^delivery consumer: (.+)$/m.exec(stdout)?.[1];
      if (!consumer) throw new Error("Check that the box is enrolled and that airc status space works.");
      if (consumer.startsWith(`subscribe pid=${job.child.pid} `)) break;
      if (consumer !== "none") throw new Error("Another AIRC consumer already holds this client.");
      await sleep(100, undefined, { signal: job.signal });
    }
    job.signal.throwIfAborted();
    job.listening = true;
    return `Listening in ${job.root} (${describe(selected)}). Recipe ${recipe}`;
  }

  async function listen(context) {
    if (disposed || !context.sessionID || !context.directory) throw new Error("OpenCode delivery is unavailable in this conversation.");
    context.abort?.throwIfAborted();
    const required = ["get", "messages", "prompt"];
    if (!required.every(name => typeof client?.session?.[name] === "function")) {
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

  return {
    tool: {
      airc_listen_here: {
        description: "Listen for AIRC mentions in this OpenCode root conversation.",
        args: {},
        execute: (_args, context) => listen(context),
      },
      airc_stop_listening: {
        description: "Stop the AIRC listener in this conversation. Leave any pending batch in AIRC.",
        args: {},
        async execute(_args, context) {
          if (!binding) return "This OpenCode worker has no AIRC listener.";
          if (binding.root !== context.sessionID || binding.directory !== context.directory) {
            throw new Error(`Stop AIRC listening from the bound conversation ${binding.root}.`);
          }
          await close(binding);
          return "AIRC listening stopped. Check airc deliveries space for a pending batch.";
        },
      },
    },
    async dispose() {
      disposed = true;
      if (binding) await close(binding);
    },
  };
}
