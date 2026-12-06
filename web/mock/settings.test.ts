import { describe, expect, it } from 'vitest';
import { validStatuslinePath } from '../src/pages/settings/statuslinePath';
import { putSettings, settings } from './settings';

describe('putSettings', () => {
  it('accepts the status line paths the settings page lets through, and no others', () => {
    const paths = ['', '/tmp/sl.json', '/c/work/sl.json', '~/sl.json', '~\\sl.json', 'C:\\sl.json', 'c:/sl.json', '\\\\server\\share\\sl.json',
      'sl.json', './sl.json', '~', '~sl.json', 'C:sl.json', '\\sl.json'];
    for (const v of paths) expect(putSettings({ claude_statusline_file: v }) === null, v).toBe(validStatuslinePath(v));
    settings.delete('claude_statusline_file');
  });
});
