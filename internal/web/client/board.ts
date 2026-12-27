import {
  CANVAS_HEIGHT, CANVAS_WIDTH, MAX_POINTS, MAX_STROKES, type Drawing, type Point, type Stroke,
} from "./protocol.ts";

/** Points closer than this to the previous one are dropped. */
const MIN_DISTANCE = 4;

/** Board is an editable drawing with undo and redo. */
export class Board {
  private list: Stroke[];
  private past: Stroke[][] = [];
  private future: Stroke[][] = [];
  private active: Stroke | null = null;

  constructor(drawing?: Drawing) {
    this.list = drawing?.strokes ?? [];
  }

  /** The finished strokes. The value is replaced, not modified, by changes. */
  get drawing(): Drawing {
    return { strokes: this.list };
  }

  /** The stroke being drawn. */
  get current(): Stroke | null {
    return this.active;
  }

  get empty(): boolean {
    return this.list.length === 0;
  }
  get canUndo(): boolean {
    return this.past.length > 0;
  }
  get canRedo(): boolean {
    return this.future.length > 0;
  }

  /** Whether the drawing has reached the size limit. */
  get full(): boolean {
    return this.list.length >= MAX_STROKES || this.points() >= MAX_POINTS;
  }

  begin(color: string, width: number, at: Point): void {
    this.end();
    if (!this.full) {
      this.active = { color, width, points: [clamp(at)] };
    }
  }

  extend(to: Point): void {
    if (!this.active) return;
    const p = clamp(to);
    const last = this.active.points[this.active.points.length - 1]!;
    if (Math.hypot(p[0] - last[0], p[1] - last[1]) < MIN_DISTANCE) return;
    this.active.points.push(p);
    if (this.points() + this.active.points.length >= MAX_POINTS) {
      this.end();
    }
  }

  /** Finishes the current stroke and reports whether there was one. */
  end(): boolean {
    if (!this.active) return false;
    const stroke = this.active;
    this.active = null;
    this.replace([...this.list, stroke]);
    return true;
  }

  /** Abandons the current stroke. */
  cancel(): void {
    this.active = null;
  }

  /** Removes everything. This can be undone. */
  clear(): void {
    this.active = null;
    if (!this.empty) this.replace([]);
  }

  undo(): void {
    this.active = null;
    const before = this.past.pop();
    if (before) {
      this.future.push(this.list);
      this.list = before;
    }
  }

  redo(): void {
    this.active = null;
    const after = this.future.pop();
    if (after) {
      this.past.push(this.list);
      this.list = after;
    }
  }

  private replace(list: Stroke[]): void {
    this.past.push(this.list);
    this.future = [];
    this.list = list;
  }

  private points(): number {
    return this.list.reduce((n, s) => n + s.points.length, 0);
  }
}

function clamp([x, y]: Point): Point {
  return [
    Math.min(Math.max(Math.round(x), 0), CANVAS_WIDTH),
    Math.min(Math.max(Math.round(y), 0), CANVAS_HEIGHT),
  ];
}
