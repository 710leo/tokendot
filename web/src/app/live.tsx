import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { API_BASE, apiGet, ApiFailure } from '../lib/api';
import type { IngestEvent, InsightRun, Status } from '../lib/api-types';
import { REFRESH_MS, RefreshPacer } from './pacer';

interface Live {
  status: Status | null;
  statusError: ApiFailure | null;
  /** Bumps when stored data changed; data hooks refetch on it. */
  tick: number;
  reloadStatus: () => void;
  /** The latest model-analysis run pushed on the `insight` event, if any arrived. */
  insightRun: InsightRun | null;
  /** Counts a request that follows the tick, so the next tick waits for it and for longer the slower it was. */
  track: <T>(p: Promise<T>) => Promise<T>;
}

const Ctx = createContext<Live>({ status: null, statusError: null, tick: 0, reloadStatus: () => {}, insightRun: null, track: p => p });

export function LiveProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<Status | null>(null);
  const [statusError, setStatusError] = useState<ApiFailure | null>(null);
  const [tick, setTick] = useState(0);
  const [insightRun, setInsightRun] = useState<InsightRun | null>(null);
  // A change arrived while the page was hidden and has not been fetched yet.
  const missed = useRef(false);
  const due = useRef(() => {});
  const [pacer] = useState(() => new RefreshPacer(() => due.current()));

  const loadStatus = useCallback(() => {
    pacer.track(apiGet<Status>('/status')).then(
      s => {
        setStatus(s);
        setStatusError(null);
      },
      (e: unknown) => setStatusError(e instanceof ApiFailure ? e : new ApiFailure(0, 'unknown', String(e))),
    );
  }, [pacer]);

  const refresh = useCallback(() => {
    pacer.start();
    missed.current = false;
    setTick(n => n + 1);
    loadStatus();
  }, [pacer, loadStatus]);

  // The pacer decides when a change is refetched (see RefreshPacer). A hidden
  // page (the tray panel between clicks, the main window closed to the tray)
  // only notes the change; the desktop app keeps both loaded, and refetching
  // for nobody costs the core a query burst every few seconds.
  useEffect(() => {
    due.current = () => {
      if (document.hidden) missed.current = true;
      else refresh();
    };
  }, [refresh]);
  const bump = useCallback(() => {
    if (document.hidden) missed.current = true;
    else pacer.change();
  }, [pacer]);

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
      if (missed.current || Date.now() - pacer.lastStart() >= REFRESH_MS) refresh();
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
      pacer.cancel();
    };
  }, [pacer, loadStatus, bump, refresh]);

  return <Ctx.Provider value={{ status, statusError, tick, reloadStatus: loadStatus, insightRun, track: pacer.track }}>{children}</Ctx.Provider>;
}

export function useLive(): Live {
  return useContext(Ctx);
}
