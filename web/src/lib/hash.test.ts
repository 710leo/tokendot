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
      { ...DEFAULTS, measure: 'turn_p50', group: 'origin', origin: 'automation', session: 'id with spaces&=?' },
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

  it('accepts a bare query without a path', () => {
    expect(decodeHash('#range=7&measure=errors')).toMatchObject({ page: 'usage', range: 7, measure: 'errors' });
    expect(decodeHash('')).toEqual(DEFAULTS);
  });
});
