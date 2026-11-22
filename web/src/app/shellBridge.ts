// Hooks the desktop shell injects into the tray panel window. Absent in a
// plain browser, where the menu rows that need them are not rendered.

export interface ShellBridge {
  /** Shows the main window; with a hash such as "#/?section=quality", on that page. */
  open(hash?: string): void;
  settings(): void;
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
