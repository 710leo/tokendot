import { useI18n } from '../../app/i18n';
import type { InsightRun, InsightStatus } from '../../lib/api-types';
import { estimateSentence, generateBlock, vendorOf } from '../../lib/report';

/**
 * The "generate report" control: why it is unavailable, what a run would
 * read, or how far the current run has got.
 */
export function Generate({ status, statusError, onRetryStatus, run, starting, error, onStart, onCancel, onSettings }: {
  status: InsightStatus | undefined;
  statusError: string | null;
  onRetryStatus: () => void;
  run: InsightRun | null;
  starting: boolean;
  error: string | null;
  onStart: () => void;
  onCancel: () => void;
  onSettings: () => void;
}) {
  const { t } = useI18n();
  if (!status) {
    if (!statusError) return null;
    return (
      <div className="gen">
        <span className="gen-note save-error" role="alert">
          {t('report.statusFailed', { reason: statusError })}
        </span>
        <button type="button" className="btn" onClick={onRetryStatus}>
          {t('action.retry')}
        </button>
      </div>
    );
  }
  if (run?.state === 'running') {
    const step = run.step === 'reviewing' ? t('report.step.reviewing', { done: run.done, total: run.total }) : t('report.step.' + (run.step || 'sampling'));
    return (
      <div className="gen" data-testid="run-progress">
        <span className="gen-note" role="status">
          {step}
        </span>
        <button type="button" className="btn" onClick={onCancel}>
          {t('action.cancel')}
        </button>
      </div>
    );
  }
  const block = generateBlock(status);
  const recipient = t('settings.insight.recipient', { vendor: vendorOf(status.consent.recipient), cli: status.consent.recipient });
  const toSettings = (
    <a
      href="#/settings"
      onClick={e => {
        e.preventDefault();
        onSettings();
      }}
    >
      {t('report.toSettings')}
    </a>
  );
  return (
    <div className="gen">
      <span className="gen-note" data-testid="gen-note">
        {/* Why the button is unavailable comes first; an old run's outcome only when nothing blocks. */}
        {block === 'off' ? (
          <>
            {t('report.block.off')} {toSettings}
          </>
        ) : block === 'no_cli' ? (
          t('report.block.no_cli')
        ) : block === 'consent' ? (
          <>
            {t('report.block.consent', { recipient })} {toSettings}
          </>
        ) : error ? (
          <span className="save-error" role="alert">
            {error}
          </span>
        ) : block === 'nothing' ? (
          estimateSentence(status.estimate, t)
        ) : (
          <>
            {estimateSentence(status.estimate, t)} {t('report.sendsTo', { recipient })}
          </>
        )}
      </span>
      <button type="button" className="btn primary" disabled={!!block || starting} onClick={onStart} data-testid="generate">
        {starting ? t('report.starting') : t('report.generate')}
      </button>
    </div>
  );
}
