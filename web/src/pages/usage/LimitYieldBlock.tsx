import { useId, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Dot, Segmented } from '../../components/controls';
import { ShareImageDialog } from '../../components/ShareImage';
import { TableSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import { YIELD_MODEL_SHARE, YIELD_SEGMENT_PERCENT, type Agent, type LimitYield, type LimitYieldRow, type LimitYieldWindow } from '../../lib/api-types';
import { DASH, fmtDay, fmtDayTime, fmtFullDay, fmtInt, fmtTok, fmtTokTick, fmtUSD, fmtUSDTick, type Lang, type Translate } from '../../lib/format';
import { YIELD_MEASURES, type YieldMeasure } from '../../lib/hash';
import { dayKey } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { colorsFor } from './colors';
import { StatBlock } from './StatBlock';
import { columnValue, defaultPick, drawYieldImage, IMAGE_MAX_ROWS, imageColumns, imageRows, pageTheme, rankRows, rowKey, type YieldImageSpec } from './yieldImage';

const WEEKLY_WINDOW_MINUTES = 7 * 24 * 60;
/** Below this many segments a row's medians are shown muted: one or two segments are not much to go by. */
const FEW_SEGMENTS = 3;
/** The chart draws at most this many models, most segments first. */
const MAX_LINES = 6;

const measureOf = (r: LimitYieldRow, m: YieldMeasure) => (m === 'tokens' ? r.tokens : m === 'uncached' ? r.uncached : r.cost_usd);

type AgentRow = LimitYieldRow & { agent: Agent };

/** The table's rows: each agent's models, most segments first. */
const rowsOf = (windows: LimitYieldWindow[]): AgentRow[] => windows.flatMap(w => w.models.map(r => ({ ...r, agent: w.agent })));

/**
 * What the share image shows: the models picked, ranked by the chosen measure,
 * which gets a bar. How the numbers are measured (segments, the model share)
 * stays in the block's note: the image says only what a reader needs.
 */
function imageSpec(shown: AgentRow[], measure: YieldMeasure, from: number, to: number, t: Translate, lang: Lang): YieldImageSpec {
  const cols = imageColumns(measure);
  const fmtCol = (v: number | null, c: string) => (c === 'cost' ? fmtUSD(v) : fmtTok(v));
  const few = shown.some(r => r.segments < FEW_SEGMENTS);
  const end = Math.min(to, Date.now()) - 1;
  const sameYear = new Date(from).getFullYear() === new Date(end).getFullYear();
  return {
    title: t('stats.yield.title'),
    period: t('usage.rangeSub', { from: sameYear ? fmtDay(from, lang) : fmtFullDay(from, lang), to: fmtFullDay(end, lang) }),
    heads: [t('group.model'), ...cols.map(c => t('stats.yield.' + c))],
    rows: shown.map(r => {
      const primary = columnValue(r, cols[0]!);
      return {
        model: r.model,
        agent: r.agent,
        meta: t('agent.' + r.agent),
        values: cols.map(c => fmtCol(columnValue(r, c), c)),
        primary,
        week: primary == null ? null : t('stats.yield.imageWeek', { week: fmtCol(primary * 100, cols[0]!) }),
        few: r.segments < FEW_SEGMENTS,
      };
    }),
    note: t('stats.yield.imageNote') + (few ? ' ' + t('stats.yield.imageFew') : ''),
    slogan: t('share.slogan'),
    site: 'tokendot.app',
  };
}

/**
 * The share dialog of the block, with a pill per model above the preview: the
 * image lists the models ticked, from one up to IMAGE_MAX_ROWS of them. It
 * opens with the first IMAGE_MAX_ROWS by the chosen measure ticked. A model
 * name two agents report gets its agent in the pill.
 */
function YieldShareDialog({ rows, measure, from, to, onClose }: { rows: AgentRow[]; measure: YieldMeasure; from: number; to: number; onClose: () => void }) {
  const { t, lang } = useI18n();
  const labelId = useId();
  const ranked = rankRows(rows, measure);
  const [picked, setPicked] = useState(() => defaultPick(ranked));
  const shown = imageRows(ranked, picked);
  const full = picked.size >= IMAGE_MAX_ROWS;
  const shared = (r: AgentRow) => ranked.some(o => o.model === r.model && o.agent !== r.agent);
  const toggle = (key: string) =>
    setPicked(p => {
      const next = new Set(p);
      if (!next.delete(key)) next.add(key);
      return next;
    });

  return (
    <ShareImageDialog
      title={t('share.title')}
      alt={t('stats.yield.imageAlt', { title: t('stats.yield.title'), models: shown.map(r => r.model).join(', ') })}
      fileName={`tokendot-quota-${dayKey(Date.now())}.png`}
      drawKey={shown.map(rowKey).join('\n')}
      draw={() => drawYieldImage(imageSpec(shown, measure, from, to, t, lang), pageTheme())}
      onClose={onClose}
    >
      {ranked.length > 1 && (
        <div className="share-picks" role="group" aria-labelledby={labelId} data-testid="share-picks">
          <span id={labelId} className="share-picks-label">
            {t('stats.yield.imagePick')}
          </span>
          {ranked.map(r => {
            const key = rowKey(r);
            const on = picked.has(key);
            // The last model ticked stays; once the image is full, the rest wait.
            const locked = on ? picked.size === 1 : full;
            return (
              <label key={key} className={'share-pick' + (on ? ' on' : '')} aria-disabled={locked || undefined}>
                <input type="checkbox" checked={on} disabled={locked} onChange={() => toggle(key)} />
                {shared(r) ? t('stats.yield.imagePickShared', { model: r.model, agent: t('agent.' + r.agent) }) : r.model}
              </label>
            );
          })}
          {ranked.length > IMAGE_MAX_ROWS && <span className="share-picks-note">{t('stats.yield.imagePickMax', { n: IMAGE_MAX_ROWS })}</span>}
        </div>
      )}
    </ShareImageDialog>
  );
}

/** At most eight x labels, counted back from the latest cycle. */
function cycleTicks(n: number): number[] {
  const step = Math.ceil(n / 8);
  return Array.from({ length: n }, (_, i) => i).filter(i => (n - 1 - i) % step === 0);
}

/**
 * What 1% of the weekly quota bought: per agent and model, the medians over
 * the segments one model dominated, then one line per model across the quota
 * cycles. Limits belong to the account, so only the agent filter applies.
 * `ignored` says another filter is set.
 */
export function LimitYieldBlock({ from, to, agent, ignored, measure, onMeasure }: {
  from: number;
  to: number;
  agent: string;
  ignored: boolean;
  measure: YieldMeasure;
  onMeasure: (m: YieldMeasure) => void;
}) {
  const { t, lang } = useI18n();
  const params: Params = { from, to, agent };
  const res = useResource<LimitYield>('limit-yield' + JSON.stringify(params), s =>
    apiGet<LimitYield>('/stats/limit-yield', params, s).then(d => ({ windows: d.windows.filter(w => w.window_minutes === WEEKLY_WINDOW_MINUTES) })),
  );
  const pct = YIELD_SEGMENT_PERCENT;
  const share = Math.round(YIELD_MODEL_SHARE * 100);
  const [sharing, setSharing] = useState(false);
  const shareRows = res.data ? rowsOf(res.data.windows) : [];

  return (
    <StatBlock
      id="limit-yield"
      title={t('stats.yield.title')}
      wide
      note={t('stats.yield.note', { pct, share })}
      tools={
        <>
          <Segmented
            label={t('stats.yield.measure')}
            value={measure}
            onChange={onMeasure}
            options={YIELD_MEASURES.map(m => ({ value: m, label: t('stats.yield.' + m) }))}
          />
          {shareRows.length > 0 && (
            <button type="button" className="btn" onClick={() => setSharing(true)} aria-haspopup="dialog" data-testid="yield-share">
              {t('share.button')}
            </button>
          )}
        </>
      }
    >
      {sharing && shareRows.length > 0 && <YieldShareDialog rows={shareRows} measure={measure} from={from} to={to} onClose={() => setSharing(false)} />}
      <Block res={res} what={t('block.limitYield')} skeleton={<TableSkeleton rows={4} cols={6} />} minHeight={200}>
        {({ windows }) => {
          if (!windows.length) return <EmptyState>{t('stats.yield.none', { pct })}</EmptyState>;
          const rows = rowsOf(windows);
          const color = colorsFor('model', rows.map(r => r.model));
          const agentName = (a: Agent) => t('agent.' + a);
          const notes = windows.flatMap(w => [
            ...(w.mixed ? [{ key: w.agent + ':mixed', text: t('stats.yield.mixed', { agent: agentName(w.agent), n: w.mixed, count: fmtInt(w.mixed) }) }] : []),
            ...(w.no_local ? [{ key: w.agent + ':local', text: t('stats.yield.noLocal', { agent: agentName(w.agent), n: w.no_local, count: fmtInt(w.no_local) }) }] : []),
          ]);
          const foot = notes.length > 0 && (
            <div data-testid="yield-notes">
              {notes.map(n => (
                <p key={n.key} className="foot-note">
                  {n.text}
                </p>
              ))}
            </div>
          );
          if (!rows.length)
            return (
              <>
                <EmptyState>{t('stats.yield.noModel', { share })}</EmptyState>
                {foot}
              </>
            );

          // One x position per cycle start of any agent; each line joins its own cycles.
          const starts = [...new Set(windows.flatMap(w => w.cycles.map(c => c.start)))].sort((a, b) => a - b);
          const index = new Map(starts.map((s, i) => [s, i]));
          const lines = rows
            .map(r => {
              const values: (number | null)[] = starts.map(() => null);
              const counts: number[] = starts.map(() => 0);
              for (const c of windows.find(w => w.agent === r.agent)!.cycles) {
                const m = c.models.find(x => x.model === r.model);
                if (!m) continue;
                const i = index.get(c.start)!;
                values[i] = measureOf(m, measure);
                counts[i] = m.segments;
              }
              return { r, values, counts };
            })
            .filter(l => l.values.filter(v => v != null).length >= 2)
            .slice(0, MAX_LINES);
          const series: ChartSeries[] = lines.map(({ r, values }) => ({
            key: r.agent + ':' + r.model,
            name: t('stats.yield.series', { model: r.model, agent: agentName(r.agent) }),
            color: color(r.model),
            values,
          }));
          const counts = new Map(lines.map(l => [l.r.agent + ':' + l.r.model, l.counts]));
          const fmt = measure === 'cost' ? fmtUSD : fmtTok;

          return (
            <>
              {ignored && (
                <p className="block-flag" data-testid="yield-filter">
                  {t('stats.limits.filterNote')}
                </p>
              )}
              <div className="table-wrap">
                <table data-testid="yield-table">
                  <thead>
                    <tr>
                      <th>{t('group.model')}</th>
                      <th>{t('stats.yield.tokens')}</th>
                      <th>{t('stats.yield.uncached')}</th>
                      <th>{t('stats.yield.output')}</th>
                      <th>{t('stats.yield.cost')}</th>
                      <th>{t('stats.yield.segments')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map(r => {
                      const few = r.segments < FEW_SEGMENTS;
                      const cls = few ? 'muted' : undefined;
                      return (
                        <tr key={r.agent + ':' + r.model} data-agent={r.agent} data-model={r.model} className={few ? 'few' : undefined} title={few ? t('stats.yield.few', { n: FEW_SEGMENTS }) : undefined}>
                          <td className="name tool-cell">
                            <span className="tool-ident">
                              <span className="ident">
                                <Dot color={color(r.model)} />
                                {r.model}
                              </span>
                              <span className="muted">{agentName(r.agent)}</span>
                            </span>
                          </td>
                          <td className={cls} title={t('stats.yield.tokensTip', { lo: fmtTok(r.tokens_p25), hi: fmtTok(r.tokens_p75), week: fmtTok(r.tokens * 100) })} data-col="tokens">
                            {fmtTok(r.tokens)}
                          </td>
                          <td className={cls} data-col="uncached">
                            {fmtTok(r.uncached)}
                          </td>
                          <td className={cls} data-col="output">
                            {fmtTok(r.output)}
                          </td>
                          <td className={r.cost_usd == null ? 'muted' : cls} title={r.cost_usd == null ? t('stats.yield.unpriced') : t('stats.yield.costTip', { week: fmtUSD(r.cost_usd * 100) })} data-col="cost">
                            {r.cost_usd == null ? DASH : fmtUSD(r.cost_usd)}
                          </td>
                          <td className={cls} data-col="segments">
                            {fmtInt(r.segments)}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
              {foot}
              {series.length > 0 && (
                <>
                  <h3 className="section-title">{t('stats.yield.byCycle', { measure: t('stats.yield.' + measure) })}</h3>
                  <Chart
                    buckets={starts}
                    bucket="week"
                    series={series}
                    line
                    bridge
                    integer={false}
                    height={200}
                    endLabels={false}
                    fmt={fmt}
                    tick={measure === 'cost' ? fmtUSDTick : fmtTokTick}
                    xTicks={cycleTicks(starts.length)}
                    xLabel={i => fmtDay(starts[i]!, lang)}
                    tipTitle={i => t('stats.yield.cycle', { time: fmtDayTime(starts[i]!, lang) })}
                    tipSub={(s, i) => {
                      const n = counts.get(s.key)?.[i] ?? 0;
                      return t('stats.yield.segmentCount', { n, count: fmtInt(n) });
                    }}
                    gapTip={t('stats.yield.gap')}
                    ariaLabel={t('stats.yield.aria', { title: t('stats.yield.title'), n: starts.length })}
                    lang={lang}
                    t={t}
                  />
                  <div className="legend line-legend">
                    {series.map(x => (
                      <span key={x.key}>
                        <Dot color={x.color} />
                        {x.name}
                      </span>
                    ))}
                  </div>
                </>
              )}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
