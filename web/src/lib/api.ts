export const API_BASE =
  typeof window !== 'undefined' && window.location.origin && !window.location.origin.includes(':3000')
    ? `${window.location.origin}/api/v1`
    : 'http://localhost:8080/api/v1';

const REQUEST_TIMEOUT_MS = 30_000;

// Secure in-memory access token storage (protects against XSS localStorage theft)
let inMemoryAccessToken: string | null = null;

export function getAccessToken(): string | null {
  return inMemoryAccessToken;
}

export function getRefreshToken(): string | null {
  // Refresh token is maintained securely in an httpOnly SameSite cookie by the browser
  return null;
}

export function setTokens(accessToken: string, _refreshToken?: string): void {
  inMemoryAccessToken = accessToken;

  // Clean up any legacy or deprecated tokens from localStorage to prevent XSS exfiltration
  if (typeof window !== 'undefined' && window.localStorage) {
    try {
      localStorage.removeItem('sentrix_access_token');
      localStorage.removeItem('sentrix_refresh_token');
    } catch {
      // Ignore storage errors in restricted contexts
    }
  }
}

export function clearTokens(): void {
  inMemoryAccessToken = null;

  if (typeof window !== 'undefined' && window.localStorage) {
    try {
      localStorage.removeItem('sentrix_access_token');
      localStorage.removeItem('sentrix_refresh_token');
    } catch {
      // Ignore
    }
  }
}

let activeRefreshPromise: Promise<boolean> | null = null;
let sessionVersion = 0;
let logoutPromise: Promise<void> | null = null;
let signedOut = false;

export async function endSession(): Promise<void> {
  if (logoutPromise) return logoutPromise;

  sessionVersion++;
  signedOut = true;
  clearTokens();
  logoutPromise = (async () => {
    // Settle any cookie rotation before asking the server to revoke the session.
    await activeRefreshPromise;
    await publicFetch('/auth/logout', { method: 'POST', body: '{}' });
  })().finally(() => {
    logoutPromise = null;
  });
  return logoutPromise;
}

export async function startSession<T extends { access_token: string }>(body: unknown): Promise<T> {
  await logoutPromise?.catch(() => undefined);
  await activeRefreshPromise;
  const version = sessionVersion;
  const response = await publicFetch<T>('/auth/login', {
    method: 'POST',
    body: JSON.stringify(body),
  });
  if (version !== sessionVersion) throw new Error('Sign-in was superseded');
  sessionVersion++;
  signedOut = false;
  setTokens(response.access_token);
  return response;
}

export async function refreshSession(): Promise<boolean> {
  if (signedOut) return false;
  if (activeRefreshPromise) {
    return activeRefreshPromise;
  }

  const version = sessionVersion;
  activeRefreshPromise = (async () => {
    try {
      const res = await fetch(`${API_BASE}/auth/refresh`, {
        method: 'POST',
        signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
        credentials: 'include',
        headers: {
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({}),
      });

      if (version !== sessionVersion) return false;
      if (!res.ok) {
        clearTokens();
        return false;
      }

      const data = await res.json();
      if (version !== sessionVersion) return false;
      if (data?.access_token) {
        setTokens(data.access_token, data.refresh_token);
        return true;
      }

      clearTokens();
      return false;
    } catch {
      return false;
    } finally {
      activeRefreshPromise = null;
    }
  })();

  return activeRefreshPromise;
}

/** Error carrying the HTTP status and the server's message / error code. */
export class ApiError extends Error {
  status: number;
  code?: string;

  constructor(status: number, message: string, code?: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

async function apiError(res: Response): Promise<ApiError> {
  let message = `API error: ${res.status}`;
  let code: string | undefined;
  try {
    const text = (await res.text()).trim();
    if (text) {
      try {
        const body = JSON.parse(text);
        code = typeof body.error === 'string' ? body.error : body.error?.code ?? body.code;
        message = body.message ?? body.error?.message ?? (typeof body.error === 'string' ? body.error : message);
      } catch {
        message = text.slice(0, 300);
      }
    }
  } catch {
    // keep the generic message
  }
  return new ApiError(res.status, message, code);
}

export async function publicFetch<T>(
  path: string,
  options: RequestInit = {}
): Promise<T> {
  const headers = new Headers(options.headers);

  if (options.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }

  const res = await fetch(`${API_BASE}${path}`, {
    ...options,
    signal: requestSignal(options.signal),
    credentials: 'include',
    headers,
  });

  if (!res.ok) {
    throw await apiError(res);
  }

  if (res.status === 204) {
    return undefined as T;
  }

  return res.json();
}

export async function apiFetch<T>(
  path: string,
  options: RequestInit = {}
): Promise<T> {
  const headers = new Headers(options.headers);
  const signal = requestSignal(options.signal);

  const version = sessionVersion;
  let accessToken = getAccessToken();

  if (accessToken) {
    headers.set('Authorization', `Bearer ${accessToken}`);
  }

  if (options.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }

  let res = await fetch(`${API_BASE}${path}`, {
    ...options,
    signal,
    credentials: 'include',
    headers,
  });

  if (res.status === 401 && version === sessionVersion) {
    const refreshed = await refreshSession();

    if (refreshed && version === sessionVersion) {
      accessToken = getAccessToken();
      if (accessToken) {
        headers.set('Authorization', `Bearer ${accessToken}`);
      }

      res = await fetch(`${API_BASE}${path}`, {
        ...options,
        signal,
        credentials: 'include',
        headers,
      });
    }
  }

  if (!res.ok) {
    throw await apiError(res);
  }

  if (res.status === 204) {
    return undefined as T;
  }

  return res.json();
}

function requestSignal(signal?: AbortSignal | null): AbortSignal {
  const timeout = AbortSignal.timeout(REQUEST_TIMEOUT_MS);
  return signal ? AbortSignal.any([signal, timeout]) : timeout;
}

export async function fetchJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  return apiFetch<T>(path, {
    method: 'GET',
    signal,
  });
}

export async function mutateJSON<T>(
  path: string,
  method: 'POST' | 'PUT' | 'PATCH' | 'DELETE',
  body?: unknown
): Promise<T> {
  return apiFetch<T>(path, {
    method,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}
