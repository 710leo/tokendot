// Per-measure presentation: how values, ticks and deltas are written.
import type { DeltaRule } from '../../lib/delta';
import { fmtCountTick, fmtDuration, fmtInt, fmtSecTick, fmtTok, fmtTokTick, fmtUSD, fmtUSDTick, type Translate } from '../../lib/format';
import type { UsageGroup, UsageMeasure } from '../../lib/hash';
import { OTHER_KEY } from '../../lib/colors';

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
    case 'turn_p50':
      return { fmt: v => fmtDuration(v, t), tick: fmtSecTick, integer: false, rule: { polarity: true, kind: 'duration' } };
  }
}

/** Display name of a group key. Origins are words we translate; models, agents and projects are names. */
export function groupName(group: UsageGroup, key: string, name: string, t: Translate): string {
  if (key === OTHER_KEY) return t('group.other');
  if (group === 'origin') return t('origin.' + key);
  if (group === 'project' && !name) return t('project.none');
  return name;
}
