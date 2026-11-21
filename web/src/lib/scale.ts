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

/** A linear scale whose bottom tick is `lo`, not necessarily zero. */
export interface FitScale {
  lo: number;
  top: number;
  ticks: number[];
}

/**
 * A linear scale fitted to the values instead of starting at zero, for a
 * rate that moves in a narrow band: a cache hit rate between 93% and 99% is
 * a flat line on a 0–100 axis. The axis spans at least `minSpan`, so noise of
 * a tenth of a point does not fill the chart, and stays within [floor, ceil].
 */
export function fitScale(values: readonly (number | null)[], minSpan: number, floor = -Infinity, ceil = Infinity): FitScale {
  const xs = values.filter((v): v is number => v != null && Number.isFinite(v));
  let lo = xs.length ? Math.min(...xs) : Number.isFinite(ceil) ? ceil : minSpan;
  let hi = xs.length ? Math.max(...xs) : lo;
  if (hi - lo < minSpan) {
    const mid = (lo + hi) / 2;
    lo = mid - minSpan / 2;
    hi = mid + minSpan / 2;
  }
  if (hi > ceil) {
    lo -= hi - ceil;
    hi = ceil;
  }
  if (lo < floor) {
    hi = Math.min(ceil, hi + floor - lo);
    lo = floor;
  }
  const pow = Math.pow(10, Math.floor(Math.log10(hi - lo)));
  const step = STEPS.map(x => +(x * pow).toPrecision(6)).find(x => (hi - lo) / x <= 4) ?? 10 * pow;
  lo = Math.max(floor, Math.floor(+(lo / step).toPrecision(9)) * step);
  hi = Math.min(ceil, Math.ceil(+(hi / step).toPrecision(9)) * step);
  const ticks: number[] = [];
  for (let v = lo; v <= hi + step / 2; v += step) ticks.push(+v.toPrecision(6));
  return { lo: ticks[0]!, top: ticks[ticks.length - 1]!, ticks };
}

const SEC = 1000, MIN = 60 * SEC, HOUR = 60 * MIN;
/** Round steps of time, so a duration axis reads "30 秒", "5 分", "2 时" instead of "83.3 秒". */
const DURATION_STEPS = [
  SEC, 2 * SEC, 5 * SEC, 10 * SEC, 15 * SEC, 30 * SEC, MIN, 2 * MIN, 5 * MIN, 10 * MIN, 15 * MIN, 30 * MIN,
  HOUR, 2 * HOUR, 3 * HOUR, 6 * HOUR, 12 * HOUR, 24 * HOUR, 48 * HOUR, 96 * HOUR, 168 * HOUR, 336 * HOUR,
];

/**
 * A zero-based scale of milliseconds with three or four ticks on round
 * durations. Above a minute the step is whole minutes, above an hour whole
 * hours, so no tick needs two units ("1 时 30 分") and the labels stay short.
 */
export function durationScale(maxMs: number): FitScale {
  const max = maxMs > 0 && Number.isFinite(maxMs) ? maxMs : MIN;
  const least = max > HOUR ? HOUR : max > MIN ? MIN : 0;
  const step = DURATION_STEPS.find(s => s >= least && max / s <= 4) ?? Math.ceil(max / 4 / (168 * HOUR)) * 168 * HOUR;
  const top = Math.ceil(+(max / step).toPrecision(9)) * step;
  const ticks: number[] = [];
  for (let v = 0; v <= top + step / 2; v += step) ticks.push(v);
  return { lo: 0, top, ticks };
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
