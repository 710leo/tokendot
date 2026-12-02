import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import en from './en.json';
import zh from './zh.json';
import { MISS_CAUSES, TIME_PARTS } from '../lib/api-types';
import { AGENTS, GROUPS, ORIGINS, SECTIONS } from '../lib/hash';

const placeholders = (s: string) => [...s.matchAll(/\{(\w+)\}/g)].map(m => m[1]).sort();

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap(f => {
    const p = join(dir, f);
    if (statSync(p).isDirectory()) return sources(p);
    return /\.tsx?$/.test(f) && !f.endsWith('.test.ts') ? [p] : [];
  });
}

describe('locale files', () => {
  it('have identical key sets', () => {
    expect(Object.keys(en).sort()).toEqual(Object.keys(zh).sort());
  });

  it('use the same placeholders for each key', () => {
    const z = zh as Record<string, string>;
    for (const [k, v] of Object.entries(en as Record<string, string>)) {
      // A singular form may spell the number out ("once"), so it can drop placeholders, never add them.
      if (k.endsWith('_one')) expect([k, placeholders(v).filter(x => !placeholders(z[k]!).includes(x))]).toEqual([k, []]);
      else expect([k, placeholders(z[k]!)]).toEqual([k, placeholders(v)]);
    }
  });

  it('cover every literal key used in the code', () => {
    const keys = new Set(Object.keys(zh).map(k => k.replace(/_(one|other)$/, '')));
    const src = join(__dirname, '..');
    const missing: string[] = [];
    for (const f of sources(src)) {
      for (const m of readFileSync(f, 'utf8').matchAll(/\bt\(\s*'([a-zA-Z0-9_.-]+)'/g)) {
        const k = m[1]!;
        if (!k.endsWith('.') && !keys.has(k)) missing.push(`${k} (${f.slice(src.length + 1)})`);
      }
    }
    expect(missing).toEqual([]);
  });

  it('cover the keys built from enumerations', () => {
    const z = zh as Record<string, string>;
    const need = [
      ...AGENTS.map(a => 'agent.' + a),
      ...ORIGINS.map(o => 'origin.' + o),
      ...GROUPS.flatMap(g => ['group.' + g, 'groupBy.' + g]),
      ...['cost', 'tokens', 'errors', 'latency'].flatMap(m => ['measure.' + m, 'axis.' + m, 'empty.measure.' + m]),
      ...['input', 'output', 'cache_read', 'cache_write'].flatMap(x => ['ttype.' + x, 'tokenType.' + x]),
      ...SECTIONS.flatMap(s => ['section.' + s, `heads.${s}.main`]),
      ...MISS_CAUSES.map(c => 'cause.' + c),
      ...TIME_PARTS.map(p => 'part.' + p),
      ...['agent', 'edit', 'exec', 'mcp', 'other', 'read', 'search', 'web'].map(k => 'toolKind.' + k),
      ...['output', 'context', 'cache'].map(x => 'stats.composition.look.' + x),
      ...['cost', 'tokens'].map(u => 'stats.spend.note.' + u),
      ...['daily', 'weekly', 'cumulative'].map(m => 'stats.activity.' + m),
      ...['compaction', 'interrupt', 'mode_change'].map(x => 'event.' + x),
      'event.trigger.auto', 'event.trigger.manual', 'nav.usage', 'nav.sessions', 'nav.status', 'nav.findings', 'nav.report', 'nav.settings',
      ...['prompting', 'context', 'tooling', 'iteration', 'workflow', 'quality', 'knowledge', 'autonomy'].map(x => 'dimension.' + x),
      ...['ok', 'one_habit', 'weak', 'costly'].map(x => 'verdict.' + x),
      ...['done', 'partial', 'not', 'na'].map(x => 'mark.' + x),
      ...[1, 2, 3, 4, 5].map(x => 'autonomy.level.' + x),
      ...['first_try', 'minor_fixes', 'rework', 'abandoned_or_unclear'].map(x => 'outcome.' + x),
      ...['sampling', 'reviewing', 'writing'].map(x => 'report.step.' + x),
      ...['today', 'yesterday', 'thisWeek', 'lastWeek', 'thisMonth', 'lastMonth'].map(x => 'usage.shortcut.' + x),
      ...['zh', 'en'].map(x => 'lang.' + x),
    ];
    expect(need.filter(k => !(k in z))).toEqual([]);
  });
});
