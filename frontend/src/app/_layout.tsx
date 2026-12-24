import React, { useEffect } from 'react';
import { ActivityIndicator, Platform, Pressable, StyleSheet, Text, View } from 'react-native';
import {
  Inter_400Regular,
  Inter_500Medium,
  Inter_600SemiBold,
  Inter_700Bold,
} from '@expo-google-fonts/inter';
import { Manrope_600SemiBold, Manrope_700Bold } from '@expo-google-fonts/manrope';
import { useFonts } from 'expo-font';
import * as Linking from 'expo-linking';
import {
  DefaultTheme,
  Stack,
  ThemeProvider,
  useRootNavigationState,
  useRouter,
  useSegments,
} from 'expo-router';
import * as SplashScreen from 'expo-splash-screen';
import { StatusBar } from 'expo-status-bar';

import { ROUTES } from '@/constants/routes';
import { Palette } from '@/constants/theme';
import { AppProvider, useApp } from '@/context/app-context';
import { hasAuthCallbackParams } from '@/lib/auth-callback';

SplashScreen.preventAutoHideAsync();

const KostlyLightTheme = {
  ...DefaultTheme,
  colors: {
    ...DefaultTheme.colors,
    background: Palette.neutral[50],
    card: Palette.neutral[0],
    text: Palette.neutral[900],
    border: Palette.neutral[200],
    primary: Palette.primary[600],
  },
};

function AuthNavigatorGate({ children }: { children: React.ReactNode }) {
  const {
    isAuthenticated,
    isAuthLoading,
    isProfileLoading,
    isProvisioningPending,
    isLoginRoleValidationPending,
    isPasswordRecovery,
    profile,
    emailVerificationRequired,
    profileError,
    refreshProfile,
    logout,
  } = useApp();
  const segments = useSegments();
  const router = useRouter();
  const rootNavigationState = useRootNavigationState();
  const incomingUrl = Linking.useURL();

  const firstSegment = segments[0];
  const isGuestAuthRoute =
    firstSegment === 'login' ||
    firstSegment === 'register' ||
    firstSegment === 'forgot-password';
  const isVerifyEmailRoute = firstSegment === 'verify-email';
  const isRecoveryRoute = firstSegment === 'reset-password';

  const hasPendingCallbackUrl =
    Platform.OS === 'web'
      ? typeof window !== 'undefined' && hasAuthCallbackParams(window.location.href)
      : hasAuthCallbackParams(incomingUrl);

  useEffect(() => {
    if (!rootNavigationState?.key || isAuthLoading) return;

    if (isPasswordRecovery && isAuthenticated) {
      if (!isRecoveryRoute) {
        router.replace(ROUTES.resetPassword);
      }
      return;
    }

    if (isRecoveryRoute) {
      if (hasPendingCallbackUrl) {
        return;
      }
      if (!isAuthenticated) {
        router.replace(ROUTES.forgotPassword);
        return;
      }
      // Normal authenticated sessions without PASSWORD_RECOVERY state cannot
      // bypass into /reset-password.
      router.replace(ROUTES.home);
      return;
    }

    if (!isAuthenticated) {
      if (!isGuestAuthRoute && !isVerifyEmailRoute) {
        router.replace(ROUTES.login);
      }
      return;
    }

    if (isProfileLoading) return;

    if (firstSegment === 'register' && isProvisioningPending) {
      return;
    }

    if (isLoginRoleValidationPending) {
      return;
    }

    if (emailVerificationRequired) {
      if (!isVerifyEmailRoute) {
        router.replace(ROUTES.verifyEmail);
      }
      return;
    }

    if (profileError && !profile) {
      return;
    }

    if (profile && (isGuestAuthRoute || isVerifyEmailRoute)) {
      router.replace(ROUTES.home);
    }
  }, [
    isAuthenticated,
    isAuthLoading,
    isProfileLoading,
    isProvisioningPending,
    isLoginRoleValidationPending,
    isPasswordRecovery,
    hasPendingCallbackUrl,
    emailVerificationRequired,
    profileError,
    profile,
    firstSegment,
    isGuestAuthRoute,
    isVerifyEmailRoute,
    isRecoveryRoute,
    rootNavigationState?.key,
    router,
  ]);

  if (!isGuestAuthRoute && !isVerifyEmailRoute && !isRecoveryRoute) {
    if (isAuthenticated && profileError && !profile) {
      return (
        <View style={styles.gateContainer}>
          <Text style={styles.gateTitle}>Gagal Memuat Profil</Text>
          <Text style={styles.gateMessage}>{profileError}</Text>
          <View style={styles.gateActions}>
            <Pressable onPress={() => void refreshProfile()} style={styles.retryBtn}>
              <Text style={styles.retryBtnText}>Coba Lagi</Text>
            </Pressable>
            <Pressable
              onPress={() => {
                void logout().then(() => router.replace(ROUTES.login));
              }}
              style={styles.logoutBtn}>
              <Text style={styles.logoutBtnText}>Keluar</Text>
            </Pressable>
          </View>
        </View>
      );
    }

    if (
      isAuthLoading ||
      !isAuthenticated ||
      isProfileLoading ||
      emailVerificationRequired ||
      !profile
    ) {
      return (
        <View style={styles.gateContainer}>
          {isAuthenticated && isProfileLoading ? (
            <ActivityIndicator size="small" color={Palette.primary[600]} />
          ) : null}
        </View>
      );
    }
  }

  return <>{children}</>;
}

export default function RootLayout() {
  const [fontsLoaded, fontError] = useFonts({
    Manrope_600SemiBold,
    Manrope_700Bold,
    Inter_400Regular,
    Inter_500Medium,
    Inter_600SemiBold,
    Inter_700Bold,
  });

  useEffect(() => {
    if (fontsLoaded || fontError) {
      SplashScreen.hideAsync();
    }
  }, [fontsLoaded, fontError]);

  if (!fontsLoaded && !fontError) {
    return null;
  }

  return (
    <AppProvider>
      <ThemeProvider value={KostlyLightTheme}>
        <StatusBar style="dark" />
        <AuthNavigatorGate>
          <Stack
            screenOptions={{
              headerShown: false,
              contentStyle: { backgroundColor: Palette.neutral[50] },
            }}>
            <Stack.Screen name="(tabs)" />
            <Stack.Screen name="login" />
            <Stack.Screen name="register" />
            <Stack.Screen name="forgot-password" />
            <Stack.Screen name="reset-password" />
            <Stack.Screen name="change-password" />
            <Stack.Screen name="verify-email" />
            <Stack.Screen name="properties/[id]" />
            <Stack.Screen name="owner/properties/index" />
            <Stack.Screen name="owner/properties/new" />
          </Stack>
        </AuthNavigatorGate>
      </ThemeProvider>
    </AppProvider>
  );
}

const styles = StyleSheet.create({
  gateContainer: {
    flex: 1,
    backgroundColor: Palette.neutral[50],
    alignItems: 'center',
    justifyContent: 'center',
    paddingHorizontal: 24,
    gap: 12,
  },
  gateTitle: {
    fontSize: 18,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
    textAlign: 'center',
  },
  gateMessage: {
    fontSize: 14,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[600],
    textAlign: 'center',
    maxWidth: 360,
  },
  gateActions: {
    flexDirection: 'row',
    gap: 10,
    marginTop: 6,
  },
  retryBtn: {
    backgroundColor: Palette.primary[600],
    paddingHorizontal: 18,
    paddingVertical: 10,
    borderRadius: 10,
  },
  retryBtnText: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: '#FFFFFF',
  },
  logoutBtn: {
    backgroundColor: Palette.neutral[200],
    paddingHorizontal: 18,
    paddingVertical: 10,
    borderRadius: 10,
  },
  logoutBtnText: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[800],
  },
});
