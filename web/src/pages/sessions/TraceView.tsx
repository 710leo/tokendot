import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Select } from '../../components/controls';
import { LinesSkeleton } from '../../components/Skeleton';
import { apiGet } from '../../lib/api';
import type { SessionDetail, Span, SpanText, TurnRow } from '../../lib/api-types';
import { fmtFullDateTime, fmtInt, fmtLatency, fmtTok, fmtUSD } from '../../lib/format';
import { tokensOf } from '../../lib/metrics';
import { turnFailed, useFocusOnMount } from './SessionView';

type Order = 'start' | 'duration';

/** Rows drawn at once; a turn that ran unattended for hours can hold thousands of spans. */
const MAX_ROWS = 500;

/**
 * One turn as a trace: a summary, its spans on a shared time axis on the
 * left, and the selected span's detail on the right.
 */
export function TraceView({ detail, turn, spanId, onSpan }: { detail: SessionDetail; turn: TurnRow; spanId: string; onSpan: (id: string) => void }) {
  const { t, lang } = useI18n();
  const res = useResource<Span[]>('spans:' + turn.id, s => apiGet('/spans', { turn: turn.id }, s));
  const own = detail.turns.filter(x => x.session_id === detail.id);
  const n = own.findIndex(x => x.id === turn.id) + 1;
  const h1 = useFocusOnMount<HTMLHeadingElement>();
  const spans = res.data ?? [];
  const failedSpans = spans.filter(s => s.ok === false).length;
  const models = [...new Set(spans.filter(s => s.type === 'llm').map(s => s.name))];
  const failed = turnFailed(turn);

  return (
    <div className="trace" data-testid="trace">
      <div className="session-head">
        <h1 tabIndex={-1} ref={h1}>
          {n > 0 ? t('session.turnN', { i: n }) : t('trace.subTurn')}
          <span className="trace-of">{detail.title || t('sessions.untitled')}</span>
        </h1>
      </div>
      <dl className="stat-strip trace-strip">
        <div>
          <dt>{t('trace.status')}</dt>
          <dd className={failed ? 'bad-text' : undefined}>
            {failed ? t('session.apiError', { n: turn.api_errors }) : turn.ended === 'interrupted' ? t('turn.interrupted') : turn.ended === 'open' ? t('turn.open') : t('trace.done')}
          </dd>
        </div>
        <div>
          <dt>{t('drawer.col.duration')}</dt>
          <dd>{fmtLatency(turn.duration_ms, t)}</dd>
          {turn.ttft_ms != null && <dd className="stat-note" data-testid="turn-ttft">{t('trace.turnTtft', { time: fmtLatency(turn.ttft_ms, t) })}</dd>}
        </div>
        <div>
          <dt>{t('measure.cost')}</dt>
          <dd>{fmtUSD(turn.cost_usd)}</dd>
        </div>
        <div>
          <dt>{t('measure.tokens')}</dt>
          <dd>{fmtTok(tokensOf(turn.tokens))}</dd>
        </div>
        <div>
          <dt>{t('session.stat.requests')}</dt>
          <dd>{fmtInt(turn.requests)}</dd>
        </div>
        <div>
          <dt>{t('session.stat.tools')}</dt>
          <dd>{fmtInt(turn.tool_calls)}</dd>
        </div>
        <div>
          <dt>{t('trace.failedSpans')}</dt>
          <dd className={failedSpans ? 'bad-text' : undefined}>{res.data ? fmtInt(failedSpans) : '–'}</dd>
        </div>
      </dl>
      <p className="session-meta">
        <span>{t('session.startedAt', { time: fmtFullDateTime(turn.started_at, lang) })}</span>
        {models.map(m => (
          <span key={m} className="tag mono">
            {m}
          </span>
        ))}
      </p>
      <Block res={res} what={t('block.spans')} skeleton={<LinesSkeleton />} minHeight={160}>
        {list => (list.length === 0 ? <p className="muted trace-empty">{t('spans.none')}</p> : <TracePanes turn={turn} spans={list} spanId={spanId} onSpan={onSpan} agent={detail.agent} />)}
      </Block>
    </div>
  );
}

function TracePanes({ turn, spans, spanId, onSpan, agent }: { turn: TurnRow; spans: Span[]; spanId: string; onSpan: (id: string) => void; agent: string }) {
  const { t } = useI18n();
  const [query, setQuery] = useState('');
  const [order, setOrder] = useState<Order>('start');
  const [llmOnly, setLlmOnly] = useState(false);

  // The axis runs from the turn's start to its end, widened to hold every
  // span: a request is sent a moment before the turn's first record.
  const start = Math.min(turn.started_at, ...spans.map(s => s.started_at));
  const end = Math.max(turn.started_at + (turn.duration_ms ?? 0), ...spans.map(s => s.started_at + (s.duration_ms ?? 0)));
  const total = Math.max(end - start, 1);

  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    let out = spans.filter(s => (!llmOnly || s.type === 'llm') && (!q || s.name.toLowerCase().includes(q) || s.id.toLowerCase().includes(q)));
    if (order === 'duration') out = [...out].sort((a, b) => (b.duration_ms ?? -1) - (a.duration_ms ?? -1));
    return out.slice(0, MAX_ROWS);
  }, [spans, query, order, llmOnly]);

  // Without a choice in the address, the first failed span is the one worth
  // reading; otherwise the first span.
  const selected = spans.find(s => s.id === spanId) ?? spans.find(s => s.ok === false) ?? spans[0]!;
  const listRef = useRef<HTMLOListElement>(null);
  useEffect(() => {
    listRef.current?.querySelector<HTMLElement>('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' });
  }, [selected.id]);

  const onKey = (e: KeyboardEvent<HTMLOListElement>) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp' && e.key !== 'Home' && e.key !== 'End') return;
    e.preventDefault();
    const i = shown.findIndex(s => s.id === selected.id);
    const next = e.key === 'Home' ? 0 : e.key === 'End' ? shown.length - 1 : Math.max(0, Math.min(shown.length - 1, i + (e.key === 'ArrowDown' ? 1 : -1)));
    if (shown[next]) onSpan(shown[next].id);
  };

  return (
    <div className="trace-panes">
      <div className="span-pane">
        <div className="span-tools">
          <input type="search" value={query} onChange={e => setQuery(e.target.value)} placeholder={t('trace.search')} aria-label={t('trace.search')} data-testid="span-search" />
          <Select
            value={order}
            onChange={setOrder}
            label={t('trace.order')}
            testId="span-order"
            options={[
              { value: 'start' as Order, label: t('trace.order.start') },
              { value: 'duration' as Order, label: t('trace.order.duration') },
            ]}
          />
          <label className="check">
            <input type="checkbox" checked={llmOnly} onChange={e => setLlmOnly(e.target.checked)} data-testid="llm-only" />
            {t('trace.llmOnly')}
          </label>
        </div>
        <p className="span-count">
          {shown.length === spans.length ? t('trace.count', { n: spans.length }) : t('trace.countOf', { n: fmtInt(shown.length), total: fmtInt(spans.length) })}
        </p>
        <div className="span-root" aria-hidden="true">
          <span className="span-label">
            <span className="badge turn">{t('span.turn')}</span>
          </span>
          <span className="span-track">
            <i className={turnFailed(turn) ? 'span-bar failed' : 'span-bar turn'} style={{ left: ((turn.started_at - start) / total) * 100 + '%', width: `max(${((turn.duration_ms ?? 0) / total) * 100}%, 2px)` }} />
          </span>
          <span className="span-time">{fmtLatency(turn.duration_ms, t)}</span>
        </div>
        {shown.length === 0 ? (
          <p className="muted trace-empty">{t('trace.noMatch')}</p>
        ) : (
          <ol className="trace-list" role="listbox" aria-label={t('trace.spans')} tabIndex={0} ref={listRef} onKeyDown={onKey} aria-activedescendant={'span-' + selected.id}>
            {shown.map(s => {
              const failed = s.ok === false;
              return (
                <li
                  key={s.id}
                  id={'span-' + s.id}
                  role="option"
                  aria-selected={s.id === selected.id}
                  className={failed ? 'trace-row failed' : 'trace-row'}
                  data-span-id={s.id}
                  onClick={() => onSpan(s.id)}
                >
                  <span className="span-label">
                    <span className={'badge ' + s.type}>{s.type === 'llm' ? t('span.llm') : t('toolKind.' + s.kind)}</span>
                    <span className="span-name mono">{s.name}</span>
                  </span>
                  <span className="span-track">
                    <i
                      className={'span-bar ' + (failed ? 'failed' : s.type)}
                      style={{ left: Math.min(((s.started_at - start) / total) * 100, 99.5) + '%', width: `max(${((s.duration_ms ?? 0) / total) * 100}%, 2px)` }}
                    />
                  </span>
                  <span className={s.duration_ms == null ? 'span-time muted' : 'span-time'}>{fmtLatency(s.duration_ms, t)}</span>
                </li>
              );
            })}
          </ol>
        )}
        {spans.length > MAX_ROWS && shown.length === MAX_ROWS && <p className="foot-note">{t('spans.more', { n: fmtInt(spans.length - MAX_ROWS) })}</p>}
      </div>
      <SpanDetail key={selected.id} span={selected} offset={selected.started_at - start} agent={agent} />
    </div>
  );
}

function SpanDetail({ span: s, offset, agent }: { span: Span; offset: number; agent: string }) {
  const { t, lang } = useI18n();
  const [tab, setTab] = useState<'io' | 'facts'>('io');
  // A span's text changes only when its result arrives, which also gives it a duration.
  const res = useResource<SpanText>('span-text:' + s.id + ':' + (s.duration_ms ?? ''), sig => apiGet('/content/span', { id: s.id }, sig), { live: false });
  const failed = s.ok === false;
  return (
    <section className="span-detail" data-testid="span-detail" aria-label={s.name}>
      <div className="span-detail-head">
        <span className={'badge ' + s.type}>{s.type === 'llm' ? t('span.llm') : t('toolKind.' + s.kind)}</span>
        <h2 className="mono">{s.name}</h2>
        <span>{fmtLatency(s.duration_ms, t)}</span>
        {failed && (
          <span className="status bad">
            <i className="dot" aria-hidden="true" />
            {s.type === 'llm' ? t('spans.apiError') : t('spans.failed')}
          </span>
        )}
      </div>
      <p className="session-meta">
        {s.cost_usd != null && <span>{t('measure.cost')} {fmtUSD(s.cost_usd)}</span>}
        {s.tokens && <span>{t('spans.tokens', { input: fmtTok(s.tokens.input + s.tokens.cache_read + s.tokens.cache_write), output: fmtTok(s.tokens.output) })}</span>}
        {s.ttft_ms != null && (
          <span data-testid="span-ttft" title={t('spans.ttftNote')}>
            {t('spans.ttft', { time: fmtLatency(s.ttft_ms, t) })}
          </span>
        )}
        <span>{t('spans.offset', { time: fmtLatency(offset, t) })}</span>
      </p>
      {failed && s.type === 'llm' && <p className="error-banner">{t('trace.apiErrorBody', { type: s.error_type ? t('errorType.' + s.error_type) : '' })}</p>}
      <div className="tabs" role="tablist">
        <button type="button" role="tab" aria-selected={tab === 'io'} onClick={() => setTab('io')}>
          {t('trace.tab.io')}
        </button>
        <button type="button" role="tab" aria-selected={tab === 'facts'} onClick={() => setTab('facts')}>
          {t('trace.tab.facts')}
        </button>
      </div>
      {tab === 'io' ? (
        <Block res={res} what={t('block.spanText')} skeleton={<LinesSkeleton />} minHeight={80}>
          {c => <SpanIO span={s} text={c} agent={agent} />}
        </Block>
      ) : (
        <dl className="facts span-facts">
          <dt>{t('trace.fact.type')}</dt>
          <dd>{s.type === 'llm' ? t('span.llm') : t('toolKind.' + s.kind)}</dd>
          <dt>{t('trace.fact.start')}</dt>
          <dd>{fmtFullDateTime(s.started_at, lang)}</dd>
          <dt>{t('drawer.col.duration')}</dt>
          <dd>{s.duration_ms == null ? t('span.noTime') : fmtLatency(s.duration_ms, t)}</dd>
          {s.ttft_ms != null && (
            <>
              <dt>{t('trace.fact.ttft')}</dt>
              <dd>{fmtLatency(s.ttft_ms, t)}</dd>
            </>
          )}
          {s.tokens && (
            <>
              <dt>{t('measure.tokens')}</dt>
              <dd>
                {t('trace.fact.tokens', { input: fmtTok(s.tokens.input), read: fmtTok(s.tokens.cache_read), write: fmtTok(s.tokens.cache_write), output: fmtTok(s.tokens.output) })}
              </dd>
            </>
          )}
          {s.result_chars != null && s.type === 'tool' && (
            <>
              <dt>{t('trace.fact.result')}</dt>
              <dd>{t('trace.fact.chars', { n: fmtInt(s.result_chars) })}</dd>
            </>
          )}
          <dt>ID</dt>
          <dd className="mono">{s.id}</dd>
        </dl>
      )}
    </section>
  );
}

function SpanIO({ span: s, text: c, agent }: { span: Span; text: SpanText; agent: string }) {
  const { t } = useI18n();
  if (!c.available) return <p className="muted span-none">{t('trace.textGone')}</p>;
  const flags = [c.redacted > 0 ? t('session.redacted', { n: c.redacted }) : '', c.input_truncated || c.output_truncated ? t('content.truncated') : ''].filter(Boolean);
  return (
    <div className="span-io">
      <h3>{t('trace.input')}</h3>
      {s.type === 'llm' ? (
        <p className="muted">{t('trace.llmInput')}</p>
      ) : c.input ? (
        <pre className="io-text">{c.input}</pre>
      ) : (
        <p className="muted">{t('trace.empty')}</p>
      )}
      <h3>{t('trace.output')}</h3>
      {c.output ? <pre className={s.type === 'llm' ? 'io-text prose' : 'io-text'}>{c.output}</pre> : <p className="muted">{s.type === 'tool' && s.ok == null ? t('trace.noResult') : t('trace.empty')}</p>}
      {c.calls.length > 0 && (
        <p className="io-calls">
          {t('trace.calls')}
          {c.calls.map((name, i) => (
            <span key={i} className="tag mono">
              {name}
            </span>
          ))}
        </p>
      )}
      {s.type === 'llm' && agent === 'codex' && <p className="foot-note">{t('trace.codexWindow')}</p>}
      {flags.length > 0 && <p className="foot-note">{flags.join(' ')}</p>}
    </div>
  );
}
