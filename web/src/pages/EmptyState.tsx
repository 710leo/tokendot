import type { ReactNode } from 'react';
import type { Status } from '../lib/api-types';
import type { Translate } from '../lib/format';

export function EmptyState({ children, action }: { children: ReactNode; action?: ReactNode }) {
  return (
    <div className="empty" data-testid="empty">
      <p>{children}</p>
      {action && <p className="empty-action">{action}</p>}
    </div>
  );
}

/**
 * Why a scope has no data. During the first scan "nothing here" is not yet
 * true, so it says how far the scan has got instead.
 */
export function scopeEmptyText(t: Translate, status: Status | null, filtered: boolean): string {
  const ingest = status?.ingest;
  if (ingest?.state === 'backfill') return t('empty.backfill', { done: ingest.files_done, total: ingest.files_total });
  return filtered ? t('empty.filtered') : t('empty.none');
}
