import { describe, expect, it } from 'vitest';
import { mergeServerPrefs, parsePrefs, type Prefs } from './prefs';

describe('prefs', () => {
  it('parses stored preferences and falls back to auto on invalid values', () => {
    expect(parsePrefs(null)).toEqual({ theme: 'auto', lang: 'auto' });
    expect(parsePrefs('{bad json')).toEqual({ theme: 'auto', lang: 'auto' });
    expect(parsePrefs('{"lang":"en","theme":"dark"}')).toEqual({ theme: 'dark', lang: 'en' });
    expect(parsePrefs('{"lang":"fr","theme":"blue"}')).toEqual({ theme: 'auto', lang: 'auto' });
    expect(parsePrefs('{"lang":"zh-Hant"}')).toEqual({ theme: 'auto', lang: 'zh-Hant' });
    expect(parsePrefs('{"lang":"ja"}')).toEqual({ theme: 'auto', lang: 'ja' });
  });

  it('merges server preferences without replacing untouched keys or returning a new object on no-op', () => {
    const cur: Prefs = { lang: 'zh', theme: 'dark' };
    expect(mergeServerPrefs(cur, {})).toBe(cur);
    expect(mergeServerPrefs(cur, { language: 'zh', theme: 'dark' })).toBe(cur);
    expect(mergeServerPrefs(cur, { language: 'en' })).toEqual({ lang: 'en', theme: 'dark' });
    expect(mergeServerPrefs(cur, { language: 'ko' })).toEqual({ lang: 'ko', theme: 'dark' });
    expect(mergeServerPrefs(cur, { language: '', theme: 'light' })).toEqual({ lang: 'auto', theme: 'light' });
  });
});
