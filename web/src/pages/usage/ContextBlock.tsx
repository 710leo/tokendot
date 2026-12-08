import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { ShareBar } from '../../charts/ShareBar';
import { Block } from '../../components/Block';
import { ChartSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import { MIN_RATE_SAMPLES, type Bucket, type ContextBand, type ContextStats } from '../../lib/api-types';
import { delta } from '../../lib/delta';
import { fmtDuration, fmtInt, fmtTok, fmtTokTick, roundShares, type Translate } from '../../lib/format';
import { bucketSessions } from '../../lib/hash';
import { timeZone } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { Num, Nums, StatBlock } from './StatBlock';

/** Input of this size or more is what the sentence under the bands is about. */
const LARGE = 200_000;
const LINE_COLOR = 'var(--s1)';
/** One hue from light to dark, because the bands are ordered by size. */
const BAND_COLORS = ['var(--band-1)', 'var(--band-2)', 'var(--band-3)', 'var(--band-4)', 'var(--band-5)'];

/** "<50K", "50K–100K", "≥400K". Token sizes read the same in both languages. */
export function bandLabel(b: Pick<ContextBand, 'min' | 'max'>): string {
  if (!b.min) return '<' + fmtTokTick(b.max);
  if (!b.max) return '≥' + fmtTokTick(b.min);
  return fmtTokTick(b.min) + '–' + fmtTokTick(b.max);
}

/** A band as words for a sentence: "50K 以下", "100K 到 200K 之间", "400K 以上". */
function bandPhrase(b: Pick<ContextBand, 'min' | 'max'>, t: Translate): string {
  if (!b.min) return t('stats.context.below', { n: fmtTokTick(b.max) });
  if (!b.max) return t('stats.context.above', { n: fmtTokTick(b.min) });
  return t('stats.context.between', { min: fmtTokTick(b.min), max: fmtTokTick(b.max) });
}

/**
 * How much input each request carries and what large requests cost: P50 and
 * P90 of the input side over time, then the requests and the cost split into
 * five size bands, one bar above the other so the shift to the right shows.
 */
export function ContextBlock({ scope, bucket, canCompare, range, update }: { scope: Params; bucket: Bucket; canCompare: boolean; range: string; update: Update }) {
  const { t, lang } = useI18n();
  const params: Params = { ...scope, bucket, tz: timeZone() };
  const res = useResource<ContextStats & { bucket: Bucket }>('context' + JSON.stringify(params), s =>
    apiGet<ContextStats>('/stats/context', params, s).then(d => ({ ...d, bucket })),
  );
  const pickBucket = (i: number) => {
    const ts = res.data?.buckets[i];
    if (ts != null) update(bucketSessions(ts, res.data!.bucket), { push: true });
  };
  const start = res.data?.start.filter(s => s.sessions > 0) ?? [];
  const sep = t('scope.sentenceSep');
  const note = (
    <>
      {start.length > 0 && (
        <span data-testid="start-context">
          {t('stats.context.start', { list: start.map(s => `${t('agent.' + s.agent)} ${fmtTok(s.p50)}`).join(' · ') }) + sep + t('stats.context.startNote') + sep}
        </span>
      )}
      {t('stats.context.note', { n: MIN_RATE_SAMPLES }) + sep + t('stats.context.ttftNote')}
    </>
  );

  return (
    <StatBlock id="context" title={t('stats.context.title')} note={note}>
      <Block res={res} what={t('block.context')} skeleton={<ChartSkeleton height={200} />} minHeight={300}>
        {data => {
          if (!data.current.requests) return <EmptyState>{t('stats.noRequests')}</EmptyState>;
          const series: ChartSeries[] = [
            { key: 'p50', name: 'P50', color: LINE_COLOR, values: data.p50 },
            { key: 'p90', name: 'P90', color: LINE_COLOR, values: data.p90, dash: true },
          ];
          const title = t('stats.context.chartTitle');
          const reqShares = roundShares(data.bands.map(b => b.requests));
          const costShares = roundShares(data.bands.map(b => b.cost_usd));
          const parts = (shares: number[], of: (b: ContextBand) => number) =>
            data.bands.map((b, i) => ({ key: String(b.min), value: of(b), color: BAND_COLORS[i]!, title: `${bandLabel(b)} ${shares[i]!.toFixed(1)}%` }));
          const large = data.bands.filter(b => b.min >= LARGE);
          const sum = (xs: number[]) => xs.reduce((a, x) => a + x, 0);
          const largeReq = sum(large.map(b => b.requests));
          const pct = (part: number, whole: number) => (whole ? ((part / whole) * 100).toFixed(0) + '%' : '–');
          // The bands whose time to first token rests on enough requests; the sentence compares the
          // largest of them with the smallest. The table still shows every band's median.
          const timed = data.bands.filter(b => b.ttft_timed >= MIN_RATE_SAMPLES && b.ttft_p50_ms != null);
          return (
            <>
              <Nums
                legend={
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
                }
              >
                <Num
                  testId="context-p50"
                  label={t('stats.context.p50')}
                  value={fmtTok(data.current.p50)}
                  delta={canCompare ? delta(data.current.p50, data.previous.p50, { polarity: false, kind: 'ratio' }, t) : null}
                  range={range}
                />
                <Num
                  label="P90"
                  value={fmtTok(data.current.p90)}
                  title={data.current.p90 == null ? t('stats.context.fewRequests', { n: MIN_RATE_SAMPLES }) : undefined}
                />
              </Nums>
              <Chart
                buckets={data.buckets}
                bucket={data.bucket}
                series={series}
                line
                integer
                height={200}
                endRoom={44}
                fmt={fmtTok}
                tick={fmtTokTick}
                ariaLabel={t(data.bucket === 'day' ? 'chart.aria' : 'chart.ariaSlots', { title, n: data.buckets.length })}
                onPick={pickBucket}
                lang={lang}
                t={t}
              />
              <div className="bands" data-testid="bands">
                <div className="band-row">
                  <span className="band-label">{t('stats.context.requests')}</span>
                  <ShareBar parts={parts(reqShares, b => b.requests)} label={t('stats.context.bandsAria', { what: t('stats.context.requests') })} testId="bands-requests" />
                </div>
                <div className="band-row">
                  <span className="band-label">{t('measure.cost')}</span>
                  <ShareBar parts={parts(costShares, b => b.cost_usd)} label={t('stats.context.bandsAria', { what: t('measure.cost') })} testId="bands-cost" />
                </div>
                <table className="band-table">
                  <thead>
                    <tr>
                      <th />
                      {data.bands.map((b, i) => (
                        <th key={b.min}>
                          <span className="ident">
                            <i className="dot" style={{ background: BAND_COLORS[i] }} aria-hidden="true" />
                            {bandLabel(b)}
                          </span>
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    <tr>
                      <td>{t('stats.context.requests')}</td>
                      {reqShares.map((v, i) => (
                        <td key={i}>{v.toFixed(1)}%</td>
                      ))}
                    </tr>
                    <tr>
                      <td>{t('measure.cost')}</td>
                      {costShares.map((v, i) => (
                        <td key={i}>{v.toFixed(1)}%</td>
                      ))}
                    </tr>
                    <tr data-testid="bands-ttft">
                      <td title={t('stats.context.ttftTitle')}>{t('stats.context.ttft')}</td>
                      {data.bands.map(b =>
                        b.ttft_timed > 0 && b.ttft_p50_ms != null ? (
                          <td key={b.min} title={t('stats.context.ttftSamples', { n: b.ttft_timed, count: fmtInt(b.ttft_timed) })}>
                            {fmtDuration(b.ttft_p50_ms, t)}
                          </td>
                        ) : (
                          <td key={b.min} className="muted" title={t('stats.context.noTtft')}>
                            –
                          </td>
                        ),
                      )}
                    </tr>
                  </tbody>
                </table>
              </div>
              <p className="band-sentence" data-testid="band-sentence">
                {largeReq
                  ? t('stats.context.sentence', {
                      size: fmtTokTick(LARGE),
                      req: pct(largeReq, sum(data.bands.map(b => b.requests))),
                      cost: pct(sum(large.map(b => b.cost_usd)), sum(data.bands.map(b => b.cost_usd))),
                    })
                  : t('stats.context.sentenceNone', { size: fmtTokTick(LARGE) })}
              </p>
              {timed.length >= 2 && (
                <p className="band-sentence" data-testid="ttft-sentence">
                  {t('stats.context.ttftSentence', {
                    top: bandPhrase(timed[timed.length - 1]!, t),
                    top_ttft: fmtDuration(timed[timed.length - 1]!.ttft_p50_ms, t),
                    bottom: bandPhrase(timed[0]!, t),
                    bottom_ttft: fmtDuration(timed[0]!.ttft_p50_ms, t),
                  })}
                </p>
              )}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
