import { piAIRCListener } from "./pi-airc-listener.mjs";
import { createHash } from "node:crypto";
import { renameSync, unlinkSync, writeFileSync } from "node:fs";

const file = "/run/yoloctl/agent/pi-recipe/session.json";

export default function recipeObservation(pi) {
  const binding = process.env.YOLOCTL_PI_RECIPE_BINDING ?? "";
  if (!/^[a-f0-9]{64}$/.test(binding)) return;

  const sessionId = ctx => ctx.sessionManager?.getSessionId?.();
  let current;
  let data;
  let turn;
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

  pi.on("session_start", (_event, ctx) => {
    turn = undefined;
    const id = sessionId(ctx);
    if (typeof id !== "string" || id.length === 0) return;
    if (current === id && data) return;
    current = id;
    const session = createHash("sha256").update(id).digest("hex");
    data = { binding, session, started_at: new Date().toISOString() };
  });
  pi.on("session_shutdown", () => {
    turn = undefined;
    clearFailure();
    data = undefined;
    current = undefined;
  });
  pi.on("session_tree", ({ oldLeafId, newLeafId }, ctx) => {
    if (!data || current !== sessionId(ctx) || oldLeafId === newLeafId) return;
    turn = undefined;
    clearFailure();
  });
  pi.on("agent_start", (_event, ctx) => {
    if (!data || current !== sessionId(ctx)) return;
    turn = {};
    clearFailure();
  });
  pi.on("turn_start", (_event, ctx) => {
    if (turn && current === sessionId(ctx)) turn.failure = undefined;
  });
  pi.on("turn_end", ({ message }, ctx) => {
    if (!turn || current !== sessionId(ctx)) return;
    turn.failure = undefined;
    if (message.role !== "assistant" || message.stopReason !== "error") return;
    turn.failure = {};
    if (message.provider === "anthropic" && message.api === "anthropic-messages" && message.rawStopReason === "refusal") {
      turn.failure.code = "anthropic_refusal";
    }
  });
  pi.on("agent_settled", ({ aborted }, ctx) => {
    if (!turn || current !== sessionId(ctx)) return;
    const failure = turn.failure;
    turn = undefined;
    if (aborted === false && failure) {
      data.failure = { ...failure, at: new Date().toISOString() };
      publish();
    }
  });
  piAIRCListener(pi, report);
  pi.on("session_compact", (_event, ctx) => report(ctx, undefined, true));
}
