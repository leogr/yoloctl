import { Plugin } from "@opencode/plugin/tui";
import { createEffect, createRoot } from "solid-js";
import { foreground } from "./resume-foreground.mjs";
import { runtimeObserver } from "./resume-runtime.mjs";
import { launchScope, writeReport } from "./resume-writer.mjs";

export default Plugin.define({
  id: "yoloctl-opencode-resume-tui",
  setup(context) {
    const scope = launchScope();
    if (!scope) return;
    let runtime;
    function report(fields) {
      if (launchScope()?.selector !== scope.selector || launchScope()?.tracked !== scope.tracked) return;
      // For an unmanaged launch the native helper keeps route identity in
      // its private recipe witness and sanitizes the public sample.
      if (scope.tracked || fields.event === "opencode_runtime") writeReport(fields);
    }
    const observer = foreground(context, report, Date.now, () => runtime?.refresh());
    runtime = runtimeObserver(context, report, Date.now, observer, scope.tracked);
    observer.refresh();
    runtime.refresh();
    const dispose = createRoot(dispose => {
      createEffect(() => {
        observer.refresh();
        runtime.refresh();
      });
      return dispose;
    });
    return () => {
      dispose();
      observer.dispose();
      runtime.dispose();
    };
  },
});
