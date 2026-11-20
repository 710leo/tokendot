// Page state lives in the location hash so reloads and links keep it.
// Shape: "#/<page>?range=7&measure=tokens". Defaults are left out, so the
// home page with default settings has an empty hash.
import type { Agent, Origin, TokenType } from './api-types';

export type Page = 'usage' | 'sessions' | 'findings' | 'report' | 'settings' | 'status' | 'popover';
export type Range = 7 | 30 | 90;
/** The four measures the usage page can select. Names match the API's `measure`. */
export type UsageMeasure = 'cost' | 'tokens' | 'errors' | 'turn_p50';
export type UsageGroup = 'model' | 'agent' | 'project' | 'origin';

export interface HashState {
  page: Page;
  range: Range;
  measure: UsageMeasure;
  group: UsageGroup;
  agent: Agent | '';
  origin: Origin | '';
  ttype: TokenType;
  /** Local calendar day, "YYYY-MM-DD", or "". */
  day: string;
  /** Open session id, or "". */
  session: string;
  /** Report shown on the report page; "" is the latest. */
  report: string;
}

export const DEFAULTS: HashState = {
  page: 'usage',
  range: 30,
  measure: 'cost',
  group: 'model',
  agent: '',
  origin: '',
  ttype: '',
  day: '',
  session: '',
  report: '',
};

export const PAGES: readonly Page[] = ['usage', 'sessions', 'findings', 'report', 'settings', 'status', 'popover'];
export const RANGES: readonly Range[] = [7, 30, 90];
export const MEASURES: readonly UsageMeasure[] = ['cost', 'tokens', 'errors', 'turn_p50'];
export const GROUPS: readonly UsageGroup[] = ['model', 'agent', 'project', 'origin'];
export const AGENTS: readonly Agent[] = ['claude-code', 'codex'];
export const ORIGINS: readonly Origin[] = ['human', 'automation', 'subagent', 'tokendot'];
export const TOKEN_TYPES: readonly TokenType[] = ['', 'input', 'output', 'cache_read', 'cache_write'];

const PARAM_KEYS = ['range', 'measure', 'group', 'agent', 'origin', 'ttype', 'day', 'session', 'report'] as const;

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
  return {
    page: pick(PAGES, path || null, DEFAULTS.page),
    range: pick(RANGES, p.get('range'), DEFAULTS.range),
    measure: pick(MEASURES, p.get('measure'), DEFAULTS.measure),
    group: pick(GROUPS, p.get('group'), DEFAULTS.group),
    agent: pick<Agent | ''>(AGENTS, p.get('agent'), ''),
    origin: pick<Origin | ''>(ORIGINS, p.get('origin'), ''),
    ttype: pick(TOKEN_TYPES, p.get('ttype'), DEFAULTS.ttype),
    day: /^\d{4}-\d{2}-\d{2}$/.test(day) ? day : '',
    session: p.get('session') ?? '',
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
