import type { ReactNode } from 'react';

/** A row of mutually exclusive buttons, as in the mockup's ".seg". */
export function Segmented<V extends string | number>({ options, value, onChange, label }: {
  options: { value: V; label: string }[];
  value: V;
  onChange: (v: V) => void;
  label: string;
}) {
  return (
    <div className="seg" role="group" aria-label={label}>
      {options.map(o => (
        <button key={String(o.value)} type="button" aria-pressed={o.value === value} onClick={() => onChange(o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

export function Select<V extends string>({ options, value, onChange, label, testId, active }: {
  options: { value: V; label: string }[];
  value: V;
  onChange: (v: V) => void;
  /** Accessible name when there is no visible label around it. */
  label?: string;
  testId?: string;
  /** A filter that is narrowing the page, drawn darker than one left at "all". */
  active?: boolean;
}) {
  return (
    <select aria-label={label} data-testid={testId} className={active ? 'active' : undefined} value={value} onChange={e => onChange(e.target.value as V)}>
      {options.map(o => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
    </select>
  );
}

/** A visible label wrapping its control. */
export function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="field">
      {label}
      {children}
    </label>
  );
}

export function Dot({ color }: { color: string }) {
  return <i className="dot" style={{ background: color }} aria-hidden="true" />;
}

export function SortIcon() {
  return (
    <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
      <path d="M2 3.5 5 6.5 8 3.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

/** A removable filter, shown above a list. */
export function Chip({ children, removeLabel, onRemove }: { children: ReactNode; removeLabel: string; onRemove: () => void }) {
  return (
    <span className="chip">
      {children}
      <button type="button" aria-label={removeLabel} onClick={onRemove}>
        ×
      </button>
    </span>
  );
}
