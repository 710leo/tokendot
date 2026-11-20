import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import type { Lang, Translate } from '../lib/format';
import { makeT, systemLang } from '../lib/i18n';
import { applyTheme, loadPrefs, savePrefs, type Prefs } from '../lib/prefs';

interface I18n {
  lang: Lang;
  t: Translate;
  prefs: Prefs;
  setPrefs: (p: Prefs) => void;
}

const Ctx = createContext<I18n | null>(null);

/** Language and theme, both following the system unless the user picks one. */
export function PrefsProvider({ children }: { children: ReactNode }) {
  const [prefs, setPrefsState] = useState<Prefs>(loadPrefs);
  const [sys, setSys] = useState<Lang>(() => systemLang());

  useEffect(() => {
    const onLang = () => setSys(systemLang());
    window.addEventListener('languagechange', onLang);
    return () => window.removeEventListener('languagechange', onLang);
  }, []);

  useEffect(() => applyTheme(prefs.theme), [prefs.theme]);

  const lang: Lang = prefs.lang === 'auto' ? sys : prefs.lang;
  useEffect(() => {
    document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';
  }, [lang]);

  const value = useMemo<I18n>(
    () => ({
      lang,
      t: makeT(lang),
      prefs,
      setPrefs: p => {
        savePrefs(p);
        setPrefsState(p);
      },
    }),
    [lang, prefs],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useI18n(): I18n {
  const v = useContext(Ctx);
  if (!v) throw new Error('useI18n outside PrefsProvider');
  return v;
}
