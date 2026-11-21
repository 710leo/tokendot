// Sample findings covering every detector, every state and the good patterns.
// Decisions live in memory so the page's buttons work in dev and e2e; the
// state of each finding is derived from them as implementation-plan.md §13.1 says.
// The detectors the statistics page also shows (habits, failure loops, large
// command output) take their numbers from the same mock code as its blocks,
// window by window, so the two pages agree.
import type { DetectorId, Finding, FindingEvidence, FindingsResult, GoodPattern, SessionRow } from '../src/lib/api-types';
import type { MockStore } from './data';
import { bashLarge, habitDetails, type HabitDetail } from './stats';
import { addDays, startOfDay } from './tz';

const DAY = 86_400_000;

interface Seed {
  id: DetectorId;
  category: Finding['category'];
  hit: boolean;
  metric: Finding['metric'];
  impact: Finding['impact'];
  params: Record<string, number>;
  labels?: Record<string, string>;
  evidence: number;
  /** Evidence value and label generator. */
  value?: (i: number) => [number, string];
}

interface Decision {
  state: 'adopted' | 'ignored';
  adoptedAt: number;
  baseline: number | null;
  reason: string;
}

const none = { kind: 'none' as const, usd: 0, low: 0, high: 0 };

const SEEDS: Seed[] = [
  { id: 'cache_rebuild', category: 'cost', hit: true, metric: { unit: 'count', values: [3, 5, 4, 6] }, impact: { kind: 'confirmed', usd: 16.2, low: 0, high: 0 }, params: { count: 6, long: 4, short: 2, tokens: 2_140_000 }, evidence: 5, value: i => [520_000 - i * 61_000, ''] },
  { id: 'premium_readonly', category: 'cost', hit: true, metric: { unit: 'percent', values: [41, 38, 36, 34] }, impact: { kind: 'estimated', usd: 0, low: 11.24, high: 28.1 }, params: { count: 34, share: 34, cost: 112.4 }, labels: { model: 'claude-opus-5-5' }, evidence: 3, value: i => [9.8 - i * 2.1, ''] },
  { id: 'advisor_cost', category: 'cost', hit: true, metric: { unit: 'percent', values: [null, 7, 8, 9] }, impact: none, params: { share: 9, cost: 237, calls: 250, avg_input: 189_500 }, labels: { model: 'claude-opus-5-5' }, evidence: 3, value: i => [41.2 - i * 9.5, ''] },
  { id: 'unverified_edits', category: 'quality', hit: true, metric: { unit: 'percent', values: [48, 52, 55, 57] }, impact: none, params: { count: 12, total: 21, share: 57 }, evidence: 4, value: i => [14 - i * 3, ''] },
  { id: 'tool_failure_loop', category: 'reliability', hit: true, metric: { unit: 'count', values: [0, 1, 0, 2] }, impact: none, params: { count: 2, failures: 9 }, evidence: 2, value: i => [5 - i, 'Bash'] },
  { id: 'opener_without_anchor', category: 'collaboration', hit: true, metric: { unit: 'percent', values: [44, 46, 39, 31] }, impact: none, params: { count: 9, total: 29, share: 31 }, evidence: 2 },
  { id: 'context_pressure', category: 'cost', hit: true, metric: { unit: 'count', values: [3, 4, 3, 4] }, impact: none, params: { count: 4 }, evidence: 2, value: i => [3 - i, ''] },
  { id: 'large_command_output', category: 'cost', hit: false, metric: { unit: 'count', values: [14, 9, 3, 2] }, impact: none, params: { count: 2, chars: 61_000 }, evidence: 1, value: () => [38_400, 'Bash'] },
  { id: 'rate_limited', category: 'reliability', hit: false, metric: { unit: 'count', values: [8, 2, 0, 0] }, impact: none, params: { count: 0 }, evidence: 0 },
  { id: 'long_sessions', category: 'cost', hit: true, metric: { unit: 'count', values: [1, 0, 1, 2] }, impact: none, params: { count: 2, threshold: 412 }, evidence: 2, value: i => [688 - i * 150, ''] },
];

const GOOD: GoodPattern[] = [
  { id: 'verified_edits', params: { total: 9, share: 11 } },
  { id: 'anchored_openers', params: { total: 31, share: 16 } },
  { id: 'no_failure_loops', params: { calls: 1840 } },
  { id: 'no_cache_rebuilds', params: { sessions: 7 } },
];

function initialDecisions(now: number): Map<DetectorId, Decision> {
  return new Map<DetectorId, Decision>([
    ['opener_without_anchor', { state: 'adopted', adoptedAt: now - 3 * DAY, baseline: 46, reason: '' }],
    ['context_pressure', { state: 'adopted', adoptedAt: now - 12 * DAY, baseline: 3, reason: '' }],
    ['large_command_output', { state: 'adopted', adoptedAt: now - 20 * DAY, baseline: 14, reason: '' }],
    ['rate_limited', { state: 'adopted', adoptedAt: now - 16 * DAY, baseline: 8, reason: '' }],
    ['long_sessions', { state: 'ignored', adoptedAt: 0, baseline: null, reason: '长任务本来就要这样跑' }],
  ]);
}

let decisions: Map<DetectorId, Decision> | null = null;

export function resetFindings(): void {
  decisions = null;
}

function stateOf(s: Seed, d: Decision | undefined, now: number): Finding['state'] | null {
  if (!d) return s.hit ? 'new' : null;
  if (d.state === 'ignored') return 'ignored';
  if (now - d.adoptedAt < 7 * DAY) return 'adopted';
  const cur = s.metric.values[s.metric.values.length - 1] ?? 0;
  const base = d.baseline ?? 0;
  return (base === 0 ? cur === 0 : cur <= base * 0.8) ? 'improved' : 'not_improved';
}

export function findingsResult(store: MockStore, now: number, tz: string, empty: boolean): FindingsResult {
  decisions ??= initialDecisions(now);
  const to = addDays(startOfDay(now, tz), 1, tz);
  const from = addDays(to, -7, tz);
  if (empty) return { from, to, findings: [], good: [] };
  const sessions = store.sessionsBetween(from, to, tz);
  const live = liveSeeds(store, to, tz);
  const findings: Finding[] = [];
  SEEDS.forEach((seed, si) => {
    const s = { ...seed, ...live.get(seed.id) };
    const d = decisions!.get(s.id);
    const state = stateOf(s, d, now);
    if (!state) return;
    const evidence: FindingEvidence[] = [];
    const pool = s.sessions?.length ? s.sessions : sessions;
    for (let i = 0; i < s.evidence && pool.length; i++) {
      const x = pool[s.sessions?.length ? i % pool.length : (si * 7 + i * 5) % pool.length]!;
      const [value, label] = s.value ? s.value(i) : [0, ''];
      evidence.push({
        session_id: x.id,
        title: x.title,
        project: x.project,
        ts: Math.min(now, x.started_at + (i + 1) * 9 * 60_000),
        turn: s.id === 'opener_without_anchor' && i === 0 ? 1 : Math.min(x.turn_count, 1 + ((si + i * 3) % x.turn_count)),
        value,
        label,
      });
    }
    findings.push({
      id: s.id,
      category: s.category,
      state,
      hit: s.hit,
      metric: s.metric,
      impact: s.impact,
      params: s.params,
      labels: s.labels ?? {},
      evidence,
      adopted_at: d?.state === 'adopted' ? d.adoptedAt : 0,
      baseline: d?.state === 'adopted' ? d.baseline : null,
      reason: d?.state === 'ignored' ? d.reason : '',
    });
  });
  return { from, to, findings, good: GOOD };
}

/** What a detector computed over the four windows before `to`, replacing a seed's sample numbers. */
type Live = Partial<Pick<Seed, 'metric' | 'params' | 'value'>> & { sessions?: SessionRow[] };

function liveSeeds(store: MockStore, to: number, tz: string): Map<DetectorId, Live> {
  const details = habitDetails(store, { from: addDays(to, -28, tz), to }, tz);
  const last: HabitDetail = details[details.length - 1]!;
  const w = last.window;
  const percent = (f: (d: HabitDetail) => number | null) => ({ unit: 'percent' as const, values: details.map(f) });
  const count = (f: (d: HabitDetail) => number) => ({ unit: 'count' as const, values: details.map(f) });
  const out = new Map<DetectorId, Live>([
    ['unverified_edits', { metric: percent(d => d.window.unverified_share), params: { count: w.unverified_edits, total: w.edit_sessions, share: w.unverified_share ?? 0 }, sessions: last.unverified }],
    ['opener_without_anchor', { metric: percent(d => d.window.unanchored_share), params: { count: w.unanchored, total: w.openers, share: w.unanchored_share ?? 0 }, sessions: last.unanchored }],
    ['context_pressure', { metric: count(d => d.window.pressure_sessions), params: { count: w.pressure_sessions }, sessions: last.pressure }],
    ['long_sessions', { metric: count(d => d.window.long_sessions), params: { count: w.long_sessions, threshold: w.long_threshold }, sessions: last.long }],
  ]);
  // Failure loops and large Bash output, window by window, as the tools block counts them.
  const loops = details.map(d => store.scopedRows({ from: d.window.from, to: d.window.to }, tz).filter(r => r.loop));
  const latest = loops[loops.length - 1]!;
  out.set('tool_failure_loop', {
    metric: { unit: 'count', values: loops.map(l => l.length) },
    params: { count: latest.length, failures: latest.reduce((a, r) => a + r.loop!.failures, 0) },
    value: i => (latest.length ? [latest[i % latest.length]!.loop!.failures, latest[i % latest.length]!.loop!.tool] : [0, '']),
  });
  const large = details.map(d => bashLarge(store, { from: d.window.from, to: d.window.to }, tz));
  out.set('large_command_output', { metric: { unit: 'count', values: large.map(l => l.count) }, params: { count: large[large.length - 1]!.count, chars: large[large.length - 1]!.chars } });
  return out;
}

/** POST /findings/{id}/state. Returns an error message for a bad request. */
export function setFindingState(id: string, body: { state?: string; reason?: string }, now: number, latest?: number | null): string | null {
  decisions ??= initialDecisions(now);
  const seed = SEEDS.find(s => s.id === id);
  if (!seed) return 'unknown finding: ' + id;
  switch (body.state) {
    case 'adopted':
      decisions.set(seed.id, { state: 'adopted', adoptedAt: now, baseline: latest !== undefined ? latest : (seed.metric.values[seed.metric.values.length - 1] ?? 0), reason: '' });
      return null;
    case 'ignored':
      decisions.set(seed.id, { state: 'ignored', adoptedAt: 0, baseline: null, reason: (body.reason ?? '').slice(0, 500) });
      return null;
    case 'new':
      decisions.delete(seed.id);
      return null;
    default:
      return 'state must be adopted, ignored or new';
  }
}
