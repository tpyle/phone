// Message types of the websocket protocol. They mirror the Go packages
// internal/server and internal/game, which document them.

export type Kind = "write" | "draw" | "describe";
export type Phase = "lobby" | "playing" | "reveal" | "finished";
export type Point = [number, number];

export interface Stroke {
  color: string;
  width: number;
  points: Point[];
}

export interface Drawing {
  strokes: Stroke[];
}

export interface Content {
  text?: string;
  drawing?: Drawing;
}

export interface TurnID {
  game: number;
  round: number;
}

export interface Entry extends Content {
  author: string;
  kind: Kind;
}

export interface Player {
  id: string;
  name: string;
  connected: boolean;
  removed?: boolean;
  done: boolean;
  skippable_in_ms?: number;
}

export interface Task {
  turn: TurnID;
  kind: Kind;
  source?: Content;
  work: Content;
  done: boolean;
  remaining_ms: number;
}

export interface Chain {
  owner: string;
  entries: Entry[];
}

export interface Reveal {
  game: number;
  index: number;
  total: number;
  chain: Chain;
}

export interface View {
  phase: Phase;
  you: string;
  host: string;
  players: Player[];
  rounds: number;
  max_rounds: number;
  min_players: number;
  max_players: number;
  task?: Task;
  reveal?: Reveal;
}

export interface Claim {
  id: string;
  player: string;
}

export interface RoomInfo {
  phase: Phase;
  away: { id: string; name: string }[];
}

export interface ServerMessage {
  type: "ok" | "error" | "room" | "chain" | "joined" | "view";
  id?: number;
  error?: string;
  message?: string;
  code?: string;
  player?: string;
  room?: RoomInfo;
  chain?: Chain;
  view?: View;
  claims?: Claim[];
}

export interface ClientMessage {
  type: string;
  id?: number;
  code?: string;
  name?: string;
  token?: string;
  player?: string;
  turn?: TurnID;
  content?: Content;
  max_rounds?: number;
  chain?: number;
  claim?: string;
  approve?: boolean;
}

/** Close code for sessions that ended on purpose. */
export const STATUS_ENDED = 4000;

export const CANVAS_WIDTH = 1600;
export const CANVAS_HEIGHT = 1200;
export const MAX_TEXT = 200;
export const MAX_STROKES = 5000;
export const MAX_POINTS = 50000;

export function sameTurn(a: TurnID, b: TurnID): boolean {
  return a.game === b.game && a.round === b.round;
}
