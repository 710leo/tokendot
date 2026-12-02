// Trailing-year daily token heatmap: 53 weekly columns × 7 Monday-first rows of
// rounded squares shaded with the ordinal blue ramp (--band-1..--band-5), with
// month labels along the bottom, hover/keyboard tooltips and day click-through.
import { useLayoutEffect, useRef, useState, type KeyboardEvent, type MouseEvent as ReactMouseEvent } from 'react';
import { fmtDayWeek, fmtFullDayWeek, fmtMonth, fmtTok, type Lang, type Translate } from '../lib/format';
import type { ActivityDay, ActivityLevel, ActivityMonth } from '../pages/usage/activity';
import { useWidth } from './Chart';

/** Fill token per intensity level (0 = no usage, 1..5 = ordinal blue ramp in tokens.css). */
export const ACTIVITY_FILLS: Record<ActivityLevel, string> = {
  0: 'var(--grid)',
  1: 'var(--band-1)',
  2: 'var(--band-2)',
  3: 'var(--band-3)',
  4: 'var(--band-4)',
  5: 'var(--band-5)',
};

const ROWS = 7;
const MONTH_PAD = 24;

interface Props {
  days: ActivityDay[];
  cols: number;
  months: ActivityMonth[];
  /** Agent label and color resolvers for multi-agent day tooltips. */
  agentName: (key: string, fallback: string) => string;
  agentColor: (key: string) => string;
  /** True when more than one agent appears in the year, so tooltips list agents. */
  multiAgent: boolean;
  ariaLabel: string;
  onPick?: (dayKey: string) => void;
  lang: Lang;
  t: Translate;
}

export function ActivityHeatmap({ days, cols, months, agentName, agentColor, multiAgent, ariaLabel, onPick, lang, t }: Props) {
  const [box, width] = useWidth();
  const tipRef = useRef<HTMLDivElement>(null);
  const [active, setActive] = useState(-1);
  const [tipPos, setTipPos] = useState({ left: 0, top: 0 });

  const W = Math.max(width, 480);
  const step = W / Math.max(1, cols);
  const gap = Math.max(2, +(step * 0.24).toFixed(2));
  const size = Math.max(4, +(step - gap).toFixed(2));
  const rx = Math.min(5, +(size * 0.28).toFixed(1));
  const gridW = (cols - 1) * step + size;
  const gridH = (ROWS - 1) * step + size;
  const H = Math.ceil(gridH + MONTH_PAD);
  const renderedH = width > 0 && width < W ? Math.round(H * (width / W)) : H;

  const activeDay = active >= 0 ? days[active] : undefined;
  const nowYear = new Date().getFullYear();

  useLayoutEffect(() => {
    if (!activeDay || !tipRef.current || !box.current) return;
    const bwidth = box.current.clientWidth;
    const scale = bwidth / W;
    const cx = (activeDay.col * step + size / 2) * scale;
    const cy = activeDay.row * step * scale;
    const tw = tipRef.current.offsetWidth;
    const th = tipRef.current.offsetHeight;
    const right = cx + 14;
    const left = Math.round(right + tw > bwidth ? Math.max(0, cx - 14 - tw) : right);
    const maxTop = Math.max(0, renderedH - th);
    const top = Math.max(0, Math.min(maxTop, Math.round(cy - 6)));
    setTipPos(p => (p.left === left && p.top === top ? p : { left, top }));
  }, [activeDay, width, W, step, size, renderedH]);

  const at = (e: ReactMouseEvent<SVGSVGElement>): number => {
    const b = e.currentTarget.getBoundingClientRect();
    if (!b.width || !b.height) return -1;
    const px = ((e.clientX - b.left) / b.width) * W;
    const py = ((e.clientY - b.top) / b.height) * H;
    if (px < 0 || py < 0 || px > gridW || py > gridH) return -1;
    const col = Math.min(cols - 1, Math.floor(px / step));
    const row = Math.min(ROWS - 1, Math.floor(py / step));
    const idx = col * ROWS + row;
    return idx >= 0 && idx < days.length ? idx : -1;
  };

  const onKey = (e: KeyboardEvent<SVGSVGElement>) => {
    const last = days.length - 1;
    if (last < 0) return;
    if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
      e.preventDefault();
      const d = e.key === 'ArrowRight' ? ROWS : -ROWS;
      setActive(a => (a < 0 ? last : Math.max(0, Math.min(last, a + d))));
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const d = e.key === 'ArrowDown' ? 1 : -1;
      setActive(a => (a < 0 ? last : Math.max(0, Math.min(last, a + d))));
    } else if (e.key === 'Enter' && active >= 0 && onPick) {
      onPick(days[active]!.key);
    } else if (e.key === 'Escape') {
      setActive(-1);
    }
  };

  return (
    <div className="chart heatmap" ref={box} style={{ minHeight: Math.max(120, renderedH) }}>
      {width > 0 && (
        <svg
          viewBox={`0 0 ${W} ${H}`}
          height={renderedH}
          tabIndex={0}
          role="img"
          aria-label={ariaLabel}
          style={active >= 0 && onPick ? { cursor: 'pointer' } : undefined}
          onPointerMove={e => setActive(at(e))}
          onPointerLeave={() => setActive(-1)}
          onClick={
            onPick &&
            (e => {
              const i = at(e);
              if (i >= 0) onPick(days[i]!.key);
            })
          }
          onKeyDown={onKey}
          onBlur={() => setActive(-1)}
        >
          {days.map(d => (
            <rect
              key={d.key}
              data-day={d.key}
              data-level={d.level}
              x={+(d.col * step).toFixed(2)}
              y={+(d.row * step).toFixed(2)}
              width={size}
              height={size}
              rx={rx}
              ry={rx}
              fill={ACTIVITY_FILLS[d.level]}
            />
          ))}
          {activeDay && (
            <rect
              pointerEvents="none"
              x={+(activeDay.col * step).toFixed(2)}
              y={+(activeDay.row * step).toFixed(2)}
              width={size}
              height={size}
              rx={rx}
              ry={rx}
              fill="none"
              stroke="var(--ink)"
              strokeWidth={1.5}
            />
          )}
          {months.map(m => {
            const x = m.col * step;
            const atEnd = x + 28 > gridW;
            return (
              <text
                key={m.ts}
                x={atEnd ? +gridW.toFixed(1) : +x.toFixed(1)}
                y={Math.round(gridH + 18)}
                textAnchor={atEnd ? 'end' : 'start'}
                className="axis-text"
              >
                {fmtMonth(m.ts, lang)}
              </text>
            );
          })}
        </svg>
      )}
      {activeDay && (
        <div className="tip" role="status" ref={tipRef} style={{ left: tipPos.left, top: tipPos.top }}>
          <div className="tip-date">
            {new Date(activeDay.ts).getFullYear() === nowYear ? fmtDayWeek(activeDay.ts, lang) : fmtFullDayWeek(activeDay.ts, lang)}
          </div>
          {activeDay.total === 0 ? (
            <div className="tip-name">{t('chart.noUsageDay')}</div>
          ) : multiAgent && activeDay.parts.length > 0 ? (
            <>
              {activeDay.parts.map(p => (
                <div className="tip-row" key={p.key}>
                  <i className="tip-key" style={{ background: agentColor(p.key) }} />
                  <span className="tip-name">{agentName(p.key, p.name)}</span>
                  <span className="tip-val">{fmtTok(p.value)}</span>
                </div>
              ))}
              {activeDay.parts.length > 1 && (
                <div className="tip-row tip-total">
                  <span className="tip-name">{t('chart.total')}</span>
                  <span className="tip-val">{fmtTok(activeDay.total)}</span>
                </div>
              )}
            </>
          ) : (
            <div className="tip-row">
              <i className="tip-key" style={{ background: 'var(--s1)' }} />
              <span className="tip-name">{t('measure.tokens')}</span>
              <span className="tip-val">{fmtTok(activeDay.total)}</span>
            </div>
          )}
          {onPick && <div className="tip-hint">{t('chart.clickHint')}</div>}
        </div>
      )}
    </div>
  );
}
