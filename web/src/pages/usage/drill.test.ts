import { describe, expect, it } from 'vitest';
import { DEFAULTS } from '../../lib/hash';
import { drillPatch } from './drill';

describe('drillPatch', () => {
  it('splits a project by its models and a model by its projects', () => {
    expect(drillPatch(DEFAULTS, 'project', '3')).toEqual({ project: '3', group: 'model' });
    expect(drillPatch(DEFAULTS, 'model', 'claude-opus-5-5')).toEqual({ model: 'claude-opus-5-5', group: 'project' });
    expect(drillPatch(DEFAULTS, 'agent', 'codex')).toEqual({ agent: 'codex', group: 'model' });
    expect(drillPatch(DEFAULTS, 'origin', 'subagent')).toEqual({ origin: 'subagent', group: 'model' });
  });

  it('skips dimensions that are already filtered', () => {
    expect(drillPatch({ ...DEFAULTS, project: '3' }, 'model', 'gpt-5')).toEqual({ model: 'gpt-5', group: 'agent' });
    expect(drillPatch({ ...DEFAULTS, project: '3', agent: 'codex' }, 'model', 'gpt-5')).toEqual({ model: 'gpt-5', group: 'origin' });
    expect(drillPatch({ ...DEFAULTS, project: '3', agent: 'codex', origin: 'human' }, 'model', 'gpt-5')).toBeNull();
  });

  it('leaves out rows that cannot be a filter', () => {
    expect(drillPatch(DEFAULTS, 'project', '0')).toBeNull();
    expect(drillPatch(DEFAULTS, 'model', 'other')).toBeNull();
    expect(drillPatch(DEFAULTS, 'model', '')).toBeNull();
    expect(drillPatch(DEFAULTS, 'agent', 'gemini')).toBeNull();
    expect(drillPatch(DEFAULTS, 'token_type', 'output')).toBeNull();
    expect(drillPatch(DEFAULTS, 'effort', 'high')).toBeNull();
  });
});
