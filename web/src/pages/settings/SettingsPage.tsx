import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import type { Update } from '../../app/route';
import { newRelease, UpdateNotice, useUpdate } from '../../app/update';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Select } from '../../components/controls';
import { LinesSkeleton } from '../../components/Skeleton';
import { apiGet, apiSend } from '../../lib/api';
import type { UpdateStatus } from '../../lib/api-types';
import { fmtDayTime, isLang, LANGS } from '../../lib/format';
import type { LangPref, ThemePref } from '../../lib/prefs';
import { AgentLogo } from '../popover/AgentLogo';
import { LIMIT_AGENTS, toggleHiddenLimit } from '../popover/limits';
import { CLISection, EvalsSection } from './EvalsSection';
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
            <EvalsSection s={s} save={save} />
            <CLISection />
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

/** Saving the general settings also tells the tray to reload its preferences. */
function GeneralSection({ s, save }: { s: Settings; save: (p: Settings) => Promise<Settings> }) {
  const { t, prefs, setPrefs } = useI18n();
  // The server's values win: local storage may still hold an older choice on a direct load of this page.
  const [lang, setLang] = useState<LangPref>(() => ('language' in s ? (isLang(s.language) ? s.language : 'auto') : prefs.lang));
  const [theme, setTheme] = useState<ThemePref>(() => ('theme' in s ? (s.theme === 'light' || s.theme === 'dark' ? s.theme : 'auto') : prefs.theme));
  const [hiddenLimits, setHiddenLimits] = useState(s.tray_hidden_limits ?? '');
  const hiddenAgents = hiddenLimits.split(',');
  const [months, setMonths] = useState(s.retention_months ?? String(RETENTION_DEFAULT));
  const [checkUpdates, setCheckUpdates] = useState(s.update_check !== 'false');
  const [autoDownload, setAutoDownload] = useState(s.update_download === 'true');
  const updateCheck = useUpdate();
  const saver = useSave();
  const n = Number(months);
  const invalid = !/^\d+$/.test(months.trim()) || n < 1 || n > 120;

  const submit = async () => {
    if (invalid) return saver.fail(t('settings.general.retentionInvalid'));
    const r = await saver.run(() =>
      save({
        language: lang === 'auto' ? '' : lang, theme: theme === 'auto' ? '' : theme, tray_hidden_limits: hiddenLimits,
        retention_months: String(n), update_check: String(checkUpdates), update_download: String(autoDownload),
      }),
    );
    if (r) {
      setPrefs({ lang, theme });
      // Turned on or off: the result beside the switch and the sidebar's notice follow.
      updateCheck.retry();
    }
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
            ...LANGS.map(l => ({ value: l as LangPref, label: t('lang.' + l) })),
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
        <span className="label" id="tray-limits-label">{t('settings.general.trayLimits')}</span>
        <div role="group" aria-labelledby="tray-limits-label" aria-describedby="tray-limits-help">
          <div className="tray-limit-options" data-testid="tray-limit-options">
            {LIMIT_AGENTS.map(({ agent, name }) => (
              <label key={agent}>
                <input
                  type="checkbox"
                  value={agent}
                  checked={!hiddenAgents.includes(agent)}
                  disabled={saver.state.kind === 'saving'}
                  onChange={() => {
                    setHiddenLimits(cur => toggleHiddenLimit(cur, agent));
                    saver.reset();
                  }}
                />
                <span><AgentLogo agent={agent} />{name}</span>
              </label>
            ))}
          </div>
          <p className="help" id="tray-limits-help">{t('settings.general.trayLimitsHelp')}</p>
        </div>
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
        <label htmlFor="set-update-check">{t('settings.general.updateCheck')}</label>
        <div>
          <input
            id="set-update-check"
            type="checkbox"
            role="switch"
            data-testid="update-check-switch"
            checked={checkUpdates}
            onChange={e => setCheckUpdates(e.target.checked)}
          />
          <p className="help">{t('settings.general.updateCheckHelp')}</p>
          <UpdateResult u={updateCheck.data} />
        </div>
        <label htmlFor="set-update-download">{t('settings.general.updateDownload')}</label>
        <div>
          <input
            id="set-update-download"
            type="checkbox"
            role="switch"
            data-testid="update-download-switch"
            checked={autoDownload}
            disabled={!checkUpdates}
            onChange={e => setAutoDownload(e.target.checked)}
          />
          <p className="help">{t('settings.general.updateDownloadHelp')}</p>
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

/** The running version and what the last check found, as saved: the switch above takes effect on save. */
function UpdateResult({ u }: { u: UpdateStatus | undefined }) {
  const { t, lang } = useI18n();
  const { status } = useLive();
  const version = u?.current ?? status?.version;
  if (!version) return null;
  const release = newRelease(u);
  return (
    <p className="help update-result" data-testid="update-result">
      {t('settings.general.running', { version })}
      {release ? (
        <>
          {' · '}
          <UpdateNotice linkClass="link-btn" />
        </>
      ) : u?.state === 'current' ? (
        <> · {t('settings.general.upToDate', { time: fmtDayTime(u.checked_at, lang) })}</>
      ) : u?.state === 'unknown' ? (
        <> · {t('settings.general.updateUnknown')}</>
      ) : null}
    </p>
  );
}
