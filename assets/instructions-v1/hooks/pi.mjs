import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";

const sessionPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

function readFacts(session, memory) {
  const result = spawnSync("/opt/yoloctl/box-programs/yolo-team", ["facts", "--hook", "pi"], {
    input: JSON.stringify({ session, memory }),
    encoding: "utf8",
    stdio: ["pipe", "pipe", "ignore"],
  });
  if (result.status !== 0 || !result.stdout) return;
  try {
    const reply = JSON.parse(result.stdout);
    if (reply && typeof reply.text === "string" && Object.hasOwn(reply, "memory")) return reply;
  } catch {
    // A failed reader leaves the reminder due.
  }
}

export default function yoloctlTeamInstructions(pi) {
  const stable = readFileSync(new URL("./AGENTS.md", import.meta.url), "utf8");
  const memory = new Map();
  const sessionId = ctx => ctx.sessionManager?.getSessionId?.();
  const reset = (_event, ctx) => memory.delete(sessionId(ctx));
  pi.on("session_start", reset);
  pi.on("session_compact", reset);
  pi.on("before_agent_start", (event, ctx) => {
    const options = event.systemPromptOptions;
    options.appendSystemPrompt = options.appendSystemPrompt ? options.appendSystemPrompt + "\n\n" + stable : stable;

    if (!process.env.YOLOCTL_TEAM_SELECTOR || event.messageType !== "user") return;
    const session = sessionId(ctx);
    if (typeof session !== "string" || session.length !== 36 || !sessionPattern.test(session)) return;
    const reply = readFacts(session, memory.get(session) ?? null);
    if (!reply) return;
    const result = reply.text ?
      { message: { customType: "team-facts", content: reply.text, display: false } } : undefined;
    memory.set(session, reply.memory);
    return result;
  });
}
