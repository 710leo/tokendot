// Colors of the statistics page's groups, and results tagged with what they were split by.
import { slotColor, slotsFor } from '../../lib/colors';
import type { Dim } from './measures';

/** A result with the dimension it was fetched for. */
export interface Split<T> {
  dim: Dim;
  data: T;
}

/** The remembered slot color of each key of a dimension; keys beyond the slots are gray. "error" is the error groups. */
export function colorsFor(dim: Dim | 'error', keys: string[]): (key: string) => string {
  const slots = slotsFor(dim, keys);
  return key => slotColor(slots.has(key) ? slots.get(key) : -1);
}
