import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { ShareBar } from '../../charts/ShareBar';
import { Block } from '../../components/Block';
import { Dot } from '../../components/controls';
import { LinesSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import type { TableRow } from '../../lib/api-types';
import { fmtUSD, roundShares } from '../../lib/format';
import { EmptyState } from '../EmptyState';
import { colorsFor } from './colors';
import { groupName } from './measures';
import { Num, Nums, StatBlock } from './StatBlock';

/** Where to look next when a token class takes a large share (usage-redesign.md §5.2). */
const LOOK: Record<string, string> = {
  output: 'stats.composition.look.output',
  cache_read: 'stats.composition.look.context',
  cache_write: 'stats.composition.look.cache',
  // Uncached input is cache misses for Codex; for Claude Code nearly all of it is advisor calls.
  input: 'stats.composition.look.input',
};

/**
 * What the cost was spent on, by token class: one share bar, then a line per
 * class with its share, its amount and the block that explains it. The four
 * amounts add up to the section's cost.
 */
export function CompositionBlock({ scope }: { scope: Params }) {
  const { t } = useI18n();
  const res = useResource<TableRow[]>('composition' + JSON.stringify(scope), s => apiGet('/usage/table', { ...scope, group: 'token_type' }, s));
  return (
    <StatBlock id="composition" title={t('stats.composition.title')} note={t('stats.composition.note')} wide>
      <Block res={res} what={t('block.composition')} skeleton={<LinesSkeleton lines={3} />} minHeight={96}>
        {rows => {
          const sorted = rows.filter(r => r.cost_usd > 0).sort((a, b) => b.cost_usd - a.cost_usd);
          if (!sorted.length) return <EmptyState>{t('empty.measure.cost')}</EmptyState>;
          // Colors are the token classes' remembered slots, the same as in the cost chart split by token type.
          const color = colorsFor('token_type', sorted.map(r => r.key));
          const shares = roundShares(sorted.map(r => r.cost_usd));
          const total = sorted.reduce((a, r) => a + r.cost_usd, 0);
          const name = (r: TableRow) => groupName('token_type', r.key, r.name, t);
          const parts = sorted.map((r, i) => ({ key: r.key, value: r.cost_usd, color: color(r.key), title: `${name(r)} ${shares[i]!.toFixed(1)}%` }));
          return (
            <>
              <Nums>
                <Num label={t('chart.total')} value={fmtUSD(total)} />
              </Nums>
              <ShareBar parts={parts} label={t('stats.composition.aria', { parts: parts.map(p => p.title).join(', ') })} testId="composition-bar" />
              <ul className="comp-rows" data-testid="composition">
                {sorted.map((r, i) => (
                  <li key={r.key} data-key={r.key}>
                    <span className="ident">
                      <Dot color={color(r.key)} />
                      {name(r)}
                    </span>
                    <span className="comp-pct">{shares[i]!.toFixed(1)}%</span>
                    <span className="comp-val">{fmtUSD(r.cost_usd)}</span>
                    {LOOK[r.key] && <span className="comp-look">{t(LOOK[r.key]!)}</span>}
                  </li>
                ))}
              </ul>
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
