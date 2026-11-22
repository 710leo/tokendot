import { useEffect } from 'react';

/** How long the target is kept in view while the content above it loads. */
const SETTLE_MS = 4000;
/** Space left above the target, so its title is not flush with the window's edge or a bar stuck to it. */
const ABOVE_PX = 12;

/**
 * Brings the element a link pointed at into view when it appears, and keeps
 * it there while what is above it finishes loading and changes height. Any
 * scrolling, click or key by the user ends that, so the page never pulls
 * them back. A null selector does nothing.
 */
export function useScrollTo(selector: string | null): void {
  useEffect(() => {
    if (!selector) return;
    const main = document.querySelector('main') ?? document.body;
    const align = () => {
      const el = document.querySelector<HTMLElement>(selector);
      // A hidden page (a session open over it) has no layout to scroll to.
      if (!el || !el.offsetParent) return;
      // The scroll padding is the height of a bar stuck to the top (useStickyBar).
      const bar = parseFloat(getComputedStyle(document.documentElement).scrollPaddingTop) || 0;
      const top = el.getBoundingClientRect().top + window.scrollY - ABOVE_PX - bar;
      if (Math.abs(top - window.scrollY) > 1) window.scrollTo(0, top);
    };
    const ro = new ResizeObserver(() => align());
    ro.observe(main);
    align();
    const events = ['wheel', 'touchstart', 'keydown', 'pointerdown'] as const;
    const stop = () => {
      ro.disconnect();
      clearTimeout(timer);
      for (const e of events) window.removeEventListener(e, stop);
    };
    const timer = setTimeout(stop, SETTLE_MS);
    for (const e of events) window.addEventListener(e, stop, { passive: true });
    return stop;
  }, [selector]);
}
