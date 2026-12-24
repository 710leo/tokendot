// The questions that "Copy for agent" puts on the clipboard. They name IDs and
// commands rather than numbers: the agent looks up the current ones itself.
import type { CLIStatus, Finding, SessionDetail } from './api-types';
import { fmtDay, type Lang, type Translate } from './format';

const SESSIONS = 3;

/** Asks why a finding came up and what to change; "" when nothing is left to do about it. */
export function findingPrompt(f: Pick<Finding, 'id' | 'state' | 'adopted_at' | 'evidence'>, title: string, basis: string, t: Translate, lang: Lang): string {
  if (f.state === 'ignored' || f.state === 'improved') return '';
  const sessions = [...new Set(f.evidence.map(e => e.session_id))].slice(0, SESSIONS);
  return [
    t('ask.finding', { title, id: f.id }),
    basis,
    sessions.length > 0 && t('ask.finding.sessions', { ids: sessions.join(t('list.sep')) }),
    f.state === 'new' ? t('ask.finding.new', { id: f.id }) : t('ask.finding.adopted', { date: fmtDay(f.adopted_at, lang) }),
  ].filter(Boolean).join('\n');
}

/** Asks where a session's time and cost went. */
export function sessionPrompt(d: Pick<SessionDetail, 'id' | 'title'>, title: string, t: Translate): string {
  return [t('ask.session', { title: d.title || title, id: d.id }), t('ask.session.what')].join('\n');
}

/** Give every agent the same local instructions, even if it has no Skill support. */
export function agentPrompt(question: string, cli: CLIStatus, t: Translate): string {
  return [
    cli.skill_path ? t('ask.skill', { path: cli.skill_path }) : t('ask.how'),
    !cli.command.on_path && t('ask.path', { path: cli.command.path }),
    question,
  ].filter(Boolean).join('\n');
}
