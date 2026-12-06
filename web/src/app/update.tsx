import { createContext, useContext, useEffect, useState, type ReactNode } from 'react';
import { apiGet } from '../lib/api';
import type { UpdateStatus } from '../lib/api-types';
import { useResource, type Resource } from './useResource';

const Ctx = createContext<Resource<UpdateStatus> | null>(null);

/**
 * One copy of GET /update for the page: the tray panel's footer, the main
 * window's sidebar and the setting read the same answer, so saving the
 * setting updates all of them. It loads on its own and never holds up the
 * rest of the page. The core asks GitHub at most once a day; this asks the
 * core only once the page has been shown, since the desktop app loads its
 * windows hidden.
 */
export function UpdateProvider({ children }: { children: ReactNode }) {
  const shown = useShown();
  const res = useResource<UpdateStatus>(shown ? 'update' : null, s => apiGet('/update', undefined, s));
  return <Ctx.Provider value={res}>{children}</Ctx.Provider>;
}

export function useUpdate(): Resource<UpdateStatus> {
  const v = useContext(Ctx);
  if (!v) throw new Error('useUpdate outside UpdateProvider');
  return v;
}

/** The newer release to point at, when there is one. */
export function newRelease(u: UpdateStatus | undefined): { version: string; url: string } | null {
  return u?.state === 'available' && u.latest && u.url ? { version: u.latest, url: u.url } : null;
}

/** Whether the page has been visible at least once. */
function useShown(): boolean {
  const [shown, setShown] = useState(() => !document.hidden);
  useEffect(() => {
    if (shown) return;
    const onVisibility = () => {
      if (!document.hidden) setShown(true);
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => document.removeEventListener('visibilitychange', onVisibility);
  }, [shown]);
  return shown;
}
