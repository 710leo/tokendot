import type { CodexResetForecast, CodexResetTypicalWindow, RateLimitRow } from '../../lib/api-types';
import { fmtDayTime, fmtTime, type Lang, type Translate } from '../../lib/format';
import { addLocalDays, dayKey } from '../../lib/time';

export type CodexResetTone = 'strong' | 'good' | 'muted';

export interface CodexResetView {
  statusText: string;
  tone: CodexResetTone;
  quiet: boolean;
  windowLabel: string | null;
  summary: string | null;
  postUrl: string | null;
  staleReading: boolean;
  typicalRange: string | null;
  lastResetText: string | null;
}

const MAX_SUMMARY_CHARS = 200;
const WEEKLY_MINUTES = 10080;

/**
 * Picks the single Codex limit row that hosts the inline global reset badge:
 * prefer the weekly window (most affected by goodwill resets), falling back to
 * the first Codex window when no weekly limit exists.
 */
export function pickCodexResetHost(codex: readonly RateLimitRow[]): string | null {
  if (!codex.length) return null;
  return (codex.find(r => r.window_minutes === WEEKLY_MINUTES) ?? codex[0]!).name;
}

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
  let tone: CodexResetTone;

  switch (f.state) {
    case 'announced':
      if (sig?.window_expired) {
        statusText = t('popover.codexReset.windowPassed');
        tone = 'muted';
      } else if (sig?.target_at != null) {
        const when = formatTargetClock(sig.target_at, now, lang, t);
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
        ? t('popover.codexReset.confirmedAt', { when: formatResetClock(f.last_reset_at, now, lang, t) })
        : t('popover.codexReset.confirmed');
      tone = 'good';
      break;
    case 'quiet':
      statusText = f.prob_24h != null
        ? t('popover.codexReset.quietOdds', { pct: f.prob_24h })
        : t('popover.codexReset.quiet');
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

function formatTargetClock(ts: number, now: number, lang: Lang, t: Translate): string {
  const today = dayKey(now);
  const targetDay = dayKey(ts);
  if (targetDay === today) return fmtTime(ts);
  if (targetDay === addLocalDays(today, 1)) return t('popover.codexReset.tomorrowAt', { time: fmtTime(ts) });
  return fmtDayTime(ts, lang);
}

function formatResetClock(ts: number, now: number, lang: Lang, t: Translate): string {
  const today = dayKey(now);
  const resetDay = dayKey(ts);
  if (resetDay === today) return fmtTime(ts);
  if (resetDay === addLocalDays(today, -1)) return t('popover.codexReset.yesterdayAt', { time: fmtTime(ts) });
  return fmtDayTime(ts, lang);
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
