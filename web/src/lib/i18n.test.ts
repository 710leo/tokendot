import { describe, expect, it } from 'vitest';
import { langOf, makeT, systemLang } from './i18n';

describe('system language', () => {
  it('maps a tag to an interface language', () => {
    const cases: [string, string | null][] = [
      ['zh-CN', 'zh'], ['zh-Hans-CN', 'zh'], ['zh', 'zh'], ['zh-SG', 'zh'], ['zh-Hans-HK', 'zh'],
      ['zh-TW', 'zh-Hant'], ['zh-HK', 'zh-Hant'], ['zh-Hant', 'zh-Hant'], ['zh-Hant-TW', 'zh-Hant'], ['zh_TW', 'zh-Hant'],
      ['ja', 'ja'], ['ja-JP', 'ja'], ['ko-KR', 'ko'], ['en-GB', 'en'], ['fr-FR', null], ['', null],
    ];
    for (const [tag, want] of cases) expect([tag, langOf(tag)]).toEqual([tag, want]);
  });

  it('takes the first preferred language TokenDot has', () => {
    expect(systemLang(['ja-JP', 'en-US'])).toBe('ja');
    expect(systemLang(['fr-FR', 'ko-KR', 'en-US'])).toBe('ko');
    expect(systemLang(['de-DE'])).toBe('en');
    expect(systemLang([])).toBe('en');
  });
});

describe('plurals', () => {
  it('use the other form in languages without a singular', () => {
    const dict = { 'x.n_one': 'one {n}', 'x.n_other': 'other {n}' };
    expect(makeT('en', dict)('x.n', { n: 1 })).toBe('one 1');
    expect(makeT('ja', dict)('x.n', { n: 1 })).toBe('other 1');
    expect(makeT('zh-Hant', dict)('x.n', { n: 1 })).toBe('other 1');
  });
});
