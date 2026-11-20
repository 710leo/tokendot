import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { App } from './app/App';
import { PrefsProvider } from './app/i18n';
import './styles/tokens.css';
import './styles/app.css';
import { applyTheme, loadPrefs } from './lib/prefs';

// Before the first render, so a saved dark theme does not flash light.
// Done here rather than in an inline script so a strict CSP can forbid those.
applyTheme(loadPrefs().theme);

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <PrefsProvider>
      <App />
    </PrefsProvider>
  </StrictMode>,
);
