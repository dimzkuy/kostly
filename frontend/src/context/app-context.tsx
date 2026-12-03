import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { Platform } from 'react-native';
import type { Session } from '@supabase/supabase-js';

import { INITIAL_BOOKINGS, MOCK_PROPERTIES } from '@/data/mock-data';
import { ApiError, getMe } from '@/lib/api';
import {
  clearRecoveryMarker,
  isRecoveryMarkerValidForUser,
  setRecoveryMarker,
} from '@/lib/recovery-marker';
import { supabase } from '@/lib/supabase';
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
  session: Session | null;
  isAuthenticated: boolean;
  isAuthLoading: boolean;
  isProfileLoading: boolean;
  isPasswordRecovery: boolean;
  emailVerificationRequired: boolean;
  profileError: string | null;
  refreshProfile: () => Promise<ProfileSyncStatus>;
  activatePasswordRecovery: () => Promise<void>;
  clearPasswordRecovery: () => Promise<void>;
  properties: PropertyItem[];
  wishlistIds: string[];
  bookings: BookingItem[];
  unreadNotifications: number;
  logout: () => Promise<void>;
  switchDemoRole: (role: UserRole) => void;
  updateProfile: (params: { fullName: string; email: string; phone: string }) => void;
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
  const [session, setSession] = useState<Session | null>(null);
  const [isAuthLoading, setIsAuthLoading] = useState<boolean>(true);
  const [isPasswordRecovery, setIsPasswordRecovery] = useState<boolean>(false);
  const [profile, setProfile] = useState<BackendMeProfile | null>(null);
  const [isProfileLoading, setIsProfileLoading] = useState<boolean>(false);
  const [emailVerificationRequired, setEmailVerificationRequired] = useState<boolean>(false);
  const [profileError, setProfileError] = useState<string | null>(null);
  const [properties, setProperties] = useState<PropertyItem[]>(MOCK_PROPERTIES);
  const [wishlistIds, setWishlistIds] = useState<string[]>(['prop-senopati-01', 'prop-kebayoran-02']);
  const [bookings, setBookings] = useState<BookingItem[]>(INITIAL_BOOKINGS);
  const [unreadNotifications, setUnreadNotifications] = useState(2);

  const profileRequestIdRef = useRef(0);
  const authSeqRef = useRef(0);

  const fetchBackendProfile = useCallback(async (signal?: AbortSignal): Promise<ProfileSyncStatus> => {
    const requestId = ++profileRequestIdRef.current;
    setIsProfileLoading(true);
    setProfileError(null);

    try {
      const me = await getMe(signal);
      if (signal?.aborted || requestId !== profileRequestIdRef.current) return 'error';
      setProfile(me);
      const needsVerification = !me.email_verified;
      setEmailVerificationRequired(needsVerification);
      return needsVerification ? 'unverified' : 'verified';
    } catch (err) {
      if (signal?.aborted || requestId !== profileRequestIdRef.current) return 'error';
      if (err instanceof DOMException && err.name === 'AbortError') return 'error';

      if (err instanceof ApiError) {
        if (err.kind === 'unauthorized') {
          setProfile(null);
          setEmailVerificationRequired(false);
          setProfileError(null);
          await clearRecoveryMarker();
          setIsPasswordRecovery(false);
          try {
            await supabase.auth.signOut();
          } finally {
            if (requestId === profileRequestIdRef.current) {
              setSession(null);
            }
          }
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
      setProfileError('Gagal memuat profil pengguna.');
      return 'error';
    } finally {
      if (!signal?.aborted && requestId === profileRequestIdRef.current) {
        setIsProfileLoading(false);
      }
    }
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
    let authEventReceived = false;

    const applyAuthState = async (event: string, nextSession: Session | null) => {
      const seq = ++authSeqRef.current;

      if (!nextSession) {
        clearProfileState();
        await clearRecoveryMarker();
        if (!mounted || seq !== authSeqRef.current) return;
        setIsPasswordRecovery(false);
        setSession(null);
        setIsAuthLoading(false);
        return;
      }

      if (event === 'PASSWORD_RECOVERY') {
        await setRecoveryMarker(nextSession.user.id, nextSession.expires_at);
        if (!mounted || seq !== authSeqRef.current) return;
        setIsPasswordRecovery(true);
        setSession(nextSession);
        setIsAuthLoading(false);
        return;
      }

      const hasValidMarker = await isRecoveryMarkerValidForUser(nextSession.user.id);
      if (!mounted || seq !== authSeqRef.current) return;
      setIsPasswordRecovery(hasValidMarker);
      setSession(nextSession);
      setIsAuthLoading(false);
    };

    const {
      data: { subscription },
    } = supabase.auth.onAuthStateChange((event, nextSession) => {
      if (!mounted) return;
      authEventReceived = true;
      void applyAuthState(event, nextSession);
    });

    supabase.auth
      .getSession()
      .then(({ data }) => {
        if (!mounted || authEventReceived) return;
        void applyAuthState('INITIAL_SESSION', data.session ?? null);
      })
      .catch(() => {
        if (!mounted || authEventReceived) return;
        void applyAuthState('SIGNED_OUT', null);
      });

    return () => {
      mounted = false;
      subscription.unsubscribe();
    };
  }, [clearProfileState]);

  const sessionAccessToken = session?.access_token ?? null;

  useEffect(() => {
    if (Platform.OS === 'web' && typeof window === 'undefined') {
      return;
    }

    if (!sessionAccessToken) {
      profileRequestIdRef.current += 1;
      return;
    }

    const controller = new AbortController();
    const timerId = setTimeout(() => {
      if (controller.signal.aborted) return;
      void fetchBackendProfile(controller.signal);
    }, 0);

    return () => {
      clearTimeout(timerId);
      controller.abort();
    };
  }, [sessionAccessToken, fetchBackendProfile]);

  const refreshProfile = useCallback(async (): Promise<ProfileSyncStatus> => {
    if (!sessionAccessToken) return 'error';
    return fetchBackendProfile();
  }, [sessionAccessToken, fetchBackendProfile]);

  const activatePasswordRecovery = useCallback(async () => {
    let targetUserId = session?.user?.id;
    let targetExpiresAt = session?.expires_at;
    if (!targetUserId) {
      const { data } = await supabase.auth.getSession();
      targetUserId = data.session?.user?.id;
      targetExpiresAt = data.session?.expires_at;
    }
    if (targetUserId) {
      await setRecoveryMarker(targetUserId, targetExpiresAt);
    }
    setIsPasswordRecovery(true);
  }, [session?.user?.id, session?.expires_at]);

  const clearPasswordRecovery = useCallback(async () => {
    await clearRecoveryMarker();
    setIsPasswordRecovery(false);
  }, []);

  const isAuthenticated = Boolean(session);

  const user = useMemo<UserProfile>(() => {
    if (!profile) {
      return mockUser;
    }
    return {
      id: profile.id,
      fullName: profile.full_name,
      initials: getInitials(profile.full_name),
      email: session?.user?.email ?? mockUser.email,
      phone: profile.phone ?? '',
      role: profile.role,
      isVerified: profile.email_verified && profile.is_active,
    };
  }, [profile, session?.user?.email, mockUser]);

  const value = useMemo<AppContextValue>(
    () => ({
      user,
      profile,
      session,
      isAuthenticated,
      isAuthLoading,
      isProfileLoading,
      isPasswordRecovery,
      emailVerificationRequired,
      profileError,
      refreshProfile,
      activatePasswordRecovery,
      clearPasswordRecovery,
      properties,
      wishlistIds,
      bookings,
      unreadNotifications,
      logout: async () => {
        profileRequestIdRef.current += 1;
        authSeqRef.current += 1;
        await clearRecoveryMarker();
        setIsPasswordRecovery(false);
        try {
          await supabase.auth.signOut();
        } finally {
          setSession(null);
          setProfile(null);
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
      updateProfile: ({ fullName, email, phone }) => {
        setMockUser((prev) => {
          const cleanName = fullName.trim() || prev.fullName;
          return {
            ...prev,
            fullName: cleanName,
            initials: getInitials(cleanName),
            email: email.trim() || prev.email,
            phone: phone.trim() || prev.phone,
          };
        });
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
      session,
      isAuthenticated,
      isAuthLoading,
      isProfileLoading,
      isPasswordRecovery,
      emailVerificationRequired,
      profileError,
      refreshProfile,
      activatePasswordRecovery,
      clearPasswordRecovery,
      properties,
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
