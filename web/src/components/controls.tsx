import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';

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

interface SelectProps<V extends string> {
  options: { value: V; label: string }[];
  value: V;
  onChange: (v: V) => void;
  /** Accessible name when there is no visible label around it. */
  label?: string;
  testId?: string;
  /** A filter that is narrowing the page, drawn darker than one left at "all". */
  active?: boolean;
}

export function Select<V extends string>({ options, value, onChange, label, testId, active }: SelectProps<V>) {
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

/**
 * A filter or grouping as one control: its name and value share the ring of
 * the range switch (design-spec.md §4.1). The native select stays for the
 * keyboard and screen readers. A filter that narrows the page gets × to clear it.
 */
export function FilterChip<V extends string>({ name, clearLabel, onClear, ...select }: SelectProps<V> & {
  name: string;
  clearLabel?: string;
  onClear?: () => void;
}) {
  return (
    <span className={select.active ? 'filter-chip active' : 'filter-chip'}>
      <label>
        <span className="filter-chip-name">{name}</span>
        <Select {...select} />
      </label>
      {select.active && onClear && <button type="button" className="filter-chip-x" aria-label={clearLabel} onClick={onClear} />}
    </span>
  );
}

/**
 * Text that explains a number, out of the way until asked for
 * (design-spec.md §4.2): a dotted underline on words, or an (i) button.
 * Opens after a short hover or at once on keyboard focus, and stays open
 * while the pointer is on it; Esc or scrolling closes it. The tip sits next
 * to its trigger in the DOM, hidden, so it is fixed-positioned when shown to
 * escape a scrolling table. Inside a button, where nothing may take focus,
 * pass focusable={false} and give the button the words some other way.
 */
export function Hint({ tip, children, icon, label, focusable = true, className, testId, tipClass, tipTestId }: {
  tip: ReactNode;
  children?: ReactNode;
  /** An (i) button instead of underlined words; label is its accessible name. */
  icon?: boolean;
  label?: string;
  focusable?: boolean;
  className?: string;
  testId?: string;
  tipClass?: string;
  tipTestId?: string;
}) {
  const id = useId();
  const trigger = useRef<HTMLElement | null>(null);
  const box = useRef<HTMLSpanElement>(null);
  const timer = useRef<number | undefined>(undefined);
  const [open, setOpen] = useState(false);
  const later = (next: boolean, ms: number) => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setOpen(next), ms);
  };
  useEffect(() => () => window.clearTimeout(timer.current), []);
  useLayoutEffect(() => {
    if (!open || !trigger.current || !box.current) return;
    const r = trigger.current.getBoundingClientRect();
    const b = box.current;
    const left = Math.min(Math.max(8, r.left + r.width / 2 - b.offsetWidth / 2), window.innerWidth - b.offsetWidth - 8);
    const below = r.bottom + 6;
    b.style.left = left + 'px';
    b.style.top = (below + b.offsetHeight > window.innerHeight - 8 ? r.top - b.offsetHeight - 6 : below) + 'px';
    const close = () => setOpen(false);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close();
    };
    window.addEventListener('scroll', close, true);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('scroll', close, true);
      window.removeEventListener('keydown', onKey);
    };
  }, [open]);

  const events = {
    onMouseEnter: () => later(true, 300),
    onMouseLeave: () => later(false, 100),
    ...(focusable ? { onFocus: () => later(true, 0), onBlur: () => later(false, 0) } : {}),
  };
  const tipEl = (
    <span ref={box} id={id} role="tooltip" className={tipClass ? 'hint-tip ' + tipClass : 'hint-tip'} data-testid={tipTestId} hidden={!open} onMouseEnter={() => later(true, 0)} onMouseLeave={() => later(false, 100)}>
      {tip}
    </span>
  );
  return icon ? (
    <>
      <button ref={el => { trigger.current = el; }} type="button" className={className ? 'info ' + className : 'info'} aria-label={label} aria-describedby={id} data-testid={testId} {...events} />
      {tipEl}
    </>
  ) : (
    <>
      <span ref={el => { trigger.current = el; }} className={className ? 'hint ' + className : 'hint'} tabIndex={focusable ? 0 : undefined} aria-describedby={focusable ? id : undefined} data-testid={testId} {...events}>
        {children}
      </span>
      {tipEl}
    </>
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
