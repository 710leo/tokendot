import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Dot, Field, Segmented, Select } from '../../components/controls';
import { ChartSkeleton, TableSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import type { Bucket, Series, SpanStats } from '../../lib/api-types';
import { OTHER_KEY } from '../../lib/colors';
import { SPAN_BYS, SPAN_STATS, TABLE_VIEWS, type HashState } from '../../lib/hash';
import { dayKey, timeZone } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { BucketTable } from './BucketTable';
import { colorsFor, type Split } from './colors';
import { dimName, measureView, type Dim } from './measures';
import { SpanTable } from './SpanTable';
import { Nums, StatBlock } from './StatBlock';

/**
 * How long each step takes: one percentile line per span type or name on a
 * log axis, and the spans as a table with the turns below for comparison.
 * The chart and table come from the span endpoints, not from a usage group.
 */
export function LatencyBlock({ state, update, scope, bucket }: { state: HashState; update: Update; scope: Params; bucket: Bucket }) {
  const { t, lang } = useI18n();
  const view = measureView('latency', t);
  const dim: Dim = `span:${state.by}`;
  const params: Params = { ...scope, by: state.by, stat: state.stat, bucket, tz: timeZone() };
  const series = useResource<Split<Series> & { bucket: Bucket }>('spanseries' + JSON.stringify(params), s =>
    apiGet<Series>('/usage/spans/series', params, s).then(data => ({ dim, bucket, data })),
  );
  const byTime = state.view === 'time';
  const spans = useResource<Split<SpanStats>>(byTime ? null : 'spans' + JSON.stringify(scope) + state.by, s =>
    apiGet<SpanStats>('/usage/spans', { ...scope, by: state.by }, s).then(data => ({ dim, data })),
  );

  // Colors follow the chart's lines; spans beyond its eight lines get gray.
  const chartColor = series.data && colorsFor(series.data.dim, series.data.data.series.map(x => x.key));
  const spanColor =
    spans.data && (series.data?.dim === spans.data.dim ? chartColor! : colorsFor(spans.data.dim, spans.data.data.spans.map(r => r.key).slice(0, 8)));
  const chartSeries: ChartSeries[] = series.data
    ? series.data.data.series.map(x => ({ key: x.key, name: dimName(series.data!.dim, x.key, x.name, t), color: chartColor!(x.key), values: x.values }))
    : [];
  const otherNames = series.data?.data.other?.map(n => dimName(series.data!.dim, '', n, t)).join(', ');
  const empty = chartSeries.every(x => x.values.every(v => v == null || v === 0));
  const chartTitle = t('usage.chartTitle', { measure: t('axis.latency', { stat: t('stat.' + state.stat) }), by: t('spanBy.' + state.by) });
  const pickDay = (i: number) => {
    const ts = series.data?.data.buckets[i];
    if (ts != null) update({ page: 'sessions', day: dayKey(ts), session: '' }, { push: true });
  };

  const tools = (
    <>
      <Field label={t('filter.group')}>
        <Select testId="span-by" value={state.by} onChange={v => update({ by: v })} options={SPAN_BYS.map(b => ({ value: b, label: t('spanLevel.' + b) }))} />
      </Field>
      <Select label={t('usage.stat')} testId="span-stat" value={state.stat} onChange={v => update({ stat: v })} options={SPAN_STATS.map(x => ({ value: x, label: t('stat.' + x) }))} />
    </>
  );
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
    <StatBlock id="latency" title={t('stats.latency.title')} tools={tools} wide>
      <Nums legend={legend}>
        <span className="chart-title">{chartTitle}</span>
      </Nums>
      <Block res={series} what={t('block.chart')} skeleton={<ChartSkeleton />} minHeight={254}>
        {({ data, bucket: drawn }) =>
          empty ? (
            <EmptyState>{t('empty.measure.latency')}</EmptyState>
          ) : (
            <Chart
              buckets={data.buckets}
              bucket={drawn}
              series={chartSeries}
              line
              log
              integer={false}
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
      <div className="table-head">
        <Segmented
          label={t('usage.tableView')}
          value={state.view}
          onChange={v => update({ view: v })}
          options={TABLE_VIEWS.map(v => ({ value: v, label: t(v === 'total' ? 'usage.view.total' : 'usage.view.' + bucket) }))}
        />
      </div>
      {byTime ? (
        series.data &&
        !series.error &&
        !empty && (
          <div className={series.stale ? 'stale' : undefined}>
            <BucketTable buckets={series.data.data.buckets} bucket={series.data.bucket} series={chartSeries} fmt={view.fmt} additive={false} otherNames={otherNames} onPick={pickDay} />
          </div>
        )
      ) : (
        <Block res={spans} what={t('block.table')} skeleton={<TableSkeleton />}>
          {({ dim: d, data }) => (data.spans.length === 0 ? null : <SpanTable stats={data} byName={d === 'span:name'} colorOf={spanColor!} />)}
        </Block>
      )}
    </StatBlock>
  );
}
