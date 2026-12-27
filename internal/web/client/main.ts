import { Connection, RequestError } from "./connection.ts";
import { h } from "./dom.ts";
import type { Claim, ClientMessage, RoomInfo, ServerMessage, View } from "./protocol.ts";
import {
  homeScreen, lobbyScreen, messageScreen, revealScreen, taskScreen, type Actions, type Screen,
} from "./screens.ts";
import { newToken, Storage } from "./storage.ts";
import { Work } from "./work.ts";

const main = document.querySelector("main")!;
const offline = document.querySelector<HTMLElement>("#offline")!;
const notice = document.querySelector<HTMLElement>("#notice")!;
const claims = document.querySelector<HTMLElement>("#claims")!;

let area: globalThis.Storage | null = null;
try {
  area = localStorage; // throws if the browser blocks it
} catch {
  // Storage copes with this.
}
const storage = new Storage(area ?? { getItem: () => null, setItem() {}, removeItem() {} });

let screen: Screen | null = null;
let view: View | null = null;
let work: Work | null = null;
let code = "";
let noticeTimer: ReturnType<typeof setTimeout> | undefined;

const connection = new Connection(
  () => new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws`),
  {
    joined(joinedCode) {
      code = joinedCode;
      if (storage.pendingSeat) {
        storage.seat = { code, token: storage.pendingSeat.token };
        storage.pendingSeat = null;
      }
      history.replaceState(null, "", `#${code}`);
    },
    view(m) {
      view = m.view!;
      showView(view);
      showClaims(view, m.claims ?? []);
    },
    refused(e) {
      void refused(e);
    },
    ended,
    online(online) {
      offline.hidden = online;
    },
  },
);

const actions: Actions = {
  act(m) {
    connection.request(m).catch((e: RequestError) => {
      // Someone else was faster, or a view with the same news is on its way.
      if (e.code !== "stale_turn" && e.code !== "wrong_phase") tell(sentence(e));
    });
  },
  request: (m) => connection.request(m),
  leave() {
    if (!confirm("Leave this game for good?")) return;
    const forget = () => {
      connection.stop();
      storage.seat = null;
      home();
    };
    connection.request({ type: "leave" }).then(forget, forget);
  },
};

// --- Getting a seat ---

function home(message?: string, room?: RoomInfo, roomCode?: string): void {
  view = null;
  claims.replaceChildren();
  offline.hidden = true;
  const invited = decodeURIComponent(location.hash.slice(1)).toUpperCase();
  show(homeScreen({
    code: roomCode ?? invited,
    name: storage.name,
    message,
    room,
    current: storage.seat?.code,
    host(name) {
      storage.name = name;
      enter({ type: "create", name }, "");
    },
    join(c, name) {
      storage.name = name;
      enter({ type: "join", code: c, name }, c);
    },
    claim(c, player) {
      enter({ type: "claim", code: c, player }, c);
      show(messageScreen("Waiting for the host", "Ask the host to let you back in.", ["Cancel", () => {
        connection.stop();
        home();
      }]));
    },
    resume,
  }));
}

/** Asks for a new seat, or for the same one again if the last attempt was cut short. */
function enter(hello: ClientMessage, roomCode: string): void {
  const known = [storage.seat, storage.pendingSeat].find((s) => s && roomCode && s.code === roomCode);
  const token = known?.token ?? newToken();
  storage.pendingSeat = { code: roomCode, token };
  connection.enter({ ...hello, token });
}

function resume(): void {
  const seat = storage.seat;
  if (!seat) return home();
  storage.pendingSeat = null;
  show(messageScreen("Getting you back in", `Reconnecting to game ${seat.code}.`, ["Cancel", () => {
    connection.stop();
    home();
  }]));
  connection.enter({ type: "resume", code: seat.code, token: seat.token });
}

async function refused(e: RequestError): Promise<void> {
  if (e.code === "no_seat") {
    storage.seat = null;
    home("That game is over, or your seat was given to another device.");
    return;
  }
  const wanted = storage.pendingSeat?.code ?? "";
  // Someone who lost their seat finds the game running or their name in use.
  if (wanted && (e.code === "wrong_phase" || e.code === "name_taken" || e.code === "game_full")) {
    const m: ServerMessage | null = await connection.request({ type: "look", code: wanted }).catch(() => null);
    home(e.code === "wrong_phase" ? "That game has already started." : sentence(e), m?.room, wanted);
    return;
  }
  home(sentence(e), undefined, wanted);
}

function ended(reason: string): void {
  switch (reason) {
    case "replaced":
      view = null;
      claims.replaceChildren();
      show(messageScreen("Playing somewhere else", "This game was opened in another tab or window.",
        ["Play here instead", resume]));
      break;
    case "removed":
      storage.seat = null;
      home("You are no longer in that game.");
      break;
    case "claim_denied":
      home("The host said no.");
      break;
    case "seat_in_use":
      home("That player is connected again.");
      break;
    default:
      home("The game ended.");
  }
}

// --- Showing the game ---

function show(next: Screen): void {
  screen?.close?.();
  screen = next;
  work = null;
  main.replaceChildren(next.root);
  scrollTo({ top: 0 });
}

function showView(v: View): void {
  const key = keyOf(v);
  if (screen?.key !== key) {
    if (v.task) {
      const w = new Work(v.you, v.task, {
        storage,
        request: (m) => connection.request(m),
        failed: (e) => {
          tell(sentence(e));
          if (view) screen?.update?.(view);
        },
      });
      show(taskScreen(key, w, v, actions));
      work = w;
    } else {
      show(v.phase === "lobby" ? lobbyScreen(code, key, actions) : revealScreen(key, actions));
    }
  }
  screen!.update?.(v);
  void keepAwake();
}

function keyOf(v: View): string {
  if (v.task) return `task ${code} ${v.you} ${v.task.turn.game} ${v.task.turn.round}`;
  return v.reveal ? `reveal ${code} ${v.reveal.game}` : `lobby ${code}`;
}

/** Lets the host answer people who want their seat back, on any screen. */
function showClaims(v: View, list: Claim[]): void {
  claims.replaceChildren(...list.map((c) => {
    const name = v.players.find((p) => p.id === c.player)?.name ?? "someone";
    const answer = (approve: boolean) => () => actions.act({ type: "answer_claim", claim: c.id, approve });
    return h("div", { role: "alert" },
      h("span", {}, `Someone says they are ${name}. Let them take over?`),
      h("span", { class: "actions" },
        h("button", { type: "button", class: "small", click: answer(true) }, "Yes"),
        h("button", { type: "button", class: "small secondary", click: answer(false) }, "No")));
  }));
}

function tell(message: string): void {
  notice.textContent = message;
  notice.hidden = false;
  clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => (notice.hidden = true), 5000);
}

function sentence(e: RequestError): string {
  return e.code === "offline"
    ? "Not connected right now. Try again in a moment."
    : `${e.message.charAt(0).toUpperCase()}${e.message.slice(1)}.`;
}

// --- Staying connected ---

let wakeLock: WakeLockSentinel | null = null;

/** Stops the screen from turning off during a game, where that is possible. */
async function keepAwake(): Promise<void> {
  if (!view || document.hidden || (wakeLock && !wakeLock.released)) return;
  try {
    wakeLock = (await navigator.wakeLock?.request("screen")) ?? null;
  } catch {
    // Low battery, for example.
  }
}

document.addEventListener("visibilitychange", () => {
  if (document.hidden) {
    work?.flush(); // the phone may be about to go to sleep
  } else {
    connection.check();
    void keepAwake();
  }
});
addEventListener("pagehide", () => work?.flush());
addEventListener("pageshow", (e) => e.persisted && connection.check());
addEventListener("online", () => connection.check());

const invited = location.hash.slice(1).toUpperCase();
if (storage.seat && (!invited || invited === storage.seat.code)) {
  resume();
} else {
  home();
}
