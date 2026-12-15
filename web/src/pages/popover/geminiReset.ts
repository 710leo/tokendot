import type { GeminiResetEvent, GeminiResetStatus, RateLimitRow } from '../../lib/api-types';
import type { Lang, Translate } from '../../lib/format';
import { dayKey } from '../../lib/time';
import { formatResetClock, RESET_AHEAD_MS, type ResetTone } from './resetReminder';

/**
 * What the quota row says about a notice newer than the last confirmed reset:
 * its window started over at `at`; it was still the earlier window when read
 * at `at`; or it was read at `at`, before the notice.
 */
export interface GeminiQuotaRead {
  state: 'restarted' | 'unchanged' | 'older';
  at: number;
}

export interface GeminiResetView {
  state: 'announced' | 'rolling_out' | 'confirmed_recent';
  text: string;
  /** What the badge on the agent's line shows: the status, named as a global reset. */
  badgeText: string;
  tone: ResetTone;
  noticeExpired: boolean;
  quota?: GeminiQuotaRead;
}

// A reset can land minutes before its post goes out, so a window that began
// shortly before the notice still counts as started over by it.
const RESTART_SLACK = 2 * 3_600_000;

function recent(ts: number, now: number): boolean {
  return ts > 0 && ts <= now && (now - ts <= 12 * 3_600_000 || dayKey(ts) === dayKey(now));
}

/**
 * NextReset confirms a reset only when a second post says it is done, and many
 * resets never get one. The quota row shows directly whether the window has
 * started over for this account: agy reports when a window ends, so it began
 * one window length earlier. A natural rollover near the notice counts too,
 * since the quota is fresh either way. A notice with an expected time resets
 * then, not when it was posted.
 */
function readQuota(notice: GeminiResetEvent, row: RateLimitRow | undefined): GeminiQuotaRead | undefined {
  const announcedAt = notice.announcement_at ?? 0;
  if (!row || !announcedAt || row.window_minutes <= 0 || row.resets_at <= row.ts) return undefined;
  const start = row.resets_at - row.window_minutes * 60_000;
  if (start >= Math.max(announcedAt, notice.expected_at ?? 0) - RESTART_SLACK) return { state: 'restarted', at: start };
  return { state: row.ts >= announcedAt ? 'unchanged' : 'older', at: row.ts };
}

/**
 * `quota` is the limit row the badge sits on. The badge says only what is certain and the row does not
 * show yet: a reset announced for the next 48 hours (or with no time given) that has not reached the row,
 * one rolling out, or a confirmed reset newer than the row's reading. Returns null otherwise: with no
 * notice, an expired one, or a reset the row already reflects, the panel stays quiet.
 */
export function geminiResetView(data: GeminiResetStatus | undefined, now: number, lang: Lang, t: Translate, quota?: RateLimitRow): GeminiResetView | null {
  if (data?.state !== 'available') return null;
  const notice = data.notice;
  const confirmedAt = data.last_confirmed?.confirmed_at ?? 0;
  const noticeExpired = notice?.lifecycle === 'expired_unconfirmed' || (notice?.expires_at != null && notice.expires_at <= now);
  const read = notice && (notice.announcement_at ?? 0) > confirmedAt ? readQuota(notice, quota) : undefined;
  const view = (state: GeminiResetView['state'], text: string, tone: ResetTone): GeminiResetView => ({ state, text, badgeText: t('popover.resetStatus', { text }), tone, noticeExpired, quota: read });
  if (notice && !noticeExpired) {
    const announcedAt = notice.announcement_at ?? 0;
    const expectedAt = notice.expected_at ?? 0;
    if (Math.max(announcedAt, expectedAt) > confirmedAt) {
      // Once the row's window has started over, the row shows the reset itself.
      if (read?.state === 'restarted') return null;
      if (notice.lifecycle === 'rolling_out') return view('rolling_out', t('popover.geminiReset.rollingOut'), 'strong');
      if (expectedAt - now > RESET_AHEAD_MS) return null;
      const text = expectedAt > now
        ? t('popover.geminiReset.expected', { when: formatResetClock(expectedAt, now, lang, t, 'expected') })
        : t(expectedAt ? 'popover.geminiReset.waiting' : 'popover.geminiReset.announced');
      return view('announced', text, 'strong');
    }
  }
  if (recent(confirmedAt, now) && quota && confirmedAt > quota.ts) {
    return view('confirmed_recent', t('popover.geminiReset.confirmedAt', { when: formatResetClock(confirmedAt, now, lang, t, 'confirmed') }), 'good');
  }
  return null;
}
