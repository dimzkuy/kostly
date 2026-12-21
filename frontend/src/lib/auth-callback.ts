export interface FirebaseResetLinkParams {
  oobCode: string | null;
  mode: string | null;
  error?: string;
}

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

/**
 * Returns true if the URL carries Firebase password reset action parameters
 * (`oobCode` with optional `mode=resetPassword`) or an explicit auth error.
 */
export function hasAuthCallbackParams(rawUrl: string | null | undefined): boolean {
  if (!rawUrl) return false;
  const params = parseUrlParams(rawUrl);
  const oobCode = params.get('oobCode')?.trim();
  const mode = params.get('mode')?.trim();
  if (oobCode && (!mode || mode === 'resetPassword')) {
    return true;
  }
  return Boolean(params.get('error') || params.get('error_description'));
}

export function extractFirebaseResetLinkParams(
  rawUrl: string | null | undefined
): FirebaseResetLinkParams {
  if (!rawUrl) {
    return { oobCode: null, mode: null };
  }
  const params = parseUrlParams(rawUrl);
  const errorDesc = params.get('error_description') ?? params.get('error');
  if (errorDesc) {
    return {
      oobCode: null,
      mode: params.get('mode')?.trim() ?? null,
      error: 'Tautan tidak valid atau sudah kedaluwarsa.',
    };
  }

  const mode = params.get('mode')?.trim() ?? null;
  const oobCode = params.get('oobCode')?.trim() || null;
  if (mode && mode !== 'resetPassword') {
    return {
      oobCode: null,
      mode,
      error: 'Tautan ini bukan tautan pemulihan kata sandi.',
    };
  }

  return { oobCode, mode };
}
