import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Dot, SortIcon } from '../../components/controls';
import { TableSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import type { ModelEffortRow } from '../../lib/api-types';
import { fmtInt, fmtPct, fmtTok, fmtUSD } from '../../lib/format';
import { EmptyState } from '../EmptyState';
import { colorsFor } from './colors';
import { costPerRequest, effortSentence } from './effort';
import { FindingLinks } from './FindingLinks';
import { Num, Nums, ShowAll, StatBlock } from './StatBlock';

/** Rows shown before "show all": the most expensive combinations. */
const FIRST = 10;

/**
 * Whether expensive models and high efforts go to small tasks: one row per
 * model and effort, most cost first, with what each request cost and carried
 * on average. The model's dot is its color in the cost chart.
 */
export function ModelsBlock({ scope, update }: { scope: Params; update: Update }) {
  const { t } = useI18n();
  const res = useResource<ModelEffortRow[]>('model-effort' + JSON.stringify(scope), s => apiGet('/stats/models', scope, s));
  const [all, setAll] = useState(false);
  return (
    <StatBlock id="models" title={t('stats.models.title')} note={t('stats.models.note')} wide>
      <Block res={res} what={t('block.models')} skeleton={<TableSkeleton rows={6} cols={7} />} minHeight={240}>
        {rows => {
          if (!rows.length) return <EmptyState>{t('stats.noRequests')}</EmptyState>;
          const total = rows.reduce((a, r) => a + r.cost_usd, 0);
          const requests = rows.reduce((a, r) => a + r.requests, 0);
          const sum = rows.reduce(
            (a, r) => ({ cost: a.cost + r.cost_usd, requests: a.requests + r.requests, unpriced: a.unpriced + r.unpriced, input: a.input + r.input_side_tokens, output: a.output + r.output_tokens }),
            { cost: 0, requests: 0, unpriced: 0, input: 0, output: 0 },
          );
          const color = colorsFor('model', [...new Set(rows.map(r => r.model))]);
          const sentence = effortSentence(rows);
          const shown = all ? rows : rows.slice(0, FIRST);
          const perReq = (r: Pick<ModelEffortRow, 'cost_usd' | 'requests' | 'unpriced'>) => {
            const v = costPerRequest(r);
            return v == null ? <td className="muted" title={t('stats.models.noPrice')}>–</td> : <td>{fmtUSD(v)}</td>;
          };
          return (
            <>
              <Nums>
                <Num label={t('chart.total')} value={fmtUSD(total)} />
                <Num label={t('usage.col.requests')} value={fmtInt(requests)} />
              </Nums>
              <FindingLinks block="models" update={update} />
              {sentence && (
                <p className="block-sentence" data-testid="effort-sentence">
                  {t('stats.models.sentence', {
                    model: sentence.model,
                    top: sentence.top,
                    share: fmtPct(sentence.share, 100),
                    top_cost: fmtUSD(sentence.topPerRequest),
                    top_input: fmtTok(sentence.topInput),
                    ref: sentence.ref,
                    ref_cost: fmtUSD(sentence.refPerRequest),
                    ref_input: fmtTok(sentence.refInput),
                  })}
                </p>
              )}
              <div className="table-wrap">
                <table data-testid="models-table">
                  <thead>
                    <tr>
                      <th>{t('group.model')}</th>
                      <th className="text">{t('group.effort')}</th>
                      <th>{t('usage.col.requests')}</th>
                      <th aria-sort="descending">
                        {t('measure.cost')}
                        <SortIcon />
                      </th>
                      <th>{t('stats.models.perRequest')}</th>
                      <th>{t('stats.models.input')}</th>
                      <th>{t('stats.models.output')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map(r => {
                      const c = color(r.model);
                      const pct = total ? (r.cost_usd / total) * 100 : 0;
                      const noPrice = r.unpriced >= r.requests;
                      return (
                        <tr key={`${r.agent}|${r.model}|${r.effort}`} data-model={r.model} data-effort={r.effort}>
                          <td className="name" title={t('agent.' + r.agent)}>
                            <span className="ident">
                              <Dot color={c} />
                              {r.model}
                            </span>
                          </td>
                          <td className={r.effort ? 'text' : 'text muted'}>{r.effort || t('effort.none')}</td>
                          <td>{fmtInt(r.requests)}</td>
                          <td>
                            <span className="share">
                              <span className="share-bar" aria-hidden="true">
                                <i style={{ width: Math.max(pct, 1.5) + '%', background: c }} />
                              </span>
                              <span className="share-pct">{pct.toFixed(1)}%</span>
                              <span className="share-val">{noPrice ? t('usage.noPrice') : fmtUSD(r.cost_usd)}</span>
                            </span>
                          </td>
                          {perReq(r)}
                          <td>{fmtTok(r.input_side_tokens / r.requests)}</td>
                          <td>{fmtTok(r.output_tokens / r.requests)}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                  {rows.length > 1 && (
                    <tfoot>
                      <tr>
                        <td>{t('chart.total')}</td>
                        <td />
                        <td>{fmtInt(sum.requests)}</td>
                        <td>{fmtUSD(sum.cost)}</td>
                        {perReq({ cost_usd: sum.cost, requests: sum.requests, unpriced: sum.unpriced })}
                        <td>{fmtTok(sum.input / sum.requests)}</td>
                        <td>{fmtTok(sum.output / sum.requests)}</td>
                      </tr>
                    </tfoot>
                  )}
                </table>
              </div>
              {rows.length > FIRST && <ShowAll open={all} total={rows.length} onToggle={() => setAll(o => !o)} testId="models-all" />}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
