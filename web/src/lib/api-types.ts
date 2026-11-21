// Mirror of internal/store/contract.go and internal/ingest/contract.go.
// Contract file: keep it in step with the Go types, field for field.
// Timestamps are UTC unix milliseconds. Costs are US dollars.

export type Agent = 'claude-code' | 'codex';
export type Origin = 'human' | 'automation' | 'subagent' | 'tokendot';
export type RequestKind = 'message' | 'advisor' | 'unrecorded';

export type Measure =
  | 'cost' | 'tokens' | 'requests' | 'errors' | 'api_errors' | 'tool_failures' | 'turn_p50' | 'ttft_p50';
export type Group = 'model' | 'agent' | 'project' | 'origin' | 'kind';
export type Bucket = '5m' | '15m' | 'hour' | 'day' | 'week';
export type TokenType = '' | 'input' | 'output' | 'cache_read' | 'cache_write';

/** Query parameters shared by the usage and session endpoints. All optional. */
export interface Filter {
  from?: number; // inclusive
  to?: number; // exclusive
  agent?: Agent | '';
  origin?: Origin | '';
  model?: string;
  project_id?: number;
}

export interface Tokens {
  input: number;
  output: number;
  cache_read: number;
  cache_write: number;
}

export interface Totals {
  cost_usd: number;
  /** Successful requests whose model has no price. Their cost is not in cost_usd. */
  unpriced_requests: number;
  /** Parts of cost_usd. */
  advisor_cost_usd: number;
  unrecorded_cost_usd: number;
  tokens: Tokens;
  requests: number;
  /** null when no agent in scope records API errors. */
  api_errors: number | null;
  tool_failures: number;
  turns: number;
  /** null when there are no finished turns. */
  turn_p50_ms: number | null;
  /** Median duration of a model request; null when none has a known duration. */
  request_p50_ms: number | null;
  /** null when no agent in scope reports time to first token. */
  ttft_p50_ms: number | null;
}

export interface Summary {
  from: number;
  to: number;
  current: Totals;
  previous: Totals;
}

export interface SeriesItem {
  /** Stable identifier of the group. Colors follow it. "other" is the folded tail. */
  key: string;
  name: string;
  /** One value per bucket. Additive measures use 0 for an empty bucket, medians use null. */
  values: (number | null)[];
}

export interface Series {
  /** Start of each bucket. Covers the whole requested range. */
  buckets: number[];
  unit: 'usd' | 'tokens' | 'count' | 'ms';
  /** Ordered by total, largest first. At most 8 groups plus "other". */
  series: SeriesItem[];
  /** Names folded into "other", if any. */
  other?: string[];
}

export interface TableRow extends Totals {
  key: string;
  name: string;
}

export type ToolKind = 'read' | 'search' | 'edit' | 'exec' | 'web' | 'agent' | 'mcp' | 'other';
/** A span is one model request or one tool call; a turn is their parent. */
export type SpanType = 'llm' | 'tool' | 'turn';

/** The latency of one group of spans. */
export interface SpanRow {
  /** "llm" or "tool:<kind>" by type, "llm:<model>" or "tool:<name>" by name, "turn" for the turn row. */
  key: string;
  type: SpanType;
  /** The tool kind; "" for requests and turns. */
  kind: ToolKind | '';
  /** The model or tool name when grouped by name. */
  name: string;
  count: number;
  /** Spans with a known duration; the percentiles, the maximum and the total cover these. */
  timed: number;
  /** API errors for requests, failed calls for tools. */
  failures: number;
  /** null when timed is 0. */
  p50_ms: number | null;
  p90_ms: number | null;
  p99_ms: number | null;
  max_ms: number | null;
  total_ms: number;
}

export interface SpanStats {
  /** The finished turns in scope, for comparison. */
  turn: SpanRow;
  /** Ordered by total time, largest first. */
  spans: SpanRow[];
}

/** One model request or tool call of a turn. */
export interface Span {
  id: string;
  type: 'llm' | 'tool';
  kind: ToolKind | '';
  /** The model, or the tool name. */
  name: string;
  started_at: number;
  duration_ms: number | null;
  /** false for an API error or a failed call; null when a call's outcome is unknown. */
  ok: boolean | null;
  error_type?: string;
  /** Requests only. */
  tokens?: Tokens;
  cost_usd?: number;
  /** Tool calls only: the length of the result. */
  result_chars?: number;
}

/**
 * Conversation text, read from the agent's session file on request and never
 * stored. Secret-looking strings are masked and long texts are cut.
 */
export interface TurnTexts {
  /** false when none of the session's files could be read. */
  available: boolean;
  /** By turn ID. `reply` is the agent's last text in the turn, not all of it. */
  turns: Record<string, { prompt: string; reply: string; prompt_truncated?: boolean; reply_truncated?: boolean }>;
  redacted: number;
}

/** One kind of failure: API errors by error type, failed tool calls by tool name. */
export interface ErrorGroup {
  /** "llm:<error type>" or "tool:<tool name>". */
  key: string;
  type: 'llm' | 'tool';
  /** The tool kind; "" for requests. */
  kind: string;
  /** The error type, or the tool name. */
  name: string;
  count: number;
}

/** GET /errors: the failures behind the error count, by group. */
export interface ErrorGroups {
  /** Sum of the groups' counts: API errors + failed tool calls. */
  total: number;
  /** Requests first, then tools; each by count, largest first. */
  groups: ErrorGroup[];
}

/** One API error or failed tool call and what it said. */
export interface ErrorSpan {
  id: string;
  type: 'llm' | 'tool';
  kind: string;
  /** The model, or the tool name. */
  name: string;
  error_type?: string;
  error_status?: number;
  ts: number;
  agent: Agent;
  session_id: string;
  turn_id: string;
  /** The top-level session's title. */
  session_title: string;
  project_name: string;
  /** false when the session file is gone or no longer holds the span. */
  available: boolean;
  /** The tool's result or the API error's message, masked and cut. */
  text: string;
  truncated?: boolean;
}

/** GET /errors/spans: newest first. */
export interface ErrorSpans {
  /** Every failure the query matches; spans holds at most the limit. */
  total: number;
  spans: ErrorSpan[];
  redacted: number;
}

export interface SpanText {
  /** false when the file is gone or no longer holds the span. */
  available: boolean;
  /** A tool call's arguments; empty for a model request. */
  input: string;
  /** A tool call's result, or the text a model request wrote. */
  output: string;
  input_truncated?: boolean;
  output_truncated?: boolean;
  /** The tools a model request asked for. */
  calls: string[];
  redacted: number;
}

export interface SessionRow {
  id: string;
  agent: Agent;
  title: string;
  project_id: number;
  project: string;
  /** The model with the highest cost in the session. */
  model: string;
  origin: Origin;
  started_at: number;
  last_at: number;
  /** The session's own turns; subagent turns are not counted. */
  turn_count: number;
  /** Own turns with an API error. */
  error_turns: number;
  tokens: number;
  cost_usd: number;
  /** Sum of turn durations. */
  active_ms: number;
  subagents: number;
  errors: number;
  interrupts: number;
  compactions: number;
}

export interface SessionPage {
  items: SessionRow[];
  next_cursor?: string;
}

export interface TurnRow {
  id: string;
  /** The session or subagent run the turn belongs to. */
  session_id: string;
  started_at: number;
  duration_ms: number | null;
  ttft_ms: number | null;
  model: string;
  origin: Origin;
  ended: 'completed' | 'interrupted' | 'open';
  requests: number;
  tokens: Tokens;
  cost_usd: number;
  /** Largest single prompt in the turn: input + cache read + cache write. */
  context_tokens: number;
  tool_calls: number;
  tool_failures: number;
  /** Error responses in the turn; a turn with one is shown as failed. */
  api_errors: number;
}

export interface ToolSummary {
  name: string;
  kind: ToolKind;
  calls: number;
  failures: number;
  unknown: number;
}

export interface EventRow {
  ts: number;
  kind: 'compaction' | 'interrupt' | 'mode_change';
  /** JSON object as a string. */
  data: string;
}

export interface ReportedRow {
  model: string;
  tokens: Tokens;
  cost_usd: number;
}

export interface SessionDetail extends SessionRow {
  cwd: string;
  client: string;
  cli_version: string;
  file_path: string;
  /** false once the agent has deleted the source file. */
  raw_available: boolean;
  models: TableRow[];
  turns: TurnRow[];
  tools: ToolSummary[];
  events: EventRow[];
  reported: ReportedRow[];
}

export interface RateLimitRow {
  agent: Agent;
  /** Codex: primary | secondary. Claude Code: five_hour | seven_day. */
  name: 'primary' | 'secondary' | 'five_hour' | 'seven_day';
  ts: number;
  used_percent: number;
  window_minutes: number;
  resets_at: number;
  plan_type: string;
}

export interface Today {
  day_start: number;
  now: number;
  totals: Totals;
  /** Mean cost of the previous 7 days up to the same time of day. null when they have no data. */
  baseline_cost_usd: number | null;
  by_model: TableRow[];
  rate_limits: RateLimitRow[];
}

export interface Project {
  id: number;
  root: string;
  name: string;
  kind: 'repo' | 'dir' | 'temp';
}

export interface AgentOverview {
  agent: Agent;
  files: number;
  missing_files: number;
  file_errors: number;
  sessions: number;
  requests: number;
  first_ts: number;
  last_ts: number;
  unknown_types?: Record<string, number>;
}

export interface Overview {
  agents: AgentOverview[];
  retention_cutoff: number;
}

export interface IngestProgress {
  state: 'backfill' | 'idle';
  files_total: number;
  files_done: number;
  last_sync_at: number;
  file_errors: number;
}

/** Payload of GET /events (server-sent events named after `kind`). */
export interface IngestEvent {
  kind: 'ingest' | 'changed';
  progress: IngestProgress;
}

export interface Status {
  version: string;
  db_path: string;
  ingest: IngestProgress;
  overview: Overview;
  claude_statusline?: ClaudeStatusline;
}

/** The Claude Code status line snapshot TokenDot reads limits from. */
export interface ClaudeStatusline {
  path: string;
  found: boolean;
  /** File modification time, unix ms; 0 when not found. */
  updated_at: number;
  /** Windows the file has a value for. */
  limits: number;
  /** Why an existing file could not be used. */
  error?: string;
}

export interface ReconcileRow {
  model: string;
  sessions: number;
  parsed: Tokens;
  unrecorded: Tokens;
  reported: Tokens;
}

/** US dollars per million tokens. */
export interface Price {
  model: string;
  input: number;
  output: number;
  cache_read: number;
  cache_write_5m: number;
  cache_write_1h: number;
  /** "builtin" or "user". */
  source: 'builtin' | 'user';
}

// ---- findings (mirror of internal/detect/contract.go) ----

export type DetectorId =
  | 'cache_rebuild' | 'premium_readonly' | 'context_pressure' | 'large_command_output'
  | 'tool_failure_loop' | 'rate_limited' | 'long_sessions' | 'advisor_cost'
  | 'unverified_edits' | 'opener_without_anchor';
export type GoodId = 'verified_edits' | 'anchored_openers' | 'no_failure_loops' | 'no_cache_rebuilds';
export type FindingState = 'new' | 'adopted' | 'improved' | 'not_improved' | 'ignored';

export interface FindingMetric {
  unit: 'count' | 'percent' | 'usd';
  /** Four 7-day windows, oldest first; the last is the current one. null = nothing to measure. */
  values: (number | null)[];
}

export interface FindingImpact {
  kind: 'confirmed' | 'estimated' | 'none';
  usd: number;
  low: number;
  high: number;
}

export interface FindingEvidence {
  session_id: string;
  title: string;
  project: string;
  ts: number;
  /** 1-based turn index within the session; 0 when unknown. */
  turn: number;
  value: number;
  label: string;
}

export interface Finding {
  id: DetectorId;
  category: 'cost' | 'reliability' | 'collaboration' | 'quality';
  state: FindingState;
  hit: boolean;
  metric: FindingMetric;
  impact: FindingImpact;
  /** Numbers for the text, keyed as documented per detector. */
  params: Record<string, number>;
  /** Names for the text, for example a model name. */
  labels: Record<string, string>;
  evidence: FindingEvidence[];
  adopted_at: number;
  baseline: number | null;
  reason: string;
}

export interface GoodPattern {
  id: GoodId;
  params: Record<string, number>;
}

export interface FindingsResult {
  from: number;
  to: number;
  findings: Finding[];
  good: GoodPattern[];
}

// ---- model analysis and reports (mirror of internal/insight/contract.go) ----

export type BehaviorId =
  | 'states_goal' | 'gives_scope' | 'gives_done_criteria' | 'gives_example' | 'aligns_first'
  | 'points_missing_context' | 'questions_reasoning' | 'verifies_claims' | 'iterates'
  | 'closes_loop' | 'writes_down_rules';
export type Mark = 'done' | 'partial' | 'not' | 'na';
export type DimensionId =
  | 'prompting' | 'context' | 'tooling' | 'iteration' | 'workflow' | 'quality' | 'knowledge' | 'autonomy';
export type Verdict = 'ok' | 'one_habit' | 'weak' | 'costly';

export interface RuleMetric {
  id: string;
  unit: 'count' | 'percent' | 'ms' | 'usd';
  current: number | null;
  previous: number | null;
}

export interface SessionMark {
  session_id: string;
  title: string;
  mark: Mark;
  /** A short excerpt of the user's own words; empty for "not" and "na". */
  quote: string;
}

export interface BehaviorStat {
  id: BehaviorId;
  /** One per sampled session, in sampling order. */
  marks: SessionMark[];
  done: number;
  /** Sampled sessions minus those marked "na". */
  applicable: number;
  prev_done: number | null;
  prev_applicable: number | null;
}

export interface ReportDimension {
  id: DimensionId;
  verdict: Verdict;
  /** One sentence written by the model, in the report's language. */
  reason: string;
  metrics: RuleMetric[];
  behaviors: BehaviorStat[];
}

export interface ReportSuggestion {
  text: string;
  dimension: DimensionId;
  /** A rule metric ID or a behavior ID to recheck next period. */
  metric: string;
}

export interface RunUsage {
  calls: number;
  input_tokens: number;
  output_tokens: number;
  cost_usd: number;
}

export interface Report {
  id: string;
  from: number;
  to: number;
  created_at: number;
  language: 'zh' | 'en';
  eligible: number;
  sampled: number;
  /** Sampled sessions the model could not read. */
  failed_reviews: number;
  reviewer: string;
  highlights: string[];
  autonomy: { level: number; metrics: RuleMetric[] };
  /** Always eight, in the order of DimensionId. */
  dimensions: ReportDimension[];
  suggestions: ReportSuggestion[];
  /** first_try | minor_fixes | rework | abandoned | unclear -> sessions */
  outcomes: Record<string, number>;
  usage: RunUsage;
}

export interface ReportMeta {
  id: string;
  from: number;
  to: number;
  created_at: number;
}

export interface InsightRun {
  id: string;
  state: 'running' | 'done' | 'failed' | 'cancelled';
  step: 'sampling' | 'reviewing' | 'writing' | '';
  done: number;
  total: number;
  error: string;
  report_id: string;
}

export interface AgentCLI {
  agent: Agent;
  found: boolean;
  path: string;
  version: string;
}

export interface InsightEstimate {
  eligible: number;
  sampled: number;
  cached: number;
  calls: number;
  input_tokens: number;
}

export interface InsightStatus {
  enabled: boolean;
  clis: AgentCLI[];
  run: InsightRun | null;
  estimate: InsightEstimate;
}

export interface InsightPreview {
  session_id: string;
  title: string;
  agent: Agent;
  recipient: string;
  /** The redacted digest, verbatim: exactly what would be sent. */
  digest: string;
  redacted: number;
}

export interface ApiError {
  error: { code: string; message: string };
}
