// The cache block's chart: the hit rate as a line on top and what the missed
// input cost, stacked by cause, below, in one SVG so both panels share the x
// axis, the crosshair and one tooltip. The hit-rate axis is fitted to the data
// (a rate between 93% and 99% is a flat line on 0–100); the cost axis starts at 0.
import { useLayoutEffect, useRef, useState, type KeyboardEvent, type MouseEvent as ReactMouseEvent } from 'react';
import type { Bucket } from '../lib/api-types';
import { fmtDay, fmtDayWeek, fmtRate, fmtSlot, fmtTime, fmtUSD, fmtUSDTick, type Lang, type Translate } from '../lib/format';
import { fitScale, niceScale, xTickIndexes } from '../lib/scale';
import { BUCKET_MS } from '../lib/time';
import { Column, useWidth, type ChartSeries } from './Chart';

interface Props {
  buckets: number[];
  bucket: Bucket;
  /** Percent per bucket; null where too few requests. */
  hitRate: (number | null)[];
  hitColor: string;
  /** Missed-input cost per cause, bottom of the stack first. */
  miss: ChartSeries[];
  /** The smallest bucket the hit rate is drawn for, for the tooltip of a gap. */
  minRequests: number;
  ariaLabel: string;
  onPick: (index: number) => void;
  lang: Lang;
  t: Translate;
}

const ML = 46, MR = 8, MT = 8, TOP = 92, GAP = 30, BOT = 124, MB = 22;
const H = MT + TOP + GAP + BOT + MB;
/** The hit-rate axis spans at least this many points, so noise does not fill the panel. */
export const HIT_MIN_SPAN = 5;

export function CacheChart({ buckets, bucket, hitRate, hitColor, miss, minRequests, ariaLabel, onPick, lang, t }: Props) {
  const [box, width] = useWidth();
  const tipRef = useRef<HTMLDivElement>(null);
  const [active, setActive] = useState(-1);
  const [tipLeft, setTipLeft] = useState(0);
  const n = buckets.length;
  const W = Math.max(width, 420);
  const iw = W - ML - MR;
  const band = iw / Math.max(1, n);
  const X = (i: number) => ML + band * i + band / 2;
  const bw = Math.max(2, Math.min(20, band * 0.64));
  const slotMs = bucket === 'day' || bucket === 'week' ? 0 : BUCKET_MS[bucket];

  const hit = fitScale(hitRate, HIT_MIN_SPAN, 0, 100);
  const anyHit = hitRate.some(v => v != null);
  const YH = (v: number) => MT + TOP - ((v - hit.lo) / (hit.top - hit.lo)) * TOP;
  const stackMax = Math.max(0, ...buckets.map((_, i) => miss.reduce((a, x) => a + (x.values[i] ?? 0), 0)));
  const cost = niceScale(stackMax);
  const b0 = MT + TOP + GAP;
  const YC = (v: number) => b0 + BOT - (v / cost.top) * BOT;

  let d = '';
  let pen = false;
  hitRate.forEach((v, i) => {
    if (v == null) {
      pen = false;
      return;
    }
    d += (pen ? 'L' : 'M') + X(i).toFixed(1) + ' ' + YH(v).toFixed(1);
    pen = true;
  });
  const alone = hitRate.flatMap((v, i) => (v != null && hitRate[i - 1] == null && hitRate[i + 1] == null ? [i] : []));
  let last = n - 1;
  while (last >= 0 && hitRate[last] == null) last--;

  useLayoutEffect(() => {
    if (active < 0 || !tipRef.current || !box.current) return;
    const bwidth = box.current.clientWidth;
    const px = X(active) * (bwidth / W);
    const tw = tipRef.current.offsetWidth;
    setTipLeft(Math.round(px + 14 + tw > bwidth ? px - 14 - tw : px + 14));
  });

  const at = (e: ReactMouseEvent<SVGRectElement>) => {
    const b = (e.currentTarget.ownerSVGElement as SVGSVGElement).getBoundingClientRect();
    return Math.max(0, Math.min(n - 1, Math.floor((((e.clientX - b.left) / b.width) * W - ML) / band)));
  };
  const onKey = (e: KeyboardEvent<SVGSVGElement>) => {
    if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
      e.preventDefault();
      setActive(a => (a < 0 ? n - 1 : Math.max(0, Math.min(n - 1, a + (e.key === 'ArrowRight' ? 1 : -1)))));
    } else if (e.key === 'Enter' && active >= 0) {
      onPick(active);
    } else if (e.key === 'Escape') {
      setActive(-1);
    }
  };
  const xLabel = (ts: number) => {
    if (!slotMs) return fmtDay(ts, lang);
    const dt = new Date(ts);
    return dt.getHours() === 0 && dt.getMinutes() === 0 ? fmtDay(ts, lang) : fmtTime(ts);
  };

  const tipMiss = active < 0 ? [] : miss.filter(x => (x.values[active] ?? 0) > 0);
  const tipHit = active < 0 ? null : hitRate[active];

  return (
    <div className="chart" ref={box} style={{ minHeight: H }}>
      {width > 0 && (
        <svg viewBox={`0 0 ${W} ${H}`} height={H} tabIndex={0} role="img" aria-label={ariaLabel} onKeyDown={onKey} onBlur={() => setActive(-1)}>
          {(anyHit ? hit.ticks : []).map(v => (
            <g key={'h' + v}>
              <line x1={ML} x2={ML + iw} y1={YH(v)} y2={YH(v)} stroke="var(--grid)" strokeWidth={1} />
              <text x={ML - 8} y={YH(v) + 4} textAnchor="end" className="axis-text">
                {v + '%'}
              </text>
            </g>
          ))}
          {/* A fitted axis changes how the line reads, so it is said on the chart, not only in the block's note. */}
          {anyHit && hit.lo > 0 && (
            <text x={ML} y={MT + TOP + 16} className="axis-text" data-testid="hit-axis-from">
              {t('stats.cache.axisFrom', { v: hit.lo + '%' })}
            </text>
          )}
          {anyHit ? (
            <g>
              <path d={d} fill="none" stroke={hitColor} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
              {alone.map(i => (
                <circle key={i} cx={X(i)} cy={YH(hitRate[i]!)} r={2.5} fill={hitColor} />
              ))}
              {last >= 0 && <circle cx={X(last)} cy={YH(hitRate[last]!)} r={4} fill={hitColor} stroke="var(--surface)" strokeWidth={2} />}
            </g>
          ) : (
            <text x={ML + iw / 2} y={MT + TOP / 2 + 4} textAnchor="middle" className="axis-text" data-testid="no-hit-rate">
              {t('stats.cache.noHitRate', { n: minRequests })}
            </text>
          )}
          {cost.ticks.map(v => (
            <g key={'c' + v}>
              <line x1={ML} x2={ML + iw} y1={YC(v)} y2={YC(v)} stroke={v === 0 ? 'var(--axis)' : 'var(--grid)'} strokeWidth={1} />
              <text x={ML - 8} y={YC(v) + 4} textAnchor="end" className="axis-text">
                {fmtUSDTick(v)}
              </text>
            </g>
          ))}
          {buckets.map((_, i) => (
            <Column key={i} i={i} series={miss} x0={X(i) - bw / 2} bw={bw} Y={YC} dim={active >= 0 && active !== i} />
          ))}
          {xTickIndexes(buckets, slotMs).map(i => (
            <text key={i} x={X(i)} y={H - 6} textAnchor="middle" className="axis-text">
              {xLabel(buckets[i]!)}
            </text>
          ))}
          {active >= 0 && <line x1={X(active)} x2={X(active)} y1={MT} y2={MT + TOP} stroke="var(--ink-3)" strokeWidth={1} />}
          <rect
            x={ML}
            y={MT}
            width={iw}
            height={TOP + GAP + BOT}
            fill="transparent"
            style={{ cursor: 'pointer' }}
            onPointerMove={e => setActive(at(e))}
            onPointerLeave={() => setActive(-1)}
            onClick={e => onPick(at(e))}
          />
        </svg>
      )}
      {active >= 0 && (
        <div className="tip" role="status" ref={tipRef} style={{ left: tipLeft, top: 12 }}>
          <div className="tip-date">{slotMs ? fmtSlot(buckets[active]!, slotMs, lang) : fmtDayWeek(buckets[active]!, lang)}</div>
          <div className="tip-row">
            <i className="tip-key" style={{ background: hitColor }} />
            <span className="tip-name">{t('stats.cache.hitRate')}</span>
            <span className="tip-val">{fmtRate(tipHit)}</span>
          </div>
          {tipHit == null && <div className="tip-name">{t('stats.cache.fewRequests', { n: minRequests })}</div>}
          {tipMiss.map(x => (
            <div className="tip-row" key={x.key}>
              <i className="tip-key" style={{ background: x.color }} />
              <span className="tip-name">{x.name}</span>
              <span className="tip-val">{fmtUSD(x.values[active]!)}</span>
            </div>
          ))}
          {tipMiss.length > 1 && (
            <div className="tip-row tip-total">
              <span className="tip-name">{t('stats.cache.missTotal')}</span>
              <span className="tip-val">{fmtUSD(tipMiss.reduce((a, x) => a + x.values[active]!, 0))}</span>
            </div>
          )}
          <div className="tip-hint">{t(slotMs ? 'chart.clickHintSlot' : 'chart.clickHint')}</div>
        </div>
      )}
    </div>
  );
}
