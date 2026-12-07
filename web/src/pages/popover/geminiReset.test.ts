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

it('uses the local clock and never treats an expected time as confirmation', () => {
  const data = { ...base, notice: announced };
  expect(geminiResetView(data, now, 'zh', tZh)).toMatchObject({ state: 'announced', text: '预计 13:00' });
  expect(geminiResetView(data, now + hour, 'zh', tZh)).toMatchObject({ state: 'announced', text: '等待确认' });
  expect(geminiResetView(data, now + 2 * hour, 'zh', tZh)).toMatchObject({ state: 'expired_unconfirmed', text: '未确认完成' });
  expect(geminiResetView(data, now, 'en', tEn)).toMatchObject({ state: 'announced', text: 'ETA 13:00' });
  expect(geminiResetView(data, now + hour, 'en', tEn)).toMatchObject({ state: 'announced', text: 'Pending' });
  expect(geminiResetView(data, now + 2 * hour, 'en', tEn)).toMatchObject({ state: 'expired_unconfirmed', text: 'Unconfirmed' });
});

it('keeps an expired notice distinct from a verified completion', () => {
  const notice: GeminiResetEvent = { ...announced, lifecycle: 'expired_unconfirmed', announcement_at: now - 2 * hour, expires_at: now - hour };
  expect(geminiResetView({ ...base, notice }, now, 'zh', tZh)?.state).toBe('expired_unconfirmed');
  expect(geminiResetView({ ...base, notice, last_confirmed: confirmed }, now, 'zh', tZh)).toMatchObject({
    state: 'confirmed_recent', text: '11:45 已确认',
  });
  expect(geminiResetView({ ...base, notice, last_confirmed: confirmed }, now, 'en', tEn)).toMatchObject({
    state: 'confirmed_recent', text: 'Reset 11:45',
  });
  expect(geminiResetView({ ...base, notice }, now + 24 * hour, 'zh', tZh)).toMatchObject({ state: 'quiet', noticeExpired: true });
  expect(geminiResetView({ ...base, notice }, now + 24 * hour, 'en', tEn)).toMatchObject({ state: 'quiet', text: 'No notice', noticeExpired: true });
});

it('shows a rollout or data delay and hides unavailable data', () => {
  expect(geminiResetView({ ...base, notice: { ...announced, lifecycle: 'rolling_out' } }, now, 'zh', tZh)?.state).toBe('rolling_out');
  expect(geminiResetView({ ...base, notice: { ...announced, lifecycle: 'rolling_out' } }, now, 'en', tEn)).toMatchObject({ state: 'rolling_out', text: 'Rolling out' });
  expect(geminiResetView({ ...base, stale: true }, now, 'zh', tZh)?.text).toBe('状态待更新');
  expect(geminiResetView({ ...base, stale: true }, now, 'zh', tZh)?.badgeText).toBe('全局重置：状态待更新');
  expect(geminiResetView({ ...base, stale: true }, now, 'en', tEn)?.text).toBe('Update pending');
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

it('shows a rollout as applied once the quota window has started over', () => {
  const data = { ...base, notice: rolling, last_confirmed: { ...confirmed, confirmed_at: now - 240 * hour } };
  expect(geminiResetView(data, now, 'zh', tZh, weekly(now - 5 * hour))).toMatchObject({
    state: 'applied', text: '已生效', tone: 'good', quota: { state: 'restarted', at: now - 5 * hour },
  });
  expect(geminiResetView(data, now, 'en', tEn, weekly(now - 5 * hour))).toMatchObject({ state: 'applied', text: 'Applied' });
  // The reset can land shortly before the post.
  expect(geminiResetView(data, now, 'zh', tZh, weekly(now - 7 * hour))?.state).toBe('applied');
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
  expect(geminiResetView({ ...base, notice }, now + 4 * hour, 'zh', tZh, weekly(now + 3 * hour, now + 4 * hour))?.state).toBe('applied');
});

it('keeps an applied reset after its notice expires, then goes quiet', () => {
  const notice: GeminiResetEvent = { ...rolling, lifecycle: 'expired_unconfirmed', announcement_at: now - 50 * hour, expires_at: now - 2 * hour };
  expect(geminiResetView({ ...base, notice }, now, 'zh', tZh, weekly(now - 3 * hour))?.state).toBe('applied');
  expect(geminiResetView({ ...base, notice }, now, 'zh', tZh, weekly(now - 45 * hour))).toMatchObject({
    state: 'quiet', quota: { state: 'restarted', at: now - 45 * hour },
  });
  expect(geminiResetView({ ...base, notice }, now, 'zh', tZh, weekly(now - 4 * 24 * hour))?.state).toBe('expired_unconfirmed');
});

it('ignores the quota for a notice older than the last confirmed reset', () => {
  const notice: GeminiResetEvent = { ...rolling, lifecycle: 'expired_unconfirmed', expires_at: now - hour };
  const data = { ...base, notice, last_confirmed: confirmed };
  expect(geminiResetView(data, now, 'zh', tZh, weekly(now - hour))).toMatchObject({ state: 'confirmed_recent', quota: undefined });
});
