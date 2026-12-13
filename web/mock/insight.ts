// Model analysis in the mock: status, preview, reports and a simulated run
// that advances on a timer and pushes `insight` events.
import type { BehaviorId, BehaviorStat, DimensionId, InsightConsent, InsightPreview, InsightRun, InsightScope, InsightStatus, Report, ReportDimension, ReportMeta, RuleMetric, SessionRow, Verdict } from '../src/lib/api-types';
import { isLang, type Lang } from '../src/lib/format';
import type { MockStore } from './data';
import { settings } from './settings';
import { SAMPLES, type SampleLang } from './translations';
import { addDays, startOfDay } from './tz';

/** `?insight=` on the page URL: off | none | two (default) | fail | nocli. */
export type InsightMode = 'off' | 'none' | 'two' | 'fail' | 'nocli';

const TICK_MS = 250;
const CACHED = 5;

let run: InsightRun | null = null;
let timer: ReturnType<typeof setInterval> | null = null;
let created: Report[] = [];
// The confirmed "<cli>|<scope>". Unset, the modes that start with model
// analysis on count as confirmed for the current command line and every session.
let consent: string | undefined;
// After DELETE /insight/data: the sample reports and reviews are gone.
let wiped = false;
let reviewed = 0;
const SAMPLE_REVIEWS = 18;

function rng(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

export function resetInsight(): void {
  if (timer) clearInterval(timer);
  timer = null;
  run = null;
  created = [];
  consent = undefined;
  wiped = false;
  reviewed = 0;
}

function recipient(): 'claude' | 'codex' {
  return settings.get('insight_provider') === 'claude' ? 'claude' : 'codex';
}

function scope(): InsightScope {
  return sampleSize() === Infinity ? 'all' : 'sample';
}

/** Narrowing to a sample keeps a confirmation; another command line or a wider scope needs a new one. */
function consentOf(mode: InsightMode): InsightConsent {
  const r = recipient();
  const s = scope();
  const [cli, was] = (consent ?? (mode === 'off' ? '' : r + '|all')).split('|');
  return { ok: cli === r && (was === 'all' || s === 'sample'), recipient: r, scope: s };
}

/** POST /insight/consent: true, or [status, code, message] for a refusal. */
export function confirmConsent(body: { recipient?: string; scope?: string }): true | [number, string, string] {
  if (body.recipient !== 'claude' && body.recipient !== 'codex') return [400, 'bad_request', 'recipient must be "claude" or "codex"'];
  if (body.scope !== 'all' && body.scope !== 'sample') return [400, 'bad_request', 'scope must be "all" or "sample"'];
  if (body.recipient !== recipient() || body.scope !== scope()) return [409, 'stale', 'the settings changed since the preview'];
  consent = body.recipient + '|' + body.scope;
  return true;
}

/** DELETE /insight/data: true, or a refusal while a run is writing. */
export function deleteInsightData(): true | [number, string, string] {
  if (run?.state === 'running') return [409, 'busy', 'a run is in progress'];
  if (timer) clearInterval(timer);
  timer = null;
  run = null;
  created = [];
  wiped = true;
  reviewed = 0;
  return true;
}

function enabled(mode: InsightMode): boolean {
  const v = settings.get('insight_enabled');
  return v != null ? v === 'true' : mode !== 'off';
}

/** Every eligible session unless a sample size is set. */
function sampleSize(): number {
  const v = settings.get('insight_sample');
  return v && v !== 'all' ? Number(v) : Infinity;
}

function windowOf(now: number, tz: string, weeksBack: number): { from: number; to: number } {
  const to = addDays(startOfDay(now, tz), 1 - 7 * weeksBack, tz);
  return { from: addDays(to, -7, tz), to };
}

export function insightStatus(store: MockStore, mode: InsightMode, now: number, tz: string): InsightStatus {
  const found = mode !== 'nocli';
  const { from, to } = windowOf(now, tz, 0);
  const eligible = store.sessionsBetween(from, to, tz).filter(s => s.origin === 'human').length;
  const sampled = Math.min(sampleSize(), eligible);
  const cached = Math.min(sampled, created.length ? sampled : wiped ? 0 : CACHED);
  return {
    enabled: enabled(mode),
    clis: [
      {
        agent: 'claude-code', found, path: found ? '/opt/homebrew/bin/claude' : '', version: found ? '2.1.311' : '',
        models: ['haiku', 'sonnet', 'opus', 'fable', 'claude-opus-5-5', 'claude-fable-5-2', 'claude-haiku-5-5'], default_model: 'haiku',
        efforts: ['low', 'medium', 'high', 'xhigh', 'max'], default_effort: '',
      },
      {
        agent: 'codex', found, path: found ? '/opt/homebrew/bin/codex' : '', version: found ? '0.170.0' : '',
        models: ['gpt-6.1-sol', 'gpt-6.2-sol'], default_model: 'gpt-6.1-sol',
        efforts: ['low', 'medium', 'high', 'xhigh'], default_effort: 'high',
      },
    ],
    run,
    estimate: { eligible, sampled, cached, calls: sampled - cached + 1, input_tokens: (sampled - cached) * 6800 + 24_000 },
    consent: consentOf(mode),
    stored: { reports: created.length + baseReports(store, mode, now, tz).length, reviews: (wiped ? 0 : mode === 'off' ? 0 : SAMPLE_REVIEWS) + reviewed },
  };
}

/** The sessions the next run reads, in reading order; the first `cached` already have a review. */
function nextSessions(store: MockStore, now: number, tz: string): SessionRow[] {
  const { from, to } = windowOf(now, tz, 0);
  const human = store.sessionsBetween(from, to, tz).filter(x => x.origin === 'human');
  // Lead with a Claude Code session, as the digest below is one.
  const first = human.findIndex(x => x.agent === 'claude-code');
  const ordered = first > 0 ? [human[first]!, ...human.slice(0, first), ...human.slice(first + 1)] : human;
  return ordered.slice(0, sampleSize());
}

/** GET /insight/preview; null when `session` is not among the sessions the next run reads. */
export function insightPreview(store: MockStore, mode: InsightMode, now: number, tz: string, session: string): InsightPreview | null {
  const list = nextSessions(store, now, tz);
  const cached = insightStatus(store, mode, now, tz).estimate.cached;
  const s = session ? list.find(x => x.id === session) : (list[cached] ?? list[0]);
  if (session && !s) return null;
  const title = s?.title ?? '';
  const t = (m: number) => new Date((s?.started_at ?? now) + m * 60_000).toTimeString().slice(0, 5);
  const digest = [
    `Session: agent=${s?.agent ?? 'claude-code'} project=${s?.project || 'api-server'} started=${t(0)} turns=${s?.turn_count ?? 9} cost=$${(s?.cost_usd ?? 4.2).toFixed(2)}`,
    `[1] user (${t(0)}): 分页接口在最后一页返回越界，复现：GET /api/v1/alerts?page=12&limit=50 返回 500。日志里是 index out of range [50] with length 37。修一下并补测试。`,
    '    agent: 14 tool calls (read 6, search 3, edit 4, exec 1; verify 1; failed 0), 3m12s, completed',
    '    agent said last: 已修复 pagination.go 第 88 行的边界判断，新增 TestPaginateLastPage，go test ./... 通过。',
    `[2] user (${t(9)}): 顺便看下为什么本地连测试库要带 password=[redacted]，改成读环境变量`,
    '    agent: 6 tool calls (read 3, search 1, edit 2, exec 0; verify 0; failed 0), 1m05s, completed',
    '    agent said last: 改为读取 TEST_DB_PASSWORD，README 已更新。',
    '    (2 automated turns)',
    `[3] user (${t(14)}): push 吧，token 用 [redacted]`,
    '    agent: 3 tool calls (read 0, search 0, edit 0, exec 3; verify 0; failed 0), 22s, completed',
    '    agent said last: 已推送到 fix/pagination-bound。',
    'events: none',
  ].join('\n');
  return {
    session_id: s?.id ?? '',
    title,
    agent: s?.agent ?? 'claude-code',
    recipient: recipient(),
    digest,
    redacted: 2,
    scope: scope(),
    sessions: list.map((x, i) => ({ session_id: x.id, title: x.title, agent: x.agent, project: x.project, chars: x === s ? digest.length : 900 + x.turn_count * 310, cached: i < cached })),
  };
}

const BEHAVIORS: Record<DimensionId, BehaviorId[]> = {
  prompting: ['states_goal', 'gives_scope', 'gives_done_criteria', 'gives_example'],
  context: ['aligns_first', 'points_missing_context'],
  tooling: [],
  iteration: ['iterates'],
  workflow: ['closes_loop'],
  quality: ['questions_reasoning', 'verifies_claims'],
  knowledge: ['writes_down_rules'],
  autonomy: [],
};
const DIMS = Object.keys(BEHAVIORS) as DimensionId[];
const P_DONE: Record<BehaviorId, number> = {
  states_goal: 0.8, gives_scope: 0.55, gives_done_criteria: 0.3, gives_example: 0.2, aligns_first: 0.6, points_missing_context: 0.35,
  iterates: 0.85, closes_loop: 0.8, questions_reasoning: 0.25, verifies_claims: 0.3, writes_down_rules: 0.5,
};
const QUOTES = ['先确认一下现有的分页逻辑再改', '改完跑一下 go test ./...', '只动 handler，不要改存储层', 'Use the same format as the alerts export', '这个结论有依据吗？贴一下日志', 'Write this rule into CLAUDE.md'];

const METRICS: Record<DimensionId, [string, RuleMetric['unit'], number, number][]> = {
  prompting: [['opener_without_anchor', 'percent', 31, 46]],
  context: [['cache_rebuild', 'count', 6, 4], ['context_pressure', 'count', 4, 3]],
  tooling: [['top_model_cost_share', 'percent', 64, 68], ['cache_read_share', 'percent', 91, 90], ['subagent_session_share', 'percent', 38, 31], ['advisor_cost', 'percent', 9, 8]],
  iteration: [['tool_failure_loop', 'count', 2, 0], ['interrupted_human_turns', 'percent', 8.1, 7.4]],
  workflow: [['concurrent_sessions_median', 'count', 3, 3]],
  quality: [['unverified_edits', 'percent', 57, 55]],
  knowledge: [],
  autonomy: [],
};
const VERDICTS: Record<DimensionId, Verdict> = { prompting: 'one_habit', context: 'ok', tooling: 'one_habit', iteration: 'weak', workflow: 'ok', quality: 'costly', knowledge: 'one_habit', autonomy: 'ok' };

const ZH_EN = {
  zh: {
    highlights: ['一半以上改了代码的会话没有运行验证，本周因此返工 2 次。这是唯一造成返工的短板。', '开场提示带定位信息的比例从 54% 升到 69%，上期采纳的建议在起作用。', 'opus 的费用占比连续三周下降，子代理分担了更多查找和阅读的工作。'],
    reasons: {
      prompting: '目标交代得清楚，但很少说明怎么算完成。', context: '大任务基本都先对齐了方案，上下文来得及时。', tooling: '缓存用得好，最贵模型的占比还可以再降。',
      iteration: '两处工具调用反复失败，都卡在同一个环境问题上。', workflow: '并行三个会话左右，收尾都有人接。', quality: '改了代码不验证，造成了两次返工。',
      knowledge: '写过规则，但同一件事在不同天又交代了两次。', autonomy: '中断率和回合时长都在常见范围内。',
    } as Record<DimensionId, string>,
    suggestions: [['在 CLAUDE.md 里写明收尾要先跑测试并报告结果。', 'quality', 'unverified_edits'], ['开场时补一句怎么算完成。', 'prompting', 'gives_done_criteria'], ['把查找类工作交给便宜模型的子代理。', 'tooling', 'top_model_cost_share']],
  },
  en: {
    highlights: ['More than half of the sessions that changed code never ran a check, which caused 2 reworks this week. It is the only weak spot that led to rework.', 'Opening prompts with an anchor rose from 54% to 69%; last period’s suggestion is working.', 'Opus’s share of cost fell for the third week; subagents took over more searching and reading.'],
    reasons: {
      prompting: 'Goals are clear, but what counts as done is rarely said.', context: 'Large tasks usually start with an agreed plan.', tooling: 'Caching works well; the top model’s share could go lower.',
      iteration: 'Two tool calls failed repeatedly on the same environment problem.', workflow: 'About three sessions run in parallel and each is followed up.', quality: 'Code changed without checks caused two reworks.',
      knowledge: 'Rules get written down, but one instruction was repeated on two days.', autonomy: 'Interrupt rate and turn times are in the usual range.',
    } as Record<DimensionId, string>,
    suggestions: [['State in CLAUDE.md that work ends with running the tests and reporting the result.', 'quality', 'unverified_edits'], ['Add one line on what counts as done when opening a task.', 'prompting', 'gives_done_criteria'], ['Hand searching to a subagent on a cheaper model.', 'tooling', 'top_model_cost_share']],
  },
};
// The other languages' report text is in translations.ts; each suggestion points at the same dimension and metric.
const TEXT: Record<Lang, (typeof ZH_EN)['zh']> = {
  ...ZH_EN,
  ...(Object.fromEntries(
    Object.entries(SAMPLES).map(([lang, { insight: t }]) => [
      lang,
      { highlights: t.highlights, reasons: t.reasons, suggestions: t.suggestions.map((x, i) => [x, ZH_EN.zh.suggestions[i]![1]!, ZH_EN.zh.suggestions[i]![2]!]) },
    ]),
  ) as Record<SampleLang, (typeof ZH_EN)['zh']>),
};

function buildReport(store: MockStore, now: number, tz: string, weeksBack: number, language: Lang, id: string, prev: Report | null): Report {
  const { from, to } = windowOf(now, tz, weeksBack);
  const human = store.sessionsBetween(from, to, tz).filter(s => s.origin === 'human');
  const sampled: SessionRow[] = human.filter((_, i) => i % Math.max(1, Math.floor(human.length / sampleSize())) === 0).slice(0, sampleSize());
  const R = rng(from / 1000);
  const text = TEXT[language];
  const scale = weeksBack ? 1.1 : 1;
  const dimensions: ReportDimension[] = DIMS.map(d => {
    const behaviors: BehaviorStat[] = BEHAVIORS[d].map(b => {
      const marks = sampled.map(s => {
        const x = R();
        const mark = b === 'aligns_first' && x > 0.75 ? 'na' : x < P_DONE[b] * 0.8 ? 'done' : x < P_DONE[b] ? 'partial' : x > 0.93 ? 'na' : 'not';
        return { session_id: s.id, title: s.title, mark, quote: mark === 'done' || mark === 'partial' ? QUOTES[Math.floor(R() * QUOTES.length)]! : '' } as BehaviorStat['marks'][number];
      });
      const pb = prev?.dimensions.find(x => x.id === d)?.behaviors.find(x => x.id === b);
      return { id: b, marks, done: marks.filter(m => m.mark === 'done').length, applicable: marks.filter(m => m.mark !== 'na').length, prev_done: pb?.done ?? null, prev_applicable: pb?.applicable ?? null };
    });
    return {
      id: d,
      verdict: VERDICTS[d],
      reason: text.reasons[d],
      metrics: METRICS[d].map(([mid, unit, cur, prv]) => ({ id: mid, unit, current: +(cur * scale).toFixed(1), previous: prev ? prv : null })),
      behaviors,
    };
  });
  const n = sampled.length;
  const first = Math.round(n * 0.45), minor = Math.round(n * 0.3), rework = Math.max(0, Math.min(2, n - first - minor));
  return {
    id,
    from,
    to,
    created_at: weeksBack ? to + 9 * 3600_000 : now,
    language,
    eligible: human.length,
    sampled: n,
    reviewer: 'codex/gpt-6.1-sol',
    failed_reviews: weeksBack ? 0 : 1,
    highlights: text.highlights,
    autonomy: {
      level: 4,
      metrics: [
        { id: 'interrupt_rate', unit: 'percent', current: 8.1, previous: prev ? 7.4 : null },
        { id: 'turn_p50_ms', unit: 'ms', current: 44_000, previous: prev ? 41_000 : null },
        { id: 'turn_p99_ms', unit: 'ms', current: 612_000, previous: prev ? 540_000 : null },
        { id: 'human_turns_per_session', unit: 'count', current: 3.6, previous: prev ? 4.1 : null },
      ],
    },
    dimensions,
    suggestions: text.suggestions.map(([t, d, m]) => ({ text: t!, dimension: d as DimensionId, metric: m! })),
    outcomes: { first_try: first, minor_fixes: minor, rework, abandoned: Math.max(0, n - first - minor - rework - 1), unclear: n - first - minor - rework > 0 ? 1 : 0 },
    usage: { calls: n + 1, input_tokens: n * 6800 + 24_000, output_tokens: n * 900 + 3000, cost_usd: n * 0.031 + 0.42 },
  };
}

function baseReports(store: MockStore, mode: InsightMode, now: number, tz: string): Report[] {
  if (mode === 'off' || mode === 'none' || wiped) return [];
  const older = buildReport(store, now, tz, 1, 'zh', 'r-prev', null);
  return [buildReport(store, now, tz, 0, 'zh', 'r-latest', older), older];
}

export function reportList(store: MockStore, mode: InsightMode, now: number, tz: string): ReportMeta[] {
  return [...created, ...baseReports(store, mode, now, tz)].map(({ id, from, to, created_at }) => ({ id, from, to, created_at }));
}

export function reportById(store: MockStore, mode: InsightMode, now: number, tz: string, id: string): Report | null {
  const all = [...created, ...baseReports(store, mode, now, tz)];
  return id === 'latest' ? (all[0] ?? null) : (all.find(r => r.id === id) ?? null);
}

/** POST /reports. Returns the run, or [status, code, message] for a refusal. */
export function startRun(store: MockStore, mode: InsightMode, tz: string, language: string, push: (r: InsightRun) => void): InsightRun | [number, string, string] {
  if (!enabled(mode)) return [409, 'not_enabled', 'model analysis is off'];
  if (mode === 'nocli') return [409, 'no_cli', 'neither claude nor codex was found on PATH'];
  if (!consentOf(mode).ok) return [409, 'consent_required', 'sending to ' + recipient() + ' has not been confirmed'];
  if (run?.state === 'running') return [409, 'busy', 'a run is already in progress'];
  const st = insightStatus(store, mode, Date.now(), tz);
  const total = Math.max(1, st.estimate.sampled - st.estimate.cached);
  const r: InsightRun = { id: 'run-' + Date.now(), state: 'running', step: 'sampling', done: 0, total, error: '', report_id: '' };
  run = r;
  let ticks = 0;
  const lang: Lang = isLang(language) ? language : 'zh';
  timer = setInterval(() => {
    if (!run || run.id !== r.id || run.state !== 'running') return;
    ticks++;
    let next: InsightRun = { ...run };
    if (next.step === 'sampling') next.step = 'reviewing';
    else if (next.step === 'reviewing' && next.done < next.total) {
      next.done++;
      if (mode === 'fail' && next.done === Math.min(2, next.total)) next = { ...next, state: 'failed', step: '', error: 'claude exited with status 1: API Error: 529 overloaded' };
    } else if (next.step === 'reviewing') next.step = 'writing';
    else if (next.step === 'writing' && ticks > next.total + 3) {
      const now = Date.now();
      // The previous period's report, not an earlier report of this same week.
      const { from } = windowOf(now, tz, 0);
      const prev = [...created, ...baseReports(store, mode, now, tz)].find(x => x.from < from) ?? null;
      const rep = buildReport(store, now, tz, 0, lang, 'r-' + now, prev);
      created = [rep, ...created];
      reviewed += next.total;
      next = { ...next, state: 'done', step: '', report_id: rep.id };
    }
    run = next;
    push(next);
    if (next.state !== 'running' && timer) {
      clearInterval(timer);
      timer = null;
    }
  }, TICK_MS);
  return r;
}

export function cancelRun(push: (r: InsightRun) => void): void {
  if (run?.state !== 'running') return;
  if (timer) clearInterval(timer);
  timer = null;
  run = { ...run, state: 'cancelled', step: '' };
  push(run);
}
