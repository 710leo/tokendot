import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { LinesSkeleton } from '../../components/Skeleton';
import { Snippet } from '../../components/Snippet';
import { apiGet, apiPost } from '../../lib/api';
import type { CLIStatus } from '../../lib/api-types';
import { failureText, Failure } from './parts';

/**
 * Installs the tokendot command and the Skill that explains it to Claude Code
 * and Codex. On the evals page only what is still to do shows; the settings
 * list every place and can take it all away again.
 */
export function CLISetup({ compact }: { compact?: boolean }) {
  const { t } = useI18n();
  const res = useResource<CLIStatus>('cli', s => apiGet('/cli', undefined, s), { live: false });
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
        const any = s.command.installed || s.skills.some(x => x.installed);
        const path = s.command.installed && !s.command.on_path && (
          <>
            <p className="help">{t(s.hint ? 'cli.pathHint' : 'cli.pathDir', { path: s.command.path })}</p>
            {s.hint && <Snippet code={s.hint} />}
          </>
        );
        if (compact)
          return s.installed ? (
            <>
              <p className="help" data-testid="cli-ok">{t('cli.ok')}</p>
              {path}
            </>
          ) : (
            <>
              <p className="help">{t('cli.what')}</p>
              <p><button type="button" className="btn" disabled={busy} onClick={() => run('install')} data-testid="cli-install">{t('cli.install')}</button></p>
              <Failure>{error}</Failure>
            </>
          );
        return (
          <>
            <p className="sub">{t('cli.what')}</p>
            <dl className="facts cli-facts" data-testid="cli-facts">
              <dt>{t('cli.command')}</dt>
              <dd>{s.command.installed ? <span className="mono">{s.command.path}</span> : <span className="muted">{t('cli.notInstalled')}</span>}</dd>
              {s.skills.map(x => (
                <Row key={x.agent} label={t('cli.skill', { agent: t('agent.' + x.agent) })} text={x.installed ? x.path : ''} none={t(x.found ? 'cli.notInstalled' : 'cli.noAgent')} />
              ))}
            </dl>
            {path}
            <div className="section-actions">
              {!s.installed && <button type="button" className="btn primary" disabled={busy} onClick={() => run('install')} data-testid="cli-install">{t('cli.install')}</button>}
              {any && <button type="button" className="btn" disabled={busy} onClick={() => run('uninstall')} data-testid="cli-uninstall">{t('cli.uninstall')}</button>}
              <Failure>{error}</Failure>
            </div>
            <p className="help">{t('cli.others')}</p>
            <Snippet code={t('cli.othersText')} />
          </>
        );
      }}
    </Block>
  );
}

function Row({ label, text, none }: { label: string; text: string; none: string }) {
  return (
    <>
      <dt>{label}</dt>
      <dd>{text ? <span className="mono">{text}</span> : <span className="muted">{none}</span>}</dd>
    </>
  );
}
