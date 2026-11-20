// Whether a period can be compared with the one before it. When the agents
// have deleted their older session files, the previous period is partly
// empty and "×22" is true arithmetic but tells the user nothing.
import type { Agent, AgentOverview } from './api-types';

/**
 * The earliest timestamp kept for the agents in scope: all agents, or only
 * the filtered one. Agents with first_ts 0 hold nothing and are ignored.
 * null when nothing is known.
 */
export function earliestData(agents: readonly AgentOverview[] | undefined, agent: Agent | '' = ''): number | null {
  let min: number | null = null;
  for (const a of agents ?? []) {
    if (agent && a.agent !== agent) continue;
    if (!a.first_ts) continue;
    if (min == null || a.first_ts < min) min = a.first_ts;
  }
  return min;
}

/**
 * True when the comparison period starts at or after the earliest data.
 * Without knowing the earliest data (status not loaded, nothing stored) the
 * comparison is allowed; an empty scope shows no delta anyway.
 */
export function comparable(previousFrom: number, earliest: number | null): boolean {
  return earliest == null || previousFrom >= earliest;
}

/** Start of the period right before [from, to), of equal length. */
export function previousFrom(from: number, to: number): number {
  return from - (to - from);
}

/** Local midnight `days` calendar days before dayStart. */
export function daysBefore(dayStart: number, days: number): number {
  const d = new Date(dayStart);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() - days).getTime();
}
