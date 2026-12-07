import { useCallback, useEffect, useRef } from 'react';
import type { Update } from '../../app/route';

/**
 * Opens the session page through the hash, at one of its turns when given,
 * and, once it closes, puts focus back where it was. The opener is remembered at open time; if a refetch has
 * replaced it meanwhile, `fallback` finds an equivalent element by session id.
 */
export function useSessionReturn(session: string, update: Update, fallback: (id: string) => HTMLElement | null): (id: string, turn?: string) => void {
  const opener = useRef<HTMLElement | null>(null);
  const prev = useRef(session);
  const find = useRef(fallback);
  find.current = fallback;

  useEffect(() => {
    const p = prev.current;
    prev.current = session;
    if (!p || session) return;
    const el = opener.current?.isConnected ? opener.current : find.current(p);
    opener.current = null;
    (el ?? document.querySelector<HTMLElement>('main h1'))?.focus();
  }, [session]);

  return useCallback(
    (id: string, turn?: string) => {
      opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      update(turn ? { session: id, turn } : { session: id }, { push: true });
    },
    [update],
  );
}
