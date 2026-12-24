import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useI18n } from '../../app/i18n';
import { ApiFailure, apiPost } from '../../lib/api';
import type { Finding, FindingEvidence, FindingsResult, GoodPattern } from '../../lib/api-types';
import { findingPrompt } from '../../lib/ask';
import { fmtMetric, fmtUSD2, TREND_BLOCK } from '../../lib/findings';
import { fmtDay, fmtDayTime, fmtUSD, type Translate } from '../../lib/format';
import { AskAgent } from '../../components/AskAgent';
import { Hint } from '../../components/controls';
import { Snippet } from '../../components/Snippet';
import { evidenceDetail, findingText, goodText } from './text';
import { timeZone } from '../../lib/time';

/**
 * A finding: the observation on the left, impact, recheck metric and
 * decision on the right, and a link to the statistics block that shows its
 * topic over time.
 */
export function FindingCard({ f, onResult, onOpenSession, onTrend }: {
  f: Finding;
  onResult: (r: FindingsResult) => void;
  onOpenSession: (id: string) => void;
  onTrend: (f: Finding) => void;
}) {
  const { t, lang } = useI18n();
  const text = findingText(f, t);
  const trend = TREND_BLOCK[f.id];
  const prompt = findingPrompt(f, text.title, text.basis, t, lang);
  return (
    <article className="finding" data-finding={f.id} data-state={f.state}>
      <div>
        <h3>{text.title}</h3>
        <dl className="facts">
          <dt>{t('findings.basis')}</dt>
          <dd>{text.basis}</dd>
          {f.evidence.length > 0 && (
            <>
              <dt>{t('findings.trigger')}</dt>
              <dd>
                <EvidenceList f={f} onOpenSession={onOpenSession} />
              </dd>
            </>
          )}
          <dt>{t('findings.advice')}</dt>
          <dd>
            {text.advice}
            {text.snippet && <Snippet code={text.snippet} />}
          </dd>
        </dl>
      </div>
      <div className="aside">
        <Impact f={f} />
        <div>
          {/* The metric's name stays in sight: the columns cannot be read without it. */}
          <div className="k k-hint">
            {text.metric}
            <Hint icon label={t('stats.noteLabel', { title: text.metric })} tip={t('findings.recheckTip', { metric: text.metric })} />
          </div>
          <MiniColumns f={f} label={text.metric} />
          {f.state !== 'new' && f.state !== 'ignored' && f.adopted_at > 0 && <Baseline f={f} />}
          {trend && (
            <a
              className="trend-link"
              href={`#/?section=${trend.section}&block=${trend.block}`}
              data-trend={f.id}
              onClick={e => {
                e.preventDefault();
                onTrend(f);
              }}
            >
              {t('findings.trend')} →
            </a>
          )}
        </div>
        <Decision f={f} onResult={onResult} />
        {prompt && <AskAgent prompt={prompt} />}
      </div>
    </article>
  );
}

export function GoodCard({ g }: { g: GoodPattern }) {
  const { t } = useI18n();
  const text = goodText(g, t);
  return (
    <article className="finding good" data-good={g.id}>
      <div>
        <h3>{text.title}</h3>
        <p>{text.basis}</p>
      </div>
    </article>
  );
}

function Impact({ f }: { f: Finding }) {
  const { t } = useI18n();
  if (f.impact.kind === 'none') return null;
  const confirmed = f.impact.kind === 'confirmed';
  return (
    <div data-testid="impact">
      <div className="k k-hint">
        {t('findings.impact')}
        <Hint icon label={t('stats.noteLabel', { title: t('findings.impact') })} tip={confirmed ? t('findings.impact.confirmedNote') : t('findings.impact.estimatedNote')} />
      </div>
      <div className="v">{confirmed ? fmtUSD(f.impact.usd) : t('findings.impact.estimated', { low: fmtUSD2(f.impact.low), high: fmtUSD2(f.impact.high) })}</div>
    </div>
  );
}

/** Four weekly values as small columns, the current week emphasized, the number under each. */
function MiniColumns({ f, label }: { f: Finding; label: string }) {
  const { t } = useI18n();
  const vals = f.metric.values;
  const max = Math.max(1e-9, ...vals.map(v => v ?? 0));
  const texts = vals.map(v => fmtMetric(v, f.metric.unit));
  return (
    <div className="mini" role="img" aria-label={t('findings.weeksAria', { metric: label, values: texts.join(t('list.sep')) })}>
      {vals.map((v, i) => (
        <div key={i} className={i === vals.length - 1 ? 'current' : undefined}>
          {v != null && <i style={{ height: Math.max(2, (v / max) * 26) + 'px' }} />}
          {texts[i]}
        </div>
      ))}
    </div>
  );
}

function Baseline({ f }: { f: Finding }) {
  const { t, lang } = useI18n();
  return <div className="n" data-testid="baseline-line">{t('findings.baseline', { value: fmtMetric(f.baseline, f.metric.unit), date: fmtDay(f.adopted_at, lang) })}</div>;
}

/** The trigger point, plus the other evidence behind a "show more" control. */
function EvidenceList({ f, onOpenSession }: { f: Finding; onOpenSession: (id: string) => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [first, ...rest] = f.evidence;
  return (
    <>
      <EvidenceLine f={f} e={first!} onOpenSession={onOpenSession} />
      {rest.length > 0 && (
        <>
          {open && (
            <ul className="evidence-more">
              {rest.map((e, i) => (
                <li key={i}>
                  <EvidenceLine f={f} e={e} onOpenSession={onOpenSession} />
                </li>
              ))}
            </ul>
          )}
          <button type="button" className="link-btn" aria-expanded={open} onClick={() => setOpen(o => !o)}>
            {open ? t('findings.less') : t('findings.more', { n: rest.length })}
          </button>
        </>
      )}
    </>
  );
}

function EvidenceLine({ f, e, onOpenSession }: { f: Finding; e: FindingEvidence; onOpenSession: (id: string) => void }) {
  const { t, lang } = useI18n();
  const detail = evidenceDetail(f.id, e, t);
  const link = (
    <a
      href={'#/sessions?session=' + encodeURIComponent(e.session_id)}
      className={e.title ? 'session-link' : 'session-link untitled'}
      data-evidence-session={e.session_id}
      onClick={ev => {
        ev.preventDefault();
        onOpenSession(e.session_id);
      }}
    >
      {e.title || t('sessions.untitled')}
    </a>
  );
  return (
    <span className="evidence">
      {withNode(triggerTemplate(e, t, fmtDayTime(e.ts, lang)), link)}
      {detail && <span className="muted"> · {detail}</span>}
    </span>
  );
}

const SLOT = '\u0000';

function triggerTemplate(e: FindingEvidence, t: Translate, time: string): string {
  const key = e.project ? (e.turn > 0 ? 'pt' : 'p') : e.turn > 0 ? 't' : 'none';
  return t('findings.trigger.' + key, { time, project: e.project, turn: e.turn, title: SLOT });
}

/** Puts a node where the template had the title, so the title can be a link inside a sentence. */
function withNode(text: string, node: ReactNode): ReactNode {
  const [before, after] = text.split(SLOT);
  return (
    <>
      {before}
      {node}
      {after}
    </>
  );
}

type Target = 'adopted' | 'ignored' | 'new';

/** The buttons for the finding's state. Each decision re-renders the page from the server's answer. */
function Decision({ f, onResult }: { f: Finding; onResult: (r: FindingsResult) => void }) {
  const { t } = useI18n();
  const [busy, setBusy] = useState<Target | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [asking, setAsking] = useState(false);
  const [reason, setReason] = useState('');
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (asking) input.current?.focus();
  }, [asking]);

  const send = (state: Target, why = '') => {
    setBusy(state);
    setError(null);
    // tz is not in the contract for this call, but the answer is a whole result
    // whose window depends on it; sent so the server can match GET /findings.
    apiPost<FindingsResult>(`/findings/${encodeURIComponent(f.id)}/state`, { state, reason: why }, { tz: timeZone() }).then(
      r => {
        setBusy(null);
        setAsking(false);
        onResult(r);
      },
      (e: unknown) => {
        setBusy(null);
        const msg = e instanceof ApiFailure ? (e.code === 'network' ? t('error.network') : e.message) : String(e);
        setError(t('findings.saveFailed', { reason: msg }));
      },
    );
  };
  const label = (target: Target, text: string) => (busy === target ? t('findings.saving') : text);

  let buttons: ReactNode;
  if (f.state === 'new' && asking) {
    buttons = (
      <form
        className="ignore-form"
        onSubmit={e => {
          e.preventDefault();
          send('ignored', reason.trim());
        }}
      >
        <input
          ref={input}
          type="text"
          value={reason}
          maxLength={200}
          aria-label={t('findings.reasonLabel')}
          placeholder={t('findings.reasonPlaceholder')}
          onChange={e => setReason(e.target.value)}
          onKeyDown={e => {
            if (e.key === 'Escape') {
              e.preventDefault();
              setAsking(false);
            }
          }}
        />
        <div className="actions">
          <button type="submit" className="btn" disabled={!!busy}>
            {label('ignored', t('action.confirmIgnore'))}
          </button>
          <button type="button" className="btn plain" disabled={!!busy} onClick={() => setAsking(false)}>
            {t('action.cancel')}
          </button>
        </div>
      </form>
    );
  } else if (f.state === 'new') {
    buttons = (
      <div className="actions">
        <button type="button" className="btn primary" disabled={!!busy} onClick={() => send('adopted')}>
          {label('adopted', t('action.adopt'))}
        </button>
        <button type="button" className="btn plain" disabled={!!busy} onClick={() => setAsking(true)}>
          {t('action.ignore')}
        </button>
      </div>
    );
  } else if (f.state === 'ignored') {
    buttons = (
      <div className="actions">
        <button type="button" className="btn" disabled={!!busy} onClick={() => send('new')}>
          {label('new', t('action.restore'))}
        </button>
      </div>
    );
  } else {
    buttons = (
      <div className="actions">
        <button type="button" className="btn plain" disabled={!!busy} onClick={() => send('new')}>
          {label('new', t('action.unadopt'))}
        </button>
      </div>
    );
  }
  return (
    <div className="decision" aria-busy={!!busy || undefined}>
      {f.state === 'ignored' && f.reason && <div className="n reason">{t('findings.reasonShown', { reason: f.reason })}</div>}
      {buttons}
      {error && (
        <div className="save-error" role="alert">
          {error}
        </div>
      )}
    </div>
  );
}
