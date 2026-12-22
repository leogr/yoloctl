// The calls between the two parts of this plugin: the screen names the open
// conversation, and the server part sends it notices to show.
const text = { type: "string" };
const object = properties =>
  ({ type: "object", properties, required: Object.keys(properties), additionalProperties: false });

export const contract = {
  id: "yoloctl.airc-delivery",
  methods: { foreground: { input: object({ sessionID: text }), output: object({}) } },
  events: { notice: { schema: object({ message: text }) } },
};
