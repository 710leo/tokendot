import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { BehaviorStat } from '../../lib/api-types';
import { markClass } from '../../lib/report';

/** The order of a strip: what was done first, so the dots read as a share. */
const ORDER: Record<string, number> = { done: 0, partial: 1, not: 2, na: 3 };

/**
 * One dot per session read: the report's own graphic (ui-design.md §0,
 * §3.5). The dots are grouped by mark, done first, and wrap onto more lines
 * when there are many, so a strip of 90 sessions reads like a share and
 * still fits its column. Each dot is a button: hover or focus shows the
 * session and the user's words, a click opens the session.
 */
export function DotStrip({ b, label, onOpen }: { b: BehaviorStat; label: string; onOpen: (id: string) => void }) {
  const { t } = useI18n();
  const marks = useMemo(() => b.marks.map((x, i) => ({ x, i })).sort((p, q) => (ORDER[p.x.mark] ?? 3) - (ORDER[q.x.mark] ?? 3) || p.i - q.i).map(p => p.x), [b.marks]);
  const [active, setActive] = useState(-1);
  const [pos, setPos] = useState({ left: 0, top: 0 });
  const strip = useRef<HTMLSpanElement>(null);
  const tip = useRef<HTMLSpanElement>(null);
  const m = active >= 0 ? marks[active] : undefined;
  // Above the dot, starting at it; flipped to end at it when it would leave the window.
  useLayoutEffect(() => {
    if (active < 0 || !tip.current || !strip.current) return;
    const dot = strip.current.children[active] as HTMLElement;
    const box = strip.current.getBoundingClientRect();
    const w = tip.current.offsetWidth;
    const left = box.left + dot.offsetLeft + w > document.documentElement.clientWidth - 8 ? dot.offsetLeft + dot.offsetWidth - w : dot.offsetLeft;
    setPos({ left, top: dot.offsetTop - tip.current.offsetHeight - 6 });
  }, [active]);
  return (
    <span className="strip" role="group" aria-label={label} ref={strip} onMouseLeave={() => setActive(-1)}>
      {marks.map((x, i) => {
        const title = x.title || t('sessions.untitled');
        const words = x.quote ? t('report.markQuote', { quote: x.quote }) : '';
        return (
          <button
            key={x.session_id}
            type="button"
            className="mark-btn"
            data-mark-session={x.session_id}
            data-mark={x.mark}
            aria-label={[title, t('mark.' + x.mark), words].filter(Boolean).join(t('list.sep'))}
            onMouseEnter={() => setActive(i)}
            onFocus={() => setActive(i)}
            onBlur={() => setActive(a => (a === i ? -1 : a))}
            onClick={() => onOpen(x.session_id)}
          >
            <i className={'u ' + markClass(x.mark)} aria-hidden="true" />
          </button>
        );
      })}
      {m && (
        <span className="mark-tip" role="tooltip" ref={tip} style={{ left: pos.left, top: pos.top }}>
          <span className="mark-tip-title">{m.title || t('sessions.untitled')}</span>
          <span className="mark-tip-state">{t('mark.' + m.mark)}</span>
          {m.quote && <span className="mark-tip-quote">{t('report.markQuote', { quote: m.quote })}</span>}
        </span>
      )}
    </span>
  );
}
