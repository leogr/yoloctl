import { piAIRCListener } from "./pi-airc-listener.mjs";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { renameSync, statSync, unlinkSync, writeFileSync } from "node:fs";
import { open } from "node:fs/promises";

const file = "/run/yoloctl/agent/pi-recipe/session.json";
const writer = "/usr/local/libexec/yoloctl/agent-observe";
const observer = "/usr/local/libexec/yoloctl/agent-observe-pi";
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const startSources = new Map([
  ["startup", "startup"], ["new", "clear"], ["resume", "resume"], ["fork", "fork"],
]);

async function forkedFrom(ctx, requested) {
  const parent = ctx.sessionManager?.getHeader?.()?.parentSession;
  if (!parent) return false;
  try {
    const file = await open(parent);
    try {
      for await (const line of file.readLines({ autoClose: false })) {
        const header = JSON.parse(line);
        return header.type === "session" && header.id === requested;
      }
    } finally {
      await file.close();
    }
  } catch {
    // The parent could not be verified.
  }
  return false;
}

export default function recipeObservation(pi) {
  const sessionId = ctx => ctx.sessionManager?.getSessionId?.();
  const requested = process.env.YOLOCTL_PI_RESUME_ID ?? "";
  if (uuid.test(requested)) {
    pi.on("session_start", async ({ reason }, ctx) => {
      if (reason !== "startup") return;
      const id = sessionId(ctx);
      if (id === requested) return;
      // Pi accepts a prefix when the exact ID is absent. A different UUID
      // is valid only when Pi forked the requested transcript.
      if (uuid.test(id ?? "") && await forkedFrom(ctx, requested)) return;
      writeFileSync(process.stderr.fd, "\nyoloctl: could not verify the saved Pi conversation. Use yoloctl box restart with --agent-session=new to request a new one.\n");
      process.exit(1);
    });
    pi.registerFlag(process.env.YOLOCTL_PI_RESUME_FLAG, {
      description: "Require yoloctl's managed Pi resume check",
      type: "boolean",
    });
  }

  const binding = process.env.YOLOCTL_PI_RECIPE_BINDING ?? "";
  const hasBinding = /^[a-f0-9]{64}$/.test(binding);
  const tracked = /^[1-9][0-9]*$/.test(process.env.YOLOCTL_AGENT_GEN ?? "");
  const untracked = /^[a-f0-9]{64}$/.test(process.env.YOLOCTL_AGENT_LAUNCH ?? "");
  const reporting = tracked !== untracked;
  if (!hasBinding && !reporting) return;
  let current;
  let data;
  let turn;
  let source;
  let saved;
  let fresh = false;
  const processStarted = Math.floor(Date.now() - process.uptime() * 1000);

  function reportObservation(event, ctx, fields = {}) {
    if (!reporting || !current || current !== sessionId(ctx)) return;
    try {
      spawnSync(observer, [], {
        input: JSON.stringify({ event, session_id: current, ...fields }),
        stdio: ["pipe", "ignore", "ignore"],
      });
    } catch {
      // An optional report cannot hold a turn.
    }
  }

  function selection(ctx) {
    // These are one synchronous read of the current selection, after the
    // extension event has applied the model or thinking-level change.
    reportObservation("statusline", ctx, {
      provider: ctx.model?.provider, model: ctx.model?.id, effort: ctx.thinkingLevel,
    });
  }

  function reportSaved(ctx) {
    if (!tracked || !current || current === saved || current !== sessionId(ctx) || !uuid.test(current)) return;
    const path = ctx.sessionManager?.getSessionFile?.();
    if (!path) return;
    try {
      if (!statSync(path, { throwIfNoEntry: false })?.isFile()) return;
      // Reuse the generation writer's SessionStart format. Keep the writes
      // ordered across Pi's extension shutdown and subsequent session start.
      const { status } = spawnSync(writer, [], {
        input: JSON.stringify({ hook_event_name: "SessionStart", session_id: current, source, ...(fresh ? { pi_fresh: true } : {}) }),
        stdio: ["pipe", "ignore", "ignore"],
      });
      if (status === 0) saved = current;
    } catch {
      // An unavailable report leaves conversation tracking unverified.
    }
  }

  function report(ctx, listener, compacted) {
    if (!data || current !== sessionId(ctx)) return;
    if (listener) {
      data.clear_ready = listener.clear_ready;
      data.listener_pid = listener.listener_pid;
      data.listener_since = listener.listener_since;
    }
    if (compacted) data.compacted_at = new Date().toISOString();
    publish();
  }

  function publish() {
    if (!hasBinding || !data) return;
    const temporary = `${file}.${process.pid}.tmp`;
    let written = false;
    try {
      writeFileSync(temporary, JSON.stringify(data), { flag: "wx", mode: 0o600 });
      written = true;
      renameSync(temporary, file);
    } catch {
      // An optional report cannot hold a turn.
      if (written) {
        try { unlinkSync(temporary); } catch {}
      }
    }
  }

  function clearFailure() {
    if (!data?.failure) return;
    delete data.failure;
    publish();
  }

  pi.on("session_start", (event, ctx) => {
    turn = undefined;
    const id = sessionId(ctx);
    if (typeof id !== "string" || id.length === 0) return;
    if (current === id) return;
    current = id;
    source = startSources.get(event.reason) ?? "";
    // The loaded header positively identifies a startup conversation
    // created during this process. An existing or unknown header cannot
    // establish the origin of the managed request.
    const header = ctx.sessionManager?.getHeader?.();
    const created = Date.parse(header?.timestamp ?? "");
    fresh = source === "startup" && header?.id === id && Number.isFinite(created) && created >= processStarted;
    saved = undefined;
    const session = createHash("sha256").update(id).digest("hex");
    data = hasBinding ? { binding, session, started_at: new Date().toISOString() } : undefined;
    publish();
    reportSaved(ctx);
    selection(ctx);
  });
  pi.on("session_shutdown", (_event, ctx) => {
    reportSaved(ctx);
    reportObservation("SessionEnd", ctx);
    turn = undefined;
    clearFailure();
    data = undefined;
    current = undefined;
  });
  // Pi's message_end hook precedes its transcript write. The context hook
  // checks for the saved user entry before the model supplies any reply.
  pi.on("context", (_event, ctx) => reportSaved(ctx));
  pi.on("session_tree", ({ oldLeafId, newLeafId }, ctx) => {
    if (current !== sessionId(ctx) || oldLeafId === newLeafId) return;
    turn = undefined;
    clearFailure();
    reportObservation("pi_settled", ctx, { state: "idle" });
  });
  pi.on("model_select", (_event, ctx) => selection(ctx));
  pi.on("thinking_level_select", (_event, ctx) => selection(ctx));
  pi.on("agent_start", (_event, ctx) => {
    if (!current || current !== sessionId(ctx)) return;
    turn = {};
    clearFailure();
    reportObservation("UserPromptSubmit", ctx);
  });
  function rememberAssistant(assistant) {
    turn.failure = undefined;
    turn.reply = undefined;
    if (assistant?.role !== "assistant") return;
    turn.reply = { turn_model: assistant.model, turn_provider: assistant.provider };
    if (assistant.stopReason !== "error") return;
    turn.failure = {};
    if (assistant.provider === "anthropic" && assistant.api === "anthropic-messages" && assistant.rawStopReason === "refusal") {
      turn.failure.code = "anthropic_refusal";
    }
  }
  pi.on("turn_start", (_event, ctx) => {
    if (turn && current === sessionId(ctx)) rememberAssistant(undefined);
  });
  pi.on("turn_end", ({ message }, ctx) => {
    if (turn && current === sessionId(ctx)) rememberAssistant(message);
  });
  pi.on("agent_end", ({ messages }, ctx) => {
    if (!turn || current !== sessionId(ctx)) return;
    rememberAssistant(Array.isArray(messages) ? messages.findLast(message => message.role === "assistant") : undefined);
  });
  pi.on("agent_settled", ({ aborted }, ctx) => {
    reportSaved(ctx);
    if (!turn || current !== sessionId(ctx)) return;
    const { failure, reply } = turn;
    turn = undefined;
    if (aborted === false && failure && data) {
      data.failure = { ...failure, at: new Date().toISOString() };
      publish();
    }
    reportObservation("pi_settled", ctx, {
      state: aborted === false && failure ? "failed" : "idle",
      code: aborted === false ? failure?.code : undefined,
      ...(aborted === false ? reply : undefined),
    });
  });
  if (hasBinding) piAIRCListener(pi, report);
  pi.on("session_compact", (_event, ctx) => report(ctx, undefined, true));
}
