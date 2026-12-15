// The website's 1200x630 share images (site/assets/og-<lang>.png, one per language): the
// slogan and the supported agents beside the hero's tray panel. The slogan and the panel come
// from each page's own markup (its <h1> and tray panel), with the site's stylesheet.
//
//   node e2e/site-og.mjs [lang...]    every language by default, e.g. ja ko zh-hant
//
// Run it after changing the slogan or the hero's tray panel.
import { mkdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { sleep, startChrome } from './cdp.mjs';

const HERE = dirname(fileURLToPath(import.meta.url));
const SITE = resolve(HERE, '../../site');
const OUT = join(HERE, 'out/site-og');
const W = 1200, H = 630;
const MAX_BYTES = 300 * 1024;
const pages = {
  en: { file: 'index.html', lang: 'en' },
  zh: { file: 'zh/index.html', lang: 'zh-Hans' },
  'zh-hant': { file: 'zh-hant/index.html', lang: 'zh-Hant' },
  ja: { file: 'ja/index.html', lang: 'ja' },
  ko: { file: 'ko/index.html', lang: 'ko' },
};

// The agents TokenDot reads, in the hero's order. The names are the same in every language.
const AGENTS = ['Claude Code', 'Codex', 'Antigravity', 'Kimi Code', 'OpenCode', 'DeepSeek Harness'];

// The text column is as tall as the tray panel: the brand level with the menu bar, the agents
// level with the panel's bottom edge, the slogan between them.
const css = `
body { margin: 0; }
.og { box-sizing: border-box; width: ${W}px; height: ${H}px; display: grid; grid-template-columns: minmax(0, 1fr) 340px; column-gap: 56px; align-content: center; padding: 0 88px 0 96px; background: var(--surface); }
.og-text { display: flex; flex-direction: column; justify-content: space-between; min-width: 0; }
.og-brand { display: flex; align-items: center; gap: 14px; font-size: 30px; font-weight: 600; }
.og-brand .brand-dot { width: 36px; height: 36px; }
.og h1 { font-size: 84px; }
.og h1:is(:lang(zh), :lang(ja), :lang(ko)) { font-size: 76px; }
.og-agents { display: grid; grid-template-columns: repeat(3, max-content); gap: 10px 36px; margin: 0; padding: 0; list-style: none; font-size: 26px; font-weight: 500; line-height: 1.2; color: var(--ink-2); }
.og .hero-visual { justify-self: auto; }
`;

mkdirSync(OUT, { recursive: true });
const c = await startChrome();
try {
  const only = process.argv.slice(2);
  for (const [key, p] of Object.entries(pages).filter(([k]) => !only.length || only.includes(k))) {
    const html = readFileSync(join(SITE, p.file), 'utf8');
    const slogan = /<h1>(.*?)<\/h1>/s.exec(html)?.[1];
    if (!slogan) throw new Error(`${key}: no <h1> in ${p.file}`);
    const tray = html.slice(html.indexOf('<div class="tray"'), html.indexOf('<p class="tray-caption">')).trim();
    const doc = `<!DOCTYPE html><html lang="${p.lang}"><head><meta charset="utf-8">
<link rel="stylesheet" href="${pathToFileURL(join(SITE, 'styles.css')).href}"><style>${css}</style></head>
<body><div class="og"><div class="og-text"><div class="og-brand"><span class="brand-dot"></span>TokenDot</div><h1>${slogan}</h1>
<ul class="og-agents" lang="en">${AGENTS.map((a) => `<li>${a}</li>`).join('')}</ul></div>
<div class="hero-visual">${tray}</div></div></body></html>`;
    const src = join(OUT, `og-${key}.html`);
    writeFileSync(src, doc);
    await c.viewport(W, H, { scale: 1 });
    await c.navigate(pathToFileURL(src).href, `document.readyState === 'complete'`);
    await sleep(500);
    // The panel must fit inside the image with some room to spare.
    const [top, bottom] = await c.ev(`(()=>{const r=document.querySelector('.tray').getBoundingClientRect();return [r.top, r.bottom]})()`);
    if (top < 24 || bottom > H - 24) throw new Error(`${key}: the tray panel spans ${top}-${bottom} px of ${H}`);
    const out = join(SITE, `assets/og-${key}.png`);
    await c.shot(out, { clip: { x: 0, y: 0, width: W, height: H } });
    const size = statSync(out).size;
    console.log(out, Math.round(size / 1024), 'KB', size > MAX_BYTES ? 'over 300 KB' : '');
  }
} finally {
  await c.stop();
}
