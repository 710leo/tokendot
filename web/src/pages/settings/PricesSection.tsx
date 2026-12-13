import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { TableSkeleton } from '../../components/Skeleton';
import { apiGet, apiSend } from '../../lib/api';
import type { Price } from '../../lib/api-types';
import { SaveStatus, useSave } from './Saving';
import { Segmented } from '../../components/controls';
import { usedPrices } from '../../lib/pricing';

const FIELDS = ['input', 'output', 'cache_read', 'cache_write_5m', 'cache_write_1h'] as const;
type Field = (typeof FIELDS)[number];
/** Rendering hundreds of rows helps nobody; the filter narrows them. */
const MAX_ROWS = 100;

function fmtPrice(v: number): string {
  return String(+v.toFixed(4));
}

/** The merged price list, with per-row overrides and a refresh of the built-in list. */
export function PricesSection() {
  const { t } = useI18n();
  const prices = useResource<Price[]>('pricing', s => apiGet('/pricing', undefined, s));
  // Names as they appear in the data; without them only the whole list can be shown.
  const models = useResource<string[]>('models', s => apiGet('/models', undefined, s));
  const [scope, setScope] = useState<'used' | 'all'>('used');
  const [filter, setFilter] = useState('');
  const [editing, setEditing] = useState<{ model: string; values: Record<Field, string> } | null>(null);
  const row = useSave();
  const refresh = useSave();

  const startEdit = (model: string, p: Price | null) => {
    row.reset();
    setEditing({ model, values: Object.fromEntries(FIELDS.map(f => [f, p ? fmtPrice(p[f]) : ''])) as Record<Field, string> });
  };
  const saveEdit = async () => {
    if (!editing) return;
    const body: Record<string, number> = {};
    for (const f of FIELDS) {
      const raw = editing.values[f].trim();
      const v = Number(raw);
      if (raw === '' || !Number.isFinite(v) || v < 0) return row.fail(t('settings.prices.invalid', { field: t('settings.prices.col.' + f) }));
      body[f] = v;
    }
    const r = await row.run(() => apiSend<Price[]>('PUT', '/pricing/' + encodeURIComponent(editing.model), body));
    if (r) {
      prices.set(r);
      setEditing(null);
    }
  };
  const removeOverride = async (model: string) => {
    const r = await row.run(() => apiSend<Price[]>('DELETE', '/pricing/' + encodeURIComponent(model)));
    if (r) prices.set(r);
  };
  const doRefresh = async () => {
    const r = await refresh.run(() => apiSend<Price[]>('POST', '/pricing/refresh', {}));
    if (r) prices.set(r);
  };

  return (
    <section className="settings-section" data-section="prices">
      <h2>{t('settings.prices.title')}</h2>
      <p className="sub">{t('settings.prices.body')}</p>
      <div className="prices-tools">
        <input
          type="search"
          data-testid="price-filter"
          value={filter}
          placeholder={t('settings.prices.filter')}
          aria-label={t('settings.prices.filter')}
          onChange={e => setFilter(e.target.value)}
        />
        <div className="section-actions">
          <button type="button" className="btn" onClick={doRefresh} disabled={refresh.state.kind === 'saving'} data-testid="price-refresh">
            {refresh.state.kind === 'saving' ? t('settings.prices.refreshing') : t('settings.prices.refresh')}
          </button>
          <SaveStatus state={refresh.state} />
        </div>
      </div>
      <p className="help">{t('settings.prices.refreshHelp')}</p>
      <Block res={prices} what={t('block.prices')} skeleton={<TableSkeleton rows={6} cols={8} />} minHeight={120}>
        {list => {
          const used = models.data ? usedPrices(models.data, list) : null;
          const showAll = scope === 'all' || !used;
          const q = filter.trim().toLowerCase();
          const match = (m: string) => !q || m.toLowerCase().includes(q);
          // Models in the data that nothing prices come first: they are why costs are missing.
          const rows: { model: string; price: Price | null }[] = [
            ...(used?.unpriced ?? []).filter(match).map(model => ({ model, price: null })),
            ...(showAll ? list : used!.rows).filter(p => match(p.model)).map(p => ({ model: p.model, price: p })),
          ];
          const usedCount = used ? used.rows.length + used.unpriced.length : 0;
          return (
            <>
              {used && (
                <div className="price-scope">
                  <Segmented
                    label={t('settings.prices.show')}
                    value={scope}
                    onChange={setScope}
                    options={[
                      { value: 'used' as const, label: t('settings.prices.used', { n: usedCount }) },
                      { value: 'all' as const, label: t('settings.prices.all', { n: list.length }) },
                    ]}
                  />
                </div>
              )}
              <div className="table-wrap">
                <table className="compact prices" data-testid="prices-table">
                  <thead>
                    <tr>
                      <th>{t('group.model')}</th>
                      {FIELDS.map(f => (
                        <th key={f}>{t('settings.prices.col.' + f)}</th>
                      ))}
                      <th className="text">{t('settings.prices.col.source')}</th>
                      <th />
                    </tr>
                  </thead>
                  <tbody>
                    {rows.slice(0, MAX_ROWS).map(({ model, price: p }) =>
                      editing?.model === model ? (
                        <tr key={model} data-model={model} className="editing">
                          <td className="name">{model}</td>
                          {FIELDS.map(f => (
                            <td key={f}>
                              <input
                                className="price-input"
                                inputMode="decimal"
                                data-field={f}
                                aria-label={`${model} ${t('settings.prices.col.' + f)}`}
                                value={editing.values[f]}
                                onChange={e => setEditing({ ...editing, values: { ...editing.values, [f]: e.target.value } })}
                              />
                            </td>
                          ))}
                          <td />
                          <td>
                            <span className="row-actions">
                              <button type="button" className="btn primary" onClick={saveEdit} disabled={row.state.kind === 'saving'}>
                                {t('settings.save')}
                              </button>
                              <button type="button" className="btn plain" onClick={() => setEditing(null)}>
                                {t('action.cancel')}
                              </button>
                            </span>
                          </td>
                        </tr>
                      ) : p ? (
                        <tr key={model} data-model={model}>
                          <td className="name">{model}</td>
                          {FIELDS.map(f => (
                            <td key={f}>{fmtPrice(p[f])}</td>
                          ))}
                          <td className="text">{p.source === 'user' ? t('settings.prices.user') : <span className="muted">{t(p.source === 'refreshed' ? 'settings.prices.refreshed' : 'settings.prices.builtin')}</span>}</td>
                          <td>
                            <span className="row-actions">
                              <button type="button" className="btn plain" onClick={() => startEdit(model, p)} disabled={!!editing}>
                                {t('settings.prices.edit')}
                              </button>
                              {p.source === 'user' && (
                                <button type="button" className="btn plain" onClick={() => removeOverride(model)} disabled={!!editing}>
                                  {t('settings.prices.reset')}
                                </button>
                              )}
                            </span>
                          </td>
                        </tr>
                      ) : (
                        <tr key={model} data-model={model} data-unpriced="true">
                          <td className="name">{model}</td>
                          {FIELDS.map(f => (
                            <td key={f} />
                          ))}
                          <td className="text">
                            <span className="flag" title={t('settings.prices.noPriceNote')}>
                              <i className="dot" aria-hidden="true" />
                              {t('settings.prices.noPrice')}
                            </span>
                          </td>
                          <td>
                            <span className="row-actions">
                              <button type="button" className="btn plain" onClick={() => startEdit(model, null)} disabled={!!editing}>
                                {t('settings.prices.add')}
                              </button>
                            </span>
                          </td>
                        </tr>
                      ),
                    )}
                  </tbody>
                </table>
              </div>
              {rows.some(r => !r.price) && <p className="foot-note">{t('settings.prices.noPriceNote')}</p>}
              {rows.length > MAX_ROWS && <p className="foot-note">{t('settings.prices.more', { n: MAX_ROWS, total: rows.length })}</p>}
              {rows.length === 0 && <p className="muted section-empty">{t('settings.prices.none')}</p>}
              <div className="section-actions">
                <SaveStatus state={row.state} />
              </div>
            </>
          );
        }}
      </Block>
    </section>
  );
}
