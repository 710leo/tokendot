import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Snippet } from '../../components/Snippet';
import { apiGet } from '../../lib/api';
import type { ClaudeStatusline, Status } from '../../lib/api-types';
import { fmtDayTime, type Lang, type Translate } from '../../lib/format';
import { SaveStatus, useSave } from './Saving';
import type { Settings } from './SettingsPage';

/** Where the core looks when the setting is empty; internal/adapter/claudecode keeps the same default. */
export const STATUSLINE_DEFAULT = '/tmp/claude-statusline-last.json';

/**
 * Claude Code limits: the file the user's own status line script saves.
 * TokenDot only reads that file, so this section explains what to add to the
 * script rather than offering to change Claude Code's settings.
 */
export function LimitsSection({ s, save }: { s: Settings; save: (p: Settings) => Promise<Settings> }) {
  const { t, lang } = useI18n();
  const status = useResource<Status>('limits-status', sig => apiGet('/status', undefined, sig));
  const [path, setPath] = useState(s.claude_statusline_file ?? '');
  const saver = useSave();
  const value = path.trim();
  const invalid = !validPath(value);
  const target = value || STATUSLINE_DEFAULT;

  const submit = async () => {
    if (invalid) return saver.fail(t('settings.limits.pathInvalid'));
    if (await saver.run(() => save({ claude_statusline_file: value }))) status.retry();
  };

  const sl = status.data?.claude_statusline;
  return (
    <section className="settings-section" data-section="limits">
      <h2>{t('settings.limits.title')}</h2>
      <div className="explain">
        <p>{t('settings.limits.what')}</p>
        <p>{t('settings.limits.readOnly')}</p>
      </div>
      <div className="form-grid">
        <label htmlFor="set-statusline">{t('settings.limits.path')}</label>
        <div>
          <input
            id="set-statusline"
            data-testid="statusline-path"
            type="text"
            className="path-input"
            spellCheck={false}
            placeholder={STATUSLINE_DEFAULT}
            value={path}
            aria-invalid={invalid || undefined}
            onChange={e => setPath(e.target.value)}
          />
          <p className="help">{t('settings.limits.pathHelp', { path: STATUSLINE_DEFAULT })}</p>
          {sl && (
            <p className="help" data-testid="statusline-state" data-found={sl.found} data-limits={sl.limits}>
              {stateText(sl, t, lang)}
            </p>
          )}
        </div>
        <span className="label">{t('settings.limits.script')}</span>
        <div>
          <Snippet code={`input=$(cat)\nprintf '%s' "$input" > ${shellPath(target)}`} />
          <p className="help">{t('settings.limits.scriptHelp')}</p>
        </div>
      </div>
      <div className="section-actions">
        <button type="button" className="btn primary" onClick={submit} disabled={saver.state.kind === 'saving'} data-testid="save-limits">
          {saver.state.kind === 'saving' ? t('findings.saving') : t('settings.save')}
        </button>
        <SaveStatus state={saver.state} />
      </div>
    </section>
  );
}

/** Same rule as the core: empty, absolute, or starting with "~/". */
function validPath(v: string): boolean {
  return v === '' || v.startsWith('/') || v.startsWith('~/') || /^[A-Za-z]:[\\/]/.test(v);
}

function stateText(sl: ClaudeStatusline, t: Translate, lang: Lang): string {
  if (!sl.found) return t('settings.limits.notFound', { path: sl.path });
  if (sl.error) return t('settings.limits.unusable', { reason: sl.error });
  const time = fmtDayTime(sl.updated_at, lang);
  if (sl.limits === 0) return t('settings.limits.noLimits', { time });
  return t('settings.limits.found', { n: sl.limits, time });
}

/** Quotes the path for the shell snippet, keeping a leading "~/" outside the quotes so it still expands. */
function shellPath(p: string): string {
  const quote = (s: string) => (/^[\w./-]*$/.test(s) ? s : `"${s.replace(/(["\\$`])/g, '\\$1')}"`);
  return p.startsWith('~/') ? '~/' + quote(p.slice(2)) : quote(p);
}
