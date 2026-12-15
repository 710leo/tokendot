import { describe, expect, it } from 'vitest';
import { columnValue, defaultPick, ellipsize, IMAGE_MAX_ROWS, imageColumns, imageRows, rankRows, rowKey, wrapText } from './yieldImage';

// One unit per character, so widths are easy to count.
const len = (s: string) => Array.from(s).length;

describe('yield image', () => {
  it('puts the chosen measure first, then the table order', () => {
    expect(imageColumns('tokens')).toEqual(['tokens', 'uncached', 'output', 'cost']);
    expect(imageColumns('cost')).toEqual(['cost', 'tokens', 'uncached', 'output']);
    expect(imageColumns('uncached')).toEqual(['uncached', 'tokens', 'output', 'cost']);
    const r = { model: 'm', segments: 3, tokens: 1, tokens_p25: 0, tokens_p75: 2, uncached: 3, output: 4, cost_usd: null };
    expect(imageColumns('cost').map(c => columnValue(r, c))).toEqual([null, 1, 3, 4]);
  });

  const row = (model: string, tokens: number, cost_usd: number | null, agent: 'codex' | 'claude-code' = 'codex') => ({ model, agent, segments: 3, tokens, tokens_p25: tokens, tokens_p75: tokens, uncached: tokens, output: tokens, cost_usd });

  it('ranks the models by the chosen measure, unpriced last', () => {
    const rows = [row('a', 1, 2), row('b', 3, null), row('c', 2, 1)];
    expect(rankRows(rows, 'tokens').map(r => r.model)).toEqual(['b', 'c', 'a']);
    expect(rankRows(rows, 'cost').map(r => r.model)).toEqual(['a', 'c', 'b']);
  });

  it('lists the models picked, in rank order, at most IMAGE_MAX_ROWS', () => {
    const ranked = rankRows(Array.from({ length: 12 }, (_, i) => row('m' + i, i, null)), 'tokens');
    const first = defaultPick(ranked);
    expect(first.size).toBe(IMAGE_MAX_ROWS);
    expect(imageRows(ranked, first).map(r => r.model)).toEqual(['m11', 'm10', 'm9', 'm8', 'm7', 'm6', 'm5', 'm4']);
    // Picked out of order, shown in rank order.
    expect(imageRows(ranked, new Set([rowKey(ranked[5]!), rowKey(ranked[0]!), rowKey(ranked[11]!)])).map(r => r.model)).toEqual(['m11', 'm6', 'm0']);
    expect(imageRows(ranked, new Set(ranked.map(rowKey)))).toHaveLength(IMAGE_MAX_ROWS);
    // The same model name under two agents is two models.
    const both = [row('k', 2, null, 'codex'), row('k', 1, null, 'claude-code')];
    expect(imageRows(both, new Set([rowKey(both[1]!)])).map(r => r.agent)).toEqual(['claude-code']);
  });

  it('wraps at spaces and between CJK characters', () => {
    expect(wrapText('What 1% of weekly quota buys', 12, len)).toEqual(['What 1% of', 'weekly quota', 'buys']);
    expect(wrapText('每 1% 周额度换到多少', 6, len)).toEqual(['每 1% 周', '额度换到多少']);
    // Closing punctuation never starts a line: it goes down with the character before it.
    expect(wrapText('只算本机，数字偏低。', 4, len)).toEqual(['只算本', '机，数字', '偏低。']);
    // Hangul breaks at spaces only.
    expect(wrapText('캐시 읽기 제외', 6, len)).toEqual(['캐시 읽기', '제외']);
  });

  it('ends a cut line in an ellipsis', () => {
    expect(wrapText('one two three four', 8, len, 2)).toEqual(['one two', 'three…']);
    expect(wrapText('gemini-3.5-pro-preview', 10, len)).toEqual(['gemini-3.…']);
    expect(ellipsize('short', 10, len)).toBe('short');
    expect(ellipsize('short', 10, len, true)).toBe('short…');
    expect(wrapText('', 10, len)).toEqual([]);
  });
});
