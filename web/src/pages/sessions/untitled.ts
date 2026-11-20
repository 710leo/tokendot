import type { SessionRow } from '../../lib/api-types';
import type { Translate } from '../../lib/format';

/** What stands in for a missing title: automated runs never get one, so say what they are. */
export function untitledText(s: Pick<SessionRow, 'origin'>, t: Translate): string {
  return s.origin === 'automation' ? t('sessions.automatedRun') : t('sessions.untitled');
}
