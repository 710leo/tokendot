import { describe, expect, it } from 'vitest';
import { firstEnabledIndex, lastEnabledIndex, matchTypeahead, moveEnabledIndex, placeMenu } from './select';

describe('select navigation helpers', () => {
  const opts = [
    { label: 'codex' },
    { label: 'claude', disabled: true },
    { label: 'antigravity' },
    { label: 'kimi' },
  ];

  it('finds first and last enabled indices', () => {
    expect(firstEnabledIndex(opts)).toBe(0);
    expect(lastEnabledIndex(opts)).toBe(3);
    expect(firstEnabledIndex([{ label: 'a', disabled: true }])).toBe(-1);
    expect(lastEnabledIndex([{ label: 'a', disabled: true }])).toBe(-1);
  });

  it('skips disabled options and clamps at edges', () => {
    expect(moveEnabledIndex(opts, 0, 1)).toBe(2);
    expect(moveEnabledIndex(opts, 2, -1)).toBe(0);
    expect(moveEnabledIndex(opts, 0, -1)).toBe(0);
    expect(moveEnabledIndex(opts, 3, 1)).toBe(3);
    expect(moveEnabledIndex([{ label: 'a' }, { label: 'b', disabled: true }], 0, 1)).toBe(0);
  });

  it('matches typeahead prefixes and cycles repeated letters', () => {
    const list = [
      { label: 'Claude Opus' },
      { label: 'Claude Sonnet' },
      { label: 'Codex' },
      { label: 'GPT-5' },
    ];
    expect(matchTypeahead(list, 'co', 0)).toBe(2);
    expect(matchTypeahead(list, 'c', 0)).toBe(0);
    expect(matchTypeahead(list, 'cc', 0)).toBe(1);
    expect(matchTypeahead(list, 'g', 2)).toBe(3);
    expect(matchTypeahead(list, 'z', 0)).toBe(-1);
  });
});

describe('placeMenu', () => {
  const vp = { width: 1000, height: 600 };

  it('places below by default when space allows', () => {
    const p = placeMenu({ left: 100, right: 268, top: 120, bottom: 148, width: 168 }, { width: 168, height: 90 }, vp);
    expect(p).toEqual({ left: 100, top: 152, minWidth: 168, maxHeight: 280, side: 'bottom' });
  });

  it('flips above when clipped at the bottom edge', () => {
    const p = placeMenu({ left: 100, right: 268, top: 530, bottom: 558, width: 168 }, { width: 168, height: 180 }, vp);
    expect(p.side).toBe('top');
    expect(p.top).toBe(530 - 180 - 4);
    expect(p.maxHeight).toBe(280);
  });

  it('clamps horizontally near the right edge', () => {
    const p = placeMenu({ left: 900, right: 980, top: 60, bottom: 86, width: 80 }, { width: 200, height: 100 }, vp);
    expect(p.left).toBe(1000 - 200 - 8);
    expect(p.side).toBe('bottom');
  });

  it('respects a compact minimum width for narrow hour pickers', () => {
    const p = placeMenu({ left: 300, right: 372, top: 200, bottom: 226, width: 72 }, { width: 84, height: 240 }, vp, 84);
    expect(p.minWidth).toBe(84);
  });
});
