// Grouping and number formatting for the findings page (implementation-plan.md §13).
import type { DetectorId, Finding, FindingMetric, FindingsResult, FindingState, GoodPattern } from './api-types';
import { DASH, fmtInt } from './format';
import type { Section } from './hash';

/**
 * The statistics block that shows each finding's topic over time
 * (usage-redesign.md §5.5): a finding links to it, and the block links back
 * while the finding still needs a decision or did not improve.
 */
export const TREND_BLOCK: Record<DetectorId, { section: Section; block: string }> = {
  cache_rebuild: { section: 'cost', block: 'cache' },
  premium_readonly: { section: 'cost', block: 'models' },
  advisor_cost: { section: 'cost', block: 'models' },
  large_command_output: { section: 'cost', block: 'tool-results' },
  tool_failure_loop: { section: 'quality', block: 'tool-health' },
  rate_limited: { section: 'quality', block: 'errors' },
  unverified_edits: { section: 'quality', block: 'habits' },
  opener_without_anchor: { section: 'quality', block: 'habits' },
  context_pressure: { section: 'quality', block: 'pressure' },
  long_sessions: { section: 'quality', block: 'pressure' },
};

/** The findings a block links to: those of its topic that are new or did not improve. */
export function findingsOf(r: FindingsResult | undefined, block: string): Finding[] {
  return r ? r.findings.filter(f => (f.state === 'new' || f.state === 'not_improved') && TREND_BLOCK[f.id]?.block === block) : [];
}

export type FindingGroup = FindingState | 'good';

/**
 * Page order. "Not improved" sits above "improved": an adopted change that did
 * not work needs another look, one that worked needs none.
 */
export const GROUP_ORDER: readonly FindingGroup[] = ['new', 'adopted', 'not_improved', 'improved', 'good', 'ignored'];

export type Grouped = { group: Exclude<FindingGroup, 'good'>; findings: Finding[] } | { group: 'good'; good: GoodPattern[] };

/** Non-empty groups in page order. Within a group the server's order is kept. */
export function groupFindings(r: FindingsResult): Grouped[] {
  const out: Grouped[] = [];
  for (const g of GROUP_ORDER) {
    if (g === 'good') {
      if (r.good.length) out.push({ group: 'good', good: r.good });
      continue;
    }
    const list = r.findings.filter(f => f.state === g);
    if (list.length) out.push({ group: g, findings: list });
  }
  return out;
}

export function newCount(r: FindingsResult | undefined): number {
  return r ? r.findings.filter(f => f.state === 'new').length : 0;
}

/** A share given in percent (0–100): whole numbers, one decimal below 1%. */
export function fmtShare(v: number | null | undefined): string {
  if (v == null) return DASH;
  return (v > 0 && v < 1 ? v.toFixed(1) : String(Math.round(v))) + '%';
}

/** Short money for the small recheck columns, which are 40 px wide. */
export function fmtUSDShort(v: number): string {
  if (v >= 1000) return '$' + +(v / 1000).toPrecision(2) + 'K';
  if (v >= 10) return '$' + Math.round(v);
  return '$' + v.toFixed(v >= 1 ? 1 : 2);
}

/** One recheck value by the metric's unit; a dash when the window had nothing to measure. */
export function fmtMetric(v: number | null | undefined, unit: FindingMetric['unit']): string {
  if (v == null) return DASH;
  switch (unit) {
    case 'count':
      return fmtInt(Math.round(v));
    case 'percent':
      return fmtShare(v);
    case 'usd':
      return fmtUSDShort(v);
  }
}

/** An estimate's bound, rounded to two significant digits: "$12", "$1,200", "$0.46". */
export function fmtUSD2(v: number): string {
  if (!(v > 0)) return '$0';
  const n = +v.toPrecision(2);
  return '$' + (n >= 1000 ? new Intl.NumberFormat('en-US').format(n) : String(n));
}
