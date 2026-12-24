// Mirror of internal/store/contract.go and internal/ingest/contract.go.
// Contract file: keep it in step with the Go types, field for field.
// Timestamps are UTC unix milliseconds. Costs are US dollars.

export type Agent = 'claude-code' | 'codex' | 'agy' | 'kimi-code' | 'opencode' | 'dsh';
export type Origin = 'human' | 'automation' | 'subagent' | 'tokendot';
export type RequestKind = 'message' | 'advisor' | 'unrecorded';

export type Measure =
  | 'cost' | 'tokens' | 'requests' | 'errors' | 'api_errors' | 'tool_failures' | 'turn_p50' | 'ttft_p50';
/**
 * `token_type` splits cost or tokens by the four token classes (keys: input, output, cache_read,
 * cache_write). `effort` splits cost, tokens or requests by reasoning effort (key "" when a
 * request has none). Both read detail rows only.
 */
export type Group = 'model' | 'agent' | 'project' | 'origin' | 'kind' | 'token_type' | 'effort';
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

// ---- statistics page ----
// A "request" is a successful model request. Its input side is input + cache read + cache
// write tokens; the input that missed the cache is input + cache write tokens. Ratios are
// percentages from 0 to 100.

/** The smallest denominator a ratio is reported for, and the fewest samples for a P90. */
export const MIN_RATE_SAMPLES = 20;

/** GET /stats/heads: the section heads for a period and the period of equal length before it. */
export interface HeadSummary {
  from: number;
  to: number;
  current: Heads;
  previous: Heads;
}

export interface Heads {
  /** Equals Totals.cost_usd for the same filter. */
  cost_usd: number;
  /** The four token classes summed, as the tokens measure counts them. */
  tokens: number;
  /** Finished turns that started in the period, without subagent turns; with an origin filter, that origin's turns. */
  turns: number;
  /** cost_usd / turns; null when turns is 0. */
  cost_per_turn_usd: number | null;
  /** Finished turns somebody waited for: origin human, or the filtered origin. */
  waited_turns: number;
  /** How many of them have a known duration. */
  turn_timed: number;
  /** null when turn_timed is 0. */
  turn_p50_ms: number | null;
  /** null when turn_timed is below MIN_RATE_SAMPLES. */
  turn_p90_ms: number | null;
  /** The part of waited_turns that was interrupted. */
  interrupted_turns: number;
  /** null when waited_turns is below MIN_RATE_SAMPLES. */
  interrupt_rate: number | null;
  /** Tool calls with a known outcome. */
  tool_calls: number;
  tool_failures: number;
  /** null when tool_calls is below MIN_RATE_SAMPLES. */
  tool_failure_rate: number | null;
}

/**
 * Why input missed the prompt cache: a session growing as usual, a session's first request,
 * or a rebuild (at least half of the input side and 20,000 tokens missed) 60 minutes or more,
 * 5 to 60 minutes, or less than 5 minutes after the previous request.
 */
export type MissCause = 'append' | 'start' | 'rebuild_idle_long' | 'rebuild_idle_short' | 'rebuild_other';
/** The order of CacheStats.miss. */
export const MISS_CAUSES: readonly MissCause[] = ['append', 'start', 'rebuild_idle_long', 'rebuild_idle_short', 'rebuild_other'];

/** GET /stats/cache. */
export interface CacheStats {
  /** Start of each bucket. */
  buckets: number[];
  /** Cache read tokens over the input side, per bucket; null with fewer than MIN_RATE_SAMPLES requests. */
  hit_rate: (number | null)[];
  /** What the input that missed the cache cost, one item per cause in the order of MISS_CAUSES. Every cause is present. */
  miss: MissSeries[];
  current: CacheTotals;
  previous: CacheTotals;
  /** Top-level sessions with the largest rebuild surcharge, largest first, at most 3. */
  sessions: RebuildSession[];
}

export interface MissSeries {
  cause: MissCause;
  /** US dollars per bucket. */
  values: number[];
  /** The sum of values. */
  cost_usd: number;
  /** Input that missed the cache. */
  tokens: number;
  requests: number;
}

export interface CacheTotals {
  requests: number;
  input_side_tokens: number;
  cache_read_tokens: number;
  /** null when input_side_tokens is 0. */
  hit_rate: number | null;
  /** Cost of all input that missed the cache. */
  miss_cost_usd: number;
  /** Requests with one of the three rebuild causes. */
  rebuilds: number;
  /** Their missed input. */
  rebuild_tokens: number;
  /** What that input cost. */
  rebuild_cost_usd: number;
  /** rebuild_cost_usd minus the same tokens at the cache-read price: what rebuilding cost over a cache hit. */
  rebuild_extra_usd: number;
}

export interface RebuildSession {
  /** A top-level session, openable in the interface. */
  session_id: string;
  title: string;
  project: string;
  rebuilds: number;
  tokens: number;
  extra_usd: number;
  /** The latest rebuild. */
  last_ts: number;
}

/**
 * The states of UploadStats, checked in this order: another agent or no body
 * sizes; too few large requests; small requests slow as well; large requests
 * slow per megabyte; otherwise normal.
 */
export type UploadState = 'na' | 'few' | 'overall_slow' | 'slow' | 'normal';
/** Requests of at least this many bytes make the estimate. A megabyte is 10^6 bytes. */
export const UPLOAD_BIG_BYTES = 2_000_000;
/** The estimate needs this many large requests. */
export const UPLOAD_MIN_BIG = 5;
/** Below this many seconds per megabyte (about 30 Mbps) the upload is lost in the noise. */
export const UPLOAD_NOISE_SEC_PER_MB = 0.27;
/** At least this many seconds per megabyte (about 15 Mbps), after the context allowance, counts as slow. */
export const UPLOAD_SLOW_SEC_PER_MB = 0.53;
/** The inclusive lower bounds, in bytes, of UploadStats.bins. */
export const UPLOAD_BINS: readonly number[] = [0, 500_000, 1_000_000, 2_000_000, 4_000_000, 7_000_000];

/** GET /stats/upload: how much of Claude Code's wait for the first token went into sending large request bodies. */
export interface UploadStats {
  state: UploadState;
  /** Set with the na state: another agent is filtered, or no request has a body size. */
  na_reason?: 'agent' | 'no_body';
  /** The seconds per megabyte spread widely, as when the network changed. */
  wide: boolean;
  /** Most large requests carry much more context than the small ones they are compared with. */
  long_context: boolean;
  coverage: { requests: number; with_ttft: number; with_body: number };
  /** Large requests answered from the cache with a baseline: what the estimate is made of. */
  big: number;
  /** Extra wait for the first token per megabyte of body, floored at 0; null when big is 0. */
  sec_per_mb: { p25: number; p50: number; p75: number } | null;
  /** The median after taking off what a longer context could cost; the slow state rests on it. */
  sec_per_mb_conservative: number | null;
  /** 8 / sec_per_mb.p50; null below the measurable range. */
  mbps: number | null;
  /** Summed waits beyond the baseline of the cached requests of at least 1 MB: a floor. */
  extra_wait_ms: number;
  /** Median time to first token of the small cached requests of the most used model and effort, in the period and the 14 days before it. */
  small_ttft_ms: number | null;
  reference_ttft_ms: number | null;
  ttft_ratio: number | null;
  gen_ratio: number | null;
  /** The previous period of equal length; sec_per_mb is null with fewer than UPLOAD_MIN_BIG large requests. */
  previous: { sec_per_mb: number | null; big: number };
  series: {
    buckets: number[];
    /** Median seconds per megabyte, null with too few large requests or when slow marks the bucket. */
    sec_per_mb: (number | null)[];
    big: number[];
    /** The bucket's small requests were slow overall, so its large ones are not counted. */
    slow: boolean[];
  };
  /** Request bodies by size: min inclusive, max exclusive and 0 for the last bin, in bytes. */
  bins: UploadBin[];
  /** Top-level sessions whose large requests waited longest, at most 5. */
  sessions: UploadSession[];
}

export interface UploadBin {
  min: number;
  max: number;
  requests: number;
  /** Median time to first token of the bin's requests answered from the cache, and of the others. */
  hit_n: number;
  hit_ttft_ms: number | null;
  miss_n: number;
  miss_ttft_ms: number | null;
  gen_n: number;
  gen_tps: number | null;
}

export interface UploadSession {
  session_id: string;
  title: string;
  project: string;
  /** Its largest request body in bytes, and the share of images in it (0 to 1). */
  max_body: number;
  image_share: number;
  /** Requests of at least UPLOAD_BIG_BYTES. */
  big: number;
  extra_wait_ms: number;
  /** The turn of its longest wait; "" when that request is in a subagent session. */
  turn_id: string;
}

/** GET /stats/context. */
export interface ContextStats {
  /** Start of each bucket. */
  buckets: number[];
  /** Median input side of each bucket's requests; null for an empty bucket. */
  p50: (number | null)[];
  /** null for a bucket with fewer than MIN_RATE_SAMPLES requests. */
  p90: (number | null)[];
  current: ContextTotals;
  previous: ContextTotals;
  /** Five size bands, smallest first: from 0, 50K, 100K, 200K and 400K tokens. */
  bands: ContextBand[];
  /** Input side of the first request of the top-level sessions started in the period, by agent. */
  start: StartContext[];
}

export interface ContextTotals {
  requests: number;
  /** null when requests is 0. */
  p50: number | null;
  /** null when requests is below MIN_RATE_SAMPLES. */
  p90: number | null;
}

export interface ContextBand {
  /** Inclusive lower bound, tokens. */
  min: number;
  /** Exclusive upper bound; 0 for the last band. */
  max: number;
  requests: number;
  /** Unpriced requests add no cost. */
  cost_usd: number;
  /** Requests in the band with a time to first token, and its median (null when none). */
  ttft_timed: number;
  ttft_p50_ms: number | null;
}

export interface StartContext {
  agent: Agent;
  sessions: number;
  /** Median input side of their first requests. */
  p50: number;
}

/** GET /stats/models: successful model requests of one model at one reasoning effort. */
export interface ModelEffortRow {
  agent: Agent;
  model: string;
  /** "" when the requests record none. */
  effort: string;
  requests: number;
  /** Leaves out the unpriced requests. */
  cost_usd: number;
  unpriced: number;
  input_side_tokens: number;
  output_tokens: number;
}

/** GET /stats/tools: the calls of one tool by one agent. Claude Code's Bash and Codex's exec are separate rows. */
export interface ToolRow {
  agent: Agent;
  name: string;
  kind: ToolKind;
  calls: number;
  /** Calls with a known outcome. */
  outcomes: number;
  failures: number;
  /** null when outcomes is below MIN_RATE_SAMPLES. */
  failure_rate: number | null;
  /** Failures that are part of a failure loop (the same call failing 3 times or more) within the period. */
  loop_failures: number;
  /** Calls with a known duration. */
  timed: number;
  /** null when timed is 0. */
  p50_ms: number | null;
  result_chars: number;
  /** Results of at least LARGE_RESULT_CHARS characters. */
  large_results: number;
}

/** The length from which a tool result counts as large. */
export const LARGE_RESULT_CHARS = 20_000;

/**
 * What a moment of a waited turn was spent on: a model request before its first token, a model
 * request generating (or one whose first token time is unknown), a tool call, a tool waiting for the
 * user's answer, or none of them.
 */
export type TimePart = 'wait' | 'model' | 'tool' | 'ask' | 'other';
/** The order of TurnStats.time. */
export const TIME_PARTS: readonly TimePart[] = ['wait', 'model', 'tool', 'ask', 'other'];

/** GET /stats/turns: finished turns of origin human (or the filtered origin) by the bucket they started in. */
export interface TurnStats {
  buckets: number[];
  turns: number[];
  /** Turns with a known duration. */
  timed: number[];
  /** null when timed is 0. */
  p50: (number | null)[];
  /** null when timed is below MIN_RATE_SAMPLES. */
  p90: (number | null)[];
  interrupted: number[];
  /** null when turns is below MIN_RATE_SAMPLES. */
  interrupt_rate: (number | null)[];
  /** One item per TIME_PARTS entry, in that order; a bucket's parts add up to its timed turns' durations. */
  time: TimeSeries[];
  /** Waited-turn durations split by turns.model ("" when unknown), most timed turns first. */
  by_model: TurnModelSeries[];
  /** The two windows compared by each model's day_current_p50_ms and day_previous_p50_ms. */
  day_compare: TurnDayCompare;
  current: TurnTotals;
  previous: TurnTotals;
}

export interface TurnDayCompare {
  current_from: number;
  current_to: number;
  previous_from: number;
  previous_to: number;
}

export interface TurnModelSeries {
  /** turns.model, "" when unknown. */
  model: string;
  timed: number[];
  /** null when timed is 0. */
  p50: (number | null)[];
  /** null when timed is below MIN_RATE_SAMPLES. */
  p90: (number | null)[];
  current: TurnModelTotals;
  previous: TurnModelTotals;
  day_current_p50_ms: number | null;
  day_previous_p50_ms: number | null;
}

export interface TurnModelTotals {
  turns: number;
  timed: number;
  p50_ms: number | null;
  p90_ms: number | null;
}

export interface TimeSeries {
  part: TimePart;
  /** Milliseconds per bucket. */
  values: number[];
  total_ms: number;
}

export interface TurnTotals {
  turns: number;
  timed: number;
  p50_ms: number | null;
  p90_ms: number | null;
  interrupted: number;
  interrupt_rate: number | null;
  wait_ms: number;
  model_ms: number;
  tool_ms: number;
  ask_ms: number;
  other_ms: number;
}

/** GET /stats/errors. */
export interface ErrorStats {
  buckets: number[];
  /**
   * One item per ErrorGroup key ("llm:<error type>", "tool:<tool name>"): the 8 largest, then the
   * rest summed into key "other" (names in `other`). A key other than "other" can be passed to
   * GET /errors/spans.
   */
  series: ErrorSeries[];
  other?: string[];
  /** Failed model requests over all model requests of agents that record API errors (not Codex); null when none does or below MIN_RATE_SAMPLES. */
  api_error_rate: (number | null)[];
  /** Failed calls over calls with a known outcome; null below MIN_RATE_SAMPLES. */
  tool_failure_rate: (number | null)[];
  current: ErrorTotals;
  previous: ErrorTotals;
}

export interface ErrorSeries {
  key: string;
  /** "" for "other". */
  type: 'llm' | 'tool' | '';
  /** The tool kind; "" for requests and "other". */
  kind: string;
  /** The error type or the tool name; "other" for "other". */
  name: string;
  values: number[];
  total: number;
}

export interface ErrorTotals {
  /** Model requests, failed or not, of agents that record API errors. */
  api_requests: number;
  /** null when no agent in scope records API errors. */
  api_errors: number | null;
  /** Also null when api_requests is below MIN_RATE_SAMPLES. */
  api_error_rate: number | null;
  /** Calls with a known outcome. */
  tool_calls: number;
  tool_failures: number;
  tool_failure_rate: number | null;
}

/** GET /stats/limits. Limits belong to the account: only the agent filter applies. */
export interface LimitStats {
  buckets: number[];
  /** One per agent and window length with something known in the period, by agent, then shortest window first. */
  series: LimitSeries[];
}

export interface LimitSeries {
  agent: Agent;
  window_minutes: number;
  /** Share of the window consumed in each bucket, in percent (can exceed 100% if a window resets within a bucket); null where nothing is known. */
  used: (number | null)[];
  /** Total share consumed across the period, in percent. */
  total: number;
  /** Highest single-bucket consumption in `used`, in percent. */
  max: number;
  /** Time of the window's earliest stored reading, unix ms. */
  first: number;
}

/** How GET /stats/limit-yield cuts a window into segments: store.YieldSegmentPercent and store.YieldModelShare. */
export const YIELD_SEGMENT_PERCENT = 5;
export const YIELD_MODEL_SHARE = 0.9;

/**
 * GET /stats/limit-yield: how much local usage 1% of each plan-limit window bought. Each quota
 * cycle in the period is cut into segments, from one reading to the first later one at least
 * YIELD_SEGMENT_PERCENT higher, and the requests recorded on this machine in between are summed.
 * Only the period and the agent filter apply.
 */
export interface LimitYield {
  /** One per agent and window length with a segment in the period, by agent, then shortest window first. */
  windows: LimitYieldWindow[];
}

export interface LimitYieldWindow {
  agent: Agent;
  window_minutes: number;
  /** Every segment; `no_local` had no request recorded on this machine, `mixed` no model with YIELD_MODEL_SHARE of the tokens. Neither counts toward a model. */
  segments: number;
  no_local: number;
  mixed: number;
  /** One row per model that dominated a segment, most segments first. */
  models: LimitYieldRow[];
  /** One per quota cycle with a segment a model dominated, oldest first. */
  cycles: LimitYieldCycle[];
}

/** What 1% of a window bought with one model: per measure, quantiles over the segments it dominated. */
export interface LimitYieldRow {
  model: string;
  segments: number;
  /** All four token classes, median. */
  tokens: number;
  tokens_p25: number;
  tokens_p75: number;
  /** Input, output and cache write: everything but cache reads. Median. */
  uncached: number;
  output: number;
  /** Median API-equivalent cost; null when a segment had requests without a price. */
  cost_usd: number | null;
}

export interface LimitYieldCycle {
  /** Unix ms. */
  resets_at: number;
  /** When the cycle began: `resets_at` minus the window length. */
  start: number;
  /** The cycle's own segments only. */
  models: LimitYieldRow[];
}

/**
 * GET /stats/habits: four detectors' own numbers, window by window, oldest first. A period
 * of at least 14 days is cut into 7-day windows stepped back from its end; a shorter period is one
 * window. Agent and project filters apply to top-level sessions; model and origin filters do not.
 */
export interface Habits {
  windows: HabitWindow[];
}

/** Shares are null when their denominator is 0. */
export interface HabitWindow {
  from: number;
  to: number;
  /** unverified_edits */
  edit_sessions: number;
  unverified_edits: number;
  unverified_share: number | null;
  /** opener_without_anchor */
  openers: number;
  unanchored: number;
  unanchored_share: number | null;
  /** Top-level sessions that started in the window. */
  sessions: number;
  /** context_pressure: sessions compacted at least twice in the window. */
  pressure_sessions: number;
  /** long_sessions */
  long_sessions: number;
  long_threshold: number;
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
  /**
   * Model request rows only (0 or null elsewhere): requests with a time to first
   * token and its median; requests with a timed generation stretch and the median
   * generation speed in tokens per second.
   */
  ttft_timed: number;
  ttft_p50_ms: number | null;
  gen_timed: number;
  gen_tps: number | null;
}

/**
 * The least tokens a timed generation stretch has: Claude Code's output after the first
 * token, and Codex's reply items, which are mostly short.
 */
export const GEN_MIN_TOKENS_CLAUDE = 200;
export const GEN_MIN_TOKENS_CODEX = 50;
export const GEN_MIN_TOKENS_AGY = 200;
export const GEN_MIN_TOKENS_KIMI = 200;
export const GEN_MIN_TOKENS_OPENCODE = 200;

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
  /** Requests only: time to first token, when known. */
  ttft_ms?: number;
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
  /** Native window ID. */
  name: 'primary' | 'secondary' | 'five_hour' | 'seven_day' | 'gemini-5h' | 'gemini-weekly' | 'limit_5h' | 'limit_7d';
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
  /** The same mean for the four token classes summed; null exactly when baseline_cost_usd is. */
  baseline_tokens: number | null;
  by_model: TableRow[];
  rate_limits: RateLimitRow[];
}

export type CodexResetState = 'announced' | 'rolling_out' | 'confirmed_recent' | 'quiet' | 'unavailable' | 'disabled';

export interface CodexResetTypicalWindow {
  start_hour: number;
  end_hour: number;
  timezone: string;
}

export interface CodexResetSignal {
  target_kind: 'deadline' | 'around' | 'window' | 'unknown';
  target_at: number | null;
  end_at: number | null;
  window_expired: boolean;
  window_label: string;
  summary: string;
  url: string;
  score: number | null;
  pending?: 'done' | 'on_its_way' | '';
}

/** GET /codex/reset-forecast: cached Codex global reset forecast from codex-reset.com. */
export interface CodexResetForecast {
  enabled: boolean;
  state: CodexResetState;
  source: string;
  fetched_at: number;
  updated_at: number;
  stale: boolean;
  prob_24h: number | null;
  prob_48h: number | null;
  last_reset_at: number | null;
  age_days: number | null;
  typical_window?: CodexResetTypicalWindow | null;
  signal?: CodexResetSignal | null;
}

export interface GeminiResetEvent {
  lifecycle: 'announced' | 'rolling_out' | 'expired_unconfirmed' | 'confirmed';
  announcement_at?: number;
  expected_at?: number;
  expires_at?: number;
  confirmed_at?: number;
  all_models: boolean;
  models?: string[];
  affected_users: string;
  affected_plans?: string[];
  sources?: { url: string; published_at?: number }[];
}

/** GET /gemini/reset-status: public reset notices tracked by NextReset. */
export interface GeminiResetStatus {
  state: 'available' | 'unavailable' | 'disabled';
  source: string;
  updated_at: number;
  stale: boolean;
  notice?: GeminiResetEvent;
  last_confirmed?: GeminiResetEvent;
}

/** GET /update/notes: only the text for the offered release, never installer URLs. */
export interface UpdateNotes {
  version: string;
  state: 'ok' | 'missing' | 'unavailable' | 'changed' | 'disabled';
  highlights?: Record<string, string[]>;
}

/** GET /update: whether a newer TokenDot release exists (update.Status). */
export interface UpdateStatus {
  state: 'available' | 'current' | 'unknown' | 'disabled';
  /** The running version as built: "0.1.0", "v0.1.0-3-gabc1234", "dev". */
  current: string;
  /** The latest release without a leading "v" or "+build", e.g. "0.1.1". */
  latest?: string;
  /** That release's page. */
  url?: string;
  /** Unix ms of the last successful check; 0 when never. */
  checked_at: number;
  /** The update_download setting: the desktop shell downloads a newer release without being asked. */
  auto_download: boolean;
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

/** What a Kimi Code quota query reads and where it sends the token (kimicode.QuotaSource). */
export interface KimiQuotaSource {
  /** File whose access_token the query sends; empty when Kimi Code's home cannot be located. */
  credentials: string;
  /** File the endpoint's base_url is read from. */
  config: string;
  /** The request the query sends. */
  url: string;
  /** Optional status line snapshot, read without a query. */
  snapshot: string;
  /** false when url is not HTTPS: no query is sent then. */
  https: boolean;
  /** true when url is on Kimi's own host, api.kimi.com. */
  default: boolean;
  /** The user confirmed sending the token to url; needed only when it is not Kimi's own. */
  confirmed: boolean;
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
  /** "builtin", "refreshed" (from a downloaded list laid over the built-in one) or "user". */
  source: 'builtin' | 'refreshed' | 'user';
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
  /** The language the model wrote the text in. */
  language: 'zh' | 'zh-Hant' | 'en' | 'ja' | 'ko';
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
  /** The command line's aliases, then models this agent ran in the last 90 days, most used first. */
  models: string[];
  /** What an empty model setting uses; "" when unknown. */
  default_model: string;
  /** The reasoning efforts the command line accepts. */
  efforts: string[];
  /** The command line's own effort setting; "" when unknown. */
  default_effort: string;
}

export interface InsightEstimate {
  eligible: number;
  sampled: number;
  cached: number;
  calls: number;
  input_tokens: number;
}

export type InsightScope = 'all' | 'sample';

/** Whether the user confirmed where the next run sends the summaries. A run starts only when ok. */
export interface InsightConsent {
  ok: boolean;
  /** The command line the next run sends through, "codex" or "claude"; its company receives the summaries. */
  recipient: string;
  scope: InsightScope;
}

export interface InsightStatus {
  enabled: boolean;
  clis: AgentCLI[];
  run: InsightRun | null;
  estimate: InsightEstimate;
  consent: InsightConsent;
  /** Model analysis results kept on this machine. */
  stored: { reviews: number; reports: number };
}

/** One session the next run would read. */
export interface InsightPreviewSession {
  session_id: string;
  title: string;
  agent: Agent;
  project: string;
  /** Length of its summary in characters. */
  chars: number;
  /** A current review exists: the run reuses it and does not send this summary again. */
  cached: boolean;
}

export interface InsightPreview {
  session_id: string;
  title: string;
  agent: Agent;
  /** The command line the digest goes through, "codex" or "claude", whichever is set to read every session. */
  recipient: string;
  /** The redacted digest, verbatim: exactly what would be sent. */
  digest: string;
  redacted: number;
  scope: InsightScope;
  /** Every session the next run would read, in reading order. */
  sessions: InsightPreviewSession[];
}

// Evals (internal/evals/contract.go, internal/agentkit).

/** By the changed lines: up to 50, up to 400, more. "" when the lines are not known. */
export type EvalSize = 'small' | 'medium' | 'large' | '';
/** Largest first, with the unknown ones last. */
export const EVAL_SIZES: readonly EvalSize[] = ['large', 'medium', 'small', ''];
export type EvalTier = 'easy' | 'medium' | 'hard';
/** Hardest first, the order of every table. */
export const EVAL_TIERS: readonly EvalTier[] = ['hard', 'medium', 'easy'];

/** One top-level session a person started that changed files, with its subagents folded in. */
export interface EvalSession {
  id: string;
  agent: Agent;
  title: string;
  project_id: number;
  project: string;
  model: string;
  effort: string;
  tier: EvalTier;
  started_at: number;
  last_at: number;
  active_ms: number;
  /** active_ms without the time that waited for the user and the suspected hangs. */
  worked_ms: number;
  time: EvalTimeSplit;
  /** null when no request has a price; too low when unpriced_requests is above 0. */
  cost_usd: number | null;
  unpriced_requests: number;
  tokens: number;
  human_turns: number;
  tool_calls: number;
  lines_changed: number;
  size: EvalSize;
  /** Of the changed files, the most edited first. */
  languages: string[];
  commits: number;
  interrupts: number;
  /** Interruptions, plus prompts after the first file change that made the agent change files again. */
  corrections: number;
  /** The model analysis' reading; "" when it was not read. */
  outcome: string;
  picked: boolean;
}

/** Where the time of the turns went; the parts add up to active_ms. */
export interface EvalTimeSplit {
  model_ms: number;
  tool_ms: number;
  waiting_ms: number;
  stalled_ms: number;
  other_ms: number;
}

/** How much of the use in the period a result is about. */
export interface EvalCoverage {
  sessions: number;
  cost_usd: number;
  all_sessions: number;
  all_cost_usd: number;
  unpriced_requests: number;
  excluded: { reason: EvalExcluded; sessions: number; cost_usd: number }[];
}

export const EVAL_EXCLUDED = ['no_changes', 'automated', 'filtered', 'empty'] as const;
export type EvalExcluded = (typeof EVAL_EXCLUDED)[number];

export interface EvalSessionList {
  schema_version: number;
  from: number;
  to: number;
  days: number;
  coverage: EvalCoverage;
  /** items may hold only the first of them. */
  total: number;
  items: EvalSession[];
}

export interface EvalHistoryRow {
  size: EvalSize;
  tier: EvalTier | '';
  /** The main one of the changed files. */
  language: string;
  agent: Agent | '';
  model: string;
  effort: string;
  project: string;
  sessions: number;
  /** Too small a group to read anything into. */
  few: boolean;
  /** How many the model analysis read; first_try and rework count among those. */
  reviewed: number;
  first_try: number;
  rework: number;
  corrections_mean: number;
  active_ms_median: number;
  worked_ms_median: number;
  /** Over the `priced` sessions, whose every request has a price; null without any. */
  cost_usd_median: number | null;
  priced: number;
  unpriced_requests: number;
  tokens_median: number;
  tool_calls_median: number;
  cost_usd_total: number;
  lines_changed_total: number;
}

export interface EvalHistory {
  schema_version: number;
  from: number;
  to: number;
  days: number;
  by: string[];
  coverage: EvalCoverage;
  sessions: number;
  rows: EvalHistoryRow[];
}

/** Why a session cannot become a task. */
export const EVAL_WHYS = ['agent', 'no_repo', 'repo_gone', 'file_gone', 'no_start', 'no_reference', 'dirty_start', 'too_large', 'no_task'] as const;
export type EvalWhy = (typeof EVAL_WHYS)[number];

export interface EvalStart {
  commit: string;
  branch: string;
  exact: boolean;
}

export interface EvalReference {
  commit: string;
  commits: number;
  others: number;
  files: number;
  lines_added: number;
  lines_removed: number;
  test_files: string[];
}

export interface EvalCandidate extends EvalSession {
  usable: boolean;
  why: EvalWhy | '';
  external: boolean;
  start: EvalStart | null;
  reference: EvalReference | null;
}

export interface EvalCandidateList {
  schema_version: number;
  days: number;
  usable: Partial<Record<EvalTier, number>>;
  excluded: Partial<Record<EvalWhy, number>>;
  items: EvalCandidate[];
}

export type EvalReview = 'pending' | 'approved' | 'rejected';
export const EVAL_CHECKS = ['format', 'snapshot', 'leak', 'prepare', 'tests_at_start', 'tests_on_ref', 'no_tests', 'no_test_files'] as const;

export interface EvalCheck {
  code: (typeof EVAL_CHECKS)[number];
  ok: boolean;
  /** Not ok, but does not stop a run. */
  warn: boolean;
  detail: string;
}

export interface EvalOriginal {
  active_ms: number;
  cost_usd: number;
  tokens: number;
  tool_calls: number;
  human_turns: number;
  corrections: number;
}

export interface EvalTask {
  id: string;
  title: string;
  tier: EvalTier;
  session_id: string;
  project: string;
  agent: Agent;
  model: string;
  effort: string;
  started_at: number;
  start: EvalStart;
  has_tests: boolean;
  review: EvalReview;
  reason: string;
  checked: boolean;
  valid: boolean;
  checks: EvalCheck[];
  dir: string;
  reviewed_at: number;
  original: EvalOriginal;
}

export interface EvalTaskText extends EvalTask {
  instruction: string;
  failure_modes: string[];
  prepare: string;
  test_script: string;
  test_files: string[];
  prompts: string[];
  /** The reference diff. */
  reference: string;
  truncated: boolean;
}

export interface EvalSet {
  id: string;
  name: string;
  description: string;
  version: number;
  created_at: number;
  created_by: string;
  dir: string;
  tasks: EvalTask[];
  tiers: Partial<Record<EvalTier, number>>;
  approved: number;
  rejected: number;
  valid: number;
  last_run: string;
  /** -1 while it is being measured. */
  bytes: number;
}

export interface EvalContestant {
  agent: Agent;
  model: string;
  effort: string;
  version: string;
}

export const EVAL_RUN_STATES = ['running', 'done', 'stopped', 'paused', 'cancelled', 'interrupted', 'failed'] as const;
export type EvalRunState = (typeof EVAL_RUN_STATES)[number];

export interface EvalRun {
  id: string;
  set_id: string;
  set_name: string;
  set_version: number;
  state: EvalRunState;
  stop_reason: '' | 'budget' | 'rate_limit';
  error: string;
  started_at: number;
  finished_at: number;
  /** The first is the baseline. */
  contestants: EvalContestant[];
  judge: string;
  tasks: number;
  unreviewed: number;
  cells: number;
  done: number;
  failed: number;
  max_cost_usd: number;
  cost_usd: number;
}

export const EVAL_FAILS = ['timeout', 'rate_limit', 'budget', 'cli', 'setup', 'tests'] as const;

export interface EvalCell {
  contestant: number;
  state: 'pending' | 'running' | 'done' | 'failed';
  fail: '' | (typeof EVAL_FAILS)[number];
  tests: '' | 'pass' | 'fail' | 'none';
  started_at: number;
  duration_ms: number;
  ttft_ms: number | null;
  tool_calls: number;
  tokens: number;
  cost_usd: number | null;
  files: number;
  lines_added: number;
  lines_removed: number;
}

export type EvalWinner = '' | 'candidate' | 'baseline' | 'tie' | 'none';

export interface EvalPair {
  candidate: number;
  judge: EvalWinner;
  human: EvalWinner;
  overall: EvalWinner;
  by: '' | 'tests' | 'human' | 'judge';
}

export interface EvalResultRow {
  task_id: string;
  title: string;
  tier: EvalTier;
  session_id: string;
  approved: boolean;
  has_tests: boolean;
  flag: '' | 'too_easy' | 'suspect';
  cells: EvalCell[];
  pairs: EvalPair[];
  original: EvalOriginal;
}

export const EVAL_VERDICTS = ['better', 'worse', 'tradeoff', 'same', 'few'] as const;
export type EvalVerdict = (typeof EVAL_VERDICTS)[number];

export interface EvalTierResult {
  tier: EvalTier;
  tasks: number;
  compared: number;
  verdict: EvalVerdict;
  with_tests: number;
  pass_baseline: number;
  pass_candidate: number;
  wins: number;
  ties: number;
  losses: number;
  ms_baseline: number;
  ms_candidate: number;
  cost_baseline: number;
  cost_candidate: number;
  cost_known: boolean;
}

export interface EvalComparison {
  candidate: number;
  tiers: EvalTierResult[];
  voted: number;
  agreed: number;
  judge_doubtful: boolean;
}

export interface EvalResults {
  schema_version: number;
  run: EvalRun;
  comparisons: EvalComparison[];
  rows: EvalResultRow[];
  blind_left: number;
}

export interface EvalAnswer {
  diff: string;
  truncated: boolean;
  tests: string;
  error: string;
}

export interface EvalJudgeNote {
  candidate: number;
  agree: boolean;
  reasons: string[];
}

export interface EvalTaskResult {
  run: EvalRun;
  row: EvalResultRow;
  instruction: string;
  failure_modes: string[];
  start: EvalStart;
  reference: EvalAnswer;
  /** By contestant, against the start. */
  answers: EvalAnswer[];
  /** By contestant, against the reference. */
  vs_reference: EvalAnswer[];
  notes: EvalJudgeNote[];
}

export interface EvalEstimate {
  tasks: number;
  cells: number;
  cost_usd: number;
  duration_ms: number;
  max_cost_usd: number;
  judge: string;
  unpriced: boolean;
  unreviewed: number;
  skipped: number;
  invalid: number;
  contestants: (EvalContestant & { cost_usd: number })[];
}

export interface EvalCLI {
  agent: Agent;
  found: boolean;
  version: string;
  models: string[];
  efforts: string[];
}

export interface EvalStatus {
  schema_version: number;
  enabled: boolean;
  /** The command lines the user agreed to run tasks with, "claude" and "codex". */
  recipients: string[];
  /** Found on this machine but not agreed to. */
  missing: string[];
  clis: EvalCLI[];
  baseline: EvalContestant | null;
  run: EvalRun | null;
  sets: number;
  runs: number;
  dir: string;
  bytes: number;
}

export interface EvalBlind {
  task_id: string;
  candidate: number;
  title: string;
  tier: EvalTier;
  instruction: string;
  a: EvalAnswer;
  b: EvalAnswer;
  position: number;
  total: number;
}

export type EvalChoice = 'a' | 'b' | 'tie' | 'none';

/** Indexes into the run's contestants. */
export interface EvalReveal {
  a: number;
  b: number;
}

/** GET /cli: the installed tokendot command and the Skill of each agent. */
export interface CLIStatus {
  installed: boolean;
  command: { path: string; installed: boolean; on_path: boolean };
  skills: { agent: Agent; path: string; found: boolean; installed: boolean }[];
  /** The shell line that puts the command on the PATH; "" when it is there, and on Windows. */
  hint: string;
}

export interface ApiError {
  error: { code: string; message: string };
}
