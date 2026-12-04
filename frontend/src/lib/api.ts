import { Platform } from 'react-native';

import { ENV } from '@/constants/env';
import { firebaseAuth } from '@/lib/firebase';
import type { BackendMeProfile, FacilityItem, UserRole } from '@/types/kostly';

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
  forceRefreshToken?: boolean;
}

export interface ProvisionProfilePayload {
  role: UserRole;
  full_name: string;
}

export interface UpdateMePayload {
  full_name?: string;
  phone?: string | null;
}

export interface AvatarUploadInput {
  uri: string;
  fileName?: string | null;
  mimeType?: string | null;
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
    forceRefreshToken = false,
  } = options;

  const headers: Record<string, string> = {
    Accept: 'application/json',
    ...customHeaders,
  };

  if (requiresAuth) {
    const currentUser = firebaseAuth.currentUser;
    if (!currentUser) {
      throw new ApiError({
        kind: 'unauthorized',
        status: 401,
        code: 'AUTH_REQUIRED',
        message: 'Sesi autentikasi tidak ditemukan.',
      });
    }

    let idToken: string;
    try {
      idToken = await currentUser.getIdToken(forceRefreshToken);
    } catch (err) {
      const code =
        typeof err === 'object' && err !== null && 'code' in err
          ? String((err as { code?: unknown }).code)
          : '';
      if (code === 'auth/network-request-failed') {
        throw new ApiError({
          kind: 'network',
          status: 0,
          code: 'NETWORK_ERROR',
          message: 'Gagal terhubung ke Firebase untuk menyegarkan sesi.',
        });
      }
      throw new ApiError({
        kind: 'unauthorized',
        status: 401,
        code: 'AUTH_REQUIRED',
        message: 'Sesi autentikasi tidak valid atau kedaluwarsa.',
      });
    }

    if (!idToken) {
      throw new ApiError({
        kind: 'unauthorized',
        status: 401,
        code: 'AUTH_REQUIRED',
        message: 'Token autentikasi tidak tersedia.',
      });
    }
    headers.Authorization = `Bearer ${idToken}`;
  }

  let requestBody: BodyInit | undefined;
  if (body !== undefined) {
    if (typeof FormData !== 'undefined' && body instanceof FormData) {
      requestBody = body;
    } else {
      headers['Content-Type'] = 'application/json';
      requestBody = typeof body === 'string' ? body : JSON.stringify(body);
    }
  }

  let res: Response;
  try {
    res = await fetch(buildUrl(path), {
      method,
      headers,
      body: requestBody,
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

  // If the backend rejects with 401 and we used a cached token, retry once with a
  // force-refreshed Firebase ID Token to recover cleanly from mid-flight expiration.
  if (res.status === 401 && requiresAuth && !forceRefreshToken && firebaseAuth.currentUser) {
    return apiRequest<T>(path, {
      ...options,
      forceRefreshToken: true,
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

  if (res.status === 204 && !rawText.trim()) {
    return undefined as T;
  }

  let parsed: unknown = null;
  if (rawText.trim()) {
    try {
      parsed = safeParseJson(rawText);
    } catch {
      if (!res.ok) {
        const isUnauthorized = res.status === 401;
        throw new ApiError({
          kind: isUnauthorized ? 'unauthorized' : 'http',
          status: res.status,
          code: isUnauthorized
            ? 'AUTH_REQUIRED'
            : res.status === 404
              ? 'RESOURCE_NOT_FOUND'
              : 'HTTP_ERROR',
          message:
            res.status === 404
              ? 'Endpoint server tidak ditemukan (404). Pastikan backend terbaru sedang berjalan.'
              : `Permintaan gagal dengan status ${res.status}.`,
        });
      }
      throw new ApiError({
        kind: 'parse',
        status: res.status,
        code: 'INVALID_RESPONSE',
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

export function provisionProfile(
  payload: ProvisionProfilePayload,
  signal?: AbortSignal
): Promise<BackendMeProfile> {
  return apiRequest<BackendMeProfile>('/auth/provision', {
    method: 'POST',
    body: payload,
    signal,
    requiresAuth: true,
    forceRefreshToken: true,
  });
}

export function updateMe(
  payload: UpdateMePayload,
  signal?: AbortSignal
): Promise<BackendMeProfile> {
  return apiRequest<BackendMeProfile>('/me', {
    method: 'PATCH',
    body: payload,
    signal,
    requiresAuth: true,
  });
}

export async function uploadAvatar(
  input: AvatarUploadInput,
  signal?: AbortSignal
): Promise<BackendMeProfile> {
  const formData = new FormData();
  const safeName = input.fileName?.trim() || 'avatar.jpg';
  const safeType = input.mimeType?.trim() || 'image/jpeg';

  if (Platform.OS === 'web') {
    const fileResponse = await fetch(input.uri);
    const blob = await fileResponse.blob();
    formData.append('avatar', blob, safeName);
  } else {
    formData.append('avatar', {
      uri: input.uri,
      name: safeName,
      type: safeType,
    } as unknown as Blob);
  }

  return apiRequest<BackendMeProfile>('/me/avatar', {
    method: 'POST',
    body: formData,
    signal,
    requiresAuth: true,
  });
}

export function deleteAvatar(signal?: AbortSignal): Promise<BackendMeProfile> {
  return apiRequest<BackendMeProfile>('/me/avatar', {
    method: 'DELETE',
    signal,
    requiresAuth: true,
  });
}

export function getFacilities(signal?: AbortSignal): Promise<FacilityItem[]> {
  return apiRequest<FacilityItem[]>('/facilities', {
    method: 'GET',
    signal,
    requiresAuth: true,
  });
}
