import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { useI18n } from '../../app/i18n';
import { goUp, type Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { ContextLine } from '../../charts/ContextLine';
import { AskAgent } from '../../components/AskAgent';
import { Block } from '../../components/Block';
import { Dot } from '../../components/controls';
import { LinesSkeleton, TableSkeleton } from '../../components/Skeleton';
import { apiGet, apiSend } from '../../lib/api';
import type { EventRow, ReportedRow, SessionDetail, TableRow, TurnRow, TurnTexts } from '../../lib/api-types';
import { sessionPrompt } from '../../lib/ask';
import { slotColor, slotsFor } from '../../lib/colors';
import { fmtDayTime, fmtFullDateTime, fmtInt, fmtLatency, fmtSpan, fmtTime, fmtTok, fmtUSD, type Translate } from '../../lib/format';
import type { HashState } from '../../lib/hash';
import { tokensOf } from '../../lib/metrics';
import { TraceView } from './TraceView';
import { untitledText } from './untitled';

/**
 * Hosts the session page inside a page that lists sessions. The page's own
 * content stays mounted but hidden while a session is open, so going back
 * finds the list as it was: its loaded rows, its scroll position, and the
 * row to give focus back to.
 */
export function SessionHost({ state, update, children }: { state: HashState; update: Update; children: ReactNode }) {
  const open = !!state.session;
  const [scroll, setScroll] = useState(0);
  useLayoutEffect(() => {
    if (open) {
      setScroll(window.scrollY);
      window.scrollTo(0, 0);
    } else {
      window.scrollTo(0, scroll);
    }
    // Only the change of state matters, not the scroll value itself.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  return (
    <>
      <div hidden={open}>{children}</div>
      {open && <SessionView key={state.session} state={state} update={update} />}
    </>
  );
}

/** Each level takes focus when it first shows, so the keyboard starts there. */
export function useFocusOnMount<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  useEffect(() => {
    ref.current?.focus();
  }, []);
  return ref;
}

/** Esc goes up one level, unless the key is meant for a field or a dialog. */
function useEscape(onEscape: () => void) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      const el = e.target as HTMLElement | null;
      if (el && (el.tagName === 'INPUT' || el.tagName === 'SELECT' || el.tagName === 'TEXTAREA' || el.closest('dialog'))) return;
      onEscape();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  });
}

function SessionView({ state, update }: { state: HashState; update: Update }) {
  const { t } = useI18n();
  const id = state.session;
  const detail = useResource<SessionDetail>('session:' + id, s => apiGet('/sessions/' + encodeURIComponent(id), undefined, s));
  // Reading the text means reading the whole session file, so it is read
  // again only when the session has new records, not on every live update.
  const texts = useResource<TurnTexts>(detail.data ? 'texts:' + id + ':' + detail.data.last_at : null, s => apiGet('/content/turns', { session: id }, s), { live: false });
  const back = () => (state.turn ? goUp(update, { turn: '' }) : goUp(update, { session: '' }));
  useEscape(back);

  // The timeline stays mounted while a turn is open, as the list does while a
  // session is open. Coming back restores where the page was scrolled to and
  // puts focus on the turn that was opened.
  const prevTurn = useRef(state.turn);
  const scrollAt = useRef(0);
  useLayoutEffect(() => {
    const p = prevTurn.current;
    prevTurn.current = state.turn;
    if (p === state.turn) return;
    if (state.turn && !p) {
      scrollAt.current = window.scrollY;
      window.scrollTo(0, 0);
    } else if (!state.turn && p) {
      window.scrollTo(0, scrollAt.current);
      document.querySelector<HTMLElement>(`[data-turn-id="${CSS.escape(p)}"] button`)?.focus({ preventScroll: true });
    }
  }, [state.turn]);

  const turn = state.turn && detail.data?.turns.find(x => x.id === state.turn);
  return (
    <div className="session-page" data-testid="session-page">
      <button type="button" className="back-link" onClick={back} data-testid="back">
        <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
          <path d="M6.5 2 3.5 5 6.5 8" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
        {state.turn ? t('session.backToSession') : t('session.backToList')}
      </button>
      <Block res={detail} what={t('block.session')} skeleton={<><LinesSkeleton /><TableSkeleton rows={6} cols={6} /></>} minHeight={200}>
        {d => (
          <>
            <div hidden={!!state.turn}>
              <SessionBody d={d} texts={texts.data} textsFailed={!!texts.error} current={state.turn} onTurn={turnId => update({ turn: turnId }, { push: true })} />
            </div>
            {state.turn &&
              (turn ? (
                <TraceView detail={d} turn={turn} spanId={state.span} onSpan={span => update({ span })} />
              ) : (
                <p className="muted session-missing">{t('trace.notFound')}</p>
              ))}
          </>
        )}
      </Block>
    </div>
  );
}

/** Turns listed before "show the rest": a long unattended session can have hundreds. */
const TURNS_SHOWN = 50;

/** A turn is failed when an API call failed in it; a failed tool call alone is routine. */
export function turnFailed(x: TurnRow): boolean {
  return x.api_errors > 0;
}

function SessionBody({ d, texts, textsFailed, current, onTurn }: {
  d: SessionDetail;
  texts?: TurnTexts;
  textsFailed: boolean;
  /** The open turn, if any: the timeline must list it, so focus can come back to it. */
  current: string;
  onTurn: (id: string) => void;
}) {
  const { t, lang } = useI18n();
  const agent = t('agent.' + d.agent);
  const own = d.turns.filter(x => x.session_id === d.id);
  const sub = d.turns.filter(x => x.session_id !== d.id);
  const failed = own.filter(turnFailed).length;
  const span = Math.max(d.last_at - d.started_at, 0);
  const requests = d.turns.reduce((a, x) => a + x.requests, 0);
  const tools = d.turns.reduce((a, x) => a + x.tool_calls, 0);
  const toolFails = d.turns.reduce((a, x) => a + x.tool_failures, 0);
  const h1 = useFocusOnMount<HTMLHeadingElement>();
  const [allTurns, setAllTurns] = useState(false);
  useEffect(() => {
    if (own.findIndex(x => x.id === current) >= TURNS_SHOWN) setAllTurns(true);
  }, [current, own]);
  return (
    <>
      <div className="session-head">
        <h1 tabIndex={-1} ref={h1}>{d.title || <span className="untitled">{untitledText(d, t)}</span>}</h1>
        <p className="session-meta">
          <span className="tag">{agent}</span>
          {d.project && <span className="tag">{d.project}</span>}
          <span>{t('session.startedAt', { time: fmtFullDateTime(d.started_at, lang) })}</span>
          {d.cli_version && <span className="muted">{t('session.version', { v: d.cli_version })}</span>}
          <EvalPick id={d.id} agent={d.agent} />
          <AskAgent prompt={sessionPrompt(d, untitledText(d, t), t)} />
        </p>
      </div>

      <dl className="stat-strip">
        <div>
          <dt>{t('session.stat.turns')}</dt>
          <dd>{fmtInt(own.length)}</dd>
          {failed > 0 && <dd className="stat-note bad-text">{t('session.failedTurns', { n: failed })}</dd>}
        </div>
        <div>
          <dt>{t('session.stat.span')}</dt>
          <dd>{fmtLatency(span, t)}</dd>
          <dd className="stat-note">{t('drawer.active', { span: fmtSpan(d.active_ms, t) })}</dd>
        </div>
        <div>
          <dt>{t('measure.tokens')}</dt>
          <dd>{fmtTok(d.tokens)}</dd>
        </div>
        <div>
          <dt>{t('measure.cost')}</dt>
          <dd>{fmtUSD(d.cost_usd)}</dd>
        </div>
        <div>
          <dt>{t('session.stat.requests')}</dt>
          <dd>{fmtInt(requests)}</dd>
        </div>
        <div>
          <dt>{t('session.stat.tools')}</dt>
          <dd>{fmtInt(tools)}</dd>
          {toolFails > 0 && <dd className="stat-note">{t('drawer.failed', { n: toolFails })}</dd>}
        </div>
      </dl>

      {!d.raw_available && (
        <p className="notice" data-testid="raw-gone">
          <i className="dot" aria-hidden="true" />
          {t('drawer.rawGone', { agent })}
        </p>
      )}

      <SessionBar d={d} turns={own} onTurn={onTurn} />

      <section className="session-section">
        <h2>{t('drawer.turns')}</h2>
        <TextsNote texts={texts} failed={textsFailed} rawAvailable={d.raw_available} />
        {own.length === 0 ? (
          <p className="muted">{t('session.noTurns')}</p>
        ) : (
          <ol className="turn-line" data-testid="turn-line">
            {(allTurns ? own : own.slice(0, TURNS_SHOWN)).map((x, i) => (
              <TurnItem key={x.id} n={i + 1} turn={x} start={d.started_at} text={texts?.turns[x.id]} loading={!texts && !textsFailed} onOpen={() => onTurn(x.id)} />
            ))}
          </ol>
        )}
        {!allTurns && own.length > TURNS_SHOWN && (
          <button type="button" className="btn" onClick={() => setAllTurns(true)} data-testid="all-turns">
            {t('session.allTurns', { n: own.length - TURNS_SHOWN })}
          </button>
        )}
      </section>

      {sub.length > 0 && (
        <section className="session-section">
          <h2>{t('session.subTurns', { n: d.subagents })}</h2>
          <p className="sub">{t('session.subTurnsNote')}</p>
          <SubTurns turns={sub} onTurn={onTurn} />
        </section>
      )}

      <ModelsSection models={d.models} reported={d.reported} agent={agent} />

      <section className="session-section">
        <h2>{t('drawer.context')}</h2>
        <p className="sub">{t('drawer.contextNote')}</p>
        <ContextLine
          values={own.map(x => x.context_tokens)}
          label={t('drawer.contextAria', { n: own.length })}
          turnLabel={(i, v) => t('drawer.contextPoint', { i, v })}
        />
      </section>

      <section className="session-section">
        <h2>{t('drawer.tools')}</h2>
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

      <section className="session-section">
        <h2>{t('drawer.events')}</h2>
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

      <dl className="facts session-file">
        <dt>{t('drawer.file')}</dt>
        <dd className="mono">{d.file_path}</dd>
      </dl>
    </>
  );
}

/** Marks the session as one the user wants in an eval set, so that the agent making the set takes it first. */
function EvalPick({ id, agent }: { id: string; agent: SessionDetail['agent'] }) {
  const { t } = useI18n();
  // Only these two agents can run a task again.
  const can = agent === 'claude-code' || agent === 'codex';
  const picks = useResource<string[]>(can ? 'evals-picks' : null, s => apiGet('/evals/picks', undefined, s), { live: false });
  const [busy, setBusy] = useState(false);
  if (!can || !picks.data) return null;
  const on = picks.data.includes(id);
  const toggle = () => {
    setBusy(true);
    apiSend<string[]>(on ? 'DELETE' : 'PUT', '/evals/picks/' + encodeURIComponent(id))
      .then(picks.set, picks.retry)
      .finally(() => setBusy(false));
  };
  return (
    <button type="button" className="link-btn" aria-pressed={on} disabled={busy} onClick={toggle} title={t('evals.pick.help')} data-testid="evals-pick">
      {t(on ? 'evals.pick.on' : 'evals.pick.off')}
    </button>
  );
}

/** Where each turn sits in the session, on one bar from its start to its last record. */
function SessionBar({ d, turns, onTurn }: { d: SessionDetail; turns: TurnRow[]; onTurn: (id: string) => void }) {
  const { t } = useI18n();
  const total = Math.max(d.last_at - d.started_at, 1);
  if (turns.length === 0) return null;
  return (
    <div className="session-bar">
      <div className="session-track">
        {turns.map((x, i) => {
          const left = ((x.started_at - d.started_at) / total) * 100;
          const width = ((x.duration_ms ?? 0) / total) * 100;
          return (
            <button
              key={x.id}
              type="button"
              tabIndex={-1}
              className={turnFailed(x) ? 'bar-seg failed' : 'bar-seg'}
              style={{ left: Math.min(Math.max(left, 0), 99.4) + '%', width: `max(${width}%, 6px)` }}
              title={t('session.barTip', { i: i + 1, time: fmtLatency(x.duration_ms, t) })}
              onClick={() => onTurn(x.id)}
            />
          );
        })}
      </div>
      <div className="session-bar-axis">
        <span>0</span>
        <span>{fmtLatency(total, t)}</span>
      </div>
    </div>
  );
}

function TextsNote({ texts, failed, rawAvailable }: { texts?: TurnTexts; failed: boolean; rawAvailable: boolean }) {
  const { t } = useI18n();
  if (failed) return <p className="sub">{t('session.textFailed')}</p>;
  if (!texts) return <p className="sub">{t('session.textNote')}</p>;
  if (!texts.available) return <p className="sub">{rawAvailable ? t('session.textNone') : t('session.textGone')}</p>;
  return (
    <p className="sub">
      {t('session.textNote')}
      {texts.redacted > 0 && ' ' + t('session.redacted', { n: texts.redacted })}
    </p>
  );
}

function TurnItem({ n, turn: x, start, text, loading, onOpen }: {
  n: number;
  turn: TurnRow;
  start: number;
  text?: TurnTexts['turns'][string];
  loading: boolean;
  onOpen: () => void;
}) {
  const { t } = useI18n();
  const failed = turnFailed(x);
  const cls = 'turn-item' + (failed ? ' failed' : x.ended === 'interrupted' ? ' interrupted' : '');
  return (
    <li className={cls} data-turn-id={x.id}>
      <span className="turn-dot" aria-hidden="true" />
      <div className="turn-head">
        <button type="button" className="turn-open" onClick={onOpen} aria-label={t('session.openTurn', { i: n })}>
          <b>{t('session.turnN', { i: n })}</b>
          <span className="muted">+{fmtLatency(x.started_at - start, t)}</span>
        </button>
        {failed && (
          <span className="status bad">
            <i className="dot" aria-hidden="true" />
            {t('session.apiError', { n: x.api_errors })}
          </span>
        )}
        {x.ended === 'interrupted' && (
          <span className="flag">
            <i className="dot" aria-hidden="true" />
            {t('turn.interrupted')}
          </span>
        )}
        {x.ended === 'open' && <span className="muted">{t('turn.open')}</span>}
        <span className="turn-nums">
          <span>{fmtLatency(x.duration_ms, t)}</span>
          <span>{fmtTok(tokensOf(x.tokens))}</span>
          <span>{fmtUSD(x.cost_usd)}</span>
          <span>{t('session.nRequests', { n: x.requests })}</span>
          <span>
            {t('session.nTools', { n: x.tool_calls })}
            {x.tool_failures > 0 && <span className="bad-text"> · {t('drawer.failed', { n: x.tool_failures })}</span>}
          </span>
        </span>
      </div>
      {loading ? (
        <div className="turn-msg"><span className="sk sk-text" style={{ width: '60%' }} /></div>
      ) : text ? (
        <>
          {text.prompt && <Message who={t('session.who.user')} text={text.prompt} truncated={text.prompt_truncated} kind="user" />}
          {text.reply && <Message who={t('session.who.reply')} text={text.reply} truncated={text.reply_truncated} kind="agent" />}
        </>
      ) : null}
    </li>
  );
}

/** A message, clamped to a few lines until it is expanded. */
function Message({ who, text, truncated, kind }: { who: string; text: string; truncated?: boolean; kind: 'user' | 'agent' }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const long = text.length > 360 || text.split('\n').length > 6;
  return (
    <div className={'turn-msg ' + kind}>
      <span className="who">{who}</span>
      <div className="msg-body">
        <p className={open || !long ? 'msg-text' : 'msg-text clamped'}>{text}</p>
        {(long || truncated) && (
          <p className="msg-foot">
            {long && (
              <button type="button" className="link-btn" onClick={() => setOpen(!open)} aria-expanded={open}>
                {open ? t('session.collapse') : t('session.expand')}
              </button>
            )}
            {truncated && (open || !long) && <span className="muted">{t('content.truncated')}</span>}
          </p>
        )}
      </div>
    </div>
  );
}

function SubTurns({ turns, onTurn }: { turns: TurnRow[]; onTurn: (id: string) => void }) {
  const { t, lang } = useI18n();
  return (
    <div className="table-wrap">
      <table className="compact">
        <thead>
          <tr>
            <th>{t('drawer.col.start')}</th>
            <th>{t('drawer.col.duration')}</th>
            <th>{t('measure.tokens')}</th>
            <th>{t('measure.cost')}</th>
            <th>{t('drawer.col.tools')}</th>
            <th className="text" />
          </tr>
        </thead>
        <tbody>
          {turns.map(x => (
            <tr key={x.id} data-turn-id={x.id}>
              <td className="muted">{fmtDayTime(x.started_at, lang)}</td>
              <td>{fmtLatency(x.duration_ms, t)}</td>
              <td>{fmtTok(tokensOf(x.tokens))}</td>
              <td>{fmtUSD(x.cost_usd)}</td>
              <td>
                {fmtInt(x.tool_calls)}
                {x.tool_failures > 0 && <span className="bad-text"> · {t('drawer.failed', { n: x.tool_failures })}</span>}
              </td>
              <td className="text">
                <button type="button" className="link-btn" onClick={() => onTurn(x.id)}>
                  {t('session.viewSpans')}
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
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
    <section className="session-section">
      <h2>{t('drawer.models')}</h2>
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
