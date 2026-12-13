// Minimal translation: flat key → string tables in src/locales, "{name}"
// placeholders, and "_one"/"_other" plural variants chosen by `n`.
import zh from '../locales/zh.json';
import zhHant from '../locales/zh-Hant.json';
import en from '../locales/en.json';
import ja from '../locales/ja.json';
import ko from '../locales/ko.json';
import { LOCALE, type Lang, type Translate } from './format';

export type Dict = Record<string, string>;
export const DICTS: Record<Lang, Dict> = { zh, 'zh-Hant': zhHant, en, ja, ko };

/** The interface language for a BCP 47 tag such as "zh-TW", "ja-JP" or "fr", or null for one TokenDot does not have. */
export function langOf(tag: string): Lang | null {
  const [base, ...rest] = tag.toLowerCase().split(/[-_]/);
  switch (base) {
    case 'zh':
      // Traditional by script, or by the regions that write it when no script is given.
      return rest.includes('hant') || (!rest.includes('hans') && rest.some(r => r === 'tw' || r === 'hk' || r === 'mo')) ? 'zh-Hant' : 'zh';
    case 'en':
    case 'ja':
    case 'ko':
      return base;
    default:
      return null;
  }
}

/** The first of the system's preferred languages that TokenDot has, else English. */
export function systemLang(languages: readonly string[] = typeof navigator === 'undefined' ? [] : navigator.languages ?? [navigator.language]): Lang {
  for (const l of languages) {
    const lang = l ? langOf(l) : null;
    if (lang) return lang;
  }
  return 'en';
}

export function makeT(lang: Lang, dict: Dict = DICTS[lang]): Translate {
  const plural = new Intl.PluralRules(LOCALE[lang]);
  return (key, params) => {
    let s = dict[key];
    if (s == null && params && typeof params.n === 'number') s = dict[`${key}_${plural.select(params.n)}`] ?? dict[`${key}_other`];
    if (s == null) return key;
    if (!params) return s;
    return s.replace(/\{(\w+)\}/g, (m, name: string) => (name in params ? String(params[name]) : m));
  };
}
