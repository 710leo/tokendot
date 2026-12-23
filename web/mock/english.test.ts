import { describe, expect, it, vi } from 'vitest';
import { MockStore } from './data';
import { CJK, englishReplacer, SAMPLE_PHRASES, sampleReplacer, toEnglish } from './english';
import { evalsReply } from './evals';
import { findingsResult } from './findings';
import { insightPreview, reportById } from './insight';
import { SAMPLES } from './translations';
import type { EvalSet } from '../src/lib/api-types';

vi.hoisted(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(Date.UTC(2026, 10, 19, 6));
});

const tz = 'Asia/Shanghai';
const store = new MockStore();
const now = Date.now();
const day = 86_400_000;
const inEnglish = (v: unknown) => JSON.stringify(v, englishReplacer);
const chinese = (json: string) => json.match(new RegExp(`.{0,20}${CJK.source}.{0,20}`, 'g')) ?? [];

describe('English sample text', () => {
  it('replaces every Chinese title, prompt and reply in the sessions', () => {
    const page = store.sessionList({ from: now - 40 * day, to: now + day }, 1000, '', tz);
    expect(page.items.length).toBeGreaterThan(50);
    expect(page.items.some(s => CJK.test(s.title))).toBe(true);
    expect(chinese(inEnglish(page))).toEqual([]);
    for (const s of page.items) {
      const texts = store.turnTexts(s.id, tz);
      expect(chinese(inEnglish(texts))).toEqual([]);
      const turns = Object.keys(texts?.turns ?? {}).slice(0, 3);
      for (const t of turns) for (const sp of store.turnSpans(t, tz)) expect(chinese(inEnglish(store.spanText(sp.id, tz)))).toEqual([]);
    }
  });

  it('replaces the Chinese in findings, the analysis preview and report quotes', () => {
    const findings = findingsResult(store, now, tz, false);
    expect(CJK.test(JSON.stringify(findings))).toBe(true);
    expect(chinese(inEnglish(findings))).toEqual([]);
    expect(chinese(inEnglish(insightPreview(store, 'two', now, tz, '')))).toEqual([]);
    const marks = reportById(store, 'two', now, tz, 'latest')!.dimensions.flatMap(d => d.behaviors.flatMap(b => b.marks));
    expect(marks.some(m => CJK.test(m.quote))).toBe(true);
    expect(chinese(inEnglish(marks))).toEqual([]);
  });

  it('replaces the Chinese in the eval sets, a task and its result', () => {
    const get = (path: string) => evalsReply(store, 'normal', { method: 'GET', path, params: new URLSearchParams(), body: {}, now, tz, empty: false, push: () => {} })!.body;
    const sets = get('/evals/sets') as EvalSet[];
    const [set, task] = [sets[0]!.id, sets[0]!.tasks[0]!.id];
    const all = [sets, get(`/evals/sets/${set}/tasks/${task}`), get('/evals/runs'), get('/evals/runs/latest'), get(`/evals/runs/latest/tasks/${task}`), get('/evals/runs/latest/blind'), get('/evals/history'), get('/cli')];
    expect(CJK.test(JSON.stringify(all))).toBe(true);
    expect(chinese(inEnglish(all))).toEqual([]);
  });

  it('leaves text without Chinese alone', () => {
    expect(toEnglish('Run the tests again')).toBe('Run the tests again');
    expect(toEnglish('用这个连接串跑一下迁移：postgres://[redacted]@db:5432/app')).toBe('Run the migration with this connection string: postgres://[redacted]@db:5432/app');
  });
});

describe('sample text in the other languages', () => {
  it('has a version of every listed phrase and of the report text', () => {
    for (const [lang, t] of Object.entries(SAMPLES)) {
      expect([lang, SAMPLE_PHRASES.filter(zh => !t.pairs[zh]?.trim())]).toEqual([lang, []]);
      expect([lang, Object.keys(t.pairs).filter(k => !SAMPLE_PHRASES.includes(k))]).toEqual([lang, []]);
      expect([lang, SAMPLE_PHRASES.filter(zh => zh.includes('{n}') && !t.pairs[zh]!.includes('{n}'))]).toEqual([lang, []]);
      expect([lang, t.insight.highlights.length, t.insight.suggestions.length, Object.keys(t.insight.reasons).sort()]).toEqual([
        lang, 3, 3, ['autonomy', 'context', 'iteration', 'knowledge', 'prompting', 'quality', 'tooling', 'workflow'],
      ]);
    }
  });

  it('leaves none of the listed Chinese in the sessions', () => {
    const page = store.sessionList({ from: now - 40 * day, to: now + day }, 1000, '', tz);
    const texts = page.items.slice(0, 40).map(s => store.turnTexts(s.id, tz));
    const phrases = SAMPLE_PHRASES.flatMap(zh => (zh.includes('{n}') ? [1, 2, 9].map(n => zh.replace('{n}', String(n))) : [zh]));
    for (const lang of Object.keys(SAMPLES)) {
      const json = JSON.stringify([page, texts], sampleReplacer(lang));
      expect([lang, phrases.filter(zh => json.includes(zh))]).toEqual([lang, []]);
    }
  });

  it('leaves Simplified Chinese as it is', () => {
    expect(sampleReplacer('zh')).toBeUndefined();
    expect(sampleReplacer('')).toBeUndefined();
  });
});
