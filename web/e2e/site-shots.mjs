// Screenshots for the website (site/), taken from the e2e build with the
// built-in sample data: light theme, every interface language, 2x pixels.
//
//   pnpm build:e2e
//   node e2e/site-shots.mjs [png-dir] [webp-dir] [langs]
//
// langs is a comma-separated list such as "ja,ko"; all five by default.
// Each image is a crop of the blocks a feature row talks about, without the
// sidebar or the page header, so that the site shows it at close to actual
// size. PNGs go to png-dir (default e2e/out/site). With webp-dir (normally
// ../site/assets/shots), each PNG is also converted with cwebp into
// webp-dir/<lang>/<name>.webp, the folder named in lower case (zh-hant). The script prints each image's size in pixels,
// which the width and height attributes in the pages must match. The sample
// data is anchored to the current time, so clock times follow the moment the
// script runs.
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { sleep, startChrome, startPreview } from './cdp.mjs';

const HERE = dirname(fileURLToPath(import.meta.url));
const OUT = resolve(process.argv[2] || join(HERE, 'out/site'));
const WEBP = process.argv[3] ? resolve(process.argv[3]) : null;
const LANGS = process.argv[4] ? process.argv[4].split(',') : ['en', 'zh', 'zh-Hant', 'ja', 'ko'];
// Text in a language: the sample mixes English with the interface's language.
const IN_LANG = {
  en: `!/[\\u3040-\\u30ff\\u4e00-\\u9fff\\uac00-\\ud7af]/.test(s)`,
  zh: `/[\\u4e00-\\u9fff]/.test(s)`,
  'zh-Hant': `/[\\u4e00-\\u9fff]/.test(s)`,
  ja: `/[\\u3040-\\u30ff]/.test(s)`,
  ko: `/[\\uac00-\\ud7af]/.test(s)`,
};
const SCALE = 2;
// A 1000 px window leaves a 760 px main column; the site's 715 px image column shows
// a crop of it at about 0.9. A block whose table needs more room gets a wider window.
const WINDOW = [1000, 900];
// The app's own background around a cropped block, in CSS pixels.
const PAD = 14;
const TRAY_WIDTH = 340;
// The limits history sits beside the tray crop in the site's image column (715 px):
// 326 px plus the padding fills what the 340 px tray crop and the gap leave.
const HISTORY_WIDTH = 326;
// Rows of the usage table under the tokens chart.
const SPEND_ROWS = 5;
// Lossy WebP that keeps small text sharp: sharp RGB to YUV conversion, little filtering.
const CWEBP = ['-q', '86', '-m', '6', '-sharp_yuv', '-af', '-mt'];
const MAX_BYTES = 180 * 1024;

const settled = {
  stats: `!document.querySelector('.tile-value.sk') && !!document.querySelector('[data-block="spend"] .chart svg') && !!document.querySelector('[data-testid="usage-table"] tbody tr') && !!document.querySelector('[data-block="limits"] .chart svg')`,
  speed: `!document.querySelector('.tile-value.sk') && !!document.querySelector('[data-block="turns"] .chart svg') && !!document.querySelector('[data-testid="speed-table"] tbody tr')`,
  quality: `!document.querySelector('.tile-value.sk') && !!document.querySelector('[data-block="interrupts"] .chart svg') && !!document.querySelector('[data-testid="error-groups"] li')`,
};
const idle = `!!document.querySelector('main h1') && !document.querySelector('[aria-busy="true"]') && !document.querySelector('.sk') && !document.querySelector('.stale')`;
// A block's visible children, from its title row to its last table, without its top rule.
const kids = sel => `[...document.querySelectorAll('${sel} > *')].filter(e => e.getClientRects().length && !['absolute', 'fixed'].includes(getComputedStyle(e).position))`;

mkdirSync(OUT, { recursive: true });
let preview, c;
const written = [];
try {
  preview = await startPreview();
  c = await startChrome();
  const base = preview.url;
  const { ev, waitFor, navigate, viewport, colorScheme } = c;
  await fetch(`${base}/__mock/control?reset=1`);
  await colorScheme('light');

  const go = hash => navigate(base + '/' + hash);
  const until = async (expr, what, timeout = 10000) => {
    if (!(await waitFor(expr, timeout))) throw new Error(`${what} did not settle`);
  };
  // Extra rules for one crop; empty to remove them. Hash navigation keeps the document.
  const style = css => ev(`(() => { let s = document.getElementById('site-shot-style'); if (!s) { s = document.createElement('style'); s.id = 'site-shot-style'; document.head.append(s); } s.textContent = ${JSON.stringify(css)}; })()`);
  // A table wider than the main column scrolls in the app: widen the window until the block's tables fit.
  const fit = async sel => {
    let width = WINDOW[0];
    for (let i = 0; i < 4; i++) {
      const over = await ev(`Math.max(0, ...[...document.querySelectorAll('${sel} .table-wrap')].map(e => e.scrollWidth - e.clientWidth))`);
      if (over <= 0) break;
      width += Math.ceil(over);
      await viewport(width, WINDOW[1], { scale: SCALE });
      await sleep(500);
    }
    return width;
  };
  // A viewport as tall as the page, so every block is on screen and page and viewport coordinates agree.
  const tall = async width => {
    await viewport(width, await ev('document.documentElement.scrollHeight'), { scale: SCALE });
    await sleep(600);
  };
  // Crop to the box around the elements an expression returns, with PAD around it, in whole CSS pixels.
  // bottom: the space under the last element; just the row's rule where the crop cuts a table between two rows.
  const crop = async (lang, name, elements, { bottom = PAD } = {}) => {
    const clip = await ev(`(() => { const b = (${elements}).map(e => e.getBoundingClientRect()); if (!b.length) return null; const l = Math.floor(Math.min(...b.map(r => r.left))) - ${PAD}, t = Math.floor(Math.min(...b.map(r => r.top))) - ${PAD}, r = Math.ceil(Math.max(...b.map(r => r.right))) + ${PAD}, d = Math.round(Math.max(...b.map(r => r.bottom))) + ${bottom}; return { x: l + scrollX, y: t + scrollY, width: r - l, height: d - t }; })()`);
    if (!clip) throw new Error(`${name} (${lang}): nothing to crop`);
    await save(lang, name, { clip });
  };
  const save = async (lang, name, opts) => {
    const file = join(OUT, `${name}-${lang}.png`);
    await sleep(300);
    await c.shot(file, opts);
    const png = readFileSync(file);
    written.push({ lang, name, file, width: png.readUInt32BE(16), height: png.readUInt32BE(20) });
  };

  // A Claude Code turn with model requests and tool calls on its trace, so the timeline shows both.
  // The sample data mixes English with the interface's language: the session title and the
  // selected request's text are picked in the page's language.
  const findTurn = lang => `(async()=>{const j=u=>fetch(u).then(r=>r.json());const fits=s=>${IN_LANG[lang]};const p=await j('/api/v1/sessions?agent=claude-code&limit=60&from='+(Date.now()-30*864e5)+'&to='+Date.now());let best=null;for(const x of p.items){if(!x.title||!fits(x.title))continue;const d=await j('/api/v1/sessions/'+encodeURIComponent(x.id));for(const t of d.turns.slice(0,8)){const sp=await j('/api/v1/spans?turn='+encodeURIComponent(t.id));const llm=sp.filter(s=>s.type==='llm'),tool=sp.filter(s=>s.type==='tool').length;const n=Math.min(llm.length,tool);if(llm.length<3||tool<3||sp.length>12||sp.some(s=>s.ok===false)||(best&&n<=best.n))continue;for(const s of llm.filter(s=>s.ttft_ms!=null).concat(llm.filter(s=>s.ttft_ms==null))){const txt=await j('/api/v1/content/span?id='+encodeURIComponent(s.id));if(fits(JSON.stringify(txt))){best={session:x.id,turn:t.id,span:s.id,n};break}}}if(best&&best.n>=4)break}return best})()`;

  for (const lang of LANGS) {
    // Language and theme live on the server, with local storage bridging the first paint.
    await fetch(base + '/api/v1/settings', { method: 'PUT', body: JSON.stringify({ theme: 'light', language: lang }) });
    await viewport(...WINDOW, { scale: SCALE });
    await go('');
    await ev(`localStorage.setItem('tokendot.prefs', JSON.stringify({ theme: 'light', lang: '${lang}' }))`);

    // Usage and cost: the tokens chart with its legend, and the table under it down to its
    // fifth row, which keeps the image about as tall as the others.
    await viewport(...WINDOW, { scale: SCALE });
    await go('');
    await until(`${settled.stats} && ${idle}`, `stats (${lang})`);
    await tall(await fit('[data-block="spend"]'));
    await crop(lang, 'stats', `${kids('[data-block="spend"]')}.slice(0, -1).concat([...document.querySelectorAll('[data-block="spend"] thead, [data-block="spend"] tbody tr:nth-child(-n+${SPEND_ROWS})')])`, { bottom: 1 });

    // The limits history from the same page, narrowed to sit beside the tray crop.
    await viewport(...WINDOW, { scale: SCALE });
    await style(`[data-block="limits"] { width: ${HISTORY_WIDTH}px; }`);
    await sleep(600);
    await tall(WINDOW[0]);
    // The chart draws at least 480 px wide and scales down to fit, leaving space above and below
    // its drawing: crop to what it draws.
    await crop(lang, 'limits-history', `[...document.querySelectorAll('[data-block="limits"] :is(.block-head, .quota-summary), [data-block="limits"] .chart svg > *')]`);
    await style('');

    // What 1% of weekly quota buys, from the same page: the table by model and the chart by quota cycle.
    await viewport(...WINDOW, { scale: SCALE });
    await until(`!!document.querySelector('[data-testid="yield-table"] tbody tr') && !!document.querySelector('[data-block="limit-yield"] .chart svg') && ${idle}`, `limit yield (${lang})`);
    await tall(await fit('[data-block="limit-yield"]'));
    await crop(lang, 'limit-yield', kids('[data-block="limit-yield"]'));

    // Speed: the turn time chart and the table by model.
    await viewport(...WINDOW, { scale: SCALE });
    await go('#/?section=speed');
    await until(`${settled.speed} && ${idle}`, `speed (${lang})`);
    await tall(await fit('[data-block="turns"]'));
    await crop(lang, 'speed', kids('[data-block="turns"]'));

    // Quality: interrupted turns beside the errors block. The app puts these two half-width
    // blocks side by side from a 1240 px window; here the same two columns at 1000 px.
    await viewport(...WINDOW, { scale: SCALE });
    await go('#/?section=quality');
    await until(`${settled.quality} && ${idle}`, `quality (${lang})`);
    await style(`.stat-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } .stat-grid > .stat-block:first-child:not(.wide) + .stat-block:not(.wide) { padding-top: 0; border-top: 0; }`);
    await sleep(600);
    await tall(WINDOW[0]);
    await crop(lang, 'quality', `${kids('[data-block="interrupts"]')}.concat(${kids('[data-block="errors"]')})`);
    await style('');

    // Findings: the first two, without the list's heading above them or the rule under them.
    await viewport(...WINDOW, { scale: SCALE });
    await go('#/findings');
    await until(`${idle} && document.querySelectorAll('.finding').length >= 2`, `findings (${lang})`, 8000);
    await tall(WINDOW[0]);
    await crop(lang, 'findings', `[...document.querySelectorAll('.finding')].slice(0, 2).flatMap(f => [...f.children])`);

    // Insights: a report in the page's language, from its three highlights down to the first area
    // with its dots. The sample's own reports are written in Chinese, so a run is simulated here,
    // which makes the new report the latest one.
    const reportCount = async () => (await (await fetch(base + '/api/v1/reports')).json()).length;
    const before = await reportCount();
    const run = await fetch(base + '/api/v1/reports', { method: 'POST', body: JSON.stringify({ language: lang }) });
    if (!run.ok) throw new Error(`insights run (${lang}): ${run.status}`);
    for (let i = 0; i < 120 && (await reportCount()) <= before; i++) await sleep(250);
    await viewport(...WINDOW, { scale: SCALE });
    await go('#/report');
    await until(`${idle} && !!document.querySelector('main h2') && !!document.querySelector('.dim:not(.dim-head) .dim-body')`, `insights (${lang})`, 8000);
    await tall(WINDOW[0]);
    await crop(lang, 'insights', `[document.querySelector('main h2'), document.querySelector('.dim:not(.dim-head)')]`);

    // A session: a turn's spans on one timeline, and the selected request beside them.
    await viewport(...WINDOW, { scale: SCALE });
    const turn = await ev(findTurn(lang));
    if (!turn) throw new Error('no Claude Code turn with model requests and tool calls in the sample data');
    await go(`#/sessions?session=${encodeURIComponent(turn.session)}&turn=${encodeURIComponent(turn.turn)}&span=${encodeURIComponent(turn.span)}`);
    await until(`!!document.querySelector('[data-testid="span-detail"] .span-io') && document.querySelectorAll('.trace-row').length > 0 && !document.querySelector('.sk')`, `session (${lang})`, 8000);
    await tall(WINDOW[0]);
    await crop(lang, 'session', `[document.querySelector('.trace-panes')]`);

    // The tray panel at its real width, cut to the limits section.
    await viewport(TRAY_WIDTH, 760, { scale: SCALE });
    await go('#/popover');
    await until(`!!document.querySelector('[data-testid="limits"] .limit') && !!document.querySelector('[data-testid="codex-reset"]')`, `limits (${lang})`, 8000);
    // The panel has the tray window's fixed height and scrolls inside; the limits are at its end.
    await ev(`document.querySelector('.pop-scroll').scrollTop = 1e6`);
    // Let the scroll thumb fade out.
    await sleep(1800);
    const box = await ev(`(()=>{const p=document.querySelector('.pop').getBoundingClientRect();const r=document.querySelector('[data-testid="limits"]').getBoundingClientRect();return {x:p.left,y:r.top,width:p.width,height:r.height}})()`);
    await save(lang, 'limits', { clip: box });
  }
  if (c.errors.length) throw new Error('script errors on the page: ' + c.errors.join(' ; '));
} finally {
  await c?.stop();
  preview?.stop();
}

for (const w of written) console.log(`png   ${w.file}  ${w.width}x${w.height}`);
if (WEBP) {
  let tooBig = 0;
  for (const w of written) {
    const dir = join(WEBP, w.lang.toLowerCase());
    mkdirSync(dir, { recursive: true });
    const out = join(dir, `${w.name}.webp`);
    execFileSync('cwebp', [...CWEBP, w.file, '-o', out], { stdio: 'ignore' });
    const size = statSync(out).size;
    if (size > MAX_BYTES) tooBig++;
    console.log(`webp  ${out}  ${w.width}x${w.height}  ${Math.round(size / 1024)} KB${size > MAX_BYTES ? '  over 180 KB' : ''}`);
  }
  if (tooBig) process.exitCode = 1;
}
