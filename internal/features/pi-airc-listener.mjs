import { execFile, spawn } from "node:child_process";
import { once } from "node:events";
import { access, mkdtemp, rm } from "node:fs/promises";
import { createServer } from "node:net";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { promisify } from "node:util";

const exec = promisify(execFile);
const sink = "/usr/local/share/yoloctl/opencode-chat-delivery/sink.mjs";
const stores = new Map([
  ["/var/lib/yoloctl/box-data/chat-member/client.toml", "/var/lib/yoloctl/box-data/airc"],
  ["/run/yoloctl/chat/member/client.toml", "/home/sandbox/.local/state/airc"],
]);

export function piAIRCListener(pi, report) {
  const store = stores.get(process.env.YOLOCTL_CHAT_CONFIG);
  let current;
  let ready = false;
  let job;

  const sessionId = ctx => ctx.sessionManager?.getSessionId?.();

  function observed() {
    return job?.since && job.session === current ?
      { clear_ready: ready, listener_pid: job.child.pid, listener_since: job.since } : { clear_ready: ready };
  }

  function close(active) {
    if (active.closing) return active.closing;
    active.stop.abort();
    active.closing = (async () => {
      await active.starting?.catch(() => {});
      for (const socket of active.sockets) socket.destroy();
      if (active.server?.listening) await new Promise(resolve => active.server.close(resolve));
      if (active.child?.exitCode === null && active.child.signalCode === null) active.child.kill("SIGTERM");
      if (active.exited) await active.exited;
      if (active.dir) await rm(active.dir, { recursive: true, force: true });
    })().finally(() => { if (job === active) job = undefined; });
    return active.closing;
  }

  async function accept(active, socket, ctx) {
    try {
      const chunks = [];
      socket.on("data", chunk => chunks.push(chunk));
      await once(socket, "end", { signal: active.stop.signal });
      const packet = JSON.parse(Buffer.concat(chunks).toString("utf8"));
      const id = /^\[airc id=([0-9a-f-]{36}) session=space(?: |\])/.exec(packet.text ?? "")?.[1];
      if (!id || packet.subscriber !== String(active.child?.pid) || packet.stateDir !== join(store, "space") ||
          job !== active || current !== active.session || active.stop.signal.aborted || active.pending) {
        throw new Error("the Pi conversation no longer owns this AIRC delivery");
      }
      const accepted = Promise.withResolvers();
      const pending = { text: packet.text, done: accepted.resolve };
      active.pending = pending;
      const abort = () => accepted.reject(new Error("the Pi conversation ended before receiving the batch"));
      active.stop.signal.addEventListener("abort", abort, { once: true });
      // Pi can move a queued follow-up into the editor on Escape or dequeue.
      // Observe the restored batch after Pi handles the input; never consume the key.
      let unsubscribe;
      try {
        unsubscribe = ctx.ui.onTerminalInput(() => {
          queueMicrotask(() => {
            if (active.pending === pending && !ctx.hasPendingMessages() && ctx.ui.getEditorText().includes(packet.text.trimEnd())) {
              accepted.reject(new Error("Pi restored this delivery to its editor; the AIRC batch remains pending"));
            }
          });
        });
        pi.sendUserMessage(packet.text, { deliverAs: "followUp" });
        await accepted.promise;
        socket.end("ok\n");
      } finally {
        unsubscribe?.();
        active.stop.signal.removeEventListener("abort", abort);
        active.pending = undefined;
      }
    } catch (error) {
      if (!socket.destroyed) socket.end(`Pi delivery failed: ${error.message}\n`);
    }
  }

  pi.on("message_start", ({ message }, ctx) => {
    const active = job;
    if (!active?.pending || current !== active.session || current !== sessionId(ctx) || message.role !== "user") return;
    const text = typeof message.content === "string" ? message.content :
      message.content?.map(part => part.type === "text" ? part.text : "").join("\n");
    if (text === active.pending.text) active.pending.done();
  });

  pi.on("session_start", async (_event, ctx) => {
    current = sessionId(ctx);
    if (store) {
      try {
        await access(sink);
        ready = true;
      } catch {
        ready = false;
      }
    }
    report(ctx, observed());
  });

  pi.on("session_shutdown", async () => {
    current = undefined;
    if (job) await close(job);
  });

  async function start(active, ctx) {
    const signal = active.stop.signal;
    const { stdout } = await exec("airc", ["status", "space"], { signal });
    if (!stdout.startsWith("connected; ") || !/^delivery consumer: none$/m.test(stdout) ||
        !/^waiter: none$/m.test(stdout) || !/^delivery: (?:unused$|.*\bpending=none(?: |$))/m.test(stdout)) {
      throw new Error("inspect airc status space and resolve any old listener or pending delivery");
    }
    active.dir = await mkdtemp("/tmp/airc-pi-");
    signal.throwIfAborted();
    const socket = join(active.dir, "sink.sock");
    active.server = createServer({ allowHalfOpen: true }, conn => {
      active.sockets.add(conn);
      conn.on("error", () => {});
      conn.on("close", () => active.sockets.delete(conn));
      void accept(active, conn, ctx);
    });
    active.server.listen(socket);
    await once(active.server, "listening", { signal });
    active.child = spawn("airc", ["subscribe", "space", "--wake", active.wake, "--sink-timeout", "0",
      "--", "node", sink, socket], { stdio: "ignore" });
    active.child.on("error", () => {});
    active.exited = once(active.child, "close").catch(() => {});
    void active.exited.then(async () => {
      if (job !== active || active.stop.signal.aborted) return;
      await close(active);
      report(ctx, observed());
      ctx.ui.notify("AIRC listener ended. Inspect airc status space before calling /airc-listen again.", "warning");
    }).catch(() => {});
    for (;;) {
      signal.throwIfAborted();
      const { stdout } = await exec("airc", ["status", "space"], { signal });
      const line = /^delivery consumer: (.+)$/m.exec(stdout)?.[1];
      const since = line?.startsWith(`subscribe pid=${active.child.pid} `) && / since=(\S+)/.exec(line)?.[1];
      if (since && Number.isFinite(Date.parse(since))) {
        active.since = since;
        break;
      }
      if (!stdout.startsWith("connected; ") || line !== "none") throw new Error("the named AIRC client changed while arming");
      await sleep(100, undefined, { signal });
    }
  }

  pi.registerCommand("airc-listen", {
    description: "Listen for AIRC in this Pi conversation (optional: mentions or messages)",
    async handler(args, ctx) {
      if (!ready || !current || current !== sessionId(ctx)) {
        ctx.ui.notify("Connect the enrolled AIRC client and check the installed chat feature before listening.", "error");
        return;
      }
      if (job) {
        ctx.ui.notify("This conversation already has an AIRC listener or is still arming it.", "info");
        return;
      }
      const requested = args.trim();
      if (requested && requested !== "mentions" && requested !== "messages") {
        ctx.ui.notify("Use /airc-listen, /airc-listen mentions or /airc-listen messages.", "error");
        return;
      }
      const wake = requested || (process.env.AIRC_DELIVERY_WAKE === "messages" ? "messages" : "mentions");
      const active = { session: current, wake, stop: new AbortController(), sockets: new Set() };
      job = active;
      const signal = active.stop.signal;
      try {
        active.starting = start(active, ctx);
        await active.starting;
        signal.throwIfAborted();
        report(ctx, observed());
        ctx.ui.notify(`Listening for AIRC in this conversation (wake=${wake}).`, "info");
      } catch (error) {
        await close(active);
        if (current === active.session) {
          report(ctx, observed());
          ctx.ui.notify(`AIRC listener could not start: ${error.message}`, "error");
        }
      }
    },
  });
}
