import AsyncStorage from '@react-native-async-storage/async-storage';
import type { FirebaseApp } from 'firebase/app';
import * as firebaseAuthModule from 'firebase/auth';
import {
  getAuth,
  initializeAuth,
  type Auth,
  type Persistence,
} from 'firebase/auth';

import { getFirebaseApp, isAuthAlreadyInitializedError } from '@/lib/firebase-app';

type ReactNativeAuthExports = typeof firebaseAuthModule & {
  getReactNativePersistence?: (storage: typeof AsyncStorage) => Persistence;
};

let authInstance: Auth | null = null;

function createNativeAuth(app: FirebaseApp): Auth {
  const rnAuth = firebaseAuthModule as ReactNativeAuthExports;
  if (typeof rnAuth.getReactNativePersistence !== 'function') {
    throw new Error(
      'Firebase React Native persistence (getReactNativePersistence) is unavailable in the resolved firebase/auth bundle. ' +
        'Ensure Metro resolves the "react-native" export condition for @firebase/auth.'
    );
  }

  const persistence = rnAuth.getReactNativePersistence(AsyncStorage);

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
    authInstance = createNativeAuth(getFirebaseApp());
  }
  return authInstance;
}

export const firebaseApp: FirebaseApp = getFirebaseApp();
export const firebaseAuth: Auth = getFirebaseAuth();
