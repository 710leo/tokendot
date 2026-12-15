import type { RateLimitRow } from '../../lib/api-types';
import { fmtDayTime, fmtTime, type Lang, type Translate } from '../../lib/format';
import { addLocalDays, dayKey } from '../../lib/time';

export type ResetTone = 'strong' | 'good';

/** How far ahead an announced reset is shown: one further off is not yet worth a line in the panel. */
export const RESET_AHEAD_MS = 48 * 3_600_000;

/** One reminder per agent. Prefer the weekly row if its quota is available. */
export function pickResetHost(limits: readonly RateLimitRow[]): string | undefined {
  return (limits.find(r => r.window_minutes === 10080) ?? limits[0])?.name;
}

export function formatResetClock(ts: number, now: number, lang: Lang, t: Translate, mode: 'expected' | 'confirmed'): string {
  const today = dayKey(now);
  const day = dayKey(ts);
  if (day === today) return fmtTime(ts);
  if (mode === 'expected' && day === addLocalDays(today, 1)) return t('popover.resetReminder.tomorrowAt', { time: fmtTime(ts) });
  if (mode === 'confirmed' && day === addLocalDays(today, -1)) return t('popover.resetReminder.yesterdayAt', { time: fmtTime(ts) });
  return fmtDayTime(ts, lang);
}
