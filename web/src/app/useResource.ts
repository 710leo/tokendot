import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiFailure } from '../lib/api';
import { useLive } from './live';

/** Skeletons appear only if loading takes longer than this, to avoid flashes. */
export const SKELETON_DELAY_MS = 200;

export interface Resource<T> {
  data: T | undefined;
  error: ApiFailure | null;
  /** First load running for longer than the skeleton delay. */
  skeleton: boolean;
  /** Refetch running while the previous data is still shown. */
  stale: boolean;
  retry: () => void;
  /** Replaces the data with a fresher copy, such as the response to a write. */
  set: (data: T) => void;
}

/**
 * Loads one block's data. `key` identifies the request; when it changes, or
 * when the live tick bumps, the data is fetched again while the previous
 * render stays on screen. A null key means "nothing to load".
 */
export function useResource<T>(key: string | null, load: (signal: AbortSignal) => Promise<T>, opts?: { live?: boolean }): Resource<T> {
  const live = useLive().tick;
  // A resource that changes only with its key (text read from a session
  // file, which is slow to read) ignores the live tick.
  const tick = opts?.live === false ? 0 : live;
  const [data, setData] = useState<T | undefined>(undefined);
  const [error, setError] = useState<ApiFailure | null>(null);
  const [loading, setLoading] = useState(key != null);
  const [late, setLate] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const loader = useRef(load);
  loader.current = load;

  useEffect(() => {
    if (key == null) return;
    const ac = new AbortController();
    setLoading(true);
    loader.current(ac.signal).then(
      d => {
        if (ac.signal.aborted) return;
        setData(d);
        setError(null);
        setLoading(false);
      },
      (e: unknown) => {
        if (ac.signal.aborted) return;
        setError(e instanceof ApiFailure ? e : new ApiFailure(0, 'unknown', e instanceof Error ? e.message : String(e)));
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

  return { data, error: loading ? null : error, skeleton: first && late, stale: loading && data !== undefined, retry, set: setData };
}
