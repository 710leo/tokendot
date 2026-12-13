import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { HTML_LANG, type Lang, type Translate } from '../lib/format';
import { makeT, systemLang } from '../lib/i18n';
import { applyTheme, loadPrefs, mergeServerPrefs, parsePrefs, PREFS_KEY, savePrefs, type Prefs } from '../lib/prefs';
import { shell } from './shellBridge';

interface I18n {
  lang: Lang;
  t: Translate;
  prefs: Prefs;
  setPrefs: (p: Prefs) => void;
  applyServerPrefs: (s: Record<string, string>) => void;
}

const Ctx = createContext<I18n | null>(null);

/** Language and theme, both following the system unless the user picks one. */
export function PrefsProvider({ children }: { children: ReactNode }) {
  const [prefs, setPrefsState] = useState<Prefs>(loadPrefs);
  const [sys, setSys] = useState<Lang>(() => systemLang());
  const prefsRef = useRef(prefs);
  prefsRef.current = prefs;
  const sysRef = useRef(sys);
  sysRef.current = sys;

  useEffect(() => {
    const onLang = () => setSys(systemLang());
    const onStorage = (e: StorageEvent) => {
      if (e.key !== null && e.key !== PREFS_KEY) return;
      const next = parsePrefs(e.newValue);
      setPrefsState(cur => {
        if (cur.lang === next.lang && cur.theme === next.theme) return cur;
        prefsRef.current = next;
        return next;
      });
    };
    window.addEventListener('languagechange', onLang);
    window.addEventListener('storage', onStorage);
    return () => {
      window.removeEventListener('languagechange', onLang);
      window.removeEventListener('storage', onStorage);
    };
  }, []);

  useEffect(() => applyTheme(prefs.theme), [prefs.theme]);

  const lang: Lang = prefs.lang === 'auto' ? sys : prefs.lang;
  useEffect(() => {
    document.documentElement.lang = HTML_LANG[lang];
    const sync = shell()?.syncPrefs;
    if (sync) void Promise.resolve(sync(lang, false)).catch(() => {});
  }, [lang]);

  const setPrefs = useCallback((p: Prefs) => {
    prefsRef.current = p;
    savePrefs(p);
    setPrefsState(p);
    const resolved: Lang = p.lang === 'auto' ? sysRef.current : p.lang;
    const sync = shell()?.syncPrefs;
    if (sync) void Promise.resolve(sync(resolved, true)).catch(() => {});
  }, []);

  const applyServerPrefs = useCallback((s: Record<string, string>) => {
    const next = mergeServerPrefs(prefsRef.current, s);
    if (next !== prefsRef.current) {
      prefsRef.current = next;
      savePrefs(next);
      setPrefsState(next);
    }
  }, []);

  const value = useMemo<I18n>(
    () => ({
      lang,
      t: makeT(lang),
      prefs,
      setPrefs,
      applyServerPrefs,
    }),
    [lang, prefs, setPrefs, applyServerPrefs],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useI18n(): I18n {
  const v = useContext(Ctx);
  if (!v) throw new Error('useI18n outside PrefsProvider');
  return v;
}
