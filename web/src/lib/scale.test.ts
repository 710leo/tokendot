import { describe, expect, it } from 'vitest';
import { durationScale, fitScale, logScale, niceScale, xTickIndexes } from './scale';

describe('fitScale', () => {
  it('fits a narrow band of rates without starting at zero', () => {
    expect(fitScale([93.2, 97.1, null, 99.1], 5, 0, 100)).toEqual({ lo: 92, top: 100, ticks: [92, 94, 96, 98, 100] });
  });
  it('spans at least the minimum and stays under the ceiling', () => {
    const s = fitScale([97.8, 98.6], 5, 0, 100);
    expect(s.top).toBe(100);
    expect(s.top - s.lo).toBeGreaterThanOrEqual(5);
    expect(s.lo).toBeLessThanOrEqual(97.8);
  });
  it('stays above the floor', () => {
    const s = fitScale([0.4, 1.2], 5, 0, 100);
    expect(s.lo).toBe(0);
    expect(s.top).toBeGreaterThanOrEqual(5);
  });
  it('has a scale with no values at all', () => {
    const s = fitScale([null, null], 5, 0, 100);
    expect(s.top).toBe(100);
    expect(s.lo).toBeLessThan(100);
  });
});

describe('niceScale', () => {
  it('starts at zero with three or four steps above it', () => {
    for (const max of [0.7, 3, 17, 118, 999, 1234, 87_000, 1.69e9]) {
      const s = niceScale(max);
      expect(s.ticks[0]).toBe(0);
      expect(s.top).toBeGreaterThanOrEqual(max);
      expect(s.ticks.length - 1).toBeGreaterThanOrEqual(2);
      expect(s.ticks.length - 1).toBeLessThanOrEqual(4);
    }
  });
  it('matches the mockup for a cost chart', () => {
    expect(niceScale(118)).toEqual({ step: 50, top: 150, ticks: [0, 50, 100, 150] });
  });
  it('uses 2.5 steps when they fit best', () => {
    expect(niceScale(9.2)).toEqual({ step: 2.5, top: 10, ticks: [0, 2.5, 5, 7.5, 10] });
  });
  it('keeps count ticks whole', () => {
    expect(niceScale(3, true).ticks).toEqual([0, 1, 2, 3]);
    expect(niceScale(9.2, true).ticks).toEqual([0, 5, 10]);
    expect(niceScale(0.4, true).ticks).toEqual([0, 1]);
  });
  it('falls back to a unit scale with no data', () => {
    expect(niceScale(0).top).toBe(1);
    expect(niceScale(Number.NaN).top).toBe(1);
  });
});

describe('logScale', () => {
  it('spans the powers of ten around the values', () => {
    expect(logScale([21, 8_200, 44_000])).toEqual({ lo: 10, hi: 100_000, ticks: [10, 100, 1000, 10_000, 100_000] });
    expect(logScale([1000, 100_000]).ticks).toEqual([1000, 10_000, 100_000]);
  });
  it('always has two ticks, and never goes below one', () => {
    expect(logScale([300]).ticks).toEqual([100, 1000]);
    expect(logScale([1000]).ticks).toEqual([1000, 10_000]);
    expect(logScale([0, 0.4, 50]).ticks).toEqual([1, 10, 100]);
    expect(logScale([]).ticks.length).toBeGreaterThanOrEqual(2);
  });
});

describe('xTickIndexes', () => {
  const days = (start: Date, n: number) => Array.from({ length: n }, (_, i) => new Date(start.getFullYear(), start.getMonth(), start.getDate() + i).getTime());
  it('labels every day up to a week', () => {
    expect(xTickIndexes(days(new Date(2026, 10, 13), 7))).toEqual([0, 1, 2, 3, 4, 5, 6]);
  });
  it('labels Mondays in a month', () => {
    const b = days(new Date(2026, 9, 21), 30);
    const idx = xTickIndexes(b);
    expect(idx.length).toBe(4);
    for (const i of idx) expect(new Date(b[i]!).getDay()).toBe(1);
  });
  it('labels round times of day for buckets shorter than a day', () => {
    const slots = (start: Date, n: number, ms: number) => Array.from({ length: n }, (_, i) => start.getTime() + i * ms);
    const minutes = (b: number[], idx: number[]) => idx.map(i => new Date(b[i]!).getHours() * 60 + new Date(b[i]!).getMinutes());
    // One hour in 5-minute slots: every quarter of an hour.
    const h1 = slots(new Date(2026, 10, 19, 13, 35), 12, 300_000);
    expect(minutes(h1, xTickIndexes(h1, 300_000))).toEqual([13 * 60 + 45, 14 * 60, 14 * 60 + 15, 14 * 60 + 30]);
    // Six hours in 15-minute slots: every hour.
    const h6 = slots(new Date(2026, 10, 19, 8, 45), 24, 900_000);
    expect(minutes(h6, xTickIndexes(h6, 900_000))).toEqual([9, 10, 11, 12, 13, 14].map(h => h * 60));
    // A day in hourly slots: every three hours, wherever the range starts.
    const h24 = slots(new Date(2026, 10, 18, 15), 24, 3600_000);
    expect(minutes(h24, xTickIndexes(h24, 3600_000))).toEqual([15, 18, 21, 0, 3, 6, 9, 12].map(h => h * 60));
  });
  it('labels every other Monday over 90 days, anchored to the calendar', () => {
    const a = xTickIndexes(days(new Date(2026, 7, 22), 90)).map(i => days(new Date(2026, 7, 22), 90)[i]);
    const b = xTickIndexes(days(new Date(2026, 7, 23), 90)).map(i => days(new Date(2026, 7, 23), 90)[i]);
    expect(a.length).toBeGreaterThanOrEqual(6);
    expect(a.length).toBeLessThanOrEqual(7);
    for (let i = 1; i < a.length; i++) expect(Math.round((a[i]! - a[i - 1]!) / 86_400_000)).toBe(14);
    // Moving the range by a day keeps the same Mondays labelled.
    expect(b.filter(x => a.includes(x)).length).toBeGreaterThanOrEqual(a.length - 1);
  });
});

describe('durationScale', () => {
  const S = 1000, M = 60 * S, H = 60 * M;
  it('puts three or four ticks on round durations from zero', () => {
    expect(durationScale(42 * S).ticks).toEqual([0, 15 * S, 30 * S, 45 * S]);
    expect(durationScale(4 * M).ticks).toEqual([0, M, 2 * M, 3 * M, 4 * M]);
    expect(durationScale(0).ticks).toEqual([0, 15 * S, 30 * S, 45 * S, M]);
  });
  it('steps in whole minutes above a minute and whole hours above an hour', () => {
    expect(durationScale(90 * S).ticks).toEqual([0, M, 2 * M]);
    const h = durationScale(1.8 * H);
    expect(h.ticks).toEqual([0, H, 2 * H]);
    expect(durationScale(9 * H).ticks.every(v => v % H === 0)).toBe(true);
  });
});
