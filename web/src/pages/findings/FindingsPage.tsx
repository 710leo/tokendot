import { useFindings } from '../../app/findings';
import { useI18n } from '../../app/i18n';
import { useLive } from '../../app/live';
import type { Update } from '../../app/route';
import { Block } from '../../components/Block';
import { LinesSkeleton } from '../../components/Skeleton';
import { groupFindings } from '../../lib/findings';
import { fmtDay } from '../../lib/format';
import type { HashState } from '../../lib/hash';
import { EmptyState, scopeEmptyText } from '../EmptyState';
import { SessionDrawer } from '../sessions/SessionDrawer';
import { useDrawerReturn } from '../sessions/useDrawerReturn';
import { FindingCard, GoodCard } from './FindingCard';

export function FindingsPage({ state, update }: { state: HashState; update: Update }) {
  const { t, lang } = useI18n();
  const { status } = useLive();
  const res = useFindings();
  const openSession = useDrawerReturn(state.session, update, id => document.querySelector<HTMLElement>(`[data-evidence-session="${CSS.escape(id)}"]`));

  return (
    <>
      <div className="head">
        <h1 tabIndex={-1}>{t('nav.findings')}</h1>
      </div>
      {res.data && <p className="sub">{t('findings.sub', { from: fmtDay(res.data.from, lang), to: fmtDay(res.data.to - 1, lang) })}</p>}
      <Block res={res} what={t('block.findings')} skeleton={<FindingsSkeleton />} minHeight={200}>
        {data => {
          const groups = groupFindings(data);
          if (groups.length === 0) {
            return <EmptyState>{status?.ingest.state === 'backfill' ? scopeEmptyText(t, status, false) : t('findings.empty')}</EmptyState>;
          }
          return groups.map(g => {
            const n = g.group === 'good' ? g.good.length : g.findings.length;
            return (
              <section key={g.group} data-group={g.group}>
                <h2 className="group-title">
                  {t('findings.group.' + g.group)}
                  <span>{n}</span>
                </h2>
                {g.group === 'good'
                  ? g.good.map(x => <GoodCard key={x.id} g={x} />)
                  : g.findings.map(f => <FindingCard key={f.id} f={f} onResult={res.set} onOpenSession={openSession} />)}
              </section>
            );
          });
        }}
      </Block>
      {state.session && <SessionDrawer id={state.session} onClose={() => update({ session: '' })} />}
    </>
  );
}

function FindingsSkeleton() {
  return (
    <div aria-hidden="true">
      {[0, 1, 2].map(i => (
        <div key={i} className="finding">
          <LinesSkeleton lines={4} />
          <LinesSkeleton lines={3} />
        </div>
      ))}
    </div>
  );
}
