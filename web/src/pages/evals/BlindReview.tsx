import { useEffect, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { goUp, type Update } from '../../app/route';
import { ErrorBlock } from '../../components/Block';
import { LinesSkeleton } from '../../components/Skeleton';
import { ApiFailure, apiGet, apiPost } from '../../lib/api';
import type { EvalBlind, EvalChoice, EvalReveal, EvalRun } from '../../lib/api-types';
import { contestantName } from '../../lib/evals';
import { Diff } from './Diff';
import { Back, failureText, Failure } from './parts';

const CHOICES: readonly EvalChoice[] = ['a', 'b', 'tie', 'none'];

/**
 * The user compares two answers without knowing whose they are, the ones the
 * judging model could not decide first. A vote is final, and only then the
 * page says who was who.
 */
export function BlindReview({ run, update, onVoted }: { run: EvalRun; update: Update; onVoted: () => void }) {
  const { t } = useI18n();
  const [skip, setSkip] = useState<string[]>([]);
  const [round, setRound] = useState(0);
  // undefined while loading, null when nothing is left.
  const [item, setItem] = useState<EvalBlind | null | undefined>(undefined);
  const [failed, setFailed] = useState<ApiFailure | null>(null);
  const [voted, setVoted] = useState<{ choice: EvalChoice; who: EvalReveal } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const path = '/evals/runs/' + encodeURIComponent(run.id);
  const leave = () => goUp(update, { act: '' });

  useEffect(() => {
    const ac = new AbortController();
    const query = skip.map(s => 'skip=' + encodeURIComponent(s)).join('&');
    setItem(undefined);
    setFailed(null);
    setVoted(null);
    setError('');
    window.scrollTo(0, 0);
    apiGet<EvalBlind>(path + '/blind' + (query ? '?' + query : ''), undefined, ac.signal).then(setItem, (e: unknown) => {
      if (ac.signal.aborted) return;
      if (e instanceof ApiFailure && e.code === 'not_found') setItem(null);
      else setFailed(e instanceof ApiFailure ? e : new ApiFailure(0, 'unknown', String(e)));
    });
    return () => ac.abort();
  }, [path, skip, round]);

  const vote = (choice: EvalChoice) => {
    if (!item || voted || busy) return;
    setBusy(true);
    setError('');
    apiPost<EvalReveal>(path + '/votes', { task_id: item.task_id, candidate: item.candidate, choice }).then(
      who => {
        setBusy(false);
        setVoted({ choice, who });
        onVoted();
      },
      (e: unknown) => {
        setBusy(false);
        setError(failureText(e, t));
      },
    );
  };
  const pass = () => item && !voted && setSkip(s => [...s, item.task_id + ':' + item.candidate]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented) return;
      if (e.key === 'Escape') return leave();
      const el = e.target as HTMLElement | null;
      if (voted) {
        if (e.key === 'Enter' && !el?.closest('button, summary')) setRound(n => n + 1);
        return;
      }
      const i = ['1', '2', '3', '4'].indexOf(e.key);
      if (i >= 0) vote(CHOICES[i]!);
      else if (e.key === 's' || e.key === 'S') pass();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  });

  const name = (i: number) => contestantName(run.contestants[i]!);
  return (
    <div className="eval-task" data-testid="evals-blind-page">
      <Back label={t('evals.tab.report')} onClick={leave} />
      {failed ? (
        <ErrorBlock what={t('block.evalTask')} error={failed} onRetry={() => setRound(n => n + 1)} />
      ) : item === undefined ? (
        <LinesSkeleton lines={8} />
      ) : item === null ? (
        <div className="empty">
          <p>{t(skip.length ? 'evals.blind.skipped' : 'evals.blind.done', { n: skip.length })}</p>
          <p className="empty-action"><button type="button" className="btn" onClick={leave}>{t('evals.blind.back')}</button></p>
        </div>
      ) : (
        <>
          <div className="session-head">
            <h1 tabIndex={-1}>{t('evals.blind.title', { n: item.position, total: item.total })}</h1>
            <p className="session-meta"><span className="tag">{t('evals.tier.' + item.tier)}</span><span>{item.title}</span></p>
          </div>
          <details className="eval-more" open>
            <summary>{t('evals.task.instruction')}</summary>
            <pre className="io-text prose">{item.instruction}</pre>
          </details>
          <div className="eval-two">
            {(['a', 'b'] as const).map(side => (
              <section key={side}>
                <h2>{side.toUpperCase()}{voted && <span className="muted"> · {name(voted.who[side])}</span>}</h2>
                <Diff diff={item[side].diff} truncated={item[side].truncated} />
              </section>
            ))}
          </div>
          <div className="eval-bar">
            {voted ? (
              <>
                <span role="status" data-testid="evals-reveal">
                  {t('evals.blind.reveal', { choice: t('evals.choice.' + voted.choice), a: name(voted.who.a), b: name(voted.who.b) })}
                </span>
                <button type="button" className="btn primary" onClick={() => setRound(n => n + 1)} data-testid="evals-next">{t('evals.blind.next')} <kbd>↵</kbd></button>
              </>
            ) : (
              <>
                {CHOICES.map((c, i) => (
                  <button key={c} type="button" className="btn" disabled={busy} onClick={() => vote(c)} data-choice={c}>{t('evals.choice.' + c)} <kbd>{i + 1}</kbd></button>
                ))}
                <button type="button" className="btn plain" disabled={busy} onClick={pass}>{t('evals.review.skip')} <kbd>S</kbd></button>
                <span className="muted">{t('evals.blind.final')}</span>
              </>
            )}
            <Failure>{error}</Failure>
          </div>
        </>
      )}
    </div>
  );
}
