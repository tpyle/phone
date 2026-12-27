// End-to-end test: plays a game in Chrome with two people and one bot. Needs
// only Node, Go and Chrome. Run it with "make e2e".
//
// Environment: CHROME is the browser to use, and SHOTS a directory for
// screenshots.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";

const root = new URL("..", import.meta.url).pathname;
const work = mkdtempSync(join(tmpdir(), "phone-e2e-"));
const children = [];
const problems = [];
let browser = null;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function run(cmd, args, opts = {}) {
  const child = spawn(cmd, args, { cwd: root, stdio: ["ignore", "pipe", "pipe"], ...opts });
  child.output = "";
  child.stdout.on("data", (d) => (child.output += d));
  child.stderr.on("data", (d) => (child.output += d));
  child.finished = new Promise((r) => child.on("exit", r));
  children.push(child);
  return child;
}

const freePort = () => new Promise((resolve) => {
  const s = createServer().listen(0, "127.0.0.1", () => {
    const { port } = s.address();
    s.close(() => resolve(port));
  });
});

/** Errors from Chrome when a page is replaced while a script runs in it. */
const NAVIGATING = /context was destroyed|Cannot find context|navigated or closed/;

/** Waits for f to return something true. A page that is loading is not an error. */
async function until(what, f, timeout = 15000) {
  const end = Date.now() + timeout;
  for (;;) {
    try {
      const v = await f();
      if (v) return v;
    } catch (e) {
      if (!NAVIGATING.test(e.message)) throw e;
    }
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`);
    await sleep(40);
  }
}

/** A connection to Chrome's debugging interface. */
class Chrome {
  static async start() {
    const child = run(process.env.CHROME ?? "google-chrome", ["--headless=new", "--disable-gpu", "--no-first-run",
      `--user-data-dir=${join(work, "chrome")}`, "--remote-debugging-port=0", "about:blank"]);
    const url = await until("Chrome", () => child.output.match(/ws:\/\/\S+/)?.[0], 20000);
    const c = new Chrome();
    c.next = 1;
    c.waiting = new Map();
    c.pages = new Map();
    c.ws = new WebSocket(url);
    await new Promise((r) => (c.ws.onopen = r));
    c.ws.onmessage = (e) => {
      const m = JSON.parse(e.data);
      if (m.id) {
        const { resolve, reject } = c.waiting.get(m.id);
        c.waiting.delete(m.id);
        m.error ? reject(new Error(m.error.message)) : resolve(m.result);
      } else {
        c.pages.get(m.sessionId)?.event(m);
      }
    };
    return c;
  }
  send(method, params = {}, sessionId) {
    const id = this.next++;
    this.ws.send(JSON.stringify({ id, method, params, sessionId }));
    return new Promise((resolve, reject) => this.waiting.set(id, { resolve, reject }));
  }
  /** Opens a page that shares no storage with the others. */
  async person(name, width, height, url) {
    const { browserContextId } = await this.send("Target.createBrowserContext");
    const { targetId } = await this.send("Target.createTarget", { url: "about:blank", browserContextId });
    const { sessionId } = await this.send("Target.attachToTarget", { targetId, flatten: true });
    const p = new Page(this, sessionId, targetId, name);
    this.pages.set(sessionId, p);
    await Promise.all(["Page.enable", "Runtime.enable", "Log.enable"].map((m) => p.send(m)));
    await p.resize(width, height);
    await p.send("Page.navigate", { url });
    return p;
  }
}

class Page {
  constructor(chrome, session, target, name) {
    Object.assign(this, { chrome, session, target, name });
  }
  send(method, params) {
    return this.chrome.send(method, params, this.session);
  }
  event({ method, params }) {
    if (method === "Runtime.exceptionThrown") {
      problems.push(`${this.name}: ${params.exceptionDetails.exception?.description ?? params.exceptionDetails.text}`);
    } else if (method === "Log.entryAdded" && params.entry.level === "error") {
      problems.push(`${this.name}: ${params.entry.text}`);
    } else if (method === "Page.javascriptDialogOpening") {
      void this.send("Page.handleJavaScriptDialog", { accept: true });
    }
  }
  async eval(expression) {
    const r = await this.send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
    if (r.exceptionDetails) throw new Error(`${this.name}: ${r.exceptionDetails.exception?.description}`);
    return r.result.value;
  }
  text() {
    return this.eval(`document.body?.innerText ?? ""`); // no body while loading
  }
  sees(text) {
    return until(`${this.name} to see "${text}"`, async () => (await this.text()).includes(text)).catch(async (e) => {
      throw new Error(`${e.message}; the page says:\n${await this.text()}`);
    });
  }
  async click(label) {
    const find = `[...document.querySelectorAll("button")].find((b) => b.textContent === ${JSON.stringify(label)} && !b.disabled)`;
    await until(`${this.name} to have a button "${label}"`, () => this.eval(`!!${find}`));
    await this.eval(`${find}.click()`);
  }
  async type(selector, text) {
    await until(`${this.name} to have ${selector}`, () => this.eval(`!!document.querySelector(${JSON.stringify(selector)})`));
    await this.eval(`{ const e = document.querySelector(${JSON.stringify(selector)}); e.focus(); e.select(); }`);
    await this.send("Input.insertText", { text });
  }
  async resize(width, height) {
    await this.send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 2, mobile: width < 1000 });
  }
  /** Draws a line with a finger, in fractions of the canvas. */
  async draw(...points) {
    await until(`${this.name} to have a canvas`, () => this.eval(`document.querySelector(".editable")?.width > 10`));
    await this.eval(`document.querySelector(".editable").scrollIntoView({ block: "center" })`);
    const r = await this.eval(`(({ x, y, width, height }) => ({ x, y, width, height }))(document.querySelector(".editable").getBoundingClientRect())`);
    const touch = (type, p) => this.send("Input.dispatchTouchEvent", {
      type, touchPoints: p ? [{ x: r.x + p[0] * r.width, y: r.y + p[1] * r.height }] : [],
    });
    await touch("touchStart", points[0]);
    for (const p of points.slice(1)) await touch("touchMove", p);
    await touch("touchEnd");
  }
  /** Reloads the page and waits until the old one is gone. */
  async reload() {
    await this.eval("void (window.beforeReload = true)");
    await this.send("Page.reload");
    await until(`${this.name} to reload`, () => this.eval(`!window.beforeReload && document.readyState === "complete"`));
  }
  /** Counts the pixels of the nth canvas that are not white. */
  ink(n = 0) {
    return this.eval(`{
      const c = document.querySelectorAll("canvas")[${n}];
      const d = c.getContext("2d").getImageData(0, 0, c.width, c.height).data;
      let ink = 0;
      for (let i = 0; i < d.length; i += 4) if (d[i] + d[i + 1] + d[i + 2] < 600) ink++;
      ink;
    }`);
  }
  async shot(name) {
    if (!process.env.SHOTS) return;
    const { data } = await this.send("Page.captureScreenshot");
    writeFileSync(join(process.env.SHOTS, `${name}.png`), Buffer.from(data, "base64"));
  }
  /** Checks that a button is in view without scrolling. */
  async inView(id) {
    const [bottom, height] = await this.eval(`(scrollTo(0, 0), [document.getElementById("${id}").getBoundingClientRect().bottom, innerHeight])`);
    assert.ok(bottom <= height, `${this.name}: button "${id}" ends at ${bottom}px in a ${height}px window`);
  }
  /** Checks that nothing sticks out sideways. */
  async fits(where) {
    const [scroll, inner] = await this.eval("[document.documentElement.scrollWidth, innerWidth]");
    assert.ok(scroll <= inner, `${this.name}: ${where} is ${scroll}px wide in a ${inner}px window`);
  }
  close() {
    return this.chrome.send("Target.closeTarget", { targetId: this.target });
  }
}

async function test() {
  const build = run("go", ["build", "-o", work, "./cmd/phone", "./examples/bots"]);
  const chromeStarting = Chrome.start();
  assert.equal(await build.finished, 0, build.output);
  const port = await freePort();
  const serve = async (db) => {
    const child = run(join(work, "phone"), ["-addr", `127.0.0.1:${port}`, "-db", join(work, db)]);
    await until("the server", () => child.output.includes("listening"));
    return child;
  };
  let server = await serve("phone.db");
  const chrome = (browser = await chromeStarting);
  const url = `http://127.0.0.1:${port}/`;

  // Joining.
  const ann = await chrome.person("Ann", 375, 667, url);
  await ann.type("#host input[name=name]", "Ann");
  await ann.fits("home");
  await ann.shot("home-phone");
  await ann.click("Create room");
  await ann.sees("2 more to start");
  const code = await ann.eval(`document.querySelector(".big").textContent`);
  assert.match(code, /^[A-Z]{5}$/);
  await until("the QR code", () => ann.eval(`document.querySelector(".qr").naturalWidth > 0`));

  let ben = await chrome.person("Ben", 1280, 800, `${url}#${code}`);
  await ben.type("#join input[name=name]", "ann");
  await ben.click("Join");
  await ben.sees("Name already taken");
  await ben.type("#join input[name=name]", "Ben <b>");
  await ben.click("Join");
  await ben.sees("Waiting for Ann");
  const bot = run(join(work, "bots"), ["-url", `ws://127.0.0.1:${port}/ws`, "-code", code, "-n", "1"]);
  await ann.sees("Bot 1");
  await ann.fits("lobby");
  await ann.shot("lobby-phone");
  await ben.shot("lobby-desktop");
  await ann.click("Start");

  // Writing, with a reload before the text is finished.
  await ben.type("textarea", "a cat on the moon");
  await ben.reload();
  await ben.sees("Write something to draw");
  assert.equal(await until("the text", () => ben.eval(`document.querySelector("textarea")?.value`)), "a cat on the moon");
  await ben.click("Done");
  await ben.sees("Waiting for the others");
  await ben.click("Change my answer");
  await ben.type("textarea", "a dog on the moon");
  await ben.click("Done");
  await ann.type("textarea", "an <img src=x> egg");
  await ann.shot("write-phone");
  await ann.click("Done");

  // Drawing on a phone, with undo, rotation and a reload.
  await ann.sees("Draw this");
  await ann.draw([0.2, 0.2], [0.5, 0.8], [0.8, 0.2]);
  const one = await ann.ink();
  assert.ok(one > 100, `only ${one} pixels were drawn`);
  await ann.eval(`document.querySelector("[aria-label=Red]").click()`);
  await ann.eval(`document.querySelector("[aria-label=Huge]").click()`);
  await ann.draw([0.1, 0.5], [0.9, 0.5]);
  const two = await ann.ink();
  assert.ok(two > one);
  await ann.click("Undo");
  assert.ok(Math.abs((await ann.ink()) - one) < one * 0.1, "undo did not restore the drawing");
  await ann.click("Redo");
  await ann.fits("drawing");
  await ann.inView("done");
  await ann.shot("draw-phone");
  await ann.resize(667, 375);
  await sleep(150);
  await ann.fits("drawing sideways");
  await ann.inView("done");
  await ann.shot("draw-phone-landscape");
  await ann.resize(820, 1180);
  await sleep(150);
  await ann.shot("draw-tablet");
  await ann.resize(375, 667);
  await ann.reload();
  await ann.sees("Draw this");
  await until("the drawing after a reload", async () => (await ann.eval(`document.querySelector(".editable")?.width > 10`)) &&
    Math.abs((await ann.ink()) - two) < two * 0.1);

  // The server is updated while Ann is drawing. She does not lose anything.
  server.kill("SIGTERM");
  assert.equal(await server.finished, 0, server.output);
  await ann.sees("Connection lost");
  await ann.draw([0.1, 0.9], [0.9, 0.9]); // nothing stops her from going on
  const three = await ann.ink();
  assert.ok(three > two);
  server = await serve("phone.db");
  await until("Ann to reconnect", async () => !(await ann.text()).includes("Connection lost"));
  assert.equal(await ann.ink(), three, "the drawing changed");
  await ann.click("Done");
  await ann.sees("Waiting for the others");

  // Ben draws a little, then loses the device and comes back on another one.
  await ben.sees("Draw this");
  await ben.draw([0.5, 0.1], [0.5, 0.9]);
  await ben.inView("done");
  await ben.shot("draw-desktop");
  await sleep(1300); // for the server to get its copy
  await ben.close();
  await ann.sees("Skip in");
  await ann.shot("waiting-phone");
  ben = await chrome.person("Ben again", 1280, 800, `${url}#${code}`);
  await ben.type("#join input[name=name]", "Ben");
  await ben.click("Join");
  await ben.sees("already started");
  await ben.click("Ben <b>");
  await ben.sees("Waiting for the host");
  await ann.sees("Someone says they are Ben <b>");
  await ann.click("Yes");
  await ben.sees("Draw this");
  await until("the drawing on the new device", async () => (await ben.eval(`document.querySelector(".editable")?.width > 10`)) &&
    (await ben.ink()) > 100);
  await ben.click("Done");

  // The server crashes, after having had the time to save.
  await ben.sees("What is this?");
  await sleep(1500);
  server.kill("SIGKILL");
  await server.finished;
  server = await serve("phone.db");

  // Describing.
  for (const p of [ann, ben]) {
    await p.sees("What is this?");
    await p.type("textarea", `${p.name} has no idea`);
  }
  await until("the drawing", async () => (await ben.eval(`document.querySelector("canvas").width > 10`)) && (await ben.ink()) > 10);
  await ann.fits("describing");
  await ann.shot("describe-phone");
  await ben.click("Done");
  await ann.click("Done");

  // The reveal.
  await ann.sees("1 of 3");
  for (let i = 0; i < 3 * 3; i++) {
    const before = await ann.text();
    await ann.click("Next");
    if (i === 1) await ann.shot("reveal-phone");
    await until("the next entry", async () => (await ann.text()) !== before);
  }
  await ann.sees("Play again");
  await ben.sees("3 of 3");
  await ben.click("Previous chain");
  await ben.sees("2 of 3");
  await ben.click("Previous chain");
  await ben.sees("1 of 3");
  await ben.shot("finished-desktop");
  let all = "";
  for (let i = 0; i < 3; i++) {
    all += await ben.text();
    if (i < 2) await ben.click("Next chain"), await ben.sees(`${i + 2} of 3`);
  }
  assert.ok(all.includes("a dog on the moon") && !all.includes("a cat on the moon"), "the revised answer was not used");
  assert.ok(all.includes("an <img src=x> egg"), "text was treated as markup");
  await ann.fits("reveal");
  assert.equal(await bot.finished, 0, bot.output);

  // Another round, in which Ann opens a second tab in the same browser.
  await ann.click("Play again");
  await ben.sees("Waiting for Ann");
  await ann.eval(`void window.open(location.href)`);
  await ann.sees("Playing somewhere else");
  await ann.click("Play here instead");
  await ann.sees("Players");
  await ben.click("Leave");
  await ben.sees("Host a game");

  // The server comes back without its database, and Ann is told so.
  server.kill("SIGTERM");
  assert.equal(await server.finished, 0, server.output);
  await ann.sees("Connection lost");
  await serve("new.db");
  await ann.sees("That game is over");

  // Browsers report failed connections, which are expected during restarts.
  assert.deepEqual(problems.filter((p) => !p.includes("WebSocket connection")), []);
}

let failed = false;
try {
  await test();
  console.log("ok: played a full game in the browser");
} catch (e) {
  failed = true;
  console.error(e);
  if (problems.length) console.error("Problems in the pages:\n" + problems.join("\n"));
} finally {
  // Asking Chrome to close lets it stop its helper processes, which would
  // otherwise still write to the directory while it is being deleted.
  if (browser) {
    void browser.send("Browser.close").catch(() => {});
    await Promise.race([children.find((c) => c.spawnargs.includes("--headless=new")).finished, sleep(3000)]);
  }
  for (const c of children) c.kill();
  await Promise.race([Promise.all(children.map((c) => c.finished)), sleep(3000)]);
  rmSync(work, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
}
process.exit(failed ? 1 : 0);
