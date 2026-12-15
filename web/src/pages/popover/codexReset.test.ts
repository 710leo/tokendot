import { describe, expect, it } from 'vitest';
import type { CodexResetForecast, RateLimitRow } from '../../lib/api-types';
import { makeT } from '../../lib/i18n';
import { codexResetView } from './codexReset';
import { pickResetHost } from './resetReminder';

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

describe('pickResetHost', () => {
  it('prefers weekly window and falls back to first row', () => {
    const r5h: RateLimitRow = { agent: 'codex', name: 'primary', ts: 1, used_percent: 20, window_minutes: 300, resets_at: 2, plan_type: 'plus' };
    const r7d: RateLimitRow = { agent: 'codex', name: 'secondary', ts: 1, used_percent: 40, window_minutes: 10080, resets_at: 3, plan_type: 'plus' };
    expect(pickResetHost([])).toBeUndefined();
    expect(pickResetHost([r5h])).toBe('primary');
    expect(pickResetHost([r5h, r7d])).toBe('secondary');
  });
});

describe('codexResetView', () => {
  it('hides disabled and unavailable forecasts, and stays hidden with no notice', () => {
    const now = new Date(2026, 11, 3, 12, 0).getTime();
    expect(codexResetView(undefined, now, null, 'zh', tZh)).toBeNull();
    expect(codexResetView({ ...base, enabled: false, state: 'disabled' }, now, null, 'zh', tZh)).toBeNull();
    expect(codexResetView({ ...base, state: 'unavailable' }, now, null, 'zh', tZh)).toBeNull();
    expect(codexResetView({ ...base, state: 'quiet' }, now, null, 'zh', tZh)).toBeNull();
    expect(codexResetView({ ...base, state: 'quiet', prob_24h: null }, now, null, 'en', tEn)).toBeNull();
  });

  it('formats announced deadlines for today and tomorrow, and hides passed or distant ones', () => {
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

    const vTodayEn = codexResetView({
      ...base,
      state: 'announced',
      signal: {
        target_kind: 'deadline',
        target_at: today4pm,
        end_at: today4pm,
        window_expired: false,
        window_label: 'by end of day',
        summary: 'Resetting before EOD.',
        url: 'https://x.com/thsottiaux/status/1',
        score: 93,
      },
    }, now, null, 'en', tEn);
    expect(vTodayEn?.statusText).toBe('By 16:00');
    expect(vTodayEn?.tone).toBe('strong');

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
    expect(vTomorrow?.statusText).toBe('Around tmrw 08:00');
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
    expect(vExpired).toBeNull();

    const in3Days = new Date(2026, 11, 6, 12, 0).getTime();
    const far: NonNullable<CodexResetForecast['signal']> = { target_kind: 'deadline', target_at: in3Days, end_at: in3Days, window_expired: false, window_label: '', summary: '', url: '', score: 93 };
    expect(codexResetView({ ...base, state: 'announced', signal: far }, now, null, 'zh', tZh)).toBeNull();
    // Within 48 hours of the target the badge appears.
    expect(codexResetView({ ...base, state: 'announced', signal: far }, in3Days - 47 * 3_600_000, null, 'zh', tZh)?.tone).toBe('strong');
    expect(codexResetView({ ...base, state: 'announced', signal: null }, now, null, 'zh', tZh)?.badgeText).toBe('全局重置：已预告');
  });

  it('formats rolling out, and a recent reset only while the local reading predates it', () => {
    const now = new Date(2026, 11, 3, 15, 35).getTime();
    const resetAt = new Date(2026, 11, 3, 15, 27).getTime();
    const yestAt = new Date(2026, 11, 2, 23, 30).getTime();
    const olderLimitTs = new Date(2026, 11, 3, 11, 0).getTime();

    const vRolling = codexResetView({ ...base, state: 'rolling_out' }, now, olderLimitTs, 'zh', tZh);
    expect(vRolling?.statusText).toBe('重置中');
    expect(vRolling?.badgeText).toBe('全局重置：重置中');
    expect(vRolling?.tone).toBe('good');

    const vRollingEn = codexResetView({ ...base, state: 'rolling_out' }, now, olderLimitTs, 'en', tEn);
    expect(vRollingEn?.statusText).toBe('Rolling out');
    expect(vRollingEn?.badgeText).toBe('Global reset: Rolling out');
    expect(vRollingEn?.tone).toBe('good');

    const vConfirmed = codexResetView({ ...base, state: 'confirmed_recent', last_reset_at: resetAt }, now, olderLimitTs, 'zh', tZh);
    expect(vConfirmed?.statusText).toBe('15:27 已重置');
    expect(vConfirmed?.tone).toBe('good');
    expect(vConfirmed?.staleReading).toBe(true);

    expect(codexResetView({ ...base, state: 'confirmed_recent', last_reset_at: resetAt }, now, olderLimitTs, 'en', tEn)?.statusText).toBe('Reset 15:27');
    // A reading newer than the reset already shows it in the limit rows.
    expect(codexResetView({ ...base, state: 'confirmed_recent', last_reset_at: resetAt }, now, now, 'en', tEn)).toBeNull();
    expect(codexResetView({ ...base, state: 'confirmed_recent', last_reset_at: null }, now, olderLimitTs, 'zh', tZh)).toBeNull();

    const yestReading = new Date(2026, 11, 2, 20, 0).getTime();
    expect(codexResetView({ ...base, state: 'confirmed_recent', last_reset_at: yestAt }, now, yestReading, 'zh', tZh)?.statusText).toBe('昨日 23:30 已重置');
    expect(codexResetView({ ...base, state: 'confirmed_recent', last_reset_at: yestAt }, now, yestReading, 'en', tEn)?.statusText).toBe('Reset yest. 23:30');
  });
});
