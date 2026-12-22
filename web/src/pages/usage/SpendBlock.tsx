import type { ReactNode } from 'react';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource, type Resource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Dot, FilterChip, Segmented } from '../../components/controls';
import { ChartSkeleton, TableSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import type { Bucket, Series, Summary, TableRow } from '../../lib/api-types';
import { OTHER_KEY } from '../../lib/colors';
import { bucketSessions, TABLE_VIEWS, type HashState, type UsageGroup } from '../../lib/hash';
import { isAdditive, type UsageMeasure } from '../../lib/metrics';
import { timeZone } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { BucketTable } from './BucketTable';
import { drillPatch } from './drill';
import { colorsFor, type Split } from './colors';
import { dimName, measureView } from './measures';
import { Nums, StatBlock } from './StatBlock';
import { UsageTable, type Drill } from './UsageTable';

export function useUsageTable(scope: Params, group: UsageGroup, enabled = true): Resource<Split<TableRow[]>> {
  return useResource<Split<TableRow[]>>(enabled ? 'table' + JSON.stringify(scope) + group : null, s =>
    apiGet<TableRow[]>('/usage/table', { ...scope, group }, s).then(data => ({ dim: group, data })),
  );
}

/**
 * A measure over time split by a group, as stacked columns, with the same
 * numbers below as a table by group or by bucket. A row that can be a filter
 * narrows the page to it; a column or bucket row opens that day's sessions.
 * The cost section draws cost or tokens with it, the quality section errors.
 */
export function SpendBlock({ id, title, tools, note, state, update, scope, bucket, measure, group, summary, filterTable }: {
  id: string;
  title: string;
  tools: ReactNode;
  note: ReactNode;
  state: HashState;
  update: Update;
  scope: Params;
  bucket: Bucket;
  measure: Exclude<UsageMeasure, 'latency'>;
  group: UsageGroup;
  /** The scope total, for the table's last row. */
  summary: Summary | undefined;
  /** The filter already loads this exact table when its own dimension is unrestricted. */
  filterTable?: Resource<Split<TableRow[]>>;
}) {
  const { t, lang } = useI18n();
  const view = measureView(measure, t);
  const seriesParams: Params = { ...scope, measure, group, bucket, tz: timeZone() };
  // Each result carries the group it was fetched for. While a new one loads,
  // the previous result stays on screen, and its keys must be named and
  // colored as what they are, not as keys of the newly selected group.
  const series = useResource<Split<Series> & { bucket: Bucket }>('series' + JSON.stringify(seriesParams), s =>
    apiGet<Series>('/usage/series', seriesParams, s).then(data => ({ dim: group, bucket, data })),
  );
  // The table by bucket is drawn from the series; the totals table loads only when shown.
  const byTime = state.view === 'time';
  const ownTable = useUsageTable(scope, group, !byTime && !filterTable);
  const table = filterTable ?? ownTable;

  // Colors follow the chart's groups. Table rows the chart does not draw (its
  // "other") get gray, so a color never means two different things.
  const chartColor = series.data && colorsFor(series.data.dim, series.data.data.series.map(x => x.key));
  const tableColor =
    table.data && (series.data?.dim === table.data.dim ? chartColor! : colorsFor(table.data.dim, table.data.data.map(r => r.key).slice(0, 8)));
  const chartSeries: ChartSeries[] = series.data
    ? series.data.data.series.map(x => ({ key: x.key, name: dimName(series.data!.dim, x.key, x.name, t), color: chartColor!(x.key), values: x.values }))
    : [];
  const otherNames = series.data?.data.other?.map(n => dimName(series.data!.dim, '', n, t)).join(', ');
  const empty = chartSeries.every(x => x.values.every(v => v == null || v === 0));
  const chartTitle = t('usage.chartTitle', { measure: t('axis.' + measure), by: t('groupBy.' + group) });

  const pickBucket = (i: number) => {
    const ts = series.data?.data.buckets[i];
    if (ts != null) update(bucketSessions(ts, series.data!.bucket), { push: true });
  };
  // Each step down is a history entry, so Back steps up again.
  const drillOf = (g: UsageGroup) => (key: string): Drill | null => {
    const patch = drillPatch(state, g, key);
    return patch ? { by: patch.group!, go: () => update(patch, { push: true }) } : null;
  };

  const legend =
    chartSeries.length > 1 && !empty ? (
      <div className={series.stale ? 'legend stale' : 'legend'}>
        {chartSeries.map(x => (
          <span key={x.key} title={x.key === OTHER_KEY ? otherNames : undefined}>
            <Dot color={x.color} />
            {x.name}
          </span>
        ))}
      </div>
    ) : undefined;

  return (
    <StatBlock id={id} title={title} tools={tools} note={note} wide>
      {/* The total and its change are the section head's numbers; only the legend is left on this line. */}
      {legend && <Nums legend={legend}>{null}</Nums>}
      <Block res={series} what={t('block.chart')} skeleton={<ChartSkeleton />} minHeight={254}>
        {({ data, bucket: drawn }) =>
          empty ? (
            <EmptyState>{t('empty.measure.' + measure)}</EmptyState>
          ) : (
            <Chart
              buckets={data.buckets}
              bucket={drawn}
              series={chartSeries}
              line={false}
              integer={view.integer}
              fmt={view.fmt}
              tick={view.tick}
              ariaLabel={t(drawn === 'day' ? 'chart.aria' : 'chart.ariaSlots', { title: chartTitle, n: data.buckets.length })}
              onPick={pickBucket}
              lang={lang}
              t={t}
            />
          )
        }
      </Block>
      <div className="table-head">
        <Segmented
          label={t('usage.tableView')}
          value={state.view}
          onChange={v => update({ view: v })}
          options={TABLE_VIEWS.map(v => ({ value: v, label: t(v === 'total' ? 'usage.view.total' : 'usage.view.' + bucket) }))}
        />
      </div>
      {byTime ? (
        // The chart's own data: its block already shows the loading and error states.
        series.data &&
        !series.error &&
        !empty && (
          <div className={series.stale ? 'stale' : undefined}>
            <BucketTable
              buckets={series.data.data.buckets}
              bucket={series.data.bucket}
              series={chartSeries}
              fmt={view.fmt}
              additive={isAdditive(measure)}
              otherNames={otherNames}
              onPick={pickBucket}
            />
          </div>
        )
      ) : (
        <Block res={table} what={t('block.table')} skeleton={<TableSkeleton />}>
          {({ dim: g, data: rows }) =>
            rows.length === 0 ? null : (
              <UsageTable rows={rows} total={summary?.current} group={g as UsageGroup} measure={measure} colorOf={tableColor!} drillOf={drillOf(g as UsageGroup)} />
            )
          }
        </Block>
      )}
    </StatBlock>
  );
}

/** The group select of a block: the groups it offers, named. */
export function GroupSelect({ groups, value, onChange }: { groups: readonly UsageGroup[]; value: UsageGroup; onChange: (g: UsageGroup) => void }) {
  const { t } = useI18n();
  return (
    <FilterChip name={t('filter.group')} testId="group" value={value} onChange={onChange} options={groups.map(g => ({ value: g, label: t('group.' + g) }))} />
  );
}
