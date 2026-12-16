// What today's share image says, in each of its styles: the tray panel's
// numbers, formatted and worded for the interface language.

import type { Agent, Today } from '../../lib/api-types';
import { slotColor, slotsFor } from '../../lib/colors';
import { countdownShort, DASH, fmtFullDay, fmtTime, fmtTok, fmtTokIn, fmtUSD, windowShort, type Lang, type Translate } from '../../lib/format';
import { tokensOf } from '../../lib/metrics';
import { dayKey } from '../../lib/time';
import { limitsOf, limitState, todayModels } from '../popover/todayRows';
import { qrModules } from './qr';

/** The main window's route the tray panel opens to share today: today's statistics, under the share dialog. */
export const SHARE_TODAY_HASH = '#/?range=today&share=today';

/** The most models the image lists: the typed page has room for six. */
export const CARD_MAX_ROWS = 6;

/** The models ticked when the dialog opens: the first CARD_MAX_ROWS by tokens. */
export const defaultCardPick = (d: Today) => new Set(todayModels(d).slice(0, CARD_MAX_ROWS).map(m => m.key));

export type CardStyle = 'receipt' | 'typewriter' | 'panel';
export const CARD_STYLES: readonly CardStyle[] = ['receipt', 'typewriter', 'panel'];

export interface CardRow {
  key: string;
  name: string;
  /** In the total's unit, as the panel shows it. */
  tokens: string;
  /** "–" when the model has no price. */
  cost: string;
  /** Of today's tokens, from 0 to 1. */
  share: number;
  /** A CSS color, such as "var(--s1)". */
  color: string;
}

/** A limit window as the tray panel shows it: "7d", its bar, "54%", "4d 18h". */
export interface CardLimit {
  win: string;
  /** The bar, from 0 to 100. */
  pct: number;
  level: '' | 'warn' | 'critical';
  /** The used share, or "reset" past the reset time. */
  used: string;
  reset: boolean;
  /** The time to the reset, or "". */
  left: string;
}

export interface CardLimitGroup {
  agent: Agent;
  name: string;
  rows: CardLimit[];
}

/** The agents whose limits the panel lists, in its order, with the names it gives them. */
const LIMIT_AGENTS: [Agent, string][] = [['codex', 'Codex'], ['claude-code', 'Claude Code'], ['agy', 'Gemini'], ['kimi-code', 'Kimi Code']];

/** The agents with a limit reading today, in the panel's order. */
export function limitAgents(d: Today): { agent: Agent; name: string }[] {
  return LIMIT_AGENTS.filter(([agent]) => limitsOf(d, agent).length > 0).map(([agent, name]) => ({ agent, name }));
}

export interface TodayCard {
  lang: Lang;
  /** The local day, "2026-12-16". */
  day: string;
  /** The time the numbers were read, "00:30". */
  time: string;
  tokens: string;
  cost: string;
  rows: CardRow[];
  /** The panel style's limits: the agents with a reading, whatever models are picked. */
  limits: CardLimitGroup[];
  text: {
    receiptHead: string;
    receiptAsOf: string;
    receiptTotal: string;
    receiptAmount: string;
    receiptNote: string;
    receiptScan: string;
    receiptThanks: string;
    /** The typewriter page's three lines; the third, the cost, is typed in red. */
    typed: [string, string, string];
    typedNote: string;
    /** The panel's first line, the day in words and the time: "2026年12月16日，截至 00:30". */
    panelWhen: string;
    unit: string;
    limitsHead: string;
    limitsUsed: string;
    limitsResetsIn: string;
    slogan: string;
  };
  site: string;
  /** The QR code of the website's page in the interface language. */
  qr: boolean[][];
}

/**
 * The card for the models picked, most tokens first, at most CARD_MAX_ROWS of
 * them. The total and the cost are theirs: with every model picked, today's.
 * The limits are those of every agent with a reading but the hidden ones.
 */
export function todayCard(d: Today, picked: ReadonlySet<string>, t: Translate, lang: Lang, hiddenLimits: ReadonlySet<string> = new Set()): TodayCard {
  const all = todayModels(d);
  const shown = all.filter(m => picked.has(m.key)).slice(0, CARD_MAX_ROWS);
  const whole = shown.length === all.length;
  const total = whole ? tokensOf(d.totals.tokens) : shown.reduce((a, m) => a + tokensOf(m.tokens), 0);
  const costUsd = whole ? d.totals.cost_usd : shown.reduce((a, m) => a + m.cost_usd, 0);
  const slots = slotsFor('model', shown.map(m => m.key));
  const time = fmtTime(d.now);
  const tokens = fmtTok(total);
  const cost = fmtUSD(costUsd);
  return {
    lang,
    day: dayKey(d.day_start),
    time,
    tokens,
    cost,
    rows: shown.map(m => ({
      key: m.key,
      name: m.name,
      tokens: fmtTokIn(tokensOf(m.tokens), total),
      cost: m.unpriced_requests > 0 && m.cost_usd === 0 ? DASH : fmtUSD(m.cost_usd),
      share: total > 0 ? tokensOf(m.tokens) / total : 0,
      color: slotColor(slots.get(m.key)),
    })),
    limits: limitAgents(d).filter(({ agent }) => !hiddenLimits.has(agent)).map(({ agent, name }) => ({
      agent,
      name,
      rows: limitsOf(d, agent).map(r => {
        const { reset, pct, level, until } = limitState(r, d.now);
        return {
          win: windowShort(r.window_minutes),
          pct,
          level,
          used: reset ? t('popover.limitReset') : `${Math.round(r.used_percent)}%`,
          reset,
          left: !reset && until > 0 ? countdownShort(until) : '',
        };
      }),
    })),
    text: {
      receiptHead: t('share.receipt.head'),
      receiptAsOf: t('share.receipt.asOf', { time }),
      receiptTotal: t('share.receipt.total'),
      receiptAmount: t('share.receipt.amount'),
      receiptNote: t('share.receipt.note'),
      receiptScan: t('share.receipt.scan'),
      receiptThanks: t('share.receipt.thanks'),
      typed: [t('share.typed.asOf', { time }), t('share.typed.used', { tokens }), t('share.typed.spent', { cost })],
      typedNote: t('share.typed.note'),
      panelWhen: t('share.panel.when', { date: fmtFullDay(d.day_start, lang), time }),
      unit: t('measure.tokens'),
      limitsHead: t('popover.limitsHead'),
      limitsUsed: t('popover.limitsUsed'),
      limitsResetsIn: t('popover.limitsResetsIn'),
      slogan: t('share.slogan'),
    },
    site: 'tokendot.app',
    qr: qrModules(lang),
  };
}
