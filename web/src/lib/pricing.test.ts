import { describe, expect, it } from 'vitest';
import type { Price } from './api-types';
import { baseModelName, priceModelFor, usedPrices } from './pricing';

const price = (model: string, source: Price['source'] = 'builtin'): Price => ({ model, input: 1, output: 2, cache_read: 0.1, cache_write_5m: 1.25, cache_write_1h: 2, source });

describe('model name matching', () => {
  it('drops a trailing bracket and then a trailing date', () => {
    expect(baseModelName('claude-sonnet-5[1m]')).toBe('claude-sonnet-5');
    expect(baseModelName('claude-haiku-5-5-20261001')).toBe('claude-haiku-5-5');
    expect(baseModelName('claude-haiku-5-5-20261001[1m]')).toBe('claude-haiku-5-5');
    expect(baseModelName('gpt-6.1-sol')).toBe('gpt-6.1-sol');
  });
  const names = ['claude-haiku-5-5', 'claude-sonnet-5', 'gpt-6', 'gpt-6.1-sol', 'claude-opus-5'];
  it('matches equal names and prefixes that end at a dash', () => {
    expect(priceModelFor('gpt-6.1-sol', names)).toBe('gpt-6.1-sol');
    expect(priceModelFor('claude-haiku-5-5-20261001', names)).toBe('claude-haiku-5-5');
    expect(priceModelFor('claude-sonnet-5[1m]', names)).toBe('claude-sonnet-5');
    expect(priceModelFor('gpt-6-codex', names)).toBe('gpt-6');
  });
  it('prefers the longest match', () => {
    expect(priceModelFor('claude-opus-5-5', [...names, 'claude-opus-5-5'])).toBe('claude-opus-5-5');
    expect(priceModelFor('claude-opus-5-5', names)).toBe('claude-opus-5');
  });
  it('does not treat a version change as a suffix', () => {
    expect(priceModelFor('gpt-6.2-preview', names)).toBeNull();
    expect(priceModelFor('unknown', names)).toBeNull();
  });
  it('matches a dated price name exactly', () => {
    expect(priceModelFor('claude-x-20260101', ['claude-x-20260101'])).toBe('claude-x-20260101');
  });
});

describe('usedPrices', () => {
  it('keeps used models, overrides, and lists the unpriced ones', () => {
    const list = [price('claude-haiku-5-5'), price('gpt-6'), price('gpt-6.1-sol'), price('my-model', 'user'), price('claude-opus-4-8')];
    const r = usedPrices(['claude-haiku-5-5-20261001', 'gpt-6.1-sol', 'gpt-6.2-preview', 'gpt-6.2-preview', 'unknown'], list);
    expect(r.rows.map(p => p.model)).toEqual(['claude-haiku-5-5', 'gpt-6.1-sol', 'my-model']);
    expect(r.unpriced).toEqual(['gpt-6.2-preview']);
  });
});
