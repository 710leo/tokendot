import { useEffect, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { goUp, type Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Segmented } from '../../components/controls';
import { LinesSkeleton } from '../../components/Skeleton';
import { apiGet } from '../../lib/api';
import type { EvalTaskResult } from '../../lib/api-types';
import { contestantName } from '../../lib/evals';
import { DASH, fmtInt, fmtLatency, fmtSpan, fmtTok, fmtUSD } from '../../lib/format';
import type { HashState } from '../../lib/hash';
import { Diff } from './Diff';
import { Back, Contestant } from './parts';
import { CellResult, Outcome } from './ReportTab';

/** One task of a run: what was asked, what each contestant changed, and how the outcome came about. */
export function TaskReport({ run, state, update, moved }: { run: string; state: HashState; update: Update; moved: string }) {
  const { t } = useI18n();
  const res = useResource<EvalTaskResult>('evals-answer:' + run + ':' + state.task, s => apiGet('/evals/runs/' + encodeURIComponent(run) + '/tasks/' + encodeURIComponent(state.task), undefined, s), { live: false });
  const retry = res.retry;
  useEffect(() => {
    if (moved) retry();
  }, [moved, retry]);
  const back = () => goUp(update, { task: '' });
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // The session page above this one has its own Esc.
      if (e.key === 'Escape' && !e.defaultPrevented && !state.session) back();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  });
  return (
    <div className="eval-task" data-testid="evals-answer">
      <Back label={t('evals.tab.report')} onClick={back} />
      <Block res={res} what={t('block.evalTask')} skeleton={<LinesSkeleton lines={8} />} minHeight={300}>
        {d => <Body d={d} onSession={() => update({ session: d.row.session_id }, { push: true })} />}
      </Block>
    </div>
  );
}

function Body({ d, onSession }: { d: EvalTaskResult; onSession: () => void }) {
  const { t } = useI18n();
  const { row, run } = d;
  const who = run.contestants;
  const outputs = d.answers.map((a, i) => ({ i, text: a.tests || a.error })).filter(x => x.text);
  return (
    <>
      <div className="session-head">
        <h1 tabIndex={-1}>{row.title}</h1>
        <p className="session-meta">
          <span className="tag">{t('evals.tier.' + row.tier)}</span>
          <span>{run.set_name} v{run.set_version}</span>
          <span>{t(d.start.exact ? 'evals.task.startExact' : 'evals.task.startGuess', { commit: d.start.commit.slice(0, 7) })}</span>
          <button type="button" className="link-btn" onClick={onSession}>{t('evals.task.session')}</button>
        </p>
      </div>
      {row.flag && <p className="notice"><i className="dot" aria-hidden="true" />{t('evals.flag.' + row.flag + 'Help')}</p>}

      <section className="session-section">
        <h2>{t('evals.answer.results')}</h2>
        <div className="table-wrap">
          <table className="compact">
            <thead>
              <tr>
                <th>{t('evals.col.who')}</th>
                <th className="text">{t('evals.col.result')}</th>
                <th>{t('evals.col.time')}</th>
                <th>{t('evals.col.ttft')}</th>
                <th>{t('evals.col.toolCalls')}</th>
                <th>{t('evals.col.tokens')}</th>
                <th>{t('evals.col.cost')}</th>
                <th>{t('evals.col.lines')}</th>
              </tr>
            </thead>
            <tbody>
              {row.cells.map(c => {
                const ran = c.state === 'done' || c.state === 'failed';
                return (
                  <tr key={c.contestant}>
                    <td className="name"><Contestant c={who[c.contestant]!} all={who} /></td>
                    <td className="text eval-result"><CellResult c={c} brief />{c.contestant > 0 && <Outcome r={row} p={row.pairs[c.contestant - 1]} />}</td>
                    <td>{ran ? fmtSpan(c.duration_ms, t) : DASH}</td>
                    <td>{fmtLatency(c.ttft_ms, t)}</td>
                    <td>{ran ? fmtInt(c.tool_calls) : DASH}</td>
                    <td>{ran ? fmtTok(c.tokens) : DASH}</td>
                    <td>{ran ? fmtUSD(c.cost_usd) : DASH}</td>
                    <td>{ran ? `+${fmtInt(c.lines_added)} −${fmtInt(c.lines_removed)}` : DASH}</td>
                  </tr>
                );
              })}
              <tr>
                <td className="name">{t('evals.answer.original')}</td>
                <td className="text">{t('evals.answer.corrected', { turns: row.original.human_turns, n: row.original.corrections })}</td>
                <td>{fmtSpan(row.original.active_ms, t)}</td>
                <td>{DASH}</td>
                <td>{fmtInt(row.original.tool_calls)}</td>
                <td>{fmtTok(row.original.tokens)}</td>
                <td>{fmtUSD(row.original.cost_usd)}</td>
                <td>{DASH}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <p className="foot-note">{t('evals.answer.originalNote')}</p>
      </section>

      {row.pairs.some(p => p.judge || p.human) && (
        <section className="session-section">
          <h2>{t('evals.answer.opinions')}</h2>
          {row.pairs.map(p => {
            const note = d.notes.find(n => n.candidate === p.candidate);
            return (
              <div key={p.candidate} className="eval-opinion">
                {row.pairs.length > 1 && <h3><Contestant c={who[p.candidate]!} all={who} /></h3>}
                {p.human && <p>{t('evals.answer.you', { who: t('evals.winner.' + p.human) })}</p>}
                {p.judge && <p>{t(note && !note.agree ? 'evals.answer.judgeSplit' : 'evals.answer.judge', { who: t('evals.winner.' + p.judge) })}</p>}
                {/* The judge was asked twice, the second time with the two answers swapped. */}
                {note?.reasons.map((r, i) => (
                  <p key={i} className="help">
                    {t('evals.answer.sides', { a: contestantName(who[i === 0 ? 0 : p.candidate]!), b: contestantName(who[i === 0 ? p.candidate : 0]!) })} {r}
                  </p>
                ))}
              </div>
            );
          })}
        </section>
      )}

      <Answers d={d} />

      {outputs.length > 0 && (
        <section className="session-section">
          <h2>{t('evals.answer.output')}</h2>
          {outputs.map(x => (
            <details key={x.i} className="eval-more" open={row.cells[x.i]?.tests === 'fail' || row.cells[x.i]?.state === 'failed'}>
              <summary><Contestant c={who[x.i]!} all={who} /></summary>
              <pre className="io-text">{x.text}</pre>
            </details>
          ))}
        </section>
      )}

      <section className="session-section">
        <h2>{t('evals.task.instruction')}</h2>
        <pre className="io-text prose">{d.instruction}</pre>
        {d.failure_modes.length > 0 && (
          <>
            <h3>{t('evals.task.failureModes')}</h3>
            <ul className="eval-list">{d.failure_modes.map((m, i) => <li key={i}>{m}</li>)}</ul>
          </>
        )}
      </section>
    </>
  );
}

/** The diffs: one answer at a time or all side by side, against the start or against what the user committed back then. */
function Answers({ d }: { d: EvalTaskResult }) {
  const { t } = useI18n();
  const who = d.run.contestants;
  const [pick, setPick] = useState('0');
  const [to, setTo] = useState<'start' | 'reference'>('start');
  const against = to === 'reference' ? d.vs_reference : d.answers;
  const answer = (i: number) => {
    const c = d.row.cells[i];
    if (c?.state === 'pending' || c?.state === 'running') return <p className="muted section-empty">{t('evals.cell.' + c.state)}</p>;
    const a = against[i];
    if (a?.error && to === 'reference') return <p className="muted section-empty">{t('evals.answer.noCompare')}</p>;
    return <Diff diff={a?.diff ?? ''} truncated={a?.truncated} empty={t(to === 'reference' ? 'evals.answer.sameAsReference' : 'evals.diff.empty')} />;
  };
  return (
    <section className="session-section" data-testid="evals-diffs">
      <div className="head">
        <h2>{t('evals.answer.changes')}</h2>
        <div className="tools">
          {pick !== 'reference' && (
            <Segmented label={t('evals.answer.compareTo')} value={to} onChange={setTo} options={[{ value: 'start', label: t('evals.answer.toStart') }, { value: 'reference', label: t('evals.answer.toReference') }]} />
          )}
        </div>
      </div>
      <div className="tabs" role="tablist" aria-label={t('evals.answer.changes')}>
        {who.map((c, i) => (
          <button key={i} type="button" role="tab" aria-selected={pick === String(i)} onClick={() => setPick(String(i))}><Contestant c={c} all={who} /></button>
        ))}
        <button type="button" role="tab" aria-selected={pick === 'all'} onClick={() => setPick('all')}>{t('evals.answer.sideBySide')}</button>
        <button type="button" role="tab" aria-selected={pick === 'reference'} onClick={() => setPick('reference')}>{t('evals.task.reference')}</button>
      </div>
      {pick === 'reference' ? (
        <Diff diff={d.reference.diff} truncated={d.reference.truncated} />
      ) : pick === 'all' ? (
        <div className="eval-two">
          {who.map((c, i) => (
            <div key={i}>
              <h3><Contestant c={c} all={who} /></h3>
              {answer(i)}
            </div>
          ))}
        </div>
      ) : (
        answer(Number(pick))
      )}
    </section>
  );
}
