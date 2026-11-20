import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { ApiFailure } from '../../lib/api';

export type SaveState = { kind: 'idle' } | { kind: 'saving' } | { kind: 'saved' } | { kind: 'failed'; message: string };

/** Tracks one section's save: busy while it runs, then saved or why it failed. */
export function useSave() {
  const { t } = useI18n();
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const run = async <T,>(work: () => Promise<T>): Promise<T | undefined> => {
    setState({ kind: 'saving' });
    try {
      const r = await work();
      setState({ kind: 'saved' });
      return r;
    } catch (e) {
      const message = e instanceof ApiFailure ? (e.code === 'network' ? t('error.network') : e.message) : String(e);
      setState({ kind: 'failed', message });
      return undefined;
    }
  };
  return { state, run, fail: (message: string) => setState({ kind: 'failed', message }), reset: () => setState({ kind: 'idle' }) };
}

export function SaveStatus({ state }: { state: SaveState }) {
  const { t } = useI18n();
  if (state.kind === 'saved') return <span className="save-ok" role="status">{t('settings.saved')}</span>;
  if (state.kind === 'failed')
    return (
      <span className="save-error" role="alert">
        {t('settings.failed', { reason: state.message })}
      </span>
    );
  return null;
}
