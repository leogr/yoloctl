import { Plugin } from "@opencode/plugin";
import { launchScope, writeReport, serverEvidence } from "./resume-writer.mjs";

export default Plugin.define({
  id: "yoloctl-opencode-resume-server",
  setup(context) {
    const scope = launchScope();
    if (!scope?.tracked) return;
    const controller = new AbortController();
    const evidence = serverEvidence(writeReport);
    void (async () => {
      const types = ["session.compaction.started", "session.compaction.ended", "session.compaction.failed",
        "session.execution.interrupted", "session.deleted"];
      for await (const event of context.event.subscribe({ types, signal: controller.signal })) {
        if (controller.signal.aborted || launchScope()?.selector !== scope.selector) return;
        evidence(event);
      }
    })().catch(() => {});
    return () => controller.abort();
  },
});
