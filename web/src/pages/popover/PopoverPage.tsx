import { useEffect, useRef, type ReactNode } from 'react';
import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import { openExternalUrl, shell } from '../../app/shellBridge';
import { newRelease, useUpdate } from '../../app/update';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Dot, Hint } from '../../components/controls';
import { LinesSkeleton } from '../../components/Skeleton';
import { apiGet } from '../../lib/api';
import type { CodexResetForecast, GeminiResetEvent, GeminiResetStatus, RateLimitRow, Today } from '../../lib/api-types';
import { OTHER, OTHER_KEY, slotColor, slotsFor } from '../../lib/colors';
import { countdown, countdownShort, fmtDayTime, fmtTime, fmtTok, fmtTokIn, fmtUSD, windowName, windowShort } from '../../lib/format';
import { tokensOf } from '../../lib/metrics';
import { timeZone } from '../../lib/time';
import { codexResetView, type CodexResetView } from './codexReset';
import { geminiResetView, type GeminiResetView } from './geminiReset';
import { hasClaudeCode } from './limits';
import { panelTargetHeight } from './panelSize';
import { pickResetHost, type ResetTone } from './resetReminder';

/**
 * The tray panel: today's usage at a glance, like a
 * system menu. Comparisons, requests and errors are the main window's.
 * The desktop shell loads this route in a 340 px window.
 */
export function PopoverPage() {
  const { t, lang } = useI18n();
  const tz = timeZone();
  const res = useResource<Today>('today', s => apiGet('/today', { tz }, s));
  const sh = shell();
  const { scroller, body, thumb } = usePanelFrame(sh?.resizePanel);
  const today = res.error ? undefined : res.data;
  const codex = limitsOf(today, 'codex');
  const gemini = limitsOf(today, 'agy');
  const codexResetHost = pickResetHost(codex);
  const geminiResetHost = pickResetHost(gemini);
  // The reset reminders load on their own, so a slow or offline network never
  // blocks today's panel. They are fetched here, not in the badges, because the
  // credit at the bottom of the panel needs to know which ones are shown.
  const codexReset = useResource<CodexResetForecast>(codexResetHost ? `codex-reset:${lang}:${tz}` : null, s => apiGet('/codex/reset-forecast', { tz, lang }, s));
  const geminiReset = useResource<GeminiResetStatus>(geminiResetHost ? 'gemini-reset' : null, s => apiGet('/gemini/reset-status', undefined, s));
  const latestCodexTs = codex.reduce((m, r) => Math.max(m, r.ts), 0) || null;
  const codexView = today && codexResetHost && codexReset.data ? codexResetView(codexReset.data, today.now, latestCodexTs, lang, t) : null;
  const geminiView = today && geminiResetHost && geminiReset.data
    ? geminiResetView(geminiReset.data, today.now, lang, t, gemini.find(r => r.name === geminiResetHost))
    : null;
  const codexCredit = codexView ? codexReset.data?.source : undefined;
  const geminiCredit = geminiView ? geminiReset.data?.source : undefined;
  const hasCredit = Boolean(codexCredit || geminiCredit);
  const release = newRelease(useUpdate().data);
  return (
    <main className="pop" aria-label="TokenDot" data-testid="popover">
      <div className="pop-scroll" ref={scroller}>
        <div className="pop-body" ref={body}>
          <Block res={res} what={t('block.today')} skeleton={<section><LinesSkeleton lines={5} /></section>} minHeight={160}>
            {d => (
              <TodayView
                d={d}
                codex={codex}
                gemini={gemini}
                codexResetHost={codexResetHost}
                codexReset={codexReset.data}
                codexView={codexView}
                geminiResetHost={geminiResetHost}
                geminiReset={geminiReset.data}
                geminiView={geminiView}
                onOpen={sh ? () => sh.open() : undefined}
              />
            )}
          </Block>
          {/* A newer release, the credit and Quit end the scrolling content rather than staying pinned:
              they are read or used now and then, not at every glance. The tray icon's menu also has Quit.
              The credit and Quit share the last row, so a newer release gets a line of its own above it. */}
          {release && (
            <div className="pop-update-row">
              <button type="button" className="pop-reset-tip-link pop-update" data-testid="update-notice" onClick={() => openExternalUrl(release.url)}>
                {t('update.available', { version: release.version })}
              </button>
            </div>
          )}
          {(hasCredit || sh) && (
            <footer className="pop-foot">
              {hasCredit && <ResetCredit codex={codexCredit} gemini={geminiCredit} />}
              {sh && (
                <div className="pop-actions">
                  {res.error && (
                    <button type="button" className="pop-item" onClick={() => sh.open()}>
                      {t('popover.open')}
                    </button>
                  )}
                  <button type="button" className="pop-item" onClick={() => sh.quit()}>
                    {t('popover.quit')}
                  </button>
                </div>
              )}
            </footer>
          )}
        </div>
      </div>
      <i className="pop-thumb" ref={thumb} hidden aria-hidden="true" />
    </main>
  );
}

function limitsOf(d: Today | undefined, agent: string): RateLimitRow[] {
  return d ? d.rate_limits.filter(r => r.agent === agent).sort((a, b) => a.window_minutes - b.window_minutes) : [];
}

/** Gap between the thumb and the panel's top and bottom edges, and its shortest length, in px. */
const THUMB_INSET = 6;
const THUMB_MIN = 24;

/**
 * Fits the tray panel window to its content height up to PANEL_MAX_HEIGHT, and
 * drives the panel's scroll bar as a menu's: drawn over the content so it takes
 * no width, shown while the panel scrolls and briefly when it opens, and draggable.
 * A styled native bar can't do this: WebKit does not repaint it when a class
 * changes, and a hidden one keeps its width.
 */
function usePanelFrame(resizePanel?: (height: number) => void | Promise<void>) {
  const scroller = useRef<HTMLDivElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const thumb = useRef<HTMLElement>(null);
  useEffect(() => {
    const el = scroller.current, inner = body.current, th = thumb.current;
    if (!el || !inner || !th) return;
    let timer = 0;
    let lastHeight = 0;
    const syncHeight = () => {
      if (!resizePanel) return;
      const cs = getComputedStyle(el);
      const padY = (parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0);
      const next = panelTargetHeight(inner.getBoundingClientRect().height, padY);
      if (next == null || next === lastHeight) return;
      lastHeight = next;
      void Promise.resolve(resizePanel(next)).catch(() => {
        // Retry on the next resize or focus if the shell call failed while restarting.
        lastHeight = 0;
      });
    };
    const metrics = () => {
      const range = el.scrollHeight - el.clientHeight;
      const track = el.clientHeight - 2 * THUMB_INSET;
      const size = Math.max(THUMB_MIN, track * el.clientHeight / el.scrollHeight);
      return { range, travel: track - size, size };
    };
    const place = () => {
      syncHeight();
      const { range, travel, size } = metrics();
      th.hidden = range <= 1;
      if (range <= 1) return;
      th.style.height = `${size}px`;
      th.style.transform = `translateY(${THUMB_INSET + el.scrollTop / range * travel}px)`;
    };
    const flash = () => {
      place();
      th.classList.add('on');
      clearTimeout(timer);
      timer = window.setTimeout(() => th.classList.remove('on'), 1000);
    };
    let drag: { y: number; top: number } | null = null;
    const down = (e: PointerEvent) => {
      e.preventDefault();
      th.setPointerCapture(e.pointerId);
      drag = { y: e.clientY, top: el.scrollTop };
      th.classList.add('drag');
    };
    const move = (e: PointerEvent) => {
      if (!drag) return;
      const { range, travel } = metrics();
      el.scrollTop = drag.top + (e.clientY - drag.y) * range / travel;
    };
    const up = () => {
      drag = null;
      th.classList.remove('drag');
    };
    const ro = new ResizeObserver(place);
    ro.observe(el);
    ro.observe(inner);
    place();
    el.addEventListener('scroll', flash, { passive: true });
    // The shell shows the same page again on every tray click, which focuses the window.
    window.addEventListener('focus', flash);
    th.addEventListener('pointerdown', down);
    th.addEventListener('pointermove', move);
    th.addEventListener('pointerup', up);
    th.addEventListener('pointercancel', up);
    return () => {
      clearTimeout(timer);
      ro.disconnect();
      el.removeEventListener('scroll', flash);
      window.removeEventListener('focus', flash);
      th.removeEventListener('pointerdown', down);
      th.removeEventListener('pointermove', move);
      th.removeEventListener('pointerup', up);
      th.removeEventListener('pointercancel', up);
    };
  }, [resizePanel]);
  return { scroller, body, thumb };
}

/** Rows shown before the rest fold into "other": the panel is a glance, not a table. */
const MAX_MODELS = 5;

interface TodayViewProps {
  d: Today;
  codex: RateLimitRow[];
  gemini: RateLimitRow[];
  codexResetHost: string | undefined;
  codexReset: CodexResetForecast | undefined;
  codexView: CodexResetView | null;
  geminiResetHost: string | undefined;
  geminiReset: GeminiResetStatus | undefined;
  geminiView: GeminiResetView | null;
  onOpen?: () => void;
}

function TodayView({ d, codex, gemini, codexResetHost, codexReset, codexView, geminiResetHost, geminiReset, geminiView, onOpen }: TodayViewProps) {
  const { t } = useI18n();
  const { status } = useLive();
  // Tokens lead and cost follows: what was used matters more than its API price.
  const tokens = tokensOf(d.totals.tokens);
  // A row without tokens (error-only models such as "unknown") says nothing.
  const models = d.by_model.filter(m => tokensOf(m.tokens) > 0).sort((a, b) => tokensOf(b.tokens) - tokensOf(a.tokens));
  const shown = models.slice(0, MAX_MODELS);
  const rest = models.slice(MAX_MODELS);
  const slots = slotsFor('model', shown.map(m => m.key));
  const rows = shown.map(m => ({
    key: m.key,
    name: m.name,
    cost: m.cost_usd,
    tokens: tokensOf(m.tokens),
    noPrice: m.unpriced_requests > 0 && m.cost_usd === 0,
    color: slotColor(slots.get(m.key)),
    members: undefined as string | undefined,
  }));
  if (rest.length)
    rows.push({
      key: OTHER_KEY,
      name: t('group.other'),
      cost: rest.reduce((a, m) => a + m.cost_usd, 0),
      tokens: rest.reduce((a, m) => a + tokensOf(m.tokens), 0),
      noPrice: false,
      color: slotColor(OTHER),
      members: rest.map(m => m.name).join(', '),
    });
  const claude = limitsOf(d, 'claude-code');
  const kimi = limitsOf(d, 'kimi-code');
  const geminiHostRow = gemini.find(r => r.name === geminiResetHost);
  const showClaudeMissing = claude.length === 0 && hasClaudeCode(status);
  const hasLimits = codex.length > 0 || claude.length > 0 || showClaudeMissing || gemini.length > 0 || kimi.length > 0;
  return (
    <>
      {/* Today: the total, then the strip and rows that split it by model, read as one block. */}
      <section className="pop-day">
        <div className="pop-top">
          <div className="pop-head-top">
            <div className="pop-when">{t('popover.todayAt', { time: fmtTime(d.now) })}</div>
            {onOpen && (
              <button type="button" className="pop-item pop-open" onClick={onOpen}>
                <span className="pop-open-label">{t('popover.open')}</span>
                <OpenIcon />
              </button>
            )}
          </div>
          <div className="pop-head-main">
            <div className="pop-today">
              {fmtTok(tokens)}
              <span className="pop-unit">{t('measure.tokens')}</span>
            </div>
            <div className="pop-cost" data-testid="today-cost" title={t('scope.apiPrice')}>
              <span className="sr-only">{t('measure.cost')}</span>
              <span className="pop-cost-v">{fmtUSD(d.totals.cost_usd)}</span>
            </div>
          </div>
        </div>
        {rows.length === 0 ? (
          <div className="pop-row pop-empty">
            <span className="l">{t('popover.noUsage')}</span>
          </div>
        ) : (
          <div className="pop-models" role="group" aria-label={t('popover.byModel')}>
            {/* Today's tokens as one strip, split by model; the rows below are its legend and its numbers. */}
            <div className="pop-strip" aria-hidden="true">
              {rows.map(m => (
                <i key={m.key} style={{ flexGrow: m.tokens, background: m.color }} />
              ))}
            </div>
            {/* Each row is tokens only, in the total's unit; its API-priced cost is in the hover,
                because the total above answers what today was worth and the main window ranks the models by cost. */}
            {rows.map(m => {
              const tok = fmtTokIn(m.tokens, tokens);
              const cost = m.noPrice ? t('popover.noPrice') : `${fmtUSD(m.cost)} · ${t('scope.apiPrice')}`;
              const title = [m.members, tok === fmtTok(m.tokens) ? '' : fmtTok(m.tokens), cost].filter(Boolean).join('\n');
              return (
                <div className="pop-model" key={m.key} data-key={m.key} title={title}>
                  <span className="ident">
                    <Dot color={m.color} />
                    <span className="pop-name">{m.name}</span>
                  </span>
                  <span className="r">{tok}</span>
                </div>
              );
            })}
          </div>
        )}
      </section>
      {hasLimits && (
        // One small table: the header names the used share and the reset time once, each agent has a line
        // with its global reset reminder at the right end, and each window one row under it.
        <section className="pop-limits" data-testid="limits">
          <div className="lim-head">
            <span className="t">{t('popover.limitsHead')}</span>
            <span className="c">{t('popover.limitsUsed')}</span>
            <span className="c">{t('popover.limitsResetsIn')}</span>
          </div>
          {codex.length > 0 && (
            <LimitGroup agent="Codex" rows={codex} now={d.now}
              note={codexResetHost && codexView && codexReset ? <CodexResetBadge f={codexReset} view={codexView} /> : undefined} />
          )}
          {claude.length ? (
            <LimitGroup agent="Claude Code" rows={claude} now={d.now} />
          ) : showClaudeMissing ? (
            <div className="lim-group" data-agent="claude-code">
              <div className="lim-agent">
                <span className="lim-agent-name">Claude Code</span>
                <Hint className="lim-none" tip={t('popover.ccLimitWhy')}>
                  {t('popover.ccLimitNone')}
                </Hint>
              </div>
            </div>
          ) : null}
          {gemini.length > 0 && (
            <LimitGroup agent="Gemini" rows={gemini} now={d.now}
              note={geminiHostRow && geminiView && geminiReset
                ? <GeminiResetBadge data={geminiReset} view={geminiView} quota={geminiHostRow} now={d.now} />
                : undefined} />
          )}
          {kimi.length > 0 && <LimitGroup agent="Kimi Code" rows={kimi} now={d.now} />}
        </section>
      )}
    </>
  );
}

/** An agent's line, with its reset reminder at the right end, then one row per limit window. */
function LimitGroup({ agent, rows, now, note }: { agent: string; rows: RateLimitRow[]; now: number; note?: ReactNode }) {
  return (
    <div className="lim-group" data-agent={rows[0]?.agent}>
      <div className="lim-agent">
        <span className="lim-agent-name">{agent}</span>
        {note}
      </div>
      {rows.map(r => <LimitRow key={r.name} agent={agent} r={r} now={now} />)}
    </div>
  );
}

/**
 * One limit window: its short name ("5h", "7d"), the bar, the used share and the time to its reset.
 * The full name is in the hover and for screen readers. Past its reset time the stored reading is out
 * of date: the window has started over and nothing newer was recorded, so the row says so instead of
 * showing the old percentage.
 */
function LimitRow({ agent, r, now }: { agent: string; r: RateLimitRow; now: number }) {
  const { t } = useI18n();
  const reset = r.resets_at > 0 && r.resets_at <= now;
  const pct = reset ? 0 : Math.max(0, Math.min(100, r.used_percent));
  const used = reset ? t('popover.limitReset') : t('popover.used', { pct: Math.round(r.used_percent) });
  const until = r.resets_at - now;
  const left = until > 0 ? countdown(until, t) : '';
  const full = t('popover.limitOf', { agent, window: windowName(r.window_minutes, t) });
  const label = [full, used, left && t('popover.resetsIn', { span: left })].filter(Boolean).join(' · ');
  // Near the end of a window the bar takes the status colors; the percentage beside it says the same in words.
  const level = reset ? '' : pct >= LIMIT_CRITICAL ? 'critical' : pct >= LIMIT_WARN ? 'warn' : '';
  return (
    <div className={reset ? 'limit reset' : 'limit'} data-agent={r.agent} data-name={r.name} title={label}>
      <span className="limit-win">
        <span aria-hidden="true">{windowShort(r.window_minutes)}</span>
        <span className="sr-only">{label}</span>
      </span>
      <div className={level ? 'meter ' + level : 'meter'} aria-hidden="true">
        <i style={{ width: pct + '%' }} />
      </div>
      {reset ? (
        <span className="limit-wide" aria-hidden="true">{used}</span>
      ) : (
        <>
          <span className="limit-used" aria-hidden="true">{Math.round(r.used_percent)}%</span>
          <span className="limit-left" aria-hidden="true">{until > 0 ? countdownShort(until) : ''}</span>
        </>
      )}
    </div>
  );
}

/**
 * Codex's global reset badge, at the right end of the Codex line in the limits.
 * Hover shows forecast details and post link; click opens codex-reset.com.
 */
function CodexResetBadge({ f, view }: { f: CodexResetForecast; view: CodexResetView }) {
  const { t } = useI18n();
  const tip = (
    <span className="pop-reset-tip-body">
      <span className="pop-reset-tip-title">{t('popover.codexReset.label')}</span>
      {view.quiet && <span className="pop-reset-tip-line">{t('popover.codexReset.quietTip')}</span>}
      {view.windowLabel && <span className="pop-reset-tip-line">{t('popover.codexReset.window', { label: view.windowLabel })}</span>}
      {view.summary && <span className="pop-reset-tip-quote">{view.summary}</span>}
      {view.postUrl && (
        <span className="pop-reset-tip-line">
          <button type="button" className="pop-reset-tip-link" onClick={() => openExternalUrl(view.postUrl!)}>
            {t('popover.codexReset.viewPost')}
          </button>
        </span>
      )}
      {view.staleReading && <span className="pop-reset-tip-line">{t('popover.codexReset.staleReading')}</span>}
      {f.prob_24h != null && f.prob_48h != null && (
        <span className="pop-reset-tip-meta">{t('popover.codexReset.odds', { p24: f.prob_24h, p48: f.prob_48h })}</span>
      )}
      {view.typicalRange && <span className="pop-reset-tip-meta">{t('popover.codexReset.typical', { range: view.typicalRange })}</span>}
      {view.lastResetText && <span className="pop-reset-tip-meta">{t('popover.codexReset.lastReset', { time: view.lastResetText })}</span>}
      {f.stale && <span className="pop-reset-tip-meta">{t('popover.codexReset.cached')}</span>}
      <span className="pop-reset-tip-foot">{t('popover.codexReset.disclaimer')}</span>
    </span>
  );
  return (
    <ResetBadge id="codex-reset" state={f.state} source={f.source} text={view.statusText} shown={view.badgeText} tone={view.tone}
      label={t('popover.codexReset.label')} openSource={t('popover.codexReset.openSource')} tip={tip} />
  );
}

function GeminiResetBadge({ data, view, quota, now }: { data: GeminiResetStatus; view: GeminiResetView; quota: RateLimitRow; now: number }) {
  const { t, lang } = useI18n();
  const notice = data.notice;
  const confirmed = data.last_confirmed;
  const confirmedAt = confirmed?.confirmed_at;
  const noticeAt = notice?.announcement_at;
  const active = view.state === 'announced' || view.state === 'rolling_out';
  const showNotice = notice != null && noticeAt != null && (noticeAt > (confirmedAt ?? 0) || active);
  const read = view.quota;
  const windowLabel = windowName(quota.window_minutes, t);
  const tip = (
    <span className="pop-reset-tip-body">
      <span className="pop-reset-tip-title">{t('popover.geminiReset.label')}</span>
      {active && <span className="pop-reset-tip-line">
        {notice?.expected_at && notice.expected_at > now && view.state === 'announced'
          ? t('popover.geminiReset.expected', { when: fmtDayTime(notice.expected_at, lang) })
          : view.text}
      </span>}
      {read && <span className="pop-reset-tip-line">
        {read.state === 'restarted'
          ? t('popover.geminiReset.quotaRestarted', { window: windowLabel, time: fmtDayTime(read.at, lang) })
          : read.state === 'unchanged'
            ? t('popover.geminiReset.quotaUnchanged', { window: windowLabel, time: fmtDayTime(read.at, lang) })
            : t('popover.geminiReset.quotaOlder')}
      </span>}
      {showNotice && (
        <GeminiResetDetails event={notice} title={t(view.noticeExpired && read?.state !== 'restarted' ? 'popover.geminiReset.expiredAt' : 'popover.geminiReset.announcedAt', { time: fmtDayTime(noticeAt, lang) })} />
      )}
      {confirmed && confirmedAt != null && !showNotice && (
        <GeminiResetDetails event={confirmed} title={t('popover.geminiReset.lastConfirmed', { time: fmtDayTime(confirmedAt, lang) })} />
      )}
      {view.state === 'confirmed_recent' && confirmedAt != null && confirmedAt > quota.ts && (
        <span className="pop-reset-tip-line">{t('popover.geminiReset.staleReading')}</span>
      )}
      {!read && <span className="pop-reset-tip-meta">{t('popover.geminiReset.personalQuota')}</span>}
      {confirmed && confirmedAt != null && showNotice && <PreviousGeminiReset event={confirmed} at={confirmedAt} />}
      {data.stale && <span className="pop-reset-tip-meta">{t('popover.geminiReset.stale')}</span>}
      <span className="pop-reset-tip-foot">{t('popover.geminiReset.source', { time: fmtDayTime(data.updated_at, lang) })}</span>
    </span>
  );
  return (
    <ResetBadge id="gemini-reset" state={view.state} source={data.source} text={view.text} shown={view.badgeText} tone={view.tone}
      label={t('popover.geminiReset.label')} openSource={t('popover.geminiReset.openSource')} tip={tip} />
  );
}

/** The last confirmed reset under a newer notice: one line, set apart so it does not read as that notice's completion. */
function PreviousGeminiReset({ event, at }: { event: GeminiResetEvent; at: number }) {
  const { t, lang } = useI18n();
  const sources = event.sources ?? [];
  const post = sources.find(s => s.published_at === at) ?? sources[sources.length - 1];
  return (
    <span className="pop-reset-prev">
      <span>{t('popover.geminiReset.lastConfirmed', { time: fmtDayTime(at, lang) })}</span>
      {post && (
        <button type="button" className="pop-reset-tip-link" onClick={() => openExternalUrl(post.url)}>
          {t(post.published_at === at ? 'popover.geminiReset.confirmationPost' : 'popover.geminiReset.sourcePost')}
        </button>
      )}
    </span>
  );
}

function GeminiResetDetails({ event, title }: { event: GeminiResetEvent; title: string }) {
  const { t, lang } = useI18n();
  const models = event.all_models ? t('popover.geminiReset.allModels') : event.models?.join(', ') || 'Gemini';
  const plans = event.affected_plans?.join(', ');
  return (
    <span className="pop-reset-detail">
      <span className="pop-reset-tip-line">{title}</span>
      <span className="pop-reset-tip-meta">
        {t('popover.geminiReset.models', { models })}
        {event.affected_users === 'all_users' && <> · {t('popover.geminiReset.allUsers')}</>}
        {plans && <> · {t('popover.geminiReset.plans', { plans })}</>}
      </span>
      {event.sources?.length ? (
        <span className="pop-reset-tip-links">
          {event.sources.map(post => (
            <button key={post.url} type="button" className="pop-reset-tip-link" onClick={() => openExternalUrl(post.url)}
              title={post.published_at ? fmtDayTime(post.published_at, lang) : undefined}>
              {t(post.published_at != null && post.published_at === event.confirmed_at
                ? 'popover.geminiReset.confirmationPost' : 'popover.geminiReset.sourcePost')}
            </button>
          ))}
        </span>
      ) : null}
    </span>
  );
}

/**
 * Visible credit for the reset reminders, at the end of the same panel as the
 * data: codex-reset.com requires "Data: codex-reset.com" with a link on the
 * surface where its data appears, and NextReset asks to be credited. Each name
 * shows only while its reminder does.
 */
function ResetCredit({ codex, gemini }: { codex?: string; gemini?: string }) {
  const { t } = useI18n();
  return (
    <div className="pop-reset-credit" data-testid="reset-credit">
      {t('popover.resetCredit')}
      {codex && (
        <button type="button" className="pop-reset-tip-link" onClick={() => openExternalUrl(codex)}>codex-reset.com</button>
      )}
      {codex && gemini && ' · '}
      {gemini && (
        <button type="button" className="pop-reset-tip-link" onClick={() => openExternalUrl(gemini)}>NextReset</button>
      )}
    </div>
  );
}

function ResetBadge({ id, state, source, text, shown, tone, label, openSource, tip }: {
  id: string; state: string; source: string; text: string; shown: string; tone: ResetTone; label: string; openSource: string; tip: ReactNode;
}) {
  return (
    <span className="pop-reset" data-testid={id} data-state={state}>
      <Hint
        focusable={false}
        className={`pop-reset-status ${tone}`}
        tipClass="pop-reset-tip"
        tip={tip}
        testId={`${id}-status`}
        tipTestId={`${id}-tip`}
      >
        <button
          type="button"
          className="pop-reset-btn"
          aria-label={`${label}, ${text}, ${openSource}`}
          onClick={() => openExternalUrl(source)}
        >
          {shown}
        </button>
      </Hint>
    </span>
  );
}

function OpenIcon() {
  return (
    <svg width="11" height="11" viewBox="0 0 12 12" aria-hidden="true">
      <path d="M4 2.5h5.5V8M9.5 2.5 2.5 9.5" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

/** Used shares at which a limit's bar turns to warning, then critical. */
const LIMIT_WARN = 80;
const LIMIT_CRITICAL = 95;

