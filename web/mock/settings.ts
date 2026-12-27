// In-memory /settings and /pricing, validated like internal/api/settings.go
// and pricing.go so the interface sees the same errors.
import type { Price } from '../src/lib/api-types';
import { LANGS } from '../src/lib/format';
import { LIMIT_AGENTS } from '../src/pages/popover/limits';

type Rule = ((v: string) => string | null) | null;

const oneOf = (...allowed: string[]): Rule => v => (allowed.includes(v) ? null : 'must be one of ' + allowed.map(a => JSON.stringify(a)).join(', '));
const intRange = (lo: number, hi: number): Rule => v => (/^-?\d+$/.test(v) && +v >= lo && +v <= hi ? null : `must be an integer from ${lo} to ${hi}`);
// The real core accepts what is absolute on its own system; the mock stands in
// for any system's core, so it accepts the union of those shapes, the same
// shape check the settings page makes.
const filePath: Rule = v => (v === '' || /^(~[\\/]|\/|\\\\|[A-Za-z]:[\\/])/.test(v) ? null : 'must be empty, an absolute path or a path starting with "~/"');

const RULES: Record<string, Rule> = {
  language: oneOf('', ...LANGS),
  theme: oneOf('', 'light', 'dark'),
  tray_hidden_limits: v => {
    if (!v) return null;
    const ids = v.split(',');
    if (ids.some(id => !LIMIT_AGENTS.some(a => a.agent === id))) return 'unknown quota agent';
    return new Set(ids).size === ids.length ? null : 'duplicate quota agent';
  },
  retention_months: intRange(1, 120),
  codex_human_originators: null,
  insight_enabled: oneOf('true', 'false'),
  insight_sample: v => (v === 'all' ? null : intRange(4, 30)!(v) && 'must be "all" or an integer from 4 to 30'),
  insight_provider: oneOf('', 'codex', 'claude'),
  insight_review_model: null,
  insight_review_effort: oneOf('', 'low', 'medium', 'high', 'xhigh', 'max'),
  evals_judge: v => (/^$|^off$|^(claude|codex):.+$/.test(v) ? null : 'must be empty, "off", "claude:<model>" or "codex:<model>"'),
  claude_statusline_file: filePath,
  codex_reset_forecast: oneOf('', 'true', 'false'),
  gemini_reset_reminder: oneOf('', 'true', 'false'),
  kimi_quota_query: oneOf('', 'true', 'false'),
  update_check: oneOf('', 'true', 'false'),
  update_download: oneOf('', 'true', 'false'),
};
const KEYS = Object.keys(RULES).sort();

export const settings = new Map<string, string>();

export function getSettings(): Record<string, string> {
  return Object.fromEntries(KEYS.filter(k => settings.has(k)).map(k => [k, settings.get(k)!]));
}

/** Applies a PUT body; returns an error message and changes nothing when any key or value is bad. */
export function putSettings(body: unknown): string | null {
  if (!body || typeof body !== 'object' || Array.isArray(body)) return 'body must be a JSON object of strings';
  const entries = Object.entries(body as Record<string, unknown>);
  const unknown = entries.map(([k]) => k).filter(k => !(k in RULES)).sort();
  if (unknown.length) return `unknown setting ${unknown.join(', ')}; allowed: ${KEYS.join(', ')}`;
  for (const [k, v] of entries) {
    if (typeof v !== 'string') return `${k} must be a string`;
    const err = RULES[k]?.(v);
    if (err) return `${k} ${err}`;
  }
  for (const [k, v] of entries) settings.set(k, v as string);
  return null;
}

type Five = Pick<Price, 'input' | 'output' | 'cache_read' | 'cache_write_5m' | 'cache_write_1h'>;

const BUILTIN: [string, Five][] = [
  ['claude-opus-5-5', { input: 5, output: 25, cache_read: 0.5, cache_write_5m: 6.25, cache_write_1h: 10 }],
  ['claude-fable-5-2', { input: 8, output: 40, cache_read: 0.8, cache_write_5m: 10, cache_write_1h: 16 }],
  ['claude-sonnet-5', { input: 3, output: 15, cache_read: 0.3, cache_write_5m: 3.75, cache_write_1h: 6 }],
  ['claude-haiku-5-5', { input: 1, output: 5, cache_read: 0.1, cache_write_5m: 1.25, cache_write_1h: 2 }],
  ['gpt-6.1-sol', { input: 2, output: 12, cache_read: 0.2, cache_write_5m: 0, cache_write_1h: 0 }],
  ['gpt-6.1-mini', { input: 0.4, output: 1.6, cache_read: 0.04, cache_write_5m: 0, cache_write_1h: 0 }],
  ['gpt-6', { input: 1.25, output: 10, cache_read: 0.125, cache_write_5m: 0, cache_write_1h: 0 }],
  // Not in the sample data: shown only under "all models".
  ['claude-opus-4-8', { input: 5, output: 25, cache_read: 0.5, cache_write_5m: 6.25, cache_write_1h: 10 }],
  ['claude-haiku-4-6', { input: 0.8, output: 4, cache_read: 0.08, cache_write_5m: 1, cache_write_1h: 1.6 }],
  ['gpt-5.5', { input: 1.25, output: 10, cache_read: 0.125, cache_write_5m: 0, cache_write_1h: 0 }],
];
/** One override from the start, on a model outside the data, so "in your data" still lists it. */
const SEED_OVERRIDES: [string, Five][] = [['claude-haiku-4-6', { input: 0.5, output: 2.5, cache_read: 0.05, cache_write_5m: 0.6, cache_write_1h: 1 }]];

export const overrides = new Map<string, Five>(SEED_OVERRIDES);

/** Built-in models the downloaded list lacks, as LiteLLM lacks the Kimi Code names: they keep the built-in price. */
const NOT_UPSTREAM = new Set(['gpt-5.5']);
let refreshed = false;

/** POST /pricing/refresh: the download is laid over the built-in list. */
export function refreshPrices(): Price[] {
  refreshed = true;
  return priceList();
}

export function priceList(): Price[] {
  const listSource = (model: string) => (refreshed && !NOT_UPSTREAM.has(model) ? ('refreshed' as const) : ('builtin' as const));
  const out: Price[] = BUILTIN.map(([model, p]) => (overrides.has(model) ? { model, ...overrides.get(model)!, source: 'user' as const } : { model, ...p, source: listSource(model) }));
  for (const [model, p] of overrides) if (!BUILTIN.some(([m]) => m === model)) out.push({ model, ...p, source: 'user' });
  return out.sort((a, b) => a.model.localeCompare(b.model));
}

export function putPrice(model: string, body: unknown): string | null {
  if (!model.trim()) return 'model is required';
  const b = (body ?? {}) as Record<string, unknown>;
  const p = {} as Five;
  for (const f of ['input', 'output', 'cache_read', 'cache_write_5m', 'cache_write_1h'] as const) {
    const v = b[f];
    if (typeof v !== 'number') return `${f} is required`;
    if (v < 0) return `${f} must not be negative`;
    p[f] = v;
  }
  overrides.set(model, p);
  return null;
}

export function resetSettings(): void {
  settings.clear();
  overrides.clear();
  for (const [m, p] of SEED_OVERRIDES) overrides.set(m, p);
  refreshed = false;
}
