import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { goUp, type Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { LinesSkeleton } from '../../components/Skeleton';
import { apiGet, apiPost } from '../../lib/api';
import type { EvalCheck, EvalSet, EvalTaskText } from '../../lib/api-types';
import { nextPending } from '../../lib/evals';
import { fmtDay } from '../../lib/format';
import type { HashState } from '../../lib/hash';
import { Diff } from './Diff';
import { Back, failureText, Failure } from './parts';

/** Tasks left for later in this review; forgotten when the page is left. */
const skipped = new Set<string>();

/**
 * One task of a set as the reviewer sees it: what the user wrote back then
 * next to what the agent made of it, how the result is checked, and whether
 * the checks work. In a review the next task follows each decision.
 */
export function TaskReview({ set, state, update, onSet }: { set: EvalSet; state: HashState; update: Update; onSet: (s: EvalSet) => void }) {
  const { t, lang } = useI18n();
  const task = set.tasks.find(x => x.id === state.task);
  const path = '/evals/sets/' + encodeURIComponent(set.id) + '/tasks/' + encodeURIComponent(state.task);
  const res = useResource<EvalTaskText>(task ? 'evals-task:' + task.id + ':' + task.checked + task.valid : null, s => apiGet(path, undefined, s));
  const [rejecting, setRejecting] = useState(false);
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const field = useRef<HTMLTextAreaElement>(null);
  const reviewing = state.act === 'review';
  const back = () => goUp(update, { task: '', act: '' });
  useEffect(() => {
    if (rejecting) field.current?.focus();
  }, [rejecting]);

  const goOn = (tasks: EvalSet['tasks']) => {
    const next = nextPending(tasks, state.task, skipped);
    if (reviewing && next) update({ task: next, act: 'review' });
    else {
      skipped.clear();
      if (reviewing) update({ task: '', act: '' });
    }
  };
  const decide = (review: 'approved' | 'rejected' | 'pending') => {
    if (busy || (review === 'approved' && !task?.valid)) return;
    if (review === 'rejected' && !reason.trim()) return setError(t('evals.review.needReason'));
    setBusy(true);
    setError('');
    apiPost<EvalSet>(path + '/review', { review, reason }).then(
      s => {
        setBusy(false);
        setRejecting(false);
        onSet(s);
        if (review !== 'pending') goOn(s.tasks);
      },
      (e: unknown) => {
        setBusy(false);
        setError(failureText(e, t));
      },
    );
  };
  const skip = () => {
    skipped.add(state.task);
    goOn(set.tasks);
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      // The session page opened from here has keys of its own.
      if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented || state.session) return;
      if (e.key === 'Escape') return rejecting ? setRejecting(false) : back();
      // Enter on a button or a file's header does what that element does.
      if (el?.closest('input, textarea, select, button, summary, a')) return;
      if (e.key === 'Enter') decide('approved');
      else if (e.key === 'n' || e.key === 'N') {
        e.preventDefault(); // or the letter lands in the field that opens
        setRejecting(true);
      } else if (reviewing && (e.key === 's' || e.key === 'S')) skip();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  });

  if (!task) return <><Back label={set.name} onClick={back} /><p className="muted section-empty">{t('evals.task.gone')}</p></>;
  const at = set.tasks.filter(x => x.review !== 'pending').length;
  return (
    <div className="eval-task" data-testid="evals-task">
      <Back label={reviewing ? t('evals.review.progress', { name: set.name, n: at, total: set.tasks.length }) : set.name} onClick={back} />
      <div className="session-head">
        <h1 tabIndex={-1}>{task.title}</h1>
        <p className="session-meta">
          <span className="tag">{t('evals.tier.' + task.tier)}</span>
          <span className="tag">{task.project}</span>
          <span>{t('evals.task.from', { agent: t('agent.' + task.agent), day: fmtDay(task.started_at, lang) })}</span>
          <span>{t(task.start.exact ? 'evals.task.startExact' : 'evals.task.startGuess', { commit: task.start.commit.slice(0, 7) })}</span>
          <button type="button" className="link-btn" onClick={() => update({ session: task.session_id }, { push: true })}>{t('evals.task.session')}</button>
        </p>
      </div>
      <Block res={res} what={t('block.evalTask')} skeleton={<LinesSkeleton lines={8} />} minHeight={300}>
        {d => (
          <>
            <div className="eval-two">
              <section>
                <h2>{t('evals.task.prompts')}</h2>
                {d.prompts.length ? (
                  <ol className="eval-prompts">{d.prompts.map((p, i) => <li key={i}>{p}</li>)}</ol>
                ) : (
                  <p className="muted">{t('evals.task.promptsGone')}</p>
                )}
              </section>
              <section>
                <h2>{t('evals.task.instruction')}</h2>
                {d.instruction ? <pre className="io-text prose">{d.instruction}</pre> : <p className="muted">{t('evals.task.noInstruction')}</p>}
              </section>
            </div>
            <section className="session-section">
              <h2>{t('evals.task.checks')}</h2>
              {d.checked ? <Checks checks={d.checks} /> : <p className="muted section-empty">{t('evals.checks.noneYet')}</p>}
              {d.failure_modes.length > 0 && (
                <>
                  <h3>{t('evals.task.failureModes')}</h3>
                  <ul className="eval-list">{d.failure_modes.map((m, i) => <li key={i}>{m}</li>)}</ul>
                </>
              )}
              {(d.test_script || d.prepare) && (
                <details className="eval-more">
                  <summary>{t('evals.task.commands')}</summary>
                  {d.prepare && <><h3>{t('evals.task.prepare')}</h3><pre className="io-text">{d.prepare}</pre></>}
                  {d.test_script && <><h3>{t('evals.task.tests', { n: d.test_files.length })}</h3><pre className="io-text">{d.test_script}</pre></>}
                </details>
              )}
              <details className="eval-more">
                <summary>{t('evals.task.reference')}</summary>
                <Diff diff={d.reference} truncated={d.truncated} />
              </details>
            </section>
          </>
        )}
      </Block>
      {task.review === 'rejected' && <p className="notice"><i className="dot" aria-hidden="true" />{t('evals.review.was', { reason: task.reason })}</p>}
      {task.review === 'pending' && task.reason && <p className="notice"><i className="dot" aria-hidden="true" />{t('evals.review.before', { reason: task.reason })}</p>}
      <div className="eval-bar">
        {rejecting ? (
          <>
            <textarea ref={field} rows={2} value={reason} placeholder={t('evals.review.reason')} aria-label={t('evals.review.reason')} onChange={e => setReason(e.target.value)}
              onKeyDown={e => {
                if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  decide('rejected');
                }
              }} data-testid="evals-reason" />
            <button type="button" className="btn primary" disabled={busy} onClick={() => decide('rejected')} data-testid="evals-reject-send">{t('evals.review.send')}</button>
            <button type="button" className="btn" onClick={() => setRejecting(false)}>{t('action.cancel')}</button>
          </>
        ) : (
          <>
            {task.review !== 'approved' && (
              <button type="button" className="btn primary" disabled={busy || !task.valid} onClick={() => decide('approved')} data-testid="evals-approve">
                {t('evals.review.approve')} <kbd>↵</kbd>
              </button>
            )}
            <button type="button" className="btn" disabled={busy} onClick={() => setRejecting(true)} data-testid="evals-reject">{t('evals.review.reject')} <kbd>N</kbd></button>
            {reviewing && <button type="button" className="btn" disabled={busy} onClick={skip}>{t('evals.review.skip')} <kbd>S</kbd></button>}
            {!task.valid && <span className="muted">{t('evals.review.invalid')}</span>}
          </>
        )}
        <Failure>{error}</Failure>
      </div>
    </div>
  );
}

function Checks({ checks }: { checks: EvalCheck[] }) {
  const { t } = useI18n();
  return (
    <ul className="eval-checks">
      {checks.map(c => (
        <li key={c.code} className={c.ok ? undefined : c.warn ? 'warn' : 'bad'}>
          <span aria-hidden="true">{c.ok ? '✓' : c.warn ? '–' : '✕'}</span>
          <span>
            {t(`evals.check.${c.code}.${c.ok ? 'ok' : 'bad'}`)}
            {!c.ok && c.detail && <pre className="io-text">{c.detail}</pre>}
          </span>
        </li>
      ))}
    </ul>
  );
}
