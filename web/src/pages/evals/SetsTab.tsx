import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { goUp, type Update } from '../../app/route';
import { useResource, type Resource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Hint } from '../../components/controls';
import { Dialog } from '../../components/Dialog';
import { TableSkeleton } from '../../components/Skeleton';
import { Snippet } from '../../components/Snippet';
import { apiGet, apiSend } from '../../lib/api';
import type { EvalCandidateList, EvalSet, EvalStatus, EvalTask } from '../../lib/api-types';
import { agentPrompt } from '../../lib/ask';
import { nextPending } from '../../lib/evals';
import { fmtDay, fmtSpan, fmtUSD } from '../../lib/format';
import type { HashState } from '../../lib/hash';
import { CLISetup } from './CLISetup';
import { excludedText, failureText, Failure, opens, Back, tierCounts, Under } from './parts';
import { RunDialog } from './RunDialog';
import { TaskReview } from './TaskReview';

const DAYS = 30;

export function SetsTab({ state, update, status, onConsent }: { state: HashState; update: Update; status: Resource<EvalStatus>; onConsent: () => void }) {
  const { t } = useI18n();
  // The agent writes the files of a set while the user looks at it. Its own
  // session makes new records meanwhile, and the sets are read again with them.
  const sets = useResource<EvalSet[]>('evals-sets', s => apiGet('/evals/sets', undefined, s), { serial: true });
  const put = (set: EvalSet) => sets.set((sets.data ?? []).map(x => (x.id === set.id ? set : x)));
  return (
    <Block res={sets} what={t('block.evalSets')} skeleton={<TableSkeleton rows={3} cols={6} />} minHeight={200}>
      {list => {
        const open = list.find(x => x.id === state.set);
        if (state.set && open)
          return (
            <>
              <Under task={state.task}>
                <SetView
                  set={open}
                  status={status.data}
                  update={update}
                  onConsent={onConsent}
                  onDeleted={() => {
                    update({ set: '' });
                    sets.set(list.filter(x => x.id !== open.id));
                    status.retry();
                  }}
                />
              </Under>
              {state.task && <TaskReview key={state.task} set={open} state={state} update={update} onSet={put} />}
            </>
          );
        return (
          <>
            {state.set && <p className="notice"><i className="dot" aria-hidden="true" />{t('evals.set.gone')}</p>}
            {status.data && !status.data.enabled && list.length > 0 && (
              <p className="notice" data-testid="evals-off">
                <i className="dot" aria-hidden="true" />
                {t('evals.off')}
                <button type="button" className="btn" onClick={onConsent}>{t('evals.turnOn')}</button>
              </p>
            )}
            {list.length > 0 && <SetTable list={list} update={update} />}
            <Guide first={list.length === 0} status={status.data} onConsent={onConsent} />
          </>
        );
      }}
    </Block>
  );
}

function SetTable({ list, update }: { list: EvalSet[]; update: Update }) {
  const { t, lang } = useI18n();
  return (
    <div className="table-wrap">
      <table data-testid="evals-sets">
        <thead>
          <tr>
            <th>{t('evals.col.set')}</th>
            <th className="text">{t('evals.col.tasks')}</th>
            <th>{t('evals.col.reviewed')}</th>
            <th>{t('evals.col.version')}</th>
            <th className="text">{t('evals.col.created')}</th>
          </tr>
        </thead>
        <tbody>
          {list.map(s => (
            <tr key={s.id} data-set={s.id} {...opens(() => update({ set: s.id }, { push: true }))}>
              <td className="name">
                <span className="truncate" title={s.description || undefined}>{s.name}</span>
              </td>
              <td className="text">{tierCounts(s.tiers, t) || '0'}</td>
              <td>{s.approved}/{s.tasks.length}</td>
              <td>v{s.version}</td>
              <td className="text">{s.created_by ? t('evals.createdBy', { who: s.created_by, day: fmtDay(s.created_at, lang) }) : fmtDay(s.created_at, lang)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** How a set comes about: the user tells their coding agent what to test. */
function Guide({ first, status, onConsent }: { first: boolean; status: EvalStatus | undefined; onConsent: () => void }) {
  const { t } = useI18n();
  const list = useResource<EvalCandidateList>('evals-candidates', s => apiGet('/evals/candidates', { days: DAYS }, s), { live: false });
  const usable = Object.values(list.data?.usable ?? {}).reduce((a, n) => a + n, 0);
  const excluded = Object.values(list.data?.excluded ?? {}).reduce((a, n) => a + n, 0);
  const prompts = (
    <CLISetup>
      {s => (
        <>
          <Snippet code={agentPrompt(t('evals.guide.prompt1'), s, t)} />
          <Snippet code={agentPrompt(t('evals.guide.prompt2'), s, t)} />
        </>
      )}
    </CLISetup>
  );
  return (
    <section className="eval-guide" data-testid="evals-guide">
      {first ? (
        <>
          <p className="lead">{t('evals.guide.what')}</p>
          <ol>
            <li>
              <b>{t('evals.guide.allow')}</b>
              {status?.enabled ? (
                <p className="help">{t('evals.guide.allowed')}</p>
              ) : (
                <p className="help">
                  {t('evals.guide.allowHelp')}{' '}
                  <button type="button" className="link-btn" onClick={onConsent} data-testid="evals-turn-on">{t('evals.turnOn')}</button>
                </p>
              )}
            </li>
            <li>
              <b>{t('evals.guide.ask')}</b>
              {prompts}
            </li>
            <li>
              <b>{t('evals.guide.review')}</b>
            </li>
          </ol>
        </>
      ) : (
        <>
          <h2 className="section-title">{t('evals.guide.more')}</h2>
          <p className="help">{t('evals.guide.ask')}</p>
          {prompts}
        </>
      )}
      {list.data && (
        <p className="foot-note" data-testid="evals-usable">
          {usable > 0 ? t('evals.guide.usable', { n: usable, tiers: tierCounts(list.data.usable, t) }) : t('evals.guide.none')}
          {excluded > 0 && (
            <>
              {' '}
              <Hint tip={excludedText(list.data, t)}>{t('evals.guide.excluded', { n: excluded })}</Hint>
            </>
          )}
        </p>
      )}
    </section>
  );
}

function SetView({ set, status, update, onConsent, onDeleted }: {
  set: EvalSet;
  status: EvalStatus | undefined;
  update: Update;
  onConsent: () => void;
  onDeleted: () => void;
}) {
  const { t, lang } = useI18n();
  const [dialog, setDialog] = useState<'' | 'run' | 'delete'>('');
  const pending = set.tasks.filter(x => x.review === 'pending').length;
  const first = nextPending(set.tasks, '');
  const busy = !!status?.run;
  const invalid = set.tasks.filter(x => x.review !== 'rejected' && !x.valid).length;
  const runnable = set.tasks.some(x => x.review !== 'rejected') && invalid === 0;
  return (
    <div data-testid="evals-set">
      <Back label={t('evals.tab.sets')} onClick={() => goUp(update, { set: '' })} />
      <div className="head">
        <div>
          <h1 tabIndex={-1}>{set.name}</h1>
          {set.description && <p className="sub">{set.description}</p>}
        </div>
        <div className="tools">
          {pending > 0 && (
            <button type="button" className="btn" onClick={() => update({ task: first, act: 'review' }, { push: true })} data-testid="evals-review">
              {t('evals.review.start', { n: pending })}
            </button>
          )}
          <button type="button" className="btn primary" disabled={!runnable || busy || !status} onClick={() => (status!.enabled ? setDialog('run') : onConsent())} data-testid="evals-run">
            {t('evals.run.start')}
          </button>
        </div>
      </div>
      <p className="session-meta">
        <span>{t('evals.set.reviewed', { n: set.approved, total: set.tasks.length })}</span>
        <span>v{set.version}</span>
        <span>{set.created_by ? t('evals.createdBy', { who: set.created_by, day: fmtDay(set.created_at, lang) }) : fmtDay(set.created_at, lang)}</span>
        {set.last_run && (
          <button type="button" className="link-btn" onClick={() => update({ tab: 'report', run: set.last_run }, { push: true })}>{t('evals.set.lastRun')}</button>
        )}
      </p>
      {invalid > 0 && (
        <p className="notice" data-testid="evals-invalid">
          <i className="dot" aria-hidden="true" />
          {t('evals.set.invalid', { n: invalid })}
        </p>
      )}
      <div className="table-wrap">
        <table data-testid="evals-tasks">
          <thead>
            <tr>
              <th>{t('evals.col.task')}</th>
              <th className="text">{t('evals.col.tier')}</th>
              <th className="text">{t('evals.col.checks')}</th>
              <th className="text">{t('evals.col.review')}</th>
              <th className="text">{t('evals.col.project')}</th>
              <th className="text">{t('evals.col.origModel')}</th>
              <th>{t('evals.col.origTime')}</th>
              <th>{t('evals.col.origCost')}</th>
            </tr>
          </thead>
          <tbody>
            {set.tasks.map(x => (
              <tr key={x.id} data-task={x.id} {...opens(() => update({ task: x.id }, { push: true }))}>
                <td className="name"><span className="truncate">{x.title}</span></td>
                <td className="text">{t('evals.tier.' + x.tier)}</td>
                <td className="text"><CheckState task={x} /></td>
                <td className="text"><ReviewState task={x} /></td>
                <td className="text">{x.project}</td>
                <td className="text">{x.model}</td>
                <td>{fmtSpan(x.original.active_ms, t)}</td>
                <td>{fmtUSD(x.original.cost_usd)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="foot-note">
        {t('evals.set.agentEdits')} <span className="mono">{set.dir}</span>
      </p>
      <p className="section-actions">
        <button type="button" className="btn plain" disabled={busy} onClick={() => setDialog('delete')} data-testid="evals-delete-set">{t('evals.set.delete')}</button>
      </p>
      {dialog === 'run' && status && (
        <RunDialog set={set} status={status} onClose={() => setDialog('')} onStarted={() => update({ tab: 'runs' }, { push: true })} />
      )}
      {dialog === 'delete' && <DeleteDialog set={set} onClose={() => setDialog('')} onDeleted={onDeleted} />}
    </div>
  );
}

function CheckState({ task }: { task: EvalTask }) {
  const { t } = useI18n();
  if (!task.checked) return <span className="muted">{t('evals.checks.none')}</span>;
  if (!task.valid) return <span className="flag"><i className="dot" aria-hidden="true" />{t('evals.checks.bad')}</span>;
  return <>{t(task.has_tests ? 'evals.checks.tests' : 'evals.checks.noTests')}</>;
}

function ReviewState({ task }: { task: EvalTask }) {
  const { t } = useI18n();
  const text = t('evals.review.state.' + task.review);
  if (task.review === 'rejected' && task.reason) return <Hint tip={task.reason} className="quiet" focusable={false}>{text}</Hint>;
  return <span className={task.review === 'approved' ? undefined : 'muted'}>{text}</span>;
}

function DeleteDialog({ set, onClose, onDeleted }: { set: EvalSet; onClose: () => void; onDeleted: () => void }) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const remove = () => {
    setBusy(true);
    apiSend('DELETE', '/evals/sets/' + encodeURIComponent(set.id)).then(onDeleted, (e: unknown) => {
      setBusy(false);
      setError(failureText(e, t));
    });
  };
  return (
    <Dialog
      title={t('evals.set.deleteTitle', { name: set.name })}
      onClose={onClose}
      actions={
        <>
          <button type="button" className="btn" onClick={onClose}>{t('action.cancel')}</button>
          <button type="button" className="btn primary" disabled={busy} onClick={remove} data-testid="evals-delete-confirm">{t('evals.set.delete')}</button>
        </>
      }
    >
      <p>{t('evals.set.deleteBody')}</p>
      <Failure>{error}</Failure>
    </Dialog>
  );
}

