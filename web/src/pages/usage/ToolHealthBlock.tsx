import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { Block } from '../../components/Block';
import { SortIcon } from '../../components/controls';
import { TableSkeleton } from '../../components/Skeleton';
import type { Params } from '../../lib/api';
import { LARGE_RESULT_CHARS, MIN_RATE_SAMPLES } from '../../lib/api-types';
import { fmtInt, fmtLatency, fmtRate, fmtTokTick } from '../../lib/format';
import { EmptyState } from '../EmptyState';
import { FindingLinks } from './FindingLinks';
import { ShowAll, StatBlock } from './StatBlock';
import { useToolRows } from './ToolResultsBlock';

/** Rows shown before "show all": the tools that failed the most. */
const FIRST = 15;

/**
 * Which tools fail: one row per agent and tool, most failures first, with
 * the failures that repeated the same call. The rate is a plain number; it
 * means little for a tool called a handful of times, which is why the
 * failures come first.
 */
export function ToolHealthBlock({ scope, update }: { scope: Params; update: Update }) {
  const { t } = useI18n();
  const res = useToolRows(scope);
  const [all, setAll] = useState(false);
  return (
    <StatBlock id="tool-health" title={t('stats.health.title')} note={t('stats.health.note', { n: MIN_RATE_SAMPLES })} wide>
      <Block res={res} what={t('block.tools')} skeleton={<TableSkeleton rows={6} cols={7} />} minHeight={240}>
        {data => {
          if (!data.length) return <EmptyState>{t('stats.health.none')}</EmptyState>;
          const rows = [...data].sort((a, b) => b.failures - a.failures || b.calls - a.calls || (a.name < b.name ? -1 : 1));
          const shown = all ? rows : rows.slice(0, FIRST);
          return (
            <>
              <FindingLinks block="tool-health" update={update} />
              <div className="table-wrap">
                <table data-testid="tool-health">
                  <thead>
                    <tr>
                      <th>{t('stats.health.tool')}</th>
                      <th>{t('stats.health.calls')}</th>
                      <th>{t('stats.health.rate')}</th>
                      <th aria-sort="descending">
                        {t('stats.health.failures')}
                        <SortIcon />
                      </th>
                      <th>{t('stats.health.loops')}</th>
                      <th>{t('stats.health.p50')}</th>
                      <th>{t('stats.health.large', { size: fmtTokTick(LARGE_RESULT_CHARS) })}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map(r => (
                      <tr key={r.agent + ':' + r.name} data-tool={r.name} data-agent={r.agent}>
                        <td className="name tool-cell">
                          <span className="tool-ident" title={t('toolKind.' + r.kind)}>
                            <span className="mono">{r.name}</span>
                            <span className="muted">{t('agent.' + r.agent)}</span>
                          </span>
                        </td>
                        <td>{fmtInt(r.calls)}</td>
                        <td className={r.failure_rate == null ? 'muted' : undefined} title={r.failure_rate == null ? t('stats.health.fewOutcomes', { n: MIN_RATE_SAMPLES }) : undefined}>
                          {fmtRate(r.failure_rate)}
                        </td>
                        <td>{fmtInt(r.failures)}</td>
                        <td className={r.loop_failures ? undefined : 'muted'}>{fmtInt(r.loop_failures)}</td>
                        <td className={r.p50_ms == null ? 'muted' : undefined} title={r.p50_ms == null ? t('span.noTime') : undefined}>
                          {fmtLatency(r.p50_ms, t)}
                        </td>
                        <td className={r.large_results ? undefined : 'muted'}>{fmtInt(r.large_results)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              {rows.length > FIRST && <ShowAll open={all} total={rows.length} onToggle={() => setAll(o => !o)} testId="tools-all" />}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
