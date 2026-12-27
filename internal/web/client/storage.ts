import { sameTurn, type Content, type TurnID } from "./protocol.ts";

/** What a device needs to return to its seat. */
export interface Seat {
  code: string;
  token: string;
}

/** Work on a turn. Submitted says whether the player considers it finished. */
export interface SavedWork {
  player: string;
  turn: TurnID;
  content: Content;
  submitted: boolean;
}

/**
 * Storage remembers things across page loads. It carries on without
 * remembering if the browser does not allow it or runs out of space.
 */
export class Storage {
  private readonly area: Pick<globalThis.Storage, "getItem" | "setItem" | "removeItem">;

  constructor(area: Pick<globalThis.Storage, "getItem" | "setItem" | "removeItem">) {
    this.area = area;
  }

  get name(): string {
    return this.read<string>("name") ?? "";
  }
  set name(name: string) {
    this.write("name", name);
  }

  /** The seat this device has. */
  get seat(): Seat | null {
    return this.read<Seat>("seat");
  }
  set seat(seat: Seat | null) {
    this.write("seat", seat);
  }

  /** The seat this device asked for without having got an answer. */
  get pendingSeat(): Seat | null {
    return this.read<Seat>("pending");
  }
  set pendingSeat(seat: Seat | null) {
    this.write("pending", seat);
  }

  saveWork(work: SavedWork): void {
    this.write("work", work);
  }

  loadWork(player: string, turn: TurnID): SavedWork | null {
    const work = this.read<SavedWork>("work");
    return work && work.player === player && sameTurn(work.turn, turn) ? work : null;
  }

  private read<T>(key: string): T | null {
    try {
      return JSON.parse(this.area.getItem("phone." + key) ?? "null") as T | null;
    } catch {
      return null;
    }
  }

  private write(key: string, value: unknown): void {
    try {
      if (value === null) {
        this.area.removeItem("phone." + key);
      } else {
        this.area.setItem("phone." + key, JSON.stringify(value));
      }
    } catch {
      // Private browsing or full. The server has a copy of what matters.
    }
  }
}

/** Returns a new random seat token. */
export function newToken(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(24));
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}
