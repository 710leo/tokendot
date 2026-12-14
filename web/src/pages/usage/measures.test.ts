import { describe, expect, it } from 'vitest';
import { makeT } from '../../lib/i18n';
import { dimName, groupName } from './measures';

const t = makeT('en');

describe('groupName', () => {
  it('names the turns that have no model', () => {
    expect(groupName('model', '', '', t)).toBe('No model');
    expect(groupName('model', 'gpt-5', 'gpt-5', t)).toBe('gpt-5');
  });

  it('keeps the names folded into "other"', () => {
    // The chart passes those names without a key.
    expect(dimName('model', '', 'gpt-5', t)).toBe('gpt-5');
    expect(dimName('project', '', 'tokendot', t)).toBe('tokendot');
  });
});
