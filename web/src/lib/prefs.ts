// Appearance and language choices. Both follow the system unless overridden.
import type { Lang } from './format';

export type ThemePref = 'auto' | 'light' | 'dark';
export type LangPref = 'auto' | Lang;
export interface Prefs {
  theme: ThemePref;
  lang: LangPref;
}

export const PREFS_KEY = 'tokendot.prefs';
const DEFAULT: Prefs = { theme: 'auto', lang: 'auto' };

export function parsePrefs(raw: string | null): Prefs {
  try {
    const v = JSON.parse(raw ?? '{}') as Partial<Prefs>;
    return {
      theme: v.theme === 'light' || v.theme === 'dark' ? v.theme : 'auto',
      lang: v.lang === 'zh' || v.lang === 'en' ? v.lang : 'auto',
    };
  } catch {
    return { ...DEFAULT };
  }
}

export function loadPrefs(): Prefs {
  try {
    return parsePrefs(localStorage.getItem(PREFS_KEY));
  } catch {
    return { ...DEFAULT };
  }
}

export function savePrefs(p: Prefs): void {
  try {
    localStorage.setItem(PREFS_KEY, JSON.stringify(p));
  } catch {
    // Storage may be unavailable; the choice then lasts until reload.
  }
}

/**
 * Merges server-stored language/theme into the current preferences.
 * Keys absent from the server keep the local choice; returns `cur` unchanged
 * when nothing differs so callers can skip redundant updates.
 */
export function mergeServerPrefs(cur: Prefs, s: Record<string, string>): Prefs {
  const lang: LangPref = 'language' in s ? (s.language === 'zh' || s.language === 'en' ? s.language : 'auto') : cur.lang;
  const theme: ThemePref = 'theme' in s ? (s.theme === 'light' || s.theme === 'dark' ? s.theme : 'auto') : cur.theme;
  return lang === cur.lang && theme === cur.theme ? cur : { lang, theme };
}

/** Applies the theme; "auto" leaves it to prefers-color-scheme in CSS. */
export function applyTheme(theme: ThemePref): void {
  const el = document.documentElement;
  if (theme === 'auto') el.removeAttribute('data-theme');
  else el.setAttribute('data-theme', theme);
}
