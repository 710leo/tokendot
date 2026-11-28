import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { ChartSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import type { Bucket, LimitStats } from '../../lib/api-types';
import { fmtDayTime, windowName } from '../../lib/format';
import type { FitScale } from '../../lib/scale';
import { niceScale } from '../../lib/scale';
import { timeZone } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { colorsFor } from './colors';
import { Num, Nums, StatBlock } from './StatBlock';

const fmtLimit = (v: number) => Math.round(v) + '%';

/** Always 0 to 100%, so the lines read against the cap; a reading over the cap widens it. */
function limitScale(max: number): FitScale {
  return max > 100 ? { lo: 0, ...niceScale(max, true) } : { lo: 0, top: 100, ticks: [0, 25, 50, 75, 100] };
}

/**
 * How close each plan-limit window came to its cap: the highest share in use
 * in each bucket, one line per agent and window (implementation-plan.md
 * §16.18). The agent picks the color and a window of a day or more is dashed.
 * Limits belong to the account, so only the agent filter applies; `ignored`
 * says another filter is set.
 */
export function LimitsBlock({ from, to, agent, bucket, ignored }: { from: number; to: number; agent: string; bucket: Bucket; ignored: boolean }) {
  const { t, lang } = useI18n();
  const params: Params = { from, to, agent, bucket, tz: timeZone() };
  const res = useResource<LimitStats & { bucket: Bucket }>('limits' + JSON.stringify(params), s =>
    apiGet<LimitStats>('/stats/limits', params, s).then(d => ({ ...d, bucket })),
  );

  return (
    <StatBlock id="limits" title={t('stats.limits.title')} wide note={t('stats.limits.note')}>
      <Block res={res} what={t('block.limits')} skeleton={<ChartSkeleton height={200} />} minHeight={280}>
        {data => {
          if (!data.series.length) return <EmptyState>{t('stats.limits.none')}</EmptyState>;
          const color = colorsFor('agent', [...new Set(data.series.map(x => x.agent))]);
          const series: ChartSeries[] = data.series.map(x => ({
            key: x.agent + ':' + x.window_minutes,
            name: t('popover.limitOf', { agent: t('agent.' + x.agent), window: windowName(x.window_minutes, t) }),
            color: color(x.agent),
            values: x.peak,
            dash: x.window_minutes >= 1440,
          }));
          // Windows whose readings begin inside the period, as Claude Code's do from the day TokenDot first read its status line.
          const late = data.series.flatMap((x, i) => (x.first > from ? [{ name: series[i]!.name, first: x.first }] : []));
          const title = t('stats.limits.chartTitle');
          return (
            <>
              <Nums
                legend={
                  <div className="legend">
                    {series.map(x => (
                      <span key={x.key}>
                        <i className={x.dash ? 'line-key dash' : 'line-key'} style={{ color: x.color }} aria-hidden="true" />
                        {x.name}
                      </span>
                    ))}
                  </div>
                }
              >
                {data.series.map((x, i) => (
                  <Num key={series[i]!.key} testId={'limit-max-' + series[i]!.key} label={t('stats.limits.max', { name: series[i]!.name })} value={fmtLimit(x.max)} />
                ))}
              </Nums>
              {ignored && (
                <p className="block-flag" data-testid="limits-filter">
                  {t('stats.limits.filterNote')}
                </p>
              )}
              <Chart
                buckets={data.buckets}
                bucket={data.bucket}
                series={series}
                line
                integer
                height={200}
                endLabels={false}
                fmt={fmtLimit}
                tick={fmtLimit}
                scale={limitScale}
                gapTip={t('stats.limits.gap')}
                ariaLabel={t(data.bucket === 'day' ? 'stats.limits.aria' : 'stats.limits.ariaSlots', { title, n: data.buckets.length })}
                lang={lang}
                t={t}
              />
              {late.length > 0 && (
                <p className="foot-note" data-testid="limits-since">
                  {t('stats.limits.since', { list: late.map(x => t('stats.limits.sinceItem', { name: x.name, time: fmtDayTime(x.first, lang) })).join(t('list.sep')) })}
                </p>
              )}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
