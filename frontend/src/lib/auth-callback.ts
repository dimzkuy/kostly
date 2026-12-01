import { Platform } from 'react-native';

import { supabase } from '@/lib/supabase';

export interface AuthCallbackResult {
  handled: boolean;
  isRecovery: boolean;
  error?: string;
}

const processedCallbacks = new Map<string, AuthCallbackResult>();
const inFlightCallbacks = new Map<string, Promise<AuthCallbackResult>>();

function parseUrlParams(rawUrl: string): URLSearchParams {
  const merged = new URLSearchParams();
  const hashIndex = rawUrl.indexOf('#');
  const queryIndex = rawUrl.indexOf('?');

  if (queryIndex !== -1) {
    const queryEnd = hashIndex !== -1 && hashIndex > queryIndex ? hashIndex : rawUrl.length;
    const queryPart = rawUrl.slice(queryIndex + 1, queryEnd);
    new URLSearchParams(queryPart).forEach((val, key) => merged.set(key, val));
  }

  if (hashIndex !== -1) {
    const hashPart = rawUrl.slice(hashIndex + 1);
    new URLSearchParams(hashPart).forEach((val, key) => merged.set(key, val));
  }

  return merged;
}

export function hasAuthCallbackParams(rawUrl: string | null | undefined): boolean {
  if (!rawUrl) return false;
  const params = parseUrlParams(rawUrl);
  return Boolean(
    params.get('code') ||
      (params.get('access_token') && params.get('refresh_token')) ||
      params.get('error') ||
      params.get('error_description')
  );
}

/**
 * Processes Supabase Auth callback parameters (PKCE `code` or implicit
 * `access_token` + `refresh_token`) from a deep link URL on native platforms.
 * Deduplicates repeated calls for the same URL so single-use PKCE codes are
 * exchanged at most once.
 */
export async function handleNativeAuthCallbackUrl(
  rawUrl: string | null | undefined
): Promise<AuthCallbackResult> {
  if (Platform.OS === 'web' || !rawUrl) {
    return { handled: false, isRecovery: false };
  }

  const cached = processedCallbacks.get(rawUrl);
  if (cached) {
    return cached;
  }

  const pending = inFlightCallbacks.get(rawUrl);
  if (pending) {
    return pending;
  }

  const task = (async (): Promise<AuthCallbackResult> => {
    const params = parseUrlParams(rawUrl);
    const isRecovery = params.get('type') === 'recovery';

    const errorDesc = params.get('error_description') ?? params.get('error');
    if (errorDesc) {
      const res: AuthCallbackResult = {
        handled: true,
        isRecovery: false,
        error: 'Tautan tidak valid atau sudah kedaluwarsa.',
      };
      processedCallbacks.set(rawUrl, res);
      return res;
    }

    const code = params.get('code');
    if (code) {
      const { error } = await supabase.auth.exchangeCodeForSession(code);
      const res: AuthCallbackResult = error
        ? {
            handled: true,
            isRecovery: false,
            error: 'Tautan tidak valid atau sudah kedaluwarsa.',
          }
        : { handled: true, isRecovery };
      processedCallbacks.set(rawUrl, res);
      return res;
    }

    const accessToken = params.get('access_token');
    const refreshToken = params.get('refresh_token');
    if (accessToken && refreshToken) {
      const { error } = await supabase.auth.setSession({
        access_token: accessToken,
        refresh_token: refreshToken,
      });
      const res: AuthCallbackResult = error
        ? {
            handled: true,
            isRecovery: false,
            error: 'Tautan tidak valid atau sudah kedaluwarsa.',
          }
        : { handled: true, isRecovery };
      processedCallbacks.set(rawUrl, res);
      return res;
    }

    return { handled: false, isRecovery: false };
  })();

  inFlightCallbacks.set(rawUrl, task);
  try {
    return await task;
  } finally {
    inFlightCallbacks.delete(rawUrl);
  }
}
