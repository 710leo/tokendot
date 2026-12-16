// What the receipt and the typewriter page share: seeded noise for paper and
// ink, and a grid of monospaced columns in which a CJK character takes two.

export const clamp = (x: number, a = 0, b = 1) => (x < a ? a : x > b ? b : x);
export const mix = (a: number, b: number, t: number) => a + (b - a) * t;
export const smooth = (a: number, b: number, x: number) => {
  const t = clamp((x - a) / (b - a));
  return t * t * (3 - 2 * t);
};

/** A seeded generator of numbers in [0, 1). */
export function rng(seed: number): () => number {
  let s = seed >>> 0;
  return () => {
    s = (s + 0x6d2b79f5) >>> 0;
    let t = s;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** A number in [0, 1) for a lattice point. */
export function hash2(x: number, y: number, s = 0): number {
  let h = Math.imul(x | 0, 374761393) ^ Math.imul(y | 0, 668265263) ^ Math.imul(s | 0, 1274126177);
  h = Math.imul(h ^ (h >>> 13), 1274126177);
  return ((h ^ (h >>> 16)) >>> 0) / 4294967296;
}

/** Value noise in [0, 1], smooth between lattice points. */
export function noise2(x: number, y: number, s = 0): number {
  const xi = Math.floor(x), yi = Math.floor(y), xf = x - xi, yf = y - yi;
  const u = xf * xf * (3 - 2 * xf), v = yf * yf * (3 - 2 * yf);
  return mix(mix(hash2(xi, yi, s), hash2(xi + 1, yi, s), u), mix(hash2(xi, yi + 1, s), hash2(xi + 1, yi + 1, s), u), v);
}

/** Octaves of noise2 summed, in [0, 1]. */
export function fbm(x: number, y: number, octaves: number, s = 0): number {
  let a = 0.5, r = 0, n = 0;
  for (let i = 0; i < octaves; i++) {
    r += a * noise2(x, y, s + i * 17);
    n += a;
    a *= 0.5;
    x *= 2.03;
    y *= 2.03;
  }
  return r / n;
}

/** A seed from a string, so the same day prints the same way. */
export function seedOf(s: string): number {
  let h = 2166136261;
  for (const ch of s) h = Math.imul(h ^ ch.charCodeAt(0), 16777619) >>> 0;
  return h;
}

// Hangul Jamo, CJK punctuation to Yi, Hangul syllables, compatibility ideographs and forms, fullwidth forms.
const WIDE = /[\u1100-\u115f\u2e80-\u303e\u3040-\ua4cf\uac00-\ud7a3\uf900-\ufaff\ufe30-\ufe4f\uff00-\uff60\uffe0-\uffe6]/;

/** Whether ch takes two columns. */
export const isWide = (ch: string) => WIDE.test(ch);

/** The columns text takes. */
export const colsOf = (text: string) => Array.from(text).reduce((a, ch) => a + (isWide(ch) ? 2 : 1), 0);

/** text cut to at most n columns, ending in an ellipsis when cut. */
export function fitCols(text: string, n: number): string {
  if (colsOf(text) <= n) return text;
  const chars = Array.from(text);
  while (chars.length && colsOf(chars.join('').trimEnd()) + 1 > n) chars.pop();
  return chars.join('').trimEnd() + '…';
}

/**
 * One line of the grid. Text goes left (indented by `indent` columns),
 * right or centered; `scale` prints it that many times larger, and `height`
 * is the line's height in rows (default: its scale). A line without text
 * is a gap; `qr` reserves it for the QR code.
 */
export interface GridLine {
  left?: string;
  right?: string;
  center?: string;
  indent?: number;
  scale?: number;
  height?: number;
  red?: boolean;
  /** Struck lightly, for small print. */
  light?: boolean;
  qr?: boolean;
}

export interface Glyph {
  ch: string;
  /** Column of the glyph's left edge; a line centered on an odd width starts half a column in. */
  col: number;
  /** Columns taken, scale included. */
  w: number;
  wide: boolean;
  /** Row of the line's top and the line's height in rows. */
  row: number;
  height: number;
  scale: number;
  red: boolean;
  light: boolean;
}

/** The glyphs of lines on a grid n columns wide, the QR code's place, and the rows taken. */
export function layoutGrid(lines: GridLine[], n: number): { glyphs: Glyph[]; qr: { row: number; height: number } | null; rows: number } {
  const glyphs: Glyph[] = [];
  let qr: { row: number; height: number } | null = null;
  let row = 0;
  for (const ln of lines) {
    const scale = ln.scale ?? 1;
    const height = ln.height ?? scale;
    const put = (text: string, from: number) => {
      let c = from;
      for (const ch of text) {
        const w = (isWide(ch) ? 2 : 1) * scale;
        if (ch !== ' ') glyphs.push({ ch, col: c, w, wide: w > scale, row, height, scale, red: !!ln.red, light: !!ln.light });
        c += w;
      }
    };
    if (ln.center != null) put(ln.center, (n - colsOf(ln.center) * scale) / 2);
    if (ln.left != null) put(ln.left, ln.indent ?? 0);
    if (ln.right != null) put(ln.right, n - colsOf(ln.right) * scale);
    if (ln.qr) qr = { row, height };
    row += height;
  }
  return { glyphs, qr, rows: row };
}
