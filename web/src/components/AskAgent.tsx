import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../app/i18n';
import { useCLI } from '../app/cli';
import { agentPrompt } from '../lib/ask';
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
  const cli = useCLI();
  const [copied, setCopied] = useState(false);
  const [open, setOpen] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => void (timer.current && clearTimeout(timer.current)), []);
  const copy = async () => {
    if (!cli.data?.command.installed) {
      setOpen(true);
      return;
    }
    const ok = await copyText(agentPrompt(prompt, cli.data, t));
    setCopied(ok);
    if (!ok) setOpen(true);
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => setCopied(false), 1600);
  };
  return (
    <>
      <button type="button" className="link-btn" onClick={copy} title={t('ask.help')} aria-live="polite" data-testid="ask-agent">
        {t(copied ? 'action.copied' : 'ask.button')}
      </button>
      {open && (
        <Dialog title={t('ask.dialog')} onClose={() => setOpen(false)} testId="ask-agent-dialog"
          actions={<button type="button" className="btn" onClick={() => setOpen(false)}>{t('action.close')}</button>}>
          <CLISetup>
            {s => (
              <>
                <p className="help">{t('ask.paste')}</p>
                <Snippet code={agentPrompt(prompt, s, t)} />
              </>
            )}
          </CLISetup>
        </Dialog>
      )}
    </>
  );
}
