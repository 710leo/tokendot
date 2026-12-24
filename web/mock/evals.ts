// The evals endpoints and /cli for the mock API: two sets made from the sample
// sessions, a finished run, one that stopped at its cap, and a run on a timer
// when the interface starts one. `?evals=none` is a first visit: nothing
// installed, allowed or made yet.
import type {
  Agent, CLIStatus, EvalBlind, EvalCandidateList, EvalCell, EvalCheck, EvalChoice, EvalContestant, EvalCoverage, EvalEstimate, EvalHistory, EvalPair, EvalResultRow, EvalResults,
  EvalReview, EvalRun, EvalSession, EvalSessionList, EvalSet, EvalSize, EvalStatus, EvalTask, EvalTaskResult, EvalTaskText, EvalTier, EvalTierResult, EvalVerdict, EvalWinner, SessionRow,
} from '../src/lib/api-types';
import { EVAL_SIZES, EVAL_TIERS } from '../src/lib/api-types';
import type { MockStore } from './data';
import { hash } from './hash';
import { settings } from './settings';

export type EvalsMode = 'normal' | 'none';
type Reply = { code: number; body: unknown };
const ok = (body: unknown): Reply => ({ code: 200, body });
const err = (code: number, name: string, message: string): Reply => ({ code, body: { error: { code: name, message } } });

const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const TICK_MS = 600;
const OPUS: EvalContestant = { agent: 'claude-code', model: 'claude-opus-5-5', effort: 'high', version: '3.4.1' };
const FABLE: EvalContestant = { agent: 'claude-code', model: 'claude-fable-5-2', effort: 'high', version: '3.4.1' };
const SOL: EvalContestant = { agent: 'codex', model: 'gpt-6.1-sol', effort: 'high', version: '0.160.0' };
const EFFORTS = ['low', 'medium', 'high', 'xhigh'];
/** How good, slow and dear a model is in the sample. */
const TRAITS: Record<string, { pass: number; time: number; cost: number }> = {
  'claude-opus-5-5': { pass: 0.55, time: 1, cost: 1 },
  'claude-fable-5-2': { pass: 0.8, time: 0.85, cost: 1.3 },
  'gpt-6.1-sol': { pass: 0.6, time: 1.1, cost: 0.5 },
};

interface Stored {
  run: EvalRun;
  tasks: EvalTask[];
  cells: Map<string, EvalCell>;
}

interface State {
  recipients: string[];
  installed: boolean;
  picks: string[];
  sets: EvalSet[] | null;
  runs: Stored[];
  votes: Map<string, EvalWinner>;
  timer: ReturnType<typeof setInterval> | null;
}

const fresh = (mode: EvalsMode): State => ({
  recipients: mode === 'none' ? [] : ['claude', 'codex'], installed: mode !== 'none', picks: [], sets: mode === 'none' ? [] : null, runs: [], votes: new Map(), timer: null,
});
let states: Record<EvalsMode, State> = { normal: fresh('normal'), none: fresh('none') };

export function resetEvals(): void {
  for (const s of Object.values(states)) if (s.timer) clearInterval(s.timer);
  states = { normal: fresh('normal'), none: fresh('none') };
}

/** 0 to 1, the same for the same words. */
const chance = (...words: (string | number)[]): number => (hash(words.join('|')) % 1000) / 1000;
const median = (v: number[]): number => {
  const s = [...v].sort((a, b) => a - b);
  const m = s.length >> 1;
  return s.length === 0 ? 0 : s.length % 2 ? s[m]! : (s[m - 1]! + s[m]!) / 2;
};

// ---------------------------------------------------------------- sessions

const sizeOf = (lines: number): EvalSize => (lines <= 0 ? '' : lines <= 50 ? 'small' : lines <= 400 ? 'medium' : 'large');
const LANGUAGES = [['typescript', 'docs'], ['go'], ['python', 'config'], ['go', 'docs']];

/** A sample session with where its time went and the size of its change. */
function measured(s: Omit<EvalSession, 'worked_ms' | 'time' | 'unpriced_requests' | 'size' | 'languages'>): EvalSession {
  const waiting = Math.round(s.active_ms * 0.15 * chance(s.id, 'wait'));
  const stalled = chance(s.id, 'stall') < 0.1 ? Math.round(s.active_ms * 0.4) : 0;
  const worked = s.active_ms - waiting - stalled;
  const tool = Math.round(worked * (0.2 + 0.3 * chance(s.id, 'tool')));
  const model = Math.round((worked - tool) * 0.9);
  return {
    ...s, worked_ms: worked, time: { model_ms: model, tool_ms: tool, waiting_ms: waiting, stalled_ms: stalled, other_ms: worked - tool - model },
    unpriced_requests: 0, size: sizeOf(s.lines_changed), languages: LANGUAGES[hash(s.id) % LANGUAGES.length]!,
  };
}

/** The tasks, with the questions and the scripts' sessions that are none. */
function coverage(list: EvalSession[]): EvalCoverage {
  const cost = list.reduce((a, s) => a + (s.cost_usd ?? 0), 0);
  const questions = Math.round(list.length * 0.8);
  const scripts = Math.round(list.length * 0.3);
  return {
    sessions: list.length, cost_usd: cost, all_sessions: list.length + questions + scripts, all_cost_usd: cost * 1.25, unpriced_requests: 0,
    excluded: list.length === 0 ? [] : [{ reason: 'no_changes', sessions: questions, cost_usd: cost * 0.15 }, { reason: 'automated', sessions: scripts, cost_usd: cost * 0.1 }],
  };
}

function sessionList(list: EvalSession[], days: number, now: number): EvalSessionList {
  return { schema_version: 1, from: now - days * DAY, to: now, days, coverage: coverage(list), total: list.length, items: list };
}

function evalSessions(store: MockStore, st: State, days: number, now: number, tz: string): EvalSession[] {
  const rows = store.sessionList({ from: now - days * DAY, to: now }, 5000, '', tz).items.filter(s => s.origin === 'human' && s.title);
  const load = (s: SessionRow) => s.active_ms * (0.5 + chance(s.id, 'load'));
  const byLoad = [...rows].sort((a, b) => load(a) - load(b));
  const tier = new Map(byLoad.map((s, i) => [s.id, (['easy', 'medium', 'hard'] as const)[Math.min(2, Math.floor((i * 3) / byLoad.length))]!]));
  return rows.map(s => measured({
    id: s.id, agent: s.agent, title: s.title, project_id: s.project_id, project: s.project, model: s.model, effort: 'high', tier: tier.get(s.id)!,
    started_at: s.started_at, last_at: s.last_at, active_ms: s.active_ms, cost_usd: s.cost_usd, tokens: s.tokens, human_turns: Math.ceil(s.turn_count / 4),
    tool_calls: s.turn_count * 3, lines_changed: Math.round(s.turn_count * 7 * (0.4 + chance(s.id, 'lines'))), commits: 1 + (hash(s.id) % 3), interrupts: s.interrupts,
    corrections: s.interrupts + Math.floor(chance(s.id, 'fix') * (s.model.includes('fable') ? 2.2 : 4)),
    outcome: chance(s.id, 'read') < 0.6 ? (chance(s.id, 'outcome') < 0.5 ? 'first_try' : chance(s.id, 'outcome') < 0.8 ? 'minor_fixes' : 'rework') : '', picked: st.picks.includes(s.id),
  }));
}

function candidates(list: EvalSession[], days: number): EvalCandidateList {
  const out: EvalCandidateList = { schema_version: 1, days, usable: {}, excluded: {}, items: [] };
  for (const s of list) {
    const x = chance(s.id, 'why');
    const why = s.agent !== 'claude-code' && s.agent !== 'codex' ? 'agent' : x < 0.25 ? 'no_reference' : x < 0.35 ? 'file_gone' : x < 0.4 ? 'dirty_start' : '';
    if (why) out.excluded[why] = (out.excluded[why] ?? 0) + 1;
    else out.usable[s.tier] = (out.usable[s.tier] ?? 0) + 1;
    out.items.push({
      ...s, usable: !why, why, external: false,
      start: why ? null : { commit: hash(s.id).toString(16).padStart(8, '0').repeat(5), branch: 'main', exact: true },
      reference: why ? null : { commit: hash(s.id + 'ref').toString(16).padStart(8, '0').repeat(5), commits: s.commits, others: 0, files: 2, lines_added: 18, lines_removed: 3, test_files: ['internal/page/page_test.go'] },
    });
  }
  return out;
}

function history(list: EvalSession[], days: number, now: number): EvalHistory {
  const groups = new Map<string, EvalSession[]>();
  for (const s of list) {
    const k = [s.size, s.agent, s.model].join('|');
    groups.set(k, [...(groups.get(k) ?? []), s]);
  }
  const rows = [...groups.values()].map(g => ({
    size: g[0]!.size, tier: '' as const, language: '', agent: g[0]!.agent, model: g[0]!.model, effort: '', project: '', sessions: g.length, few: g.length < 5,
    reviewed: g.filter(s => s.outcome).length, first_try: g.filter(s => s.outcome === 'first_try').length, rework: g.filter(s => s.outcome === 'rework').length,
    corrections_mean: g.reduce((a, s) => a + s.corrections, 0) / g.length, active_ms_median: median(g.map(s => s.active_ms)), worked_ms_median: median(g.map(s => s.worked_ms)),
    cost_usd_median: median(g.map(s => s.cost_usd ?? 0)), priced: g.length, unpriced_requests: 0,
    tokens_median: median(g.map(s => s.tokens)), tool_calls_median: median(g.map(s => s.tool_calls)),
    cost_usd_total: g.reduce((a, s) => a + (s.cost_usd ?? 0), 0), lines_changed_total: g.reduce((a, s) => a + s.lines_changed, 0),
  }));
  rows.sort((a, b) => EVAL_SIZES.indexOf(a.size) - EVAL_SIZES.indexOf(b.size) || b.sessions - a.sessions);
  return { schema_version: 1, from: now - days * DAY, to: now, days, by: ['size', 'model'], coverage: coverage(list), sessions: list.length, rows };
}

// -------------------------------------------------------------------- sets

const CHECKED: EvalCheck[] = (['format', 'snapshot', 'leak', 'prepare', 'tests_at_start', 'tests_on_ref'] as const).map(code => ({ code, ok: true, warn: false, detail: '' }));

function task(s: EvalSession, review: EvalReview, kind: 'tests' | 'none' | 'broken'): EvalTask {
  const checks: EvalCheck[] = kind === 'none' ? [...CHECKED.slice(0, 4), { code: 'no_tests', ok: false, warn: true, detail: '' }]
    : kind === 'broken' ? [...CHECKED.slice(0, 5), { code: 'tests_on_ref', ok: false, warn: false, detail: '--- FAIL: TestImportRules (0.00s)\n    import_test.go:41: got 0 rules, want 3\nFAIL' }] : CHECKED;
  // Shorter than the session was: a task is what a session changed, not all that was said in it.
  const cut = 0.25;
  return {
    id: 'task-' + s.id.slice(3), title: s.title, tier: s.tier, session_id: s.id, project: s.project, agent: s.agent, model: s.model, effort: s.effort, started_at: s.started_at,
    start: { commit: hash(s.id).toString(16).padStart(8, '0').repeat(5), branch: 'main', exact: hash(s.id) % 5 > 0 }, has_tests: kind !== 'none', review, reason: '',
    checked: true, valid: kind !== 'broken', checks, dir: '', reviewed_at: review === 'pending' ? 0 : s.last_at + DAY,
    original: { active_ms: s.worked_ms * cut, cost_usd: (s.cost_usd ?? 0) * cut, tokens: s.tokens * cut, tool_calls: s.tool_calls, human_turns: s.human_turns, corrections: s.corrections },
  };
}

function count(set: EvalSet): EvalSet {
  const active = set.tasks.filter(t => t.review !== 'rejected');
  set.tiers = Object.fromEntries(EVAL_TIERS.map(x => [x, active.filter(t => t.tier === x).length]).filter(([, n]) => n));
  set.approved = set.tasks.filter(t => t.review === 'approved').length;
  set.rejected = set.tasks.length - active.length;
  set.valid = set.tasks.filter(t => t.valid).length;
  return set;
}

function seedSets(store: MockStore, st: State, now: number, tz: string): EvalSet[] {
  if (st.sets) return st.sets;
  const usable = evalSessions(store, st, 30, now, tz).filter(s => s.agent === 'claude-code' || s.agent === 'codex');
  const seen = new Set<string>();
  const distinct = usable.filter(s => !seen.has(s.title) && seen.add(s.title));
  const pickOf = (tier: EvalTier) => [...distinct.filter(s => s.tier === tier), ...usable.filter(s => s.tier === tier && !distinct.includes(s))].slice(0, 5);
  const dir = '~/Library/Application Support/TokenDot/evals/';
  const make = (id: string, name: string, description: string, agent: string, age: number, tasks: EvalTask[]): EvalSet =>
    count({ id, name, description, version: 1, created_at: now - age, created_by: agent, dir: dir + id, tasks, tiers: {}, approved: 0, rejected: 0, valid: 0, last_run: '', bytes: 186_000_000 });
  const daily = EVAL_TIERS.flatMap(tier => pickOf(tier).map((s, i) => task(s, i === 4 ? 'pending' : 'approved', i === 3 ? 'none' : 'tests')));
  const fixed = [...distinct].sort((a, b) => b.corrections - a.corrections).slice(0, 4).map((s, i) => task(s, 'pending', i === 1 ? 'broken' : 'tests'));
  st.sets = [
    make('my-daily-tasks', '我的日常开发任务', '近 30 天里简单、一般、复杂各 5 个任务', 'Claude Code', 3 * DAY, daily),
    make('corrected-tasks', '历史错题集', '我纠正过 3 次以上的任务', 'Codex', 5 * HOUR, fixed),
  ];
  st.runs = [
    finished(st.sets[0]!, 'run-20261118-2', [OPUS, FABLE], now - 20 * HOUR, 'done'),
    finished(st.sets[0]!, 'run-20261117-1', [OPUS, FABLE, SOL], now - 2 * DAY, 'stopped'),
  ];
  st.sets[0]!.last_run = st.runs[0]!.run.id;
  return st.sets;
}

const PROMPTS = ['先确认一下现有的分页逻辑再改', '测试失败了，看一下报错', '改完跑一下 go test ./...'];
const INSTRUCTION = '最后一页的数量不足一页时，分页接口返回 500，日志里是下标越界。请修好它：最后一页应该返回剩下的条目。只改 handler，不要动存储层，并补上测试。';
const FAILURE_MODES = ['只处理了空列表，最后一页仍然越界', '改动了存储层'];
const HEADER = (path: string) => `diff --git a/${path} b/${path}\nindex 3f1c2aa..9b7d410 100644\n--- a/${path}\n+++ b/${path}\n`;
const HANDLER = HEADER('internal/page/page.go') + `@@ -84,7 +84,10 @@ func Page(items []Alert, page, limit int) []Alert {
 	if page < 1 {
 		page = 1
 	}
 	start := (page - 1) * limit
-	end := start + limit
+	if start >= len(items) {
+		return nil
+	}
+	end := min(start+limit, len(items))
 	return items[start:end]
 }
`;
const HANDLER_B = HEADER('internal/page/page.go') + `@@ -84,7 +84,13 @@ func Page(items []Alert, page, limit int) []Alert {
 	if page < 1 {
 		page = 1
 	}
 	start := (page - 1) * limit
 	end := start + limit
+	if end > len(items) {
+		end = len(items)
+	}
+	if start > end {
+		start = end
+	}
 	return items[start:end]
 }
`;
const TEST = `diff --git a/internal/page/page_test.go b/internal/page/page_test.go
new file mode 100644
index 0000000..5a2b911
--- /dev/null
+++ b/internal/page/page_test.go
@@ -0,0 +1,11 @@
+package page
+
+import "testing"
+
+func TestLastPage(t *testing.T) {
+	items := make([]Alert, 587)
+	if got := len(Page(items, 12, 50)); got != 37 {
+		t.Fatalf("last page has %d items, want 37", got)
+	}
+}
+
`;
const VS_REFERENCE = HEADER('internal/page/page.go') + `@@ -87,7 +87,10 @@ func Page(items []Alert, page, limit int) []Alert {
 	start := (page - 1) * limit
-	if start >= len(items) {
-		return nil
-	}
-	end := min(start+limit, len(items))
+	end := start + limit
+	if end > len(items) {
+		end = len(items)
+	}
+	if start > end {
+		start = end
+	}
 	return items[start:end]
 }
`;
const REASONS = ['两份改动都修好了越界。B 补了最后一页的测试，A 没有测试，所以 B 更好。', '两份改动的行为一致。A 带了测试，改动也更小，所以 A 更好。'];
const TESTS_FAILED = '--- FAIL: TestLastPage (0.00s)\npanic: runtime error: slice bounds out of range [:600] with capacity 587\nFAIL\tinternal/page\t0.012s';

const taskText = (t: EvalTask): EvalTaskText => ({
  ...t, instruction: INSTRUCTION, failure_modes: FAILURE_MODES, prepare: 'go mod download', test_script: t.has_tests ? '#!/bin/sh\nset -e\ngo test ./internal/page/' : '',
  test_files: t.has_tests ? ['internal/page/page_test.go'] : [], prompts: PROMPTS, reference: HANDLER + TEST, truncated: false,
});

// -------------------------------------------------------------------- runs

const cellKey = (task: string, contestant: number) => task + '|' + contestant;

function finishedCell(run: string, t: EvalTask, c: EvalContestant, i: number): EvalCell {
  const trait = TRAITS[c.model] ?? { pass: 0.6, time: 1, cost: 1 };
  const base = { easy: 150_000, medium: 420_000, hard: 860_000 }[t.tier] * (0.7 + 0.6 * chance(t.id, 'time'));
  const cost = { easy: 0.35, medium: 1.1, hard: 2.8 }[t.tier] * (0.7 + 0.6 * chance(t.id, 'cost'));
  const ease = { easy: 0.35, medium: 0.05, hard: -0.2 }[t.tier];
  // One task hits a limit in one of the runs, to show a failure.
  const failed = i === 1 && chance(run, t.id, 'fail') < 0.06;
  return {
    contestant: i, state: failed ? 'failed' : 'done', fail: failed ? 'timeout' : '', tests: failed ? '' : t.has_tests ? (chance(run, t.id, c.model) < trait.pass + ease ? 'pass' : 'fail') : 'none',
    started_at: 0, duration_ms: Math.round(base * trait.time), ttft_ms: 1400 + Math.round(900 * chance(t.id, c.model)), tool_calls: Math.round((base * trait.time) / 14_000),
    tokens: Math.round(cost * trait.cost * 700_000), cost_usd: cost * trait.cost, files: 2, lines_added: 8 + (hash(t.id + c.model) % 30), lines_removed: hash(c.model + t.id) % 9,
  };
}

function tally(s: Stored): Stored {
  const cells = [...s.cells.values()];
  s.run.done = cells.filter(c => c.state === 'done' || c.state === 'failed').length;
  s.run.failed = cells.filter(c => c.state === 'failed').length;
  s.run.cost_usd = cells.reduce((a, c) => a + (c.cost_usd ?? 0), 0);
  return s;
}

function newRun(set: EvalSet, id: string, who: EvalContestant[], at: number, cap: number): Stored {
  const tasks = set.tasks.filter(t => t.review !== 'rejected');
  return {
    tasks, cells: new Map(),
    run: {
      id, set_id: set.id, set_name: set.name, set_version: set.version, state: 'running', stop_reason: '', error: '', started_at: at, finished_at: 0, contestants: who,
      judge: settings.get('evals_judge') === 'off' ? '' : 'claude-code/sonnet', tasks: tasks.length, unreviewed: tasks.filter(t => t.review !== 'approved').length,
      cells: tasks.length * who.length, done: 0, failed: 0, max_cost_usd: cap, cost_usd: 0,
    },
  };
}

function finished(set: EvalSet, id: string, who: EvalContestant[], at: number, state: 'done' | 'stopped'): Stored {
  const s = newRun(set, id, who, at, state === 'done' ? 60 : 25);
  const todo = s.tasks.flatMap(t => who.map((c, i) => [t, c, i] as const));
  for (const [t, c, i] of state === 'done' ? todo : todo.slice(0, 20)) s.cells.set(cellKey(t.id, i), finishedCell(id, t, c, i));
  tally(s);
  s.run.state = state;
  s.run.stop_reason = state === 'stopped' ? 'budget' : '';
  s.run.finished_at = at + 52 * 60_000;
  return s;
}

/** The rules of internal/evals/results.go. */
function rowsOf(s: Stored, votes: Map<string, EvalWinner>): EvalResultRow[] {
  const rows = s.tasks.map((t): EvalResultRow => {
    const cells = s.run.contestants.map((_, i): EvalCell => s.cells.get(cellKey(t.id, i)) ?? {
      contestant: i, state: 'pending', fail: '', tests: '', started_at: 0, duration_ms: 0, ttft_ms: null, tool_calls: 0, tokens: 0, cost_usd: null, files: 0, lines_added: 0, lines_removed: 0,
    });
    const pairs = cells.slice(1).map((c, n): EvalPair => {
      const base = cells[0]!;
      const both = base.state === 'done' && c.state === 'done';
      const x = chance(s.run.id, t.id, c.contestant, 'judge');
      const judge: EvalWinner = !both || !s.run.judge ? '' : x < 0.5 ? 'candidate' : x < 0.8 ? 'tie' : 'baseline';
      const human = votes.get([s.run.id, t.id, n + 1].join('|')) ?? '';
      const p: EvalPair = { candidate: n + 1, judge, human, overall: '', by: '' };
      if (!both) return p;
      if (base.tests !== c.tests) return { ...p, overall: c.tests === 'pass' ? 'candidate' : 'baseline', by: 'tests' };
      if (human) return { ...p, overall: human === 'none' ? 'tie' : human, by: 'human' };
      if (judge) return { ...p, overall: judge, by: 'judge' };
      return base.tests === 'none' ? p : { ...p, overall: 'tie', by: 'tests' };
    });
    const done = cells.every(c => c.state === 'done');
    const passed = cells.filter(c => c.tests === 'pass').length;
    return {
      task_id: t.id, title: t.title, tier: t.tier, session_id: t.session_id, approved: t.review === 'approved', has_tests: t.has_tests, cells, pairs, original: t.original,
      flag: !t.has_tests || !done ? '' : passed === 0 ? 'suspect' : passed === cells.length && cells.every(c => c.tool_calls < 15) ? 'too_easy' : '',
    };
  });
  return rows.sort((a, b) => EVAL_TIERS.indexOf(a.tier) - EVAL_TIERS.indexOf(b.tier));
}

function verdict(t: EvalTierResult): EvalVerdict {
  const decided = t.wins + t.ties + t.losses;
  if (decided < 3) return 'few';
  const net = (t.wins - t.losses) / decided;
  const change = (base: number, cand: number) => (base <= 0 ? 0 : cand <= base * 0.8 ? 1 : cand >= base * 1.2 ? -1 : 0);
  const moves = [change(t.ms_baseline, t.ms_candidate), t.cost_known ? change(t.cost_baseline, t.cost_candidate) : 0];
  const gains = moves.includes(1);
  const losses = moves.includes(-1);
  if (net >= 0.4) return losses ? 'tradeoff' : 'better';
  if (net <= -0.4) return gains ? 'tradeoff' : 'worse';
  return gains && losses ? 'tradeoff' : gains ? 'better' : losses ? 'worse' : 'same';
}

function results(s: Stored, votes: Map<string, EvalWinner>): EvalResults {
  const rows = rowsOf(s, votes);
  const comparisons = s.run.contestants.slice(1).map((_, n) => {
    const i = n + 1;
    const pairs = rows.map(r => r.pairs[n]!);
    const both = pairs.filter(p => p.human && p.judge);
    const agreed = both.filter(p => p.human === p.judge || (p.human === 'none' && p.judge === 'tie')).length;
    const tiers = EVAL_TIERS.flatMap((tier): EvalTierResult[] => {
      const all = rows.filter(r => r.tier === tier);
      if (all.length === 0) return [];
      const r = all.filter(x => x.cells[0]!.state === 'done' && x.cells[i]!.state === 'done');
      const won = (w: EvalWinner) => r.filter(x => x.pairs[n]!.overall === w).length;
      const out: EvalTierResult = {
        tier, tasks: all.length, compared: r.length, verdict: 'few', with_tests: r.filter(x => x.has_tests).length,
        pass_baseline: r.filter(x => x.cells[0]!.tests === 'pass').length, pass_candidate: r.filter(x => x.cells[i]!.tests === 'pass').length,
        wins: won('candidate'), ties: won('tie'), losses: won('baseline'), ms_baseline: median(r.map(x => x.cells[0]!.duration_ms)), ms_candidate: median(r.map(x => x.cells[i]!.duration_ms)),
        cost_baseline: median(r.map(x => x.cells[0]!.cost_usd ?? 0)), cost_candidate: median(r.map(x => x.cells[i]!.cost_usd ?? 0)), cost_known: r.length > 0,
      };
      return [{ ...out, verdict: verdict(out) }];
    });
    return { candidate: i, tiers, voted: both.length, agreed, judge_doubtful: both.length >= 5 && agreed < 0.7 * both.length };
  });
  return { schema_version: 1, run: s.run, comparisons, rows, blind_left: rows.reduce((a, r) => a + r.pairs.filter((p, n) => votable(r, n + 1) && !p.human).length, 0) };
}

const votable = (r: EvalResultRow, candidate: number) => r.cells[0]!.state === 'done' && r.cells[candidate]!.state === 'done';
const answerOf = (i: number) => ({ diff: i % 2 ? HANDLER_B + TEST : HANDLER, truncated: false, tests: '', error: '' });
/** Whether the baseline is shown as B. */
const swapped = (run: string, task: string, candidate: number) => hash([run, task, candidate].join('|')) % 2 === 1;

function taskResult(s: Stored, st: State, id: string): EvalTaskResult | null {
  const row = rowsOf(s, st.votes).find(r => r.task_id === id);
  const t = s.tasks.find(x => x.id === id);
  if (!row || !t) return null;
  const text = (c: EvalCell) => ({ tests: c.tests === 'fail' ? TESTS_FAILED : c.tests === 'pass' ? 'ok  \tinternal/page\t0.009s' : '', error: c.fail ? 'stopped after 30m0s' : '' });
  return {
    run: s.run, row, instruction: INSTRUCTION, failure_modes: FAILURE_MODES, start: t.start, reference: { diff: HANDLER + TEST, truncated: false, tests: '', error: '' },
    answers: row.cells.map(c => ({ ...answerOf(c.contestant), ...text(c), ...(c.state === 'done' ? {} : { diff: '' }) })),
    vs_reference: row.cells.map(c => ({ diff: c.state !== 'done' ? '' : c.contestant % 2 ? VS_REFERENCE : '', truncated: false, tests: '', error: '' })),
    notes: row.pairs.filter(p => p.judge).map(p => ({ candidate: p.candidate, agree: p.judge !== 'tie', reasons: REASONS })),
  };
}

function estimate(st: State, body: { set?: string; contestants?: EvalContestant[] }): EvalEstimate | Reply {
  const set = st.sets?.find(s => s.id === body.set);
  if (!set) return err(404, 'not_found', 'evals: no such eval set');
  const who = body.contestants ?? [];
  const tasks = set.tasks.filter(t => t.review !== 'rejected');
  const each = who.map(c => ({ ...c, cost_usd: tasks.reduce((a, t) => a + (finishedCell('estimate', t, c, 0).cost_usd ?? 0), 0) }));
  const cost = each.reduce((a, c) => a + c.cost_usd, 0);
  return {
    tasks: tasks.length, cells: tasks.length * who.length, cost_usd: cost, duration_ms: tasks.reduce((a, t) => a + t.original.active_ms, 0) * who.length / 2, max_cost_usd: Math.ceil(cost * 1.5),
    judge: settings.get('evals_judge') === 'off' ? '' : 'claude-code/sonnet', unpriced: who.some(c => !(c.model in TRAITS)), unreviewed: tasks.filter(t => t.review === 'pending').length,
    skipped: set.tasks.length - tasks.length, invalid: tasks.filter(t => !t.valid).length, contestants: each,
  };
}

/** Fills in one cell per tick and tells the interface after each. */
function drive(st: State, s: Stored, push: (r: EvalRun) => void): void {
  st.timer = setInterval(() => {
    const next = s.tasks.flatMap(t => s.run.contestants.map((c, i) => [t, c, i] as const)).find(([t, , i]) => !['done', 'failed'].includes(s.cells.get(cellKey(t.id, i))?.state ?? ''));
    if (next) {
      const [t, c, i] = next;
      s.cells.set(cellKey(t.id, i), finishedCell(s.run.id, t, c, i));
      tally(s);
    }
    if (s.run.done === s.run.cells) end(st, s, 'done');
    push({ ...s.run });
  }, TICK_MS);
}

function end(st: State, s: Stored, state: EvalRun['state']): void {
  if (st.timer) clearInterval(st.timer);
  st.timer = null;
  s.run.state = state;
  s.run.finished_at = Date.now();
}

// --------------------------------------------------------------- endpoints

function statusOf(store: MockStore, st: State, now: number, tz: string): EvalStatus {
  const sets = seedSets(store, st, now, tz);
  const clis = [
    { agent: 'claude-code' as Agent, found: true, version: '3.4.1', models: ['claude-opus-5-5', 'claude-fable-5-2', 'claude-sonnet-5', 'claude-haiku-5-5'], efforts: EFFORTS },
    { agent: 'codex' as Agent, found: true, version: '0.160.0', models: ['gpt-6.1-sol', 'gpt-6.1-mini'], efforts: EFFORTS },
  ];
  const active = st.runs.find(r => r.run.state === 'running');
  return {
    schema_version: 1, enabled: st.recipients.length > 0, recipients: st.recipients, missing: st.recipients.length ? ['claude', 'codex'].filter(c => !st.recipients.includes(c)) : [], clis,
    baseline: OPUS, run: active ? { ...active.run } : null, sets: sets.length, runs: st.runs.length, dir: '~/Library/Application Support/TokenDot/evals', bytes: sets.reduce((a, s) => a + s.bytes, 0),
  };
}

function cliStatus(st: State): CLIStatus {
  const on = st.installed;
  return {
    installed: on, command: { path: '~/.local/bin/tokendot', installed: on, on_path: on }, hint: '',
    skills: [
      { agent: 'claude-code', path: '~/.claude/skills/tokendot/SKILL.md', found: true, installed: on },
      { agent: 'codex', path: '~/.agents/skills/tokendot/SKILL.md', found: true, installed: on },
    ],
  };
}

export interface EvalsRequest {
  method: string;
  /** Below /api/v1, such as "/evals/sets". */
  path: string;
  params: URLSearchParams;
  body: unknown;
  now: number;
  tz: string;
  empty: boolean;
  push: (r: EvalRun) => void;
}

/** Answers /evals/… and /cli…; null for a path that is neither. */
export function evalsReply(store: MockStore, mode: EvalsMode, r: EvalsRequest): Reply | null {
  const st = states[r.empty ? 'none' : mode];
  const { method, now, tz } = r;
  const seg = r.path.split('/').slice(1).map(decodeURIComponent);
  if (seg[0] === 'cli') {
    if (seg[1] === 'install') st.installed = true;
    if (seg[1] === 'uninstall') st.installed = false;
    return ok(cliStatus(st));
  }
  if (seg[0] !== 'evals') return null;
  const sets = seedSets(store, st, now, tz);
  const days = Number(r.params.get('days') ?? 30);
  const list = () => (r.empty ? [] : evalSessions(store, st, days, now, tz));
  const body = (r.body ?? {}) as Record<string, unknown>;
  switch (seg[1]) {
    case 'status':
      return ok(statusOf(store, st, now, tz));
    case 'sessions':
      if (seg.length > 2) break; // only the command line asks for one session
      return ok(sessionList(list(), days, now));
    case 'history':
      return ok(history(list(), days, now));
    case 'candidates':
      return ok(candidates(list(), days));
    case 'picks':
      if (method === 'PUT') st.picks = [...new Set([...st.picks, seg.slice(2).join('/')])];
      if (method === 'DELETE') st.picks = st.picks.filter(x => x !== seg.slice(2).join('/'));
      return ok(st.picks);
    case 'consent':
      st.recipients = (body.recipients as string[]) ?? [];
      return ok(statusOf(store, st, now, tz));
    case 'data':
      if (st.timer) return err(409, 'busy', 'evals: a run is in progress');
      st.sets = [];
      st.runs = [];
      return ok(statusOf(store, st, now, tz));
    case 'estimate': {
      const e = estimate(st, body);
      return 'code' in e ? e : ok(e);
    }
    case 'sets':
      return setReply(st, sets, seg, method, body);
    case 'runs':
      return runReply(st, seg, r, body);
  }
  return err(404, 'not_found', 'no such endpoint: ' + r.path);
}

function setReply(st: State, sets: EvalSet[], seg: string[], method: string, body: Record<string, unknown>): Reply {
  if (!seg[2]) return ok(sets);
  const set = sets.find(s => s.id === seg[2]);
  if (!set) return err(404, 'not_found', 'evals: no such eval set');
  if (!seg[3]) {
    if (method !== 'DELETE') return ok(set);
    if (st.timer) return err(409, 'busy', 'evals: a run is in progress');
    st.sets = sets.filter(s => s !== set);
    st.runs = st.runs.filter(x => x.run.set_id !== set.id);
    return ok({ ok: true });
  }
  const t = set.tasks.find(x => x.id === seg[4]);
  if (!t) return err(404, 'not_found', 'evals: no such task');
  if (seg[5] !== 'review') return ok(taskText(t));
  const review = body.review as EvalReview;
  if (review === 'approved' && !t.valid) return err(409, 'validation_failed', 'evals: the task did not pass its checks');
  const at = set.tasks.indexOf(t);
  set.tasks = set.tasks.with(at, { ...t, review, reason: review === 'rejected' ? String(body.reason) : '', reviewed_at: Date.now() });
  return ok(count(set));
}

function runReply(st: State, seg: string[], r: EvalsRequest, body: Record<string, unknown>): Reply {
  if (!seg[2]) {
    if (r.method !== 'POST') return ok(st.runs.filter(x => !r.params.get('set') || x.run.set_id === r.params.get('set')).map(x => x.run));
    if (st.timer) return err(409, 'busy', 'evals: a run is in progress');
    if (st.recipients.length === 0) return err(409, 'not_enabled', 'evals: running tasks is not allowed yet');
    const set = st.sets!.find(s => s.id === body.set);
    if (!set) return err(404, 'not_found', 'evals: no such eval set');
    if (set.tasks.some(t => t.review !== 'rejected' && !t.valid)) return err(409, 'validation_failed', 'evals: some tasks did not pass their checks');
    const s = newRun(set, 'run-' + Date.now(), body.contestants as EvalContestant[], Date.now(), Number(body.max_cost_usd));
    st.runs = [s, ...st.runs];
    set.last_run = s.run.id;
    drive(st, s, r.push);
    return ok({ ...s.run });
  }
  const s = seg[2] === 'latest' ? st.runs[0] : st.runs.find(x => x.run.id === seg[2]);
  if (!s) return err(404, 'not_found', 'evals: no such run');
  switch (seg[3]) {
    case undefined:
      return ok(results(s, st.votes));
    case 'cancel':
    case 'pause':
      if (s.run.state !== 'running') return err(409, 'bad_request', 'evals: this run is not in progress');
      end(st, s, seg[3] === 'pause' ? 'paused' : 'cancelled');
      r.push({ ...s.run });
      return ok(results(s, st.votes));
    case 'continue':
      if (st.timer) return err(409, 'busy', 'evals: a run is in progress');
      for (const [k, c] of s.cells) if (c.state === 'failed') s.cells.delete(k);
      tally(s);
      Object.assign(s.run, { state: 'running', stop_reason: '', finished_at: 0, max_cost_usd: Number(body.max_cost_usd) });
      drive(st, s, r.push);
      return ok({ ...s.run });
    case 'tasks': {
      const t = taskResult(s, st, seg[4] ?? '');
      return t ? ok(t) : err(404, 'not_found', 'evals: no such task in this run');
    }
    case 'blind': {
      const all = rowsOf(s, st.votes).flatMap(row => row.pairs.filter(p => votable(row, p.candidate)).map(p => ({ row, p })));
      const skip = r.params.getAll('skip');
      const left = all.filter(x => !x.p.human && !skip.includes(x.row.task_id + ':' + x.p.candidate)).sort((a, b) => Number(b.p.judge === 'tie') - Number(a.p.judge === 'tie'))[0];
      if (!left) return err(404, 'not_found', 'evals: no comparison left to vote on');
      const { row, p } = left;
      const sides = [answerOf(0), answerOf(p.candidate)];
      if (swapped(s.run.id, row.task_id, p.candidate)) sides.reverse();
      const b: EvalBlind = {
        task_id: row.task_id, candidate: p.candidate, title: row.title, tier: row.tier, instruction: INSTRUCTION, a: sides[0]!, b: sides[1]!, position: all.filter(x => x.p.human).length + 1, total: all.length,
      };
      return ok(b);
    }
    case 'votes': {
      const { task_id, candidate, choice } = body as { task_id: string; candidate: number; choice: EvalChoice };
      const k = [s.run.id, task_id, candidate].join('|');
      if (st.votes.has(k)) return err(409, 'bad_request', 'evals: a vote cannot be changed');
      const who = swapped(s.run.id, task_id, candidate) ? { a: candidate, b: 0 } : { a: 0, b: candidate };
      const side = (n: number): EvalWinner => (n === 0 ? 'baseline' : 'candidate');
      st.votes.set(k, choice === 'a' ? side(who.a) : choice === 'b' ? side(who.b) : choice);
      return ok(who);
    }
  }
  return err(404, 'not_found', 'no such endpoint: ' + r.path);
}
