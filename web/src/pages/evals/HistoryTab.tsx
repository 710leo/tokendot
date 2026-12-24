import { Fragment, useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Dot, Segmented } from '../../components/controls';
import { TableSkeleton } from '../../components/Skeleton';
import { apiGet } from '../../lib/api';
import { EVAL_SIZES, type EvalCoverage, type EvalHistory, type EvalHistoryRow, type EvalSession, type EvalSessionList } from '../../lib/api-types';
import { slotColor, slotsFor } from '../../lib/colors';
import { fmtShare } from '../../lib/findings';
import { DASH, fmtDayTime, fmtInt, fmtSpan, fmtUSD } from '../../lib/format';
import { HISTORY_DAYS, type HashState } from '../../lib/hash';
import { useSessionReturn } from '../sessions/useSessionReturn';

const keyOf = (r: { size: string; agent: string; model: string }) => [r.size, r.agent, r.model].join('|');

/** How the models did in the sessions the user really had with them. Nothing is run again. */
export function HistoryTab({ state, update }: { state: HashState; update: Update }) {
  const { t } = useI18n();
  const days = state.days;
  const [open, setOpen] = useState('');
  const res = useResource<EvalHistory>('evals-history:' + days, s => apiGet('/evals/history', { days, by: 'size,model' }, s), { serial: true });
  const list = useResource<EvalSessionList>(open ? 'evals-sessions:' + days : null, s => apiGet('/evals/sessions', { days }, s), { live: false });
  const openSession = useSessionReturn(state.session, update, id => document.querySelector<HTMLElement>(`[data-eval-session="${CSS.escape(id)}"]`));
  return (
    <>
      <div className="head eval-history-head">
        <p className="sub">{t('evals.history.what')}</p>
        <Segmented label={t('evals.history.range')} value={days} onChange={n => update({ days: n })} options={HISTORY_DAYS.map(n => ({ value: n, label: t('evals.history.days', { n }) }))} />
      </div>
      <Block res={res} what={t('block.evalHistory')} skeleton={<TableSkeleton rows={8} cols={7} />} minHeight={300}>
        {h =>
          h.rows.length === 0 ? (
            <p className="empty">{t('evals.history.empty', { n: h.days })}</p>
          ) : (
            <>
              <Table h={h} open={open} onToggle={k => setOpen(open === k ? '' : k)} sessions={list.data?.items} onSession={openSession} />
              <Coverage c={h.coverage} />
            </>
          )
        }
      </Block>
      <details className="eval-more">
        <summary>{t('evals.history.how')}</summary>
        <ul className="eval-list">
          <li>{t('evals.history.sizes')}</li>
          <li>{t('evals.history.worked')}</li>
          <li>{t('evals.history.corrections')}</li>
          <li>{t('evals.history.outcome')}</li>
          <li>{t('evals.history.causal')}</li>
        </ul>
      </details>
    </>
  );
}

function Table({ h, open, onToggle, sessions, onSession }: {
  h: EvalHistory;
  open: string;
  onToggle: (key: string) => void;
  sessions: EvalSession[] | undefined;
  onSession: (id: string) => void;
}) {
  const { t } = useI18n();
  const slots = slotsFor('model', [...new Set(h.rows.map(r => r.model))]);
  // Without a model analysis there is nothing to put in these two columns.
  const reviewed = h.rows.some(r => r.reviewed > 0);
  const cols = reviewed ? 7 : 5;
  return (
    <div className="table-wrap">
      <table data-testid="evals-history">
        <thead>
          <tr>
            <th>{t('evals.col.model')}</th>
            <th>{t('evals.col.sessions')}</th>
            {reviewed && <th>{t('evals.col.firstTry')}</th>}
            {reviewed && <th>{t('evals.col.rework')}</th>}
            <th>{t('evals.col.corrections')}</th>
            <th>{t('evals.col.agentTime')}</th>
            <th>{t('evals.col.sessionCost')}</th>
          </tr>
        </thead>
        {EVAL_SIZES.map(size => {
          const rows = h.rows.filter(r => r.size === size);
          if (rows.length === 0) return null;
          return (
            <tbody key={size} data-size={size}>
              <tr className="eval-group"><th colSpan={cols} scope="rowgroup">{t('evals.size.' + (size || 'unknown'))}</th></tr>
              {rows.map(r => {
                const k = keyOf(r);
                return (
                  <Fragment key={k}>
                    <tr className={open === k ? 'selected-row' : undefined}>
                      <td className="name">
                        <button type="button" className="eval-open" aria-expanded={open === k} onClick={() => onToggle(k)}>
                          <Dot color={slotColor(slots.get(r.model))} />
                          {r.model || DASH}
                        </button>
                        {r.few && <small className="muted">{t('evals.history.few')}</small>}
                      </td>
                      <td>{fmtInt(r.sessions)}</td>
                      {reviewed && <td>{share(r.first_try, r)}</td>}
                      {reviewed && <td>{share(r.rework, r)}</td>}
                      <td>{r.corrections_mean.toFixed(1)}</td>
                      <td>{fmtSpan(r.worked_ms_median, t)}</td>
                      <td title={r.cost_usd_median == null ? t('evals.history.noPrice') : undefined}>{fmtUSD(r.cost_usd_median)}</td>
                    </tr>
                    {open === k && (
                      <tr className="eval-sub">
                        <td colSpan={cols}>
                          {sessions ? <Sessions list={sessions.filter(s => keyOf(s) === k)} onSession={onSession} /> : <span className="muted">{t('sessions.loading')}</span>}
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          );
        })}
      </table>
    </div>
  );
}

/** How much of the period the table is about, so that nobody takes it for everything. */
function Coverage({ c }: { c: EvalCoverage }) {
  const { t } = useI18n();
  const left = c.excluded.map(x => t('evals.excluded.' + x.reason, { n: x.sessions }));
  return (
    <p className="help eval-coverage" data-testid="evals-coverage">
      {t('evals.history.coverage', { n: c.sessions, all: c.all_sessions, share: fmtShare(c.all_cost_usd > 0 ? (c.cost_usd / c.all_cost_usd) * 100 : null) })}
      {left.length > 0 && ' ' + t('evals.history.excluded', { list: left.join(t('list.sep')) })}
      {c.unpriced_requests > 0 && ' ' + t('evals.history.unpriced', { n: c.unpriced_requests })}
    </p>
  );
}

const share = (n: number, r: EvalHistoryRow) => (r.reviewed ? `${n}/${r.reviewed}` : DASH);

function Sessions({ list, onSession }: { list: EvalSession[]; onSession: (id: string) => void }) {
  const { t, lang } = useI18n();
  return (
    <ul className="eval-sessions">
      {list.map(s => (
        <li key={s.id}>
          <button type="button" className="link-btn" data-eval-session={s.id} onClick={() => onSession(s.id)}>{s.title || t('sessions.untitled')}</button>
          <span className="muted">
            {[s.project, fmtDayTime(s.started_at, lang), fmtSpan(s.worked_ms, t), fmtUSD(s.cost_usd), s.corrections > 0 && t('evals.history.corrected', { n: s.corrections })].filter(Boolean).join(' · ')}
          </span>
        </li>
      ))}
    </ul>
  );
}
