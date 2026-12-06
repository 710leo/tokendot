import { describe, expect, it } from 'vitest';
import type { AgentOverview, ClaudeStatusline } from '../../lib/api-types';
import { hasClaudeCode } from './limits';

function agent(name: AgentOverview['agent']): AgentOverview {
  return { agent: name, files: 1, missing_files: 0, file_errors: 0, sessions: 1, requests: 1, first_ts: 1, last_ts: 2 };
}

const missingSnapshot: ClaudeStatusline = { path: '/tmp/claude-statusline-last.json', found: false, updated_at: 0, limits: 0 };
const foundSnapshot: ClaudeStatusline = { path: '/tmp/claude-statusline-last.json', found: true, updated_at: 10, limits: 0 };

describe('hasClaudeCode', () => {
  it('returns false before status loads or when no Claude Code data exists', () => {
    expect(hasClaudeCode(null)).toBe(false);
    expect(hasClaudeCode({ overview: { agents: [], retention_cutoff: 0 }, claude_statusline: missingSnapshot })).toBe(false);
    expect(hasClaudeCode({ overview: { agents: [agent('codex'), agent('agy')], retention_cutoff: 0 }, claude_statusline: missingSnapshot })).toBe(false);
  });

  it('returns true when Claude Code appears in overview agents or has a snapshot file', () => {
    expect(hasClaudeCode({ overview: { agents: [agent('codex'), agent('claude-code')], retention_cutoff: 0 }, claude_statusline: missingSnapshot })).toBe(true);
    expect(hasClaudeCode({ overview: { agents: [], retention_cutoff: 0 }, claude_statusline: foundSnapshot })).toBe(true);
  });
});
