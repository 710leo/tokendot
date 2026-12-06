import { describe, expect, it } from 'vitest';
import type { UpdateStatus } from '../lib/api-types';
import { newRelease } from './update';

const url = 'https://github.com/710leo/tokendot/releases/tag/v0.1.1';

describe('newRelease', () => {
  it('points at the release only when it is newer', () => {
    const base: UpdateStatus = { state: 'current', current: '0.1.0', latest: '0.1.1', url, checked_at: 1 };
    expect(newRelease({ ...base, state: 'available' })).toEqual({ version: '0.1.1', url });
    expect(newRelease(base)).toBeNull();
    expect(newRelease({ state: 'unknown', current: 'dev', checked_at: 0 })).toBeNull();
    expect(newRelease({ state: 'disabled', current: '0.1.0', checked_at: 0 })).toBeNull();
    expect(newRelease(undefined)).toBeNull();
  });

  it('shows nothing without a version and a page to open', () => {
    expect(newRelease({ state: 'available', current: '0.1.0', url, checked_at: 1 })).toBeNull();
    expect(newRelease({ state: 'available', current: '0.1.0', latest: '0.1.1', checked_at: 1 })).toBeNull();
  });
});
