import { describe, expect, it } from 'vitest';
import { dayKey, daySpan, lastDays } from './time';

describe('ranges', () => {
  it('ends at the start of tomorrow and spans N local days', () => {
    const now = new Date(2026, 10, 19, 14, 32).getTime();
    const { from, to } = lastDays(30, now);
    expect(to).toBe(new Date(2026, 10, 20).getTime());
    expect(from).toBe(new Date(2026, 9, 21).getTime());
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
