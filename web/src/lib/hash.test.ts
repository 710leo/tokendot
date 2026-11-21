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
      { ...DEFAULTS, range: 90, unit: 'tokens', group: 'project' },
      { ...DEFAULTS, group: 'token_type' },
      { ...DEFAULTS, section: 'quality', group: 'effort', unit: 'tokens' },
      { ...DEFAULTS, page: 'status' },
      { ...DEFAULTS, page: 'report', report: 'r-2026-11-13', session: 'cc-1' },
      { ...DEFAULTS, page: 'settings' },
      { ...DEFAULTS, page: 'popover' },
      { ...DEFAULTS, section: 'speed', by: 'name', stat: 'p99', range: '6h', origin: 'automation', session: 'id with spaces&=?' },
      { ...DEFAULTS, page: 'findings', session: 'claude-code:a/b', turn: 'cc:t:1', span: 'cc:tool:toolu_1' },
      { ...DEFAULTS, range: 'custom', from: '2026-10-01', to: '2026-10-31', model: 'claude-opus-5-5', project: '12', view: 'time' },
      { ...DEFAULTS, page: 'sessions', range: 'custom', from: '2026-11-20', to: '2026-11-20', model: 'a b&c', day: '2026-11-20' },
      { ...DEFAULTS, section: 'quality', block: 'tool-health' },
      { ...DEFAULTS, page: 'findings', finding: 'tool_failure_loop' },
    ];
    for (const s of states) expect(decodeHash(encodeHash(s))).toEqual(s);
  });

  it('decodes the popover route', () => {
    expect(decodeHash('#/popover').page).toBe('popover');
  });

  it('falls back to defaults for unknown or malformed values', () => {
    const s = decodeHash('#/nowhere?range=12&measure=vibes&section=x&unit=usd&group=kind&agent=gemini&day=yesterday&block=Tool%20Health&finding=A-1');
    expect(s).toEqual(DEFAULTS);
  });

  it('writes ranges of hours and the section', () => {
    expect(encodeHash({ ...DEFAULTS, range: '24h' })).toBe('#/?range=24h');
    expect(decodeHash('#/?range=1h').range).toBe('1h');
    expect(encodeHash({ ...DEFAULTS, section: 'speed', unit: 'tokens' })).toBe('#/?section=speed&unit=tokens');
    expect(decodeHash('#/?section=speed&by=name&stat=p90')).toMatchObject({ section: 'speed', by: 'name', stat: 'p90' });
    expect(decodeHash('#/?by=kind&stat=avg')).toMatchObject({ by: 'type', stat: 'p50' });
  });

  it('opens links saved with a measure in the section that holds it', () => {
    expect(decodeHash('#/?measure=cost')).toEqual(DEFAULTS);
    expect(decodeHash('#/?measure=tokens&ttype=output')).toEqual({ ...DEFAULTS, unit: 'tokens' });
    expect(decodeHash('#/?measure=errors&group=project')).toEqual({ ...DEFAULTS, section: 'quality', group: 'project' });
    expect(decodeHash('#/?measure=latency&by=name')).toEqual({ ...DEFAULTS, section: 'speed', by: 'name' });
    expect(decodeHash('#/?measure=turn_p50').section).toBe('speed');
    expect(decodeHash('#/?measure=constructor').section).toBe('cost');
    // A section in the link wins over the old measure.
    expect(decodeHash('#/?measure=errors&section=speed').section).toBe('speed');
    // The old parameters are not written back.
    expect(encodeHash(decodeHash('#/?measure=tokens&ttype=output'))).toBe('#/?unit=tokens');
  });

  it('keeps a custom range only with valid days in order', () => {
    expect(decodeHash('#/?range=custom&from=2026-11-01&to=2026-11-07')).toMatchObject({ range: 'custom', from: '2026-11-01', to: '2026-11-07' });
    for (const bad of ['range=custom', 'range=custom&from=2026-11-07&to=2026-11-01', 'range=custom&from=2026-02-30&to=2026-03-01', 'range=custom&from=x&to=y']) {
      expect(decodeHash('#/?' + bad)).toMatchObject({ range: DEFAULTS.range, from: '', to: '' });
    }
    // Days left over from a custom range are dropped once a preset is picked.
    expect(encodeHash({ ...DEFAULTS, range: 7, from: '2026-11-01', to: '2026-11-07' })).toBe('#/?range=7');
  });

  it('accepts only project IDs the API can filter by', () => {
    expect(decodeHash('#/?project=7').project).toBe('7');
    for (const bad of ['0', '-1', '1.5', 'web', '07']) expect(decodeHash('#/?project=' + bad).project).toBe('');
  });

  it('accepts a bare query without a path', () => {
    expect(decodeHash('#range=7&section=quality')).toMatchObject({ page: 'usage', range: 7, section: 'quality' });
    expect(decodeHash('')).toEqual(DEFAULTS);
  });
});
