import { useEffect, useMemo, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { Select } from '../../components/controls';
import { Dialog } from '../../components/Dialog';
import { apiPost } from '../../lib/api';
import type { EvalContestant, EvalEstimate, EvalRun, EvalSet, EvalStatus } from '../../lib/api-types';
import { cliOf, contestantName, sameContestant } from '../../lib/evals';
import { fmtSpan, fmtUSD } from '../../lib/format';
import { failureText, Failure } from './parts';

const MAX = 4;
const key = (agent: string, model: string) => agent + '|' + model;

/** Who takes part, what it would take, and the cap. Every contestant runs every task again. */
export function RunDialog({ set, status, onClose, onStarted }: { set: EvalSet; status: EvalStatus; onClose: () => void; onStarted: (r: EvalRun) => void }) {
  const { t, lang } = useI18n();
  const clis = useMemo(() => status.clis.filter(c => c.found && status.recipients.includes(cliOf(c.agent))), [status]);
  const models = clis.flatMap(c => c.models.map(m => ({ agent: c.agent, model: m, efforts: c.efforts })));
  const [who, setWho] = useState<EvalContestant[]>(() => {
    const base = status.baseline && models.some(m => m.agent === status.baseline!.agent && m.model === status.baseline!.model) ? status.baseline : null;
    const first = base ?? { agent: models[0]?.agent ?? 'claude-code', model: models[0]?.model ?? '', effort: '', version: '' };
    // The newest name that is not the baseline is a guess; the user picks.
    const other = models.find(m => m.agent !== first.agent || m.model !== first.model);
    return [first, { agent: other?.agent ?? first.agent, model: other?.model ?? '', effort: other?.agent === first.agent ? first.effort : '', version: '' }];
  });
  const [est, setEst] = useState<EvalEstimate | null>(null);
  const [cap, setCap] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const twice = who.some((c, i) => who.slice(0, i).some(x => sameContestant(x, c)));
  const complete = who.every(c => c.model.trim()) && !twice;
  const body = JSON.stringify({ set: set.id, contestants: who.map(c => ({ ...c, model: c.model.trim() })) });
  useEffect(() => {
    setEst(null);
    setError('');
    if (!complete) return;
    let gone = false;
    const timer = setTimeout(() => {
      apiPost<EvalEstimate>('/evals/estimate', JSON.parse(body)).then(
        e => { if (!gone) setEst(e); },
        (e: unknown) => { if (!gone) setError(failureText(e, t)); },
      );
    }, 250);
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  }, [body, complete, t]);

  const limit = Number(cap || est?.max_cost_usd || 0);
  const start = () => {
    setBusy(true);
    setError('');
    apiPost<EvalRun>('/evals/runs', { ...JSON.parse(body), max_cost_usd: limit, language: lang }).then(onStarted, (e: unknown) => {
      setBusy(false);
      setError(failureText(e, t));
    });
  };
  const change = (i: number, patch: Partial<EvalContestant>) => setWho(w => w.map((c, j) => (j === i ? { ...c, ...patch } : c)));

  return (
    <Dialog
      title={t('evals.start.title', { name: set.name })}
      onClose={onClose}
      wide
      testId="evals-run-dialog"
      actions={
        <>
          <button type="button" className="btn" onClick={onClose}>{t('action.cancel')}</button>
          <button type="button" className="btn primary" disabled={busy || !est || est.invalid > 0 || est.tasks === 0 || !(limit > 0)} onClick={start} data-testid="evals-start">
            {t('evals.start.go')}
          </button>
        </>
      }
    >
      <div className="eval-who">
        {who.map((c, i) => {
          const m = models.find(x => x.agent === c.agent && x.model === c.model);
          const cli = clis.find(x => x.agent === c.agent);
          const known = !!m;
          return (
            <div key={i} className="eval-who-row">
              <span className="label">{i === 0 ? t('evals.baseline') : t('evals.candidate')}</span>
              <Select
                label={i === 0 ? t('evals.baseline') : t('evals.candidate')}
                testId={'evals-model-' + i}
                value={known ? key(c.agent, c.model) : 'other:' + c.agent}
                onChange={v => {
                  if (v.startsWith('other:')) return change(i, { agent: v.slice(6) as EvalContestant['agent'], model: '', effort: '' });
                  const [agent, ...rest] = v.split('|');
                  change(i, { agent: agent as EvalContestant['agent'], model: rest.join('|'), ...(agent === c.agent ? {} : { effort: '' }) });
                }}
                options={[
                  ...models.map(x => ({ value: key(x.agent, x.model), label: x.model })),
                  ...clis.map(x => ({ value: 'other:' + x.agent, label: t('evals.start.other', { cli: cliOf(x.agent) }), muted: true })),
                ]}
              />
              {!known && (
                <input type="text" value={c.model} placeholder={t('evals.start.modelName')} aria-label={t('evals.start.modelName')} onChange={e => change(i, { model: e.target.value })} />
              )}
              <Select
                label={t('evals.start.effort')}
                testId={'evals-effort-' + i}
                value={c.effort}
                onChange={v => change(i, { effort: v })}
                options={[{ value: '', label: t('evals.start.defaultEffort') }, ...(cli?.efforts ?? []).map(e => ({ value: e, label: e }))]}
              />
              {i > 1 && <button type="button" className="btn plain" onClick={() => setWho(w => w.filter((_, j) => j !== i))}>{t('evals.start.remove')}</button>}
            </div>
          );
        })}
        {who.length < MAX && (
          <button type="button" className="link-btn" onClick={() => setWho(w => [...w, { agent: w[0]!.agent, model: '', effort: w[0]!.effort, version: '' }])}>{t('evals.start.add')}</button>
        )}
      </div>
      {status.missing.length > 0 && <p className="help">{t('evals.start.missing', { cli: status.missing.join(', ') })}</p>}
      {twice && <p className="save-error" role="alert">{t('evals.start.twice')}</p>}
      <dl className="facts eval-estimate" aria-live="polite" data-testid="evals-estimate">
        <dt>{t('evals.start.size')}</dt>
        <dd>{est ? t('evals.start.sizeValue', { tasks: est.tasks, who: who.length, cells: est.cells }) : '–'}</dd>
        <dt>{t('evals.start.cost')}</dt>
        <dd>
          {est ? t('evals.start.costValue', { cost: fmtUSD(est.cost_usd) }) : '–'}
          {est && <span className="muted"> {est.contestants.map(c => `${contestantName(c)} ${fmtUSD(c.cost_usd)}`).join(' · ')}</span>}
        </dd>
        <dt>{t('evals.start.time')}</dt>
        <dd>{est ? t('evals.start.timeValue', { time: fmtSpan(est.duration_ms, t) }) : '–'}</dd>
        <dt>{t('evals.judge')}</dt>
        <dd>{est ? est.judge || t('evals.start.noJudge') : '–'}</dd>
        <dt><label htmlFor="evals-cap">{t('evals.start.cap')}</label></dt>
        <dd>
          $ <input id="evals-cap" type="number" min={1} step={1} value={cap || (est ? String(est.max_cost_usd) : '')} onChange={e => setCap(e.target.value)} data-testid="evals-cap" />
          <p className="help">{t('evals.start.capHelp')}</p>
        </dd>
      </dl>
      {est && est.unpriced && <p className="notice"><i className="dot" aria-hidden="true" />{t('evals.start.unpriced')}</p>}
      {est && est.unreviewed > 0 && <p className="notice"><i className="dot" aria-hidden="true" />{t('evals.start.unreviewed', { n: est.unreviewed })}</p>}
      {est && est.skipped > 0 && <p className="help">{t('evals.start.skipped', { n: est.skipped })}</p>}
      <Failure>{error}</Failure>
    </Dialog>
  );
}
