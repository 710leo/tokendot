import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { API_BASE, apiGet, ApiFailure } from '../lib/api';
import type { IngestEvent, InsightRun, Status } from '../lib/api-types';

interface Live {
  status: Status | null;
  statusError: ApiFailure | null;
  /** Bumps when stored data changed; data hooks refetch on it. */
  tick: number;
  reloadStatus: () => void;
  /** The latest model-analysis run pushed on the `insight` event, if any arrived. */
  insightRun: InsightRun | null;
}

const Ctx = createContext<Live>({ status: null, statusError: null, tick: 0, reloadStatus: () => {}, insightRun: null });

/** At most one refetch per this interval, however often `changed` arrives. */
export const REFRESH_MS = 5000;

export function LiveProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<Status | null>(null);
  const [statusError, setStatusError] = useState<ApiFailure | null>(null);
  const [tick, setTick] = useState(0);
  const [insightRun, setInsightRun] = useState<InsightRun | null>(null);
  const lastBump = useRef(0);
  const pending = useRef<ReturnType<typeof setTimeout> | null>(null);
  // A change arrived while the page was hidden and has not been fetched yet.
  const missed = useRef(false);

  const loadStatus = useCallback(() => {
    apiGet<Status>('/status').then(
      s => {
        setStatus(s);
        setStatusError(null);
      },
      (e: unknown) => setStatusError(e instanceof ApiFailure ? e : new ApiFailure(0, 'unknown', String(e))),
    );
  }, []);

  const refresh = useCallback(() => {
    if (pending.current) clearTimeout(pending.current);
    pending.current = null;
    missed.current = false;
    lastBump.current = Date.now();
    setTick(n => n + 1);
    loadStatus();
  }, [loadStatus]);

  // Throttle: the first change refetches at once, later ones within the
  // window collapse into one trailing refetch. A hidden page (the tray panel
  // between clicks, the main window closed to the tray) only notes the
  // change; the desktop app keeps both loaded, and refetching for nobody
  // costs the core a query burst every few seconds.
  const bump = useCallback(() => {
    if (document.hidden) {
      missed.current = true;
      return;
    }
    if (pending.current) return;
    const wait = Math.max(0, lastBump.current + REFRESH_MS - Date.now());
    pending.current = setTimeout(() => {
      pending.current = null;
      if (document.hidden) missed.current = true;
      else refresh();
    }, wait);
  }, [refresh]);

  useEffect(() => {
    loadStatus();
    let es: EventSource | null = null;
    let wasBackfill = false;
    const onIngest = (ev: MessageEvent<string>) => {
      try {
        const p = (JSON.parse(ev.data) as IngestEvent).progress;
        setStatus(s => (s ? { ...s, ingest: p } : s));
        // The end of the first scan changes everything on screen.
        if (wasBackfill && p.state === 'idle') bump();
        wasBackfill = p.state === 'backfill';
      } catch {
        // A malformed event is not worth breaking the page over.
      }
    };
    const onChanged = () => bump();
    const onInsight = (ev: MessageEvent<string>) => {
      try {
        setInsightRun(JSON.parse(ev.data) as InsightRun);
      } catch {
        // Ignore a malformed event; the page also polls the status.
      }
    };
    // EventSource hides the HTTP status. A failed stream may mean the token
    // is gone; asking /status lets the 401 handler decide.
    const onError = () => loadStatus();
    const open = () => {
      if (es) return;
      es = new EventSource(API_BASE + '/events', { withCredentials: true });
      es.addEventListener('ingest', onIngest as EventListener);
      es.addEventListener('changed', onChanged);
      es.addEventListener('insight', onInsight as EventListener);
      es.addEventListener('error', onError);
    };
    const close = () => {
      es?.close();
      es = null;
    };
    // A page left for another (or kept in the back-forward cache) would
    // otherwise hold its stream open for a while; browsers allow only six
    // connections per host, and lingering streams stall every other request.
    const onShow = (e: PageTransitionEvent) => {
      if (!e.persisted) return;
      open();
      loadStatus();
      bump();
    };
    // Shown again: one refetch, so the panel never opens on numbers from
    // before midnight. Within a refresh interval of the last one, only a
    // change missed meanwhile triggers it.
    const onVisibility = () => {
      if (document.hidden) return;
      if (missed.current || Date.now() - lastBump.current >= REFRESH_MS) refresh();
    };
    open();
    window.addEventListener('pagehide', close);
    window.addEventListener('pageshow', onShow);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.removeEventListener('pagehide', close);
      window.removeEventListener('pageshow', onShow);
      document.removeEventListener('visibilitychange', onVisibility);
      close();
      if (pending.current) clearTimeout(pending.current);
      pending.current = null;
    };
  }, [loadStatus, bump, refresh]);

  return <Ctx.Provider value={{ status, statusError, tick, reloadStatus: loadStatus, insightRun }}>{children}</Ctx.Provider>;
}

export function useLive(): Live {
  return useContext(Ctx);
}
