import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource, type Resource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { LinesSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import { LARGE_RESULT_CHARS, type ToolRow } from '../../lib/api-types';
import { fmtInt, fmtTok, fmtTokTick } from '../../lib/format';
import { EmptyState } from '../EmptyState';
import { FindingLinks } from './FindingLinks';
import { Num, Nums, StatBlock } from './StatBlock';

/** The tools listed: those that returned the most. */
const TOP = 8;
const BAR_COLOR = 'var(--s1)';

/**
 * What fills the context from the tool side: the tools that returned the
 * most characters, with how much each call returned on average, and how many
 * calls returned a large result.
 */
export function ToolResultsBlock({ res, update }: { res: Resource<ToolRow[]>; update: Update }) {
  const { t } = useI18n();
  return (
    <StatBlock id="tool-results" title={t('stats.results.title')} note={t('stats.results.note', { size: fmtTokTick(LARGE_RESULT_CHARS) })} wide>
      <Block res={res} what={t('block.tools')} skeleton={<LinesSkeleton lines={6} />} minHeight={240}>
        {rows => {
          const top = [...rows].filter(r => r.result_chars > 0).sort((a, b) => b.result_chars - a.result_chars).slice(0, TOP);
          if (!top.length) return <EmptyState>{t('stats.results.none')}</EmptyState>;
          const max = top[0]!.result_chars;
          const large = rows.reduce((a, r) => a + r.large_results, 0);
          return (
            <>
              <Nums>
                <Num testId="large-results" label={t('stats.results.large', { size: fmtTokTick(LARGE_RESULT_CHARS) })} value={fmtInt(large)} />
              </Nums>
              <FindingLinks block="tool-results" update={update} />
              <ul className="hbars" data-testid="result-bars">
                {top.map(r => (
                  <li key={r.agent + ':' + r.name} data-tool={r.name} data-agent={r.agent}>
                    <span className="hbar-label" title={`${r.name} · ${t('agent.' + r.agent)}`}>
                      <span className="hbar-name">{r.name}</span>
                      <span className="muted">{t('agent.' + r.agent)}</span>
                    </span>
                    <span className="hbar-track" aria-hidden="true">
                      <i style={{ width: Math.max(1, (r.result_chars / max) * 100) + '%', background: BAR_COLOR }} />
                    </span>
                    <span className="hbar-val">{t('stats.results.chars', { n: fmtTok(r.result_chars) })}</span>
                    <span className="hbar-sub">{r.calls ? t('stats.results.perCall', { n: fmtTok(r.result_chars / r.calls) }) : '–'}</span>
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

/** GET /stats/tools, shared by the tool-results block and the tool-health table of the other section. */
export function useToolRows(scope: Params, on: boolean): Resource<ToolRow[]> {
  return useResource<ToolRow[]>(on ? 'tools' + JSON.stringify(scope) : null, s => apiGet('/stats/tools', scope, s));
}
