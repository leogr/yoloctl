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
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const wakes = new Set(["mentions", "messages", "all"]);
const occupiedClient = "another listener owns this client. Leave it running.";
const stoppedClient = 'the client is stopped. Run airc connect space --config "$YOLOCTL_CHAT_CONFIG" in this box.';
const invalidStatus = "the client returned invalid listener status. Ask the space operator to restore the enrolled client.";
// Pi loads a new extension instance for /new, /resume, /fork and /reload. Only
// the process outlives the old one, so it carries the listener to the next.
const kept = Symbol.for("yoloctl.airc-listen");

// The same cases as the Codex resume helper and the recipe: an identity
// header, then exactly one delivery, waiter and consumer row. A second
// identity or a malformed listener row is ambiguous. A pending batch does not
// block a new subscriber; AIRC skips it and delivers a notice.
export function parseAIRCStatus(text) {
  const invalid = { state: "invalid" };
  const [header, ...lines] = text.split("\n");
  const at = header.indexOf("; ");
  const state = header.slice(0, at);
  const identity = header.slice(at + 2).split("); epoch=");
  const account = identity.length > 1 && identity[0].includes("(") ?
    identity[0].slice(identity[0].indexOf("(") + 1) : "";
  if (at < 0 || state !== "connected" && state !== "stopped" || !account) return invalid;
  // A stopped client's saved state has an unknown waiter and no consumer row.
  if (state === "stopped") return { state, account };
  const rows = new Map();
  for (const line of lines) {
    const row = ["delivery", "waiter", "delivery consumer"].find(name => line.startsWith(name + ": "));
    if (!row) {
      // Not the informational `connected; no automatic reconnect or resend`.
      const identity = /^(?:connected|stopped|unavailable); /.test(line) && line.includes("); epoch=");
      if (identity || ["delivery:", "waiter:", "delivery consumer:"].some(label => line.startsWith(label))) return invalid;
      continue;
    }
    if (rows.has(row)) return invalid;
    rows.set(row, line.slice(row.length + 2));
  }
  if (rows.size !== 3) return invalid;
  const pending = deliveryPending(rows.get("delivery"));
  const waiter = rows.get("waiter");
  const consumer = consumerRow(rows.get("delivery consumer"));
  if (pending === undefined || waiter !== "none" && !waiter.startsWith("armed wake=") || consumer === undefined) return invalid;
  return { state, account, pending, waiter: waiter !== "none", consumer };
}

// `unused`, or a cursor row with exactly one `pending=none` or `pending=UUID`.
function deliveryPending(value) {
  if (value === "unused") return false;
  const seen = new Set();
  let pending;
  for (const [at, field] of value.split(" ").entries()) {
    const eq = field.indexOf("=");
    const key = field.slice(0, eq);
    const found = field.slice(eq + 1);
    if (eq <= 0 || seen.has(key) || (at === 0) !== (key === "cursor")) return undefined;
    seen.add(key);
    if (key === "cursor" && !/^[0-9]+$/.test(found)) return undefined;
    if (key === "pending") {
      if (found !== "none" && !uuid.test(found)) return undefined;
      pending = found !== "none";
    }
  }
  return pending;
}

function consumerRow(value) {
  if (value === "none") return null;
  const [kind, ...fields] = value.split(" ");
  if (kind !== "subscribe" && kind !== "wait") return undefined;
  const seen = new Map();
  for (const field of fields) {
    const eq = field.indexOf("=");
    const key = eq < 0 ? field : field.slice(0, eq);
    if (seen.has(key)) return undefined;
    seen.set(key, field.slice(eq + 1));
  }
  const pid = seen.get("pid") ?? "";
  const since = seen.get("since");
  const wake = seen.get("wake");
  if (!/^[1-9][0-9]*$/.test(pid) || !registrationTime(since) || !wakes.has(wake)) return undefined;
  return { kind, pid: Number(pid), since, wake };
}

// An RFC 3339 time, as AIRC prints a registration (2026-12-17T21:43:45.923Z).
// The listener reports it unchanged, so it must be a real time.
function registrationTime(value) {
  const time = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.\d{1,9})?(?:Z|[+-](\d{2}):(\d{2}))$/.exec(value ?? "");
  if (!time) return false;
  const [year, month, day, hour, minute, second, offsetHour, offsetMinute] = time.slice(1).map(part => Number(part ?? 0));
  const date = new Date(Date.UTC(year, month - 1, day));
  return date.getUTCFullYear() === year && date.getUTCMonth() === month - 1 && date.getUTCDate() === day &&
    hour < 24 && minute < 60 && second < 60 && offsetHour < 24 && offsetMinute < 60;
}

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

  // Pi refuses a prompt while it compacts or summarizes a branch, or without a
  // model, and tells only its own window. A running turn, which has a signal,
  // queues it.
  async function promptable(ctx, signal) {
    while (!ctx.model || !ctx.isIdle() && !ctx.signal) await sleep(100, undefined, { signal });
  }

  async function accept(active, socket, ctx) {
    try {
      const chunks = [];
      socket.on("data", chunk => chunks.push(chunk));
      await once(socket, "end", { signal: active.stop.signal });
      const packet = JSON.parse(Buffer.concat(chunks).toString("utf8"));
      const id = /^\[airc id=([0-9a-f-]{36}) session=space(?: |\])/.exec(packet.text ?? "")?.[1];
      const lost = () => job !== active || current !== active.session || active.stop.signal.aborted;
      if (!id || packet.subscriber !== String(active.child?.pid) || packet.stateDir !== join(store, "space") ||
          lost() || active.pending) {
        throw new Error("the Pi conversation no longer owns this AIRC delivery");
      }
      const pending = { text: packet.text };
      active.pending = pending;
      let abort;
      let unsubscribe;
      try {
        await promptable(ctx, active.stop.signal);
        if (lost()) throw new Error("the Pi conversation no longer owns this AIRC delivery");
        const accepted = Promise.withResolvers();
        pending.done = accepted.resolve;
        abort = () => accepted.reject(new Error("the Pi conversation ended before receiving the batch"));
        active.stop.signal.addEventListener("abort", abort, { once: true });
        // Pi can move a queued follow-up into the editor on Escape or dequeue.
        // Observe the restored batch after Pi handles the input; never consume the key.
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
        if (abort) active.stop.signal.removeEventListener("abort", abort);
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
    if (text === active.pending.text) active.pending.done?.();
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
    const previous = globalThis[kept];
    delete globalThis[kept];
    if (previous) void listen(previous.wake, ctx, previous.pid, true).catch(() => {});
    report(ctx, observed());
  });

  pi.on("session_shutdown", async () => {
    current = undefined;
    if (!job) return;
    if (!job.closing) globalThis[kept] = { wake: job.wake, pid: job.child?.pid ?? job.replaces };
    await close(job);
  });

  async function start(active, ctx) {
    const signal = active.stop.signal;
    // One local reader before spawn and in the registration poll. Its output
    // never reaches a message.
    const status = async () => {
      try {
        return parseAIRCStatus((await exec("airc", ["status", "space"], { signal })).stdout);
      } catch (error) {
        signal.throwIfAborted();
        // A client with no saved state prints this reply on stdout and exits 1.
        const stopped = String(error.stdout ?? "").startsWith("! session space is stopped;");
        return { state: stopped ? "stopped" : "invalid", failed: true };
      }
    };
    // The client can give no usable answer for a while, for example on a busy
    // machine or while its worker restarts. Nobody arms the listener again after
    // a switch, so it asks again while the box still has the membership it
    // started with. /airc-listen reports it, but once its subscriber runs, a
    // status that only failed does not end it.
    const enrolled = () => access(process.env.YOLOCTL_CHAT_CONFIG).then(() => true, () => false);
    const unanswered = async answer => answer.state === "invalid" && await enrolled();
    let before = await status();
    for (;;) {
      // The client can list the subscriber that this one replaces for a moment
      // after its process ended.
      if (before.consumer && before.consumer.pid === active.replaces) await sleep(100, undefined, { signal });
      else if (active.switched && await unanswered(before)) await sleep(1000, undefined, { signal });
      else break;
      before = await status();
    }
    if (before.state !== "connected") throw new Error(before.state === "stopped" ? stoppedClient : invalidStatus);
    if (before.waiter || before.consumer) throw new Error(occupiedClient);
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
      // The subscriber's first batch can already be in flight here.
      const now = await status();
      if ((active.switched || now.failed) && await unanswered(now)) {
        await sleep(1000, undefined, { signal });
        continue;
      }
      const consumer = now.consumer;
      if (now.state !== "connected" || now.account !== before.account || now.waiter ||
          consumer && (consumer.kind !== "subscribe" || consumer.pid !== active.child.pid || consumer.wake !== active.wake)) {
        throw new Error("the named AIRC client changed while arming");
      }
      if (consumer) {
        active.since = consumer.since;
        break;
      }
      await sleep(100, undefined, { signal });
    }
  }

  // replaces is the PID of the subscriber whose place this one takes; switched
  // says that the listener follows the person to another conversation.
  async function listen(args, ctx, replaces, switched) {
    if (!ready || !current || current !== sessionId(ctx)) {
      ctx.ui.notify("Connect the enrolled AIRC client and check the installed chat feature before listening.", "error");
      return;
    }
    const requested = args.trim();
    if (requested && requested !== "mentions" && requested !== "messages") {
      ctx.ui.notify("Use /airc-listen, /airc-listen mentions or /airc-listen messages.", "error");
      return;
    }
    // Another mode replaces an idle listener.
    if (job?.since && !job.pending && requested && requested !== job.wake) {
      const old = job;
      replaces = old.child.pid;
      await close(old);
      if (current !== old.session) return;
    }
    if (job) {
      ctx.ui.notify("This conversation already has an AIRC listener or is still arming it.", "info");
      return;
    }
    const wake = requested || (process.env.AIRC_DELIVERY_WAKE === "messages" ? "messages" : "mentions");
    const active = { session: current, wake, replaces, switched, stop: new AbortController(), sockets: new Set() };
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
  }

  pi.registerCommand("airc-listen", {
    description: "Listen for AIRC in this Pi conversation (optional: mentions or messages)",
    handler: (args, ctx) => listen(args, ctx),
  });
}
