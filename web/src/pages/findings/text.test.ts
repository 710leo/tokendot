import { describe, expect, it } from 'vitest';
import type { DetectorId, Finding, FindingEvidence, GoodId } from '../../lib/api-types';
import { makeT } from '../../lib/i18n';
import { evidenceDetail, findingText, goodText } from './text';

// Params as documented per detector in implementation-plan.md §13.3–13.4.
const SAMPLES: Record<DetectorId, { params: Record<string, number>; labels?: Record<string, string> }> = {
  cache_rebuild: { params: { count: 6, long: 4, short: 2, tokens: 2_140_000 } },
  premium_readonly: { params: { count: 34, share: 34, cost: 112.4 }, labels: { model: 'claude-opus-5-5' } },
  context_pressure: { params: { count: 4 } },
  large_command_output: { params: { count: 12, chars: 612_000 } },
  tool_failure_loop: { params: { count: 2, failures: 9 } },
  rate_limited: { params: { count: 7 } },
  long_sessions: { params: { count: 3, threshold: 412 } },
  advisor_cost: { params: { share: 9, cost: 237, calls: 250, avg_input: 189_500 }, labels: { model: 'claude-opus-5-5' } },
  unverified_edits: { params: { count: 12, total: 21, share: 57 } },
  opener_without_anchor: { params: { count: 9, total: 29, share: 31 } },
};
const GOOD: Record<GoodId, Record<string, number>> = {
  verified_edits: { total: 9, share: 11 },
  anchored_openers: { total: 31, share: 16 },
  no_failure_loops: { calls: 1840 },
  no_cache_rebuilds: { sessions: 7 },
};
const leftover = /\{\w+\}/;
const finding = (id: DetectorId, params = SAMPLES[id].params): Pick<Finding, 'id' | 'params' | 'labels'> => ({ id, params, labels: SAMPLES[id].labels ?? {} });

describe.each(['zh', 'en'] as const)('finding text in %s', lang => {
  const t = makeT(lang);

  it.each(Object.keys(SAMPLES) as DetectorId[])('%s has a title, basis, advice and metric with the numbers filled in', id => {
    const x = findingText(finding(id), t);
    for (const s of [x.title, x.basis, x.advice, x.metric]) {
      expect(s.length).toBeGreaterThan(3);
      expect(s).not.toMatch(leftover);
      expect(s.startsWith('finding.')).toBe(false);
    }
    // The main number of each detector appears in its basis.
    const p = SAMPLES[id].params;
    const main = id === 'advisor_cost' ? String(p.calls) : id === 'cache_rebuild' ? '2.1M' : String(p.count);
    expect(x.basis).toContain(main);
    if (SAMPLES[id].labels?.model) expect(x.basis).toContain('claude-opus-5-5');
  });

  it('gives snippets only where they help', () => {
    expect(findingText(finding('premium_readonly'), t).snippet).toMatch(/^---\nname: explorer\n[\s\S]*model: haiku\n---\n/);
    expect(findingText(finding('unverified_edits'), t).snippet).toBeTruthy();
    for (const id of ['opener_without_anchor', 'cache_rebuild', 'advisor_cost'] as DetectorId[]) expect(findingText(finding(id), t).snippet).toBeNull();
  });

  it('formats shares, money and tokens', () => {
    const adv = findingText(finding('advisor_cost'), t).basis;
    expect(adv).toContain('$237.00');
    expect(adv).toContain('9%');
    expect(adv).toContain('189.5K');
  });

  it('handles a count of one and of zero', () => {
    for (const id of Object.keys(SAMPLES) as DetectorId[]) {
      for (const n of [0, 1]) {
        const s = findingText(finding(id, { ...SAMPLES[id].params, count: n }), t).basis;
        expect(s).not.toMatch(leftover);
      }
    }
  });

  it.each(Object.keys(GOOD) as GoodId[])('good pattern %s has a title and a sentence', id => {
    const g = goodText({ id, params: GOOD[id] }, t);
    expect(g.title.length).toBeGreaterThan(3);
    expect(g.basis).not.toMatch(leftover);
    expect(g.basis).toContain(String(Object.values(GOOD[id])[0]!.toLocaleString('en-US')));
  });

  it('describes evidence values', () => {
    const e: FindingEvidence = { session_id: 's', title: 'x', project: 'p', ts: 0, turn: 3, value: 38_400, label: 'Bash' };
    const d = evidenceDetail('large_command_output', e, t);
    expect(d).toContain('Bash');
    expect(d).toContain('38.4K');
    expect(evidenceDetail('opener_without_anchor', e, t)).toBe('');
    expect(evidenceDetail('context_pressure', { ...e, value: 0 }, t)).toBe('');
  });
});

describe('copy rules (ui-design.md §2.6)', () => {
  it('never calls a habit waste or bad', () => {
    const zh = makeT('zh'), en = makeT('en');
    for (const id of Object.keys(SAMPLES) as DetectorId[]) {
      const z = findingText(finding(id), zh), e = findingText(finding(id), en);
      expect(`${z.title}${z.basis}${z.advice}`).not.toMatch(/浪费|坏习惯/);
      expect(`${e.title} ${e.basis} ${e.advice}`.toLowerCase()).not.toMatch(/\bwaste|bad habit/);
    }
  });
});
