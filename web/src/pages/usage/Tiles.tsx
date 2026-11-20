import { useI18n } from '../../app/i18n';
import type { Summary } from '../../lib/api-types';
import { delta } from '../../lib/delta';
import { MEASURES, type UsageMeasure } from '../../lib/hash';
import { hasUsage, measureOf } from '../../lib/metrics';
import { measureView } from './measures';

/**
 * The four measures side by side: a summary and the measure switch at once.
 * The buttons stay usable while the numbers load or fail.
 */
export function Tiles({ summary, loading, stale, comparable, range, measure, onPick }: {
  summary: Summary | undefined;
  /** False when the previous period reaches back before the earliest kept data. */
  comparable: boolean;
  /** Numbers from the previous scope while the new ones load. */
  stale: boolean;
  /** Show placeholders where the numbers go. */
  loading: boolean;
  /** The selected range as words, "7 天", for the comparison line. */
  range: string;
  measure: UsageMeasure;
  onPick: (m: UsageMeasure) => void;
}) {
  const { t } = useI18n();
  return (
    <div className={stale ? 'tiles stale' : 'tiles'} role="group" aria-label={t('usage.measures')}>
      {MEASURES.map(m => {
        const view = measureView(m, t);
        // Tiles show all token types; the type selector narrows the chart and table only.
        // An empty scope has no values to show or compare, which is not the same as zero.
        const any = !!summary && hasUsage(summary.current);
        const cur = summary && any ? measureOf(summary.current, m, '') : null;
        const prev = summary ? measureOf(summary.previous, m, '') : null;
        const d = summary && any ? delta(cur, prev, view.rule, t) : null;
        const codexOnlyErrors = m === 'errors' && summary && summary.current.api_errors == null && summary.current.requests > 0;
        return (
          <button
            key={m}
            type="button"
            className="tile"
            aria-pressed={measure === m}
            onClick={() => onPick(m)}
            title={codexOnlyErrors ? t('usage.errorsNoApi') : undefined}
            data-measure={m}
          >
            <span className="tile-label">{t('measure.' + m)}</span>
            {summary ? (
              <span className="tile-value">{cur == null ? '–' : view.fmt(cur)}</span>
            ) : (
              <span className={loading ? 'tile-value sk sk-value' : 'tile-value'}>{loading ? '' : '–'}</span>
            )}
            {summary && any && !comparable ? (
              <span className="tile-delta" data-testid="no-earlier">
                {t('usage.noEarlier')}
              </span>
            ) : d ? (
              <span className="tile-delta">
                {t('usage.vsPrevious', { range })} <b className={d.tone || undefined}>{d.text}</b>
              </span>
            ) : (
              <span className={loading ? 'tile-delta sk sk-text' : 'tile-delta'}>{loading ? '' : ' '}</span>
            )}
          </button>
        );
      })}
    </div>
  );
}
