import { spawnSync } from "node:child_process";

const sessionPattern = /^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$/;

function readFacts(session, memory) {
  const result = spawnSync("/opt/yoloctl/box-programs/yolo-team", ["facts", "--hook", "opencode"], {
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

async function setup(ctx) {
  if (!process.env.YOLOCTL_TEAM_SELECTOR) return;
  const memory = new Map();
  // The conversations with a new message, and the reminder of each running turn.
  const asked = new Set();
  const reminders = new Map();

  await ctx.session.hook("prompt", ({ sessionID }) => {
    if (sessionPattern.test(sessionID)) asked.add(sessionID);
  });
  // This runs before every model step. A message reads the facts once, and its
  // reminder stays for all steps of that turn. OpenCode does not save it.
  await ctx.session.hook("context", ({ sessionID, system }) => {
    if (asked.delete(sessionID)) {
      const reply = readFacts(sessionID, memory.get(sessionID) ?? null);
      if (reply) memory.set(sessionID, reply.memory);
      reminders.set(sessionID, reply?.text);
    }
    const text = reminders.get(sessionID);
    if (text) system.push({ type: "text", text });
  });

  const ended = new AbortController();
  void (async () => {
    const types = ["session.compaction.ended", "tui.session.select"];
    for await (const { data } of ctx.event.subscribe({ types, signal: ended.signal })) memory.delete(data.sessionID);
  })().catch(() => {});
  return () => ended.abort();
}

export default { id: "yoloctl.team-facts", setup };
