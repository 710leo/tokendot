import { useEffect, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { apiGet, apiPost } from '../../lib/api';
import type { EvalRun, EvalStatus } from '../../lib/api-types';
import { fmtUSD } from '../../lib/format';
import { EVAL_TABS, type HashState } from '../../lib/hash';
import { SessionHost } from '../sessions/SessionView';
import { ConsentDialog } from './ConsentDialog';
import { HistoryTab } from './HistoryTab';
import { failureText, Failure } from './parts';
import { ReportTab } from './ReportTab';
import { RunsTab } from './RunsTab';
import { SetsTab } from './SetsTab';

/**
 * Evals: the user's coding agent makes sets of tasks from past sessions, the
 * user reviews and runs them here, and each run gives a report. The fourth
 * sub-page compares the models on what they really did, without running
 * anything.
 */
export function EvalsPage({ state, update }: { state: HashState; update: Update }) {
  const { t } = useI18n();
  const live = useLive();
  // Working out the baseline reads the sessions of 30 days, so the status is
  // read again when a run changes its state and not on every new record.
  const status = useResource<EvalStatus>('evals-status', s => apiGet('/evals/status', undefined, s), { live: false });
  const [run, setRun] = useState<EvalRun | null>(null);
  useEffect(() => {
    if (status.data) setRun(r => status.data!.run ?? (r?.state === 'running' ? null : r));
  }, [status.data]);
  const retry = status.retry;
  useEffect(() => {
    if (!live.evalRun) return;
    setRun(live.evalRun);
    if (live.evalRun.state !== 'running') retry();
  }, [live.evalRun, retry]);

  const [consent, setConsent] = useState(false);
  const running = run?.state === 'running' ? run : null;
  // A task, a review and a blind vote take the whole page.
  const deep = !!state.task || !!state.act || (state.tab === 'sets' && !!state.set);

  return (
    <SessionHost state={state} update={update}>
      <div hidden={deep}>
        <div className="head">
          <h1 tabIndex={-1}>{t('nav.evals')}</h1>
        </div>
        <div className="tabs" role="tablist" aria-label={t('nav.evals')}>
          {EVAL_TABS.map(tab => (
            <button key={tab} type="button" role="tab" data-tab={tab} aria-selected={state.tab === tab} onClick={() => update({ tab }, { push: true })}>
              {t('evals.tab.' + tab)}
            </button>
          ))}
        </div>
      </div>
      {running && state.tab !== 'runs' && !deep && <RunStrip run={running} onOpen={() => update({ tab: 'runs' }, { push: true })} />}
      {state.tab === 'sets' && <SetsTab state={state} update={update} status={status} onConsent={() => setConsent(true)} />}
      {state.tab === 'runs' && <RunsTab update={update} running={running} />}
      {state.tab === 'report' && <ReportTab state={state} update={update} status={status} />}
      {state.tab === 'history' && <HistoryTab state={state} update={update} />}
      {consent && status.data && <ConsentDialog status={status.data} onClose={() => setConsent(false)} onDone={s => { status.set(s); setConsent(false); }} />}
    </SessionHost>
  );
}

/** The run in progress, on the sub-pages that do not show it anyway. */
function RunStrip({ run, onOpen }: { run: EvalRun; onOpen: () => void }) {
  const { t } = useI18n();
  return (
    <p className="notice" role="status" data-testid="evals-strip">
      {t('evals.run.strip', { name: run.set_name, done: run.done, total: run.cells, cost: fmtUSD(run.cost_usd) })}
      <button type="button" className="link-btn" onClick={onOpen}>{t('evals.run.see')}</button>
    </p>
  );
}

/** Progress and the ways to end the run in progress. */
export function RunProgress({ run }: { run: EvalRun }) {
  const { t } = useI18n();
  const [asked, setAsked] = useState<'' | 'pause' | 'cancel'>('');
  const [error, setError] = useState('');
  const end = (how: 'pause' | 'cancel') => {
    setAsked(how);
    setError('');
    apiPost('/evals/runs/' + encodeURIComponent(run.id) + '/' + how, {}).catch((e: unknown) => {
      setAsked('');
      setError(failureText(e, t));
    });
  };
  return (
    <div className="eval-progress" data-testid="evals-progress">
      <div className="eval-progress-line">
        <b>{t('evals.run.progress', { done: run.done, total: run.cells })}</b>
        <span className="muted">{t('evals.run.spent', { cost: fmtUSD(run.cost_usd), cap: fmtUSD(run.max_cost_usd) })}</span>
        {run.failed > 0 && <span className="muted">{t('evals.run.failed', { n: run.failed })}</span>}
        <span className="row-actions">
          <button type="button" className="btn" disabled={!!asked} onClick={() => end('pause')} title={t('evals.run.pauseHelp')}>
            {asked === 'pause' ? t('evals.run.pausing') : t('evals.run.pause')}
          </button>
          <button type="button" className="btn" disabled={asked === 'cancel'} onClick={() => end('cancel')} data-testid="evals-cancel">
            {asked === 'cancel' ? t('evals.run.cancelling') : t('evals.run.cancel')}
          </button>
        </span>
      </div>
      <div className="meter" role="progressbar" aria-valuemin={0} aria-valuemax={run.cells} aria-valuenow={run.done} aria-label={t('evals.run.progress', { done: run.done, total: run.cells })}>
        <i style={{ width: (run.cells ? (run.done / run.cells) * 100 : 0) + '%' }} />
      </div>
      <Failure>{error}</Failure>
    </div>
  );
}
