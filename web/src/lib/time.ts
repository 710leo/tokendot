// Ranges aligned to local midnight in the browser's time zone, and rolling
// windows of hours aligned to the chart's buckets.
import type { Bucket } from './api-types';
import type { Preset, Range } from './hash';

export interface Span {
  from: number;
  to: number;
}

export const MINUTE_MS = 60_000;
export const HOUR_MS = 3_600_000;

/** Length of a bucket in ms; a day is nominal, since calendar days vary. */
export const BUCKET_MS: Record<Bucket, number> = { '5m': 5 * MINUTE_MS, '15m': 15 * MINUTE_MS, hour: HOUR_MS, day: 24 * HOUR_MS, week: 7 * 24 * HOUR_MS };

const HOUR_RANGES: Record<string, { hours: number; bucket: Bucket }> = {
  '1h': { hours: 1, bucket: '5m' },
  '6h': { hours: 6, bucket: '15m' },
  '24h': { hours: 24, bucket: 'hour' },
};

/** Hours of a rolling range, or 0 for a range of calendar days. */
export function rangeHours(range: Range): number {
  return HOUR_RANGES[range]?.hours ?? 0;
}

/**
 * The period a range covers and the bucket its chart uses. A range of days is
 * `lastDays`. A range of hours ends at the end of the bucket that holds `now`,
 * so it always shows whole buckets and the newest one is the one filling up.
 */
export function rangeSpan(range: Preset, now: number = Date.now()): Span & { bucket: Bucket } {
  const h = HOUR_RANGES[range];
  if (!h) return { ...lastDays(range as number, now), bucket: 'day' };
  const step = BUCKET_MS[h.bucket];
  const to = Math.floor(now / step) * step + step;
  return { from: to - h.hours * HOUR_MS, to, bucket: h.bucket };
}

/** Custom ranges up to this many days get a bar per hour; longer ones a bar per day. */
const CUSTOM_HOURLY_DAYS = 2;

/** The number of calendar days from `from` to `to`, both included; 0 when either is malformed. */
export function customDays(from: string, to: string): number {
  const a = daySpan(from), b = daySpan(to);
  // Rounding absorbs the hour a daylight-saving change adds or removes.
  return a && b && b.to > a.from ? Math.round((b.to - a.from) / BUCKET_MS.day) : 0;
}

/** From the start of `from` to the end of `to`, or null when the days are malformed or backwards. */
export function customSpan(from: string, to: string): (Span & { bucket: Bucket }) | null {
  const a = daySpan(from), b = daySpan(to);
  if (!a || !b || b.to <= a.from) return null;
  return { from: a.from, to: b.to, bucket: customDays(from, to) <= CUSTOM_HOURLY_DAYS ? 'hour' : 'day' };
}

/** The period the page's range selects, a preset or custom days. */
export function spanOf(s: { range: Range; from: string; to: string }, now: number = Date.now()): Span & { bucket: Bucket } {
  if (s.range !== 'custom') return rangeSpan(s.range, now);
  // decodeHash lets a custom range through only with valid days; the fallback is its default range.
  return customSpan(s.from, s.to) ?? { ...lastDays(30, now), bucket: 'day' };
}

function midnight(d: Date): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate());
}

/**
 * The last `days` calendar days including today: `to` is the start of
 * tomorrow, `from` is `days` local midnights earlier. Calendar arithmetic
 * keeps it right across daylight-saving changes, where a day is not 24 h.
 */
export function lastDays(days: number, now: number = Date.now()): Span {
  const today = midnight(new Date(now));
  const to = new Date(today.getFullYear(), today.getMonth(), today.getDate() + 1);
  const from = new Date(to.getFullYear(), to.getMonth(), to.getDate() - days);
  return { from: from.getTime(), to: to.getTime() };
}

/** "YYYY-MM-DD" of the local day containing ts. */
export function dayKey(ts: number): string {
  const d = new Date(ts);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

/** The local day for a "YYYY-MM-DD" key, or null when the key is malformed. */
export function daySpan(key: string): Span | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(key);
  if (!m) return null;
  const y = +m[1]!, mo = +m[2]! - 1, d = +m[3]!;
  const from = new Date(y, mo, d);
  if (from.getMonth() !== mo) return null;
  return { from: from.getTime(), to: new Date(y, mo, d + 1).getTime() };
}

export function timeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  } catch {
    return 'UTC';
  }
}
