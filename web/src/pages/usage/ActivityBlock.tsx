import { useMemo, useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { useResource } from '../../app/useResource';
import { ACTIVITY_FILLS, ActivityHeatmap } from '../../charts/ActivityHeatmap';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Segmented } from '../../components/controls';
import { ChartSkeleton } from '../../components/Skeleton';
import { apiGet, type Params } from '../../lib/api';
import type { Series } from '../../lib/api-types';
import { fmtDay, fmtDayWeek, fmtFullDay, fmtFullDayWeek, fmtInt, fmtMonth, fmtTok, fmtTokTick, type Lang } from '../../lib/format';
import { dayKey, timeZone } from '../../lib/time';
import { EmptyState } from '../EmptyState';
import { activitySpan, buildActivity, type ActivityLevel } from './activity';
import { colorsFor } from './colors';
import { dimName } from './measures';
import { Num, Nums, StatBlock } from './StatBlock';

type ActivityMode = 'daily' | 'weekly' | 'cumulative';
const MODES: readonly ActivityMode[] = ['daily', 'weekly', 'cumulative'];
const SCALE_LEVELS: readonly ActivityLevel[] = [0, 1, 2, 3, 4, 5];

function fmtDateInYear(ts: number, nowYear: number, lang: Lang): string {
  return new Date(ts).getFullYear() === nowYear ? fmtDay(ts, lang) : fmtFullDay(ts, lang);
}

function fmtDayWeekInYear(ts: number, nowYear: number, lang: Lang): string {
  return new Date(ts).getFullYear() === nowYear ? fmtDayWeek(ts, lang) : fmtFullDayWeek(ts, lang);
}

/**
 * Trailing-year token activity (usage-redesign.md §5.2): fixed 53-week horizon
 * independent of the page's top time range, following the four scope filters.
 * Switches between a daily calendar heatmap, weekly bars, and a cumulative curve.
 */
export function ActivityBlock({ scope, update }: { scope: Params; update: Update }) {
  const { t, lang } = useI18n();
  const [mode, setMode] = useState<ActivityMode>('daily');
  const todayKey = dayKey(Date.now());
  const span = useMemo(() => activitySpan(), [todayKey]);

  const params: Params = {
    from: span.from,
    to: span.to,
    agent: scope.agent,
    origin: scope.origin,
    model: scope.model,
    project_id: scope.project_id,
    measure: 'tokens',
    group: 'agent',
    bucket: 'day',
    tz: timeZone(),
  };
  const res = useResource<Series>('activity' + JSON.stringify(params), s => apiGet<Series>('/usage/series', params, s));
  const act = useMemo(() => (res.data ? buildActivity(res.data, span) : null), [res.data, span]);

  const openDay = (key: string) => update({ page: 'sessions', day: key, session: '' }, { push: true });

  const tools = (
    <Segmented
      label={t('stats.activity.view')}
      value={mode}
      onChange={setMode}
      options={MODES.map(m => ({ value: m, label: t('stats.activity.' + m) }))}
    />
  );

  return (
    <StatBlock id="activity" title={t('stats.activity.title')} note={t('stats.activity.note')} tools={tools} wide>
      <Block res={res} what={t('block.activity')} skeleton={<ChartSkeleton height={160} />} minHeight={210}>
        {() => {
          const { days, weeks, cumulative, months, summary, seriesKeys } = act!;
          if (!summary.totalTokens) return <EmptyState>{t('stats.activity.none')}</EmptyState>;

          const nowYear = new Date().getFullYear();
          const colorOf = colorsFor('agent', seriesKeys);
          const nameOf = (k: string, fallback: string) => dimName('agent', k, fallback, t);
          const multiAgent = seriesKeys.length > 1;

          // Month tick indices for Weekly (by week column) and Cumulative (by day index).
          const weekMonthMap = new Map(months.map(m => [m.col, m.ts]));
          const weekTicks = months.map(m => m.col);
          const dayMonthMap = new Map(months.map(m => [m.dayIndex, m.ts]));
          const dayTicks = months.map(m => m.dayIndex);

          const weeklySeries: ChartSeries[] = [
            { key: 'tokens', name: t('measure.tokens'), color: 'var(--s1)', values: weeks.map(w => w.total) },
          ];
          const cumulativeSeries: ChartSeries[] = [
            { key: 'cumulative', name: t('stats.activity.cumulative'), color: 'var(--s1)', values: cumulative },
          ];

          const scaleLegend =
            mode === 'daily' ? (
              <div className="activity-scale" aria-hidden="true">
                <span>{t('stats.activity.less')}</span>
                {SCALE_LEVELS.map(lvl => (
                  <i key={lvl} style={{ background: ACTIVITY_FILLS[lvl] }} />
                ))}
                <span>{t('stats.activity.more')}</span>
              </div>
            ) : undefined;

          return (
            <>
              <Nums legend={scaleLegend}>
                <Num testId="activity-total" label={t('stats.activity.total')} value={fmtTok(summary.totalTokens)} />
                <Num
                  testId="activity-days"
                  label={t('stats.activity.activeDays')}
                  value={fmtInt(summary.activeDays)}
                  sub={t('stats.activity.ofDays', { total: fmtInt(summary.totalDays) })}
                />
                <Num testId="activity-avg" label={t('stats.activity.dailyAvg')} value={fmtTok(summary.avgActiveDay)} />
              </Nums>
              {mode === 'daily' ? (
                <ActivityHeatmap
                  days={days}
                  cols={weeks.length}
                  months={months}
                  agentName={nameOf}
                  agentColor={colorOf}
                  multiAgent={multiAgent}
                  ariaLabel={t('stats.activity.dailyAria', { n: days.length })}
                  onPick={openDay}
                  lang={lang}
                  t={t}
                />
              ) : mode === 'weekly' ? (
                <Chart
                  key="weekly"
                  buckets={weeks.map(w => w.startTs)}
                  bucket="week"
                  series={weeklySeries}
                  line={false}
                  integer
                  height={180}
                  fmt={fmtTok}
                  tick={fmtTokTick}
                  xTicks={weekTicks}
                  xLabel={i => fmtMonth(weekMonthMap.get(i) ?? weeks[i]!.startTs, lang)}
                  tipTitle={i => {
                    const w = weeks[i]!;
                    return `${fmtDateInYear(w.startTs, nowYear, lang)} – ${fmtDateInYear(w.endTs, nowYear, lang)}`;
                  }}
                  tipExtra={i => {
                    const w = weeks[i]!;
                    if (!w.total) return null;
                    return <div className="tip-note">{t('stats.activity.weekActive', { n: w.activeDays })}</div>;
                  }}
                  gapTip={t('stats.activity.weekNone')}
                  ariaLabel={t('stats.activity.weeklyAria', { n: weeks.length })}
                  lang={lang}
                  t={t}
                />
              ) : (
                <Chart
                  key="cumulative"
                  buckets={days.map(d => d.ts)}
                  bucket="day"
                  series={cumulativeSeries}
                  line
                  area
                  endLabels={false}
                  integer
                  height={180}
                  fmt={fmtTok}
                  tick={fmtTokTick}
                  xTicks={dayTicks}
                  xLabel={i => fmtMonth(dayMonthMap.get(i) ?? days[i]!.ts, lang)}
                  tipTitle={i => fmtDayWeekInYear(days[i]!.ts, nowYear, lang)}
                  tipExtra={i => {
                    const delta = days[i]!.total;
                    return (
                      <div className="tip-note">
                        {delta > 0 ? t('stats.activity.dayAdded', { n: fmtTok(delta) }) : t('chart.noUsageDay')}
                      </div>
                    );
                  }}
                  ariaLabel={t('stats.activity.cumulativeAria', { n: days.length })}
                  onPick={i => openDay(days[i]!.key)}
                  lang={lang}
                  t={t}
                />
              )}
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
