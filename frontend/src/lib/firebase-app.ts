import { getApp, getApps, initializeApp, type FirebaseApp, type FirebaseOptions } from 'firebase/app';
import { AuthErrorCodes } from 'firebase/auth';

import { ENV } from '@/constants/env';

const REQUIRED_FIREBASE_ENV_KEYS = [
  ['apiKey', 'EXPO_PUBLIC_FIREBASE_API_KEY'],
  ['authDomain', 'EXPO_PUBLIC_FIREBASE_AUTH_DOMAIN'],
  ['projectId', 'EXPO_PUBLIC_FIREBASE_PROJECT_ID'],
  ['storageBucket', 'EXPO_PUBLIC_FIREBASE_STORAGE_BUCKET'],
  ['messagingSenderId', 'EXPO_PUBLIC_FIREBASE_MESSAGING_SENDER_ID'],
  ['appId', 'EXPO_PUBLIC_FIREBASE_APP_ID'],
] as const;

function buildValidatedFirebaseConfig(): FirebaseOptions {
  const missing = REQUIRED_FIREBASE_ENV_KEYS.filter(
    ([field]) => !ENV.firebase[field].trim()
  ).map(([, envName]) => envName);

  if (missing.length > 0) {
    throw new Error(
      `Missing required Firebase environment variables: ${missing.join(', ')}. ` +
        'Copy .env.example to .env.local and fill in your Firebase project values.'
    );
  }

  return {
    apiKey: ENV.firebase.apiKey,
    authDomain: ENV.firebase.authDomain,
    projectId: ENV.firebase.projectId,
    storageBucket: ENV.firebase.storageBucket,
    messagingSenderId: ENV.firebase.messagingSenderId,
    appId: ENV.firebase.appId,
  };
}

/**
 * Returns the singleton FirebaseApp instance, validating required
 * EXPO_PUBLIC_FIREBASE_* variables before initialization.
 */
export function getFirebaseApp(): FirebaseApp {
  if (getApps().length > 0) {
    return getApp();
  }
  return initializeApp(buildValidatedFirebaseConfig());
}

export function isAuthAlreadyInitializedError(err: unknown): boolean {
  return (
    typeof err === 'object' &&
    err !== null &&
    'code' in err &&
    (err as { code?: unknown }).code === AuthErrorCodes.ALREADY_INITIALIZED
  );
}
