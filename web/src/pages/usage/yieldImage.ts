// The share image of the quota yield table, drawn with the canvas 2D API. Its
// colors and font come from the page, so it follows the theme and the
// interface language.

import type { Agent, LimitYieldRow } from '../../lib/api-types';
import type { YieldMeasure } from '../../lib/hash';
import { DASH } from '../../lib/format';
import { CLAUDE, GEMINI, KIMI_DOT, KIMI_K, KIMI_VIEW, OPENAI } from '../popover/AgentLogo';

export type YieldColumn = 'tokens' | 'uncached' | 'output' | 'cost';

/** The image lists at most this many models. */
export const IMAGE_MAX_ROWS = 8;

/** The chosen measure first, with a bar; then the other columns in the table's order. */
export function imageColumns(m: YieldMeasure): YieldColumn[] {
  return [m, ...(['tokens', 'uncached', 'output', 'cost'] as const).filter(c => c !== m)];
}

export function columnValue(r: LimitYieldRow, c: YieldColumn): number | null {
  return c === 'tokens' ? r.tokens : c === 'uncached' ? r.uncached : c === 'output' ? r.output : r.cost_usd;
}

/** The models in the order the image lists them: the most of the chosen measure first, those without a value (unpriced cost) last. */
export function rankRows<T extends LimitYieldRow>(rows: T[], m: YieldMeasure): T[] {
  const v = (r: T) => columnValue(r, m) ?? -1;
  return [...rows].sort((a, b) => v(b) - v(a));
}

/** A model's key in the picker: two agents can report the same model name. */
export const rowKey = (r: { agent: Agent; model: string }) => r.agent + '/' + r.model;

/** The models the image lists when the dialog opens: the first IMAGE_MAX_ROWS of rankRows. */
export const defaultPick = (ranked: { agent: Agent; model: string }[]) => new Set(ranked.slice(0, IMAGE_MAX_ROWS).map(rowKey));

/** The picked models in rankRows order, at most IMAGE_MAX_ROWS of them. */
export function imageRows<T extends LimitYieldRow & { agent: Agent }>(ranked: T[], picked: ReadonlySet<string>): T[] {
  return ranked.filter(r => picked.has(rowKey(r))).slice(0, IMAGE_MAX_ROWS);
}

export interface YieldImageRow {
  model: string;
  agent: Agent;
  /** The line under the model: its agent. */
  meta: string;
  /** The formatted values, in imageColumns order. */
  values: string[];
  /** The first column's value, which sets its bar. */
  primary: number | null;
  /** Under the bar: what a full week of quota comes to. */
  week: string | null;
  /** Rests on few segments: drawn muted. */
  few: boolean;
}

export interface YieldImageSpec {
  title: string;
  /** The period, under the title. */
  period: string;
  /** The model column's heading, then the headings in imageColumns order. */
  heads: string[];
  rows: YieldImageRow[];
  note: string;
  slogan: string;
  site: string;
}

export interface ImageTheme {
  surface: string;
  well: string;
  ink: string;
  ink2: string;
  ink3: string;
  line: string;
  lineStrong: string;
  font: string;
}

/** The page's colors and interface font. */
export function pageTheme(): ImageTheme {
  const css = getComputedStyle(document.documentElement);
  const v = (name: string) => css.getPropertyValue(name).trim();
  return {
    surface: v('--surface'),
    well: v('--well'),
    ink: v('--ink'),
    ink2: v('--ink-2'),
    ink3: v('--ink-3'),
    line: v('--line'),
    lineStrong: v('--line-strong'),
    font: getComputedStyle(document.body).fontFamily,
  };
}

// Words, single CJK characters and runs of space, so text breaks between
// words and between ideographs or kana; Hangul keeps to its words.
const CJK = '\u3000-\u303f\u3040-\u30ff\u3400-\u9fff\uf900-\ufaff\uff00-\uffef';
const TOKEN = new RegExp(`[${CJK}]|[^\\s${CJK}]+|\\s+`, 'g');
// Punctuation that never starts a line: it stays with what comes before.
const CLOSING = /^[、。，．：；！？）」』】〉》・ー…%]/;

function tokens(text: string): string[] {
  const out: string[] = [];
  for (const [tok] of text.matchAll(TOKEN)) {
    if (out.length && CLOSING.test(tok)) out[out.length - 1] += tok;
    else out.push(tok);
  }
  return out;
}

/** s cut to fit width with an ellipsis; with force, the ellipsis even when s fits. */
export function ellipsize(s: string, width: number, measure: (s: string) => number, force = false): string {
  if (!force && measure(s) <= width) return s;
  const chars = Array.from(s);
  while (chars.length && measure(chars.join('').trimEnd() + '…') > width) chars.pop();
  return chars.join('').trimEnd() + '…';
}

/**
 * Lines of text no wider than width, at most maxLines of them: broken at
 * spaces and between CJK characters. A word wider than a line, and the last
 * line when text is left over, end in an ellipsis.
 */
export function wrapText(text: string, width: number, measure: (s: string) => number, maxLines = Infinity): string[] {
  const lines: string[] = [];
  let cur = '';
  for (const tok of tokens(text)) {
    const space = /^\s+$/.test(tok);
    if (!cur) {
      if (!space) cur = tok;
    } else if (space || measure((cur + tok).trimEnd()) <= width) {
      cur += tok;
    } else {
      lines.push(cur.trimEnd());
      cur = tok;
    }
  }
  if (cur) lines.push(cur.trimEnd());
  const kept = lines.slice(0, maxLines);
  return kept.map((l, i) => ellipsize(l, width, measure, i === kept.length - 1 && lines.length > kept.length));
}

/** Logical width; the PNG has SCALE times the pixels. */
const W = 1200;
const SCALE = 2;
const PAD = 64;
const ROW_H = 80;
// Right edge of the first column's number, the span of its bar, and the right edges of the other three.
const MODEL_W = 296;
const NUM_RIGHT = PAD + MODEL_W + 164;
const BAR_X = NUM_RIGHT + 16;
const BAR_W = 220;
const OTHER_RIGHTS = [885, 1011, W - PAD];

export function roundRect(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number) {
  const q = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + q, y);
  ctx.arcTo(x + w, y, x + w, y + h, q);
  ctx.arcTo(x + w, y + h, x, y + h, q);
  ctx.arcTo(x, y + h, x, y, q);
  ctx.arcTo(x, y, x + w, y, q);
  ctx.closePath();
}

/** TokenDot's app icon in a size × size box at (x, y): an ink rounded square with a surface dot. */
export function drawAppIcon(ctx: CanvasRenderingContext2D, x: number, y: number, size: number, theme: ImageTheme) {
  ctx.fillStyle = theme.ink;
  roundRect(ctx, x, y, size, size, size * 0.23);
  ctx.fill();
  ctx.fillStyle = theme.surface;
  ctx.beginPath();
  ctx.arc(x + size / 2, y + size / 2, size * 0.2, 0, Math.PI * 2);
  ctx.fill();
}

/** The agent's mark in a size × size box at (x, y), as AgentLogo draws it. */
export function drawMark(ctx: CanvasRenderingContext2D, agent: Agent, x: number, y: number, size: number, ink: string) {
  const paths: [string, string | CanvasGradient][] =
    agent === 'codex' ? [[OPENAI, ink]]
    : agent === 'claude-code' ? [[CLAUDE, '#d97757']]
    : agent === 'agy' ? [[GEMINI, '']]
    : agent === 'kimi-code' ? [[KIMI_K, ink], [KIMI_DOT, '#1783ff']]
    : [];
  if (!paths.length) return false;
  const [vx, vy, vw] = agent === 'kimi-code' ? KIMI_VIEW.split(' ').map(Number) as [number, number, number] : [0, 0, 24];
  ctx.save();
  ctx.translate(x, y);
  ctx.scale(size / vw, size / vw);
  ctx.translate(-vx, -vy);
  for (const [d, fill] of paths) {
    if (fill === '') {
      const g = ctx.createLinearGradient(0, 0, 24, 24);
      g.addColorStop(0, '#3186ff');
      g.addColorStop(1, '#a77bf3');
      ctx.fillStyle = g;
    } else {
      ctx.fillStyle = fill;
    }
    ctx.fill(new Path2D(d));
  }
  ctx.restore();
  return true;
}

/**
 * The image: the title over the period, one row per model with a bar for the chosen measure, the caveats,
 * and a band with the slogan, then TokenDot's app icon and the website. The bars are all in ink: they
 * compare one measure, and the agent marks already tell the rows apart.
 */
export function drawYieldImage(spec: YieldImageSpec, theme: ImageTheme): HTMLCanvasElement {
  const canvas = document.createElement('canvas');
  const ctx = canvas.getContext('2d')!;
  const font = (weight: number, size: number) => `${weight} ${size}px ${theme.font}`;
  const measureIn = (f: string) => (s: string) => {
    ctx.font = f;
    return ctx.measureText(s).width;
  };

  // Layout first: the height follows how the text wraps.
  const titleLines = wrapText(spec.title, W - 2 * PAD, measureIn(font(700, 44)), 2);
  const headWidths = [MODEL_W, 180, ...OTHER_RIGHTS.map((r, i) => r - (i ? OTHER_RIGHTS[i - 1]! : BAR_X + BAR_W) - 12)];
  const heads = spec.heads.map((h, i) => wrapText(h, headWidths[i]!, measureIn(font(600, 15)), 2));
  const headLines = Math.max(...heads.map(h => h.length));
  const noteLines = wrapText(spec.note, W - 2 * PAD, measureIn(font(400, 15)), 4);

  const titleY = 48;
  const periodY = titleY + titleLines.length * 56 + 18;
  const headY = periodY + 12 + 44;
  const rowsY = headY + headLines * 20 + 14;
  const noteY = rowsY + spec.rows.length * ROW_H + 24;
  const bandY = noteY + noteLines.length * 22 + 40;
  const H = bandY + 76;

  canvas.width = W * SCALE;
  canvas.height = H * SCALE;
  ctx.scale(SCALE, SCALE);
  ctx.textBaseline = 'middle';
  const text = (s: string, x: number, y: number, f: string, color: string, align: CanvasTextAlign = 'left') => {
    ctx.font = f;
    ctx.fillStyle = color;
    ctx.textAlign = align;
    ctx.fillText(s, x, y);
  };
  const rule = (y: number, color: string) => {
    ctx.fillStyle = color;
    ctx.fillRect(PAD, y, W - 2 * PAD, 1);
  };

  ctx.fillStyle = theme.surface;
  ctx.fillRect(0, 0, W, H);

  titleLines.forEach((l, i) => text(l, PAD, titleY + 28 + i * 56, font(700, 44), theme.ink));
  text(ellipsize(spec.period, W - 2 * PAD, measureIn(font(400, 18))), PAD, periodY, font(400, 18), theme.ink2);

  // Headings sit on the rule; the chosen measure's in ink.
  const headX = [PAD, NUM_RIGHT, ...OTHER_RIGHTS];
  heads.forEach((lines, i) => {
    const top = rowsY - 14 - lines.length * 20;
    lines.forEach((l, j) => text(l, headX[i]!, top + 10 + j * 20, font(600, 15), i === 1 ? theme.ink : theme.ink3, i ? 'right' : 'left'));
  });
  rule(rowsY - 1, theme.lineStrong);

  const max = Math.max(0, ...spec.rows.map(r => r.primary ?? 0));
  spec.rows.forEach((r, i) => {
    const y = rowsY + i * ROW_H;
    const mid = y + 30;
    text(ellipsize(r.model, MODEL_W, measureIn(font(600, 22))), PAD, mid, font(600, 22), theme.ink);
    const metaX = drawMark(ctx, r.agent, PAD, y + 49, 16, theme.ink2) ? PAD + 22 : PAD;
    text(ellipsize(r.meta, PAD + MODEL_W - metaX, measureIn(font(400, 15))), metaX, y + 57, font(400, 15), theme.ink3);

    const valueInk = r.few ? theme.ink3 : theme.ink;
    text(r.values[0]!, NUM_RIGHT, mid, font(700, 26), r.primary == null ? theme.ink3 : valueInk, 'right');
    ctx.fillStyle = theme.well;
    roundRect(ctx, BAR_X, mid - 5, BAR_W, 10, 5);
    ctx.fill();
    if (r.primary != null && r.primary > 0 && max > 0) {
      ctx.globalAlpha = r.few ? 0.4 : 1;
      ctx.fillStyle = theme.ink;
      roundRect(ctx, BAR_X, mid - 5, Math.max(10, (r.primary / max) * BAR_W), 10, 5);
      ctx.fill();
      ctx.globalAlpha = 1;
    }
    if (r.week) text(ellipsize(r.week, BAR_W, measureIn(font(400, 15))), BAR_X, y + 57, font(400, 15), theme.ink3);
    r.values.slice(1).forEach((v, j) => text(v, OTHER_RIGHTS[j]!, mid, font(500, 20), r.few || v === DASH ? theme.ink3 : theme.ink2, 'right'));
    if (i < spec.rows.length - 1) rule(y + ROW_H - 1, theme.line);
  });
  rule(rowsY + spec.rows.length * ROW_H - 1, theme.lineStrong);

  noteLines.forEach((l, i) => text(l, PAD, noteY + 11 + i * 22, font(400, 15), theme.ink3));

  ctx.fillStyle = theme.well;
  ctx.fillRect(0, bandY, W, H - bandY);
  const siteFont = font(700, 22);
  const siteW = measureIn(siteFont)(spec.site);
  const ICON = 24, iconX = W - PAD - siteW - 8 - ICON;
  drawAppIcon(ctx, iconX, bandY + 38 - ICON / 2, ICON, theme);
  text(ellipsize(spec.slogan, iconX - PAD - 32, measureIn(font(400, 18))), PAD, bandY + 38, font(400, 18), theme.ink2);
  text(spec.site, W - PAD, bandY + 38, siteFont, theme.ink, 'right');
  return canvas;
}
