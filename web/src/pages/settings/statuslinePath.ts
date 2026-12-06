// The status line snapshot path as the settings page checks it and writes it
// into the shell snippet.

/**
 * Whether a snapshot path has a shape some system's core accepts: empty, or
 * starting with "~/", "~\", "/", "\\" (a network share), or a drive letter,
 * ":" and a slash or backslash. The page does not know which system the core
 * runs on, so it only checks the shape; the core applies its own system's
 * rule on save and answers 400 for a path it cannot use.
 */
export function validStatuslinePath(v: string): boolean {
  return v === '' || /^(~[\\/]|\/|\\\\|[A-Za-z]:[\\/])/.test(v);
}

/**
 * Quotes the path for the shell snippet, keeping a leading "~/" outside the
 * quotes so it still expands. A leading "~\" (accepted by a core on Windows)
 * is written as "~/" with forward slashes: the script runs in Git Bash or
 * MSYS2, where "~\" would not expand.
 */
export function shellPath(p: string): string {
  const quote = (s: string) => (/^[\w./-]*$/.test(s) ? s : `"${s.replace(/(["\\$`])/g, '\\$1')}"`);
  if (p.startsWith('~\\')) return '~/' + quote(p.slice(2).replace(/\\/g, '/'));
  return p.startsWith('~/') ? '~/' + quote(p.slice(2)) : quote(p);
}
