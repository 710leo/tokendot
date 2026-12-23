import { useMemo } from 'react';
import { useI18n } from '../../app/i18n';
import { fmtInt } from '../../lib/format';
import { parseDiff, type DiffFile } from '../../lib/evals';

/** Files with more lines than this start closed: they are lock files and generated code more often than not. */
const LONG_FILE = 400;
/** Past this many lines in all, only the first files are open. */
const LONG_DIFF = 1500;

export function Diff({ diff, truncated, empty }: { diff: string; truncated?: boolean; empty?: string }) {
  const { t } = useI18n();
  const files = useMemo(() => parseDiff(diff), [diff]);
  if (files.length === 0) return <p className="muted section-empty">{empty ?? t('evals.diff.empty')}</p>;
  let shown = 0;
  return (
    <div className="diff">
      {files.map(f => {
        const open = f.lines.length <= LONG_FILE && shown <= LONG_DIFF;
        shown += f.lines.length;
        return <File key={f.path} f={f} open={open} />;
      })}
      {truncated && <p className="foot-note">{t('evals.diff.truncated')}</p>}
    </div>
  );
}

function File({ f, open }: { f: DiffFile; open: boolean }) {
  const { t } = useI18n();
  return (
    <details open={open}>
      <summary>
        <span className="mono">{f.path}</span>
        {f.change && <span className="muted">{t('evals.diff.' + f.change)}</span>}
        <span className="diff-count">
          {f.binary ? t('evals.diff.binary') : (
            <>
              <span className="good-text">+{fmtInt(f.added)}</span> <span className="bad-text">−{fmtInt(f.removed)}</span>
            </>
          )}
        </span>
      </summary>
      {f.lines.length > 0 && (
        <pre>
          {f.lines.map((l, i) => (
            <span key={i} className={'diff-' + l.kind}>
              {(l.kind === 'add' ? '+' : l.kind === 'del' ? '−' : l.kind === 'same' ? ' ' : '') + l.text + '\n'}
            </span>
          ))}
        </pre>
      )}
    </details>
  );
}
