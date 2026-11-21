import { describe, expect, it } from 'vitest';
import type { ModelEffortRow } from '../../lib/api-types';
import { costPerRequest, effortSentence } from './effort';

const row = (model: string, effort: string, requests: number, cost: number, unpriced = 0): ModelEffortRow => ({
  agent: 'claude-code', model, effort, requests, cost_usd: cost, unpriced, input_side_tokens: requests * 100_000, output_tokens: requests * 1000,
});

describe('models block figures', () => {
  it('divides cost by priced requests only', () => {
    expect(costPerRequest(row('a', 'high', 10, 5, 0))).toBe(0.5);
    expect(costPerRequest(row('a', 'high', 10, 5, 5))).toBe(1);
    expect(costPerRequest(row('a', 'high', 10, 0, 10))).toBeNull();
  });

  it('compares efforts within the costliest model that has two to compare', () => {
    // haiku runs cheaply at xhigh; summed over models it would hide opus's difference.
    const s = effortSentence([
      row('opus', 'xhigh', 100, 16),
      row('haiku', 'xhigh', 400, 4),
      row('opus', 'medium', 100, 9),
      row('opus', '', 100, 3),
      row('opus', 'high', 10, 2),
    ]);
    expect(s).toMatchObject({ model: 'opus', top: 'xhigh', ref: 'medium' });
    expect(s!.share).toBeCloseTo((16 / 30) * 100);
    expect(s!.topPerRequest).toBeCloseTo(0.16);
    expect(s!.refPerRequest).toBeCloseTo(0.09);
    expect(s!.topInput).toBe(100_000);
  });

  it('skips a costlier model that runs at one effort only', () => {
    const s = effortSentence([row('fable', 'xhigh', 200, 50), row('opus', 'xhigh', 40, 8), row('opus', 'low', 40, 2)]);
    expect(s).toMatchObject({ model: 'opus', top: 'xhigh', ref: 'low' });
  });

  it('falls back to the next effort down, and says nothing without two efforts to compare', () => {
    expect(effortSentence([row('a', 'high', 40, 8), row('a', 'low', 40, 2)])).toMatchObject({ top: 'high', ref: 'low' });
    expect(effortSentence([row('a', 'medium', 40, 8), row('a', 'low', 40, 2)])).toMatchObject({ top: 'medium', ref: 'low' });
    // Too few requests at one effort, an unknown effort, no cost.
    expect(effortSentence([row('a', 'high', 40, 8), row('a', 'low', 5, 1)])).toBeNull();
    expect(effortSentence([row('a', 'high', 40, 8), row('a', 'turbo', 40, 1), row('a', '', 40, 1)])).toBeNull();
    expect(effortSentence([row('a', 'high', 40, 0, 40), row('a', 'low', 40, 0, 40)])).toBeNull();
  });
});
