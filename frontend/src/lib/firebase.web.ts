import type { FirebaseApp } from 'firebase/app';
import {
  browserLocalPersistence,
  getAuth,
  initializeAuth,
  inMemoryPersistence,
  type Auth,
} from 'firebase/auth';

import { getFirebaseApp, isAuthAlreadyInitializedError } from '@/lib/firebase-app';

let authInstance: Auth | null = null;

function createWebAuth(app: FirebaseApp): Auth {
  const isBrowser = typeof window !== 'undefined';
  const persistence = isBrowser ? browserLocalPersistence : inMemoryPersistence;

  try {
    return initializeAuth(app, { persistence });
  } catch (err) {
    if (isAuthAlreadyInitializedError(err)) {
      return getAuth(app);
    }
    throw err;
  }
}

export function getFirebaseAuth(): Auth {
  if (!authInstance) {
    authInstance = createWebAuth(getFirebaseApp());
  }
  return authInstance;
}

export const firebaseApp: FirebaseApp = getFirebaseApp();
export const firebaseAuth: Auth = getFirebaseAuth();
