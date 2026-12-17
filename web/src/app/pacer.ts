/** At least this long from the start of one refetch to the start of the next. */
export const REFRESH_MS = 5000;
/**
 * After a refetch, wait this many times as long as it took. A page whose
 * queries are slow (a long range on a large database) then keeps the core
 * busy for at most about 1/(COST_FACTOR + 1) of the time while an agent
 * writes all along; a cheap one is held only by REFRESH_MS.
 */
export const COST_FACTOR = 20;
/**
 * The cost-based wait stops growing here, so a slow page still updates; and
 * requests in flight this long no longer hold the next refetch, which
 * replaces them.
 */
export const MAX_WAIT_MS = 60_000;

export interface Clock {
  now: () => number;
  setTimeout: (fn: () => void, ms: number) => unknown;
  clearTimeout: (handle: unknown) => void;
}

const realClock: Clock = {
  now: () => Date.now(),
  setTimeout: (fn, ms) => setTimeout(fn, ms),
  clearTimeout: h => clearTimeout(h as ReturnType<typeof setTimeout>),
};

/**
 * Paces the refetches that follow changes on the server. A change starts a
 * refetch at once when the last one is long enough ago; changes that arrive
 * sooner, or while the last refetch is still loading, collapse into one that
 * starts when it is due. The requests a refetch makes pass through `track`,
 * which is how the pacer learns when it finished and how long it took.
 */
export class RefreshPacer {
  private inflight = 0;
  // When the requests now in flight started arriving (the count left zero).
  private busySince = 0;
  private started = Number.NEGATIVE_INFINITY;
  private ended = Number.NEGATIVE_INFINITY;
  private cost = 0;
  // A refetch started and its requests have not all settled yet.
  private measuring = false;
  // A change arrived that no refetch started since has covered.
  private changed = false;
  private timer: unknown = null;

  /** `due` is called when a refetch should start; it calls `start` when it does. */
  constructor(
    private readonly due: () => void,
    private readonly clock: Clock = realClock,
  ) {}

  /** The data on the server changed. */
  change(): void {
    this.changed = true;
    this.schedule();
  }

  /** A refetch starts now. */
  start(): void {
    this.cancel();
    this.changed = false;
    this.started = this.clock.now();
    this.measuring = true;
  }

  /** When the last refetch started; -Infinity before the first. */
  lastStart(): number {
    return this.started;
  }

  /** Counts `p` as a request in flight until it settles, and returns it. Bound, so it can be passed around. */
  readonly track = <T>(p: Promise<T>): Promise<T> => {
    if (this.inflight++ === 0) this.busySince = this.clock.now();
    const settled = () => {
      this.inflight--;
      if (this.inflight === 0) this.idle();
    };
    p.then(settled, settled);
    return p;
  };

  /** Drops a scheduled refetch. */
  cancel(): void {
    if (this.timer != null) this.clock.clearTimeout(this.timer);
    this.timer = null;
  }

  private idle(): void {
    const now = this.clock.now();
    if (this.measuring) {
      this.cost = now - this.started;
      this.measuring = false;
    }
    this.ended = now;
    if (this.changed) this.schedule();
  }

  private schedule(): void {
    // A refetch still loading schedules the next one when it settles.
    if (this.timer != null || (this.inflight > 0 && this.clock.now() - this.busySince < MAX_WAIT_MS)) return;
    const at = Math.max(this.started + REFRESH_MS, this.ended + Math.min(MAX_WAIT_MS, COST_FACTOR * this.cost));
    const wait = at - this.clock.now();
    if (wait <= 0) {
      this.due();
      return;
    }
    this.timer = this.clock.setTimeout(() => {
      this.timer = null;
      this.due();
    }, wait);
  }
}
