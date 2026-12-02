// Pure calendar grid, shortcut, date-input and draft-transition helpers for the custom time range picker.
import { fmtDay, fmtFullDay, type Lang } from './format';
import { addLocalDays, customHasTime, dayKey, daySpan, decodeCustomRange, type CustomDraft } from './time';

/** Earliest day the custom picker accepts; anything before is a year still being typed. */
export const MIN_DAY = '2000-01-01';

export interface CalendarCell {
  key: string;
  day: number;
  inMonth: boolean;
}

export type ShortcutId = 'today' | 'yesterday' | 'thisWeek' | 'lastWeek' | 'thisMonth' | 'lastMonth';

export interface Shortcut {
  id: ShortcutId;
  startDay: string;
  endDay: string;
}

/** 6 Monday-first rows (42 cells) for `year` and 0-based `month`, keeping popover height fixed across months. */
export function monthGrid(year: number, month: number): CalendarCell[] {
  const first = new Date(year, month, 1);
  const lead = (first.getDay() + 6) % 7;
  const cells: CalendarCell[] = [];
  for (let i = 0; i < 42; i++) {
    const d = new Date(year, month, 1 - lead + i);
    cells.push({ key: dayKey(d.getTime()), day: d.getDate(), inMonth: d.getMonth() === month });
  }
  return cells;
}

/** Calendar-aligned quick ranges (Monday-first weeks) that complement the rolling presets. */
export function customShortcuts(now: number = Date.now()): Shortcut[] {
  const d = new Date(now);
  const y = d.getFullYear(), m = d.getMonth();
  const today = dayKey(now);
  const yesterday = addLocalDays(today, -1);
  const thisMon = addLocalDays(today, -((d.getDay() + 6) % 7));
  const lastMon = addLocalDays(thisMon, -7);
  const lastSun = addLocalDays(thisMon, -1);
  const thisMonthStart = dayKey(new Date(y, m, 1).getTime());
  const lastMonthStart = dayKey(new Date(y, m - 1, 1).getTime());
  const lastMonthEnd = dayKey(new Date(y, m, 0).getTime());
  return [
    { id: 'today', startDay: today, endDay: today },
    { id: 'yesterday', startDay: yesterday, endDay: yesterday },
    { id: 'thisWeek', startDay: thisMon, endDay: today },
    { id: 'lastWeek', startDay: lastMon, endDay: lastSun },
    { id: 'thisMonth', startDay: thisMonthStart, endDay: today },
    { id: 'lastMonth', startDay: lastMonthStart, endDay: lastMonthEnd },
  ];
}

/** Parse a typed "YYYY-MM-DD" (or "YYYY/MM/DD") day within [MIN_DAY, maxDay], or null. */
export function parseDayInput(raw: string, maxDay: string): string | null {
  const m = /^(\d{4})[-/](\d{2})[-/](\d{2})$/.exec(raw.trim());
  if (!m) return null;
  const key = `${m[1]}-${m[2]}-${m[3]}`;
  if (!daySpan(key) || key < MIN_DAY || key > maxDay) return null;
  return key;
}

/** Format an hour (0..24) as "00:00" .. "24:00". */
export function fmtHour(hour: number): string {
  return String(hour).padStart(2, '0') + ':00';
}

/** Compact label for the active custom range button in the toolbar. */
export function fmtCustomTrigger(from: string, to: string, lang: Lang, now: number = Date.now()): string {
  const draft = decodeCustomRange(from, to);
  if (!draft) return '';
  const a = daySpan(draft.startDay)!.from;
  const b = daySpan(draft.endDay)!.from;
  const nowYear = new Date(now).getFullYear();
  const showYear = new Date(a).getFullYear() !== nowYear || new Date(b).getFullYear() !== nowYear;
  const day = (ts: number) => (showYear ? fmtFullDay(ts, lang) : fmtDay(ts, lang));
  if (!customHasTime(from, to)) {
    return draft.startDay === draft.endDay ? day(a) : `${day(a)} – ${day(b)}`;
  }
  const sh = fmtHour(draft.startHour), eh = fmtHour(draft.endHour);
  if (draft.startDay === draft.endDay) return `${day(a)} ${sh}–${eh}`;
  return `${day(a)} ${sh} – ${day(b)} ${eh}`;
}

/** Click a day cell in two-click range selection; resets hours to whole days so calendar picks stay clean. */
export function pickCalendarDay(draft: CustomDraft, day: string, picking: 'idle' | 'end'): { draft: CustomDraft; picking: 'idle' | 'end' } {
  if (picking === 'idle') {
    return { draft: { startDay: day, startHour: 0, endDay: day, endHour: 24 }, picking: 'end' };
  }
  const [startDay, endDay] = day < draft.startDay ? [day, draft.startDay] : [draft.startDay, day];
  return { draft: { startDay, startHour: 0, endDay, endHour: 24 }, picking: 'idle' };
}

/** Update startDay while keeping the range ordered and at least one hour long. */
export function applyStartDay(d: CustomDraft, day: string): CustomDraft {
  const endDay = day > d.endDay ? day : d.endDay;
  const endHour = day === endDay && d.startHour >= d.endHour ? Math.min(24, d.startHour + 1) : d.endHour;
  return { ...d, startDay: day, endDay, endHour };
}

/** Update endDay while keeping the range ordered and at least one hour long. */
export function applyEndDay(d: CustomDraft, day: string): CustomDraft {
  const startDay = day < d.startDay ? day : d.startDay;
  const startHour = startDay === day && d.startHour >= d.endHour ? Math.max(0, d.endHour - 1) : d.startHour;
  return { ...d, startDay, startHour, endDay: day };
}

/** Update startHour (0..23), bumping endHour by 1 when on the same day if needed. */
export function applyStartHour(d: CustomDraft, hour: number): CustomDraft {
  const endHour = d.startDay === d.endDay && hour >= d.endHour ? hour + 1 : d.endHour;
  return { ...d, startHour: hour, endHour };
}

/** Update endHour (1..24), lowering startHour by 1 when on the same day if needed. */
export function applyEndHour(d: CustomDraft, hour: number): CustomDraft {
  const startHour = d.startDay === d.endDay && hour <= d.startHour ? hour - 1 : d.startHour;
  return { ...d, startHour, endHour: hour };
}
