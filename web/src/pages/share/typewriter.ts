// Today's share image as a page typed on a typewriter: a few lines in the
// first person, the cost in the ribbon's red, the models listed under them.

import type { Lang } from '../../lib/format';
import { wrapText } from '../usage/yieldImage';
import { clamp, colsOf, fbm, fitCols, layoutGrid, mix, noise2, rng, seedOf, smooth, type GridLine } from './paper';
import { CARD_H, CARD_SCALE, CARD_W } from './receipt';
import type { TodayCard } from './todayCard';

const N = 28;
const M = 112;
const ADV = (CARD_W - 2 * M) / N;
const LH = ADV * 2.45;
const TOP = 196;
/** Rows above the footnote: the site goes on the last line, near the bottom of the page. */
const BODY_ROWS = 13;

const LATIN = '"Courier New", Courier, "Liberation Mono", "Nimbus Mono PS", monospace';
/** A serif for CJK text, close to a typewriter's slab. */
const SERIF: Record<Lang, string> = {
  en: '"Songti SC", STSong, SimSun, "Noto Serif CJK SC", serif',
  zh: '"Songti SC", STSong, SimSun, "Noto Serif CJK SC", "Source Han Serif SC", serif',
  'zh-Hant': '"Songti TC", "PMingLiU", "Noto Serif CJK TC", "Source Han Serif TC", serif',
  ja: '"Hiragino Mincho ProN", "Yu Mincho", YuMincho, "Noto Serif CJK JP", serif',
  ko: 'AppleMyungjo, Batang, "Noto Serif CJK KR", serif',
};

const PAPER = [244, 243, 239];
const BLACK = [30, 30, 34];
const RED = [172, 40, 36];

/** The page's lines: the heading, the three typed lines, the models, then the footnote, typed lightly, and the site at the bottom. */
export function typewriterLines(c: TodayCard): GridLine[] {
  const typed = (text: string, red = false, light = false): GridLine[] => wrapText(text, N, colsOf).map(l => ({ left: l, red, light }));
  const body: GridLine[] = [
    { left: 'TOKENDOT', right: c.day.replaceAll('-', '.') },
    { height: 2 },
    ...typed(c.text.typed[0]),
    ...typed(c.text.typed[1]),
    ...typed(c.text.typed[2], true),
    { height: 1 },
    ...c.rows.map(r => ({ left: fitCols(r.name, N - colsOf(r.tokens) - 2), right: r.tokens })),
  ];
  const used = body.reduce((a, b) => a + (b.height ?? 1), 0);
  return [...body, { height: Math.max(1, BODY_ROWS - used) }, ...typed(c.text.typedNote, false, true), { right: c.site }];
}

/**
 * The page. Each key strikes on its own: its own weight, a little off the
 * line and turned, heavier on one side. The strikes are drawn into a mask
 * whose red channel holds the pressure and blue the ribbon's red half, then
 * spread a little and pressed into the paper's weave.
 */
export function drawTypewriter(c: TodayCard): HTMLCanvasElement {
  const S = CARD_SCALE, W = CARD_W * S, H = CARD_H * S;
  const g = layoutGrid(typewriterLines(c), N);
  const cjk = SERIF[c.lang];

  const probe = document.createElement('canvas').getContext('2d')!;
  probe.font = `700 100px ${LATIN}`;
  const F = ADV / (probe.measureText('0').width / 100);

  // Only the band with text is pressed; the rest is bare paper.
  const bx0 = Math.floor((M - 24) * S), bx1 = Math.ceil((CARD_W - M + 24) * S);
  const by0 = Math.max(0, Math.floor((TOP - 12) * S)), by1 = Math.min(H, Math.ceil((TOP + g.rows * LH + 12) * S));
  const BW = bx1 - bx0, BH = by1 - by0;
  const mask = document.createElement('canvas');
  mask.width = BW;
  mask.height = BH;
  const m = mask.getContext('2d', { willReadFrequently: true })!;
  m.textAlign = 'center';
  m.textBaseline = 'alphabetic';
  const R = rng(seedOf(c.day));
  const gs = () => (R() + R() + R() - 1.5) / 1.5;
  const rowOff = Array.from({ length: Math.ceil(g.rows) + 2 }, () => gs() * 0.9);
  for (const q of g.glyphs) {
    const cx = M + (q.col + q.w / 2) * ADV;
    const base = TOP + q.row * LH + (LH + 0.62 * F) / 2 + rowOff[Math.round(q.row)]!;
    const p0 = (0.4 + 0.6 * Math.pow(R(), 0.7)) * (q.light ? 0.45 : 1), p1 = clamp(p0 + gs() * 0.45, q.light ? 0.1 : 0.25, q.light ? 0.5 : 1), ang = R() * Math.PI * 2, blue = q.red ? 255 : 0;
    m.save();
    m.translate((cx + gs() * 1.1) * S - bx0, (base + gs() * 1.5) * S - by0);
    m.rotate(gs() * 0.02);
    m.scale(S, S);
    const dx = Math.cos(ang) * F * 0.4, dy = Math.sin(ang) * F * 0.4;
    const gr = m.createLinearGradient(-dx, -F * 0.35 - dy, dx, -F * 0.35 + dy);
    gr.addColorStop(0, `rgb(${(p0 * 255) | 0},0,${blue})`);
    gr.addColorStop(1, `rgb(${(p1 * 255) | 0},0,${blue})`);
    m.fillStyle = gr;
    m.font = q.wide ? `500 ${F * 1.1}px ${cjk}` : `700 ${F}px ${LATIN}`;
    m.fillText(q.ch, 0, 0);
    m.restore();
  }
  const md = m.getImageData(0, 0, BW, BH).data, n = BW * BH;
  const A = new Float32Array(n), PR = new Float32Array(n), RD = new Float32Array(n);
  for (let i = 0; i < n; i++) {
    const a = md[i * 4 + 3]! / 255;
    A[i] = a;
    PR[i] = (a * md[i * 4]!) / 255;
    RD[i] = (a * md[i * 4 + 2]!) / 255;
  }
  const r = Math.max(1, Math.round(0.75 * S));
  const tmp = new Float32Array(n);
  for (const f of [A, PR, RD]) for (let pass = 0; pass < 2; pass++) boxBlur(f, tmp, BW, BH, r);

  // The paper's slow fibre pattern, sampled every G pixels and interpolated.
  const G = 8, gw = Math.ceil(W / G) + 2, gh = Math.ceil(H / G) + 2, fib = new Float32Array(gw * gh);
  for (let j = 0; j < gh; j++) for (let i = 0; i < gw; i++) fib[j * gw + i] = fbm((i * G) / S * 0.02, (j * G) / S * 0.006, 3, 11);
  const lightX = new Float32Array(W);
  for (let x = 0; x < W; x++) lightX[x] = ((x + 0.5) / S / CARD_W - 0.32) ** 2;

  const out = document.createElement('canvas');
  out.width = W;
  out.height = H;
  const ctx = out.getContext('2d')!;
  const im = ctx.createImageData(W, H), D = im.data;
  for (let y = 0; y < H; y++) {
    const Y = (y + 0.5) / S, lightY = (Y / CARD_H - 0.28) ** 2, gy = y / G, j = Math.floor(gy), fy = gy - j;
    const inBand = y >= by0 && y < by1;
    for (let x = 0; x < W; x++) {
      const o = (y * W + x) * 4, gx = x / G, i = Math.floor(gx), fx = gx - i, k = j * gw + i;
      const slow = mix(mix(fib[k]!, fib[k + 1]!, fx), mix(fib[k + gw]!, fib[k + gw + 1]!, fx), fy);
      const tone = (1.012 - 0.055 * (lightX[x]! + lightY)) * (1 + 0.012 * (slow - 0.5));
      let c0 = PAPER[0]! * tone, c1 = PAPER[1]! * tone, c2 = PAPER[2]! * tone;
      const bi = inBand && x >= bx0 && x < bx1 ? (y - by0) * BW + (x - bx0) : -1;
      const a = bi < 0 ? 0 : A[bi]!;
      if (a > 0.003) {
        const X = (x + 0.5) / S, p = PR[bi]! / a, rd = RD[bi]! / a;
        const weave = 0.5 + 0.5 * Math.sin((X + Y) * 2.1) * Math.sin((X - Y) * 2.1);
        const tex = 0.56 + 0.2 * weave * (1.25 - p) + 0.24 * noise2(X * 0.16, Y * 0.16, 13) + 0.22 * (noise2(X * 1.3, Y * 1.3, 17) - 0.5);
        const ink = smooth(0.25, 0.43, a * (0.4 + 0.72 * p) * tex) * (0.6 + 0.4 * p) * 0.95;
        const t = smooth(0.3, 0.7, rd);
        // Where the ribbon only grazed the paper it is pressed a little darker.
        const dent = 1 - 0.05 * smooth(0.02, 0.25, a) * (1 - ink);
        c0 = mix(c0, mix(BLACK[0]!, RED[0]!, t), ink) * dent;
        c1 = mix(c1, mix(BLACK[1]!, RED[1]!, t), ink) * dent;
        c2 = mix(c2, mix(BLACK[2]!, RED[2]!, t), ink) * dent;
      }
      D[o] = c0;
      D[o + 1] = c1;
      D[o + 2] = c2;
      D[o + 3] = 255;
    }
  }
  ctx.putImageData(im, 0, 0);
  return out;
}

/** A box blur of radius r over a w × h field, in place; tmp is scratch of the same size. */
function boxBlur(f: Float32Array, tmp: Float32Array, w: number, h: number, r: number) {
  const d = 2 * r + 1;
  for (let y = 0; y < h; y++) {
    const row = y * w;
    let acc = 0;
    for (let x = -r; x < w; x++) {
      if (x + r < w) acc += f[row + x + r]!;
      if (x - r - 1 >= 0) acc -= f[row + x - r - 1]!;
      if (x >= 0) tmp[row + x] = acc / d;
    }
  }
  // Down the columns row by row, a running sum per column, so memory is read in order.
  const acc = new Float32Array(w);
  for (let y = 0; y < r && y < h; y++) for (let x = 0; x < w; x++) acc[x]! += tmp[y * w + x]!;
  for (let y = 0; y < h; y++) {
    const add = (y + r) * w, sub = (y - r - 1) * w, row = y * w;
    if (y + r < h) for (let x = 0; x < w; x++) acc[x]! += tmp[add + x]!;
    if (sub >= 0) for (let x = 0; x < w; x++) acc[x]! -= tmp[sub + x]!;
    for (let x = 0; x < w; x++) f[row + x] = acc[x]! / d;
  }
}
