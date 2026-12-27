import type { Agent, Status, Today } from '../../lib/api-types';
import { limitsOf } from './todayRows';

/** The tray and the share image use the same order and names, but separate visibility choices. */
export const LIMIT_AGENTS = [
  { agent: 'codex', name: 'Codex' },
  { agent: 'claude-code', name: 'Claude Code' },
  { agent: 'agy', name: 'Gemini' },
  { agent: 'kimi-code', name: 'Kimi Code' },
] as const;

export function toggleHiddenLimit(hidden: string, agent: Agent): string {
  const next = new Set(hidden.split(','));
  if (!next.delete(agent)) next.add(agent);
  return LIMIT_AGENTS.map(a => a.agent).filter(id => next.has(id)).join(',');
}

/** Apply the tray preference before picking reset reminders or showing a missing snapshot. */
export function trayLimits(today: Pick<Today, 'rate_limits'> | undefined, status: Pick<Status, 'overview' | 'claude_statusline'> | null, hidden: string | undefined) {
  if (!today || hidden === undefined) return [];
  const excluded = new Set(hidden.split(','));
  return LIMIT_AGENTS.filter(({ agent }) => !excluded.has(agent))
    .map(({ agent, name }) => ({ agent, name, rows: limitsOf(today, agent) }))
    .filter(g => g.rows.length || (g.agent === 'claude-code' && hasClaudeCode(status)));
}

/**
 * Whether TokenDot has seen any Claude Code data on this machine: recorded
 * files/sessions in the overview or an existing status line snapshot. Used to
 * keep the "Claude Code limit — Not available" fallback hidden on machines
 * without Claude Code.
 */
export function hasClaudeCode(status: Pick<Status, 'overview' | 'claude_statusline'> | null): boolean {
  if (!status) return false;
  return status.overview.agents.some(a => a.agent === 'claude-code') || !!status.claude_statusline?.found;
}
