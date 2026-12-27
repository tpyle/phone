import { RequestError } from "./connection.ts";
import { h, onSubmit } from "./dom.ts";
import { drawingEditor } from "./editor.ts";
import { picture } from "./paint.ts";
import {
  MAX_TEXT, type Chain, type ClientMessage, type Content, type Entry, type Player, type RoomInfo, type View,
} from "./protocol.ts";
import type { Work } from "./work.ts";

/**
 * Screen is what fills the page. A screen stays in place while its key is the
 * same, so that updates do not disturb what the player is doing.
 */
export interface Screen {
  key: string;
  root: HTMLElement;
  update?(view: View): void;
  close?(): void;
}

/** What screens can do. */
export interface Actions {
  /** Sends a request and shows the error if it fails. */
  act(m: ClientMessage): void;
  request(m: ClientMessage): Promise<{ chain?: Chain }>;
  leave(): void;
}

const nameOf = (view: View, id: string) => view.players.find((p) => p.id === id)?.name ?? "Someone";

// --- Before the game ---

export interface HomeOptions {
  code: string;
  name: string;
  message?: string;
  /** Code of a room this device has a seat in. */
  current?: string;
  /** Set when joining failed but there are seats to take over. */
  room?: RoomInfo;
  host(name: string): void;
  join(code: string, name: string): void;
  claim(code: string, player: string): void;
  resume(): void;
}

export function homeScreen(o: HomeOptions): Screen {
  const nameField = () =>
    h("label", {}, "Your name",
      h("input", { name: "name", value: o.name, autocomplete: "nickname", maxlength: 24, required: true }));
  const text = (form: FormData, field: string) => String(form.get(field) ?? "").trim();
  return {
    key: "home",
    root: h("div", {},
      h("hgroup", {},
        h("h1", {}, "Phone"),
        h("p", {}, "Write it, draw it, describe it, and see how wrong it goes.")),
      o.message && h("p", { role: "alert", class: "notice" }, o.message),
      o.current && h("p", {}, h("button", { type: "button", click: o.resume }, `Return to game ${o.current}`)),
      o.room && o.room.away.length > 0 && h("article", {},
        h("h2", {}, "Are you one of these?"),
        h("p", {}, "They are in the game but not connected. The host has to confirm that it is you."),
        h("div", { class: "actions" }, ...o.room.away.map((p) =>
          h("button", { type: "button", class: "secondary", click: () => o.claim(o.code, p.id) }, p.name)))),
      h("div", { class: "choices" },
        h("article", {},
          h("h2", {}, "Join a game"),
          h("form", { id: "join", submit: onSubmit((f) => o.join(text(f, "code").toUpperCase(), text(f, "name"))) },
            h("label", {}, "Room code",
              h("input", { name: "code", value: o.code, class: "code", autocomplete: "off", autocapitalize: "characters",
                spellcheck: "false", maxlength: 5, required: true })),
            nameField(),
            h("button", {}, "Join"))),
        h("article", {},
          h("h2", {}, "Host a game"),
          h("form", { id: "host", submit: onSubmit((f) => o.host(text(f, "name"))) },
            nameField(),
            h("button", {}, "Create room"))))),
  };
}

export function messageScreen(title: string, text: string, ...buttons: [string, () => void][]): Screen {
  return {
    key: "message",
    root: h("article", {},
      h("h1", {}, title),
      h("p", {}, text),
      h("div", { class: "actions" }, ...buttons.map(([label, click]) => h("button", { type: "button", click }, label)))),
  };
}

export function lobbyScreen(code: string, key: string, actions: Actions): Screen {
  const link = `${location.origin}/#${code}`;
  const players = h("ul", { class: "players" });
  const controls = h("div");
  const share = h("button", { type: "button", class: "secondary", click: async () => {
    try {
      if (navigator.share) {
        await navigator.share({ title: "Phone", url: link });
      } else {
        await navigator.clipboard.writeText(link);
        share.textContent = "Link copied";
      }
    } catch {
      // The player closed the dialog, or the browser said no.
    }
  } }, "Share link");
  const rounds = h("select", { "aria-label": "Longest game",
    change: () => actions.act({ type: "set_max_rounds", max_rounds: Number(rounds.value) }) });
  const start = h("button", { type: "button", id: "start", click: () => actions.act({ type: "start" }) });

  return {
    key,
    root: h("div", {},
      h("div", { class: "choices" },
        h("article", { class: "invite" },
          h("p", {}, "Scan to join, or enter the code"),
          h("img", { src: `/qr.svg?url=${encodeURIComponent(link)}`, alt: `QR code for ${link}`, class: "qr" }),
          h("p", { class: "code big" }, code),
          // Both ways of sharing need a secure connection.
          isSecureContext && share),
        h("article", {},
          h("h2", {}, "Players"),
          players,
          controls)),
      h("p", {}, h("button", { type: "button", class: "secondary outline", click: actions.leave }, "Leave"))),
    update(view) {
      const host = view.host === view.you;
      players.replaceChildren(...view.players.map((p) => h("li", {},
        h("span", {}, p.name, tags(view, p)),
        host && p.id !== view.you && h("button", { type: "button", class: "small secondary outline",
          "aria-label": `Remove ${p.name}`, click: () => actions.act({ type: "remove", player: p.id }) }, "Remove"))));

      const missing = view.min_players - view.players.length;
      if (!host) {
        const n = Math.min(view.max_rounds, Math.max(view.players.length, view.min_players));
        controls.replaceChildren(h("p", {}, `${n} rounds. Waiting for ${nameOf(view, view.host)} to start the game.`));
        return;
      }
      start.disabled = missing > 0;
      start.textContent = missing > 0 ? `${missing} more to start` : "Start";
      if (rounds.options.length === 0) {
        for (let n = 2; n <= view.max_players; n++) rounds.append(h("option", { value: n }, `At most ${n} rounds`));
      }
      rounds.value = String(view.max_rounds);
      if (!start.isConnected) {
        controls.replaceChildren(rounds, h("small", {}, "There is never more than one round per player."), start);
      }
    },
  };
}

function tags(view: View, p: Player): HTMLElement | null {
  const words = [
    p.id === view.you && "you",
    p.id === view.host && "host",
    p.removed ? "left" : !p.connected && "away",
  ].filter(Boolean);
  return words.length ? h("small", {}, ` (${words.join(", ")})`) : null;
}

// --- During the game ---

export function taskScreen(key: string, work: Work, first: View, actions: Actions): Screen {
  const task = first.task!;
  const clock = h("strong", { class: "clock", role: "timer" });
  const body = h("div");
  let mode: "edit" | "wait" | null = null;
  let view = first;
  let endsAt = 0;
  let receivedAt = 0;
  let people: HTMLElement | null = null;

  const source = () => {
    const s = task.source;
    if (s?.drawing) return picture(s.drawing, "The drawing to describe");
    return s ? h("p", { class: "prompt" }, s.text ?? "") : null;
  };
  const title = h("h1");
  const heading = { write: "Write something to draw", draw: "Draw this", describe: "What is this?" }[task.kind];

  const edit = () => {
    const send = h("button", { type: "button", id: "done", click: () => { work.submit(); show(); } }, "Done");
    const change = (c: Content, empty: boolean) => {
      send.disabled = empty;
      work.change(c);
    };
    if (task.kind === "draw") {
      const start = work.content.drawing;
      send.disabled = !start?.strokes.length;
      return [source(), drawingEditor(start, (d) => change({ drawing: d }, d.strokes.length === 0), send)];
    }
    const start = work.content.text ?? "";
    send.disabled = start.trim() === "";
    const input = h("textarea", { "aria-label": heading, maxlength: MAX_TEXT, rows: 2, enterkeyhint: "done",
      placeholder: task.kind === "write" ? "A penguin late for work" : "It looks like...",
      input: () => change({ text: input.value }, input.value.trim() === ""),
      keydown: (e: KeyboardEvent) => {
        if (e.key === "Enter" && !e.isComposing) {
          e.preventDefault();
          if (!send.disabled) send.click();
        }
      } });
    input.value = start;
    return [source(), input, send];
  };

  const wait = () => {
    people = h("ul", { class: "players" });
    return [
      people,
      h("button", { type: "button", class: "secondary outline", click: () => { work.revise(); show(); } }, "Change my answer"),
    ];
  };

  const showPeople = () => {
    const host = view.host === view.you;
    const elapsed = Date.now() - receivedAt;
    people?.replaceChildren(...view.players.filter((p) => !p.removed).map((p) => {
      const skipIn = p.skippable_in_ms === undefined ? null : Math.ceil((p.skippable_in_ms - elapsed) / 1000);
      return h("li", {},
        h("span", {}, p.name, tags(view, p)),
        host && skipIn !== null
          ? h("span", { class: "actions" },
            h("button", { type: "button", class: "small", disabled: skipIn > 0,
              click: () => actions.act({ type: "skip", player: p.id, turn: task.turn }) },
            skipIn > 0 ? `Skip in ${skipIn}s` : "Skip"),
            h("button", { type: "button", class: "small secondary outline",
              click: () => confirm(`Remove ${p.name} from the game for good?`) &&
                actions.act({ type: "remove", player: p.id }) }, "Remove"))
          : h("span", {}, p.done ? "done" : "working"));
    }));
  };

  const show = () => {
    const next = work.editing ? "edit" : "wait";
    if (next !== mode) {
      mode = next;
      people = null;
      title.textContent = mode === "edit" ? heading : "Waiting for the others";
      body.replaceChildren(...(mode === "edit" ? edit() : wait()).filter((n) => n !== null));
    }
    showPeople();
    tick();
  };
  const tick = () => {
    const left = Math.max(0, Math.ceil((endsAt - Date.now()) / 1000));
    clock.hidden = view.task!.done;
    clock.textContent = `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`;
    clock.classList.toggle("hurry", left <= 10);
  };
  const timer = setInterval(() => {
    tick();
    // Rebuilding the list only when needed keeps its buttons easy to press.
    if (view.players.some((p) => p.skippable_in_ms !== undefined && p.skippable_in_ms + 1000 > Date.now() - receivedAt)) {
      showPeople();
    }
  }, 500);

  return {
    key,
    root: h("div", { class: `task ${task.kind}` },
      h("header", {},
        h("div", {}, h("small", {}, `Round ${task.turn.round + 1} of ${first.rounds}`), title),
        clock),
      body),
    update(v) {
      view = v;
      receivedAt = Date.now();
      endsAt = receivedAt + v.task!.remaining_ms;
      work.update(v.task!);
      show();
    },
    close() {
      clearInterval(timer);
      work.stop();
    },
  };
}

// --- After the game ---

export function revealScreen(key: string, actions: Actions): Screen {
  const title = h("h1");
  const position = h("small");
  const list = h("ol", { class: "chain" });
  const controls = h("footer", { class: "actions" });
  let view: View;
  let shownChain = -1;
  let shownEntries = 0;
  /** The chain picked by this player after the game, or null for the last. */
  let browsing: number | null = null;

  const show = (index: number, chain: Chain) => {
    if (index !== shownChain) {
      shownChain = index;
      shownEntries = 0;
      list.replaceChildren();
    }
    title.textContent = `${nameOf(view, chain.owner)}'s chain`;
    position.textContent = `${index + 1} of ${view.reveal!.total}`;
    const fresh = chain.entries.slice(shownEntries).map((e) => entryItem(view, e));
    list.append(...fresh);
    shownEntries += fresh.length;
    if (shownEntries === 0) list.replaceChildren(h("li", {}, "Nobody added anything to this one."));
    if (view.phase === "reveal") fresh.at(-1)?.scrollIntoView({ behavior: "smooth", block: "center" });
  };
  const browse = async (index: number) => {
    try {
      const { chain } = await actions.request({ type: "get_chain", chain: index });
      if (!chain) return;
      browsing = index;
      show(index, chain);
      showControls();
      scrollTo({ top: 0 });
    } catch (e) {
      if (!(e instanceof RequestError)) throw e;
    }
  };
  const showControls = () => {
    const host = view.host === view.you;
    if (view.phase === "reveal") {
      controls.replaceChildren(host
        ? h("button", { type: "button", id: "next", click: () => actions.act({ type: "reveal_next" }) }, "Next")
        : h("p", {}, `${nameOf(view, view.host)} is revealing the chains.`));
      return;
    }
    controls.replaceChildren(
      h("button", { type: "button", class: "secondary", disabled: shownChain <= 0,
        click: () => browse(shownChain - 1) }, "Previous chain"),
      h("button", { type: "button", class: "secondary", disabled: shownChain >= view.reveal!.total - 1,
        click: () => browse(shownChain + 1) }, "Next chain"),
      host && h("button", { type: "button", id: "again", click: () => actions.act({ type: "play_again" }) }, "Play again") || "",
      h("button", { type: "button", class: "secondary outline", click: actions.leave }, "Leave"));
  };

  return {
    key,
    root: h("div", { class: "reveal" }, h("header", {}, h("div", {}, position, title)), list, controls),
    update(v) {
      view = v;
      if (browsing === null) show(v.reveal!.index, v.reveal!.chain);
      showControls();
    },
  };
}

function entryItem(view: View, e: Entry): HTMLElement {
  const author = nameOf(view, e.author);
  const verb = { write: "wrote", draw: "drew", describe: "saw" }[e.kind];
  return h("li", {},
    h("small", {}, `${author} ${verb}`),
    e.drawing ? picture(e.drawing, `Drawing by ${author}`) : h("p", { class: "prompt" }, e.text ?? ""));
}
