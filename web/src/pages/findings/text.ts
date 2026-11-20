// Every sentence on the findings page is built here from the detector ID plus
// the server's params and labels; the wording lives in the locale files.
import type { DetectorId, Finding, FindingEvidence, GoodPattern } from '../../lib/api-types';
import { fmtShare } from '../../lib/findings';
import { fmtInt, fmtTok, fmtUSD, type Translate } from '../../lib/format';

/** How each documented param is written in a sentence. */
const PARAM_FORMAT: Record<string, (v: number) => string> = {
  count: fmtInt,
  total: fmtInt,
  failures: fmtInt,
  threshold: fmtInt,
  calls: fmtInt,
  sessions: fmtInt,
  tokens: fmtTok,
  chars: fmtTok,
  avg_input: fmtTok,
  cost: fmtUSD,
  share: fmtShare,
};

/** Detectors whose advice comes with a copyable snippet. */
const SNIPPETS: ReadonlySet<DetectorId> = new Set(['premium_readonly', 'unverified_edits']);

/** How an evidence item's value is described, per detector; absent = no detail. */
const EVIDENCE_VALUE: Partial<Record<DetectorId, (v: number) => string>> = {
  cache_rebuild: fmtTok,
  premium_readonly: fmtUSD,
  context_pressure: fmtInt,
  large_command_output: fmtTok,
  tool_failure_loop: fmtInt,
  rate_limited: fmtInt,
  long_sessions: fmtInt,
  advisor_cost: fmtUSD,
  unverified_edits: fmtInt,
};

export function textParams(params: Record<string, number>, labels: Record<string, string> = {}): Record<string, string | number> {
  const out: Record<string, string | number> = { ...labels };
  for (const [k, v] of Object.entries(params)) out[k] = (PARAM_FORMAT[k] ?? fmtInt)(v);
  // `n` picks the English plural form; it follows the sentence's main count.
  out.n = params.count ?? params.calls ?? 0;
  return out;
}

export interface FindingText {
  title: string;
  basis: string;
  advice: string;
  snippet: string | null;
  metric: string;
}

export function findingText(f: Pick<Finding, 'id' | 'params' | 'labels'>, t: Translate): FindingText {
  const p = textParams(f.params, f.labels);
  const k = `finding.${f.id}.`;
  return {
    title: t(k + 'title'),
    basis: t(k + 'basis', p),
    advice: t(k + 'advice', p),
    snippet: SNIPPETS.has(f.id) ? t(k + 'snippet') : null,
    metric: t(k + 'metric'),
  };
}

export function goodText(g: GoodPattern, t: Translate): { title: string; basis: string } {
  const p = textParams(g.params);
  return { title: t(`good.${g.id}.title`), basis: t(`good.${g.id}.basis`, p) };
}

/** "Bash, 48.2K characters" and the like; empty when the detector has nothing to add. */
export function evidenceDetail(id: DetectorId, e: FindingEvidence, t: Translate): string {
  const fmt = EVIDENCE_VALUE[id];
  if (!fmt || !e.value) return '';
  return t(`finding.${id}.evidence`, { value: fmt(e.value), label: e.label || '–', n: e.value });
}
