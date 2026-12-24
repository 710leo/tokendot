import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { EVAL_CHECKS, EVAL_EXCLUDED, EVAL_FAILS, EVAL_RUN_STATES, EVAL_SIZES, EVAL_TIERS, EVAL_VERDICTS, EVAL_WHYS, MISS_CAUSES, TIME_PARTS } from '../lib/api-types';
import { ROW_FILTERS } from '../lib/evals';
import { LANGS } from '../lib/format';
import { AGENTS, EVAL_TABS, GROUPS, ORIGINS, SECTIONS, YIELD_MEASURES } from '../lib/hash';
import { DICTS } from '../lib/i18n';

const en = DICTS.en;
const zh = DICTS.zh;
const others = LANGS.filter(l => l !== 'en').map(l => [l, DICTS[l]] as const);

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
    for (const [lang, d] of others) expect([lang, Object.keys(d).sort()]).toEqual([lang, Object.keys(en).sort()]);
  });

  it('use the same placeholders for each key', () => {
    for (const [lang, d] of others) {
      for (const [k, v] of Object.entries(en)) {
        // A singular form may spell the number out ("once"), so it can drop placeholders, never add them.
        if (k.endsWith('_one')) expect([lang, k, placeholders(v).filter(x => !placeholders(d[k]!).includes(x))]).toEqual([lang, k, []]);
        else expect([lang, k, placeholders(d[k]!)]).toEqual([lang, k, placeholders(v)]);
      }
    }
  });

  it('name each language in that language, the same in every file', () => {
    for (const [lang, d] of others) for (const l of LANGS) expect([lang, d['lang.' + l]]).toEqual([lang, en['lang.' + l]]);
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
      ...YIELD_MEASURES.map(m => 'stats.yield.' + m),
      ...['compaction', 'interrupt', 'mode_change'].map(x => 'event.' + x),
      'event.trigger.auto', 'event.trigger.manual', 'nav.usage', 'nav.sessions', 'nav.status', 'nav.findings', 'nav.report', 'nav.settings',
      ...['prompting', 'context', 'tooling', 'iteration', 'workflow', 'quality', 'knowledge', 'autonomy'].map(x => 'dimension.' + x),
      ...['ok', 'one_habit', 'weak', 'costly'].map(x => 'verdict.' + x),
      ...['done', 'partial', 'not', 'na'].map(x => 'mark.' + x),
      ...[1, 2, 3, 4, 5].map(x => 'autonomy.level.' + x),
      ...['first_try', 'minor_fixes', 'rework', 'abandoned_or_unclear'].map(x => 'outcome.' + x),
      ...['sampling', 'reviewing', 'writing'].map(x => 'report.step.' + x),
      ...['today', 'yesterday', 'thisWeek', 'lastWeek', 'thisMonth', 'lastMonth'].map(x => 'usage.shortcut.' + x),
      ...LANGS.flatMap(x => ['lang.' + x, 'report.language.' + x]),
      'nav.evals',
      ...EVAL_TABS.map(x => 'evals.tab.' + x),
      ...EVAL_TIERS.map(x => 'evals.tier.' + x),
      ...EVAL_WHYS.map(x => 'evals.why.' + x),
      ...EVAL_SIZES.map(x => 'evals.size.' + (x || 'unknown')),
      ...EVAL_EXCLUDED.map(x => 'evals.excluded.' + x),
      ...EVAL_CHECKS.flatMap(x => [`evals.check.${x}.ok`, `evals.check.${x}.bad`]),
      ...EVAL_RUN_STATES.map(x => 'evals.state.' + x),
      ...EVAL_FAILS.map(x => 'evals.fail.' + x),
      ...EVAL_VERDICTS.map(x => 'evals.verdict.' + x),
      ...ROW_FILTERS.map(x => 'evals.filter.' + x),
      ...['busy', 'not_enabled', 'validation_failed', 'foreign_file'].map(x => 'evals.refused.' + x),
      ...['pending', 'approved', 'rejected'].map(x => 'evals.review.state.' + x),
      ...['budget', 'rate_limit'].map(x => 'evals.stop.' + x),
      ...['pending', 'running'].map(x => 'evals.cell.' + x),
      ...['pass', 'fail', 'none'].map(x => 'evals.tests.' + x),
      ...['candidate', 'baseline', 'tie', 'none'].map(x => 'evals.winner.' + x),
      ...['tests', 'human', 'judge'].map(x => 'evals.by.' + x),
      ...['too_easy', 'suspect', 'too_easyHelp', 'suspectHelp'].map(x => 'evals.flag.' + x),
      ...['a', 'b', 'tie', 'none'].map(x => 'evals.choice.' + x),
      ...['new', 'gone'].map(x => 'evals.diff.' + x),
    ];
    expect(need.filter(k => !(k in z))).toEqual([]);
  });
});
