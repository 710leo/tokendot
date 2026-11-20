// Labels for rule metric IDs. The engine defines the IDs; this table knows the
// ones below and shows the raw ID for anything new, so an unknown metric stays
// visible rather than disappearing.
import type { BehaviorId } from '../../lib/api-types';
import type { Translate } from '../../lib/format';

/** The engine's rule metric IDs (fixed 2026-11-20); anything else falls back to its raw ID. */
export const KNOWN_METRICS = [
  'opener_without_anchor', // prompting
  'cache_rebuild', 'context_pressure', // context
  'top_model_cost_share', 'cache_read_share', 'subagent_session_share', 'advisor_cost', // tooling
  'tool_failure_loop', 'interrupted_human_turns', // iteration
  'concurrent_sessions_median', // workflow
  'unverified_edits', // quality
  'interrupt_rate', 'turn_p50_ms', 'turn_p99_ms', 'human_turns_per_session', // autonomy
] as const;

export const BEHAVIORS: readonly BehaviorId[] = [
  'states_goal', 'gives_scope', 'gives_done_criteria', 'gives_example', 'aligns_first',
  'points_missing_context', 'questions_reasoning', 'verifies_claims', 'iterates', 'closes_loop', 'writes_down_rules',
];

const KNOWN = new Set<string>(KNOWN_METRICS);
const BEHAVIOR_SET = new Set<string>(BEHAVIORS);

/** A metric or behavior ID as words; the raw ID when it is not in the table. */
export function metricLabel(id: string, t: Translate): string {
  if (KNOWN.has(id)) return t('metric.' + id);
  if (BEHAVIOR_SET.has(id)) return t('behavior.' + id);
  return id;
}
