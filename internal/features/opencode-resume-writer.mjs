import { spawn } from "node:child_process";

const sessionID = /^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$/;
const promptID = /^msg_[0-9a-f]{12}[0-9A-Za-z]{14}$/;
const writer = "/usr/local/libexec/yoloctl/agent-observe-opencode";

export function reportPrompt(event, message) {
  if (!process.env.YOLOCTL_AGENT_GEN || !promptID.test(message.id)) return;
  writeReport({
    event,
    session_id: message.sessionID.length === 30 && sessionID.test(message.sessionID) ? message.sessionID : "",
    prompt_id: message.id,
    created: message.time.created,
  });
}

export function reportCompaction(id) {
  if (!process.env.YOLOCTL_AGENT_GEN || typeof id !== "string" || !sessionID.test(id)) return;
  writeReport({ event: "opencode_compacted", session_id: id, created: Date.now() });
}

export function writeReport(report) {
  const child = spawn(writer, [], { stdio: ["pipe", "ignore", "ignore"] });
  // Missing support on an older image or a closed writer never blocks a turn.
  child.on("error", () => {});
  child.stdin.on("error", () => {});
  child.stdin.end(JSON.stringify(report));
  child.unref();
}
