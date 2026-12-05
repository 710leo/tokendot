import type { GeminiResetStatus } from '../../lib/api-types';
import type { Lang, Translate } from '../../lib/format';
import { dayKey } from '../../lib/time';
import { formatResetClock, type ResetTone } from './resetReminder';

export interface GeminiResetView {
  state: 'announced' | 'rolling_out' | 'confirmed_recent' | 'expired_unconfirmed' | 'quiet';
  text: string;
  tone: ResetTone;
  noticeExpired: boolean;
}

function recent(ts: number, now: number): boolean {
  return ts > 0 && ts <= now && (now - ts <= 12 * 3_600_000 || dayKey(ts) === dayKey(now));
}

export function geminiResetView(data: GeminiResetStatus | undefined, now: number, lang: Lang, t: Translate): GeminiResetView | null {
  if (data?.state !== 'available') return null;
  const notice = data.notice;
  const confirmedAt = data.last_confirmed?.confirmed_at ?? 0;
  const noticeExpired = notice?.lifecycle === 'expired_unconfirmed' || (notice?.expires_at != null && notice.expires_at <= now);
  if (notice) {
    const announcedAt = notice.announcement_at ?? 0;
    const expectedAt = notice.expected_at ?? 0;
    if (!noticeExpired && Math.max(announcedAt, expectedAt) > confirmedAt) {
      if (notice.lifecycle === 'rolling_out') {
        return { state: 'rolling_out', text: t('popover.geminiReset.rollingOut'), tone: 'strong', noticeExpired };
      }
      const text = expectedAt > now
        ? t('popover.geminiReset.expected', { when: formatResetClock(expectedAt, now, lang, t, 'expected') })
        : t(expectedAt ? 'popover.geminiReset.waiting' : 'popover.geminiReset.announced');
      return { state: 'announced', text, tone: 'strong', noticeExpired };
    }
    if (noticeExpired && announcedAt > confirmedAt && recent(notice.expires_at ?? announcedAt, now)) {
      return { state: 'expired_unconfirmed', text: t('popover.geminiReset.expired'), tone: 'muted', noticeExpired };
    }
  }
  if (recent(confirmedAt, now)) {
    const text = t('popover.geminiReset.confirmedAt', { when: formatResetClock(confirmedAt, now, lang, t, 'confirmed') });
    return { state: 'confirmed_recent', text, tone: 'good', noticeExpired };
  }
  const text = t(data.stale ? 'popover.geminiReset.delayed' : 'popover.geminiReset.quiet');
  return { state: 'quiet', text, tone: 'muted', noticeExpired };
}
