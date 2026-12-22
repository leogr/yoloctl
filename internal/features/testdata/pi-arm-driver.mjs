// Runs Pi's installed recipe observer and AIRC listener for a recipe test.
// argv: observer module, session ID. Requests arrive as JSON lines on stdin:
//   {"op":"command","text":"/airc-listen messages"}  a submitted Pi command
//   {"op":"message_start","role":"user","text":"...","session":"ID"}
//   {"op":"pending"}  how many hand-offs still wait for Pi, after every
//                     queued continuation has run
// Each request is answered with {"done":op}. Pi's follow-up messages and
// notices are reported as {"sent":text} and {"notice":text}.
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { pathToFileURL } from "node:url";

const [observer, session] = process.argv.slice(2);
const out = value => process.stdout.write(JSON.stringify(value) + "\n");
const handlers = new Map();
const commands = new Map();
// The listener installs one editor-restoration hook per waiting hand-off.
const terminalInputs = new Set();
const pi = {
  on(event, handler) {
    if (!handlers.has(event)) handlers.set(event, []);
    handlers.get(event).push(handler);
  },
  registerCommand(name, command) { commands.set(name, command); },
  registerFlag() {},
  sendUserMessage(text) {
    out({ sent: text });
    void writeFile(join(process.env.PI_FAKE_AIRC_DIR, "delivered"), "");
  },
};
const context = id => ({
  sessionManager: { getSessionId: () => id },
  hasPendingMessages: () => false,
  model: {},
  isIdle: () => true,
  ui: {
    notify: message => out({ notice: message }),
    onTerminalInput: handler => {
      terminalInputs.add(handler);
      return () => terminalInputs.delete(handler);
    },
    getEditorText: () => "",
  },
});
async function emit(event, payload, ctx) {
  for (const handler of handlers.get(event) || []) await handler(payload, ctx);
}

(await import(pathToFileURL(observer))).default(pi);
await emit("session_start", { reason: "resume" }, context(session));
out({ ready: true });
for await (const line of createInterface({ input: process.stdin })) {
  const request = JSON.parse(line);
  if (request.op === "command") {
    const [, name, args = ""] = /^\/(\S+)(?: (.*))?$/.exec(request.text);
    // Pi runs the command handler without blocking its input loop.
    void commands.get(name).handler(args, context(session)).then(() => out({ done: request.op, text: request.text }));
  } else if (request.op === "message_start") {
    await emit("message_start", { message: { role: request.role, content: request.text } }, context(request.session));
    out({ done: request.op });
  } else if (request.op === "pending") {
    await new Promise(resolve => setImmediate(resolve));
    out({ done: request.op, waiting: String(terminalInputs.size) });
  }
}
await emit("session_shutdown", {}, context(session));
