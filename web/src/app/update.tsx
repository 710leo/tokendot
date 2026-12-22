import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { apiGet } from '../lib/api';
import type { UpdateStatus } from '../lib/api-types';
import { useI18n } from './i18n';
import { shell, type ShellUpdate } from './shellBridge';
import { UpdateDialog } from './UpdateDialog';
import { downloadLabel, newRelease, updateView, type UpdateView } from './updateView';
import type { Translate } from '../lib/format';
import { useResource, type Resource } from './useResource';

export { newRelease, updateView, type UpdateView } from './updateView';

interface UpdateContext {
  res: Resource<UpdateStatus>;
  /** The desktop shell's side of an in-app update; null in a plain browser or before the shell answered. */
  shellUpdate: ShellUpdate | null;
  review: () => void;
}

const Ctx = createContext<UpdateContext | null>(null);

/**
 * One copy of GET /update for the page: the top of the tray panel, the main
 * window's sidebar and the setting read the same answer, so saving the
 * setting updates all of them. It loads on its own and never holds up the
 * rest of the page. The core asks at most once a day; this asks the core only
 * once the page has been shown, since the desktop app loads its windows
 * hidden.
 *
 * In the desktop app it also tells the shell what the core found, which puts
 * the update in the tray menu, and follows the shell's download. The shell
 * downloads nothing unless asked: on confirmation, or with the "download updates
 * automatically" setting on, which the core reports as auto_download.
 */
export function UpdateProvider({ children, panel }: { children: ReactNode; panel: boolean }) {
  const shown = useShown();
  const res = useResource<UpdateStatus>(shown ? 'update' : null, s => apiGet('/update', undefined, s));
  const [shellUpdate, setShellUpdate] = useState<ShellUpdate | null>(null);
  const offer = newRelease(res.data)?.version ?? null;
  const answered = res.data !== undefined;

  useEffect(() => {
    const onUpdate = (e: Event) => setShellUpdate((e as CustomEvent<ShellUpdate>).detail);
    window.addEventListener('tokendot:update', onUpdate);
    return () => window.removeEventListener('tokendot:update', onUpdate);
  }, []);

  // Only with an answer from the core: a window still hidden must not clear
  // the version the other window reported.
  useEffect(() => {
    const sh = shell();
    if (!answered || !sh?.updateState) return;
    let live = true;
    sh.updateState(offer).then(
      s => {
        if (live) setShellUpdate(s);
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [answered, offer]);

  const auto = res.data?.auto_download === true;
  useEffect(() => {
    if (offer && auto && shellUpdate?.supported && shellUpdate.state === 'idle') {
      // Both windows can see the same offer. The shell accepts only the first request.
      void shell()?.startUpdate?.('download', offer).catch(() => {});
    }
  }, [offer, auto, shellUpdate?.supported, shellUpdate?.state]);

  const [requested, setRequested] = useState(false);
  const review = useCallback(() => {
    const sh = shell();
    if (panel && sh?.reviewUpdate) void sh.reviewUpdate();
    else setRequested(true);
  }, [panel]);
  useEffect(() => {
    if (panel) return;
    const take = shell()?.takeUpdateReview;
    if (!take) return;
    let closed = 0;
    const consume = () => {
      const generation = closed;
      void take().then(pending => {
        if (pending && generation === closed) setRequested(true);
      }, () => {});
    };
    const dismiss = () => { closed++; setRequested(false); };
    window.addEventListener('tokendot:review-update', consume);
    window.addEventListener('tokendot:close-review', dismiss);
    consume();
    return () => {
      window.removeEventListener('tokendot:review-update', consume);
      window.removeEventListener('tokendot:close-review', dismiss);
    };
  }, [panel]);
  useEffect(() => {
    if (answered && !offer) setRequested(false);
  }, [answered, offer]);

  const value = useMemo(() => ({ res, shellUpdate, review }), [res, shellUpdate, review]);
  const v = updateView(res.data, shellUpdate);
  return (
    <Ctx.Provider value={value}>
      {children}
      {requested && v && res.data && (
        <UpdateDialog view={v} current={res.data.current} status={shellUpdate} onClose={() => setRequested(false)} />
      )}
    </Ctx.Provider>
  );
}

function useUpdateContext(): UpdateContext {
  const v = useContext(Ctx);
  if (!v) throw new Error('useUpdate outside UpdateProvider');
  return v;
}

export function useUpdate(): Resource<UpdateStatus> {
  return useUpdateContext().res;
}

function notice(v: UpdateView, t: Translate) {
  const version = v.version;
  switch (v.kind) {
    case 'downloading': return downloadLabel(v, t);
    case 'installing': return t('update.installing', { version });
    case 'ready': return t('update.ready', { version });
    case 'failed': return t('update.failedShort', { version });
    default: return t('update.available', { version });
  }
}

function canReview(v: UpdateView, s: ShellUpdate | null) {
  return v.kind !== 'installing' && !(v.kind === 'downloading' && s?.manual);
}

/** The panel and sidebar keep the same compact progress display during install. */
export function UpdateBanner({ className }: { className: string }) {
  const { t } = useI18n();
  const { res, shellUpdate, review } = useUpdateContext();
  const v = updateView(res.data, shellUpdate);
  if (!v) return null;
  const label = notice(v, t);
  const active = canReview(v, shellUpdate);
  return (
    <div className={'update-banner ' + className} data-testid="update-banner">
      <span className="update-banner-text">
        <i className="update-dot" aria-hidden="true" />
        {active ? (
          <button type="button" className="update-banner-label update-banner-link" data-testid="update-notice" onClick={review}>
            {label}
          </button>
        ) : (
          <span className="update-banner-label" data-testid="update-progress" role="status">{label}</span>
        )}
      </span>
      {v.kind === 'downloading' && v.progress != null && (
        <span className="meter" aria-hidden="true"><i style={{ width: v.progress * 100 + '%' }} /></span>
      )}
      {active && <button type="button" className="btn small" data-testid="update-review" onClick={review}>{t('update.review')}</button>}
    </div>
  );
}

export function UpdateNotice({ linkClass }: { linkClass: string }) {
  const { t } = useI18n();
  const { res, shellUpdate, review } = useUpdateContext();
  const v = updateView(res.data, shellUpdate);
  if (!v) return null;
  const label = notice(v, t);
  if (!canReview(v, shellUpdate)) return <span role="status">{label}</span>;
  return (
    <button type="button" className={linkClass} data-testid="update-notice" onClick={review}>
      {label} · {t('update.review')}
    </button>
  );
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
