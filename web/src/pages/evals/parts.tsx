import { useLayoutEffect, useRef, type ReactNode } from 'react';
import { Dot } from '../../components/controls';
import { ApiFailure } from '../../lib/api';
import type { EvalCandidateList, EvalContestant, EvalTier, EvalWhy } from '../../lib/api-types';
import { EVAL_TIERS, EVAL_WHYS } from '../../lib/api-types';
import { slotColor, slotsFor } from '../../lib/colors';
import { contestantName } from '../../lib/evals';
import type { Translate } from '../../lib/format';

/** The model of a contestant with its color, the same one it has on the statistics page. */
export function Contestant({ c, all }: { c: EvalContestant; all: EvalContestant[] }) {
  const slot = slotsFor('model', all.map(x => x.model)).get(c.model);
  return (
    <span className="ident">
      <Dot color={slotColor(slot)} />
      {contestantName(c)}
    </span>
  );
}

export function Back({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button type="button" className="back-link" onClick={onClick} data-testid="evals-back">
      <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
        <path d="M6.5 2 3.5 5 6.5 8" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
      {label}
    </button>
  );
}

/** "Hard 5 · Medium 5 · Easy 5", without the tiers that have none. */
export function tierCounts(n: Partial<Record<EvalTier, number>>, t: Translate): string {
  return EVAL_TIERS.filter(x => n[x]).map(x => `${t('evals.tier.' + x)} ${n[x]}`).join(' · ');
}

/** Why the other sessions cannot become tasks, the most common reason first. */
export function excludedText(list: EvalCandidateList, t: Translate): string {
  return EVAL_WHYS.filter((w): w is EvalWhy => !!list.excluded[w])
    .sort((a, b) => list.excluded[b]! - list.excluded[a]!)
    .map(w => t('evals.excluded', { why: t('evals.why.' + w), n: list.excluded[w]! }))
    .join(t('evals.listSep'));
}

/** A known refusal in the interface's language, anything else as the server said it. */
export function failureText(e: unknown, t: Translate): string {
  if (!(e instanceof ApiFailure)) return String(e);
  if (e.code === 'network') return t('error.network');
  if (['busy', 'not_enabled', 'validation_failed', 'foreign_file'].includes(e.code)) return t('evals.refused.' + e.code);
  return e.message.replace(/^evals: (bad request: )?/, '');
}

export function Failure({ children }: { children: ReactNode }) {
  return children ? <p className="save-error bad-text" role="alert">{children}</p> : null;
}

/** Makes a table row open something by click, Enter and Space. */
export function opens(open: () => void) {
  return {
    className: 'clickable',
    tabIndex: 0,
    onClick: open,
    onKeyDown: (e: React.KeyboardEvent) => {
      if (e.target === e.currentTarget && (e.key === 'Enter' || e.key === ' ')) {
        e.preventDefault();
        open();
      }
    },
  };
}

/**
 * A page that stays mounted but hidden while one of its tasks is open, so
 * that going back finds it as it was: its filter, its scroll position and the
 * row to give focus back to.
 */
export function Under({ task, children }: { task: string; children: ReactNode }) {
  const last = useRef('');
  const scroll = useRef(0);
  useLayoutEffect(() => {
    if (task) {
      if (!last.current) scroll.current = window.scrollY;
      window.scrollTo(0, 0);
    } else if (last.current) {
      window.scrollTo(0, scroll.current);
      document.querySelector<HTMLElement>(`tr[data-task="${CSS.escape(last.current)}"]`)?.focus({ preventScroll: true });
    }
    last.current = task;
  }, [task]);
  return <div hidden={!!task}>{children}</div>;
}
