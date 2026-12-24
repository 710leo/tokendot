import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../app/i18n';
import { apiGet } from '../lib/api';
import type { CLIStatus } from '../lib/api-types';
import { CLISetup } from '../pages/evals/CLISetup';
import { Dialog } from './Dialog';
import { copyText, Snippet } from './Snippet';

/**
 * Copies a question with its IDs for the user's coding agent, which looks the
 * rest up with the tokendot command. When that is not installed, or the text
 * could not be copied, a dialog shows what is missing.
 */
export function AskAgent({ prompt }: { prompt: string }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const [open, setOpen] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => void (timer.current && clearTimeout(timer.current)), []);
  const copy = async () => {
    const ok = await copyText(prompt);
    setCopied(ok);
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => setCopied(false), 1600);
    // Without an answer the text alone still helps, so the button stays quiet.
    const cli = await apiGet<CLIStatus>('/cli').catch(() => null);
    if (!ok || (cli && !cli.installed)) setOpen(true);
  };
  return (
    <>
      <button type="button" className="link-btn" onClick={copy} title={t('ask.help')} aria-live="polite" data-testid="ask-agent">
        {t(copied ? 'action.copied' : 'ask.button')}
      </button>
      {open && (
        <Dialog title={t('ask.dialog')} onClose={() => setOpen(false)} testId="ask-agent-dialog"
          actions={<button type="button" className="btn" onClick={() => setOpen(false)}>{t('action.close')}</button>}>
          <CLISetup compact />
          <p className="help">{t('ask.paste')}</p>
          <Snippet code={prompt} />
        </Dialog>
      )}
    </>
  );
}
