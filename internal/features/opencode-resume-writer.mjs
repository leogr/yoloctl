import { spawn } from "node:child_process";

const writer = "/usr/local/libexec/yoloctl/agent-observe-opencode";

export function launchScope(env = process.env) {
  const tracked = /^[1-9][0-9]*$/.test(env.YOLOCTL_AGENT_GEN ?? "");
  const untracked = /^[a-f0-9]{64}$/.test(env.YOLOCTL_AGENT_LAUNCH ?? "");
  if (tracked === untracked) return undefined;
  return tracked ? { tracked, selector: env.YOLOCTL_AGENT_GEN } : { tracked, selector: env.YOLOCTL_AGENT_LAUNCH };
}

export function writeReport(report) {
  const child = spawn(writer, [], { stdio: ["pipe", "ignore", "ignore"] });
  // Missing support or a closed writer never blocks a user turn.
  child.on("error", () => {});
  child.stdin.on("error", () => {});
  child.stdin.end(JSON.stringify(report));
  child.unref();
}

// The server supplies durable compaction start/outcome and deletion evidence.
// Keep only a current start for each active compaction; never use its text.
export function serverEvidence(report) {
  const starts = new Map();
  return event => {
    const id = event.data?.sessionID;
    if (!/^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$/.test(id ?? "") || event.durable?.aggregateID !== id ||
        !Number.isSafeInteger(event.durable.seq) || event.durable.seq < 0 ||
        !Number.isSafeInteger(event.created) || event.created <= 0) return;
    const reason = event.data.reason;
    const start = starts.get(id);
    switch (event.type) {
      case "session.compaction.started":
        if ((reason === "manual" || reason === "auto") && (!start || event.durable.seq > start.seq)) {
          starts.set(id, { reason, seq: event.durable.seq, time: event.created });
        }
        break;
      case "session.compaction.ended": {
        if (reason !== "manual" && reason !== "auto" || start && event.durable.seq <= start.seq) return;
        starts.delete(id);
        const fields = { event: "opencode_compacted", session_id: id, created: event.created, manual: reason === "manual" };
        if (start?.reason === reason && start.time <= event.created) fields.started_at = start.time;
        report(fields);
        break;
      }
      case "session.deleted":
        starts.delete(id);
        report({ event: "opencode_deleted", session_id: id, created: event.created });
        break;
      case "session.compaction.failed":
      case "session.execution.interrupted":
        if (start && event.durable.seq > start.seq) starts.delete(id);
        break;
    }
  };
}
