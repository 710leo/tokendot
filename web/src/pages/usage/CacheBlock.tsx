import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { CacheChart } from '../../charts/CacheChart';
import type { ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Dot } from '../../components/controls';
import { ChartSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import { MIN_RATE_SAMPLES, type Bucket, type CacheStats, type MissCause } from '../../lib/api-types';
import { delta } from '../../lib/delta';
import { fmtInt, fmtPct, fmtRate, fmtUSD } from '../../lib/format';
import { bucketSessions } from '../../lib/hash';
import { timeZone } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { FindingLinks } from './FindingLinks';
import { Num, Nums, StatBlock } from './StatBlock';

/**
 * Fixed colors by cause, not remembered slots: growing as usual and starting
 * a session cannot be avoided, so they are two quiet grays at the bottom of
 * the stack; the three kinds of rebuild, the part worth acting on, take data
 * colors (validated as an adjacent set in both themes).
 */
const CAUSE_COLOR: Record<MissCause, string> = {
  append: 'var(--miss-append)',
  start: 'var(--miss-start)',
  rebuild_idle_long: 'var(--s2)',
  rebuild_idle_short: 'var(--s7)',
  rebuild_other: 'var(--s4)',
};
const HIT_COLOR = 'var(--s1)';

/**
 * Whether the hit rate dropped, and how much of the input that missed the
 * cache could have been avoided: the hit rate on a fitted axis over the
 * missed input's cost by cause, then the sessions that rebuilt the most.
 */
export function CacheBlock({ scope, bucket, cost, canCompare, range, update, onOpenSession }: {
  scope: Params;
  bucket: Bucket;
  /** The section's cost, from the heads: the rebuild surcharge is shown as a share of it. */
  cost: number | undefined;
  canCompare: boolean;
  range: string;
  update: Update;
  onOpenSession: (id: string) => void;
}) {
  const { t, lang } = useI18n();
  const params: Params = { ...scope, bucket, tz: timeZone() };
  const res = useResource<CacheStats & { bucket: Bucket }>('cache' + JSON.stringify(params), s =>
    apiGet<CacheStats>('/stats/cache', params, s).then(d => ({ ...d, bucket })),
  );
  const pickBucket = (i: number) => {
    const ts = res.data?.buckets[i];
    if (ts != null) update(bucketSessions(ts, res.data!.bucket), { push: true });
  };

  return (
    <StatBlock id="cache" title={t('stats.cache.title')} note={t('stats.cache.note')}>
      <Block res={res} what={t('block.cache')} skeleton={<ChartSkeleton height={290} />} minHeight={300}>
        {data => {
          if (!data.current.requests) return <EmptyState>{t('stats.noRequests')}</EmptyState>;
          const cur = data.current;
          const miss: ChartSeries[] = data.miss.map(m => ({ key: m.cause, name: t('cause.' + m.cause), color: CAUSE_COLOR[m.cause], values: m.values }));
          const anyMiss = data.miss.some(m => m.cost_usd > 0);
          const anyHit = data.hit_rate.some(v => v != null);
          const extra = fmtUSD(cur.rebuild_extra_usd);
          return (
            <>
              <Nums>
                <Num
                  testId="hit-rate"
                  label={t('stats.cache.hitRate')}
                  value={fmtRate(cur.hit_rate)}
                  delta={canCompare && data.previous.hit_rate != null ? delta(cur.hit_rate, data.previous.hit_rate, { polarity: true, upGood: true, kind: 'points' }, t) : null}
                  range={range}
                />
                <span className="num-item" data-testid="rebuild-extra">
                  {cost ? t('stats.cache.rebuildExtra', { cost: extra, pct: fmtPct(cur.rebuild_extra_usd, cost) }) : t('stats.cache.rebuildExtraNoPct', { cost: extra })}
                </span>
              </Nums>
              <FindingLinks block="cache" update={update} />
              {anyHit || anyMiss ? (
                <>
                  <CacheChart
                    buckets={data.buckets}
                    bucket={data.bucket}
                    hitRate={data.hit_rate}
                    hitColor={HIT_COLOR}
                    miss={miss}
                    minRequests={MIN_RATE_SAMPLES}
                    ariaLabel={t(data.bucket === 'day' ? 'chart.aria' : 'chart.ariaSlots', { title: t('stats.cache.chartTitle'), n: data.buckets.length })}
                    onPick={pickBucket}
                    lang={lang}
                    t={t}
                  />
                  <div className="legend cause-legend" data-testid="cause-legend">
                    <span className="legend-title">{t('stats.cache.missTitle')}</span>
                    {data.miss.map(m => (
                      <span key={m.cause} data-cause={m.cause}>
                        <Dot color={CAUSE_COLOR[m.cause]} />
                        {t('cause.' + m.cause)}
                        <b>{fmtUSD(m.cost_usd)}</b>
                      </span>
                    ))}
                  </div>
                </>
              ) : (
                <EmptyState>{t('stats.cache.nothing')}</EmptyState>
              )}
              <h3 className="block-sub">{t('stats.cache.sessions')}</h3>
              {data.sessions.length ? (
                <ul className="rebuild-sessions" data-testid="rebuild-sessions">
                  {data.sessions.map(s => (
                    <li key={s.session_id}>
                      <a
                        href={'#/sessions?session=' + encodeURIComponent(s.session_id)}
                        className={s.title ? 'session-link' : 'session-link untitled'}
                        data-rebuild-session={s.session_id}
                        onClick={e => {
                          e.preventDefault();
                          onOpenSession(s.session_id);
                        }}
                      >
                        {s.title || t('sessions.untitled')}
                      </a>
                      <span className="muted">{s.project || t('project.none')}</span>
                      <span className="rebuild-nums">{t('stats.cache.sessionLine', { n: s.rebuilds, count: fmtInt(s.rebuilds), cost: fmtUSD(s.extra_usd) })}</span>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="muted block-none">{t('stats.cache.noSessions')}</p>
              )}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
