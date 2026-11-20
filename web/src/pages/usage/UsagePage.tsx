import { useEffect, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block, ErrorBlock } from '../../components/Block';
import { Dot, Field, Segmented, Select } from '../../components/controls';
import { ChartSkeleton, TableSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import type { Bucket, Series, SpanStats, Summary, TableRow, TokenType, Totals } from '../../lib/api-types';
import { OTHER_KEY, slotColor, slotsFor } from '../../lib/colors';
import { fmtDay, fmtDayTime, fmtPct, fmtUSD } from '../../lib/format';
import { AGENTS, GROUPS, ORIGINS, RANGES, SPAN_BYS, SPAN_STATS, TOKEN_TYPES, type HashState, type UsageGroup } from '../../lib/hash';
import { hasUsage, isAdditive } from '../../lib/metrics';
import { comparable, earliestData, previousFrom } from '../../lib/compare';
import { BUCKET_MS, dayKey, rangeHours, rangeSpan, timeZone } from '../../lib/time';
import { EmptyState, scopeEmptyText } from '../EmptyState';
import { dimName, measureView, rangeLabel, type Dim } from './measures';
import { SpanTable } from './SpanTable';
import { Tiles } from './Tiles';
import { UsageTable } from './UsageTable';

/** A result with the dimension it was fetched for. */
interface Split<T> {
  dim: Dim;
  data: T;
}

/**
 * Renders again each time the clock passes a multiple of `step`, so a range
 * of hours keeps rolling while no new data arrives. 0 turns it off.
 */
function useClock(step: number): void {
  const [, setTurn] = useState(0);
  useEffect(() => {
    if (!step) return;
    const id = setTimeout(() => setTurn(n => n + 1), step - (Date.now() % step) + 50);
    return () => clearTimeout(id);
  });
}

function colorsFor(dim: Dim, keys: string[]): (key: string) => string {
  const slots = slotsFor(dim, keys);
  return key => slotColor(slots.has(key) ? slots.get(key) : -1);
}

export function UsagePage({ state, update }: { state: HashState; update: Update }) {
  const { t, lang } = useI18n();
  const { status } = useLive();
  const { from, to, bucket } = rangeSpan(state.range);
  const hours = rangeHours(state.range);
  useClock(hours ? BUCKET_MS[bucket] : 0);
  const scope: Params = { from, to, agent: state.agent, origin: state.origin };
  const scopeKey = JSON.stringify(scope);
  const ttype: TokenType = state.measure === 'tokens' ? state.ttype : '';
  // The latency view is about spans: its chart and table come from the span
  // endpoints and are split by span type or name, not by a usage group.
  const latency = state.measure === 'latency';
  const dim: Dim = latency ? `span:${state.by}` : state.group;
  const seriesPath = latency ? '/usage/spans/series' : '/usage/series';
  const seriesParams: Params = latency
    ? { ...scope, by: state.by, stat: state.stat, bucket, tz: timeZone() }
    : { ...scope, measure: state.measure, group: state.group, bucket, token_type: ttype, tz: timeZone() };

  const summary = useResource<Summary>('summary' + scopeKey, s => apiGet('/usage/summary', scope, s));
  // Each result carries the dimension it was fetched for. While a new one
  // loads, the previous result stays on screen, and its keys must be named and
  // colored as what they are, not as keys of the newly selected dimension.
  const series = useResource<Split<Series> & { bucket: Bucket }>('series' + seriesPath + JSON.stringify(seriesParams), s =>
    apiGet<Series>(seriesPath, seriesParams, s).then(data => ({ dim, bucket, data })),
  );
  const group = state.group;
  const table = useResource<Split<TableRow[]>>(latency ? null : 'table' + scopeKey + group, s =>
    apiGet<TableRow[]>('/usage/table', { ...scope, group }, s).then(data => ({ dim: group, data })),
  );
  const spans = useResource<Split<SpanStats>>(latency ? 'spans' + scopeKey + state.by : null, s =>
    apiGet<SpanStats>('/usage/spans', { ...scope, by: state.by }, s).then(data => ({ dim, data })),
  );

  // Comparing with a period the agents' files no longer cover would only show a huge, meaningless ratio.
  const canCompare = comparable(previousFrom(from, to), earliestData(status?.overview.agents, state.agent));

  const view = measureView(state.measure, t);
  const filtered = !!(state.agent || state.origin);

  // Colors follow the chart's groups. Table rows the chart does not draw (its
  // "other", or the spans beyond its eight lines) get gray, so a color never
  // means two different things.
  const chartColor = series.data && colorsFor(series.data.dim, series.data.data.series.map(x => x.key));
  const colorLike = (res: Split<unknown>, keys: string[]) => (series.data?.dim === res.dim ? chartColor! : colorsFor(res.dim, keys.slice(0, 8)));
  const tableColor = table.data && colorLike(table.data, table.data.data.map(r => r.key));
  const spanColor = spans.data && colorLike(spans.data, spans.data.data.spans.map(r => r.key));

  const chartSeries: ChartSeries[] = series.data
    ? series.data.data.series.map(x => ({
        key: x.key,
        name: dimName(series.data!.dim, x.key, x.name, t),
        color: chartColor!(x.key),
        values: x.values,
      }))
    : [];
  // A scope with usage can still have no span with a known duration, so the
  // latency chart is empty by its measure, not by its scope.
  const scopeEmpty = (!latency && series.data && series.data.data.series.length === 0) || (summary.data && !hasUsage(summary.data.current));
  const measureEmpty = chartSeries.every(x => x.values.every(v => v == null || v === 0));

  const pickDay = (i: number) => {
    const ts = series.data?.data.buckets[i];
    if (ts != null) update({ page: 'sessions', day: dayKey(ts), session: '' }, { push: true });
  };

  const chartTitle = latency
    ? t('usage.chartTitle', { measure: t('axis.latency', { stat: t('stat.' + state.stat) }), by: t('spanBy.' + state.by) })
    : t('usage.chartTitle', { measure: t('axis.' + state.measure), by: t('groupBy.' + state.group) });

  return (
    <>
      <div className="head">
        <h1 tabIndex={-1}>{t('nav.usage')}</h1>
        <div className="tools">
          <div className="tool-group">
            <Field label={t('filter.agent')}>
              <Select
                testId="filter-agent"
                value={state.agent}
                onChange={v => update({ agent: v })}
                options={[{ value: '' as const, label: t('filter.all') }, ...AGENTS.map(a => ({ value: a, label: t('agent.' + a) }))]}
              />
            </Field>
            <Field label={t('filter.origin')}>
              <Select
                testId="filter-origin"
                value={state.origin}
                onChange={v => update({ origin: v })}
                options={[{ value: '' as const, label: t('filter.all') }, ...ORIGINS.map(o => ({ value: o, label: t('origin.' + o) }))]}
              />
            </Field>
          </div>
          <div className="tool-group">
            <Field label={t('filter.group')}>
              {latency ? (
                <Select testId="span-by" value={state.by} onChange={v => update({ by: v })} options={SPAN_BYS.map(b => ({ value: b, label: t('spanLevel.' + b) }))} />
              ) : (
                <Select testId="group" value={state.group} onChange={v => update({ group: v })} options={GROUPS.map(g => ({ value: g, label: t('group.' + g) }))} />
              )}
            </Field>
            <Segmented
              label={t('usage.range')}
              value={state.range}
              onChange={v => update({ range: v })}
              options={RANGES.map(r => ({ value: r, label: rangeLabel(r, t) }))}
            />
          </div>
        </div>
      </div>
      <p className="sub" data-testid="range-sub">
        {hours
          ? t('usage.rangeSub', { from: fmtDayTime(from, lang), to: fmtDayTime(to, lang) })
          : t('usage.rangeSub', { from: fmtDay(from, lang), to: fmtDay(to - 1, lang) })}
      </p>
      {summary.data && <ScopeNote total={summary.data.current} stale={summary.stale} />}

      <Tiles comparable={canCompare} stale={summary.stale} summary={summary.data} loading={summary.skeleton} range={rangeLabel(state.range, t)} measure={state.measure} onPick={m => update({ measure: m })} />
      {summary.error && <ErrorBlock what={t('block.summary')} error={summary.error} onRetry={summary.retry} />}

      <div className="chart-head">
        <div className="tool-group">
          <span className="chart-title">{chartTitle}</span>
          {state.measure === 'tokens' && (
            <Select
              label={t('usage.tokenType')}
              testId="token-type"
              value={state.ttype}
              onChange={v => update({ ttype: v })}
              options={TOKEN_TYPES.map(tt => ({ value: tt, label: tt ? t('ttype.' + tt) : t('ttype.all') }))}
            />
          )}
          {latency && (
            <Select
              label={t('usage.stat')}
              testId="span-stat"
              value={state.stat}
              onChange={v => update({ stat: v })}
              options={SPAN_STATS.map(x => ({ value: x, label: t('stat.' + x) }))}
            />
          )}
        </div>
        {chartSeries.length > 1 && !scopeEmpty && (
          <div className={series.stale ? 'legend stale' : 'legend'}>
            {chartSeries.map(x => (
              <span key={x.key} title={x.key === OTHER_KEY ? series.data?.data.other?.map(n => dimName(series.data!.dim, '', n, t)).join(', ') : undefined}>
                <Dot color={x.color} />
                {x.name}
              </span>
            ))}
          </div>
        )}
      </div>

      <Block res={series} what={t('block.chart')} skeleton={<ChartSkeleton />} minHeight={254}>
        {({ data, bucket: drawn }) =>
          scopeEmpty ? (
            <EmptyState>{scopeEmptyText(t, status, filtered)}</EmptyState>
          ) : measureEmpty ? (
            <EmptyState>{t('empty.measure.' + state.measure)}</EmptyState>
          ) : (
            <Chart
              buckets={data.buckets}
              bucket={drawn}
              series={chartSeries}
              line={!isAdditive(state.measure)}
              log={latency}
              integer={view.integer}
              fmt={view.fmt}
              tick={view.tick}
              ariaLabel={t(drawn === 'day' ? 'chart.aria' : 'chart.ariaSlots', { title: chartTitle, n: data.buckets.length })}
              onPick={pickDay}
              lang={lang}
              t={t}
            />
          )
        }
      </Block>

      {latency ? (
        <Block res={spans} what={t('block.table')} skeleton={<TableSkeleton />}>
          {({ dim: d, data }) => (data.spans.length === 0 ? null : <SpanTable stats={data} byName={d === 'span:name'} colorOf={spanColor!} />)}
        </Block>
      ) : (
        <Block res={table} what={t('block.table')} skeleton={<TableSkeleton />}>
          {({ dim: g, data: rows }) =>
            rows.length === 0 ? null : <UsageTable rows={rows} total={summary.data?.current} group={g as UsageGroup} measure={state.measure} ttype={ttype} colorOf={tableColor!} />
          }
        </Block>
      )}
    </>
  );
}

/**
 * What the cost includes beyond logged requests, and what it cannot include
 * (implementation-plan.md §1.1, §6). Silent when there is nothing to say.
 */
function ScopeNote({ total, stale }: { total: Totals; stale: boolean }) {
  const { t } = useI18n();
  const parts: string[] = [];
  if (total.advisor_cost_usd > 0) parts.push(t('scope.advisor', { cost: fmtUSD(total.advisor_cost_usd), pct: fmtPct(total.advisor_cost_usd, total.cost_usd) }));
  if (total.unrecorded_cost_usd > 0) parts.push(t('scope.unrecorded', { cost: fmtUSD(total.unrecorded_cost_usd), pct: fmtPct(total.unrecorded_cost_usd, total.cost_usd) }));
  const sentences: string[] = [];
  if (parts.length) sentences.push(t('scope.includes', { parts: parts.join(t('scope.sep')) }));
  if (total.unpriced_requests > 0) sentences.push(t('scope.unpriced', { n: total.unpriced_requests }));
  if (!sentences.length) return null;
  return (
    <p className={stale ? 'sub scope-note stale' : 'sub scope-note'} data-testid="scope-note">
      {sentences.join(t('scope.sentenceSep'))}
    </p>
  );
}
