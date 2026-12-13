// Number, money, token, duration and date formatting.
// Formatters that produce words take the translate function, so units such
// as "秒" / "s" live in the locale files rather than in code.

/** The interface languages, in the order the settings list them. */
export const LANGS = ['en', 'zh', 'zh-Hant', 'ja', 'ko'] as const;
export type Lang = (typeof LANGS)[number];

export function isLang(v: unknown): v is Lang {
  return (LANGS as readonly unknown[]).includes(v);
}

/** The locale Intl formats each language's dates and plurals with. */
export const LOCALE: Record<Lang, string> = { zh: 'zh-CN', 'zh-Hant': 'zh-TW', en: 'en-US', ja: 'ja-JP', ko: 'ko-KR' };
/** The lang attribute of text in each language; the stylesheets pick fonts by it. */
export const HTML_LANG: Record<Lang, string> = { zh: 'zh-CN', 'zh-Hant': 'zh-Hant', en: 'en', ja: 'ja', ko: 'ko' };
export type Translate = (key: string, params?: Record<string, string | number>) => string;

/** Shown wherever a value does not exist. Never 0. */
export const DASH = '–';

// Grouping digits the same way in both languages keeps columns comparable.
const nf0 = new Intl.NumberFormat('en-US', { maximumFractionDigits: 0 });
const nf2 = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 });

export function fmtInt(v: number | null | undefined): string {
  return v == null ? DASH : nf0.format(v);
}

/** US dollars; whole dollars from $1,000 up. */
export function fmtUSD(v: number | null | undefined): string {
  if (v == null) return DASH;
  if (v > 0 && v < 0.005) return '<$0.01';
  return '$' + (Math.abs(v) >= 1000 ? nf0.format(v) : nf2.format(v));
}

/** Tokens in K, M, B so they line up with per-million prices. */
export function fmtTok(v: number | null | undefined): string {
  if (v == null) return DASH;
  const a = Math.abs(v);
  if (a >= 1e9) return (v / 1e9).toFixed(2) + 'B';
  if (a >= 1e6) return (v / 1e6).toFixed(1) + 'M';
  if (a >= 1e3) return (v / 1e3).toFixed(1) + 'K';
  return String(Math.round(v));
}

/**
 * Tokens in the unit fmtTok gives `ref`, so a column lines up with its total:
 * 812.0K under 420.0M reads 0.8M. Too small for that unit, it reads <0.1M.
 */
export function fmtTokIn(v: number, ref: number): string {
  const a = Math.abs(ref);
  const [div, unit, dp] = a >= 1e9 ? [1e9, 'B', 2] : a >= 1e6 ? [1e6, 'M', 1] : a >= 1e3 ? [1e3, 'K', 1] : [1, '', 0];
  if (div === 1) return fmtTok(v);
  const s = (v / div).toFixed(dp);
  if (v > 0 && Number(s) === 0) return '<' + (10 ** -dp).toFixed(dp) + unit;
  return s + unit;
}

/** Axis labels: ticks are round numbers, so no fixed decimals. */
export function fmtTokTick(v: number): string {
  if (v >= 1e9) return trim(v / 1e9) + 'B';
  if (v >= 1e6) return trim(v / 1e6) + 'M';
  if (v >= 1e3) return trim(v / 1e3) + 'K';
  return trim(v);
}

export function fmtUSDTick(v: number): string {
  return '$' + (v >= 1000 ? trim(v / 1000) + 'K' : trim(v));
}

export function fmtCountTick(v: number): string {
  return trim(v);
}

// Removes float noise such as 0.30000000000000004 from tick values.
function trim(v: number): string {
  return String(+v.toPrecision(6));
}

/**
 * A duration such as a turn median: "8.4 秒", "60 秒", "2 分 30 秒", "2 时 5 分".
 * Below ten seconds one decimal matters; above it, it is noise. Seconds go
 * up to 99 so neighbouring medians such as "47 秒" and "60 秒" compare at a glance.
 */
export function fmtDuration(ms: number | null | undefined, t: Translate): string {
  if (ms == null) return DASH;
  const s = ms / 1000;
  if (s < 10) return t('fmt.sec', { n: (Math.round(s * 10) / 10).toFixed(1) });
  if (s < 99.5) return t('fmt.sec', { n: Math.round(s) });
  const totalS = Math.round(s);
  if (totalS < 3600) {
    const m = Math.floor(totalS / 60), r = totalS % 60;
    return r ? t('fmt.minSec', { m, s: r }) : t('fmt.min', { n: m });
  }
  const totalM = Math.round(totalS / 60);
  const h = Math.floor(totalM / 60), m = totalM % 60;
  return m ? t('fmt.hourMin', { h, m }) : t('fmt.hour', { n: h });
}

/**
 * The duration of one span: "32 毫秒", "1.2 秒", then as fmtDuration. Tool
 * calls often take milliseconds, where "0.0 秒" would say nothing.
 */
export function fmtLatency(ms: number | null | undefined, t: Translate): string {
  if (ms == null) return DASH;
  if (ms < 999.5) return t('fmt.ms', { n: Math.round(ms) });
  return fmtDuration(ms, t);
}

/** A long span such as a session's active time, in whole minutes. */
export function fmtSpan(ms: number | null | undefined, t: Translate): string {
  if (ms == null) return DASH;
  if (ms < 60_000) return fmtDuration(ms, t);
  const totalM = Math.round(ms / 60_000);
  if (totalM < 60) return t('fmt.min', { n: totalM });
  const h = Math.floor(totalM / 60), m = totalM % 60;
  return m ? t('fmt.hourMin', { h, m }) : t('fmt.hour', { n: h });
}

/** A tick on a duration axis, whose ticks are whole seconds, minutes or hours: "30 秒", "5 分", "2 时". */
export function fmtDurationTick(ms: number, t: Translate): string {
  const s = Math.round(ms / 1000);
  if (s < 60) return t('fmt.sec', { n: s });
  if (s < 3600) return s % 60 ? t('fmt.minSec', { m: Math.floor(s / 60), s: s % 60 }) : t('fmt.min', { n: s / 60 });
  const m = Math.round(s / 60);
  return m % 60 ? t('fmt.hourMin', { h: Math.floor(m / 60), m: m % 60 }) : t('fmt.hour', { n: m / 60 });
}

/** Share of a whole, "9%" or "0.4%". */
export function fmtPct(part: number, whole: number): string {
  if (!whole) return DASH;
  const p = (part / whole) * 100;
  return (p < 1 && p > 0 ? p.toFixed(1) : Math.round(p).toString()) + '%';
}

/** A value that is a percentage already, such as a hit rate: "6.5%". */
/** A plan-limit window by its length: "5 小时额度", "周额度". */
export function windowName(min: number, t: Translate): string {
  if (min === 10080) return t('popover.window.week');
  if (min % 1440 === 0) return t('popover.window.days', { n: min / 1440 });
  if (min % 60 === 0) return t('popover.window.hours', { n: min / 60 });
  return t('popover.window.minutes', { n: min });
}

/** A plan-limit window as a unit symbol, the same in every language: "5h", "7d", "30m". */
export function windowShort(min: number): string {
  if (min > 0 && min % 1440 === 0) return min / 1440 + 'd';
  if (min > 0 && min % 60 === 0) return min / 60 + 'h';
  return min + 'm';
}

/** The time to a reset as days, hours and minutes, rounded to the minute and never below one. */
function untilParts(ms: number): { d: number; h: number; m: number } {
  const total = Math.max(1, Math.round(ms / 60_000));
  return { d: Math.floor(total / 1440), h: Math.floor((total % 1440) / 60), m: total % 60 };
}

/** The time to a reset in words, in its two largest units: "4 天 17 小时", "45 分钟". For hovers and screen readers. */
export function countdown(ms: number, t: Translate): string {
  const { d, h, m } = untilParts(ms);
  if (d > 0) return t('countdown.dh', { d, h });
  if (h > 0) return t('countdown.hm', { h, m });
  return t('countdown.m', { m });
}

/**
 * The time to a reset in unit symbols, the same in every language like windowShort: "4d 17h", "4h 15m", "45m".
 * The limits table shows it, short enough that the bars keep their length; the full words are in the hover.
 */
export function countdownShort(ms: number): string {
  const { d, h, m } = untilParts(ms);
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}

export function fmtRate(v: number | null | undefined): string {
  return v == null ? DASH : v.toFixed(1) + '%';
}

/**
 * Shares of a whole in percent, rounded to `decimals` places so that they add
 * up to exactly 100: the largest remainders get the leftover units. A list of
 * zeros gives zeros.
 */
export function roundShares(values: readonly number[], decimals = 1): number[] {
  const total = values.reduce((a, v) => a + Math.max(0, v), 0);
  if (!total) return values.map(() => 0);
  const unit = Math.pow(10, decimals);
  const exact = values.map(v => (Math.max(0, v) / total) * 100 * unit);
  const floors = exact.map(Math.floor);
  let left = 100 * unit - floors.reduce((a, v) => a + v, 0);
  const order = exact.map((v, i) => ({ i, r: v - floors[i]! })).sort((a, b) => b.r - a.r || a.i - b.i);
  for (const { i } of order) {
    if (left <= 0) break;
    floors[i]!++;
    left--;
  }
  return floors.map(v => v / unit);
}

const cache = new Map<string, Intl.DateTimeFormat>();
function dtf(lang: Lang, opts: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
  const k = lang + JSON.stringify(opts);
  let f = cache.get(k);
  if (!f) {
    f = new Intl.DateTimeFormat(LOCALE[lang], opts);
    cache.set(k, f);
  }
  return f;
}

// Chinese, Japanese and Korean write "long" months as "11月" / "11월"; "numeric" would give "11/18".
const monthStyle = (lang: Lang) => (lang === 'en' ? 'short' : 'long');

/** A date and its weekday, in each language's order: "11月18日 周二", "11月18日(火)", "11월 18일 (화)", "Tue, Nov 18". */
function withWeekday(day: string, wd: string, lang: Lang): string {
  switch (lang) {
    case 'en': return wd + ', ' + day;
    case 'ja': return day + '(' + wd + ')';
    case 'ko': return day + ' (' + wd + ')';
    default: return day + ' ' + wd;
  }
}

/** "11月18日" / "Nov 18". */
export function fmtDay(ts: number, lang: Lang): string {
  return dtf(lang, { month: monthStyle(lang), day: 'numeric' }).format(ts);
}

/** With the year: "2025年11月18日" / "Nov 18, 2025". */
export function fmtFullDay(ts: number, lang: Lang): string {
  return dtf(lang, { year: 'numeric', month: monthStyle(lang), day: 'numeric' }).format(ts);
}

/** Calendar month heading: "2026年12月" / "December 2026". */
export function fmtMonthYear(year: number, month: number, lang: Lang): string {
  return dtf(lang, { year: 'numeric', month: 'long' }).format(new Date(year, month, 1));
}

/** Short month label: "11月" / "Nov". */
export function fmtMonth(ts: number, lang: Lang): string {
  return dtf(lang, { month: 'short' }).format(ts);
}

/** "11月18日 周二" / "Tue, Nov 18". */
export function fmtDayWeek(ts: number, lang: Lang): string {
  return withWeekday(fmtDay(ts, lang), dtf(lang, { weekday: 'short' }).format(ts), lang);
}

/** With the year: "2025年11月18日 周二" / "Tue, Nov 18, 2025". */
export function fmtFullDayWeek(ts: number, lang: Lang): string {
  return withWeekday(fmtFullDay(ts, lang), dtf(lang, { weekday: 'short' }).format(ts), lang);
}

/** "14:32". */
export function fmtTime(ts: number): string {
  const d = new Date(ts);
  return String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0');
}

/** A bucket shorter than a day: "11月18日 14:00–15:00". */
export function fmtSlot(ts: number, ms: number, lang: Lang): string {
  return fmtDay(ts, lang) + ' ' + fmtTime(ts) + '–' + fmtTime(ts + ms);
}

/** "11月18日 14:32" / "Nov 18 14:32". */
export function fmtDayTime(ts: number, lang: Lang): string {
  return fmtDay(ts, lang) + ' ' + fmtTime(ts);
}

/** With the year, for timestamps that may be far back: "2025年11月18日 14:32". */
export function fmtFullDateTime(ts: number, lang: Lang): string {
  return fmtFullDay(ts, lang) + ' ' + fmtTime(ts);
}
