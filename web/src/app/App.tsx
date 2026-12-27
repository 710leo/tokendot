import { useEffect, useState } from 'react';
import { apiGet, onUnauthorized } from '../lib/api';
import { PopoverPage } from '../pages/popover/PopoverPage';
import { useI18n } from './i18n';
import { LiveProvider } from './live';
import { useHashState } from './route';
import { Shell } from './Shell';
import { UpdateProvider } from './update';

export function App() {
  const [state, update] = useHashState();
  const [unauthorized, setUnauthorized] = useState(false);
  useEffect(() => onUnauthorized(() => setUnauthorized(true)), []);
  const hiddenLimits = useServerPrefs(state.page === 'popover');

  useEffect(() => {
    document.body.classList.toggle('popover-route', state.page === 'popover');
  }, [state.page]);

  if (unauthorized) return <Unauthorized />;
  return (
    <LiveProvider panel={state.page === 'popover'}>
      <UpdateProvider panel={state.page === 'popover'}>
        {state.page === 'popover' ? <PopoverPage hiddenLimits={hiddenLimits} /> : <Shell state={state} update={update} />}
      </UpdateProvider>
    </LiveProvider>
  );
}

/**
 * The main window saves language, theme and tray quota visibility together.
 * Reload on focus, when the panel opens, or when the shell broadcasts a save.
 * Wait for the first read before showing quotas or loading reset reminders.
 */
function useServerPrefs(panel: boolean) {
  const { applyServerPrefs } = useI18n();
  const [hiddenLimits, setHiddenLimits] = useState<string>();
  useEffect(() => {
    let ctrl: AbortController | null = null;
    let lastAt = 0;
    const sync = (force = false) => {
      const now = Date.now();
      if (!force && (ctrl || now - lastAt < 250)) return;
      ctrl?.abort();
      const next = new AbortController();
      ctrl = next;
      lastAt = now;
      apiGet<Record<string, string>>('/settings', undefined, next.signal)
        .then(
          s => {
            if (next.signal.aborted) return;
            applyServerPrefs(s);
            if (panel) setHiddenLimits(s.tray_hidden_limits ?? '');
          },
          () => {
            // A failed refresh keeps the last known choice.
            if (panel && !next.signal.aborted) setHiddenLimits(cur => cur ?? '');
          },
        )
        .finally(() => {
          if (ctrl === next) ctrl = null;
        });
    };
    const onFocus = () => sync(false);
    const onVisible = () => {
      if (!document.hidden) sync(false);
    };
    const onBroadcast = () => sync(true);
    sync(true);
    window.addEventListener('focus', onFocus);
    document.addEventListener('visibilitychange', onVisible);
    window.addEventListener('tokendot:prefs', onBroadcast);
    return () => {
      ctrl?.abort();
      window.removeEventListener('focus', onFocus);
      document.removeEventListener('visibilitychange', onVisible);
      window.removeEventListener('tokendot:prefs', onBroadcast);
    };
  }, [applyServerPrefs, panel]);
  return hiddenLimits;
}

/** Every request was refused: the page was not opened through the link with the token. */
function Unauthorized() {
  const { t } = useI18n();
  useEffect(() => {
    document.title = t('auth.title') + ' · TokenDot';
  }, [t]);
  return (
    <div className="full-page" role="alert" data-testid="unauthorized">
      <div>
        <h1>{t('auth.title')}</h1>
        <p>{t('auth.body')}</p>
      </div>
    </div>
  );
}
