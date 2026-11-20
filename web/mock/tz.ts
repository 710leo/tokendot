// Calendar boundaries in an arbitrary IANA zone, without a date library.

const fmtCache = new Map<string, Intl.DateTimeFormat>();

function formatter(tz: string): Intl.DateTimeFormat {
  let f = fmtCache.get(tz);
  if (!f) {
    f = new Intl.DateTimeFormat('en-US', {
      timeZone: tz,
      hourCycle: 'h23',
      year: 'numeric',
      month: 'numeric',
      day: 'numeric',
      hour: 'numeric',
      minute: 'numeric',
      second: 'numeric',
    });
    fmtCache.set(tz, f);
  }
  return f;
}

export function validZone(tz: string): boolean {
  try {
    formatter(tz);
    return true;
  } catch {
    return false;
  }
}

interface Parts {
  y: number;
  m: number; // 0-based
  d: number;
  h: number;
  mi: number;
  s: number;
  wd: number; // 0 = Sunday
}

export function parts(ts: number, tz: string): Parts {
  const o: Record<string, number> = {};
  for (const p of formatter(tz).formatToParts(ts)) if (p.type !== 'literal') o[p.type] = +p.value;
  const y = o.year!, m = o.month! - 1, d = o.day!;
  return { y, m, d, h: o.hour!, mi: o.minute!, s: o.second!, wd: new Date(Date.UTC(y, m, d)).getUTCDay() };
}

function offset(ts: number, tz: string): number {
  const p = parts(ts, tz);
  return Date.UTC(p.y, p.m, p.d, p.h, p.mi, p.s) - Math.floor(ts / 1000) * 1000;
}

/** UTC ms of local midnight of y-m-d in tz. Date.UTC normalizes overflowing days. */
export function zonedMidnight(y: number, m: number, d: number, tz: string): number {
  const guess = Date.UTC(y, m, d);
  const o1 = offset(guess, tz);
  let t = guess - o1;
  const o2 = offset(t, tz);
  if (o2 !== o1) t = guess - o2;
  return t;
}

export function startOfDay(ts: number, tz: string): number {
  const p = parts(ts, tz);
  return zonedMidnight(p.y, p.m, p.d, tz);
}

export function addDays(dayStart: number, n: number, tz: string): number {
  const p = parts(dayStart, tz);
  return zonedMidnight(p.y, p.m, p.d + n, tz);
}

export function startOfWeek(ts: number, tz: string): number {
  const p = parts(ts, tz);
  const back = (p.wd + 6) % 7; // Monday-based
  return zonedMidnight(p.y, p.m, p.d - back, tz);
}
