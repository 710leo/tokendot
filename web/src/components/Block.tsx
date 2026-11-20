import type { ReactNode } from 'react';
import { useI18n } from '../app/i18n';
import type { Resource } from '../app/useResource';
import type { ApiFailure } from '../lib/api';

/**
 * The loading, error and refetch states of one data block (ui-design.md §2.5).
 * A failure replaces only this block; the rest of the page keeps working.
 */
export function Block<T>({ res, what, skeleton, minHeight, children }: {
  res: Resource<T>;
  /** What the block shows, for the error message: "the chart", "the table". */
  what: string;
  skeleton: ReactNode;
  /** Space kept while the first load is still under the skeleton delay. */
  minHeight?: number;
  children: (data: T) => ReactNode;
}) {
  if (res.error) return <ErrorBlock what={what} error={res.error} onRetry={res.retry} />;
  if (res.data === undefined) return res.skeleton ? <>{skeleton}</> : <div style={{ minHeight }} aria-busy="true" />;
  return (
    <div className={res.stale ? 'stale' : undefined} aria-busy={res.stale || undefined}>
      {children(res.data)}
    </div>
  );
}

export function ErrorBlock({ what, error, onRetry }: { what: string; error: ApiFailure; onRetry: () => void }) {
  const { t } = useI18n();
  const reason = error.code === 'network' ? t('error.network') : error.message;
  return (
    <div className="error-block" role="alert">
      <p>
        <b>{t('error.failed', { what })}</b>
        {reason ? <span className="error-reason">{t('error.reason', { reason })}</span> : null}
      </p>
      <button type="button" className="btn" onClick={onRetry}>
        {t('action.retry')}
      </button>
    </div>
  );
}
