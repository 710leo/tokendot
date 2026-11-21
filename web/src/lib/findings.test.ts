import { describe, expect, it } from 'vitest';
import type { Finding, FindingsResult } from './api-types';
import { findingsOf, fmtMetric, fmtShare, fmtUSD2, GROUP_ORDER, groupFindings, newCount, TREND_BLOCK } from './findings';

const f = (id: Finding['id'], state: Finding['state']): Finding => ({
  id, state, category: 'cost', hit: true, metric: { unit: 'count', values: [1, 2, 3, 4] }, impact: { kind: 'none', usd: 0, low: 0, high: 0 },
  params: {}, labels: {}, evidence: [], adopted_at: 0, baseline: null, reason: '',
});

describe('grouping', () => {
  const r: FindingsResult = {
    from: 0, to: 1,
    findings: [f('rate_limited', 'ignored'), f('cache_rebuild', 'improved'), f('advisor_cost', 'new'), f('long_sessions', 'not_improved'), f('context_pressure', 'adopted'), f('unverified_edits', 'new')],
    good: [{ id: 'verified_edits', params: { total: 5, share: 0 } }],
  };
  it('orders groups: new, adopted, not improved, improved, done well, ignored', () => {
    expect(GROUP_ORDER).toEqual(['new', 'adopted', 'not_improved', 'improved', 'good', 'ignored']);
    expect(groupFindings(r).map(g => g.group)).toEqual(['new', 'adopted', 'not_improved', 'improved', 'good', 'ignored']);
  });
  it('keeps the server order inside a group and hides empty groups', () => {
    const g = groupFindings({ ...r, good: [], findings: [f('unverified_edits', 'new'), f('advisor_cost', 'new')] });
    expect(g.map(x => x.group)).toEqual(['new']);
    expect(g[0]!.group === 'new' && g[0]!.findings.map(x => x.id)).toEqual(['unverified_edits', 'advisor_cost']);
    expect(groupFindings({ from: 0, to: 1, findings: [], good: [] })).toEqual([]);
  });
  it('counts new findings', () => {
    expect(newCount(r)).toBe(2);
    expect(newCount(undefined)).toBe(0);
  });
});

describe('metric formatting', () => {
  it('formats by unit, with a dash for an empty window', () => {
    expect(fmtMetric(6, 'count')).toBe('6');
    expect(fmtMetric(1234.4, 'count')).toBe('1,234');
    expect(fmtMetric(57, 'percent')).toBe('57%');
    expect(fmtMetric(0.4, 'percent')).toBe('0.4%');
    expect(fmtMetric(16.2, 'usd')).toBe('$16');
    expect(fmtMetric(4.25, 'usd')).toBe('$4.3');
    expect(fmtMetric(0.42, 'usd')).toBe('$0.42');
    expect(fmtMetric(1234, 'usd')).toBe('$1.2K');
    expect(fmtMetric(null, 'count')).toBe('–');
    expect(fmtShare(undefined)).toBe('–');
  });
  it('rounds estimates to two significant digits', () => {
    expect(fmtUSD2(11.24)).toBe('$11');
    expect(fmtUSD2(28.1)).toBe('$28');
    expect(fmtUSD2(1234)).toBe('$1,200');
    expect(fmtUSD2(0.456)).toBe('$0.46');
    expect(fmtUSD2(0)).toBe('$0');
  });
});

describe('links between findings and statistics blocks', () => {
  it('maps every detector to a block of its section', () => {
    const ids: Finding['id'][] = ['cache_rebuild', 'premium_readonly', 'context_pressure', 'large_command_output', 'tool_failure_loop', 'rate_limited', 'long_sessions', 'advisor_cost', 'unverified_edits', 'opener_without_anchor'];
    expect(Object.keys(TREND_BLOCK).sort()).toEqual([...ids].sort());
    expect(TREND_BLOCK.tool_failure_loop).toEqual({ section: 'quality', block: 'tool-health' });
    expect(TREND_BLOCK.premium_readonly).toEqual(TREND_BLOCK.advisor_cost);
  });
  it('links a block only to findings that are new or did not improve', () => {
    const r: FindingsResult = {
      from: 0, to: 1, good: [],
      findings: [f('premium_readonly', 'new'), f('advisor_cost', 'adopted'), f('context_pressure', 'not_improved'), f('long_sessions', 'ignored'), f('cache_rebuild', 'improved')],
    };
    expect(findingsOf(r, 'models').map(x => x.id)).toEqual(['premium_readonly']);
    expect(findingsOf(r, 'pressure').map(x => x.id)).toEqual(['context_pressure']);
    expect(findingsOf(r, 'cache')).toEqual([]);
    expect(findingsOf(undefined, 'cache')).toEqual([]);
  });
});
