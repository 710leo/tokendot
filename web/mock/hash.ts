// A stable seed from a string (FNV-1a). Its own module so that the mock's
// helpers can draw stable numbers without importing the store.
export function hash(s: string): number {
  let h = 2166136261;
  for (let i = 0; i < s.length; i++) h = Math.imul(h ^ s.charCodeAt(i), 16777619);
  return h >>> 0;
}
