// Which price-list rows belong to the models in the user's own data.
import type { Price } from './api-types';

/** A used model name without a trailing "[...]" (such as "[1m]") and then a trailing "-YYYYMMDD". */
export function baseModelName(name: string): string {
  return name.trim().replace(/\[[^\]]*\]$/, '').replace(/-\d{8}$/, '');
}

/**
 * The price-list model that prices a used model: equal to it, or a prefix of
 * it that ends where a "-" begins, after baseModelName; the longest wins. The
 * boundary keeps "gpt-6" from pricing "gpt-6.2-preview", a different model.
 */
export function priceModelFor(used: string, priceModels: readonly string[]): string | null {
  if (priceModels.includes(used)) return used;
  const base = baseModelName(used);
  let best: string | null = null;
  for (const p of priceModels) {
    if ((base === p || base.startsWith(p + '-')) && (best == null || p.length > best.length)) best = p;
  }
  return best;
}

export interface UsedPrices {
  /** Price rows for models in the data, plus every row the user overrode. */
  rows: Price[];
  /** Used model names that nothing in the price list prices. */
  unpriced: string[];
}

export function usedPrices(used: readonly string[], prices: readonly Price[]): UsedPrices {
  const names = prices.map(p => p.model);
  const matched = new Set<string>();
  const unpriced: string[] = [];
  for (const u of used) {
    // Error rows without a model are recorded as "unknown"; no price can fix that.
    if (u.toLowerCase() === 'unknown') continue;
    const m = priceModelFor(u, names);
    if (m) matched.add(m);
    else unpriced.push(u);
  }
  return { rows: prices.filter(p => matched.has(p.model) || p.source === 'user'), unpriced: [...new Set(unpriced)].sort() };
}
