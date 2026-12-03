import { describe, expect, it } from 'vitest';
import type { CodexResetForecast } from '../../lib/api-types';
import { makeT } from '../../lib/i18n';
import { codexResetView } from './codexReset';

const tZh = makeT('zh');
const tEn = makeT('en');

const base: CodexResetForecast = {
  enabled: true,
  state: 'quiet',
  source: 'https://codex-reset.com/',
  fetched_at: 1,
  updated_at: 1,
  stale: false,
  prob_24h: 12,
  prob_48h: 23,
  last_reset_at: null,
  age_days: 1,
  typical_window: { start_hour: 12, end_hour: 15, timezone: 'Asia/Shanghai' },
  signal: null,
};

describe('codexResetView', () => {
  it('hides disabled and unavailable forecasts', () => {
    const now = new Date(2026, 11, 3, 12, 0).getTime();
    expect(codexResetView(undefined, now, null, 'zh', tZh)).toBeNull();
    expect(codexResetView({ ...base, enabled: false, state: 'disabled' }, now, null, 'zh', tZh)).toBeNull();
    expect(codexResetView({ ...base, state: 'unavailable' }, now, null, 'zh', tZh)).toBeNull();
  });

  it('formats announced deadlines for today and tomorrow', () => {
    const now = new Date(2026, 11, 3, 12, 0).getTime();
    const today4pm = new Date(2026, 11, 3, 16, 0).getTime();
    const tomorrow8am = new Date(2026, 11, 4, 8, 0).getTime();

    const vToday = codexResetView({
      ...base,
      state: 'announced',
      signal: {
        target_kind: 'deadline',
        target_at: today4pm,
        end_at: today4pm,
        window_expired: false,
        window_label: '周三结束前',
        summary: '明天重置。',
        url: 'https://x.com/thsottiaux/status/1',
        score: 93,
      },
    }, now, null, 'zh', tZh);
    expect(vToday?.statusText).toBe('预告 16:00 前');
    expect(vToday?.tone).toBe('strong');
    expect(vToday?.windowLabel).toBe('周三结束前');
    expect(vToday?.postUrl).toBe('https://x.com/thsottiaux/status/1');
    expect(vToday?.typicalRange).toBe('12:00–15:00');

    const vTomorrow = codexResetView({
      ...base,
      state: 'announced',
      signal: {
        target_kind: 'around',
        target_at: tomorrow8am,
        end_at: tomorrow8am,
        window_expired: false,
        window_label: 'Thursday morning',
        summary: 'Global reset around 4pm PST.',
        url: 'https://x.com/thsottiaux/status/2',
        score: 93,
      },
    }, now, null, 'en', tEn);
    expect(vTomorrow?.statusText).toBe('Around tomorrow 08:00');
    expect(vTomorrow?.tone).toBe('strong');

    const vExpired = codexResetView({
      ...base,
      state: 'announced',
      signal: {
        target_kind: 'deadline',
        target_at: today4pm,
        end_at: today4pm,
        window_expired: true,
        window_label: '周三结束前',
        summary: '明天重置。',
        url: '',
        score: 93,
      },
    }, now, null, 'zh', tZh);
    expect(vExpired?.statusText).toBe('预告窗口已过');
    expect(vExpired?.tone).toBe('muted');
  });

  it('formats rolling out, confirmed recent with stale-reading check, and quiet states', () => {
    const now = new Date(2026, 11, 3, 14, 0).getTime();
    const resetAt = new Date(2026, 11, 3, 12, 46).getTime();
    const olderLimitTs = new Date(2026, 11, 3, 11, 0).getTime();

    const vRolling = codexResetView({ ...base, state: 'rolling_out' }, now, olderLimitTs, 'zh', tZh);
    expect(vRolling?.statusText).toBe('正在生效中');
    expect(vRolling?.tone).toBe('good');

    const vConfirmed = codexResetView({ ...base, state: 'confirmed_recent', last_reset_at: resetAt }, now, olderLimitTs, 'zh', tZh);
    expect(vConfirmed?.statusText).toBe('今日 12:46 已重置');
    expect(vConfirmed?.tone).toBe('good');
    expect(vConfirmed?.staleReading).toBe(true);

    const vFresh = codexResetView({ ...base, state: 'confirmed_recent', last_reset_at: resetAt }, now, now, 'zh', tZh);
    expect(vFresh?.staleReading).toBe(false);

    const vQuiet = codexResetView({ ...base, state: 'quiet' }, now, olderLimitTs, 'zh', tZh);
    expect(vQuiet?.statusText).toBe('暂无预告 · 24h 12%');
    expect(vQuiet?.tone).toBe('muted');
  });
});
