import { useCallback, useEffect, useRef } from 'react';
import type { Update } from '../../app/route';

/**
 * Opens the session drawer through the hash and, once it closes, puts focus
 * back where it was. The opener is remembered at open time; if a refetch has
 * replaced it meanwhile, `fallback` finds an equivalent element by session id.
 */
export function useDrawerReturn(session: string, update: Update, fallback: (id: string) => HTMLElement | null): (id: string) => void {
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
    (id: string) => {
      opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      update({ session: id }, { push: true });
    },
    [update],
  );
}
