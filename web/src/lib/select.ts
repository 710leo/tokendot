export interface NavOption {
  label: string;
  disabled?: boolean;
}

/** First non-disabled option index, or -1 if none. */
export function firstEnabledIndex(options: readonly NavOption[]): number {
  return options.findIndex(o => !o.disabled);
}

/** Last non-disabled option index, or -1 if none. */
export function lastEnabledIndex(options: readonly NavOption[]): number {
  for (let i = options.length - 1; i >= 0; i--) {
    if (!options[i]!.disabled) return i;
  }
  return -1;
}

/**
 * Moves from `from` by `step` (positive or negative), clamping at the list edges
 * and skipping disabled options. Returns `from` if no enabled option exists in that direction.
 */
export function moveEnabledIndex(options: readonly NavOption[], from: number, step: number): number {
  if (options.length === 0) return -1;
  const dir = step >= 0 ? 1 : -1;
  let target = Math.max(0, Math.min(options.length - 1, from + step));
  while (target >= 0 && target < options.length && options[target]!.disabled) target += dir;
  if (target >= 0 && target < options.length) return target;
  // Fall back toward the starting side when the clamped edge is disabled.
  let back = Math.max(0, Math.min(options.length - 1, from + step)) - dir;
  while (back >= 0 && back < options.length && options[back]!.disabled) back -= dir;
  return back >= 0 && back < options.length ? back : firstEnabledIndex(options);
}

/**
 * Finds the next non-disabled option whose label starts with `query` (case-insensitive),
 * starting at `startFrom` and wrapping once. Repeated single-letter queries cycle through
 * matches sharing that first letter.
 */
export function matchTypeahead(options: readonly NavOption[], query: string, startFrom: number): number {
  const q = query.trim().toLowerCase();
  if (!q || options.length === 0) return -1;
  const n = options.length;
  const start = ((startFrom % n) + n) % n;
  const search = (needle: string, offset: number) => {
    for (let i = 0; i < n; i++) {
      const idx = (offset + i) % n;
      const o = options[idx]!;
      if (!o.disabled && o.label.trim().toLowerCase().startsWith(needle)) return idx;
    }
    return -1;
  };
  const exact = search(q, start);
  if (exact >= 0) return exact;
  // Repeated single character (e.g. "cc"): cycle to the next option starting with that letter.
  if (q.length > 1 && [...q].every(ch => ch === q[0])) return search(q[0]!, (start + 1) % n);
  return -1;
}

export interface RectLike {
  left: number;
  right: number;
  top: number;
  bottom: number;
  width: number;
}

export interface MenuPlacement {
  left: number;
  top: number;
  minWidth: number;
  maxHeight: number;
  side: 'bottom' | 'top';
}

const GAP = 4;
const EDGE = 8;
const MAX_HEIGHT = 280;
const MIN_HEIGHT = 80;

/**
 * Positions a fixed-position dropdown menu relative to its trigger, preferring below
 * and flipping above when there is more room there, while staying inside the viewport.
 */
export function placeMenu(
  trigger: RectLike,
  menu: { width: number; height: number },
  viewport: { width: number; height: number },
  minMenuWidth = 120,
): MenuPlacement {
  const maxWidth = Math.max(0, viewport.width - EDGE * 2);
  const minWidth = Math.min(Math.max(Math.ceil(trigger.width), minMenuWidth), maxWidth);
  const effectiveWidth = Math.min(Math.max(menu.width, minWidth), maxWidth);
  const left = Math.max(EDGE, Math.min(trigger.left, viewport.width - effectiveWidth - EDGE));

  const spaceBelow = viewport.height - trigger.bottom - GAP - EDGE;
  const spaceAbove = trigger.top - GAP - EDGE;
  const placeBelow = menu.height <= spaceBelow || spaceBelow >= spaceAbove;
  if (placeBelow) {
    const maxHeight = Math.max(MIN_HEIGHT, Math.min(MAX_HEIGHT, spaceBelow));
    return { left, top: trigger.bottom + GAP, minWidth, maxHeight, side: 'bottom' };
  }
  const maxHeight = Math.max(MIN_HEIGHT, Math.min(MAX_HEIGHT, spaceAbove));
  const shownHeight = Math.min(menu.height, maxHeight);
  return { left, top: Math.max(EDGE, trigger.top - shownHeight - GAP), minWidth, maxHeight, side: 'top' };
}
