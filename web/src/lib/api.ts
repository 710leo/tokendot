// Same-origin access to the Go core's HTTP API. The server sets an auth
// cookie when the page is opened through the link it prints; every request
// carries it.

export const API_BASE = '/api/v1';

export class ApiFailure extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
  }
}

type Listener = () => void;
const unauthorizedListeners = new Set<Listener>();

/** Called once any request comes back 401: the page needs a fresh token link. */
export function onUnauthorized(fn: Listener): () => void {
  unauthorizedListeners.add(fn);
  return () => unauthorizedListeners.delete(fn);
}

export type Params = Record<string, string | number | undefined | null>;

export function apiUrl(path: string, params?: Params): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params ?? {})) {
    if (v === undefined || v === null || v === '') continue;
    q.set(k, String(v));
  }
  const s = q.toString();
  return API_BASE + path + (s ? '?' + s : '');
}

export function apiGet<T>(path: string, params?: Params, signal?: AbortSignal): Promise<T> {
  return request<T>(apiUrl(path, params), { credentials: 'same-origin', signal, headers: { Accept: 'application/json' } });
}

/** A JSON write. The browser adds the Origin header the server checks on writes. */
export function apiSend<T>(method: 'POST' | 'PUT' | 'DELETE', path: string, body?: unknown, params?: Params): Promise<T> {
  return request<T>(apiUrl(path, params), {
    method,
    credentials: 'same-origin',
    headers: body === undefined ? { Accept: 'application/json' } : { Accept: 'application/json', 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}

export function apiPost<T>(path: string, body: unknown, params?: Params): Promise<T> {
  return apiSend<T>('POST', path, body, params);
}

async function request<T>(url: string, init: RequestInit): Promise<T> {
  let res: Response;
  try {
    res = await fetch(url, init);
  } catch (e) {
    if ((e as Error).name === 'AbortError') throw e;
    throw new ApiFailure(0, 'network', (e as Error).message || 'network error');
  }
  if (res.status === 401) {
    unauthorizedListeners.forEach(fn => fn());
    throw new ApiFailure(401, 'unauthorized', 'unauthorized');
  }
  if (!res.ok) {
    let code = 'http_' + res.status;
    let message = res.statusText || code;
    try {
      const body = (await res.json()) as { error?: { code?: string; message?: string } };
      if (body.error?.code) code = body.error.code;
      if (body.error?.message) message = body.error.message;
    } catch {
      // Not JSON; keep the status text.
    }
    throw new ApiFailure(res.status, code, message);
  }
  return (await res.json()) as T;
}
