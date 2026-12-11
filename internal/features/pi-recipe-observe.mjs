import { piAIRCListener } from "./pi-airc-listener.mjs";
import { createHash } from "node:crypto";
import { renameSync, unlinkSync, writeFileSync } from "node:fs";

const file = "/run/yoloctl/agent/pi-recipe/session.json";

export default function recipeObservation(pi) {
  const binding = process.env.YOLOCTL_PI_RECIPE_BINDING ?? "";
  if (!/^[a-f0-9]{64}$/.test(binding)) return;

  let data;
  function report(ctx, listener, compacted) {
    const id = ctx.sessionManager?.getSessionId?.();
    if (typeof id !== "string" || id.length === 0) return;
    const session = createHash("sha256").update(id).digest("hex");
    if (data?.session !== session) data = { binding, session, started_at: new Date().toISOString() };
    if (listener) {
      data.clear_ready = listener.clear_ready;
      data.listener_pid = listener.listener_pid;
      data.listener_since = listener.listener_since;
    }
    if (compacted) data.compacted_at = new Date().toISOString();
    const temporary = `${file}.${process.pid}.tmp`;
    let written = false;
    try {
      writeFileSync(temporary, JSON.stringify(data), { flag: "wx", mode: 0o600 });
      written = true;
      renameSync(temporary, file);
    } catch {
      // The recipe needs positive evidence. An optional report cannot hold a turn.
      if (written) {
        try { unlinkSync(temporary); } catch {}
      }
    }
  }

  piAIRCListener(pi, report);
  pi.on("session_compact", (_event, ctx) => report(ctx, undefined, true));
}
