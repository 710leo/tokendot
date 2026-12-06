import { describe, expect, it } from 'vitest';
import { delta, type DeltaRule } from './delta';
import { makeT } from './i18n';

const t = makeT('zh');
const cost: DeltaRule = { polarity: false, kind: 'ratio' };
const errors: DeltaRule = { polarity: true, kind: 'ratio' };
const dur: DeltaRule = { polarity: true, kind: 'duration' };

describe('delta', () => {
  it('writes a signed percentage with one decimal', () => {
    expect(delta(105.6, 100, cost, t)).toEqual({ text: '+5.6%', tone: '' });
    expect(delta(90.8, 100, cost, t)).toEqual({ text: '−9.2%', tone: '' });
  });
  it('never colors cost and tokens', () => {
    expect(delta(500, 100, cost, t).tone).toBe('');
    expect(delta(50, 100, cost, t).tone).toBe('');
  });
  it('colors errors: up is bad, down is good', () => {
    expect(delta(120, 100, errors, t)).toEqual({ text: '+20.0%', tone: 'bad' });
    expect(delta(80, 100, errors, t)).toEqual({ text: '−20.0%', tone: 'good' });
  });
  it('writes ×N from tenfold up', () => {
    expect(delta(1000, 100, cost, t).text).toBe('×10');
    expect(delta(2349, 100, errors, t)).toEqual({ text: '×23', tone: 'bad' });
    expect(delta(999, 100, cost, t).text).toBe('+899.0%');
  });
  it('writes 新增 when the previous period is zero', () => {
    expect(delta(5, 0, errors, t)).toEqual({ text: '新增', tone: 'bad' });
    expect(delta(5, 0, cost, t)).toEqual({ text: '新增', tone: '' });
    expect(delta(0, 0, errors, t)).toEqual({ text: '持平', tone: '' });
  });
  it('writes 持平 when nothing changed', () => {
    expect(delta(100, 100, errors, t)).toEqual({ text: '持平', tone: '' });
  });
  it('dashes a missing current value', () => {
    expect(delta(null, 100, cost, t)).toEqual({ text: '–', tone: '' });
  });
  it('compares durations by the absolute difference', () => {
    expect(delta(38_300, 35_500, dur, t)).toEqual({ text: '+2.8 秒', tone: 'bad' });
    expect(delta(30_000, 42_000, dur, t)).toEqual({ text: '−12 秒', tone: 'good' });
    expect(delta(30_020, 30_000, dur, t)).toEqual({ text: '持平', tone: '' });
    expect(delta(30_000, null, dur, t)).toEqual({ text: '新增', tone: 'bad' });
  });
  it('compares rates in percentage points', () => {
    const rate: DeltaRule = { polarity: true, kind: 'points' };
    expect(delta(7.7, 6.5, rate, t)).toEqual({ text: '+1.2 个百分点', tone: 'bad' });
    expect(delta(5.0, 6.5, rate, t)).toEqual({ text: '−1.5 个百分点', tone: 'good' });
    expect(delta(6.52, 6.5, rate, t)).toEqual({ text: '持平', tone: '' });
    expect(delta(6.5, null, rate, t)).toEqual({ text: '–', tone: '' });
    expect(delta(7.7, 6.5, rate, makeT('en')).text).toBe('+1.2 pts');
  });
  it('colors a drop as bad where up is good', () => {
    const hit: DeltaRule = { polarity: true, upGood: true, kind: 'points' };
    expect(delta(96.1, 97.3, hit, t)).toEqual({ text: '−1.2 个百分点', tone: 'bad' });
    expect(delta(98.0, 97.3, hit, t).tone).toBe('good');
    expect(delta(120, 100, { polarity: true, upGood: true, kind: 'ratio' }, t).tone).toBe('good');
  });
  it('speaks English too', () => {
    const en = makeT('en');
    const rate: DeltaRule = { polarity: true, kind: 'points' };
    expect(delta(5, 0, cost, en)).toEqual({ text: 'new', tone: '' });
    expect(delta(100, 100, errors, en)).toEqual({ text: 'flat', tone: '' });
    expect(delta(38_300, 35_500, dur, en)).toEqual({ text: '+2.8 s', tone: 'bad' });
    expect(delta(30_000, 42_000, dur, en)).toEqual({ text: '−12 s', tone: 'good' });
    expect(delta(5.0, 6.5, rate, en)).toEqual({ text: '−1.5 pts', tone: 'good' });
  });
});
