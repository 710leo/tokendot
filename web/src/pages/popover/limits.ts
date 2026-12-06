import type { Status } from '../../lib/api-types';

/**
 * Whether TokenDot has seen any Claude Code data on this machine: recorded
 * files/sessions in the overview or an existing status line snapshot. Used to
 * keep the "Claude Code limit — Not available" fallback hidden on machines
 * without Claude Code (ui-design.md §3.1).
 */
export function hasClaudeCode(status: Pick<Status, 'overview' | 'claude_statusline'> | null): boolean {
  if (!status) return false;
  return status.overview.agents.some(a => a.agent === 'claude-code') || !!status.claude_statusline?.found;
}
