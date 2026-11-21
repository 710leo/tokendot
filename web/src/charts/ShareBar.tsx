// One horizontal bar split into the shares of a whole, with a 2px surface gap
// between segments (ui-design.md §2.4). The numbers live next to it in text;
// the bar is for seeing the proportions at a glance.

export interface SharePart {
  key: string;
  value: number;
  color: string;
  /** Tooltip of the segment: its name and share. */
  title: string;
}

export function ShareBar({ parts, label, testId }: { parts: SharePart[]; label: string; testId?: string }) {
  const total = parts.reduce((a, p) => a + Math.max(0, p.value), 0);
  return (
    <div className="share-strip" role="img" aria-label={label} data-testid={testId}>
      {total > 0 &&
        parts
          .filter(p => p.value > 0)
          .map(p => <i key={p.key} data-key={p.key} title={p.title} style={{ flexGrow: (p.value / total) * 100, background: p.color }} />)}
    </div>
  );
}
