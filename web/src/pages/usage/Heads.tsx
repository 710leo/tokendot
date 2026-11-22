import { useI18n } from '../../app/i18n';
import { Hint } from '../../components/controls';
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
  /** The second number, as words, and why it is missing; a second number with a change says how to write the previous one. */
  sub: (h: HeadValues, t: Translate) => { text: string; value: number | null; why: string; rule?: DeltaRule; fmt?: (v: number) => string };
}

/**
 * Each section's head: one number with its change, then what the number is
 * and one number beside it (usage-redesign.md §5.1). The usage head leads
 * with tokens and puts the cost beside them. Usage is neutral; slower turns
 * and more interruptions are bad, and a rate changes by percentage points.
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
      fmt: fmtUSD,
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
 * once. The buttons stay usable while the numbers load or fail. What a change
 * is against is a hint on the change; a head is a button, so nothing in it
 * takes focus, and the same words go into the button's name for the keyboard.
 */
export function Heads({ heads, loading, stale, comparable, range, previous, section, onPick }: {
  heads: HeadSummary | undefined;
  /** False when the previous period reaches back before the earliest kept data. */
  comparable: boolean;
  /** Numbers from the previous scope while the new ones load. */
  stale: boolean;
  /** Show placeholders where the numbers go. */
  loading: boolean;
  /** The selected range as words, "7 天", for the comparison. */
  range: string;
  /** The previous period's first and last day as words. */
  previous: { from: string; to: string };
  section: Section;
  onPick: (s: Section) => void;
}) {
  const { t } = useI18n();
  const vs = (value: string) => t('heads.vsTip', { range, from: previous.from, to: previous.to, value });
  return (
    <div className={stale ? 'tiles heads stale' : 'tiles heads'} role="group" aria-label={t('stats.sections')}>
      {SECTIONS.map(s => {
        const spec = SPECS[s];
        const name = t(`heads.${s}.main`);
        const any = !!heads && anyIn(heads.current);
        const cur = heads && any ? spec.value(heads.current) : null;
        const prev = heads && any ? spec.value(heads.previous) : null;
        const d = heads && any ? delta(cur, prev, spec.rule, t) : null;
        const vsMain = vs(prev == null ? '–' : spec.fmt(prev, t));
        const sub = heads && any ? spec.sub(heads.current, t) : null;
        const prevSub = heads && sub?.rule && comparable ? spec.sub(heads.previous, t).value : null;
        const subDelta = heads && sub?.rule && comparable ? delta(sub.value, prevSub, sub.rule, t) : null;
        const noEarlier = heads && any && !comparable;
        return (
          <button key={s} type="button" className="tile" aria-pressed={section === s} onClick={() => onPick(s)} data-section={s}>
            <span className="tile-label">{t('section.' + s)}</span>
            <span className="tile-main">
              {heads ? (
                <span className="tile-value" title={any && cur == null ? spec.why(t) : undefined}>
                  {cur == null ? '–' : spec.fmt(cur, t)}
                </span>
              ) : (
                <span className={loading ? 'tile-value sk sk-value' : 'tile-value'}>{loading ? '' : '–'}</span>
              )}
              {noEarlier ? (
                <Hint focusable={false} className="tile-delta" testId="no-earlier" tip={t('heads.noEarlier')}>
                  {t('heads.noEarlierShort')}
                </Hint>
              ) : (
                d && (
                  <Hint focusable={false} className="tile-delta" tip={vsMain}>
                    <b className={d.tone || undefined}>{d.text}</b>
                  </Hint>
                )
              )}
            </span>
            {sub ? (
              <span className="tile-sub" title={sub.value == null ? sub.why : undefined}>
                {t('heads.line', { name, value: sub.text })}
                {subDelta && subDelta.text !== '–' && (
                  <>
                    {' '}
                    <Hint focusable={false} className="tile-sub-delta" tip={vs(prevSub == null || !sub.fmt ? '–' : sub.fmt(prevSub))}>
                      {subDelta.text}
                    </Hint>
                  </>
                )}
              </span>
            ) : (
              <span className={loading && !heads ? 'tile-sub sk sk-text' : 'tile-sub'}>{loading && !heads ? '' : name}</span>
            )}
            {noEarlier ? <span className="sr-only">{t('heads.noEarlier')}</span> : d && <span className="sr-only">{vsMain}</span>}
          </button>
        );
      })}
    </div>
  );
}
