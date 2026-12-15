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

export default async function yoloctlTeamFacts() {
  const memory = new Map();
  return {
    event: ({ event }) => {
      if (event.type === "session.compacted" || event.type === "tui.session.select") {
        memory.delete(event.properties.sessionID);
      }
    },
    "chat.message": ({ sessionID }, { message }) => {
      if (!process.env.YOLOCTL_TEAM_SELECTOR || typeof sessionID !== "string" || sessionID.length !== 30 ||
          !sessionPattern.test(sessionID)) return;
      const reply = readFacts(sessionID, memory.get(sessionID) ?? null);
      if (!reply) return;
      if (reply.text) {
        try {
          message.system = message.system ? message.system + "\n\n" + reply.text : reply.text;
        } catch {
          return;
        }
      }
      memory.set(sessionID, reply.memory);
    },
  };
}
