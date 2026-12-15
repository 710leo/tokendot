// The statistics page's endpoints over the mock
// store. The store's rows are aggregates of many requests, so what the real
// server reads per request is spread over each row by fixed shares, varied by
// a hash of the row rather than by the random sequence the rows came from.
import {
  LARGE_RESULT_CHARS,
  MIN_RATE_SAMPLES,
  MISS_CAUSES,
  TIME_PARTS,
  UPLOAD_BIG_BYTES,
  UPLOAD_BINS,
  UPLOAD_MIN_BIG,
  UPLOAD_NOISE_SEC_PER_MB,
  UPLOAD_SLOW_SEC_PER_MB,
  type Agent,
  type CacheStats,
  type CacheTotals,
  type ContextBand,
  type ContextStats,
  type ContextTotals,
  type HeadSummary,
  type Heads,
  type MissCause,
  type RebuildSession,
  type ErrorSeries,
  type ErrorStats,
  type ErrorTotals,
  type HabitWindow,
  type Habits,
  type LimitSeries,
  type LimitStats,
  type LimitYield,
  type LimitYieldCycle,
  type LimitYieldRow,
  type LimitYieldWindow,
  type ModelEffortRow,
  type RateLimitRow,
  type SessionRow,
  type StartContext,
  type TimePart,
  type ToolRow,
  type TurnDayCompare,
  type TurnModelSeries,
  type TurnModelTotals,
  type TurnStats,
  type TurnTotals,
  type UploadStats,
} from '../src/lib/api-types';
import { REQUEST_SHARE, bucketIndex, bucketStarts, cacheReadPrice, hash, totals, type MockStore, type Query, type Row } from './data';
import { slices, ttftAt, ttftShare, weightedMedian, type Slice } from './timing';
import { LARGE_MEAN, TOOL_DEFS, UNKNOWN_OUTCOME, largeShare, type ToolDef } from './tools';
import { addDays, parts, startOfDay, startOfWeek } from './tz';

/** A stable number in [0, 1) for a row and a purpose. */
function unit(r: Row, salt: string): number {
  return (hash(`${salt}:${r.ts}:${r.model}:${r.origin}:${r.project}`) % 10_000) / 10_000;
}

/** Model requests that went through: the rows the statistics read. Advisor calls and unlogged usage are not requests. */
function requestRows(rows: Row[]): Row[] {
  return rows.filter(r => r.kind === 'message' && r.requests > 0);
}

function previousOf(q: Query): Query {
  return { ...q, from: q.from - (q.to - q.from), to: q.from };
}

// ------------------------------------------------------------------ heads

export function headSummary(store: MockStore, q: Query, tz: string): HeadSummary {
  return { from: q.from, to: q.to, current: heads(store, q, tz), previous: heads(store, previousOf(q), tz) };
}

/** The heads are the turns and tools endpoints' own totals, so a head and its block never disagree. */
function heads(store: MockStore, q: Query, tz: string): Heads {
  const rows = store.scopedRows(q, tz);
  const sum = totals(rows);
  const cost = sum.cost_usd;
  let turns = 0;
  // Without an origin filter, every turn but subagents'.
  for (const r of rows) if (r.kind === 'message' && (q.origin || r.origin !== 'subagent')) turns += r.turns;
  const w = turnTotals(rows, q);
  const tools = toolTotals(toolRows(store, q, tz));
  return {
    cost_usd: cost,
    tokens: sum.tokens.input + sum.tokens.output + sum.tokens.cache_read + sum.tokens.cache_write,
    turns,
    cost_per_turn_usd: turns ? cost / turns : null,
    waited_turns: w.turns,
    turn_timed: w.timed,
    turn_p50_ms: w.p50_ms,
    turn_p90_ms: w.p90_ms,
    interrupted_turns: w.interrupted,
    interrupt_rate: w.interrupt_rate,
    tool_calls: tools.calls,
    tool_failures: tools.failures,
    tool_failure_rate: tools.rate,
  };
}

// ------------------------------------------------------------------ cache

/**
 * How a row's missed input splits by cause, before a per-row wobble: mostly
 * sessions growing as usual, then rebuilds after an idle hour or more.
 */
const CAUSE_COST: Record<MissCause, number> = { append: 0.55, start: 0.06, rebuild_idle_long: 0.3, rebuild_idle_short: 0.05, rebuild_other: 0.04 };
/** Requests per cause as a share of a row's requests; rebuilds are rare but expensive. */
const CAUSE_REQUESTS: Record<Exclude<MissCause, 'append'>, number> = { start: 0.012, rebuild_idle_long: 0.004, rebuild_idle_short: 0.002, rebuild_other: 0.0015 };
const REBUILDS: MissCause[] = ['rebuild_idle_long', 'rebuild_idle_short', 'rebuild_other'];

interface MissPart {
  cost: number;
  tokens: number;
  requests: number;
  /** The same tokens at the cache-read price. */
  atRead: number;
}

function missParts(r: Row): Record<MissCause, MissPart> {
  const w = MISS_CAUSES.map(c => CAUSE_COST[c] * (0.6 + 0.8 * unit(r, c)));
  const sum = w.reduce((a, x) => a + x, 0);
  const cost = r.costs.input + r.costs.cache_write;
  const tokens = r.tokens.input + r.tokens.cache_write;
  const readPrice = cacheReadPrice(r.model) / 1e6;
  const out = {} as Record<MissCause, MissPart>;
  let left = r.requests;
  MISS_CAUSES.forEach((c, i) => {
    const share = w[i]! / sum;
    const requests = c === 'append' ? 0 : r.requests * CAUSE_REQUESTS[c] * (0.5 + unit(r, 'n' + c));
    left -= requests;
    out[c] = { cost: cost * share, tokens: tokens * share, requests, atRead: tokens * share * readPrice };
  });
  out.append.requests = Math.max(0, left);
  return out;
}

function cacheTotals(rows: Row[]): CacheTotals {
  const t: CacheTotals = {
    requests: 0, input_side_tokens: 0, cache_read_tokens: 0, hit_rate: null, miss_cost_usd: 0,
    rebuilds: 0, rebuild_tokens: 0, rebuild_cost_usd: 0, rebuild_extra_usd: 0,
  };
  let rebuilds = 0;
  for (const r of rows) {
    t.requests += r.requests;
    t.input_side_tokens += r.tokens.input + r.tokens.cache_read + r.tokens.cache_write;
    t.cache_read_tokens += r.tokens.cache_read;
    t.miss_cost_usd += r.costs.input + r.costs.cache_write;
    const parts = missParts(r);
    for (const c of REBUILDS) {
      rebuilds += parts[c].requests;
      t.rebuild_tokens += parts[c].tokens;
      t.rebuild_cost_usd += parts[c].cost;
      t.rebuild_extra_usd += parts[c].cost - parts[c].atRead;
    }
  }
  t.rebuilds = Math.round(rebuilds);
  t.rebuild_tokens = Math.round(t.rebuild_tokens);
  t.hit_rate = t.input_side_tokens ? (t.cache_read_tokens / t.input_side_tokens) * 100 : null;
  return t;
}

/** The top-level sessions with the most rebuild surcharge: real session IDs, so the links open. */
function rebuildSessions(store: MockStore, q: Query, tz: string): RebuildSession[] {
  return store
    .sessionsIn(q, tz)
    .map(s => {
      const h = hash('rebuild:' + s.id);
      const rebuilds = s.turn_count > 12 ? h % 6 : 0;
      const tokens = rebuilds * (150_000 + (h % 250_000));
      // Rebuilt input costs the cache-write price instead of the cache-read price.
      const extra = (tokens * (s.agent === 'codex' ? 1.8 : 9.5)) / 1e6;
      return { session_id: s.id, title: s.title, project: s.project, rebuilds, tokens, extra_usd: extra, last_ts: Math.min(s.last_at, s.started_at + Math.round(s.active_ms * 0.8)) };
    })
    .filter(s => s.rebuilds > 0)
    .sort((a, b) => b.extra_usd - a.extra_usd || (a.session_id < b.session_id ? -1 : 1))
    .slice(0, 3);
}

export function cacheStats(store: MockStore, q: Query, bucket: string, tz: string): CacheStats {
  const rows = requestRows(store.scopedRows(q, tz));
  const buckets = bucketStarts(q.from, q.to, bucket, tz);
  const read = buckets.map(() => 0), side = buckets.map(() => 0), reqs = buckets.map(() => 0);
  const miss = MISS_CAUSES.map(cause => ({ cause, values: buckets.map(() => 0), cost_usd: 0, tokens: 0, requests: 0 }));
  for (const r of rows) {
    const i = bucketIndex(buckets, r.ts);
    read[i]! += r.tokens.cache_read;
    side[i]! += r.tokens.input + r.tokens.cache_read + r.tokens.cache_write;
    reqs[i]! += r.requests;
    const parts = missParts(r);
    miss.forEach(m => {
      m.values[i]! += parts[m.cause].cost;
      m.tokens += parts[m.cause].tokens;
      m.requests += parts[m.cause].requests;
    });
  }
  for (const m of miss) {
    m.cost_usd = m.values.reduce((a, v) => a + v, 0);
    m.tokens = Math.round(m.tokens);
    m.requests = Math.round(m.requests);
  }
  return {
    buckets,
    hit_rate: buckets.map((_, i) => (reqs[i]! >= MIN_RATE_SAMPLES && side[i]! > 0 ? (read[i]! / side[i]!) * 100 : null)),
    miss,
    current: cacheTotals(rows),
    previous: cacheTotals(requestRows(store.scopedRows(previousOf(q), tz))),
    sessions: rebuildSessions(store, q, tz),
  };
}

// ---------------------------------------------------------------- context

/** The median and the 90th percentile (nearest rank) of sizes weighted by request count. */
function percentiles(xs: Slice[]): { requests: number; p50: number | null; p90: number | null } {
  const n = xs.reduce((a, s) => a + s.requests, 0);
  if (!n) return { requests: 0, p50: null, p90: null };
  const sorted = [...xs].sort((a, b) => a.size - b.size);
  const at = (rank: number) => {
    let acc = 0;
    for (const s of sorted) if ((acc += s.requests) >= rank) return Math.round(s.size);
    return Math.round(sorted[sorted.length - 1]!.size);
  };
  return { requests: n, p50: at(Math.ceil(n * 0.5)), p90: n >= MIN_RATE_SAMPLES ? at(Math.ceil(n * 0.9)) : null };
}

const BAND_EDGES = [0, 50_000, 100_000, 200_000, 400_000];

function contextTotals(rows: Row[]): ContextTotals {
  return percentiles(rows.flatMap(slices));
}

/** The input side of a session's first request: system prompt, tool definitions and instruction files. */
function startSize(agent: string, id: string): number {
  const h = (hash('start:' + id) % 1000) / 1000;
  return Math.round((agent === 'codex' ? 23_000 : 46_000) * (0.8 + 0.4 * h));
}

export function contextStats(store: MockStore, q: Query, bucket: string, tz: string): ContextStats {
  const rows = requestRows(store.scopedRows(q, tz));
  const buckets = bucketStarts(q.from, q.to, bucket, tz);
  const per: Slice[][] = buckets.map(() => []);
  const bands: ContextBand[] = BAND_EDGES.map((min, i) => ({ min, max: BAND_EDGES[i + 1] ?? 0, requests: 0, cost_usd: 0, ttft_timed: 0, ttft_p50_ms: null }));
  const ttfts: { v: number; n: number }[][] = BAND_EDGES.map(() => []);
  const all: Slice[] = [];
  for (const r of rows) {
    const xs = slices(r);
    per[bucketIndex(buckets, r.ts)]!.push(...xs);
    all.push(...xs);
    for (const s of xs) {
      const k = BAND_EDGES.findLastIndex(e => s.size >= e);
      const b = bands[k]!;
      b.requests += s.requests;
      b.cost_usd += s.cost;
      if (s.ttft != null && s.timed) {
        b.ttft_timed += s.timed;
        ttfts[k]!.push({ v: s.ttft, n: s.timed });
      }
    }
  }
  bands.forEach((b, k) => {
    const m = weightedMedian(ttfts[k]!);
    b.ttft_p50_ms = m == null ? null : Math.round(m);
  });
  const stats = per.map(percentiles);
  const start: StartContext[] = [];
  for (const agent of ['claude-code', 'codex'] as const) {
    const sizes = store
      .sessionsIn(q, tz)
      .filter(s => s.agent === agent)
      .map(s => startSize(agent, s.id))
      .sort((a, b) => a - b);
    if (sizes.length) start.push({ agent, sessions: sizes.length, p50: sizes[Math.floor((sizes.length - 1) / 2)]! });
  }
  return {
    buckets,
    p50: stats.map(s => s.p50),
    p90: stats.map(s => s.p90),
    current: percentiles(all),
    previous: contextTotals(requestRows(store.scopedRows(previousOf(q), tz))),
    bands,
    start,
  };
}

// ----------------------------------------------------------------- upload

/** The share of the requests with a body size in each of UPLOAD_BINS, and each bin's typical body in megabytes. */
const UPLOAD_BIN_SHARE = [0.54, 0.32, 0.053, 0.033, 0.04, 0.012];
const UPLOAD_BIN_MB = [0.2, 0.7, 1.4, 2.9, 5.3, 8.2];

/**
 * Seconds per megabyte of a day's uplink: most days a line fast enough to
 * vanish in the noise, some days a slow one, as in a hotel or behind a busy
 * proxy. Slow-overall days are those whose small requests waited too.
 */
function uplink(day: number): { sec: number; slowOverall: boolean } {
  const h = hash('uplink:' + day);
  return { sec: h % 5 < 2 ? 0.8 + (h % 61) / 100 : 0.04 + (h % 17) / 100, slowOverall: h % 13 === 0 };
}

/** The value at share p of a weighted sample, as weightedMedian does at one half. */
function weightedQuantile(xs: { v: number; n: number }[], p: number): number | null {
  const sorted = xs.filter(x => x.n > 0).sort((a, b) => a.v - b.v);
  const n = sorted.reduce((a, x) => a + x.n, 0);
  if (!n) return null;
  let acc = 0;
  for (const x of sorted) if ((acc += x.n) >= n * p) return x.v;
  return sorted[sorted.length - 1]!.v;
}

/** Claude Code's large requests in rows: each row's share of them and the seconds per megabyte they waited. */
function uploadSamples(rows: Row[], tz: string) {
  return rows.map(r => {
    const net = uplink(startOfDay(r.ts, tz));
    return { r, n: Math.round(r.requests * 0.03 * (0.5 + unit(r, 'upload-big'))), v: net.sec * (0.7 + 0.6 * unit(r, 'upload-sec')), slowOverall: net.slowOverall };
  });
}

export function uploadStats(store: MockStore, q: Query, bucket: string, tz: string): UploadStats {
  const buckets = bucketStarts(q.from, q.to, bucket, tz);
  const out: UploadStats = {
    state: 'na', wide: false, long_context: false, coverage: { requests: 0, with_ttft: 0, with_body: 0 }, big: 0,
    sec_per_mb: null, sec_per_mb_conservative: null, mbps: null, extra_wait_ms: 0, small_ttft_ms: null, reference_ttft_ms: null, ttft_ratio: null, gen_ratio: null,
    previous: { sec_per_mb: null, big: 0 },
    series: { buckets, sec_per_mb: buckets.map(() => null), big: buckets.map(() => 0), slow: buckets.map(() => false) },
    bins: UPLOAD_BINS.map((min, i) => ({ min, max: UPLOAD_BINS[i + 1] ?? 0, requests: 0, hit_n: 0, hit_ttft_ms: null, miss_n: 0, miss_ttft_ms: null, gen_n: 0, gen_tps: null })),
    sessions: [],
  };
  if (q.agent && q.agent !== 'claude-code') return { ...out, na_reason: 'agent' };
  const claude = (rows: Row[]) => requestRows(rows).filter(r => r.agent === 'claude-code');
  const rows = claude(store.scopedRows(q, tz));
  const requests = rows.reduce((a, r) => a + r.requests, 0);
  const withTtft = Math.round(requests * 0.73), withBody = Math.round(withTtft * 0.997);
  out.coverage = { requests, with_ttft: withTtft, with_body: withBody };
  if (!withBody) return { ...out, na_reason: 'no_body' };

  const samples = uploadSamples(rows, tz);
  // Large requests of slow-overall days are left out, as the server leaves out a bucket whose small requests were slow.
  const fair = samples.filter(s => !s.slowOverall);
  const perBucket = buckets.map(() => [] as typeof samples);
  for (const s of samples) perBucket[bucketIndex(buckets, s.r.ts)]!.push(s);
  perBucket.forEach((xs, i) => {
    out.series.big[i] = xs.reduce((a, s) => a + s.n, 0);
    out.series.slow[i] = xs.some(s => s.slowOverall);
    if (!out.series.slow[i] && out.series.big[i]! >= UPLOAD_MIN_BIG) out.series.sec_per_mb[i] = weightedMedian(xs);
  });
  const big = fair.reduce((a, s) => a + s.n, 0);
  const prevFair = uploadSamples(claude(store.scopedRows(previousOf(q), tz)), tz).filter(s => !s.slowOverall);
  const prevBig = prevFair.reduce((a, s) => a + s.n, 0);
  out.previous = { sec_per_mb: prevBig >= UPLOAD_MIN_BIG ? weightedMedian(prevFair) : null, big: prevBig };
  out.big = big;
  const p50 = weightedQuantile(fair, 0.5);
  if (p50 != null) {
    out.sec_per_mb = { p25: weightedQuantile(fair, 0.25)!, p50, p75: weightedQuantile(fair, 0.75)! };
    out.sec_per_mb_conservative = p50 * 0.85;
    out.mbps = p50 >= UPLOAD_NOISE_SEC_PER_MB ? 8 / p50 : null;
    const { p25, p75 } = out.sec_per_mb;
    out.wide = p75 > 3 * p25 || (p25 < 0.1 && p75 > 0.5);
  }
  // Requests of at least 1 MB are about twice the large ones, at 3 MB on average.
  out.extra_wait_ms = Math.round(fair.reduce((a, s) => a + s.n * 2 * s.v * 3 * 1000, 0));
  const small = 2100 + (hash('upload-small:' + q.from) % 500);
  const slowDays = samples.filter(s => s.slowOverall).reduce((a, s) => a + s.r.requests, 0);
  out.small_ttft_ms = slowDays > requests / 2 ? Math.round(small * 2.7) : small;
  out.reference_ttft_ms = small - 40;
  out.ttft_ratio = p50 == null ? null : 1 + (p50 * UPLOAD_BIN_MB[4]! * 1000) / small;
  out.gen_ratio = p50 == null ? null : 0.93;
  const slots = new Set(fair.filter(s => s.n > 0).map(s => Math.floor(s.r.ts / 600_000))).size;
  if (big < UPLOAD_MIN_BIG || slots < 2) out.state = slowDays > requests / 2 ? 'overall_slow' : 'few';
  else if (slowDays > requests / 2) out.state = 'overall_slow';
  else if (out.sec_per_mb_conservative! >= UPLOAD_SLOW_SEC_PER_MB && out.ttft_ratio! >= 2) out.state = 'slow';
  else out.state = 'normal';

  const sec = p50 ?? 0;
  out.bins = out.bins.map((b, i) => {
    const n = Math.round(withBody * UPLOAD_BIN_SHARE[i]!);
    const hit = Math.round(n * 0.47);
    const hitMs = Math.round(small + sec * UPLOAD_BIN_MB[i]! * 1000);
    return { ...b, requests: n, hit_n: hit, hit_ttft_ms: hit ? hitMs : null, miss_n: n - hit, miss_ttft_ms: n - hit ? Math.round(hitMs * 1.12 + 300) : null, gen_n: n, gen_tps: n ? 121 - i * 2 : null };
  });
  out.sessions = store
    .sessionsIn(q, tz)
    .filter(s => s.agent === 'claude-code' && s.turn_count > 4 && hash('upload:' + s.id) % 3 === 0)
    .map(s => {
      const h = hash('upload:' + s.id);
      const maxBody = 1_200_000 + (h % 8_000_000);
      const bigN = maxBody >= UPLOAD_BIG_BYTES ? 1 + (h % 40) : 0;
      return {
        session_id: s.id, title: s.title, project: s.project, max_body: maxBody, image_share: maxBody >= UPLOAD_BIG_BYTES ? 0.5 + (h % 45) / 100 : 0, big: bigN,
        extra_wait_ms: Math.round((bigN * 2 + 1) * Math.max(sec, 0.05) * 3 * 1000), turn_id: `${s.id}:t${1 + (h % s.turn_count)}`,
      };
    })
    .sort((a, b) => b.extra_wait_ms - a.extra_wait_ms || (a.session_id < b.session_id ? -1 : 1))
    .slice(0, 5);
  return out;
}

// ----------------------------------------------------------------- models

/** GET /stats/models: requests by agent, model and effort, most cost first. */
export function modelStats(store: MockStore, q: Query, tz: string): ModelEffortRow[] {
  const by = new Map<string, ModelEffortRow>();
  for (const r of requestRows(store.scopedRows(q, tz))) {
    const k = `${r.agent}|${r.model}|${r.effort}`;
    const row = by.get(k) ?? { agent: r.agent, model: r.model, effort: r.effort, requests: 0, cost_usd: 0, unpriced: 0, input_side_tokens: 0, output_tokens: 0 };
    row.requests += r.requests;
    row.cost_usd += r.cost;
    row.unpriced += r.unpriced;
    row.input_side_tokens += r.tokens.input + r.tokens.cache_read + r.tokens.cache_write;
    row.output_tokens += r.tokens.output;
    by.set(k, row);
  }
  return [...by.values()].sort(
    (a, b) => b.cost_usd - a.cost_usd || b.requests - a.requests || (a.model < b.model ? -1 : a.model > b.model ? 1 : a.effort < b.effort ? -1 : a.effort > b.effort ? 1 : 0),
  );
}

// ------------------------------------------------------------------ tools

/** A row's calls of one tool: its requests times the tool's rate, varied per row. */
function callsOf(r: Row, d: ToolDef): number {
  return r.requests * d.per * (0.85 + 0.3 * unit(r, 'calls:' + d.name));
}

interface ToolAcc {
  agent: Agent;
  d: ToolDef;
  calls: number;
  chars: number;
  large: number;
  failures: number;
  loop: number;
}

/**
 * GET /stats/tools. Calls, durations and result sizes come from the request
 * counts through the tool shares; failures are the error list's own failed
 * calls, so they match the error groups, and loops are the rows' loops.
 */
export function toolRows(store: MockStore, q: Query, tz: string): ToolRow[] {
  const acc = new Map<string, ToolAcc>();
  const get = (agent: Agent, name: string) => {
    const k = agent + ':' + name;
    let a = acc.get(k);
    if (!a) acc.set(k, (a = { agent, d: TOOL_DEFS[agent].find(x => x.name === name)!, calls: 0, chars: 0, large: 0, failures: 0, loop: 0 }));
    return a;
  };
  const rows = store.scopedRows(q, tz);
  for (const r of requestRows(rows)) {
    for (const d of TOOL_DEFS[r.agent]) {
      const calls = callsOf(r, d);
      const large = calls * largeShare(d, r.ago);
      const a = get(r.agent, d.name);
      a.calls += calls;
      a.large += large;
      a.chars += (calls - large) * d.chars * (0.8 + 0.4 * unit(r, 'chars:' + d.name)) + large * LARGE_MEAN;
    }
  }
  for (const f of store.failures(q, tz)) if (f.type === 'tool') get(f.agent, f.name).failures++;
  for (const r of rows) if (r.loop) get(r.agent, r.loop.tool).loop += r.loop.failures;
  const out: ToolRow[] = [];
  for (const a of acc.values()) {
    const outcomes = Math.max(Math.round(a.calls * (1 - UNKNOWN_OUTCOME)), a.failures);
    const calls = Math.max(Math.round(a.calls), outcomes);
    if (!calls) continue;
    const timed = Math.round(calls * 0.97);
    const large = Math.round(a.large);
    out.push({
      agent: a.agent,
      name: a.d.name,
      kind: a.d.kind,
      calls,
      outcomes,
      failures: a.failures,
      failure_rate: outcomes >= MIN_RATE_SAMPLES ? (a.failures / outcomes) * 100 : null,
      loop_failures: a.loop,
      timed,
      p50_ms: timed ? a.d.p50 : null,
      result_chars: Math.max(Math.round(a.chars), large * LARGE_RESULT_CHARS),
      large_results: large,
    });
  }
  return out.sort((a, b) => b.calls - a.calls || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

function toolTotals(rows: ToolRow[]): { calls: number; failures: number; rate: number | null } {
  const calls = rows.reduce((a, r) => a + r.outcomes, 0);
  const failures = rows.reduce((a, r) => a + r.failures, 0);
  return { calls, failures, rate: calls >= MIN_RATE_SAMPLES ? (failures / calls) * 100 : null };
}

/** The large results of Claude Code's Bash and their characters, for the large-output finding. */
export function bashLarge(store: MockStore, q: Query, tz: string): { count: number; chars: number } {
  const bash = toolRows(store, q, tz).find(r => r.agent === 'claude-code' && r.name === 'Bash');
  const count = bash?.large_results ?? 0;
  return { count, chars: count * LARGE_MEAN };
}

// ----------------------------------------------------------------- limits

const HOUR = 3600_000;

/**
 * The windows the mock has readings for: how much an active hour uses, and
 * how many days back the readings go. Claude Code's start late, as they do
 * from the day TokenDot first read its status line snapshot.
 */
const LIMIT_WINDOWS: { agent: Agent; minutes: number; perHour: number; days: number }[] = [
  { agent: 'claude-code', minutes: 300, perHour: 17, days: 9 },
  { agent: 'claude-code', minutes: 10080, perHour: 1.2, days: 9 },
  { agent: 'codex', minutes: 10080, perHour: 0.9, days: 400 },
];

/**
 * GET /stats/limits from one made-up reading per active hour, 9:00
 * to midnight, lighter at weekends. A weekly window resets on Mondays at
 * 10:00, a 5-hour one five hours after the first active hour since its last
 * reset; after a reset nothing is known until the next active hour.
 */
export function limitStats(q: Query, bucket: string, tz: string, refreshed: RateLimitRow[] = []): LimitStats {
  const buckets = bucketStarts(q.from, q.to, bucket, tz);
  const now = Date.now();
  const series: LimitSeries[] = [];
  for (const w of LIMIT_WINDOWS) {
    if (q.agent && q.agent !== w.agent) continue;
    const first = Math.floor(now / HOUR) * HOUR - w.days * 86_400_000;
    const deltaByHour = new Map<number, number>();
    let level = 0, resetAt = 0, open = false;
    for (let h = Math.max(first, Math.floor(q.from / HOUR) * HOUR - 7 * 86_400_000); h < Math.min(q.to, now); h += HOUR) {
      if (open && h >= resetAt) open = false;
      const p = parts(h, tz);
      const active = p.h >= 9 && hash(`${w.agent}:${w.minutes}:${p.y}-${p.m}-${p.d}`) % 7 !== 0;
      if (active && !open) {
        open = true;
        level = 0;
        if (w.minutes === 300) resetAt = h + 5 * HOUR;
        else {
          const monday = startOfWeek(h, tz) + 10 * HOUR;
          resetAt = (h < monday ? monday : addDays(startOfWeek(h, tz), 7, tz) + 10 * HOUR);
        }
      }
      let delta = 0;
      if (active) {
        const weekend = p.wd === 0 || p.wd === 6 ? 0.3 : 1;
        const next = Math.min(100, level + w.perHour * weekend * (0.4 + 1.2 * ((hash(`${w.agent}:${h}`) % 1000) / 1000)));
        delta = next - level;
        level = next;
      }
      if (open) deltaByHour.set(h, delta);
    }
    const used = buckets.map((b, i) => {
      const end = Math.min(buckets[i + 1] ?? q.to, q.to);
      let sum = 0, seen = false;
      for (let h = Math.floor(Math.max(b, q.from) / HOUR) * HOUR; h < end; h += HOUR) {
        const v = deltaByHour.get(h);
        if (v != null) {
          sum += v;
          seen = true;
        }
      }
      return seen ? Math.round(sum) : null;
    });
    const values = used.filter((v): v is number => v != null);
    if (values.length) {
      series.push({
        agent: w.agent,
        window_minutes: w.minutes,
        used,
        total: values.reduce((a, b) => a + b, 0),
        max: Math.max(...values),
        first,
      });
    }
  }
  for (const r of refreshed) {
    if (q.agent && q.agent !== r.agent) continue;
    const used = buckets.map((b, i) => {
      const start = Math.max(b, q.from);
      const end = Math.min(buckets[i + 1] ?? q.to, q.to);
      if (r.ts >= start && r.ts < end) return r.used_percent;
      if (r.ts < start && r.resets_at > start) return 0;
      return null;
    });
    const values = used.filter((v): v is number => v != null);
    if (values.length) {
      series.push({
        agent: r.agent,
        window_minutes: r.window_minutes,
        used,
        total: values.reduce((a, b) => a + b, 0),
        max: Math.max(...values),
        first: r.ts,
      });
    }
  }
  return { buckets, series };
}

// ------------------------------------------------------------ limit yield

/**
 * What 1% of the weekly quota buys with each model: segments per weekly cycle
 * the model dominates, and its usage per 1%, before a per-cycle wobble. The
 * unpriced Codex model starts 12 days back, as it does in the store.
 */
const YIELD_MODELS: { agent: Agent; model: string; perCycle: number; tokens: number; uncached: number; output: number; cost: number | null; since: number }[] = [
  { agent: 'claude-code', model: 'claude-opus-5-5', perCycle: 9, tokens: 54e6, uncached: 1.5e6, output: 0.24e6, cost: 22.6, since: 999 },
  { agent: 'claude-code', model: 'claude-fable-5-2', perCycle: 2, tokens: 11.3e6, uncached: 0.6e6, output: 0.057e6, cost: 11.5, since: 999 },
  { agent: 'codex', model: 'gpt-6.1-sol', perCycle: 7, tokens: 28.9e6, uncached: 0.58e6, output: 0.078e6, cost: 4.83, since: 999 },
  { agent: 'codex', model: 'gpt-6.2-preview', perCycle: 4, tokens: 19.4e6, uncached: 0.21e6, output: 0.039e6, cost: null, since: 12 },
];

/** A share in [lo, hi) picked by a hash of key. */
function wobble(key: string, lo: number, hi: number): number {
  return lo + (hi - lo) * ((hash(key) % 1000) / 1000);
}

/**
 * GET /stats/limit-yield over the weekly windows the mock has readings for:
 * cycles reset on Mondays at 10:00, as in limitStats. A cycle's segments
 * follow the share of it inside the range; the window's medians are the
 * cycles' values weighted by their segments.
 */
export function limitYield(q: Query, tz: string): LimitYield {
  const now = Date.now();
  const windows: LimitYieldWindow[] = [];
  for (const w of LIMIT_WINDOWS) {
    if (w.minutes !== 10080 || (q.agent && q.agent !== w.agent)) continue;
    const lo = Math.max(q.from, Math.floor(now / HOUR) * HOUR - w.days * 86_400_000);
    const hi = Math.min(q.to, now);
    if (lo >= hi) continue;
    const cycles: LimitYieldCycle[] = [];
    const all = new Map<string, LimitYieldRow[]>();
    for (let start = addDays(startOfWeek(lo, tz), -7, tz) + 10 * HOUR; start < hi; start = addDays(start, 7, tz)) {
      const end = addDays(start, 7, tz);
      const inside = (Math.min(end, hi) - Math.max(start, lo)) / (end - start);
      if (inside <= 0) continue;
      const models: LimitYieldRow[] = [];
      for (const m of YIELD_MODELS) {
        if (m.agent !== w.agent || end < now - m.since * 86_400_000) continue;
        const segments = Math.round(m.perCycle * inside * wobble(`${m.model}:${start}:n`, 0.7, 1.3));
        if (!segments) continue;
        const f = wobble(`${m.model}:${start}:v`, 0.82, 1.18);
        const tokens = m.tokens * f;
        models.push({
          model: m.model,
          segments,
          tokens,
          tokens_p25: tokens * 0.84,
          tokens_p75: tokens * 1.22,
          uncached: m.uncached * f * wobble(`${m.model}:${start}:u`, 0.93, 1.07),
          output: m.output * f,
          cost_usd: m.cost == null ? null : m.cost * f,
        });
      }
      if (!models.length) continue;
      models.sort((a, b) => b.segments - a.segments || a.model.localeCompare(b.model));
      cycles.push({ resets_at: end, start, models });
      for (const r of models) all.set(r.model, [...(all.get(r.model) ?? []), r]);
    }
    if (!cycles.length) continue;
    const rows = [...all.entries()].map(([model, xs]): LimitYieldRow => {
      const n = xs.reduce((a, x) => a + x.segments, 0);
      const mean = (get: (x: LimitYieldRow) => number) => xs.reduce((a, x) => a + get(x) * x.segments, 0) / n;
      const tokens = mean(x => x.tokens);
      return {
        model,
        segments: n,
        tokens,
        tokens_p25: tokens * 0.84,
        tokens_p75: tokens * 1.22,
        uncached: mean(x => x.uncached),
        output: mean(x => x.output),
        cost_usd: xs.some(x => x.cost_usd == null) ? null : mean(x => x.cost_usd!),
      };
    });
    rows.sort((a, b) => b.segments - a.segments || a.model.localeCompare(b.model));
    const counted = rows.reduce((a, r) => a + r.segments, 0);
    const mixed = Math.round(counted * (w.agent === 'claude-code' ? 0.3 : 0.1));
    const noLocal = w.agent === 'codex' && counted >= 10 ? 1 : 0;
    windows.push({ agent: w.agent, window_minutes: w.minutes, segments: counted + mixed + noLocal, no_local: noLocal, mixed, models: rows, cycles });
  }
  return { windows };
}

// ------------------------------------------------------------------ turns

/** A turn's 90th percentile as a multiple of its median: turn times have a long tail. */
const TURN_P90 = 5.5;
/**
 * Where a waited turn's time goes, before a per-row wobble. The
 * model's part splits further into waiting for the first token and
 * generating, by the row's own requests.
 */
const PART_SHARE: Record<Exclude<TimePart, 'wait'>, number> = { model: 0.58, tool: 0.31, ask: 0.04, other: 0.07 };
const MODEL_PARTS = ['model', 'tool', 'ask', 'other'] as const;

interface TurnAcc {
  turns: number;
  /** Turn duration times turns, for the weighted median. */
  dur: number;
  interrupted: number;
  parts: Record<TimePart, number>;
}

function emptyTurnAcc(): TurnAcc {
  return { turns: 0, dur: 0, interrupted: 0, parts: { wait: 0, model: 0, tool: 0, ask: 0, other: 0 } };
}

/**
 * The share of a row's model time spent before the first token: the requests
 * with a time to first token, times that time over a request's duration.
 * Codex requests have none, so all their model time is generating.
 */
function waitShare(r: Row): number {
  const share = ttftShare(r);
  const side = r.tokens.input + r.tokens.cache_read + r.tokens.cache_write;
  const ttft = share && r.requests ? ttftAt(r.model, side / r.requests) : null;
  const request = r.turnMs * REQUEST_SHARE;
  return ttft == null || !request ? 0 : Math.min(0.6, (share * ttft) / request);
}

/** The turns somebody waited for: human turns, or the filtered origin's. */
function waited(r: Row, q: Query): boolean {
  return r.kind === 'message' && r.turns > 0 && (!!q.origin || r.origin === 'human');
}

function addTurns(a: TurnAcc, r: Row): void {
  a.turns += r.turns;
  a.dur += r.turnMs * r.turns;
  a.interrupted += r.turns * (0.06 + 0.04 * unit(r, 'interrupt'));
  // The timed turns' durations split into the parts; 2% of turns have no duration.
  const w = MODEL_PARTS.map(p => PART_SHARE[p] * (0.8 + 0.4 * unit(r, 'part:' + p)));
  const sum = w.reduce((x, y) => x + y, 0);
  const wait = waitShare(r);
  MODEL_PARTS.forEach((p, i) => {
    const ms = r.turnMs * r.turns * 0.98 * (w[i]! / sum);
    if (p !== 'model') a.parts[p] += ms;
    else {
      a.parts.wait += ms * wait;
      a.parts.model += ms * (1 - wait);
    }
  });
}

type PartTotals = Pick<TurnTotals, 'wait_ms' | 'model_ms' | 'tool_ms' | 'ask_ms' | 'other_ms'>;

function turnTotalsOf(a: TurnAcc): Omit<TurnTotals, keyof PartTotals> {
  const timed = a.turns - Math.round(a.turns * 0.02);
  const p50 = timed ? Math.round(a.dur / a.turns) : null;
  const interrupted = Math.round(a.interrupted);
  return {
    turns: a.turns,
    timed,
    p50_ms: p50,
    p90_ms: p50 != null && timed >= MIN_RATE_SAMPLES ? Math.round(p50 * TURN_P90) : null,
    interrupted,
    interrupt_rate: a.turns >= MIN_RATE_SAMPLES ? (interrupted / a.turns) * 100 : null,
  };
}

function turnTotals(rows: Row[], q: Query): TurnTotals {
  const a = emptyTurnAcc();
  for (const r of rows) if (waited(r, q)) addTurns(a, r);
  return {
    ...turnTotalsOf(a),
    wait_ms: Math.round(a.parts.wait), model_ms: Math.round(a.parts.model), tool_ms: Math.round(a.parts.tool), ask_ms: Math.round(a.parts.ask), other_ms: Math.round(a.parts.other),
  };
}

function turnModelTotalsOf(a: TurnAcc): TurnModelTotals {
  const t = turnTotalsOf(a);
  return { turns: t.turns, timed: t.timed, p50_ms: t.p50_ms, p90_ms: t.p90_ms };
}

const DAY_MS = 24 * 3600_000;

function dayCompareSpan(from: number, to: number, tz: string): TurnDayCompare {
  const p = parts(to, tz);
  if (p.h === 0 && p.mi === 0 && p.s === 0 && to % 1000 === 0) {
    const curFrom = addDays(to, -1, tz);
    if (curFrom >= from) {
      const prevFrom = addDays(to, -2, tz);
      return { current_from: curFrom, current_to: to, previous_from: prevFrom, previous_to: curFrom };
    }
  }
  if (to - from >= DAY_MS) {
    const curFrom = to - DAY_MS;
    return { current_from: curFrom, current_to: to, previous_from: curFrom - DAY_MS, previous_to: curFrom };
  }
  if (to <= DAY_MS) return { current_from: from, current_to: to, previous_from: 0, previous_to: 0 };
  return { current_from: from, current_to: to, previous_from: Math.max(from - DAY_MS, 0), previous_to: to - DAY_MS };
}

/** GET /stats/turns. */
export function turnStats(store: MockStore, q: Query, bucket: string, tz: string): TurnStats {
  const rows = store.scopedRows(q, tz);
  const prevRows = store.scopedRows(previousOf(q), tz);
  const day_compare = dayCompareSpan(q.from, q.to, tz);
  const dayCurRows = store.scopedRows({ ...q, from: day_compare.current_from, to: day_compare.current_to }, tz);
  const dayPrevRows =
    day_compare.previous_to > day_compare.previous_from
      ? store.scopedRows({ ...q, from: day_compare.previous_from, to: day_compare.previous_to }, tz)
      : [];
  const buckets = bucketStarts(q.from, q.to, bucket, tz);
  const per = buckets.map(emptyTurnAcc);
  const byModel = new Map<string, { cur: TurnAcc; prev: TurnAcc; dayCur: TurnAcc; dayPrev: TurnAcc; per: TurnAcc[] }>();
  const modelOf = (name: string) => {
    let m = byModel.get(name);
    if (!m) byModel.set(name, (m = { cur: emptyTurnAcc(), prev: emptyTurnAcc(), dayCur: emptyTurnAcc(), dayPrev: emptyTurnAcc(), per: buckets.map(emptyTurnAcc) }));
    return m;
  };
  for (const r of rows) {
    if (!waited(r, q)) continue;
    const i = bucketIndex(buckets, r.ts);
    addTurns(per[i]!, r);
    const m = modelOf(r.model);
    addTurns(m.cur, r);
    addTurns(m.per[i]!, r);
  }
  for (const r of prevRows) {
    if (!waited(r, q)) continue;
    const m = byModel.get(r.model);
    if (m) addTurns(m.prev, r);
  }
  for (const r of dayCurRows) {
    if (!waited(r, q)) continue;
    const m = byModel.get(r.model);
    if (m) addTurns(m.dayCur, r);
  }
  for (const r of dayPrevRows) {
    if (!waited(r, q)) continue;
    const m = byModel.get(r.model);
    if (m) addTurns(m.dayPrev, r);
  }
  const stats = per.map(turnTotalsOf);
  const time = TIME_PARTS.map(part => {
    const values = per.map(a => Math.round(a.parts[part]));
    return { part, values, total_ms: values.reduce((x, y) => x + y, 0) };
  });
  const by_model: TurnModelSeries[] = [...byModel.entries()]
    .map(([model, m]) => {
      const mStats = m.per.map(turnModelTotalsOf);
      return {
        model,
        timed: mStats.map(s => s.timed),
        p50: mStats.map(s => s.p50_ms),
        p90: mStats.map(s => s.p90_ms),
        current: turnModelTotalsOf(m.cur),
        previous: turnModelTotalsOf(m.prev),
        day_current_p50_ms: turnModelTotalsOf(m.dayCur).p50_ms,
        day_previous_p50_ms: turnModelTotalsOf(m.dayPrev).p50_ms,
      };
    })
    .sort((a, b) => b.current.timed - a.current.timed || b.current.turns - a.current.turns || (a.model < b.model ? -1 : a.model > b.model ? 1 : 0));
  const current = turnTotals(rows, q);
  // The totals are the series' sums, so the share line under the chart and the bars agree to the millisecond.
  for (const x of time) current[`${x.part}_ms`] = x.total_ms;
  return {
    buckets,
    turns: stats.map(s => s.turns),
    timed: stats.map(s => s.timed),
    p50: stats.map(s => s.p50_ms),
    p90: stats.map(s => s.p90_ms),
    interrupted: stats.map(s => s.interrupted),
    interrupt_rate: stats.map(s => s.interrupt_rate),
    time,
    by_model,
    day_compare,
    current,
    previous: turnTotals(prevRows, q),
  };
}

// ----------------------------------------------------------------- errors

/** At most this many error groups have their own series; the rest are "other". */
const ERROR_GROUPS = 8;

function errorTotals(store: MockStore, q: Query, tz: string): ErrorTotals {
  const rows = store.scopedRows(q, tz);
  const cc = rows.filter(r => r.agent === 'claude-code');
  const apiRequests = cc.reduce((a, r) => a + (r.kind === 'message' ? r.requests + r.apiErrors : 0), 0);
  const apiErrors = cc.length ? cc.reduce((a, r) => a + r.apiErrors, 0) : null;
  const tools = toolTotals(toolRows(store, q, tz));
  return {
    api_requests: apiRequests,
    api_errors: apiErrors,
    api_error_rate: apiErrors != null && apiRequests >= MIN_RATE_SAMPLES ? (apiErrors / apiRequests) * 100 : null,
    tool_calls: tools.calls,
    tool_failures: tools.failures,
    tool_failure_rate: tools.rate,
  };
}

/** GET /stats/errors: the error list's failures by group and bucket, and the two rates. */
export function errorStats(store: MockStore, q: Query, bucket: string, tz: string): ErrorStats {
  const buckets = bucketStarts(q.from, q.to, bucket, tz);
  const groups = new Map<string, ErrorSeries>();
  const toolFails = buckets.map(() => 0);
  for (const f of store.failures(q, tz)) {
    const name = f.type === 'llm' ? f.error_type! : f.name;
    const key = `${f.type}:${name}`;
    let g = groups.get(key);
    if (!g) groups.set(key, (g = { key, type: f.type, kind: f.kind, name, values: buckets.map(() => 0), total: 0 }));
    const i = bucketIndex(buckets, f.ts);
    g.values[i]!++;
    g.total++;
    if (f.type === 'tool') toolFails[i]!++;
  }
  const sorted = [...groups.values()].sort((a, b) => b.total - a.total || (a.key < b.key ? -1 : 1));
  const series = sorted.slice(0, ERROR_GROUPS);
  const tail = sorted.slice(ERROR_GROUPS);
  if (tail.length) {
    series.push({ key: 'other', type: '', kind: '', name: 'other', values: buckets.map((_, i) => tail.reduce((a, g) => a + g.values[i]!, 0)), total: tail.reduce((a, g) => a + g.total, 0) });
  }
  const apiReq = buckets.map(() => 0), apiErr = buckets.map(() => 0), calls = buckets.map(() => 0);
  let cc = false;
  for (const r of store.scopedRows(q, tz)) {
    const i = bucketIndex(buckets, r.ts);
    if (r.agent === 'claude-code') {
      cc = true;
      if (r.kind === 'message') apiReq[i]! += r.requests + r.apiErrors;
      apiErr[i]! += r.apiErrors;
    }
    if (r.kind === 'message' && r.requests > 0) for (const d of TOOL_DEFS[r.agent]) calls[i]! += callsOf(r, d) * (1 - UNKNOWN_OUTCOME);
  }
  return {
    buckets,
    series,
    ...(tail.length ? { other: tail.map(g => g.name) } : {}),
    api_error_rate: buckets.map((_, i) => (cc && apiReq[i]! >= MIN_RATE_SAMPLES ? (apiErr[i]! / apiReq[i]!) * 100 : null)),
    tool_failure_rate: buckets.map((_, i) => {
      const n = Math.max(Math.round(calls[i]!), toolFails[i]!);
      return n >= MIN_RATE_SAMPLES ? (toolFails[i]! / n) * 100 : null;
    }),
    current: errorTotals(store, q, tz),
    previous: errorTotals(store, previousOf(q), tz),
  };
}

// ----------------------------------------------------------------- habits

const DAY = 86_400_000;
/** Share of each findings week's sessions compacted at least twice. */
const PRESSURE_SHARE = 0.16;

/** A stable number in [0, 100) for a session and a purpose. */
function pct(id: string, salt: string): number {
  return hash(salt + ':' + id) % 100;
}

/** Requests in a session: a few per turn. */
function sessionRequests(s: SessionRow): number {
  return s.turn_count * (3 + (hash('req:' + s.id) % 5));
}

/**
 * Sessions compacted at least twice: in each 7-day window counted back from
 * tomorrow (the findings page's windows), the same share of its sessions, so
 * the latest window always has some.
 */
function pressureSet(store: MockStore, tz: string): Set<string> {
  const tomorrow = addDays(startOfDay(Date.now(), tz), 1, tz);
  const all = store.sessionsIn({ from: 0, to: tomorrow }, tz);
  const weeks = new Map<number, SessionRow[]>();
  for (const s of all) {
    const k = Math.floor((tomorrow - s.started_at) / (7 * DAY));
    weeks.set(k, [...(weeks.get(k) ?? []), s]);
  }
  const out = new Set<string>();
  for (const list of weeks.values()) {
    const ranked = [...list].sort((a, b) => hash('pressure:' + a.id) - hash('pressure:' + b.id));
    for (const s of ranked.slice(0, Math.ceil(list.length * PRESSURE_SHARE))) out.add(s.id);
  }
  return out;
}

/** One window's sessions by what each detector found in them. */
export interface HabitDetail {
  window: HabitWindow;
  unverified: SessionRow[];
  unanchored: SessionRow[];
  pressure: SessionRow[];
  long: SessionRow[];
}

/** The windows of a period: 7-day steps back from its end when it is 14 days or longer, oldest first. */
export function habitWindows(from: number, to: number, tz: string): { from: number; to: number }[] {
  if (to - from < 14 * DAY - 2 * 3600_000) return [{ from, to }];
  const out: { from: number; to: number }[] = [];
  for (let end = to; ; ) {
    const start = addDays(end, -7, tz);
    if (start < from) break;
    out.unshift({ from: start, to: end });
    end = start;
  }
  return out;
}

export function habitDetails(store: MockStore, q: Query, tz: string): HabitDetail[] {
  // Agent and project narrow the top-level sessions; model and origin do not apply.
  const filter = { agent: q.agent, project_id: q.project_id };
  const pressure = pressureSet(store, tz);
  return habitWindows(q.from, q.to, tz).map(w => {
    const sessions = store.sessionsIn({ ...filter, from: w.from, to: w.to }, tz);
    const edits = sessions.filter(s => s.turn_count >= 4 && pct(s.id, 'edit') < 70);
    const unverified = edits.filter(s => pct(s.id, 'verify') < 44);
    const openers = sessions.filter(s => s.origin === 'human');
    const unanchored = openers.filter(s => pct(s.id, 'anchor') < 45);
    // Long means at or above the 95th percentile of the 90 days before the window ends.
    const past = store.sessionsIn({ ...filter, from: addDays(w.to, -90, tz), to: w.to }, tz).map(sessionRequests).sort((a, b) => a - b);
    const threshold = past.length ? past[Math.ceil(past.length * 0.95) - 1]! : 0;
    const long = threshold ? sessions.filter(s => sessionRequests(s) >= threshold) : [];
    const pressed = sessions.filter(s => pressure.has(s.id));
    return {
      window: {
        from: w.from,
        to: w.to,
        edit_sessions: edits.length,
        unverified_edits: unverified.length,
        unverified_share: edits.length ? (unverified.length / edits.length) * 100 : null,
        openers: openers.length,
        unanchored: unanchored.length,
        unanchored_share: openers.length ? (unanchored.length / openers.length) * 100 : null,
        sessions: sessions.length,
        pressure_sessions: pressed.length,
        long_sessions: long.length,
        long_threshold: threshold,
      },
      unverified,
      unanchored,
      pressure: pressed,
      long,
    };
  });
}

/** GET /stats/habits. */
export function habitStats(store: MockStore, q: Query, tz: string): Habits {
  return { windows: habitDetails(store, q, tz).map(d => d.window) };
}
