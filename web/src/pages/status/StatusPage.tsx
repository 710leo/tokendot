import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { LinesSkeleton, TableSkeleton } from '../../components/Skeleton';
import { apiGet } from '../../lib/api';
import type { ReconcileRow, Status, Tokens } from '../../lib/api-types';
import { fmtFullDateTime, fmtInt, fmtTok } from '../../lib/format';

const TOKEN_KEYS: (keyof Tokens)[] = ['input', 'output', 'cache_read', 'cache_write'];

/** Diagnostics: what was read, what failed, and how parsed usage compares with reported usage. */
export function StatusPage() {
  const { t } = useI18n();
  const status = useResource<Status>('status-page', s => apiGet('/status', undefined, s));
  const reconcile = useResource<ReconcileRow[]>('reconcile', s => apiGet('/reconcile', undefined, s));
  return (
    <>
      <div className="head">
        <h1 tabIndex={-1}>{t('nav.status')}</h1>
      </div>
      <Block res={status} what={t('block.status')} skeleton={<LinesSkeleton lines={5} />} minHeight={140}>
        {s => <StatusFacts s={s} />}
      </Block>
      <h2 className="section-title">{t('status.reconcile')}</h2>
      <p className="sub">{t('status.reconcileNote')}</p>
      <Block res={reconcile} what={t('block.reconcile')} skeleton={<TableSkeleton rows={8} cols={6} />} minHeight={120}>
        {rows => (rows.length === 0 ? <p className="muted section-empty">{t('status.reconcileEmpty')}</p> : <ReconcileTable rows={rows} />)}
      </Block>
    </>
  );
}

function StatusFacts({ s }: { s: Status }) {
  const { t, lang } = useI18n();
  const ig = s.ingest;
  return (
    <>
      <dl className="facts status-facts">
        <dt>{t('status.version')}</dt>
        <dd className="mono">{s.version}</dd>
        <dt>{t('status.db')}</dt>
        <dd className="mono">{s.db_path}</dd>
        <dt>{t('status.ingest')}</dt>
        <dd data-testid="status-ingest">
          {ig.state === 'backfill' ? t('status.backfill', { done: fmtInt(ig.files_done), total: fmtInt(ig.files_total) }) : t('status.idle', { total: fmtInt(ig.files_total) })}
        </dd>
        <dt>{t('status.lastSync')}</dt>
        <dd>{ig.last_sync_at ? fmtFullDateTime(ig.last_sync_at, lang) : '–'}</dd>
        <dt>{t('status.fileErrors')}</dt>
        <dd className={ig.file_errors ? 'bad-text' : undefined}>{fmtInt(ig.file_errors)}</dd>
        <dt>{t('status.retention')}</dt>
        <dd>{s.overview.retention_cutoff ? fmtFullDateTime(s.overview.retention_cutoff, lang) : t('status.retentionNone')}</dd>
      </dl>
      <h2 className="section-title">{t('status.agents')}</h2>
      {s.overview.agents.length === 0 ? (
        <p className="muted section-empty">{t('status.agentsEmpty')}</p>
      ) : (
        <div className="table-wrap">
          <table data-testid="agents-table">
            <thead>
              <tr>
                <th>{t('filter.agent')}</th>
                <th>{t('status.col.files')}</th>
                <th>{t('status.col.missing')}</th>
                <th>{t('status.col.fileErrors')}</th>
                <th>{t('status.col.sessions')}</th>
                <th>{t('usage.col.requests')}</th>
                <th>{t('status.col.first')}</th>
                <th>{t('status.col.last')}</th>
                <th className="text">{t('status.col.unknown')}</th>
              </tr>
            </thead>
            <tbody>
              {s.overview.agents.map(a => (
                <tr key={a.agent}>
                  <td className="name">{t('agent.' + a.agent)}</td>
                  <td>{fmtInt(a.files)}</td>
                  <td>{fmtInt(a.missing_files)}</td>
                  <td className={a.file_errors ? 'bad-text' : undefined}>{fmtInt(a.file_errors)}</td>
                  <td>{fmtInt(a.sessions)}</td>
                  <td>{fmtInt(a.requests)}</td>
                  <td className="muted">{a.first_ts ? fmtFullDateTime(a.first_ts, lang) : '–'}</td>
                  <td className="muted">{a.last_ts ? fmtFullDateTime(a.last_ts, lang) : '–'}</td>
                  <td className="text">
                    {a.unknown_types && Object.keys(a.unknown_types).length
                      ? Object.entries(a.unknown_types)
                          .map(([k, n]) => `${k} ×${n}`)
                          .join(', ')
                      : <span className="muted">–</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}

function ratio(parsed: number, reported: number): string {
  if (!reported) return '–';
  return ((parsed / reported) * 100).toFixed(1) + '%';
}

/** One row per model and token class; the model and session count head each group. */
function ReconcileTable({ rows }: { rows: ReconcileRow[] }) {
  const { t } = useI18n();
  return (
    <div className="table-wrap">
      <table data-testid="reconcile-table">
        <thead>
          <tr>
            <th>{t('group.model')}</th>
            <th>{t('status.col.sessions')}</th>
            <th className="text">{t('status.col.type')}</th>
            <th>{t('status.col.parsed')}</th>
            <th>{t('status.col.unrecorded')}</th>
            <th>{t('status.col.reported')}</th>
            <th>{t('status.col.ratio')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.flatMap(r =>
            TOKEN_KEYS.map((k, i) => (
              <tr key={r.model + k} className={i === TOKEN_KEYS.length - 1 ? undefined : 'grouped'}>
                <td className="name">{i === 0 ? r.model : ''}</td>
                <td>{i === 0 ? fmtInt(r.sessions) : ''}</td>
                <td className="text">{t('ttype.' + k)}</td>
                <td>{fmtTok(r.parsed[k])}</td>
                <td>{fmtTok(r.unrecorded[k])}</td>
                <td>{fmtTok(r.reported[k])}</td>
                <td>{ratio(r.parsed[k], r.reported[k])}</td>
              </tr>
            )),
          )}
        </tbody>
      </table>
    </div>
  );
}
