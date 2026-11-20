import { useI18n } from '../../app/i18n';
import type { Report, ReportDimension, RuleMetric } from '../../lib/api-types';
import { fmtDay, fmtDayTime, fmtInt, fmtTok, fmtUSD } from '../../lib/format';
import { fmtRuleMetric, markClass, outcomeCounts, verdictDot } from '../../lib/report';
import { DotStrip } from './DotStrip';
import { metricLabel } from './labels';

/**
 * One report, laid out as the mockup's report page. Text the model wrote
 * (highlights, reasons, suggestions) is shown as plain text in the language
 * the report was written in; it is never translated or parsed as markup.
 */
export function ReportView({ r, onOpenSession }: { r: Report; onOpenSession: (id: string) => void }) {
  const { t, lang } = useI18n();
  const prevLabel = (m: RuleMetric) => t('report.prev', { v: fmtRuleMetric(m.previous, m.unit, t) });
  return (
    <div data-testid="report" data-report={r.id}>
      <p className="sub">
        {t('report.sub', {
          from: fmtDay(r.from, lang),
          to: fmtDay(r.to - 1, lang),
          eligible: fmtInt(r.eligible),
          sampled: fmtInt(r.sampled),
          failed: r.failed_reviews > 0 ? t('report.failedReviews', { failed: fmtInt(r.failed_reviews) }) : '',
          created: fmtDayTime(r.created_at, lang),
        })}
        {r.language !== lang && ' ' + t('report.writtenIn', { language: t('report.language.' + r.language) })}
      </p>

      <div className="lead" lang={r.language === 'zh' ? 'zh-CN' : 'en'}>
        {r.highlights.length > 0 && (
          <>
            <h2>{t('report.highlights')}</h2>
            <ol data-testid="highlights">
              {r.highlights.map((h, i) => (
                <li key={i}>{h}</li>
              ))}
            </ol>
          </>
        )}
        {r.suggestions.length > 0 && (
          <>
            <h2>{t('report.suggestions')}</h2>
            <ol data-testid="suggestions">
              {r.suggestions.map((s, i) => (
                <li key={i}>
                  {s.text}
                  <span className="muted" lang={lang === 'zh' ? 'zh-CN' : 'en'}>
                    {' '}
                    {t('report.recheckBy', { metric: metricLabel(s.metric, t) })}
                  </span>
                </li>
              ))}
            </ol>
          </>
        )}
      </div>

      <div className="auto" style={{ gridTemplateColumns: `200px repeat(${Math.max(1, r.autonomy.metrics.length)}, minmax(0, 1fr))` }} data-testid="autonomy">
        <div>
          <div className="k">{t('dimension.autonomy')}</div>
          <div className="v">L{r.autonomy.level}</div>
          <div className="p">{t('autonomy.level.' + r.autonomy.level)}</div>
        </div>
        {r.autonomy.metrics.map(m => (
          <div key={m.id}>
            <div className="k">{metricLabel(m.id, t)}</div>
            <div className="v">{fmtRuleMetric(m.current, m.unit, t)}</div>
            <div className="p">{prevLabel(m)}</div>
          </div>
        ))}
      </div>

      <div className="key">
        <span>{t('report.keyIntro')}</span>
        {(['done', 'partial', 'not', 'na'] as const).map(m => (
          <span key={m}>
            <i className={'u ' + markClass(m)} aria-hidden="true" />
            {t('mark.' + m)}
          </span>
        ))}
      </div>

      <div className="dim dim-head" aria-hidden="true">
        <div>{t('report.col.dimension')}</div>
        <div>{t('report.col.verdict')}</div>
        <div className="metric">
          <span>{t('report.col.metrics')}</span>
          <span>{t('report.col.current')}</span>
          <span className="prev">{t('report.col.previous')}</span>
        </div>
        <div className="behave">
          <span>{t('report.col.behaviors')}</span>
          <span>{t('report.col.done')}</span>
          <span className="prev">{t('report.col.previous')}</span>
        </div>
      </div>
      {r.dimensions.map(d => (
        <DimensionRow key={d.id} d={d} r={r} onOpenSession={onOpenSession} />
      ))}

      <p className="foot-note" data-testid="report-usage">
        {t('report.usage', {
          calls: fmtInt(r.usage.calls),
          tokens: fmtTok(r.usage.input_tokens + r.usage.output_tokens),
          cost: fmtUSD(r.usage.cost_usd),
          reviewer: r.reviewer || '–',
        })}
      </p>
    </div>
  );
}

function DimensionRow({ d, r, onOpenSession }: { d: ReportDimension; r: Report; onOpenSession: (id: string) => void }) {
  const { t } = useI18n();
  const dot = verdictDot(d.verdict);
  const outcomes = d.id === 'iteration' ? outcomeCounts(r.outcomes) : null;
  return (
    <div className="dim" data-dimension={d.id}>
      <div className="name">{t('dimension.' + d.id)}</div>
      <div>
        <div className="verdict">
          {dot && <i className="dot" style={{ background: dot === 'critical' ? 'var(--critical)' : 'var(--warn)' }} aria-hidden="true" />}
          <span>{t('verdict.' + d.verdict)}</span>
        </div>
        {d.reason && (
          <p className="reason" lang={r.language === 'zh' ? 'zh-CN' : 'en'}>
            {d.reason}
          </p>
        )}
      </div>
      <div className="rows">
        {d.metrics.length === 0 ? (
          <span className="muted">{t('report.noMetrics')}</span>
        ) : (
          d.metrics.map(m => (
            <div className="metric" key={m.id} data-metric={m.id}>
              <span>{metricLabel(m.id, t)}</span>
              <span className="cur">{fmtRuleMetric(m.current, m.unit, t)}</span>
              <span className="prev">{fmtRuleMetric(m.previous, m.unit, t)}</span>
            </div>
          ))
        )}
      </div>
      <div className="rows">
        {d.behaviors.length === 0 && !outcomes ? (
          <span className="muted">{t('report.noBehaviors')}</span>
        ) : (
          d.behaviors.map(b => {
            const label = metricLabel(b.id, t);
            return (
              <div className="behave" key={b.id} data-behavior={b.id}>
                <span>{label}</span>
                <span className="strip-cell">
                  <DotStrip b={b} label={label} onOpen={onOpenSession} />
                  <span className="cnt">
                    {b.done}/{b.applicable}
                  </span>
                </span>
                <span className="prev">{b.prev_done != null && b.prev_applicable != null ? `${b.prev_done}/${b.prev_applicable}` : '–'}</span>
              </div>
            );
          })
        )}
        {outcomes && (
          <div className="outcomes" data-testid="outcomes">
            <span className="muted">{t('report.outcomes')}</span>
            {(['first_try', 'minor_fixes', 'rework', 'abandoned_or_unclear'] as const).map(k => (
              <span key={k}>
                {t('outcome.' + k)} <b>{outcomes[k]}</b>
              </span>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
