import { createConnection } from "node:net";

try {
  const chunks = [];
  for await (const chunk of process.stdin) chunks.push(chunk);
  const socket = createConnection(process.argv[2]);
  socket.end(JSON.stringify({
    subscriber: process.env.AIRC_SUBSCRIBER_PID,
    stateDir: process.env.AIRC_DELIVERY_STATE_DIR,
    text: Buffer.concat(chunks).toString("utf8"),
  }));
  socket.setEncoding("utf8");
  let answer = "";
  for await (const text of socket) answer += text;
  if (answer !== "ok\n") throw new Error(answer.trim() || "OpenCode ended the delivery wait. The batch remains pending.");
} catch (error) {
  process.stderr.write(String(error.message) + "\n");
  process.exitCode = 1;
}
