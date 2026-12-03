import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { SaveStatus, useSave } from './Saving';
import type { Settings } from './SettingsPage';

export function ResetReminderSection({ provider, s, save }: {
  provider: 'codex' | 'gemini'; s: Settings; save: (p: Settings) => Promise<Settings>;
}) {
  const { t } = useI18n();
  const key = provider === 'codex' ? 'codex_reset_forecast' : 'gemini_reset_reminder';
  const messages = provider === 'codex' ? 'settings.codexReset' : 'settings.geminiReset';
  const id = `${provider}-reset`;
  const [enabled, setEnabled] = useState(s[key] !== 'false');
  const saver = useSave();

  const submit = async () => {
    await saver.run(() => save({ [key]: String(enabled) }));
  };

  return (
    <section className="settings-section" data-section={id}>
      <h2>{t(`${messages}.title`)}</h2>
      <div className="explain">
        <p>{t(`${messages}.what`)}</p>
        <p>{t(`${messages}.privacy`)}</p>
      </div>
      <div className="form-grid">
        <label htmlFor={`set-${id}`}>{t(`${messages}.enable`)}</label>
        <div>
          <input
            id={`set-${id}`}
            type="checkbox"
            role="switch"
            data-testid={`${id}-switch`}
            checked={enabled}
            onChange={e => setEnabled(e.target.checked)}
          />
          <p className="help">{t(`${messages}.enableHelp`)}</p>
        </div>
      </div>
      <div className="section-actions">
        <button type="button" className="btn primary" onClick={submit} disabled={saver.state.kind === 'saving'} data-testid={`save-${id}`}>
          {saver.state.kind === 'saving' ? t('findings.saving') : t('settings.save')}
        </button>
        <SaveStatus state={saver.state} />
      </div>
    </section>
  );
}
