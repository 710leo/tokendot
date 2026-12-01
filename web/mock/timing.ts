// Request sizes, time to first token and generation speed of the mock's rows
// (implementation-plan.md §16.13, §16.14, §16.17). Claude Code requests that
// start with thinking have a time to first token (about seven in ten), and
// Codex requests without reasoning or with reasoning summaries have one (about
// three in ten); both grow with the input. Both agents have a timed generation
// stretch: most of Claude Code's requests with a time to first token, and the
// Codex requests with a reply of at least 50 tokens. Everything is drawn from
// hashes of the rows, so adding these numbers shifts none of the data
// generated before them.
import type { SpanRow } from '../src/lib/api-types';
import type { Row } from './data';
import { hash } from './hash';

/**
 * Request sizes around a row's mean input side: ten slices of a log-normal
 * spread (sigma 0.8), so the median sits well below the mean and the top
 * tenth reaches about 2.8 times the median.
 */
const SPREAD = (() => {
  const z = [-1.645, -1.036, -0.674, -0.385, -0.126, 0.126, 0.385, 0.674, 1.036, 1.645];
  const m = z.map(x => Math.exp(0.8 * x));
  const mean = m.reduce((a, x) => a + x, 0) / m.length;
  return m.map(x => x / mean);
})();

export interface Slice {
  size: number;
  requests: number;
  cost: number;
  /** Requests of the slice with a time to first token, and that time. */
  timed: number;
  ttft: number | null;
}

/** The wait before the first token of each model at 180K tokens of input, ms. */
const TTFT_BASE: Record<string, number> = {
  'claude-opus-5-5': 2400, 'claude-fable-5-2': 2800, 'claude-haiku-5-5': 900, 'claude-sonnet-5': 1700,
  'gpt-6.1-sol': 1700, 'gpt-6.2-preview': 1600, 'gpt-6.1-mini': 1100,
};
/** Tokens per second of the timed generation stretch: Claude Code's output after the first token, Codex's reply text. */
const GEN_TPS: Record<string, number> = {
  'claude-opus-5-5': 86, 'claude-fable-5-2': 72, 'claude-haiku-5-5': 176, 'claude-sonnet-5': 124,
  'gpt-6.1-sol': 55, 'gpt-6.2-preview': 63, 'gpt-6.1-mini': 68,
};

/** A stable number in [0, 1) for a row and a purpose. */
function unit(r: Row, salt: string): number {
  return (hash(`${salt}:${r.ts}:${r.model}:${r.origin}:${r.project}`) % 10_000) / 10_000;
}

/** The time to first token of a request of this model and input size; null for a model that has none. */
export function ttftAt(model: string, size: number): number | null {
  const base = TTFT_BASE[model];
  // A fixed part (queueing, the request itself) and a part that grows with the input.
  return base == null ? null : Math.max(300, Math.round(base * (0.25 + 0.75 * Math.sqrt(Math.max(size, 1) / 180_000))));
}

/** The share of a row's requests that yield a time to first token: 64%–76% for Claude Code, 26%–36% for Codex. */
export function ttftShare(r: Row): number {
  if (TTFT_BASE[r.model] == null) return 0;
  return r.agent === 'codex' ? 0.26 + 0.10 * unit(r, 'ttft-share') : 0.64 + 0.12 * unit(r, 'ttft-share');
}

/** A row's generation speed, varied a little per row; null for a model the mock gives none. */
export function genTps(r: Row): number | null {
  const v = GEN_TPS[r.model];
  return v == null ? null : v * (0.92 + 0.16 * unit(r, 'gen-tps'));
}

/**
 * A row's requests with a timed generation stretch. Claude Code: of those with
 * a time to first token, the ones with at least 200 output tokens, 78% to 92%.
 * Codex: of all, replies or non-reasoning outputs of at least 50 tokens, 15% to 30%.
 */
function genTimed(r: Row, ttftTimed: number): number {
  const [base, share] = r.agent === 'codex' ? [r.requests, 0.15 + 0.15 * unit(r, 'gen-share')] : [ttftTimed, 0.78 + 0.14 * unit(r, 'gen-share')];
  return Math.min(base, Math.floor(base * share + unit(r, 'gen-n')));
}

/** A row's requests as slices of one size each. Larger requests carry more of the cost and wait longer for the first token. */
export function slices(r: Row): Slice[] {
  const side = r.tokens.input + r.tokens.cache_read + r.tokens.cache_write;
  if (!side) return [];
  const mean = side / r.requests;
  const base = Math.floor(r.requests / SPREAD.length);
  const extra = r.requests % SPREAD.length;
  const first = hash(`slice:${r.ts}:${r.model}:${r.project}`) % SPREAD.length;
  const counts = SPREAD.map((_, k) => base + ((k - first + SPREAD.length) % SPREAD.length < extra ? 1 : 0));
  const weight = counts.reduce((a, n, k) => a + n * SPREAD[k]!, 0);
  const share = ttftShare(r);
  return counts.flatMap((n, k) => {
    if (!n) return [];
    const size = mean * SPREAD[k]!;
    const ttft = ttftAt(r.model, size);
    // Whole requests: the fraction left over goes to a slice by a stable draw, so no share is lost to rounding.
    const timed = ttft == null ? 0 : Math.floor(n * share + unit(r, 'ttft-slice' + k));
    return [{ size, requests: n, cost: r.cost * (0.75 * ((n * SPREAD[k]!) / weight) + 0.25 * (n / r.requests)), timed: Math.min(timed, n), ttft }];
  });
}

/** The median of values weighted by counts; null when the counts add up to nothing. */
export function weightedMedian(xs: { v: number; n: number }[]): number | null {
  const sorted = xs.filter(x => x.n > 0).sort((a, b) => a.v - b.v);
  const n = sorted.reduce((a, x) => a + x.n, 0);
  if (!n) return null;
  let acc = 0;
  for (const x of sorted) if ((acc += x.n) >= n / 2) return x.v;
  return sorted[sorted.length - 1]!.v;
}

/**
 * What the span table shows for a group of rows' requests: requests with a
 * time to first token and its median, requests with a timed generation stretch
 * and the generation speed.
 */
export function requestTiming(rows: Row[]): Pick<SpanRow, 'ttft_timed' | 'ttft_p50_ms' | 'gen_timed' | 'gen_tps'> {
  const ttft: { v: number; n: number }[] = [];
  const gen: { v: number; n: number }[] = [];
  let timed = 0, genN = 0;
  for (const r of rows) {
    let rowTimed = 0;
    for (const s of slices(r)) {
      if (s.ttft == null || !s.timed) continue;
      rowTimed += s.timed;
      ttft.push({ v: s.ttft, n: s.timed });
    }
    timed += rowTimed;
    const g = genTps(r);
    const n = g == null ? 0 : genTimed(r, rowTimed);
    if (g == null || !n) continue;
    genN += n;
    gen.push({ v: g, n });
  }
  const p50 = weightedMedian(ttft);
  const tps = weightedMedian(gen);
  return { ttft_timed: timed, ttft_p50_ms: p50 == null ? null : Math.round(p50), gen_timed: genN, gen_tps: tps == null ? null : Math.round(tps * 10) / 10 };
}

/**
 * The time to first token of one request in a turn's trace: about seven in
 * ten Claude Code requests and three in ten Codex requests have one, below
 * their duration.
 */
export function spanTtft(model: string, input: number, spanId: string, durationMs: number | null): number | undefined {
  const at = ttftAt(model, input);
  const h = hash('span-ttft:' + spanId);
  const limit = model.startsWith('gpt-') ? 30 : 70;
  if (at == null || durationMs == null || h % 100 >= limit) return undefined;
  return Math.max(200, Math.min(Math.round(at * (0.7 + 0.6 * ((h >>> 8) % 1000) / 1000)), Math.round(durationMs * 0.8)));
}
