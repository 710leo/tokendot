import { useLayoutEffect, useRef, useState } from 'react';
import { useI18n } from '../../app/i18n';
import type { BehaviorStat } from '../../lib/api-types';
import { markClass } from '../../lib/report';

/** Width of one dot button; matches .mark-btn in app.css. */
const DOT_W = 11;

/**
 * One dot per sampled session, in sampling order: the report's own graphic
 * (ui-design.md §0, §3.5). Each dot is a button: hover or focus shows the
 * session and the user's words, a click opens the session.
 */
export function DotStrip({ b, label, onOpen }: { b: BehaviorStat; label: string; onOpen: (id: string) => void }) {
  const { t } = useI18n();
  const [active, setActive] = useState(-1);
  const [left, setLeft] = useState(0);
  const tip = useRef<HTMLSpanElement>(null);
  const m = active >= 0 ? b.marks[active] : undefined;
  // Like the chart's tooltip: open to the right of the dot, or to its left when that would leave the window.
  useLayoutEffect(() => {
    if (active < 0 || !tip.current) return;
    const strip = tip.current.parentElement!.getBoundingClientRect();
    const w = tip.current.offsetWidth;
    const right = active * DOT_W;
    setLeft(strip.left + right + w > document.documentElement.clientWidth - 8 ? right + DOT_W - w : right);
  }, [active]);
  return (
    <span className="strip" role="group" aria-label={label} onMouseLeave={() => setActive(-1)}>
      {b.marks.map((x, i) => {
        const title = x.title || t('sessions.untitled');
        const words = x.quote ? t('report.markQuote', { quote: x.quote }) : '';
        return (
          <button
            key={i}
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
        <span className="mark-tip" role="tooltip" ref={tip} style={{ left }}>
          <span className="mark-tip-title">{m.title || t('sessions.untitled')}</span>
          <span className="mark-tip-state">{t('mark.' + m.mark)}</span>
          {m.quote && <span className="mark-tip-quote">{t('report.markQuote', { quote: m.quote })}</span>}
        </span>
      )}
    </span>
  );
}
