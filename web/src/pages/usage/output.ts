import type { OutputTotals } from '../../lib/api-types';

export interface OutputRatios {
  /** The scope's cost over its commits; null without commits or before the cost has loaded. */
  perCommit: number | null;
  /** The scope's cost over its changed lines (added plus removed) in thousands. */
  perKLines: number | null;
}

/**
 * What the output block divides the scope's whole cost by (usage-redesign.md
 * §5.2): commits, and thousands of lines changed. A denominator of 0 gives
 * null, shown as "–", never a division by zero.
 */
export function outputRatios(cost: number | undefined, o: Pick<OutputTotals, 'lines_added' | 'lines_removed' | 'commits'>): OutputRatios {
  if (cost == null) return { perCommit: null, perKLines: null };
  const lines = o.lines_added + o.lines_removed;
  return { perCommit: o.commits ? cost / o.commits : null, perKLines: lines ? cost / (lines / 1000) : null };
}
