import assert from "node:assert/strict";
import { test } from "node:test";
import { setImmediate } from "node:timers/promises";

import { foreground } from "../../internal/features/opencode-resume-foreground.mjs";

const A = "ses_000000000001abcdefghijklmn";
const B = "ses_000000000002abcdefghijklmn";
const first = "msg_000000000001abcdefghijklmn";
const next = "msg_000000000002abcdefghijklmn";
const compact = "msg_000000000003abcdefghijklmn";

function harness() {
  let time = 10, seq = 0;
  let route = { type: "home" };
  const handlers = new Map(), pending = [], reports = [];
  const observer = foreground({
    ui: { router: { current: () => route } },
    data: {
      on(name, handler) {
        handlers.set(name, handler);
        return () => handlers.delete(name);
      },
    },
    client: { session: {
      get: ({ sessionID }) => new Promise(resolve => pending.push({ sessionID, resolve })),
    } },
  }, report => reports.push(report), () => time);
  function emit(type, data, created = ++time) {
    handlers.get(type)({ type, data, created, durable: { aggregateID: data.sessionID, seq: seq++ } });
    return created;
  }
  observer.refresh();
  return {
    selection(sessionID) {
      time += 10;
      route = sessionID ? { type: "session", sessionID } : { type: "home" };
      observer.refresh();
    },
    create(sessionID) {
      return emit("session.created", { sessionID });
    },
    message(sessionID, inboxID, created, type = "user") {
      return emit("session.inbox.enqueued", { sessionID, inboxID, item: { type } }, created);
    },
    async read(id, fields = {}) {
      await Promise.resolve();
      const request = pending.shift();
      assert.equal(request.sessionID, id);
      request.resolve({ id, ...fields });
      await setImmediate();
    },
    reports,
  };
}

function pair(session_id, prompt_id, created, extra) {
  return ["opencode_candidate", "opencode_foreground"].map(event => ({
    event, session_id, prompt_id, created, ...extra,
  }));
}

test("the first inbox item can precede or follow the route from Home", async () => {
  for (const beforeRoute of [true, false]) {
    const tui = harness();
    const born = tui.create(A);
    if (!beforeRoute) tui.selection(A);
    const at = tui.message(A, first);
    if (beforeRoute) tui.selection(A);
    assert.deepEqual(tui.reports, []);
    await tui.read(A, { time: { created: born } });
    assert.deepEqual(tui.reports, pair(A, first, at, { created_at: born, fresh: true }));
  }
});

test("bare picks, older input, departed routes and child sessions do not report", async () => {
  const tui = harness();
  tui.selection(B);
  tui.message(B, first, 15);
  await tui.read(B);
  assert.deepEqual(tui.reports, []);
  tui.selection(A);
  tui.message(A, first);
  tui.selection();
  await tui.read(A);
  tui.selection(B);
  tui.message(B, next);
  await tui.read(B, { parentID: A });
  assert.deepEqual(tui.reports, []);
});

test("returning to A cannot confirm its previous visit", async () => {
  const tui = harness();
  tui.selection(A);
  tui.message(A, first);
  tui.selection(B);
  tui.selection(A);
  const at = tui.message(A, next);
  await tui.read(A);
  await tui.read(B);
  assert.deepEqual(tui.reports, []);
  await tui.read(A);
  assert.deepEqual(tui.reports, pair(A, next, at));
});

test("compaction cannot hide or impersonate either user input while the root is pending", async () => {
  for (const home of [true, false]) {
    const tui = harness();
    const born = home ? tui.create(A) : undefined;
    if (!home) tui.selection(A);
    const at = tui.message(A, first);
    tui.message(A, compact, undefined, "compaction");
    const later = tui.message(A, next);
    if (home) tui.selection(A);
    await tui.read(A, home ? { time: { created: born } } : {});
    const extra = home ? { created_at: born, fresh: true } : undefined;
    assert.deepEqual(tui.reports, [...pair(A, first, at, extra), ...pair(A, next, later, extra)]);
  }
});
