// Categorical color slots (ui-design.md §2.1, implementation-plan.md §7).
// The API does not decide colors. A group key gets the next free slot the
// first time it is seen, per grouping dimension, and keeps it across filters,
// sorts and reloads, so a model never changes color.

export const SLOT_COUNT = 8;
/** Slot value for the folded tail and for keys that cannot get a slot. */
export const OTHER = -1;
export const OTHER_KEY = 'other';

interface Entry {
  slot: number;
  /** Logical clock of the last time the key was on screen; used for eviction. */
  seen: number;
}
export interface SlotState {
  clock: number;
  dims: Record<string, Record<string, Entry>>;
}

export function emptySlots(): SlotState {
  return { clock: 0, dims: {} };
}

/**
 * Returns the slot for every visible key and the updated state. `keys` are the
 * keys shown together, in display order (largest first), so on a first visit
 * the largest group gets the first color.
 *
 * Once all eight slots are owned, a new key takes the slot of the key that
 * has been off screen the longest. A slot owned by a visible key is never
 * taken, so two keys on screen never share a color.
 */
export function assignSlots(state: SlotState, dim: string, keys: string[]): { slots: Map<string, number>; state: SlotState } {
  const clock = state.clock + 1;
  const table: Record<string, Entry> = { ...(state.dims[dim] ?? {}) };
  const visible = new Set(keys.filter(k => k !== OTHER_KEY));
  const slots = new Map<string, number>();

  // Refresh the keys that already have a slot first, so eviction below sees
  // them as on screen.
  for (const k of visible) {
    const e = table[k];
    if (e) table[k] = { slot: e.slot, seen: clock };
  }
  for (const k of keys) {
    if (k === OTHER_KEY) {
      slots.set(k, OTHER);
      continue;
    }
    let e = table[k];
    if (!e) {
      const used = new Set(Object.values(table).map(x => x.slot));
      let slot = -1;
      for (let i = 0; i < SLOT_COUNT; i++) {
        if (!used.has(i)) {
          slot = i;
          break;
        }
      }
      if (slot < 0) {
        let victim: string | null = null;
        for (const [owner, oe] of Object.entries(table)) {
          if (visible.has(owner)) continue;
          if (victim == null || oe.seen < table[victim]!.seen) victim = owner;
        }
        if (victim != null) {
          slot = table[victim]!.slot;
          delete table[victim];
        }
      }
      if (slot < 0) {
        slots.set(k, OTHER);
        continue;
      }
      e = { slot, seen: clock };
      table[k] = e;
    }
    slots.set(k, e.slot);
  }
  return { slots, state: { clock, dims: { ...state.dims, [dim]: table } } };
}

/** CSS color for a slot. */
export function slotColor(slot: number | undefined): string {
  return slot == null || slot < 0 ? 'var(--s-other)' : `var(--s${slot + 1})`;
}

const STORAGE_KEY = 'tokendot.colors.v1';

export interface KV {
  getItem(k: string): string | null;
  setItem(k: string, v: string): void;
}

function storage(): KV | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

export function loadSlots(kv: KV | null = storage()): SlotState {
  try {
    const raw = kv?.getItem(STORAGE_KEY);
    if (!raw) return emptySlots();
    const v = JSON.parse(raw) as SlotState;
    if (typeof v.clock !== 'number' || typeof v.dims !== 'object' || !v.dims) return emptySlots();
    return v;
  } catch {
    return emptySlots();
  }
}

export function saveSlots(state: SlotState, kv: KV | null = storage()): void {
  try {
    kv?.setItem(STORAGE_KEY, JSON.stringify(state));
  } catch {
    // Private windows may refuse storage; colors then last for the session.
  }
}

let current: SlotState | null = null;

/** Assigns and persists in one step; what components call. */
export function slotsFor(dim: string, keys: string[]): Map<string, number> {
  current ??= loadSlots();
  const r = assignSlots(current, dim, keys);
  current = r.state;
  saveSlots(current);
  return r.slots;
}
