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
  useServerPrefs();

  useEffect(() => {
    document.body.classList.toggle('popover-route', state.page === 'popover');
  }, [state.page]);

  if (unauthorized) return <Unauthorized />;
  return (
    <LiveProvider panel={state.page === 'popover'}>
      <UpdateProvider panel={state.page === 'popover'}>{state.page === 'popover' ? <PopoverPage /> : <Shell state={state} update={update} />}</UpdateProvider>
    </LiveProvider>
  );
}

/**
 * Language and theme are saved on the server so the main window and the tray
 * panel agree. Local storage only bridges the first paint; a value the server
 * holds wins. Re-syncs when the window is focused or shown, or when the desktop
 * shell broadcasts a change from the other window.
 */
function useServerPrefs() {
  const { applyServerPrefs } = useI18n();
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
          s => applyServerPrefs(s),
          () => {
            // Settings unavailable or aborted: keep the current choice.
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
  }, [applyServerPrefs]);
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
