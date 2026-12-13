import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Select } from '../../components/controls';
import { ApiFailure, apiGet, apiSend } from '../../lib/api';
import type { InsightPreview, InsightStatus } from '../../lib/api-types';
import { fmtInt } from '../../lib/format';
import { canToggleInsight, vendorOf } from '../../lib/report';
import { timeZone } from '../../lib/time';
import { SaveStatus, useSave } from './Saving';
import type { Settings } from './SettingsPage';

const SAMPLE_DEFAULT = '12';

const failure = (e: unknown) => (e instanceof ApiFailure ? e.message : String(e));

/**
 * Model analysis: what it sends and to whom first, then the switch. The
 * preview lists every session the next report reads and shows any summary
 * as it would be sent; the user then confirms the recipient. The switch
 * stays locked, and no report starts, until the confirmation matches the
 * command line and scope in use: the server checks this, so a recipient
 * that changes later (codex installed under "default") asks again.
 * One command line reads every agent's sessions and writes the report;
 * codex unless the user picks claude.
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
  const [preview, setPreview] = useState<{ busy: boolean; data?: InsightPreview; error?: string }>({ busy: false });
  const saver = useSave();
  const confirmer = useSave();
  const deleter = useSave();
  const [askDelete, setAskDelete] = useState(false);
  const [deleted, setDeleted] = useState(false);
  const n = Number(sample);
  const sampleInvalid = !all && (!/^\d+$/.test(sample.trim()) || n < 4 || n > 30);
  const consent = status.data?.consent;
  // Whether the server has model analysis on: the saved setting until the status arrives.
  const analysisOn = status.data?.enabled ?? serverOn;
  const stored = status.data?.stored;
  const toggleOk = canToggleInsight(serverOn || enabled, !!consent?.ok);
  const recipientOf = (cli: string) => t('settings.insight.recipient', { vendor: vendorOf(cli), cli });

  const loadPreview = (session?: string) => {
    setPreview(p => ({ ...p, busy: true, error: undefined }));
    apiGet<InsightPreview>('/insight/preview', { tz, session }).then(
      d => setPreview({ busy: false, data: d }),
      (e: unknown) => setPreview(p => ({ ...p, busy: false, error: failure(e) })),
    );
  };
  const confirm = async () => {
    const d = preview.data;
    if (!d) return;
    await confirmer.run(async () => {
      try {
        status.set(await apiSend<InsightStatus>('POST', '/insight/consent', { tz, recipient: d.recipient, scope: d.scope }));
      } catch (e) {
        // The settings moved on since the preview: show the current one.
        if (e instanceof ApiFailure && e.code === 'stale') {
          loadPreview();
          throw new ApiFailure(e.status, e.code, t('settings.insight.stale'));
        }
        throw e;
      }
    });
  };
  const deleteData = async () => {
    await deleter.run(async () => {
      try {
        status.set(await apiSend<InsightStatus>('DELETE', '/insight/data', undefined, { tz }));
      } catch (e) {
        // A report being generated would write new results.
        if (e instanceof ApiFailure && e.code === 'busy') throw new ApiFailure(e.status, e.code, t('settings.insight.deleteBusy'));
        throw e;
      }
      setAskDelete(false);
      setDeleted(true);
    });
  };
  const submit = async () => {
    if (sampleInvalid) return saver.fail(t('settings.insight.sampleInvalid'));
    await saver.run(async () => {
      await save({
        insight_enabled: String(enabled),
        insight_sample: all ? 'all' : String(n),
        insight_provider: provider,
        insight_review_model: model,
        insight_review_effort: effort,
      });
      // The recipient or the scope may have changed: what the preview showed,
      // and whether it was confirmed, are recomputed.
      setPreview({ busy: false });
      status.retry();
    });
  };

  return (
    <section className="settings-section" data-section="insight">
      <h2>{t('settings.insight.title')}</h2>
      <div className="explain">
        <p>{t('settings.insight.what')}</p>
        <p>{t('settings.insight.sent')}</p>
        <p>{t('settings.insight.whom')}</p>
      </div>

      {analysisOn && consent && !consent.ok && (
        <p className="notice" role="alert" data-testid="consent-alert">
          <i className="dot" aria-hidden="true" />
          {t('settings.insight.consentStale', { recipient: recipientOf(consent.recipient), scope: t(consent.scope === 'all' ? 'settings.insight.scopeAll' : 'settings.insight.scopeSample') })}
        </p>
      )}

      <div className="preview-block">
        <button type="button" className="btn" onClick={() => loadPreview()} disabled={preview.busy} data-testid="show-preview">
          {preview.busy && !preview.data ? t('sessions.loading') : t('settings.insight.preview')}
        </button>
        {preview.error && (
          <span className="save-error" role="alert">
            {t('settings.failed', { reason: preview.error })}
          </span>
        )}
        {preview.data && (
          <div className="preview" data-testid="preview">
            <p className="sub">
              {t('settings.insight.previewList', {
                n: preview.data.sessions.length,
                count: fmtInt(preview.data.sessions.length),
                recipient: recipientOf(preview.data.recipient),
              })}
            </p>
            <div className="table-wrap preview-sessions">
              <table className="compact" data-testid="preview-sessions">
                <thead>
                  <tr>
                    <th>{t('settings.insight.col.session')}</th>
                    <th className="text">{t('settings.insight.col.agent')}</th>
                    <th className="text">{t('settings.insight.col.project')}</th>
                    <th>{t('settings.insight.col.chars')}</th>
                  </tr>
                </thead>
                <tbody>
                  {preview.data.sessions.map(x => {
                    const shown = x.session_id === preview.data!.session_id;
                    return (
                      <tr
                        key={x.session_id}
                        data-session={x.session_id}
                        tabIndex={0}
                        className={shown ? 'clickable selected-row' : 'clickable'}
                        aria-current={shown || undefined}
                        onClick={() => loadPreview(x.session_id)}
                        onKeyDown={e => {
                          if (e.key === 'Enter' || e.key === ' ') {
                            e.preventDefault();
                            loadPreview(x.session_id);
                          }
                        }}
                      >
                        <td className="name">{x.title || t('sessions.untitled')}</td>
                        <td className="text">{t('agent.' + x.agent)}</td>
                        <td className="text">{x.project || <span className="muted">{t('settings.insight.noProject')}</span>}</td>
                        <td>{x.cached ? <span className="muted">{t('settings.insight.cached')}</span> : fmtInt(x.chars)}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
            <p className="sub">
              {t('settings.insight.previewMeta', {
                recipient: recipientOf(preview.data.recipient),
                title: preview.data.title || t('sessions.untitled'),
                n: preview.data.redacted,
                redacted: preview.data.redacted,
              })}
            </p>
            <pre className="digest">{preview.data.digest}</pre>
            <div className="section-actions">
              {consent?.ok && consent.recipient === preview.data.recipient && consent.scope === preview.data.scope ? (
                <span className="save-ok" data-testid="consent-ok">
                  {t('settings.insight.consented', { recipient: recipientOf(preview.data.recipient) })}
                </span>
              ) : (
                <button type="button" className="btn primary" onClick={confirm} disabled={confirmer.state.kind === 'saving'} data-testid="confirm-send">
                  {t('settings.insight.confirm', { recipient: recipientOf(preview.data.recipient) })}
                </button>
              )}
              <SaveStatus state={confirmer.state.kind === 'saved' ? { kind: 'idle' } : confirmer.state} />
            </div>
            <p className="help">{t('settings.insight.confirmHelp')}</p>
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
            <Select
              id="set-scope"
              testId="insight-scope"
              value={all ? 'all' : 'sample'}
              onChange={v => setAll(v === 'all')}
              options={[
                { value: 'all', label: t('settings.insight.scopeAll') },
                { value: 'sample', label: t('settings.insight.scopeSample') },
              ]}
            />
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
          <Select
            id="set-provider"
            testId="insight-provider"
            value={provider}
            onChange={v => {
              setPicked(v);
              // Model names and efforts belong to one command line.
              setModel('');
              setEffort('');
            }}
            options={['codex', 'claude'].map(cli => {
              const missing = !!(status.data && !found(cli));
              return { value: cli, label: missing ? t('settings.insight.providerMissing', { cli }) : cli, muted: missing };
            })}
          />
          <p className="help">{t('settings.insight.providerHelp', { vendor: vendorOf(provider) })}</p>
        </div>
        <label htmlFor="set-model">{t('settings.insight.model')}</label>
        <div>
          <Select
            id="set-model"
            testId="insight-model"
            value={model}
            onChange={setModel}
            options={[{ value: '', label: byDefault(cli?.default_model) }, ...models.map(m => ({ value: m, label: m }))]}
          />
          <p className="help">{t('settings.insight.modelHelp')}</p>
        </div>
        <label htmlFor="set-effort">{t('settings.insight.effort')}</label>
        <div>
          <Select
            id="set-effort"
            testId="insight-effort"
            value={effort}
            onChange={setEffort}
            options={[{ value: '', label: byDefault(cli?.default_effort) }, ...efforts.map(v => ({ value: v, label: v }))]}
          />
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

      {stored && (stored.reports + stored.reviews > 0 || deleted) && (
        <div className="form-grid" data-testid="insight-stored">
          <span className="label">{t('settings.insight.stored')}</span>
          {stored.reports + stored.reviews === 0 ? (
            <span role="status">{t('settings.insight.deleted')}</span>
          ) : (
            <div>
              <span>{t('settings.insight.storedCounts', { reports: fmtInt(stored.reports), reviews: fmtInt(stored.reviews) })}</span>
              <p className="help">{t(analysisOn ? 'settings.insight.storedHelp' : 'settings.insight.storedOffHelp')}</p>
              <div className="section-actions">
                {askDelete ? (
                  <>
                    <span>{t('settings.insight.deleteAsk')}</span>
                    <button type="button" className="btn" onClick={deleteData} disabled={deleter.state.kind === 'saving'} data-testid="delete-insight-confirm">
                      {t('settings.insight.deleteYes')}
                    </button>
                    <button type="button" className="btn plain" onClick={() => setAskDelete(false)}>
                      {t('action.cancel')}
                    </button>
                  </>
                ) : (
                  <button type="button" className="btn" onClick={() => setAskDelete(true)} data-testid="delete-insight">
                    {t('settings.insight.delete')}
                  </button>
                )}
                {deleter.state.kind === 'failed' && <SaveStatus state={deleter.state} />}
              </div>
            </div>
          )}
        </div>
      )}
    </section>
  );
}
