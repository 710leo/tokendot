import { describe, expect, it } from 'vitest';
import { COST_FACTOR, MAX_WAIT_MS, REFRESH_MS, RefreshPacer, type Clock } from './pacer';

/** A clock that only moves when told, with timers that fire as it passes them. */
function fakeClock() {
  let t = 1_000_000;
  let timers: { at: number; fn: () => void; id: number }[] = [];
  let next = 1;
  const clock: Clock = {
    now: () => t,
    setTimeout: (fn, ms) => {
      const id = next++;
      timers.push({ at: t + ms, fn, id });
      return id;
    },
    clearTimeout: h => {
      timers = timers.filter(x => x.id !== h);
    },
  };
  const advance = (ms: number) => {
    const end = t + ms;
    for (;;) {
      const due = timers.filter(x => x.at <= end).sort((a, b) => a.at - b.at)[0];
      if (!due) break;
      timers = timers.filter(x => x !== due);
      t = due.at;
      due.fn();
    }
    t = end;
  };
  return { clock, advance, pending: () => timers.length };
}

/** A request whose end the test decides. */
function request() {
  let resolve!: () => void;
  const p = new Promise<void>(r => (resolve = r));
  return { p, done: async () => { resolve(); await p; await Promise.resolve(); } };
}

/** A pacer whose refetches each make one request, which the test ends. */
function setup() {
  const c = fakeClock();
  const starts: number[] = [];
  let open: ReturnType<typeof request> | null = null;
  const pacer: RefreshPacer = new RefreshPacer(() => {
    pacer.start();
    starts.push(c.clock.now());
    open = request();
    pacer.track(open.p);
  }, c.clock);
  const finish = async (afterMs: number) => {
    c.advance(afterMs);
    const r = open!;
    open = null;
    await r.done();
  };
  return { pacer, starts, finish, ...c };
}

describe('RefreshPacer', () => {
  it('serializes silent reads and skips superseded work even after a failure', async () => {
    const { pacer } = setup();
    const calls: string[] = [];
    const first = request();
    const signal = new AbortController().signal;
    const obsolete = new AbortController();
    const a = pacer.enqueue(async () => {
      calls.push('first');
      await first.p;
      throw new Error('failed');
    }, signal);
    const b = pacer.enqueue(async () => calls.push('obsolete'), obsolete.signal);
    const c = pacer.enqueue(async () => calls.push('last'), signal);
    await Promise.resolve();
    expect(calls).toEqual(['first']);
    obsolete.abort();
    await first.done();
    await expect(a).rejects.toThrow('failed');
    await expect(b).rejects.toMatchObject({ name: 'AbortError' });
    await expect(c).resolves.toBe(2);
    expect(calls).toEqual(['first', 'last']);
  });

  it('leaves unstarted reads for the next focus if the window loses focus mid-refresh', async () => {
    const s = setup();
    const signal = new AbortController().signal;
    const first = request();
    const a = s.pacer.track(s.pacer.enqueue(() => first.p, signal));
    const b = s.pacer.track(s.pacer.enqueue(async () => 'second', signal));
    await Promise.resolve();
    s.pacer.pause();
    await first.done();
    await a;
    await expect(b).rejects.toMatchObject({ name: 'AbortError' });
    expect(s.starts).toHaveLength(0);
    s.pacer.resume(false);
    expect(s.starts).toHaveLength(1);
  });

  it('holds changes while paused, including a scheduled refresh, and catches up once on focus', async () => {
    const s = setup();
    s.pacer.change();
    await s.finish(1000);
    s.pacer.change();
    expect(s.pending()).toBe(1);
    s.pacer.pause();
    expect(s.pending()).toBe(0);
    s.advance(MAX_WAIT_MS);
    s.pacer.change();
    s.pacer.change();
    s.advance(MAX_WAIT_MS);
    expect(s.starts).toHaveLength(1);
    s.pacer.resume(false);
    expect(s.starts).toHaveLength(2);
    await s.finish(20);
    s.advance(MAX_WAIT_MS);
    s.pacer.pause();
    s.pacer.resume(false);
    expect(s.starts).toHaveLength(2);
  });

  it('does not restart a page that is still loading when focus returns', async () => {
    const s = setup();
    s.pacer.change();
    s.pacer.pause();
    s.pacer.change();
    s.advance(REFRESH_MS);
    s.pacer.resume(true);
    expect(s.starts).toHaveLength(1);
    await s.finish(10);
    s.advance(MAX_WAIT_MS);
    expect(s.starts).toHaveLength(2);
  });

  it('refreshes a reopened panel after a change or a long absence', async () => {
    const s = setup();
    s.pacer.change();
    await s.finish(10);
    s.pacer.pause();
    s.pacer.resume(true);
    expect(s.starts).toHaveLength(1);
    s.pacer.pause();
    s.pacer.change();
    s.pacer.resume(true);
    expect(s.starts).toHaveLength(2);
    await s.finish(10);
    s.pacer.pause();
    s.advance(REFRESH_MS);
    s.pacer.resume(true);
    expect(s.starts).toHaveLength(3);
  });

  it('refetches the first change at once and collapses later ones', async () => {
    const s = setup();
    s.pacer.change();
    expect(s.starts).toHaveLength(1);
    await s.finish(10);
    s.pacer.change();
    s.pacer.change();
    expect(s.starts).toHaveLength(1);
    s.advance(REFRESH_MS);
    expect(s.starts).toHaveLength(2);
    // A cheap refetch is held by REFRESH_MS from its start, as before.
    expect(s.starts[1]! - s.starts[0]!).toBe(REFRESH_MS);
  });

  it('never starts a refetch while the last one is loading', async () => {
    const s = setup();
    s.pacer.change();
    s.advance(REFRESH_MS * 3);
    s.pacer.change();
    expect(s.starts).toHaveLength(1);
    await s.finish(0);
    // Loading took 3 refresh intervals, so the next one waits COST_FACTOR times that, capped.
    s.advance(MAX_WAIT_MS - 1);
    expect(s.starts).toHaveLength(1);
    s.advance(1);
    expect(s.starts).toHaveLength(2);
  });

  it('waits for a block that came into view after a refresh was scheduled', async () => {
    const s = setup();
    s.pacer.change();
    await s.finish(10);
    s.pacer.change();
    const block = request();
    s.pacer.track(block.p);
    s.advance(REFRESH_MS);
    expect(s.starts).toHaveLength(1);
    await block.done();
    s.advance(10 * COST_FACTOR);
    expect(s.starts).toHaveLength(2);
  });

  it('waits longer after a slow refetch', async () => {
    const s = setup();
    s.pacer.change();
    await s.finish(1000);
    s.pacer.change();
    s.advance(COST_FACTOR * 1000 - 1);
    expect(s.starts).toHaveLength(1);
    s.advance(1);
    expect(s.starts).toHaveLength(2);
    // Once refetches are cheap again, so are the waits.
    await s.finish(10);
    s.pacer.change();
    s.advance(REFRESH_MS);
    expect(s.starts).toHaveLength(3);
  });

  it('lets a change replace requests that hang', async () => {
    const s = setup();
    s.pacer.change();
    s.advance(MAX_WAIT_MS - 1);
    s.pacer.change();
    expect(s.starts).toHaveLength(1);
    s.advance(1);
    s.pacer.change();
    expect(s.starts).toHaveLength(2);
  });

  it('counts failed requests as finished', async () => {
    const s = setup();
    s.pacer.change();
    const failed = Promise.reject(new Error('x'));
    s.pacer.track(failed).catch(() => {});
    await s.finish(10);
    await failed.catch(() => {});
    await Promise.resolve();
    s.pacer.change();
    s.advance(REFRESH_MS);
    expect(s.starts).toHaveLength(2);
  });

  it('drops a scheduled refetch when one starts by other means or is cancelled', async () => {
    const s = setup();
    s.pacer.change();
    await s.finish(10);
    s.pacer.change();
    expect(s.pending()).toBe(1);
    s.pacer.start();
    expect(s.pending()).toBe(0);
    s.pacer.change();
    s.pacer.cancel();
    s.advance(MAX_WAIT_MS);
    expect(s.starts).toHaveLength(1);
  });
});
