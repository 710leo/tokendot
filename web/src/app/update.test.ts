import { describe, expect, it } from 'vitest';
import type { UpdateStatus } from '../lib/api-types';
import type { ShellUpdate } from './shellBridge';
import { newRelease, updateView } from './update';

const url = 'https://github.com/710leo/tokendot/releases/tag/v0.1.1';

describe('newRelease', () => {
  it('points at the release only when it is newer', () => {
    const base: UpdateStatus = { state: 'current', current: '0.1.0', latest: '0.1.1', url, checked_at: 1, auto_download: false };
    expect(newRelease({ ...base, state: 'available' })).toEqual({ version: '0.1.1', url });
    expect(newRelease(base)).toBeNull();
    expect(newRelease({ state: 'unknown', current: 'dev', checked_at: 0, auto_download: false })).toBeNull();
    expect(newRelease({ state: 'disabled', current: '0.1.0', checked_at: 0, auto_download: false })).toBeNull();
    expect(newRelease(undefined)).toBeNull();
  });

  it('shows nothing without a version and a page to open', () => {
    expect(newRelease({ state: 'available', current: '0.1.0', url, checked_at: 1, auto_download: false })).toBeNull();
    expect(newRelease({ state: 'available', current: '0.1.0', latest: '0.1.1', checked_at: 1, auto_download: false })).toBeNull();
  });
});

describe('updateView', () => {
  const available: UpdateStatus = { state: 'available', current: '0.1.0', latest: '0.1.1', url, checked_at: 1, auto_download: false };
  const sh = (s: Partial<ShellUpdate>): ShellUpdate => ({ supported: true, state: 'idle', version: null, progress: null, error: null, ...s });

  it('shows nothing without a newer release', () => {
    expect(updateView({ ...available, state: 'current' }, sh({ state: 'ready', version: '0.1.1' }))).toBeNull();
    expect(updateView(undefined, sh({}))).toBeNull();
  });

  it('links to the release page when the install cannot update itself', () => {
    expect(updateView(available, null)).toEqual({ kind: 'link', version: '0.1.1', url });
    expect(updateView(available, sh({ supported: false }))).toEqual({ kind: 'link', version: '0.1.1', url });
  });

  it('follows the download', () => {
    expect(updateView(available, sh({}))).toEqual({ kind: 'update', version: '0.1.1', url });
    expect(updateView(available, sh({ state: 'downloading', version: '0.1.1', progress: 0.42 }))).toEqual({ kind: 'downloading', version: '0.1.1', url, progress: 0.42 });
    expect(updateView(available, sh({ state: 'ready', version: '0.1.1' }))).toEqual({ kind: 'ready', version: '0.1.1', url });
    expect(updateView(available, sh({ state: 'installing', version: '0.1.1' }))).toEqual({ kind: 'installing', version: '0.1.1', url });
    expect(updateView(available, sh({ state: 'failed', error: 'offline' }))).toEqual({ kind: 'failed', version: '0.1.1', url, error: 'offline' });
  });

  it('names the version the shell is downloading, which may be newer than the last check', () => {
    expect(updateView(available, sh({ state: 'downloading', version: '0.1.2' }))).toMatchObject({ version: '0.1.2' });
  });
});
