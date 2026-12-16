import { useEffect, useState } from 'react';
import { useI18n } from '../../app/i18n';
import { Segmented } from '../../components/controls';
import { ShareImageDialog, ShareOption, ShareOptions, SharePick } from '../../components/ShareImage';
import { apiGet } from '../../lib/api';
import type { Today } from '../../lib/api-types';
import { timeZone } from '../../lib/time';
import { AgentLogo } from '../popover/AgentLogo';
import { todayModels } from '../popover/todayRows';
import { pageTheme } from '../usage/yieldImage';
import { drawPanel } from './panelImage';
import { drawReceipt } from './receipt';
import { CARD_MAX_ROWS, CARD_STYLES, defaultCardPick, limitAgents, todayCard, type CardStyle, type TodayCard } from './todayCard';
import { drawTypewriter } from './typewriter';

const STYLE_KEY = 'tokendot.share.style';
const HIDDEN_LIMITS_KEY = 'tokendot.share.hiddenLimits';

function savedStyle(): CardStyle {
  try {
    const v = localStorage.getItem(STYLE_KEY);
    return CARD_STYLES.find(s => s === v) ?? 'receipt';
  } catch {
    return 'receipt';
  }
}

function saveStyle(s: CardStyle) {
  try {
    localStorage.setItem(STYLE_KEY, s);
  } catch {
    // Private windows may refuse storage; the choice then lasts while the dialog is open.
  }
}

/** The agents whose limits were left out of the panel image last time: a standing choice, unlike the models, which change by the day. */
function savedHiddenLimits(): ReadonlySet<string> {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(HIDDEN_LIMITS_KEY) ?? '[]');
    return new Set(Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []);
  } catch {
    return new Set();
  }
}

function saveHiddenLimits(hidden: ReadonlySet<string>) {
  try {
    localStorage.setItem(HIDDEN_LIMITS_KEY, JSON.stringify([...hidden]));
  } catch {
    // As for the style.
  }
}

/** Whether a CSS color such as "#1f1e1d" is dark; other forms fall back to the system's scheme. */
function isDark(color: string): boolean {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(color);
  if (!m) return matchMedia('(prefers-color-scheme: dark)').matches;
  const [r, g, b] = m.slice(1).map(h => parseInt(h, 16));
  return 0.299 * r! + 0.587 * g! + 0.114 * b! < 128;
}

function drawCard(card: TodayCard, style: CardStyle): HTMLCanvasElement {
  const theme = pageTheme();
  const dark = isDark(theme.surface);
  if (style === 'typewriter') return drawTypewriter(card);
  if (style === 'panel') return drawPanel(card, theme, dark);
  return drawReceipt(card, theme.font, dark);
}

/**
 * Today's usage as an image to share, in three styles: a receipt, a typed
 * page, or the tray panel. It reads today once when it opens, so the image
 * keeps the time it says while the dialog is open. The style picked last is
 * kept for next time. A pill per model picks the models the image lists,
 * from one up to CARD_MAX_ROWS, the first of them ticked on opening; a ticked
 * pill shows the color its row has in the image. The total is then the ticked
 * models', which a note under the pills says. In the panel style a second row
 * picks the agents whose limits it shows, by their marks, any number of them,
 * the choice kept for next time.
 */
export function TodayShareDialog({ onClose }: { onClose: () => void }) {
  const { t, lang } = useI18n();
  const [today, setToday] = useState<Today | null>(null);
  const [failed, setFailed] = useState(false);
  const [style, setStyle] = useState<CardStyle>(savedStyle);
  const [picked, setPicked] = useState<ReadonlySet<string> | null>(null);
  const [hiddenLimits, setHiddenLimits] = useState(savedHiddenLimits);

  useEffect(() => {
    const ac = new AbortController();
    apiGet<Today>('/today', { tz: timeZone() }, ac.signal).then(
      d => {
        setToday(d);
        setPicked(defaultCardPick(d));
      },
      () => {
        if (!ac.signal.aborted) setFailed(true);
      },
    );
    return () => ac.abort();
  }, []);

  const models = today ? todayModels(today) : [];
  const agents = today ? limitAgents(today) : [];
  const card = today && picked ? todayCard(today, picked, t, lang, hiddenLimits) : null;
  const full = (picked?.size ?? 0) >= CARD_MAX_ROWS;
  const colors = new Map(card?.rows.map(r => [r.key, r.color]));
  const partial = picked != null && models.some(m => !picked.has(m.key));
  const pick = (s: CardStyle) => {
    setStyle(s);
    saveStyle(s);
  };
  const toggleLimit = (agent: string) => {
    const next = new Set(hiddenLimits);
    if (!next.delete(agent)) next.add(agent);
    setHiddenLimits(next);
    saveHiddenLimits(next);
  };
  const toggle = (key: string) =>
    setPicked(p => {
      const next = new Set(p);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  return (
    <ShareImageDialog
      title={t('share.today.title')}
      alt={t('share.today.alt')}
      fileName={`tokendot-today-${card?.day ?? 'today'}-${style}.png`}
      draw={card ? () => drawCard(card, style) : null}
      drawKey={`${style}:${lang}:${[...(picked ?? [])].sort().join('\n')}:${style === 'panel' ? [...hiddenLimits].sort().join(',') : ''}`}
      portrait
      onClose={onClose}
    >
      <ShareOptions>
        <ShareOption label={t('share.style.label')} group={false}>
          <Segmented options={CARD_STYLES.map(s => ({ value: s, label: t('share.style.' + s) }))} value={style} onChange={pick} label={t('share.style.label')} />
        </ShareOption>
        {picked && models.length > 1 && (
          <ShareOption
            label={t('share.models')}
            testId="share-picks"
            note={(models.length > CARD_MAX_ROWS || partial) && (
              <>
                {models.length > CARD_MAX_ROWS && <span>{t('share.pickMax', { n: CARD_MAX_ROWS })}</span>}
                {partial && <span>{t('share.today.pickNote')}</span>}
              </>
            )}
          >
            {models.map(m => {
              const on = picked.has(m.key);
              // The last model ticked stays; once the image is full, the rest wait.
              return (
                <SharePick key={m.key} on={on} locked={on ? picked.size === 1 : full} onChange={() => toggle(m.key)}
                  mark={<i className="dot share-pick-dot" style={on ? { background: colors.get(m.key) } : undefined} aria-hidden="true" />}>
                  {m.name}
                </SharePick>
              );
            })}
          </ShareOption>
        )}
        {style === 'panel' && agents.length > 0 && (
          <ShareOption label={t('share.limits')} testId="share-limit-picks">
            {agents.map(({ agent, name }) => (
              <SharePick key={agent} on={!hiddenLimits.has(agent)} onChange={() => toggleLimit(agent)} mark={<AgentLogo agent={agent} />}>
                {name}
              </SharePick>
            ))}
          </ShareOption>
        )}
      </ShareOptions>
      {failed && (
        <p className="share-error" role="alert">
          {t('share.today.failed')}
        </p>
      )}
    </ShareImageDialog>
  );
}
