// Page state lives in the location hash so reloads and links keep it.
// Shape: "#/<page>?range=7&section=speed". Defaults are left out, so the
// home page with default settings has an empty hash.
import type { Agent, Bucket, Origin } from './api-types';
import { BUCKET_MS, customSpan, dayKey, slotKey, slotSpan } from './time';

export type Page = 'usage' | 'sessions' | 'findings' | 'report' | 'evals' | 'settings' | 'status' | 'popover';
/** A rolling window of hours, today, this week so far, or a number of calendar days ending today. */
export type Preset = '1h' | '6h' | '24h' | 'today' | 'week' | 7 | 30 | 90;
/** A preset, or the calendar days from `from` to `to`. */
export type Range = Preset | 'custom';
/** The statistics page's three sections, each picked by its head. */
export type Section = 'cost' | 'speed' | 'quality';
/** What the cost block draws: dollars or tokens. */
export type Unit = 'cost' | 'tokens';
/** The dimensions the page can filter by, and narrow to from a table row. */
export type FilterGroup = 'model' | 'agent' | 'project' | 'origin';
/** What the cost block splits by: a filter dimension, the token class or the reasoning effort. */
export type UsageGroup = FilterGroup | 'token_type' | 'effort';
/** How the latency view groups spans, and which statistic its chart draws. */
export type SpanBy = 'type' | 'name';
export type SpanStat = 'p50' | 'p90' | 'p99';
/** The table under the chart: one row per group, or one row per bucket of the chart. */
export type TableView = 'total' | 'time';
/** Whether the weekly quota chart shows each bucket's usage or a running total. */
export type LimitView = 'period' | 'cumulative';
/** What the chart of what 1% of weekly quota bought draws: all tokens, tokens without cache reads, or the API-equivalent cost. */
export type YieldMeasure = 'tokens' | 'uncached' | 'cost';
/** A share dialog the main window opens over its page, such as the tray panel's Share asks for. */
export type Share = '' | 'today';

/** The evals page's sub-pages: the sets, the runs, one run's report and the comparison of past sessions. */
export type EvalTab = 'sets' | 'runs' | 'report' | 'history';
/** What the user is doing on it: reviewing a set's tasks one by one, or voting blind on a run's answers. */
export type EvalAct = '' | 'review' | 'blind';
export type HistoryDays = 7 | 30 | 90;

export interface HashState {
  page: Page;
  range: Range;
  /** Bounds of a custom range: local days "YYYY-MM-DD" (inclusive) or hours "YYYY-MM-DDTHH" ([from, to)); "" for a preset. */
  from: string;
  to: string;
  section: Section;
  unit: Unit;
  group: UsageGroup;
  /** How the latency view splits spans. */
  by: SpanBy;
  stat: SpanStat;
  agent: Agent | '';
  origin: Origin | '';
  /** Model name filter, or "". */
  model: string;
  /** Project ID filter, or "". */
  project: string;
  view: TableView;
  limitView: LimitView;
  yieldMeasure: YieldMeasure;
  /** Local calendar day, "YYYY-MM-DD", or "". */
  day: string;
  /** A slot shorter than a day, "YYYY-MM-DDTHHMM_<minutes>" (see slotKey), or "". The sessions page lists the sessions active in it. */
  slot: string;
  /** Open session id, or "". */
  session: string;
  /** Turn of the open session whose spans are shown, or "". */
  turn: string;
  /** Selected span of that turn, or "". */
  span: string;
  /** Report shown on the report page; "" is the latest. */
  report: string;
  /** The statistics block to scroll to on arrival, such as "tool-health"; "" for none. */
  block: string;
  /** The finding whose card to scroll to on the findings page; "" for none. */
  finding: string;
  /** The share dialog open over the page: "today" for today's usage; "" for none. */
  share: Share;
  /** The evals page's sub-page. */
  tab: EvalTab;
  /** The open eval set, or "". */
  set: string;
  /** The run whose report is shown, or "" for the newest. */
  run: string;
  /** The open task of the set or the run, or "". */
  task: string;
  act: EvalAct;
  /** How many days the comparison of past sessions covers. */
  days: HistoryDays;
}

export const DEFAULTS: HashState = {
  page: 'usage',
  range: 30,
  from: '',
  to: '',
  section: 'cost',
  unit: 'tokens',
  group: 'model',
  by: 'type',
  stat: 'p50',
  agent: '',
  origin: '',
  model: '',
  project: '',
  view: 'total',
  limitView: 'period',
  yieldMeasure: 'tokens',
  day: '',
  slot: '',
  session: '',
  turn: '',
  span: '',
  report: '',
  block: '',
  finding: '',
  share: '',
  tab: 'sets',
  set: '',
  run: '',
  task: '',
  act: '',
  days: 30,
};

export const PAGES: readonly Page[] = ['usage', 'sessions', 'findings', 'report', 'evals', 'settings', 'status', 'popover'];
export const RANGES: readonly Range[] = ['1h', '6h', '24h', 'today', 'week', 7, 30, 90, 'custom'];
export const SECTIONS: readonly Section[] = ['cost', 'speed', 'quality'];
export const UNITS: readonly Unit[] = ['tokens', 'cost'];
export const FILTER_GROUPS: readonly FilterGroup[] = ['model', 'agent', 'project', 'origin'];
export const GROUPS: readonly UsageGroup[] = [...FILTER_GROUPS, 'token_type', 'effort'];
export const SPAN_BYS: readonly SpanBy[] = ['type', 'name'];
export const SPAN_STATS: readonly SpanStat[] = ['p50', 'p90', 'p99'];
export const AGENTS: readonly Agent[] = ['claude-code', 'codex', 'agy', 'kimi-code', 'opencode', 'dsh'];
export const ORIGINS: readonly Origin[] = ['human', 'automation', 'subagent', 'tokendot'];
export const TABLE_VIEWS: readonly TableView[] = ['total', 'time'];
export const LIMIT_VIEWS: readonly LimitView[] = ['period', 'cumulative'];
export const YIELD_MEASURES: readonly YieldMeasure[] = ['tokens', 'uncached', 'cost'];
export const SHARES: readonly Share[] = ['today'];
export const EVAL_TABS: readonly EvalTab[] = ['sets', 'runs', 'report', 'history'];
const EVAL_ACTS: readonly EvalAct[] = ['review', 'blind'];
export const HISTORY_DAYS: readonly HistoryDays[] = [7, 30, 90];

const PARAM_KEYS = [
  'range', 'from', 'to', 'section', 'unit', 'group', 'by', 'stat', 'agent', 'origin', 'model', 'project', 'view', 'day', 'slot', 'session', 'turn', 'span', 'report',
  'block', 'finding', 'limitView', 'yieldMeasure', 'share', 'tab', 'set', 'run', 'task', 'act', 'days',
] as const;

/**
 * Links saved before the page had sections picked a measure; each lands in
 * the section that now holds it. `turn_p50` predates the latency view.
 */
const OLD_MEASURES: Record<string, { section: Section; unit?: Unit }> = {
  cost: { section: 'cost', unit: 'cost' },
  tokens: { section: 'cost', unit: 'tokens' },
  errors: { section: 'quality' },
  latency: { section: 'speed' },
  turn_p50: { section: 'speed' },
};

function pick<T>(list: readonly T[], raw: string | null, fallback: T): T {
  if (raw == null) return fallback;
  return list.find(x => String(x) === raw) ?? fallback;
}

export function decodeHash(hash: string): HashState {
  let h = hash.startsWith('#') ? hash.slice(1) : hash;
  let path = '';
  if (h.startsWith('/')) {
    const q = h.indexOf('?');
    path = q < 0 ? h.slice(1) : h.slice(1, q);
    h = q < 0 ? '' : h.slice(q + 1);
  } else if (h.startsWith('?')) {
    h = h.slice(1);
  }
  const p = new URLSearchParams(h);
  const day = p.get('day') ?? '';
  const slot = p.get('slot') ?? '';
  const m = p.get('measure');
  const old = m && Object.hasOwn(OLD_MEASURES, m) ? OLD_MEASURES[m] : undefined;
  // A custom range with malformed or backwards bounds falls back to the default range.
  const from = p.get('from') ?? '';
  const to = p.get('to') ?? '';
  let range = pick(RANGES, p.get('range'), DEFAULTS.range);
  const custom = range === 'custom' && !!customSpan(from, to);
  if (range === 'custom' && !custom) range = DEFAULTS.range;
  const project = p.get('project') ?? '';
  return {
    page: pick(PAGES, path || null, DEFAULTS.page),
    range,
    from: custom ? from : '',
    to: custom ? to : '',
    section: pick(SECTIONS, p.get('section'), old?.section ?? DEFAULTS.section),
    unit: pick(UNITS, p.get('unit'), old?.unit ?? DEFAULTS.unit),
    group: pick(GROUPS, p.get('group'), DEFAULTS.group),
    by: pick(SPAN_BYS, p.get('by'), DEFAULTS.by),
    stat: pick(SPAN_STATS, p.get('stat'), DEFAULTS.stat),
    agent: pick<Agent | ''>(AGENTS, p.get('agent'), ''),
    origin: pick<Origin | ''>(ORIGINS, p.get('origin'), ''),
    model: p.get('model') ?? '',
    // Project IDs start at 1: the API reads 0 as no filter.
    project: /^[1-9]\d*$/.test(project) ? project : '',
    view: pick(TABLE_VIEWS, p.get('view'), DEFAULTS.view),
    limitView: pick(LIMIT_VIEWS, p.get('limitView'), DEFAULTS.limitView),
    yieldMeasure: pick(YIELD_MEASURES, p.get('yieldMeasure'), DEFAULTS.yieldMeasure),
    day: /^\d{4}-\d{2}-\d{2}$/.test(day) ? day : '',
    slot: slotSpan(slot) ? slot : '',
    session: p.get('session') ?? '',
    turn: p.get('turn') ?? '',
    span: p.get('span') ?? '',
    report: p.get('report') ?? '',
    block: /^[a-z][a-z-]*$/.test(p.get('block') ?? '') ? p.get('block')! : '',
    finding: /^[a-z_]+$/.test(p.get('finding') ?? '') ? p.get('finding')! : '',
    share: pick<Share>(SHARES, p.get('share'), ''),
    tab: pick(EVAL_TABS, p.get('tab'), DEFAULTS.tab),
    set: p.get('set') ?? '',
    run: p.get('run') ?? '',
    task: p.get('task') ?? '',
    act: pick<EvalAct>(EVAL_ACTS, p.get('act'), ''),
    days: HISTORY_DAYS.find(n => String(n) === p.get('days')) ?? DEFAULTS.days,
  };
}

export function encodeHash(s: HashState): string {
  const p = new URLSearchParams();
  for (const k of PARAM_KEYS) {
    if ((k === 'from' || k === 'to') && s.range !== 'custom') continue;
    if (s[k] !== DEFAULTS[k]) p.set(k, String(s[k]));
  }
  const q = p.toString();
  const path = s.page === DEFAULTS.page ? '' : s.page;
  if (!path && !q) return '';
  return '#/' + path + (q ? '?' + q : '');
}

/**
 * Opens a chart bucket's sessions: a day's are those that started on it; a
 * slot shorter than a day lists those active in it, so a long session that
 * began earlier still shows under the hour it ran in.
 */
export function bucketSessions(ts: number, bucket: Bucket): Partial<HashState> {
  const short = bucket !== 'day' && bucket !== 'week';
  return { page: 'sessions', day: short ? '' : dayKey(ts), slot: short ? slotKey(ts, BUCKET_MS[bucket]) : '', session: '' };
}
