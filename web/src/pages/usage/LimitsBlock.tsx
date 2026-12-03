import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { ChartSkeleton } from '../../components/Skeleton';
import { apiGet, apiSend, type Params } from '../../lib/api';
import type { Bucket, LimitStats, Today } from '../../lib/api-types';
import { fmtDayTime, fmtFullDateTime, fmtRate, windowName } from '../../lib/format';
import type { FitScale } from '../../lib/scale';
import { niceScale } from '../../lib/scale';
import { timeZone } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { colorsFor } from './colors';
import { Num, Nums, StatBlock } from './StatBlock';

const fmtLimit = (v: number) => Math.round(v) + '%';

/** Starts at 0 and fits the largest bucket consumption; all-zero charts default to 0–100%. */
function limitScale(max: number): FitScale {
  return max <= 0 ? { lo: 0, top: 100, ticks: [0, 25, 50, 75, 100] } : { lo: 0, ...niceScale(max, true) };
}

const REFRESH_LIMITS = {
  agy: {
    endpoint: '/limits/agy/refresh',
    testId: 'refresh-agy-limits',
    prefix: 'agy-limit-',
    note: 'stats.limits.agyNote',
    refresh: 'stats.limits.agyRefresh',
    refreshing: 'stats.limits.agyRefreshing',
    failed: 'stats.limits.agyFailed',
    empty: 'stats.limits.agy',
    noHistory: 'stats.limits.agyNoHistory',
  },
  'kimi-code': {
    endpoint: '/limits/kimi-code/refresh',
    testId: 'refresh-kimi-limits',
    prefix: 'kimi-limit-',
    note: 'stats.limits.kimiNote',
    refresh: 'stats.limits.kimiRefresh',
    refreshing: 'stats.limits.kimiRefreshing',
    failed: 'stats.limits.kimiFailed',
    empty: 'stats.limits.kimi',
    noHistory: 'stats.limits.kimiNoHistory',
  },
} as const;

type RefreshableAgent = keyof typeof REFRESH_LIMITS;

function refreshConfig(agent: string) {
  return agent in REFRESH_LIMITS ? REFRESH_LIMITS[agent as RefreshableAgent] : null;
}

/**
 * Share of each plan-limit window consumed in each time bucket
 * (implementation-plan.md §16.18). The agent picks the color and a window of a
 * day or more is dashed. Limits belong to the account, so only the agent filter
 * applies; `ignored` says another filter is set.
 */
export function LimitsBlock({ from, to, agent, bucket, ignored }: { from: number; to: number; agent: string; bucket: Bucket; ignored: boolean }) {
  const { t, lang } = useI18n();
  const params: Params = { from, to, agent, bucket, tz: timeZone() };
  const res = useResource<LimitStats & { bucket: Bucket }>('limits' + JSON.stringify(params), s =>
    apiGet<LimitStats>('/stats/limits', params, s).then(d => ({ ...d, bucket })),
  );
  const cfg = refreshConfig(agent);
  const today = useResource<Today>(cfg ? agent + '-quota' : null, s => apiGet<Today>('/today', { tz: timeZone() }, s));
  const [refreshing, setRefreshing] = useState(false);
  const [failedAgent, setFailedAgent] = useState<string | null>(null);
  const latest = cfg ? (today.data?.rate_limits.filter(r => r.agent === agent).sort((a, b) => a.window_minutes - b.window_minutes) ?? []) : [];
  const refresh = async () => {
    if (!cfg) return;
    setRefreshing(true);
    setFailedAgent(null);
    try {
      await apiSend('POST', cfg.endpoint);
      today.retry();
      res.retry();
    } catch {
      setFailedAgent(agent);
    } finally {
      setRefreshing(false);
    }
  };

  return (
    <StatBlock
      id="limits"
      title={t('stats.limits.title')}
      wide
      note={t(cfg ? cfg.note : 'stats.limits.note')}
      tools={cfg && <button type="button" className="btn" disabled={refreshing} onClick={refresh} data-testid={cfg.testId}>{t(refreshing ? cfg.refreshing : cfg.refresh)}</button>}
    >
      {cfg && failedAgent === agent && <p className="bad-text" role="status">{t(cfg.failed)}</p>}
      {cfg && today.data && latest.length > 0 && (
        <Nums>
          {latest.map(r => (
            <Num
              key={r.name}
              testId={cfg.prefix + r.name}
              label={t('stats.limits.agyRemaining', { window: windowName(r.window_minutes, t) })}
              value={r.resets_at > 0 && r.resets_at <= today.data!.now ? t('popover.limitReset') : fmtRate(100 - r.used_percent)}
              title={t('stats.limits.agyReadAt', { time: fmtFullDateTime(r.ts, lang) })}
              sub={r.resets_at > 0 ? t('stats.limits.agyResetsAt', { time: fmtFullDateTime(r.resets_at, lang) }) : undefined}
            />
          ))}
        </Nums>
      )}
      <Block res={res} what={t('block.limits')} skeleton={<ChartSkeleton height={200} />} minHeight={280}>
        {data => {
          if (!data.series.length) return <EmptyState>{t(cfg ? (latest.length ? cfg.noHistory : cfg.empty) : 'stats.limits.none')}</EmptyState>;
          const color = colorsFor('agent', [...new Set(data.series.map(x => x.agent))]);
          const series: ChartSeries[] = data.series.map(x => ({
            key: x.agent + ':' + x.window_minutes,
            name: t('popover.limitOf', { agent: t('agent.' + x.agent), window: windowName(x.window_minutes, t) }),
            color: color(x.agent),
            values: x.used,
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
                  <Num
                    key={series[i]!.key}
                    testId={'limit-used-' + series[i]!.key}
                    label={t('stats.limits.used', { name: series[i]!.name })}
                    value={fmtLimit(x.total)}
                    sub={t(data.bucket === 'day' ? 'stats.limits.peakDay' : 'stats.limits.peakSlot', { pct: fmtLimit(x.max) })}
                  />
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
