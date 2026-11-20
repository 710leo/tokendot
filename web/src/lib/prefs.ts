// Appearance and language choices. Both follow the system unless overridden.
import type { Lang } from './format';

export type ThemePref = 'auto' | 'light' | 'dark';
export type LangPref = 'auto' | Lang;
export interface Prefs {
  theme: ThemePref;
  lang: LangPref;
}

const KEY = 'tokendot.prefs';
const DEFAULT: Prefs = { theme: 'auto', lang: 'auto' };

export function loadPrefs(): Prefs {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? '{}') as Partial<Prefs>;
    return {
      theme: v.theme === 'light' || v.theme === 'dark' ? v.theme : 'auto',
      lang: v.lang === 'zh' || v.lang === 'en' ? v.lang : 'auto',
    };
  } catch {
    return { ...DEFAULT };
  }
}

export function savePrefs(p: Prefs): void {
  try {
    localStorage.setItem(KEY, JSON.stringify(p));
  } catch {
    // Storage may be unavailable; the choice then lasts until reload.
  }
}

/** Applies the theme; "auto" leaves it to prefers-color-scheme in CSS. */
export function applyTheme(theme: ThemePref): void {
  const el = document.documentElement;
  if (theme === 'auto') el.removeAttribute('data-theme');
  else el.setAttribute('data-theme', theme);
}
