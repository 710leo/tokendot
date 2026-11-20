import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block, ErrorBlock } from '../../components/Block';
import { Dot, Field, Segmented, Select } from '../../components/controls';
import { ChartSkeleton, TableSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import type { Series, Summary, TableRow, TokenType, Totals } from '../../lib/api-types';
import { OTHER_KEY, slotColor, slotsFor } from '../../lib/colors';
import { fmtDay, fmtPct, fmtUSD } from '../../lib/format';
import { AGENTS, GROUPS, ORIGINS, RANGES, TOKEN_TYPES, type HashState, type UsageGroup } from '../../lib/hash';
import { hasUsage, isAdditive } from '../../lib/metrics';
import { comparable, earliestData, previousFrom } from '../../lib/compare';
import { dayKey, lastDays, timeZone } from '../../lib/time';
import { EmptyState, scopeEmptyText } from '../EmptyState';
import { groupName, measureView } from './measures';
import { Tiles } from './Tiles';
import { UsageTable } from './UsageTable';

interface Grouped<T> {
  group: UsageGroup;
  data: T;
}

function colorsFor(group: UsageGroup, keys: string[]): (key: string) => string {
  const slots = slotsFor(group, keys);
  return key => slotColor(slots.has(key) ? slots.get(key) : -1);
}

export function UsagePage({ state, update }: { state: HashState; update: Update }) {
  const { t, lang } = useI18n();
  const { status } = useLive();
  const { from, to } = lastDays(state.range);
  const scope: Params = { from, to, agent: state.agent, origin: state.origin };
  const scopeKey = JSON.stringify(scope);
  const ttype: TokenType = state.measure === 'tokens' ? state.ttype : '';
  const seriesParams: Params = { ...scope, measure: state.measure, group: state.group, bucket: 'day', token_type: ttype, tz: timeZone() };

  const summary = useResource<Summary>('summary' + scopeKey, s => apiGet('/usage/summary', scope, s));
  // Each result carries the group it was fetched for. While a new group loads,
  // the previous result stays on screen, and its keys must be named and
  // colored as what they are, not as keys of the newly selected group.
  const group = state.group;
  const series = useResource<Grouped<Series>>('series' + JSON.stringify(seriesParams), s => apiGet<Series>('/usage/series', seriesParams, s).then(data => ({ group, data })));
  const table = useResource<Grouped<TableRow[]>>('table' + scopeKey + group, s => apiGet<TableRow[]>('/usage/table', { ...scope, group }, s).then(data => ({ group, data })));

  // Comparing with a period the agents' files no longer cover would only show a huge, meaningless ratio.
  const canCompare = comparable(previousFrom(from, to), earliestData(status?.overview.agents, state.agent));

  const view = measureView(state.measure, t);
  const filtered = !!(state.agent || state.origin);

  // Colors follow the chart's groups. Table rows folded into "other" in the
  // chart get its gray, so a color never means two different things.
  const chartColor = series.data && colorsFor(series.data.group, series.data.data.series.map(x => x.key));
  const tableColor =
    table.data && (series.data?.group === table.data.group ? chartColor! : colorsFor(table.data.group, table.data.data.slice(0, 8).map(r => r.key)));

  const chartSeries: ChartSeries[] = series.data
    ? series.data.data.series.map(x => ({
        key: x.key,
        name: groupName(series.data!.group, x.key, x.name, t),
        color: chartColor!(x.key),
        values: x.values,
      }))
    : [];
  const scopeEmpty = (series.data && series.data.data.series.length === 0) || (summary.data && !hasUsage(summary.data.current));
  const measureEmpty = chartSeries.every(x => x.values.every(v => v == null || v === 0));

  const pickDay = (i: number) => {
    const ts = series.data?.data.buckets[i];
    if (ts != null) update({ page: 'sessions', day: dayKey(ts), session: '' }, { push: true });
  };

  const chartTitle = t('usage.chartTitle', { measure: t('axis.' + state.measure), by: t('groupBy.' + state.group) });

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
              <Select testId="group" value={state.group} onChange={v => update({ group: v })} options={GROUPS.map(g => ({ value: g, label: t('group.' + g) }))} />
            </Field>
            <Segmented
              label={t('usage.range')}
              value={state.range}
              onChange={v => update({ range: v })}
              options={RANGES.map(r => ({ value: r, label: t('usage.days', { n: r }) }))}
            />
          </div>
        </div>
      </div>
      <p className="sub" data-testid="range-sub">
        {t('usage.rangeSub', { from: fmtDay(from, lang), to: fmtDay(to - 1, lang) })}
      </p>
      {summary.data && <ScopeNote total={summary.data.current} stale={summary.stale} />}

      <Tiles comparable={canCompare} stale={summary.stale} summary={summary.data} loading={summary.skeleton} range={state.range} measure={state.measure} onPick={m => update({ measure: m })} />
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
        </div>
        {chartSeries.length > 1 && !scopeEmpty && (
          <div className={series.stale ? 'legend stale' : 'legend'}>
            {chartSeries.map(x => (
              <span key={x.key} title={x.key === OTHER_KEY ? series.data?.data.other?.map(n => groupName(series.data!.group, '', n, t)).join(', ') : undefined}>
                <Dot color={x.color} />
                {x.name}
              </span>
            ))}
          </div>
        )}
      </div>

      <Block res={series} what={t('block.chart')} skeleton={<ChartSkeleton />} minHeight={254}>
        {({ data }) =>
          scopeEmpty ? (
            <EmptyState>{scopeEmptyText(t, status, filtered)}</EmptyState>
          ) : measureEmpty ? (
            <EmptyState>{t('empty.measure.' + state.measure)}</EmptyState>
          ) : (
            <Chart
              buckets={data.buckets}
              series={chartSeries}
              line={!isAdditive(state.measure)}
              integer={view.integer}
              fmt={view.fmt}
              tick={view.tick}
              ariaLabel={t('chart.aria', { title: chartTitle, n: data.buckets.length })}
              onPick={pickDay}
              lang={lang}
              t={t}
            />
          )
        }
      </Block>

      <Block res={table} what={t('block.table')} skeleton={<TableSkeleton />}>
        {({ group: g, data: rows }) =>
          rows.length === 0 ? null : <UsageTable rows={rows} total={summary.data?.current} group={g} measure={state.measure} ttype={ttype} colorOf={tableColor!} />
        }
      </Block>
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
