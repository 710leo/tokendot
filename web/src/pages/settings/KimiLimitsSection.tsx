import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { apiGet } from '../../lib/api';
import type { KimiQuotaSource } from '../../lib/api-types';
import { SaveStatus, useSave } from './Saving';
import type { Settings } from './SettingsPage';

/**
 * Kimi Code limits: an opt-in query that reads Kimi Code's login token, the
 * one place TokenDot reads an agent's credentials (ui-design.md §5, decision 15). Off
 * unless kimi_quota_query is "true". The section names the file it reads and
 * the address it sends the token to, as resolved on this machine, before the
 * person turns it on.
 */
export function KimiLimitsSection({ s, save }: { s: Settings; save: (p: Settings) => Promise<Settings> }) {
  const { t } = useI18n();
  const source = useResource<KimiQuotaSource>('kimi-quota-source', sig => apiGet('/limits/kimi-code/source', undefined, sig), { live: false });
  const [enabled, setEnabled] = useState(s.kimi_quota_query === 'true');
  const saver = useSave();
  const src = source.data;

  const submit = async () => {
    await saver.run(() => save({ kimi_quota_query: String(enabled) }));
  };

  return (
    <section className="settings-section" data-section="kimi-limits">
      <h2>{t('settings.kimiLimits.title')}</h2>
      <div className="explain">
        <p>{t('settings.kimiLimits.what')}</p>
        <p>{t('settings.kimiLimits.privacy')}</p>
        {src?.snapshot && <p>{t('settings.kimiLimits.snapshot', { path: src.snapshot })}</p>}
      </div>
      <div className="form-grid">
        {src && (
          <>
            <span className="label">{t('settings.kimiLimits.reads')}</span>
            <div>
              <span className="mono" data-testid="kimi-quota-credentials">{src.credentials || t('settings.kimiLimits.noHome')}</span>
              <p className="help">{t('settings.kimiLimits.readsHelp')}</p>
            </div>
            <span className="label">{t('settings.kimiLimits.sends')}</span>
            <div>
              <span className="mono" data-testid="kimi-quota-url">GET {src.url}</span>
              {src.config && <p className="help">{t('settings.kimiLimits.sendsHelp', { path: src.config })}</p>}
            </div>
          </>
        )}
        <label htmlFor="set-kimi-limits">{t('settings.kimiLimits.enable')}</label>
        <div>
          <input
            id="set-kimi-limits"
            type="checkbox"
            role="switch"
            data-testid="kimi-limits-switch"
            checked={enabled}
            onChange={e => setEnabled(e.target.checked)}
          />
          <p className="help">{t('settings.kimiLimits.enableHelp')}</p>
        </div>
      </div>
      <div className="section-actions">
        <button type="button" className="btn primary" onClick={submit} disabled={saver.state.kind === 'saving'} data-testid="save-kimi-limits">
          {saver.state.kind === 'saving' ? t('findings.saving') : t('settings.save')}
        </button>
        <SaveStatus state={saver.state} />
      </div>
    </section>
  );
}
