#!/usr/bin/env node
// A fake AIRC client for the Pi listener fixtures. Its files live in
// PI_FAKE_AIRC_DIR:
//   account   the client's account (default: test)
//   delivery  the status delivery row (default: no pending batch)
//   mode      stopped, occupied, waiter, unknown-waiter, account, fail,
//             unavailable (AIRC's reply while the client's worker starts,
//             stops or does not answer), fail-stopped (its reply with no
//             saved state: stdout, exit 1) or fail-stopped-stderr
//   lease     the live subscriber's registration, published complete
//   since     replaces the registration time that status prints
//   first     a batch the subscriber delivers as soon as it registers
//   first-delivery  the delivery row while that batch is in flight
//   next      a batch delivered on SIGUSR1
//   hold      while present, a status read that sees the subscriber waits
//             until Pi received its first batch (the "delivered" file)
//   pause-row-written, pause-row-published
//             while present, the subscriber stops after writing its first
//             row aside or after publishing it, before its registration,
//             and reports that with "paused-NAME"
// It records each status call's store in "status-calls", each subscriber in
// "subscribe-calls" and each sink exit code in "sink-exits".
const fs = require("node:fs");
const path = require("node:path");
const { spawn } = require("node:child_process");

const dir = process.env.PI_FAKE_AIRC_DIR;
const file = name => path.join(dir, name);
// A fixture can remove a file at any moment, so only the read itself says whether it is there.
const read = name => {
  try {
    return fs.readFileSync(file(name), "utf8");
  } catch (error) {
    if (error.code !== "ENOENT") throw error;
  }
};
const args = process.argv.slice(2);

if (args[0] === "--managed-state-dir") {
  const selected = read("selected-store");
  if (selected === undefined) {
    process.stderr.write("private selector diagnostic\n");
    process.exit(24);
  }
  console.log(selected);
  process.exit(0);
}
const store = args[0] === "--state-dir" ? args.splice(0, 2)[1] : undefined;

async function status() {
  fs.appendFileSync(file("status-calls"), `status ${store ?? "default"}\n`);
  const mode = read("mode") ?? "";
  const stoppedReply = "! session space is stopped; run airc connect space --config FILE. No request was sent.\n";
  if (mode === "fail-stopped") {
    process.stdout.write(stoppedReply);
    process.exit(1);
  }
  if (mode === "fail-stopped-stderr" || mode === "fail") {
    process.stdout.write("! private diagnostic\n");
    process.stderr.write(mode === "fail" ? "! private stderr\n" : stoppedReply);
    process.exit(1);
  }
  // One snapshot of the registration decides both the hold and the owner.
  const lease = read("lease");
  if (read("hold") !== undefined && lease !== undefined) {
    await new Promise(resolve => {
      const watcher = fs.watch(dir, () => {
        if (read("delivered") !== undefined) watcher.close(), resolve();
      });
      if (read("delivered") !== undefined) watcher.close(), resolve();
    });
  }
  const delivery = read("delivery") ?? "delivery: cursor=1 pending=none last=none";
  const account = read("account") ?? "test";
  if (mode === "stopped") {
    process.stdout.write(`stopped; pi(${account}); epoch=fixture; unread=0\n` +
      "Previous connection ended without a recorded shutdown; inspect pending send receipts before retrying.\n" +
      delivery + "\nReconnect explicitly: airc connect SESSION --config FILE. Nothing will be resent.\n" +
      "waiter: unknown (worker not running)\n");
    return;
  }
  if (mode === "unavailable") {
    process.stdout.write("! Session is starting/stopping or unavailable; saved state follows.\n" +
      `connected; pi(${account}); epoch=fixture; unread=0\n${delivery}\nwaiter: unknown (worker unavailable)\n`);
    return;
  }
  const live = lease && JSON.parse(lease);
  const settings = " max-bytes=8192 wrap=off min-interval=0";
  let consumer = "none";
  if (mode === "occupied") {
    consumer = "subscribe pid=1 since=2026-12-11T00:00:00.000Z last_request=2026-12-11T00:00:00.000Z wake=mentions" + settings;
  } else if (live) {
    const since = read("since") ?? live.since;
    consumer = `subscribe pid=${live.pid} since=${since} last_request=${live.since} wake=${live.args[3]}${settings}`;
  }
  const waiter = {
    waiter: "armed wake=mentions since=2026-12-11T00:00:00.000Z deadline=2026-12-11T00:01:00.000Z",
    "unknown-waiter": "unknown (worker unavailable)",
  }[mode] ?? "none";
  process.stdout.write(`connected; pi(${mode === "account" && live ? "other" : account}); epoch=fixture; unread=0\n` +
    "connected; no automatic reconnect or resend\n" +
    `${delivery}\nwaiter: ${waiter}\ndelivery consumer: ${consumer}\n`);
}

// Holds the subscriber at a named point until the test removes "pause-NAME".
function pause(name) {
  if (read(`pause-${name}`) === undefined) return;
  return new Promise(resolve => {
    const watcher = fs.watch(dir, () => {
      if (read(`pause-${name}`) === undefined) watcher.close(), resolve();
    });
    fs.writeFileSync(file(`paused-${name}`), "");
  });
}

async function subscribe() {
  fs.appendFileSync(file("subscribe-calls"), JSON.stringify({ args, store }) + "\n");
  const since = new Date().toISOString();
  const end = code => {
    fs.rmSync(file("lease"), { force: true });
    process.exit(code);
  };
  process.on("SIGTERM", () => end(0));
  const sink = args.slice(args.indexOf("--") + 1);
  const leaf = path.join(store ?? "/var/lib/yoloctl/box-data/airc", "space");
  let queue = Promise.resolve();
  // Each batch goes to the adapter on stdin, then EOF, as AIRC delivers it.
  const deliver = text => queue = queue.then(() => new Promise(resolve => {
    const id = /^\[airc id=([0-9a-f-]{36}) /.exec(text)?.[1] ?? "";
    const child = spawn(sink[0], sink.slice(1), {
      stdio: ["pipe", "ignore", "ignore"],
      env: {
        ...process.env, AIRC_SESSION: "space", AIRC_SUBSCRIBER_PID: String(process.pid),
        AIRC_DELIVERY_STATE_DIR: leaf, AIRC_DELIVERY_ID: id, AIRC_DELIVERY_RETRY: "0",
      },
    });
    child.stdin.end(text);
    child.on("close", code => {
      fs.appendFileSync(file("sink-exits"), `${id} ${code}\n`);
      // A failed hand-off ends the subscriber, which keeps that batch pending.
      if (code !== 0) end(1);
      fs.writeFileSync(file("delivery"), `delivery: cursor=10 pending=none last=${id} accepted=${new Date().toISOString()}`);
      resolve();
    });
  }));
  process.on("SIGUSR1", () => void deliver(read("next")));
  // Registration replaces an unconfirmed batch with the first notice. A
  // status read sees the old row or the new one, never a partial file.
  const during = read("first-delivery");
  if (during !== undefined) {
    fs.writeFileSync(file("delivery.tmp"), during);
    await pause("row-written");
    fs.renameSync(file("delivery.tmp"), file("delivery"));
  }
  await pause("row-published");
  // Publish the complete registration at once; a second one fails.
  fs.writeFileSync(file("lease.tmp"), JSON.stringify({ pid: process.pid, args, store, since }));
  fs.linkSync(file("lease.tmp"), file("lease"));
  fs.rmSync(file("lease.tmp"));
  const first = read("first");
  if (first !== undefined) void deliver(first);
  setInterval(() => {}, 60000);
}

if (args.length === 2 && args[0] === "status" && args[1] === "space") {
  void status();
} else if (args[0] === "subscribe" && args[1] === "space") {
  void subscribe();
} else {
  process.stderr.write(`unexpected airc call ${JSON.stringify(args)}\n`);
  process.exit(2);
}
