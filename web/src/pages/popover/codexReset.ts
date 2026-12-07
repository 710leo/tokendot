import type { CodexResetForecast, CodexResetTypicalWindow } from '../../lib/api-types';
import { fmtDayTime, type Lang, type Translate } from '../../lib/format';
import { formatResetClock, type ResetTone } from './resetReminder';

export interface CodexResetView {
  statusText: string;
  /** What the badge on the agent's line shows: the status, named as a global reset unless it says so already. */
  badgeText: string;
  tone: ResetTone;
  quiet: boolean;
  windowLabel: string | null;
  summary: string | null;
  postUrl: string | null;
  staleReading: boolean;
  typicalRange: string | null;
  lastResetText: string | null;
}

const MAX_SUMMARY_CHARS = 200;

/**
 * Derives the compact inline badge text and tooltip details from a Codex global
 * reset forecast. Returns null when the badge should stay hidden.
 */
export function codexResetView(
  f: CodexResetForecast | undefined,
  now: number,
  latestCodexLimitTs: number | null,
  lang: Lang,
  t: Translate,
): CodexResetView | null {
  if (!f || !f.enabled || f.state === 'disabled' || f.state === 'unavailable') return null;

  const sig = f.signal ?? null;
  let statusText: string;
  let tone: ResetTone;
  let named = false;

  switch (f.state) {
    case 'announced':
      if (sig?.window_expired) {
        statusText = t('popover.codexReset.windowPassed');
        tone = 'muted';
      } else if (sig?.target_at != null) {
        const when = formatResetClock(sig.target_at, now, lang, t, 'expected');
        statusText = sig.target_kind === 'around'
          ? t('popover.codexReset.announcedAround', { when })
          : t('popover.codexReset.announcedBy', { when });
        tone = 'strong';
      } else {
        statusText = t('popover.codexReset.announced');
        tone = 'strong';
      }
      break;
    case 'rolling_out':
      statusText = t('popover.codexReset.rollingOut');
      tone = 'good';
      break;
    case 'confirmed_recent':
      statusText = f.last_reset_at != null
        ? t('popover.codexReset.confirmedAt', { when: formatResetClock(f.last_reset_at, now, lang, t, 'confirmed') })
        : t('popover.codexReset.confirmed');
      tone = 'good';
      break;
    case 'quiet':
      statusText = f.prob_24h != null
        ? t('popover.codexReset.quietOdds', { pct: f.prob_24h })
        : t('popover.codexReset.quiet');
      named = f.prob_24h != null;
      tone = 'muted';
      break;
  }

  const showSignal = f.state === 'announced' || f.state === 'rolling_out';
  const staleReading = f.state === 'confirmed_recent'
    && f.last_reset_at != null
    && latestCodexLimitTs != null
    && f.last_reset_at > latestCodexLimitTs;

  return {
    statusText,
    badgeText: named ? statusText : t('popover.resetStatus', { text: statusText }),
    tone,
    quiet: f.state === 'quiet',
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
