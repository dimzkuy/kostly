import React, { useEffect, useState } from 'react';
import {
  ActivityIndicator,
  KeyboardAvoidingView,
  Platform,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import * as Linking from 'expo-linking';
import { useLocalSearchParams, useRouter } from 'expo-router';
import {
  confirmPasswordReset,
  updatePassword,
  verifyPasswordResetCode,
} from 'firebase/auth';

import { AppIcon } from '@/components/ui/app-icon';
import { ResponsiveContainer } from '@/components/ui/responsive-container';
import { StackHeader } from '@/components/ui/screen-header';
import { ROUTES } from '@/constants/routes';
import { Palette } from '@/constants/theme';
import { useApp } from '@/context/app-context';
import { extractFirebaseResetLinkParams } from '@/lib/auth-callback';
import { firebaseAuth } from '@/lib/firebase';

function getFirebaseAuthErrorCode(err: unknown): string {
  return typeof err === 'object' && err !== null && 'code' in err
    ? String((err as { code?: unknown }).code)
    : '';
}

function mapActionCodeError(code: string): string {
  switch (code) {
    case 'auth/expired-action-code':
      return 'Tautan pemulihan sudah kedaluwarsa. Silakan ajukan tautan reset baru.';
    case 'auth/invalid-action-code':
      return 'Tautan pemulihan tidak valid atau sudah pernah digunakan.';
    case 'auth/user-disabled':
      return 'Akun ini sedang dinonaktifkan.';
    case 'auth/user-not-found':
      return 'Akun tidak ditemukan untuk tautan pemulihan ini.';
    case 'auth/network-request-failed':
      return 'Gagal terhubung ke server untuk memverifikasi tautan. Periksa koneksi internet Anda.';
    default:
      return 'Tautan pemulihan tidak valid atau sudah kedaluwarsa.';
  }
}

export default function ResetPasswordScreen() {
  const router = useRouter();
  const params = useLocalSearchParams<{ oobCode?: string; mode?: string }>();
  const incomingUrl = Linking.useURL();
  const {
    firebaseUser,
    isAuthLoading,
    isPasswordRecovery,
    clearPasswordRecovery,
    logout,
  } = useApp();

  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [showPwd, setShowPwd] = useState(false);
  const [showConfirm, setShowConfirm] = useState(false);
  const [codeVerification, setCodeVerification] = useState<{
    code: string;
    verified: boolean;
    error: string | null;
  } | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [completed, setCompleted] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const webUrl = Platform.OS === 'web' && typeof window !== 'undefined' ? window.location.href : null;
  const parsedFromUrl = extractFirebaseResetLinkParams(incomingUrl ?? webUrl);
  const rawOobCode =
    (typeof params.oobCode === 'string' && params.oobCode.trim()) ||
    parsedFromUrl.oobCode ||
    null;
  const rawMode =
    (typeof params.mode === 'string' && params.mode.trim()) ||
    parsedFromUrl.mode ||
    null;

  const preCheckError =
    parsedFromUrl.error ??
    (rawMode && rawMode !== 'resetPassword'
      ? 'Tautan ini bukan tautan pemulihan kata sandi.'
      : null);

  useEffect(() => {
    if (preCheckError || !rawOobCode) {
      return;
    }

    let active = true;
    void verifyPasswordResetCode(firebaseAuth, rawOobCode)
      .then(() => {
        if (!active) return;
        setCodeVerification({ code: rawOobCode, verified: true, error: null });
      })
      .catch((err) => {
        if (!active) return;
        setCodeVerification({
          code: rawOobCode,
          verified: false,
          error: mapActionCodeError(getFirebaseAuthErrorCode(err)),
        });
      });

    return () => {
      active = false;
    };
  }, [rawOobCode, preCheckError]);

  const verifyingCode = Boolean(
    !preCheckError && rawOobCode && codeVerification?.code !== rawOobCode
  );
  const verifiedCode =
    !preCheckError &&
    rawOobCode &&
    codeVerification?.code === rawOobCode &&
    codeVerification.verified
      ? rawOobCode
      : null;
  const linkError =
    preCheckError ??
    (rawOobCode && codeVerification?.code === rawOobCode ? codeVerification.error : null);

  const passwordsMatch = confirmPassword.length > 0 && password === confirmPassword;
  const passwordsMismatch = confirmPassword.length > 0 && password !== confirmPassword;
  const canResetViaCode = Boolean(verifiedCode) && !linkError;
  const canResetViaSession = isPasswordRecovery && Boolean(firebaseUser);
  const canResetPassword = canResetViaCode || canResetViaSession;

  const handleCancelRecovery = async (target: typeof ROUTES.login | typeof ROUTES.forgotPassword) => {
    await clearPasswordRecovery();
    if (firebaseUser) {
      await logout();
    }
    router.replace(target);
  };

  const handleUpdatePassword = async () => {
    if (!canResetPassword) {
      await clearPasswordRecovery();
      setErrorMsg('Sesi pemulihan tidak ditemukan atau sudah kedaluwarsa.');
      return;
    }
    if (password.length < 8) {
      setErrorMsg('Kata sandi baru minimal 8 karakter.');
      return;
    }
    if (password !== confirmPassword) {
      setErrorMsg('Konfirmasi kata sandi tidak cocok.');
      return;
    }

    setErrorMsg(null);
    setSubmitting(true);
    try {
      if (canResetViaCode && verifiedCode) {
        await confirmPasswordReset(firebaseAuth, verifiedCode, password);
      } else if (firebaseUser) {
        await updatePassword(firebaseUser, password);
      }

      setCompleted(true);
      await clearPasswordRecovery();
      if (firebaseUser) {
        await logout();
      }
      router.replace(ROUTES.login);
    } catch (err) {
      const code = getFirebaseAuthErrorCode(err);
      if (code === 'auth/expired-action-code' || code === 'auth/invalid-action-code') {
        if (rawOobCode) {
          setCodeVerification({
            code: rawOobCode,
            verified: false,
            error: mapActionCodeError(code),
          });
        }
      } else if (code === 'auth/weak-password') {
        setErrorMsg('Kata sandi terlalu lemah. Gunakan kombinasi minimal 8 karakter yang lebih kuat.');
      } else if (code === 'auth/requires-recent-login') {
        await clearPasswordRecovery();
        setErrorMsg('Demi keamanan, silakan masuk ulang terlebih dahulu sebelum mengubah kata sandi.');
      } else if (code === 'auth/network-request-failed') {
        setErrorMsg('Gagal terhubung ke server. Periksa koneksi internet Anda.');
      } else {
        setErrorMsg('Gagal memperbarui kata sandi. Tautan pemulihan mungkin sudah kedaluwarsa.');
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <View style={styles.screen}>
      <StackHeader showBrandLogo hideBack />

      <KeyboardAvoidingView
        style={styles.flex1}
        behavior={Platform.OS === 'ios' ? 'padding' : undefined}>
        <ScrollView
          style={styles.flex1}
          contentContainerStyle={styles.scrollContent}
          keyboardShouldPersistTaps="handled"
          showsVerticalScrollIndicator={false}>
          <ResponsiveContainer maxWidth={480}>
            <View style={styles.heroBlock}>
              <View style={styles.heroCircle}>
                <AppIcon name="lock-reset" size={38} color={Palette.primary[600]} />
              </View>
              <Text style={styles.title}>Atur Kata Sandi Baru</Text>
              <Text style={styles.subtitle}>
                Masukkan kata sandi baru yang kuat untuk mengamankan akun Kostly Anda.
              </Text>
            </View>

            {isAuthLoading || verifyingCode ? (
              <View style={styles.stateCard}>
                <ActivityIndicator size="small" color={Palette.primary[600]} />
                <Text style={styles.stateText}>Memverifikasi tautan pemulihan...</Text>
              </View>
            ) : completed ? (
              <View style={styles.stateCard}>
                <AppIcon name="check-circle" size={32} color={Palette.semantic.success600} />
                <Text style={styles.stateText}>
                  Kata sandi diperbarui. Mengalihkan ke halaman Masuk...
                </Text>
              </View>
            ) : !canResetPassword || linkError ? (
              <View style={styles.card}>
                <View style={styles.errorBox}>
                  <AppIcon name="error-outline" size={18} color={Palette.semantic.danger600} />
                  <Text style={styles.errorText}>
                    {linkError ??
                      'Sesi pemulihan tidak tersedia atau tautan sudah kedaluwarsa. Silakan ajukan tautan reset baru.'}
                  </Text>
                </View>

                <Pressable
                  onPress={() => void handleCancelRecovery(ROUTES.forgotPassword)}
                  style={({ pressed }) => [styles.submitBtn, pressed && styles.pressed]}>
                  <Text style={styles.submitText}>Minta Tautan Reset Baru</Text>
                </Pressable>

                <Pressable
                  onPress={() => void handleCancelRecovery(ROUTES.login)}
                  style={({ pressed }) => [styles.linkBtn, pressed && styles.pressed]}>
                  <Text style={styles.linkText}>Kembali ke Masuk</Text>
                </Pressable>
              </View>
            ) : (
              <View style={styles.card}>
                <View style={styles.fieldGroup}>
                  <Text style={styles.fieldLabel}>KATA SANDI BARU</Text>
                  <View style={styles.inputBox}>
                    <AppIcon name="lock-outline" size={20} color={Palette.neutral[400]} />
                    <TextInput
                      value={password}
                      onChangeText={setPassword}
                      placeholder="Minimal 8 karakter"
                      placeholderTextColor={Palette.neutral[400]}
                      secureTextEntry={!showPwd}
                      style={styles.input}
                    />
                    <Pressable onPress={() => setShowPwd((v) => !v)} hitSlop={8}>
                      <AppIcon
                        name={showPwd ? 'eye' : 'eye-off'}
                        size={20}
                        color={Palette.neutral[400]}
                      />
                    </Pressable>
                  </View>
                </View>

                <View style={styles.fieldGroup}>
                  <Text style={styles.fieldLabel}>KONFIRMASI KATA SANDI BARU</Text>
                  <View style={styles.inputBox}>
                    <AppIcon name="lock-reset" size={20} color={Palette.neutral[400]} />
                    <TextInput
                      value={confirmPassword}
                      onChangeText={setConfirmPassword}
                      placeholder="Ulangi kata sandi baru"
                      placeholderTextColor={Palette.neutral[400]}
                      secureTextEntry={!showConfirm}
                      style={styles.input}
                    />
                    <Pressable onPress={() => setShowConfirm((v) => !v)} hitSlop={8}>
                      <AppIcon
                        name={showConfirm ? 'eye' : 'eye-off'}
                        size={20}
                        color={Palette.neutral[400]}
                      />
                    </Pressable>
                  </View>

                  {passwordsMatch && (
                    <View style={styles.matchRow}>
                      <AppIcon name="check-circle" size={14} color={Palette.semantic.success600} />
                      <Text style={styles.matchText}>Kata sandi cocok</Text>
                    </View>
                  )}
                  {passwordsMismatch && (
                    <View style={styles.matchRow}>
                      <AppIcon name="close-circle" size={14} color={Palette.semantic.danger600} />
                      <Text style={styles.mismatchText}>Kata sandi belum cocok</Text>
                    </View>
                  )}
                </View>

                {errorMsg && (
                  <View style={styles.errorBox}>
                    <AppIcon name="error-outline" size={16} color={Palette.semantic.danger600} />
                    <Text style={styles.errorText}>{errorMsg}</Text>
                  </View>
                )}

                <Pressable
                  disabled={submitting}
                  onPress={handleUpdatePassword}
                  style={({ pressed }) => [
                    styles.submitBtn,
                    submitting && styles.btnDisabled,
                    pressed && styles.pressed,
                  ]}>
                  {submitting ? (
                    <View style={styles.loadingRow}>
                      <ActivityIndicator size="small" color="#FFFFFF" />
                      <Text style={styles.submitText}>Menyimpan...</Text>
                    </View>
                  ) : (
                    <Text style={styles.submitText}>Simpan Kata Sandi Baru</Text>
                  )}
                </Pressable>

                <Pressable
                  disabled={submitting}
                  onPress={() => void handleCancelRecovery(ROUTES.login)}
                  style={({ pressed }) => [styles.linkBtn, pressed && styles.pressed]}>
                  <Text style={styles.linkText}>Batalkan</Text>
                </Pressable>
              </View>
            )}
          </ResponsiveContainer>
        </ScrollView>
      </KeyboardAvoidingView>
    </View>
  );
}

const styles = StyleSheet.create({
  screen: {
    flex: 1,
    backgroundColor: Palette.neutral[50],
  },
  flex1: {
    flex: 1,
  },
  scrollContent: {
    paddingHorizontal: 20,
    paddingTop: 26,
    paddingBottom: 36,
  },
  heroBlock: {
    alignItems: 'center',
    marginBottom: 24,
  },
  heroCircle: {
    width: 84,
    height: 84,
    borderRadius: 9999,
    backgroundColor: Palette.primary[50],
    borderWidth: 1,
    borderColor: Palette.primary[100],
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 18,
  },
  title: {
    fontSize: 22,
    lineHeight: 30,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
    textAlign: 'center',
  },
  subtitle: {
    fontSize: 14,
    lineHeight: 21,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
    textAlign: 'center',
    marginTop: 8,
  },
  stateCard: {
    backgroundColor: Palette.neutral[0],
    borderRadius: 18,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    padding: 24,
    alignItems: 'center',
    gap: 10,
  },
  stateText: {
    fontSize: 14,
    fontFamily: 'Inter_500Medium',
    color: Palette.neutral[600],
  },
  card: {
    backgroundColor: Palette.neutral[0],
    borderRadius: 18,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    padding: 18,
    gap: 14,
  },
  fieldGroup: {
    gap: 6,
  },
  fieldLabel: {
    fontSize: 12,
    letterSpacing: 0.6,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[600],
  },
  inputBox: {
    backgroundColor: Palette.neutral[100],
    borderRadius: 12,
    paddingHorizontal: 14,
    height: 48,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
  },
  input: {
    flex: 1,
    fontSize: 14,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[900],
  },
  matchRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    marginTop: 2,
  },
  matchText: {
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.semantic.success600,
  },
  mismatchText: {
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.semantic.danger600,
  },
  errorBox: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    backgroundColor: Palette.semantic.danger50,
    padding: 11,
    borderRadius: 10,
  },
  errorText: {
    flex: 1,
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.semantic.danger600,
  },
  submitBtn: {
    backgroundColor: Palette.primary[600],
    borderRadius: 12,
    height: 48,
    alignItems: 'center',
    justifyContent: 'center',
  },
  submitText: {
    fontSize: 15,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: '#FFFFFF',
  },
  linkBtn: {
    paddingVertical: 8,
    alignItems: 'center',
    justifyContent: 'center',
  },
  linkText: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[600],
  },
  loadingRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  btnDisabled: {
    opacity: 0.65,
  },
  pressed: {
    opacity: 0.85,
  },
});
