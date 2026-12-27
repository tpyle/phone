import { h } from "./dom.ts";
import { CANVAS_HEIGHT, CANVAS_WIDTH, type Drawing, type Stroke } from "./protocol.ts";

/** Paints one stroke, smoothing the corners between its points. */
export function paintStroke(ctx: CanvasRenderingContext2D, s: Stroke): void {
  const [first, ...rest] = s.points;
  if (!first) return;
  ctx.strokeStyle = s.color;
  ctx.lineWidth = s.width;
  ctx.lineCap = "round";
  ctx.lineJoin = "round";
  ctx.beginPath();
  ctx.moveTo(...first);
  rest.forEach((p, i) => {
    const next = rest[i + 1];
    if (next) {
      ctx.quadraticCurveTo(p[0], p[1], (p[0] + next[0]) / 2, (p[1] + next[1]) / 2);
    } else {
      ctx.lineTo(...p);
    }
  });
  if (rest.length === 0) ctx.lineTo(...first); // a dot
  ctx.stroke();
}

/** Paints a whole drawing over whatever is there. */
export function paint(ctx: CanvasRenderingContext2D, drawing: Drawing): void {
  ctx.fillStyle = "#ffffff";
  ctx.fillRect(0, 0, CANVAS_WIDTH, CANVAS_HEIGHT);
  for (const s of drawing.strokes) paintStroke(ctx, s);
}

/**
 * Creates a canvas that stays sharp at any size. repaint is called with a
 * context in drawing coordinates whenever the size changes.
 */
export function sharpCanvas(repaint: (ctx: CanvasRenderingContext2D) => void): HTMLCanvasElement {
  const canvas = h("canvas", { class: "drawing", width: 4, height: 3 });
  const ctx = canvas.getContext("2d")!;
  new ResizeObserver(() => {
    const width = Math.round(canvas.clientWidth * Math.min(devicePixelRatio || 1, 3));
    if (width === 0) return;
    if (width !== canvas.width) {
      canvas.width = width;
      canvas.height = Math.round((width * CANVAS_HEIGHT) / CANVAS_WIDTH);
    }
    ctx.setTransform(width / CANVAS_WIDTH, 0, 0, width / CANVAS_WIDTH, 0, 0);
    repaint(ctx);
  }).observe(canvas);
  return canvas;
}

/** Creates a picture of a finished drawing. */
export function picture(drawing: Drawing, label: string): HTMLCanvasElement {
  const canvas = sharpCanvas((ctx) => paint(ctx, drawing));
  canvas.setAttribute("role", "img");
  canvas.setAttribute("aria-label", label);
  return canvas;
}
