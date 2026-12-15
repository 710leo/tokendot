import type { CodexResetForecast, CodexResetTypicalWindow } from '../../lib/api-types';
import { fmtDayTime, type Lang, type Translate } from '../../lib/format';
import { formatResetClock, RESET_AHEAD_MS, type ResetTone } from './resetReminder';

export interface CodexResetView {
  statusText: string;
  /** What the badge on the agent's line shows: the status, named as a global reset. */
  badgeText: string;
  tone: ResetTone;
  windowLabel: string | null;
  summary: string | null;
  postUrl: string | null;
  staleReading: boolean;
  typicalRange: string | null;
  lastResetText: string | null;
}

const MAX_SUMMARY_CHARS = 200;

/**
 * Derives the inline badge text and tooltip details from a Codex global reset forecast. The badge says
 * only what is certain and the limit rows do not show yet: a reset announced for the next 48 hours (or
 * with no time given), one rolling out, or one that came after the latest local reading of the limits,
 * which refreshes only with the next Codex turn. Returns null otherwise: with no notice, a passed
 * window, or a reset the rows already reflect, the panel stays quiet.
 */
export function codexResetView(
  f: CodexResetForecast | undefined,
  now: number,
  latestCodexLimitTs: number | null,
  lang: Lang,
  t: Translate,
): CodexResetView | null {
  if (!f || !f.enabled) return null;

  const sig = f.signal ?? null;
  const staleReading = f.state === 'confirmed_recent'
    && f.last_reset_at != null
    && latestCodexLimitTs != null
    && f.last_reset_at > latestCodexLimitTs;
  let statusText: string;
  let tone: ResetTone;

  switch (f.state) {
    case 'announced':
      if (sig?.window_expired) return null;
      if (sig?.target_at != null) {
        if (sig.target_at - now > RESET_AHEAD_MS) return null;
        const when = formatResetClock(sig.target_at, now, lang, t, 'expected');
        statusText = sig.target_kind === 'around'
          ? t('popover.codexReset.announcedAround', { when })
          : t('popover.codexReset.announcedBy', { when });
      } else {
        statusText = t('popover.codexReset.announced');
      }
      tone = 'strong';
      break;
    case 'rolling_out':
      statusText = t('popover.codexReset.rollingOut');
      tone = 'good';
      break;
    case 'confirmed_recent':
      if (!staleReading) return null;
      statusText = t('popover.codexReset.confirmedAt', { when: formatResetClock(f.last_reset_at!, now, lang, t, 'confirmed') });
      tone = 'good';
      break;
    default:
      return null;
  }

  const showSignal = f.state === 'announced' || f.state === 'rolling_out';
  return {
    statusText,
    badgeText: t('popover.resetStatus', { text: statusText }),
    tone,
    windowLabel: showSignal && sig?.window_label ? sig.window_label : null,
    summary: showSignal && sig?.summary ? clampText(sig.summary, MAX_SUMMARY_CHARS) : null,
    postUrl: showSignal && sig?.url ? sig.url : null,
    staleReading,
    typicalRange: formatTypicalWindow(f.typical_window),
    lastResetText: f.last_reset_at != null ? fmtDayTime(f.last_reset_at, lang) : null,
  };
}

function formatTypicalWindow(w: CodexResetTypicalWindow | null | undefined): string | null {
  if (!w) return null;
  const pad = (h: number) => String(h).padStart(2, '0') + ':00';
  return `${pad(w.start_hour)}–${pad(w.end_hour)}`;
}

function clampText(s: string, max: number): string {
  const clean = s.replace(/\s+/g, ' ').trim();
  return clean.length <= max ? clean : clean.slice(0, max - 1).trimEnd() + '…';
}
