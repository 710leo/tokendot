import { describe, expect, it } from 'vitest';
import {
  applyEndDay,
  applyEndHour,
  applyStartDay,
  applyStartHour,
  customShortcuts,
  fmtCustomTrigger,
  monthGrid,
  parseDayInput,
  pickCalendarDay,
} from './calendar';
import { makeT } from './i18n';
import { customPeriodLabel } from '../pages/usage/measures';

describe('calendar helpers', () => {
  it('builds a Monday-first 6-row grid', () => {
    // December 2026 starts on Tuesday, so Monday Nov 30 leads the first row.
    const cells = monthGrid(2026, 11);
    expect(cells).toHaveLength(42);
    expect(cells[0]).toEqual({ key: '2026-11-30', day: 30, inMonth: false });
    expect(cells[1]).toEqual({ key: '2026-12-01', day: 1, inMonth: true });
    expect(cells[31]).toEqual({ key: '2026-12-31', day: 31, inMonth: true });
    expect(cells[32]).toEqual({ key: '2027-01-01', day: 1, inMonth: false });
  });

  it('computes calendar shortcuts with Monday-first weeks', () => {
    // 2026-12-02 is Wednesday.
    const now = new Date(2026, 11, 2, 11, 42).getTime();
    expect(customShortcuts(now)).toEqual([
      { id: 'today', startDay: '2026-12-02', endDay: '2026-12-02' },
      { id: 'yesterday', startDay: '2026-12-01', endDay: '2026-12-01' },
      { id: 'thisWeek', startDay: '2026-11-30', endDay: '2026-12-02' },
      { id: 'lastWeek', startDay: '2026-11-23', endDay: '2026-11-29' },
      { id: 'thisMonth', startDay: '2026-12-01', endDay: '2026-12-02' },
      { id: 'lastMonth', startDay: '2026-11-01', endDay: '2026-11-30' },
    ]);
  });

  it('validates typed dates against the calendar and range limits', () => {
    expect(parseDayInput('2026-12-01', '2026-12-02')).toBe('2026-12-01');
    expect(parseDayInput('2026/12/01', '2026-12-02')).toBe('2026-12-01');
    expect(parseDayInput('2026-12-03', '2026-12-02')).toBeNull();
    expect(parseDayInput('0002-11-01', '2026-12-02')).toBeNull();
    expect(parseDayInput('2026-02-30', '2026-12-02')).toBeNull();
    expect(parseDayInput('2026-12', '2026-12-02')).toBeNull();
  });

  it('handles two-click calendar range selection in either direction', () => {
    const init = { startDay: '2026-11-20', startHour: 9, endDay: '2026-11-21', endHour: 18 };
    const first = pickCalendarDay(init, '2026-12-01', 'idle');
    expect(first).toEqual({ draft: { startDay: '2026-12-01', startHour: 0, endDay: '2026-12-01', endHour: 24 }, picking: 'end' });
    // Clicking an earlier day swaps start and end cleanly.
    const back = pickCalendarDay(first.draft, '2026-11-28', first.picking);
    expect(back).toEqual({ draft: { startDay: '2026-11-28', startHour: 0, endDay: '2026-12-01', endHour: 24 }, picking: 'idle' });
    const forward = pickCalendarDay(first.draft, '2026-12-02', first.picking);
    expect(forward).toEqual({ draft: { startDay: '2026-12-01', startHour: 0, endDay: '2026-12-02', endHour: 24 }, picking: 'idle' });
  });

  it('keeps draft bounds ordered when editing dates or hours', () => {
    const d = { startDay: '2026-12-01', startHour: 10, endDay: '2026-12-01', endHour: 14 };
    expect(applyStartHour(d, 16)).toEqual({ startDay: '2026-12-01', startHour: 16, endDay: '2026-12-01', endHour: 17 });
    expect(applyStartHour(d, 23)).toEqual({ startDay: '2026-12-01', startHour: 23, endDay: '2026-12-01', endHour: 24 });
    expect(applyEndHour(d, 10)).toEqual({ startDay: '2026-12-01', startHour: 9, endDay: '2026-12-01', endHour: 10 });
    expect(applyEndHour(d, 1)).toEqual({ startDay: '2026-12-01', startHour: 0, endDay: '2026-12-01', endHour: 1 });

    const cross = { startDay: '2026-12-01', startHour: 20, endDay: '2026-12-02', endHour: 3 };
    expect(applyStartDay(cross, '2026-12-02')).toEqual({ startDay: '2026-12-02', startHour: 20, endDay: '2026-12-02', endHour: 21 });
    expect(applyEndDay(cross, '2026-12-01')).toEqual({ startDay: '2026-12-01', startHour: 2, endDay: '2026-12-01', endHour: 3 });
    expect(applyStartDay(cross, '2026-12-05')).toEqual({ startDay: '2026-12-05', startHour: 20, endDay: '2026-12-05', endHour: 21 });
    expect(applyEndDay(cross, '2026-11-28')).toEqual({ startDay: '2026-11-28', startHour: 2, endDay: '2026-11-28', endHour: 3 });
  });

  it('formats compact trigger labels and period lengths in both locales', () => {
    const now = new Date(2026, 11, 2).getTime();
    expect(fmtCustomTrigger('2026-12-01', '2026-12-01', 'zh', now)).toBe('12月1日');
    expect(fmtCustomTrigger('2026-12-01', '2026-12-02', 'zh', now)).toBe('12月1日 – 12月2日');
    expect(fmtCustomTrigger('2026-12-01T09', '2026-12-01T18', 'zh', now)).toBe('12月1日 09:00–18:00');
    expect(fmtCustomTrigger('2026-12-01T09', '2026-12-02T00', 'zh', now)).toBe('12月1日 09:00–24:00');
    expect(fmtCustomTrigger('2026-12-01T20', '2026-12-02T03', 'en', now)).toBe('Dec 1 20:00 – Dec 2 03:00');
    expect(fmtCustomTrigger('2025-12-30', '2026-01-02', 'zh', now)).toContain('2025');

    const tz = makeT('zh'), te = makeT('en');
    expect(customPeriodLabel('2026-12-01', '2026-12-01', te)).toBe('1 day');
    expect(customPeriodLabel('2026-12-01', '2026-12-07', tz)).toBe('7 天');
    expect(customPeriodLabel('2026-12-01T09', '2026-12-01T10', te)).toBe('1 hour');
    expect(customPeriodLabel('2026-12-01T09', '2026-12-01T18', tz)).toBe('9 小时');
    expect(customPeriodLabel('2026-12-01T09', '2026-12-03T09', te)).toBe('2 days');
    expect(customPeriodLabel('2026-12-01T09', '2026-12-03T15', tz)).toBe('2 天 6 小时');
    expect(customPeriodLabel('2026-12-01T09', '2026-12-03T15', te)).toBe('2 days 6 hours');
  });
});
