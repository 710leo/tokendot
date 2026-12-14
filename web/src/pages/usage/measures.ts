// Per-measure presentation: how values, ticks and deltas are written.
import type { DeltaRule } from '../../lib/delta';
import type { SpanRow } from '../../lib/api-types';
import { fmtCountTick, fmtInt, fmtLatency, fmtTok, fmtTokTick, fmtUSD, fmtUSDTick, type Translate } from '../../lib/format';
import type { HashState, Range, SpanBy, UsageGroup } from '../../lib/hash';
import type { UsageMeasure } from '../../lib/metrics';
import { OTHER_KEY } from '../../lib/colors';
import { calendarDays, customDays, customHasTime, customHours, isCalendarPreset, rangeHours } from '../../lib/time';

export interface MeasureView {
  fmt: (v: number) => string;
  tick: (v: number) => string;
  integer: boolean;
  rule: DeltaRule;
}

export function measureView(m: UsageMeasure, t: Translate): MeasureView {
  switch (m) {
    case 'cost':
      return { fmt: fmtUSD, tick: fmtUSDTick, integer: false, rule: { polarity: false, kind: 'ratio' } };
    case 'tokens':
      return { fmt: fmtTok, tick: fmtTokTick, integer: true, rule: { polarity: false, kind: 'ratio' } };
    case 'errors':
      return { fmt: fmtInt, tick: fmtCountTick, integer: true, rule: { polarity: true, kind: 'ratio' } };
    case 'latency':
      // Ticks are powers of ten on a log axis: "100 毫秒", "10 秒".
      return {
        fmt: v => fmtLatency(v, t),
        tick: v => (v < 1000 ? t('fmt.ms', { n: v }) : t('fmt.sec', { n: v / 1000 })),
        integer: false,
        rule: { polarity: true, kind: 'duration' },
      };
  }
}

/** "24 小时", "今天", "7 天", "自定义": a range as its button names it. */
export function rangeLabel(range: Range, t: Translate): string {
  if (range === 'custom') return t('usage.custom');
  if (range === 'today') return t('usage.shortcut.today');
  if (range === 'week') return t('usage.shortcut.thisWeek');
  const h = rangeHours(range);
  return h ? t('usage.hours', { n: h }) : t('usage.days', { n: range });
}

/** The length of a custom range ("9 小时", "7 天", "2 天 6 小时"), for comparison lines and picker previews. */
export function customPeriodLabel(from: string, to: string, t: Translate): string {
  if (!customHasTime(from, to)) return t('usage.days', { n: customDays(from, to) });
  const h = customHours(from, to);
  if (h < 48) return t('usage.hours', { n: h });
  const d = Math.floor(h / 24), r = h % 24;
  return r ? t('usage.dayHours', { days: t('usage.days', { n: d }), hours: t('usage.hours', { n: r }) }) : t('usage.days', { n: d });
}

/**
 * The length of the selected period, "24 小时" or "12 天", as the comparison
 * line names it. Today and this week compare with the days of equal number
 * before them, so they are named by their length too.
 */
export function periodLabel(s: Pick<HashState, 'range' | 'from' | 'to'>, t: Translate): string {
  if (s.range === 'custom') return customPeriodLabel(s.from, s.to, t);
  if (isCalendarPreset(s.range)) return t('usage.days', { n: calendarDays(s.range) });
  return rangeLabel(s.range, t);
}

/**
 * What a chart or table is split by: a usage group, or a level of spans. It
 * decides how keys are named and which keys share a set of colors.
 */
export type Dim = UsageGroup | `span:${SpanBy}`;

/** Display name of a span group: a word for a type, the model or tool name otherwise. */
export function spanName(row: Pick<SpanRow, 'key' | 'name'>, t: Translate): string {
  if (row.name) return row.name;
  if (row.key === 'llm' || row.key === 'turn') return t('span.' + row.key);
  return t('toolKind.' + row.key.slice('tool:'.length));
}

/** Display name of a key in a dimension. */
export function dimName(dim: Dim, key: string, name: string, t: Translate): string {
  return dim.startsWith('span:') ? spanName({ key, name }, t) : groupName(dim as UsageGroup, key, name, t);
}

/**
 * Display name of a group key. Origins and token classes are words we
 * translate; models, agents and projects are names, and efforts are the
 * values the agents' settings use ("high", "xhigh"), so they stay as they are.
 */
export function groupName(group: UsageGroup, key: string, name: string, t: Translate): string {
  if (key === OTHER_KEY) return t('group.other');
  if (group === 'origin') return t('origin.' + key);
  if (group === 'token_type') return t('tokenType.' + key);
  if (group === 'effort') return key || t('effort.none');
  if (group === 'project' && !name) return t('project.none');
  // Turns that ended before any model request, such as an interrupt or a local command.
  if (group === 'model' && !name) return t('model.none');
  return name;
}
