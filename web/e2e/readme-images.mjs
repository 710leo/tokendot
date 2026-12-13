// Records the images the READMEs show, from the e2e build with the built-in
// sample data in the light theme: the 30-second tour in each interface language
// (docs/images/demo.gif in English, demo-zh.gif, demo-zh-hant.gif, demo-ja.gif and
// demo-ko.gif), and three English screenshots at 2x pixels: tray.png, findings.png
// and speed.png.
//
//   pnpm build:e2e
//   node e2e/readme-images.mjs [demo-en] [demo-zh] [demo-zh-Hant] [demo-ja] [demo-ko] [shots]    all by default
//
// Each tour is a series of screenshots with a drawn cursor, written with their
// durations to e2e/out/readme/<name>/, then turned into a GIF by ffmpeg. The
// sample data is anchored to the current time, so dates and clock times follow
// the moment the script runs.
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { sleep, startChrome, startPreview } from './cdp.mjs';

const HERE = dirname(fileURLToPath(import.meta.url));
const IMAGES = resolve(HERE, '../../docs/images');
const OUT = join(HERE, 'out/readme');
const W = 1280, H = 800;
// The window of the README screenshots, in CSS pixels.
const SHOT = [1180, 780];
const TRAY_WIDTH = 340;
// The tray panel grows with its content up to this height, then scrolls.
const TRAY_MAX = 440;
const GIF_FILTER = 'split[a][b];[a]palettegen=stats_mode=full:max_colors=256[p];[b][p]paletteuse=dither=none:diff_mode=rectangle';
const CURSOR = `<svg xmlns="http://www.w3.org/2000/svg" width="22" height="22" viewBox="0 0 22 22"><path d="M3 2 L3 18 L7.2 14.2 L10 20.5 L12.6 19.4 L9.9 13.2 L15.5 13.2 Z" fill="#111" stroke="#fff" stroke-width="1.4" stroke-linejoin="round"/></svg>`;

const LANGS = ['en', 'zh', 'zh-Hant', 'ja', 'ko'];
const LOCALES = { en: 'en-US', zh: 'zh-CN', 'zh-Hant': 'zh-TW', ja: 'ja-JP', ko: 'ko-KR' };
const readJSON = path => JSON.parse(readFileSync(resolve(HERE, path), 'utf8'));
// The session the tour opens has a title in the interface's language: an English one, or a
// Chinese one from the sample, shown translated in the other languages (mock/samples).
const SESSION_ZH = '排查偶发的 502';
const tourText = lang => ({
  cost: readJSON(`../src/locales/${lang}.json`)['measure.cost'],
  session: lang === 'en' ? 'Upgrade dependencies and rerun regression tests' : lang === 'zh' ? SESSION_ZH : readJSON(`../mock/samples/${lang}.json`).pairs[SESSION_ZH],
  time: LOCALES[lang],
});

const what = process.argv.slice(2);
const want = name => !what.length || what.includes(name);

const preview = await startPreview();
const c = await startChrome();
const base = preview.url;

const viewport = (width, height, scale = 1) => c.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: scale, mobile: false });
const box = sel => c.ev(`(()=>{const r=document.querySelector(${JSON.stringify(sel)})?.getBoundingClientRect();return r?[r.left,r.top,r.width,r.height]:null})()`);
const centerOf = async sel => {
  const b = await box(sel);
  return b && [b[0] + b[2] / 2, b[1] + b[3] / 2];
};
const byText = (sel, text) => `[...document.querySelectorAll(${JSON.stringify(sel)})].find(e=>e.textContent.trim()===${JSON.stringify(text)})`;
const centerOfText = (sel, text) => c.ev(`(()=>{const e=${byText(sel, text)};if(!e)return null;const r=e.getBoundingClientRect();return [r.left+r.width/2,r.top+r.height/2]})()`);
const settle = async () => {
  await c.waitFor(`!document.querySelector('.sk') && !document.querySelector('[aria-busy="true"]') && !document.querySelector('.stale')`, 8000);
  await sleep(500);
};
/** The tray panel's height for its content, as the desktop shell would size it, before the cap. */
const trayHeight = () => c.ev(`(()=>{const s=document.querySelector('.pop-scroll'),b=document.querySelector('.pop-body');if(!s||!b)return ${TRAY_MAX};const cs=getComputedStyle(s);return Math.ceil(b.getBoundingClientRect().height+(parseFloat(cs.paddingTop)||0)+(parseFloat(cs.paddingBottom)||0))})()`);

/**
 * Sets the language and the light theme, on the server and in the page, then
 * shows the stats page once: a model keeps the color it got where it was first
 * shown, so the tray panel's colors match the stats page's in every image.
 */
async function prefs(lang) {
  await fetch(base + '/api/v1/settings', { method: 'PUT', body: JSON.stringify({ theme: 'light', language: lang }) });
  await c.navigate(base + '/');
  await c.ev(`localStorage.setItem('tokendot.prefs', JSON.stringify({ theme: 'light', lang: '${lang}' }))`);
  await viewport(W, H);
  await c.navigate(base + '/#/');
  await settle();
}

/** Records the tour in one language and writes it as a GIF. */
async function tour(lang, gif) {
  const dir = join(OUT, 'demo-' + lang);
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(dir, { recursive: true });
  const L = tourText(lang);
  const frames = [];
  let cursor = null;
  const drawCursor = () => cursor
    ? c.ev(`(()=>{let el=document.getElementById('demo-cursor');if(!el){el=document.createElement('div');el.id='demo-cursor';el.style.cssText='position:fixed;z-index:2147483647;pointer-events:none;width:22px;height:22px';el.innerHTML=${JSON.stringify(CURSOR)};document.body.appendChild(el)}el.style.left=(${cursor[0]}-3)+'px';el.style.top=(${cursor[1]}-2)+'px'})()`)
    : c.ev(`document.getElementById('demo-cursor')?.remove()`);
  /** Takes a frame that stays on screen for `sec` seconds. */
  const frame = async sec => {
    await drawCursor();
    await sleep(120);
    const file = join(dir, `f${String(frames.length + 1).padStart(3, '0')}.png`);
    await c.shot(file);
    frames.push([file, sec]);
  };
  const move = async (x, y) => {
    cursor = [x, y];
    await c.mouse('mouseMoved', x, y);
  };
  /** Glides the cursor to (x, y) in a few frames. */
  const glide = async (x, y, steps = 5, sec = 0.08) => {
    const [x0, y0] = cursor ?? [W - 200, H - 120];
    for (let i = 1; i <= steps; i++) {
      const t = i / steps, e = t < 0.5 ? 2 * t * t : 1 - (-2 * t + 2) ** 2 / 2;
      await move(x0 + (x - x0) * e, y0 + (y - y0) * e);
      if (i < steps) await frame(sec);
    }
  };

  await prefs(lang);
  await viewport(W, H);

  // 1. Stats: tokens per day by model, the tooltip following the cursor.
  await c.navigate(base + '/#/');
  await settle();
  cursor = [W - 260, H - 90];
  await frame(1.8);
  const chart = await box('[data-block="spend"] .chart svg') ?? await box('.chart svg');
  const cy = chart[1] + chart[3] * 0.55;
  await glide(chart[0] + chart[2] * 0.30, cy);
  for (const f of [0.30, 0.38, 0.46, 0.55, 0.63, 0.71]) {
    await move(chart[0] + chart[2] * f, cy);
    await sleep(150);
    await frame(0.32);
  }
  await frame(0.9);

  // 2. The same chart in cost.
  const costBtn = await centerOfText('.seg button', L.cost);
  await glide(costBtn[0], costBtn[1]);
  await frame(0.25);
  await c.ev(`${byText('.seg button', L.cost)}.click()`);
  await settle();
  await move(costBtn[0], costBtn[1]);
  await frame(1.8);

  // 3. Speed: turn time P50 by model.
  const speedTile = await centerOf('.tile:nth-of-type(2)') ?? [730, 175];
  await glide(speedTile[0], speedTile[1]);
  await frame(0.25);
  await c.navigate(base + '/#/?section=speed');
  await settle();
  await move(speedTile[0], speedTile[1]);
  await frame(1.4);
  const sc = await box('[data-block="turns"] .chart svg') ?? await box('.chart svg');
  const sy = sc[1] + sc[3] * 0.45;
  await glide(sc[0] + sc[2] * 0.55, sy);
  for (const f of [0.55, 0.65, 0.75]) {
    await move(sc[0] + sc[2] * f, sy);
    await sleep(150);
    await frame(0.4);
  }
  await frame(0.8);

  // 4. Quality: interrupted turns and errors.
  const qTile = await centerOf('.tile:nth-of-type(3)') ?? [1080, 175];
  await glide(qTile[0], qTile[1]);
  await frame(0.25);
  await c.navigate(base + '/#/?section=quality');
  await settle();
  await move(qTile[0], qTile[1]);
  await frame(2.2);

  // 5. Sessions, one session, one turn's spans.
  const navSessions = await centerOf('.nav a[href*="sessions"], .side a[href*="sessions"]') ?? [43, 98];
  await glide(navSessions[0], navSessions[1]);
  await frame(0.25);
  await c.navigate(base + '/#/sessions');
  await settle();
  await move(navSessions[0], navSessions[1]);
  await frame(1.2);
  const row = await c.ev(`(()=>{const r=[...document.querySelectorAll('tbody tr')].find(r=>r.innerText.includes(${JSON.stringify(L.session)}));if(!r)return null;const b=r.getBoundingClientRect();return [b.left+180,b.top+b.height/2]})()`);
  await glide(row[0], row[1]);
  await frame(0.3);
  const sid = await c.ev(`(async()=>{const p=await fetch('/api/v1/sessions?limit=100&from='+(Date.now()-40*864e5)+'&to='+Date.now()).then(r=>r.json());return p.items.find(s=>s.title===${JSON.stringify(L.session)})?.id})()`);
  await c.navigate(base + '/#/sessions?session=' + encodeURIComponent(sid));
  await settle();
  cursor = null;
  await frame(1.3);
  const open = await centerOf('.turn-open');
  cursor = [open[0] + 120, open[1] + 60];
  await glide(open[0], open[1]);
  await frame(0.3);
  await c.ev(`document.querySelector('.turn-open').click()`);
  await c.waitFor(`!!document.querySelector('[data-testid="trace"] .trace-row')`, 5000);
  await settle();
  cursor = null;
  await frame(1.4);
  // Select a tool call, to show its input and output, when the turn has one.
  const tool = await c.ev(`(()=>{const r=[...document.querySelectorAll('.trace-row')].find(r=>/Bash|Grep|Edit/.test(r.innerText));if(!r)return null;const b=r.getBoundingClientRect();return [b.left+b.width/2,b.top+b.height/2]})()`);
  if (tool) {
    cursor = [tool[0] + 160, tool[1] + 60];
    await glide(tool[0], tool[1]);
    await c.click(tool[0], tool[1]);
    await sleep(600);
    await frame(2.2);
  }
  cursor = null;

  // 6. Findings.
  await c.navigate(base + '/#/findings');
  await settle();
  await frame(3.2);

  // 7. The tray panel, dropped from the menu bar over the stats page.
  await viewport(TRAY_WIDTH, 900);
  await c.navigate(base + '/#/popover');
  await settle();
  const panel = Math.min(TRAY_MAX, await trayHeight());
  await viewport(W, H);
  await c.navigate(base + '/#/');
  await settle();
  await drawCursor();
  const bg = join(dir, 'tray-bg.png');
  await c.shot(bg);
  const today = await c.ev(`fetch('/api/v1/today?tz='+encodeURIComponent(Intl.DateTimeFormat().resolvedOptions().timeZone)).then(r=>r.json()).then(d=>Object.values(d.totals.tokens).reduce((a,b)=>a+(typeof b==='number'?b:0),0))`);
  const tokens = today >= 1e9 ? (today / 1e9).toFixed(1) + 'B' : (today / 1e6).toFixed(1) + 'M';
  const clock = new Date().toLocaleString(L.time, { weekday: 'short', hour: '2-digit', minute: '2-digit', hour12: false });
  const page = join(dir, 'tray.html');
  writeFileSync(page, `<!doctype html><html><head><meta charset="utf-8"><style>
    body{margin:0;width:${W}px;height:${H}px;overflow:hidden;font:13px -apple-system,BlinkMacSystemFont,"Helvetica Neue",sans-serif;background:url("file://${bg}") 0 0/${W}px ${H}px}
    .dim{position:absolute;inset:0;background:rgba(30,28,24,.28)}
    .bar{position:absolute;left:0;right:0;top:0;height:26px;background:rgba(246,244,240,.92);backdrop-filter:blur(12px);display:flex;align-items:center;justify-content:flex-end;gap:22px;padding:0 16px;color:#1d1d1f;box-shadow:0 1px 0 rgba(0,0,0,.08)}
    .item{display:flex;align-items:center;gap:6px;padding:2px 8px;border-radius:5px}
    .item.on{background:rgba(0,0,0,.12)}
    .dot{width:9px;height:9px;border-radius:50%;background:#1d1d1f}
    iframe{position:absolute;top:32px;left:${W - 16 - 175 - 230}px;width:${TRAY_WIDTH}px;height:${panel}px;border:0;border-radius:10px;box-shadow:0 12px 40px rgba(0,0,0,.28),0 0 0 .5px rgba(0,0,0,.18);background:transparent}
  </style></head><body><div class="dim"></div>
  <div class="bar"><span class="item on"><span class="dot"></span>${tokens}</span><span>${clock}</span></div>
  <iframe src="${base}/#/popover"></iframe></body></html>`);
  await c.send('Page.navigate', { url: 'file://' + page });
  await sleep(2500);
  await frame(4.0);

  // The concat demuxer takes each frame's duration; the last file is repeated so its duration counts.
  const list = join(dir, 'list.txt');
  writeFileSync(list, frames.map(([f, s]) => `file '${f}'\nduration ${s}`).join('\n') + `\nfile '${frames.at(-1)[0]}'\n`);
  execFileSync('ffmpeg', ['-loglevel', 'error', '-y', '-f', 'concat', '-safe', '0', '-i', list, '-vf', GIF_FILTER, '-fps_mode', 'vfr', '-loop', '0', gif], { stdio: 'inherit' });
  console.log(gif, frames.length, 'frames,', frames.reduce((a, [, s]) => a + s, 0).toFixed(1), 's');
}

/** The English screenshots at 2x pixels. */
async function shots() {
  await prefs('en');
  await viewport(...SHOT, 2);
  await c.navigate(base + '/#/findings');
  await c.waitFor(`!!document.querySelector('article[data-finding]')`, 8000);
  await settle();
  await c.shot(join(IMAGES, 'findings.png'));
  await c.navigate(base + '/#/?section=speed');
  await settle();
  await c.shot(join(IMAGES, 'speed.png'));
  // The tray panel with all of its content, down to the reset reminder's credit, which
  // the app shows by scrolling past 440 px. Without the desktop shell there is no Quit.
  await viewport(TRAY_WIDTH, 900, 2);
  await c.navigate(base + '/#/popover');
  await settle();
  await c.ev(`document.head.insertAdjacentHTML('beforeend', '<style>.pop{max-height:none}</style>')`);
  await viewport(TRAY_WIDTH, await trayHeight(), 2);
  await sleep(500);
  await c.shot(join(IMAGES, 'tray.png'));
  console.log(IMAGES, 'findings.png speed.png tray.png');
}

try {
  for (const lang of LANGS) if (want('demo-' + lang)) await tour(lang, join(IMAGES, lang === 'en' ? 'demo.gif' : `demo-${lang.toLowerCase()}.gif`));
  if (want('shots')) await shots();
  if (c.errors.length) console.log('page errors', c.errors.slice(0, 5));
} finally {
  await c.stop();
  preview.stop();
}
