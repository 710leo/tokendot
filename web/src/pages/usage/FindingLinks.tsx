import { useFindings } from '../../app/findings';
import { useI18n } from '../../app/i18n';
import type { Update } from '../../app/route';
import { findingsOf } from '../../lib/findings';
import { findingText } from '../findings/text';

/**
 * One line under a block's numbers naming the findings of its topic that
 * still need a look, each a link to its card on the findings page. Nothing
 * when there are none.
 */
export function FindingLinks({ block, update }: { block: string; update: Update }) {
  const { t } = useI18n();
  const list = findingsOf(useFindings().data, block);
  if (!list.length) return null;
  return (
    <p className="finding-links" data-testid="finding-links">
      <span className="muted">{t('stats.related', { n: list.length })}</span>
      {list.map(f => (
        <a
          key={f.id}
          href={'#/findings?finding=' + f.id}
          data-finding-link={f.id}
          onClick={e => {
            e.preventDefault();
            update({ page: 'findings', finding: f.id, session: '' }, { push: true });
          }}
        >
          {findingText(f, t).title} →
        </a>
      ))}
    </p>
  );
}
