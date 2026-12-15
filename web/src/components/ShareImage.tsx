import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { useI18n } from '../app/i18n';
import type { ShellDownload } from '../app/shellBridge';

type Status = { kind: 'idle' } | { kind: 'copied' } | { kind: 'copyFailed' } | { kind: 'saved'; name: string } | { kind: 'saveFailed' };

const canCopy = () => typeof ClipboardItem !== 'undefined' && typeof navigator.clipboard?.write === 'function';

/**
 * A modal preview of an image to share, with Save and Copy, and room above
 * the preview for controls that change the image. The image is drawn when the
 * dialog opens and again whenever drawKey changes, from the data and theme of
 * that moment; the last image stays up while the next one is made. Save
 * downloads the PNG: a browser shows its own download, and in the desktop app
 * the shell puts it in the Downloads folder and says under which name, as a
 * `tokendot:download` event.
 */
export function ShareImageDialog({ title, alt, fileName, draw, drawKey = '', children, onClose }: {
  title: string;
  alt: string;
  fileName: string;
  draw: () => HTMLCanvasElement;
  /** What the image shows: a new value draws it again. */
  drawKey?: string;
  children?: ReactNode;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const [img, setImg] = useState<{ blob: Blob; url: string } | null>(null);
  const [status, setStatus] = useState<Status>({ kind: 'idle' });
  // Every image made while the dialog is open: a download may still be reading an earlier one.
  const urls = useRef(new Set<string>());

  useEffect(() => {
    const d = ref.current;
    if (d && !d.open) d.showModal();
    const made = urls.current;
    return () => {
      for (const u of made) URL.revokeObjectURL(u);
      made.clear();
    };
  }, []);

  useEffect(() => {
    let live = true;
    setStatus({ kind: 'idle' });
    draw().toBlob(blob => {
      if (!blob || !live) return;
      const url = URL.createObjectURL(blob);
      urls.current.add(url);
      setImg({ blob, url });
    }, 'image/png');
    return () => {
      live = false;
    };
    // Drawn again only when what it shows changes.
  }, [drawKey]);

  useEffect(() => {
    const onDownload = (e: Event) => {
      const d = (e as CustomEvent<ShellDownload>).detail;
      if (!d || !urls.current.has(d.url)) return;
      setStatus(d.ok ? { kind: 'saved', name: d.name || fileName } : { kind: 'saveFailed' });
    };
    window.addEventListener('tokendot:download', onDownload);
    return () => window.removeEventListener('tokendot:download', onDownload);
  }, [fileName]);

  const copy = async () => {
    if (!img) return;
    try {
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': img.blob })]);
      setStatus({ kind: 'copied' });
    } catch {
      setStatus({ kind: 'copyFailed' });
    }
  };
  const save = () => {
    if (!img) return;
    setStatus({ kind: 'idle' });
    const a = document.createElement('a');
    a.href = img.url;
    a.download = fileName;
    document.body.append(a);
    a.click();
    a.remove();
  };

  const statusText =
    status.kind === 'copied' ? t('share.copied')
    : status.kind === 'copyFailed' ? t('share.copyFailed')
    : status.kind === 'saved' ? t('share.saved', { name: status.name })
    : status.kind === 'saveFailed' ? t('share.saveFailed')
    : '';

  return (
    // A click on the dialog itself is on its backdrop: the body fills the box.
    <dialog ref={ref} className="share-dialog" aria-labelledby={titleId} onClose={onClose} onClick={e => e.target === e.currentTarget && ref.current?.close()} data-testid="share-dialog">
      <div className="share-body">
        <div className="share-head">
          <h2 id={titleId}>{title}</h2>
          <button type="button" className="btn plain share-close" aria-label={t('action.close')} title={t('action.close')} onClick={() => ref.current?.close()}>
            ×
          </button>
        </div>
        {children}
        <div className="share-preview">{img ? <img src={img.url} alt={alt} data-testid="share-image" /> : <div className="share-wait" aria-busy="true" />}</div>
        <div className="share-actions">
          <p className="share-status" aria-live="polite">
            {statusText}
          </p>
          <button type="button" className="btn" onClick={save} disabled={!img}>
            {t('share.save')}
          </button>
          {canCopy() && (
            <button type="button" className="btn primary" onClick={copy} disabled={!img}>
              {t('share.copy')}
            </button>
          )}
        </div>
      </div>
    </dialog>
  );
}
