import { describe, expect, it } from 'vitest';
import type { AgentOverview } from './api-types';
import { comparable, daysBefore, earliestData, previousFrom } from './compare';

const agent = (name: AgentOverview['agent'], first_ts: number): AgentOverview => ({
  agent: name, first_ts, files: 1, missing_files: 0, file_errors: 0, sessions: 1, requests: 1, last_ts: first_ts + 1,
});

describe('earliestData', () => {
  const agents = [agent('claude-code', 5000), agent('codex', 3000)];
  it('takes the earliest first_ts among all agents', () => {
    expect(earliestData(agents)).toBe(3000);
  });
  it('takes only the filtered agent', () => {
    expect(earliestData(agents, 'claude-code')).toBe(5000);
  });
  it('ignores agents that hold nothing', () => {
    expect(earliestData([agent('claude-code', 0), agent('codex', 7000)])).toBe(7000);
    expect(earliestData([agent('claude-code', 0)], 'claude-code')).toBeNull();
  });
  it('is null when nothing is known', () => {
    expect(earliestData(undefined)).toBeNull();
    expect(earliestData([])).toBeNull();
    expect(earliestData(agents, 'codex')).toBe(3000);
  });
});

describe('comparable', () => {
  it('needs the previous period to start at or after the earliest data', () => {
    const from = new Date(2026, 10, 1).getTime(), to = new Date(2026, 10, 8).getTime();
    const prev = previousFrom(from, to);
    expect(prev).toBe(from - (to - from));
    expect(comparable(prev, prev)).toBe(true);
    expect(comparable(prev, prev - 1)).toBe(true);
    expect(comparable(prev, prev + 1)).toBe(false);
  });
  it('allows the comparison when the earliest data is unknown', () => {
    expect(comparable(0, null)).toBe(true);
  });
  it('steps back calendar days for the tray baseline', () => {
    expect(daysBefore(new Date(2026, 10, 19).getTime(), 7)).toBe(new Date(2026, 10, 12).getTime());
  });
});
