import { useI18n } from '../../app/i18n';
import type { ChartSeries } from '../../charts/Chart';
import { Dot } from '../../components/controls';
import type { Bucket } from '../../lib/api-types';
import { OTHER_KEY } from '../../lib/colors';
import { fmtDayWeek, fmtSlot } from '../../lib/format';
import { BUCKET_MS } from '../../lib/time';

/**
 * The chart as numbers: one row per bucket, newest first, and one column per
 * series in the chart's colors. Measures that add up also get a total row and
 * a total column, placed right after the time so it stays in view when long
 * names push the series columns sideways. A row opens that day's sessions, as
 * a click on the chart does.
 */
export function BucketTable({ buckets, bucket, series, fmt, additive, otherNames, onPick }: {
  buckets: number[];
  bucket: Bucket;
  series: ChartSeries[];
  fmt: (v: number) => string;
  additive: boolean;
  /** The names folded into the "other" column, for its tooltip. */
  otherNames?: string;
  onPick: (i: number) => void;
}) {
  const { t, lang } = useI18n();
  const slotMs = bucket === 'day' || bucket === 'week' ? 0 : BUCKET_MS[bucket];
  const when = (ts: number) => (slotMs ? fmtSlot(ts, slotMs, lang) : fmtDayWeek(ts, lang));
  const sum = (vals: (number | null)[]) => vals.reduce<number>((a, v) => a + (v ?? 0), 0);
  const totalCol = additive && series.length > 1;
  // A bucket without usage reads as a dash, not as "$0.00" repeated down the table.
  const cell = (v: number | null, key?: string) =>
    v == null || v === 0 ? (
      <td key={key} className="muted">
        –
      </td>
    ) : (
      <td key={key}>{fmt(v)}</td>
    );
  const order = buckets.map((ts, i) => ({ ts, i })).reverse();

  return (
    <div className="table-wrap">
      <table className="buckets" data-testid="bucket-table">
        <thead>
          <tr>
            <th>{t(slotMs ? 'usage.col.time' : 'usage.col.day')}</th>
            {totalCol && <th>{t('chart.total')}</th>}
            {series.map(s => (
              <th key={s.key} data-key={s.key} title={s.key === OTHER_KEY ? otherNames : undefined}>
                <span className="ident">
                  <Dot color={s.color} />
                  {s.name}
                </span>
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {order.map(({ ts, i }) => (
            <tr
              key={ts}
              data-ts={ts}
              tabIndex={0}
              className="clickable"
              title={t(slotMs ? 'chart.clickHintSlot' : 'chart.clickHint')}
              aria-label={t(slotMs ? 'usage.openSlot' : 'usage.openBucket', { when: when(ts) })}
              onClick={() => onPick(i)}
              onKeyDown={e => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  onPick(i);
                }
              }}
            >
              <td className="name">{when(ts)}</td>
              {totalCol && cell(sum(series.map(s => s.values[i] ?? null)))}
              {series.map(s => cell(s.values[i] ?? null, s.key))}
            </tr>
          ))}
        </tbody>
        {additive && order.length > 1 && (
          <tfoot>
            <tr>
              <td>{t('chart.total')}</td>
              {totalCol && <td data-testid="bucket-total">{fmt(sum(series.flatMap(s => s.values)))}</td>}
              {series.map(s => (
                <td key={s.key}>{fmt(sum(s.values))}</td>
              ))}
            </tr>
          </tfoot>
        )}
      </table>
    </div>
  );
}
