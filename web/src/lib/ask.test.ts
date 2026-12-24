import { describe, expect, it } from 'vitest';
import type { Finding, FindingEvidence } from './api-types';
import { findingPrompt, sessionPrompt } from './ask';
import { LANGS } from './format';
import { makeT } from './i18n';

const evidence = (id: string): FindingEvidence => ({ session_id: id, title: 'secret title', project: '', ts: 0, turn: 1, value: 1, label: '' });
const finding = (state: Finding['state'], ...ids: string[]) => ({ id: 'cache_rebuild' as const, state, adopted_at: Date.UTC(2026, 11, 1, 12), evidence: ids.map(evidence) });

describe.each(LANGS)('the question for an agent in %s', lang => {
  const t = makeT(lang);

  it('names the finding, its sessions and the command that marks it', () => {
    const s = findingPrompt(finding('new', 'codex:a', 'codex:a', 'claude-code:b', 'c', 'd'), 'Title', 'Basis.', t, lang);
    for (const want of ['Title', 'cache_rebuild', 'Basis.', 'codex:a', 'claude-code:b', 'c', 'tokendot findings adopt cache_rebuild', 'tokendot guide']) expect(s).toContain(want);
    expect(s.split('codex:a')).toHaveLength(2);
    expect(s).not.toContain('secret title');
    expect(s).not.toMatch(/\{\w+\}/);
  });

  it('does not ask to adopt what is adopted, and asks nothing about what is settled', () => {
    const s = findingPrompt(finding('not_improved'), 'Title', 'Basis.', t, lang);
    expect(s).not.toContain('findings adopt');
    expect(s).not.toMatch(/\{\w+\}/);
    expect(s.split('\n')).toHaveLength(4);
    for (const state of ['ignored', 'improved'] as const) expect(findingPrompt(finding(state, 'a'), 'Title', 'Basis.', t, lang)).toBe('');
  });

  it('names the session', () => {
    const s = sessionPrompt({ id: 'codex:x', title: '' }, 'Untitled', t);
    for (const want of ['codex:x', 'Untitled', 'tokendot guide']) expect(s).toContain(want);
    expect(s).not.toMatch(/\{\w+\}/);
  });
});
