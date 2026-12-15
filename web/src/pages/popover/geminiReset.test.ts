import { expect, it } from 'vitest';
import type { GeminiResetEvent, GeminiResetStatus, RateLimitRow } from '../../lib/api-types';
import { makeT } from '../../lib/i18n';
import { geminiResetView } from './geminiReset';

const hour = 3_600_000;
const now = new Date(2026, 11, 3, 12, 0).getTime();
const tZh = makeT('zh');
const tEn = makeT('en');
const base: GeminiResetStatus = { state: 'available', source: 'https://nextreset.org/gemini-reset/', updated_at: now, stale: false };
const announced: GeminiResetEvent = {
  lifecycle: 'announced', announcement_at: now - hour, expected_at: now + hour, expires_at: now + 2 * hour,
  all_models: false, affected_users: 'all_users',
};
const confirmed: GeminiResetEvent = {
  lifecycle: 'confirmed', confirmed_at: now - 15 * 60_000, all_models: false, affected_users: 'unknown',
};

it('uses the local clock, never treats an expected time as confirmation, and hides an expired notice', () => {
  const data = { ...base, notice: announced };
  expect(geminiResetView(data, now, 'zh', tZh)).toMatchObject({ state: 'announced', text: '预计 13:00', badgeText: '全局重置：预计 13:00' });
  expect(geminiResetView(data, now + hour, 'zh', tZh)).toMatchObject({ state: 'announced', text: '等待确认' });
  expect(geminiResetView(data, now + 2 * hour, 'zh', tZh)).toBeNull();
  expect(geminiResetView(data, now, 'en', tEn)).toMatchObject({ state: 'announced', text: 'ETA 13:00' });
  expect(geminiResetView(data, now + hour, 'en', tEn)).toMatchObject({ state: 'announced', text: 'Pending' });
  expect(geminiResetView(data, now + 2 * hour, 'en', tEn)).toBeNull();
});

it('shows an announced reset only within 48 hours of its expected time', () => {
  const notice: GeminiResetEvent = { ...announced, expected_at: now + 50 * hour, expires_at: now + 60 * hour };
  expect(geminiResetView({ ...base, notice }, now, 'zh', tZh)).toBeNull();
  expect(geminiResetView({ ...base, notice }, now + 3 * hour, 'zh', tZh)?.state).toBe('announced');
  expect(geminiResetView({ ...base, notice: { ...announced, expected_at: undefined } }, now, 'zh', tZh)).toMatchObject({ state: 'announced', text: '已预告' });
});

it('shows a confirmed reset only while the quota reading predates it', () => {
  const notice: GeminiResetEvent = { ...announced, lifecycle: 'expired_unconfirmed', announcement_at: now - 2 * hour, expires_at: now - hour };
  expect(geminiResetView({ ...base, notice }, now, 'zh', tZh)).toBeNull();
  const data = { ...base, notice, last_confirmed: confirmed };
  const before: RateLimitRow = { agent: 'agy', name: 'gemini-weekly', ts: now - hour, used_percent: 15, window_minutes: 10080, resets_at: now + 3 * 24 * hour, plan_type: '' };
  expect(geminiResetView(data, now, 'zh', tZh, before)).toMatchObject({ state: 'confirmed_recent', text: '11:45 已确认', badgeText: '全局重置：11:45 已确认' });
  expect(geminiResetView(data, now, 'en', tEn, before)).toMatchObject({ state: 'confirmed_recent', text: 'Reset 11:45' });
  expect(geminiResetView(data, now, 'zh', tZh, { ...before, ts: now })).toBeNull();
  expect(geminiResetView(data, now, 'zh', tZh)).toBeNull();
  expect(geminiResetView({ ...base, notice }, now + 24 * hour, 'zh', tZh)).toBeNull();
});

it('shows a rollout, stays hidden with no notice, and hides unavailable data', () => {
  expect(geminiResetView({ ...base, notice: { ...announced, lifecycle: 'rolling_out' } }, now, 'zh', tZh)).toMatchObject({ state: 'rolling_out', badgeText: '全局重置：重置中' });
  expect(geminiResetView({ ...base, notice: { ...announced, lifecycle: 'rolling_out' } }, now, 'en', tEn)).toMatchObject({ state: 'rolling_out', text: 'Rolling out' });
  expect(geminiResetView(base, now, 'zh', tZh)).toBeNull();
  expect(geminiResetView({ ...base, stale: true }, now, 'zh', tZh)).toBeNull();
  expect(geminiResetView({ ...base, state: 'disabled' }, now, 'zh', tZh)).toBeNull();
  expect(geminiResetView({ ...base, state: 'unavailable' }, now, 'en', tEn)).toBeNull();
});

const week = 10080;
// A weekly row whose window began at `start`, read at `ts`.
const weekly = (start: number, ts = now): RateLimitRow => ({
  agent: 'agy', name: 'gemini-weekly', ts, used_percent: 15, window_minutes: week, resets_at: start + week * 60_000, plan_type: '',
});
const rolling: GeminiResetEvent = {
  lifecycle: 'rolling_out', announcement_at: now - 6 * hour, expires_at: now + 42 * hour, all_models: false, affected_users: 'all_users',
};

it('hides a rollout once the quota window has started over', () => {
  const data = { ...base, notice: rolling, last_confirmed: { ...confirmed, confirmed_at: now - 240 * hour } };
  expect(geminiResetView(data, now, 'zh', tZh, weekly(now - 5 * hour))).toBeNull();
  // The reset can land shortly before the post.
  expect(geminiResetView(data, now, 'zh', tZh, weekly(now - 7 * hour))).toBeNull();
  // A window from well before the notice, read after it: not reached yet.
  expect(geminiResetView(data, now, 'zh', tZh, weekly(now - 4 * 24 * hour))).toMatchObject({
    state: 'rolling_out', quota: { state: 'unchanged', at: now },
  });
  // Read before the notice: nothing to tell.
  expect(geminiResetView(data, now, 'zh', tZh, weekly(now - 4 * 24 * hour, now - 8 * hour))).toMatchObject({
    state: 'rolling_out', quota: { state: 'older', at: now - 8 * hour },
  });
  expect(geminiResetView(data, now, 'zh', tZh)).toMatchObject({ state: 'rolling_out', quota: undefined });
});

it('waits for the expected time of an announced reset', () => {
  const notice: GeminiResetEvent = { ...announced, announcement_at: now - 4 * hour, expected_at: now + 3 * hour, expires_at: now + 20 * hour };
  expect(geminiResetView({ ...base, notice }, now, 'zh', tZh, weekly(now - 3 * hour))).toMatchObject({
    state: 'announced', quota: { state: 'unchanged' },
  });
  expect(geminiResetView({ ...base, notice }, now + 4 * hour, 'zh', tZh, weekly(now + 3 * hour, now + 4 * hour))).toBeNull();
});

it('hides an expired notice whether or not the quota started over', () => {
  const notice: GeminiResetEvent = { ...rolling, lifecycle: 'expired_unconfirmed', announcement_at: now - 50 * hour, expires_at: now - 2 * hour };
  expect(geminiResetView({ ...base, notice }, now, 'zh', tZh, weekly(now - 3 * hour))).toBeNull();
  expect(geminiResetView({ ...base, notice }, now, 'zh', tZh, weekly(now - 4 * 24 * hour))).toBeNull();
});

it('ignores the quota for a notice older than the last confirmed reset', () => {
  const notice: GeminiResetEvent = { ...rolling, lifecycle: 'expired_unconfirmed', expires_at: now - hour };
  const data = { ...base, notice, last_confirmed: confirmed };
  expect(geminiResetView(data, now, 'zh', tZh, weekly(now - 4 * 24 * hour, now - hour))).toMatchObject({ state: 'confirmed_recent', quota: undefined });
});
