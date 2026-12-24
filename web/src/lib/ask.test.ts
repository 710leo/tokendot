import { describe, expect, it } from 'vitest';
import type { CLIStatus, Finding, FindingEvidence } from './api-types';
import { agentPrompt, findingPrompt, sessionPrompt } from './ask';
import { LANGS } from './format';
import { makeT } from './i18n';

const cli: CLIStatus = {
  command: { installed: true, system: false, on_path: true, path: '/home/example/.local/bin/tokendot' },
  skill_path: '/example/Application Support/TokenDot/skills/tokendot/SKILL.md',
  hint: '',
};

const evidence = (id: string): FindingEvidence => ({ session_id: id, title: 'secret title', project: '', ts: 0, turn: 1, value: 1, label: '' });
const finding = (state: Finding['state'], ...ids: string[]) => ({ id: 'cache_rebuild' as const, state, adopted_at: Date.UTC(2026, 11, 1, 12), evidence: ids.map(evidence) });

describe.each(LANGS)('the question for an agent in %s', lang => {
  const t = makeT(lang);

  it('names the finding, its sessions and the command that marks it', () => {
    const s = agentPrompt(findingPrompt(finding('new', 'codex:a', 'codex:a', 'claude-code:b', 'c', 'd'), 'Title', 'Basis.', t, lang), cli, t);
    for (const want of ['Title', 'cache_rebuild', 'Basis.', 'codex:a', 'claude-code:b', 'c', 'tokendot findings adopt cache_rebuild', cli.skill_path]) expect(s).toContain(want);
    expect(s.split('codex:a')).toHaveLength(2);
    expect(s).not.toContain('secret title');
    expect(s).not.toMatch(/\{\w+\}/);
  });

  it('does not ask to adopt what is adopted, and asks nothing about what is settled', () => {
    const s = agentPrompt(findingPrompt(finding('not_improved'), 'Title', 'Basis.', t, lang), cli, t);
    expect(s).not.toContain('findings adopt');
    expect(s).not.toMatch(/\{\w+\}/);
    expect(s.split('\n')).toHaveLength(4);
    for (const state of ['ignored', 'improved'] as const) expect(findingPrompt(finding(state, 'a'), 'Title', 'Basis.', t, lang)).toBe('');
  });

  it('names the session', () => {
    const s = agentPrompt(sessionPrompt({ id: 'codex:x', title: '' }, 'Untitled', t), cli, t);
    for (const want of ['codex:x', 'Untitled', cli.skill_path]) expect(s).toContain(want);
    expect(s).not.toMatch(/\{\w+\}/);
  });

  it('includes the Skill path and the question in every sample prompt', () => {
    for (const key of ['evals.guide.prompt1', 'evals.guide.prompt2', 'cli.othersText']) {
      const s = agentPrompt(t(key), cli, t);
      expect(s).toContain(cli.skill_path);
      expect(s).toContain(t(key));
      expect(s).not.toContain(cli.command.path);
      expect(s).not.toMatch(/\{\w+\}/);
    }
  });

  it('can use an absolute command path and fall back to the built-in guide', () => {
    const command = { ...cli.command, path: 'C:\\Windows Apps\\tokendot.cmd', on_path: false };
    for (const skill_path of [cli.skill_path, '']) {
      const s = agentPrompt('question', { ...cli, command, skill_path }, t);
      expect(s).toContain(skill_path || 'tokendot guide');
      expect(s).toContain(command.path);
      expect(s).toContain('question');
      expect(s).not.toMatch(/\{\w+\}/);
    }
  });
});
