import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../app/i18n';

/** A command or config fragment with a copy button. */
export function Snippet({ code }: { code: string }) {
  const { t } = useI18n();
  const [label, setLabel] = useState<'copy' | 'copied' | 'failed'>('copy');
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => void (timer.current && clearTimeout(timer.current)), []);
  const copy = async () => {
    const ok = await copyText(code);
    setLabel(ok ? 'copied' : 'failed');
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => setLabel('copy'), 1600);
  };
  return (
    <div className="snippet">
      <pre>{code}</pre>
      <button type="button" className="btn" onClick={copy} aria-live="polite">
        {label === 'copied' ? t('action.copied') : label === 'failed' ? t('action.copyFailed') : t('action.copy')}
      </button>
    </div>
  );
}

/** Clipboard API first; the selection fallback covers webviews that refuse it. */
export async function copyText(s: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(s);
    return true;
  } catch {
    const ta = document.createElement('textarea');
    ta.value = s;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.append(ta);
    ta.select();
    let ok = false;
    try {
      ok = document.execCommand('copy');
    } catch {
      ok = false;
    }
    ta.remove();
    return ok;
  }
}
