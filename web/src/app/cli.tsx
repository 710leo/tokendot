import { createContext, useContext, type ReactNode } from 'react';
import { apiGet } from '../lib/api';
import type { CLIStatus } from '../lib/api-types';
import { useResource, type Resource } from './useResource';

const Ctx = createContext<Resource<CLIStatus> | null>(null);

// All copy buttons on a page share one lookup. The paths must already be
// available when the user clicks so the clipboard write keeps its user gesture.
export function CLIProvider({ active, children }: { active: boolean; children: ReactNode }) {
  const res = useResource<CLIStatus>(active ? 'cli' : null, s => apiGet('/cli', undefined, s), { live: false });
  return <Ctx.Provider value={res}>{children}</Ctx.Provider>;
}

export function useCLI(): Resource<CLIStatus> {
  const res = useContext(Ctx);
  if (!res) throw new Error('useCLI outside CLIProvider');
  return res;
}
