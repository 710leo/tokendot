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
    const next = { ...decodeHash(location.hash), ...cascade(patch) };
    const h = encodeHash(next);
    const url = h || location.pathname + location.search;
    // A pushed entry is marked so that a back link knows it can go back
    // within the app rather than out of it.
    if (opts?.push) history.pushState({ [PUSHED]: true }, '', url);
    else history.replaceState(history.state, '', url);
    setState(decodeHash(h));
  }, []);

  return [state, update];
}

const PUSHED = 'tokendot.pushed';

/**
 * A turn belongs to a session and a span to a turn: changing one drops what
 * is under it. A block and a finding are where a link landed, so moving to
 * another section or page drops them too.
 */
function cascade(patch: Partial<HashState>): Partial<HashState> {
  const out = { ...patch };
  if ('session' in patch && !('turn' in patch)) out.turn = '';
  if (('session' in patch || 'turn' in patch) && !('span' in patch)) out.span = '';
  if (('section' in patch || 'page' in patch) && !('block' in patch)) out.block = '';
  if ('page' in patch && !('finding' in patch)) out.finding = '';
  return out;
}

/**
 * Goes up one level, as the browser's Back would when the level was opened
 * in this app; otherwise (a link opened directly, a reload) replaces the
 * entry with the level above.
 */
export function goUp(update: Update, patch: Partial<HashState>): void {
  if ((history.state as Record<string, unknown> | null)?.[PUSHED]) history.back();
  else update(patch);
}
