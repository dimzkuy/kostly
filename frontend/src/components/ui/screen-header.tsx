import React, { useRef, useState } from 'react';
import { ActivityIndicator, Modal, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { Image } from 'expo-image';
import { useRouter } from 'expo-router';
import { useSafeAreaInsets } from 'react-native-safe-area-context';

import { AppIcon } from '@/components/ui/app-icon';
import type { AppIconName } from '@/components/ui/app-icon.types';
import { ROUTES } from '@/constants/routes';
import { Palette } from '@/constants/theme';
import { useApp } from '@/context/app-context';
import { useResponsive } from '@/hooks/use-responsive';
import { ApiError } from '@/lib/api';
import type { NotificationItem } from '@/types/kostly';

function formatNotifTimestamp(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleDateString('id-ID', {
    day: 'numeric',
    month: 'short',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function getNotifVisual(type: string): { icon: AppIconName; bg: string; color: string } {
  switch (type) {
    case 'BOOKING_APPROVED':
      return {
        icon: 'check-circle',
        bg: Palette.semantic.success50,
        color: Palette.semantic.success600,
      };
    case 'BOOKING_REJECTED':
      return {
        icon: 'close-circle',
        bg: Palette.semantic.danger50,
        color: Palette.semantic.danger600,
      };
    case 'BOOKING_CANCELLED':
      return {
        icon: 'error-outline',
        bg: Palette.semantic.warning50,
        color: Palette.semantic.warning600,
      };
    default:
      return {
        icon: 'receipt',
        bg: Palette.primary[50],
        color: Palette.primary[600],
      };
  }
}

interface TabHeaderProps {
  title: string;
}

export function TabHeader({ title }: TabHeaderProps) {
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const { isMobile } = useResponsive();
  const {
    user,
    notifications,
    unreadNotifications,
    isNotificationsLoading,
    notificationsError,
    refreshNotifications,
    markNotificationAsRead,
    markAllNotificationsAsRead,
    refreshProfile,
  } = useApp();
  const [notifOpen, setNotifOpen] = useState(false);
  const [markingAllRead, setMarkingAllRead] = useState(false);
  const [busyNotifId, setBusyNotifId] = useState<string | null>(null);
  const [notifActionError, setNotifActionError] = useState<string | null>(null);
  const [failedAvatarUrl, setFailedAvatarUrl] = useState<string | null>(null);
  const refreshedForUrlRef = useRef<string | null>(null);

  const activeAvatarUrl =
    user.avatarUrl && failedAvatarUrl !== user.avatarUrl ? user.avatarUrl : null;

  return (
    <>
      <View
        style={[
          styles.tabHeader,
          { paddingTop: isMobile ? Math.max(insets.top, 8) : 12 },
        ]}>
        <View style={[styles.tabHeaderInner, !isMobile && styles.tabHeaderWide]}>
          <View style={styles.titleRow}>
            <Text style={styles.tabTitle} numberOfLines={1}>
              {title}
            </Text>

          </View>

          <View style={styles.rightActions}>
            <Pressable
              accessibilityLabel="Notifikasi"
              onPress={() => {
                setNotifActionError(null);
                setNotifOpen(true);
                void refreshNotifications();
              }}
              style={({ pressed }) => [styles.iconBtn, pressed && styles.pressed]}>
              <AppIcon name="notifications-outline" size={22} color={Palette.neutral[700]} />
              {unreadNotifications > 0 && <View style={styles.unreadDot} />}
            </Pressable>

            <Pressable
              accessibilityLabel="Profil Pengguna"
              onPress={() => router.push('/profile')}
              style={({ pressed }) => [styles.avatarCircle, pressed && styles.pressed]}>
              {activeAvatarUrl ? (
                <Image
                  key={activeAvatarUrl}
                  source={{ uri: activeAvatarUrl }}
                  style={styles.avatarImage}
                  contentFit="cover"
                  cachePolicy="none"
                  onError={() => {
                    setFailedAvatarUrl(activeAvatarUrl);
                    if (refreshedForUrlRef.current !== activeAvatarUrl) {
                      refreshedForUrlRef.current = activeAvatarUrl;
                      void refreshProfile();
                    }
                  }}
                />
              ) : (
                <Text style={styles.avatarInitials}>{user.initials}</Text>
              )}
            </Pressable>
          </View>
        </View>
      </View>

      <Modal
        transparent
        visible={notifOpen}
        animationType="fade"
        onRequestClose={() => setNotifOpen(false)}>
        <Pressable style={styles.modalBackdrop} onPress={() => setNotifOpen(false)}>
          <Pressable style={styles.notifCard} onPress={() => { }}>
            <View style={styles.notifHeader}>
              <Text style={styles.notifTitle}>Notifikasi Terbaru</Text>
              <View style={styles.notifHeaderActions}>
                {unreadNotifications > 0 ? (
                  <Pressable
                    disabled={markingAllRead}
                    onPress={async () => {
                      if (markingAllRead) return;
                      setNotifActionError(null);
                      setMarkingAllRead(true);
                      try {
                        await markAllNotificationsAsRead();
                      } catch (err) {
                        setNotifActionError(
                          err instanceof ApiError
                            ? err.message
                            : 'Gagal menandai semua notifikasi sebagai dibaca.'
                        );
                      } finally {
                        setMarkingAllRead(false);
                      }
                    }}
                    style={({ pressed }) => [
                      styles.markAllBtn,
                      (pressed || markingAllRead) && styles.pressed,
                    ]}>
                    {markingAllRead ? (
                      <ActivityIndicator size="small" color={Palette.primary[600]} />
                    ) : (
                      <Text style={styles.markAllText}>Tandai semua dibaca</Text>
                    )}
                  </Pressable>
                ) : null}
                <Pressable onPress={() => setNotifOpen(false)}>
                  <AppIcon name="close" size={20} color={Palette.neutral[500]} />
                </Pressable>
              </View>
            </View>

            {notifActionError ? (
              <View style={styles.notifActionError}>
                <AppIcon name="error-outline" size={16} color={Palette.semantic.danger600} />
                <Text style={styles.notifActionErrorText}>{notifActionError}</Text>
              </View>
            ) : null}

            {isNotificationsLoading && notifications.length === 0 ? (
              <View style={styles.notifEmpty}>
                <ActivityIndicator size="small" color={Palette.primary[600]} />
                <Text style={styles.notifEmptyBody}>Memuat notifikasi...</Text>
              </View>
            ) : notificationsError && notifications.length === 0 ? (
              <View style={styles.notifEmpty}>
                <AppIcon name="error-outline" size={26} color={Palette.semantic.danger600} />
                <Text style={styles.notifEmptyTitle}>Gagal memuat notifikasi</Text>
                <Text style={styles.notifEmptyBody}>{notificationsError}</Text>
                <Pressable
                  onPress={() => void refreshNotifications()}
                  style={({ pressed }) => [styles.retryBtn, pressed && styles.pressed]}>
                  <Text style={styles.retryBtnText}>Coba Lagi</Text>
                </Pressable>
              </View>
            ) : notifications.length === 0 ? (
              <View style={styles.notifEmpty}>
                <AppIcon name="notifications-outline" size={28} color={Palette.neutral[400]} />
                <Text style={styles.notifEmptyTitle}>Belum ada notifikasi baru</Text>
                <Text style={styles.notifEmptyBody}>
                  Pembaruan status booking dan pengingat penting akan muncul di sini.
                </Text>
              </View>
            ) : (
              <ScrollView
                style={styles.notifScroll}
                contentContainerStyle={styles.notifList}
                showsVerticalScrollIndicator={false}>
                {notifications.map((item: NotificationItem) => {
                  const visual = getNotifVisual(item.type);
                  const isBusy = busyNotifId === item.id;
                  return (
                    <Pressable
                      key={item.id}
                      disabled={isBusy}
                      onPress={async () => {
                        setNotifActionError(null);
                        if (!item.isRead) {
                          setBusyNotifId(item.id);
                          try {
                            await markNotificationAsRead(item.id);
                          } catch (err) {
                            setNotifActionError(
                              err instanceof ApiError
                                ? err.message
                                : 'Gagal menandai notifikasi sebagai dibaca.'
                            );
                            return;
                          } finally {
                            setBusyNotifId(null);
                          }
                        }
                        setNotifOpen(false);
                        if (item.bookingId) {
                          router.push(ROUTES.bookings);
                        }
                      }}
                      style={({ pressed }) => [
                        styles.notifItem,
                        !item.isRead && styles.notifItemUnread,
                        (pressed || isBusy) && styles.pressed,
                      ]}>
                      <View style={[styles.notifIcon, { backgroundColor: visual.bg }]}>
                        <AppIcon name={visual.icon} size={17} color={visual.color} />
                      </View>
                      <View style={styles.notifTextWrap}>
                        <View style={styles.notifItemHeader}>
                          <Text style={styles.notifItemTitle} numberOfLines={1}>
                            {item.title}
                          </Text>
                          {!item.isRead ? <View style={styles.notifItemDot} /> : null}
                        </View>
                        <Text style={styles.notifItemBody}>{item.body}</Text>
                        <Text style={styles.notifItemTime}>
                          {formatNotifTimestamp(item.createdAt)}
                        </Text>
                      </View>
                    </Pressable>
                  );
                })}
              </ScrollView>
            )}
          </Pressable>
        </Pressable>
      </Modal>
    </>
  );
}

interface StackHeaderProps {
  title?: string;
  showBrandLogo?: boolean;
  hideBack?: boolean;
  onBack?: () => void;
}

export function StackHeader({
  title,
  showBrandLogo = false,
  hideBack = false,
  onBack,
}: StackHeaderProps) {
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const { isMobile } = useResponsive();

  const handleBack = () => {
    if (onBack) {
      onBack();
      return;
    }
    if (router.canGoBack()) {
      router.back();
    } else {
      router.replace(ROUTES.home);
    }
  };

  return (
    <View
      style={[
        styles.stackHeader,
        { paddingTop: isMobile ? Math.max(insets.top, 8) : 10 },
      ]}>
      <View style={[styles.stackHeaderInner, !isMobile && styles.tabHeaderWide]}>
        {hideBack ? (
          <View style={styles.headerSpacer} />
        ) : (
          <Pressable
            accessibilityLabel="Kembali"
            onPress={handleBack}
            style={({ pressed }) => [styles.backBtn, pressed && styles.pressed]}>
            <AppIcon name="arrow-back" size={21} color={Palette.neutral[700]} />
          </Pressable>
        )}

        {showBrandLogo ? (
          <View style={styles.brandRow}>
            <Image
              source={require('@/assets/images/kostly-icon.png')}
              style={styles.brandLogo}
              contentFit="contain"
            />
            <Text style={styles.brandTitle}>Kostly</Text>
          </View>
        ) : (
          <Text style={styles.stackTitle} numberOfLines={1}>
            {title ?? ''}
          </Text>
        )}

        <View style={styles.headerSpacer} />
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  tabHeader: {
    backgroundColor: 'rgba(255, 255, 255, 0.96)',
    borderBottomWidth: 1,
    borderBottomColor: Palette.neutral[200],
    zIndex: 20,
  },
  tabHeaderInner: {
    height: 56,
    paddingHorizontal: 16,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    width: '100%',
    alignSelf: 'center',
  },
  tabHeaderWide: {
    maxWidth: 1120,
    paddingHorizontal: 24,
  },
  titleRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    flexShrink: 1,
  },
  tabTitle: {
    fontSize: 20,
    lineHeight: 28,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
  },
  rightActions: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  iconBtn: {
    width: 40,
    height: 40,
    borderRadius: 9999,
    alignItems: 'center',
    justifyContent: 'center',
    position: 'relative',
  },
  unreadDot: {
    position: 'absolute',
    top: 9,
    right: 9,
    width: 8,
    height: 8,
    borderRadius: 9999,
    backgroundColor: Palette.semantic.danger600,
    borderWidth: 1.5,
    borderColor: '#FFFFFF',
  },
  avatarCircle: {
    width: 36,
    height: 36,
    borderRadius: 9999,
    backgroundColor: Palette.primary[100],
    borderWidth: 1,
    borderColor: Palette.primary[200],
    alignItems: 'center',
    justifyContent: 'center',
    overflow: 'hidden',
  },
  avatarImage: {
    width: '100%',
    height: '100%',
  },
  avatarInitials: {
    fontSize: 13,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '700',
    color: Palette.primary[700],
  },
  stackHeader: {
    backgroundColor: 'rgba(248, 250, 252, 0.96)',
    borderBottomWidth: 1,
    borderBottomColor: Palette.neutral[200],
    zIndex: 20,
  },
  stackHeaderInner: {
    height: 56,
    paddingHorizontal: 16,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    width: '100%',
    alignSelf: 'center',
  },
  backBtn: {
    width: 40,
    height: 40,
    borderRadius: 9999,
    alignItems: 'center',
    justifyContent: 'center',
    marginLeft: -8,
  },
  brandRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  brandLogo: {
    width: 24,
    height: 24,
  },
  brandTitle: {
    fontSize: 20,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
  },
  stackTitle: {
    flex: 1,
    fontSize: 18,
    lineHeight: 24,
    fontFamily: 'Manrope_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[900],
    marginLeft: 6,
  },
  headerSpacer: {
    width: 32,
  },
  pressed: {
    opacity: 0.7,
  },
  modalBackdrop: {
    flex: 1,
    backgroundColor: 'rgba(15, 23, 42, 0.35)',
    justifyContent: 'center',
    alignItems: 'center',
    padding: 20,
  },
  notifCard: {
    width: '100%',
    maxWidth: 400,
    backgroundColor: Palette.neutral[0],
    borderRadius: 16,
    padding: 16,
    gap: 12,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
  },
  notifHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
  },
  notifEmpty: {
    alignItems: 'center',
    paddingVertical: 18,
    paddingHorizontal: 12,
    gap: 6,
  },
  notifEmptyTitle: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[800],
  },
  notifEmptyBody: {
    fontSize: 12,
    lineHeight: 18,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
    textAlign: 'center',
  },
  notifTitle: {
    fontSize: 16,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
  },
  notifItem: {
    flexDirection: 'row',
    gap: 10,
    padding: 10,
    borderRadius: 12,
    backgroundColor: Palette.neutral[50],
  },
  notifIcon: {
    width: 32,
    height: 32,
    borderRadius: 10,
    alignItems: 'center',
    justifyContent: 'center',
  },
  notifTextWrap: {
    flex: 1,
    gap: 2,
  },
  notifItemTitle: {
    fontSize: 13,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[900],
  },
  notifItemBody: {
    fontSize: 12,
    lineHeight: 17,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[600],
  },
  notifHeaderActions: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
  },
  markAllBtn: {
    paddingHorizontal: 8,
    paddingVertical: 4,
    borderRadius: 8,
    backgroundColor: Palette.primary[50],
  },
  markAllText: {
    fontSize: 11,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[600],
  },
  notifActionError: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    backgroundColor: Palette.semantic.danger50,
    borderRadius: 10,
    paddingHorizontal: 10,
    paddingVertical: 8,
  },
  notifActionErrorText: {
    flex: 1,
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.semantic.danger600,
  },
  retryBtn: {
    marginTop: 6,
    paddingHorizontal: 14,
    paddingVertical: 8,
    borderRadius: 10,
    backgroundColor: Palette.primary[600],
  },
  retryBtnText: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: '#FFFFFF',
  },
  notifScroll: {
    maxHeight: 340,
  },
  notifList: {
    gap: 8,
  },
  notifItemUnread: {
    backgroundColor: Palette.primary[50],
    borderWidth: 1,
    borderColor: Palette.primary[100],
  },
  notifItemHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 6,
  },
  notifItemDot: {
    width: 7,
    height: 7,
    borderRadius: 4,
    backgroundColor: Palette.primary[600],
  },
  notifItemTime: {
    marginTop: 2,
    fontSize: 11,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[400],
  },
});
