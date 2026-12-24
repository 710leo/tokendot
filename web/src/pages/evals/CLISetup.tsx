import { useState, type ReactNode } from 'react';
import { useCLI } from '../../app/cli';
import { useI18n } from '../../app/i18n';
import { Block } from '../../components/Block';
import { LinesSkeleton } from '../../components/Skeleton';
import { Snippet } from '../../components/Snippet';
import { apiPost } from '../../lib/api';
import type { CLIStatus } from '../../lib/api-types';
import { agentPrompt } from '../../lib/ask';
import { failureText, Failure } from './parts';

/** Settings shows both paths. Elsewhere, show the prompts as soon as the command is ready. */
export function CLISetup({ children }: { children?: (s: CLIStatus) => ReactNode }) {
  const { t } = useI18n();
  const res = useCLI();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const run = (what: 'install' | 'uninstall') => {
    setBusy(true);
    setError('');
    apiPost<CLIStatus>('/cli/' + what, {}).then(
      s => {
        res.set(s);
        setBusy(false);
      },
      (e: unknown) => {
        setBusy(false);
        setError(failureText(e, t));
      },
    );
  };
  return (
    <Block res={res} what={t('block.cli')} skeleton={<LinesSkeleton lines={1} />} minHeight={24}>
      {s => {
        const { command } = s;
        if (children && command.installed) return children(s);
        const actions = !command.system && (
          <div className="section-actions">
            {command.installed ? (
              <button type="button" className="btn" disabled={busy} onClick={() => run('uninstall')} data-testid="cli-uninstall">{t('cli.uninstall')}</button>
            ) : (
              <button type="button" className="btn primary" disabled={busy} onClick={() => run('install')} data-testid="cli-install">{t('cli.install')}</button>
            )}
            <Failure>{error}</Failure>
          </div>
        );
        if (children)
          return (
            <>
              <p className="help">{t('cli.notInstalled')}</p>
              {actions}
            </>
          );
        return (
          <>
            <p className="sub">{t('cli.what')}</p>
            <dl className="facts cli-facts" data-testid="cli-facts">
              <dt>{t('cli.command')}</dt>
              <dd>
                <span className="mono">{command.path}</span>
                {!command.installed && <p className="muted">{t('cli.notInstalled')}</p>}
              </dd>
              <dt>{t('cli.skill')}</dt>
              <dd className="mono">{s.skill_path || 'tokendot guide'}</dd>
            </dl>
            {command.installed && !command.on_path && (
              <>
                <p className="help">{t(s.hint ? 'cli.pathHint' : 'cli.pathDir', { path: command.path })}</p>
                {s.hint && <Snippet code={s.hint} />}
              </>
            )}
            {actions}
            {command.installed && (
              <>
                <p className="help">{t('cli.others')}</p>
                <Snippet code={agentPrompt(t('cli.othersText'), s, t)} />
              </>
            )}
          </>
        );
      }}
    </Block>
  );
}
