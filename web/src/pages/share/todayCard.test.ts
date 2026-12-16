import { describe, expect, it } from 'vitest';
import type { RateLimitRow, TableRow, Today } from '../../lib/api-types';
import { LANGS } from '../../lib/format';
import { makeT } from '../../lib/i18n';
import { colsOf, fitCols, layoutGrid } from './paper';
import { qrModules, SITE_URLS } from './qr';
import { receiptLines } from './receipt';
import { CARD_MAX_ROWS, defaultCardPick, todayCard } from './todayCard';
import { typewriterLines } from './typewriter';

const M = 1e6;
const row = (name: string, tokens: number, cost: number, unpriced = 0): TableRow => ({
  key: name,
  name,
  cost_usd: cost,
  unpriced_requests: unpriced,
  advisor_cost_usd: 0,
  unrecorded_cost_usd: 0,
  tokens: { input: 0, output: 0, cache_read: tokens, cache_write: 0 },
  requests: 1,
  api_errors: null,
  tool_failures: 0,
  turns: 1,
  turn_p50_ms: null,
  request_p50_ms: null,
  ttft_p50_ms: null,
});

function today(models: TableRow[]): Today {
  const sum = models.reduce((a, m) => a + m.tokens.cache_read, 0);
  return {
    day_start: new Date(2026, 11, 16).getTime(),
    now: new Date(2026, 11, 16, 0, 30).getTime(),
    totals: { ...row('', sum, models.reduce((a, m) => a + m.cost_usd, 0)) },
    baseline_cost_usd: null,
    baseline_tokens: null,
    by_model: models,
    rate_limits: [],
  };
}

const three = today([row('gpt-6.3-astra', 12.4 * M, 4.21), row('claude-opus-5-5', 30.3 * M, 17.62), row('claude-fable-5-2', 10.9 * M, 2.66)]);
const many = today([
  row('claude-opus-5-5', 30.3 * M, 17.62),
  row('gpt-6.3-astra', 12.4 * M, 4.21),
  row('claude-fable-5-2', 6.9 * M, 2.66),
  row('gemini-3.5-pro-preview-2026-11-with-a-long-suffix', 2.1 * M, 1.1),
  row('kimi-k3', 1.2 * M, 0, 4),
  row('claude-haiku-5-5', 0.4 * M, 0.1),
  row('gpt-6.1-mini', 0.3 * M, 0.05),
  row('unknown', 0, 0),
]);

describe("today's share card", () => {
  it('lists the models as the tray panel does, in the total unit', () => {
    const c = todayCard(three, defaultCardPick(three), makeT('zh'), 'zh');
    expect(c).toMatchObject({ day: '2026-12-16', time: '00:30', tokens: '53.6M', cost: '$24.49' });
    expect(c.rows.map(r => [r.name, r.tokens, r.cost])).toEqual([
      ['claude-opus-5-5', '30.3M', '$17.62'],
      ['gpt-6.3-astra', '12.4M', '$4.21'],
      ['claude-fable-5-2', '10.9M', '$2.66'],
    ]);
    expect(c.rows.reduce((a, r) => a + r.share, 0)).toBeCloseTo(1);
    expect(c.text.typed).toEqual(['今天截至 00:30，', '我用了 53.6M token，', '花了 $24.49。']);
    expect(c.text.panelWhen).toBe('2026年12月16日，截至 00:30');
  });

  it('lists the models picked, at most CARD_MAX_ROWS, with their own total', () => {
    const t = makeT('en');
    // Ticked on opening: the first six by tokens; a model without tokens is not offered.
    const first = defaultCardPick(many);
    expect(first.size).toBe(CARD_MAX_ROWS);
    expect(first.has('gpt-6.1-mini') || first.has('unknown')).toBe(false);
    const c = todayCard(many, first, t, 'en');
    expect(c.rows.map(r => r.name)).toEqual(['claude-opus-5-5', 'gpt-6.3-astra', 'claude-fable-5-2', 'gemini-3.5-pro-preview-2026-11-with-a-long-suffix', 'kimi-k3', 'claude-haiku-5-5']);
    expect(c.rows[4]!.cost).toBe('–');
    expect(c).toMatchObject({ tokens: '53.3M', cost: '$25.69' });
    // Two of them: their total, their shares.
    const two = todayCard(many, new Set(['gpt-6.3-astra', 'claude-opus-5-5']), t, 'en');
    expect(two).toMatchObject({ tokens: '42.7M', cost: '$21.83' });
    expect(two.rows.map(r => [r.name, r.tokens])).toEqual([['claude-opus-5-5', '30.3M'], ['gpt-6.3-astra', '12.4M']]);
    expect(two.rows.reduce((a, r) => a + r.share, 0)).toBeCloseTo(1);
    // Every model picked: today's own totals.
    const all = todayCard(three, new Set(three.by_model.map(m => m.key)), t, 'en');
    expect(all).toMatchObject({ tokens: '53.6M', cost: '$24.49' });
  });

  it('lists the limits in the panel order, with their state at the time read', () => {
    const now = three.now, h = 3600e3;
    const lim = (agent: RateLimitRow['agent'], name: RateLimitRow['name'], used: number, win: number, inH: number): RateLimitRow =>
      ({ agent, name, ts: now, used_percent: used, window_minutes: win, resets_at: now + inH * h, plan_type: '' });
    const d = { ...three, rate_limits: [lim('claude-code', 'seven_day', 83.4, 10080, 62), lim('agy', 'gemini-5h', 40, 300, -1), lim('claude-code', 'five_hour', 96, 300, 0.9), lim('codex', 'secondary', 38, 10080, 114)] };
    const c = todayCard(d, defaultCardPick(d), makeT('zh'), 'zh');
    expect(c.limits.map(g => [g.name, g.rows.map(r => [r.win, r.used, r.level, r.left])])).toEqual([
      ['Codex', [['7d', '38%', '', '4d 18h']]],
      ['Claude Code', [['5h', '96%', 'critical', '54m'], ['7d', '83%', 'warn', '2d 14h']]],
      // Past its reset the old reading is not shown.
      ['Gemini', [['5h', '已重置', '', '']]],
    ]);
    expect(c.limits[2]!.rows[0]).toMatchObject({ reset: true, pct: 0 });
    // The agents left out are left out; with all of them, the panel has no limits.
    expect(todayCard(d, defaultCardPick(d), makeT('zh'), 'zh', new Set(['codex', 'agy'])).limits.map(g => g.agent)).toEqual(['claude-code']);
    expect(todayCard(d, defaultCardPick(d), makeT('zh'), 'zh', new Set(['codex', 'agy', 'claude-code'])).limits).toEqual([]);
    expect(todayCard(three, defaultCardPick(three), makeT('zh'), 'zh').limits).toEqual([]);
  });

  // Every line of both paper styles fits its columns in every language, including the longest names.
  it.each(LANGS)('fits the receipt and the typed page in %s', lang => {
    for (const d of [three, many]) {
      const c = todayCard(d, defaultCardPick(d), makeT(lang), lang);
      for (const [lines, n] of [[receiptLines(c), 30], [typewriterLines(c), 28]] as const) {
        for (const l of lines) {
          const scale = l.scale ?? 1;
          const width = Math.max(colsOf(l.center ?? '') * scale, (l.indent ?? 0) + colsOf(l.left ?? '') * scale + (l.right != null ? colsOf(l.right) * scale + 1 : 0));
          expect(width, JSON.stringify(l)).toBeLessThanOrEqual(n);
        }
      }
    }
  });

  it('keeps the typed page to its rows', () => {
    const rows = (d: Today) => layoutGrid(typewriterLines(todayCard(d, defaultCardPick(d), makeT('zh'), 'zh')), 28).rows;
    expect(rows(three)).toBe(15);
    expect(rows(many)).toBeLessThanOrEqual(16);
  });
});

describe('grid', () => {
  it('counts CJK characters as two columns', () => {
    expect(colsOf('token')).toBe(5);
    expect(colsOf('今日 TOKEN')).toBe(10);
    expect(colsOf('오늘의')).toBe(6);
    expect(fitCols('claude-opus-5-5', 8)).toBe('claude-…');
    expect(fitCols('今日用量', 7)).toBe('今日用…');
    expect(fitCols('ok', 8)).toBe('ok');
  });

  it('places text left, right and centered, scaled lines wider and taller', () => {
    const g = layoutGrid([{ center: 'ab', scale: 2, height: 2.5 }, { left: '金', right: 'x', indent: 1 }, { qr: true, height: 4 }], 10);
    expect(g.glyphs.map(q => [q.ch, q.col, q.w, q.row, q.wide])).toEqual([
      ['a', 3, 2, 0, false],
      ['b', 5, 2, 0, false],
      ['金', 1, 2, 2.5, true],
      ['x', 9, 1, 2.5, false],
    ]);
    expect(g.qr).toEqual({ row: 3.5, height: 4 });
    expect(g.rows).toBe(7.5);
  });
});

describe('QR codes', () => {
  // A finder pattern: a dark ring, a light ring and a 3 × 3 dark center.
  const finder = (m: boolean[][], x: number, y: number) =>
    Array.from({ length: 7 }, (_, j) => Array.from({ length: 7 }, (_, i) => m[y + j]![x + i]).join('')).join('|') ===
    Array.from({ length: 7 }, (_, j) => Array.from({ length: 7 }, (_, i) => {
      const d = Math.max(Math.abs(i - 3), Math.abs(j - 3));
      return String(d !== 2);
    }).join('')).join('|');

  it.each(LANGS)('has a well-formed code for %s', lang => {
    const m = qrModules(lang);
    const n = m.length;
    expect([25, 29]).toContain(n);
    expect(m.every(r => r.length === n)).toBe(true);
    expect(finder(m, 0, 0) && finder(m, n - 7, 0) && finder(m, 0, n - 7)).toBe(true);
    // The timing patterns alternate between the finders.
    for (let i = 8; i < n - 8; i++) {
      expect(m[6]![i]).toBe(i % 2 === 0);
      expect(m[i]![6]).toBe(i % 2 === 0);
    }
    // Byte mode holds the URL at version 2 up to 26 bytes; longer ones take version 3.
    expect(n).toBe(SITE_URLS[lang].length <= 26 ? 25 : 29);
  });
});
