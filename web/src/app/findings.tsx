import { createContext, useContext, type ReactNode } from 'react';
import { apiGet } from '../lib/api';
import type { FindingsResult } from '../lib/api-types';
import { timeZone } from '../lib/time';
import { useResource, type Resource } from './useResource';

const Ctx = createContext<Resource<FindingsResult> | null>(null);

/**
 * One copy of GET /findings for the whole window: the navigation shows the
 * count of new findings on every page, and the findings page renders from the
 * same data, so a decision updates both at once.
 */
export function FindingsProvider({ children }: { children: ReactNode }) {
  const tz = timeZone();
  const res = useResource<FindingsResult>('findings:' + tz, s => apiGet('/findings', { tz }, s), { serial: true });
  return <Ctx.Provider value={res}>{children}</Ctx.Provider>;
}

export function useFindings(): Resource<FindingsResult> {
  const v = useContext(Ctx);
  if (!v) throw new Error('useFindings outside FindingsProvider');
  return v;
}
