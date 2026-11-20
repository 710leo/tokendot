// Page state lives in the location hash so reloads and links keep it.
// Shape: "#/<page>?range=7&measure=tokens". Defaults are left out, so the
// home page with default settings has an empty hash.
import type { Agent, Origin, TokenType } from './api-types';

export type Page = 'usage' | 'sessions' | 'findings' | 'report' | 'settings' | 'status' | 'popover';
/** A rolling window of hours, or a number of calendar days ending today. */
export type Range = '1h' | '6h' | '24h' | 7 | 30 | 90;
/**
 * The four measures the usage page can select. The first three are the API's
 * `measure`; latency is the span view, served by the span endpoints.
 */
export type UsageMeasure = 'cost' | 'tokens' | 'errors' | 'latency';
export type UsageGroup = 'model' | 'agent' | 'project' | 'origin';
/** How the latency view groups spans, and which statistic its chart draws. */
export type SpanBy = 'type' | 'name';
export type SpanStat = 'p50' | 'p90' | 'p99';

export interface HashState {
  page: Page;
  range: Range;
  measure: UsageMeasure;
  group: UsageGroup;
  /** How the latency view splits spans. */
  by: SpanBy;
  stat: SpanStat;
  agent: Agent | '';
  origin: Origin | '';
  ttype: TokenType;
  /** Local calendar day, "YYYY-MM-DD", or "". */
  day: string;
  /** Open session id, or "". */
  session: string;
  /** Turn of the open session whose spans are shown, or "". */
  turn: string;
  /** Selected span of that turn, or "". */
  span: string;
  /** Report shown on the report page; "" is the latest. */
  report: string;
}

export const DEFAULTS: HashState = {
  page: 'usage',
  range: 30,
  measure: 'cost',
  group: 'model',
  by: 'type',
  stat: 'p50',
  agent: '',
  origin: '',
  ttype: '',
  day: '',
  session: '',
  turn: '',
  span: '',
  report: '',
};

export const PAGES: readonly Page[] = ['usage', 'sessions', 'findings', 'report', 'settings', 'status', 'popover'];
export const RANGES: readonly Range[] = ['1h', '6h', '24h', 7, 30, 90];
export const MEASURES: readonly UsageMeasure[] = ['cost', 'tokens', 'errors', 'latency'];
export const GROUPS: readonly UsageGroup[] = ['model', 'agent', 'project', 'origin'];
export const SPAN_BYS: readonly SpanBy[] = ['type', 'name'];
export const SPAN_STATS: readonly SpanStat[] = ['p50', 'p90', 'p99'];
export const AGENTS: readonly Agent[] = ['claude-code', 'codex'];
export const ORIGINS: readonly Origin[] = ['human', 'automation', 'subagent', 'tokendot'];
export const TOKEN_TYPES: readonly TokenType[] = ['', 'input', 'output', 'cache_read', 'cache_write'];

const PARAM_KEYS = ['range', 'measure', 'group', 'by', 'stat', 'agent', 'origin', 'ttype', 'day', 'session', 'turn', 'span', 'report'] as const;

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
  // Links saved before the latency view replaced the turn median still open it.
  const measure = p.get('measure') === 'turn_p50' ? 'latency' : p.get('measure');
  return {
    page: pick(PAGES, path || null, DEFAULTS.page),
    range: pick(RANGES, p.get('range'), DEFAULTS.range),
    measure: pick(MEASURES, measure, DEFAULTS.measure),
    group: pick(GROUPS, p.get('group'), DEFAULTS.group),
    by: pick(SPAN_BYS, p.get('by'), DEFAULTS.by),
    stat: pick(SPAN_STATS, p.get('stat'), DEFAULTS.stat),
    agent: pick<Agent | ''>(AGENTS, p.get('agent'), ''),
    origin: pick<Origin | ''>(ORIGINS, p.get('origin'), ''),
    ttype: pick(TOKEN_TYPES, p.get('ttype'), DEFAULTS.ttype),
    day: /^\d{4}-\d{2}-\d{2}$/.test(day) ? day : '',
    session: p.get('session') ?? '',
    turn: p.get('turn') ?? '',
    span: p.get('span') ?? '',
    report: p.get('report') ?? '',
  };
}

export function encodeHash(s: HashState): string {
  const p = new URLSearchParams();
  for (const k of PARAM_KEYS) {
    if (s[k] !== DEFAULTS[k]) p.set(k, String(s[k]));
  }
  const q = p.toString();
  const path = s.page === DEFAULTS.page ? '' : s.page;
  if (!path && !q) return '';
  return '#/' + path + (q ? '?' + q : '');
}
