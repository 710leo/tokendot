import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { ApiFailure } from '../lib/api';
import { useLive } from './live';

/** Skeletons appear only if loading takes longer than this, to avoid flashes. */
export const SKELETON_DELAY_MS = 200;

/**
 * The time window a page's request keys embed as `"from":…,"to":…`, when it
 * slides with the clock (an hour range moves at each bucket). `view` names
 * the range the person picked, so a key that changed only by the slide is
 * the same view and its refetch is silent.
 */
export const WindowContext = createContext<{ from: number; to: number; view: string } | null>(null);

/** An offscreen block keeps its last live tick. Its first load, key changes and retries still run. */
export const PausedAt = createContext<number | null>(null);

export interface Resource<T> {
  data: T | undefined;
  error: ApiFailure | null;
  /** First load running for longer than the skeleton delay. */
  skeleton: boolean;
  /** A new view's fetch running while the previous view's data is still shown. */
  stale: boolean;
  retry: () => void;
  /** Replaces the data with a fresher copy, such as the response to a write. */
  set: (data: T) => void;
}

/**
 * Loads one block's data. `key` identifies the request; when it changes, or
 * when the live tick bumps, the data is fetched again while the previous
 * render stays on screen. A null key means "nothing to load".
 *
 * A refetch of the view already on screen (the live tick, or the window
 * sliding) is silent: the block is not dimmed, a
 * response equal to the shown data keeps the same object so nothing
 * re-renders, and a failure keeps the data until the next tick. Only a new view, a filter or range the person
 * changed, dims the block, since its data is about to be replaced.
 */
export function useResource<T>(key: string | null, load: (signal: AbortSignal) => Promise<T>, opts?: { live?: boolean; serial?: boolean }): Resource<T> {
  const { tick: live, track, enqueue } = useLive();
  // A resource that changes only with its key (text read from a session
  // file, which is slow to read) ignores the live tick and does not hold it.
  const follows = opts?.live !== false;
  const paused = useContext(PausedAt);
  const tick = follows ? (paused ?? live) : 0;
  const [data, setData] = useState<T | undefined>(undefined);
  const [error, setError] = useState<ApiFailure | null>(null);
  const [loading, setLoading] = useState(key != null);
  const [late, setLate] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const loader = useRef(load);
  loader.current = load;
  const win = useContext(WindowContext);
  const view = key != null && win ? key.replace(`"from":${win.from},"to":${win.to}`, win.view) : key;
  // The view and JSON of the data on screen, to tell a silent refetch and an unchanged response.
  const shown = useRef<{ view: string; json: string } | null>(null);

  useEffect(() => {
    if (key == null) return;
    const ac = new AbortController();
    const silent = view != null && shown.current?.view === view;
    if (!silent) setLoading(true);
    // The statistics blocks and navigation's findings count would otherwise
    // keep several cores busy at once. Never queue a first load or new view.
    const serial = silent && follows && (win != null || opts?.serial);
    const pending = serial ? enqueue(loader.current, ac.signal) : loader.current(ac.signal);
    (follows ? track(pending) : pending).then(
      d => {
        if (ac.signal.aborted) return;
        const json = JSON.stringify(d);
        if (!silent || json !== shown.current?.json) setData(d);
        if (view != null) shown.current = { view, json };
        setError(null);
        setLoading(false);
      },
      (e: unknown) => {
        if (ac.signal.aborted) return;
        if (!silent) setError(e instanceof ApiFailure ? e : new ApiFailure(0, 'unknown', e instanceof Error ? e.message : String(e)));
        setLoading(false);
      },
    );
    return () => ac.abort();
  }, [key, tick, attempt]);

  const first = loading && data === undefined;
  useEffect(() => {
    if (!first) {
      setLate(false);
      return;
    }
    const t = setTimeout(() => setLate(true), SKELETON_DELAY_MS);
    return () => clearTimeout(t);
  }, [first]);

  const retry = useCallback(() => {
    setError(null);
    setAttempt(n => n + 1);
  }, []);

  // The written copy stays until a refetch differs from it; an empty JSON never matches.
  const set = useCallback((d: T) => {
    if (shown.current) shown.current = { ...shown.current, json: '' };
    setData(d);
  }, []);

  return { data, error: loading ? null : error, skeleton: first && late, stale: loading && data !== undefined, retry, set };
}
