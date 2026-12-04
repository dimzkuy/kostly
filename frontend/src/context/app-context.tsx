import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { Platform } from 'react-native';
import { onAuthStateChanged, signOut, type User } from 'firebase/auth';

import { INITIAL_BOOKINGS } from '@/data/mock-data';
import {
  ApiError,
  deleteAvatar as deleteAvatarApi,
  getMe,
  getOwnerProperties,
  getProperties,
  mapBackendPropertyToItem,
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

interface AppContextValue {
  user: UserProfile;
  profile: BackendMeProfile | null;
  firebaseUser: User | null;
  isAuthenticated: boolean;
  isAuthLoading: boolean;
  isProfileLoading: boolean;
  isProvisioningPending: boolean;
  setProvisioningPending: (pending: boolean) => void;
  isPasswordRecovery: boolean;
  emailVerificationRequired: boolean;
  profileError: string | null;
  refreshProfile: () => Promise<ProfileSyncStatus>;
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
  unreadNotifications: number;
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
  }) => BookingItem;
  updateBookingStatus: (bookingId: string, status: BookingItem['status'], note?: string) => void;
  addOwnerProperty: (property: PropertyItem) => void;
  updateOwnerProperty: (property: PropertyItem) => void;
  clearUnreadNotifications: () => void;
}

const AppContext = createContext<AppContextValue | null>(null);

function computeCalendarEndDate(startDateStr: string, durationMonths: number): string {
  const [y, m, d] = startDateStr.split('-').map(Number);
  if (!y || !m || !d) return startDateStr;
  const targetMonthIndex = m - 1 + durationMonths;
  const targetYear = y + Math.floor(targetMonthIndex / 12);
  const normalizedMonth = ((targetMonthIndex % 12) + 12) % 12;
  const lastDayOfTargetMonth = new Date(targetYear, normalizedMonth + 1, 0).getDate();
  const clampedDay = Math.min(d, lastDayOfTargetMonth);
  const mm = String(normalizedMonth + 1).padStart(2, '0');
  const dd = String(clampedDay).padStart(2, '0');
  return `${targetYear}-${mm}-${dd}`;
}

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
  const [isPasswordRecovery, setIsPasswordRecovery] = useState<boolean>(false);
  const [profile, setProfile] = useState<BackendMeProfile | null>(null);
  const [isProfileLoading, setIsProfileLoading] = useState<boolean>(false);
  const [emailVerificationRequired, setEmailVerificationRequired] = useState<boolean>(false);
  const [profileError, setProfileError] = useState<string | null>(null);
  const [properties, setProperties] = useState<PropertyItem[]>([]);
  const [isPropertiesLoading, setIsPropertiesLoading] = useState<boolean>(false);
  const [propertiesError, setPropertiesError] = useState<string | null>(null);
  const [propertiesTotal, setPropertiesTotal] = useState<number>(0);
  const [wishlistIds, setWishlistIds] = useState<string[]>(['prop-senopati-01', 'prop-kebayoran-02']);
  const [bookings, setBookings] = useState<BookingItem[]>(INITIAL_BOOKINGS);
  const [unreadNotifications, setUnreadNotifications] = useState(2);

  const profileRequestIdRef = useRef(0);
  const authSeqRef = useRef(0);
  const inFlightProfileSyncRef = useRef<{
    uid: string;
    promise: Promise<ProfileSyncStatus>;
  } | null>(null);
  const isProvisioningPendingRef = useRef(false);
  const propertiesRequestIdRef = useRef(0);

  useEffect(() => {
    isProvisioningPendingRef.current = isProvisioningPending;
  }, [isProvisioningPending]);

  const isTransientProfileError = (err: unknown): boolean => {
    if (!(err instanceof ApiError)) return false;
    return err.kind === 'network' || (err.kind === 'http' && err.status >= 500);
  };

  const fetchBackendProfile = useCallback(async (signal?: AbortSignal): Promise<ProfileSyncStatus> => {
    const currentUser = firebaseAuth.currentUser;
    if (!currentUser) {
      setProfile(null);
      setEmailVerificationRequired(false);
      setIsProfileLoading(false);
      return 'error';
    }

    if (!currentUser.emailVerified) {
      setProfile(null);
      setEmailVerificationRequired(true);
      setProfileError(null);
      setIsProfileLoading(false);
      return 'unverified';
    }

    if (inFlightProfileSyncRef.current && inFlightProfileSyncRef.current.uid === currentUser.uid) {
      return inFlightProfileSyncRef.current.promise;
    }

    const requestId = ++profileRequestIdRef.current;
    setIsProfileLoading(true);
    setProfileError(null);

    const runSync = async (): Promise<ProfileSyncStatus> => {
      try {
        let me: BackendMeProfile;
        try {
          me = await getMe(signal);
        } catch (firstErr) {
          if (signal?.aborted || requestId !== profileRequestIdRef.current) {
            return inFlightProfileSyncRef.current?.promise ?? 'error';
          }
          if (isTransientProfileError(firstErr)) {
            me = await getMe(signal);
          } else {
            throw firstErr;
          }
        }

        if (signal?.aborted || requestId !== profileRequestIdRef.current) {
          return inFlightProfileSyncRef.current?.promise ?? 'error';
        }
        setProfile(me);
        const needsVerification = !me.email_verified;
        setEmailVerificationRequired(needsVerification);
        setProfileError(null);
        return needsVerification ? 'unverified' : 'verified';
      } catch (err) {
        if (signal?.aborted) return 'error';
        if (err instanceof DOMException && err.name === 'AbortError') return 'error';
        if (requestId !== profileRequestIdRef.current) {
          return inFlightProfileSyncRef.current?.promise ?? 'error';
        }

        if (err instanceof ApiError) {
          if (err.kind === 'unauthorized') {
            setProfile(null);
            setEmailVerificationRequired(false);
            setProfileError(err.message);
            return 'error';
          }
          if (err.status === 403 && err.code === 'EMAIL_VERIFICATION_REQUIRED') {
            setProfile(null);
            setEmailVerificationRequired(true);
            setProfileError(null);
            return 'unverified';
          }
          setProfile(null);
          setProfileError(err.message);
          return 'error';
        }

        setProfile(null);
        setProfileError('Gagal memuat profil akun dari server. Silakan coba lagi.');
        return 'error';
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
  }, []);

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
        if (!isProvisioningPendingRef.current) {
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

    if (!firebaseUid || !firebaseEmailVerified || isProvisioningPending) {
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
  }, [firebaseUid, firebaseEmailVerified, isProvisioningPending, fetchBackendProfile]);

  const refreshProfile = useCallback(async (): Promise<ProfileSyncStatus> => {
    const currentUser = firebaseAuth.currentUser;
    if (!currentUser) return 'error';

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
      return 'error';
    }

    // Clear any stale in-flight check started before reload/getIdToken(true)
    // so GET /api/v1/me uses the newly refreshed token claims.
    inFlightProfileSyncRef.current = null;
    return fetchBackendProfile();
  }, [fetchBackendProfile]);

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
      isPasswordRecovery,
      emailVerificationRequired,
      profileError,
      refreshProfile,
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
      bookings,
      unreadNotifications,
      logout: async () => {
        profileRequestIdRef.current += 1;
        authSeqRef.current += 1;
        setProvisioningPending(false);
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
      createBookingRequest: ({ property, roomId, startDate, durationMonths }) => {
        if (user.role === 'OWNER') {
          throw new Error('Pemilik kost tidak diperbolehkan mengajukan sewa.');
        }
        const room = property.rooms.find((r) => r.id === roomId) ?? property.rooms[0];
        const endDate = computeCalendarEndDate(startDate, durationMonths);
        const newBooking: BookingItem = {
          id: `bk-${Date.now()}`,
          propertyId: property.id,
          propertyName: property.name,
          propertyCity: `${property.city}, ${property.province}`,
          propertyImage: property.imageUrl,
          roomId: room.id,
          roomName: room.name,
          tenantName: user.fullName,
          startDate,
          endDate,
          durationMonths,
          monthlyPriceSnapshot: room.monthlyPrice,
          totalPrice: room.monthlyPrice * durationMonths,
          status: 'PENDING',
          createdAt: new Date().toISOString(),
        };
        setBookings((prev) => [newBooking, ...prev]);
        return newBooking;
      },
      updateBookingStatus: (bookingId, status, note) => {
        setBookings((prev) =>
          prev.map((b) =>
            b.id === bookingId ? { ...b, status, decisionNote: note ?? b.decisionNote } : b
          )
        );
      },
      addOwnerProperty: (property) => {
        setProperties((prev) => [property, ...prev]);
      },
      updateOwnerProperty: (property) => {
        setProperties((prev) => prev.map((p) => (p.id === property.id ? property : p)));
      },
      clearUnreadNotifications: () => {
        setUnreadNotifications(0);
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
      isPasswordRecovery,
      emailVerificationRequired,
      profileError,
      refreshProfile,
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
      bookings,
      unreadNotifications,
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
