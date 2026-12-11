import { reportCompaction, reportPrompt } from "./resume-writer.mjs";

export default {
  id: "yoloctl-opencode-resume-server",
  server: async () => ({
    async event({ event }) {
      if (event.type === "session.compacted") reportCompaction(event.properties.sessionID);
    },
    "chat.message": async (input, { message }) => {
      if (input.messageID !== undefined || message.role !== "user" || message.sessionID !== input.sessionID) return;
      reportPrompt("opencode_candidate", message);
    },
  }),
};
