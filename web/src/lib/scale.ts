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

/** Days since 1970-01-01 for the local calendar date of ts. */
export function localDayNumber(ts: number): number {
  const d = new Date(ts);
  return Math.round(Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / 86_400_000);
}

/**
 * Which buckets get a date under the x axis: every day up to a week, Mondays
 * up to a month, every other Monday beyond. The alternation is anchored to the
 * calendar, not the range start, so labels stay put as the range moves.
 */
export function xTickIndexes(buckets: number[]): number[] {
  const n = buckets.length;
  const out: number[] = [];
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
