import { useI18n } from '../../app/i18n';
import { MIN_RATE_SAMPLES, type HeadSummary, type Heads as HeadValues } from '../../lib/api-types';
import { delta, type DeltaRule } from '../../lib/delta';
import { fmtDuration, fmtRate, fmtTok, fmtUSD, type Translate } from '../../lib/format';
import { SECTIONS, type Section } from '../../lib/hash';

interface Spec {
  value: (h: HeadValues) => number | null;
  fmt: (v: number, t: Translate) => string;
  rule: DeltaRule;
  /** Why the value is missing: no samples at all, or too few for a rate. */
  why: (t: Translate) => string;
  /** The second number, as words, and why it is missing. */
  sub: (h: HeadValues, t: Translate) => { text: string; value: number | null; why: string; rule?: DeltaRule };
}

/**
 * Each section's head: one number with its change, one number beside it
 * (usage-redesign.md §5.1). The usage head leads with tokens and puts the
 * cost beside them. Usage is neutral; slower turns and more interruptions are
 * bad, and a rate changes by percentage points.
 */
const SPECS: Record<Section, Spec> = {
  cost: {
    value: h => h.tokens,
    fmt: v => fmtTok(v),
    rule: { polarity: false, kind: 'ratio' },
    why: () => '',
    sub: (h, t) => ({
      text: t('heads.cost', { value: fmtUSD(h.cost_usd) }),
      value: h.cost_usd,
      why: '',
      rule: { polarity: false, kind: 'ratio' },
    }),
  },
  speed: {
    value: h => h.turn_p50_ms,
    fmt: (v, t) => fmtDuration(v, t),
    rule: { polarity: true, kind: 'duration' },
    why: t => t('heads.why.noTimed'),
    sub: (h, t) => ({
      text: t('heads.p90', { value: fmtDuration(h.turn_p90_ms, t) }),
      value: h.turn_p90_ms,
      why: h.turn_timed ? t('heads.why.fewTimed', { n: MIN_RATE_SAMPLES }) : t('heads.why.noTimed'),
    }),
  },
  quality: {
    value: h => h.interrupt_rate,
    fmt: v => fmtRate(v),
    rule: { polarity: true, kind: 'points' },
    why: t => t('heads.why.fewTurns', { n: MIN_RATE_SAMPLES }),
    sub: (h, t) => ({
      text: t('heads.toolFailures', { value: fmtRate(h.tool_failure_rate) }),
      value: h.tool_failure_rate,
      why: t('heads.why.fewTools', { n: MIN_RATE_SAMPLES }),
    }),
  },
};

/** Whether a period holds anything the heads count. An empty scope shows dashes, not zeros. */
function anyIn(h: HeadValues): boolean {
  return h.tokens > 0 || h.cost_usd > 0 || h.turns > 0 || h.waited_turns > 0 || h.tool_calls > 0;
}

/**
 * The three section heads side by side: a summary and the section switch at
 * once. The buttons stay usable while the numbers load or fail.
 */
export function Heads({ heads, loading, stale, comparable, range, section, onPick }: {
  heads: HeadSummary | undefined;
  /** False when the previous period reaches back before the earliest kept data. */
  comparable: boolean;
  /** Numbers from the previous scope while the new ones load. */
  stale: boolean;
  /** Show placeholders where the numbers go. */
  loading: boolean;
  /** The selected range as words, "7 天", for the comparison line. */
  range: string;
  section: Section;
  onPick: (s: Section) => void;
}) {
  const { t } = useI18n();
  return (
    <div className={stale ? 'tiles heads stale' : 'tiles heads'} role="group" aria-label={t('stats.sections')}>
      {SECTIONS.map(s => {
        const spec = SPECS[s];
        const name = t(`heads.${s}.main`);
        const any = !!heads && anyIn(heads.current);
        const cur = heads && any ? spec.value(heads.current) : null;
        const d = heads && any ? delta(cur, spec.value(heads.previous), spec.rule, t) : null;
        const sub = heads && any ? spec.sub(heads.current, t) : null;
        const subDelta = heads && sub?.rule && comparable ? delta(sub.value, spec.sub(heads.previous, t).value, sub.rule, t) : null;
        return (
          <button key={s} type="button" className="tile" aria-pressed={section === s} onClick={() => onPick(s)} data-section={s}>
            <span className="tile-label">{t('section.' + s)}</span>
            {heads ? (
              <span className="tile-value" title={any && cur == null ? spec.why(t) : undefined}>
                {cur == null ? '–' : spec.fmt(cur, t)}
              </span>
            ) : (
              <span className={loading ? 'tile-value sk sk-value' : 'tile-value'}>{loading ? '' : '–'}</span>
            )}
            {heads && any && !comparable ? (
              <span className="tile-delta" data-testid="no-earlier">
                {t('heads.noEarlier', { name })}
              </span>
            ) : d ? (
              <span className="tile-delta">
                {t('heads.vs', { name, range })} <b className={d.tone || undefined}>{d.text}</b>
              </span>
            ) : heads ? (
              <span className="tile-delta">{name}</span>
            ) : (
              <span className={loading ? 'tile-delta sk sk-text' : 'tile-delta'}>{loading ? '' : name}</span>
            )}
            {sub ? (
              <span className="tile-sub" title={sub.value == null ? sub.why : undefined}>
                {sub.text}
                {subDelta && subDelta.text !== '–' && <span className="tile-sub-delta"> {subDelta.text}</span>}
              </span>
            ) : (
              <span className="tile-sub"> </span>
            )}
          </button>
        );
      })}
    </div>
  );
}
