import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { API_BASE, apiGet, ApiFailure } from '../lib/api';
import type { EvalRun, IngestEvent, InsightRun, Status } from '../lib/api-types';
import { RefreshPacer } from './pacer';
import { shell } from './shellBridge';

interface Live {
  status: Status | null;
  statusError: ApiFailure | null;
  /** Bumps when stored data changed; data hooks refetch on it. */
  tick: number;
  reloadStatus: () => void;
  /** The latest model-analysis run pushed on the `insight` event, if any arrived. */
  insightRun: InsightRun | null;
  /** The latest eval run pushed on the `evals` event, if any arrived. */
  evalRun: EvalRun | null;
  /** Counts a request that follows the tick, so the next tick waits for it and for longer the slower it was. */
  track: <T>(p: Promise<T>) => Promise<T>;
  enqueue: RefreshPacer['enqueue'];
}

const Ctx = createContext<Live>({ status: null, statusError: null, tick: 0, reloadStatus: () => {}, insightRun: null, evalRun: null, track: p => p, enqueue: (load, signal) => load(signal) });

// A desktop window can remain visible behind other apps for hours. Only
// the tray panel needs to refresh as soon as it appears, even before focus.
export function refreshActive(panel = false): boolean {
  return !document.hidden && (panel || !shell() || document.hasFocus());
}

export function LiveProvider({ children, panel }: { children: ReactNode; panel: boolean }) {
  const [status, setStatus] = useState<Status | null>(null);
  const [statusError, setStatusError] = useState<ApiFailure | null>(null);
  const [tick, setTick] = useState(0);
  const [insightRun, setInsightRun] = useState<InsightRun | null>(null);
  const [evalRun, setEvalRun] = useState<EvalRun | null>(null);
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

  useEffect(() => {
    due.current = () => {
      pacer.start();
      setTick(n => n + 1);
      loadStatus();
    };
    // Count the first load too. Otherwise a write during startup refetches
    // the entire page again as soon as the last initial request settles.
    pacer.start();
    if (!refreshActive(panel)) pacer.pause();
    loadStatus();
    let es: EventSource | null = null;
    let wasBackfill = false;
    const onIngest = (ev: MessageEvent<string>) => {
      try {
        const p = (JSON.parse(ev.data) as IngestEvent).progress;
        setStatus(s => (s ? { ...s, ingest: p } : s));
        // The end of the first scan changes everything on screen.
        if (wasBackfill && p.state === 'idle') pacer.change();
        wasBackfill = p.state === 'backfill';
      } catch {
        // A malformed event is not worth breaking the page over.
      }
    };
    const onChanged = () => pacer.change();
    const onInsight = (ev: MessageEvent<string>) => {
      try {
        setInsightRun(JSON.parse(ev.data) as InsightRun);
      } catch {
        // Ignore a malformed event; the page also polls the status.
      }
    };
    const onEvals = (ev: MessageEvent<string>) => {
      try {
        setEvalRun(JSON.parse(ev.data) as EvalRun);
      } catch {
        // As above.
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
      es.addEventListener('evals', onEvals as EventListener);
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
      pacer.change();
    };
    // WebKit can report visibility and focus in either order.
    let shown = false;
    const onActivity = (event: Event) => {
      if (event.type === 'visibilitychange' && !document.hidden) shown = true;
      if (event.type === 'blur' || !refreshActive(panel)) {
        pacer.pause();
        return;
      }
      pacer.resume(shown);
      shown = false;
    };
    open();
    window.addEventListener('pagehide', close);
    window.addEventListener('pageshow', onShow);
    document.addEventListener('visibilitychange', onActivity);
    if (!panel && shell()) {
      window.addEventListener('focus', onActivity);
      window.addEventListener('blur', onActivity);
    }
    return () => {
      window.removeEventListener('pagehide', close);
      window.removeEventListener('pageshow', onShow);
      document.removeEventListener('visibilitychange', onActivity);
      window.removeEventListener('focus', onActivity);
      window.removeEventListener('blur', onActivity);
      close();
      pacer.pause();
    };
  }, [pacer, loadStatus, panel]);

  return <Ctx.Provider value={{ status, statusError, tick, reloadStatus: loadStatus, insightRun, evalRun, track: pacer.track, enqueue: pacer.enqueue }}>{children}</Ctx.Provider>;
}

export function useLive(): Live {
  return useContext(Ctx);
}
