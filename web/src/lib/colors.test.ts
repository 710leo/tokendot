import { describe, expect, it } from 'vitest';
import { assignSlots, emptySlots, loadSlots, OTHER, saveSlots, slotColor, SLOT_COUNT, type KV, type SlotState } from './colors';

function memory(): KV & { data: Map<string, string> } {
  const data = new Map<string, string>();
  return { data, getItem: k => data.get(k) ?? null, setItem: (k, v) => void data.set(k, v) };
}

function run(state: SlotState, dim: string, keys: string[]) {
  const r = assignSlots(state, dim, keys);
  return { slots: Object.fromEntries(r.slots), state: r.state };
}

describe('assignSlots', () => {
  it('gives slots in the order keys are first seen', () => {
    const { slots } = run(emptySlots(), 'model', ['opus', 'fable', 'haiku']);
    expect(slots).toEqual({ opus: 0, fable: 1, haiku: 2 });
  });

  it('keeps a key on its slot when filters and sorting change', () => {
    let s = run(emptySlots(), 'model', ['opus', 'fable', 'haiku', 'sol']).state;
    const filtered = run(s, 'model', ['sol']);
    expect(filtered.slots).toEqual({ sol: 3 });
    s = filtered.state;
    expect(run(s, 'model', ['haiku', 'sol', 'opus']).slots).toEqual({ haiku: 2, sol: 3, opus: 0 });
  });

  it('always paints "other" gray and never gives it a slot', () => {
    const { slots, state } = run(emptySlots(), 'project', ['a', 'other', 'b']);
    expect(slots).toEqual({ a: 0, other: OTHER, b: 1 });
    expect(state.dims.project!.other).toBeUndefined();
    expect(slotColor(OTHER)).toBe('var(--s-other)');
    expect(slotColor(0)).toBe('var(--s1)');
  });

  it('keeps dimensions apart', () => {
    let s = run(emptySlots(), 'model', ['opus']).state;
    s = run(s, 'project', ['api', 'web']).state;
    expect(run(s, 'model', ['opus', 'fable']).slots).toEqual({ opus: 0, fable: 1 });
  });

  it('reuses the slot of the key off screen the longest once all are taken', () => {
    const first = Array.from({ length: SLOT_COUNT }, (_, i) => 'p' + i);
    let s = run(emptySlots(), 'project', first).state;
    // p0..p3 seen again later than p4..p7.
    s = run(s, 'project', ['p0', 'p1', 'p2', 'p3']).state;
    const r = run(s, 'project', ['p0', 'new']);
    expect(r.slots.p0).toBe(0);
    expect(r.slots.new).toBe(4); // p4 was the least recently seen
    expect(r.state.dims.project!.p4).toBeUndefined();
  });

  it('never gives two keys on screen the same color', () => {
    let s = emptySlots();
    const views = [
      ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'other'],
      ['i', 'j', 'a', 'k', 'l', 'b', 'm', 'n', 'other'],
      ['h', 'i', 'o', 'p', 'a', 'q', 'r', 's'],
      ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h'],
    ];
    for (const keys of views) {
      const r = run(s, 'project', keys);
      s = r.state;
      const used = keys.filter(k => k !== 'other').map(k => r.slots[k]);
      expect(new Set(used).size).toBe(used.length);
      for (const v of used) expect(v).toBeGreaterThanOrEqual(0);
    }
  });

  it('falls back to gray when more than eight keys are visible at once', () => {
    const keys = Array.from({ length: SLOT_COUNT + 1 }, (_, i) => 'k' + i);
    const { slots } = run(emptySlots(), 'model', keys);
    expect(slots['k' + SLOT_COUNT]).toBe(OTHER);
  });
});

describe('persistence', () => {
  it('round-trips through storage', () => {
    const kv = memory();
    const { state } = run(emptySlots(), 'model', ['opus', 'fable']);
    saveSlots(state, kv);
    const back = loadSlots(kv);
    expect(back).toEqual(state);
    expect(run(back, 'model', ['fable']).slots).toEqual({ fable: 1 });
  });
  it('starts over on corrupt data', () => {
    const kv = memory();
    kv.setItem('tokendot.colors.v1', '{not json');
    expect(loadSlots(kv)).toEqual(emptySlots());
    kv.setItem('tokendot.colors.v1', '{"clock":"x"}');
    expect(loadSlots(kv)).toEqual(emptySlots());
  });
  it('survives storage that throws', () => {
    const kv: KV = { getItem: () => { throw new Error('denied'); }, setItem: () => { throw new Error('denied'); } };
    expect(loadSlots(kv)).toEqual(emptySlots());
    expect(() => saveSlots(emptySlots(), kv)).not.toThrow();
  });
});
