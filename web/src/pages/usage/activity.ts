// Trailing-year token activity data shaping for ActivityBlock:
// a 53-week Monday-first calendar grid (Daily), 53 weekly totals (Weekly),
// and a running cumulative total across every day (Cumulative).
import type { Series } from '../../lib/api-types';
import { dayKey, type Span } from '../../lib/time';

/** 52 full prior weeks plus the current week ending today (365–371 days). */
export const ACTIVITY_WEEKS = 53;

export type ActivityLevel = 0 | 1 | 2 | 3 | 4 | 5;

export interface ActivityPart {
  key: string;
  name: string;
  value: number;
}

export interface ActivityDay {
  ts: number;
  key: string;
  /** Week column, 0..ACTIVITY_WEEKS - 1. */
  col: number;
  /** Day of week, 0 = Monday .. 6 = Sunday. */
  row: number;
  total: number;
  level: ActivityLevel;
  /** Positive per-series contributors, largest first. */
  parts: ActivityPart[];
}

export interface ActivityWeek {
  startTs: number;
  endTs: number;
  total: number;
  activeDays: number;
  parts: ActivityPart[];
}

export interface ActivityMonth {
  col: number;
  dayIndex: number;
  ts: number;
}

export interface ActivitySummary {
  totalTokens: number;
  activeDays: number;
  totalDays: number;
  /** Average tokens across active days, or null when there are none. */
  avgActiveDay: number | null;
}

export interface ActivityData {
  days: ActivityDay[];
  weeks: ActivityWeek[];
  cumulative: number[];
  months: ActivityMonth[];
  summary: ActivitySummary;
  /** Distinct series keys present in the year, in the API's order. */
  seriesKeys: string[];
}

/**
 * Local calendar span for the trailing 53-week grid: starts at local midnight
 * on the Monday 52 weeks before this week's Monday, and ends at local midnight
 * tomorrow so today is the last cell.
 */
export function activitySpan(now: number = Date.now()): Span {
  const d = new Date(now);
  const y = d.getFullYear(), m = d.getMonth(), day = d.getDate();
  const today = new Date(y, m, day);
  const dow = (today.getDay() + 6) % 7;
  const from = new Date(y, m, day - dow - (ACTIVITY_WEEKS - 1) * 7);
  const to = new Date(y, m, day + 1);
  return { from: from.getTime(), to: to.getTime() };
}

/**
 * Quantile cutpoints across active days so outliers do not wash out normal
 * days, with the top ~12% standing out at level 5.
 */
const QUANTILES = [0.2, 0.45, 0.7, 0.88] as const;

/** Map daily token totals to 0 (no usage) or 1..5 intensity levels. */
export function activityLevels(values: readonly number[]): ActivityLevel[] {
  const pos = values.filter(v => v > 0).sort((a, b) => a - b);
  if (!pos.length) return values.map(() => 0);
  const min = pos[0]!, max = pos[pos.length - 1]!;
  if (min === max) return values.map(v => (v > 0 ? 3 : 0));
  const linear = (v: number): ActivityLevel => (v <= 0 ? 0 : (Math.min(5, Math.max(1, Math.ceil((v / max) * 5))) as ActivityLevel));
  if (pos.length < 5) return values.map(linear);
  const cuts = QUANTILES.map(q => pos[Math.floor(q * (pos.length - 1))]!);
  if (cuts[0] === cuts[3]) return values.map(linear);
  return values.map(v => {
    if (v <= 0) return 0;
    if (v <= cuts[0]!) return 1;
    if (v <= cuts[1]!) return 2;
    if (v <= cuts[2]!) return 3;
    if (v <= cuts[3]!) return 4;
    return 5;
  });
}

/**
 * Turn a daily token series covering `span` into the daily heatmap cells,
 * weekly aggregates, cumulative totals, month labels and summary numbers.
 */
export function buildActivity(series: Series, span: Span): ActivityData {
  // Index API buckets by local "YYYY-MM-DD" so DST shifts cannot skew day alignment.
  const byDay = new Map<string, number>();
  series.buckets.forEach((ts, i) => byDay.set(dayKey(ts), i));

  const start = new Date(span.from);
  const sy = start.getFullYear(), sm = start.getMonth(), sd = start.getDate();

  const rawDays: { ts: number; key: string; col: number; row: number; total: number; parts: ActivityPart[] }[] = [];
  const months: ActivityMonth[] = [];

  for (let i = 0; ; i++) {
    const dt = new Date(sy, sm, sd + i);
    const ts = dt.getTime();
    if (ts >= span.to) break;
    const key = dayKey(ts);
    const bi = byDay.get(key);
    const parts: ActivityPart[] = [];
    let total = 0;
    if (bi != null) {
      for (const s of series.series) {
        const v = s.values[bi] ?? 0;
        if (v > 0) {
          total += v;
          parts.push({ key: s.key, name: s.name, value: v });
        }
      }
      parts.sort((a, b) => b.value - a.value);
    }
    const col = Math.floor(i / 7);
    const row = i % 7;
    if (dt.getDate() === 1) months.push({ col, dayIndex: i, ts });
    rawDays.push({ ts, key, col, row, total, parts });
  }

  const levels = activityLevels(rawDays.map(d => d.total));
  const days: ActivityDay[] = rawDays.map((d, i) => ({ ...d, level: levels[i]! }));

  const weeks: ActivityWeek[] = [];
  const cumulative: number[] = [];
  let running = 0;
  let activeDays = 0;

  for (let i = 0; i < days.length; i++) {
    const d = days[i]!;
    running += d.total;
    cumulative.push(running);
    if (d.total > 0) activeDays++;

    let w = weeks[d.col];
    if (!w) {
      w = { startTs: d.ts, endTs: d.ts, total: 0, activeDays: 0, parts: [] };
      weeks[d.col] = w;
    }
    w.endTs = d.ts;
    w.total += d.total;
    if (d.total > 0) w.activeDays++;
    for (const p of d.parts) {
      const existing = w.parts.find(x => x.key === p.key);
      if (existing) existing.value += p.value;
      else w.parts.push({ ...p });
    }
  }
  for (const w of weeks) w.parts.sort((a, b) => b.value - a.value);

  return {
    days,
    weeks,
    cumulative,
    months,
    summary: {
      totalTokens: running,
      activeDays,
      totalDays: days.length,
      avgActiveDay: activeDays > 0 ? running / activeDays : null,
    },
    seriesKeys: series.series.map(s => s.key),
  };
}
