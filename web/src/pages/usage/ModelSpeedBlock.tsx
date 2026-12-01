import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Dot, SortIcon } from '../../components/controls';
import { TableSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import { GEN_MIN_TOKENS_AGY, GEN_MIN_TOKENS_CLAUDE, GEN_MIN_TOKENS_CODEX, MIN_RATE_SAMPLES, type SpanRow, type SpanStats } from '../../lib/api-types';
import { DASH, fmtDuration, fmtInt, type Translate } from '../../lib/format';
import { EmptyState } from '../EmptyState';
import { colorsFor } from './colors';
import { Num, Nums, StatBlock } from './StatBlock';

interface SpeedData {
  /** The model request row of the spans by type: every model together. */
  overall: SpanRow | undefined;
  /** The model request rows of the spans by name: one per model. */
  models: SpanRow[];
}

/**
 * How fast the models answer (implementation-plan.md §16.13, §16.17): the
 * generation speed and the time to first token of all model requests, then one
 * row per model that has either, most requests with a generation speed first.
 * Generation speed can measure different stretches of the response. The
 * model's dot is its color in the cost chart.
 */
export function ModelSpeedBlock({ scope }: { scope: Params }) {
  const { t } = useI18n();
  const nativeTimed = scope.agent === 'agy' || scope.agent === 'kimi-code';
  const res = useResource<SpeedData>('model-speed' + JSON.stringify(scope), s =>
    Promise.all([apiGet<SpanStats>('/usage/spans', { ...scope, by: 'type' }, s), apiGet<SpanStats>('/usage/spans', { ...scope, by: 'name' }, s)]).then(([byType, byName]) => ({
      overall: byType.spans.find(r => r.key === 'llm'),
      models: byName.spans.filter(r => r.type === 'llm'),
    })),
  );
  const note = t('stats.speed.note', { claude: GEN_MIN_TOKENS_CLAUDE, codex: GEN_MIN_TOKENS_CODEX, min: MIN_RATE_SAMPLES }) + ' ' + t('stats.speed.agyNote', { n: GEN_MIN_TOKENS_AGY });
  return (
    <StatBlock id="model-speed" title={t('stats.speed.title')} note={note} wide>
      <Block res={res} what={t('block.modelSpeed')} skeleton={<TableSkeleton rows={4} cols={4} />} minHeight={200}>
        {({ overall, models }) => {
          if (!overall?.count) return <EmptyState>{t('stats.noRequests')}</EmptyState>;
          // Models with requests but neither a generation speed nor a time to first token, most requests first.
          const neither = models.filter(r => r.count > 0 && !r.gen_timed && !r.ttft_timed).sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));
          const neitherLine = neither.length > 0 && (
            <p className="foot-note" data-testid="speed-untimed">
              {t(nativeTimed ? 'stats.speed.agyUntimed' : 'stats.speed.untimed', { n: neither.length, models: neither.map(r => r.name).join(t('list.sep')), codex: GEN_MIN_TOKENS_CODEX })}
            </p>
          );
          const rows = models.filter(r => r.gen_timed > 0 || r.ttft_timed > 0).sort((a, b) => b.gen_timed - a.gen_timed || a.name.localeCompare(b.name));
          if (!rows.length)
            return (
              <>
                <EmptyState>{t('stats.speed.none')}</EmptyState>
                {neitherLine}
              </>
            );
          const color = colorsFor('model', rows.map(r => r.name));
          const fastest = Math.max(0, ...rows.map(r => r.gen_tps ?? 0));
          return (
            <>
              <Nums>
                <Num testId="speed-gen" label={t('stats.speed.gen')} value={tps(overall.gen_tps, t)} title={genWhy(overall, t, nativeTimed)} />
                <Num testId="speed-ttft" label={t('stats.speed.ttft')} value={fmtDuration(overall.ttft_p50_ms, t)} title={ttftWhy(overall, t, nativeTimed)} />
                <span className="num-item speed-coverage">
                  <span data-testid="speed-coverage">{t('stats.speed.coverage', { n: overall.count, timed: fmtInt(overall.gen_timed), count: fmtInt(overall.count) })}</span>
                  <span className="speed-coverage-ttft" data-testid="speed-coverage-ttft">
                    {t('stats.speed.ttftCoverage', { n: overall.ttft_timed, timed: fmtInt(overall.ttft_timed), count: fmtInt(overall.count) })}
                  </span>
                </span>
              </Nums>
              <div className="table-wrap">
                <table className="speed-table" data-testid="speed-table">
                  <thead>
                    <tr>
                      <th>{t('group.model')}</th>
                      <th>{t('stats.speed.gen')}</th>
                      <th>{t('stats.speed.ttft')}</th>
                      <th aria-sort="descending">
                        {t('stats.speed.samples')}
                        <SortIcon />
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map(r => {
                      const c = color(r.name);
                      // The speed and its sample are muted, with the reason on hover, when there is none or too few to go by; the time to first token on its own sample.
                      const genNote = genWhy(r, t, nativeTimed);
                      const ttftNote = ttftWhy(r, t, nativeTimed);
                      return (
                        <tr key={r.key} data-model={r.name} className={genNote ? 'few' : undefined}>
                          <td className="name">
                            <span className="ident">
                              <Dot color={c} />
                              {r.name}
                            </span>
                          </td>
                          <td className={genNote ? 'speed-cell muted' : 'speed-cell'} title={genNote} data-col="gen">
                            <span className="speed-bar">
                              <span className="hbar-track" aria-hidden="true">
                                {r.gen_tps != null && fastest > 0 && <i style={{ width: Math.max(1, (r.gen_tps / fastest) * 100) + '%', background: c }} />}
                              </span>
                              <span className="speed-val">{tps(r.gen_tps, t)}</span>
                            </span>
                          </td>
                          <td className={ttftNote ? 'muted' : undefined} title={ttftNote ?? t('stats.speed.ttftSamples', { n: r.ttft_timed, count: fmtInt(r.ttft_timed) })} data-col="ttft">
                            {fmtDuration(r.ttft_p50_ms, t)}
                          </td>
                          <td className={genNote ? 'muted' : undefined} title={genNote} data-col="samples">
                            {t('stats.habits.of', { part: fmtInt(r.gen_timed), whole: fmtInt(r.count) })}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
              {neitherLine}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}

/**
 * Why a generation speed is missing or not to go by; undefined when it is fine.
 */
function genWhy(r: SpanRow, t: Translate, nativeTimed: boolean): string | undefined {
  if (r.gen_tps == null) return nativeTimed ? t('stats.speed.agyNoGen', { n: GEN_MIN_TOKENS_AGY }) : t('stats.speed.noGen', { n: GEN_MIN_TOKENS_CLAUDE });
  return r.gen_timed < MIN_RATE_SAMPLES ? t('stats.speed.few', { n: MIN_RATE_SAMPLES }) : undefined;
}

/**
 * Why a time to first token is missing or not to go by; undefined when it is
 * fine.
 */
function ttftWhy(r: SpanRow, t: Translate, nativeTimed: boolean): string | undefined {
  if (r.ttft_p50_ms == null) return t(nativeTimed ? 'usage.noTtft' : 'stats.speed.noTtft');
  return r.ttft_timed < MIN_RATE_SAMPLES ? t('stats.speed.fewTtft', { n: r.ttft_timed, count: fmtInt(r.ttft_timed), min: MIN_RATE_SAMPLES }) : undefined;
}

/** Output tokens per second as a whole number, "122 Token/秒"; a dash when there is none. */
function tps(v: number | null, t: Translate): string {
  return v == null ? DASH : t('stats.speed.tps', { n: fmtInt(v) });
}
