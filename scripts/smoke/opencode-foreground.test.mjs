import assert from "node:assert/strict";
import { test } from "node:test";

import { foreground } from "../../internal/features/opencode-resume-foreground.mjs";

function harness() {
  let time = 10;
  let route = { name: "home" };
  const handlers = new Map(), pending = [], reports = [];
  const observer = foreground({
    route: { get current() { return route; } },
    event: {
      on: (name, handler) => {
        handlers.set(name, handler);
        return () => handlers.delete(name);
      },
    },
    client: { session: {
      get: ({ sessionID }) => new Promise(resolve => pending.push((info) => resolve({ data: { id: sessionID, ...info } }))),
    } },
  }, (event, info) => reports.push([event, info.id]), () => time);
  observer.refresh();
  return {
    selection(id) {
      time += 10;
      route = id ? { name: "session", params: { sessionID: id } } : { name: "home" };
      observer.refresh();
    },
    create(id, parentID) {
      time++;
      handlers.get("session.created")({ properties: { info: { id, parentID, time: { created: time } } } });
    },
    message(id, sessionID, created = time + 1) {
      time++;
      handlers.get("message.updated")({
        properties: { info: { id, sessionID, role: "user", time: { created }, parts: ["message text"] } },
      });
    },
    async read(info) {
      pending.shift()(info);
      await Promise.resolve();
    },
    ...observer,
    reports,
    pending,
  };
}

test("the first Home prompt is accepted on either side of the route change", async () => {
  for (const beforeRoute of [true, false]) {
    const tui = harness();
    tui.create("open");
    if (beforeRoute) tui.message("prompt", "open", 11);
    tui.selection("open");
    if (!beforeRoute) tui.message("prompt", "open", 11);
    assert.deepEqual(tui.reports, []);
    await tui.read();
    assert.deepEqual(tui.reports, [["opencode_foreground", "prompt"]]);
  }
});

test("bare picks, failed routes, child sessions and hydrated history do not report", async () => {
  const tui = harness();
  tui.selection("B");
  assert.deepEqual(tui.pending, []);
  tui.message("older stored message", "B", 15);
  assert.deepEqual(tui.pending, []);
  tui.message("pending", "B");
  tui.selection();
  await tui.read();
  assert.deepEqual(tui.reports, []);
  tui.selection("child");
  tui.message("child-prompt", "child");
  await tui.read({ parentID: "A" });
  assert.deepEqual(tui.reports, []);
});

test("a later route instance discards evidence from an earlier visit", async () => {
  const tui = harness();
  tui.selection("A");
  tui.message("A1", "A");
  tui.selection("B");
  tui.selection("A");
  tui.message("A2", "A");
  await tui.read();
  await tui.read();
  assert.deepEqual(tui.reports, [["opencode_foreground", "A2"]]);
});

test("compaction cannot hide the typed prompt in the selected root", async () => {
  const tui = harness();
  tui.selection("B");
  tui.message("typed", "B");
  tui.message("compaction", "B");
  await tui.read();
  await tui.read();
  assert.deepEqual(tui.reports, [["opencode_foreground", "typed"], ["opencode_foreground", "compaction"]]);
});

test("Home retains both user events when compaction precedes navigation", async () => {
  const tui = harness();
  tui.create("open");
  tui.message("typed", "open");
  tui.message("compaction", "open");
  tui.selection("open");
  assert.equal(tui.pending.length, 2);
  await tui.read();
  await tui.read();
  assert.deepEqual(tui.reports, [["opencode_foreground", "typed"], ["opencode_foreground", "compaction"]]);
});
