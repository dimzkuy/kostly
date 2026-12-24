import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { AppState, Platform } from 'react-native';
import { onAuthStateChanged, signOut, type User } from 'firebase/auth';

import {
  ApiError,
  approveOwnerBooking,
  cancelTenantBooking,
  createBooking as createBookingApi,
  deleteAvatar as deleteAvatarApi,
  getMe,
  getNotifications,
  getOwnerBookings,
  getOwnerProperties,
  getProperties,
  getTenantBookings,
  mapBackendBookingToItem,
  mapBackendNotificationToItem,
  mapBackendPropertyToItem,
  markAllNotificationsRead,
  markNotificationRead,
  rejectOwnerBooking,
  updateMe,
  uploadAvatar as uploadAvatarApi,
  type AvatarUploadInput,
} from '@/lib/api';
import { firebaseAuth } from '@/lib/firebase';
import {
  clearRecoveryMarker,
  isRecoveryMarkerValidForUser,
  setRecoveryMarker,
} from '@/lib/recovery-marker';
import type {
  BackendMeProfile,
  BookingItem,
  NotificationItem,
  PropertyItem,
  UserProfile,
  UserRole,
} from '@/types/kostly';

const GUEST_FALLBACK_USER: UserProfile = {
  id: '',
  fullName: 'Pengguna Kostly',
  initials: 'KO',
  email: '',
  phone: '',
  role: 'TENANT',
  isVerified: false,
};

export type ProfileSyncStatus = 'verified' | 'unverified' | 'error';

export interface ProfileSyncResult {
  status: ProfileSyncStatus;
  profile: BackendMeProfile | null;
}

interface AppContextValue {
  user: UserProfile;
  profile: BackendMeProfile | null;
  firebaseUser: User | null;
  isAuthenticated: boolean;
  isAuthLoading: boolean;
  isProfileLoading: boolean;
  isProvisioningPending: boolean;
  setProvisioningPending: (pending: boolean) => void;
  isLoginRoleValidationPending: boolean;
  beginLoginRoleValidation: (expectedRole: UserRole) => void;
  clearLoginRoleValidation: () => void;
  isPasswordRecovery: boolean;
  emailVerificationRequired: boolean;
  profileError: string | null;
  refreshProfile: () => Promise<ProfileSyncStatus>;
  refreshProfileDetailed: () => Promise<ProfileSyncResult>;
  activatePasswordRecovery: () => Promise<void>;
  clearPasswordRecovery: () => Promise<void>;
  properties: PropertyItem[];
  isPropertiesLoading: boolean;
  propertiesError: string | null;
  propertiesTotal: number;
  hasMoreProperties: boolean;
  refreshProperties: () => Promise<void>;
  loadMoreProperties: () => Promise<void>;
  wishlistIds: string[];
  bookings: BookingItem[];
  isBookingsLoading: boolean;
  bookingsError: string | null;
  refreshBookings: () => Promise<void>;
  notifications: NotificationItem[];
  unreadNotifications: number;
  isNotificationsLoading: boolean;
  notificationsError: string | null;
  refreshNotifications: () => Promise<void>;
  markNotificationAsRead: (notificationId: string) => Promise<void>;
  markAllNotificationsAsRead: () => Promise<void>;
  logout: () => Promise<void>;
  switchDemoRole: (role: UserRole) => void;
  updateProfile: (params: { fullName: string; email: string; phone: string }) => Promise<void>;
  uploadAvatar: (input: AvatarUploadInput) => Promise<void>;
  deleteAvatar: () => Promise<void>;
  toggleWishlist: (propertyId: string) => void;
  createBookingRequest: (params: {
    property: PropertyItem;
    roomId: string;
    startDate: string;
    durationMonths: number;
  }) => Promise<BookingItem>;
  updateBookingStatus: (bookingId: string, status: BookingItem['status'], note?: string) => Promise<void>;
  addOwnerProperty: (property: PropertyItem) => void;
  updateOwnerProperty: (property: PropertyItem) => void;
  removeOwnerProperty: (propertyId: string) => void;
}

const AppContext = createContext<AppContextValue | null>(null);

function getInitials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return 'KO';
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return `${parts[0][0]}${parts[1][0]}`.toUpperCase();
}

export function AppProvider({ children }: { children: React.ReactNode }) {
  const [mockUser, setMockUser] = useState<UserProfile>(GUEST_FALLBACK_USER);
  const [firebaseUser, setFirebaseUser] = useState<User | null>(null);
  const [isAuthLoading, setIsAuthLoading] = useState<boolean>(true);
  const [isProvisioningPending, setProvisioningPending] = useState<boolean>(false);
  const [isLoginRoleValidationPending, setIsLoginRoleValidationPending] = useState<boolean>(false);
  const [isPasswordRecovery, setIsPasswordRecovery] = useState<boolean>(false);
  const [profile, setProfile] = useState<BackendMeProfile | null>(null);
  const [isProfileLoading, setIsProfileLoading] = useState<boolean>(false);
  const [emailVerificationRequired, setEmailVerificationRequired] = useState<boolean>(false);
  const [profileError, setProfileError] = useState<string | null>(null);
  const [properties, setProperties] = useState<PropertyItem[]>([]);
  const [isPropertiesLoading, setIsPropertiesLoading] = useState<boolean>(false);
  const [propertiesError, setPropertiesError] = useState<string | null>(null);
  const [propertiesTotal, setPropertiesTotal] = useState<number>(0);
  const [wishlistIds, setWishlistIds] = useState<string[]>([]);
  const [bookings, setBookings] = useState<BookingItem[]>([]);
  const [isBookingsLoading, setIsBookingsLoading] = useState<boolean>(false);
  const [bookingsError, setBookingsError] = useState<string | null>(null);
  const [notifications, setNotifications] = useState<NotificationItem[]>([]);
  const [unreadNotifications, setUnreadNotifications] = useState(0);
  const [isNotificationsLoading, setIsNotificationsLoading] = useState<boolean>(false);
  const [notificationsError, setNotificationsError] = useState<string | null>(null);

  const profileRequestIdRef = useRef(0);
  const authSeqRef = useRef(0);
  const inFlightProfileSyncRef = useRef<{
    uid: string;
    promise: Promise<ProfileSyncResult>;
  } | null>(null);
  const isProvisioningPendingRef = useRef(false);
  const isLoginRoleValidationPendingRef = useRef(false);
  const expectedLoginRoleRef = useRef<UserRole | null>(null);
  const propertiesRequestIdRef = useRef(0);
  const bookingsRequestIdRef = useRef(0);
  const notificationsRequestIdRef = useRef(0);
  const notificationsInFlightRef = useRef<Promise<void> | null>(null);

  useEffect(() => {
    isProvisioningPendingRef.current = isProvisioningPending;
  }, [isProvisioningPending]);

  const beginLoginRoleValidation = useCallback((expectedRole: UserRole) => {
    expectedLoginRoleRef.current = expectedRole;
    isLoginRoleValidationPendingRef.current = true;
    setIsLoginRoleValidationPending(true);
  }, []);

  const clearLoginRoleValidation = useCallback(() => {
    expectedLoginRoleRef.current = null;
    isLoginRoleValidationPendingRef.current = false;
    setIsLoginRoleValidationPending(false);
  }, []);

  const isTransientProfileError = (err: unknown): boolean => {
    if (!(err instanceof ApiError)) return false;
    return err.kind === 'network' || (err.kind === 'http' && err.status >= 500);
  };

  const fetchBackendProfileDetailed = useCallback(
    async (signal?: AbortSignal): Promise<ProfileSyncResult> => {
      const currentUser = firebaseAuth.currentUser;
      if (!currentUser) {
        setProfile(null);
        setEmailVerificationRequired(false);
        setIsProfileLoading(false);
        return { status: 'error', profile: null };
      }

      if (!currentUser.emailVerified) {
        setProfile(null);
        setEmailVerificationRequired(true);
        setProfileError(null);
        setIsProfileLoading(false);
        return { status: 'unverified', profile: null };
      }

      if (inFlightProfileSyncRef.current && inFlightProfileSyncRef.current.uid === currentUser.uid) {
        return inFlightProfileSyncRef.current.promise;
      }

      const requestId = ++profileRequestIdRef.current;
      setIsProfileLoading(true);
      setProfileError(null);

      const runSync = async (): Promise<ProfileSyncResult> => {
        try {
          let me: BackendMeProfile;
          try {
            me = await getMe(signal);
          } catch (firstErr) {
            if (signal?.aborted || requestId !== profileRequestIdRef.current) {
              return (
                (await inFlightProfileSyncRef.current?.promise) ?? {
                  status: 'error',
                  profile: null,
                }
              );
            }
            if (isTransientProfileError(firstErr)) {
              me = await getMe(signal);
            } else {
              throw firstErr;
            }
          }

          if (signal?.aborted || requestId !== profileRequestIdRef.current) {
            return (
              (await inFlightProfileSyncRef.current?.promise) ?? {
                status: 'error',
                profile: null,
              }
            );
          }
          setProfile(me);
          const needsVerification = !me.email_verified;
          setEmailVerificationRequired(needsVerification);
          setProfileError(null);
          return {
            status: needsVerification ? 'unverified' : 'verified',
            profile: me,
          };
        } catch (err) {
          if (signal?.aborted) return { status: 'error', profile: null };
          if (err instanceof DOMException && err.name === 'AbortError') {
            return { status: 'error', profile: null };
          }
          if (requestId !== profileRequestIdRef.current) {
            return (
              (await inFlightProfileSyncRef.current?.promise) ?? {
                status: 'error',
                profile: null,
              }
            );
          }

          if (err instanceof ApiError) {
            if (err.kind === 'unauthorized') {
              setProfile(null);
              setEmailVerificationRequired(false);
              setProfileError(err.message);
              return { status: 'error', profile: null };
            }
            if (err.status === 403 && err.code === 'EMAIL_VERIFICATION_REQUIRED') {
              setProfile(null);
              setEmailVerificationRequired(true);
              setProfileError(null);
              return { status: 'unverified', profile: null };
            }
            setProfile(null);
            setProfileError(err.message);
            return { status: 'error', profile: null };
          }

          setProfile(null);
          setProfileError('Gagal memuat profil akun dari server. Silakan coba lagi.');
          return { status: 'error', profile: null };
        } finally {
          if (inFlightProfileSyncRef.current?.promise === syncPromise) {
            inFlightProfileSyncRef.current = null;
          }
          if (!signal?.aborted && requestId === profileRequestIdRef.current) {
            setIsProfileLoading(false);
          }
        }
      };

      const syncPromise = runSync();
      inFlightProfileSyncRef.current = { uid: currentUser.uid, promise: syncPromise };
      return syncPromise;
    },
    []
  );

  const fetchBackendProfile = useCallback(
    async (signal?: AbortSignal): Promise<ProfileSyncStatus> => {
      const result = await fetchBackendProfileDetailed(signal);
      return result.status;
    },
    [fetchBackendProfileDetailed]
  );

  const clearProfileState = useCallback(() => {
    profileRequestIdRef.current += 1;
    setProfile(null);
    setEmailVerificationRequired(false);
    setProfileError(null);
    setIsProfileLoading(false);
  }, []);

  useEffect(() => {
    if (Platform.OS === 'web' && typeof window === 'undefined') {
      return;
    }

    let mounted = true;
    let unsubscribe: (() => void) | undefined;

    const initAuth = async () => {
      try {
        await firebaseAuth.authStateReady();
      } catch {
        // Proceed to attach listener even if authStateReady rejects.
      }
      if (!mounted) return;

      unsubscribe = onAuthStateChanged(firebaseAuth, async (nextUser) => {
        const seq = ++authSeqRef.current;

        if (!nextUser) {
          inFlightProfileSyncRef.current = null;
          clearProfileState();
          await clearRecoveryMarker();
          if (!mounted || seq !== authSeqRef.current) return;
          setIsPasswordRecovery(false);
          setFirebaseUser(null);
          setIsAuthLoading(false);
          return;
        }

        const hasValidMarker = await isRecoveryMarkerValidForUser(nextUser.uid);
        if (!mounted || seq !== authSeqRef.current) return;

        setIsPasswordRecovery(hasValidMarker);
        if (!isProvisioningPendingRef.current && !isLoginRoleValidationPendingRef.current) {
          if (!nextUser.emailVerified) {
            setProfile(null);
            setEmailVerificationRequired(true);
            setProfileError(null);
            setIsProfileLoading(false);
          } else {
            setEmailVerificationRequired(false);
            setIsProfileLoading(true);
          }
        }
        setFirebaseUser(nextUser);
        setIsAuthLoading(false);
      });
    };

    void initAuth();

    return () => {
      mounted = false;
      unsubscribe?.();
    };
  }, [clearProfileState]);

  const firebaseUid = firebaseUser?.uid ?? null;
  const firebaseEmailVerified = firebaseUser?.emailVerified ?? false;

  useEffect(() => {
    if (Platform.OS === 'web' && typeof window === 'undefined') {
      return;
    }

    if (!firebaseUid || !firebaseEmailVerified || isProvisioningPending || isLoginRoleValidationPending) {
      return;
    }

    const controller = new AbortController();
    queueMicrotask(() => {
      if (controller.signal.aborted) return;
      void fetchBackendProfile(controller.signal);
    });

    return () => {
      controller.abort();
    };
  }, [firebaseUid, firebaseEmailVerified, isProvisioningPending, isLoginRoleValidationPending, fetchBackendProfile]);

  const refreshProfileDetailed = useCallback(async (): Promise<ProfileSyncResult> => {
    const currentUser = firebaseAuth.currentUser;
    if (!currentUser) return { status: 'error', profile: null };

    setIsProfileLoading(true);
    setProfileError(null);

    try {
      await currentUser.reload();
      await currentUser.getIdToken(true);
      if (firebaseAuth.currentUser) {
        setFirebaseUser(firebaseAuth.currentUser);
      }
    } catch {
      setIsProfileLoading(false);
      setProfileError('Gagal menyegarkan status verifikasi dari Firebase. Periksa koneksi internet Anda.');
      return { status: 'error', profile: null };
    }

    // Clear any stale in-flight check started before reload/getIdToken(true)
    // so GET /api/v1/me uses the newly refreshed token claims.
    inFlightProfileSyncRef.current = null;
    return fetchBackendProfileDetailed();
  }, [fetchBackendProfileDetailed]);

  const refreshProfile = useCallback(async (): Promise<ProfileSyncStatus> => {
    const result = await refreshProfileDetailed();
    return result.status;
  }, [refreshProfileDetailed]);

  const activatePasswordRecovery = useCallback(async () => {
    const targetUserId = firebaseAuth.currentUser?.uid;
    if (targetUserId) {
      await setRecoveryMarker(targetUserId);
    }
    setIsPasswordRecovery(true);
  }, []);

  const clearPasswordRecovery = useCallback(async () => {
    await clearRecoveryMarker();
    setIsPasswordRecovery(false);
  }, []);

  const isAuthenticated = Boolean(firebaseUser);

  const fetchPropertiesPage = useCallback(
    async (offset: number, append: boolean) => {
      if (!firebaseUser || !profile || emailVerificationRequired) {
        return;
      }

      const requestId = ++propertiesRequestIdRef.current;
      setIsPropertiesLoading(true);
      if (!append) {
        setPropertiesError(null);
      }

      try {
        const pageSize = 20;
        const res =
          profile.role === 'OWNER'
            ? await getOwnerProperties({ limit: pageSize, offset })
            : await getProperties({ limit: pageSize, offset });

        if (requestId !== propertiesRequestIdRef.current) return;

        const mapped = res.items.map((item) => mapBackendPropertyToItem(item));
        setProperties((prev) => (append ? [...prev, ...mapped] : mapped));
        setPropertiesTotal(res.total);
        setPropertiesError(null);
      } catch (err) {
        if (requestId !== propertiesRequestIdRef.current) return;
        const msg =
          err instanceof ApiError
            ? err.message
            : 'Gagal memuat daftar properti. Periksa koneksi Anda dan coba lagi.';
        setPropertiesError(msg);
      } finally {
        if (requestId === propertiesRequestIdRef.current) {
          setIsPropertiesLoading(false);
        }
      }
    },
    [firebaseUser, profile, emailVerificationRequired]
  );

  useEffect(() => {
    if (!firebaseUser || !profile || emailVerificationRequired) {
      propertiesRequestIdRef.current += 1;
      return;
    }
    const timer = setTimeout(() => {
      void fetchPropertiesPage(0, false);
    }, 0);
    return () => {
      clearTimeout(timer);
    };
  }, [firebaseUser, profile, emailVerificationRequired, fetchPropertiesPage]);

  const effectiveProperties = useMemo(
    () => (firebaseUser && profile && !emailVerificationRequired ? properties : []),
    [firebaseUser, profile, emailVerificationRequired, properties]
  );

  const effectivePropertiesTotal =
    firebaseUser && profile && !emailVerificationRequired ? propertiesTotal : 0;

  const refreshProperties = useCallback(async () => {
    await fetchPropertiesPage(0, false);
  }, [fetchPropertiesPage]);

  const loadMoreProperties = useCallback(async () => {
    if (isPropertiesLoading || properties.length >= propertiesTotal) return;
    await fetchPropertiesPage(properties.length, true);
  }, [fetchPropertiesPage, isPropertiesLoading, properties.length, propertiesTotal]);

  const hasMoreProperties = properties.length < propertiesTotal;

  const fetchBookings = useCallback(async () => {
    if (!firebaseUser || !profile || emailVerificationRequired) {
      return;
    }

    const requestId = ++bookingsRequestIdRef.current;
    setIsBookingsLoading(true);
    setBookingsError(null);

    try {
      const res =
        profile.role === 'OWNER'
          ? await getOwnerBookings({ limit: 50, offset: 0 })
          : await getTenantBookings({ limit: 50, offset: 0 });

      if (requestId !== bookingsRequestIdRef.current) return;
      setBookings(res.items.map(mapBackendBookingToItem));
      setBookingsError(null);
    } catch (err) {
      if (requestId !== bookingsRequestIdRef.current) return;
      const msg =
        err instanceof ApiError
          ? err.message
          : 'Gagal memuat daftar booking. Periksa koneksi Anda dan coba lagi.';
      setBookingsError(msg);
    } finally {
      if (requestId === bookingsRequestIdRef.current) {
        setIsBookingsLoading(false);
      }
    }
  }, [firebaseUser, profile, emailVerificationRequired]);

  useEffect(() => {
    if (!firebaseUser || !profile || emailVerificationRequired) {
      bookingsRequestIdRef.current += 1;
      return;
    }
    const timer = setTimeout(() => {
      void fetchBookings();
    }, 0);
    return () => {
      clearTimeout(timer);
    };
  }, [firebaseUser, profile, emailVerificationRequired, fetchBookings]);

  const effectiveBookings = useMemo(
    () => (firebaseUser && profile && !emailVerificationRequired ? bookings : []),
    [firebaseUser, profile, emailVerificationRequired, bookings]
  );

  const refreshBookings = useCallback(async () => {
    await fetchBookings();
  }, [fetchBookings]);

  const fetchNotifications = useCallback(
    async (options?: { silent?: boolean }) => {
      const currentUser = firebaseAuth.currentUser;
      if (!currentUser || !currentUser.emailVerified || !profile) {
        return;
      }
      if (notificationsInFlightRef.current) {
        return notificationsInFlightRef.current;
      }

      const requestId = ++notificationsRequestIdRef.current;
      const targetUid = currentUser.uid;
      if (!options?.silent) {
        setIsNotificationsLoading(true);
        setNotificationsError(null);
      }

      const execute = async () => {
        try {
          const res = await getNotifications(20, 0);
          if (
            requestId !== notificationsRequestIdRef.current ||
            firebaseAuth.currentUser?.uid !== targetUid
          ) {
            return;
          }
          setNotifications(res.items.map(mapBackendNotificationToItem));
          setUnreadNotifications(res.unread_count);
          setNotificationsError(null);
        } catch (err) {
          if (
            requestId !== notificationsRequestIdRef.current ||
            firebaseAuth.currentUser?.uid !== targetUid
          ) {
            return;
          }
          if (!options?.silent) {
            setNotificationsError(
              err instanceof ApiError
                ? err.message
                : 'Gagal memuat notifikasi dari server. Silakan coba lagi.'
            );
          }
        } finally {
          if (notificationsInFlightRef.current === runPromise) {
            notificationsInFlightRef.current = null;
          }
          if (
            requestId === notificationsRequestIdRef.current &&
            firebaseAuth.currentUser?.uid === targetUid &&
            !options?.silent
          ) {
            setIsNotificationsLoading(false);
          }
        }
      };

      const runPromise = execute();
      notificationsInFlightRef.current = runPromise;
      return runPromise;
    },
    [profile]
  );

  useEffect(() => {
    if (Platform.OS === 'web' && typeof window === 'undefined') {
      return;
    }

    if (!firebaseUser || !profile || emailVerificationRequired) {
      notificationsRequestIdRef.current += 1;
      notificationsInFlightRef.current = null;
      return;
    }

    const timer = setTimeout(() => {
      void fetchNotifications();
    }, 0);

    const intervalId = setInterval(() => {
      if (Platform.OS === 'web') {
        if (typeof document !== 'undefined' && document.visibilityState !== 'visible') {
          return;
        }
      } else if (AppState.currentState !== 'active') {
        return;
      }
      void fetchNotifications({ silent: true });
    }, 45_000);

    const appStateSub =
      Platform.OS === 'web'
        ? null
        : AppState.addEventListener('change', (nextState) => {
          if (nextState === 'active') {
            void fetchNotifications({ silent: true });
          }
        });

    return () => {
      clearTimeout(timer);
      clearInterval(intervalId);
      appStateSub?.remove();
    };
  }, [firebaseUser, profile, emailVerificationRequired, fetchNotifications]);

  const effectiveNotifications = useMemo(
    () => (firebaseUser && profile && !emailVerificationRequired ? notifications : []),
    [firebaseUser, profile, emailVerificationRequired, notifications]
  );

  const effectiveUnreadNotifications = useMemo(
    () => (firebaseUser && profile && !emailVerificationRequired ? unreadNotifications : 0),
    [firebaseUser, profile, emailVerificationRequired, unreadNotifications]
  );

  const refreshNotifications = useCallback(async () => {
    await fetchNotifications();
  }, [fetchNotifications]);

  const markNotificationAsRead = useCallback(
    async (notificationId: string) => {
      const updated = await markNotificationRead(notificationId);
      const mapped = mapBackendNotificationToItem(updated);
      setNotifications((prev) => prev.map((n) => (n.id === mapped.id ? mapped : n)));
      await fetchNotifications({ silent: true });
    },
    [fetchNotifications]
  );

  const markAllNotificationsAsRead = useCallback(async () => {
    await markAllNotificationsRead();
    const nowIso = new Date().toISOString();
    setNotifications((prev) =>
      prev.map((n) => (n.isRead ? n : { ...n, isRead: true, readAt: n.readAt ?? nowIso }))
    );
    setUnreadNotifications(0);
    await fetchNotifications({ silent: true });
  }, [fetchNotifications]);

  const user = useMemo<UserProfile>(() => {
    if (!profile) {
      return mockUser;
    }
    return {
      id: profile.id,
      fullName: profile.full_name,
      initials: getInitials(profile.full_name),
      email: firebaseUser?.email ?? mockUser.email,
      phone: profile.phone ?? '',
      avatarUrl: profile.avatar_url ?? null,
      role: profile.role,
      isVerified: profile.email_verified && profile.is_active,
    };
  }, [profile, firebaseUser?.email, mockUser]);

  const value = useMemo<AppContextValue>(
    () => ({
      user,
      profile,
      firebaseUser,
      isAuthenticated,
      isAuthLoading,
      isProfileLoading,
      isProvisioningPending,
      setProvisioningPending,
      isLoginRoleValidationPending,
      beginLoginRoleValidation,
      clearLoginRoleValidation,
      isPasswordRecovery,
      emailVerificationRequired,
      profileError,
      refreshProfile,
      refreshProfileDetailed,
      activatePasswordRecovery,
      clearPasswordRecovery,
      properties: effectiveProperties,
      isPropertiesLoading,
      propertiesError,
      propertiesTotal: effectivePropertiesTotal,
      hasMoreProperties,
      refreshProperties,
      loadMoreProperties,
      wishlistIds,
      bookings: effectiveBookings,
      isBookingsLoading,
      bookingsError,
      refreshBookings,
      notifications: effectiveNotifications,
      unreadNotifications: effectiveUnreadNotifications,
      isNotificationsLoading,
      notificationsError,
      refreshNotifications,
      markNotificationAsRead,
      markAllNotificationsAsRead,
      logout: async () => {
        profileRequestIdRef.current += 1;
        authSeqRef.current += 1;
        notificationsRequestIdRef.current += 1;
        notificationsInFlightRef.current = null;
        setProvisioningPending(false);
        clearLoginRoleValidation();
        await clearRecoveryMarker();
        setIsPasswordRecovery(false);
        try {
          await signOut(firebaseAuth);
        } finally {
          setFirebaseUser(null);
          setProfile(null);
          setProperties([]);
          setPropertiesTotal(0);
          setPropertiesError(null);
          setIsPropertiesLoading(false);
          setBookings([]);
          setBookingsError(null);
          setIsBookingsLoading(false);
          setNotifications([]);
          setUnreadNotifications(0);
          setNotificationsError(null);
          setIsNotificationsLoading(false);
          setEmailVerificationRequired(false);
          setProfileError(null);
          setIsProfileLoading(false);
        }
      },
      switchDemoRole: (role) => {
        // Demo role switching is restricted to mock mode and cannot override
        // an authoritative backend profile role.
        if (profile) return;
        setMockUser((prev) => ({ ...prev, role }));
      },
      updateProfile: async ({ fullName, email, phone }) => {
        if (firebaseAuth.currentUser) {
          const trimmedName = fullName.trim();
          const trimmedPhone = phone.trim();
          const updated = await updateMe({
            full_name: trimmedName,
            phone: trimmedPhone ? trimmedPhone : null,
          });
          setProfile(updated);
          setProfileError(null);
          return;
        }
        setMockUser((prev) => {
          const cleanName = fullName.trim() || prev.fullName;
          return {
            ...prev,
            fullName: cleanName,
            initials: getInitials(cleanName),
            email: email.trim() || prev.email,
            phone: phone.trim(),
          };
        });
      },
      uploadAvatar: async (input) => {
        if (!firebaseAuth.currentUser) {
          throw new Error('Silakan masuk terlebih dahulu untuk mengunggah foto profil.');
        }
        const updated = await uploadAvatarApi(input);
        setProfile(updated);
        setProfileError(null);
      },
      deleteAvatar: async () => {
        if (!firebaseAuth.currentUser) {
          throw new Error('Silakan masuk terlebih dahulu untuk menghapus foto profil.');
        }
        const updated = await deleteAvatarApi();
        setProfile(updated);
        setProfileError(null);
      },
      toggleWishlist: (propertyId) => {
        setWishlistIds((prev) =>
          prev.includes(propertyId)
            ? prev.filter((id) => id !== propertyId)
            : [...prev, propertyId]
        );
      },
      createBookingRequest: async ({ roomId, startDate, durationMonths }) => {
        if (user.role === 'OWNER') {
          throw new Error('Pemilik kost tidak diperbolehkan mengajukan sewa.');
        }
        const created = await createBookingApi({
          room_id: roomId,
          start_date: startDate,
          duration_months: durationMonths,
        });
        const mapped = mapBackendBookingToItem(created);
        setBookings((prev) => [mapped, ...prev]);
        void fetchNotifications({ silent: true });
        return mapped;
      },
      updateBookingStatus: async (bookingId, status, note) => {
        let updated;
        if (status === 'APPROVED') {
          updated = await approveOwnerBooking(bookingId, note);
        } else if (status === 'REJECTED') {
          updated = await rejectOwnerBooking(bookingId, note);
        } else if (status === 'CANCELLED') {
          updated = await cancelTenantBooking(bookingId, note);
        } else {
          throw new Error('Perubahan status booking tidak didukung.');
        }
        const mapped = mapBackendBookingToItem(updated);
        setBookings((prev) => prev.map((b) => (b.id === bookingId ? mapped : b)));
        void fetchNotifications({ silent: true });
      },
      addOwnerProperty: (property) => {
        setProperties((prev) => [property, ...prev]);
      },
      updateOwnerProperty: (property) => {
        setProperties((prev) => prev.map((p) => (p.id === property.id ? property : p)));
      },
      removeOwnerProperty: (propertyId) => {
        setProperties((prev) => prev.filter((p) => p.id !== propertyId));
      },
    }),
    [
      user,
      profile,
      firebaseUser,
      isAuthenticated,
      isAuthLoading,
      isProfileLoading,
      isProvisioningPending,
      isLoginRoleValidationPending,
      beginLoginRoleValidation,
      clearLoginRoleValidation,
      isPasswordRecovery,
      emailVerificationRequired,
      profileError,
      refreshProfile,
      refreshProfileDetailed,
      activatePasswordRecovery,
      clearPasswordRecovery,
      effectiveProperties,
      isPropertiesLoading,
      propertiesError,
      effectivePropertiesTotal,
      hasMoreProperties,
      refreshProperties,
      loadMoreProperties,
      wishlistIds,
      effectiveBookings,
      isBookingsLoading,
      bookingsError,
      refreshBookings,
      effectiveNotifications,
      effectiveUnreadNotifications,
      isNotificationsLoading,
      notificationsError,
      refreshNotifications,
      markNotificationAsRead,
      markAllNotificationsAsRead,
      fetchNotifications,
    ]
  );

  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
}

export function useApp() {
  const ctx = useContext(AppContext);
  if (!ctx) {
    throw new Error('useApp must be used within AppProvider');
  }
  return ctx;
}
