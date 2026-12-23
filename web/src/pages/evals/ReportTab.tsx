import { useEffect, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import type { Update } from '../../app/route';
import { useResource, type Resource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Segmented, Select } from '../../components/controls';
import { LinesSkeleton, TableSkeleton } from '../../components/Skeleton';
import { apiGet } from '../../lib/api';
import type { EvalCell, EvalComparison, EvalContestant, EvalPair, EvalResultRow, EvalResults, EvalRun, EvalStatus, EvalTierResult } from '../../lib/api-types';
import { canContinue, disputed, matches, ROW_FILTERS, type RowFilter } from '../../lib/evals';
import { DASH, fmtDayTime, fmtSpan, fmtUSD, type Translate } from '../../lib/format';
import type { HashState } from '../../lib/hash';
import { BlindReview } from './BlindReview';
import { Contestant, opens, Under } from './parts';
import { ContinueDialog, stateText } from './RunsTab';
import { TaskReport } from './TaskReport';

export function ReportTab({ state, update, status }: { state: HashState; update: Update; status: Resource<EvalStatus> }) {
  const { t, lang } = useI18n();
  const live = useLive();
  const runs = useResource<EvalRun[]>('evals-runs', s => apiGet('/evals/runs', undefined, s), { live: false });
  const id = state.run || runs.data?.[0]?.id || '';
  const res = useResource<EvalResults>(id ? 'evals-results:' + id : null, s => apiGet('/evals/runs/' + encodeURIComponent(id), undefined, s), { live: false });
  // The run on this page may still be going on: each finished cell adds to it.
  const moved = live.evalRun?.id === id ? live.evalRun.state + live.evalRun.done : '';
  const retry = res.retry;
  useEffect(() => {
    if (moved) retry();
  }, [moved, retry]);

  if (runs.data?.length === 0) return <p className="empty">{t('evals.runs.empty')}</p>;
  if (state.act === 'blind' && res.data) return <BlindReview run={res.data.run} update={update} onVoted={retry} />;
  return (
    <>
      <Under task={state.task}>
        {runs.data && (
          <div className="eval-pick">
            <Select
              label={t('evals.report.which')}
              testId="evals-which"
              value={id}
              onChange={run => update({ run })}
              options={runs.data.map(r => ({ value: r.id, label: `${fmtDayTime(r.started_at, lang)} · ${r.set_name} v${r.set_version} · ${r.contestants.map(c => c.model).join(' / ')}` }))}
            />
          </div>
        )}
        <Block res={res} what={t('block.evalReport')} skeleton={<><LinesSkeleton lines={2} /><TableSkeleton rows={3} cols={5} /><TableSkeleton rows={8} cols={5} /></>} minHeight={300}>
          {d => <Report key={d.run.id} d={d} update={update} busy={!!status.data?.run} />}
        </Block>
      </Under>
      {state.task && id && <TaskReport key={state.task} run={id} state={state} update={update} moved={moved} />}
    </>
  );
}

function Report({ d, update, busy }: { d: EvalResults; update: Update; busy: boolean }) {
  const { t } = useI18n();
  const [filter, setFilter] = useState<RowFilter>('all');
  const [more, setMore] = useState(false);
  const { run, rows } = d;
  const count = (f: RowFilter) => rows.filter(r => matches(r, f)).length;
  // A filter that matches nothing is only noise.
  const filters = ROW_FILTERS.filter(f => f === 'all' || f === filter || count(f) > 0);
  const voted = rows.reduce((n, r) => n + r.pairs.filter(p => p.human).length, 0);
  const shown = rows.filter(r => matches(r, filter));
  return (
    <div data-testid="evals-report">
      <p className="session-meta">
        {run.contestants.map((c, i) => (
          <span key={i} className="ident">
            <span className="muted">{t(i === 0 ? 'evals.baseline' : 'evals.candidate')}</span> <Contestant c={c} all={run.contestants} />
          </span>
        ))}
        <span>{t('evals.report.tasks', { n: run.tasks })}</span>
        <span>{fmtUSD(run.cost_usd)}</span>
        {run.finished_at > 0 && <span>{fmtSpan(run.finished_at - run.started_at, t)}</span>}
        {run.judge && <span>{t('evals.report.judgedBy', { model: run.judge })}</span>}
      </p>
      {run.state !== 'done' && (
        <p className="notice" data-testid="evals-partial">
          <i className="dot" aria-hidden="true" />
          {run.state === 'running' ? t('evals.report.running', { done: run.done, total: run.cells }) : t('evals.report.partial', { why: stateText(run, t), done: run.done, total: run.cells })}
          {canContinue(run) && <button type="button" className="btn" disabled={busy} onClick={() => setMore(true)}>{t('evals.runs.continue')}</button>}
        </p>
      )}
      {d.comparisons.map(c => <Comparison key={c.candidate} c={c} who={run.contestants} />)}
      <ul className="eval-notes">
        {run.unreviewed > 0 && <li><i className="dot" aria-hidden="true" />{t('evals.report.unreviewed', { n: run.unreviewed })}</li>}
        {voted === 0 && <li><i className="dot" aria-hidden="true" />{t('evals.report.unconfirmed')}</li>}
        {!run.judge && <li>{t('evals.report.noJudge')}</li>}
        {d.comparisons.some(c => c.judge_doubtful) && <li><i className="dot" aria-hidden="true" />{t('evals.report.doubtful')}</li>}
      </ul>
      {d.blind_left > 0 && (
        <p className="section-actions">
          <button type="button" className={voted ? 'btn' : 'btn primary'} onClick={() => update({ act: 'blind', run: run.id }, { push: true })} data-testid="evals-blind">{t('evals.blind.start', { n: d.blind_left })}</button>
          <span className="help">{t('evals.blind.why')}</span>
        </p>
      )}
      <section className="session-section">
        <div className="head">
          <h2>{t('evals.report.byTask')}</h2>
          <Segmented label={t('evals.report.filter')} value={filter} onChange={setFilter} options={filters.map(f => ({ value: f, label: `${t('evals.filter.' + f)} ${count(f)}` }))} />
        </div>
        <Matrix rows={shown} who={run.contestants} onOpen={task => update({ run: run.id, task }, { push: true })} />
        <p className="foot-note">{t('evals.report.matrixNote')}</p>
      </section>
      <details className="eval-more">
        <summary>{t('evals.report.rules')}</summary>
        <ul className="eval-list">
          <li>{t('evals.rule.quality')}</li>
          <li>{t('evals.rule.verdict')}</li>
          <li>{t('evals.rule.speed')}</li>
          <li>{t('evals.rule.failed')}</li>
        </ul>
      </details>
      {more && <ContinueDialog run={run} onClose={() => setMore(false)} />}
    </div>
  );
}

/** One candidate against the baseline, a row per tier: the verdict first, then the numbers behind it. */
function Comparison({ c, who }: { c: EvalComparison; who: EvalContestant[] }) {
  const { t } = useI18n();
  return (
    <section className="session-section" data-testid={'evals-verdicts-' + c.candidate}>
      <h2 className="eval-versus">
        <Contestant c={who[c.candidate]!} all={who} /> <span className="muted">{t('evals.report.versus')}</span> <Contestant c={who[0]!} all={who} />
      </h2>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('evals.col.tier')}</th>
              <th className="text">{t('evals.col.verdict')}</th>
              <th className="text">{t('evals.col.quality')}</th>
              <th className="text">{t('evals.col.taskTime')}</th>
              <th className="text">{t('evals.col.taskCost')}</th>
            </tr>
          </thead>
          <tbody>
            {c.tiers.map(x => (
              <tr key={x.tier} data-tier={x.tier}>
                <td className="name">{t('evals.tier.' + x.tier)} <span className="muted">{t('evals.report.tasks', { n: x.tasks })}</span></td>
                <td className="text"><Verdict r={x} /></td>
                <td className="text">{qualityText(x, t)}</td>
                <td className="text">{x.compared ? <Change from={fmtSpan(x.ms_baseline, t)} to={fmtSpan(x.ms_candidate, t)} /> : DASH}</td>
                <td className="text">{x.cost_known ? <Change from={fmtUSD(x.cost_baseline)} to={fmtUSD(x.cost_candidate)} /> : DASH}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {c.voted > 0 && <p className="foot-note">{t('evals.report.agreed', { n: c.agreed, total: c.voted })}</p>}
    </section>
  );
}

/** Only what needs a look has a dot, as in the model analysis. */
function Verdict({ r }: { r: EvalTierResult }) {
  const { t } = useI18n();
  const text = t('evals.verdict.' + r.verdict);
  if (r.verdict === 'few') return <span className="muted">{text}</span>;
  if (r.verdict === 'worse' || r.verdict === 'tradeoff') return <b className={r.verdict === 'worse' ? 'flag bad' : 'flag'}><i className="dot" aria-hidden="true" />{text}</b>;
  return <b>{text}</b>;
}

function Change({ from, to }: { from: string; to: string }) {
  return <><span className="muted">{from}</span> → {to}</>;
}

function qualityText(x: EvalTierResult, t: Translate): string {
  if (x.compared === 0) return DASH;
  const parts = [];
  if (x.with_tests > 0) parts.push(t('evals.report.passed', { base: x.pass_baseline, cand: x.pass_candidate, total: x.with_tests }));
  parts.push(x.wins + x.ties + x.losses > 0 ? t('evals.report.record', { wins: x.wins, ties: x.ties, losses: x.losses }) : t('evals.report.undecided'));
  return parts.join(' · ');
}

function Matrix({ rows, who, onOpen }: { rows: EvalResultRow[]; who: EvalContestant[]; onOpen: (task: string) => void }) {
  const { t } = useI18n();
  return (
    <div className="table-wrap">
      <table className="eval-matrix" data-testid="evals-matrix">
        <thead>
          <tr>
            <th>{t('evals.col.task')}</th>
            <th className="text">{t('evals.col.tier')}</th>
            {who.map((c, i) => <th key={i} className="text"><Contestant c={c} all={who} /></th>)}
          </tr>
        </thead>
        <tbody>
          {rows.map(r => (
            <tr key={r.task_id} data-task={r.task_id} {...opens(() => onOpen(r.task_id))}>
              <td className="name">
                <span className="truncate">{r.title}</span>
                {(r.flag || !r.approved) && (
                  <small className="muted">{[r.flag && t('evals.flag.' + r.flag), !r.approved && t('evals.flag.unreviewed')].filter(Boolean).join(' · ')}</small>
                )}
              </td>
              <td className="text">{t('evals.tier.' + r.tier)}</td>
              {r.cells.map(c => (
                <td key={c.contestant} className="text">
                  <CellResult c={c} />
                  {c.contestant > 0 && <Outcome r={r} p={r.pairs[c.contestant - 1]} />}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const MARKS = { pass: '●', fail: '○', none: '–' };

/** What came out of one attempt; `brief` where the time and cost have columns of their own. */
export function CellResult({ c, brief }: { c: EvalCell; brief?: boolean }) {
  const { t } = useI18n();
  if (c.state === 'pending' || c.state === 'running') return <span className="muted">{t('evals.cell.' + c.state)}</span>;
  if (c.state === 'failed') return <span className="flag"><i className="dot" aria-hidden="true" />{t('evals.fail.' + (c.fail || 'cli'))}</span>;
  const tests = c.tests || 'none';
  return (
    <span className="eval-cell">
      <span aria-hidden="true">{MARKS[tests]}</span> {t('evals.tests.' + tests)}
      {!brief && <span className="muted">{fmtSpan(c.duration_ms, t)} · {fmtUSD(c.cost_usd)}</span>}
    </span>
  );
}

/** Who did better and who says so; a dot when the tests, the user and the judging model disagree. */
export function Outcome({ r, p }: { r: EvalResultRow; p: EvalPair | undefined }) {
  const { t } = useI18n();
  if (!p?.overall) return null;
  const text = t('evals.outcome', { who: t('evals.winner.' + p.overall), by: t('evals.by.' + p.by) });
  return <small className={disputed(r, p) ? 'flag' : undefined}>{disputed(r, p) && <i className="dot" aria-hidden="true" title={t('evals.filter.dispute')} />}{text}</small>;
}

