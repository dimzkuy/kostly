import React, { useState } from 'react';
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
import { useRouter } from 'expo-router';
import {
  EmailAuthProvider,
  reauthenticateWithCredential,
  sendPasswordResetEmail,
  updatePassword,
  type ActionCodeSettings,
} from 'firebase/auth';

import { AppIcon } from '@/components/ui/app-icon';
import { ToastBanner } from '@/components/ui/confirm-dialog';
import { ResponsiveContainer } from '@/components/ui/responsive-container';
import { StackHeader } from '@/components/ui/screen-header';
import { Palette } from '@/constants/theme';
import { useApp } from '@/context/app-context';
import { firebaseAuth } from '@/lib/firebase';

function getFirebaseErrorCode(err: unknown): string {
  return typeof err === 'object' && err !== null && 'code' in err
    ? String((err as { code?: unknown }).code)
    : '';
}

function maskEmailForLog(email: string | null | undefined): string {
  if (!email) return 'unknown';
  const atIndex = email.indexOf('@');
  if (atIndex <= 0) return '***';
  const local = email.slice(0, atIndex);
  const domain = email.slice(atIndex + 1);
  return `${local[0]}***@${domain}`;
}

function logChangePasswordDiagnostic(
  stage: string,
  details: { uid?: string; email?: string | null; projectId?: string; errorCode?: string }
) {
  if (!__DEV__) return;
  console.info('[ChangePassword]', {
    stage,
    uid: details.uid ?? 'unknown',
    email: maskEmailForLog(details.email),
    projectId: details.projectId ?? 'unknown',
    ...(details.errorCode ? { errorCode: details.errorCode } : {}),
  });
}

export default function ChangePasswordScreen() {
  const router = useRouter();
  const { firebaseUser } = useApp();

  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [showCurrent, setShowCurrent] = useState(false);
  const [showNew, setShowNew] = useState(false);
  const [showConfirm, setShowConfirm] = useState(false);

  const [submitting, setSubmitting] = useState(false);
  const [sendingReset, setSendingReset] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [resetFeedback, setResetFeedback] = useState<string | null>(null);
  const [toastMsg, setToastMsg] = useState<string | null>(null);

  const passwordsMatch = confirmPassword.length > 0 && newPassword === confirmPassword;
  const passwordsMismatch = confirmPassword.length > 0 && newPassword !== confirmPassword;

  const showToast = (msg: string) => {
    setToastMsg(msg);
    setTimeout(() => setToastMsg(null), 2600);
  };

  const handleChangePassword = async () => {
    if (submitting) return;
    setErrorMsg(null);
    setResetFeedback(null);

    if (!currentPassword) {
      setErrorMsg('Masukkan kata sandi saat ini.');
      return;
    }
    if (newPassword.length < 8) {
      setErrorMsg('Kata sandi baru minimal 8 karakter.');
      return;
    }
    if (newPassword === currentPassword) {
      setErrorMsg('Kata sandi baru harus berbeda dari kata sandi saat ini.');
      return;
    }
    if (newPassword !== confirmPassword) {
      setErrorMsg('Konfirmasi kata sandi baru tidak cocok.');
      return;
    }

    const activeUser = firebaseAuth.currentUser ?? firebaseUser;
    if (!activeUser || !activeUser.email) {
      setErrorMsg('Sesi autentikasi atau email akun tidak ditemukan. Silakan masuk ulang.');
      return;
    }

    const projectId = firebaseAuth.app.options.projectId;
    setSubmitting(true);
    let currentStage = 'reauthenticate';
    try {
      logChangePasswordDiagnostic('start', {
        uid: activeUser.uid,
        email: activeUser.email,
        projectId,
      });
      const credential = EmailAuthProvider.credential(activeUser.email, currentPassword);
      const reauthResult = await reauthenticateWithCredential(activeUser, credential);
      logChangePasswordDiagnostic('reauth_success', {
        uid: reauthResult.user.uid,
        email: reauthResult.user.email,
        projectId,
      });

      currentStage = 'update_password';
      await updatePassword(reauthResult.user, newPassword);
      logChangePasswordDiagnostic('update_password_success', {
        uid: reauthResult.user.uid,
        email: reauthResult.user.email,
        projectId,
      });

      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
      showToast('Kata sandi berhasil diperbarui.');
      setTimeout(() => {
        router.back();
      }, 900);
    } catch (err) {
      const code = getFirebaseErrorCode(err);
      logChangePasswordDiagnostic(`${currentStage}_error`, {
        uid: activeUser.uid,
        email: activeUser.email,
        projectId,
        errorCode: code || 'unknown',
      });
      if (
        code === 'auth/wrong-password' ||
        code === 'auth/invalid-credential' ||
        code === 'auth/invalid-login-credentials'
      ) {
        setErrorMsg('Kata sandi saat ini tidak sesuai.');
      } else if (code === 'auth/weak-password') {
        setErrorMsg('Kata sandi baru terlalu lemah. Gunakan kombinasi minimal 8 karakter yang lebih kuat.');
      } else if (code === 'auth/requires-recent-login') {
        setErrorMsg('Demi keamanan, silakan keluar dan masuk ulang sebelum mengubah kata sandi.');
      } else if (code === 'auth/too-many-requests') {
        setErrorMsg('Terlalu banyak percobaan. Tunggu beberapa saat sebelum mencoba lagi.');
      } else if (code === 'auth/network-request-failed') {
        setErrorMsg('Gagal terhubung ke server. Periksa koneksi internet Anda.');
      } else {
        setErrorMsg('Gagal memperbarui kata sandi. Coba lagi.');
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleSendResetEmail = async () => {
    if (sendingReset) return;
    setErrorMsg(null);
    setResetFeedback(null);

    const activeUser = firebaseAuth.currentUser ?? firebaseUser;
    const registeredEmail = activeUser?.email?.trim();
    if (!registeredEmail) {
      setErrorMsg('Email akun terdaftar tidak tersedia untuk mengirim tautan pemulihan.');
      return;
    }

    setSendingReset(true);
    try {
      const redirectTo = Linking.createURL('/reset-password');
      const actionCodeSettings: ActionCodeSettings | undefined =
        redirectTo.startsWith('http://') || redirectTo.startsWith('https://')
          ? { url: redirectTo, handleCodeInApp: false }
          : undefined;

      await sendPasswordResetEmail(firebaseAuth, registeredEmail, actionCodeSettings);
      const msg = 'Tautan pemulihan kata sandi telah dikirim ke email terdaftar Anda.';
      setResetFeedback(msg);
      showToast(msg);
    } catch (err) {
      const code = getFirebaseErrorCode(err);
      if (code === 'auth/too-many-requests') {
        setErrorMsg('Terlalu banyak permintaan. Tunggu beberapa saat sebelum mencoba lagi.');
      } else if (code === 'auth/network-request-failed') {
        setErrorMsg('Gagal terhubung ke server. Periksa koneksi internet Anda.');
      } else if (code === 'auth/invalid-email') {
        setErrorMsg('Alamat email akun tidak valid.');
      } else {
        setErrorMsg('Gagal mengirim tautan pemulihan kata sandi. Coba lagi.');
      }
    } finally {
      setSendingReset(false);
    }
  };

  return (
    <View style={styles.screen}>
      <StackHeader title="Ubah Kata Sandi" />

      <KeyboardAvoidingView
        style={styles.flex1}
        behavior={Platform.OS === 'ios' ? 'padding' : undefined}>
        <ScrollView
          style={styles.flex1}
          contentContainerStyle={styles.scrollContent}
          keyboardShouldPersistTaps="handled"
          showsVerticalScrollIndicator={false}>
          <ResponsiveContainer maxWidth={520}>
            <View style={styles.heroBlock}>
              <View style={styles.heroCircle}>
                <AppIcon name="lock-reset" size={34} color={Palette.primary[600]} />
              </View>
              <Text style={styles.title}>Perbarui Kata Sandi</Text>
              <Text style={styles.subtitle}>
                Masukkan kata sandi saat ini untuk memverifikasi identitas Anda sebelum mengatur kata sandi baru.
              </Text>
            </View>

            <View style={styles.card}>
              <View style={styles.fieldGroup}>
                <Text style={styles.fieldLabel}>KATA SANDI SAAT INI</Text>
                <View style={styles.inputBox}>
                  <AppIcon name="lock-outline" size={20} color={Palette.neutral[400]} />
                  <TextInput
                    value={currentPassword}
                    onChangeText={setCurrentPassword}
                    placeholder="Masukkan kata sandi saat ini"
                    placeholderTextColor={Palette.neutral[400]}
                    secureTextEntry={!showCurrent}
                    autoCapitalize="none"
                    autoCorrect={false}
                    spellCheck={false}
                    style={styles.input}
                  />
                  <Pressable onPress={() => setShowCurrent((v) => !v)} hitSlop={8}>
                    <AppIcon
                      name={showCurrent ? 'eye' : 'eye-off'}
                      size={20}
                      color={Palette.neutral[400]}
                    />
                  </Pressable>
                </View>
              </View>

              <View style={styles.fieldGroup}>
                <Text style={styles.fieldLabel}>KATA SANDI BARU</Text>
                <View style={styles.inputBox}>
                  <AppIcon name="lock-outline" size={20} color={Palette.neutral[400]} />
                  <TextInput
                    value={newPassword}
                    onChangeText={setNewPassword}
                    placeholder="Minimal 8 karakter"
                    placeholderTextColor={Palette.neutral[400]}
                    secureTextEntry={!showNew}
                    autoCapitalize="none"
                    autoCorrect={false}
                    spellCheck={false}
                    style={styles.input}
                  />
                  <Pressable onPress={() => setShowNew((v) => !v)} hitSlop={8}>
                    <AppIcon
                      name={showNew ? 'eye' : 'eye-off'}
                      size={20}
                      color={Palette.neutral[400]}
                    />
                  </Pressable>
                </View>
              </View>

              <View style={styles.fieldGroup}>
                <Text style={styles.fieldLabel}>KONFIRMASI KATA SANDI BARU</Text>
                <View
                  style={[
                    styles.inputBox,
                    passwordsMismatch && styles.inputBoxError,
                    passwordsMatch && styles.inputBoxSuccess,
                  ]}>
                  <AppIcon name="lock-outline" size={20} color={Palette.neutral[400]} />
                  <TextInput
                    value={confirmPassword}
                    onChangeText={setConfirmPassword}
                    placeholder="Ulangi kata sandi baru"
                    placeholderTextColor={Palette.neutral[400]}
                    secureTextEntry={!showConfirm}
                    autoCapitalize="none"
                    autoCorrect={false}
                    spellCheck={false}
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
                {passwordsMismatch && (
                  <Text style={styles.mismatchText}>Kata sandi tidak cocok</Text>
                )}
              </View>

              {errorMsg && (
                <View style={styles.errorBox}>
                  <AppIcon name="error-outline" size={18} color={Palette.semantic.danger600} />
                  <Text style={styles.errorText}>{errorMsg}</Text>
                </View>
              )}

              {resetFeedback && (
                <View style={styles.successBox}>
                  <AppIcon name="check-circle" size={18} color={Palette.semantic.success600} />
                  <Text style={styles.successText}>{resetFeedback}</Text>
                </View>
              )}

              <Pressable
                disabled={submitting}
                onPress={() => void handleChangePassword()}
                style={({ pressed }) => [
                  styles.submitBtn,
                  submitting && styles.submitDisabled,
                  pressed && styles.pressed,
                ]}>
                {submitting ? (
                  <ActivityIndicator size="small" color="#FFFFFF" />
                ) : (
                  <Text style={styles.submitText}>Simpan Kata Sandi Baru</Text>
                )}
              </Pressable>

              <Pressable
                disabled={sendingReset}
                onPress={() => void handleSendResetEmail()}
                style={({ pressed }) => [styles.forgotLinkBtn, pressed && styles.pressed]}>
                {sendingReset ? (
                  <ActivityIndicator size="small" color={Palette.primary[600]} />
                ) : (
                  <Text style={styles.forgotLinkText}>Lupa kata sandi?</Text>
                )}
              </Pressable>
            </View>
          </ResponsiveContainer>
        </ScrollView>
      </KeyboardAvoidingView>

      <ToastBanner visible={!!toastMsg} message={toastMsg ?? ''} />
    </View>
  );
}

const styles = StyleSheet.create({
  screen: { flex: 1, backgroundColor: Palette.neutral[50] },
  flex1: { flex: 1 },
  scrollContent: {
    flexGrow: 1,
    justifyContent: 'center',
    paddingHorizontal: 20,
    paddingVertical: 28,
  },
  heroBlock: {
    alignItems: 'center',
    marginBottom: 22,
  },
  heroCircle: {
    width: 72,
    height: 72,
    borderRadius: 9999,
    backgroundColor: Palette.primary[100],
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 14,
  },
  title: {
    fontSize: 23,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
    textAlign: 'center',
  },
  subtitle: {
    marginTop: 6,
    fontSize: 13,
    lineHeight: 20,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
    textAlign: 'center',
    maxWidth: 380,
  },
  card: {
    backgroundColor: Palette.neutral[0],
    borderRadius: 18,
    padding: 20,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    gap: 14,
  },
  fieldGroup: { gap: 6 },
  fieldLabel: {
    fontSize: 11,
    fontFamily: 'Inter_700Bold',
    fontWeight: '700',
    color: Palette.neutral[500],
    letterSpacing: 0.7,
  },
  inputBox: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    backgroundColor: Palette.neutral[50],
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    borderRadius: 12,
    paddingHorizontal: 13,
    height: 48,
  },
  inputBoxError: { borderColor: Palette.semantic.danger600 },
  inputBoxSuccess: { borderColor: Palette.semantic.success600 },
  input: {
    flex: 1,
    fontSize: 14,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[900],
  },
  mismatchText: {
    fontSize: 11,
    fontFamily: 'Inter_500Medium',
    color: Palette.semantic.danger600,
  },
  errorBox: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    backgroundColor: Palette.semantic.danger50,
    borderRadius: 10,
    padding: 10,
  },
  errorText: {
    flex: 1,
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.semantic.danger600,
  },
  successBox: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    backgroundColor: Palette.semantic.success50,
    borderRadius: 10,
    padding: 10,
  },
  successText: {
    flex: 1,
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.semantic.success600,
  },
  submitBtn: {
    backgroundColor: Palette.primary[600],
    height: 48,
    borderRadius: 12,
    alignItems: 'center',
    justifyContent: 'center',
    marginTop: 4,
  },
  submitDisabled: { opacity: 0.6 },
  submitText: {
    fontSize: 15,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: '#FFFFFF',
  },
  forgotLinkBtn: {
    alignItems: 'center',
    justifyContent: 'center',
    paddingVertical: 6,
  },
  forgotLinkText: {
    fontSize: 13,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[600],
  },
  pressed: { opacity: 0.85 },
});
