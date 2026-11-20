import { useI18n } from '../../app/i18n';
import { Dot, SortIcon } from '../../components/controls';
import type { SpanRow, SpanStats } from '../../lib/api-types';
import { fmtInt, fmtLatency, fmtSpan } from '../../lib/format';
import { spanName } from './measures';

/**
 * One row per span group, ordered by where the time went, with the turns at
 * the bottom for comparison. The latency view's counterpart of UsageTable.
 */
export function SpanTable({ stats, byName, colorOf }: { stats: SpanStats; byName: boolean; colorOf: (key: string) => string }) {
  const { t } = useI18n();
  const rows = stats.spans;
  const sum = rows.reduce((a, r) => a + r.total_ms, 0);
  const untimed = rows.reduce((a, r) => a + r.count - r.timed, 0);
  // A group none of whose spans has a duration has nothing to show, which is not zero.
  const ms = (v: number | null) => (
    <td className={v == null ? 'muted' : undefined} title={v == null ? t('span.noTime') : undefined}>
      {fmtLatency(v, t)}
    </td>
  );
  const typeText = (r: SpanRow) => (r.type === 'llm' ? t('span.llm') : t('toolKind.' + r.kind));

  return (
    <>
      <div className="table-wrap">
        <table data-testid="span-table">
          <thead>
            <tr>
              <th>{t('span.col.span')}</th>
              {byName && <th className="text">{t('span.col.type')}</th>}
              <th>{t('span.col.count')}</th>
              <th>P50</th>
              <th>P90</th>
              <th>P99</th>
              <th>{t('span.col.max')}</th>
              <th aria-sort="descending">
                {t('span.col.total')}
                <SortIcon />
              </th>
              <th>{t('span.col.failures')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(r => {
              const color = colorOf(r.key);
              const pct = sum ? (r.total_ms / sum) * 100 : 0;
              return (
                <tr key={r.key} data-key={r.key}>
                  <td className="name">
                    <span className={byName ? 'ident mono' : 'ident'}>
                      <Dot color={color} />
                      {spanName(r, t)}
                    </span>
                  </td>
                  {byName && <td className="text muted">{typeText(r)}</td>}
                  <td>{fmtInt(r.count)}</td>
                  {ms(r.p50_ms)}
                  {ms(r.p90_ms)}
                  {ms(r.p99_ms)}
                  {ms(r.max_ms)}
                  <td>
                    <span className="share">
                      <span className="share-bar" aria-hidden="true">
                        <i style={{ width: Math.max(pct, 1.5) + '%', background: color }} />
                      </span>
                      <span className="share-pct">{pct.toFixed(1)}%</span>
                      <span className="share-val">{r.timed ? fmtSpan(r.total_ms, t) : '–'}</span>
                    </span>
                  </td>
                  <td className={r.failures ? 'bad-text' : 'muted'}>{fmtInt(r.failures)}</td>
                </tr>
              );
            })}
          </tbody>
          {stats.turn.count > 0 && (
            <tfoot>
              <tr data-key="turn">
                <td title={t('span.turnNote')}>{t('span.turn')}</td>
                {byName && <td />}
                <td>{fmtInt(stats.turn.count)}</td>
                <td>{fmtLatency(stats.turn.p50_ms, t)}</td>
                <td>{fmtLatency(stats.turn.p90_ms, t)}</td>
                <td>{fmtLatency(stats.turn.p99_ms, t)}</td>
                <td>{fmtLatency(stats.turn.max_ms, t)}</td>
                <td>{fmtSpan(stats.turn.total_ms, t)}</td>
                <td className="muted">–</td>
              </tr>
            </tfoot>
          )}
        </table>
      </div>
      <p className="foot-note">
        {t('span.note')}
        {untimed > 0 && ' ' + t('span.noteUntimed', { n: fmtInt(untimed) })}
      </p>
    </>
  );
}
