import { describe, expect, it } from 'vitest';
import type { EvalResultRow, EvalRun, EvalTask } from './api-types';
import { canContinue, continueCap, matches, nextPending, parseDiff } from './evals';

describe('parseDiff', () => {
  it('splits files and counts lines, also when content looks like a header', () => {
    const files = parseDiff(
      [
        'diff --git a/src/a b.ts b/src/a b.ts',
        'index 1..2 100644',
        '--- a/src/a b.ts',
        '+++ b/src/a b.ts',
        '@@ -1,3 +1,3 @@ fn',
        ' same',
        '--- sql comment',
        '+++ counter',
        ' end',
        '\\ No newline at end of file',
        'diff --git a/new.txt b/new.txt',
        'new file mode 100644',
        '--- /dev/null',
        '+++ b/new.txt',
        '@@ -0,0 +1 @@',
        '+x',
        'diff --git a/logo.png b/logo.png',
        'deleted file mode 100644',
        'GIT binary patch',
        'delta 5',
        '',
      ].join('\n'),
    );
    expect(files.map(f => [f.path, f.change, f.binary, f.added, f.removed])).toEqual([
      ['src/a b.ts', '', false, 1, 1],
      ['new.txt', 'new', false, 1, 0],
      ['logo.png', 'gone', true, 0, 0],
    ]);
    expect(files[0]!.lines[2]).toEqual({ kind: 'del', text: '-- sql comment' });
  });

  it('reads a quoted path and an empty diff', () => {
    expect(parseDiff('diff --git "a/say \\"hi\\".md" "b/say \\"hi\\".md"\n')[0]!.path).toBe('say "hi".md');
    expect(parseDiff('')).toEqual([]);
  });
});

const row = (tests: [string, string], p: Partial<EvalResultRow['pairs'][number]>, extra: Partial<EvalResultRow> = {}) =>
  ({
    flag: '',
    cells: tests.map((t, i) => ({ contestant: i, state: 'done', tests: t })),
    pairs: [{ candidate: 1, judge: '', human: '', overall: '', by: '', ...p }],
    ...extra,
  }) as EvalResultRow;

describe('row filters', () => {
  it('finds comparisons that are disputed', () => {
    expect(matches(row(['pass', 'fail'], { judge: 'candidate' }), 'dispute')).toBe(true);
    expect(matches(row(['pass', 'pass'], { judge: 'candidate', human: 'baseline' }), 'dispute')).toBe(true);
    expect(matches(row(['fail', 'pass'], { judge: 'candidate' }), 'dispute')).toBe(false);
    expect(matches(row(['none', 'none'], { judge: 'candidate', human: 'none' }), 'dispute')).toBe(false);
  });

  it('finds lost, failed and flagged tasks', () => {
    expect(matches(row(['pass', 'fail'], { overall: 'baseline' }), 'worse')).toBe(true);
    expect(matches(row(['', ''], {}, { cells: [{ contestant: 0, state: 'failed' }] as EvalResultRow['cells'] }), 'failed')).toBe(true);
    expect(matches(row(['fail', 'fail'], {}, { flag: 'suspect' }), 'flagged')).toBe(true);
    expect(matches(row(['fail', 'fail'], {}), 'flagged')).toBe(false);
  });
});

describe('continuing a run', () => {
  const run = (o: Partial<EvalRun>) => ({ state: 'stopped', cells: 10, done: 5, failed: 1, cost_usd: 8, max_cost_usd: 8, ...o }) as EvalRun;
  it('is offered while something is left', () => {
    expect(canContinue(run({}))).toBe(true);
    expect(canContinue(run({ state: 'running' }))).toBe(false);
    expect(canContinue(run({ state: 'done', done: 10, failed: 0 }))).toBe(false);
    expect(canContinue(run({ state: 'done', done: 10, failed: 2 }))).toBe(true);
  });
  it('proposes a cap above what was spent', () => {
    expect(continueCap(run({}))).toBe(26); // 8 + 1.5 × $2 × 6
    expect(continueCap(run({ done: 0, failed: 0, cost_usd: 0, max_cost_usd: 5 }))).toBe(8);
    expect(continueCap(run({ done: 10, failed: 0, cost_usd: 8 }))).toBe(9);
  });
});

describe('nextPending', () => {
  const tasks = (['approved', 'pending', 'pending', 'rejected'] as const).map((review, i) => ({ id: 't' + i, review }) as EvalTask);
  it('goes on after the current task and starts over', () => {
    expect(nextPending(tasks, '')).toBe('t1');
    expect(nextPending(tasks, 't1')).toBe('t2');
    expect(nextPending(tasks, 't2')).toBe('t1');
    expect(nextPending(tasks, 't2', new Set(['t1']))).toBe('');
  });
});
