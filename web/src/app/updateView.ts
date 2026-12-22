import type { UpdateNotes, UpdateStatus } from '../lib/api-types';
import type { Lang, Translate } from '../lib/format';
import type { ShellUpdate } from './shellBridge';

/** The newer release to point at, when there is one. */
export function newRelease(u: UpdateStatus | undefined): { version: string; url: string } | null {
  return u?.state === 'available' && u.latest && u.url ? { version: u.latest, url: u.url } : null;
}

/** What to show about a newer release, given the shell's side of the update. */
export type UpdateView =
  /** This install cannot update itself, or there is no shell: link to the release page. */
  | { kind: 'link'; version: string; url: string }
  /** It can: the release page and an Update button. */
  | { kind: 'update'; version: string; url: string }
  | { kind: 'downloading'; version: string; url: string; progress: number | null }
  /** Downloaded without a click: Restart to update. */
  | { kind: 'ready'; version: string; url: string }
  | { kind: 'installing'; version: string; url: string }
  | { kind: 'failed'; version: string; url: string; error: string };

export function updateView(u: UpdateStatus | undefined, s: ShellUpdate | null): UpdateView | null {
  const r = newRelease(u);
  if (!r) return null;
  if (!s?.supported) return { kind: 'link', ...r };
  const version = s.version ?? r.version;
  // A background download can have moved past the version cached by the core.
  const url = releasePage(version);
  switch (s.state) {
    case 'downloading':
      return { kind: 'downloading', version, url, progress: s.progress };
    case 'ready':
      return { kind: 'ready', version, url };
    case 'installing':
      return { kind: 'installing', version, url };
    case 'failed':
      return { kind: 'failed', version, url, error: s.error ?? '' };
    default:
      return { kind: 'update', ...r };
  }
}

export function releasePage(version: string): string {
  return 'https://github.com/710leo/tokendot/releases/tag/v' + encodeURIComponent(version);
}

export function downloadLabel(v: Extract<UpdateView, { kind: 'downloading' }>, t: Translate): string {
  return v.progress == null ? t('update.downloading', { version: v.version })
    : t('update.downloadingPct', { version: v.version, pct: Math.floor(v.progress * 100) });
}

export function localizedHighlights(highlights: UpdateNotes['highlights'] | null, lang: Lang) {
  const order: Lang[] = lang === 'zh-Hant' ? ['zh-Hant', 'zh', 'en'] : [lang, 'en'];
  for (const language of order) {
    const items = highlights?.[language];
    if (items?.length) return { language, items };
  }
  return null;
}

/** Bind the decision to the version shown when the dialog opened. A missing
 * summary is recoverable. A changed offer is not authorization to install it. */
export function reviewAction(v: UpdateView, version: string, notes: UpdateNotes | undefined) {
  if (v.version !== version || (notes && (notes.version !== version || notes.state === 'changed' || notes.state === 'disabled'))) return 'changed';
  if (v.kind === 'ready') return 'restart';
  if (v.kind === 'failed' || v.kind === 'link') return 'external';
  if (v.kind === 'update') return notes ? 'install' : 'loading';
  return 'busy';
}
