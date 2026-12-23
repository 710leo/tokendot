import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { Dialog } from '../../components/Dialog';
import { apiPost } from '../../lib/api';
import type { EvalStatus } from '../../lib/api-types';
import { cliOf } from '../../lib/evals';
import { vendorOf } from '../../lib/report';
import { failureText, Failure } from './parts';

/** What re-running tasks means, and which command lines may do it. Nothing runs before the user agrees here. */
export function ConsentDialog({ status, onClose, onDone }: { status: EvalStatus; onClose: () => void; onDone: (s: EvalStatus) => void }) {
  const { t } = useI18n();
  const found = status.clis.filter(c => c.found).map(c => cliOf(c.agent));
  const [picked, setPicked] = useState<string[]>(() => (status.enabled ? [...new Set([...status.recipients.filter(r => found.includes(r)), ...status.missing])] : found));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const agree = () => {
    setBusy(true);
    setError('');
    apiPost<EvalStatus>('/evals/consent', { recipients: picked }).then(onDone, (e: unknown) => {
      setBusy(false);
      setError(failureText(e, t));
    });
  };
  return (
    <Dialog
      title={t('evals.consent.title')}
      onClose={onClose}
      testId="evals-consent"
      actions={
        <>
          <button type="button" className="btn" onClick={onClose}>{t('action.cancel')}</button>
          <button type="button" className="btn primary" disabled={busy || picked.length === 0} onClick={agree} data-testid="evals-agree">{t('evals.consent.agree')}</button>
        </>
      }
    >
      <dl className="consent-list">
        <dt>{t('evals.consent.sentTitle')}</dt>
        <dd>{t('evals.consent.sent')}</dd>
        <dt>{t('evals.consent.costTitle')}</dt>
        <dd>{t('evals.consent.cost')}</dd>
        <dt>{t('evals.consent.localTitle')}</dt>
        <dd>{t('evals.consent.local')}</dd>
        <dt>{t('evals.consent.storedTitle')}</dt>
        <dd>{t('evals.consent.stored')}</dd>
      </dl>
      {found.length === 0 ? (
        <p>{t('evals.consent.noCli')}</p>
      ) : (
        <fieldset className="consent-clis">
          <legend>{t('evals.consent.which')}</legend>
          {found.map(cli => (
            <label key={cli}>
              <input type="checkbox" checked={picked.includes(cli)} onChange={e => setPicked(p => (e.target.checked ? [...p, cli] : p.filter(x => x !== cli)))} />
              {t('settings.insight.recipient', { vendor: vendorOf(cli), cli })}
            </label>
          ))}
        </fieldset>
      )}
      <Failure>{error}</Failure>
    </Dialog>
  );
}
