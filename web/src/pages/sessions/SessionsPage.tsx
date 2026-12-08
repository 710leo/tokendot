import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Block, ErrorBlock } from '../../components/Block';
import { Chip, Dot, Hint } from '../../components/controls';
import { TableSkeleton } from '../../components/Skeleton';
import { ApiFailure, apiGet, type Params } from '../../lib/api';
import type { Project, SessionPage, SessionRow } from '../../lib/api-types';
import { slotColor, slotsFor } from '../../lib/colors';
import { fmtDay, fmtDayTime, fmtInt, fmtLatency, fmtSlot, fmtSpan, fmtTime, fmtTok, fmtUSD, type Translate } from '../../lib/format';
import type { HashState } from '../../lib/hash';
import { customHasTime, daySpan, isCalendarPreset, slotSpan, spanOf } from '../../lib/time';
import { rangeLabel } from '../usage/measures';
import { EmptyState, scopeEmptyText } from '../EmptyState';
import { SessionHost } from './SessionView';
import { untitledText } from './untitled';
import { useSessionReturn } from './useSessionReturn';

const PAGE_SIZE = 50;

/**
 * Plain facts worth a look, until rule-based findings arrive in a later
 * milestone. Thresholds keep ordinary sessions blank.
 */
export function sessionFlags(s: SessionRow, t: Translate): string[] {
  const out: string[] = [];
  if (s.compactions > 0) out.push(t('flag.compactions', { n: s.compactions }));
  if (s.errors >= 3) out.push(t('flag.errors', { n: s.errors }));
  if (s.interrupts >= 2) out.push(t('flag.interrupts', { n: s.interrupts }));
  return out;
}

export function SessionsPage({ state, update }: { state: HashState; update: Update }) {
  const { t, lang } = useI18n();
  const { status } = useLive();
  // A slot from a chart lists the sessions active in it; a day, those that started on it.
  const slot = state.slot ? slotSpan(state.slot) : null;
  const day = !slot && state.day ? daySpan(state.day) : null;
  const span = slot ?? day ?? spanOf(state);
  const slotText = slot && fmtSlot(slot.from, slot.to - slot.from, lang);
  const scope: Params = {
    from: span.from,
    to: span.to,
    active: slot ? 1 : undefined,
    agent: state.agent,
    origin: state.origin,
    model: state.model,
    project_id: state.project,
  };
  const scopeKey = JSON.stringify(scope);

  const projects = useResource<Project[]>(state.project ? 'projects' : null, s => apiGet('/projects', undefined, s), { live: false });
  const projectName = projects.data?.find(p => String(p.id) === state.project)?.name || state.project;
  const first = useResource<SessionPage>('sessions' + scopeKey, s => apiGet('/sessions', { ...scope, limit: PAGE_SIZE }, s));
  const [more, setMore] = useState<{ scope: string; items: SessionRow[]; cursor?: string }>({ scope: '', items: [] });
  const [moreBusy, setMoreBusy] = useState(false);
  const [moreError, setMoreError] = useState<ApiFailure | null>(null);
  const extra = more.scope === scopeKey ? more : { scope: scopeKey, items: [], cursor: undefined };
  const cursor = extra.items.length ? extra.cursor : first.data?.next_cursor;

  const loadMore = () => {
    if (!cursor) return;
    setMoreBusy(true);
    setMoreError(null);
    apiGet<SessionPage>('/sessions', { ...scope, limit: PAGE_SIZE, cursor }).then(
      p => {
        setMore({ scope: scopeKey, items: [...extra.items, ...p.items], cursor: p.next_cursor });
        setMoreBusy(false);
      },
      (e: unknown) => {
        setMoreError(e instanceof ApiFailure ? e : new ApiFailure(0, 'unknown', String(e)));
        setMoreBusy(false);
      },
    );
  };

  const open = useSessionReturn(state.session, update, id => document.querySelector<HTMLElement>(`tr[data-session-id="${CSS.escape(id)}"]`));
  const filtered = !!(state.agent || state.origin || state.model || state.project);

  return (
    <SessionHost state={state} update={update}>
      <div className="head">
        <div className="head-title">
          <h1 tabIndex={-1}>{t('nav.sessions')}</h1>
          {(slot || day || filtered) && (
            <div className="chips">
              {slot && (
                <Chip removeLabel={t('sessions.clearSlot')} onRemove={() => update({ slot: '' })}>
                  {t('sessions.chipSlot', { slot: slotText! })}
                </Chip>
              )}
              {day && (
                <Chip removeLabel={t('sessions.clearDay')} onRemove={() => update({ day: '' })}>
                  {t('sessions.chipDay', { day: fmtDay(day.from, lang) })}
                </Chip>
              )}
              {state.agent && (
                <Chip removeLabel={t('sessions.clearFilter', { name: t('filter.agent') })} onRemove={() => update({ agent: '' })}>
                  {t('sessions.chip', { name: t('filter.agent'), value: t('agent.' + state.agent) })}
                </Chip>
              )}
              {state.origin && (
                <Chip removeLabel={t('sessions.clearFilter', { name: t('filter.origin') })} onRemove={() => update({ origin: '' })}>
                  {t('sessions.chip', { name: t('filter.origin'), value: t('origin.' + state.origin) })}
                </Chip>
              )}
              {state.model && (
                <Chip removeLabel={t('sessions.clearFilter', { name: t('filter.model') })} onRemove={() => update({ model: '' })}>
                  {t('sessions.chip', { name: t('filter.model'), value: state.model })}
                </Chip>
              )}
              {state.project && (
                <Chip removeLabel={t('sessions.clearFilter', { name: t('filter.project') })} onRemove={() => update({ project: '' })}>
                  {t('sessions.chip', { name: t('filter.project'), value: projectName })}
                </Chip>
              )}
            </div>
          )}
        </div>
      </div>
      <p className="sub">
        {slot
          ? t('sessions.subSlot', { slot: slotText! })
          : day
            ? t('sessions.subDay', { day: fmtDay(day.from, lang) })
            : state.range === 'custom'
              ? t(
                  'sessions.subCustom',
                  customHasTime(state.from, state.to)
                    ? { from: fmtDayTime(span.from, lang), to: fmtDayTime(span.to, lang) }
                    : { from: fmtDay(span.from, lang), to: fmtDay(span.to - 1, lang) },
                )
              : t(isCalendarPreset(state.range) ? 'sessions.subCalendar' : 'sessions.subRange', { range: rangeLabel(state.range, t) })}
      </p>

      <Block res={first} what={t('block.sessions')} skeleton={<TableSkeleton rows={8} cols={9} />} minHeight={120}>
        {page => {
          const seen = new Set(page.items.map(s => s.id));
          const rows = [...page.items, ...extra.items.filter(s => !seen.has(s.id))];
          if (rows.length === 0) {
            return slot || day ? (
              <EmptyState
                action={
                  <button type="button" className="btn" onClick={() => update(slot ? { slot: '' } : { day: '' })}>
                    {t(slot ? 'sessions.clearSlot' : 'sessions.clearDay')}
                  </button>
                }
              >
                {t(slot ? 'sessions.emptySlot' : 'sessions.emptyDay')}
              </EmptyState>
            ) : (
              <EmptyState>{status?.ingest.state === 'backfill' ? scopeEmptyText(t, status, filtered) : filtered ? t('sessions.emptyFiltered') : t('sessions.empty')}</EmptyState>
            );
          }
          const slots = slotsFor('model', [...new Set(rows.map(r => r.model))]);
          return (
            <>
              <SessionTable rows={rows} colorOf={m => slotColor(slots.get(m))} onOpen={open} />
              <div className="list-foot">
                <span className="foot-count">{t('sessions.shown', { n: rows.length })}</span>
                {cursor && (
                  <button type="button" className="btn" onClick={loadMore} disabled={moreBusy} data-testid="load-more">
                    {moreBusy ? t('sessions.loading') : t('sessions.loadMore')}
                  </button>
                )}
              </div>
              {moreError && <ErrorBlock what={t('block.moreSessions')} error={moreError} onRetry={loadMore} />}
            </>
          );
        }}
      </Block>
    </SessionHost>
  );
}

function SessionTable({ rows, colorOf, onOpen }: { rows: SessionRow[]; colorOf: (model: string) => string; onOpen: (id: string) => void }) {
  const { t, lang } = useI18n();
  return (
    <div className="table-wrap">
      <table className="sessions" data-testid="sessions-table">
        <thead>
          <tr>
            <th className="text task">{t('sessions.col.task')}</th>
            <th className="text">{t('sessions.col.project')}</th>
            <th className="text">{t('sessions.col.model')}</th>
            <th>{t('sessions.col.turns')}</th>
            <th>{t('sessions.col.errorTurns')}</th>
            <th>{t('measure.tokens')}</th>
            <th className="text">{t('sessions.col.start')}</th>
            <th className="text">{t('sessions.col.flags')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map(s => {
            const flags = sessionFlags(s, t);
            const title = s.title || untitledText(s, t);
            return (
              <tr
                key={s.id}
                data-session-id={s.id}
                tabIndex={0}
                className="clickable"
                aria-label={t('sessions.openRow', { title })}
                onClick={() => onOpen(s.id)}
                onKeyDown={e => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    onOpen(s.id);
                  }
                }}
              >
                <td className="text name task">
                  <span className={s.title ? 'truncate' : 'truncate untitled'} title={s.title || undefined}>
                    {title}
                  </span>
                </td>
                <td className="text">{s.project || <span className="muted">{t('project.none')}</span>}</td>
                <td className="text">
                  <span className="ident">
                    <Dot color={colorOf(s.model)} />
                    {s.model}
                  </span>
                  {s.subagents > 0 && <span className="cell-sub">{t('drawer.subagents', { n: s.subagents })}</span>}
                </td>
                <td>{fmtInt(s.turn_count)}</td>
                <td className={s.error_turns ? 'bad-text' : 'muted'}>{fmtInt(s.error_turns)}</td>
                <td>
                  {fmtTok(s.tokens)}
                  <span className="cell-sub">{fmtUSD(s.cost_usd)}</span>
                </td>
                <td className="text">
                  {/* The row itself opens the session, so the hint is for the mouse; the session page shows the same times. */}
                  <Hint
                    focusable={false}
                    className="quiet"
                    tip={t('sessions.timeTip', { from: fmtDayTime(s.started_at, lang), to: fmtTime(s.last_at), span: fmtLatency(Math.max(s.last_at - s.started_at, 0), t) })}
                  >
                    {fmtDayTime(s.started_at, lang)}
                  </Hint>
                  <span className="cell-sub">{t('sessions.active', { active: fmtSpan(s.active_ms, t) })}</span>
                </td>
                <td className="text">
                  {/* The first flag keeps the column narrow; all of them are in the tooltip. */}
                  {flags.length > 0 && (
                    <span className="flag" title={flags.join(t('list.sep'))}>
                      <i className="dot" aria-hidden="true" />
                      {flags[0]}
                      {flags.length > 1 && <span className="muted"> +{flags.length - 1}</span>}
                    </span>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
