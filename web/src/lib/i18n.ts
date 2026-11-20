// Minimal translation: flat key → string tables in src/locales, "{name}"
// placeholders, and "_one"/"_other" plural variants chosen by `n`.
import zh from '../locales/zh.json';
import en from '../locales/en.json';
import type { Lang, Translate } from './format';

export type Dict = Record<string, string>;
export const DICTS: Record<Lang, Dict> = { zh, en };

export function systemLang(languages: readonly string[] = typeof navigator === 'undefined' ? [] : navigator.languages ?? [navigator.language]): Lang {
  const first = languages.find(Boolean) ?? '';
  return first.toLowerCase().startsWith('zh') ? 'zh' : 'en';
}

export function makeT(lang: Lang, dict: Dict = DICTS[lang]): Translate {
  const plural = new Intl.PluralRules(lang === 'zh' ? 'zh-CN' : 'en-US');
  return (key, params) => {
    let s = dict[key];
    if (s == null && params && typeof params.n === 'number') s = dict[`${key}_${plural.select(params.n)}`] ?? dict[`${key}_other`];
    if (s == null) return key;
    if (!params) return s;
    return s.replace(/\{(\w+)\}/g, (m, name: string) => (name in params ? String(params[name]) : m));
  };
}
