import { createEffect, createRoot } from "solid-js";
import { foreground } from "./resume-foreground.mjs";
import { runtimeObserver } from "./resume-runtime.mjs";
import { reportPrompt, writeReport } from "./resume-writer.mjs";

export default {
  id: "yoloctl-opencode-resume-tui",
  tui: async (api) => {
    const generation = process.env.YOLOCTL_AGENT_GEN;
    if (!generation) return;
    const runtime = runtimeObserver(api, (report) => {
      if (process.env.YOLOCTL_AGENT_GEN === generation) writeReport(report);
    });
    const observer = foreground(api, (event, message) => {
      reportPrompt(event, message);
      runtime.refresh(message.sessionID);
    });
    observer.refresh();
    runtime.refresh();
    const dispose = createRoot((dispose) => {
      createEffect(() => observer.refresh());
      createEffect(() => runtime.refresh());
      return dispose;
    });
    api.lifecycle.onDispose(() => {
      dispose();
      observer.dispose();
      runtime.dispose();
    });
  },
};
