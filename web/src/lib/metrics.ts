// Values the usage page reads out of a Totals object.
import type { Tokens, Totals, TokenType } from './api-types';

/**
 * What a grouped chart and its table measure: the API's cost, tokens or
 * errors, or latency, which the span endpoints serve.
 */
export type UsageMeasure = 'cost' | 'tokens' | 'errors' | 'latency';

/**
 * Errors as the series endpoint counts them: API errors plus tool failures.
 * Totals has no such field. A Codex-only scope has api_errors = null because
 * Codex does not record API errors; there the count is tool failures alone.
 */
export function errorsOf(t: Totals): number {
  return (t.api_errors ?? 0) + t.tool_failures;
}

export function tokensOf(tk: Tokens, type: TokenType = ''): number {
  switch (type) {
    case 'input':
      return tk.input;
    case 'output':
      return tk.output;
    case 'cache_read':
      return tk.cache_read;
    case 'cache_write':
      return tk.cache_write;
    default:
      return tk.input + tk.output + tk.cache_read + tk.cache_write;
  }
}

/** The selected measure of one scope; null means "not available". */
export function measureOf(t: Totals, m: UsageMeasure): number | null {
  switch (m) {
    case 'cost':
      return t.cost_usd;
    case 'tokens':
      return tokensOf(t.tokens);
    case 'errors':
      return errorsOf(t);
    case 'latency':
      return t.request_p50_ms;
  }
}

/** Percentiles cannot be stacked or summed; they are drawn as lines. */
export function isAdditive(m: UsageMeasure): boolean {
  return m !== 'latency';
}

/** Whether a scope holds any usage at all; with none, values are "–", not 0. */
export function hasUsage(t: Totals): boolean {
  return t.requests > 0 || t.cost_usd > 0 || tokensOf(t.tokens) > 0;
}
