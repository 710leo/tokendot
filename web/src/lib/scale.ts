// Axis scales for the hand-drawn charts (ui-design.md §2.4), ported from the mockup.

export interface Scale {
  step: number;
  top: number;
  ticks: number[];
}

const STEPS = [0.1, 0.2, 0.25, 0.5, 1, 2, 2.5, 5, 10];

/**
 * A zero-based scale with three or four round ticks above zero.
 * Counts never get fractional ticks: "2.5 errors" is not a thing.
 */
export function niceScale(rawMax: number, integer = false): Scale {
  const max = rawMax > 0 && Number.isFinite(rawMax) ? rawMax : 1;
  const pow = Math.pow(10, Math.floor(Math.log10(max)));
  const candidates = STEPS.map(x => +(x * pow).toPrecision(6)).filter(x => !integer || (Number.isInteger(x) && x >= 1));
  const step = candidates.find(x => max / x <= 4) ?? (integer ? Math.max(1, Math.ceil(max / 4)) : 10 * pow);
  const top = Math.ceil(+(max / step).toPrecision(9)) * step;
  const ticks: number[] = [];
  for (let i = 0; i * step <= top + step / 2; i++) ticks.push(+(i * step).toPrecision(6));
  return { step, top, ticks };
}

/**
 * A logarithmic scale from the power of ten at or below the smallest value to
 * the one at or above the largest, with a tick on each power between. For
 * durations: spans run from milliseconds to minutes, and on a linear axis
 * only the slowest would be readable. Nothing goes below 1.
 */
export function logScale(values: number[]): { lo: number; hi: number; ticks: number[] } {
  const pos = values.filter(v => v > 0 && Number.isFinite(v));
  const max = pos.length ? Math.max(...pos) : 1000;
  const min = pos.length ? Math.max(1, Math.min(...pos)) : 1;
  const lo = Math.floor(Math.log10(min));
  const hi = Math.max(Math.ceil(Math.log10(max)), lo + 1);
  const ticks: number[] = [];
  for (let e = lo; e <= hi; e++) ticks.push(Math.pow(10, e));
  return { lo: ticks[0]!, hi: ticks[ticks.length - 1]!, ticks };
}

/** Days since 1970-01-01 for the local calendar date of ts. */
export function localDayNumber(ts: number): number {
  const d = new Date(ts);
  return Math.round(Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / 86_400_000);
}

/** Label spacings for buckets shorter than a day, in minutes. */
const SLOT_STEPS = [15, 30, 60, 120, 180, 360, 720];

/**
 * Which buckets get a label under the x axis.
 *
 * Day buckets: every day up to a week, Mondays up to a month, every other
 * Monday beyond. The alternation is anchored to the calendar, not the range
 * start, so labels stay put as the range moves.
 *
 * Shorter buckets (`slotMs` set): at most eight labels, on round times of day
 * such as every 15 minutes or every 3 hours, for the same reason.
 */
export function xTickIndexes(buckets: number[], slotMs = 0): number[] {
  const n = buckets.length;
  const out: number[] = [];
  if (slotMs > 0 && slotMs < 86_400_000) {
    const span = (n * slotMs) / 60_000;
    const step = SLOT_STEPS.find(s => s * 60_000 >= slotMs && span / s <= 8) ?? 720;
    buckets.forEach((ts, i) => {
      const d = new Date(ts);
      if ((d.getHours() * 60 + d.getMinutes()) % step === 0) out.push(i);
    });
    return out;
  }
  buckets.forEach((ts, i) => {
    if (n <= 7) {
      out.push(i);
      return;
    }
    if (new Date(ts).getDay() !== 1) return;
    // 1970-01-05 was a Monday, day number 4.
    const week = Math.floor((localDayNumber(ts) - 4) / 7);
    if (n <= 31 || week % 2 === 0) out.push(i);
  });
  return out;
}
