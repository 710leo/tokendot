import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Select } from '../../components/controls';
import { apiGet, apiPost, apiSend } from '../../lib/api';
import type { EvalStatus } from '../../lib/api-types';
import { cliOf } from '../../lib/evals';
import { fmtInt } from '../../lib/format';
import { CLISetup } from '../evals/CLISetup';
import { ConsentDialog } from '../evals/ConsentDialog';
import { failureText, Failure } from '../evals/parts';
import { SaveStatus, useSave } from './Saving';
import type { Settings } from './SettingsPage';

/** The tokendot command and the Skill for coding agents. */
export function CLISection() {
  const { t } = useI18n();
  return (
    <section className="settings-section" data-section="cli">
      <h2>{t('settings.cli.title')}</h2>
      <CLISetup />
    </section>
  );
}

/** Which command lines may run tasks again, who judges, and what is stored. */
export function EvalsSection({ s, save }: { s: Settings; save: (p: Settings) => Promise<Settings> }) {
  const { t } = useI18n();
  const status = useResource<EvalStatus>('evals-status', sig => apiGet('/evals/status', undefined, sig), { live: false });
  const [judge, setJudge] = useState(s.evals_judge ?? '');
  const [consent, setConsent] = useState(false);
  const [ask, setAsk] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const saver = useSave();
  const d = status.data;
  const models = (d?.clis ?? []).filter(c => c.found && d!.recipients.includes(cliOf(c.agent))).flatMap(c => c.models.map(m => `${cliOf(c.agent)}:${m}`));
  // A model saved earlier stays selectable even when it is no longer among the choices.
  if (judge && judge !== 'off' && !models.includes(judge)) models.push(judge);
  const change = (work: Promise<EvalStatus>) => {
    setBusy(true);
    setError('');
    work.then(
      next => {
        status.set(next);
        setBusy(false);
        setAsk(false);
      },
      (e: unknown) => {
        setBusy(false);
        setError(failureText(e, t));
      },
    );
  };
  return (
    <section className="settings-section" data-section="evals">
      <h2>{t('nav.evals')}</h2>
      <p className="sub">{t('settings.evals.what')}</p>
      <div className="form-grid">
        <span className="label">{t('settings.evals.allowed')}</span>
        <div>
          <span data-testid="evals-allowed">{d ? (d.enabled ? d.recipients.join(', ') : t('settings.evals.nobody')) : ''}</span>
          <div className="section-actions">
            <button type="button" className="btn" disabled={!d || busy} onClick={() => setConsent(true)}>{t(d?.enabled ? 'settings.evals.change' : 'evals.turnOn')}</button>
            {d?.enabled && <button type="button" className="btn plain" disabled={busy || !!d.run} onClick={() => change(apiPost<EvalStatus>('/evals/consent', { recipients: [] }))} data-testid="evals-turn-off">{t('settings.evals.turnOff')}</button>}
          </div>
        </div>
        <label htmlFor="set-evals-judge">{t('evals.judge')}</label>
        <div>
          <Select
            id="set-evals-judge"
            testId="evals-judge"
            value={judge}
            onChange={v => {
              setJudge(v);
              void saver.run(() => save({ evals_judge: v }));
            }}
            options={[{ value: '', label: t('settings.evals.judgeAuto') }, ...models.map(m => ({ value: m, label: m })), { value: 'off', label: t('settings.evals.judgeOff') }]}
          />{' '}
          <SaveStatus state={saver.state} />
          <p className="help">{t('settings.evals.judgeHelp')}</p>
        </div>
        {d && d.sets + d.runs > 0 && (
          <>
            <span className="label">{t('settings.evals.stored')}</span>
            <div data-testid="evals-stored">
              <span>{t('settings.evals.storedCounts', { sets: fmtInt(d.sets), runs: fmtInt(d.runs), size: fmtSize(d.bytes) })}</span>
              <p className="help"><span className="mono">{d.dir}</span></p>
              <div className="section-actions">
                {ask ? (
                  <>
                    <span>{t('settings.evals.deleteAsk')}</span>
                    <button type="button" className="btn" disabled={busy} onClick={() => change(apiSend<EvalStatus>('DELETE', '/evals/data'))} data-testid="evals-delete-confirm">{t('settings.insight.deleteYes')}</button>
                    <button type="button" className="btn plain" onClick={() => setAsk(false)}>{t('action.cancel')}</button>
                  </>
                ) : (
                  <button type="button" className="btn" disabled={busy || !!d.run} onClick={() => setAsk(true)} data-testid="evals-delete">{t('settings.evals.delete')}</button>
                )}
              </div>
            </div>
          </>
        )}
      </div>
      <Failure>{error || status.error?.message}</Failure>
      {consent && d && <ConsentDialog status={d} onClose={() => setConsent(false)} onDone={next => { status.set(next); setConsent(false); }} />}
    </section>
  );
}

/** Sizes on disk; "–" while the size is still being measured. */
function fmtSize(bytes: number): string {
  if (bytes < 0) return '–';
  return bytes < 1e9 ? `${(bytes / 1e6).toFixed(bytes < 1e7 ? 1 : 0)} MB` : `${(bytes / 1e9).toFixed(1)} GB`;
}
