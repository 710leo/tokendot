import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { apiGet } from '../lib/api';
import type { UpdateNotes } from '../lib/api-types';
import { HTML_LANG } from '../lib/format';
import { useI18n } from './i18n';
import { openExternalUrl, shell, type ShellUpdate } from './shellBridge';
import { downloadLabel, localizedHighlights, releasePage, reviewAction, type UpdateView } from './updateView';

interface Props {
  current: string;
  view: UpdateView;
  status: ShellUpdate | null;
  onClose: () => void;
}

/** A tray request can arrive while the main window is showing a share preview. */
export function UpdateDialog(props: Props) {
  const [waiting, setWaiting] = useState(() => !!document.querySelector('dialog[open]'));
  useEffect(() => {
    if (!waiting) return;
    const check = () => {
      if (!document.querySelector('dialog[open]')) setWaiting(false);
    };
    const observer = new MutationObserver(check);
    observer.observe(document.body, { subtree: true, childList: true, attributeFilter: ['open'] });
    check();
    return () => observer.disconnect();
  }, [waiting]);
  return waiting ? null : <Review {...props} />;
}

function Review({ current, view, status, onClose }: Props) {
  const { t, lang } = useI18n();
  const [version] = useState(view.version);
  const [notes, setNotes] = useState<UpdateNotes>();
  const [attempt, setAttempt] = useState(0);
  const [rejected, setRejected] = useState(false);
  const [pending, setPending] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const titleId = useId();
  const fromShell = status?.version === version && status.highlights != null;
  const fetchNotes = !fromShell && view.version === version && (view.kind === 'update' || view.kind === 'link' || (view.kind === 'failed' && status?.stage !== 'changed'));

  useLayoutEffect(() => {
    const d = dialog.current!;
    const previous = document.activeElement;
    if (!d.open) d.showModal();
    title.current?.focus();
    return () => {
      d.close();
      if (previous instanceof HTMLElement && previous !== document.body && previous.isConnected) previous.focus();
      else document.querySelector<HTMLElement>('.side-new .btn')?.focus();
    };
  }, []);

  useEffect(() => {
    if (!fetchNotes) return;
    const ac = new AbortController();
    apiGet<UpdateNotes>('/update/notes', { version }, ac.signal).then(
      data => { if (!ac.signal.aborted) setNotes(data); },
      () => { if (!ac.signal.aborted) setNotes({ version, state: 'unavailable' }); },
    );
    return () => ac.abort();
  }, [version, attempt, fetchNotes]);

  const action = rejected || status?.stage === 'changed' ? 'changed' : reviewAction(view, version, fetchNotes ? notes : undefined);
  const changed = action === 'changed';
  const highlights = localizedHighlights(fromShell ? status.highlights : notes?.highlights, lang);
  const loading = fetchNotes ? !notes : view.kind === 'downloading' && !fromShell;
  const external = action === 'external';
  const open = () => openExternalUrl(releasePage(version));
  const submit = async () => {
    if (pending || (action !== 'install' && action !== 'restart')) return;
    setPending(true);
    try {
      const sh = shell();
      if (!sh?.startUpdate) throw new Error('missing shell');
      await sh.startUpdate(action, version);
      onClose();
    } catch {
      setRejected(true);
      setPending(false);
    }
  };

  return (
    <dialog ref={dialog} className="update-dialog" aria-labelledby={titleId} data-testid="update-dialog"
      onCancel={e => { e.preventDefault(); onClose(); }} onClick={e => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="update-body">
        <div className="update-heading">
          <div>
            <h2 ref={title} id={titleId} tabIndex={-1}>TokenDot {version}</h2>
            <div className="update-current">{t('settings.general.running', { version: current })}</div>
          </div>
          <button type="button" className="btn update-close" aria-label={t('action.close')} onClick={onClose}>×</button>
        </div>
        <section className="update-notes" aria-live="polite">
          <h3>{t('update.changes')}{!changed && highlights && highlights.language !== lang && ' · ' + t('lang.' + highlights.language)}</h3>
          {changed ? <p>{t('update.changed')}</p> : loading ? <p>{t('update.loading')}</p> : highlights ? (
            <ul lang={HTML_LANG[highlights.language]}>
              {highlights.items.map((item, i) => <li key={i}>{item}</li>)}
            </ul>
          ) : notes?.state === 'unavailable' ? (
            <p>{t('update.unavailable')}<button className="link-btn" type="button" onClick={() => { setNotes(undefined); setAttempt(a => a + 1); }}>{t('action.retry')}</button></p>
          ) : <p>{t('update.missing')}</p>}
          {!external && <button className="link-btn update-log" type="button" onClick={open}>{t('update.log')} ↗</button>}
        </section>
        {!changed && (
          <div role="status" className="update-hint">
            {view.kind === 'update' && t('update.willRestart')}
            {view.kind === 'downloading' && <>{downloadLabel(view, t)} {t(status?.manual ? 'update.willRestart' : 'update.background')}</>}
            {view.kind === 'ready' && t('update.onQuit')}
            {view.kind === 'installing' && t('update.installing', { version })}
            {view.kind === 'link' && t('update.manual')}
            {view.kind === 'failed' && t(status?.stage === 'install' ? 'update.installFailed' : 'update.failed', { version, error: view.error })}
          </div>
        )}
        <div className="update-actions">
          <button type="button" className="btn" data-testid="update-dismiss" onClick={onClose}>
            {t(action === 'restart' ? 'update.quitLater' : action === 'install' || action === 'loading' ? 'update.later' : 'action.close')}
          </button>
          {external && <button className="btn primary" type="button" onClick={open}>{t('update.releasePage')} ↗</button>}
          {(action === 'install' || action === 'loading' || action === 'restart') && (
            <button className="btn primary" type="button" data-testid={action === 'restart' ? 'update-restart' : 'update-start'}
              disabled={pending || loading} onClick={submit}>{t(action === 'restart' ? 'update.restart' : 'update.install')}</button>
          )}
        </div>
      </div>
    </dialog>
  );
}
