import { describe, expect, it, vi } from 'vitest';
import { GEN_MIN_TOKENS_CLAUDE, GEN_MIN_TOKENS_CODEX, MISS_CAUSES, TIME_PARTS } from '../src/lib/api-types';
import { MockStore, type Query } from './data';
import { findingsResult } from './findings';
import { cacheStats, contextStats, errorStats, habitStats, headSummary, limitStats, limitYield, modelStats, toolRows, turnStats } from './stats';
import { addDays, startOfDay } from './tz';

// The mock builds its sample back from Date.now(), and the checks below assume
// things that hold on most days but not all: a 5-hour window that was in use
// yesterday, shares inside a range every week. A fixed clock gives every run
// the same sample.
vi.hoisted(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(Date.UTC(2026, 10, 19, 6));
});

const tz = 'Asia/Shanghai';
const store = new MockStore();
const day = 86_400_000;
const to = Math.floor(Date.now() / day) * day + day;
const q: Query = { from: to - 30 * day, to };
const sum = (xs: number[]) => xs.reduce((a, x) => a + x, 0);
const share = (part: number, whole: number) => (part / whole) * 100;

describe('mock statistics', () => {
  it('splits cost by token class into parts that add up to the cost', () => {
    const cost = store.summary(q, tz).current.cost_usd;
    const rows = store.table(q, 'token_type', tz);
    expect(rows.map(r => r.key).sort()).toEqual(['cache_read', 'cache_write', 'input', 'output']);
    expect(sum(rows.map(r => r.cost_usd))).toBeCloseTo(cost, 6);
    expect(headSummary(store, q, tz).current.cost_usd).toBe(cost);
    const series = store.series(q, 'cost', 'token_type', 'day', '', tz);
    expect(sum(series.series.flatMap(x => x.values as number[]))).toBeCloseTo(cost, 6);
    // Shaped like real usage: Claude Code mostly cache, Codex a quarter uncached input.
    const of = (agent: string) => {
      const r = store.table({ ...q, agent }, 'token_type', tz);
      const total = sum(r.map(x => x.cost_usd));
      return Object.fromEntries(r.map(x => [x.key, share(x.cost_usd, total)]));
    };
    expect(of('claude-code').input).toBeLessThan(1.5);
    expect(of('claude-code').cache_read).toBeGreaterThan(35);
    expect(of('codex').input).toBeGreaterThan(20);
  });

  it('answers an empty scope with empty shapes', () => {
    const none = { ...q, agent: '__none__' };
    const c = cacheStats(store, none, 'day', tz);
    expect(c.miss.map(m => m.cause)).toEqual([...MISS_CAUSES]);
    expect(c.hit_rate.every(v => v == null)).toBe(true);
    expect(c.buckets.length).toBeGreaterThanOrEqual(30);
    expect(c.sessions).toEqual([]);
    const x = contextStats(store, none, 'day', tz);
    expect(x.bands.length).toBe(5);
    expect(x.start).toEqual([]);
    expect(x.current).toEqual({ requests: 0, p50: null, p90: null });
    expect(headSummary(store, none, tz).current.interrupt_rate).toBeNull();
  });

  it('has the shapes the page is built for', () => {
    const h = headSummary(store, q, tz).current;
    expect(h.interrupt_rate).toBeGreaterThan(5);
    expect(h.interrupt_rate).toBeLessThan(11);
    expect(h.tool_failure_rate).toBeGreaterThan(2.5);
    expect(h.tool_failure_rate).toBeLessThan(4.5);
    const c = cacheStats(store, q, 'day', tz);
    const rates = c.hit_rate.filter((v): v is number => v != null);
    expect(Math.max(...rates)).toBeGreaterThan(96);
    expect(Math.min(...rates)).toBeLessThan(93);
    const idleLong = c.miss.find(m => m.cause === 'rebuild_idle_long')!;
    expect(share(idleLong.cost_usd, c.current.miss_cost_usd)).toBeGreaterThan(20);
    expect(c.current.rebuild_extra_usd).toBeGreaterThan(0);
    expect(c.sessions.length).toBe(3);
    const x = contextStats(store, q, 'day', tz);
    expect(sum(x.bands.map(b => b.requests))).toBe(x.current.requests);
    expect(x.current.p50).toBeGreaterThan(140_000);
    expect(x.current.p90).toBeGreaterThan(400_000);
    const big = x.bands.filter(b => b.min >= 200_000);
    expect(share(sum(big.map(b => b.cost_usd)), sum(x.bands.map(b => b.cost_usd)))).toBeGreaterThan(share(sum(big.map(b => b.requests)), x.current.requests));
    expect(x.start.map(s => s.agent)).toEqual(['claude-code', 'codex']);
    // Hours without requests, or with fewer than 20, have no hit rate.
    const hourly = cacheStats(store, { from: to - 2 * day, to: to - day }, 'hour', tz);
    expect(hourly.hit_rate.some(v => v == null)).toBe(true);
  });

  it('answers the phase 2 endpoints for an empty scope', () => {
    const none = { ...q, agent: '__none__' };
    expect(modelStats(store, none, tz)).toEqual([]);
    expect(toolRows(store, none, tz)).toEqual([]);
    const tr = turnStats(store, none, 'day', tz);
    expect(tr.time.map(x => x.part)).toEqual([...TIME_PARTS]);
    expect(tr.by_model).toEqual([]);
    expect(tr.current.p50_ms).toBeNull();
    const e = errorStats(store, none, 'day', tz);
    expect(e.series).toEqual([]);
    expect(e.current.api_errors).toBeNull();
    expect(habitStats(store, none, tz).windows.every(w => w.sessions === 0 && w.unverified_share === null)).toBe(true);
  });

  it('agrees across endpoints: heads, turns, tools, errors', () => {
    for (const scope of [q, { ...q, agent: 'codex' }, { ...q, origin: 'automation' }, { ...q, project_id: 2 }]) {
      const h = headSummary(store, scope, tz).current;
      const tr = turnStats(store, scope, 'day', tz);
      expect([h.waited_turns, h.turn_timed, h.turn_p50_ms, h.turn_p90_ms, h.interrupted_turns, h.interrupt_rate]).toEqual([
        tr.current.turns, tr.current.timed, tr.current.p50_ms, tr.current.p90_ms, tr.current.interrupted, tr.current.interrupt_rate,
      ]);
      const tools = toolRows(store, scope, tz);
      expect(h.tool_calls).toBe(sum(tools.map(t => t.outcomes)));
      expect(h.tool_failures).toBe(sum(tools.map(t => t.failures)));
      const e = errorStats(store, scope, 'day', tz);
      expect([e.current.tool_calls, e.current.tool_failures]).toEqual([h.tool_calls, h.tool_failures]);
      // The error series add up to the error groups, which add up to API errors plus failed calls.
      const groups = store.errorGroups(scope, tz);
      expect(sum(e.series.map(x => x.total))).toBe(groups.total);
      expect(groups.total).toBe((e.current.api_errors ?? 0) + e.current.tool_failures);
      for (const x of e.series) expect(sum(x.values)).toBe(x.total);
      // Each bucket's parts are its timed turns' time; the totals are the series' sums.
      expect(TIME_PARTS.map(p => tr.current[`${p}_ms` as const])).toEqual(tr.time.map(x => x.total_ms));
      expect(sum(tr.by_model.map(m => m.current.turns))).toBe(tr.current.turns);
      expect(tr.by_model.every((m, i) => i === 0 || tr.by_model[i - 1]!.current.timed >= m.current.timed)).toBe(true);
      expect(tr.day_compare).toEqual({ current_from: to - day, current_to: to, previous_from: to - 2 * day, previous_to: to - day });
      for (const t of tools) expect(t.loop_failures).toBeLessThanOrEqual(t.failures);
    }
    // For a local-midnight-aligned range, each model's day_current/day_previous match the last two daily buckets.
    const localTo = addDays(startOfDay(Date.now(), tz), 1, tz);
    const localTr = turnStats(store, { from: addDays(localTo, -7, tz), to: localTo }, 'day', tz);
    expect(localTr.day_compare).toEqual({
      current_from: addDays(localTo, -1, tz),
      current_to: localTo,
      previous_from: addDays(localTo, -2, tz),
      previous_to: addDays(localTo, -1, tz),
    });
    const bn = localTr.buckets.length;
    for (const m of localTr.by_model) {
      expect(m.day_current_p50_ms).toBe(m.p50[bn - 1]);
      expect(m.day_previous_p50_ms).toBe(m.p50[bn - 2]);
    }
    // For a sub-day range, day_compare shifts [from, to) back 24 hours.
    const subTo = localTo - 6 * 3600_000, subFrom = subTo - 6 * 3600_000;
    const subTr = turnStats(store, { from: subFrom, to: subTo }, '15m', tz);
    expect(subTr.day_compare).toEqual({ current_from: subFrom, current_to: subTo, previous_from: subFrom - day, previous_to: subTo - day });
    expect(errorStats(store, { ...q, agent: 'codex' }, 'day', tz).current.api_errors).toBeNull();
    // Every failure belongs to a real session of its agent, so its link opens.
    const ids = new Set(store.sessionsIn({ from: 0, to: to + day }, tz).map(s => s.id + s.agent));
    expect(store.failures(q, tz).every(f => ids.has(f.session_id + f.agent))).toBe(true);
  });

  it('has the phase 2 shapes the page is built for', () => {
    const tools = toolRows(store, q, tz);
    const bash = tools.find(t => t.agent === 'claude-code' && t.name === 'Bash')!;
    const exec = tools.find(t => t.agent === 'codex' && t.name === 'exec')!;
    expect(tools.length).toBeGreaterThan(15);
    expect(bash.failure_rate).toBeGreaterThan(1.8);
    expect(bash.failure_rate).toBeLessThan(3.2);
    expect(bash.large_results).toBeGreaterThan(0);
    expect(exec.large_results).toBeGreaterThan(bash.large_results);
    expect(tools.some(t => t.name === 'AskUserQuestion')).toBe(true);
    const parts = turnStats(store, q, 'day', tz).current;
    const all = parts.wait_ms + parts.model_ms + parts.tool_ms + parts.ask_ms + parts.other_ms;
    expect(share(parts.wait_ms + parts.model_ms, all)).toBeGreaterThan(50);
    expect(share(parts.tool_ms, all)).toBeGreaterThan(25);
    // Hours with fewer than 20 turns have no interrupt rate.
    expect(turnStats(store, { from: to - 2 * day, to: to - day }, 'hour', tz).interrupt_rate.some(v => v == null)).toBe(true);
    const keys = errorStats(store, q, 'day', tz).series.map(x => x.key);
    expect(keys).toContain('llm:rate_limit');
    expect(keys).toContain('llm:server_error');
    expect(keys).toContain('tool:Bash');
    const models = modelStats(store, q, tz);
    expect(models.some(m => m.effort === '')).toBe(true);
    expect(models.every((m, i) => i === 0 || models[i - 1]!.cost_usd >= m.cost_usd)).toBe(true);
  });

  it('derives time to first token and generation speed for both agents', () => {
    const byName = store.spans(q, 'name', tz).spans;
    const claude = byName.filter(r => r.type === 'llm' && r.name.startsWith('claude-'));
    const gpt = byName.filter(r => r.type === 'llm' && r.name.startsWith('gpt-'));
    expect(claude.length).toBeGreaterThanOrEqual(3);
    expect(gpt.length).toBeGreaterThanOrEqual(2);
    for (const r of claude) {
      // About seven in ten requests start with thinking; most of those have at least 200 output tokens, so a timed generation stretch.
      expect(share(r.ttft_timed, r.count)).toBeGreaterThan(60);
      expect(share(r.ttft_timed, r.count)).toBeLessThan(80);
      expect(r.gen_timed).toBeGreaterThan(0);
      expect(r.gen_timed).toBeLessThanOrEqual(r.ttft_timed);
      expect(share(r.gen_timed, r.ttft_timed)).toBeGreaterThan(75);
      expect(r.gen_tps).toBeGreaterThanOrEqual(60);
      expect(r.gen_tps).toBeLessThanOrEqual(200);
      expect(r.ttft_p50_ms).toBeLessThan(r.p50_ms!);
    }
    // Codex: time to first token for about three in ten requests (non-reasoning or summary reasoning); generation speed from replies of at least 50 tokens.
    for (const r of gpt) {
      expect(share(r.ttft_timed, r.count)).toBeGreaterThan(20);
      expect(share(r.ttft_timed, r.count)).toBeLessThan(40);
      expect(r.ttft_p50_ms).toBeGreaterThan(500);
      expect(r.ttft_p50_ms).toBeLessThan(r.p50_ms!);
      expect(share(r.gen_timed, r.count)).toBeGreaterThan(15);
      expect(share(r.gen_timed, r.count)).toBeLessThan(30);
      expect(r.gen_tps).toBeGreaterThanOrEqual(50);
      expect(r.gen_tps).toBeLessThanOrEqual(75);
    }
    // Tools have neither.
    for (const r of byName.filter(r => r.type === 'tool')) expect([r.ttft_timed, r.ttft_p50_ms, r.gen_timed, r.gen_tps]).toEqual([0, null, 0, null]);
    const llm = store.spans(q, 'type', tz).spans.find(r => r.key === 'llm')!;
    expect(llm.ttft_p50_ms).toBeGreaterThan(1200);
    expect(llm.ttft_p50_ms).toBeLessThan(3000);
    expect(llm.ttft_timed).toBe(sum([...claude, ...gpt].map(r => r.ttft_timed)));
    expect(llm.gen_timed).toBe(sum([...claude, ...gpt].map(r => r.gen_timed)));
    expect(llm.gen_tps).toBeGreaterThanOrEqual(60);
    expect([GEN_MIN_TOKENS_CLAUDE, GEN_MIN_TOKENS_CODEX]).toEqual([200, 50]);
    const codex = store.spans({ ...q, agent: 'codex' }, 'type', tz).spans.find(r => r.key === 'llm')!;
    expect(codex.ttft_timed).toBe(sum(gpt.map(r => r.ttft_timed)));
    expect(codex.ttft_p50_ms).toBeGreaterThan(800);
    expect(codex.ttft_p50_ms).toBeLessThan(3000);
    expect(codex.gen_timed).toBe(sum(gpt.map(r => r.gen_timed)));
    expect(codex.gen_tps).toBeGreaterThanOrEqual(50);
    expect(codex.gen_tps).toBeLessThanOrEqual(75);

    // The context bands count the same requests, and larger input waits longer.
    const x = contextStats(store, q, 'day', tz);
    expect(sum(x.bands.map(b => b.ttft_timed))).toBe(llm.ttft_timed);
    for (const b of x.bands) expect(b.ttft_timed).toBeLessThanOrEqual(b.requests);
    const medians = x.bands.map(b => b.ttft_p50_ms!);
    expect(medians.every((v, i) => v != null && (i === 0 || medians[i - 1]! < v))).toBe(true);
    const cx = contextStats(store, { ...q, agent: 'codex' }, 'day', tz);
    expect(sum(cx.bands.map(b => b.ttft_timed))).toBe(codex.ttft_timed);
    expect(cx.bands.some(b => b.ttft_p50_ms != null)).toBe(true);

    // Waiting for the first token is carved out of model time, so the five parts still add up.
    for (const scope of [q, { ...q, agent: 'codex' }, { ...q, model: 'claude-haiku-5-5' }]) {
      const tr = turnStats(store, scope, 'day', tz);
      expect(tr.time.map(p => p.part)).toEqual([...TIME_PARTS]);
      for (const p of tr.time) expect(sum(p.values)).toBe(p.total_ms);
      expect(TIME_PARTS.map(p => tr.current[`${p}_ms` as const])).toEqual(tr.time.map(p => p.total_ms));
    }
    const cur = turnStats(store, q, 'day', tz).current;
    expect(cur.wait_ms).toBeGreaterThan(0);
    expect(cur.wait_ms).toBeLessThan(cur.model_ms);
    const cxCur = turnStats(store, { ...q, agent: 'codex' }, 'day', tz).current;
    expect(cxCur.wait_ms).toBeGreaterThan(0);
    expect(cxCur.wait_ms).toBeLessThan(cxCur.model_ms);

    // A turn's trace gives about seven in ten Claude Code requests and three in ten Codex requests a time to first token, below their duration.
    const traced = (agent: string) =>
      store
        .sessionsIn({ ...q, agent }, tz)
        .slice(0, 40)
        .flatMap(s => store.session(s.id, tz)!.turns.slice(0, 3).flatMap(t => store.turnSpans(t.id, tz)))
        .filter(s => s.type === 'llm' && s.ok);
    const cc = traced('claude-code');
    expect(cc.length).toBeGreaterThan(50);
    expect(share(cc.filter(s => s.ttft_ms != null).length, cc.length)).toBeGreaterThan(55);
    expect(share(cc.filter(s => s.ttft_ms != null).length, cc.length)).toBeLessThan(85);
    expect(cc.every(s => s.ttft_ms == null || s.ttft_ms < s.duration_ms!)).toBe(true);
    const cxTraced = traced('codex');
    expect(cxTraced.length).toBeGreaterThan(30);
    expect(share(cxTraced.filter(s => s.ttft_ms != null).length, cxTraced.length)).toBeGreaterThan(15);
    expect(share(cxTraced.filter(s => s.ttft_ms != null).length, cxTraced.length)).toBeLessThan(45);
    expect(cxTraced.every(s => s.ttft_ms == null || s.ttft_ms < s.duration_ms!)).toBe(true);
  });

  it('draws the plan-limit windows, Claude Code\'s only from when they start', () => {
    const l = limitStats(q, 'day', tz);
    expect(l.series.map(x => `${x.agent}:${x.window_minutes}`)).toEqual(['claude-code:300', 'claude-code:10080', 'codex:10080']);
    for (const x of l.series) {
      expect(x.used.length).toBe(l.buckets.length);
      const known = x.used.filter((v): v is number => v != null);
      expect(known.every(v => v >= 0)).toBe(true);
      expect(x.max).toBe(Math.max(...known));
      expect(x.total).toBe(known.reduce((a, b) => a + b, 0));
    }
    // Claude Code's readings begin inside the 30 days, so its first days are blank.
    const cc = l.series[0]!;
    expect(cc.first).toBeGreaterThan(q.from);
    expect(cc.used[0]).toBeNull();
    expect(l.series[2]!.first).toBeLessThan(q.from);
    // The 5-hour window resets, leaving blank hours.
    const hourly = limitStats({ from: to - 2 * day, to: to - day }, 'hour', tz);
    expect(hourly.buckets.length).toBe(24);
    const fiveHour = hourly.series.find(x => x.agent === 'claude-code' && x.window_minutes === 300);
    expect(fiveHour!.used.some(v => v == null)).toBe(true);
    expect(limitStats({ ...q, agent: 'codex' }, 'day', tz).series.map(x => x.agent)).toEqual(['codex']);
    expect(limitStats({ ...q, agent: '__none__' }, 'day', tz).series).toEqual([]);
  });

  it('says what 1% of weekly quota buys, per model and per cycle', () => {
    const y = limitYield(q, tz);
    expect(y.windows.map(w => w.agent)).toEqual(['claude-code', 'codex']);
    for (const w of y.windows) {
      expect(w.window_minutes).toBe(10080);
      expect(w.models.map(r => r.segments)).toEqual([...w.models.map(r => r.segments)].sort((a, b) => b - a));
      expect(w.segments).toBe(w.models.reduce((a, r) => a + r.segments, 0) + w.mixed + w.no_local);
      for (const c of w.cycles) {
        expect(c.resets_at - c.start).toBe(7 * day);
        for (const r of c.models) expect(w.models.some(x => x.model === r.model)).toBe(true);
      }
      for (const r of w.models) expect(r.tokens_p25 <= r.tokens && r.tokens <= r.tokens_p75 && r.uncached < r.tokens && r.output < r.uncached).toBe(true);
    }
    // The model without a price has no cost.
    const codex = y.windows[1]!;
    expect(codex.models.find(r => r.model === 'gpt-6.2-preview')?.cost_usd).toBeNull();
    expect(codex.models.find(r => r.model === 'gpt-6.1-sol')?.cost_usd).toBeGreaterThan(0);
    expect(codex.cycles.length).toBeGreaterThan(2);
    expect(limitYield({ ...q, agent: 'codex' }, tz).windows.map(w => w.agent)).toEqual(['codex']);
    expect(limitYield({ ...q, agent: '__none__' }, tz).windows).toEqual([]);
  });

  it('gives the findings the numbers the blocks show for the last 7 days', () => {
    const now = Date.now();
    const end = addDays(startOfDay(now, tz), 1, tz);
    const week = { from: addDays(end, -7, tz), to: end };
    const f = findingsResult(store, now, tz, false);
    const of = (id: string) => f.findings.find(x => x.id === id)!;
    const [w] = habitStats(store, week, tz).windows;
    expect(of('unverified_edits').params).toMatchObject({ count: w!.unverified_edits, total: w!.edit_sessions, share: w!.unverified_share });
    expect(of('unverified_edits').metric.values.at(-1)).toBe(w!.unverified_share);
    expect(of('opener_without_anchor').metric.values.at(-1)).toBe(w!.unanchored_share);
    expect(of('context_pressure').params.count).toBe(w!.pressure_sessions);
    const tools = toolRows(store, week, tz);
    expect(of('tool_failure_loop').params.failures).toBe(sum(tools.map(t => t.loop_failures)));
    expect(of('tool_failure_loop').params.count).toBeGreaterThan(0);
    expect(of('large_command_output').params.count).toBe(tools.find(t => t.agent === 'claude-code' && t.name === 'Bash')!.large_results);
    // The sample keeps every state the findings page groups by.
    expect(f.findings.map(x => x.state).sort()).toEqual(['adopted', 'ignored', 'improved', 'improved', 'new', 'new', 'new', 'new', 'new', 'not_improved']);
    // Shares in the ranges the page is drawn for.
    for (const x of habitStats(store, { from: addDays(end, -28, tz), to: end }, tz).windows) {
      expect(x.unverified_share).toBeGreaterThan(20);
      expect(x.unverified_share).toBeLessThan(70);
      expect(x.unanchored_share).toBeGreaterThan(15);
      expect(x.unanchored_share).toBeLessThan(60);
    }
  });
});
