import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { firstEnabledIndex, lastEnabledIndex, matchTypeahead, moveEnabledIndex, placeMenu } from '../lib/select';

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

export interface SelectOption<V extends string = string> {
  value: V;
  label: string;
  /** Quieter text for secondary/unavailable choices that stay selectable. */
  muted?: boolean;
  disabled?: boolean;
}

export interface SelectProps<V extends string> {
  options: SelectOption<V>[];
  value: V;
  onChange: (v: V) => void;
  id?: string;
  /** Accessible name when there is no visible label around it. */
  label?: string;
  testId?: string;
  /** A filter that is narrowing the page, drawn darker than one left at "all". */
  active?: boolean;
  disabled?: boolean;
  className?: string;
  menuClassName?: string;
  /** Compact minimum menu width (e.g. narrow hour pickers). */
  compact?: boolean;
  /** Inline prefix shown before the selected value inside the trigger (used by FilterChip). */
  prefix?: string;
}

/**
 * Custom dropdown select using the page's raised surface and tokens instead of
 * the OS popup menu. Follows the WAI-ARIA select-only combobox pattern: focus
 * stays on the trigger, arrows/Home/End/PageUp/PageDown/typeahead navigate,
 * and Escape closes only this menu.
 */
export function Select<V extends string>({
  options,
  value,
  onChange,
  id,
  label,
  testId,
  active,
  disabled,
  className,
  menuClassName,
  compact,
  prefix,
}: SelectProps<V>) {
  const menuId = useId();
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const navSource = useRef<'open' | 'keyboard' | 'pointer'>('open');
  const typeBuf = useRef('');
  const typeTimer = useRef<number | undefined>(undefined);
  const [open, setOpen] = useState(false);
  const [activeIdx, setActiveIdx] = useState(-1);

  const selectedIdx = options.findIndex(o => o.value === value);
  const selected = selectedIdx >= 0 ? options[selectedIdx] : undefined;
  const displayLabel = selected ? selected.label : value;
  const shownIdx = activeIdx >= 0 && activeIdx < options.length ? activeIdx : selectedIdx;

  useEffect(() => () => window.clearTimeout(typeTimer.current), []);

  const openMenu = (initialIdx?: number) => {
    if (disabled || options.length === 0) return;
    const idx = initialIdx ?? (selectedIdx >= 0 && !options[selectedIdx]!.disabled ? selectedIdx : firstEnabledIndex(options));
    navSource.current = 'open';
    setActiveIdx(idx);
    setOpen(true);
  };

  const closeMenu = (restoreFocus = false) => {
    setOpen(false);
    if (restoreFocus) triggerRef.current?.focus();
  };

  const pick = (opt: SelectOption<V>) => {
    if (opt.disabled) return;
    if (opt.value !== value) onChange(opt.value);
    closeMenu(true);
  };

  useLayoutEffect(() => {
    if (!open) return;
    const place = () => {
      const tr = triggerRef.current;
      const box = menuRef.current;
      if (!tr || !box) return;
      const r = tr.getBoundingClientRect();
      if (r.bottom < 0 || r.top > window.innerHeight) {
        setOpen(false);
        return;
      }
      const minW = compact ? 84 : 120;
      box.style.minWidth = Math.max(Math.ceil(r.width), minW) + 'px';
      const frameY = box.offsetHeight - box.clientHeight;
      const intrinsicH = box.scrollHeight + frameY;
      const p = placeMenu(r, { width: box.offsetWidth, height: intrinsicH }, { width: window.innerWidth, height: window.innerHeight }, minW);
      box.style.left = p.left + 'px';
      box.style.top = p.top + 'px';
      box.style.minWidth = p.minWidth + 'px';
      box.style.maxHeight = p.maxHeight + 'px';
      box.dataset.side = p.side;
    };
    place();
    const box = menuRef.current;
    if (box) {
      const opt = box.querySelector<HTMLElement>('[data-highlighted="true"]');
      if (opt && box.scrollHeight > box.clientHeight) {
        box.scrollTop = Math.max(0, opt.offsetTop - (box.clientHeight - opt.offsetHeight) / 2);
      }
    }
    const onPointer = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (menuRef.current?.contains(target) || triggerRef.current?.contains(target)) return;
      const labels = triggerRef.current?.labels;
      if (labels && Array.from(labels).some(l => l.contains(target))) return;
      setOpen(false);
    };
    const onScroll = (e: Event) => {
      if (menuRef.current?.contains(e.target as Node)) return;
      place();
    };
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    window.addEventListener('resize', place);
    window.addEventListener('scroll', onScroll, true);
    document.addEventListener('pointerdown', onPointer, true);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('resize', place);
      window.removeEventListener('scroll', onScroll, true);
      document.removeEventListener('pointerdown', onPointer, true);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [open, compact, options.length]);

  useLayoutEffect(() => {
    if (!open || navSource.current !== 'keyboard') return;
    const box = menuRef.current;
    if (!box) return;
    const opt = box.querySelector<HTMLElement>('[data-highlighted="true"]');
    if (!opt) return;
    if (opt.offsetTop < box.scrollTop + 4) box.scrollTop = Math.max(0, opt.offsetTop - 4);
    else if (opt.offsetTop + opt.offsetHeight > box.scrollTop + box.clientHeight - 4) {
      box.scrollTop = opt.offsetTop + opt.offsetHeight - box.clientHeight + 4;
    }
  }, [open, shownIdx]);

  const typeahead = (ch: string) => {
    typeBuf.current += ch;
    window.clearTimeout(typeTimer.current);
    typeTimer.current = window.setTimeout(() => {
      typeBuf.current = '';
    }, 500);
    const base = open ? (shownIdx >= 0 ? shownIdx : 0) : Math.max(0, selectedIdx);
    return matchTypeahead(options, typeBuf.current, base);
  };

  const onKeyDown = (e: ReactKeyboardEvent<HTMLButtonElement>) => {
    if (disabled || options.length === 0) return;
    if (!open) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        openMenu();
      } else if (e.key === 'Home') {
        e.preventDefault();
        openMenu(firstEnabledIndex(options));
      } else if (e.key === 'End') {
        e.preventDefault();
        openMenu(lastEnabledIndex(options));
      } else if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
        const hit = typeahead(e.key);
        if (hit >= 0) {
          e.preventDefault();
          const next = options[hit]!;
          if (next.value !== value) onChange(next.value);
        }
      }
      return;
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      navSource.current = 'keyboard';
      setActiveIdx(moveEnabledIndex(options, shownIdx < 0 ? -1 : shownIdx, 1));
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      navSource.current = 'keyboard';
      setActiveIdx(moveEnabledIndex(options, shownIdx < 0 ? options.length : shownIdx, -1));
    } else if (e.key === 'Home') {
      e.preventDefault();
      navSource.current = 'keyboard';
      setActiveIdx(firstEnabledIndex(options));
    } else if (e.key === 'End') {
      e.preventDefault();
      navSource.current = 'keyboard';
      setActiveIdx(lastEnabledIndex(options));
    } else if (e.key === 'PageDown') {
      e.preventDefault();
      navSource.current = 'keyboard';
      setActiveIdx(moveEnabledIndex(options, shownIdx < 0 ? 0 : shownIdx, 8));
    } else if (e.key === 'PageUp') {
      e.preventDefault();
      navSource.current = 'keyboard';
      setActiveIdx(moveEnabledIndex(options, shownIdx < 0 ? options.length - 1 : shownIdx, -8));
    } else if (e.key === 'Enter' || (e.key === ' ' && !typeBuf.current)) {
      e.preventDefault();
      if (shownIdx >= 0 && options[shownIdx]) pick(options[shownIdx]!);
      else closeMenu(true);
    } else if (e.key === 'Tab') {
      setOpen(false);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      closeMenu(true);
    } else if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault();
      const hit = typeahead(e.key);
      if (hit >= 0) {
        navSource.current = 'keyboard';
        setActiveIdx(hit);
      }
    }
  };

  const triggerCls = ['select-trigger', active ? 'active' : '', className ?? ''].filter(Boolean).join(' ');
  const menuCls = ['select-menu', compact ? 'compact' : '', menuClassName ?? ''].filter(Boolean).join(' ');

  return (
    <>
      <button
        ref={triggerRef}
        id={id}
        type="button"
        role="combobox"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        aria-activedescendant={open && shownIdx >= 0 ? `${menuId}-opt-${shownIdx}` : undefined}
        aria-label={label}
        data-testid={testId}
        data-value={value}
        data-option-count={options.length}
        className={triggerCls}
        disabled={disabled}
        onClick={() => (open ? closeMenu() : openMenu())}
        onKeyDown={onKeyDown}
      >
        {prefix && <span className="filter-chip-name">{prefix}</span>}
        <span className="select-label">{displayLabel}</span>
        <SelectChevron />
      </button>
      {open &&
        createPortal(
          <div
            ref={menuRef}
            id={menuId}
            role="listbox"
            tabIndex={-1}
            aria-label={label ?? prefix}
            className={menuCls}
            data-select-menu={testId ?? ''}
          >
            {options.map((o, i) => {
              const isSelected = o.value === value;
              const isHighlighted = i === shownIdx;
              const optCls = ['select-option', o.muted ? 'muted' : ''].filter(Boolean).join(' ');
              return (
                <div
                  key={o.value}
                  id={`${menuId}-opt-${i}`}
                  role="option"
                  aria-selected={isSelected}
                  aria-disabled={o.disabled || undefined}
                  data-value={o.value}
                  data-highlighted={isHighlighted ? 'true' : undefined}
                  className={optCls}
                  onMouseDown={e => e.preventDefault()}
                  onMouseMove={() => {
                    if (!o.disabled && activeIdx !== i) {
                      navSource.current = 'pointer';
                      setActiveIdx(i);
                    }
                  }}
                  onClick={() => pick(o)}
                >
                  <span className="select-option-label">{o.label}</span>
                  {isSelected && <SelectCheck />}
                </div>
              );
            })}
          </div>,
          document.body,
        )}
    </>
  );
}

function SelectChevron() {
  return (
    <svg className="select-chev" width="10" height="6" viewBox="0 0 10 6" aria-hidden="true">
      <path d="M1.5 1.25 5 4.75 8.5 1.25" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

function SelectCheck() {
  return (
    <svg className="select-check" width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
      <path d="M2.25 6.25 4.75 8.75 9.75 3.5" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

/**
 * A filter or grouping as one control: its name and value share the ring of
 * the range switch. A filter that narrows the page gets × to clear it.
 */
export function FilterChip<V extends string>({ name, clearLabel, onClear, ...select }: SelectProps<V> & {
  name: string;
  clearLabel?: string;
  onClear?: () => void;
}) {
  const hasClear = !!(select.active && onClear);
  const cls = ['filter-chip', select.active ? 'active' : '', hasClear ? 'has-clear' : ''].filter(Boolean).join(' ');
  return (
    <span className={cls}>
      <Select {...select} prefix={name} />
      {hasClear && <button type="button" className="filter-chip-x" aria-label={clearLabel} onClick={onClear} />}
    </span>
  );
}

/**
 * Text that explains a number, out of the way until asked for:
 * a dotted underline on words, or an (i) button.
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
    const above = r.top - b.offsetHeight - 6;
    const maxTop = Math.max(8, window.innerHeight - b.offsetHeight - 8);
    const top = below + b.offsetHeight <= window.innerHeight - 8
      ? below
      : above >= 8
        ? above
        : Math.max(8, Math.min(below, maxTop));
    b.style.left = left + 'px';
    b.style.top = top + 'px';
    const close = () => setOpen(false);
    const onScroll = (e: Event) => {
      if (box.current?.contains(e.target as Node)) return;
      close();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close();
    };
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('scroll', onScroll, true);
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
