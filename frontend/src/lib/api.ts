import { ENV } from '@/constants/env';
import { supabase } from '@/lib/supabase';
import type { BackendMeProfile } from '@/types/kostly';

export type ApiErrorKind = 'unauthorized' | 'http' | 'network' | 'parse';

export interface BackendErrorPayload {
  error?: {
    code?: string;
    message?: string;
    details?: Record<string, string>;
  };
}

export class ApiError extends Error {
  readonly kind: ApiErrorKind;
  readonly status: number;
  readonly code: string;
  readonly details?: Record<string, string>;

  constructor(params: {
    kind: ApiErrorKind;
    status: number;
    code: string;
    message: string;
    details?: Record<string, string>;
  }) {
    super(params.message);
    this.name = 'ApiError';
    this.kind = params.kind;
    this.status = params.status;
    this.code = params.code;
    this.details = params.details;
  }
}

export interface ApiRequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
  body?: unknown;
  headers?: Record<string, string>;
  signal?: AbortSignal;
  requiresAuth?: boolean;
}

function buildUrl(path: string): string {
  const base = ENV.apiBaseUrl.replace(/\/+$/, '');
  const cleanPath = path.replace(/^\/+/, '');
  return `${base}/${cleanPath}`;
}

function safeParseJson(raw: string): unknown {
  if (!raw.trim()) return null;
  return JSON.parse(raw) as unknown;
}

export async function apiRequest<T>(
  path: string,
  options: ApiRequestOptions = {}
): Promise<T> {
  const {
    method = 'GET',
    body,
    headers: customHeaders = {},
    signal,
    requiresAuth = true,
  } = options;

  const headers: Record<string, string> = {
    Accept: 'application/json',
    ...customHeaders,
  };

  if (requiresAuth) {
    const { data, error } = await supabase.auth.getSession();
    const accessToken = data.session?.access_token;
    if (error || !accessToken) {
      throw new ApiError({
        kind: 'unauthorized',
        status: 401,
        code: 'AUTH_REQUIRED',
        message: 'Sesi autentikasi tidak ditemukan.',
      });
    }
    headers.Authorization = `Bearer ${accessToken}`;
  }

  let serializedBody: string | undefined;
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    serializedBody = typeof body === 'string' ? body : JSON.stringify(body);
  }

  let res: Response;
  try {
    res = await fetch(buildUrl(path), {
      method,
      headers,
      body: serializedBody,
      signal,
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') {
      throw err;
    }
    throw new ApiError({
      kind: 'network',
      status: 0,
      code: 'NETWORK_ERROR',
      message: 'Gagal terhubung ke server API.',
    });
  }

  let rawText = '';
  try {
    rawText = await res.text();
  } catch {
    throw new ApiError({
      kind: 'network',
      status: res.status,
      code: 'NETWORK_ERROR',
      message: 'Gagal membaca respons dari server.',
    });
  }

  let parsed: unknown = null;
  if (rawText.trim()) {
    try {
      parsed = safeParseJson(rawText);
    } catch {
      throw new ApiError({
        kind: res.status === 401 ? 'unauthorized' : 'parse',
        status: res.status,
        code: res.status === 401 ? 'AUTH_REQUIRED' : 'INVALID_RESPONSE',
        message: 'Format respons server tidak valid.',
      });
    }
  }

  if (!res.ok) {
    const errObj = (parsed as BackendErrorPayload | null)?.error;
    const isUnauthorized = res.status === 401;
    throw new ApiError({
      kind: isUnauthorized ? 'unauthorized' : 'http',
      status: res.status,
      code: errObj?.code ?? (isUnauthorized ? 'AUTH_REQUIRED' : 'HTTP_ERROR'),
      message: errObj?.message ?? `Permintaan gagal dengan status ${res.status}.`,
      details: errObj?.details,
    });
  }

  if (!parsed || typeof parsed !== 'object' || !('data' in parsed)) {
    throw new ApiError({
      kind: 'parse',
      status: res.status,
      code: 'INVALID_RESPONSE',
      message: 'Respons server tidak memiliki field data.',
    });
  }

  return (parsed as { data: T }).data;
}

export function getMe(signal?: AbortSignal): Promise<BackendMeProfile> {
  return apiRequest<BackendMeProfile>('/me', {
    method: 'GET',
    signal,
    requiresAuth: true,
  });
}
