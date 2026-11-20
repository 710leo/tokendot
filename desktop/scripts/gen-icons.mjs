// Draws TokenDot's icons (a plain dot) without any image library, so the
// assets can be regenerated with nothing but Node.
//
//   node scripts/gen-icons.mjs        (then: pnpm tauri icon src-tauri/icons/app-source.png)
//
// Outputs in src-tauri/icons/:
//   tray-template.png  black dot on transparent; macOS tints it as a template image
//   tray.png           gray dot for Windows and Linux, readable on light and dark task bars
//   app-source.png     1024px source that `tauri icon` turns into .icns/.ico/.png

import { writeFileSync } from "node:fs";
import { deflateSync, crc32 } from "node:zlib";
import { fileURLToPath } from "node:url";

const outDir = fileURLToPath(new URL("../src-tauri/icons/", import.meta.url));

// shape(x, y) returns [r, g, b, a] for a point in pixel space; each pixel is
// supersampled 4x4 so edges are antialiased.
function render(size, shape) {
  const px = Buffer.alloc(size * size * 4);
  const n = 4;
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const acc = [0, 0, 0, 0];
      for (let sy = 0; sy < n; sy++) {
        for (let sx = 0; sx < n; sx++) {
          const [r, g, b, a] = shape(x + (sx + 0.5) / n, y + (sy + 0.5) / n);
          acc[0] += r * a; acc[1] += g * a; acc[2] += b * a; acc[3] += a;
        }
      }
      const i = (y * size + x) * 4;
      const a = acc[3] / (n * n);
      px[i + 3] = Math.round(a * 255);
      for (let c = 0; c < 3; c++) px[i + c] = a ? Math.round(acc[c] / acc[3]) : 0;
    }
  }
  return encodePNG(size, px);
}

function encodePNG(size, rgba) {
  const rows = Buffer.alloc(size * (size * 4 + 1));
  for (let y = 0; y < size; y++) {
    rgba.copy(rows, y * (size * 4 + 1) + 1, y * size * 4, (y + 1) * size * 4);
  }
  const chunk = (type, data) => {
    const len = Buffer.alloc(4);
    len.writeUInt32BE(data.length);
    const body = Buffer.concat([Buffer.from(type), data]);
    const crc = Buffer.alloc(4);
    crc.writeUInt32BE(crc32(body));
    return Buffer.concat([len, body, crc]);
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(size, 0);
  ihdr.writeUInt32BE(size, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 6; // RGBA
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk("IHDR", ihdr),
    chunk("IDAT", deflateSync(rows, { level: 9 })),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}

const dot = (size, diameter, rgb) => (x, y) => {
  const c = size / 2;
  return Math.hypot(x - c, y - c) <= diameter / 2 ? [...rgb, 1] : [0, 0, 0, 0];
};

// The menu bar draws a status item 18 pt tall, so a 36 px canvas maps to 2x.
writeFileSync(outDir + "tray-template.png", render(36, dot(36, 18, [0, 0, 0])));
writeFileSync(outDir + "tray.png", render(32, dot(32, 16, [138, 138, 138])));

// App icon: a light dot on a dark rounded square, inset like macOS app icons.
const S = 1024;
writeFileSync(outDir + "app-source.png", render(S, (x, y) => {
  const inset = 100, r = 185, half = (S - 2 * inset) / 2, c = S / 2;
  const qx = Math.max(Math.abs(x - c) - (half - r), 0);
  const qy = Math.max(Math.abs(y - c) - (half - r), 0);
  if (Math.hypot(qx, qy) > r) return [0, 0, 0, 0];
  return Math.hypot(x - c, y - c) <= 170 ? [242, 242, 242, 1] : [28, 28, 30, 1];
}));
