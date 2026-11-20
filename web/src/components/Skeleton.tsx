// Placeholders shaped like the final layout, so nothing jumps when data arrives.

export function ChartSkeleton({ height = 248 }: { height?: number }) {
  // Deterministic heights: a skeleton that changes on every render looks like data.
  const bars = Array.from({ length: 30 }, (_, i) => 30 + ((i * 37) % 55));
  return (
    <div className="chart-skeleton" style={{ height }} aria-hidden="true">
      {bars.map((h, i) => (
        <span key={i} className="sk" style={{ height: `${h}%` }} />
      ))}
    </div>
  );
}

export function TableSkeleton({ rows = 5, cols = 7 }: { rows?: number; cols?: number }) {
  return (
    <div className="table-wrap" aria-hidden="true">
      <table className="skeleton">
        <tbody>
          {Array.from({ length: rows }, (_, r) => (
            <tr key={r}>
              {Array.from({ length: cols }, (_, c) => (
                <td key={c}>
                  <span className="sk sk-text" style={{ width: c === 0 ? 120 : 56 }} />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function LinesSkeleton({ lines = 4 }: { lines?: number }) {
  return (
    <div className="lines-skeleton" aria-hidden="true">
      {Array.from({ length: lines }, (_, i) => (
        <span key={i} className="sk sk-text" style={{ width: `${90 - i * 12}%` }} />
      ))}
    </div>
  );
}
