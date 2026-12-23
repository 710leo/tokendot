import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Dialog } from '../../components/Dialog';
import { TableSkeleton } from '../../components/Skeleton';
import { apiGet, apiPost } from '../../lib/api';
import type { EvalRun } from '../../lib/api-types';
import { canContinue, continueCap } from '../../lib/evals';
import { fmtDayTime, fmtSpan, fmtUSD, type Translate } from '../../lib/format';
import { RunProgress } from './EvalsPage';
import { Contestant, failureText, Failure, opens } from './parts';

export function RunsTab({ update, running }: { update: Update; running: EvalRun | null }) {
  const { t, lang } = useI18n();
  const runs = useResource<EvalRun[]>('evals-runs', s => apiGet('/evals/runs', undefined, s), { live: false });
  const retry = runs.retry;
  const id = running?.id;
  const listed = useRef(id);
  // A run that started or ended changes the list; its progress does not.
  useEffect(() => {
    if (listed.current !== id) retry();
    listed.current = id;
  }, [id, retry]);
  const [more, setMore] = useState<EvalRun | null>(null);
  const past = (runs.data ?? []).filter(r => r.id !== id);
  return (
    <>
      {running && (
        <section className="session-section" data-testid="evals-running">
          <h2>{t('evals.runs.now')}</h2>
          <p className="session-meta">
            <span>{running.set_name} v{running.set_version}</span>
            {running.contestants.map((c, i) => <Contestant key={i} c={c} all={running.contestants} />)}
          </p>
          <RunProgress run={running} />
          <p className="foot-note">
            {t('evals.runs.background')}{' '}
            <button type="button" className="link-btn" onClick={() => update({ tab: 'report', run: running.id }, { push: true })}>{t('evals.runs.soFar')}</button>
          </p>
        </section>
      )}
      <Block res={runs} what={t('block.evalRuns')} skeleton={<TableSkeleton rows={4} cols={6} />} minHeight={160}>
        {() =>
          past.length === 0 ? (
            !running && <p className="empty">{t('evals.runs.empty')}</p>
          ) : (
            <section className="session-section">
              {running && <h2>{t('evals.runs.past')}</h2>}
              <div className="table-wrap">
                <table className="eval-runs" data-testid="evals-runs">
                  <thead>
                    <tr>
                      <th>{t('evals.col.started')}</th>
                      <th className="text">{t('evals.col.set')}</th>
                      <th className="text">{t('evals.col.who')}</th>
                      <th className="text">{t('evals.col.state')}</th>
                      <th>{t('evals.col.time')}</th>
                      <th>{t('evals.col.cost')}</th>
                      <th aria-label={t('evals.runs.continue')} />
                    </tr>
                  </thead>
                  <tbody>
                    {past.map(r => (
                      <tr key={r.id} data-run={r.id} {...opens(() => update({ tab: 'report', run: r.id }, { push: true }))}>
                        <td>{fmtDayTime(r.started_at, lang)}</td>
                        <td className="text"><span className="truncate">{r.set_name}</span> <span className="muted">v{r.set_version}</span></td>
                        <td className="text"><span className="eval-names">{r.contestants.map((c, i) => <Contestant key={i} c={c} all={r.contestants} />)}</span></td>
                        <td className="text">{stateText(r, t)}</td>
                        <td>{r.finished_at ? fmtSpan(r.finished_at - r.started_at, t) : '–'}</td>
                        <td>{fmtUSD(r.cost_usd)}</td>
                        <td>
                          {canContinue(r) && (
                            <button type="button" className="btn" disabled={!!running} onClick={e => { e.stopPropagation(); setMore(r); }}>{t('evals.runs.continue')}</button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </section>
          )
        }
      </Block>
      {more && <ContinueDialog run={more} onClose={() => setMore(null)} />}
    </>
  );
}

/** "Finished, 2 failed" or "Stopped: the cost cap was reached". */
export function stateText(r: EvalRun, t: Translate): string {
  const s = r.stop_reason ? t('evals.stop.' + r.stop_reason) : t('evals.state.' + r.state);
  return r.failed > 0 ? s + ' · ' + t('evals.run.failed', { n: r.failed }) : s;
}

/** Runs what failed or never started, in the same run and under a new cap. */
export function ContinueDialog({ run, onClose }: { run: EvalRun; onClose: () => void }) {
  const { t } = useI18n();
  const [cap, setCap] = useState(String(continueCap(run)));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const go = () => {
    setBusy(true);
    setError('');
    // The run's own event brings its progress to the page.
    apiPost('/evals/runs/' + encodeURIComponent(run.id) + '/continue', { max_cost_usd: Number(cap) }).then(onClose, (e: unknown) => {
      setBusy(false);
      setError(failureText(e, t));
    });
  };
  return (
    <Dialog
      title={t('evals.runs.continue')}
      onClose={onClose}
      actions={
        <>
          <button type="button" className="btn" onClick={onClose}>{t('action.cancel')}</button>
          <button type="button" className="btn primary" disabled={busy || !(Number(cap) > run.cost_usd)} onClick={go} data-testid="evals-continue">{t('evals.start.go')}</button>
        </>
      }
    >
      <p>{t('evals.runs.continueBody', { n: run.cells - run.done + run.failed })}</p>
      <dl className="facts eval-estimate">
        <dt>{t('evals.runs.soFarCost')}</dt>
        <dd>{fmtUSD(run.cost_usd)}</dd>
        <dt><label htmlFor="evals-new-cap">{t('evals.start.cap')}</label></dt>
        <dd>$ <input id="evals-new-cap" type="number" min={1} step={1} value={cap} onChange={e => setCap(e.target.value)} /></dd>
      </dl>
      <Failure>{error}</Failure>
    </Dialog>
  );
}
