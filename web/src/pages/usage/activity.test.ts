import { describe, expect, it } from 'vitest';
import type { Series } from '../../lib/api-types';
import { dayKey } from '../../lib/time';
import { ACTIVITY_WEEKS, activityLevels, activitySpan, buildActivity } from './activity';

describe('activitySpan', () => {
  it('starts on a Monday 52 weeks before this week and ends at tomorrow midnight', () => {
    // 2026-12-02 is a Wednesday (dow = 2, Monday-first).
    const now = new Date(2026, 11, 2, 15, 30).getTime();
    const span = activitySpan(now);
    const from = new Date(span.from);
    const to = new Date(span.to);
    expect(from.getDay()).toBe(1); // Monday
    expect(dayKey(span.from)).toBe('2025-12-01');
    expect(dayKey(span.to)).toBe('2026-12-03');
    expect(from.getHours()).toBe(0);
    expect(to.getHours()).toBe(0);
  });

  it('spans 365 days on a Monday and 371 days on a Sunday', () => {
    // 2026-11-30 is Monday; 2026-12-06 is Sunday.
    const mon = activitySpan(new Date(2026, 10, 30, 9, 0).getTime());
    const sun = activitySpan(new Date(2026, 11, 6, 23, 0).getTime());
    const empty: Series = { buckets: [], series: [], unit: 'tokens' };
    expect(buildActivity(empty, mon).days.length).toBe((ACTIVITY_WEEKS - 1) * 7 + 1);
    expect(buildActivity(empty, sun).days.length).toBe(ACTIVITY_WEEKS * 7);
    expect(buildActivity(empty, mon).weeks.length).toBe(ACTIVITY_WEEKS);
    expect(buildActivity(empty, sun).weeks.length).toBe(ACTIVITY_WEEKS);
  });
});

describe('activityLevels', () => {
  it('returns all zeros when there is no positive usage', () => {
    expect(activityLevels([0, 0, 0])).toEqual([0, 0, 0]);
  });

  it('assigns level 3 when all positive days are identical', () => {
    expect(activityLevels([0, 500, 500, 0, 500])).toEqual([0, 3, 3, 0, 3]);
  });

  it('scales linearly when fewer than 5 days are active', () => {
    expect(activityLevels([0, 100, 500, 1000])).toEqual([0, 1, 3, 5]);
  });

  it('uses quantiles so a single outlier does not flatten normal days', () => {
    const vals = [0, 10, 20, 30, 40, 50, 60, 70, 80, 90, 100, 100_000];
    const lvls = activityLevels(vals);
    expect(lvls[0]).toBe(0);
    expect(lvls[lvls.length - 1]).toBe(5);
    // Mid-range values still occupy intermediate bands despite the 1000x outlier.
    expect(new Set(lvls.slice(1, -1)).size).toBeGreaterThanOrEqual(4);
  });
});

describe('buildActivity', () => {
  it('aggregates daily cells, weekly sums, cumulative curve, month labels and summary', () => {
    const now = new Date(2026, 11, 2, 12, 0).getTime();
    const span = activitySpan(now);
    const d0 = span.from; // 2025-12-01 (Mon, col 0, row 0)
    const d1 = new Date(2025, 11, 2).getTime(); // 2025-12-02 (Tue, col 0, row 1)
    const last = new Date(2026, 11, 2).getTime(); // 2026-12-02 (Wed, col 52, row 2)
    const series: Series = {
      buckets: [d0, d1, last],
      unit: 'tokens',
      series: [
        { key: 'claude-code', name: 'Claude Code', values: [1000, 0, 3000] },
        { key: 'codex', name: 'Codex', values: [500, 2000, 0] },
      ],
    };

    const act = buildActivity(series, span);
    expect(act.days.length).toBe(367);
    expect(act.weeks.length).toBe(53);

    // Day 0 combines both agents sorted largest first.
    expect(act.days[0]!.total).toBe(1500);
    expect(act.days[0]!.parts.map(p => [p.key, p.value])).toEqual([['claude-code', 1000], ['codex', 500]]);
    expect(act.days[1]!.total).toBe(2000);
    expect(act.days[act.days.length - 1]!.total).toBe(3000);
    expect(act.days[act.days.length - 1]!.col).toBe(52);
    expect(act.days[act.days.length - 1]!.row).toBe(2);

    // Weekly rollup for col 0 and col 52.
    expect(act.weeks[0]!.total).toBe(3500);
    expect(act.weeks[0]!.activeDays).toBe(2);
    expect(act.weeks[0]!.parts.map(p => [p.key, p.value])).toEqual([['codex', 2500], ['claude-code', 1000]]);
    expect(act.weeks[52]!.total).toBe(3000);
    expect(act.weeks[52]!.activeDays).toBe(1);

    // Cumulative curve ends at totalTokens and is monotonic.
    expect(act.cumulative[0]).toBe(1500);
    expect(act.cumulative[1]).toBe(3500);
    expect(act.cumulative[act.cumulative.length - 1]).toBe(6500);

    // Months include every 1st-of-month in the span (Dec 2025 through Dec 2026 = 13).
    expect(act.months.length).toBe(13);
    expect(act.months[0]!.col).toBe(0);
    expect(act.months[act.months.length - 1]!.col).toBe(52);

    // Summary numbers.
    expect(act.summary).toEqual({
      totalTokens: 6500,
      activeDays: 3,
      totalDays: 367,
      avgActiveDay: 6500 / 3,
    });
  });
});
