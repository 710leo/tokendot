// Narrowing the usage page to one row of its table.
import { OTHER_KEY } from '../../lib/colors';
import { AGENTS, ORIGINS, type FilterGroup, type HashState, type UsageGroup } from '../../lib/hash';

/** The dimension a narrowed table splits by next: the first one not yet filtered. */
const NEXT: readonly FilterGroup[] = ['model', 'project', 'agent', 'origin'];

/** Whether a row's key can be a filter value of its dimension. Token classes and efforts are not filters. */
function filterable(group: UsageGroup, key: string): boolean {
  if (!key || key === OTHER_KEY) return false;
  switch (group) {
    case 'agent':
      return (AGENTS as readonly string[]).includes(key);
    case 'origin':
      return (ORIGINS as readonly string[]).includes(key);
    case 'project':
      // "No project" is key 0, which the API reads as no filter at all.
      return /^[1-9]\d*$/.test(key);
    case 'model':
      return true;
    default:
      return false;
  }
}

/**
 * The state after picking a row: its key becomes the filter of its dimension
 * and the table splits by the next unfiltered one, so a project shows its
 * models and a model its projects. null when the row cannot be a filter or
 * every dimension is already filtered.
 */
export function drillPatch(state: Pick<HashState, FilterGroup>, group: UsageGroup, key: string): Partial<HashState> | null {
  if (!filterable(group, key)) return null;
  const filters = { ...state, [group]: key };
  const next = NEXT.find(g => !filters[g]);
  return next ? { [group]: key, group: next } : null;
}
