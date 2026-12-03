import React, { useState } from 'react';
import {
  ActivityIndicator,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
} from 'react-native';
import { useLocalSearchParams, useRouter } from 'expo-router';
import { sendEmailVerification } from 'firebase/auth';

import { AppIcon } from '@/components/ui/app-icon';
import { ToastBanner } from '@/components/ui/confirm-dialog';
import { ResponsiveContainer } from '@/components/ui/responsive-container';
import { StackHeader } from '@/components/ui/screen-header';
import { ROUTES } from '@/constants/routes';
import { Palette } from '@/constants/theme';
import { useApp } from '@/context/app-context';
import { firebaseAuth } from '@/lib/firebase';

export default function VerifyEmailScreen() {
  const router = useRouter();
  const params = useLocalSearchParams<{ email?: string }>();
  const { firebaseUser, isProfileLoading, profileError, refreshProfile, logout } = useApp();

  const targetEmail =
    (typeof params.email === 'string' && params.email.trim()) ||
    firebaseUser?.email ||
    '';

  const [resending, setResending] = useState(false);
  const [checking, setChecking] = useState(false);
  const [signingOut, setSigningOut] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [toastMsg, setToastMsg] = useState<string | null>(null);

  const showToast = (msg: string) => {
    setToastMsg(msg);
    setTimeout(() => setToastMsg(null), 3000);
  };

  const handleResend = async () => {
    const currentUser = firebaseAuth.currentUser;
    if (!currentUser) {
      setErrorMsg('Sesi akun tidak ditemukan. Silakan masuk ulang untuk mengirim ulang email verifikasi.');
      return;
    }

    setErrorMsg(null);
    setResending(true);
    try {
      await sendEmailVerification(currentUser);
      showToast(`Email verifikasi telah dikirim ulang ke ${targetEmail || currentUser.email || 'email Anda'}.`);
    } catch (err) {
      const code =
        typeof err === 'object' && err !== null && 'code' in err
          ? String((err as { code?: unknown }).code)
          : '';
      if (code === 'auth/too-many-requests') {
        setErrorMsg('Terlalu banyak permintaan. Tunggu beberapa saat sebelum mengirim ulang.');
      } else if (code === 'auth/network-request-failed') {
        setErrorMsg('Gagal terhubung ke server. Periksa koneksi internet Anda.');
      } else {
        setErrorMsg('Gagal mengirim ulang email verifikasi. Coba lagi.');
      }
    } finally {
      setResending(false);
    }
  };

  const handleCheckVerification = async () => {
    setErrorMsg(null);
    setChecking(true);
    try {
      const currentUser = firebaseAuth.currentUser;
      if (!currentUser) {
        router.replace(ROUTES.login);
        return;
      }

      const status = await refreshProfile();
      if (status === 'unverified') {
        setErrorMsg(
          'Email Anda masih belum terverifikasi. Silakan klik tautan verifikasi di kotak masuk atau folder spam.'
        );
        return;
      }
      if (status === 'error') {
        setErrorMsg(
          profileError ?? 'Gagal memuat profil akun dari server. Silakan coba lagi.'
        );
        return;
      }
    } catch {
      setErrorMsg('Gagal memeriksa status verifikasi. Periksa koneksi internet Anda dan coba lagi.');
    } finally {
      setChecking(false);
    }
  };

  const handleSwitchAccount = async () => {
    setSigningOut(true);
    try {
      await logout();
      router.replace(ROUTES.login);
    } finally {
      setSigningOut(false);
    }
  };

  const busy = resending || checking || signingOut || isProfileLoading;

  return (
    <View style={styles.screen}>
      <StackHeader showBrandLogo hideBack />

      <ScrollView
        style={styles.flex1}
        contentContainerStyle={styles.scrollContent}
        showsVerticalScrollIndicator={false}>
        <ResponsiveContainer maxWidth={480}>
          <View style={styles.heroBlock}>
            <View style={styles.heroCircle}>
              <AppIcon name="mail" size={38} color={Palette.primary[600]} />
            </View>
            <Text style={styles.title}>Verifikasi Email Anda</Text>
            <Text style={styles.subtitle}>
              {targetEmail
                ? `Kami telah mengirimkan tautan verifikasi ke ${targetEmail}. Buka kotak masuk atau folder spam Anda lalu klik tautan tersebut untuk mengaktifkan akun.`
                : 'Buka kotak masuk atau folder spam Anda dan klik tautan verifikasi yang kami kirimkan untuk mengaktifkan akun.'}
            </Text>
          </View>

          <View style={styles.card}>
            {(errorMsg || profileError) && (
              <View style={styles.errorBox}>
                <AppIcon name="error-outline" size={16} color={Palette.semantic.danger600} />
                <Text style={styles.errorText}>{errorMsg ?? profileError}</Text>
              </View>
            )}

            <Pressable
              disabled={busy}
              onPress={handleCheckVerification}
              style={({ pressed }) => [
                styles.primaryBtn,
                busy && styles.btnDisabled,
                pressed && styles.pressed,
              ]}>
              {checking || isProfileLoading ? (
                <View style={styles.loadingRow}>
                  <ActivityIndicator size="small" color="#FFFFFF" />
                  <Text style={styles.primaryBtnText}>Memeriksa status...</Text>
                </View>
              ) : (
                <Text style={styles.primaryBtnText}>
                  {firebaseUser ? 'Saya Sudah Verifikasi' : 'Lanjut ke Halaman Masuk'}
                </Text>
              )}
            </Pressable>

            <Pressable
              disabled={busy || !targetEmail}
              onPress={handleResend}
              style={({ pressed }) => [
                styles.secondaryBtn,
                (busy || !targetEmail) && styles.btnDisabled,
                pressed && styles.pressed,
              ]}>
              {resending ? (
                <View style={styles.loadingRow}>
                  <ActivityIndicator size="small" color={Palette.primary[600]} />
                  <Text style={styles.secondaryBtnText}>Mengirim ulang...</Text>
                </View>
              ) : (
                <Text style={styles.secondaryBtnText}>Kirim Ulang Email Verifikasi</Text>
              )}
            </Pressable>

            <Pressable
              disabled={busy}
              onPress={handleSwitchAccount}
              style={({ pressed }) => [styles.textBtn, pressed && styles.pressed]}>
              <Text style={styles.textBtnLabel}>Gunakan Akun Lain</Text>
            </Pressable>
          </View>
        </ResponsiveContainer>
      </ScrollView>

      <ToastBanner visible={!!toastMsg} message={toastMsg ?? ''} />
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
    paddingTop: 28,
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
  card: {
    backgroundColor: Palette.neutral[0],
    borderRadius: 18,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    padding: 18,
    gap: 12,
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
  primaryBtn: {
    backgroundColor: Palette.primary[600],
    borderRadius: 12,
    height: 48,
    alignItems: 'center',
    justifyContent: 'center',
  },
  primaryBtnText: {
    fontSize: 15,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: '#FFFFFF',
  },
  secondaryBtn: {
    backgroundColor: Palette.primary[50],
    borderWidth: 1,
    borderColor: Palette.primary[200],
    borderRadius: 12,
    height: 46,
    alignItems: 'center',
    justifyContent: 'center',
  },
  secondaryBtnText: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[700],
  },
  textBtn: {
    paddingVertical: 8,
    alignItems: 'center',
  },
  textBtnLabel: {
    fontSize: 13,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[600],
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
