import { useEffect, useRef, useState } from 'react';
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
    <LiveProvider>
      <UpdateProvider>{state.page === 'popover' ? <PopoverPage /> : <Shell state={state} update={update} />}</UpdateProvider>
    </LiveProvider>
  );
}

/**
 * Language and theme are saved on the server so the main window and the tray
 * panel agree. Local storage only bridges the first paint; a value the server
 * holds wins. An unset key keeps the local choice.
 */
function useServerPrefs() {
  const { prefs, setPrefs } = useI18n();
  const applied = useRef(false);
  useEffect(() => {
    if (applied.current) return;
    applied.current = true;
    apiGet<Record<string, string>>('/settings').then(
      s => {
        const next = { ...prefs };
        if ('language' in s) next.lang = s.language === 'zh' || s.language === 'en' ? s.language : 'auto';
        if ('theme' in s) next.theme = s.theme === 'light' || s.theme === 'dark' ? s.theme : 'auto';
        if (next.lang !== prefs.lang || next.theme !== prefs.theme) setPrefs(next);
      },
      () => {
        // Settings unavailable: keep the local choice.
      },
    );
  }, [prefs, setPrefs]);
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
