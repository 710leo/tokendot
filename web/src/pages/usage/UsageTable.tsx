import type { ReactNode } from 'react';
import { useI18n } from '../../app/i18n';
import { Dot, SortIcon } from '../../components/controls';
import type { TableRow, TokenType, Totals } from '../../lib/api-types';
import { fmtDuration, fmtInt, fmtLatency, fmtTok, fmtUSD } from '../../lib/format';
import type { UsageGroup, UsageMeasure } from '../../lib/hash';
import { errorsOf, isAdditive, measureOf, tokensOf } from '../../lib/metrics';
import { groupName } from './measures';

/**
 * One row per group, sorted by the selected measure, with a share bar on that
 * column and the scope total at the bottom. The same numbers as the chart, in
 * a form that does not depend on telling colors apart.
 */
export function UsageTable({ rows, total, group, measure, ttype, colorOf }: {
  rows: TableRow[];
  /** summary.current: medians cannot be derived by summing rows. */
  total: Totals | undefined;
  group: UsageGroup;
  measure: UsageMeasure;
  ttype: TokenType;
  colorOf: (key: string) => string;
}) {
  const { t } = useI18n();
  const val = (r: Totals) => measureOf(r, measure, ttype);
  const sorted = [...rows].sort((a, b) => (val(b) ?? -Infinity) - (val(a) ?? -Infinity));
  const sum = isAdditive(measure) ? sorted.reduce((a, r) => a + (val(r) ?? 0), 0) : 0;
  const tokLabel = ttype ? t('usage.tokensOfType', { type: t('ttype.' + ttype) }) : t('measure.tokens');

  const th = (m: UsageMeasure | null, text: string) => (
    <th aria-sort={m === measure ? 'descending' : undefined}>
      {text}
      {m === measure && <SortIcon />}
    </th>
  );
  const cell = (m: UsageMeasure, r: TableRow, text: string, color: string): ReactNode => {
    if (m !== measure || !sum) return <td>{text}</td>;
    const pct = ((val(r) ?? 0) / sum) * 100;
    return (
      <td>
        <span className="share">
          <span className="share-bar" aria-hidden="true">
            <i style={{ width: Math.max(pct, 1.5) + '%', background: color }} />
          </span>
          <span className="share-pct">{pct.toFixed(1)}%</span>
          <span className="share-val">{text}</span>
        </span>
      </td>
    );
  };

  // A group whose every request lacks a price has no cost, not a cost of $0.
  const costText = (r: TableRow) => (r.cost_usd === 0 && r.unpriced_requests > 0 && r.unpriced_requests >= r.requests ? t('usage.noPrice') : fmtUSD(r.cost_usd));
  const noTtft = sorted.some(r => r.ttft_p50_ms == null);
  const noApiErrors = sorted.some(r => r.api_errors == null);
  const errCell = (r: Totals) => (r.api_errors == null ? { title: t('usage.errorsNoApi') } : {});

  return (
    <>
      <div className="table-wrap">
        <table data-testid="usage-table">
          <thead>
            <tr>
              <th>{t('group.' + group)}</th>
              {th('cost', t('measure.cost'))}
              {th('tokens', tokLabel)}
              {th(null, t('usage.col.requests'))}
              {th('errors', t('usage.col.errors'))}
              {th(null, t('measure.latency'))}
              {th(null, t('usage.col.ttft'))}
            </tr>
          </thead>
          <tbody>
            {sorted.map(r => {
              const color = colorOf(r.key);
              return (
                <tr key={r.key} data-key={r.key}>
                  <td className="name">
                    <span className="ident">
                      <Dot color={color} />
                      {groupName(group, r.key, r.name, t)}
                    </span>
                  </td>
                  {cell('cost', r, costText(r), color)}
                  {cell('tokens', r, fmtTok(tokensOf(r.tokens, ttype)), color)}
                  <td>{fmtInt(r.requests)}</td>
                  {measure === 'errors' ? cell('errors', r, fmtInt(errorsOf(r)), color) : <td {...errCell(r)}>{fmtInt(errorsOf(r))}</td>}
                  <td className={r.request_p50_ms == null ? 'muted' : undefined} title={r.request_p50_ms == null ? t('usage.noRequestTime') : undefined}>
                    {fmtLatency(r.request_p50_ms, t)}
                  </td>
                  <td className={r.ttft_p50_ms == null ? 'muted' : undefined} title={r.ttft_p50_ms == null ? t('usage.noTtft') : undefined}>
                    {fmtDuration(r.ttft_p50_ms, t)}
                  </td>
                </tr>
              );
            })}
          </tbody>
          {total && sorted.length > 1 && (
            <tfoot>
              <tr>
                <td>{t('chart.total')}</td>
                <td>{fmtUSD(total.cost_usd)}</td>
                <td>{fmtTok(tokensOf(total.tokens, ttype))}</td>
                <td>{fmtInt(total.requests)}</td>
                <td>{fmtInt(errorsOf(total))}</td>
                <td className={total.request_p50_ms == null ? 'muted' : undefined}>{fmtLatency(total.request_p50_ms, t)}</td>
                <td className={total.ttft_p50_ms == null ? 'muted' : undefined}>{fmtDuration(total.ttft_p50_ms, t)}</td>
              </tr>
            </tfoot>
          )}
        </table>
      </div>
      {(noTtft || noApiErrors) && (
        <p className="foot-note">
          {noTtft && t('usage.noteTtft')}
          {noTtft && noApiErrors && ' '}
          {noApiErrors && t('usage.noteApiErrors')}
        </p>
      )}
    </>
  );
}
