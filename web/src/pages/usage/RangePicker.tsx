import { useEffect, useLayoutEffect, useRef, useState, type ChangeEvent, type KeyboardEvent } from 'react';
import { useI18n } from '../../app/i18n';
import {
  applyEndDay,
  applyEndHour,
  applyStartDay,
  applyStartHour,
  customShortcuts,
  fmtCustomTrigger,
  fmtHour,
  MIN_DAY,
  monthGrid,
  parseDayInput,
  pickCalendarDay,
} from '../../lib/calendar';
import { fmtMonthYear } from '../../lib/format';
import { RANGES, type Preset, type Range } from '../../lib/hash';
import { customSpan, dayKey, decodeCustomRange, draftFromSpan, encodeCustomRange, rangeHours, type CustomDraft, type Span } from '../../lib/time';
import { customPeriodLabel, rangeLabel } from './measures';

const PRESETS = RANGES.filter((r): r is Preset => r !== 'custom');
const START_HOURS = Array.from({ length: 24 }, (_, i) => i);
const END_HOURS = Array.from({ length: 24 }, (_, i) => i + 1);

function monthOf(day: string): { year: number; month: number } {
  return { year: +day.slice(0, 4), month: +day.slice(5, 7) - 1 };
}

function stepMonth(m: { year: number; month: number }, delta: number): { year: number; month: number } {
  const d = new Date(m.year, m.month + delta, 1);
  return { year: d.getFullYear(), month: d.getMonth() };
}

/**
 * The statistics page's time range bar: rolling hour presets, calendar day
 * presets, and a custom range popover supporting both whole-day and hourly
 * selections (ui-design.md §3.2).
 */
export function RangePicker({ range, from, to, span, onPickPreset, onPickCustom }: {
  range: Range;
  from: string;
  to: string;
  span: Span;
  onPickPreset: (r: Preset) => void;
  onPickCustom: (from: string, to: string) => void;
}) {
  const { t, lang } = useI18n();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<CustomDraft>(() => draftFromSpan(span, false));
  const [viewMonth, setViewMonth] = useState(() => monthOf(dayKey(Date.now())));
  const [picking, setPicking] = useState<'idle' | 'end'>('idle');
  const [hoverDay, setHoverDay] = useState<string | null>(null);
  const [fromInvalid, setFromInvalid] = useState(false);
  const [toInvalid, setToInvalid] = useState(false);

  const triggerRef = useRef<HTMLButtonElement>(null);
  const popRef = useRef<HTMLDivElement>(null);

  const now = Date.now();
  const today = dayKey(now);
  const todayMonth = monthOf(today);

  const openPopover = () => {
    const initial = range === 'custom' ? (decodeCustomRange(from, to) ?? draftFromSpan(span, false)) : draftFromSpan(span, rangeHours(range) > 0);
    setDraft(initial);
    setViewMonth(monthOf(initial.endDay));
    setPicking('idle');
    setHoverDay(null);
    setFromInvalid(false);
    setToInvalid(false);
    setOpen(true);
  };

  const closePopover = (restoreFocus = false) => {
    setOpen(false);
    setPicking('idle');
    setHoverDay(null);
    if (restoreFocus) triggerRef.current?.focus();
  };

  const commit = (next: CustomDraft) => {
    const encoded = encodeCustomRange(next);
    setOpen(false);
    setPicking('idle');
    setHoverDay(null);
    onPickCustom(encoded.from, encoded.to);
  };

  useLayoutEffect(() => {
    if (!open) return;
    const place = () => {
      const tr = triggerRef.current;
      const box = popRef.current;
      if (!tr || !box) return;
      const r = tr.getBoundingClientRect();
      const bw = box.offsetWidth;
      const bh = box.offsetHeight;
      const left = Math.min(Math.max(8, r.right - bw), window.innerWidth - bw - 8);
      const below = r.bottom + 6;
      const top = below + bh > window.innerHeight - 8 ? Math.max(8, r.top - bh - 6) : below;
      box.style.left = left + 'px';
      box.style.top = top + 'px';
    };
    place();
    const onPointer = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (popRef.current?.contains(target) || triggerRef.current?.contains(target)) return;
      closePopover();
    };
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        closePopover(true);
      }
    };
    window.addEventListener('resize', place);
    document.addEventListener('pointerdown', onPointer);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('resize', place);
      document.removeEventListener('pointerdown', onPointer);
      window.removeEventListener('keydown', onKey);
    };
  }, [open]);

  const shortcuts = customShortcuts(now);
  const wholeDays = draft.startHour === 0 && draft.endHour === 24;
  const activeShortcut = wholeDays ? shortcuts.find(s => s.startDay === draft.startDay && s.endDay === draft.endDay)?.id : undefined;

  const cells = monthGrid(viewMonth.year, viewMonth.month);
  const weekdays = t('calendar.weekdays').split(',');
  const prevDisabled = viewMonth.year <= 2000 && viewMonth.month === 0;
  const nextDisabled = viewMonth.year > todayMonth.year || (viewMonth.year === todayMonth.year && viewMonth.month >= todayMonth.month);

  const previewing = picking === 'end' && hoverDay != null;
  const visStart = previewing ? (hoverDay < draft.startDay ? hoverDay : draft.startDay) : draft.startDay;
  const visEnd = previewing ? (hoverDay < draft.startDay ? draft.startDay : hoverDay) : draft.endDay;

  const encoded = encodeCustomRange(draft);
  const previewSpan = customSpan(encoded.from, encoded.to);
  const customLabel = range === 'custom' ? fmtCustomTrigger(from, to, lang, now) || t('usage.custom') : t('usage.custom');

  return (
    <>
      <div className="seg" role="group" aria-label={t('usage.range')}>
        {PRESETS.map(r => (
          <button
            key={String(r)}
            type="button"
            aria-pressed={r === range}
            onClick={() => {
              if (open) closePopover();
              onPickPreset(r);
            }}
          >
            {rangeLabel(r, t)}
          </button>
        ))}
        <button
          ref={triggerRef}
          type="button"
          className={open ? 'range-custom-btn open' : 'range-custom-btn'}
          data-testid="range-custom-trigger"
          aria-pressed={range === 'custom'}
          aria-expanded={open}
          aria-haspopup="dialog"
          aria-label={range === 'custom' ? `${t('usage.custom')}: ${customLabel}` : undefined}
          onClick={() => (open ? closePopover() : openPopover())}
        >
          {customLabel}
        </button>
      </div>

      {open && (
        <div ref={popRef} className="range-pop" role="dialog" aria-label={t('usage.customDialog')} data-testid="range-popover">
          <div className="range-pop-main">
            <div className="range-shortcuts" role="group" aria-label={t('usage.shortcuts')}>
              {shortcuts.map(s => (
                <button
                  key={s.id}
                  type="button"
                  className={activeShortcut === s.id ? 'range-shortcut active' : 'range-shortcut'}
                  data-shortcut={s.id}
                  onClick={() => commit({ startDay: s.startDay, startHour: 0, endDay: s.endDay, endHour: 24 })}
                >
                  {t('usage.shortcut.' + s.id)}
                </button>
              ))}
            </div>

            <div className="range-cal">
              <div className="cal-head">
                <button
                  type="button"
                  className="cal-nav"
                  aria-label={t('usage.prevMonth')}
                  data-testid="cal-prev"
                  disabled={prevDisabled}
                  onClick={() => setViewMonth(m => stepMonth(m, -1))}
                >
                  <ChevronLeft />
                </button>
                <span className="cal-title" data-testid="cal-title">
                  {fmtMonthYear(viewMonth.year, viewMonth.month, lang)}
                </span>
                <button
                  type="button"
                  className="cal-nav"
                  aria-label={t('usage.nextMonth')}
                  data-testid="cal-next"
                  disabled={nextDisabled}
                  onClick={() => setViewMonth(m => stepMonth(m, 1))}
                >
                  <ChevronRight />
                </button>
              </div>
              <div className="cal-weekdays" aria-hidden="true">
                {weekdays.map((w, i) => (
                  <span key={i}>{w}</span>
                ))}
              </div>
              <div className="cal-grid" onMouseLeave={() => setHoverDay(null)}>
                {cells.map(c => {
                  const disabled = c.key > today || c.key < MIN_DAY;
                  const cls = ['cal-day'];
                  if (!c.inMonth) cls.push('out');
                  if (c.key === today) cls.push('today');
                  if (c.key === visStart && c.key === visEnd) cls.push('single');
                  else if (c.key === visStart) cls.push('start');
                  else if (c.key === visEnd) cls.push('end');
                  else if (c.key > visStart && c.key < visEnd) cls.push('in');
                  if (previewing && c.key >= visStart && c.key <= visEnd) cls.push('preview');
                  return (
                    <button
                      key={c.key}
                      type="button"
                      className={cls.join(' ')}
                      data-day={c.key}
                      disabled={disabled}
                      aria-label={c.key}
                      aria-pressed={c.key === draft.startDay || c.key === draft.endDay}
                      onMouseEnter={() => {
                        if (picking === 'end' && !disabled) setHoverDay(c.key);
                      }}
                      onClick={() => {
                        const res = pickCalendarDay(draft, c.key, picking);
                        setDraft(res.draft);
                        setPicking(res.picking);
                        setHoverDay(null);
                        setFromInvalid(false);
                        setToInvalid(false);
                        if (!c.inMonth) setViewMonth(monthOf(c.key));
                      }}
                    >
                      {c.day}
                    </button>
                  );
                })}
              </div>
            </div>
          </div>

          <div className="range-inputs">
            <div className="range-row">
              <span className="range-row-label">{t('usage.customStart')}</span>
              <DayTextInput
                value={draft.startDay}
                max={today}
                label={t('usage.customFrom')}
                testId="range-from"
                onFocus={() => setViewMonth(monthOf(draft.startDay))}
                onInvalid={setFromInvalid}
                onChange={day => {
                  setDraft(d => applyStartDay(d, day));
                  setPicking('idle');
                  setViewMonth(monthOf(day));
                }}
                onSubmit={() => {
                  if (!fromInvalid && !toInvalid) commit(draft);
                }}
              />
              <span className="range-hour-wrap">
                <select
                  className="range-hour"
                  aria-label={t('usage.customFromHour')}
                  data-testid="range-from-hour"
                  value={draft.startHour}
                  onChange={e => {
                    setDraft(d => applyStartHour(d, +e.target.value));
                    setPicking('idle');
                  }}
                >
                  {START_HOURS.map(h => (
                    <option key={h} value={h}>
                      {fmtHour(h)}
                    </option>
                  ))}
                </select>
              </span>
              {!wholeDays && (
                <button
                  type="button"
                  className="link-btn range-all-day"
                  data-testid="range-all-day"
                  onClick={() => {
                    setDraft(d => ({ ...d, startHour: 0, endHour: 24 }));
                    setPicking('idle');
                  }}
                >
                  {t('usage.allDay')}
                </button>
              )}
            </div>
            <div className="range-row">
              <span className="range-row-label">{t('usage.customEnd')}</span>
              <DayTextInput
                value={draft.endDay}
                max={today}
                label={t('usage.customTo')}
                testId="range-to"
                onFocus={() => setViewMonth(monthOf(draft.endDay))}
                onInvalid={setToInvalid}
                onChange={day => {
                  setDraft(d => applyEndDay(d, day));
                  setPicking('idle');
                  setViewMonth(monthOf(day));
                }}
                onSubmit={() => {
                  if (!fromInvalid && !toInvalid) commit(draft);
                }}
              />
              <span className="range-hour-wrap">
                <select
                  className="range-hour"
                  aria-label={t('usage.customToHour')}
                  data-testid="range-to-hour"
                  value={draft.endHour}
                  onChange={e => {
                    setDraft(d => applyEndHour(d, +e.target.value));
                    setPicking('idle');
                  }}
                >
                  {END_HOURS.map(h => (
                    <option key={h} value={h}>
                      {fmtHour(h)}
                    </option>
                  ))}
                </select>
              </span>
            </div>
          </div>

          <div className="range-foot">
            <span className="range-summary num" data-testid="range-preview">
              {previewSpan && (
                <>
                  {customPeriodLabel(encoded.from, encoded.to, t)}
                  <span className="sub-sep">·</span>
                  {t('usage.view.' + previewSpan.bucket)}
                </>
              )}
            </span>
            <div className="range-actions">
              <button type="button" className="btn plain" data-testid="range-cancel" onClick={() => closePopover(true)}>
                {t('action.cancel')}
              </button>
              <button type="button" className="btn primary" data-testid="range-apply" disabled={fromInvalid || toInvalid} onClick={() => commit(draft)}>
                {t('usage.apply')}
              </button>
            </div>
          </div>
        </div>
      )}
    </>
  );
}

/**
 * ISO "YYYY-MM-DD" text input that reports only valid days in [MIN_DAY, max].
 * Incomplete or out-of-range edits stay local and revert on blur.
 */
function DayTextInput({ value, max, label, testId, onChange, onInvalid, onFocus, onSubmit }: {
  value: string;
  max: string;
  label: string;
  testId: string;
  onChange: (v: string) => void;
  onInvalid: (bad: boolean) => void;
  onFocus: () => void;
  onSubmit: () => void;
}) {
  const [text, setText] = useState(value);
  useEffect(() => {
    setText(value);
  }, [value]);
  const invalid = text !== value && parseDayInput(text, max) === null;
  const change = (e: ChangeEvent<HTMLInputElement>) => {
    const next = e.target.value;
    setText(next);
    const parsed = parseDayInput(next, max);
    if (parsed) {
      onInvalid(false);
      onChange(parsed);
    } else {
      onInvalid(true);
    }
  };
  const keyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter' && !invalid) {
      e.preventDefault();
      onSubmit();
    }
  };
  return (
    <input
      type="text"
      inputMode="numeric"
      maxLength={10}
      spellCheck={false}
      autoComplete="off"
      placeholder="YYYY-MM-DD"
      className="range-day-input num"
      aria-label={label}
      aria-invalid={invalid || undefined}
      data-testid={testId}
      value={text}
      onFocus={onFocus}
      onChange={change}
      onKeyDown={keyDown}
      onBlur={() => {
        setText(value);
        onInvalid(false);
      }}
    />
  );
}

function ChevronLeft() {
  return (
    <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
      <path d="M7.5 2.5 4 6l3.5 3.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

function ChevronRight() {
  return (
    <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
      <path d="M4.5 2.5 8 6l-3.5 3.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}
