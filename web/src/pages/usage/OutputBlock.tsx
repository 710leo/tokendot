import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Dot } from '../../components/controls';
import { ChartSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import type { Bucket, OutputStats } from '../../lib/api-types';
import { delta, type DeltaRule } from '../../lib/delta';
import { fmtInt, fmtTokTick, fmtUSD } from '../../lib/format';
import { dayKey, timeZone } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { outputRatios } from './output';
import { Num, Nums, StatBlock } from './StatBlock';

/**
 * Added and removed lines are two sides of one change, neither good nor bad,
 * so not green and red: the first data color and a pink, validated as
 * adjacent stack segments in both themes.
 */
const ADDED = 'var(--s1)';
const REMOVED = 'var(--s5)';
/** More output is not better or worse in itself: changes are stated, not colored. */
const NEUTRAL: DeltaRule = { polarity: false, kind: 'ratio' };

/**
 * What the money bought in changes (usage-redesign.md §5.2): the lines the
 * agents added and removed in each bucket, stacked so a column is the lines
 * changed, the commits and PRs their commands made, and the scope's whole
 * cost divided by both.
 */
export function OutputBlock({ scope, bucket, cost, prevCost, canCompare, range, update }: {
  scope: Params;
  bucket: Bucket;
  /** The section's cost and the previous period's, from the heads. */
  cost: number | undefined;
  prevCost: number | undefined;
  canCompare: boolean;
  range: string;
  update: Update;
}) {
  const { t, lang } = useI18n();
  const params: Params = { ...scope, bucket, tz: timeZone() };
  const res = useResource<OutputStats & { bucket: Bucket }>('output' + JSON.stringify(params), s =>
    apiGet<OutputStats>('/stats/output', params, s).then(d => ({ ...d, bucket })),
  );
  const pickDay = (i: number) => {
    const ts = res.data?.buckets[i];
    if (ts != null) update({ page: 'sessions', day: dayKey(ts), session: '' }, { push: true });
  };

  return (
    <StatBlock id="output" title={t('stats.output.title')} note={t('stats.output.note')} wide>
      <Block res={res} what={t('block.output')} skeleton={<ChartSkeleton height={200} />} minHeight={260}>
        {data => {
          const cur = data.current;
          const prev = data.previous;
          if (!cur.edit_calls && !cur.lines_added && !cur.lines_removed && !cur.commits && !cur.prs) return <EmptyState>{t('stats.output.none')}</EmptyState>;
          const ratio = outputRatios(cost, cur);
          const before = outputRatios(prevCost, prev);
          // A change is stated only where both periods have a value: a ratio that appears is not "new".
          const change = (a: number | null, b: number | null) => (canCompare && a != null && b != null ? delta(a, b, NEUTRAL, t) : null);
          const series: ChartSeries[] = [
            { key: 'added', name: t('stats.output.added'), color: ADDED, values: data.lines_added },
            { key: 'removed', name: t('stats.output.removed'), color: REMOVED, values: data.lines_removed },
          ];
          const why = (v: number | null, none: string) => (v == null && cost != null ? t(none) : undefined);
          return (
            <>
              <Nums
                legend={
                  <div className="legend">
                    {series.map(x => (
                      <span key={x.key}>
                        <Dot color={x.color} />
                        {x.name}
                      </span>
                    ))}
                  </div>
                }
              >
                <Num
                  testId="output-lines"
                  label={t('stats.output.lines')}
                  value={`+${fmtInt(cur.lines_added)} / −${fmtInt(cur.lines_removed)}`}
                  delta={change(cur.lines_added + cur.lines_removed, prev.lines_added + prev.lines_removed)}
                  range={range}
                />
                <Num testId="output-commits" label={t('stats.output.commits')} value={fmtInt(cur.commits)} delta={change(cur.commits, prev.commits)} range={range} />
                <Num testId="output-prs" label={t('stats.output.prs')} value={fmtInt(cur.prs)} delta={change(cur.prs, prev.prs)} range={range} />
              </Nums>
              {/* The ratios on a line of their own: what the period's cost comes to per unit of output. */}
              <Nums>
                <Num
                  testId="cost-per-commit"
                  label={t('stats.output.perCommit')}
                  value={fmtUSD(ratio.perCommit)}
                  title={why(ratio.perCommit, 'stats.output.noCommits')}
                  delta={change(ratio.perCommit, before.perCommit)}
                  range={range}
                />
                <Num
                  testId="cost-per-klines"
                  label={t('stats.output.perKLines')}
                  value={fmtUSD(ratio.perKLines)}
                  title={why(ratio.perKLines, 'stats.output.noLines')}
                  delta={change(ratio.perKLines, before.perKLines)}
                  range={range}
                />
              </Nums>
              <Chart
                buckets={data.buckets}
                bucket={data.bucket}
                series={series}
                line={false}
                integer
                height={200}
                fmt={v => fmtInt(v)}
                tick={fmtTokTick}
                gapTip={t('stats.output.gap')}
                tipExtra={i => <div className="tip-note">{t('stats.output.tip', { commits: fmtInt(data.commits[i]), prs: fmtInt(data.prs[i]) })}</div>}
                ariaLabel={t(data.bucket === 'day' ? 'chart.aria' : 'chart.ariaSlots', { title: t('stats.output.chartTitle'), n: data.buckets.length })}
                onPick={pickDay}
                lang={lang}
                t={t}
              />
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
