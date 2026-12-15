// Stacked columns for additive measures, one line per group for medians and
// percentiles. Geometry, hover, keyboard and click-through follow the
// mockup's drawChart. A bucket is a day, or a shorter
// slot when the range is hours.
import { useLayoutEffect, useRef, useState, type KeyboardEvent, type MouseEvent as ReactMouseEvent, type ReactNode } from 'react';
import type { Bucket } from '../lib/api-types';
import { fmtDay, fmtDayWeek, fmtSlot, fmtTime, type Lang, type Translate } from '../lib/format';
import { logScale, niceScale, xTickIndexes, type FitScale } from '../lib/scale';
import { BUCKET_MS } from '../lib/time';

export interface ChartSeries {
  key: string;
  name: string;
  color: string;
  values: (number | null)[];
  /** A dashed line: a second statistic of the same thing, such as a P90 beside its P50. */
  dash?: boolean;
}

interface Props {
  buckets: number[];
  bucket: Bucket;
  series: ChartSeries[];
  line: boolean;
  /** Fill softly beneath each line down to the baseline (for cumulative series). */
  area?: boolean;
  /** A logarithmic y axis, for lines only. Its tick labels carry units, so they need more room. */
  log?: boolean;
  /** Counts get whole-number ticks. */
  integer: boolean;
  /** Each line runs on across buckets where it has no value, with a dot on every value: for series that each have values in only some of the buckets. */
  bridge?: boolean;
  /** Height in px; the axes keep their size. */
  height?: number;
  /** Room right of the plot for line-end labels, sized to the longest name. */
  endRoom?: number;
  /** False leaves line ends unlabelled, when the title or the legend already names the lines. */
  endLabels?: boolean;
  fmt: (v: number) => string;
  tick: (v: number) => string;
  /**
   * The y axis for a linear chart, given the largest value (the tallest stack
   * for columns) and every value: durations get round minutes, a rate an axis
   * fitted to its range. Without it the axis starts at 0 with round numbers.
   */
  scale?: (max: number, values: number[]) => FitScale;
  /** Which buckets get an x label, when the buckets are not days or slots (7-day windows). */
  xTicks?: number[];
  /** Custom x-axis tick label formatter for a bucket index; defaults to the bucket's date or time. */
  xLabel?: (index: number) => string;
  /** The tooltip's heading for a bucket; the date or slot by default. */
  tipTitle?: (index: number) => string;
  /** Secondary text shown beside a series' value in the tooltip, such as its sample count. */
  tipSub?: (series: ChartSeries, index: number) => string | undefined;
  /** More lines at the bottom of the tooltip, such as the denominators of a rate. */
  tipExtra?: (index: number) => ReactNode;
  /** The tooltip of a bucket with no value, such as one with too few samples for a rate; a function when the reason differs by bucket. */
  gapTip?: string | ((index: number) => string);
  ariaLabel: string;
  /** Opens a bucket, usually its sessions; without it the chart only shows. */
  onPick?: (index: number) => void;
  lang: Lang;
  t: Translate;
}

const MT = 8, MB = 22;

export function useWidth() {
  const ref = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    setW(el.clientWidth);
    const ro = new ResizeObserver(() => setW(el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, w] as const;
}

export function Chart({ buckets, bucket, series, line, area = false, log = false, integer, bridge = false, height: H = 248, endRoom = 118, endLabels = true, fmt, tick, scale: fit, xTicks, xLabel: customXLabel, tipTitle, tipSub, tipExtra, gapTip, ariaLabel, onPick, lang, t }: Props) {
  const [box, width] = useWidth();
  const ML = log ? 64 : 42;
  // 0 for day buckets, which are labelled by date, not by time of day.
  const slotMs = bucket === 'day' || bucket === 'week' ? 0 : BUCKET_MS[bucket];
  // Under a slot: the time, or the date where a new day starts.
  const xLabel = (i: number) => {
    if (customXLabel) return customXLabel(i);
    const ts = buckets[i]!;
    if (!slotMs) return fmtDay(ts, lang);
    const d = new Date(ts);
    return d.getHours() === 0 && d.getMinutes() === 0 ? fmtDay(ts, lang) : fmtTime(ts);
  };
  const tipRef = useRef<HTMLDivElement>(null);
  const [rawActive, setActive] = useState(-1);
  const [tipLeft, setTipLeft] = useState(0);
  const n = buckets.length;
  const active = rawActive >= 0 && rawActive < n ? rawActive : -1;
  const W = Math.max(width, 480);

  const stacks = buckets.map((_, i) => series.reduce((a, x) => a + (x.values[i] ?? 0), 0));
  const points = series.flatMap(x => x.values.filter((v): v is number => v != null));
  const stackMax = Math.max(0, ...stacks);
  const lineMax = Math.max(0, ...points);
  const ih = H - MT - MB;
  const lg = logScale(log ? points : []);
  const scale: FitScale = log
    ? { lo: lg.lo, top: lg.hi, ticks: lg.ticks }
    : fit
      ? fit(line ? lineMax : stackMax, line ? points : stacks)
      : { lo: 0, ...niceScale(line ? lineMax : stackMax, integer) };
  // On the log axis a value below the lowest tick, such as 0 ms, sits on it.
  const Y = log
    ? (v: number) => MT + ih - (Math.log10(Math.max(v, lg.lo) / lg.lo) / Math.log10(lg.hi / lg.lo)) * ih
    : (v: number) => MT + ih - ((v - scale.lo) / (scale.top - scale.lo)) * ih;

  // End labels on lines only when they do not crowd each other; otherwise the legend carries identity.
  const ends = line
    ? series
        .map(x => {
          let i = n - 1;
          while (i >= 0 && x.values[i] == null) i--;
          return { x, i };
        })
        .filter(e => e.i >= 0)
    : [];
  const labelOK =
    line &&
    endLabels &&
    ends.length <= 4 &&
    ends
      .map(e => Y(e.x.values[e.i]!))
      .sort((a, b) => a - b)
      .every((y, i, a) => i === 0 || y - a[i - 1]! >= 13);
  const MR = labelOK ? endRoom : line ? 10 : 4;
  const iw = W - ML - MR;
  const band = iw / Math.max(1, n);
  const X = (i: number) => ML + band * i + band / 2;
  const bw = Math.max(2, Math.min(20, band * 0.64));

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
      setActive(a => (a < 0 || a >= n ? n - 1 : Math.max(0, Math.min(n - 1, a + (e.key === 'ArrowRight' ? 1 : -1)))));
    } else if (e.key === 'Enter' && active >= 0 && onPick) {
      onPick(active);
    } else if (e.key === 'Escape') {
      setActive(-1);
    }
  };

  const tipList =
    active < 0
      ? []
      : series
          .filter(x => x.values[active] != null && (line || x.values[active]! > 0))
          .sort((a, b) => b.values[active]! - a.values[active]!);

  return (
    <div className="chart" ref={box} style={H !== 248 ? { minHeight: H } : undefined}>
      {width > 0 && (
        <svg
          viewBox={`0 0 ${W} ${H}`}
          height={H}
          tabIndex={0}
          role="img"
          aria-label={ariaLabel}
          onKeyDown={onKey}
          onBlur={() => setActive(-1)}
        >
          {scale.ticks.map(v => (
            <g key={v}>
              <line x1={ML} x2={ML + iw} y1={Y(v)} y2={Y(v)} stroke={v === scale.ticks[0] && (log || v === 0) ? 'var(--axis)' : 'var(--grid)'} strokeWidth={1} />
              <text x={ML - 8} y={Y(v) + 4} textAnchor="end" className="axis-text">
                {tick(v)}
              </text>
            </g>
          ))}
          {(xTicks ?? xTickIndexes(buckets, slotMs)).map(i => (
            <text key={i} x={X(i)} y={H - 6} textAnchor="middle" className="axis-text">
              {xLabel(i)}
            </text>
          ))}
          {line ? (
            <>
              {series.map(x => {
                let d = '', fillD = '', pen = false, segStart = -1, segEnd = -1;
                const baseY = Y(scale.lo).toFixed(1);
                const flushFill = () => {
                  if (area && segStart >= 0 && segEnd > segStart) {
                    fillD += `L${X(segEnd).toFixed(1)} ${baseY}L${X(segStart).toFixed(1)} ${baseY}Z`;
                  }
                  segStart = -1;
                  segEnd = -1;
                };
                x.values.forEach((v, i) => {
                  if (v == null) {
                    if (!bridge) {
                      pen = false;
                      flushFill();
                    }
                    return;
                  }
                  const pt = X(i).toFixed(1) + ' ' + Y(v).toFixed(1);
                  d += (pen ? 'L' : 'M') + pt;
                  if (area) fillD += (pen ? 'L' : 'M') + pt;
                  if (!pen) segStart = i;
                  segEnd = i;
                  pen = true;
                });
                flushFill();
                // A value with no neighbour on either side has no segment to
                // show it, so it gets a dot of its own. A bridged line marks
                // every value, so the buckets it runs across read as empty.
                const alone = x.values.flatMap((v, i) => (v != null && (bridge || (x.values[i - 1] == null && x.values[i + 1] == null)) ? [i] : []));
                return (
                  <g key={x.key}>
                    {area && fillD && <path d={fillD} fill={x.color} fillOpacity={0.1} stroke="none" />}
                    <path d={d} fill="none" stroke={x.color} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" strokeDasharray={x.dash ? '5 4' : undefined} />
                    {alone.map(i => (
                      <circle key={i} cx={X(i)} cy={Y(x.values[i]!)} r={2.5} fill={x.color} />
                    ))}
                  </g>
                );
              })}
              {ends.map(e => {
                const y = Y(e.x.values[e.i]!);
                return (
                  <g key={e.x.key}>
                    <circle cx={X(e.i)} cy={y} r={4} fill={e.x.color} stroke="var(--surface)" strokeWidth={2} />
                    {labelOK && (
                      <text x={X(e.i) + 10} y={y + 4} className="end-label">
                        {e.x.name}
                      </text>
                    )}
                  </g>
                );
              })}
              {active >= 0 && <line x1={X(active)} x2={X(active)} y1={MT} y2={MT + ih} stroke="var(--ink-3)" strokeWidth={1} />}
            </>
          ) : (
            buckets.map((_, i) => <Column key={i} i={i} series={series} x0={X(i) - bw / 2} bw={bw} Y={Y} dim={active >= 0 && active !== i} />)
          )}
          <rect
            x={ML}
            y={MT}
            width={iw}
            height={ih}
            fill="transparent"
            style={onPick ? { cursor: 'pointer' } : undefined}
            onPointerMove={e => setActive(at(e))}
            onPointerLeave={() => setActive(-1)}
            onClick={onPick && (e => onPick(at(e)))}
          />
        </svg>
      )}
      {active >= 0 && (
        <div className="tip" role="status" ref={tipRef} style={{ left: tipLeft, top: 12 }}>
          <div className="tip-date">{tipTitle ? tipTitle(active) : slotMs ? fmtSlot(buckets[active]!, slotMs, lang) : fmtDayWeek(buckets[active]!, lang)}</div>
          {tipList.map(x => {
            const sub = tipSub?.(x, active);
            return (
              <div className="tip-row" key={x.key}>
                <i className={x.dash ? 'tip-key dash' : 'tip-key'} style={{ color: x.color, background: x.dash ? undefined : x.color }} />
                <span className="tip-name">{x.name}</span>
                <span className="tip-val">{fmt(x.values[active]!)}</span>
                {sub && <span className="tip-sub">{sub}</span>}
              </div>
            );
          })}
          {tipList.length === 0 ? (
            <div className="tip-name">{(typeof gapTip === 'function' ? gapTip(active) : gapTip) ?? t(slotMs ? 'chart.noUsageSlot' : 'chart.noUsageDay')}</div>
          ) : (
            !line &&
            tipList.length > 1 && (
              <div className="tip-row tip-total">
                <span className="tip-name">{t('chart.total')}</span>
                <span className="tip-val">{fmt(tipList.reduce((a, x) => a + x.values[active]!, 0))}</span>
              </div>
            )
          )}
          {tipExtra?.(active)}
          {onPick && <div className="tip-hint">{t(slotMs ? 'chart.clickHintSlot' : 'chart.clickHint')}</div>}
        </div>
      )}
    </div>
  );
}

/** One day's stack: 2px surface gaps between segments, only the top one rounded. */
export function Column({ i, series, x0, bw, Y, dim }: { i: number; series: ChartSeries[]; x0: number; bw: number; Y: (v: number) => number; dim: boolean }) {
  const live = series.filter(x => (x.values[i] ?? 0) > 0);
  let acc = 0;
  return (
    <g opacity={dim ? 0.45 : 1}>
      {live.map((x, j) => {
        const v = x.values[i]!;
        const y1 = Y(acc + v), y0 = Y(acc);
        acc += v;
        let hh = y0 - y1;
        const gap = j > 0 && hh > 3 ? 2 : 0;
        hh -= gap;
        const r = j === live.length - 1 ? Math.min(4, bw / 2, hh) : 0;
        return (
          <path
            key={x.key}
            fill={x.color}
            d={`M${x0} ${y1 + hh}V${y1 + r}Q${x0} ${y1} ${x0 + r} ${y1}H${x0 + bw - r}Q${x0 + bw} ${y1} ${x0 + bw} ${y1 + r}V${y1 + hh}Z`}
          />
        );
      })}
    </g>
  );
}
