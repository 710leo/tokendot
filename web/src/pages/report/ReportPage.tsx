import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { LinesSkeleton, TableSkeleton } from '../../components/Skeleton';
import { ApiFailure, apiGet, apiPost } from '../../lib/api';
import type { InsightRun, InsightStatus, Report, ReportMeta } from '../../lib/api-types';
import { fmtDay } from '../../lib/format';
import type { HashState } from '../../lib/hash';
import { timeZone } from '../../lib/time';
import { SessionDrawer } from '../sessions/SessionDrawer';
import { useDrawerReturn } from '../sessions/useDrawerReturn';
import { Generate } from './Generate';
import { ReportView } from './ReportView';

/** How often the run status is polled while a run is going, in case events are lost. */
const POLL_MS = 5000;

export function ReportPage({ state, update }: { state: HashState; update: Update }) {
  const { t, lang } = useI18n();
  const live = useLive();
  const tz = timeZone();
  const id = state.report || 'latest';

  const status = useResource<InsightStatus>('insight-status', s => apiGet('/insight/status', { tz }, s));
  const list = useResource<ReportMeta[]>('reports', s => apiGet('/reports', undefined, s));
  // 404 on "latest" means no report has been written yet, which is a state, not an error.
  const report = useResource<Report | null>('report:' + id, s =>
    apiGet<Report>('/reports/' + encodeURIComponent(id), undefined, s).catch((e: unknown) => {
      if (e instanceof ApiFailure && e.status === 404 && id === 'latest') return null;
      throw e;
    }),
  );

  // The run as last heard from any source: the start response, an event, or a poll.
  const [run, setRun] = useState<InsightRun | null>(null);
  const [starting, setStarting] = useState(false);
  const [startError, setStartError] = useState<string | null>(null);
  useEffect(() => {
    if (status.data?.run) setRun(status.data.run);
  }, [status.data]);
  useEffect(() => {
    if (live.insightRun) setRun(live.insightRun);
  }, [live.insightRun]);

  const running = run?.state === 'running';
  const retryStatus = status.retry;
  useEffect(() => {
    if (!running) return;
    const timer = setInterval(retryStatus, POLL_MS);
    return () => clearInterval(timer);
  }, [running, retryStatus]);

  // When a run ends: show its report, or say why there is none.
  const lastState = useRef<string | null>(null);
  useEffect(() => {
    const prev = lastState.current;
    lastState.current = run ? run.id + ':' + run.state : null;
    if (!run || prev === lastState.current || run.state === 'running') return;
    if (prev == null || !prev.startsWith(run.id + ':running')) return;
    status.retry();
    if (run.state === 'done') {
      list.retry();
      if (state.report) update({ report: '' });
      else report.retry();
    }
  }, [run, status, list, report, state.report, update]);

  const start = () => {
    setStarting(true);
    setStartError(null);
    apiPost<InsightRun>('/reports', { tz, language: lang }).then(
      r => {
        setStarting(false);
        setRun(r);
        lastState.current = r.id + ':running';
      },
      (e: unknown) => {
        setStarting(false);
        // Known refusals in the interface's language; anything else as the server said it.
        const known = e instanceof ApiFailure && ['not_enabled', 'busy', 'no_cli'].includes(e.code);
        setStartError(known ? t('report.refused.' + (e as ApiFailure).code) : t('report.startFailed', { reason: e instanceof ApiFailure ? e.message : String(e) }));
      },
    );
  };
  const cancel = () => {
    apiPost<InsightStatus>('/insight/cancel', {}, { tz }).then(s => {
      status.set(s);
      if (s.run) setRun(s.run);
    }, () => status.retry());
  };

  const runError = run?.state === 'failed' ? t('report.runFailed', { reason: run.error || '–' }) : run?.state === 'cancelled' ? t('report.runCancelled') : null;
  const openSession = useDrawerReturn(state.session, update, sid => document.querySelector<HTMLElement>(`[data-mark-session="${CSS.escape(sid)}"]`));
  const reports = list.data ?? [];

  return (
    <>
      <div className="head">
        <h1 tabIndex={-1}>{t('report.title')}</h1>
        <div className="tools">
          {reports.length > 1 && (
            <label className="field">
              {t('report.period')}
              <select data-testid="report-period" value={state.report} onChange={e => update({ report: e.target.value })}>
                {reports.map((r, i) => (
                  <option key={r.id} value={i === 0 ? '' : r.id}>
                    {t('report.periodOption', { from: fmtDay(r.from, lang), to: fmtDay(r.to - 1, lang) })}
                  </option>
                ))}
              </select>
            </label>
          )}
          <Generate
            status={status.data}
            statusError={status.error ? status.error.message : null}
            onRetryStatus={status.retry}
            run={run}
            starting={starting}
            error={startError ?? runError}
            onStart={start}
            onCancel={cancel}
            onSettings={() => update({ page: 'settings', session: '', report: '' }, { push: true })}
          />
        </div>
      </div>
      <Block res={report} what={t('block.report')} skeleton={<><LinesSkeleton lines={4} /><TableSkeleton rows={8} cols={4} /></>} minHeight={240}>
        {r =>
          r ? (
            <ReportView r={r} onOpenSession={openSession} />
          ) : (
            <div className="report-empty" data-testid="report-empty">
              <p>{t('report.empty.what')}</p>
              {status.data && !status.data.enabled ? (
                <p>
                  {t('report.empty.off')}{' '}
                  <a
                    href="#/settings"
                    onClick={e => {
                      e.preventDefault();
                      update({ page: 'settings', session: '', report: '' }, { push: true });
                    }}
                  >
                    {t('report.toSettings')}
                  </a>
                </p>
              ) : (
                <p>{t('report.empty.on')}</p>
              )}
            </div>
          )
        }
      </Block>
      {state.session && <SessionDrawer id={state.session} onClose={() => update({ session: '' })} />}
    </>
  );
}
