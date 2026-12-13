import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Chart } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Segmented } from '../../components/controls';
import { ChartSkeleton } from '../../components/Skeleton';
import { ApiFailure, apiGet, apiSend, type Params } from '../../lib/api';
import type { Bucket, LimitStats } from '../../lib/api-types';
import { fmtDayTime } from '../../lib/format';
import { LIMIT_VIEWS, type LimitView } from '../../lib/hash';
import type { FitScale } from '../../lib/scale';
import { niceScale } from '../../lib/scale';
import { timeZone } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { colorsFor } from './colors';
import { StatBlock } from './StatBlock';

const WEEKLY_WINDOW_MINUTES = 7 * 24 * 60;
const fmtLimit = (v: number) => Math.round(v) + '%';

/** Starts at 0 and fits the displayed values; all-zero charts default to 0–100%. */
function limitScale(max: number): FitScale {
  return max <= 0 ? { lo: 0, top: 100, ticks: [0, 25, 50, 75, 100] } : { lo: 0, ...niceScale(max, true) };
}

/** Adds recorded consumption across the selected range, leaving unread buckets blank. */
function cumulativeUsed(values: (number | null)[]): (number | null)[] {
  let total = 0;
  return values.map(value => {
    if (value == null) return null;
    total += value;
    return total;
  });
}

const REFRESH_LIMITS = {
  agy: {
    endpoint: '/limits/agy/refresh',
    testId: 'refresh-agy-limits',
    refresh: 'stats.limits.agyRefresh',
    refreshing: 'stats.limits.agyRefreshing',
    failed: 'stats.limits.agyFailed',
    empty: 'stats.limits.agy',
    optIn: null,
    off: null,
  },
  'kimi-code': {
    endpoint: '/limits/kimi-code/refresh',
    testId: 'refresh-kimi-limits',
    refresh: 'stats.limits.kimiRefresh',
    refreshing: 'stats.limits.kimiRefreshing',
    failed: 'stats.limits.kimiFailed',
    empty: 'stats.limits.kimi',
    // Reads Kimi Code's login token, so it waits for the setting.
    optIn: 'kimi_quota_query',
    off: 'stats.limits.kimiOff',
  },
} as const;

type RefreshableAgent = keyof typeof REFRESH_LIMITS;

function refreshConfig(agent: string) {
  return agent in REFRESH_LIMITS ? REFRESH_LIMITS[agent as RefreshableAgent] : null;
}

/**
 * Weekly quota consumption per bucket or accumulated across the range.
 * Limits belong to the account, so only the
 * agent filter applies. `ignored` says another filter is set.
 */
export function LimitsBlock({ from, to, agent, bucket, ignored, view, onView }: {
  from: number;
  to: number;
  agent: string;
  bucket: Bucket;
  ignored: boolean;
  view: LimitView;
  onView: (view: LimitView) => void;
}) {
  const { t, lang } = useI18n();
  const params: Params = { from, to, agent, bucket, tz: timeZone() };
  const res = useResource<LimitStats & { bucket: Bucket; from: number }>('limits' + JSON.stringify(params), s =>
    apiGet<LimitStats>('/stats/limits', params, s).then(d => ({
      buckets: d.buckets,
      series: d.series.filter(x => x.window_minutes === WEEKLY_WINDOW_MINUTES),
      bucket,
      from,
    })),
  );
  const known = refreshConfig(agent);
  const optIn = known?.optIn ?? null;
  const settings = useResource<Record<string, string>>(optIn ? 'settings' : null, s => apiGet('/settings', undefined, s), { live: false });
  // An opt-in refresh counts as off until the settings say otherwise, so its button never flashes on.
  const off = optIn != null && settings.data?.[optIn] !== 'true';
  const cfg = off ? null : known;
  const [refreshing, setRefreshing] = useState(false);
  const [failedAgent, setFailedAgent] = useState<string | null>(null);
  // An address the token may not go to, rather than a failed read.
  const [blockedURL, setBlockedURL] = useState(false);
  const refresh = async () => {
    if (!cfg) return;
    setRefreshing(true);
    setFailedAgent(null);
    setBlockedURL(false);
    try {
      await apiSend('POST', cfg.endpoint);
      res.retry();
    } catch (e) {
      setFailedAgent(agent);
      setBlockedURL(e instanceof ApiFailure && (e.code === 'insecure_url' || e.code === 'unconfirmed_url'));
    } finally {
      setRefreshing(false);
    }
  };

  return (
    <StatBlock
      id="limits"
      title={t('stats.limits.title')}
      wide
      note={t('stats.limits.note')}
      tools={
        <>
          {cfg && <button type="button" className="btn" disabled={refreshing} onClick={refresh} data-testid={cfg.testId}>{t(refreshing ? cfg.refreshing : cfg.refresh)}</button>}
          <Segmented
            label={t('stats.limits.view')}
            value={view}
            onChange={onView}
            options={LIMIT_VIEWS.map(mode => ({ value: mode, label: t('stats.limits.' + mode) }))}
          />
        </>
      }
    >
      {cfg && failedAgent === agent && <p className="bad-text" role="status">{t(blockedURL ? 'stats.limits.kimiAddress' : cfg.failed)}</p>}
      <Block res={res} what={t('block.limits')} skeleton={<ChartSkeleton height={200} />} minHeight={280}>
        {data => {
          if (!data.series.length) return <EmptyState>{t((off ? known?.off : cfg?.empty) ?? 'stats.limits.none')}</EmptyState>;
          const color = colorsFor('agent', data.series.map(x => x.agent));
          const series = data.series.map(({ agent, used, total, max, first }) => ({
            key: agent,
            name: t('agent.' + agent),
            color: color(agent),
            values: view === 'cumulative' ? cumulativeUsed(used) : used,
            total,
            max,
            first,
          }));
          const title = t('stats.limits.' + view);
          return (
            <>
              <ul className="quota-summary">
                {series.map(x => (
                  <li key={x.key} data-testid={'limit-used-' + x.key + ':' + WEEKLY_WINDOW_MINUTES}>
                    <span className="quota-agent">
                      <i className="line-key" style={{ color: x.color }} aria-hidden="true" />
                      {x.name}
                    </span>
                    <b className="num-value">{fmtLimit(x.total)}</b>
                    <span className="num-sub">{t(data.bucket === 'day' ? 'stats.limits.peakDay' : 'stats.limits.peakSlot', { pct: fmtLimit(x.max) })}</span>
                    {x.first > data.from && <span className="quota-since num-sub">{t('stats.limits.since', { time: fmtDayTime(x.first, lang) })}</span>}
                  </li>
                ))}
              </ul>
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
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
