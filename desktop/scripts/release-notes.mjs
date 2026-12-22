import { readFileSync } from 'node:fs';

// A release can still be published without highlights. Keep valid languages
// when a translation is missing, so clients can fall back to English.
export function readHighlights(version, warn = console.warn, dir = new URL('../release-notes/', import.meta.url)) {
  if (!/^\d+\.\d+\.\d+(?:-[a-zA-Z0-9.-]+)?$/.test(version)) throw new Error('Invalid release version');
  const path = new URL(`${version}.json`, dir);
  let content;
  try {
    content = JSON.parse(readFileSync(path, 'utf8'));
  } catch (err) {
    warn(`No highlights for ${version}: ${err.message}`);
    return undefined;
  }
  const result = {};
  for (const lang of ['en', 'zh', 'zh-Hant', 'ja', 'ko']) {
    const lines = content?.[lang];
    if (!Array.isArray(lines) || lines.length < 1 || lines.length > 5 ||
        lines.some(s => typeof s !== 'string' || !s.trim() || [...s].length > 160 || /[\r\n]/.test(s))) {
      warn(`Omitting missing or invalid ${lang} highlights for ${version}`);
      continue;
    }
    result[lang] = lines.map(s => s.trim());
  }
  if (Buffer.byteLength(JSON.stringify(result, null, 2)) > 16 * 1024) {
    warn(`Omitting highlights over 16 KiB for ${version}`);
    return undefined;
  }
  return Object.keys(result).length ? result : undefined;
}

export function draftBullets(highlights, lang) {
  const lines = highlights?.[lang] ?? [lang === 'zh' ? '（发布前填写。）' : '(Fill this in before publishing.)'];
  return lines.map(s => '- ' + s).join('\n');
}
