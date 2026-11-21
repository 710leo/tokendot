// What the models block reads out of its rows: per-request figures, and the
// one sentence comparing the highest reasoning effort of a model with a lower one.
import { MIN_RATE_SAMPLES, type ModelEffortRow } from '../../lib/api-types';

/**
 * Reasoning efforts from lowest to highest, as the agents' settings name
 * them. A value not listed here (or none recorded) has no place in the order
 * and stays out of the comparison.
 */
export const EFFORT_ORDER = ['minimal', 'low', 'medium', 'high', 'xhigh', 'max'];

/** Cost per priced request; null when every request of the row lacks a price. */
export function costPerRequest(r: Pick<ModelEffortRow, 'cost_usd' | 'requests' | 'unpriced'>): number | null {
  const priced = r.requests - r.unpriced;
  return priced > 0 ? r.cost_usd / priced : null;
}

export interface EffortSentence {
  /** The model compared within: the costliest one with two efforts to compare. */
  model: string;
  /** Its highest effort with enough requests. */
  top: string;
  /** That effort's share of the model's cost, percent. */
  share: number;
  topPerRequest: number;
  topInput: number;
  /** The effort it is compared with: medium, or the next one down. */
  ref: string;
  refPerRequest: number;
  refInput: number;
}

/**
 * "claude-opus-5-5 at xhigh costs $0.11 per request with 294K of input on
 * average; at medium $0.08 with 191K." The comparison stays within one model:
 * summed over models, a cheap model that mostly runs at a high effort would
 * pull that effort's average down and hide the difference. The input sizes
 * are there because a request's cost follows its input as much as its effort.
 * The model is the costliest one with two ordered efforts that each have at
 * least MIN_RATE_SAMPLES priced requests; null when there is none.
 */
export function effortSentence(rows: ModelEffortRow[]): EffortSentence | null {
  interface Tier { cost: number; priced: number; requests: number; input: number }
  const models = new Map<string, { cost: number; tiers: Map<string, Tier> }>();
  for (const r of rows) {
    const m = models.get(r.model) ?? { cost: 0, tiers: new Map<string, Tier>() };
    m.cost += r.cost_usd;
    if (EFFORT_ORDER.includes(r.effort)) {
      const e = m.tiers.get(r.effort) ?? { cost: 0, priced: 0, requests: 0, input: 0 };
      e.cost += r.cost_usd;
      e.priced += r.requests - r.unpriced;
      e.requests += r.requests;
      e.input += r.input_side_tokens;
      m.tiers.set(r.effort, e);
    }
    models.set(r.model, m);
  }
  const ranked = [...models].filter(([, m]) => m.cost > 0).sort((a, b) => b[1].cost - a[1].cost || a[0].localeCompare(b[0]));
  for (const [model, m] of ranked) {
    const tiers = EFFORT_ORDER.filter(e => (m.tiers.get(e)?.priced ?? 0) >= MIN_RATE_SAMPLES);
    if (tiers.length < 2) continue;
    const top = tiers[tiers.length - 1]!;
    const ref = top !== 'medium' && tiers.includes('medium') ? 'medium' : tiers[tiers.length - 2]!;
    const t = m.tiers.get(top)!, r = m.tiers.get(ref)!;
    return {
      model,
      top,
      share: (t.cost / m.cost) * 100,
      topPerRequest: t.cost / t.priced,
      topInput: t.input / t.requests,
      ref,
      refPerRequest: r.cost / r.priced,
      refInput: r.input / r.requests,
    };
  }
  return null;
}
