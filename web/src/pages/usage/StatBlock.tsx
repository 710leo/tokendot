import { Children, createContext, useContext, useEffect, useEffectEvent, useRef, useState, type ReactNode, type Ref } from 'react';
import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import { PausedAt } from '../../app/useResource';
import { Hint } from '../../components/controls';
import type { Delta } from '../../lib/delta';
import { DASH } from '../../lib/format';
import type { Section } from '../../lib/hash';

const BlockRef = createContext<Ref<HTMLElement>>(null);

// Each child owns one StatBlock. Observe its section without adding a grid
// element, so a block can stay mounted and keep its layout and controls.
export function StatGrid({ section, children }: { section: Section; children: ReactNode }) {
  return (
    <div className="stat-grid" data-section-blocks={section} key={section}>
      {Children.map(children, child => <BlockRefresh>{child}</BlockRefresh>)}
    </div>
  );
}

function BlockRefresh({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLElement>(null);
  const { tick } = useLive();
  const [paused, setPaused] = useState<number | null>(null);
  const visibility = useEffectEvent((near: boolean) => {
    setPaused(last => near ? null : (last ?? tick));
  });
  useEffect(() => {
    if (!ref.current || typeof IntersectionObserver === 'undefined') return;
    // Catch up just before the block scrolls into view.
    const observer = new IntersectionObserver(entries => {
      for (const entry of entries) visibility(entry.isIntersecting);
    }, { rootMargin: '240px 0px' });
    observer.observe(ref.current);
    return () => observer.disconnect();
  }, []);
  return <BlockRef.Provider value={ref}><PausedAt.Provider value={paused}>{children}</PausedAt.Provider></BlockRef.Provider>;
}

/**
 * One block of a section: its title with the block's own controls on the
 * right, then its numbers, chart and table. How the numbers are defined is
 * a hint behind an (i) after the title. Blocks are
 * set apart by space and a thin rule, not by cards.
 */
export function StatBlock({ id, title, tools, wide, note, children }: {
  id: string;
  title: string;
  tools?: ReactNode;
  /** Spans both columns of the grid. */
  wide?: boolean;
  note?: ReactNode;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const ref = useContext(BlockRef);
  return (
    <section ref={ref} className={wide ? 'stat-block wide' : 'stat-block'} data-block={id} aria-labelledby={'block-' + id}>
      <div className="block-head">
        <div className="block-title">
          <h2 id={'block-' + id}>{title}</h2>
          {note && <Hint icon label={t('stats.noteLabel', { title })} tip={note} tipClass="block-note" />}
        </div>
        {tools && <div className="tools">{tools}</div>}
      </div>
      {children}
    </section>
  );
}

/** The block's line of numbers; a legend, when there is one, sits at its right end. */
export function Nums({ children, legend }: { children: ReactNode; legend?: ReactNode }) {
  return (
    <div className="block-nums">
      <div className="nums">{children}</div>
      {legend}
    </div>
  );
}

/**
 * One number of a block: what it is, the value, and its change against the
 * previous period when the two can be compared.
 */
export function Num({ label, value, title, sub, delta, range, testId }: {
  label: string;
  value: string;
  /** Why the value is missing, shown on hover. */
  title?: string;
  /** What the value is made of, such as the counts behind a share. */
  sub?: string;
  delta?: Delta | null;
  /** The comparison period as words, "30 天". */
  range?: string;
  testId?: string;
}) {
  const { t } = useI18n();
  return (
    <span className="num-item" data-testid={testId}>
      <span className="num-label">{label}</span>
      <b className="num-value" title={title}>
        {value}
      </b>
      {sub && <span className="num-sub">{sub}</span>}
      {/* A value that is missing has no change to state either. */}
      {delta && delta.text !== DASH && range && (
        <span className="num-delta">
          {t('usage.vsPrevious', { range })} <b className={delta.tone || undefined}>{delta.text}</b>
        </span>
      )}
    </span>
  );
}

/** The control under a shortened table: shows every row, or the first ones again. */
export function ShowAll({ open, total, onToggle, testId }: { open: boolean; total: number; onToggle: () => void; testId?: string }) {
  const { t } = useI18n();
  return (
    <button type="button" className="link-btn show-all" aria-expanded={open} onClick={onToggle} data-testid={testId}>
      {open ? t('stats.showFewer') : t('stats.showAll', { n: total })}
    </button>
  );
}
