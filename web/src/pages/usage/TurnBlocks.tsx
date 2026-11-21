// The blocks drawn from GET /stats/turns: how long a waited turn takes, what
// that time went to, and how often a turn was interrupted. The page fetches
// the turns once for its section and hands the result to each block.
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import type { Resource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Dot } from '../../components/controls';
import { ChartSkeleton } from '../../components/Skeleton';
import { MIN_RATE_SAMPLES, TIME_PARTS, type Bucket, type TimePart, type TurnStats } from '../../lib/api-types';
import { delta } from '../../lib/delta';
import { fmtDuration, fmtDurationTick, fmtInt, fmtRate, fmtSpan, roundShares, type Translate } from '../../lib/format';
import { durationScale, fitScale } from '../../lib/scale';
import { dayKey } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { Num, Nums, StatBlock } from './StatBlock';

export type TurnsData = TurnStats & { bucket: Bucket };

const LINE_COLOR = 'var(--s1)';
/**
 * Fixed colors by part. Model and tool time are the two parts worth acting
 * on and take the first two data colors; waiting for the first token is the
 * same request before it generates, so it takes the lighter step of the
 * model's hue and the two read as one family; waiting for an answer takes a
 * third; the rest is the quiet gray of the cache chart's unavoidable misses.
 * Validated as adjacent stack segments in both themes.
 */
export const PART_COLOR: Record<TimePart, string> = { wait: 'var(--part-wait)', model: 'var(--s1)', tool: 'var(--s2)', ask: 'var(--s3)', other: 'var(--miss-append)' };
/** The interrupt rate's axis spans at least this many points, so day-to-day noise does not fill it. */
const RATE_MIN_SPAN = 10;

interface Shared {
  res: Resource<TurnsData>;
  canCompare: boolean;
  range: string;
  update: Update;
}

function usePickDay(res: Resource<TurnsData>, update: Update) {
  return (i: number) => {
    const ts = res.data?.buckets[i];
    if (ts != null) update({ page: 'sessions', day: dayKey(ts), session: '' }, { push: true });
  };
}

function ariaOf(t: Translate, d: TurnsData, title: string): string {
  return t(d.bucket === 'day' ? 'chart.aria' : 'chart.ariaSlots', { title, n: d.buckets.length });
}

/** How long one waits after a prompt: P50 and P90 of waited turns over time, with the sample size. */
export function TurnsBlock({ res, canCompare, range, update }: Shared) {
  const { t, lang } = useI18n();
  const pickDay = usePickDay(res, update);
  return (
    <StatBlock id="turns" title={t('stats.turns.title')} note={t('stats.turns.note', { n: MIN_RATE_SAMPLES })}>
      <Block res={res} what={t('block.turns')} skeleton={<ChartSkeleton height={200} />} minHeight={260}>
        {data => {
          const cur = data.current;
          if (!cur.turns) return <EmptyState>{t('stats.turns.none')}</EmptyState>;
          const series: ChartSeries[] = [
            { key: 'p50', name: 'P50', color: LINE_COLOR, values: data.p50 },
            { key: 'p90', name: 'P90', color: LINE_COLOR, values: data.p90, dash: true },
          ];
          return (
            <>
              <Nums legend={<LineLegend />}>
                <Num
                  testId="turn-p50"
                  label="P50"
                  value={fmtDuration(cur.p50_ms, t)}
                  title={cur.p50_ms == null ? t('heads.why.noTimed') : undefined}
                  delta={canCompare ? delta(cur.p50_ms, data.previous.p50_ms, { polarity: true, kind: 'duration' }, t) : null}
                  range={range}
                />
                <Num label="P90" value={fmtDuration(cur.p90_ms, t)} title={cur.p90_ms == null ? t('heads.why.fewTimed', { n: MIN_RATE_SAMPLES }) : undefined} />
                <span className="num-item" data-testid="turn-samples">
                  {t('stats.turns.samples', { n: cur.timed, count: fmtInt(cur.timed) })}
                </span>
              </Nums>
              <Chart
                buckets={data.buckets}
                bucket={data.bucket}
                series={series}
                line
                integer={false}
                height={200}
                endRoom={44}
                fmt={v => fmtDuration(v, t)}
                tick={v => fmtDurationTick(v, t)}
                scale={max => durationScale(max)}
                gapTip={t('stats.turns.gap')}
                tipExtra={i => <div className="tip-note">{t('stats.turns.samples', { n: data.timed[i]!, count: fmtInt(data.timed[i]) })}</div>}
                ariaLabel={ariaOf(t, data, t('stats.turns.chartTitle'))}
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

/** Where the waited time went: each bucket's turn time stacked by part, and the period's shares under it. */
export function TimePartsBlock({ res, update }: Shared) {
  const { t, lang } = useI18n();
  const pickDay = usePickDay(res, update);
  return (
    <StatBlock id="time-parts" title={t('stats.parts.title')} note={t('stats.parts.note')}>
      <Block res={res} what={t('block.turns')} skeleton={<ChartSkeleton height={200} />} minHeight={260}>
        {data => {
          const totals = TIME_PARTS.map(p => data.time.find(x => x.part === p)?.total_ms ?? 0);
          const all = totals.reduce((a, v) => a + v, 0);
          if (!all) return <EmptyState>{t('stats.turns.none')}</EmptyState>;
          const series: ChartSeries[] = TIME_PARTS.map(p => ({ key: p, name: t('part.' + p), color: PART_COLOR[p], values: data.time.find(x => x.part === p)?.values ?? [] }));
          const shares = roundShares(totals, 0);
          return (
            <>
              <Nums>
                <Num testId="parts-total" label={t('chart.total')} value={fmtSpan(all, t)} />
              </Nums>
              <Chart
                buckets={data.buckets}
                bucket={data.bucket}
                series={series}
                line={false}
                integer={false}
                height={200}
                fmt={v => fmtSpan(v, t)}
                tick={v => fmtDurationTick(v, t)}
                scale={max => durationScale(max)}
                ariaLabel={ariaOf(t, data, t('stats.parts.chartTitle'))}
                onPick={pickDay}
                lang={lang}
                t={t}
              />
              <p className="share-line" data-testid="time-shares">
                {TIME_PARTS.map((p, i) => (
                  <span key={p} data-part={p}>
                    <Dot color={PART_COLOR[p]} />
                    {t('part.' + p)} <b>{shares[i]}%</b>
                  </span>
                ))}
              </p>
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}

/** How often somebody stopped the agent: the interrupt rate on an axis fitted to it, with its counts. */
export function InterruptsBlock({ res, canCompare, range, update }: Shared) {
  const { t, lang } = useI18n();
  const pickDay = usePickDay(res, update);
  return (
    <StatBlock id="interrupts" title={t('stats.interrupts.title')} note={t('stats.interrupts.note', { n: MIN_RATE_SAMPLES })}>
      <Block res={res} what={t('block.turns')} skeleton={<ChartSkeleton height={180} />} minHeight={240}>
        {data => {
          const cur = data.current;
          if (!cur.turns) return <EmptyState>{t('stats.turns.none')}</EmptyState>;
          const anyRate = data.interrupt_rate.some(v => v != null);
          return (
            <>
              <Nums>
                <Num
                  testId="interrupt-rate"
                  label={t('stats.interrupts.rate')}
                  value={fmtRate(cur.interrupt_rate)}
                  title={cur.interrupt_rate == null ? t('heads.why.fewTurns', { n: MIN_RATE_SAMPLES }) : undefined}
                  delta={canCompare ? delta(cur.interrupt_rate, data.previous.interrupt_rate, { polarity: true, kind: 'points' }, t) : null}
                  range={range}
                />
                <span className="num-item" data-testid="interrupt-counts">
                  {t('stats.interrupts.counts', { n: cur.turns, interrupted: fmtInt(cur.interrupted), turns: fmtInt(cur.turns) })}
                </span>
              </Nums>
              {anyRate ? (
                <Chart
                  buckets={data.buckets}
                  bucket={data.bucket}
                  series={[{ key: 'rate', name: t('stats.interrupts.rate'), color: LINE_COLOR, values: data.interrupt_rate }]}
                  line
                  integer={false}
                  height={180}
                  endLabels={false}
                  fmt={fmtRate}
                  tick={v => v + '%'}
                  scale={(_, values) => fitScale(values, RATE_MIN_SPAN, 0, 100)}
                  gapTip={t('stats.interrupts.gap', { n: MIN_RATE_SAMPLES })}
                  tipExtra={i => (
                    <div className="tip-note">{t('stats.interrupts.counts', { n: data.turns[i]!, interrupted: fmtInt(data.interrupted[i]), turns: fmtInt(data.turns[i]) })}</div>
                  )}
                  ariaLabel={ariaOf(t, data, t('stats.interrupts.rate'))}
                  onPick={pickDay}
                  lang={lang}
                  t={t}
                />
              ) : (
                <EmptyState>{t('stats.interrupts.noRate', { n: MIN_RATE_SAMPLES })}</EmptyState>
              )}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}

/** P50 solid, P90 dashed, in one hue: two statistics of the same thing. */
export function LineLegend() {
  return (
    <div className="legend">
      <span>
        <i className="line-key" style={{ color: LINE_COLOR }} aria-hidden="true" />
        P50
      </span>
      <span>
        <i className="line-key dash" style={{ color: LINE_COLOR }} aria-hidden="true" />
        P90
      </span>
    </div>
  );
}
