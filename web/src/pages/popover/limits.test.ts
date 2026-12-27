import { describe, expect, it } from 'vitest';
import type { AgentOverview, ClaudeStatusline, RateLimitRow } from '../../lib/api-types';
import { hasClaudeCode, toggleHiddenLimit, trayLimits } from './limits';
import { pickResetHost } from './resetReminder';

function agent(name: AgentOverview['agent']): AgentOverview {
  return { agent: name, files: 1, missing_files: 0, file_errors: 0, sessions: 1, requests: 1, first_ts: 1, last_ts: 2 };
}

const missingSnapshot: ClaudeStatusline = { path: '/tmp/claude-statusline-last.json', found: false, updated_at: 0, limits: 0 };
const foundSnapshot: ClaudeStatusline = { path: '/tmp/claude-statusline-last.json', found: true, updated_at: 10, limits: 0 };

describe('tray quota visibility', () => {
  const row = (agent: RateLimitRow['agent'], name: RateLimitRow['name'], window_minutes = 10080): RateLimitRow =>
    ({ agent, name, window_minutes, ts: 100, used_percent: 20, resets_at: 200, plan_type: '' });
  const today = { rate_limits: [row('kimi-code', 'limit_7d'), row('agy', 'gemini-weekly'), row('codex', 'secondary'), row('codex', 'primary', 300)] };
  const status = { overview: { agents: [], retention_cutoff: 0 }, claude_statusline: foundSnapshot };

  it('waits for preferences and lists only available agents, including a missing Claude reading', () => {
    expect(trayLimits(today, status, undefined)).toEqual([]);
    expect(trayLimits({ rate_limits: [] }, null, '')).toEqual([]);
    const groups = trayLimits(today, status, '');
    expect(groups.map(g => g.name)).toEqual(['Codex', 'Claude Code', 'Gemini', 'Kimi Code']);
    expect(groups[0]?.rows.map(r => r.window_minutes)).toEqual([300, 10080]);
    expect(groups[1]?.rows).toEqual([]);
  });

  it('hides rows, missing hints and reset badges together, including the entire table', () => {
    const hidden = toggleHiddenLimit('claude-code,agy', 'codex');
    const visible = trayLimits(today, status, hidden);
    expect(visible.map(g => g.name)).toEqual(['Kimi Code']);
    expect(pickResetHost(visible.find(g => g.agent === 'codex')?.rows ?? [])).toBeUndefined();
    expect(pickResetHost(visible.find(g => g.agent === 'agy')?.rows ?? [])).toBeUndefined();
    const allOff = toggleHiddenLimit(hidden, 'kimi-code');
    expect(trayLimits(today, status, allOff)).toEqual([]);
    const restored = trayLimits(today, status, toggleHiddenLimit(allOff, 'codex'));
    expect(restored.map(g => g.name)).toEqual(['Codex']);
    expect(pickResetHost(restored[0]!.rows)).toBe('secondary');
    expect(toggleHiddenLimit('codex', 'codex')).toBe('');
    expect(today.rate_limits).toHaveLength(4);
  });
});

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
