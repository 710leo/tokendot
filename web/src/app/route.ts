import { useCallback, useEffect, useState } from 'react';
import { decodeHash, encodeHash, type HashState } from '../lib/hash';

export type Update = (patch: Partial<HashState>, opts?: { push?: boolean }) => void;

/**
 * The hash is the single source of page state. Control changes replace the
 * history entry; page changes and opening a session push one, so Back
 * returns to where the user was.
 */
export function useHashState(): [HashState, Update] {
  const [state, setState] = useState<HashState>(() => decodeHash(location.hash));

  useEffect(() => {
    const sync = () => setState(decodeHash(location.hash));
    window.addEventListener('hashchange', sync);
    window.addEventListener('popstate', sync);
    return () => {
      window.removeEventListener('hashchange', sync);
      window.removeEventListener('popstate', sync);
    };
  }, []);

  const update = useCallback<Update>((patch, opts) => {
    const next = { ...decodeHash(location.hash), ...patch };
    const h = encodeHash(next);
    const url = h || location.pathname + location.search;
    if (opts?.push) history.pushState(null, '', url);
    else history.replaceState(null, '', url);
    setState(decodeHash(h));
  }, []);

  return [state, update];
}
