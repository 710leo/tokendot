// What the evals page works out from the API's answers.
import type { EvalCell, EvalContestant, EvalPair, EvalResultRow, EvalRun, EvalTask } from './api-types';

/** The name the API uses for an agent's command line. */
export const cliOf = (agent: string): string => (agent === 'codex' ? 'codex' : 'claude');

/** "claude-opus-5-5 · high". */
export const contestantName = (c: { model: string; effort: string }): string => (c.effort ? `${c.model} · ${c.effort}` : c.model);

export interface DiffLine {
  kind: 'add' | 'del' | 'same' | 'hunk';
  text: string;
}

export interface DiffFile {
  path: string;
  /** "new" and "gone" for a file that the change adds or removes. */
  change: '' | 'new' | 'gone';
  binary: boolean;
  added: number;
  removed: number;
  lines: DiffLine[];
}

/** Splits git's unified diff into files. */
export function parseDiff(diff: string): DiffFile[] {
  const files: DiffFile[] = [];
  let f: DiffFile | null = null;
  // Inside a hunk a line may well start with "--- " or "+++ ": the header's
  // counts say where the hunk ends.
  let oldLeft = 0;
  let newLeft = 0;
  for (const line of diff.split('\n')) {
    if (oldLeft <= 0 && newLeft <= 0) {
      if (line.startsWith('diff --git ')) {
        // Renames are never written, so both names are the same.
        const names = line.slice('diff --git '.length);
        f = { path: unquote(names.slice((names.length + 1) / 2)), change: '', binary: false, added: 0, removed: 0, lines: [] };
        files.push(f);
        continue;
      }
      if (!f) continue;
      const hunk = /^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@/.exec(line);
      if (hunk) {
        oldLeft = Number(hunk[1] ?? 1);
        newLeft = Number(hunk[2] ?? 1);
        f.lines.push({ kind: 'hunk', text: line });
      } else if (line.startsWith('new file')) f.change = 'new';
      else if (line.startsWith('deleted file')) f.change = 'gone';
      else if (line.startsWith('GIT binary patch') || line.startsWith('Binary files')) f.binary = true;
      continue;
    }
    if (!f) continue;
    const c = line[0];
    if (c === '+') {
      newLeft--;
      f.added++;
      f.lines.push({ kind: 'add', text: line.slice(1) });
    } else if (c === '-') {
      oldLeft--;
      f.removed++;
      f.lines.push({ kind: 'del', text: line.slice(1) });
    } else if (c !== '\\') {
      oldLeft--;
      newLeft--;
      f.lines.push({ kind: 'same', text: line.slice(1) });
    }
  }
  return files;
}

/** The path in the second half of a "diff --git" line, without its b/ and git's quotes. */
function unquote(name: string): string {
  const s = name.startsWith('"') && name.endsWith('"') ? name.slice(1, -1).replace(/\\(["\\])/g, '$1') : name;
  return s.startsWith('b/') ? s.slice(2) : s;
}

export type RowFilter = 'all' | 'worse' | 'dispute' | 'failed' | 'flagged';
export const ROW_FILTERS: readonly RowFilter[] = ['all', 'worse', 'dispute', 'failed', 'flagged'];

/** The tests, the user and the judging model do not all say the same about a comparison. */
export function disputed(row: EvalResultRow, p: EvalPair): boolean {
  const base = row.cells.find(c => c.contestant === 0)?.tests;
  const cand = row.cells.find(c => c.contestant === p.candidate)?.tests;
  const tests = base === 'pass' && cand === 'fail' ? 'baseline' : base === 'fail' && cand === 'pass' ? 'candidate' : '';
  // "None of them" is no opinion on who is better.
  const said = [tests, p.human === 'none' ? '' : p.human, p.judge].filter(Boolean);
  return new Set(said).size > 1;
}

export function matches(row: EvalResultRow, filter: RowFilter): boolean {
  switch (filter) {
    case 'all':
      return true;
    case 'worse':
      return row.pairs.some(p => p.overall === 'baseline');
    case 'dispute':
      return row.pairs.some(p => disputed(row, p));
    case 'failed':
      return row.cells.some(c => c.state === 'failed');
    case 'flagged':
      return !!row.flag;
  }
}

/** A run that ended with cells that failed or never started can be continued. */
export function canContinue(run: EvalRun): boolean {
  return run.state !== 'running' && (run.done < run.cells || run.failed > 0);
}

/** The cap proposed for continuing a run: what it cost so far and as much again for what is left, with a margin. */
export function continueCap(run: EvalRun): number {
  const good = run.done - run.failed;
  const each = good > 0 ? run.cost_usd / good : run.max_cost_usd / Math.max(1, run.cells);
  return Math.max(Math.ceil(run.max_cost_usd), Math.ceil(run.cost_usd + 1.5 * each * (run.cells - good)), Math.floor(run.cost_usd) + 1);
}

/** The next task that waits for a review after the given one, starting over at the end; "" when none is left. */
export function nextPending(tasks: EvalTask[], after: string, skipped: ReadonlySet<string> = new Set()): string {
  const at = tasks.findIndex(t => t.id === after);
  const order = [...tasks.slice(at + 1), ...tasks.slice(0, at + 1)];
  return order.find(t => t.review === 'pending' && t.id !== after && !skipped.has(t.id))?.id ?? '';
}

export const cellOf = (row: EvalResultRow, contestant: number): EvalCell | undefined => row.cells.find(c => c.contestant === contestant);

/** The same command line, model and effort. */
export const sameContestant = (a: EvalContestant, b: EvalContestant): boolean => a.agent === b.agent && a.model === b.model && a.effort === b.effort;
