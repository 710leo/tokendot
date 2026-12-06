import { describe, expect, it } from 'vitest';
import { shellPath, validStatuslinePath } from './statuslinePath';

// Shapes some system's core accepts: macOS and Linux take "/..." and "~/...";
// Windows also takes drive and UNC paths, "~\..." and Git Bash's "/c/...".
const ACCEPTED = ['', '/tmp/claude-statusline-last.json', '/c/work/sl.json', '~/sl.json', '~/.claude/sl.json', '~\\sl.json', '~\\.claude\\sl.json',
  'C:\\work\\sl.json', 'c:/work/sl.json', 'D:\\', '\\\\server\\share\\sl.json'];
const REFUSED = ['sl.json', './sl.json', '../sl.json', '~', '~sl.json', '~me/sl.json', 'C:sl.json', 'C:', '1:\\sl.json', '\\sl.json', '\\tmp\\sl.json'];

describe('validStatuslinePath', () => {
  it('accepts the shape of any path some system’s core accepts', () => {
    for (const v of ACCEPTED) expect(validStatuslinePath(v), v).toBe(true);
  });

  it('refuses relative paths and other shapes no core accepts', () => {
    for (const v of REFUSED) expect(validStatuslinePath(v), v).toBe(false);
  });
});

describe('shellPath', () => {
  it('leaves plain paths unquoted', () => {
    expect(shellPath('/tmp/claude-statusline-last.json')).toBe('/tmp/claude-statusline-last.json');
    expect(shellPath('/c/work/sl.json')).toBe('/c/work/sl.json');
  });

  it('keeps a leading ~/ outside the quotes so it expands', () => {
    expect(shellPath('~/sl.json')).toBe('~/sl.json');
    expect(shellPath('~/my sl.json')).toBe('~/"my sl.json"');
  });

  it('writes a leading ~\\ as ~/ with forward slashes, which Git Bash expands', () => {
    expect(shellPath('~\\sl.json')).toBe('~/sl.json');
    expect(shellPath('~\\.claude\\sl.json')).toBe('~/.claude/sl.json');
    expect(shellPath('~\\my dir\\sl.json')).toBe('~/"my dir/sl.json"');
  });

  it('quotes drive and UNC paths with their backslashes escaped', () => {
    expect(shellPath('C:\\work\\sl.json')).toBe('"C:\\\\work\\\\sl.json"');
    expect(shellPath('c:/work/sl.json')).toBe('"c:/work/sl.json"');
    expect(shellPath('\\\\server\\share\\sl.json')).toBe('"\\\\\\\\server\\\\share\\\\sl.json"');
  });

  it('escapes what is special inside double quotes', () => {
    expect(shellPath('/tmp/a "b" $c `d`.json')).toBe('"/tmp/a \\"b\\" \\$c \\`d\\`.json"');
  });
});
