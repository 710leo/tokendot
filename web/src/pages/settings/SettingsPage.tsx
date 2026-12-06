import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Select } from '../../components/controls';
import { LinesSkeleton } from '../../components/Skeleton';
import { apiGet, apiSend } from '../../lib/api';
import type { LangPref, ThemePref } from '../../lib/prefs';
import { InsightSection } from './InsightSection';
import { KimiLimitsSection } from './KimiLimitsSection';
import { LimitsSection } from './LimitsSection';
import { PricesSection } from './PricesSection';
import { ResetReminderSection } from './ResetReminderSection';
import { SaveStatus, useSave } from './Saving';

/** GET/PUT /settings: a flat map of strings. Unset keys are absent and take the defaults here. */
export type Settings = Record<string, string>;

export const RETENTION_DEFAULT = 13;

export function SettingsPage({ update }: { update: Update }) {
  const { t } = useI18n();
  const settings = useResource<Settings>('settings', s => apiGet('/settings', undefined, s));
  const save = (patch: Settings) =>
    apiSend<Settings>('PUT', '/settings', patch).then(s => {
      settings.set(s);
      return s;
    });
  return (
    <>
      <div className="head">
        <h1 tabIndex={-1}>{t('nav.settings')}</h1>
      </div>
      <Block res={settings} what={t('block.settings')} skeleton={<LinesSkeleton lines={6} />} minHeight={200}>
        {s => (
          <>
            {/* Prices last of the long sections: the real list runs to 150+ models. */}
            <GeneralSection s={s} save={save} />
            <InsightSection s={s} save={save} />
            <LimitsSection s={s} save={save} />
            <KimiLimitsSection s={s} save={save} />
            <ResetReminderSection provider="codex" s={s} save={save} />
            <ResetReminderSection provider="gemini" s={s} save={save} />
            <PricesSection />
            <section className="settings-section" data-section="data">
              <h2>{t('settings.data.title')}</h2>
              <p className="sub">
                {t('settings.data.body')}{' '}
                <a
                  href="#/status"
                  onClick={e => {
                    e.preventDefault();
                    update({ page: 'status' }, { push: true });
                  }}
                >
                  {t('settings.data.link')}
                </a>
              </p>
            </section>
          </>
        )}
      </Block>
    </>
  );
}

/** Language, theme and how long details are kept. Language and theme apply once saved. */
function GeneralSection({ s, save }: { s: Settings; save: (p: Settings) => Promise<Settings> }) {
  const { t, prefs, setPrefs } = useI18n();
  // The server's values win: local storage may still hold an older choice on a direct load of this page.
  const [lang, setLang] = useState<LangPref>(() => ('language' in s ? (s.language === 'zh' || s.language === 'en' ? s.language : 'auto') : prefs.lang));
  const [theme, setTheme] = useState<ThemePref>(() => ('theme' in s ? (s.theme === 'light' || s.theme === 'dark' ? s.theme : 'auto') : prefs.theme));
  const [months, setMonths] = useState(s.retention_months ?? String(RETENTION_DEFAULT));
  const saver = useSave();
  const n = Number(months);
  const invalid = !/^\d+$/.test(months.trim()) || n < 1 || n > 120;

  const submit = async () => {
    if (invalid) return saver.fail(t('settings.general.retentionInvalid'));
    const r = await saver.run(() => save({ language: lang === 'auto' ? '' : lang, theme: theme === 'auto' ? '' : theme, retention_months: String(n) }));
    if (r) setPrefs({ lang, theme });
  };

  return (
    <section className="settings-section" data-section="general">
      <h2>{t('settings.general.title')}</h2>
      <div className="form-grid">
        <label htmlFor="set-lang">{t('side.language')}</label>
        <Select
          id="set-lang"
          testId="lang"
          value={lang}
          onChange={setLang}
          options={[
            { value: 'auto' as LangPref, label: t('side.followSystem') },
            { value: 'zh' as LangPref, label: t('lang.zh') },
            { value: 'en' as LangPref, label: t('lang.en') },
          ]}
        />
        <label htmlFor="set-theme">{t('side.theme')}</label>
        <Select
          id="set-theme"
          testId="theme"
          value={theme}
          onChange={setTheme}
          options={[
            { value: 'auto' as ThemePref, label: t('side.followSystem') },
            { value: 'light' as ThemePref, label: t('side.light') },
            { value: 'dark' as ThemePref, label: t('side.dark') },
          ]}
        />
        <label htmlFor="set-retention">{t('settings.general.retention')}</label>
        <div>
          <input
            id="set-retention"
            data-testid="retention"
            type="number"
            min={1}
            max={120}
            value={months}
            aria-invalid={invalid || undefined}
            onChange={e => setMonths(e.target.value)}
          />
          <p className="help">{t('settings.general.retentionHelp')}</p>
        </div>
      </div>
      <div className="section-actions">
        <button type="button" className="btn primary" onClick={submit} disabled={saver.state.kind === 'saving'} data-testid="save-general">
          {saver.state.kind === 'saving' ? t('findings.saving') : t('settings.save')}
        </button>
        <SaveStatus state={saver.state} />
      </div>
    </section>
  );
}
