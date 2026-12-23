import { describe, expect, it } from 'vitest';
import { bucketSessions, decodeHash, DEFAULTS, encodeHash, type HashState } from './hash';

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
      { ...DEFAULTS, range: 90, unit: 'cost', group: 'project', limitView: 'cumulative', yieldMeasure: 'uncached' },
      { ...DEFAULTS, range: 'today' },
      { ...DEFAULTS, page: 'sessions', range: 'week' },
      { ...DEFAULTS, group: 'token_type' },
      { ...DEFAULTS, section: 'quality', group: 'effort', unit: 'cost' },
      { ...DEFAULTS, page: 'status' },
      { ...DEFAULTS, page: 'report', report: 'r-2026-11-13', session: 'cc-1' },
      { ...DEFAULTS, page: 'settings' },
      { ...DEFAULTS, page: 'popover' },
      { ...DEFAULTS, section: 'speed', by: 'name', stat: 'p99', range: '6h', origin: 'automation', session: 'id with spaces&=?' },
      { ...DEFAULTS, page: 'findings', session: 'claude-code:a/b', turn: 'cc:t:1', span: 'cc:tool:toolu_1' },
      { ...DEFAULTS, range: 'custom', from: '2026-10-01', to: '2026-10-31', model: 'claude-opus-5-5', project: '12', view: 'time' },
      { ...DEFAULTS, range: 'custom', from: '2026-11-20T09', to: '2026-11-20T18' },
      { ...DEFAULTS, page: 'sessions', range: 'custom', from: '2026-11-20', to: '2026-11-20', model: 'a b&c', day: '2026-11-20' },
      { ...DEFAULTS, section: 'quality', block: 'tool-health' },
      { ...DEFAULTS, page: 'sessions', range: '24h', slot: '2026-12-08T0500_60' },
      { ...DEFAULTS, page: 'findings', finding: 'tool_failure_loop' },
      { ...DEFAULTS, page: 'evals' },
      { ...DEFAULTS, page: 'evals', set: 'daily-1a2b3c', task: 'fix-it-9f', act: 'review' },
      { ...DEFAULTS, page: 'evals', tab: 'report', run: 'run-1', act: 'blind' },
      { ...DEFAULTS, page: 'evals', tab: 'history', days: 90 },
    ];
    for (const s of states) expect(decodeHash(encodeHash(s))).toEqual(s);
  });

  it('decodes the popover route', () => {
    expect(decodeHash('#/popover').page).toBe('popover');
  });

  it('falls back to defaults for unknown or malformed values', () => {
    const s = decodeHash('#/nowhere?range=12&measure=vibes&section=x&unit=usd&group=kind&agent=gemini&day=yesterday&slot=2026-12-08T0560_60&block=Tool%20Health&finding=A-1&limitView=peak&yieldMeasure=requests');
    expect(s).toEqual(DEFAULTS);
  });

  it('writes ranges of hours and the section', () => {
    expect(encodeHash({ ...DEFAULTS, range: '24h' })).toBe('#/?range=24h');
    expect(decodeHash('#/?range=1h').range).toBe('1h');
    expect(encodeHash({ ...DEFAULTS, section: 'speed', unit: 'cost' })).toBe('#/?section=speed&unit=cost');
    expect(decodeHash('#/?section=speed&by=name&stat=p90')).toMatchObject({ section: 'speed', by: 'name', stat: 'p90' });
    expect(decodeHash('#/?by=kind&stat=avg')).toMatchObject({ by: 'type', stat: 'p50' });
  });

  it('opens links saved with a measure in the section that holds it', () => {
    expect(decodeHash('#/?measure=cost')).toEqual({ ...DEFAULTS, unit: 'cost' });
    expect(decodeHash('#/?measure=tokens&ttype=output')).toEqual(DEFAULTS);
    expect(decodeHash('#/?measure=errors&group=project')).toEqual({ ...DEFAULTS, section: 'quality', group: 'project' });
    expect(decodeHash('#/?measure=latency&by=name')).toEqual({ ...DEFAULTS, section: 'speed', by: 'name' });
    expect(decodeHash('#/?measure=turn_p50').section).toBe('speed');
    expect(decodeHash('#/?measure=constructor').section).toBe('cost');
    // A section in the link wins over the old measure.
    expect(decodeHash('#/?measure=errors&section=speed').section).toBe('speed');
    // The old parameters are not written back.
    expect(encodeHash(decodeHash('#/?measure=cost'))).toBe('#/?unit=cost');
  });

  it('keeps a custom range only with valid days or hours in order', () => {
    expect(decodeHash('#/?range=custom&from=2026-11-01&to=2026-11-07')).toMatchObject({ range: 'custom', from: '2026-11-01', to: '2026-11-07' });
    expect(decodeHash('#/?range=custom&from=2026-11-01T09&to=2026-11-01T18')).toMatchObject({ range: 'custom', from: '2026-11-01T09', to: '2026-11-01T18' });
    expect(decodeHash('#/?range=custom&from=2026-11-01T09&to=2026-11-02T00')).toMatchObject({ range: 'custom', from: '2026-11-01T09', to: '2026-11-02T00' });
    for (const bad of [
      'range=custom',
      'range=custom&from=2026-11-07&to=2026-11-01',
      'range=custom&from=2026-02-30&to=2026-03-01',
      'range=custom&from=x&to=y',
      'range=custom&from=2026-11-01T18&to=2026-11-01T18',
      'range=custom&from=2026-11-01T18&to=2026-11-01T09',
      'range=custom&from=2026-11-01T09&to=2026-11-01T24',
      'range=custom&from=2026-02-30T09&to=2026-03-01T09',
    ]) {
      expect(decodeHash('#/?' + bad)).toMatchObject({ range: DEFAULTS.range, from: '', to: '' });
    }
    // Days left over from a custom range are dropped once a preset is picked.
    expect(encodeHash({ ...DEFAULTS, range: 7, from: '2026-11-01', to: '2026-11-07' })).toBe('#/?range=7');
  });

  it('accepts only project IDs the API can filter by', () => {
    expect(decodeHash('#/?project=7').project).toBe('7');
    for (const bad of ['0', '-1', '1.5', 'web', '07']) expect(decodeHash('#/?project=' + bad).project).toBe('');
  });

  it('opens a day bucket by its start day and a shorter bucket by its slot', () => {
    const at = new Date(2026, 11, 8, 5).getTime();
    expect(bucketSessions(at, 'day')).toEqual({ page: 'sessions', day: '2026-12-08', slot: '', session: '' });
    expect(bucketSessions(at, 'hour')).toEqual({ page: 'sessions', day: '', slot: '2026-12-08T0500_60', session: '' });
    expect(bucketSessions(at + 45 * 60_000, '15m').slot).toBe('2026-12-08T0545_15');
    expect(decodeHash('#/sessions?slot=2026-12-08T0545_5').slot).toBe('2026-12-08T0545_5');
  });

  it('accepts a bare query without a path', () => {
    expect(decodeHash('#range=7&section=quality')).toMatchObject({ page: 'usage', range: 7, section: 'quality' });
    expect(decodeHash('')).toEqual(DEFAULTS);
  });
});
