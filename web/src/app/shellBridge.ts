import type { Lang } from '../lib/format';

// Hooks the desktop shell injects into both of its windows while they show the
// core's pages. The tray panel may call all of them; the main window may only
// open external links, and the shell refuses its calls to open and quit.
// Absent in a plain browser, where the panel's menu rows that need them are not
// rendered and external links open in a new tab.

export interface ShellBridge {
  /** Shows the main window; with a hash such as "#/?section=quality", on that page. */
  open(hash?: string): void;
  /** Opens an allowlisted external https URL in the system default browser. */
  openExternal?(url: string): void;
  /** Fits the tray panel window to its content height (logical px, clamped by the shell). */
  resizePanel?(height: number): void | Promise<void>;
  /** Syncs the resolved UI language to the tray menu, and optionally notifies the other window to reload settings. */
  syncPrefs?(lang: Lang, broadcast?: boolean): void | Promise<void>;
  quit(): void;
}

declare global {
  interface Window {
    __TOKENDOT_SHELL__?: ShellBridge;
  }
}

export function shell(): ShellBridge | null {
  return typeof window !== 'undefined' && window.__TOKENDOT_SHELL__ ? window.__TOKENDOT_SHELL__ : null;
}

/** Opens an external https URL via the desktop shell when present, or a new browser tab. */
export function openExternalUrl(url: string): void {
  if (!url) return;
  const sh = shell();
  if (sh?.openExternal) {
    sh.openExternal(url);
    return;
  }
  window.open(url, '_blank', 'noopener,noreferrer');
}
