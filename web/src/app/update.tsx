import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { apiGet } from '../lib/api';
import type { UpdateStatus } from '../lib/api-types';
import { useI18n } from './i18n';
import { openExternalUrl, shell, type ShellUpdate } from './shellBridge';
import { useResource, type Resource } from './useResource';

interface UpdateContext {
  res: Resource<UpdateStatus>;
  /** The desktop shell's side of an in-app update; null in a plain browser or before the shell answered. */
  shellUpdate: ShellUpdate | null;
  /** Downloads the newer version; with install, installs it and restarts once the download is verified. */
  start: (install: boolean) => void;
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
 * downloads nothing unless asked: on a click, or with the "download updates
 * automatically" setting on, which the core reports as auto_download.
 */
export function UpdateProvider({ children }: { children: ReactNode }) {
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
    if (offer && auto && shellUpdate?.supported && shellUpdate.state === 'idle') void shell()?.startUpdate?.(false);
  }, [offer, auto, shellUpdate?.supported, shellUpdate?.state]);

  const start = useCallback((install: boolean) => {
    void shell()?.startUpdate?.(install);
  }, []);
  const value = useMemo(() => ({ res, shellUpdate, start }), [res, shellUpdate, start]);
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

function useUpdateContext(): UpdateContext {
  const v = useContext(Ctx);
  if (!v) throw new Error('useUpdate outside UpdateProvider');
  return v;
}

export function useUpdate(): Resource<UpdateStatus> {
  return useUpdateContext().res;
}

/** The newer release to point at, when there is one. */
export function newRelease(u: UpdateStatus | undefined): { version: string; url: string } | null {
  return u?.state === 'available' && u.latest && u.url ? { version: u.latest, url: u.url } : null;
}

/** What to show about a newer release, given the shell's side of the update. */
export type UpdateView =
  /** This install cannot update itself, or there is no shell: link to the release page. */
  | { kind: 'link'; version: string; url: string }
  /** It can: the release page and an Update button. */
  | { kind: 'update'; version: string; url: string }
  | { kind: 'downloading'; version: string; url: string; progress: number | null }
  /** Downloaded without a click: Restart to update. */
  | { kind: 'ready'; version: string; url: string }
  | { kind: 'installing'; version: string; url: string }
  | { kind: 'failed'; version: string; url: string; error: string };

export function updateView(u: UpdateStatus | undefined, s: ShellUpdate | null): UpdateView | null {
  const r = newRelease(u);
  if (!r) return null;
  if (!s?.supported) return { kind: 'link', ...r };
  const version = s.version ?? r.version;
  switch (s.state) {
    case 'downloading':
      return { kind: 'downloading', version, url: r.url, progress: s.progress };
    case 'ready':
      return { kind: 'ready', version, url: r.url };
    case 'installing':
      return { kind: 'installing', version, url: r.url };
    case 'failed':
      return { kind: 'failed', version: r.version, url: r.url, error: s.error ?? '' };
    default:
      return { kind: 'update', ...r };
  }
}

/**
 * A newer release at the top of the tray panel (`pop-new`) and of the
 * sidebar (`side-new`), where it is seen on opening: what is new or how far
 * the download is, and the one action it needs. The version opens its release
 * page. A failed download offers the release page; the settings say why.
 */
export function UpdateBanner({ className }: { className: string }) {
  const { t } = useI18n();
  const { res, shellUpdate, start } = useUpdateContext();
  const v = updateView(res.data, shellUpdate);
  if (!v) return null;
  const open = () => openExternalUrl(v.url);
  const available = t('update.available', { version: v.version });
  let label: ReactNode;
  let action: ReactNode = null;
  let progress: number | null = null;
  switch (v.kind) {
    case 'link':
    case 'failed':
      label = <span className="update-banner-label">{available}</span>;
      action = (
        <button type="button" className="btn small" data-testid="update-notice" onClick={open}>
          {t('update.releasePage')}
        </button>
      );
      break;
    case 'update':
      label = (
        <button type="button" className="update-banner-label update-banner-link" data-testid="update-notice" title={t('update.releasePage')} onClick={open}>
          {available}
        </button>
      );
      action = (
        <button type="button" className="btn small" data-testid="update-start" onClick={() => start(true)}>
          {t('update.install')}
        </button>
      );
      break;
    case 'downloading':
      progress = v.progress;
      label = (
        <span className="update-banner-label" data-testid="update-progress" role="status">
          {v.progress == null ? t('update.downloading', { version: v.version }) : t('update.downloadingPct', { version: v.version, pct: Math.floor(v.progress * 100) })}
        </span>
      );
      break;
    case 'ready':
      label = <span className="update-banner-label">{t('update.ready', { version: v.version })}</span>;
      action = (
        <button type="button" className="btn small" data-testid="update-restart" onClick={() => start(true)}>
          {t('update.restart')}
        </button>
      );
      break;
    case 'installing':
      label = (
        <span className="update-banner-label" role="status">
          {t('update.installing', { version: v.version })}
        </span>
      );
      break;
  }
  return (
    <div className={'update-banner ' + className} data-testid="update-banner">
      <span className="update-banner-text">
        <i className="update-dot" aria-hidden="true" />
        {label}
      </span>
      {progress != null && (
        <span className="meter" aria-hidden="true">
          <i style={{ width: progress * 100 + '%' }} />
        </span>
      )}
      {action}
    </div>
  );
}

/**
 * The settings' line about a newer release, in the style of their links: the
 * release page, the Update button or the download's progress, and why a
 * download failed.
 */
export function UpdateNotice({ linkClass }: { linkClass: string }) {
  const { t } = useI18n();
  const { res, shellUpdate, start } = useUpdateContext();
  const v = updateView(res.data, shellUpdate);
  if (!v) return null;
  const releaseLink = (
    <button type="button" className={linkClass} data-testid="update-notice" onClick={() => openExternalUrl(v.url)}>
      {t('update.available', { version: v.version })}
    </button>
  );
  switch (v.kind) {
    case 'link':
      return releaseLink;
    case 'update':
      return (
        <span className="update-notice">
          {releaseLink}
          {' · '}
          <button type="button" className={linkClass} data-testid="update-start" onClick={() => start(true)}>
            {t('update.install')}
          </button>
        </span>
      );
    case 'downloading':
      return (
        <span className="update-notice" data-testid="update-progress" role="status">
          {v.progress == null ? t('update.downloading', { version: v.version }) : t('update.downloadingPct', { version: v.version, pct: Math.floor(v.progress * 100) })}
        </span>
      );
    case 'ready':
      return (
        <span className="update-notice">
          {t('update.ready', { version: v.version })}
          {' · '}
          <button type="button" className={linkClass} data-testid="update-restart" onClick={() => start(true)}>
            {t('update.restart')}
          </button>
        </span>
      );
    case 'installing':
      return (
        <span className="update-notice" role="status">
          {t('update.installing', { version: v.version })}
        </span>
      );
    case 'failed':
      return (
        <span className="update-notice" data-testid="update-failed">
          {t('update.failed', { version: v.version, error: v.error })}
          {' · '}
          <button type="button" className={linkClass} onClick={() => openExternalUrl(v.url)}>
            {t('update.releasePage')}
          </button>
        </span>
      );
  }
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
