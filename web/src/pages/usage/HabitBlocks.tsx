// The blocks drawn from GET /stats/habits: four of the findings page's
// detectors, window by window. Both follow only the Agent and project filters.
import type { ReactNode } from 'react';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import type { Resource } from '../../app/useResource';
import { Chart, type ChartSeries } from '../../charts/Chart';
import { Block } from '../../components/Block';
import { Dot } from '../../components/controls';
import { ChartSkeleton } from '../../components/Skeleton';
import type { HabitWindow, Habits } from '../../lib/api-types';
import { fmtShare } from '../../lib/findings';
import { fmtCountTick, fmtDay, fmtInt } from '../../lib/format';
import { EmptyState } from '../EmptyState';
import { FindingLinks } from './FindingLinks';
import { Num, Nums, StatBlock } from './StatBlock';

const COLORS = ['var(--s1)', 'var(--s2)'] as const;

interface Props {
  res: Resource<Habits>;
  /** A model or origin filter is set, which these blocks do not follow. */
  ignored: boolean;
  update: Update;
}

/** Labels under the windows: each one's first day, every other one when there are many. */
function windowTicks(n: number): number[] {
  const step = n > 6 ? 2 : 1;
  return Array.from({ length: n }, (_, i) => i).filter(i => (n - 1 - i) % step === 0);
}

/**
 * Lines over the windows, or nothing when there is one window: then the
 * numbers above say it all. The tooltip names the window and its counts.
 */
function WindowChart({ windows, series, integer, fmt, tick, extra, title }: {
  windows: HabitWindow[];
  series: ChartSeries[];
  integer: boolean;
  fmt: (v: number) => string;
  tick: (v: number) => string;
  extra: (w: HabitWindow) => ReactNode;
  title: string;
}) {
  const { t, lang } = useI18n();
  if (windows.length < 2) return null;
  return (
    <>
      <Chart
        buckets={windows.map(w => w.from)}
        bucket="week"
        series={series}
        line
        integer={integer}
        height={180}
        endLabels={false}
        fmt={fmt}
        tick={tick}
        xTicks={windowTicks(windows.length)}
        tipTitle={i => t('stats.habits.window', { from: fmtDay(windows[i]!.from, lang), to: fmtDay(windows[i]!.to - 1, lang) })}
        tipExtra={i => extra(windows[i]!)}
        gapTip={t('stats.habits.gap')}
        ariaLabel={t('stats.habits.aria', { title, n: windows.length })}
        lang={lang}
        t={t}
      />
      <div className="legend line-legend">
        {series.map(x => (
          <span key={x.key}>
            <Dot color={x.color} />
            {x.name}
          </span>
        ))}
      </div>
    </>
  );
}

function FilterNote({ ignored }: { ignored: boolean }) {
  const { t } = useI18n();
  return ignored ? (
    <p className="block-flag" data-testid="habits-filter">
      {t('stats.habits.filterNote')}
    </p>
  ) : null;
}

/** Edits left unchecked and openers without a pointer to the problem: lower is better for both. */
export function HabitsBlock({ res, ignored, update }: Props) {
  const { t } = useI18n();
  return (
    <StatBlock id="habits" title={t('stats.habits.title')} note={t('stats.habits.note')}>
      <Block res={res} what={t('block.habits')} skeleton={<ChartSkeleton height={180} />} minHeight={240}>
        {({ windows }) => {
          const last = windows[windows.length - 1];
          if (!last || windows.every(w => !w.sessions)) return <EmptyState>{t('stats.habits.none')}</EmptyState>;
          const series: ChartSeries[] = [
            { key: 'unverified', name: t('stats.habits.unverified'), color: COLORS[0], values: windows.map(w => w.unverified_share) },
            { key: 'unanchored', name: t('stats.habits.unanchored'), color: COLORS[1], values: windows.map(w => w.unanchored_share) },
          ];
          return (
            <>
              <Nums>
                <Num
                  testId="habit-unverified"
                  label={t('stats.habits.unverified')}
                  value={fmtShare(last.unverified_share)}
                  sub={t('stats.habits.of', { part: fmtInt(last.unverified_edits), whole: fmtInt(last.edit_sessions) })}
                  title={last.unverified_share == null ? t('stats.habits.noEdits') : undefined}
                />
                <Num
                  testId="habit-unanchored"
                  label={t('stats.habits.unanchored')}
                  value={fmtShare(last.unanchored_share)}
                  sub={t('stats.habits.of', { part: fmtInt(last.unanchored), whole: fmtInt(last.openers) })}
                  title={last.unanchored_share == null ? t('stats.habits.noOpeners') : undefined}
                />
              </Nums>
              <FilterNote ignored={ignored} />
              <FindingLinks block="habits" update={update} />
              <WindowChart
                windows={windows}
                series={series}
                integer={false}
                fmt={fmtShare}
                tick={v => v + '%'}
                title={t('stats.habits.title')}
                extra={w => (
                  <>
                    <div className="tip-note">{t('stats.habits.editsOf', { n: w.edit_sessions, part: fmtInt(w.unverified_edits), whole: fmtInt(w.edit_sessions) })}</div>
                    <div className="tip-note">{t('stats.habits.openersOf', { n: w.openers, part: fmtInt(w.unanchored), whole: fmtInt(w.openers) })}</div>
                  </>
                )}
              />
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}

/** Sessions long enough to be compacted twice, and sessions far longer than usual. */
export function PressureBlock({ res, ignored, update }: Props) {
  const { t } = useI18n();
  return (
    <StatBlock id="pressure" title={t('stats.pressure.title')} note={t('stats.pressure.note')}>
      <Block res={res} what={t('block.habits')} skeleton={<ChartSkeleton height={180} />} minHeight={240}>
        {({ windows }) => {
          const last = windows[windows.length - 1];
          if (!last || windows.every(w => !w.sessions)) return <EmptyState>{t('stats.habits.none')}</EmptyState>;
          const series: ChartSeries[] = [
            { key: 'pressure', name: t('stats.pressure.compacted'), color: COLORS[0], values: windows.map(w => w.pressure_sessions) },
            { key: 'long', name: t('stats.pressure.long'), color: COLORS[1], values: windows.map(w => w.long_sessions) },
          ];
          return (
            <>
              <Nums>
                <Num testId="pressure-compacted" label={t('stats.pressure.compacted')} value={fmtInt(last.pressure_sessions)} sub={t('stats.pressure.ofSessions', { n: last.sessions, count: fmtInt(last.sessions) })} />
                <Num testId="pressure-long" label={t('stats.pressure.long')} value={fmtInt(last.long_sessions)} title={t('stats.pressure.threshold', { n: fmtInt(last.long_threshold) })} />
              </Nums>
              <FilterNote ignored={ignored} />
              <FindingLinks block="pressure" update={update} />
              <WindowChart
                windows={windows}
                series={series}
                integer
                fmt={fmtInt}
                tick={fmtCountTick}
                title={t('stats.pressure.title')}
                extra={w => (
                  <>
                    <div className="tip-note">{t('stats.pressure.ofSessions', { n: w.sessions, count: fmtInt(w.sessions) })}</div>
                    <div className="tip-note">{t('stats.pressure.threshold', { n: fmtInt(w.long_threshold) })}</div>
                  </>
                )}
              />
            </>
          );
        }}
      </Block>
    </StatBlock>
  );
}
