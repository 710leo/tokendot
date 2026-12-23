import { useId, useLayoutEffect, useRef, type ReactNode } from 'react';
import { useI18n } from '../app/i18n';

/** A modal dialog with a title, a scrolling body and its actions below. Esc and a click outside close it. */
export function Dialog({ title, onClose, actions, wide, testId, children }: {
  title: string;
  onClose: () => void;
  actions: ReactNode;
  wide?: boolean;
  testId?: string;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const titleId = useId();
  useLayoutEffect(() => {
    const d = dialog.current!;
    const previous = document.activeElement;
    if (!d.open) d.showModal();
    heading.current?.focus();
    return () => {
      d.close();
      if (previous instanceof HTMLElement && previous.isConnected) previous.focus();
    };
  }, []);
  return (
    <dialog ref={dialog} className={wide ? 'dialog wide' : 'dialog'} aria-labelledby={titleId} data-testid={testId}
      onCancel={e => { e.preventDefault(); onClose(); }} onClick={e => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="update-body">
        <div className="update-heading">
          <h2 ref={heading} id={titleId} tabIndex={-1}>{title}</h2>
          <button type="button" className="btn update-close" aria-label={t('action.close')} onClick={onClose}>×</button>
        </div>
        <div className="dialog-content">{children}</div>
        <div className="update-actions">{actions}</div>
      </div>
    </dialog>
  );
}
