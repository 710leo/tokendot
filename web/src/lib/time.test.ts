import { describe, expect, it } from 'vitest';
import {
  addLocalDays,
  calendarDays,
  customDays,
  customHasTime,
  customHours,
  customSpan,
  dayKey,
  daySpan,
  decodeCustomRange,
  draftFromSpan,
  encodeCustomRange,
  hourKey,
  hourTime,
  lastDays,
  rangeHours,
  rangeSpan,
  slotKey,
  slotSpan,
  spanOf,
} from './time';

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
  it('spans today and this week from their first midnight to the start of tomorrow', () => {
    const wed = new Date(2026, 11, 9, 14, 32).getTime();
    expect(rangeSpan('today', wed)).toEqual({ ...lastDays(1, wed), bucket: 'hour' });
    expect(rangeSpan('week', wed)).toEqual({ from: new Date(2026, 11, 7).getTime(), to: new Date(2026, 11, 10).getTime(), bucket: 'day' });
    expect(rangeHours('today')).toBe(0);
    expect(rangeHours('week')).toBe(0);
  });
  it('starts a week on Monday and buckets it like a custom range of its days', () => {
    const mon = new Date(2026, 11, 7, 9).getTime();
    const tue = new Date(2026, 11, 8, 9).getTime();
    const sun = new Date(2026, 11, 13, 23).getTime();
    expect(calendarDays('week', mon)).toBe(1);
    expect(calendarDays('week', sun)).toBe(7);
    expect(rangeSpan('week', mon)).toEqual({ ...lastDays(1, mon), bucket: 'hour' });
    expect(rangeSpan('week', tue).bucket).toBe('hour');
    expect(rangeSpan('week', sun)).toEqual({ from: new Date(2026, 11, 7).getTime(), to: new Date(2026, 11, 14).getTime(), bucket: 'day' });
    expect(calendarDays('today', sun)).toBe(1);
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

  it('spans a custom range from the first midnight to the one after the last day', () => {
    expect(customSpan('2026-11-01', '2026-11-07')).toEqual({ from: new Date(2026, 10, 1).getTime(), to: new Date(2026, 10, 8).getTime(), bucket: 'day' });
    expect(customDays('2026-11-01', '2026-11-07')).toBe(7);
    expect(customDays('2026-11-07', '2026-11-07')).toBe(1);
    expect(customSpan('2026-11-07', '2026-11-01')).toBeNull();
    expect(customDays('2026-11-07', 'x')).toBe(0);
  });

  it('gives a custom range of up to two days a bar per hour', () => {
    expect(customSpan('2026-11-20', '2026-11-20')?.bucket).toBe('hour');
    expect(customSpan('2026-11-20', '2026-11-21')?.bucket).toBe('hour');
    expect(customSpan('2026-11-19', '2026-11-21')?.bucket).toBe('day');
    // A custom range is not a rolling window: the page does not move it with the clock.
    expect(rangeHours('custom')).toBe(0);
  });

  it('reads the span of a preset or of custom days', () => {
    const now = Date.UTC(2026, 10, 19, 6, 32);
    expect(spanOf({ range: 7, from: '', to: '' }, now)).toEqual(rangeSpan(7, now));
    expect(spanOf({ range: 'custom', from: '2026-10-01', to: '2026-10-31' }, now)).toEqual(customSpan('2026-10-01', '2026-10-31'));
  });

  it('keys a slot by its local start and length in minutes', () => {
    const at = new Date(2026, 11, 8, 23, 45).getTime();
    expect(slotKey(at, 15 * 60_000)).toBe('2026-12-08T2345_15');
    expect(slotSpan('2026-12-08T2345_15')).toEqual({ from: at, to: new Date(2026, 11, 9).getTime() });
    expect(slotSpan('2026-12-08T0500_60')).toEqual({ from: new Date(2026, 11, 8, 5).getTime(), to: new Date(2026, 11, 8, 6).getTime() });
    for (const bad of ['2026-12-08T0500', '2026-12-08T2400_60', '2026-12-08T0560_60', '2026-02-30T0500_60', '2026-12-08T0500_0', '2026-12-08T0500_1441', '2026-12-08T05:00_60']) {
      expect(slotSpan(bad)).toBeNull();
    }
  });

  it('parses and spans hour-granularity custom ranges with matching buckets', () => {
    const h9 = new Date(2026, 10, 20, 9).getTime();
    const h10 = new Date(2026, 10, 20, 10).getTime();
    const h11 = new Date(2026, 10, 20, 11).getTime();
    const h15 = new Date(2026, 10, 20, 15).getTime();
    const h18 = new Date(2026, 10, 20, 18).getTime();
    expect(hourKey(h9 + 25 * 60_000)).toBe('2026-11-20T09');
    expect(hourTime('2026-11-20T09')).toBe(h9);
    expect(hourTime('2026-11-20T24')).toBeNull();
    expect(hourTime('2026-02-30T09')).toBeNull();
    expect(hourTime('2026-11-20T9')).toBeNull();
    expect(customHasTime('2026-11-20', '2026-11-21')).toBe(false);
    expect(customHasTime('2026-11-20T09', '2026-11-20T18')).toBe(true);

    // Bucket sizing mirrors the rolling presets: <=2h -> 5m, <=6h -> 15m, <=48h -> hour, >48h -> day.
    expect(customSpan('2026-11-20T09', '2026-11-20T10')).toEqual({ from: h9, to: h10, bucket: '5m' });
    expect(customSpan('2026-11-20T09', '2026-11-20T11')).toEqual({ from: h9, to: h11, bucket: '5m' });
    expect(customSpan('2026-11-20T09', '2026-11-20T15')).toEqual({ from: h9, to: h15, bucket: '15m' });
    expect(customSpan('2026-11-20T09', '2026-11-20T18')).toEqual({ from: h9, to: h18, bucket: 'hour' });
    expect(customSpan('2026-11-20T09', '2026-11-22T09')?.bucket).toBe('hour');
    expect(customSpan('2026-11-20T09', '2026-11-22T10')?.bucket).toBe('day');
    expect(customHours('2026-11-20T09', '2026-11-20T18')).toBe(9);
    expect(customHours('2026-11-20T18', '2026-11-20T18')).toBe(0);
    expect(customSpan('2026-11-20T18', '2026-11-20T18')).toBeNull();
    expect(customSpan('2026-11-20T18', '2026-11-20T09')).toBeNull();
  });

  it('round-trips picker drafts between whole-day and hourly hash bounds', () => {
    // Whole days omit the hour suffix.
    expect(encodeCustomRange({ startDay: '2026-11-01', startHour: 0, endDay: '2026-11-07', endHour: 24 })).toEqual({ from: '2026-11-01', to: '2026-11-07' });
    expect(decodeCustomRange('2026-11-01', '2026-11-07')).toEqual({ startDay: '2026-11-01', startHour: 0, endDay: '2026-11-07', endHour: 24 });

    // End of day (24:00) encodes as next day's T00 and decodes back to endHour 24 across month/year boundaries.
    expect(addLocalDays('2026-12-31', 1)).toBe('2027-01-01');
    const cases = [
      { draft: { startDay: '2026-11-20', startHour: 9, endDay: '2026-11-20', endHour: 18 }, hash: { from: '2026-11-20T09', to: '2026-11-20T18' } },
      { draft: { startDay: '2026-11-20', startHour: 9, endDay: '2026-11-20', endHour: 24 }, hash: { from: '2026-11-20T09', to: '2026-11-21T00' } },
      { draft: { startDay: '2026-12-31', startHour: 22, endDay: '2026-12-31', endHour: 24 }, hash: { from: '2026-12-31T22', to: '2027-01-01T00' } },
      { draft: { startDay: '2026-11-20', startHour: 20, endDay: '2026-11-21', endHour: 3 }, hash: { from: '2026-11-20T20', to: '2026-11-21T03' } },
    ];
    for (const c of cases) {
      expect(encodeCustomRange(c.draft)).toEqual(c.hash);
      expect(decodeCustomRange(c.hash.from, c.hash.to)).toEqual(c.draft);
    }
    expect(decodeCustomRange('2026-11-20T12', '2026-11-20T12')).toBeNull();
  });

  it('initializes picker drafts from preset spans without jumping', () => {
    const now = new Date(2026, 11, 2, 11, 42).getTime();
    expect(draftFromSpan(rangeSpan(7, now), false)).toEqual({ startDay: '2026-11-26', startHour: 0, endDay: '2026-12-02', endHour: 24 });
    expect(draftFromSpan(rangeSpan('24h', now), true)).toEqual({ startDay: '2026-12-01', startHour: 12, endDay: '2026-12-02', endHour: 12 });
    expect(draftFromSpan(rangeSpan('6h', now), true)).toEqual({ startDay: '2026-12-02', startHour: 6, endDay: '2026-12-02', endHour: 12 });
    expect(draftFromSpan(rangeSpan('1h', now), true)).toEqual({ startDay: '2026-12-02', startHour: 11, endDay: '2026-12-02', endHour: 12 });
    // Near midnight, the end hour maps to today's 24:00 instead of tomorrow.
    const late = new Date(2026, 11, 2, 23, 30).getTime();
    expect(draftFromSpan(rangeSpan('1h', late), true)).toEqual({ startDay: '2026-12-02', startHour: 23, endDay: '2026-12-02', endHour: 24 });
  });
});
