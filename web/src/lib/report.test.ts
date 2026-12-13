import { describe, expect, it } from 'vitest';
import type { InsightStatus } from './api-types';
import { makeT } from './i18n';
import { canToggleInsight, estimateSentence, fmtRuleMetric, generateBlock, markClass, outcomeCounts, vendorOf, verdictDot } from './report';
import { KNOWN_METRICS, metricLabel } from '../pages/report/labels';

const zh = makeT('zh');
const en = makeT('en');

describe('dot strip', () => {
  it('maps marks to filled, half, ring and dash', () => {
    expect(markClass('done')).toBe('y');
    expect(markClass('partial')).toBe('h');
    expect(markClass('not')).toBe('n');
    expect(markClass('na')).toBe('x');
  });
});

describe('verdicts', () => {
  it('marks only the two weak levels, warning then critical', () => {
    expect(verdictDot('ok')).toBeNull();
    expect(verdictDot('one_habit')).toBeNull();
    expect(verdictDot('weak')).toBe('warn');
    expect(verdictDot('costly')).toBe('critical');
  });
  it('has the four levels as words in both languages', () => {
    expect(zh('verdict.ok')).toBe('找不出系统性问题');
    expect(zh('verdict.one_habit')).toBe('做法成熟，有一个值得改的习惯');
    expect(zh('verdict.weak')).toBe('有明确短板');
    expect(zh('verdict.costly')).toBe('短板造成了看得见的返工或浪费');
    for (const v of ['ok', 'one_habit', 'weak', 'costly']) expect(en('verdict.' + v)).not.toBe('verdict.' + v);
  });
});

describe('rule metrics', () => {
  it('formats by unit', () => {
    expect(fmtRuleMetric(3, 'count', zh)).toBe('3');
    expect(fmtRuleMetric(3.6, 'count', zh)).toBe('3.6');
    expect(fmtRuleMetric(57, 'percent', zh)).toBe('57%');
    expect(fmtRuleMetric(8.1, 'percent', zh)).toBe('8.1%');
    expect(fmtRuleMetric(44_000, 'ms', zh)).toBe('44 秒');
    expect(fmtRuleMetric(612_000, 'ms', en)).toBe('10 min 12 s');
    expect(fmtRuleMetric(237, 'usd', zh)).toBe('$237.00');
    expect(fmtRuleMetric(null, 'count', zh)).toBe('–');
  });
  it('labels every known ID in both languages and falls back to the raw ID', () => {
    for (const id of KNOWN_METRICS) {
      expect(metricLabel(id, zh)).not.toBe(id);
      expect(metricLabel(id, en)).not.toBe(id);
    }
    expect(metricLabel('gives_done_criteria', zh)).toBe('说明了怎么算完成');
    expect(metricLabel('something_new', zh)).toBe('something_new');
  });
  it('folds abandoned and unclear into one outcome level', () => {
    expect(outcomeCounts({ first_try: 5, minor_fixes: 4, rework: 2, abandoned: 1, unclear: 1 })).toEqual({ first_try: 5, minor_fixes: 4, rework: 2, abandoned_or_unclear: 2 });
    expect(outcomeCounts({})).toEqual({ first_try: 0, minor_fixes: 0, rework: 0, abandoned_or_unclear: 0 });
  });
});

const status = (over: Partial<InsightStatus> = {}): InsightStatus => ({
  enabled: true,
  clis: [{ agent: 'claude-code', found: true, path: '/bin/claude', version: '2.1.311', models: [], default_model: '', efforts: [], default_effort: '' }, { agent: 'codex', found: false, path: '', version: '', models: [], default_model: '', efforts: [], default_effort: '' }],
  run: null,
  estimate: { eligible: 32, sampled: 12, cached: 5, calls: 8, input_tokens: 71_600 },
  consent: { ok: true, recipient: 'claude', scope: 'all' },
  stored: { reviews: 0, reports: 0 },
  ...over,
});

describe('generate control', () => {
  it('writes the estimate in one sentence', () => {
    expect(estimateSentence(status().estimate, zh)).toBe('将精读 12 个会话（共 32 个可选，其中 5 个已有结论），大约 8 次调用、71.6K 输入 Token。');
    expect(estimateSentence(status().estimate, en)).toBe('Reads 12 sessions (5 already reviewed, 32 eligible): about 8 calls and 71.6K input tokens.');
    expect(estimateSentence({ ...status().estimate, sampled: 1 }, en)).toMatch(/^Reads 1 session /);
    expect(estimateSentence({ ...status().estimate, sampled: 0 }, zh)).toBe('这 7 天没有可以分析的人工会话。');
  });
  it('says why a run cannot start', () => {
    expect(generateBlock(status())).toBeNull();
    expect(generateBlock(status({ enabled: false }))).toBe('off');
    expect(generateBlock(status({ clis: [{ agent: 'claude-code', found: false, path: '', version: '', models: [], default_model: '', efforts: [], default_effort: '' }] }))).toBe('no_cli');
    expect(generateBlock(status({ estimate: { ...status().estimate, sampled: 0 } }))).toBe('nothing');
    expect(generateBlock(status({ consent: { ok: false, recipient: 'codex', scope: 'all' } }))).toBe('consent');
    // Nothing to read: no need to ask for consent first.
    expect(generateBlock(status({ consent: { ok: false, recipient: 'codex', scope: 'all' }, estimate: { ...status().estimate, sampled: 0 } }))).toBe('nothing');
  });
  it('names the company behind each command line', () => {
    expect(vendorOf('codex')).toBe('OpenAI');
    expect(vendorOf('claude')).toBe('Anthropic');
  });
});

describe('analysis switch', () => {
  it('unlocks only after the recipient was confirmed, and can always be turned off', () => {
    expect(canToggleInsight(false, false)).toBe(false);
    expect(canToggleInsight(false, true)).toBe(true);
    expect(canToggleInsight(true, false)).toBe(true);
  });
});
