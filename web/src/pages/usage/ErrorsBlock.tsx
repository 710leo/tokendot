import { useEffect, useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Dot } from '../../components/controls';
import { ChartSkeleton, LinesSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import { MIN_RATE_SAMPLES, type Bucket, type ErrorSeries, type ErrorSpans, type ErrorStats } from '../../lib/api-types';
import { OTHER_KEY } from '../../lib/colors';
import { delta } from '../../lib/delta';
import { fmtCountTick, fmtInt, fmtPct, fmtRate } from '../../lib/format';
import { bucketSessions } from '../../lib/hash';
import { timeZone } from '../../lib/time';
import { ErrorList, groupLabel } from './ErrorList';
import { EmptyState } from '../EmptyState';
import { colorsFor } from './colors';
import { FindingLinks } from './FindingLinks';
import { Num, Nums, StatBlock } from './StatBlock';

/** Failures listed for one group in the main window; the rest are counted. */
const LIST_LIMIT = 20;

/**
 * What kinds of error happen and how often: the API error rate and the tool
 * failure rate, the failures over time stacked by group (the tray panel's
 * groups), then the groups themselves. A group opens its latest failures in
 * place, each one's whole text a click away, and its session a link.
 */
export function ErrorsBlock({ scope, bucket, canCompare, range, update, onOpenSession }: {
  scope: Params;
  bucket: Bucket;
  canCompare: boolean;
  range: string;
  update: Update;
  onOpenSession: (id: string) => void;
}) {
  const { t, lang } = useI18n();
  const params: Params = { ...scope, bucket, tz: timeZone() };
  // The filters, not the period: a range of hours rolls its period forward while a group is open.
  const filterKey = [scope.agent, scope.origin, scope.model, scope.project_id].join('|');
  const res = useResource<ErrorStats & { bucket: Bucket }>('errorstats' + JSON.stringify(params), s =>
    apiGet<ErrorStats>('/stats/errors', params, s).then(d => ({ ...d, bucket })),
  );
  // The open group belongs to the filters it was picked under; a group gone from the data shows nothing.
  const [picked, setPicked] = useState<string | null>(null);
  useEffect(() => setPicked(null), [filterKey]);
  const codexOnly = scope.agent === 'codex';
  const apiErrorsUnavailable = codexOnly || scope.agent === 'agy' || res.data?.current.api_errors === null;
  const apiErrorNote = t(codexOnly ? 'stats.errors.noApi' : 'stats.errors.apiUnavailable');
  const pickBucket = (i: number) => {
    const ts = res.data?.buckets[i];
    if (ts != null) update(bucketSessions(ts, res.data!.bucket), { push: true });
  };
  const name = (g: Pick<ErrorSeries, 'key' | 'type' | 'name'>) => (g.key === OTHER_KEY ? t('group.other') : groupLabel(g, t));

  return (
    <StatBlock id="errors" title={t('stats.errors.title')} note={t('stats.errors.note') + (apiErrorsUnavailable ? ' ' + (codexOnly ? t('stats.errors.codexNote') : apiErrorNote) : '')}>
      <Block res={res} what={t('block.errorStats')} skeleton={<ChartSkeleton height={180} />} minHeight={260}>
        {data => {
          const cur = data.current, prev = data.previous;
          const color = colorsFor('error', data.series.map(x => x.key));
          const series: ChartSeries[] = data.series.map(x => ({ key: x.key, name: name(x), color: color(x.key), values: x.values }));
          const total = data.series.reduce((a, x) => a + x.total, 0);
          const group = data.series.find(x => x.key === picked && x.key !== OTHER_KEY);
          return (
            <>
              <Nums>
                <Num
                  testId="api-error-rate"
                  label={t('stats.errors.apiRate')}
                  value={fmtRate(cur.api_error_rate)}
                  title={cur.api_error_rate == null ? (apiErrorsUnavailable ? apiErrorNote : t('stats.errors.fewRequests', { n: MIN_RATE_SAMPLES })) : undefined}
                  delta={canCompare ? delta(cur.api_error_rate, prev.api_error_rate, { polarity: true, kind: 'points' }, t) : null}
                  range={range}
                />
                <Num
                  testId="tool-failure-rate"
                  label={t('stats.errors.toolRate')}
                  value={fmtRate(cur.tool_failure_rate)}
                  title={cur.tool_failure_rate == null ? t('heads.why.fewTools', { n: MIN_RATE_SAMPLES }) : undefined}
                  delta={canCompare ? delta(cur.tool_failure_rate, prev.tool_failure_rate, { polarity: true, kind: 'points' }, t) : null}
                  range={range}
                />
              </Nums>
              <FindingLinks block="errors" update={update} />
              {total ? (
                <>
                  <Chart
                    buckets={data.buckets}
                    bucket={data.bucket}
                    series={series}
                    line={false}
                    integer
                    height={180}
                    fmt={fmtInt}
                    tick={fmtCountTick}
                    ariaLabel={t(data.bucket === 'day' ? 'chart.aria' : 'chart.ariaSlots', { title: t('stats.errors.chartTitle'), n: data.buckets.length })}
                    onPick={pickBucket}
                    lang={lang}
                    t={t}
                  />
                  <ul className="err-groups" data-testid="error-groups">
                    {data.series.map(x => {
                      const other = x.key === OTHER_KEY;
                      const kind = x.type === 'llm' ? t('span.llm') : x.type === 'tool' ? t('toolKind.' + x.kind) : '';
                      const cells = (
                        <>
                          <span className="ident">
                            <Dot color={color(x.key)} />
                            <span className="err-name">{name(x)}</span>
                          </span>
                          <span className="muted err-kind">{kind}</span>
                          <span className="err-count">{fmtInt(x.total)}</span>
                          <span className="muted err-share">{fmtPct(x.total, total)}</span>
                        </>
                      );
                      return (
                        <li key={x.key} data-key={x.key}>
                          {other ? (
                            <div className="err-group" title={data.other?.join(', ')}>
                              {cells}
                              <span />
                            </div>
                          ) : (
                            <button type="button" className="err-group" aria-expanded={picked === x.key} onClick={() => setPicked(picked === x.key ? null : x.key)}>
                              {cells}
                              <span className={picked === x.key ? 'chev down' : 'chev'} aria-hidden="true">
                                ›
                              </span>
                            </button>
                          )}
                        </li>
                      );
                    })}
                  </ul>
                  {group && <ErrorPanel key={group.key} scope={scope} group={group} label={name(group)} onClose={() => setPicked(null)} onOpenSession={onOpenSession} />}
                </>
              ) : (
                <EmptyState>{t('stats.errors.none')}</EmptyState>
              )}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}

/** One group's latest failures in the scope, under the group list. */
function ErrorPanel({ scope, group, label, onClose, onOpenSession }: {
  scope: Params;
  group: ErrorSeries;
  label: string;
  onClose: () => void;
  onOpenSession: (id: string) => void;
}) {
  const { t } = useI18n();
  const res = useResource<ErrorSpans>('errorspans:' + group.key + JSON.stringify(scope), s => apiGet('/errors/spans', { ...scope, key: group.key, limit: LIST_LIMIT }, s));
  const title = group.type === 'llm' ? t('popover.errors.apiOf', { type: label }) : t('popover.errors.toolOf', { tool: group.name });
  return (
    <div className="err-panel" data-testid="error-panel" data-key={group.key}>
      <div className="err-panel-head">
        <h3>{title}</h3>
        <span className="muted">{fmtInt(res.data?.total ?? group.total)}</span>
        <button type="button" className="btn plain" onClick={onClose} data-testid="error-panel-close">
          {t('stats.errors.close')}
        </button>
      </div>
      <Block res={res} what={t('block.errors')} skeleton={<LinesSkeleton lines={6} />} minHeight={160}>
        {data => <ErrorList data={data} days empty={t('stats.errors.noneInGroup')} onOpenSession={onOpenSession} />}
      </Block>
    </div>
  );
}
