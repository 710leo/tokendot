// Vite plugin that serves /api/v1/* from the deterministic mock store, for
// `pnpm dev` and for the e2e preview server. It never ships in a bundle.
//
// Modes, picked by a `mock` query parameter on the page URL (read from the
// Referer) or on the API request itself:
//   ?mock=backfill      first run: backfill in progress, nothing stored yet
//   ?mock=empty         idle, nothing stored
//   ?mock=unauthorized  every request answers 401
//   ?mock=recent        data starts 5 days ago, as after the agent deleted older files
//   ?mock=no-claude-limits  Claude Code sessions exist, but no status line snapshot or limit rows
//   ?insight=off|none|two|fail|nocli   model analysis: off; on with no report; on with two
//                       reports (default); runs fail midway; no command line found
//   ?evals=none         evals on a first visit: no command line installed, nothing allowed, no sets
//   ?gemini_reset_state=quiet|rolling_out|applied|confirmed_recent|expired_unconfirmed|unavailable
//                       Gemini global reset, announced by default once quota has loaded; applied is a
//                       rollout that the refreshed weekly quota shows has reached the account
//   ?update_notes=missing|unavailable|changed   with update_state=available
//   ?update_state=available|unknown   the update check; up to date by default, so no notice shows
//   ?kimi_url=custom|http   Kimi Code's base_url points at another HTTPS host, or at plain HTTP
// Test control, GET /__mock/control:
//   ?fail=/usage/series&count=1   the next `count` matching requests fail with 500;
//                                 "PUT /settings" limits it to one method
//   ?delay=/usage/series&ms=1500&count=1   hold the next matching responses
//   ?emit=changed                 push a `changed` event to every /events client
//   ?reset=1                      clear pending failures and delays, restore the sample findings decisions
import { appendFileSync } from 'node:fs';
import type { IncomingMessage, Server, ServerResponse } from 'node:http';
import type { Connect, Plugin } from 'vite';
import { BUCKETS, MockStore, MEASURES, GROUP_FNS, GROUP_MEASURES, PROJECTS, status, emptyTotals, type Query } from './data';
import { cacheStats, contextStats, errorStats, habitStats, headSummary, limitStats, limitYield, modelStats, toolRows, turnStats, uploadStats } from './stats';
import { addDays, startOfDay, validZone } from './tz';
import { evalsReply, resetEvals } from './evals';
import { findingsResult, resetFindings, setFindingState } from './findings';
import { cancelRun, confirmConsent, deleteInsightData, insightPreview, insightStatus, reportById, reportList, resetInsight, startRun, type InsightMode } from './insight';
import { getSettings, priceList, putPrice, putSettings, overrides, refreshPrices, resetSettings, settings } from './settings';
import { sampleReplacer, translateSample } from './english';
import type { CodexResetForecast, EvalRun, GeminiResetEvent, GeminiResetStatus, InsightRun, KimiQuotaSource, RateLimitRow, UpdateNotes, UpdateStatus } from '../src/lib/api-types';
import { isLang, LANGS } from '../src/lib/format';

type Mode = 'normal' | 'backfill' | 'empty' | 'unauthorized' | 'recent' | 'no-claude-limits';

const store = new MockStore();
const failures = new Map<string, number>();
const delays = new Map<string, { ms: number; count: number }>();
const clients = new Set<{ res: ServerResponse; mode: Mode }>();
let agyLimits: RateLimitRow[] = [];
let kimiLimits: RateLimitRow[] = [];
// The address other than api.kimi.com that the user agreed to send the token to.
let kimiConfirmed = '';

/** GET /limits/kimi-code/source; `?kimi_url=` moves the address off Kimi's own HTTPS host. */
function kimiSource(req: IncomingMessage, url: URL): KimiQuotaSource {
  const home = '/home/dev/.kimi-code';
  const mode = resetState(req, url, 'kimi_url');
  const u = mode === 'http' ? 'http://127.0.0.1:8080/coding/v1/usages' : mode === 'custom' ? 'https://kimi-proxy.example.com/coding/v1/usages' : 'https://api.kimi.com/coding/v1/usages';
  const https = u.startsWith('https://');
  const dflt = new URL(u).host === 'api.kimi.com' && https;
  return { credentials: home + '/credentials/kimi-code.json', config: home + '/config.toml', url: u, snapshot: home + '/statusline-quota.json', https, default: dflt, confirmed: kimiConfirmed === u };
}
const startedAt = Date.now();
const BACKFILL_TOTAL = 412;

function backfillDone(): number {
  return Math.min(BACKFILL_TOTAL - 1, 37 + Math.floor((Date.now() - startedAt) / 1000) * 3);
}

function modeOf(req: IncomingMessage, url: URL): Mode {
  let m = url.searchParams.get('mock');
  if (!m && req.headers.referer) {
    try {
      m = new URL(req.headers.referer).searchParams.get('mock');
    } catch {
      m = null;
    }
  }
  return m === 'backfill' || m === 'empty' || m === 'unauthorized' || m === 'recent' || m === 'no-claude-limits' ? m : 'normal';
}

function insightModeOf(req: IncomingMessage, url: URL): InsightMode {
  let m = url.searchParams.get('insight');
  if (!m && req.headers.referer) {
    try {
      m = new URL(req.headers.referer).searchParams.get('insight');
    } catch {
      m = null;
    }
  }
  return m === 'off' || m === 'none' || m === 'fail' || m === 'nocli' ? m : 'two';
}

/** Reads a JSON body; undefined when it is not JSON. */
function readJSON(req: IncomingMessage): Promise<unknown> {
  return new Promise(resolve => {
    let raw = '';
    req.on('data', (c: Buffer) => (raw += c));
    req.on('end', () => {
      try {
        resolve(raw ? JSON.parse(raw) : {});
      } catch {
        resolve(undefined);
      }
    });
  });
}

function pushInsight(r: InsightRun): void {
  for (const c of clients) sse(c.res, 'insight', r);
}

function pushEvals(r: EvalRun): void {
  for (const c of clients) sse(c.res, 'evals', JSON.parse(JSON.stringify(r, sampleReplacer(settings.get('language') ?? ''))));
}

function send(res: ServerResponse, code: number, body: unknown, translate = true): void {
  res.statusCode = code;
  res.setHeader('Content-Type', 'application/json; charset=utf-8');
  res.setHeader('Cache-Control', 'no-store');
  // With the language set to another one, the sample's Chinese text is given in that language too.
  res.end(JSON.stringify(body, translate ? sampleReplacer(settings.get('language') ?? '') : undefined));
}

function fail(res: ServerResponse, code: number, errCode: string, message: string): void {
  send(res, code, { error: { code: errCode, message } });
}

function num(url: URL, k: string): number | undefined {
  const v = url.searchParams.get(k);
  if (v == null || v === '') return undefined;
  const n = Number(v);
  return Number.isFinite(n) ? n : undefined;
}

function query(url: URL): Query {
  const to = num(url, 'to') ?? Date.now();
  const from = num(url, 'from') ?? to - 30 * 86_400_000;
  return {
    from,
    to,
    agent: url.searchParams.get('agent') || undefined,
    origin: url.searchParams.get('origin') || undefined,
    model: url.searchParams.get('model') || undefined,
    project_id: num(url, 'project_id'),
  };
}

function sse(res: ServerResponse, event: string, data: unknown): void {
  res.write(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`);
}

function progress(mode: Mode) {
  // The store's own zone: another zone would regenerate the data, and a later
  // request without `tz` (such as /spans) would then look in the wrong day.
  const st = status(store, Date.now(), store.zone, mode === 'backfill' ? { done: backfillDone(), total: BACKFILL_TOTAL } : null, mode === 'empty');
  return st.ingest;
}

/** TOKENDOT_MOCK_LOG=<file> appends one line per API request: start, then status and time. For debugging the e2e. */
const LOG = process.env.TOKENDOT_MOCK_LOG;
function logRequest(req: IncomingMessage, res: ServerResponse): void {
  if (!LOG || !req.url?.startsWith('/api/')) return;
  const t0 = Date.now();
  const line = (s: string) => appendFileSync(LOG, `${new Date().toISOString().slice(11, 23)} ${s}\n`);
  line(`> ${req.method} ${req.url}`);
  res.on('finish', () => line(`< ${req.method} ${req.url} ${res.statusCode} ${Date.now() - t0}ms`));
  res.on('close', () => !res.writableFinished && line(`x ${req.method} ${req.url} closed after ${Date.now() - t0}ms`));
}

function resetState(req: IncomingMessage, url: URL, param: string): string | null {
  const query = url.searchParams.get(param);
  if (query || !req.headers.referer) return query;
  try {
    return new URL(req.headers.referer).searchParams.get(param);
  } catch {
    return null;
  }
}

function mockCodexReset(req: IncomingMessage, url: URL, now: number, tz: string): CodexResetForecast {
  if (getSettings().codex_reset_forecast === 'false') {
    return {
      enabled: false,
      state: 'disabled',
      source: 'https://codex-reset.com/',
      fetched_at: 0,
      updated_at: 0,
      stale: false,
      prob_24h: null,
      prob_48h: null,
      last_reset_at: null,
      age_days: null,
    };
  }
  // The feed has Simplified Chinese text besides English; the other languages get the English.
  const lang = url.searchParams.get('lang') === 'zh' ? 'zh' : 'en';
  const state = resetState(req, url, 'reset_state');
  const kind = state === 'quiet' || state === 'rolling_out' || state === 'confirmed_recent' || state === 'unavailable' ? state : 'announced';
  if (kind === 'unavailable') {
    return {
      enabled: true,
      state: 'unavailable',
      source: 'https://codex-reset.com/',
      fetched_at: 0,
      updated_at: 0,
      stale: false,
      prob_24h: null,
      prob_48h: null,
      last_reset_at: null,
      age_days: null,
    };
  }
  const targetAt = now + 3 * 3_600_000;
  // A recent reset lands after the sample limit reading (5 minutes ago), so the tray still shows it.
  const lastResetAt = kind === 'confirmed_recent' ? now - 4 * 60_000 : now - 26 * 3_600_000;
  return {
    enabled: true,
    state: kind,
    source: 'https://codex-reset.com/',
    fetched_at: now - 30_000,
    updated_at: now - 60_000,
    stale: false,
    prob_24h: 12,
    prob_48h: 23,
    last_reset_at: lastResetAt,
    age_days: kind === 'confirmed_recent' ? 0 : 1,
    typical_window: { start_hour: 12, end_hour: 15, timezone: tz },
    signal: kind === 'announced' || kind === 'rolling_out'
      ? {
          target_kind: 'deadline',
          target_at: targetAt,
          end_at: targetAt,
          window_expired: false,
          window_label: lang === 'zh' ? '今日结束前' : 'by end of day',
          summary: lang === 'zh' ? '明天将再次进行全局重置，会在当天结束前完成。' : 'Tomorrow, we reset again by EOD.',
          url: 'https://x.com/thsottiaux/status/2127987172976529572',
          score: 93,
          pending: kind === 'rolling_out' ? 'done' : '',
        }
      : null,
  };
}

function mockGeminiReset(req: IncomingMessage, url: URL, now: number): GeminiResetStatus {
  const source = 'https://nextreset.org/gemini-reset/';
  if (getSettings().gemini_reset_reminder === 'false') return { state: 'disabled', source, updated_at: 0, stale: false };
  const state = resetState(req, url, 'gemini_reset_state');
  if (state === 'unavailable') return { state: 'unavailable', source, updated_at: 0, stale: false };
  const hour = 3_600_000;
  const expired = state === 'expired_unconfirmed';
  const announcementAt = now - (expired ? 49 : 1) * hour;
  const confirmedAt = now - (state === 'confirmed_recent' ? hour / 2 : 96 * hour);
  const scope = { all_models: false, models: ['Gemini'], affected_users: 'all_users' };
  const notice: GeminiResetEvent = {
    ...scope,
    lifecycle: expired ? 'expired_unconfirmed' : state === 'rolling_out' || state === 'applied' ? 'rolling_out' : 'announced',
    announcement_at: announcementAt,
    expected_at: state === 'rolling_out' || state === 'applied' || expired ? undefined : now + 3 * hour,
    expires_at: announcementAt + 48 * hour,
    sources: [{ url: 'https://x.com/_mohansolo/status/2127648858826223888', published_at: announcementAt }],
  };
  return {
    state: 'available',
    source,
    updated_at: now - 60_000,
    stale: false,
    notice: state === 'quiet' || state === 'confirmed_recent' ? undefined : notice,
    last_confirmed: {
      ...scope,
      lifecycle: 'confirmed',
      confirmed_at: confirmedAt,
      sources: [{ url: 'https://x.com/kevinhou22/status/2125854270289240346', published_at: confirmedAt }],
    },
  };
}

function mockUpdate(req: IncomingMessage, url: URL, now: number): UpdateStatus {
  // The version GET /status reports.
  const current = '0.1.0-mock';
  const auto_download = getSettings().update_download === 'true';
  if (getSettings().update_check === 'false') return { state: 'disabled', current, checked_at: 0, auto_download };
  const state = resetState(req, url, 'update_state');
  if (state === 'unknown') return { state: 'unknown', current, checked_at: 0, auto_download };
  const checked_at = now - 2 * 3_600_000;
  if (state === 'available') {
    return { state: 'available', current, latest: '0.1.1', url: 'https://github.com/710leo/tokendot/releases/tag/v0.1.1', checked_at, auto_download };
  }
  return { state: 'current', current, checked_at, auto_download };
}

function mockUpdateNotes(req: IncomingMessage, url: URL, now: number): UpdateNotes {
  const update = mockUpdate(req, url, now);
  const version = url.searchParams.get('version') ?? '';
  if (update.state === 'disabled') return { version, state: 'disabled' };
  if (version !== update.latest) return { version, state: 'changed' };
  const state = resetState(req, url, 'update_notes');
  if (state === 'unavailable' || state === 'missing' || state === 'changed') return { version, state };
  const lines = [
    '在统计页比较不同模型消耗 1% 周额度能用多少 Token。',
    '将模型对比结果保存或复制为图片。',
    '修复了 Codex 重置时间略有变化时，单日用量显示偏高的问题。',
  ];
  return { version, state: 'ok', highlights: Object.fromEntries(LANGS.map(lang => [lang, lines.map(s => translateSample(s, lang))])) };
}

function handle(req: IncomingMessage, res: ServerResponse, next: Connect.NextFunction): void {
  if (!(req as { logged?: boolean }).logged) {
    (req as { logged?: boolean }).logged = true;
    logRequest(req, res);
  }
  const url = new URL(req.url ?? '/', 'http://mock.local');
  if (url.pathname === '/__mock/control') {
    const f = url.searchParams.get('fail');
    if (f) failures.set(f, Number(url.searchParams.get('count') ?? '1'));
    const dl = url.searchParams.get('delay');
    if (dl) delays.set(dl, { ms: Number(url.searchParams.get('ms') ?? '1000'), count: Number(url.searchParams.get('count') ?? '1') });
    if (url.searchParams.get('reset')) {
      failures.clear();
      delays.clear();
      resetFindings();
      resetInsight();
      resetEvals();
      resetSettings();
      agyLimits = [];
      kimiLimits = [];
      kimiConfirmed = '';
    }
    const emit = url.searchParams.get('emit');
    if (emit) for (const c of clients) sse(c.res, emit, { kind: emit, progress: progress(c.mode) });
    send(res, 200, { ok: true, clients: clients.size });
    return;
  }
  if (!url.pathname.startsWith('/api/v1/')) return next();
  const path = url.pathname.slice('/api/v1'.length);
  const mode = modeOf(req, url);
  if (mode === 'unauthorized') return fail(res, 401, 'unauthorized', 'missing or invalid token');

  const delay = delays.get(path);
  if (delay && !(req as { delayed?: boolean }).delayed) {
    if (delay.count <= 1) delays.delete(path);
    else delay.count--;
    (req as { delayed?: boolean }).delayed = true;
    setTimeout(() => handle(req, res, next), delay.ms);
    return;
  }

  // A failure may name a method ("PUT /settings") so reads of the same path are not affected.
  const failKey = failures.has(`${req.method} ${path}`) ? `${req.method} ${path}` : path;
  const left = failures.get(failKey);
  if (left) {
    if (left <= 1) failures.delete(failKey);
    else failures.set(failKey, left - 1);
    return fail(res, 500, 'read_failed', 'database is locked: ~/Library/Application Support/TokenDot/tokendot.db');
  }

  const tz = url.searchParams.get('tz') || store.zone;
  if (!validZone(tz)) return fail(res, 400, 'bad_request', 'unknown time zone: ' + tz);
  const now = Date.now();
  store.floor = mode === 'recent' ? addDays(startOfDay(now, tz), -4, tz) : 0;
  const noData = mode === 'backfill' || mode === 'empty';
  // An empty store answers like the real one would: same shapes, no rows.
  const q: Query = noData ? { ...query(url), agent: '__none__' } : query(url);

  if (path === '/events') {
    res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store', Connection: 'keep-alive' });
    res.write('retry: 3000\n\n');
    const client = { res, mode };
    clients.add(client);
    sse(res, 'ingest', { kind: 'ingest', progress: progress(mode) });
    const timer = setInterval(() => {
      if (mode === 'backfill') sse(res, 'ingest', { kind: 'ingest', progress: progress(mode) });
      else res.write(': keep-alive\n\n');
    }, mode === 'backfill' ? 1000 : 15000);
    req.on('close', () => {
      clearInterval(timer);
      clients.delete(client);
    });
    return;
  }

  switch (path) {
    case '/status': {
      const st = status(store, now, tz, mode === 'backfill' ? { done: backfillDone(), total: BACKFILL_TOTAL } : null, mode === 'empty');
      if (mode === 'no-claude-limits') st.claude_statusline = { path: '/tmp/claude-statusline-last.json', found: false, updated_at: 0, limits: 0 };
      return send(res, 200, st);
    }
    case '/today': {
      const t = store.today(now, tz);
      const refreshed = [...agyLimits, ...kimiLimits];
      if (noData) {
        return send(res, 200, { ...t, totals: emptyTotals(), baseline_cost_usd: null, baseline_tokens: null, by_model: [], rate_limits: refreshed });
      }
      const rateLimits = mode === 'no-claude-limits' ? t.rate_limits.filter(r => r.agent !== 'claude-code') : t.rate_limits;
      return send(res, 200, { ...t, rate_limits: [...rateLimits, ...refreshed] });
    }
    case '/codex/reset-forecast':
      return send(res, 200, mockCodexReset(req, url, now, tz));
    case '/gemini/reset-status':
      return send(res, 200, mockGeminiReset(req, url, now));
    case '/update/notes':
      return send(res, 200, mockUpdateNotes(req, url, now), false);
    case '/update':
      return send(res, 200, mockUpdate(req, url, now));
    case '/usage/summary': {
      return send(res, 200, store.summary(q, tz));
    }
    case '/usage/series': {
      const measure = url.searchParams.get('measure') ?? 'cost';
      const group = url.searchParams.get('group') ?? 'model';
      const bucket = url.searchParams.get('bucket') ?? 'day';
      const tokenType = url.searchParams.get('token_type') ?? '';
      if (!MEASURES.includes(measure)) return fail(res, 400, 'bad_request', 'unknown measure: ' + measure);
      if (!(group in GROUP_FNS) && !(group in GROUP_MEASURES)) return fail(res, 400, 'bad_request', 'unknown group: ' + group);
      if (!BUCKETS.includes(bucket)) return fail(res, 400, 'bad_request', 'unknown bucket: ' + bucket);
      // The detail-only groups take a few measures each, and token_type cannot be narrowed to one class.
      if (GROUP_MEASURES[group] && !GROUP_MEASURES[group].includes(measure)) return fail(res, 400, 'bad_request', `measure ${measure} cannot be grouped by ${group}`);
      if (group === 'token_type' && tokenType) return fail(res, 400, 'bad_request', 'token_type cannot be combined with group=token_type');
      if (group === 'kind' && (measure === 'turn_p50' || measure === 'ttft_p50')) return fail(res, 400, 'bad_request', 'medians cannot be grouped by kind');
      return send(res, 200, store.series(q, measure, group, bucket, tokenType, tz));
    }
    case '/usage/spans': {
      const by = url.searchParams.get('by') ?? '';
      if (by !== 'type' && by !== 'name') return fail(res, 400, 'bad_request', 'by must be one of type, name');
      return send(res, 200, store.spans(q, by, tz));
    }
    case '/usage/spans/series': {
      const by = url.searchParams.get('by') ?? '';
      const stat = url.searchParams.get('stat') ?? '';
      const bucket = url.searchParams.get('bucket') ?? '';
      if (by !== 'type' && by !== 'name') return fail(res, 400, 'bad_request', 'by must be one of type, name');
      if (!['p50', 'p90', 'p99'].includes(stat)) return fail(res, 400, 'bad_request', 'stat must be one of p50, p90, p99');
      if (!BUCKETS.includes(bucket)) return fail(res, 400, 'bad_request', 'unknown bucket: ' + bucket);
      return send(res, 200, store.spanSeries(q, by, stat, bucket, tz));
    }
    case '/spans': {
      const turn = url.searchParams.get('turn');
      if (!turn) return fail(res, 400, 'bad_request', 'turn is required');
      return send(res, 200, noData ? [] : store.turnSpans(turn, tz));
    }
    case '/errors': {
      if (num(url, 'from') == null || num(url, 'to') == null) return fail(res, 400, 'bad_request', 'from and to are required');
      return send(res, 200, store.errorGroups(q, tz));
    }
    case '/errors/spans': {
      if (num(url, 'from') == null || num(url, 'to') == null) return fail(res, 400, 'bad_request', 'from and to are required');
      const limit = num(url, 'limit') ?? 50;
      if (limit < 1 || limit > 200) return fail(res, 400, 'bad_request', 'limit must be from 1 to 200');
      const key = url.searchParams.get('key') ?? '';
      if (key && !/^(llm|tool):.+/.test(key)) return fail(res, 400, 'bad_request', `unknown error group "${key}"`);
      return send(res, 200, store.errorSpans(q, key, limit, tz));
    }
    case '/usage/table': {
      const group = url.searchParams.get('group') ?? 'model';
      if (!(group in GROUP_FNS) && !(group in GROUP_MEASURES)) return fail(res, 400, 'bad_request', 'unknown group: ' + group);
      return send(res, 200, store.table(q, group, tz));
    }
    case '/stats/heads':
      return send(res, 200, headSummary(store, q, tz));
    case '/stats/cache':
    case '/stats/context': {
      const bucket = url.searchParams.get('bucket') ?? 'day';
      if (!BUCKETS.includes(bucket)) return fail(res, 400, 'bad_request', 'unknown bucket: ' + bucket);
      return send(res, 200, path === '/stats/cache' ? cacheStats(store, q, bucket, tz) : contextStats(store, q, bucket, tz));
    }
    case '/stats/upload': {
      const bucket = url.searchParams.get('bucket') ?? 'day';
      if (!BUCKETS.includes(bucket)) return fail(res, 400, 'bad_request', 'unknown bucket: ' + bucket);
      return send(res, 200, uploadStats(store, q, bucket, tz));
    }
    case '/stats/models':
      return send(res, 200, modelStats(store, q, tz));
    case '/stats/tools':
      return send(res, 200, toolRows(store, q, tz));
    case '/stats/turns':
    case '/stats/errors': {
      const bucket = url.searchParams.get('bucket') ?? 'day';
      if (!BUCKETS.includes(bucket)) return fail(res, 400, 'bad_request', 'unknown bucket: ' + bucket);
      return send(res, 200, (path === '/stats/turns' ? turnStats : errorStats)(store, q, bucket, tz));
    }
    case '/stats/habits':
      return send(res, 200, habitStats(store, q, tz));
    case '/stats/limits': {
      const bucket = url.searchParams.get('bucket') ?? 'day';
      if (!BUCKETS.includes(bucket)) return fail(res, 400, 'bad_request', 'unknown bucket: ' + bucket);
      return send(res, 200, limitStats(q, bucket, tz, [...agyLimits, ...kimiLimits]));
    }
    case '/stats/limit-yield':
      return send(res, 200, limitYield(q, tz));
    case '/sessions': {
      const limit = Math.min(200, Math.max(1, num(url, 'limit') ?? 50));
      return send(res, 200, store.sessionList(q, limit, url.searchParams.get('cursor') ?? '', tz, url.searchParams.get('active') === '1'));
    }
    case '/projects':
      return send(res, 200, noData ? [] : PROJECTS.map(p => ({ id: p.id, root: p.root, name: p.name, kind: 'repo' })));
    case '/models':
      return send(res, 200, noData ? [] : store.models());
    case '/reconcile':
      return send(res, 200, noData ? [] : store.reconcile(now, tz));
  }
  const im = insightModeOf(req, url);
  const method = req.method ?? 'GET';
  const withBody = (fn: (b: unknown) => void) => {
    void readJSON(req).then(b => (b === undefined ? fail(res, 400, 'bad_request', 'body is not JSON') : fn(b)));
  };
  if (path === '/settings' && method === 'PUT')
    return withBody(b => {
      const err = putSettings(b);
      return err ? fail(res, 400, 'bad_request', err) : send(res, 200, getSettings());
    });
  if (path === '/settings') return send(res, 200, getSettings());
  if (path === '/pricing' && method === 'GET') return send(res, 200, priceList());
  if (path === '/pricing/refresh' && method === 'POST') return send(res, 200, refreshPrices());
  if (path === '/limits/agy/refresh' && method === 'POST') {
    // The weekly window began four days ago, before any mock notice, unless the
    // Gemini reset has reached the account: then it began half an hour ago.
    const applied = resetState(req, url, 'gemini_reset_state') === 'applied';
    agyLimits = [
      { agent: 'agy', name: 'gemini-5h', ts: now, used_percent: 0, window_minutes: 300, resets_at: now + 300 * 60_000, plan_type: '' },
      applied
        ? { agent: 'agy', name: 'gemini-weekly', ts: now, used_percent: 2, window_minutes: 10080, resets_at: now + 10050 * 60_000, plan_type: '' }
        : { agent: 'agy', name: 'gemini-weekly', ts: now, used_percent: 25, window_minutes: 10080, resets_at: now + 3 * 1440 * 60_000, plan_type: '' },
    ];
    for (const c of clients) sse(c.res, 'changed', { kind: 'changed', progress: progress(c.mode) });
    return send(res, 200, { ok: true });
  }
  const kimi = kimiSource(req, url);
  if (path === '/limits/kimi-code/refresh' && method === 'POST') {
    if (getSettings().kimi_quota_query !== 'true') return fail(res, 409, 'not_enabled', 'Kimi Code quota queries are off; turn them on in Settings');
    if (!kimi.https) return fail(res, 409, 'insecure_url', 'the Kimi Code quota address is not HTTPS: ' + kimi.url);
    if (!kimi.default && !kimi.confirmed) return fail(res, 409, 'unconfirmed_url', 'the Kimi Code quota address is not api.kimi.com and has not been confirmed: ' + kimi.url);
    kimiLimits = [
      { agent: 'kimi-code', name: 'limit_5h', ts: now, used_percent: 9, window_minutes: 300, resets_at: now + 300 * 60_000, plan_type: '' },
      { agent: 'kimi-code', name: 'limit_7d', ts: now, used_percent: 24, window_minutes: 10080, resets_at: now + 10080 * 60_000, plan_type: '' },
    ];
    for (const c of clients) sse(c.res, 'changed', { kind: 'changed', progress: progress(c.mode) });
    return send(res, 200, { ok: true });
  }
  if (path === '/limits/kimi-code/source') return send(res, 200, kimi);
  if (path === '/limits/kimi-code/confirm' && method === 'POST')
    return withBody(b => {
      const u = (b as { url?: unknown }).url;
      if (u !== kimi.url) return fail(res, 409, 'stale', 'the Kimi Code quota address changed: ' + kimi.url);
      if (!kimi.https) return fail(res, 409, 'insecure_url', 'the Kimi Code quota address is not HTTPS: ' + kimi.url);
      kimiConfirmed = kimi.url;
      return send(res, 200, kimiSource(req, url));
    });
  const priceMatch = /^\/pricing\/(.+)$/.exec(path);
  if (priceMatch && path !== '/pricing/refresh') {
    const model = decodeURIComponent(priceMatch[1]!);
    if (method === 'DELETE') {
      overrides.delete(model);
      return send(res, 200, priceList());
    }
    if (method === 'PUT')
      return withBody(b => {
        const err = putPrice(model, b);
        return err ? fail(res, 400, 'bad_request', err) : send(res, 200, priceList());
      });
  }
  if (/^\/(evals|cli)(\/|$)/.test(path)) {
    const answer = (body: unknown) => {
      const mode = resetState(req, url, 'evals') === 'none' ? 'none' : 'normal';
      const r = evalsReply(store, mode, { method, path, params: url.searchParams, body, now: Date.now(), tz, empty: noData, push: pushEvals })!;
      send(res, r.code, r.body);
    };
    return method === 'POST' ? withBody(answer) : answer({});
  }
  if (path === '/insight/status') return send(res, 200, insightStatus(store, im, now, tz));
  if (path === '/insight/preview') {
    const pv = insightPreview(store, im, now, tz, url.searchParams.get('session') ?? '');
    return pv ? send(res, 200, pv) : fail(res, 404, 'not_found', 'that session is not in the next run');
  }
  if (path === '/insight/consent' && method === 'POST')
    return withBody(b => {
      const r = confirmConsent(b as { recipient?: string; scope?: string });
      return r === true ? send(res, 200, insightStatus(store, im, now, tz)) : fail(res, r[0], r[1], r[2]);
    });
  if (path === '/insight/data' && method === 'DELETE') {
    const r = deleteInsightData();
    return r === true ? send(res, 200, insightStatus(store, im, now, tz)) : fail(res, r[0], r[1], r[2]);
  }
  if (path === '/insight/cancel' && method === 'POST') {
    cancelRun(pushInsight);
    return send(res, 200, insightStatus(store, im, now, tz));
  }
  if (path === '/reports' && method === 'POST')
    return withBody(b => {
      const body = b as { tz?: string; language?: string };
      if (!isLang(body.language)) return fail(res, 400, 'bad_request', 'language must be one of ' + LANGS.map(l => JSON.stringify(l)).join(', '));
      const r = startRun(store, im, body.tz && validZone(body.tz) ? body.tz : tz, body.language, pushInsight);
      return Array.isArray(r) ? fail(res, r[0], r[1], r[2]) : send(res, 200, r);
    });
  if (path === '/reports') return send(res, 200, noData ? [] : reportList(store, im, now, tz));
  const reportMatch = /^\/reports\/([^/]+)$/.exec(path);
  if (reportMatch) {
    const r = noData ? null : reportById(store, im, now, tz, decodeURIComponent(reportMatch[1]!));
    return r ? send(res, 200, r) : fail(res, 404, 'not_found', 'no such report');
  }
  if (path === '/findings') return send(res, 200, findingsResult(store, now, tz, noData));
  const stateMatch = /^\/findings\/([^/]+)\/state$/.exec(path);
  if (stateMatch) {
    if (req.method !== 'POST') return fail(res, 405, 'method_not_allowed', 'use POST');
    let raw = '';
    req.on('data', (c: Buffer) => (raw += c));
    req.on('end', () => {
      let body: { state?: string; reason?: string } = {};
      try {
        body = JSON.parse(raw || '{}') as typeof body;
      } catch {
        return fail(res, 400, 'bad_request', 'body is not JSON');
      }
      const id = decodeURIComponent(stateMatch[1]!);
      // Adopting records the current window's value as the baseline.
      const latest = findingsResult(store, Date.now(), tz, false).findings.find(f => f.id === id)?.metric.values.at(-1);
      const err = setFindingState(id, body, Date.now(), latest);
      if (err) return fail(res, err.startsWith('unknown') ? 404 : 400, err.startsWith('unknown') ? 'not_found' : 'bad_request', err);
      send(res, 200, findingsResult(store, Date.now(), tz, false));
    });
    return;
  }
  if (path === '/content/turns') {
    const id = url.searchParams.get('session');
    if (!id) return fail(res, 400, 'bad_request', 'session is required');
    const d = noData ? null : store.turnTexts(id, tz);
    return d ? send(res, 200, d) : fail(res, 404, 'not_found', 'no such session');
  }
  if (path === '/content/span') {
    const id = url.searchParams.get('id');
    if (!id) return fail(res, 400, 'bad_request', 'id is required');
    return send(res, 200, store.spanText(id, tz));
  }
  if (path.startsWith('/sessions/')) {
    const d = noData ? null : store.session(decodeURIComponent(path.slice('/sessions/'.length)), tz);
    return d ? send(res, 200, d) : fail(res, 404, 'not_found', 'no such session');
  }
  fail(res, 404, 'not_found', 'no such endpoint: ' + path);
}

function install(middlewares: Connect.Server, httpServer: Server | null | undefined): void {
  middlewares.use(handle);
  // Open event streams would keep the server from shutting down.
  httpServer?.on('close', () => {
    for (const c of clients) c.res.end();
    clients.clear();
  });
}

export function mockApi(): Plugin {
  return {
    name: 'tokendot-mock-api',
    configureServer(server) {
      install(server.middlewares, server.httpServer as Server | null);
    },
    configurePreviewServer(server) {
      install(server.middlewares, server.httpServer as Server);
    },
  };
}
