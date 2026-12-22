import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { pathToFileURL } from 'node:url';
import { draftBullets, readHighlights } from './release-notes.mjs';

test('only valid translations go into the manifest and draft', t => {
  const dir = mkdtempSync(join(tmpdir(), 'tokendot-notes-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const warnings = [];
  const read = () => readHighlights('1.2.3', msg => warnings.push(msg), pathToFileURL(dir + '/'));
  const save = s => writeFileSync(join(dir, '1.2.3.json'), s);
  assert.equal(read(), undefined);
  save('{');
  assert.equal(read(), undefined);
  save(JSON.stringify({ en: [' First ', 'Second'], zh: ['更新'], 'zh-Hant': [], ja: ['a\nb'], ko: ['a'.repeat(161)], unknown: ['x'] }));
  const result = read();
  assert.deepEqual(result, { en: ['First', 'Second'], zh: ['更新'] });
  assert.equal(warnings.length, 5);
  assert.equal(draftBullets(result, 'en'), '- First\n- Second');
  assert.equal(draftBullets(result, 'zh'), '- 更新');
  assert.match(draftBullets(undefined, 'zh'), /发布前/);
  save(JSON.stringify({ en: Array(6).fill('line'), zh: [' '] }));
  assert.equal(read(), undefined);
});
