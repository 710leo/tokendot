import { useI18n } from '../../app/i18n';
import { shell } from '../../app/shellBridge';
import { useResource } from '../../app/useResource';
import { Block } from '../../components/Block';
import { Dot } from '../../components/controls';
import { LinesSkeleton } from '../../components/Skeleton';
import { apiGet } from '../../lib/api';
import type { RateLimitRow, Today } from '../../lib/api-types';
import { OTHER, OTHER_KEY, slotColor, slotsFor } from '../../lib/colors';
import { comparable, daysBefore, earliestData } from '../../lib/compare';
import { useLive } from '../../app/live';
import { fmtInt, fmtTime, fmtTok, fmtUSD, type Translate } from '../../lib/format';
import { errorsOf, tokensOf } from '../../lib/metrics';
import { timeZone } from '../../lib/time';

/**
 * The tray panel (ui-design.md §3.1): today at a glance, like a system menu.
 * The desktop shell loads this route in a 340 px window.
 */
export function PopoverPage() {
  const { t } = useI18n();
  const res = useResource<Today>('today', s => apiGet('/today', { tz: timeZone() }, s));
  const sh = shell();
  return (
    <main className="pop" aria-label="TokenDot" data-testid="popover">
      <Block res={res} what={t('block.today')} skeleton={<section><LinesSkeleton lines={5} /></section>} minHeight={160}>
        {d => <TodayView d={d} />}
      </Block>
      {sh && (
        <section className="pop-menu">
          <button type="button" className="pop-item" onClick={() => sh.open()}>
            <span>{t('popover.open')}</span>
          </button>
          <button type="button" className="pop-item" onClick={() => sh.settings()}>
            <span>{t('popover.settings')}</span>
          </button>
          <button type="button" className="pop-item" onClick={() => sh.quit()}>
            <span>{t('popover.quit')}</span>
          </button>
        </section>
      )}
    </main>
  );
}

/** Rows shown before the rest fold into "other": the panel is a glance, not a table. */
const MAX_MODELS = 5;

function TodayView({ d }: { d: Today }) {
  const { t } = useI18n();
  const { status } = useLive();
  const cost = d.totals.cost_usd;
  // A $0.00 row (error-only models such as "unknown") says nothing. Unpriced
  // models stay: "no price" is information, not zero.
  const models = d.by_model.filter(m => m.cost_usd > 0 || m.unpriced_requests > 0);
  const shown = models.slice(0, MAX_MODELS);
  const rest = models.slice(MAX_MODELS);
  const slots = slotsFor('model', shown.map(m => m.key));
  const top = shown[0]?.cost_usd ?? 0;
  const rows = shown.map(m => ({
    key: m.key,
    name: m.name,
    cost: m.cost_usd,
    tokens: tokensOf(m.tokens),
    noPrice: m.unpriced_requests > 0 && m.cost_usd === 0,
    color: slotColor(slots.get(m.key)),
    title: undefined as string | undefined,
  }));
  if (rest.length)
    rows.push({
      key: OTHER_KEY,
      name: t('group.other'),
      cost: rest.reduce((a, m) => a + m.cost_usd, 0),
      tokens: rest.reduce((a, m) => a + tokensOf(m.tokens), 0),
      noPrice: false,
      color: slotColor(OTHER),
      title: rest.map(m => m.name).join(', '),
    });
  // The baseline needs all 7 previous days on record; otherwise it compares with gaps.
  const baselineOk = d.baseline_cost_usd != null && comparable(daysBefore(d.day_start, 7), earliestData(status?.overview.agents));
  const codex = d.rate_limits.filter(r => r.agent === 'codex').sort((a, b) => a.window_minutes - b.window_minutes);
  return (
    <>
      <section>
        <div className="pop-row">
          <span className="l">{t('popover.todayAt', { time: fmtTime(d.now) })}</span>
          {baselineOk && <span className="l" data-testid="baseline">{baselineText(cost, d.baseline_cost_usd!, t)}</span>}
        </div>
        <div className="pop-today">{fmtUSD(cost)}</div>
        <div className="pop-row">
          <span className="l">{t('measure.tokens')}</span>
          <span className="r">{fmtTok(tokensOf(d.totals.tokens))}</span>
        </div>
        <div className="pop-row">
          <span className="l">{t('popover.requests')}</span>
          <span className="r">{fmtInt(d.totals.requests)}</span>
        </div>
        <div className="pop-row">
          <span className="l">{t('usage.col.errors')}</span>
          <span className="r">{fmtInt(errorsOf(d.totals))}</span>
        </div>
      </section>
      <section>
        <div className="pop-h">{t('popover.byModel')}</div>
        {rows.length === 0 ? (
          <div className="pop-row">
            <span className="l">{t('popover.noUsage')}</span>
          </div>
        ) : (
          rows.map(m => (
            <div className="pop-model" key={m.key} data-key={m.key} title={m.title}>
              <span className="ident">
                <Dot color={m.color} />
                <span className="pop-name">{m.name}</span>
              </span>
              <span className="bar" aria-hidden="true">
                <i style={{ width: Math.min(100, Math.max(2, top ? (m.cost / top) * 100 : 0)) + '%', background: m.color }} />
              </span>
              <span className="tok">{fmtTok(m.tokens)}</span>
              <span className="r">{m.noPrice ? t('popover.noPrice') : fmtUSD(m.cost)}</span>
            </div>
          ))
        )}
      </section>
      <section data-testid="limits">
        {codex.map(r => (
          <LimitRow key={r.name} r={r} now={d.now} />
        ))}
        <div className="pop-row" style={codex.length ? { marginTop: 6 } : undefined}>
          <span>{t('popover.limitOf', { agent: 'Claude Code', window: t('popover.limit') })}</span>
          <span className="l" title={t('popover.ccLimitWhy')}>
            {t('popover.ccLimitNone')}
          </span>
        </div>
      </section>
    </>
  );
}

function LimitRow({ r, now }: { r: RateLimitRow; now: number }) {
  const { t } = useI18n();
  const pct = Math.max(0, Math.min(100, r.used_percent));
  const used = t('popover.used', { pct: Math.round(r.used_percent) });
  return (
    <div className="limit">
      <div className="pop-row">
        <span>{t('popover.limitOf', { agent: 'Codex', window: windowName(r.window_minutes, t) })}</span>
        <span className="r">{used}</span>
      </div>
      <div className="meter" role="img" aria-label={used}>
        <i style={{ width: pct + '%' }} />
      </div>
      {r.resets_at > now && (
        <div className="pop-row">
          <span className="l">{t('popover.resetsIn', { span: countdown(r.resets_at - now, t) })}</span>
        </div>
      )}
    </div>
  );
}

function windowName(min: number, t: Translate): string {
  if (min === 10080) return t('popover.window.week');
  if (min % 1440 === 0) return t('popover.window.days', { n: min / 1440 });
  if (min % 60 === 0) return t('popover.window.hours', { n: min / 60 });
  return t('popover.window.minutes', { n: min });
}

export function countdown(ms: number, t: Translate): string {
  const totalM = Math.max(1, Math.round(ms / 60_000));
  const d = Math.floor(totalM / 1440), h = Math.floor((totalM % 1440) / 60), m = totalM % 60;
  if (d > 0) return t('countdown.dh', { d, h });
  if (h > 0) return t('countdown.hm', { h, m });
  return t('countdown.m', { m });
}

/** Compared with the same time of day on the previous seven days, never with whole days. */
function baselineText(cost: number, baseline: number, t: Translate): string {
  if (baseline <= 0) return cost > 0 ? t('popover.vsBaselineNone') : t('popover.vsBaselineFlat');
  const r = cost / baseline - 1;
  if (Math.abs(r) < 0.005) return t('popover.vsBaselineFlat');
  return t(r > 0 ? 'popover.vsBaselineUp' : 'popover.vsBaselineDown', { pct: Math.round(Math.abs(r) * 100) });
}
