import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { SaveStatus, useSave } from './Saving';
import type { Settings } from './SettingsPage';

/**
 * Codex global reset forecast: optional single-line status in the tray panel,
 * backed by codex-reset.com's public read-only forecast API. Enabled by default
 * whenever local Codex limits exist; turning it off stops all requests.
 */
export function CodexResetSection({ s, save }: { s: Settings; save: (p: Settings) => Promise<Settings> }) {
  const { t } = useI18n();
  const [enabled, setEnabled] = useState(s.codex_reset_forecast !== 'false');
  const saver = useSave();

  const submit = async () => {
    await saver.run(() => save({ codex_reset_forecast: String(enabled) }));
  };

  return (
    <section className="settings-section" data-section="codex-reset">
      <h2>{t('settings.codexReset.title')}</h2>
      <div className="explain">
        <p>{t('settings.codexReset.what')}</p>
        <p>{t('settings.codexReset.privacy')}</p>
      </div>
      <div className="form-grid">
        <label htmlFor="set-codex-reset">{t('settings.codexReset.enable')}</label>
        <div>
          <input
            id="set-codex-reset"
            type="checkbox"
            role="switch"
            data-testid="codex-reset-switch"
            checked={enabled}
            onChange={e => setEnabled(e.target.checked)}
          />
          <p className="help">{t('settings.codexReset.enableHelp')}</p>
        </div>
      </div>
      <div className="section-actions">
        <button type="button" className="btn primary" onClick={submit} disabled={saver.state.kind === 'saving'} data-testid="save-codex-reset">
          {saver.state.kind === 'saving' ? t('findings.saving') : t('settings.save')}
        </button>
        <SaveStatus state={saver.state} />
      </div>
    </section>
  );
}
