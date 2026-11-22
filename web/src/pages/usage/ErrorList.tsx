import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { apiGet } from '../../lib/api';
import type { ErrorSpan, ErrorSpans, SpanText } from '../../lib/api-types';
import { fmtDayTime, fmtTime, type Translate } from '../../lib/format';

const ERROR_TYPES = ['rate_limit', 'server_error', 'auth', 'other'];

/** "Rate limited" for an API error group, the tool's own name for a tool group. */
export function groupLabel(g: { type: string; name: string }, t: Translate): string {
  if (g.type === 'llm') return ERROR_TYPES.includes(g.name) ? t(`errorType.${g.name}`) : g.name;
  return g.name;
}

/**
 * The failures of one group, newest first: time, model or tool, session and
 * project, three lines of what it said; a click shows all of it.
 */
export function ErrorList({ data, days, empty, onOpenSession }: {
  data: ErrorSpans;
  /** Write the day before the time, for periods longer than today. */
  days?: boolean;
  /** Said when the group has nothing to list. */
  empty?: string;
  /** Makes the session title a link that opens the session page. */
  onOpenSession?: (id: string) => void;
}) {
  const { t } = useI18n();
  // Keyed by span, so a live refresh keeps the open one open.
  const [open, setOpen] = useState<string | null>(null);
  if (data.spans.length === 0)
    return (
      <section>
        <div className="pop-row">
          <span className="l">{empty ?? t('popover.errors.none')}</span>
        </div>
      </section>
    );
  return (
    <section>
      <ul className="pop-errs" data-testid="error-spans">
        {data.spans.map(sp => (
          <SpanItem key={sp.id} sp={sp} days={days} onOpenSession={onOpenSession} open={open === sp.id} onToggle={() => setOpen(open === sp.id ? null : sp.id)} />
        ))}
      </ul>
      {data.total > data.spans.length && <p className="pop-note">{t('popover.errors.more', { n: data.spans.length, total: data.total })}</p>}
      {data.redacted > 0 && <p className="pop-note">{t('popover.errors.redacted', { n: data.redacted })}</p>}
    </section>
  );
}

function SpanItem({ sp, open, days, onOpenSession, onToggle }: {
  sp: ErrorSpan;
  open: boolean;
  days?: boolean;
  onOpenSession?: (id: string) => void;
  onToggle: () => void;
}) {
  const { t, lang } = useI18n();
  const head = [days ? fmtDayTime(sp.ts, lang) : fmtTime(sp.ts), sp.name, sp.error_status ? String(sp.error_status) : ''].filter(Boolean).join(' · ');
  const title = sp.session_title || t('sessions.untitled');
  const where = onOpenSession ? (
    <>
      <a
        href={'#/sessions?session=' + encodeURIComponent(sp.session_id)}
        className={sp.session_title ? 'session-link' : 'session-link untitled'}
        data-error-session={sp.session_id}
        onClick={e => {
          e.preventDefault();
          onOpenSession(sp.session_id);
        }}
      >
        {title}
      </a>
      {sp.project_name && ' · ' + sp.project_name}
    </>
  ) : (
    [title, sp.project_name].filter(Boolean).join(' · ')
  );
  return (
    <li className={open ? 'pop-err open' : 'pop-err'} data-id={sp.id}>
      <button type="button" className="pop-link pop-err-head" aria-expanded={open} onClick={onToggle}>
        <span className="pop-err-what">{head}</span>
        <span className="l">{t(`agent.${sp.agent}`)}</span>
        <Chevron down={open} />
      </button>
      <div className="pop-err-where">{where}</div>
      {!sp.available ? (
        <div className="pop-err-none">{t('popover.errors.unavailable')}</div>
      ) : open ? (
        <ErrorDetail sp={sp} />
      ) : (
        // A click on the excerpt opens it too; once open, the text stays selectable.
        <div className="pop-err-text clamp" onClick={onToggle}>
          {sp.text || t('popover.errors.empty')}
        </div>
      )}
    </li>
  );
}

/**
 * The whole failure. A tool call also shows what it was asked to do, which
 * the list leaves out; that and the longer output come from the span's own
 * text endpoint.
 */
function ErrorDetail({ sp }: { sp: ErrorSpan }) {
  const { t } = useI18n();
  const tool = sp.type === 'tool';
  const res = useResource<SpanText>(tool ? `span:${sp.id}` : null, s => apiGet('/content/span', { id: sp.id }, s), { live: false });
  const full = tool && res.data?.available ? res.data : null;
  const output = full ? full.output : sp.text;
  const cut = full ? full.output_truncated : sp.truncated;
  return (
    <div className="pop-err-detail" data-testid="error-detail">
      {full?.input && (
        <>
          <div className="pop-h">{t('popover.errors.input')}</div>
          <pre className="pop-err-text">{full.input}</pre>
        </>
      )}
      {tool && <div className="pop-h">{t('popover.errors.output')}</div>}
      <pre className="pop-err-text">{output || t('popover.errors.empty')}</pre>
      {cut && <p className="pop-note">{t('popover.errors.cut')}</p>}
    </div>
  );
}

function Chevron({ down }: { down?: boolean }) {
  return (
    <span className={down ? 'chev down' : 'chev'} aria-hidden="true">
      ›
    </span>
  );
}
