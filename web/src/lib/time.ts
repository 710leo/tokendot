// Ranges aligned to local midnight in the browser's time zone.

export interface Span {
  from: number;
  to: number;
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
