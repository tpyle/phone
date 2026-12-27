import assert from "node:assert/strict";
import { beforeEach, mock, test } from "node:test";

import { Board } from "./board.ts";
import { Connection, RequestError, type Socket } from "./connection.ts";
import { MAX_POINTS, MAX_STROKES, type ClientMessage, type Content, type Task } from "./protocol.ts";
import { newToken, Storage } from "./storage.ts";
import { Work } from "./work.ts";

beforeEach(() => {
  mock.timers.reset();
  mock.timers.enable({ apis: ["setTimeout", "Date"] });
});

/** Lets promise callbacks run. */
const settle = () => new Promise<void>((r) => setImmediate(r));

function memory() {
  const m = new Map<string, string>();
  return {
    getItem: (k: string) => m.get(k) ?? null,
    setItem: (k: string, v: string) => void m.set(k, v),
    removeItem: (k: string) => void m.delete(k),
  };
}

// --- Connection ---

class FakeSocket implements Socket {
  onopen: Socket["onopen"] = null;
  onmessage: Socket["onmessage"] = null;
  onclose: Socket["onclose"] = null;
  sent: ClientMessage[] = [];
  closed = false;
  send(data: string) {
    this.sent.push(JSON.parse(data));
  }
  close() {
    this.closed = true;
  }
  open() {
    this.onopen?.({});
  }
  receive(m: object) {
    this.onmessage?.({ data: JSON.stringify(m) });
  }
  fail(code = 1006, reason = "") {
    this.onclose?.({ code, reason });
  }
}

function connect() {
  const sockets: FakeSocket[] = [];
  const log: string[] = [];
  const c = new Connection(
    () => {
      const s = new FakeSocket();
      sockets.push(s);
      return s;
    },
    {
      joined: (code, player) => log.push(`joined ${code} ${player}`),
      view: () => log.push("view"),
      refused: (e) => log.push(`refused ${e.code}`),
      ended: (reason) => log.push(`ended ${reason}`),
      online: (on) => log.push(on ? "online" : "offline"),
    },
  );
  const last = () => sockets[sockets.length - 1]!;
  return { c, sockets, log, last };
}

const join = { type: "join", code: "BCDFG", name: "Ann", token: "secret" };

test("connection resumes its seat after a drop", async () => {
  const { c, sockets, log, last } = connect();
  c.enter(join);
  last().open();
  assert.equal(last().sent[0]!.type, "join");
  last().receive({ type: "joined", code: "BCDFG", player: "p" });
  last().fail();
  mock.timers.tick(250);
  assert.equal(sockets.length, 2);
  last().open();
  assert.deepEqual(last().sent[0], { type: "resume", code: "BCDFG", token: "secret", id: last().sent[0]!.id });
  assert.deepEqual(log, ["online", "joined BCDFG p", "offline", "online"]);
});

test("connection repeats a join that was never answered", async () => {
  const { c, last, log } = connect();
  c.enter(join);
  last().open();
  last().fail();
  await settle();
  mock.timers.tick(250);
  last().open();
  assert.equal(last().sent[0]!.type, "join");
  assert.ok(!log.some((l) => l.startsWith("refused")));
});

test("refused request can be corrected on the same connection", async () => {
  const { c, sockets, last, log } = connect();
  c.enter(join);
  last().open();
  last().receive({ type: "error", id: last().sent[0]!.id, error: "name_taken", message: "name already taken" });
  await settle();
  assert.equal(log.at(-1), "refused name_taken");
  c.enter({ ...join, name: "Bob" });
  assert.equal(last().sent[1]!.name, "Bob");
  assert.equal(sockets.length, 1);
});

test("connection backs off, up to a limit", () => {
  const { c, sockets, last } = connect();
  c.enter(join);
  for (let i = 0; i < 10; i++) last().fail(), mock.timers.tick(5000);
  assert.equal(sockets.length, 11);
  last().fail();
  mock.timers.tick(2400); // less than the shortest wait at the limit
  assert.equal(sockets.length, 11);
});

test("connection does not return after a deliberate end", () => {
  const { c, sockets, last, log } = connect();
  c.enter(join);
  last().open();
  last().fail(4000, "replaced");
  mock.timers.tick(60_000);
  c.check();
  assert.equal(sockets.length, 1);
  assert.equal(log.at(-1), "ended replaced");
});

test("silent connection is replaced", () => {
  const { c, sockets, last } = connect();
  c.enter(join);
  last().open();
  last().receive({ type: "joined", code: "BCDFG", player: "p" });
  mock.timers.tick(10_000);
  assert.equal(last().sent.at(-1)!.type, "ping");
  last().receive({ type: "ok", id: last().sent.at(-1)!.id });
  mock.timers.tick(10_000);
  assert.equal(sockets.length, 1);
  mock.timers.tick(10_000);
  assert.ok(sockets[0]!.closed);
  mock.timers.tick(250);
  assert.equal(sockets.length, 2);
  sockets[0]!.fail(4000, "replaced"); // late news from the old socket
  last().open();
  assert.equal(last().sent[0]!.type, "resume");
});

test("socket that never opens is replaced", () => {
  const { c, sockets } = connect();
  c.enter(join);
  mock.timers.tick(10_000);
  mock.timers.tick(250);
  assert.equal(sockets.length, 2);
});

test("waking up with a dead connection is noticed quickly", () => {
  const { c, sockets, last } = connect();
  c.enter(join);
  last().open();
  mock.timers.tick(10_000); // a regular ping is under way
  c.check();
  mock.timers.tick(4_000);
  assert.ok(sockets[0]!.closed);
});

test("waking up skips the wait", () => {
  const { c, sockets, last } = connect();
  c.enter(join);
  for (let i = 0; i < 6; i++) last().fail(), mock.timers.tick(5000);
  const before = sockets.length;
  last().fail();
  c.check();
  assert.equal(sockets.length, before + 1);
  c.check(); // must not open a second one next to it
  assert.equal(sockets.length, before + 1);
});

test("requests fail when the connection does", async () => {
  const { c, last } = connect();
  await assert.rejects(c.request({ type: "start" }), { code: "offline" });
  c.enter(join);
  last().open();
  const r = c.request({ type: "start" });
  last().fail();
  await assert.rejects(r, { code: "offline" });
});

test("stopped connection stays closed", () => {
  const { c, sockets, last } = connect();
  c.enter(join);
  last().open();
  c.stop();
  assert.ok(last().closed);
  last().fail();
  mock.timers.tick(60_000);
  assert.equal(sockets.length, 1);
});

// --- Work ---

const turn = { game: 1, round: 0 };
const task = (t: Partial<Task> = {}): Task => ({
  turn, kind: "write", work: {}, done: false, remaining_ms: 60_000, ...t,
});

function work(t = task(), area = memory()) {
  const sent: { m: ClientMessage; ok(): void; fail(code: string): void }[] = [];
  const failed: string[] = [];
  const storage = new Storage(area);
  const w = new Work("p", t, {
    storage,
    failed: (e) => failed.push(e.code),
    request: (m) =>
      new Promise((resolve, reject) => {
        sent.push({ m, ok: () => resolve(null), fail: (code) => reject(new RequestError(code, code)) });
      }),
  });
  return { w, sent, failed, storage, area };
}

const text = (s: string): Content => ({ text: s });

test("drafts are combined and sent soon", () => {
  const { w, sent } = work();
  w.change(text("a"));
  w.change(text("ab"));
  mock.timers.tick(999);
  assert.equal(sent.length, 0);
  mock.timers.tick(1);
  assert.deepEqual(sent.map((s) => s.m), [{ type: "draft", turn, content: text("ab") }]);
});

test("drafts are sent sooner when time is short", () => {
  const { w, sent } = work(task({ remaining_ms: 3000 }));
  w.change(text("a"));
  mock.timers.tick(150);
  assert.equal(sent.length, 1);
});

test("draft that was lost is sent again after reconnecting", async () => {
  const { w, sent } = work();
  w.change(text("a"));
  w.flush();
  sent[0]!.fail("offline");
  await settle();
  w.update(task());
  mock.timers.tick(1000);
  assert.equal(sent.length, 2);
  sent[1]!.ok();
  await settle();
  w.update(task());
  mock.timers.tick(5000);
  assert.equal(sent.length, 2);
});

test("work survives a reload", () => {
  const { w, area } = work();
  w.change(text("local"));
  const again = work(task({ work: text("older copy on the server") }), area);
  assert.deepEqual(again.w.content, text("local"));
  assert.ok(again.w.editing);
  const other = work(task({ turn: { game: 1, round: 1 }, work: text("server") }), area);
  assert.deepEqual(other.w.content, text("server"));
});

test("answer is sent until it is confirmed, even across a reload", async () => {
  const { w, sent, area } = work();
  w.change(text("a"));
  w.submit();
  assert.ok(!w.editing);
  w.update(task()); // a view from before the answer arrived
  assert.equal(sent.length, 1);
  sent[0]!.fail("offline");
  await settle();
  w.update(task());
  assert.equal(sent.length, 2);

  const again = work(task(), area);
  assert.ok(!again.w.editing);
  assert.deepEqual(again.sent.map((s) => s.m.type), ["submit"]);
  again.sent[0]!.ok();
  await settle();
  again.w.update(task({ done: true }));
  assert.equal(again.sent.length, 1);
  assert.ok(!again.w.editing);
});

test("answer can be revised", async () => {
  const { w, sent } = work();
  w.change(text("a"));
  w.submit();
  w.revise();
  assert.ok(w.editing);
  w.change(text("b"));
  w.submit(); // while the first is still on its way
  sent[0]!.ok();
  await settle();
  assert.deepEqual(sent.map((s) => s.m.content), [text("a"), text("b")]);
  sent[1]!.ok();
  await settle();
  w.update(task({ done: true }));
  assert.ok(!w.editing);
});

test("refused answer goes back to the editor", async () => {
  const { w, sent, failed } = work();
  w.submit();
  sent[0]!.fail("empty_content");
  await settle();
  assert.deepEqual(failed, ["empty_content"]);
  assert.ok(w.editing);
});

test("answer that came too late is dropped quietly", async () => {
  const { w, sent, failed } = work();
  w.change(text("a"));
  w.submit();
  sent[0]!.fail("stale_turn");
  await settle();
  assert.deepEqual(failed, []);
});

test("running out of time ends editing", () => {
  const { w, sent } = work();
  w.change(text("a"));
  w.update(task({ done: true, work: text("a") }));
  assert.ok(!w.editing);
  mock.timers.tick(5000);
  assert.equal(sent.length, 0);
});

// --- Storage ---

test("storage failures are not fatal", () => {
  const broken = () => {
    throw new Error("denied");
  };
  const s = new Storage({ getItem: broken, setItem: broken, removeItem: broken });
  s.name = "Ann";
  s.seat = null;
  assert.equal(s.name, "");
  assert.equal(s.seat, null);
  const garbled = memory();
  garbled.setItem("phone.seat", "{oops");
  assert.equal(new Storage(garbled).seat, null);
});

test("tokens are long and distinct", () => {
  assert.match(newToken(), /^[0-9a-f]{48}$/);
  assert.notEqual(newToken(), newToken());
});

// --- Board ---

function line(b: Board, ...points: [number, number][]) {
  b.begin("#000000", 8, points[0]!);
  for (const p of points.slice(1)) b.extend(p);
  b.end();
}

test("strokes are rounded, clamped and thinned", () => {
  const b = new Board();
  line(b, [-5, 10.4], [1, 11], [2000, 5000]);
  assert.deepEqual(b.drawing.strokes, [{ color: "#000000", width: 8, points: [[0, 10], [1600, 1200]] }]);
});

test("undo, redo and clear", () => {
  const b = new Board();
  line(b, [0, 0]);
  line(b, [50, 50]);
  const two = b.drawing;
  b.clear();
  assert.ok(b.empty);
  b.undo();
  assert.deepEqual(b.drawing, two);
  b.undo();
  assert.equal(b.drawing.strokes.length, 1);
  b.redo();
  assert.deepEqual(b.drawing, two);
  b.undo();
  line(b, [9, 9]);
  assert.ok(!b.canRedo);
  b.undo(), b.undo(), b.undo();
  assert.ok(b.empty && !b.canUndo);
});

test("earlier versions of a drawing do not change", () => {
  const b = new Board();
  line(b, [0, 0]);
  const before = b.drawing;
  line(b, [50, 50]);
  assert.equal(before.strokes.length, 1);
});

test("canceled stroke leaves no trace", () => {
  const b = new Board();
  b.begin("#000000", 8, [0, 0]);
  b.cancel();
  assert.ok(!b.end() && b.empty && !b.canUndo);
});

test("drawing stays within the limits of the server", () => {
  const b = new Board();
  b.begin("#000000", 8, [0, 0]);
  for (let i = 1; i < MAX_POINTS + 10; i++) b.extend([(i % 2) * 100, 0]);
  b.end();
  assert.equal(b.drawing.strokes[0]!.points.length, MAX_POINTS);
  assert.ok(b.full);
  line(b, [0, 0]);
  assert.equal(b.drawing.strokes.length, 1);

  const many = new Board({ strokes: Array(MAX_STROKES).fill({ color: "#000000", width: 1, points: [[0, 0]] }) });
  line(many, [0, 0]);
  assert.equal(many.drawing.strokes.length, MAX_STROKES);
});
