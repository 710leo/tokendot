import type { Lang } from '../lib/format';

// Hooks the desktop shell injects into both of its windows while they show the
// core's pages. The tray panel may call all of them; the main window may only
// open external links, sync preferences and update, and the shell refuses its
// calls to open and quit.
// Absent in a plain browser, where the panel's menu rows that need them are not
// rendered and external links open in a new tab.

/** The shell's side of an in-app update. */
export interface ShellUpdate {
  /** Whether this install can update itself: the macOS app, the Windows setup and the Linux AppImage. */
  supported: boolean;
  state: 'idle' | 'downloading' | 'ready' | 'installing' | 'failed';
  /** The version being downloaded, downloaded or installed. */
  version: string | null;
  /** From 0 to 1 while downloading, when the size is known. */
  progress: number | null;
  error: string | null;
  stage?: 'download' | 'install' | 'changed' | null;
  manual?: boolean;
  highlights?: Record<string, string[]> | null;
}

/**
 * The detail of the `tokendot:download` event the shell sends the main
 * window when a download it let through ends. It lets only PNG images the
 * core's page made (blob: URLs of its own) and saves them to the Downloads
 * folder.
 */
export interface ShellDownload {
  /** The blob: URL that was downloaded. */
  url: string;
  ok: boolean;
  /** The file name in the Downloads folder, which the webview may have numbered to keep it unique. */
  name: string | null;
}

export interface ShellBridge {
  /** Shows the main window; with a hash such as "#/?section=quality", on that page. */
  open(hash?: string): void;
  /** Opens an allowlisted external https URL in the system default browser. */
  openExternal?(url: string): void;
  /** Fits the tray panel window to its content height (logical px, clamped by the shell). */
  resizePanel?(height: number): void | Promise<void>;
  /** Syncs the resolved UI language to the tray menu, and optionally notifies the other window to reload settings. */
  syncPrefs?(lang: Lang, broadcast?: boolean): void | Promise<void>;
  /** Tells the shell the newer version the core found (null for none) and returns the shell's side of the update. Changes arrive as `tokendot:update` events. */
  updateState?(offer: string | null): Promise<ShellUpdate>;
  /** A panel request opens the main window. Only the main window can consume it or confirm. */
  reviewUpdate?(): Promise<void>;
  takeUpdateReview?(): Promise<boolean>;
  startUpdate?(action: 'download' | 'install' | 'restart', expectedVersion: string): Promise<void>;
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
