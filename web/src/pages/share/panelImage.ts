// Today's share image as the tray panel itself: its today block and the
// limits table under it, drawn larger in the page's colors and font, over the
// slogan and the website. The panel names the day where the tray says "today",
// as the image is read on later days. The global reset reminders stay out:
// their sources ask to be credited wherever their data is shown.
// Unlike the paper styles it is as tall as what it shows, with the same margin
// all round.

import { drawMark, ellipsize, roundRect, type ImageTheme } from '../usage/yieldImage';
import { CARD_SCALE, CARD_W } from './receipt';
import type { TodayCard } from './todayCard';

/** The margin round the panel and the footer. */
const MARGIN = 32;
/** From the panel to the footer. */
const GAP = 24;
const X0 = MARGIN;
const PANEL_W = CARD_W - 2 * MARGIN;
/** The panel's CSS px to the image's: the panel is 340 px wide. */
const K = PANEL_W / 340;
const PAD_X = 14 * K;
const ROW_H = 24 * K;
/** The limits table: its head, an agent's line and a window's row. */
const LIM_HEAD = 22 * K;
const LIM_AGENT = 22 * K;
const LIM_ROW = 24 * K;
const COL_GAP = 8 * K;

/** A CSS color such as "var(--s1)" as the page resolves it. */
function resolveColor(c: string): string {
  const m = /^var\((--[\w-]+)\)$/.exec(c);
  return m ? getComputedStyle(document.documentElement).getPropertyValue(m[1]!).trim() : c;
}

/** dark: the shadow under the panel is drawn for a dark canvas. */
export function drawPanel(c: TodayCard, theme: ImageTheme, dark: boolean): HTMLCanvasElement {
  const S = CARD_SCALE;
  // The panel, then the slogan and the website. In the panel, today's
  // section, then the limits section under a hairline.
  const whenH = 18 * K, mainH = 34 * K, stripTop = 10 * K, stripH = 8 * K, stripBottom = 6 * K;
  const dayH = 14 * K + whenH + 2 * K + mainH + stripTop + stripH + stripBottom + c.rows.length * ROW_H;
  // The last window's row leaves room under its bar, so less padding follows
  // it than the tray's, and the panel looks as deep at the foot as at the top.
  const limitsH = c.limits.length
    ? 6 * K + LIM_HEAD + c.limits.reduce((a, g, i) => a + (i ? 6 * K : 0) + LIM_AGENT + g.rows.length * LIM_ROW, 0) + 10 * K
    : 0;
  const panelH = dayH + (limitsH ? 8 * K + limitsH : 12 * K);
  const FOOT = 28;
  const top = MARGIN;
  const footY = top + panelH + GAP + FOOT / 2;
  const H = Math.round(footY + FOOT / 2 + MARGIN);

  const canvas = document.createElement('canvas');
  canvas.width = CARD_W * S;
  canvas.height = H * S;
  const ctx = canvas.getContext('2d')!;
  ctx.scale(S, S);
  const font = (weight: number, size: number) => `${weight} ${size}px ${theme.font}`;
  const measure = (f: string) => (s: string) => {
    ctx.font = f;
    return ctx.measureText(s).width;
  };
  const text = (s: string, x: number, y: number, f: string, color: string, align: CanvasTextAlign = 'left', baseline: CanvasTextBaseline = 'middle') => {
    ctx.font = f;
    ctx.fillStyle = color;
    ctx.textAlign = align;
    ctx.textBaseline = baseline;
    ctx.fillText(s, x, y);
  };

  ctx.fillStyle = theme.well;
  ctx.fillRect(0, 0, CARD_W, H);

  // The panel: the time, the total with the cost, the strip, a row per model; as the tray draws them.
  ctx.save();
  ctx.shadowColor = dark ? 'rgba(0, 0, 0, 0.45)' : 'rgba(20, 20, 19, 0.10)';
  ctx.shadowBlur = 24 * S;
  ctx.shadowOffsetY = 6 * S;
  ctx.fillStyle = theme.surface;
  roundRect(ctx, X0, top, PANEL_W, panelH, 8 * K);
  ctx.fill();
  ctx.restore();
  ctx.strokeStyle = theme.line;
  ctx.lineWidth = 1.5;
  roundRect(ctx, X0 + 0.75, top + 0.75, PANEL_W - 1.5, panelH - 1.5, 8 * K - 0.75);
  ctx.stroke();

  const left = X0 + PAD_X, right = X0 + PANEL_W - PAD_X;
  let y = top + 14 * K;
  text(c.text.panelWhen, left, y + whenH / 2, font(400, 12 * K), theme.ink3);
  y += whenH + 2 * K;
  const base = y + mainH * 0.78;
  const totalFont = font(600, 28 * K);
  text(c.tokens, left, base, totalFont, theme.ink, 'left', 'alphabetic');
  const unitX = left + measure(totalFont)(c.tokens) + 6 * K;
  const costFont = font(600, 15 * K);
  const costW = measure(costFont)(c.cost);
  text(ellipsize(c.text.unit, right - costW - 12 * K - unitX, measure(font(400, 13 * K))), unitX, base, font(400, 13 * K), theme.ink2, 'left', 'alphabetic');
  text(c.cost, right, base, costFont, theme.ink, 'right', 'alphabetic');
  y += mainH + stripTop;

  // The strip: each model's share of the tokens, 2 px gaps, the ends rounded.
  const gap = 2 * K, minW = 3 * K, span = right - left - gap * (c.rows.length - 1);
  ctx.save();
  roundRect(ctx, left, y, right - left, stripH, stripH / 2);
  ctx.clip();
  let sx = left;
  c.rows.forEach((r, i) => {
    const w = i === c.rows.length - 1 ? right - sx : Math.max(minW, r.share * span);
    ctx.fillStyle = resolveColor(r.color);
    ctx.fillRect(sx, y, w, stripH);
    sx += w + gap;
  });
  ctx.restore();
  y += stripH + stripBottom;

  const nameFont = font(400, 13 * K);
  c.rows.forEach(r => {
    const mid = y + ROW_H / 2;
    ctx.fillStyle = resolveColor(r.color);
    ctx.beginPath();
    ctx.arc(left + 4 * K, mid, 4 * K, 0, Math.PI * 2);
    ctx.fill();
    const tokW = measure(nameFont)(r.tokens);
    const nameX = left + 8 * K + 8 * K;
    text(ellipsize(r.name, right - tokW - 8 * K - nameX, measure(nameFont)), nameX, mid, nameFont, theme.ink);
    text(r.tokens, right, mid, nameFont, theme.ink, 'right');
    y += ROW_H;
  });

  if (c.limits.length) drawLimits(ctx, c, theme, left, right, top + dayH + 8 * K, font, measure, text);

  // The slogan, then TokenDot's app icon and the website at the right.
  const siteFont = font(700, 28);
  const siteW = measure(siteFont)(c.site);
  const ICON = 28, iconX = X0 + PANEL_W - siteW - 10 - ICON, iconY = footY - ICON / 2;
  ctx.fillStyle = theme.ink;
  roundRect(ctx, iconX, iconY, ICON, ICON, ICON * 0.23);
  ctx.fill();
  ctx.fillStyle = theme.surface;
  ctx.beginPath();
  ctx.arc(iconX + ICON / 2, iconY + ICON / 2, ICON * 0.2, 0, Math.PI * 2);
  ctx.fill();
  text(ellipsize(c.text.slogan, iconX - X0 - 32, measure(font(400, 24))), X0, footY, font(400, 24), theme.ink2);
  text(c.site, X0 + PANEL_W, footY, siteFont, theme.ink, 'right');
  return canvas;
}

type Text = (s: string, x: number, y: number, f: string, color: string, align?: CanvasTextAlign) => void;

/**
 * The limits table from y: a hairline across the panel, the head naming the
 * used share and the time to the reset once, each agent's mark and name, and a
 * row per window with its short name, bar, used share and time to the reset.
 * The columns are as wide as their widest cell, the bar takes the rest.
 */
function drawLimits(ctx: CanvasRenderingContext2D, c: TodayCard, theme: ImageTheme, left: number, right: number, y: number,
  font: (weight: number, size: number) => string, measure: (f: string) => (s: string) => number, text: Text) {
  ctx.fillStyle = theme.line;
  ctx.fillRect(X0, y, PANEL_W, 1.5);
  y += 6 * K;
  const body = font(400, 13 * K), small = font(400, 12 * K), strong = font(600, 13 * K);
  const rows = c.limits.flatMap(g => g.rows);
  const winW = Math.max(...rows.map(r => measure(body)(r.win)));
  const usedW = Math.max(measure(small)(c.text.limitsUsed), ...rows.filter(r => !r.reset).map(r => measure(strong)(r.used)));
  const leftW = Math.max(measure(small)(c.text.limitsResetsIn), ...rows.map(r => measure(small)(r.left))) + 4 * K;
  const usedRight = right - leftW - COL_GAP;
  const barX = left + winW + COL_GAP, barW = usedRight - usedW - COL_GAP - barX;

  text(c.text.limitsHead, left, y + LIM_HEAD / 2, small, theme.ink3);
  text(c.text.limitsUsed, usedRight, y + LIM_HEAD / 2, small, theme.ink3, 'right');
  text(c.text.limitsResetsIn, right, y + LIM_HEAD / 2, small, theme.ink3, 'right');
  y += LIM_HEAD;
  const track = resolveColor('var(--selected)');
  const fills = { '': theme.ink2, warn: resolveColor('var(--warn)'), critical: resolveColor('var(--critical)') };
  c.limits.forEach((g, i) => {
    if (i) y += 6 * K;
    const mid = y + LIM_AGENT / 2, mark = 13 * K;
    const nameX = drawMark(ctx, g.agent, left, mid - mark / 2 - 0.5 * K, mark, theme.ink) ? left + mark + 6 * K : left;
    text(g.name, nameX, mid, strong, theme.ink);
    y += LIM_AGENT;
    for (const r of g.rows) {
      const rm = y + LIM_ROW / 2, bh = 6 * K;
      text(r.win, left, rm, body, theme.ink2);
      ctx.fillStyle = track;
      roundRect(ctx, barX, rm - bh / 2, barW, bh, bh / 2);
      ctx.fill();
      const w = (r.pct / 100) * barW;
      if (w > 0) {
        ctx.fillStyle = fills[r.level];
        roundRect(ctx, barX, rm - bh / 2, w, bh, Math.min(bh / 2, w / 2));
        ctx.fill();
      }
      if (r.reset) {
        text(r.used, right, rm, small, theme.ink2, 'right');
      } else {
        text(r.used, usedRight, rm, strong, theme.ink, 'right');
        if (r.left) text(r.left, right, rm, small, theme.ink3, 'right');
      }
      y += LIM_ROW;
    }
  });
}
