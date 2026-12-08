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

/** The presets that start at a calendar boundary rather than a number of days back: today, and this week so far. */
export type CalendarPreset = 'today' | 'week';

export function isCalendarPreset(range: Range): range is CalendarPreset {
  return range === 'today' || range === 'week';
}

/** The calendar days a calendar preset covers up to today, inclusive. Weeks start on Monday, as in the custom picker's shortcuts. */
export function calendarDays(range: CalendarPreset, now: number = Date.now()): number {
  return range === 'today' ? 1 : ((new Date(now).getDay() + 6) % 7) + 1;
}

/**
 * The period a range covers and the bucket its chart uses. A range of days is
 * `lastDays`; today and this week are the days since their first midnight,
 * bucketed like a custom range of those days. A range of hours ends at the end
 * of the bucket that holds `now`, so it always shows whole buckets and the
 * newest one is the one filling up.
 */
export function rangeSpan(range: Preset, now: number = Date.now()): Span & { bucket: Bucket } {
  if (isCalendarPreset(range)) {
    const days = calendarDays(range, now);
    return { ...lastDays(days, now), bucket: days <= CUSTOM_HOURLY_DAYS ? 'hour' : 'day' };
  }
  const h = HOUR_RANGES[range];
  if (!h) return { ...lastDays(range as number, now), bucket: 'day' };
  const step = BUCKET_MS[h.bucket];
  const to = Math.floor(now / step) * step + step;
  return { from: to - h.hours * HOUR_MS, to, bucket: h.bucket };
}

/** Custom ranges up to this many days get hourly (or finer) buckets; longer ones a bar per day. */
const CUSTOM_HOURLY_DAYS = 2;

export interface CustomDraft {
  startDay: string;
  /** Start hour of startDay, 0..23. */
  startHour: number;
  endDay: string;
  /** End hour of endDay, 1..24 (24 is the end of endDay, i.e. midnight of the next day). */
  endHour: number;
}

function pad2(n: number): string {
  return String(n).padStart(2, '0');
}

/** True when either bound of a custom range specifies an hour ("YYYY-MM-DDTHH"). */
export function customHasTime(from: string, to: string): boolean {
  return from.includes('T') || to.includes('T');
}

/** Parse a local hour key "YYYY-MM-DDTHH" (00..23) to ms, or null when malformed. */
export function hourTime(key: string): number | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2})$/.exec(key);
  if (!m) return null;
  const y = +m[1]!, mo = +m[2]! - 1, d = +m[3]!, h = +m[4]!;
  if (h > 23) return null;
  // Validate the calendar date separately from the hour so a DST spring-forward gap hour stays accepted.
  const mid = new Date(y, mo, d);
  if (mid.getFullYear() !== y || mid.getMonth() !== mo || mid.getDate() !== d) return null;
  return new Date(y, mo, d, h).getTime();
}

/** Shift a "YYYY-MM-DD" key by `delta` calendar days. */
export function addLocalDays(day: string, delta: number): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day);
  if (!m) return day;
  return dayKey(new Date(+m[1]!, +m[2]! - 1, +m[3]! + delta).getTime());
}

/**
 * Encode a picker draft into hash bounds. Whole-day selections (00:00–24:00)
 * stay as "YYYY-MM-DD" pairs; hour-level selections use "YYYY-MM-DDTHH" with
 * standard 00..23 hours (24:00 becomes next day's T00).
 */
export function encodeCustomRange(d: CustomDraft): { from: string; to: string } {
  if (d.startHour === 0 && d.endHour === 24) return { from: d.startDay, to: d.endDay };
  const from = `${d.startDay}T${pad2(d.startHour)}`;
  const to = d.endHour === 24 ? `${addLocalDays(d.endDay, 1)}T00` : `${d.endDay}T${pad2(d.endHour)}`;
  return { from, to };
}

/** Decode valid hash bounds (day or hour keys) into a picker draft, or null when malformed/empty. */
export function decodeCustomRange(from: string, to: string): CustomDraft | null {
  let startDay: string, startHour: number;
  if (daySpan(from)) {
    startDay = from;
    startHour = 0;
  } else if (hourTime(from) != null) {
    startDay = from.slice(0, 10);
    startHour = +from.slice(11, 13);
  } else {
    return null;
  }
  let endDay: string, endHour: number;
  if (daySpan(to)) {
    endDay = to;
    endHour = 24;
  } else if (hourTime(to) != null) {
    const h = +to.slice(11, 13);
    if (h === 0) {
      endDay = addLocalDays(to.slice(0, 10), -1);
      endHour = 24;
    } else {
      endDay = to.slice(0, 10);
      endHour = h;
    }
  } else {
    return null;
  }
  if (startDay > endDay || (startDay === endDay && startHour >= endHour)) return null;
  return { startDay, startHour, endDay, endHour };
}

/** Build an initial picker draft matching the currently shown preset span. */
export function draftFromSpan(span: Span, hourly: boolean): CustomDraft {
  if (!hourly) return { startDay: dayKey(span.from), startHour: 0, endDay: dayKey(span.to - 1), endHour: 24 };
  const hours = Math.max(1, Math.round((span.to - span.from) / HOUR_MS));
  const endMs = Math.ceil(span.to / HOUR_MS) * HOUR_MS;
  const startMs = endMs - hours * HOUR_MS;
  return decodeCustomRange(hourKey(startMs), hourKey(endMs))!;
}

/** The number of calendar days from `from` to `to`, both included; 0 when either is malformed. */
export function customDays(from: string, to: string): number {
  const s = customSpan(from, to);
  // Rounding absorbs the hour a daylight-saving change adds or removes.
  return s ? Math.round((s.to - s.from) / BUCKET_MS.day) : 0;
}

/** The number of hours from `from` to `to`; 0 when malformed or backwards. */
export function customHours(from: string, to: string): number {
  const s = customSpan(from, to);
  return s ? Math.max(1, Math.round((s.to - s.from) / HOUR_MS)) : 0;
}

/**
 * Span and chart bucket of a custom range ("YYYY-MM-DD" or "YYYY-MM-DDTHH"),
 * or null when either bound is malformed or not in order.
 */
export function customSpan(from: string, to: string): (Span & { bucket: Bucket }) | null {
  const fromMs = daySpan(from)?.from ?? hourTime(from);
  const toMs = daySpan(to)?.to ?? hourTime(to);
  if (fromMs == null || toMs == null || toMs <= fromMs) return null;
  let bucket: Bucket;
  if (!customHasTime(from, to)) {
    const days = Math.round((toMs - fromMs) / BUCKET_MS.day);
    bucket = days <= CUSTOM_HOURLY_DAYS ? 'hour' : 'day';
  } else {
    const hours = Math.max(1, Math.round((toMs - fromMs) / HOUR_MS));
    bucket = hours <= 2 ? '5m' : hours <= 6 ? '15m' : hours <= CUSTOM_HOURLY_DAYS * 24 ? 'hour' : 'day';
  }
  return { from: fromMs, to: toMs, bucket };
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
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
}

/** "YYYY-MM-DDTHH" of the local hour containing ts. */
export function hourKey(ts: number): string {
  const d = new Date(ts);
  return `${dayKey(ts)}T${pad2(d.getHours())}`;
}

/** "YYYY-MM-DDTHHMM_<minutes>" of the slot of length `ms` that starts at ts, in local time. */
export function slotKey(ts: number, ms: number): string {
  const d = new Date(ts);
  return `${dayKey(ts)}T${pad2(d.getHours())}${pad2(d.getMinutes())}_${Math.round(ms / MINUTE_MS)}`;
}

/** The span of a slot key, or null when the key is malformed. Slots last from 1 minute to a day. */
export function slotSpan(key: string): Span | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2})(\d{2})_(\d{1,4})$/.exec(key);
  if (!m) return null;
  const y = +m[1]!, mo = +m[2]! - 1, d = +m[3]!, h = +m[4]!, mi = +m[5]!, len = +m[6]!;
  if (h > 23 || mi > 59 || len < 1 || len > 1440) return null;
  const mid = new Date(y, mo, d);
  if (mid.getFullYear() !== y || mid.getMonth() !== mo || mid.getDate() !== d) return null;
  const from = new Date(y, mo, d, h, mi).getTime();
  return { from, to: from + len * MINUTE_MS };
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
