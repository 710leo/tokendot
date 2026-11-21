import { describe, expect, it } from 'vitest';
import { outputRatios } from './output';

describe('outputRatios', () => {
  it('divides the cost by commits and by thousands of lines added plus removed', () => {
    const r = outputRatios(1200, { lines_added: 45_000, lines_removed: 15_000, commits: 300 });
    expect(r.perCommit).toBe(4);
    expect(r.perKLines).toBe(20);
  });

  it('gives null for a denominator of 0 or a cost not loaded yet', () => {
    expect(outputRatios(50, { lines_added: 0, lines_removed: 0, commits: 0 })).toEqual({ perCommit: null, perKLines: null });
    expect(outputRatios(50, { lines_added: 10, lines_removed: 0, commits: 0 })).toEqual({ perCommit: null, perKLines: 5000 });
    expect(outputRatios(undefined, { lines_added: 10, lines_removed: 5, commits: 2 })).toEqual({ perCommit: null, perKLines: null });
  });
});
