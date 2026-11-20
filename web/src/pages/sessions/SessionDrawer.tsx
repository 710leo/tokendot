import { useEffect, useRef, type MouseEvent } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { ContextLine } from '../../charts/ContextLine';
import { Block } from '../../components/Block';
import { Dot } from '../../components/controls';
import { LinesSkeleton, TableSkeleton } from '../../components/Skeleton';
import { apiGet } from '../../lib/api';
import type { EventRow, ReportedRow, SessionDetail, TableRow } from '../../lib/api-types';
import { slotColor, slotsFor } from '../../lib/colors';
import { fmtDayTime, fmtDuration, fmtInt, fmtSpan, fmtTime, fmtTok, fmtUSD, type Translate } from '../../lib/format';
import { tokensOf } from '../../lib/metrics';
import { untitledText } from './untitled';

/**
 * Session detail in a native modal <dialog>: Esc, the close button and a
 * click on the backdrop all close it through the dialog's own `close` event.
 */
export function SessionDrawer({ id, onClose }: { id: string; onClose: () => void }) {
  const { t } = useI18n();
  const ref = useRef<HTMLDialogElement>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  const res = useResource<SessionDetail>('session:' + id, s => apiGet('/sessions/' + encodeURIComponent(id), undefined, s));

  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (!d.open) d.showModal();
    const closed = () => onCloseRef.current();
    d.addEventListener('close', closed);
    return () => {
      d.removeEventListener('close', closed);
      if (d.open) d.close();
    };
  }, []);

  // A click on the ::backdrop targets the dialog itself, but so does a click on
  // empty space inside the panel; only a point outside the panel closes it.
  const onBackdrop = (e: MouseEvent<HTMLDialogElement>) => {
    if (e.target !== e.currentTarget) return;
    const r = e.currentTarget.getBoundingClientRect();
    const inside = e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
    if (!inside) e.currentTarget.close();
  };

  return (
    <dialog ref={ref} className="drawer" aria-labelledby="drawer-title" onClick={onBackdrop} data-testid="drawer">
      <div className="drawer-inner">
        <div className="drawer-head">
          <h2 id="drawer-title">
            {!res.data ? t('drawer.title') : res.data.title || <span className="untitled">{untitledText(res.data, t)}</span>}
          </h2>
          <button type="button" className="btn plain close" aria-label={t('action.close')} onClick={() => ref.current?.close()}>
            ×
          </button>
        </div>
        <Block res={res} what={t('block.session')} skeleton={<><LinesSkeleton /><TableSkeleton rows={6} cols={6} /></>} minHeight={200}>
          {d => <Detail d={d} />}
        </Block>
      </div>
    </dialog>
  );
}

function Detail({ d }: { d: SessionDetail }) {
  const { t, lang } = useI18n();
  const agent = t('agent.' + d.agent);
  const turns = d.turns;
  return (
    <div className="drawer-body">
      <dl className="facts drawer-facts">
        <dt>{t('drawer.project')}</dt>
        <dd>{d.project || t('project.none')}</dd>
        <dt>{t('filter.agent')}</dt>
        <dd>
          {agent}
          {d.cli_version && <span className="muted"> {d.cli_version}</span>}
        </dd>
        <dt>{t('drawer.time')}</dt>
        <dd>
          {fmtDayTime(d.started_at, lang)} – {fmtTime(d.last_at)}
          <span className="muted"> · {t('drawer.active', { span: fmtSpan(d.active_ms, t) })}</span>
        </dd>
        <dt>{t('measure.cost')}</dt>
        <dd>
          <b>{fmtUSD(d.cost_usd)}</b>
          <span className="muted">
            {' '}
            · {t('drawer.summary', { turns: d.turn_count, tokens: fmtTok(d.tokens) })}
            {d.subagents > 0 && ' · ' + t('drawer.subagents', { n: d.subagents })}
          </span>
        </dd>
        <dt>{t('drawer.file')}</dt>
        <dd className="mono">{d.file_path}</dd>
      </dl>
      {!d.raw_available && (
        <p className="notice" data-testid="raw-gone">
          <i className="dot" aria-hidden="true" />
          {t('drawer.rawGone', { agent })}
        </p>
      )}

      <ModelsSection models={d.models} reported={d.reported} agent={agent} />

      <section className="drawer-section">
        <h3>{t('drawer.context')}</h3>
        <p className="sub">{t('drawer.contextNote')}</p>
        <ContextLine
          values={turns.map(x => x.context_tokens)}
          label={t('drawer.contextAria', { n: turns.length })}
          turnLabel={(i, v) => t('drawer.contextPoint', { i, v })}
        />
      </section>

      <section className="drawer-section">
        <h3>{t('drawer.turns')}</h3>
        <div className="table-wrap">
          <table className="compact">
            <thead>
              <tr>
                <th>#</th>
                <th>{t('drawer.col.start')}</th>
                <th>{t('drawer.col.duration')}</th>
                <th>{t('measure.tokens')}</th>
                <th>{t('measure.cost')}</th>
                <th>{t('drawer.col.context')}</th>
                <th>{t('drawer.col.tools')}</th>
                <th className="text">{t('drawer.col.ended')}</th>
              </tr>
            </thead>
            <tbody>
              {turns.map((x, i) => (
                <tr key={x.id}>
                  <td className="muted">{i + 1}</td>
                  <td className="muted">{fmtTime(x.started_at)}</td>
                  <td>{fmtDuration(x.duration_ms, t)}</td>
                  <td>{fmtTok(tokensOf(x.tokens))}</td>
                  <td>{fmtUSD(x.cost_usd)}</td>
                  <td>{fmtTok(x.context_tokens)}</td>
                  <td>
                    {fmtInt(x.tool_calls)}
                    {x.tool_failures > 0 && <span className="bad-text"> · {t('drawer.failed', { n: x.tool_failures })}</span>}
                  </td>
                  <td className="text">
                    {x.ended === 'interrupted' ? (
                      <span className="flag">
                        <i className="dot" aria-hidden="true" />
                        {t('turn.interrupted')}
                      </span>
                    ) : x.ended === 'open' ? (
                      <span className="muted">{t('turn.open')}</span>
                    ) : null}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      <section className="drawer-section">
        <h3>{t('drawer.tools')}</h3>
        {d.tools.length === 0 ? (
          <p className="muted">{t('drawer.noTools')}</p>
        ) : (
          <div className="table-wrap">
            <table className="compact">
              <thead>
                <tr>
                  <th>{t('drawer.col.tool')}</th>
                  <th>{t('drawer.col.calls')}</th>
                  <th>{t('drawer.col.failures')}</th>
                  {d.tools.some(x => x.unknown > 0) && <th>{t('drawer.col.unknown')}</th>}
                </tr>
              </thead>
              <tbody>
                {d.tools.map(x => (
                  <tr key={x.name}>
                    <td className="mono">{x.name}</td>
                    <td>{fmtInt(x.calls)}</td>
                    <td className={x.failures ? 'bad-text' : 'muted'}>{fmtInt(x.failures)}</td>
                    {d.tools.some(y => y.unknown > 0) && <td className="muted">{fmtInt(x.unknown)}</td>}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="drawer-section">
        <h3>{t('drawer.events')}</h3>
        {d.events.length === 0 ? (
          <p className="muted">{t('drawer.noEvents')}</p>
        ) : (
          <ul className="events">
            {d.events.map((e, i) => (
              <li key={i}>
                <span className="muted num">{fmtTime(e.ts)}</span>
                <span>{t('event.' + e.kind)}</span>
                <span className="muted">{eventDetail(e, t)}</span>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}

function eventDetail(e: EventRow, t: Translate): string {
  let data: Record<string, unknown> = {};
  try {
    data = JSON.parse(e.data) as Record<string, unknown>;
  } catch {
    return '';
  }
  if (e.kind === 'compaction') {
    const parts: string[] = [];
    if (typeof data.pre_tokens === 'number') parts.push(t('event.preTokens', { v: fmtTok(data.pre_tokens) }));
    if (data.trigger === 'auto' || data.trigger === 'manual') parts.push(t('event.trigger.' + data.trigger));
    return parts.join(' · ');
  }
  if (e.kind === 'mode_change' && typeof data.mode === 'string') return data.mode;
  return '';
}

/** Per-model totals, with the agent's own reported numbers beside them when it wrote any. */
function ModelsSection({ models, reported, agent }: { models: TableRow[]; reported: ReportedRow[]; agent: string }) {
  const { t } = useI18n();
  const names = [...new Set([...models.map(m => m.key), ...reported.map(r => r.model)])];
  const slots = slotsFor('model', names);
  const hasReported = reported.length > 0;
  return (
    <section className="drawer-section">
      <h3>{t('drawer.models')}</h3>
      <div className="table-wrap">
        <table className="compact">
          <thead>
            <tr>
              <th>{t('group.model')}</th>
              <th>{t('usage.col.requests')}</th>
              <th>{t('drawer.col.parsedTokens')}</th>
              <th>{t('drawer.col.parsedCost')}</th>
              {hasReported && <th>{t('drawer.col.reportedTokens')}</th>}
              {hasReported && <th>{t('drawer.col.reportedCost')}</th>}
            </tr>
          </thead>
          <tbody>
            {names.map(name => {
              const m = models.find(x => x.key === name);
              const r = reported.find(x => x.model === name);
              return (
                <tr key={name}>
                  <td className="name">
                    <span className="ident">
                      <Dot color={slotColor(slots.get(name))} />
                      {name}
                    </span>
                  </td>
                  <td>{fmtInt(m?.requests)}</td>
                  <td>{m ? fmtTok(tokensOf(m.tokens)) : '–'}</td>
                  <td>{m ? fmtUSD(m.cost_usd) : '–'}</td>
                  {hasReported && <td>{r ? fmtTok(tokensOf(r.tokens)) : '–'}</td>}
                  {hasReported && <td>{r ? fmtUSD(r.cost_usd) : '–'}</td>}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {hasReported && <p className="foot-note">{t('drawer.reportedNote', { agent })}</p>}
    </section>
  );
}
