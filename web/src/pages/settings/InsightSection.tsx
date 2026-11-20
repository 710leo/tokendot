import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { ApiFailure, apiGet } from '../../lib/api';
import type { InsightPreview, InsightStatus } from '../../lib/api-types';
import { canToggleInsight, markPreviewSeen, previewSeen } from '../../lib/report';
import { timeZone } from '../../lib/time';
import { SaveStatus, useSave } from './Saving';
import type { Settings } from './SettingsPage';

const SAMPLE_DEFAULT = 12;

/**
 * Model analysis: what it sends and to whom first, then the switch. The
 * switch stays locked until the user has looked at a real digest once.
 */
export function InsightSection({ s, save }: { s: Settings; save: (p: Settings) => Promise<Settings> }) {
  const { t } = useI18n();
  const tz = timeZone();
  const status = useResource<InsightStatus>('insight-status', sig => apiGet('/insight/status', { tz }, sig));
  const serverOn = s.insight_enabled === 'true';
  const [enabled, setEnabled] = useState(serverOn);
  const [sample, setSample] = useState(s.insight_sample ?? String(SAMPLE_DEFAULT));
  const [claudeModel, setClaudeModel] = useState(s.insight_review_model_claude ?? '');
  const [codexModel, setCodexModel] = useState(s.insight_review_model_codex ?? '');
  const [cross, setCross] = useState(s.insight_cross_vendor === 'true');
  const [seen, setSeen] = useState(previewSeen);
  const [preview, setPreview] = useState<{ busy: boolean; data?: InsightPreview; error?: string }>({ busy: false });
  const saver = useSave();
  const n = Number(sample);
  const sampleInvalid = !/^\d+$/.test(sample.trim()) || n < 4 || n > 30;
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
        insight_sample: String(n),
        insight_review_model_claude: claudeModel.trim(),
        insight_review_model_codex: codexModel.trim(),
        insight_cross_vendor: String(cross),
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
                recipient: preview.data.recipient,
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
        <label htmlFor="set-sample">{t('settings.insight.sample')}</label>
        <div>
          <input id="set-sample" data-testid="insight-sample" type="number" min={4} max={30} value={sample} aria-invalid={sampleInvalid || undefined} onChange={e => setSample(e.target.value)} />
          <p className="help">{t('settings.insight.sampleHelp')}</p>
        </div>
        <label htmlFor="set-claude-model">{t('settings.insight.modelClaude')}</label>
        <div>
          <input id="set-claude-model" type="text" value={claudeModel} placeholder="haiku" onChange={e => setClaudeModel(e.target.value)} />
        </div>
        <label htmlFor="set-codex-model">{t('settings.insight.modelCodex')}</label>
        <div>
          <input id="set-codex-model" type="text" value={codexModel} placeholder={t('settings.insight.defaultModel')} onChange={e => setCodexModel(e.target.value)} />
          <p className="help">{t('settings.insight.modelHelp')}</p>
        </div>
        <label htmlFor="set-cross">{t('settings.insight.cross')}</label>
        <div>
          <input id="set-cross" type="checkbox" role="switch" checked={cross} onChange={e => setCross(e.target.checked)} />
          <p className="help">{t('settings.insight.crossHelp')}</p>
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
