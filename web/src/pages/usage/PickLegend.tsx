import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { ChartSeries } from '../../charts/Chart';
import { Dot } from '../../components/controls';

/**
 * Which line a legend has picked. A pick whose line is gone (the grouping
 * changed) counts as none, so the chart never ends up empty.
 */
export function usePick(series: ChartSeries[]) {
  const [only, setOnly] = useState<string | null>(null);
  const picked = only != null && series.some(x => x.key === only) ? only : null;
  return {
    picked,
    shown: picked ? series.filter(x => x.key === picked) : series,
    toggle: (key: string) => setOnly(picked === key ? null : key),
  };
}

/**
 * A line chart's legend whose entries pick a line: clicking one shows only
 * that line, clicking it again shows all of them.
 */
export function PickLegend({
  series,
  picked,
  onToggle,
  stale,
  titleOf,
}: {
  series: ChartSeries[];
  picked: string | null;
  onToggle: (key: string) => void;
  stale?: boolean;
  /** Extra text for an entry's tooltip, such as the names folded into "other". */
  titleOf?: (key: string) => string | undefined;
}) {
  const { t } = useI18n();
  return (
    <div className={stale ? 'legend stale' : 'legend'} data-testid="pick-legend">
      {series.map(x => {
        const on = picked === x.key;
        const hint = t(on ? 'legend.all' : 'legend.only');
        const extra = titleOf?.(x.key);
        return (
          <button
            type="button"
            key={x.key}
            data-key={x.key}
            className={picked && !on ? 'off' : undefined}
            aria-pressed={on}
            title={extra ? `${extra}\n${hint}` : hint}
            onClick={() => onToggle(x.key)}
          >
            <Dot color={x.color} />
            {x.name}
          </button>
        );
      })}
    </div>
  );
}
