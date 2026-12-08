import { useEffect, useState } from 'react';
import type { HashState, Page } from '../lib/hash';
import { fmtFullDateTime, fmtInt, fmtTime } from '../lib/format';
import { SessionsPage } from '../pages/sessions/SessionsPage';
import { StatusPage } from '../pages/status/StatusPage';
import { UsagePage } from '../pages/usage/UsagePage';
import { FindingsPage } from '../pages/findings/FindingsPage';
import { ReportPage } from '../pages/report/ReportPage';
import { SettingsPage } from '../pages/settings/SettingsPage';
import { newCount } from '../lib/findings';
import { FindingsProvider, useFindings } from './findings';
import { useI18n } from './i18n';
import { useLive } from './live';
import type { Update } from './route';
import { openExternalUrl } from './shellBridge';
import { newRelease, useUpdate } from './update';

/** After this long without a new record the footer says the data may be behind. */
const STALE_MS = 10 * 60_000;

export function Shell({ state, update }: { state: HashState; update: Update }) {
  const { t } = useI18n();
  const go = (page: Page) => update({ page, day: '', slot: '', session: '', report: '' }, { push: true });
  const page: Page = state.page === 'popover' ? 'usage' : state.page;

  useEffect(() => {
    document.title = t('nav.' + page) + ' · TokenDot';
  }, [page, t]);

  return (
    <FindingsProvider>
      <div className="app">
        <aside className="side">
          <div className="brand">
            <i className="brand-dot" aria-hidden="true" />
            TokenDot
          </div>
          <nav className="nav" aria-label={t('nav.label')}>
            {(['usage', 'sessions', 'findings', 'report'] as const).map(p => (
              <button key={p} type="button" data-page={p} aria-current={page === p ? 'page' : undefined} onClick={() => go(p)}>
                {t('nav.' + p)}
                {p === 'findings' && <NewCount />}
              </button>
            ))}
          </nav>
          <SideFoot page={page} go={go} />
        </aside>
        <main className="main" id="main">
          {page === 'usage' && <UsagePage state={state} update={update} />}
          {page === 'sessions' && <SessionsPage state={state} update={update} />}
          {page === 'findings' && <FindingsPage state={state} update={update} />}
          {page === 'report' && <ReportPage state={state} update={update} />}
          {page === 'settings' && <SettingsPage update={update} />}
          {page === 'status' && <StatusPage />}
        </main>
      </div>
    </FindingsProvider>
  );
}

/** The count of findings waiting for a decision; nothing when there are none. */
function NewCount() {
  const n = newCount(useFindings().data);
  return n > 0 ? <span className="count" data-testid="findings-count">{n}</span> : null;
}

function SideFoot({ page, go }: { page: Page; go: (p: Page) => void }) {
  const { t, lang } = useI18n();
  const { status } = useLive();
  const ig = status?.ingest;
  const release = newRelease(useUpdate().data);
  // Re-render once a minute so "stale" appears without new events.
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 60_000);
    return () => clearInterval(id);
  }, []);

  return (
    <div className="side-foot">
      {/* Linux has no tray panel, so the window says it too, where the app's own state is. */}
      {release && (
        <button type="button" className="link-btn side-update" data-testid="update-notice" onClick={() => openExternalUrl(release.url)}>
          {t('update.available', { version: release.version })}
        </button>
      )}
      {ig?.state === 'backfill' ? (
        <div className="sync" data-testid="backfill">
          <div>{t('side.backfill')}</div>
          <div className="meter" role="progressbar" aria-valuemin={0} aria-valuemax={ig.files_total} aria-valuenow={ig.files_done} aria-label={t('side.backfill')}>
            <i style={{ width: (ig.files_total ? (ig.files_done / ig.files_total) * 100 : 0) + '%' }} />
          </div>
          <div className="num">{t('side.files', { done: fmtInt(ig.files_done), total: fmtInt(ig.files_total) })}</div>
        </div>
      ) : ig && ig.last_sync_at > 0 ? (
        <div className="sync" data-testid="synced">
          <div title={fmtFullDateTime(ig.last_sync_at, lang)}>{t('side.synced', { time: fmtTime(ig.last_sync_at) })}</div>
          {now - ig.last_sync_at > STALE_MS && <div className="stale-note">{t('side.stale')}</div>}
        </div>
      ) : null}
      <div className="nav">
        <button type="button" data-page="status" aria-current={page === 'status' ? 'page' : undefined} onClick={() => go('status')}>
          {t('nav.status')}
          {ig && ig.file_errors > 0 && <span className="count">{t('side.fileErrors', { n: ig.file_errors })}</span>}
        </button>
        <button type="button" data-page="settings" aria-current={page === 'settings' ? 'page' : undefined} onClick={() => go('settings')}>
          {t('nav.settings')}
        </button>
      </div>
    </div>
  );
}
