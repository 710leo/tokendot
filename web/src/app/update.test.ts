import { describe, expect, it } from 'vitest';
import type { UpdateStatus } from '../lib/api-types';
import type { ShellUpdate } from './shellBridge';
import { localizedHighlights, newRelease, reviewAction, updateView, type UpdateView } from './updateView';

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

describe('reviewing an update', () => {
  const version = '0.1.1';
  const view: UpdateView = { kind: 'update', version, url };
  it('waits for a summary, but allows explicit confirmation after a missing or unavailable summary', () => {
    expect(reviewAction(view, version, undefined)).toBe('loading');
    for (const state of ['ok', 'missing', 'unavailable'] as const) {
      expect(reviewAction(view, version, { version, state })).toBe('install');
    }
  });

  it('cannot confirm a changed offer, disabled check or another version’s release notes', () => {
    for (const state of ['changed', 'disabled'] as const) {
      expect(reviewAction(view, version, { version, state })).toBe('changed');
    }
    expect(reviewAction(view, version, { version: '0.1.2', state: 'ok' })).toBe('changed');
    expect(reviewAction({ ...view, kind: 'ready', version: '0.1.2' }, version, undefined)).toBe('changed');
  });

  it('only offers a restart for a matching, ready package and never installs on an unsupported platform', () => {
    expect(reviewAction({ ...view, kind: 'ready' }, version, undefined)).toBe('restart');
    expect(reviewAction({ ...view, kind: 'downloading', progress: 0.45 }, version, undefined)).toBe('busy');
    expect(reviewAction({ ...view, kind: 'link' }, version, { version, state: 'ok' })).toBe('external');
    expect(reviewAction({ ...view, kind: 'failed', error: 'offline' }, version, undefined)).toBe('external');
    const active = updateView({ state: 'available', current: '0.1.0', latest: version, url, auto_download: true, checked_at: 1 },
      { state: 'ready', supported: true, version: '0.1.2', progress: null, error: null });
    expect(active?.url).toBe('https://github.com/710leo/tokendot/releases/tag/v0.1.2');
  });

  it('falls back by language and treats highlights as plain text', () => {
    const translations = { en: ['<b>plain text</b>'], zh: ['简体'], ko: ['한국어'] };
    expect(localizedHighlights(translations, 'zh-Hant')).toEqual({ language: 'zh', items: ['简体'] });
    expect(localizedHighlights(translations, 'ko')?.language).toBe('ko');
    expect(localizedHighlights(translations, 'ja')).toEqual({ language: 'en', items: ['<b>plain text</b>'] });
    expect(localizedHighlights({ zh: [] }, 'zh-Hant')).toBeNull();
    expect(localizedHighlights(null, 'ja')).toBeNull();
  });
});
