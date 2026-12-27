import { Board } from "./board.ts";
import { h } from "./dom.ts";
import { paint, paintStroke, sharpCanvas } from "./paint.ts";
import { CANVAS_HEIGHT, CANVAS_WIDTH, type Drawing, type Point } from "./protocol.ts";

const COLORS: [string, string][] = [
  ["Black", "#1a1a1a"], ["Gray", "#8a8f98"], ["Red", "#e5383b"], ["Orange", "#f77f00"],
  ["Yellow", "#ffd60a"], ["Green", "#2b9348"], ["Light blue", "#4cc9f0"], ["Blue", "#1d4ed8"],
  ["Purple", "#8338ec"], ["Pink", "#ff70a6"], ["Brown", "#7f4f24"], ["Skin", "#f1c27d"],
];
const PAPER = "#ffffff";
const SIZES: [string, number][] = [["Fine", 6], ["Medium", 16], ["Thick", 36], ["Huge", 90]];

/**
 * Creates a drawing editor. changed is called after every finished change. done
 * is a button to show with the tools, where it is in view on every screen.
 */
export function drawingEditor(
  start: Drawing | undefined, changed: (d: Drawing) => void, done: HTMLElement,
): HTMLElement {
  const board = new Board(start);
  let color = COLORS[0]![1];
  let width = SIZES[1]![1];
  let ctx: CanvasRenderingContext2D | null = null;

  const repaint = () => {
    if (!ctx) return;
    paint(ctx, board.drawing);
    if (board.current) paintStroke(ctx, board.current);
  };
  const canvas = sharpCanvas((c) => {
    ctx = c;
    repaint();
  });
  canvas.classList.add("editable");
  canvas.setAttribute("aria-label", "Drawing area");

  // Only one pointer draws at a time. A pen takes over from a finger, since the
  // finger is then most likely the palm of the hand holding the pen.
  let pointer: { id: number; pen: boolean } | null = null;
  let penSeen = false;
  let frame = 0;

  const position = (e: PointerEvent): Point => {
    const r = canvas.getBoundingClientRect();
    return [((e.clientX - r.left) / r.width) * CANVAS_WIDTH, ((e.clientY - r.top) / r.height) * CANVAS_HEIGHT];
  };
  const commit = () => {
    repaint();
    refresh();
    changed(board.drawing);
  };

  canvas.addEventListener("pointerdown", (e) => {
    const pen = e.pointerType === "pen";
    if (e.button !== 0 || (penSeen && e.pointerType === "touch")) return;
    if (pointer && !(pen && !pointer.pen)) return;
    if (pointer) board.cancel();
    penSeen ||= pen;
    e.preventDefault();
    pointer = { id: e.pointerId, pen };
    canvas.setPointerCapture(e.pointerId);
    board.begin(color, width, position(e));
    repaint();
  });
  canvas.addEventListener("pointermove", (e) => {
    if (e.pointerId !== pointer?.id) return;
    // Browsers merge fast movements into one event. This gets them all back.
    const all = e.getCoalescedEvents?.() ?? [];
    for (const m of all.length ? all : [e]) board.extend(position(m));
    if (!frame) {
      frame = requestAnimationFrame(() => {
        frame = 0;
        if (ctx && board.current) paintStroke(ctx, board.current);
      });
    }
  });
  const lift = (e: PointerEvent) => {
    if (e.pointerId !== pointer?.id) return;
    pointer = null;
    board.end();
    commit();
  };
  canvas.addEventListener("pointerup", lift);
  canvas.addEventListener("pointercancel", lift);
  // Older Safari versions scroll and zoom in spite of touch-action.
  canvas.addEventListener("touchstart", (e) => e.preventDefault(), { passive: false });

  const button = (label: string, action: () => void) =>
    h("button", { type: "button", class: "secondary outline", click: () => { action(); commit(); } }, label);
  const undo = button("Undo", () => board.undo());
  const redo = button("Redo", () => board.redo());
  const clear = button("Clear", () => board.clear());
  const full = h("small", { hidden: true }, "This drawing cannot get any bigger.");
  const refresh = () => {
    undo.disabled = !board.canUndo;
    redo.disabled = !board.canRedo;
    clear.disabled = board.empty;
    full.hidden = !board.full;
  };
  refresh();

  const swatch = (name: string, value: string, text = "") => {
    const input = h("input", { type: "radio", name: "color", "aria-label": name, checked: value === color,
      change: () => { color = value; } });
    const dot = h("span", { class: "swatch", title: name }, text);
    dot.style.backgroundColor = value;
    return h("label", {}, input, dot);
  };
  const size = ([name, value]: [string, number]) => {
    const input = h("input", { type: "radio", name: "size", "aria-label": name, checked: value === width,
      change: () => { width = value; } });
    const dot = h("span", { class: "dot" });
    dot.style.width = dot.style.height = `${4 + value / 4}px`;
    return h("label", {}, input, h("span", { class: "swatch", title: name }, dot));
  };

  return h("div", { class: "editor" },
    canvas,
    h("div", { class: "tools" },
      h("div", { class: "palette", role: "radiogroup", "aria-label": "Color" },
        ...COLORS.map(([name, value]) => swatch(name, value)), swatch("Eraser", PAPER, "\u232b")),
      h("div", { class: "palette", role: "radiogroup", "aria-label": "Brush size" }, ...SIZES.map(size)),
      h("div", { class: "actions" }, undo, redo, clear),
      full,
      done));
}
