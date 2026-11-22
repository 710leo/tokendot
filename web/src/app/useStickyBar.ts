import { useEffect, useLayoutEffect, useRef, useState } from 'react';

/**
 * For a bar that stays at the top of the window while the page scrolls. The
 * window's scroll padding follows the bar's height, so focus, scrollIntoView
 * and useScrollTo stop below the bar instead of under it. `stuck` is true
 * once the page has scrolled, for the line between the bar and the content.
 */
export function useStickyBar<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [stuck, setStuck] = useState(false);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const root = document.documentElement;
    // A hidden page (a session open over it) measures 0 and pads nothing.
    const pad = () => {
      root.style.scrollPaddingTop = el.offsetHeight + 'px';
    };
    pad();
    const ro = new ResizeObserver(pad);
    ro.observe(el);
    return () => {
      ro.disconnect();
      root.style.scrollPaddingTop = '';
    };
  }, []);
  useEffect(() => {
    const onScroll = () => setStuck(window.scrollY > 0);
    onScroll();
    window.addEventListener('scroll', onScroll, { passive: true });
    return () => window.removeEventListener('scroll', onScroll);
  }, []);
  return { ref, stuck };
}
