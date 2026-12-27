import type { RequestError } from "./connection.ts";
import type { ClientMessage, Content, Task, TurnID } from "./protocol.ts";
import type { Storage } from "./storage.ts";

const DRAFT_DELAY = 1000;
/** With less time than this left, drafts are sent much sooner. */
const HURRY = 5000;
const HURRY_DELAY = 150;

export interface WorkDeps {
  request(m: ClientMessage): Promise<unknown>;
  storage: Storage;
  /** Called when the server refuses the answer. */
  failed(e: RequestError): void;
}

/**
 * Work is what the player makes in one turn. It is saved on the device at every
 * change and copied to the server soon after. The server uses the copy if time
 * runs out. An answer is sent again until the server confirms it.
 */
export class Work {
  readonly turn: TurnID;
  private readonly player: string;
  private readonly deps: WorkDeps;
  private current: Content;
  private wantsSubmit = false;
  private submitting = false;
  private revising = false;
  private done: boolean;
  private unsent = false;
  private draftTimer: ReturnType<typeof setTimeout> | undefined;
  private endsAt = 0;

  constructor(player: string, task: Task, deps: WorkDeps) {
    this.player = player;
    this.turn = task.turn;
    this.deps = deps;
    this.done = task.done;
    const saved = deps.storage.loadWork(player, task.turn);
    this.current = saved?.content ?? task.work;
    this.wantsSubmit = saved !== null && saved.submitted && !task.done;
    this.unsent = saved !== null && !task.done;
    this.update(task);
  }

  get content(): Content {
    return this.current;
  }

  /** Whether the player should see the editor, as opposed to waiting. */
  get editing(): boolean {
    return this.revising || !(this.done || this.wantsSubmit);
  }

  /** Takes in the state of the turn from a new view. */
  update(task: Task): void {
    this.done = task.done;
    this.endsAt = Date.now() + task.remaining_ms;
    if (this.wantsSubmit) {
      this.sendAnswer();
    } else if (this.unsent && !this.done) {
      this.scheduleDraft();
    }
  }

  change(content: Content): void {
    this.current = content;
    this.unsent = true;
    this.save(false);
    if (!this.done) {
      this.scheduleDraft();
    }
  }

  submit(): void {
    clearTimeout(this.draftTimer);
    this.draftTimer = undefined;
    this.revising = false;
    this.wantsSubmit = true;
    this.save(true);
    this.sendAnswer();
  }

  /** Goes back to editing after submitting. The old answer stays valid. */
  revise(): void {
    this.revising = true;
  }

  /** Sends unsaved work now, for example because the page is being hidden. */
  flush(): void {
    clearTimeout(this.draftTimer);
    this.draftTimer = undefined;
    if (!this.unsent || this.done || this.wantsSubmit) return;
    const content = this.current;
    this.deps.request({ type: "draft", turn: this.turn, content }).then(
      () => {
        if (this.current === content) this.unsent = false;
      },
      () => {}, // the next view after reconnecting triggers another attempt
    );
  }

  /** Call when another turn begins. */
  stop(): void {
    clearTimeout(this.draftTimer);
  }

  private scheduleDraft(): void {
    if (this.draftTimer !== undefined) return;
    const hurry = this.endsAt - Date.now() < HURRY + DRAFT_DELAY;
    this.draftTimer = setTimeout(() => this.flush(), hurry ? HURRY_DELAY : DRAFT_DELAY);
  }

  private sendAnswer(): void {
    if (this.submitting) return;
    this.submitting = true;
    const content = this.current;
    this.deps.request({ type: "submit", turn: this.turn, content }).then(
      () => {
        this.submitting = false;
        if (this.current !== content && this.wantsSubmit) {
          this.sendAnswer(); // revised and submitted again in the meantime
          return;
        }
        this.wantsSubmit = false;
        this.done = true;
      },
      (e: RequestError) => {
        this.submitting = false;
        if (e.code === "offline") return; // the next view triggers a retry
        this.wantsSubmit = false;
        if (e.code === "stale_turn") return; // a view of the next turn follows
        this.revising = this.done;
        this.save(false);
        this.deps.failed(e);
      },
    );
  }

  private save(submitted: boolean): void {
    this.deps.storage.saveWork({ player: this.player, turn: this.turn, content: this.current, submitted });
  }
}
