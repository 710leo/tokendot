import { useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { LinesSkeleton } from '../../components/Skeleton';
import { apiGet } from '../../lib/api';
import type { ErrorGroup, ErrorGroups, ErrorSpan, ErrorSpans, SpanText, Today } from '../../lib/api-types';
import { fmtDayTime, fmtInt, fmtTime, type Translate } from '../../lib/format';

/** Failures listed for one group; the rest are counted, not shown. */
export const ERROR_LIMIT = 50;

const ERROR_TYPES = ['rate_limit', 'server_error', 'auth', 'other'];

/** "Rate limited" for an API error group, the tool's own name for a tool group. */
export function groupLabel(g: { type: string; name: string }, t: Translate): string {
  if (g.type === 'llm') return ERROR_TYPES.includes(g.name) ? t(`errorType.${g.name}`) : g.name;
  return g.name;
}

/**
 * Today's error count split up: API errors by type and failed tool calls by
 * tool. The range is the one the count was taken over, so the groups add up
 * to the number that was clicked, and both refresh together.
 */
export function ErrorGroupsView({ d, onBack, onGroup }: { d: Today; onBack: () => void; onGroup: (g: ErrorGroup) => void }) {
  const { t } = useI18n();
  const res = useResource<ErrorGroups>(`errors:${d.day_start}:${d.now}`, s => apiGet('/errors', { from: d.day_start, to: d.now }, s));
  return (
    <>
      <section>
        <BackRow title={t('popover.errors.title')} count={res.data?.total} onBack={onBack} />
      </section>
      <Block res={res} what={t('block.errors')} skeleton={<section><LinesSkeleton lines={4} /></section>} minHeight={120}>
        {data => <GroupList data={data} onGroup={onGroup} />}
      </Block>
    </>
  );
}

function GroupList({ data, onGroup }: { data: ErrorGroups; onGroup: (g: ErrorGroup) => void }) {
  const { t } = useI18n();
  if (data.groups.length === 0)
    return (
      <section>
        <div className="pop-row">
          <span className="l">{t('popover.errors.none')}</span>
        </div>
      </section>
    );
  const top = Math.max(...data.groups.map(g => g.count));
  const parts = [
    { type: 'llm', title: t('popover.errors.api') },
    { type: 'tool', title: t('popover.errors.tools') },
  ] as const;
  return (
    <>
      {parts.map(p => {
        const groups = data.groups.filter(g => g.type === p.type);
        if (!groups.length) return null;
        return (
          <section key={p.type} data-testid={`error-groups-${p.type}`}>
            <div className="pop-h">{p.title}</div>
            {groups.map(g => (
              <button type="button" className="pop-link pop-group" key={g.key} data-key={g.key} onClick={() => onGroup(g)}
                title={g.type === 'tool' ? t(`toolKind.${g.kind}`) : undefined}>
                <span className="pop-name">{groupLabel(g, t)}</span>
                <span className="bar" aria-hidden="true">
                  <i style={{ width: Math.max(2, (g.count / top) * 100) + '%' }} />
                </span>
                <span className="r">{fmtInt(g.count)}</span>
                <Chevron />
              </button>
            ))}
          </section>
        );
      })}
    </>
  );
}

/** The newest failures of one group, each with what it said. */
export function ErrorSpansView({ d, group, onBack }: { d: Today; group: ErrorGroup; onBack: () => void }) {
  const { t } = useI18n();
  const res = useResource<ErrorSpans>(`errors:${group.key}:${d.day_start}:${d.now}`, s =>
    apiGet('/errors/spans', { from: d.day_start, to: d.now, key: group.key, limit: ERROR_LIMIT }, s),
  );
  const what = group.type === 'llm' ? t('popover.errors.apiOf', { type: groupLabel(group, t) }) : t('popover.errors.toolOf', { tool: group.name });
  return (
    <>
      <section>
        <BackRow title={what} count={res.data?.total ?? group.count} onBack={onBack} />
      </section>
      <Block res={res} what={t('block.errors')} skeleton={<section><LinesSkeleton lines={6} /></section>} minHeight={160}>
        {data => <ErrorList data={data} />}
      </Block>
    </>
  );
}

/**
 * The failures of one group, newest first: time, model or tool, session and
 * project, three lines of what it said; a click shows all of it. The main
 * window's errors block uses it too, with dates and the session as a link.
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

function BackRow({ title, count, onBack }: { title: string; count?: number; onBack: () => void }) {
  const { t } = useI18n();
  return (
    <div className="pop-back">
      <button type="button" className="pop-link" onClick={onBack} aria-label={t('popover.errors.back')} data-testid="errors-back">
        <span aria-hidden="true">‹</span>
        <span className="pop-name">{title}</span>
      </button>
      {count != null && <span className="r">{fmtInt(count)}</span>}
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
