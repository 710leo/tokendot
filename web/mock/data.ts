// Deterministic sample data in the exact API contract shapes, ported from
// the mockup's seeded generator. Data is anchored to the current local day,
// so the newest day is always today; the same day gives the same numbers.
import type {
  Agent,
  AgentOverview,
  ErrorGroup,
  ErrorGroups,
  ErrorSpan,
  ErrorSpans,
  EventRow,
  Origin,
  RateLimitRow,
  ReconcileRow,
  ReportedRow,
  RequestKind,
  Series,
  SeriesItem,
  SessionDetail,
  SessionPage,
  SessionRow,
  Span,
  SpanText,
  SpanRow,
  SpanStats,
  Status,
  TableRow,
  Today,
  Tokens,
  ToolKind,
  ToolSummary,
  Totals,
  TurnRow,
  TurnTexts,
} from '../src/lib/api-types';
import { hash } from './hash';
import { requestTiming, spanTtft } from './timing';
import { failedTool, loopOn, toolDef } from './tools';
import { addDays, startOfDay, startOfWeek } from './tz';

export { hash };

export const DAYS = 180;

/** Failed tool calls per model request at most; a row draws its share at random. */
const TOOL_FAILURES_PER_REQUEST = 0.09;

function rng(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

interface ModelDef {
  id: string;
  agent: Agent;
  w: number;
  /** $/M tokens: input, output, cache read, cache write (one-hour writes, as Claude Code makes them). null = no price. */
  p: [number, number, number, number] | null;
  /** Cache read tokens per request. With the cache misses it is the request's input side. */
  cr: number;
  /** Output tokens per request. */
  out: number;
  durS: number;
  ttftS?: number;
  since: number;
  org: [number, number, number];
  /** Reasoning effort weights: xhigh, high, medium, low, none recorded. */
  effort: [number, number, number, number, number];
}

// Sized so the cost splits by token class roughly as observed on real data:
// Claude Code about 41% cache read, 35% cache write, 24% output, under 1% input;
// Codex about 55% cache read, 25% input, 20% output. Input per request has a
// median near 180K tokens.
const MODELS: ModelDef[] = [
  { id: 'claude-opus-5-5', agent: 'claude-code', w: 1.0, p: [5, 25, 0.5, 10], cr: 240_000, out: 2600, durS: 46, since: 999, org: [0.6, 0.15, 0.25], effort: [0.5, 0.25, 0.12, 0.05, 0.08] },
  { id: 'claude-fable-5-2', agent: 'claude-code', w: 0.42, p: [8, 40, 0.8, 16], cr: 230_000, out: 2400, durS: 58, since: 38, org: [0.85, 0.15, 0], effort: [0.4, 0.35, 0.15, 0, 0.1] },
  { id: 'claude-haiku-5-5', agent: 'claude-code', w: 0.38, p: [1, 5, 0.1, 2], cr: 130_000, out: 900, durS: 9, since: 999, org: [0.05, 0.15, 0.8], effort: [0, 0, 0.1, 0.3, 0.6] },
  { id: 'gpt-6.1-sol', agent: 'codex', w: 0.4, p: [2, 12, 0.2, 0], cr: 230_000, out: 1300, durS: 34, ttftS: 5.2, since: 999, org: [0.5, 0.5, 0], effort: [0.3, 0.35, 0.25, 0.1, 0] },
  // Two small models so today's list in the tray panel has more than five entries.
  { id: 'claude-sonnet-5', agent: 'claude-code', w: 0.06, p: [3, 15, 0.3, 6], cr: 180_000, out: 1500, durS: 31, since: 999, org: [0.7, 0.3, 0], effort: [0, 0.4, 0.4, 0, 0.2] },
  { id: 'gpt-6.1-mini', agent: 'codex', w: 0.08, p: [0.4, 1.6, 0.04, 0], cr: 140_000, out: 700, durS: 18, ttftS: 2.4, since: 999, org: [0.4, 0.6, 0], effort: [0, 0, 0.5, 0.4, 0.1] },
  // No price in the table: exercises unpriced_requests.
  { id: 'gpt-6.2-preview', agent: 'codex', w: 0.05, p: null, cr: 180_000, out: 900, durS: 29, ttftS: 4.1, since: 12, org: [1, 0, 0], effort: [0, 0.6, 0, 0, 0.4] },
];
const EFFORTS = ['xhigh', 'high', 'medium', 'low', ''];
const ORIGINS: Origin[] = ['human', 'automation', 'subagent'];
/** Eleven projects plus "no project", so grouping by project folds into "other". */
export const PROJECTS: { id: number; name: string; root: string; w: number }[] = [
  ['api-server', 0.24], ['web-console', 0.17], ['infra', 0.12], ['docs-site', 0.09], ['billing', 0.08], ['mobile-app', 0.07],
  ['data-pipeline', 0.06], ['auth-service', 0.05], ['design-system', 0.04], ['cli-tools', 0.03], ['notebooks', 0.02],
].map(([name, w], i) => ({ id: i + 1, name: name as string, root: '/Users/dev/src/' + name, w: w as number }));
const NO_PROJECT = { id: 0, name: '', root: '', w: 0.03 };
const ALL_PROJECTS = [...PROJECTS, NO_PROJECT];

export interface Row {
  ts: number;
  agent: Agent;
  model: string;
  origin: Origin;
  project: number;
  kind: RequestKind;
  requests: number;
  unpriced: number;
  apiErrors: number;
  toolFailures: number;
  tokens: Tokens;
  /** What each token class cost; they add up to `cost`. */
  costs: Tokens;
  cost: number;
  turns: number;
  turnMs: number;
  ttftMs: number | null;
  /** Reasoning effort of the row's requests; "" when none is recorded. */
  effort: string;
  /** Days before today. */
  ago: number;
  /** A failure loop among the row's failed calls: the same call of one tool failing again and again. */
  loop?: { tool: string; failures: number };
}

/** The cost of each token class. Pricing is linear per class, so they add up to the request's cost. */
function classCosts(m: ModelDef | undefined, t: Tokens): Tokens {
  if (!m?.p) return { input: 0, output: 0, cache_read: 0, cache_write: 0 };
  return { input: (t.input * m.p[0]) / 1e6, output: (t.output * m.p[1]) / 1e6, cache_read: (t.cache_read * m.p[2]) / 1e6, cache_write: (t.cache_write * m.p[3]) / 1e6 };
}

function sumCosts(c: Tokens): number {
  return c.input + c.output + c.cache_read + c.cache_write;
}

/** $/M tokens a model charges for a cache read; 0 without a price. */
export function cacheReadPrice(model: string): number {
  return MODELS.find(m => m.id === model)?.p?.[2] ?? 0;
}

/**
 * The share of a Claude Code day's input side that misses the cache and is
 * written to it: 1.5% to 6%, so the hit rate moves between 94% and 98.5%, with
 * a dip on some weekdays where many sessions were rebuilt. Drawn from the day
 * number, not from the random sequence, which would shift everything after it.
 */
function cacheWriteShare(ago: number): number {
  if (ago % 11 === 4) return 0.12;
  return 0.015 + 0.045 * ((hash('cw' + ago) % 1000) / 1000);
}

function effortOf(m: ModelDef, seed: number): string {
  let x = (seed % 1000) / 1000;
  for (let i = 0; i < EFFORTS.length; i++) if ((x -= m.effort[i]!) < 0) return EFFORTS[i]!;
  return '';
}

function generateRows(now: number, tz: string): Row[] {
  const R = rng(20261119);
  const rows: Row[] = [];
  const today = startOfDay(now, tz);
  for (let d = 0; d < DAYS; d++) {
    const ago = DAYS - 1 - d;
    const dayStart = addDays(today, -ago, tz);
    const dow = new Date(dayStart + 12 * 3600_000).getDay();
    let base = 640 * (0.92 + (0.12 * d) / DAYS) * (dow === 0 || dow === 6 ? 0.3 : 1) * (0.7 + 0.6 * R());
    if (ago === 0) base *= 0.55;
    const ps = ALL_PROJECTS.map(p => p.w * (0.5 + R()));
    const psum = ps.reduce((a, b) => a + b, 0);
    // Today only has data up to now.
    const span = ago === 0 ? Math.max(60_000, now - dayStart) : 86_400_000;
    const at = () => (ago === 0 ? dayStart + Math.floor(R() * (span - 1000)) : dayStart + Math.floor((8 + R() * 13) * 3600_000));
    const first = rows.length;
    MODELS.forEach((m, mi) => {
      if (ago > m.since) return;
      let reqM = base * m.w * (0.7 + 0.6 * R());
      if (mi === 0 && ago <= 38) reqM *= 0.66;
      let crDay = 0;
      m.org.forEach((os, oi) => {
        if (!os) return;
        ALL_PROJECTS.forEach((proj, pi) => {
          const req = Math.round((reqM * os * ps[pi]!) / psum);
          if (!req) return;
          // Codex sends what missed the cache as plain input; Claude Code writes it to the cache.
          const codex = m.agent === 'codex';
          const tokens: Tokens = {
            input: Math.round(req * (codex ? m.cr * 0.045 : 50) * (0.75 + 0.5 * R())),
            output: Math.round(req * m.out * (0.7 + 0.6 * R())),
            cache_read: Math.round(req * m.cr * (0.7 + 0.6 * R())),
            cache_write: 0,
          };
          if (!codex) tokens.cache_write = Math.round(tokens.cache_read * cacheWriteShare(ago));
          crDay += tokens.cache_read;
          let err = 0;
          for (let k = 0; k < 3; k++) if (R() < req * 0.0011) err++;
          if (mi === 0 && ago === 9 && oi === 0 && pi < 2) err += 7;
          const tf = Math.round(req * TOOL_FAILURES_PER_REQUEST * R());
          const turns = Math.max(1, Math.round(req / (5 + 3 * R())));
          const costs = classCosts(m, tokens);
          const ts = at();
          rows.push({
            ts,
            agent: m.agent,
            model: m.id,
            origin: ORIGINS[oi]!,
            project: proj.id,
            kind: 'message',
            requests: req,
            unpriced: m.p ? 0 : req,
            apiErrors: m.agent === 'claude-code' ? err : 0,
            toolFailures: tf,
            tokens,
            costs,
            cost: sumCosts(costs),
            effort: effortOf(m, hash(`${ts}:${m.id}:${oi}:${proj.id}`)),
            turns,
            turnMs: Math.round(m.durS * 1000 * (0.85 + 0.3 * R()) * [1, 1.14, 0.9, 1.06][pi % 4]!),
            ttftMs: m.ttftS ? Math.round(m.ttftS * 1000 * (0.85 + 0.3 * R())) : null,
            ago,
          });
        });
      });
      if (m.agent !== 'claude-code' || !crDay) return;
      // Advisor calls: whole conversations sent to opus, uncached.
      if (mi === 0) {
        const calls = Math.round((base / 640) * 3 * R());
        if (calls > 0) {
          const tk: Tokens = { input: Math.round(calls * 190_000 * (0.8 + 0.4 * R())), output: Math.round(calls * 9500 * (0.8 + 0.4 * R())), cache_read: 0, cache_write: 0 };
          rows.push(derived(at(), m, 'advisor', 1 + Math.floor(R() * 3), tk, calls));
        }
      }
      // Reconciliation gap: what the agent reported beyond the parsed requests.
      const gap: Tokens = { input: Math.round(crDay * 0.0008), output: Math.round(crDay * 0.0006), cache_read: Math.round(crDay * 0.1), cache_write: Math.round(crDay * 0.004) };
      rows.push(derived(at(), m, 'unrecorded', 1 + Math.floor(R() * 4), gap, 0));
    });
    // API errors that arrive before a model is known: zero tokens, zero cost, model "unknown".
    rows.push({ ...derived(at(), MODELS[0]!, 'message', 1, { input: 0, output: 0, cache_read: 0, cache_write: 0 }, 0), model: 'unknown', apiErrors: 1 + Math.floor(R() * 2) });
    // One failed tool call at a fixed time, so every day, early today included, has one to open.
    // It draws nothing from R, which would shift all the data generated after it.
    const fixed = ago === 0 ? dayStart + Math.floor(span / 2) : dayStart + 14 * 3600_000;
    rows.push({ ...derived(fixed, MODELS[0]!, 'message', 2, { input: 0, output: 0, cache_read: 0, cache_write: 0 }, 0), toolFailures: 1 });
    const day = rows.slice(first);
    for (const r of day) r.ago = ago;
    // A failure loop lands in the agent's busiest row of the day; its failures come on top of the row's own.
    const loop = loopOn(ago);
    const host = loop && day.filter(r => r.agent === loop.agent && r.kind === 'message' && r.requests > 0).sort((a, b) => b.requests - a.requests)[0];
    if (loop && host) {
      host.loop = { tool: loop.tool, failures: loop.failures };
      host.toolFailures += loop.failures;
    }
  }
  return rows;
}

function derived(ts: number, m: ModelDef, kind: RequestKind, project: number, tokens: Tokens, requests: number): Row {
  const costs = classCosts(m, tokens);
  return {
    ts, agent: m.agent, model: m.id, origin: 'human', project, kind, requests, unpriced: 0,
    apiErrors: 0, toolFailures: 0, tokens, costs, cost: sumCosts(costs), turns: 0, turnMs: 0, ttftMs: null, effort: '', ago: 0,
  };
}

// ------------------------------------------------------------------ sessions

const TASKS = [
  '修复分页接口返回越界', '给告警规则加批量导入', '排查构建缓存失效', 'Upgrade dependencies and rerun regression tests',
  '写数据迁移脚本', 'Add unit tests for the order module', '重构配置加载逻辑', 'Investigate steady memory growth',
  '给列表页加筛选条件', 'Tidy up the API docs', '调研消息队列替换方案', 'Fix time zone conversion bug',
  '拆分过长的处理函数', 'Add progress feedback to export', '排查偶发的 502',
];

interface SessionSeed extends SessionRow {
  seed: number;
}

function generateSessions(now: number, tz: string): SessionSeed[] {
  const r = rng(7);
  const out: SessionSeed[] = [];
  const today = startOfDay(now, tz);
  for (let ago = DAYS - 1; ago >= 0; ago--) {
    const dayStart = addDays(today, -ago, tz);
    const dow = new Date(dayStart + 12 * 3600_000).getDay();
    const count = dow === 0 || dow === 6 ? Math.floor(r() * 3) : 4 + Math.floor(r() * 6);
    for (let i = 0; i < count; i++) {
      const mi = [0, 0, 0, 1, 1, 3, 3, 2][Math.floor(r() * 8)]!;
      const m = ago > MODELS[mi]!.since ? MODELS[0]! : MODELS[mi]!;
      let started = dayStart + Math.floor((9 + r() * 11) * 3600_000);
      if (ago === 0) started = dayStart + Math.floor(r() * Math.max(60_000, now - dayStart - 60_000));
      const turns = 3 + Math.floor(r() * 60);
      const tokens = Math.round(turns * (0.4 + r() * 1.6) * 1e6 * (m.agent === 'codex' ? 0.4 : 1));
      const activeMs = Math.round(turns * (0.8 + r() * 2.5) * 60_000 * 0.35);
      const proj = ALL_PROJECTS[Math.floor(r() * 9)]!;
      const seed = Math.floor(r() * 1e9);
      const compactions = r() < 0.18 ? 1 + Math.floor(r() * 3) : 0;
      const errors = r() < 0.25 ? 1 + Math.floor(r() * 6) : 0;
      const interrupts = r() < 0.2 ? 1 + Math.floor(r() * 3) : 0;
      const origin: Origin = r() < 0.8 ? 'human' : 'automation';
      out.push({
        id: (m.agent === 'codex' ? 'cx-' : 'cc-') + seed.toString(16).padStart(8, '0'),
        agent: m.agent,
        // Automated `codex exec` runs never get a title; a few interactive sessions lack one too.
        title: ((t: string) => ((m.agent === 'codex' && origin === 'automation') || seed % 17 === 0 ? '' : t))(TASKS[Math.floor(r() * TASKS.length)]!),
        project_id: proj.id,
        project: proj.name,
        model: m.id,
        origin,
        started_at: started,
        last_at: Math.min(now, started + activeMs + Math.floor(r() * 3600_000)),
        turn_count: turns,
        tokens,
        cost_usd: (tokens / 1e6) * (m.agent === 'codex' ? 0.3 : m.id.includes('fable') ? 1.1 : 0.75),
        active_ms: activeMs,
        subagents: m.agent === 'claude-code' && r() < 0.3 ? 1 + Math.floor(r() * 4) : 0,
        errors,
        // Only Claude Code records API errors; a third of the errors are those.
        error_turns: m.agent === 'claude-code' ? Math.min(turns, Math.ceil(errors / 3)) : 0,
        interrupts,
        compactions,
        seed,
      });
    }
  }
  return out.sort((a, b) => b.started_at - a.started_at || (a.id < b.id ? 1 : -1));
}

const FOLLOW_UPS = ['继续', '测试失败了，看一下报错', '把改动的地方再精简一下', 'Run the tests again', '这个方案可以，开始改吧', 'Why did the second case fail?', '提交前再检查一遍边界条件'];
const LONG_PROMPT = Array.from({ length: 9 }, (_, i) => `第 ${i + 1} 条：这里是一段很长的需求说明，用来展示长消息默认折叠、点开后看到全文的效果。`).join('\n');
const REPLIES = [
  '请求被限流，这一轮没有完成。',
  '改好了。测试全部通过，改动在 internal/store/query.go 和对应的测试里。',
  'I found the cause: the cursor was compared as a string. Fixed it and added a test for the tie.',
  '已经按方案拆成三个函数，行为不变，原有测试都通过。',
  'The migration ran on a copy of the database first; it took 4 seconds and the row counts match.',
];
const TOOL_INPUTS: Record<string, string> = {
  Read: JSON.stringify({ file_path: '/Users/dev/src/api-server/internal/store/query.go' }, null, 2),
  Grep: JSON.stringify({ pattern: 'func .*Cursor', path: 'internal' }, null, 2),
  Glob: JSON.stringify({ pattern: '**/*_test.go' }, null, 2),
  Edit: JSON.stringify({ file_path: 'internal/store/query.go', old_string: 'a.ID > b.ID', new_string: 'cmp.Compare(a.ID, b.ID) > 0' }, null, 2),
  Bash: JSON.stringify({ command: 'go test ./internal/store/', timeout: 120000 }, null, 2),
  exec: JSON.stringify({ command: ['bash', '-lc', 'go test ./...'] }, null, 2),
  apply_patch: '*** Begin Patch\n*** Update File: internal/store/query.go\n@@\n-\treturn a.ID > b.ID\n+\treturn cmp.Compare(a.ID, b.ID) > 0\n*** End Patch',
  WebFetch: JSON.stringify({ url: 'https://example.com/docs', prompt: 'List the retry options' }, null, 2),
  mcp__github__create_pull_request: JSON.stringify({ owner: 'acme', repo: 'api-server', head: 'feature/retry', base: 'main' }, null, 2),
  mcp__github__get_issue: JSON.stringify({ owner: 'acme', repo: 'api-server', issue_number: 4812 }, null, 2),
};
interface Failure {
  name: string;
  kind: string;
  status?: number;
  w: number;
  text: (seq: number) => string;
}
/** API errors by type, weighted; failed tools are in tools.ts. All text is made up. */
const API_FAILURES: Failure[] = [
  { name: 'rate_limit', kind: '', status: 429, w: 0.6, text: () => "You've hit your limit · resets 3am" },
  { name: 'server_error', kind: '', status: 529, w: 0.25, text: () => 'API Error: 529 {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}' },
  { name: 'other', kind: '', status: 0, w: 0.1, text: () => 'API Error: Request timed out.' },
  { name: 'auth', kind: '', status: 401, w: 0.05, text: () => 'OAuth token has expired. Please run /login.' },
];
function pick(list: Failure[], seq: number): Failure {
  let x = (seq % 1000) / 1000;
  for (const f of list) {
    if ((x -= f.w) < 0) return f;
  }
  return list[0]!;
}
const TOOL_OUTPUTS = ['ok  \tgithub.com/acme/api-server/internal/store\t2.104s', '     1\tpackage store\n     2\t\n     3\timport (\n     4\t\t"context"', 'Done. 1 file changed, 2 insertions(+), 2 deletions(-)', 'internal/store/query.go:214:func (s *Store) Sessions(ctx context.Context, q SessionQuery) (SessionPage, error) {'];

/** Which turns had an API error: the session's count, spread without drawing from its random sequence. */
function errorTurn(s: SessionSeed, i: number): boolean {
  for (let k = 0; k < s.error_turns; k++) if ((k * 7 + 2) % s.turn_count === i) return true;
  return false;
}


/** Tool span groups: calls per model request, median duration, share that fail, and the tools behind the kind. */
const SPAN_TOOLS: { kind: ToolKind; per: number; p50: number; fail: number; names: string[] }[] = [
  { kind: 'exec', per: 0.62, p50: 420, fail: 0.06, names: ['Bash', 'exec'] },
  { kind: 'read', per: 0.38, p50: 34, fail: 0.01, names: ['Read'] },
  { kind: 'edit', per: 0.21, p50: 41, fail: 0.02, names: ['Edit', 'apply_patch'] },
  { kind: 'search', per: 0.17, p50: 95, fail: 0.01, names: ['Grep', 'Glob'] },
  { kind: 'web', per: 0.03, p50: 6200, fail: 0.05, names: ['WebFetch', 'web_search'] },
  { kind: 'agent', per: 0.02, p50: 48_000, fail: 0.02, names: ['Task'] },
  { kind: 'mcp', per: 0.04, p50: 880, fail: 0.04, names: ['mcp__github__get_issue'] },
];

interface SpanGroup {
  key: string;
  type: 'llm' | 'tool';
  kind: ToolKind | '';
  name: string;
  count: number;
  p50: number;
  fail: number;
}

function spanGroups(by: string, byModel: Map<string, number>, requests: number): SpanGroup[] {
  const out: SpanGroup[] = [];
  if (by === 'name') {
    for (const [m, n] of byModel) out.push({ key: 'llm:' + m, type: 'llm', kind: '', name: m, count: n, p50: 5000 + (hash(m) % 9000), fail: 0.004 });
  } else {
    out.push({ key: 'llm', type: 'llm', kind: '', name: '', count: requests, p50: 9800, fail: 0.004 });
  }
  for (const d of SPAN_TOOLS) {
    const count = Math.round(requests * d.per);
    if (by !== 'name') {
      out.push({ key: 'tool:' + d.kind, type: 'tool', kind: d.kind, name: '', count, p50: d.p50, fail: d.fail });
      continue;
    }
    // The first tool of a kind takes most of its calls.
    d.names.forEach((name, i) => {
      const share = d.names.length === 1 ? 1 : i === 0 ? 0.7 : 0.3 / (d.names.length - 1);
      out.push({ key: 'tool:' + name, type: 'tool', kind: d.kind, name, count: Math.round(count * share), p50: Math.round(d.p50 * (1 + 0.3 * i)), fail: d.fail });
    });
  }
  return out;
}

function spanNumbers(count: number, p50: number, fail: number, timedShare: number): Omit<SpanRow, 'key' | 'type' | 'kind' | 'name'> {
  const timed = Math.round(count * timedShare);
  const none = { ttft_timed: 0, ttft_p50_ms: null, gen_timed: 0, gen_tps: null };
  if (!timed) return { count, timed: 0, failures: Math.round(count * fail), p50_ms: null, p90_ms: null, p99_ms: null, max_ms: null, total_ms: 0, ...none };
  return {
    count, timed, failures: Math.round(count * fail),
    p50_ms: p50, p90_ms: Math.round(p50 * 2.7), p99_ms: Math.round(p50 * 7), max_ms: Math.round(p50 * 15), total_ms: Math.round(timed * p50 * 1.6),
    ...none,
  };
}

const TOOLS: [string, ToolSummary['kind']][] = [
  ['Read', 'read'], ['Grep', 'search'], ['Glob', 'search'], ['Edit', 'edit'], ['Bash', 'exec'], ['WebFetch', 'web'], ['Task', 'agent'], ['mcp__github__get_issue', 'mcp'],
];
const CODEX_TOOLS: [string, ToolSummary['kind']][] = [['exec', 'exec'], ['apply_patch', 'edit'], ['web_search', 'web']];

function detail(s: SessionSeed, now: number): SessionDetail {
  const r = rng(s.seed);
  const turns: TurnRow[] = [];
  const events: EventRow[] = [];
  let ctx = 18_000 + Math.floor(r() * 12_000);
  let t = s.started_at;
  const compactAt = new Set<number>();
  for (let i = 0; i < s.compactions; i++) compactAt.add(Math.floor(((i + 1) * s.turn_count) / (s.compactions + 1)));
  const interruptAt = new Set<number>();
  for (let i = 0; i < s.interrupts; i++) interruptAt.add(Math.floor(r() * s.turn_count));
  const weights: number[] = [];
  const secondary = s.agent === 'claude-code' && s.model !== 'claude-haiku-5-5' ? 'claude-haiku-5-5' : s.model;
  for (let i = 0; i < s.turn_count; i++) {
    if (compactAt.has(i)) {
      events.push({ ts: t, kind: 'compaction', data: JSON.stringify({ trigger: 'auto', pre_tokens: ctx }) });
      ctx = 24_000 + Math.floor(r() * 10_000);
    }
    ctx += Math.floor(1500 + r() * 9000);
    const dur = Math.round((s.active_ms / s.turn_count) * (0.4 + r() * 1.2));
    const interrupted = interruptAt.has(i);
    if (interrupted) events.push({ ts: t + dur, kind: 'interrupt', data: '{}' });
    const open = i === s.turn_count - 1 && now - s.last_at < 120_000;
    const requests = 1 + Math.floor(r() * 9);
    const calls = Math.floor(r() * 8);
    weights.push(ctx * requests);
    turns.push({
      id: `${s.id}:t${i + 1}`,
      session_id: s.id,
      started_at: t,
      duration_ms: open ? null : dur,
      ttft_ms: s.agent === 'codex' ? Math.round(3000 + r() * 4000) : null,
      model: r() < 0.12 ? secondary : s.model,
      origin: s.origin,
      ended: open ? 'open' : interrupted ? 'interrupted' : 'completed',
      requests,
      tokens: { input: 0, output: 0, cache_read: 0, cache_write: 0 },
      cost_usd: 0,
      context_tokens: ctx,
      api_errors: errorTurn(s, i) ? 1 : 0,
      tool_calls: calls,
      tool_failures: calls && r() < 0.15 ? 1 : 0,
    });
    t += dur + Math.floor(r() * 120_000);
  }
  if (r() < 0.25 && s.agent === 'claude-code') events.push({ ts: s.started_at + 30_000, kind: 'mode_change', data: JSON.stringify({ mode: 'acceptEdits' }) });
  events.sort((a, b) => a.ts - b.ts);
  // Spread the session totals over turns by how large each turn's prompts were.
  const wsum = weights.reduce((a, b) => a + b, 0) || 1;
  const byModel = new Map<string, TableRow>();
  turns.forEach((tr, i) => {
    const share = weights[i]! / wsum;
    const tok = s.tokens * share;
    tr.tokens = { input: Math.round(tok * 0.002), output: Math.round(tok * 0.012), cache_read: Math.round(tok * 0.92), cache_write: Math.round(tok * 0.066) };
    tr.cost_usd = s.cost_usd * share;
    const row = byModel.get(tr.model) ?? { key: tr.model, name: tr.model, ...emptyTotals() };
    row.cost_usd += tr.cost_usd;
    row.requests += tr.requests;
    row.turns += 1;
    row.tool_failures += tr.tool_failures;
    for (const k of ['input', 'output', 'cache_read', 'cache_write'] as const) row.tokens[k] += tr.tokens[k];
    byModel.set(tr.model, row);
  });
  const models = [...byModel.values()].sort((a, b) => b.cost_usd - a.cost_usd);
  for (const m of models) {
    m.api_errors = s.agent === 'codex' ? null : 0;
    const durs = turns.filter(x => x.model === m.key && x.duration_ms != null).map(x => x.duration_ms!).sort((a, b) => a - b);
    m.turn_p50_ms = durs.length ? durs[Math.floor(durs.length / 2)]! : null;
    m.request_p50_ms = m.turn_p50_ms == null ? null : Math.round(m.turn_p50_ms * REQUEST_SHARE);
    m.ttft_p50_ms = s.agent === 'codex' ? 4200 : null;
  }
  const toolDefs = s.agent === 'codex' ? CODEX_TOOLS : TOOLS;
  const totalCalls = turns.reduce((a, x) => a + x.tool_calls, 0);
  const totalFail = turns.reduce((a, x) => a + x.tool_failures, 0);
  const tools: ToolSummary[] = [];
  let left = totalCalls, leftFail = totalFail;
  toolDefs.forEach(([name, kind], i) => {
    const calls = i === toolDefs.length - 1 ? left : Math.floor(left * (0.35 + r() * 0.25));
    if (calls <= 0) return;
    const failures = Math.min(calls, i === toolDefs.length - 1 ? leftFail : Math.floor(leftFail * r()));
    left -= calls;
    leftFail -= failures;
    tools.push({ name, kind, calls, failures, unknown: r() < 0.2 ? 1 : 0 });
  });
  tools.sort((a, b) => b.calls - a.calls);
  const ageDays = (now - s.started_at) / 86_400_000;
  const reported: ReportedRow[] =
    s.agent === 'claude-code' && r() < 0.8
      ? models.map(m => ({
          model: m.key,
          tokens: { input: Math.round(m.tokens.input * 1.08), output: Math.round(m.tokens.output * 1.01), cache_read: Math.round(m.tokens.cache_read * 1.11), cache_write: Math.round(m.tokens.cache_write * 1.02) },
          cost_usd: m.cost_usd * 1.09,
        }))
      : [];
  const proj = ALL_PROJECTS.find(p => p.id === s.project_id)!;
  const { seed: _seed, ...row } = s;
  void _seed;
  return {
    ...row,
    cwd: proj.root || '/private/tmp/scratch',
    client: s.agent === 'codex' ? 'codex_cli_rs' : 'cli',
    cli_version: s.agent === 'codex' ? '0.170.0' : '2.1.311',
    file_path: s.agent === 'codex' ? `~/.codex/sessions/${s.id}.jsonl` : `~/.claude/projects/${proj.name || 'tmp'}/${s.id}.jsonl`,
    // Claude Code deletes old transcripts after 30 days by default.
    raw_available: !(s.agent === 'claude-code' && ageDays > 30),
    models,
    turns,
    tools,
    events,
    reported,
  };
}

// ------------------------------------------------------------- aggregation

export interface Query {
  from: number;
  to: number;
  agent?: string;
  origin?: string;
  model?: string;
  project_id?: number;
}

export function emptyTotals(): Totals {
  return {
    cost_usd: 0, unpriced_requests: 0, advisor_cost_usd: 0, unrecorded_cost_usd: 0,
    tokens: { input: 0, output: 0, cache_read: 0, cache_write: 0 }, requests: 0,
    api_errors: null, tool_failures: 0, turns: 0, turn_p50_ms: null, request_p50_ms: null, ttft_p50_ms: null,
  };
}

/** A model request's median as a share of its turn's: a turn holds several requests and tool calls. */
export const REQUEST_SHARE = 0.22;

function inScope(r: { ts: number; agent: string; origin: string; model: string; project: number }, q: Query): boolean {
  return r.ts >= q.from && r.ts < q.to && (!q.agent || r.agent === q.agent) && (!q.origin || r.origin === q.origin) && (!q.model || r.model === q.model) && (q.project_id == null || r.project === q.project_id);
}

/** The bucket that holds ts: the last one starting at or before it. */
export function bucketIndex(buckets: number[], ts: number): number {
  let lo = 0, hi = buckets.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (buckets[mid]! <= ts) lo = mid;
    else hi = mid - 1;
  }
  return lo;
}

export function totals(rows: Row[]): Totals {
  const t = emptyTotals();
  let turnW = 0, ttftW = 0, ttftN = 0, cc = false;
  for (const r of rows) {
    t.cost_usd += r.cost;
    t.unpriced_requests += r.unpriced;
    if (r.kind === 'advisor') t.advisor_cost_usd += r.cost;
    if (r.kind === 'unrecorded') t.unrecorded_cost_usd += r.cost;
    t.tokens.input += r.tokens.input;
    t.tokens.output += r.tokens.output;
    t.tokens.cache_read += r.tokens.cache_read;
    t.tokens.cache_write += r.tokens.cache_write;
    if (r.kind !== 'unrecorded') t.requests += r.requests;
    if (r.agent === 'claude-code') {
      cc = true;
      t.api_errors = (t.api_errors ?? 0) + r.apiErrors;
    }
    t.tool_failures += r.toolFailures;
    t.turns += r.turns;
    turnW += r.turnMs * r.turns;
    if (r.ttftMs != null) {
      ttftW += r.ttftMs * r.requests;
      ttftN += r.requests;
    }
  }
  if (!cc) t.api_errors = null;
  t.turn_p50_ms = t.turns ? Math.round(turnW / t.turns) : null;
  t.request_p50_ms = t.turn_p50_ms == null ? null : Math.round(t.turn_p50_ms * REQUEST_SHARE);
  t.ttft_p50_ms = ttftN ? Math.round(ttftW / ttftN) : null;
  return t;
}

function tokensSum(t: Tokens): number {
  return t.input + t.output + t.cache_read + t.cache_write;
}

export const AGENT_NAMES: Record<Agent, string> = { 'claude-code': 'Claude Code', codex: 'Codex', agy: 'Antigravity', 'kimi-code': 'Kimi Code', opencode: 'OpenCode', dsh: 'DeepSeek Harness' };

type GroupFn = (r: Row) => [string, string];
export const GROUP_FNS: Record<string, GroupFn> = {
  model: r => [r.model, r.model],
  agent: r => [r.agent, AGENT_NAMES[r.agent]],
  project: r => {
    const p = ALL_PROJECTS.find(x => x.id === r.project)!;
    return [String(p.id), p.name];
  },
  origin: r => [r.origin, r.origin],
  kind: r => [r.kind, r.kind],
  effort: r => [r.effort, r.effort],
};

/** The four token classes, in the order the token_type group lists them before sorting. */
export const TOKEN_CLASSES: (keyof Tokens)[] = ['input', 'output', 'cache_read', 'cache_write'];
/** Measures each detail-only group supports. */
export const GROUP_MEASURES: Record<string, string[]> = { token_type: ['cost', 'tokens'], effort: ['cost', 'tokens', 'requests'] };

const UNITS: Record<string, Series['unit']> = {
  cost: 'usd', tokens: 'tokens', requests: 'count', errors: 'count', api_errors: 'count', tool_failures: 'count', turn_p50: 'ms', ttft_p50: 'ms',
};
export const MEASURES = Object.keys(UNITS);

/** Buckets of a fixed length; day and week buckets follow the calendar instead. */
const SLOT_MS: Record<string, number> = { '5m': 300_000, '15m': 900_000, hour: 3600_000 };
export const BUCKETS = ['5m', '15m', 'hour', 'day', 'week'];

export function bucketStarts(from: number, to: number, bucket: string, tz: string): number[] {
  const out: number[] = [];
  const step = SLOT_MS[bucket];
  if (step) {
    for (let t = Math.floor(from / step) * step; t < to; t += step) out.push(t);
    return out;
  }
  let t = bucket === 'week' ? startOfWeek(from, tz) : startOfDay(from, tz);
  while (t < to) {
    out.push(t);
    t = addDays(t, bucket === 'week' ? 7 : 1, tz);
  }
  return out;
}

function additive(rows: Row[], measure: string, tokenType: string): number {
  let v = 0;
  for (const r of rows) {
    switch (measure) {
      case 'cost': v += r.cost; break;
      case 'tokens': v += tokenType ? r.tokens[tokenType as keyof Tokens] : r.tokens.input + r.tokens.output + r.tokens.cache_read + r.tokens.cache_write; break;
      case 'requests': v += r.kind === 'unrecorded' ? 0 : r.requests; break;
      case 'errors': v += r.apiErrors + r.toolFailures; break;
      case 'api_errors': v += r.apiErrors; break;
      case 'tool_failures': v += r.toolFailures; break;
    }
  }
  return v;
}

function median(rows: Row[], measure: string): number | null {
  const t = totals(rows);
  return measure === 'turn_p50' ? t.turn_p50_ms : t.ttft_p50_ms;
}

// ------------------------------------------------------------------- store

export class MockStore {
  private day = '';
  private allRows: Row[] = [];
  private allSessions: SessionSeed[] = [];
  /** Sessions by agent and days before today, "codex:3". */
  private byDay = new Map<string, SessionSeed[]>();
  /**
   * Nothing before this timestamp exists, as when the agent has deleted older
   * session files. Set per request (handlers run synchronously); 0 = no floor.
   */
  floor = 0;

  private get rows(): Row[] {
    return this.floor ? this.allRows.filter(r => r.ts >= this.floor) : this.allRows;
  }

  private get sessions(): SessionSeed[] {
    return this.floor ? this.allSessions.filter(x => x.started_at >= this.floor) : this.allSessions;
  }
  private tz = '';

  /** Regenerates when the local day rolls over, so "today" stays today. */
  private ensure(now: number, tz: string): void {
    const key = new Date(startOfDay(now, tz)).toISOString();
    if (key === this.day && tz === this.tz) return;
    this.day = key;
    this.tz = tz;
    this.allRows = generateRows(now, tz);
    this.allSessions = generateSessions(now, tz);
    this.byDay.clear();
    const today = startOfDay(now, tz);
    for (const s of this.allSessions) {
      const k = `${s.agent}:${Math.round((today - startOfDay(s.started_at, tz)) / 86_400_000)}`;
      this.byDay.set(k, [...(this.byDay.get(k) ?? []), s]);
    }
  }

  private scoped(q: Query, tz: string): Row[] {
    this.ensure(Date.now(), tz);
    return this.rows.filter(r => inScope(r, q));
  }

  summary(q: Query, tz: string) {
    const len = q.to - q.from;
    return { from: q.from, to: q.to, current: totals(this.scoped(q, tz)), previous: totals(this.scoped({ ...q, from: q.from - len, to: q.from }, tz)) };
  }

  series(q: Query, measure: string, group: string, bucket: string, tokenType: string, tz: string): Series {
    if (group === 'token_type') return this.tokenTypeSeries(q, measure, bucket, tz);
    const rows = this.scoped(q, tz);
    const buckets = bucketStarts(q.from, q.to, bucket, tz);
    const isMedian = measure === 'turn_p50' || measure === 'ttft_p50';
    const groups = new Map<string, { key: string; name: string; rows: Row[] }>();
    for (const r of rows) {
      if (isMedian && r.kind !== 'message') continue;
      const [key, name] = GROUP_FNS[group]!(r);
      let g = groups.get(key);
      if (!g) groups.set(key, (g = { key, name, rows: [] }));
      g.rows.push(r);
    }
    const rank = (g: { rows: Row[] }) => (isMedian ? g.rows.reduce((a, r) => a + r.turns, 0) : additive(g.rows, measure, tokenType));
    let list = [...groups.values()].sort((a, b) => rank(b) - rank(a));
    let other: string[] | undefined;
    if (list.length > 8) {
      const tail = list.slice(8);
      other = tail.map(g => g.name);
      list = [...list.slice(0, 8), { key: 'other', name: 'other', rows: tail.flatMap(g => g.rows) }];
    }
    const series: SeriesItem[] = list.map(g => {
      const per: Row[][] = buckets.map(() => []);
      for (const r of g.rows) {
        let i = buckets.length - 1;
        while (i > 0 && buckets[i]! > r.ts) i--;
        per[i]!.push(r);
      }
      return { key: g.key, name: g.name, values: per.map(b => (isMedian ? (b.length ? median(b, measure) : null) : additive(b, measure, tokenType))) };
    });
    return other ? { buckets, unit: UNITS[measure]!, series, other } : { buckets, unit: UNITS[measure]!, series };
  }

  /** Cost or tokens by token class: each row's classes, so they add up to the row's cost. */
  private tokenTypeSeries(q: Query, measure: string, bucket: string, tz: string): Series {
    const rows = this.scoped(q, tz);
    const buckets = bucketStarts(q.from, q.to, bucket, tz);
    const per = new Map(TOKEN_CLASSES.map(k => [k, buckets.map(() => 0)]));
    for (const r of rows) {
      const i = bucketIndex(buckets, r.ts);
      for (const k of TOKEN_CLASSES) per.get(k)![i]! += measure === 'cost' ? r.costs[k] : r.tokens[k];
    }
    const sum = (v: number[]) => v.reduce((a, x) => a + x, 0);
    const series = TOKEN_CLASSES.map(k => ({ key: k, name: k, values: per.get(k)! }))
      .filter(x => sum(x.values) > 0)
      .sort((a, b) => sum(b.values) - sum(a.values));
    return { buckets, unit: measure === 'cost' ? 'usd' : 'tokens', series };
  }

  /** Latency by span group, derived from the request counts in scope. */
  spans(q: Query, by: string, tz: string): SpanStats {
    const rows = this.scoped(q, tz);
    const t = totals(rows);
    const turn: SpanRow = { key: 'turn', type: 'turn', kind: '', name: '', ...spanNumbers(t.turns, t.turn_p50_ms ?? 0, 0, 1) };
    if (!t.requests) return { turn, spans: [] };
    const byModel = new Map<string, number>();
    for (const r of rows) if (r.kind === 'message') byModel.set(r.model, (byModel.get(r.model) ?? 0) + r.requests);
    const out: SpanRow[] = [];
    for (const d of spanGroups(by, byModel, t.requests)) {
      const row: SpanRow = { key: d.key, type: d.type, kind: d.kind, name: d.name, ...spanNumbers(d.count, d.p50, d.fail, 0.97) };
      // Time to first token and generation speed from the same slices as the context bands, so the two agree.
      if (d.type === 'llm') Object.assign(row, requestTiming(rows.filter(r => r.kind === 'message' && r.requests > 0 && (!d.name || r.model === d.name))));
      out.push(row);
    }
    return { turn, spans: out.filter(r => r.count > 0).sort((a, b) => b.total_ms - a.total_ms) };
  }

  /** One latency statistic over time for the eight groups with the most total time. */
  spanSeries(q: Query, by: string, stat: string, bucket: string, tz: string): Series {
    const rows = this.scoped(q, tz);
    const buckets = bucketStarts(q.from, q.to, bucket, tz);
    const busy = buckets.map(() => false);
    for (const r of rows) {
      let i = buckets.length - 1;
      while (i > 0 && buckets[i]! > r.ts) i--;
      busy[i] = true;
    }
    const all = this.spans(q, by, tz).spans.filter(r => r.timed > 0);
    const mult = stat === 'p90' ? 2.7 : stat === 'p99' ? 7 : 1;
    const series: SeriesItem[] = all.slice(0, 8).map(row => ({
      key: row.key,
      name: row.name,
      values: buckets.map((b, i) => (busy[i] ? Math.round(row.p50_ms! * mult * (0.75 + 0.5 * rng(hash(row.key) ^ (b / 1000))())) : null)),
    }));
    const other = all.slice(8).map(r => r.key);
    return other.length ? { buckets, unit: 'ms', series, other } : { buckets, unit: 'ms', series };
  }

  /** The spans of one turn: its requests in order, each followed by a share of its tool calls. */
  turnSpans(turnId: string, tz: string): Span[] {
    this.ensure(Date.now(), tz);
    const s = this.sessions.find(x => turnId.startsWith(x.id + ':t'));
    const turn = s && detail(s, Date.now()).turns.find(x => x.id === turnId);
    if (!s || !turn) return [];
    const r = rng(hash(turnId));
    const tools = s.agent === 'codex' ? CODEX_TOOLS : TOOLS;
    const out: Span[] = [];
    const total = turn.duration_ms ?? 60_000;
    const slice = total / Math.max(1, turn.requests);
    let left = turn.tool_calls, failures = turn.tool_failures;
    for (let i = 0; i < turn.requests; i++) {
      const start = turn.started_at + i * slice;
      const dur = Math.round(slice * (0.45 + 0.3 * r()));
      const input = Math.round(turn.context_tokens * (0.6 + 0.4 * r()));
      // In a turn with an API error, the first request is the one that failed.
      const apiError = turn.api_errors > 0 && i === 0;
      const id = `${turnId}:r${i + 1}`;
      // Drawn from the span's ID, not from r, so the tools and failures after it stay as they were.
      const ttft = spanTtft(turn.model, input, id, apiError ? null : dur);
      out.push({
        id, type: 'llm', kind: '', name: turn.model, started_at: Math.round(start), duration_ms: apiError ? null : dur, ok: !apiError,
        ...(apiError ? { error_type: 'rate_limit' } : {}),
        tokens: { input: Math.round(input * 0.02), output: Math.round(200 + 900 * r()), cache_read: Math.round(input * 0.92), cache_write: Math.round(input * 0.06) },
        cost_usd: turn.cost_usd / Math.max(1, turn.requests),
        ...(ttft != null ? { ttft_ms: ttft } : {}),
      });
      const calls = i === turn.requests - 1 ? left : Math.min(left, Math.floor(r() * 3));
      left -= calls;
      let at = start + dur + 20;
      for (let k = 0; k < calls; k++) {
        const [name, kind] = tools[Math.floor(r() * tools.length)]!;
        const d = Math.round(((slice - dur) / Math.max(1, calls)) * (0.2 + 0.7 * r()));
        const failed = failures > 0 && r() < 0.5;
        if (failed) failures--;
        out.push({ id: `${turnId}:c${out.length}`, type: 'tool', kind, name, started_at: Math.round(at), duration_ms: d, ok: !failed, result_chars: 200 + Math.floor(r() * 4000) });
        at += d + 10;
      }
    }
    return out;
  }

  /** Conversation text of a session's turns. Old Claude Code files are gone, as in `detail`. */
  turnTexts(id: string, tz: string): TurnTexts | null {
    this.ensure(Date.now(), tz);
    const s = this.sessions.find(x => x.id === id);
    if (!s) return null;
    const d = detail(s, Date.now());
    if (!d.raw_available) return { available: false, turns: {}, redacted: 0 };
    const task = s.title || TASKS[s.seed % TASKS.length]!;
    const turns: TurnTexts['turns'] = {};
    let redacted = 0;
    d.turns.forEach((x, i) => {
      const k = (s.seed + i) % FOLLOW_UPS.length;
      let prompt = i === 0 ? task : FOLLOW_UPS[k]!;
      // One long prompt per session shows clamping; every tenth session also one cut at the limit.
      if (i === 1) prompt = LONG_PROMPT;
      // A pasted secret, masked before it reaches the page.
      if (i === 2 && s.seed % 3 === 0) {
        prompt = '用这个连接串跑一下迁移：postgres://[redacted]@db:5432/app';
        redacted++;
      }
      const reply = x.ended === 'open' ? '' : x.api_errors > 0 ? REPLIES[0]! : REPLIES[1 + ((s.seed + i) % (REPLIES.length - 1))]!;
      turns[x.id] = { prompt, reply, ...(i === 1 && s.seed % 10 === 0 ? { prompt_truncated: true } : {}) };
    });
    return { available: true, turns, redacted };
  }

  /** Text of one span: a tool call's arguments and result, or what a request wrote. */
  spanText(spanId: string, tz: string): SpanText {
    this.ensure(Date.now(), tz);
    const none: SpanText = { available: false, input: '', output: '', calls: [], redacted: 0 };
    if (spanId.startsWith('mockerr:llm:')) {
      const [, , name, seq] = spanId.split(':');
      const f = API_FAILURES.find(x => x.name === name);
      return f ? { available: true, input: '', output: f.text(Number(seq)), calls: [], redacted: 0 } : none;
    }
    if (spanId.startsWith('mockerr:tool:')) {
      const [, , agent, name, seq] = spanId.split(':');
      const d = toolDef(agent as Agent, name!);
      if (!d) return none;
      return { available: true, input: TOOL_INPUTS[name!] ?? JSON.stringify({ query: 'retry policy' }, null, 2), output: d.text(Number(seq)), calls: [], redacted: 0 };
    }
    const turnId = spanId.replace(/:[rc]\d+$/, '');
    const s = this.sessions.find(x => turnId.startsWith(x.id + ':t'));
    if (!s || !detail(s, Date.now()).raw_available) return none;
    const sp = this.turnSpans(turnId, tz).find(x => x.id === spanId);
    if (!sp) return none;
    if (sp.type === 'llm') {
      if (sp.ok === false) return { available: true, input: '', output: '', calls: [], redacted: 0 };
      const next = this.turnSpans(turnId, tz);
      const i = next.indexOf(sp);
      const calls: string[] = [];
      for (let j = i + 1; j < next.length && next[j]!.type === 'tool'; j++) calls.push(next[j]!.name);
      return { available: true, input: '', output: calls.length ? '先看一下相关的代码，再决定怎么改。' : REPLIES[1 + (hash(spanId) % (REPLIES.length - 1))]!, calls, redacted: 0 };
    }
    const r = rng(hash(spanId));
    const input = TOOL_INPUTS[sp.name] ?? JSON.stringify({ query: 'retry policy' }, null, 2);
    const long = hash(spanId) % 9 === 0;
    const output = sp.ok === false ? 'Exit code: 1\nFAIL internal/store/query_test.go:214: expected 3 rows, got 2' : long ? 'line\n'.repeat(4000) : TOOL_OUTPUTS[Math.floor(r() * TOOL_OUTPUTS.length)]!;
    return { available: true, input, output, calls: [], redacted: 0, ...(long ? { output_truncated: true } : {}) };
  }

  /** GET /errors: the rows' error counts split into groups, so they add up to the totals. */
  errorGroups(q: Query, tz: string): ErrorGroups {
    const byKey = new Map<string, ErrorGroup>();
    for (const f of this.failures(q, tz)) {
      const name = f.type === 'llm' ? f.error_type! : f.name;
      const key = `${f.type}:${name}`;
      const g = byKey.get(key) ?? { key, type: f.type, kind: f.kind, name, count: 0 };
      g.count++;
      byKey.set(key, g);
    }
    const order = (a: ErrorGroup, b: ErrorGroup) => (a.type === b.type ? b.count - a.count || (a.name < b.name ? -1 : 1) : a.type === 'llm' ? -1 : 1);
    const groups = [...byKey.values()].sort(order);
    return { total: groups.reduce((a, g) => a + g.count, 0), groups };
  }

  /** GET /errors/spans. */
  errorSpans(q: Query, key: string, limit: number, tz: string): ErrorSpans {
    const all = this.failures(q, tz).filter(f => !key || `${f.type}:${f.type === 'llm' ? f.error_type : f.name}` === key);
    return { total: all.length, spans: all.slice(0, limit), redacted: 0 };
  }

  /**
   * One failure per error the rows count, newest first. Only Claude Code
   * records API errors. A row's failed calls are its loop first, if it has
   * one, then tools picked by how often each fails. Each failure belongs to a
   * real session of the same agent on the same day, so its link opens.
   */
  failures(q: Query, tz: string): ErrorSpan[] {
    const out: ErrorSpan[] = [];
    for (const r of this.scoped(q, tz)) {
      const apiN = r.agent === 'claude-code' ? r.apiErrors : 0;
      const n = apiN + r.toolFailures;
      for (let i = 0; i < n; i++) {
        const seq = hash(`${r.ts}:${r.model}:${r.origin}:${r.project}:${r.kind}:${i}`);
        const api = i < apiN;
        const inLoop = !api && !!r.loop && i - apiN < r.loop.failures;
        const tool = api ? null : inLoop ? toolDef(r.agent, r.loop!.tool)! : failedTool(r.agent, seq);
        const what = api ? pick(API_FAILURES, seq) : null;
        const s = this.sessionFor(r, seq);
        const ok = i === 0 || seq % 23 !== 0;
        out.push({
          id: api ? `mockerr:llm:${what!.name}:${seq}` : `mockerr:tool:${r.agent}:${tool!.name}:${seq}`,
          type: api ? 'llm' : 'tool',
          kind: api ? '' : tool!.kind,
          name: api ? r.model : tool!.name,
          ...(api ? { error_type: what!.name, error_status: what!.status } : {}),
          ts: r.ts + (seq % 3000) * 1000 > q.to - 1 ? r.ts : r.ts + (seq % 3000) * 1000,
          agent: r.agent,
          session_id: s?.id ?? 'cc-mock-' + (seq % 97),
          turn_id: '',
          session_title: s ? s.title : TASKS[seq % TASKS.length]!,
          project_name: s ? s.project : (ALL_PROJECTS.find(x => x.id === r.project)?.name ?? ''),
          // Now and then the session file is gone; never for a row's first failure, so each day has some to open.
          available: ok,
          text: ok ? (api ? what!.text(seq) : tool!.text(seq)) : '',
        });
      }
    }
    return out.sort((a, b) => b.ts - a.ts || (a.id < b.id ? -1 : 1));
  }

  /**
   * A session a row's failure can belong to: the same agent on the same day,
   * the same project when there is one; on a day without such a session, the
   * nearest day before or after that has one.
   */
  private sessionFor(r: Row, seq: number): SessionSeed | undefined {
    const on = (ago: number) => this.byDay.get(`${r.agent}:${ago}`)?.filter(s => !this.floor || s.started_at >= this.floor) ?? [];
    let day = on(r.ago);
    for (let k = 1; !day.length && k <= 30; k++) day = on(r.ago + k).length ? on(r.ago + k) : on(r.ago - k);
    const same = day.filter(s => s.project_id === r.project);
    const pool = same.length ? same : day;
    return pool.length ? pool[seq % pool.length] : undefined;
  }

  table(q: Query, group: string, tz: string): TableRow[] {
    if (group === 'token_type') {
      // At most four rows, each with its cost and its own class of tokens only.
      const rows = this.scoped(q, tz);
      return TOKEN_CLASSES.map(k => {
        const row: TableRow = { key: k, name: k, ...emptyTotals() };
        for (const r of rows) {
          row.cost_usd += r.costs[k];
          row.tokens[k] += r.tokens[k];
        }
        return row;
      })
        .filter(r => r.cost_usd > 0 || tokensSum(r.tokens) > 0)
        .sort((a, b) => b.cost_usd - a.cost_usd);
    }
    const groups = new Map<string, { key: string; name: string; rows: Row[] }>();
    for (const r of this.scoped(q, tz)) {
      const [key, name] = GROUP_FNS[group]!(r);
      let g = groups.get(key);
      if (!g) groups.set(key, (g = { key, name, rows: [] }));
      g.rows.push(r);
    }
    const out = [...groups.values()].map(g => ({ key: g.key, name: g.name, ...totals(g.rows) })).sort((a, b) => b.cost_usd - a.cost_usd);
    // Efforts are a property of requests: their rows carry no tool or turn numbers.
    if (group === 'effort') for (const r of out) Object.assign(r, { tool_failures: 0, turns: 0, turn_p50_ms: null, ttft_p50_ms: null });
    return out;
  }

  /** The rows a query covers: for the statistics endpoints. */
  scopedRows(q: Query, tz: string): Row[] {
    return this.scoped(q, tz);
  }

  /** Top-level sessions started within the query's range that match its filters, newest first. */
  sessionsIn(q: Query, tz: string): SessionRow[] {
    this.ensure(Date.now(), tz);
    return this.sessions
      .filter(s => inScope({ ts: s.started_at, agent: s.agent, origin: s.origin, model: s.model, project: s.project_id }, q))
      .map(({ seed: _s, ...row }) => {
        void _s;
        return row;
      });
  }

  /** With `active`, the sessions that ran during the range (the mock has no per-session requests), not those that started in it. */
  sessionList(q: Query, limit: number, cursor: string, tz: string, active = false): SessionPage {
    this.ensure(Date.now(), tz);
    // Active sessions pass inScope's range check as of the range's start, then must overlap it.
    const all = this.sessions.filter(
      s =>
        inScope({ ts: active ? q.from : s.started_at, agent: s.agent, origin: s.origin, model: s.model, project: s.project_id }, q) &&
        (!active || (s.started_at < q.to && s.last_at >= q.from)),
    );
    const offset = cursor ? Number.parseInt(Buffer.from(cursor, 'base64url').toString(), 10) || 0 : 0;
    const items = all.slice(offset, offset + limit).map(({ seed: _s, ...row }) => {
      void _s;
      return row;
    });
    const next = offset + limit < all.length ? Buffer.from(String(offset + limit)).toString('base64url') : undefined;
    return next ? { items, next_cursor: next } : { items };
  }

  /** The zone the data was last generated for; requests without `tz` reuse it. */
  get zone(): string {
    return this.tz || 'UTC';
  }

  /** Top-level sessions started in [from, to), oldest first. */
  sessionsBetween(from: number, to: number, tz: string): SessionRow[] {
    this.ensure(Date.now(), tz);
    return this.sessions
      .filter(s => s.started_at >= from && s.started_at < to)
      .sort((a, b) => a.started_at - b.started_at)
      .map(({ seed: _s, ...row }) => {
        void _s;
        return row;
      });
  }

  session(id: string, tz: string): SessionDetail | null {
    this.ensure(Date.now(), tz);
    const s = this.sessions.find(x => x.id === id);
    return s ? detail(s, Date.now()) : null;
  }

  today(now: number, tz: string): Today {
    this.ensure(now, tz);
    const dayStart = startOfDay(now, tz);
    const todays = this.rows.filter(r => r.ts >= dayStart && r.ts < now);
    const elapsed = now - dayStart;
    const days: number[] = [];
    const dayTokens: number[] = [];
    for (let k = 1; k <= 7; k++) {
      const s = addDays(dayStart, -k, tz);
      const rs = this.rows.filter(r => r.ts >= s && r.ts < s + elapsed);
      if (!rs.length) continue;
      const t = totals(rs);
      days.push(t.cost_usd);
      dayTokens.push(t.tokens.input + t.tokens.output + t.tokens.cache_read + t.tokens.cache_write);
    }
    const mean = (xs: number[]) => (xs.length ? xs.reduce((a, b) => a + b, 0) / xs.length : null);
    const byModel = new Map<string, Row[]>();
    for (const r of todays) byModel.set(r.model, [...(byModel.get(r.model) ?? []), r]);
    return {
      day_start: dayStart,
      now,
      totals: totals(todays),
      baseline_cost_usd: mean(days),
      baseline_tokens: mean(dayTokens),
      by_model: [...byModel.entries()].map(([k, rs]) => ({ key: k, name: k, ...totals(rs) })).sort((a, b) => b.cost_usd - a.cost_usd),
      rate_limits: rateLimits(now),
    };
  }

  overview(now: number, tz: string): AgentOverview[] {
    this.ensure(now, tz);
    return (['claude-code', 'codex'] as Agent[]).map(agent => {
      const rs = this.rows.filter(r => r.agent === agent);
      const ss = this.sessions.filter(s => s.agent === agent);
      return {
        agent,
        files: agent === 'claude-code' ? 318 : 94,
        missing_files: agent === 'claude-code' ? 12 : 0,
        file_errors: agent === 'claude-code' ? 1 : 0,
        sessions: ss.length,
        requests: rs.reduce((a, r) => a + (r.kind === 'unrecorded' ? 0 : r.requests), 0),
        first_ts: rs.length ? Math.min(...rs.map(r => r.ts)) : 0,
        last_ts: rs.length ? Math.max(...rs.map(r => r.ts)) : 0,
        ...(agent === 'claude-code' ? { unknown_types: { 'queue-operation': 14, 'pr-link': 2 } } : {}),
      };
    });
  }

  reconcile(now: number, tz: string): ReconcileRow[] {
    this.ensure(now, tz);
    return MODELS.filter(m => m.agent === 'claude-code').map((m, i) => {
      const rs = this.rows.filter(r => r.model === m.id);
      const sum = (kinds: RequestKind[]): Tokens => {
        const t = { input: 0, output: 0, cache_read: 0, cache_write: 0 };
        for (const r of rs) if (kinds.includes(r.kind)) for (const k of Object.keys(t) as (keyof Tokens)[]) t[k] += r.tokens[k];
        return t;
      };
      const parsed = sum(['message', 'advisor']);
      const unrecorded = sum(['unrecorded']);
      // Output is a little over-reported on one model, as observed on real data.
      const reported: Tokens = {
        input: parsed.input + unrecorded.input,
        output: Math.round((parsed.output + unrecorded.output) * (i === 1 ? 0.992 : 1)),
        cache_read: parsed.cache_read + unrecorded.cache_read,
        cache_write: parsed.cache_write + unrecorded.cache_write,
      };
      return { model: m.id, sessions: this.sessions.filter(s => s.model === m.id).length, parsed, unrecorded, reported };
    });
  }

  /**
   * Model names as the agents write them: some carry a date or a bracket
   * suffix the price list does not, one has no price, and error rows add "unknown".
   */
  models(): string[] {
    const asWritten: Record<string, string> = { 'claude-haiku-5-5': 'claude-haiku-5-5-20261001', 'claude-sonnet-5': 'claude-sonnet-5[1m]' };
    return [...MODELS.map(m => asWritten[m.id] ?? m.id), 'unknown'];
  }
}

function rateLimits(now: number): RateLimitRow[] {
  return [
    { agent: 'codex', name: 'primary', ts: now - 300_000, used_percent: 23, window_minutes: 300, resets_at: now + (2 * 60 + 13) * 60_000, plan_type: 'pro' },
    { agent: 'codex', name: 'secondary', ts: now - 300_000, used_percent: 59, window_minutes: 10080, resets_at: now + (3 * 24 + 20) * 3600_000, plan_type: 'pro' },
    { agent: 'claude-code', name: 'five_hour', ts: now - 60_000, used_percent: 41, window_minutes: 300, resets_at: now + (3 * 60 + 5) * 60_000, plan_type: '' },
    { agent: 'claude-code', name: 'seven_day', ts: now - 60_000, used_percent: 18, window_minutes: 10080, resets_at: now + (5 * 24 + 2) * 3600_000, plan_type: '' },
  ];
}

export function status(store: MockStore, now: number, tz: string, backfill: { done: number; total: number } | null, empty: boolean): Status {
  return {
    version: '0.1.0-mock',
    db_path: '~/Library/Application Support/TokenDot/tokendot.db',
    ingest: backfill
      ? { state: 'backfill', files_total: backfill.total, files_done: backfill.done, last_sync_at: now - 1000, file_errors: 0 }
      : { state: 'idle', files_total: 412, files_done: 412, last_sync_at: now - 2 * 60_000, file_errors: 1 },
    overview: { agents: backfill || empty ? [] : store.overview(now, tz), retention_cutoff: 0 },
    claude_statusline: empty
      ? { path: '/tmp/claude-statusline-last.json', found: false, updated_at: 0, limits: 0 }
      : { path: '/tmp/claude-statusline-last.json', found: true, updated_at: now - 60_000, limits: 2 },
  };
}
