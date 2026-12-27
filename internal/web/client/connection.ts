import { STATUS_ENDED, type ClientMessage, type ServerMessage } from "./protocol.ts";

/** The part of WebSocket that Connection needs. */
export interface Socket {
  onopen: ((e: any) => void) | null;
  onmessage: ((e: any) => void) | null;
  onclose: ((e: any) => void) | null;
  send(data: string): void;
  close(): void;
}

export interface Handlers {
  /** The device got a seat, or got back to it. */
  joined(code: string, player: string): void;
  view(message: ServerMessage): void;
  /** A request for a seat failed. The connection stays usable. */
  refused(error: RequestError): void;
  /** The session ended on purpose. There will be no reconnection. */
  ended(reason: string): void;
  /** Whether the server can be reached changed. */
  online(online: boolean): void;
}

/** A request that failed. The code is "offline" if the reply never came. */
export class RequestError extends Error {
  readonly code: string;
  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

const PING_INTERVAL = 10_000;
const REPLY_TIMEOUT = 10_000;
/** Used on waking up, when the connection is likely to be dead. */
const WAKE_TIMEOUT = 4_000;
const MIN_BACKOFF = 250;
const MAX_BACKOFF = 5_000;

interface Pending {
  resolve(m: ServerMessage): void;
  reject(e: RequestError): void;
}

/**
 * Connection keeps a device connected to its seat. It reconnects by itself
 * until the session ends on purpose or stop is called.
 */
export class Connection {
  private readonly open: () => Socket;
  private readonly handlers: Handlers;
  private socket: Socket | null = null;
  private ready = false;
  private hello: ClientMessage | null = null;
  private nextID = 1;
  private readonly pending = new Map<number, Pending>();
  private retry: ReturnType<typeof setTimeout> | undefined;
  private pingTimer: ReturnType<typeof setTimeout> | undefined;
  private silence: ReturnType<typeof setTimeout> | undefined;
  private backoff = MIN_BACKOFF;

  constructor(open: () => Socket, handlers: Handlers) {
    this.open = open;
    this.handlers = handlers;
  }

  /**
   * Asks for a seat, and keeps asking across reconnections until the server
   * answers. Later reconnections resume the seat.
   */
  enter(hello: ClientMessage): void {
    this.hello = hello;
    if (this.ready) {
      this.sendHello();
    } else {
      this.connect();
    }
  }

  /** Sends a request. It fails right away if there is no connection. */
  request(m: ClientMessage): Promise<ServerMessage> {
    return new Promise((resolve, reject) => {
      if (!this.ready || !this.socket) {
        reject(new RequestError("offline", "not connected"));
        return;
      }
      const id = this.nextID++;
      this.pending.set(id, { resolve, reject });
      this.socket.send(JSON.stringify({ ...m, id }));
    });
  }

  /**
   * Finds out whether the connection still works, and replaces it if not. Call
   * this when the device wakes up or changes networks.
   */
  check(): void {
    if (this.ready) {
      this.ping(WAKE_TIMEOUT);
    } else if (this.hello && this.retry !== undefined) {
      this.connect();
    }
  }

  /** Disconnects for good. */
  stop(): void {
    this.hello = null;
    clearTimeout(this.retry);
    this.retry = undefined;
    this.drop();
  }

  private connect(): void {
    clearTimeout(this.retry);
    this.retry = undefined;
    if (this.socket) {
      return; // still opening
    }
    const socket = this.open();
    this.socket = socket;
    this.expectMessage(REPLY_TIMEOUT); // opening takes too long on a dead network
    socket.onopen = () => {
      if (socket !== this.socket) return;
      this.ready = true;
      this.heard();
      this.handlers.online(true);
      this.sendHello();
    };
    socket.onmessage = (e: { data: string }) => {
      if (socket !== this.socket) return;
      this.heard();
      this.receive(JSON.parse(e.data) as ServerMessage);
    };
    socket.onclose = (e: { code: number; reason: string }) => {
      if (socket !== this.socket) return;
      this.drop();
      if (e.code === STATUS_ENDED) {
        this.hello = null;
        this.handlers.ended(e.reason);
      } else {
        this.lost();
      }
    };
  }

  private sendHello(): void {
    if (!this.hello) return;
    const hello = this.hello;
    this.request(hello).catch((e: RequestError) => {
      if (e.code !== "offline" && this.hello === hello) {
        this.hello = null;
        this.handlers.refused(e);
      }
    });
  }

  private receive(m: ServerMessage): void {
    const waiting = m.id === undefined ? undefined : this.pending.get(m.id);
    if (waiting) {
      this.pending.delete(m.id!);
      if (m.type === "error") {
        waiting.reject(new RequestError(m.error ?? "internal", m.message ?? "unknown error"));
      } else {
        waiting.resolve(m);
      }
    } else if (m.type === "joined") {
      this.backoff = MIN_BACKOFF;
      this.hello = { type: "resume", code: m.code, token: this.hello?.token };
      this.handlers.joined(m.code!, m.player!);
    } else if (m.type === "view") {
      this.handlers.view(m);
    }
  }

  /** Forgets the current socket and fails all requests made over it. */
  private drop(): void {
    const socket = this.socket;
    this.socket = null;
    this.ready = false;
    clearTimeout(this.pingTimer);
    clearTimeout(this.silence);
    this.silence = undefined;
    socket?.close();
    const failed = [...this.pending.values()];
    this.pending.clear();
    for (const p of failed) {
      p.reject(new RequestError("offline", "connection lost"));
    }
  }

  private lost(): void {
    this.handlers.online(false);
    if (!this.hello) return;
    // Jitter spreads out the devices that a server restart disconnects at once.
    const delay = this.backoff * (0.5 + Math.random() / 2);
    this.backoff = Math.min(this.backoff * 2, MAX_BACKOFF);
    this.retry = setTimeout(() => this.connect(), delay);
  }

  /** Any message proves that the connection works. */
  private heard(): void {
    clearTimeout(this.silence);
    this.silence = undefined;
    clearTimeout(this.pingTimer);
    this.pingTimer = setTimeout(() => this.ping(REPLY_TIMEOUT), PING_INTERVAL);
  }

  private ping(timeout: number): void {
    this.expectMessage(timeout);
    this.request({ type: "ping" }).catch(() => {});
  }

  private expectMessage(timeout: number): void {
    clearTimeout(this.silence);
    this.silence = setTimeout(() => {
      this.drop();
      this.lost();
    }, timeout);
  }
}
