import { describe, expect, it } from 'vitest';
import { decodeHash, DEFAULTS, encodeHash, type HashState } from './hash';

describe('hash state', () => {
  it('leaves defaults out of the URL', () => {
    expect(encodeHash(DEFAULTS)).toBe('');
    expect(encodeHash({ ...DEFAULTS, range: 7 })).toBe('#/?range=7');
    expect(encodeHash({ ...DEFAULTS, page: 'sessions' })).toBe('#/sessions');
  });

  it('round-trips every field', () => {
    const states: HashState[] = [
      DEFAULTS,
      { ...DEFAULTS, page: 'sessions', day: '2026-11-18', session: 'cc-0a1b', agent: 'codex', origin: 'subagent' },
      { ...DEFAULTS, range: 90, measure: 'tokens', ttype: 'cache_read', group: 'project' },
      { ...DEFAULTS, page: 'status' },
      { ...DEFAULTS, page: 'report', report: 'r-2026-11-13', session: 'cc-1' },
      { ...DEFAULTS, page: 'settings' },
      { ...DEFAULTS, page: 'popover' },
      { ...DEFAULTS, measure: 'latency', by: 'name', stat: 'p99', range: '6h', origin: 'automation', session: 'id with spaces&=?' },
      { ...DEFAULTS, page: 'findings', session: 'claude-code:a/b', turn: 'cc:t:1', span: 'cc:tool:toolu_1' },
    ];
    for (const s of states) expect(decodeHash(encodeHash(s))).toEqual(s);
  });

  it('decodes the popover route', () => {
    expect(decodeHash('#/popover').page).toBe('popover');
  });

  it('falls back to defaults for unknown or malformed values', () => {
    const s = decodeHash('#/nowhere?range=12&measure=vibes&group=kind&agent=gemini&ttype=x&day=yesterday');
    expect(s).toEqual(DEFAULTS);
  });

  it('writes ranges of hours and reads the old turn median as latency', () => {
    expect(encodeHash({ ...DEFAULTS, range: '24h' })).toBe('#/?range=24h');
    expect(decodeHash('#/?range=1h').range).toBe('1h');
    expect(decodeHash('#/?measure=turn_p50').measure).toBe('latency');
    expect(decodeHash('#/?measure=latency&by=name&stat=p90')).toMatchObject({ measure: 'latency', by: 'name', stat: 'p90' });
    expect(decodeHash('#/?by=kind&stat=avg')).toMatchObject({ by: 'type', stat: 'p50' });
  });

  it('accepts a bare query without a path', () => {
    expect(decodeHash('#range=7&measure=errors')).toMatchObject({ page: 'usage', range: 7, measure: 'errors' });
    expect(decodeHash('')).toEqual(DEFAULTS);
  });
});
