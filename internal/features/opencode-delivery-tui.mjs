import { createEffect } from "solid-js";
import { contract } from "./contract.js";

export default {
  id: "yoloctl.airc-delivery",
  setup(context) {
    const server = context.client.rpc(contract);
    const unsubscribe = server.events.on("notice", ({ data }) =>
      context.ui.toast.show({ title: "AIRC delivery", message: data.message, variant: "warning" }));
    createEffect(() => {
      const route = context.ui.router.current();
      if (route.type !== "session") return;
      const location = context.location ?? context.data.location.default();
      server.foreground({ sessionID: route.sessionID }, { location }).catch(() => {});
    });
    return unsubscribe;
  },
};
