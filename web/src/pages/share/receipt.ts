// Today's share image as a thermal receipt: a strip of paper printed in dots,
// torn at the bottom, lying a little askew on a plain table.

import { wrapText } from '../usage/yieldImage';
import { clamp, colsOf, fitCols, hash2, layoutGrid, mix, noise2, smooth, type GridLine } from './paper';
import type { TodayCard } from './todayCard';

/** Logical size of the image, 3:4; the PNG has SCALE times the pixels. */
export const CARD_W = 1080;
export const CARD_H = 1440;
export const CARD_SCALE = 2;

// The paper: N columns of ADV px between PAD margins, rows LH px apart. The
// print head lays dots P px apart.
const N = 30;
const RW = 640;
const PAD = 50;
const ADV = (RW - 2 * PAD) / N;
const LH = 42;
const TOP = 62;
const BOT = 74;
const P = 1.4;
/** The tallest the receipt is drawn; a longer one is scaled down to fit. */
const MAX_DRAWN = 1250;
const QR_PX = 150;

const MONO = 'ui-monospace, "SF Mono", Menlo, Consolas, "DejaVu Sans Mono", "Liberation Mono", monospace';
const PAPER = [251, 251, 249];
const INK = [34, 34, 38];

/** The receipt's lines, centered ones wrapped to the paper's width. */
export function receiptLines(c: TodayCard): GridLine[] {
  const center = (text: string): GridLine[] => wrapText(text, N, colsOf).map(l => ({ center: l }));
  const left = (text: string): GridLine[] => wrapText(text, N, colsOf).map(l => ({ left: l }));
  return [
    { center: 'TOKENDOT', scale: 2, height: 2.1 },
    { center: c.site },
    { height: 0.8 },
    ...center(c.text.receiptHead),
    ...center(`${c.day}  ${c.text.receiptAsOf}`),
    { center: '-'.repeat(N) },
    ...c.rows.flatMap((r): GridLine[] => [{ left: fitCols(r.name, N) }, { left: `${r.tokens} token`, right: r.cost.replace('$', ''), indent: 3 }]),
    { center: '-'.repeat(N) },
    { left: c.text.receiptTotal },
    { center: c.tokens, scale: 3, height: 2.75 },
    { left: fitCols(c.text.receiptAmount, N - colsOf(c.cost) - 1), right: c.cost },
    ...left(c.text.receiptNote),
    { center: '='.repeat(N) },
    { height: 0.9 },
    { qr: true, height: 4.2 },
    ...center(c.text.receiptScan),
    { height: 0.7 },
    ...center(c.text.receiptThanks),
  ];
}

function canvasOf(w: number, h: number): [HTMLCanvasElement, CanvasRenderingContext2D] {
  const cv = document.createElement('canvas');
  cv.width = w;
  cv.height = h;
  return [cv, cv.getContext('2d', { willReadFrequently: true })!];
}

/** The torn bottom edge: how far above the paper's bottom it is at x. */
const tear = (x: number) => {
  const t = x / 9, k = Math.floor(t), f = t - k;
  return -5.5 * (1 - Math.abs(f * 2 - 1)) + 1.6 * (hash2(k, 0, 9) - 0.5);
};

/**
 * The receipt. Text and the QR code are laid down as dots on a bitmap one dot
 * per pixel, double and triple size text as the same dots made bigger, then
 * printed on the paper with uneven density. cjk is the font for CJK text;
 * dark puts the paper on a dark table.
 */
export function drawReceipt(c: TodayCard, cjk: string, dark: boolean): HTMLCanvasElement {
  const S = CARD_SCALE;
  const g = layoutGrid(receiptLines(c), N);
  const RH = Math.round(TOP + g.rows * LH + BOT);

  // The font size at which a digit advances one column.
  const [, mc] = canvasOf(1, 1);
  mc.font = `600 100px ${MONO}`;
  const F = ADV / (mc.measureText('0').width / 100);

  const LW = Math.ceil(RW / P), LT = Math.ceil(RH / P);
  const [, l] = canvasOf(LW, LT);
  l.fillStyle = '#000';
  l.textAlign = 'center';
  l.textBaseline = 'alphabetic';
  l.imageSmoothingEnabled = false;
  for (const q of g.glyphs) {
    const cx = PAD + (q.col + q.w / 2) * ADV;
    const base = TOP + q.row * LH + (q.height * LH + 0.7 * F * q.scale) / 2;
    const font = `600 ${F / P}px ${q.wide ? cjk : MONO}`;
    if (q.scale === 1) {
      l.font = font;
      l.fillText(q.ch, cx / P, base / P);
      continue;
    }
    const tw = Math.ceil((q.w / q.scale) * ADV / P) + 6, th = Math.ceil((F * 1.4) / P);
    const [tc, t] = canvasOf(tw, th);
    t.font = font;
    t.textAlign = 'center';
    t.fillText(q.ch, tw / 2, th * 0.78);
    const im = t.getImageData(0, 0, tw, th);
    for (let i = 3; i < im.data.length; i += 4) im.data[i] = im.data[i]! > 110 ? 255 : 0;
    t.putImageData(im, 0, 0);
    l.drawImage(tc, cx / P - (tw * q.scale) / 2, base / P - th * 0.78 * q.scale, tw * q.scale, th * q.scale);
  }
  if (g.qr) {
    // Whole dots per module, so its edges print sharp.
    const n = c.qr.length, m = Math.max(3, Math.round(QR_PX / n / P)), size = n * m;
    const x0 = Math.round((RW / P - size) / 2), y0 = Math.round((TOP + g.qr.row * LH + (g.qr.height * LH) / 2) / P - size / 2);
    c.qr.forEach((row, j) => row.forEach((on, i) => on && l.fillRect(x0 + i * m, y0 + j * m, m, m)));
  }
  const lo = l.getImageData(0, 0, LW, LT).data;
  const B = new Float32Array(LW * LT);
  for (let i = 0; i < B.length; i++) B[i] = lo[i * 4 + 3]! > 110 ? 0.8 + 0.2 * hash2(i % LW, (i / LW) | 0, 3) : 0;

  // Print: each pixel reads the dots around it. Density varies along the paper and across it.
  const PW = Math.round(RW * S), PH = Math.round(RH * S);
  const [pc, pctx] = canvasOf(PW, PH);
  const im = pctx.createImageData(PW, PH), D = im.data;
  const colI = new Int32Array(PW), colF = new Float32Array(PW), colEdge = new Float32Array(PW), colInk = new Float32Array(PW), colCurl = new Float32Array(PW);
  for (let x = 0; x < PW; x++) {
    const X = (x + 0.5) / S, u = X / P - 0.5, i = Math.max(0, Math.min(LW - 2, Math.floor(u)));
    colI[x] = i;
    colF[x] = clamp(u - i);
    colEdge[x] = RH - 2 + tear(X);
    colInk[x] = (0.93 + 0.07 * noise2((X / P) * 0.4, 7.7, 5)) * 0.93;
    colCurl[x] = 0.045 * Math.pow(Math.abs(X / RW - 0.4) * 2, 2.4);
  }
  for (let y = 0; y < PH; y++) {
    const Y = (y + 0.5) / S, v = Y / P - 0.5, j = Math.max(0, Math.min(LT - 2, Math.floor(v))), fy = clamp(v - j);
    const band = 0.88 + 0.14 * (noise2(Y * 0.006, 1.5, 4) - 0.5) * 2;
    const rowCurl = 0.022 * (Y / RH) - 0.01 * Math.sin((Y / RH) * 6.2 + 1.1);
    for (let x = 0; x < PW; x++) {
      const a = clamp((colEdge[x]! - Y) * S + 0.5);
      if (a <= 0) continue;
      const o = (y * PW + x) * 4, k = j * LW + colI[x]!, fx = colF[x]!;
      const b0 = B[k]!, b1 = B[k + 1]!, b2 = B[k + LW]!, b3 = B[k + LW + 1]!;
      const ink = b0 + b1 + b2 + b3 === 0 ? 0 : smooth(0.3, 0.62, mix(mix(b0, b1, fx), mix(b2, b3, fx), fy)) * band * colInk[x]!;
      const paper = 1 - colCurl[x]! - rowCurl;
      for (let ch = 0; ch < 3; ch++) D[o + ch] = mix(PAPER[ch]! * paper, INK[ch]!, ink);
      D[o + 3] = 255 * a;
    }
  }
  pctx.putImageData(im, 0, 0);

  const [out, x] = canvasOf(CARD_W * S, CARD_H * S);
  const bg = dark ? '#1d1d1f' : '#e8e8ed';
  x.fillStyle = bg;
  x.fillRect(0, 0, out.width, out.height);
  const edge = new Path2D();
  edge.moveTo(-RW / 2, -RH / 2);
  edge.lineTo(RW / 2, -RH / 2);
  for (let X = RW; X >= 0; X -= 0.5) edge.lineTo(X - RW / 2, RH / 2 - 2 + tear(X));
  edge.closePath();
  x.save();
  x.translate((CARD_W / 2) * S, (CARD_H / 2) * S);
  x.rotate((-1.8 * Math.PI) / 180);
  const k = Math.min(1, MAX_DRAWN / RH);
  x.scale(S * k, S * k);
  x.fillStyle = bg;
  // Shadow offsets and blur are in pixels, untouched by the transform.
  const shadows: [string, number, number][] = dark
    ? [['rgba(0,0,0,.55)', 80, 34], ['rgba(0,0,0,.4)', 16, 6], ['rgba(0,0,0,.3)', 2, 1]]
    : [['rgba(20,22,30,.16)', 80, 34], ['rgba(20,22,30,.12)', 16, 6], ['rgba(20,22,30,.10)', 2, 1]];
  for (const [color, blur, dy] of shadows) {
    x.shadowColor = color;
    x.shadowBlur = blur * S;
    x.shadowOffsetY = dy * S;
    x.fill(edge);
  }
  x.shadowColor = 'transparent';
  x.imageSmoothingQuality = 'high';
  x.drawImage(pc, -RW / 2, -RH / 2, RW, RH);
  x.restore();
  return out;
}
