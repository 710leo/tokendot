// Pure helpers for the report and settings pages.
import type { InsightEstimate, InsightStatus, Mark, Report, RuleMetric } from './api-types';
import { fmtShare } from './findings';
import { DASH, fmtDuration, fmtInt, fmtTok, fmtUSD, type Translate } from './format';

/** Mockup class per mark: filled, half, ring, dash. Ink only; never a data color. */
const MARK_CLASS: Record<Mark, 'y' | 'h' | 'n' | 'x'> = { done: 'y', partial: 'h', not: 'n', na: 'x' };

export function markClass(m: Mark): 'y' | 'h' | 'n' | 'x' {
  return MARK_CLASS[m] ?? 'x';
}

/** Verdicts that carry a status dot; the first two levels carry none. */
export function verdictDot(v: Report['dimensions'][number]['verdict']): 'warn' | 'critical' | null {
  return v === 'weak' ? 'warn' : v === 'costly' ? 'critical' : null;
}

export function fmtRuleMetric(v: number | null | undefined, unit: RuleMetric['unit'], t: Translate): string {
  if (v == null) return DASH;
  switch (unit) {
    case 'count':
      // Medians such as parallel sessions can be fractional.
      return Number.isInteger(v) ? fmtInt(v) : (Math.round(v * 10) / 10).toString();
    case 'percent':
      // Rates such as interrupts per turn live below 10%, where the decimal matters.
      return v < 10 && !Number.isInteger(v) ? v.toFixed(1) + '%' : fmtShare(v);
    case 'ms':
      return fmtDuration(v, t);
    case 'usd':
      return fmtUSD(v);
  }
}

/** The four outcome counts; "abandoned" and "unclear" are one level in the report. */
export function outcomeCounts(o: Record<string, number>): { first_try: number; minor_fixes: number; rework: number; abandoned_or_unclear: number } {
  return {
    first_try: o.first_try ?? 0,
    minor_fixes: o.minor_fixes ?? 0,
    rework: o.rework ?? 0,
    abandoned_or_unclear: (o.abandoned ?? 0) + (o.unclear ?? 0),
  };
}

/** One sentence on what a run will read and roughly consume. */
export function estimateSentence(e: InsightEstimate, t: Translate): string {
  if (e.sampled === 0) return t('report.estimate.none');
  // Reading every eligible session is the default; a sample says what it was taken from.
  return t(e.sampled === e.eligible ? 'report.estimateAll' : 'report.estimate', { sampled: fmtInt(e.sampled), eligible: fmtInt(e.eligible), cached: fmtInt(e.cached), calls: fmtInt(e.calls), tokens: fmtTok(e.input_tokens), n: e.sampled });
}

export type GenerateBlock = 'off' | 'no_cli' | 'nothing' | 'consent' | null;

/** Why a run cannot start right now, or null when it can. */
export function generateBlock(s: InsightStatus): GenerateBlock {
  if (!s.enabled) return 'off';
  if (!s.clis.some(c => c.found)) return 'no_cli';
  if (s.estimate.sampled === 0) return 'nothing';
  // The recipient or the scope is not what the user confirmed.
  if (!s.consent.ok) return 'consent';
  return null;
}

/** The company each command line sends to, for saying where content goes. */
const VENDOR: Record<string, string> = { codex: 'OpenAI', claude: 'Anthropic' };

export function vendorOf(cli: string): string {
  return VENDOR[cli] ?? cli;
}

/**
 * The analysis switch can only be turned on once the user has confirmed what
 * would be sent and to whom. Turning it off is always allowed.
 */
export function canToggleInsight(enabled: boolean, consented: boolean): boolean {
  return enabled || consented;
}
