import { useEffect, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import type { Update } from '../../app/route';
import { useResource, WindowContext } from '../../app/useResource';
import { useScrollTo } from '../../app/useScrollTo';
import { useStickyBar } from '../../app/useStickyBar';
import { ErrorBlock } from '../../components/Block';
import { FilterChip, Hint, Segmented } from '../../components/controls';
import { apiGet, type Params } from '../../lib/api';
import type { Habits, HeadSummary, Project, Summary, TableRow, Totals, TurnStats } from '../../lib/api-types';
import { fmtDay, fmtDayTime, fmtFullDateTime, fmtFullDay, fmtPct, fmtUSD, type Translate } from '../../lib/format';
import { AGENTS, GROUPS, ORIGINS, UNITS, type HashState } from '../../lib/hash';
import { hasUsage } from '../../lib/metrics';
import { comparable, earliestData, previousFrom } from '../../lib/compare';
import { BUCKET_MS, customHasTime, rangeHours, spanOf, timeZone } from '../../lib/time';
import { EmptyState, scopeEmptyText } from '../EmptyState';
import { SessionHost } from '../sessions/SessionView';
import { useSessionReturn } from '../sessions/useSessionReturn';
import { ActivityBlock } from './ActivityBlock';
import { CacheBlock } from './CacheBlock';
import { CompositionBlock } from './CompositionBlock';
import { ContextBlock } from './ContextBlock';
import { ErrorsBlock } from './ErrorsBlock';
import { HabitsBlock, PressureBlock } from './HabitBlocks';
import { Heads } from './Heads';
import { LatencyBlock } from './LatencyBlock';
import { LimitYieldBlock } from './LimitYieldBlock';
import { LimitsBlock } from './LimitsBlock';
import { groupName, periodLabel } from './measures';
import { ModelSpeedBlock } from './ModelSpeedBlock';
import { ModelsBlock } from './ModelsBlock';
import { RangePicker } from './RangePicker';
import { GroupSelect, SpendBlock } from './SpendBlock';
import { ToolHealthBlock } from './ToolHealthBlock';
import { ToolResultsBlock, useToolRows } from './ToolResultsBlock';
import { InterruptsBlock, TimePartsBlock, TurnsBlock, type TurnsData } from './TurnBlocks';
import { UploadBlock } from './UploadBlock';

/**
 * Renders again each time the clock passes a multiple of `step`, so a range
 * of hours keeps rolling while no new data arrives. 0 turns it off. A hidden
 * page does not roll; the step it missed is taken when it shows again.
 */
function useClock(step: number): void {
  const [, setTurn] = useState(0);
  useEffect(() => {
    if (!step) return;
    const turn = () => setTurn(n => n + 1);
    const due = () => {
      if (document.hidden) document.addEventListener('visibilitychange', turn, { once: true });
      else turn();
    };
    const id = setTimeout(due, step - (Date.now() % step) + 50);
    return () => {
      clearTimeout(id);
      document.removeEventListener('visibilitychange', turn);
    };
  });
}

/**
 * The statistics page: the range and filters apply to
 * everything; three section heads pick cost, speed or quality; the selected
 * section's blocks are the only ones that load.
 */
export function UsagePage({ state, update }: { state: HashState; update: Update }) {
  const span = spanOf(state);
  useClock(rangeHours(state.range) ? BUCKET_MS[span.bucket] : 0);
  // The window slides with the clock under an hour range; the blocks refetch it without dimming.
  const view = state.range === 'custom' ? `custom:${state.from}:${state.to}` : String(state.range);
  return (
    <WindowContext.Provider value={{ from: span.from, to: span.to, view }}>
      <UsageView state={state} update={update} span={span} />
    </WindowContext.Provider>
  );
}

function UsageView({ state, update, span }: { state: HashState; update: Update; span: ReturnType<typeof spanOf> }) {
  const { t, lang } = useI18n();
  const { status } = useLive();
  const { from, to, bucket } = span;
  const hasTime = rangeHours(state.range) > 0 || (state.range === 'custom' && customHasTime(state.from, state.to));
  const nowYear = new Date().getFullYear();
  const fmtBound = (ts: number, showYear: boolean) => (hasTime ? (showYear ? fmtFullDateTime(ts, lang) : fmtDayTime(ts, lang)) : showYear ? fmtFullDay(ts, lang) : fmtDay(ts, lang));
  const scope: Params = { from, to, agent: state.agent, origin: state.origin, model: state.model, project_id: state.project };
  const scopeKey = JSON.stringify(scope);
  const openSession = useSessionReturn(state.session, update, id =>
    document.querySelector<HTMLElement>(`[data-rebuild-session="${CSS.escape(id)}"], [data-error-session="${CSS.escape(id)}"], [data-upload-session="${CSS.escape(id)}"]`),
  );
  // The range and filters stay in reach while the blocks scroll under them.
  const bar = useStickyBar<HTMLDivElement>();
  // A link from a finding names the block to show.
  useScrollTo(state.block ? `[data-block="${CSS.escape(state.block)}"]` : null);

  // The summary decides whether the scope holds anything, and carries what the cost includes.
  const summary = useResource<Summary>('summary' + scopeKey, s => apiGet('/usage/summary', scope, s));
  const heads = useResource<HeadSummary>('heads' + scopeKey, s => apiGet('/stats/heads', scope, s));

  // A filter lists what the scope holds under the other filters, not under
  // itself, or picking a value would leave it the only choice.
  const modelScope: Params = { ...scope, model: '' };
  const projectScope: Params = { ...scope, project_id: '' };
  const models = useResource<TableRow[]>('models' + JSON.stringify(modelScope), s => apiGet('/usage/table', { ...modelScope, group: 'model' }, s));
  const projects = useResource<TableRow[]>('projects' + JSON.stringify(projectScope), s => apiGet('/usage/table', { ...projectScope, group: 'project' }, s));
  // Names a selected project the scope no longer holds.
  const allProjects = useResource<Project[]>(state.project ? 'all-projects' : null, s => apiGet('/projects', undefined, s), { live: false });

  // Data more than one block of a section draws, fetched once for the section.
  const section = state.section;
  const turnParams: Params = { ...scope, bucket, tz: timeZone() };
  const turns = useResource<TurnsData>(section !== 'cost' ? 'turns' + JSON.stringify(turnParams) : null, s =>
    apiGet<TurnStats>('/stats/turns', turnParams, s).then(d => ({ ...d, bucket })),
  );
  const tools = useToolRows(scope, section !== 'speed');
  // The habits follow only the Agent and project filters.
  const habitParams: Params = { from, to, agent: state.agent, project_id: state.project, tz: timeZone() };
  const habits = useResource<Habits>(section === 'quality' ? 'habits' + JSON.stringify(habitParams) : null, s => apiGet('/stats/habits', habitParams, s));

  // Comparing with a period the agents' files no longer cover would only show a huge, meaningless ratio.
  const prevFrom = previousFrom(from, to);
  const earliest = earliestData(status?.overview.agents, state.agent);
  const canCompare = comparable(prevFrom, earliest);
  const showYear = new Date(from).getFullYear() !== nowYear || new Date(to - 1).getFullYear() !== nowYear;
  const showPrevYear = new Date(prevFrom).getFullYear() !== nowYear || new Date(from - 1).getFullYear() !== nowYear;
  const previous = { from: fmtBound(prevFrom, showPrevYear), to: fmtBound(hasTime ? from : from - 1, showPrevYear) };
  const range = periodLabel(state, t);
  const filtered = !!(state.agent || state.origin || state.model || state.project);
  const scopeEmpty = !!summary.data && !hasUsage(summary.data.current);

  // "No model" cannot be a filter either: an empty model means all of them.
  const modelOptions = filterOptions(t, models.data?.filter(r => r.key !== ''), state.model, r => r.key, () => state.model);
  // "No project" cannot be a filter: the API reads project 0 as none.
  const projectOptions = filterOptions(
    t,
    projects.data?.filter(r => r.key !== '0'),
    state.project,
    r => groupName('project', r.key, r.name, t),
    () => allProjects.data?.find(p => String(p.id) === state.project)?.name || state.project,
  );

  const shared = { state, update, scope, bucket, summary: summary.data, canCompare, range };
  const turnShared = { res: turns, canCompare, earliest, range, update };
  const limits = (
    <LimitsBlock
      from={from}
      to={to}
      agent={state.agent}
      bucket={bucket}
      ignored={!!(state.model || state.origin || state.project)}
      view={state.limitView}
      onView={view => update({ limitView: view })}
    />
  );

  return (
    <SessionHost state={state} update={update}>
      <div ref={bar.ref} className={bar.stuck ? 'page-bar stuck' : 'page-bar'} data-testid="page-bar">
        <div className="head">
          <h1 tabIndex={-1}>{t('nav.usage')}</h1>
          <div className="tools">
            {/* Today's image is the tray panel's: all of today, so it is offered only when the page shows that. */}
            {state.range === 'today' && !filtered && !scopeEmpty && summary.data && (
              <button type="button" className="btn" onClick={() => update({ share: 'today' })} aria-haspopup="dialog" title={t('share.today.hint')} data-testid="usage-share">
                {t('share.button')}
              </button>
            )}
            <RangePicker
              range={state.range}
              from={state.from}
              to={state.to}
              span={span}
              onPickPreset={r => update({ range: r })}
              onPickCustom={(first, last) => update({ range: 'custom', from: first, to: last })}
            />
          </div>
        </div>
        <p className="sub" data-testid="range-sub">
          {t('usage.rangeSub', { from: fmtBound(from, showYear), to: fmtBound(hasTime ? to : to - 1, showYear) })}
          {summary.data && (
            <>
              <span className="sub-sep">·</span>
              <ScopeNote total={summary.data.current} stale={summary.stale} />
            </>
          )}
        </p>

        <div className="filters" role="group" aria-label={t('filter.label')}>
          <div className="tool-group">
            <FilterChip
              name={t('filter.agent')}
              testId="filter-agent"
              active={!!state.agent}
              value={state.agent}
              onChange={v => update({ agent: v })}
              options={[{ value: '' as const, label: t('filter.all') }, ...AGENTS.map(a => ({ value: a, label: t('agent.' + a) }))]}
              clearLabel={t('filter.clearOne', { name: t('filter.agent') })}
              onClear={() => update({ agent: '' })}
            />
            <FilterChip
              name={t('filter.origin')}
              testId="filter-origin"
              active={!!state.origin}
              value={state.origin}
              onChange={v => update({ origin: v })}
              options={[{ value: '' as const, label: t('filter.all') }, ...ORIGINS.map(o => ({ value: o, label: t('origin.' + o) }))]}
              clearLabel={t('filter.clearOne', { name: t('filter.origin') })}
              onClear={() => update({ origin: '' })}
            />
            <FilterChip
              name={t('filter.model')}
              testId="filter-model"
              active={!!state.model}
              value={state.model}
              onChange={v => update({ model: v })}
              options={modelOptions}
              clearLabel={t('filter.clearOne', { name: t('filter.model') })}
              onClear={() => update({ model: '' })}
            />
            <FilterChip
              name={t('filter.project')}
              testId="filter-project"
              active={!!state.project}
              value={state.project}
              onChange={v => update({ project: v })}
              options={projectOptions}
              clearLabel={t('filter.clearOne', { name: t('filter.project') })}
              onClear={() => update({ project: '' })}
            />
            {filtered && (
              <button type="button" className="btn plain small" data-testid="clear-filters" onClick={() => update({ agent: '', origin: '', model: '', project: '' })}>
                {t('filter.clear')}
              </button>
            )}
          </div>
        </div>
      </div>

      <Heads comparable={canCompare} stale={heads.stale} heads={heads.data} loading={heads.skeleton} range={range} previous={previous} section={state.section} onPick={s => update({ section: s })} />
      {heads.error && <ErrorBlock what={t('block.summary')} error={heads.error} onRetry={heads.retry} />}

      {scopeEmpty ? (
        <>
          <EmptyState>{scopeEmptyText(t, status, filtered)}</EmptyState>
          {state.section === 'cost' && (state.agent === 'agy' || state.agent === 'kimi-code') && <div className="stat-grid">{limits}</div>}
        </>
      ) : state.section === 'cost' ? (
        <>
          <div className="stat-grid" data-section-blocks="cost">
            <SpendBlock
              {...shared}
              id="spend"
              title={t('measure.' + state.unit)}
              measure={state.unit}
              group={state.group}
              note={t('stats.spend.note.' + state.unit)}
              tools={
                <>
                  <Segmented label={t('stats.unit')} value={state.unit} onChange={v => update({ unit: v })} options={UNITS.map(u => ({ value: u, label: t('measure.' + u) }))} />
                  <GroupSelect groups={GROUPS} value={state.group} onChange={g => update({ group: g })} />
                </>
              }
            />
            {limits}
            <LimitYieldBlock
              from={from}
              to={to}
              agent={state.agent}
              ignored={!!(state.model || state.origin || state.project)}
              measure={state.yieldMeasure}
              onMeasure={m => update({ yieldMeasure: m })}
            />
            <CompositionBlock scope={scope} />
            <CacheBlock scope={scope} bucket={bucket} cost={heads.data?.current.cost_usd} canCompare={canCompare} range={range} update={update} onOpenSession={openSession} />
            <ContextBlock scope={scope} bucket={bucket} canCompare={canCompare} range={range} update={update} />
            <ModelsBlock scope={scope} update={update} />
            <ToolResultsBlock res={tools} update={update} />
            <ActivityBlock scope={scope} update={update} />
          </div>
        </>
      ) : state.section === 'speed' ? (
        <div className="stat-grid" data-section-blocks="speed">
          <TurnsBlock {...turnShared} />
          <TimePartsBlock {...turnShared} />
          <ModelSpeedBlock scope={scope} />
          <UploadBlock scope={scope} bucket={bucket} canCompare={canCompare} range={range} update={update} onOpenSession={openSession} />
          <LatencyBlock state={state} update={update} scope={scope} bucket={bucket} />
        </div>
      ) : (
        <div className="stat-grid" data-section-blocks="quality">
          <InterruptsBlock {...turnShared} />
          <ErrorsBlock scope={scope} bucket={bucket} canCompare={canCompare} range={range} update={update} onOpenSession={openSession} />
          <ToolHealthBlock res={tools} update={update} />
          <HabitsBlock res={habits} ignored={!!(state.model || state.origin)} update={update} />
          <PressureBlock res={habits} ignored={!!(state.model || state.origin)} update={update} />
        </div>
      )}
    </SessionHost>
  );
}

/**
 * How the cost is priced, what it includes beyond logged requests, and what
 * it cannot include, after the dates. The
 * words say whether part of the cost is missing; the rest is a hint.
 */
function ScopeNote({ total, stale }: { total: Totals; stale: boolean }) {
  const { t } = useI18n();
  const parts: string[] = [];
  if (total.advisor_cost_usd > 0) parts.push(t('scope.advisor', { cost: fmtUSD(total.advisor_cost_usd), pct: fmtPct(total.advisor_cost_usd, total.cost_usd) }));
  if (total.unrecorded_cost_usd > 0) parts.push(t('scope.unrecorded', { cost: fmtUSD(total.unrecorded_cost_usd), pct: fmtPct(total.unrecorded_cost_usd, total.cost_usd) }));
  const sentences: string[] = [];
  if (parts.length) sentences.push(t('scope.includes', { parts: parts.join(t('scope.sep')) }));
  if (total.unpriced_requests > 0) sentences.push(t('scope.unpriced', { n: total.unpriced_requests }));
  if (!sentences.length) return <span>{t('scope.apiPrice')}</span>;
  return (
    <Hint className={stale ? 'stale' : undefined} tip={[t('scope.apiPriceSentence'), ...sentences].join(t('scope.sentenceSep'))} tipTestId="scope-note">
      {total.unpriced_requests > 0 ? t('scope.partial') : t('scope.apiPrice')}
    </Hint>
  );
}

/**
 * The options of a filter: "all", then the values the scope holds, largest
 * cost first. A selected value the scope no longer holds stays listed, or the
 * select would show "all" while the filter still applies.
 */
function filterOptions(
  t: Translate,
  rows: TableRow[] | undefined,
  selected: string,
  name: (r: TableRow) => string,
  selectedName: () => string,
): { value: string; label: string }[] {
  const opts = (rows ?? []).map(r => ({ value: r.key, label: name(r) }));
  if (selected && !opts.some(o => o.value === selected)) opts.push({ value: selected, label: selectedName() });
  return [{ value: '', label: t('filter.all') }, ...opts];
}
