import AsyncStorage from '@react-native-async-storage/async-storage';
import { Platform } from 'react-native';

const RECOVERY_MARKER_KEY = 'kostly.auth.password_recovery';
const FALLBACK_RECOVERY_TTL_MS = 60 * 60 * 1000; // 1 hour

interface RecoveryMarker {
  userId: string;
  expiresAt: number;
}

function isWebSSR(): boolean {
  return Platform.OS === 'web' && typeof window === 'undefined';
}

export async function setRecoveryMarker(
  userId: string,
  sessionExpiresAtSeconds?: number
): Promise<void> {
  if (isWebSSR() || !userId) return;

  const expiresAt =
    typeof sessionExpiresAtSeconds === 'number' && sessionExpiresAtSeconds > 0
      ? sessionExpiresAtSeconds * 1000
      : Date.now() + FALLBACK_RECOVERY_TTL_MS;

  const payload: RecoveryMarker = { userId, expiresAt };
  try {
    await AsyncStorage.setItem(RECOVERY_MARKER_KEY, JSON.stringify(payload));
  } catch {
    // Ignore storage write failures; in-memory state still tracks current session.
  }
}

export async function clearRecoveryMarker(): Promise<void> {
  if (isWebSSR()) return;
  try {
    await AsyncStorage.removeItem(RECOVERY_MARKER_KEY);
  } catch {
    // Ignore storage cleanup failures.
  }
}

export async function isRecoveryMarkerValidForUser(
  userId: string | undefined | null
): Promise<boolean> {
  if (isWebSSR() || !userId) return false;

  try {
    const raw = await AsyncStorage.getItem(RECOVERY_MARKER_KEY);
    if (!raw) return false;

    const parsed = JSON.parse(raw) as Partial<RecoveryMarker>;
    if (
      typeof parsed.userId !== 'string' ||
      typeof parsed.expiresAt !== 'number' ||
      parsed.userId !== userId ||
      parsed.expiresAt <= Date.now()
    ) {
      await clearRecoveryMarker();
      return false;
    }

    return true;
  } catch {
    await clearRecoveryMarker();
    return false;
  }
}
