// The tools each agent calls in the mock, per model request: how often, how
// often a call fails, how long it takes and how much it returns. The store's
// rows count requests and failed calls; everything per tool is read from them
// through these shares, so the tool table, the error groups and the section
// heads all add up to the same failures.
import type { Agent, ToolKind } from '../src/lib/api-types';

export interface ToolDef {
  name: string;
  kind: ToolKind;
  /** Calls per model request. */
  per: number;
  /** How likely a call is to fail, relative to the agent's other tools. */
  fail: number;
  /** Median duration, ms. */
  p50: number;
  /** Mean result length, characters. */
  chars: number;
  /** Share of calls whose result reaches LARGE_RESULT_CHARS. */
  large: number;
  /** What a failed call says. */
  text: (seq: number) => string;
}

const BASH_FAIL = (seq: number) =>
  seq % 4 === 0
    ? 'Exit code 128\nfatal: could not read from remote: token eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9' + 'eyJzdWIiOiJtb2NrLXVzZXIiLCJleHAiOjE3OTUxOTAwMDB9'.repeat(6) + ' rejected'
    : 'Exit code 1\n--- FAIL: TestSessions (0.02s)\n    query_test.go:214: expected 3 rows, got 2\nFAIL\tgithub.com/acme/api-server/internal/store\t0.412s';

/**
 * Shaped like real use: Bash is most of Claude Code's calls and fails about
 * 2.4% of the time; MCP tools fail about 6%; Codex runs commands through
 * `exec`, whose result is the output of every command inside it, so it is
 * often large. The tools that wait for the user's answer take minutes.
 */
export const TOOL_DEFS: Record<Agent, ToolDef[]> = {
  'claude-code': [
    { name: 'Bash', kind: 'exec', per: 0.7, fail: 0.024, p50: 1900, chars: 1800, large: 0.0015, text: BASH_FAIL },
    { name: 'Read', kind: 'read', per: 0.32, fail: 0.03, p50: 40, chars: 4200, large: 0.004, text: () => 'File does not exist. Current working directory: /Users/dev/src/api-server' },
    { name: 'Edit', kind: 'edit', per: 0.15, fail: 0.06, p50: 60, chars: 300, large: 0, text: () => '<tool_use_error>String to replace not found in file.\nString: return a.ID > b.ID</tool_use_error>' },
    { name: 'Grep', kind: 'search', per: 0.1, fail: 0.004, p50: 120, chars: 1500, large: 0.001, text: () => 'rg: regex parse error: unclosed group' },
    { name: 'Glob', kind: 'search', per: 0.05, fail: 0.002, p50: 80, chars: 600, large: 0, text: () => 'No files found' },
    { name: 'TodoWrite', kind: 'other', per: 0.04, fail: 0, p50: 20, chars: 150, large: 0, text: () => '' },
    { name: 'Task', kind: 'agent', per: 0.012, fail: 0.02, p50: 52_000, chars: 2500, large: 0, text: () => 'Agent stopped: the subagent hit its turn limit.' },
    { name: 'WebFetch', kind: 'web', per: 0.012, fail: 0.08, p50: 6200, chars: 9000, large: 0.03, text: () => 'Request failed with status code 403' },
    { name: 'WebSearch', kind: 'web', per: 0.006, fail: 0.03, p50: 4100, chars: 5200, large: 0, text: () => 'Search failed: request timed out' },
    { name: 'mcp__github__get_issue', kind: 'mcp', per: 0.016, fail: 0.06, p50: 900, chars: 3500, large: 0.01, text: () => 'MCP error -32603: Not Found: issue #4812 does not exist in acme/api-server' },
    { name: 'mcp__github__create_pull_request', kind: 'mcp', per: 0.004, fail: 0.07, p50: 1500, chars: 400, large: 0, text: () => 'MCP error -32603: Validation Failed: a pull request already exists for acme:feature/retry' },
    { name: 'mcp__linear__list_issues', kind: 'mcp', per: 0.006, fail: 0.05, p50: 1200, chars: 7000, large: 0.02, text: () => 'MCP error -32001: Request timed out' },
    { name: 'AskUserQuestion', kind: 'other', per: 0.003, fail: 0, p50: 95_000, chars: 120, large: 0, text: () => '' },
    { name: 'ExitPlanMode', kind: 'other', per: 0.002, fail: 0, p50: 140_000, chars: 200, large: 0, text: () => '' },
  ],
  agy: [],
  'kimi-code': [],
  opencode: [],
  dsh: [],
  codex: [
    { name: 'exec', kind: 'exec', per: 0.62, fail: 0.04, p50: 2600, chars: 7500, large: 0.035, text: () => 'Exit code: 2\nmake: *** [Makefile:41: test] Error 1' },
    { name: 'apply_patch', kind: 'edit', per: 0.16, fail: 0.04, p50: 90, chars: 250, large: 0, text: () => 'apply_patch verification failed: Failed to find expected lines in internal/store/query.go' },
    { name: 'web_search', kind: 'web', per: 0.02, fail: 0.03, p50: 3800, chars: 4000, large: 0, text: () => 'web_search failed: upstream returned 502' },
    { name: 'view_image', kind: 'read', per: 0.01, fail: 0.01, p50: 30, chars: 100, large: 0, text: () => 'unable to read image: no such file' },
    { name: 'request_user_input', kind: 'other', per: 0.004, fail: 0, p50: 80_000, chars: 100, large: 0, text: () => '' },
  ],
};

/** Calls of a tool whose outcome the record does not say. */
export const UNKNOWN_OUTCOME = 0.015;

/** Bash results were larger before the large-output finding was adopted, 20 days ago. */
export function largeShare(d: ToolDef, ago: number): number {
  return d.name === 'Bash' && ago >= 20 ? 0.005 : d.large;
}

/** The mean length of a large result, characters. */
export const LARGE_MEAN = 31_000;

/** Which tool a failed call of an agent was, picked by how often each tool fails, from a stable number. */
export function failedTool(agent: Agent, seq: number): ToolDef {
  const defs = TOOL_DEFS[agent];
  const total = defs.reduce((a, d) => a + d.per * d.fail, 0);
  let x = ((seq % 10_000) / 10_000) * total;
  for (const d of defs) if ((x -= d.per * d.fail) < 0) return d;
  return defs[0]!;
}

export function toolDef(agent: Agent, name: string): ToolDef | undefined {
  return TOOL_DEFS[agent].find(d => d.name === name);
}

/**
 * A failure loop on every fourth day (the same call failing 3 to 5 times in
 * one session), so each 7-day window holds one or two. The tool cycles by week.
 */
export function loopOn(ago: number): { agent: Agent; tool: string; failures: number } | null {
  if (ago % 4 !== 1) return null;
  const cycle: [Agent, string][] = [['claude-code', 'Bash'], ['claude-code', 'Edit'], ['claude-code', 'Bash'], ['codex', 'exec']];
  const [agent, tool] = cycle[Math.floor(ago / 4) % cycle.length]!;
  return { agent, tool, failures: 3 + (ago % 3) };
}
