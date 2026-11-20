import { describe, expect, it } from 'vitest';
import { dayKey, daySpan, lastDays, rangeHours, rangeSpan } from './time';

describe('ranges', () => {
  it('ends at the start of tomorrow and spans N local days', () => {
    const now = new Date(2026, 10, 19, 14, 32).getTime();
    const { from, to } = lastDays(30, now);
    expect(to).toBe(new Date(2026, 10, 20).getTime());
    expect(from).toBe(new Date(2026, 9, 21).getTime());
  });
  it('gives a range of days the calendar span and day buckets', () => {
    const now = new Date(2026, 10, 19, 14, 32).getTime();
    expect(rangeSpan(7, now)).toEqual({ ...lastDays(7, now), bucket: 'day' });
    expect(rangeHours(7)).toBe(0);
  });
  it('ends a range of hours at the end of the bucket holding now', () => {
    const now = Date.UTC(2026, 10, 19, 6, 32, 10);
    expect(rangeSpan('1h', now)).toEqual({ from: Date.UTC(2026, 10, 19, 5, 35), to: Date.UTC(2026, 10, 19, 6, 35), bucket: '5m' });
    expect(rangeSpan('6h', now)).toEqual({ from: Date.UTC(2026, 10, 19, 0, 45), to: Date.UTC(2026, 10, 19, 6, 45), bucket: '15m' });
    expect(rangeSpan('24h', now)).toEqual({ from: Date.UTC(2026, 10, 18, 7), to: Date.UTC(2026, 10, 19, 7), bucket: 'hour' });
    expect(rangeHours('24h')).toBe(24);
  });
  it('keeps a whole bucket ahead when now is exactly on a boundary', () => {
    const now = Date.UTC(2026, 10, 19, 6, 0, 0);
    const { from, to } = rangeSpan('24h', now);
    expect(to).toBe(Date.UTC(2026, 10, 19, 7));
    expect(to - from).toBe(24 * 3600_000);
  });
  it('maps a day key to its local day and back', () => {
    const s = daySpan('2026-11-18')!;
    expect(s.from).toBe(new Date(2026, 10, 18).getTime());
    expect(s.to).toBe(new Date(2026, 10, 19).getTime());
    expect(dayKey(s.from + 5 * 3600_000)).toBe('2026-11-18');
    expect(daySpan('2026-02-30')).toBeNull();
    expect(daySpan('nope')).toBeNull();
  });
});
