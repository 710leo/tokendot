import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { ApiFailure, apiGet } from '../../lib/api';
import type { InsightPreview, InsightStatus } from '../../lib/api-types';
import { canToggleInsight, markPreviewSeen, previewSeen } from '../../lib/report';
import { timeZone } from '../../lib/time';
import { SaveStatus, useSave } from './Saving';
import type { Settings } from './SettingsPage';

const SAMPLE_DEFAULT = '12';
/** The vendor each command line sends to, for saying where content goes. */
const VENDOR: Record<string, string> = { codex: 'OpenAI', claude: 'Anthropic' };

/**
 * Model analysis: what it sends and to whom first, then the switch. The
 * switch stays locked until the user has looked at a real digest once.
 * One command line reads every agent's sessions and writes the report
 * (implementation-plan.md §14.4); codex unless the user picks claude.
 */
export function InsightSection({ s, save }: { s: Settings; save: (p: Settings) => Promise<Settings> }) {
  const { t } = useI18n();
  const tz = timeZone();
  const status = useResource<InsightStatus>('insight-status', sig => apiGet('/insight/status', { tz }, sig));
  const serverOn = s.insight_enabled === 'true';
  const [enabled, setEnabled] = useState(serverOn);
  // Every eligible session unless a sample size is saved.
  const [all, setAll] = useState(!s.insight_sample || s.insight_sample === 'all');
  const [sample, setSample] = useState(s.insight_sample && s.insight_sample !== 'all' ? s.insight_sample : SAMPLE_DEFAULT);
  // Unset means codex, or claude when codex is not installed; the select shows what will be used.
  const found = (cli: string) => !!status.data?.clis.some(c => c.found && (c.agent === 'codex' ? 'codex' : 'claude') === cli);
  const [picked, setPicked] = useState(s.insight_provider ?? '');
  const provider = picked || (!found('codex') && found('claude') ? 'claude' : 'codex');
  const [model, setModel] = useState(s.insight_review_model ?? '');
  const [effort, setEffort] = useState(s.insight_review_effort ?? '');
  const cli = status.data?.clis.find(c => (c.agent === 'codex' ? 'codex' : 'claude') === provider);
  // A value saved earlier stays selectable even when it is no longer among the choices.
  const models = [...new Set([...(cli?.models ?? []), ...(model ? [model] : [])])];
  const efforts = [...new Set([...(cli?.efforts ?? []), ...(effort ? [effort] : [])])];
  const byDefault = (v: string | undefined) => (v ? t('settings.insight.defaultIs', { v }) : t('settings.insight.default'));
  const [seen, setSeen] = useState(previewSeen);
  const [preview, setPreview] = useState<{ busy: boolean; data?: InsightPreview; error?: string }>({ busy: false });
  const saver = useSave();
  const n = Number(sample);
  const sampleInvalid = !all && (!/^\d+$/.test(sample.trim()) || n < 4 || n > 30);
  const toggleOk = canToggleInsight(serverOn || enabled, seen);

  const loadPreview = () => {
    setPreview({ busy: true });
    apiGet<InsightPreview>('/insight/preview', { tz }).then(
      d => {
        setPreview({ busy: false, data: d });
        markPreviewSeen();
        setSeen(true);
      },
      (e: unknown) => setPreview({ busy: false, error: e instanceof ApiFailure ? e.message : String(e) }),
    );
  };
  const submit = async () => {
    if (sampleInvalid) return saver.fail(t('settings.insight.sampleInvalid'));
    await saver.run(() =>
      save({
        insight_enabled: String(enabled),
        insight_sample: all ? 'all' : String(n),
        insight_provider: provider,
        insight_review_model: model,
        insight_review_effort: effort,
      }),
    );
  };

  return (
    <section className="settings-section" data-section="insight">
      <h2>{t('settings.insight.title')}</h2>
      <div className="explain">
        <p>{t('settings.insight.what')}</p>
        <p>{t('settings.insight.sent')}</p>
        <p>{t('settings.insight.whom')}</p>
      </div>

      <div className="preview-block">
        <button type="button" className="btn" onClick={loadPreview} disabled={preview.busy} data-testid="show-preview">
          {preview.busy ? t('sessions.loading') : t('settings.insight.preview')}
        </button>
        {preview.error && (
          <span className="save-error" role="alert">
            {t('settings.failed', { reason: preview.error })}
          </span>
        )}
        {preview.data && (
          <div className="preview" data-testid="preview">
            <p className="sub">
              {t('settings.insight.previewMeta', {
                recipient: t('settings.insight.recipient', { vendor: VENDOR[preview.data.recipient] ?? preview.data.recipient, cli: preview.data.recipient }),
                title: preview.data.title || t('sessions.untitled'),
                n: preview.data.redacted,
                redacted: preview.data.redacted,
              })}
            </p>
            <pre className="digest">{preview.data.digest}</pre>
          </div>
        )}
      </div>

      <div className="form-grid">
        <label htmlFor="set-insight">{t('settings.insight.enable')}</label>
        <div>
          <input
            id="set-insight"
            type="checkbox"
            role="switch"
            data-testid="insight-switch"
            checked={enabled}
            disabled={!toggleOk}
            aria-describedby={!toggleOk ? 'insight-locked' : undefined}
            onChange={e => setEnabled(e.target.checked)}
          />
          {!toggleOk && (
            <span id="insight-locked" className="help inline" data-testid="insight-locked">
              {t('settings.insight.locked')}
            </span>
          )}
        </div>
        <label htmlFor="set-scope">{t('settings.insight.scope')}</label>
        <div>
          <div className="scope-row">
            <select id="set-scope" data-testid="insight-scope" value={all ? 'all' : 'sample'} onChange={e => setAll(e.target.value === 'all')}>
              <option value="all">{t('settings.insight.scopeAll')}</option>
              <option value="sample">{t('settings.insight.scopeSample')}</option>
            </select>
            {!all && (
              <input
                id="set-sample"
                data-testid="insight-sample"
                type="number"
                min={4}
                max={30}
                value={sample}
                aria-label={t('settings.insight.sample')}
                aria-invalid={sampleInvalid || undefined}
                onChange={e => setSample(e.target.value)}
              />
            )}
          </div>
          <p className="help">{t(all ? 'settings.insight.scopeAllHelp' : 'settings.insight.sampleHelp')}</p>
        </div>
        <label htmlFor="set-provider">{t('settings.insight.provider')}</label>
        <div>
          <select
            id="set-provider"
            data-testid="insight-provider"
            value={provider}
            onChange={e => {
              setPicked(e.target.value);
              // Model names and efforts belong to one command line.
              setModel('');
              setEffort('');
            }}
          >
            {['codex', 'claude'].map(cli => (
              <option key={cli} value={cli}>
                {status.data && !found(cli) ? t('settings.insight.providerMissing', { cli }) : cli}
              </option>
            ))}
          </select>
          <p className="help">{t('settings.insight.providerHelp', { vendor: VENDOR[provider] ?? provider })}</p>
        </div>
        <label htmlFor="set-model">{t('settings.insight.model')}</label>
        <div>
          <select id="set-model" data-testid="insight-model" value={model} onChange={e => setModel(e.target.value)}>
            <option value="">{byDefault(cli?.default_model)}</option>
            {models.map(m => (
              <option key={m} value={m}>
                {m}
              </option>
            ))}
          </select>
          <p className="help">{t('settings.insight.modelHelp')}</p>
        </div>
        <label htmlFor="set-effort">{t('settings.insight.effort')}</label>
        <div>
          <select id="set-effort" data-testid="insight-effort" value={effort} onChange={e => setEffort(e.target.value)}>
            <option value="">{byDefault(cli?.default_effort)}</option>
            {efforts.map(v => (
              <option key={v} value={v}>
                {v}
              </option>
            ))}
          </select>
          <p className="help">{t('settings.insight.effortHelp')}</p>
        </div>
        <span className="label">{t('settings.insight.clis')}</span>
        <ul className="clis" data-testid="clis">
          {status.data?.clis.map(c => (
            <li key={c.agent}>
              <b>{c.agent === 'codex' ? 'codex' : 'claude'}</b>{' '}
              {c.found ? (
                <span>
                  {c.version} <span className="muted mono">{c.path}</span>
                </span>
              ) : (
                <span className="muted">{t('settings.insight.notFound')}</span>
              )}
            </li>
          ))}
          {status.error && <li className="muted">{t('settings.failed', { reason: status.error.message })}</li>}
        </ul>
      </div>
      <div className="section-actions">
        <button type="button" className="btn primary" onClick={submit} disabled={saver.state.kind === 'saving'} data-testid="save-insight">
          {saver.state.kind === 'saving' ? t('findings.saving') : t('settings.save')}
        </button>
        <SaveStatus state={saver.state} />
      </div>
    </section>
  );
}
