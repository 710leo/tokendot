import { describe, expect, it } from 'vitest';
import { DASH, fmtDay, fmtDayWeek, fmtFullDayWeek, fmtDuration, fmtDurationTick, fmtInt, fmtLatency, fmtPct, fmtSlot, fmtSpan, fmtTok, fmtTokIn, fmtTokTick, fmtUSD, fmtUSDTick, fmtTime, roundShares, windowShort, countdown, countdownShort } from './format';
import { makeT } from './i18n';

const zh = makeT('zh');
const en = makeT('en');

describe('numbers', () => {
  it('groups integers and dashes missing values', () => {
    expect(fmtInt(28565)).toBe('28,565');
    expect(fmtInt(0)).toBe('0');
    expect(fmtInt(null)).toBe(DASH);
  });

  it('writes money with cents below $1,000 and whole dollars above', () => {
    expect(fmtUSD(811.954)).toBe('$811.95');
    expect(fmtUSD(1907.6)).toBe('$1,908');
    expect(fmtUSD(0)).toBe('$0.00');
    expect(fmtUSD(0.003)).toBe('<$0.01');
    expect(fmtUSD(undefined)).toBe(DASH);
  });

  it('writes tokens in K, M and B', () => {
    expect(fmtTok(950)).toBe('950');
    expect(fmtTok(1500)).toBe('1.5K');
    expect(fmtTok(896_200_000)).toBe('896.2M');
    expect(fmtTok(1_690_000_000)).toBe('1.69B');
    expect(fmtTok(null)).toBe(DASH);
  });

  it('writes tokens in the unit of their total', () => {
    expect(fmtTokIn(812_000, 420_000_000)).toBe('0.8M');
    expect(fmtTokIn(120_500_000, 420_000_000)).toBe('120.5M');
    expect(fmtTokIn(20_000, 420_000_000)).toBe('<0.1M');
    expect(fmtTokIn(0, 420_000_000)).toBe('0.0M');
    expect(fmtTokIn(300_000_000, 1_690_000_000)).toBe('0.30B');
    expect(fmtTokIn(400, 2_500)).toBe('0.4K');
    expect(fmtTokIn(400, 900)).toBe('400');
  });

  it('writes limit windows as unit symbols', () => {
    expect(windowShort(300)).toBe('5h');
    expect(windowShort(10080)).toBe('7d');
    expect(windowShort(1440)).toBe('1d');
    expect(windowShort(30)).toBe('30m');
    expect(windowShort(90)).toBe('90m');
  });

  it('writes the time to a reset in its two largest units, as symbols in the table and in words for the hover', () => {
    const min = 60_000;
    expect(countdownShort((4 * 1440 + 17 * 60 + 10) * min)).toBe('4d 17h');
    expect(countdownShort((4 * 60 + 15) * min)).toBe('4h 15m');
    expect(countdownShort(5 * 60 * min)).toBe('5h 0m');
    expect(countdownShort(45 * min)).toBe('45m');
    expect(countdownShort(59.6 * min)).toBe('1h 0m');
    expect(countdownShort(1000)).toBe('1m');
    expect(countdown((4 * 60 + 15) * min, zh)).toBe('4 小时 15 分钟');
    expect(countdown((2 * 1440 + 4 * 60) * min, en)).toBe('2d 4h');
    expect(countdown(45 * min, en)).toBe('45 min');
  });

  it('writes round axis ticks without float noise', () => {
    expect(fmtTokTick(0.3 * 1e6)).toBe('300K');
    expect(fmtTokTick(2_500_000)).toBe('2.5M');
    expect(fmtUSDTick(150)).toBe('$150');
    expect(fmtUSDTick(2500)).toBe('$2.5K');
  });

  it('writes shares', () => {
    expect(fmtPct(237, 2600)).toBe('9%');
    expect(fmtPct(1, 400)).toBe('0.3%');
    expect(fmtPct(1, 0)).toBe(DASH);
  });
});

describe('roundShares', () => {
  it('adds up to exactly 100', () => {
    const s = roundShares([41.04, 34.96, 23.71, 0.29]);
    expect(s).toEqual([41, 35, 23.7, 0.3]);
    expect(Math.round(s.reduce((a, v) => a + v, 0) * 10)).toBe(1000);
    for (const v of [[1, 1, 1], [2, 2, 2, 1], [0.001, 5, 7]]) expect(Math.round(roundShares(v).reduce((a, x) => a + x, 0) * 10)).toBe(1000);
  });
  it('gives zeros for nothing', () => {
    expect(roundShares([0, 0])).toEqual([0, 0]);
  });
});

describe('durations', () => {
  it('keeps one decimal below ten seconds', () => {
    expect(fmtDuration(8_440, zh)).toBe('8.4 秒');
    expect(fmtDuration(9_960, en)).toBe('10.0 s');
  });
  it('rounds to whole seconds, then minutes and hours', () => {
    expect(fmtDuration(46_400, zh)).toBe('46 秒');
    expect(fmtDuration(72_000, zh)).toBe('72 秒');
    expect(fmtDuration(150_000, zh)).toBe('2 分 30 秒');
    expect(fmtDuration(120_000, en)).toBe('2 min');
    expect(fmtDuration(2 * 3600_000 + 5 * 60_000, zh)).toBe('2 时 5 分');
    expect(fmtDuration(3600_000, en)).toBe('1 h');
    expect(fmtDuration(null, zh)).toBe(DASH);
  });
  it('writes a span below one second in milliseconds', () => {
    expect(fmtLatency(32, zh)).toBe('32 毫秒');
    expect(fmtLatency(0, en)).toBe('0 ms');
    expect(fmtLatency(999.4, en)).toBe('999 ms');
    expect(fmtLatency(999.6, zh)).toBe('1.0 秒');
    expect(fmtLatency(1_240, zh)).toBe('1.2 秒');
    expect(fmtLatency(150_000, zh)).toBe('2 分 30 秒');
    expect(fmtLatency(null, zh)).toBe(DASH);
  });
  it('writes session spans in minutes', () => {
    expect(fmtSpan(18 * 60_000, zh)).toBe('18 分');
    expect(fmtSpan(95 * 60_000, en)).toBe('1 h 35 min');
    expect(fmtSpan(30_000, zh)).toBe('30 秒');
  });
});

describe('dates', () => {
  const ts = new Date(2026, 10, 18, 9, 5).getTime();
  it('writes a slot with both of its ends', () => {
    expect(fmtSlot(new Date(2026, 10, 18, 14, 0).getTime(), 3600_000, 'zh')).toBe('11月18日 14:00–15:00');
    expect(fmtSlot(new Date(2026, 10, 18, 23, 45).getTime(), 900_000, 'en')).toBe('Nov 18 23:45–00:00');
  });
  it('formats days per language', () => {
    expect(fmtDay(ts, 'zh')).toBe('11月18日');
    expect(fmtDay(ts, 'en')).toBe('Nov 18');
    expect(fmtDayWeek(ts, 'zh')).toBe('11月18日 周三');
    expect(fmtDayWeek(ts, 'en')).toBe('Wed, Nov 18');
    expect(fmtDayWeek(ts, 'zh-Hant')).toBe('11月18日 週三');
    expect(fmtDayWeek(ts, 'ja')).toBe('11月18日(水)');
    expect(fmtDayWeek(ts, 'ko')).toBe('11월 18일 (수)');
    expect(fmtFullDayWeek(ts, 'ja')).toBe('2026年11月18日(水)');
    expect(fmtFullDayWeek(ts, 'ko')).toBe('2026년 11월 18일 (수)');
    expect(fmtTime(ts)).toBe('09:05');
  });
});

describe('duration ticks', () => {
  it('writes one unit when the tick is whole, two when it is not', () => {
    expect(fmtDurationTick(0, zh)).toBe('0 秒');
    expect(fmtDurationTick(45_000, zh)).toBe('45 秒');
    expect(fmtDurationTick(120_000, zh)).toBe('2 分');
    expect(fmtDurationTick(90_000, en)).toBe('1 min 30 s');
    expect(fmtDurationTick(7_200_000, en)).toBe('2 h');
  });
});
