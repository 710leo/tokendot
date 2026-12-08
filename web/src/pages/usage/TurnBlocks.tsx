// The blocks drawn from GET /stats/turns: how long a waited turn takes by
// model, what that time went to, and how often a turn was interrupted. The
// page fetches the turns once for its section and hands the result to each block.
import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import type { Resource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Dot, Hint, Segmented, SortIcon } from '../../components/controls';
import { ChartSkeleton } from '../../components/Skeleton';
import { MIN_RATE_SAMPLES, TIME_PARTS, type Bucket, type TimePart, type TurnStats } from '../../lib/api-types';
import { comparable } from '../../lib/compare';
import { delta } from '../../lib/delta';
import { DASH, fmtDay, fmtDayTime, fmtDuration, fmtDurationTick, fmtInt, fmtRate, fmtSpan, fmtTime, roundShares, type Lang, type Translate } from '../../lib/format';
import { bucketSessions } from '../../lib/hash';
import { durationScale, fitScale } from '../../lib/scale';
import { dayKey } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { colorsFor } from './colors';
import { PickLegend } from './PickLegend';
import { Num, Nums, ShowAll, StatBlock } from './StatBlock';

export type TurnsData = TurnStats & { bucket: Bucket };
type TurnStat = 'p50' | 'p90';

const LINE_COLOR = 'var(--s1)';
/** At most this many models are drawn on the chart at once; all models stay in the table below. */
const MAX_MODEL_LINES = 8;
/** Model rows shown before "show all". */
const FIRST_MODELS = 10;
const UNKNOWN_MODEL = '__unknown__';
const TURN_STATS: readonly TurnStat[] = ['p50', 'p90'];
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
  earliest: number | null;
  range: string;
  update: Update;
}

function isLocalMidnight(ts: number): boolean {
  const d = new Date(ts);
  return d.getHours() === 0 && d.getMinutes() === 0 && d.getSeconds() === 0 && d.getMilliseconds() === 0;
}

function fmtComparePeriod(from: number, to: number, lang: Lang, t: Translate): string {
  if (isLocalMidnight(from) && isLocalMidnight(to) && dayKey(from) === dayKey(to - 1)) {
    return fmtDay(from, lang);
  }
  if (dayKey(from) === dayKey(to - 1) && !isLocalMidnight(to)) {
    return fmtDay(from, lang) + ' ' + fmtTime(from) + '–' + fmtTime(to);
  }
  return t('usage.rangeSub', { from: fmtDayTime(from, lang), to: fmtDayTime(to, lang) });
}

function usePickBucket(res: Resource<TurnsData>, update: Update) {
  return (i: number) => {
    const ts = res.data?.buckets[i];
    if (ts != null) update(bucketSessions(ts, res.data!.bucket), { push: true });
  };
}

function ariaOf(t: Translate, d: TurnsData, title: string): string {
  return t(d.bucket === 'day' ? 'chart.aria' : 'chart.ariaSlots', { title, n: d.buckets.length });
}

/** How long one waits after a prompt, split by model: one percentile line per model over time and a per-model summary table below. */
export function TurnsBlock({ res, earliest, update }: Shared) {
  const { t, lang } = useI18n();
  const pickBucket = usePickBucket(res, update);
  const [stat, setStat] = useState<TurnStat>('p50');
  const [pickedModel, setPickedModel] = useState<string | null>(null);
  const [showAll, setShowAll] = useState(false);

  const tools = (
    <Segmented
      label={t('usage.stat')}
      value={stat}
      onChange={setStat}
      options={TURN_STATS.map(s => ({ value: s, label: s.toUpperCase() }))}
    />
  );

  return (
    <StatBlock id="turns" title={t('stats.turns.title')} tools={tools} note={t('stats.turns.note', { n: MIN_RATE_SAMPLES })} wide>
      <Block res={res} what={t('block.turns')} skeleton={<ChartSkeleton height={200} />} minHeight={260}>
        {data => {
          const cur = data.current;
          if (!cur.turns) return <EmptyState>{t('stats.turns.none')}</EmptyState>;
          const models = data.by_model;
          const color = colorsFor('model', models.map(m => m.model).filter(Boolean));
          const colorOf = (model: string) => (model ? color(model) : 'var(--s-other)');
          const labelOf = (model: string) => model || t('stats.turns.unknownModel');
          const keyOf = (model: string) => model || UNKNOWN_MODEL;
          const timedModels = models.filter(m => m.current.timed > 0);
          const activePick = pickedModel != null && timedModels.some(m => keyOf(m.model) === pickedModel) ? pickedModel : null;
          const topModels = timedModels.slice(0, MAX_MODEL_LINES);
          const pickedExtra = activePick && !topModels.some(m => keyOf(m.model) === activePick) ? timedModels.find(m => keyOf(m.model) === activePick) : undefined;
          const legendModels = pickedExtra ? [...topModels, pickedExtra] : topModels;
          const allSeries: ChartSeries[] = legendModels.map(m => ({
            key: keyOf(m.model),
            name: labelOf(m.model),
            color: colorOf(m.model),
            values: stat === 'p50' ? m.p50 : m.p90,
          }));
          const shownSeries = activePick ? allSeries.filter(s => s.key === activePick) : allSeries;
          const timedByKey = new Map(timedModels.map(m => [keyOf(m.model), m.timed]));
          const anyPoint = shownSeries.some(s => s.values.some(v => v != null));
          const toggleModel = (key: string) => setPickedModel(activePick === key ? null : key);
          const statLabel = stat.toUpperCase();
          const legend =
            allSeries.length > 1 ? (
              <PickLegend series={allSeries} picked={activePick} onToggle={toggleModel} stale={res.stale} />
            ) : allSeries.length === 1 ? (
              <div className={res.stale ? 'legend stale' : 'legend'}>
                <span>
                  <Dot color={allSeries[0]!.color} />
                  {allSeries[0]!.name}
                </span>
              </div>
            ) : undefined;
          const maxP50 = Math.max(0, ...models.map(m => m.current.p50_ms ?? 0));
          const shownRows = showAll ? models : models.slice(0, FIRST_MODELS);
          const canPick = timedModels.length > 1;
          const dc = data.day_compare;
          const canDayCompare = dc.previous_to > dc.previous_from && comparable(dc.previous_from, earliest);
          const curCompareLabel = canDayCompare ? fmtComparePeriod(dc.current_from, dc.current_to, lang, t) : '';
          const prevCompareLabel = canDayCompare ? fmtComparePeriod(dc.previous_from, dc.previous_to, lang, t) : '';
          return (
            <>
              <Nums legend={legend}>
                <span className="chart-title">{t('stats.turns.chartHeading', { stat: statLabel })}</span>
                <span className="num-item" data-testid="turn-samples">
                  {t('stats.turns.samples', { n: cur.timed, count: fmtInt(cur.timed) })}
                </span>
              </Nums>
              {anyPoint ? (
                <Chart
                  buckets={data.buckets}
                  bucket={data.bucket}
                  series={shownSeries}
                  line
                  integer={false}
                  height={200}
                  endLabels={false}
                  fmt={v => fmtDuration(v, t)}
                  tick={v => fmtDurationTick(v, t)}
                  scale={max => durationScale(max)}
                  gapTip={stat === 'p50' ? t('stats.turns.gap') : t('stats.turns.gapP90', { n: MIN_RATE_SAMPLES })}
                  tipSub={(s, i) => {
                    const n = timedByKey.get(s.key)?.[i];
                    return n ? t('stats.turns.samples', { n, count: fmtInt(n) }) : undefined;
                  }}
                  tipExtra={i => {
                    if (activePick) {
                      const n = timedByKey.get(activePick)?.[i] ?? 0;
                      if (!n || shownSeries[0]?.values[i] != null) return null;
                      return <div className="tip-note">{t('stats.turns.samples', { n, count: fmtInt(n) })}</div>;
                    }
                    const total = data.timed[i]!;
                    if (!total) return null;
                    const visible = shownSeries.filter(s => s.values[i] != null);
                    if (visible.length === 1 && timedByKey.get(visible[0]!.key)?.[i] === total) return null;
                    return <div className="tip-note">{t('stats.turns.tipTotal', { n: total, count: fmtInt(total) })}</div>;
                  }}
                  ariaLabel={ariaOf(t, data, t('stats.turns.chartTitle', { stat: statLabel }))}
                  onPick={pickBucket}
                  lang={lang}
                  t={t}
                />
              ) : (
                <EmptyState>{stat === 'p90' && cur.timed > 0 ? t('stats.turns.noP90', { n: MIN_RATE_SAMPLES }) : t('stats.turns.noTimed')}</EmptyState>
              )}
              {timedModels.length > MAX_MODEL_LINES && !activePick && (
                <p className="foot-note" data-testid="turns-more-models">
                  {t('stats.turns.moreModels', { shown: MAX_MODEL_LINES, total: timedModels.length })}
                </p>
              )}
              {models.length > 0 && (
                <div className="table-wrap">
                  <table className="turn-model-table" data-testid="turns-model-table">
                    <thead>
                      <tr>
                        <th>{t('group.model')}</th>
                        <th>P50</th>
                        {canDayCompare && (
                          <th>
                            <Hint tip={t('stats.turns.vsOneDayTip', { cur: curCompareLabel, prev: prevCompareLabel })}>{t('stats.turns.vsOneDay')}</Hint>
                          </th>
                        )}
                        <th>P90</th>
                        <th aria-sort="descending">
                          {t('stats.turns.col.turns')}
                          <SortIcon />
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {shownRows.map(m => {
                        const key = keyOf(m.model);
                        const c = colorOf(m.model);
                        const pickable = canPick && m.current.timed > 0;
                        const selected = activePick === key;
                        const dimmed = activePick != null && !selected;
                        const d =
                          canDayCompare && m.day_current_p50_ms != null && m.day_previous_p50_ms != null
                            ? delta(m.day_current_p50_ms, m.day_previous_p50_ms, { polarity: true, kind: 'duration' }, t)
                            : null;
                        const p50Why = m.current.p50_ms == null ? t('heads.why.noTimed') : undefined;
                        const p90Why = m.current.p90_ms == null ? (m.current.timed ? t('heads.why.fewTimed', { n: MIN_RATE_SAMPLES }) : t('heads.why.noTimed')) : undefined;
                        const untimedNote =
                          m.current.turns > m.current.timed ? t('stats.turns.timedOf', { timed: fmtInt(m.current.timed), total: fmtInt(m.current.turns) }) : undefined;
                        const rowClass = [pickable ? 'clickable' : '', selected ? 'selected-row' : '', dimmed ? 'dim' : ''].filter(Boolean).join(' ') || undefined;
                        return (
                          <tr
                            key={key}
                            data-model={m.model}
                            data-selected={selected ? 'true' : undefined}
                            className={rowClass}
                            tabIndex={pickable ? 0 : undefined}
                            title={pickable ? t(selected ? 'legend.all' : 'legend.only') : undefined}
                            onClick={pickable ? () => toggleModel(key) : undefined}
                            onKeyDown={
                              pickable
                                ? e => {
                                    if (e.key === 'Enter' || e.key === ' ') {
                                      e.preventDefault();
                                      toggleModel(key);
                                    }
                                  }
                                : undefined
                            }
                          >
                            <td className={m.model ? 'name' : 'name muted'}>
                              <span className="ident">
                                <Dot color={c} />
                                {labelOf(m.model)}
                              </span>
                            </td>
                            <td className={p50Why ? 'turn-bar-cell muted' : 'turn-bar-cell'} title={p50Why} data-col="p50">
                              <span className="speed-bar">
                                <span className="hbar-track" aria-hidden="true">
                                  {m.current.p50_ms != null && maxP50 > 0 && <i style={{ width: Math.max(1, (m.current.p50_ms / maxP50) * 100) + '%', background: c }} />}
                                </span>
                                <span className="turn-val">{fmtDuration(m.current.p50_ms, t)}</span>
                              </span>
                            </td>
                            {canDayCompare && (
                              <td
                                className={d ? (d.tone === 'bad' ? 'bad-text' : d.tone === 'good' ? 'good-text' : 'muted') : 'muted'}
                                title={t('stats.turns.dayCompareDetail', {
                                  cur: curCompareLabel,
                                  curValue: fmtDuration(m.day_current_p50_ms, t),
                                  prev: prevCompareLabel,
                                  prevValue: fmtDuration(m.day_previous_p50_ms, t),
                                })}
                                data-col="delta"
                              >
                                {d ? d.text : DASH}
                              </td>
                            )}
                            <td className={p90Why ? 'muted' : undefined} title={p90Why} data-col="p90">
                              {fmtDuration(m.current.p90_ms, t)}
                            </td>
                            <td className={m.current.timed === 0 ? 'muted' : undefined} title={untimedNote} data-col="turns">
                              {fmtInt(m.current.timed)}
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
              {models.length > FIRST_MODELS && <ShowAll open={showAll} total={models.length} onToggle={() => setShowAll(o => !o)} testId="turns-all" />}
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
  const pickBucket = usePickBucket(res, update);
  return (
    <StatBlock id="time-parts" title={t('stats.parts.title')} note={t('stats.parts.note')} wide>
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
                onPick={pickBucket}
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
  const pickBucket = usePickBucket(res, update);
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
                  onPick={pickBucket}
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
