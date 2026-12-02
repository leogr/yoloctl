import { createEffect, createRoot } from "solid-js";
import { foreground } from "./resume-foreground.mjs";
import { reportPrompt } from "./resume-writer.mjs";

export default {
  id: "yoloctl-opencode-resume-tui",
  tui: async (api) => {
    if (!process.env.YOLOCTL_AGENT_GEN) return;
    const observer = foreground(api, reportPrompt);
    observer.refresh();
    const dispose = createRoot((dispose) => {
      createEffect(() => observer.refresh());
      return dispose;
    });
    api.lifecycle.onDispose(() => {
      dispose();
      observer.dispose();
    });
  },
};
