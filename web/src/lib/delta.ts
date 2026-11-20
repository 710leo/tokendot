// Period-over-period change, as text (ui-design.md §2.2).
import { DASH, fmtDuration, type Translate } from './format';

export type Tone = '' | 'good' | 'bad';
export interface Delta {
  text: string;
  tone: Tone;
}

export interface DeltaRule {
  /** True for measures where up is bad (errors, durations). Cost and tokens are neutral. */
  polarity: boolean;
  /**
   * 'ratio' compares as a percentage. 'duration' shows the absolute difference
   * in time, as the mockup does: "+1.2 秒" says more than "+3%" for a median.
   */
  kind: 'ratio' | 'duration';
}

/** Below this a duration change is noise. */
const FLAT_MS = 50;

export function delta(cur: number | null, prev: number | null, rule: DeltaRule, t: Translate): Delta {
  if (cur == null) return { text: DASH, tone: '' };
  let dir: number;
  let text: string;
  if (prev == null || (rule.kind === 'ratio' && prev === 0)) {
    if (cur === 0) return { text: t('delta.flat'), tone: '' };
    dir = 1;
    text = t('delta.new');
  } else if (rule.kind === 'duration') {
    const diff = cur - prev;
    if (Math.abs(diff) < FLAT_MS) return { text: t('delta.flat'), tone: '' };
    dir = Math.sign(diff);
    text = (dir > 0 ? '+' : '−') + fmtDuration(Math.abs(diff), t);
  } else {
    const r = cur / prev;
    if (r >= 10) {
      dir = 1;
      text = '×' + Math.round(r);
    } else {
      const p = (r - 1) * 100;
      if (Math.abs(p) < 0.05) return { text: t('delta.flat'), tone: '' };
      dir = Math.sign(p);
      text = (dir > 0 ? '+' : '−') + Math.abs(p).toFixed(1) + '%';
    }
  }
  const tone: Tone = !rule.polarity ? '' : dir > 0 ? 'bad' : 'good';
  return { text, tone };
}
