import type { RateLimitRow, TableRow, Today } from '../../lib/api-types';
import { OTHER, OTHER_KEY, slotColor, slotsFor } from '../../lib/colors';
import { tokensOf } from '../../lib/metrics';

/** Rows shown before the rest fold into "other": the panel is a glance, not a table. */
export const MAX_MODELS = 5;

export interface TodayRow {
  key: string;
  name: string;
  cost: number;
  tokens: number;
  /** Has requests without a price and no priced cost. */
  noPrice: boolean;
  /** A CSS color, such as "var(--s1)". */
  color: string;
  /** The models folded into "other", comma separated. */
  members?: string;
}

/** Today's models with tokens, most first. A row without tokens (error-only models such as "unknown") says nothing. */
export function todayModels(d: Today): TableRow[] {
  return d.by_model.filter(m => tokensOf(m.tokens) > 0).sort((a, b) => tokensOf(b.tokens) - tokensOf(a.tokens));
}

/** The tray panel's rows: the first MAX_MODELS of todayModels, then the rest as one "other" row. */
export function todayRows(d: Today, otherName: string): TodayRow[] {
  const models = todayModels(d);
  const shown = models.slice(0, MAX_MODELS);
  const rest = models.slice(MAX_MODELS);
  const slots = slotsFor('model', shown.map(m => m.key));
  const rows: TodayRow[] = shown.map(m => ({
    key: m.key,
    name: m.name,
    cost: m.cost_usd,
    tokens: tokensOf(m.tokens),
    noPrice: m.unpriced_requests > 0 && m.cost_usd === 0,
    color: slotColor(slots.get(m.key)),
  }));
  if (rest.length)
    rows.push({
      key: OTHER_KEY,
      name: otherName,
      cost: rest.reduce((a, m) => a + m.cost_usd, 0),
      tokens: rest.reduce((a, m) => a + tokensOf(m.tokens), 0),
      noPrice: false,
      color: slotColor(OTHER),
      members: rest.map(m => m.name).join(', '),
    });
  return rows;
}

/** An agent's limit windows today, shortest first. */
export function limitsOf(d: Pick<Today, 'rate_limits'> | undefined, agent: string): RateLimitRow[] {
  return d ? d.rate_limits.filter(r => r.agent === agent).sort((a, b) => a.window_minutes - b.window_minutes) : [];
}

/** Used shares at which a limit's bar turns to warning, then critical. */
const LIMIT_WARN = 80;
const LIMIT_CRITICAL = 95;

/**
 * How a limit window reads at `now`. Past its reset time the stored reading is
 * out of date: the window has started over and nothing newer was recorded, so
 * it is `reset` with an empty bar instead of the old percentage. Near the end of
 * a window the bar takes the status colors.
 */
export function limitState(r: RateLimitRow, now: number): { reset: boolean; pct: number; level: '' | 'warn' | 'critical'; until: number } {
  const reset = r.resets_at > 0 && r.resets_at <= now;
  const pct = reset ? 0 : Math.max(0, Math.min(100, r.used_percent));
  return { reset, pct, level: reset ? '' : pct >= LIMIT_CRITICAL ? 'critical' : pct >= LIMIT_WARN ? 'warn' : '', until: r.resets_at - now };
}
