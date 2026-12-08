import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Dot } from '../../components/controls';
import { ChartSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import { MIN_RATE_SAMPLES, UPLOAD_BIG_BYTES, UPLOAD_MIN_BIG, UPLOAD_NOISE_SEC_PER_MB, type Bucket, type UploadBin, type UploadStats } from '../../lib/api-types';
import { delta } from '../../lib/delta';
import { DASH, fmtDuration, fmtInt, fmtPct, fmtSpan, type Translate } from '../../lib/format';
import { bucketSessions } from '../../lib/hash';
import { timeZone } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { Num, Nums, StatBlock } from './StatBlock';

const LINE_COLOR = 'var(--s1)';

/** Seconds per megabyte: "0.17 秒", "1.1 秒", "45 秒". Below a second the second decimal is what tells a fast line from a slow one. */
function fmtSecs(v: number, t: Translate): string {
  if (v < 1) return t('fmt.sec', { n: v.toFixed(2) });
  if (v < 10) return t('fmt.sec', { n: v.toFixed(1) });
  return t('fmt.sec', { n: Math.round(v) });
}

/** A body size in megabytes of 10^6 bytes, "4.6MB". Sizes read the same in both languages. */
function fmtMB(bytes: number): string {
  const mb = bytes / 1e6;
  return (mb < 10 ? mb.toFixed(1) : Math.round(mb).toString()) + 'MB';
}

/** "<0.5MB", "0.5–1MB", "≥7MB". */
function binLabel(b: Pick<UploadBin, 'min' | 'max'>): string {
  const mb = (x: number) => String(x / 1e6);
  if (!b.min) return '<' + mb(b.max) + 'MB';
  if (!b.max) return '≥' + mb(b.min) + 'MB';
  return mb(b.min) + '–' + mb(b.max) + 'MB';
}

/** What a megabyte per so many seconds comes to: "约 6.4 Mbps", or "30 Mbps 以上" when the wait is lost in the noise. */
function mbpsText(secPerMB: number, t: Translate): string {
  if (secPerMB < UPLOAD_NOISE_SEC_PER_MB) return t('stats.upload.mbpsAbove', { n: Math.round(8 / UPLOAD_NOISE_SEC_PER_MB / 10) * 10 });
  const mbps = 8 / secPerMB;
  return t('stats.upload.mbps', { n: mbps < 10 ? mbps.toFixed(1) : Math.round(mbps) });
}

/**
 * How much of Claude Code's wait for the first token went into sending large
 * request bodies: seconds per megabyte against small requests of the same
 * model and effort, a line over time, the time to first token by body size,
 * then the sessions that waited longest. Only the server judges the state;
 * this block puts its numbers into words.
 */
export function UploadBlock({ scope, bucket, canCompare, range, update, onOpenSession }: {
  scope: Params;
  bucket: Bucket;
  canCompare: boolean;
  range: string;
  update: Update;
  onOpenSession: (id: string, turn?: string) => void;
}) {
  const { t, lang } = useI18n();
  const params: Params = { ...scope, bucket, tz: timeZone() };
  const res = useResource<UploadStats & { bucket: Bucket }>('upload' + JSON.stringify(params), s =>
    apiGet<UploadStats>('/stats/upload', params, s).then(d => ({ ...d, bucket })),
  );
  const pickBucket = (i: number) => {
    const ts = res.data?.series.buckets[i];
    if (ts != null) update(bucketSessions(ts, res.data!.bucket), { push: true });
  };
  const big = UPLOAD_BIG_BYTES / 1e6 + 'MB';

  return (
    <StatBlock id="upload" title={t('stats.upload.title')} note={t('stats.upload.note', { big, n: UPLOAD_MIN_BIG })} wide>
      <Block res={res} what={t('block.upload')} skeleton={<ChartSkeleton height={180} />} minHeight={260}>
        {data => {
          if (data.state === 'na') return <p className="muted block-none" data-testid="upload-na">{t(data.na_reason === 'agent' ? 'stats.upload.naAgent' : 'stats.upload.naNoBody')}</p>;
          if (data.state === 'few' || !data.sec_per_mb)
            return (
              <p className="muted block-none" data-testid="upload-few">
                {data.big < UPLOAD_MIN_BIG ? t('stats.upload.few', { n: data.big, count: fmtInt(data.big), big }) : t('stats.upload.oneStretch', { big })}
              </p>
            );
          const q = data.sec_per_mb;
          const overall = data.state === 'overall_slow';
          const series: ChartSeries[] = [{ key: 'sec', name: t('stats.upload.perMB'), color: LINE_COLOR, values: data.series.sec_per_mb }];
          const anyPoint = data.series.sec_per_mb.some(v => v != null);
          const covered = data.coverage.requests ? fmtPct(data.coverage.with_body, data.coverage.requests) : DASH;
          return (
            <>
              <div className={overall ? 'upload-dim' : undefined}>
                <Nums>
                  <Num
                    testId="upload-sec"
                    label={t('stats.upload.perMB')}
                    value={fmtSecs(q.p50, t)}
                    sub={mbpsText(q.p50, t)}
                    delta={canCompare && !overall && data.previous.sec_per_mb != null ? delta(q.p50, data.previous.sec_per_mb, { polarity: true, kind: 'ratio' }, t) : null}
                    range={range}
                  />
                  <Num testId="upload-spread" label="P25–P75" value={`${fmtSecs(q.p25, t)} – ${fmtSecs(q.p75, t)}`} />
                </Nums>
                <p className="upload-line" data-testid="upload-line">
                  {[
                    t('stats.upload.extra', { time: fmtSpan(data.extra_wait_ms, t) }),
                    t('stats.upload.big', { n: data.big, count: fmtInt(data.big), big }),
                    t('stats.upload.coverage', { pct: covered }),
                  ].join(' · ')}
                </p>
              </div>
              <Verdict data={data} t={t} />
              {data.wide && <p className="upload-note" data-testid="upload-wide">{t('stats.upload.wide')}</p>}
              {data.long_context && <p className="upload-note" data-testid="upload-long">{t('stats.upload.longContext')}</p>}
              {anyPoint ? (
                <Chart
                  buckets={data.series.buckets}
                  bucket={data.bucket}
                  series={series}
                  line
                  integer={false}
                  height={180}
                  endLabels={false}
                  fmt={v => fmtSecs(v, t)}
                  tick={v => t('fmt.sec', { n: +v.toFixed(2) })}
                  tipSub={(_, i) => t('stats.upload.tipSub', { n: data.series.big[i]!, count: fmtInt(data.series.big[i]!), mbps: mbpsText(data.series.sec_per_mb[i]!, t) })}
                  gapTip={i => (data.series.slow[i] ? t('stats.upload.gapSlow') : t('stats.upload.gap', { n: UPLOAD_MIN_BIG, big }))}
                  ariaLabel={t(data.bucket === 'day' ? 'chart.aria' : 'chart.ariaSlots', { title: t('stats.upload.chartTitle'), n: data.series.buckets.length })}
                  onPick={pickBucket}
                  lang={lang}
                  t={t}
                />
              ) : (
                <EmptyState>{t('stats.upload.noPoint', { n: UPLOAD_MIN_BIG, big })}</EmptyState>
              )}
              <Bins bins={data.bins} t={t} />
              <h3 className="block-sub">{t('stats.upload.sessions')}</h3>
              {data.sessions.length ? (
                <ul className="rebuild-sessions" data-testid="upload-sessions">
                  {data.sessions.map(s => (
                    <li key={s.session_id}>
                      <a
                        href={'#/sessions?session=' + encodeURIComponent(s.session_id) + (s.turn_id ? '&turn=' + encodeURIComponent(s.turn_id) : '')}
                        className={s.title ? 'session-link' : 'session-link untitled'}
                        data-upload-session={s.session_id}
                        onClick={e => {
                          e.preventDefault();
                          onOpenSession(s.session_id, s.turn_id || undefined);
                        }}
                      >
                        {s.title || t('sessions.untitled')}
                      </a>
                      <span className="muted">{s.project || t('project.none')}</span>
                      <span className="rebuild-nums">
                        {[
                          t('stats.upload.maxBody', { size: fmtMB(s.max_body) }),
                          s.image_share > 0 && t('stats.upload.images', { pct: fmtPct(s.image_share, 1) }),
                          s.big > 0 && t('stats.upload.big', { n: s.big, count: fmtInt(s.big), big }),
                          t('stats.upload.waited', { time: fmtSpan(s.extra_wait_ms, t) }),
                        ]
                          .filter(Boolean)
                          .join(' · ')}
                      </span>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="muted block-none">{t('stats.upload.noSessions')}</p>
              )}
              {data.state === 'slow' && (
                <p className="foot-note" data-testid="upload-advice">
                  {t('stats.upload.advice')}
                </p>
              )}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}

/** The server's state as one sentence; none between the slow and the clearly fast. */
function Verdict({ data, t }: { data: UploadStats; t: Translate }) {
  if (data.state === 'slow')
    return (
      <p className="upload-verdict" data-testid="upload-verdict" data-state="slow">
        <Dot color="var(--warn)" />
        {t('stats.upload.slow', { ratio: data.ttft_ratio != null ? data.ttft_ratio.toFixed(1) : DASH })}
      </p>
    );
  if (data.state === 'overall_slow')
    return (
      <p className="upload-verdict" data-testid="upload-verdict" data-state="overall_slow">
        {t('stats.upload.overallSlow', { ref: fmtDuration(data.reference_ttft_ms, t), cur: fmtDuration(data.small_ttft_ms, t) })}
      </p>
    );
  if (data.sec_per_mb && data.sec_per_mb.p50 < UPLOAD_NOISE_SEC_PER_MB)
    return (
      <p className="upload-verdict" data-testid="upload-verdict" data-state="normal">
        {t('stats.upload.normal', { mbps: mbpsText(data.sec_per_mb.p50, t) })}
      </p>
    );
  return null;
}

/** The time to first token and the generation speed by body size; a cell resting on too few requests is muted. */
function Bins({ bins, t }: { bins: UploadBin[]; t: Translate }) {
  const few = t('stats.upload.fewCell', { n: MIN_RATE_SAMPLES });
  const cell = (key: string, n: number, text: string | null) =>
    text == null ? (
      <td key={key} className="muted">
        {DASH}
      </td>
    ) : (
      <td key={key} className={n < MIN_RATE_SAMPLES ? 'muted' : undefined} title={n < MIN_RATE_SAMPLES ? few : t('stats.upload.samples', { n, count: fmtInt(n) })}>
        {text}
      </td>
    );
  return (
    <div className="table-wrap">
      <table className="band-table upload-bins" data-testid="upload-bins">
        <thead>
          <tr>
            <th>{t('stats.upload.body')}</th>
            {bins.map(b => (
              <th key={b.min}>{binLabel(b)}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          <tr>
            <td>{t('stats.upload.requests')}</td>
            {bins.map(b => (
              <td key={b.min}>{fmtInt(b.requests)}</td>
            ))}
          </tr>
          <tr data-row="hit">
            <td title={t('stats.upload.hitTitle')}>{t('stats.upload.hit')}</td>
            {bins.map(b => cell(String(b.min), b.hit_n, b.hit_ttft_ms == null ? null : fmtDuration(b.hit_ttft_ms, t)))}
          </tr>
          <tr data-row="miss">
            <td>{t('stats.upload.miss')}</td>
            {bins.map(b => cell(String(b.min), b.miss_n, b.miss_ttft_ms == null ? null : fmtDuration(b.miss_ttft_ms, t)))}
          </tr>
          <tr data-row="gen">
            <td>{t('stats.speed.gen')}</td>
            {bins.map(b => cell(String(b.min), b.gen_n, b.gen_tps == null ? null : t('stats.speed.tps', { n: fmtInt(b.gen_tps) })))}
          </tr>
        </tbody>
      </table>
    </div>
  );
}
