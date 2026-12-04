import React, { useState } from 'react';
import {
  ActivityIndicator,
  Modal,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import { Image } from 'expo-image';
import * as ImagePicker from 'expo-image-picker';
import { useRouter } from 'expo-router';

import { AppIcon } from '@/components/ui/app-icon';
import type { AppIconName } from '@/components/ui/app-icon.types';
import { ConfirmDialog, ToastBanner } from '@/components/ui/confirm-dialog';
import { ResponsiveContainer } from '@/components/ui/responsive-container';
import { TabHeader } from '@/components/ui/screen-header';
import { ROUTES } from '@/constants/routes';
import { Palette } from '@/constants/theme';
import { useApp } from '@/context/app-context';
import type { AvatarUploadInput } from '@/lib/api';
import {
  computeFormattedPhoneCursor,
  formatIndonesianPhone,
  normalizePhoneNumber,
} from '@/lib/phone-format';

const MAX_AVATAR_BYTES = 10 * 1024 * 1024;
const ALLOWED_AVATAR_MIME_TYPES = new Set(['image/jpeg', 'image/jpg', 'image/png', 'image/webp']);

export default function ProfilSayaScreen() {
  const router = useRouter();
  const {
    user,
    isAuthenticated,
    wishlistIds,
    bookings,
    switchDemoRole,
    updateProfile,
    uploadAvatar,
    deleteAvatar,
    logout,
  } = useApp();

  const [logoutConfirmOpen, setLogoutConfirmOpen] = useState(false);
  const [editOpen, setEditOpen] = useState(false);
  const [editName, setEditName] = useState(user.fullName);
  const [editEmail, setEditEmail] = useState(user.email);
  const [editPhone, setEditPhone] = useState(() => formatIndonesianPhone(user.phone));
  const [phoneSelection, setPhoneSelection] = useState<{ start: number; end: number } | undefined>(
    undefined
  );
  const [pendingAvatar, setPendingAvatar] = useState<AvatarUploadInput | null>(null);
  const [avatarModalOpen, setAvatarModalOpen] = useState(false);
  const [avatarError, setAvatarError] = useState<string | null>(null);
  const [savingAvatar, setSavingAvatar] = useState(false);
  const [editError, setEditError] = useState<string | null>(null);
  const [savingProfile, setSavingProfile] = useState(false);
  const [toastMsg, setToastMsg] = useState<string | null>(null);

  const showToast = (msg: string) => {
    setToastMsg(msg);
    setTimeout(() => setToastMsg(null), 2600);
  };

  const openEditModal = () => {
    const formattedPhone = formatIndonesianPhone(user.phone);
    setEditName(user.fullName);
    setEditEmail(user.email);
    setEditPhone(formattedPhone);
    setPhoneSelection(undefined);
    setEditError(null);
    setEditOpen(true);
  };

  const handlePickAvatar = async () => {
    if (savingAvatar) return;
    if (!isAuthenticated) {
      showToast('Silakan masuk terlebih dahulu untuk mengganti foto profil.');
      return;
    }

    setAvatarError(null);

    const permission = await ImagePicker.requestMediaLibraryPermissionsAsync();
    if (!permission.granted) {
      showToast('Izin akses galeri diperlukan untuk memilih foto profil.');
      return;
    }

    const result = await ImagePicker.launchImageLibraryAsync({
      mediaTypes: ['images'],
      allowsEditing: true,
      aspect: [1, 1],
      quality: 0.9,
    });

    if (result.canceled || !result.assets?.length) {
      return;
    }

    const asset = result.assets[0];
    if (typeof asset.fileSize === 'number' && asset.fileSize > MAX_AVATAR_BYTES) {
      const msg = 'Ukuran foto maksimal 10 MB.';
      if (avatarModalOpen) {
        setAvatarError(msg);
      } else {
        showToast(msg);
      }
      return;
    }
    if (asset.mimeType && !ALLOWED_AVATAR_MIME_TYPES.has(asset.mimeType.toLowerCase())) {
      const msg = 'Format foto harus JPEG, PNG, atau WebP.';
      if (avatarModalOpen) {
        setAvatarError(msg);
      } else {
        showToast(msg);
      }
      return;
    }

    setPendingAvatar({
      uri: asset.uri,
      fileName: asset.fileName ?? 'avatar.jpg',
      mimeType: asset.mimeType ?? 'image/jpeg',
    });
    setAvatarModalOpen(true);
  };

  const handleCancelAvatar = () => {
    if (savingAvatar) return;
    setPendingAvatar(null);
    setAvatarError(null);
    setAvatarModalOpen(false);
  };

  const handleSaveAvatar = async () => {
    if (!pendingAvatar || savingAvatar) return;
    setAvatarError(null);
    setSavingAvatar(true);
    try {
      await uploadAvatar(pendingAvatar);
      setPendingAvatar(null);
      setAvatarModalOpen(false);
      showToast('Foto profil berhasil diperbarui.');
    } catch (err) {
      const msg =
        err instanceof Error && err.message
          ? err.message
          : 'Gagal mengunggah foto profil. Silakan coba lagi.';
      setAvatarError(msg);
    } finally {
      setSavingAvatar(false);
    }
  };

  const handleDeleteAvatar = async () => {
    if (savingAvatar) return;
    setAvatarError(null);
    setSavingAvatar(true);
    try {
      await deleteAvatar();
      setPendingAvatar(null);
      setAvatarModalOpen(false);
      showToast('Foto profil berhasil dihapus.');
    } catch (err) {
      const msg =
        err instanceof Error && err.message
          ? err.message
          : 'Gagal menghapus foto profil. Silakan coba lagi.';
      setAvatarError(msg);
    } finally {
      setSavingAvatar(false);
    }
  };

  const handlePhoneChange = (nextText: string) => {
    const formatted = formatIndonesianPhone(nextText);
    const nextCursor = computeFormattedPhoneCursor(editPhone, nextText, formatted);
    setEditPhone(formatted);
    setPhoneSelection({ start: nextCursor, end: nextCursor });
  };

  const handleSaveProfile = async () => {
    const cleanName = editName.trim();
    const cleanEmail = editEmail.trim();
    const normalizedPhone = normalizePhoneNumber(editPhone);

    if (cleanName.length < 2 || cleanName.length > 100) {
      setEditError('Nama lengkap harus terdiri dari 2 hingga 100 karakter.');
      return;
    }
    if (!isAuthenticated && (!cleanEmail || !cleanEmail.includes('@'))) {
      setEditError('Masukkan alamat email yang valid.');
      return;
    }
    if (normalizedPhone) {
      const digits = normalizedPhone.replace(/\D/g, '');
      if (normalizedPhone.length > 20 || digits.length < 8 || digits.length > 15) {
        setEditError('Nomor telepon harus berisi 8–15 digit angka yang valid.');
        return;
      }
    }

    setEditError(null);
    setSavingProfile(true);
    try {
      await updateProfile({
        fullName: cleanName,
        email: cleanEmail,
        phone: normalizedPhone,
      });
      setEditOpen(false);
      showToast('Informasi pribadi berhasil diperbarui.');
    } catch (err) {
      const msg =
        err instanceof Error && err.message
          ? err.message
          : 'Gagal menyimpan informasi pribadi. Silakan coba lagi.';
      setEditError(msg);
    } finally {
      setSavingProfile(false);
    }
  };

  const activeBookingsCount = bookings.filter(
    (b) => b.status === 'APPROVED' || b.status === 'PENDING'
  ).length;
  const historyCount = bookings.length;

  return (
    <View style={styles.screen}>
      <TabHeader title="Profil" />

      <ScrollView
        style={styles.scroll}
        contentContainerStyle={styles.scrollContent}
        showsVerticalScrollIndicator={false}>
        <ResponsiveContainer maxWidth={760}>
          {/* Profile Header Card */}
          <View style={styles.profileCard}>
            <View style={styles.avatarWrap}>
              <Pressable
                accessibilityLabel={user.avatarUrl ? 'Lihat atau hapus foto profil' : 'Foto profil'}
                disabled={!user.avatarUrl}
                onPress={() => {
                  if (user.avatarUrl) {
                    setPendingAvatar(null);
                    setAvatarError(null);
                    setAvatarModalOpen(true);
                  }
                }}
                style={styles.avatarLarge}>
                {user.avatarUrl ? (
                  <Image
                    source={{ uri: user.avatarUrl }}
                    style={styles.avatarLargeImage}
                    contentFit="cover"
                  />
                ) : (
                  <Text style={styles.avatarLargeText}>{user.initials}</Text>
                )}
              </Pressable>
              <Pressable
                accessibilityLabel="Ganti Foto Profil"
                onPress={() => void handlePickAvatar()}
                style={({ pressed }) => [styles.cameraBadge, pressed && styles.pressed]}>
                <AppIcon name="camera" size={14} color="#FFFFFF" />
              </Pressable>
            </View>

            <Text style={styles.userName}>{user.fullName}</Text>

            <View style={styles.verifiedBadge}>
              <AppIcon name="verified" size={15} color={Palette.semantic.success600} />
              <Text style={styles.verifiedBadgeText}>
                {user.role === 'OWNER'
                  ? 'Pemilik Kost Terverifikasi'
                  : 'Pencari Kost Terverifikasi'}
              </Text>
            </View>

            <View style={styles.contactList}>
              <View style={styles.contactRow}>
                <AppIcon name="mail-outline" size={15} color={Palette.neutral[400]} />
                <Text style={styles.contactText}>{user.email}</Text>
              </View>
              <View style={styles.contactRow}>
                <AppIcon name="call" size={15} color={Palette.neutral[400]} />
                <Text style={styles.contactText}>{user.phone}</Text>
                <View style={styles.dotSep} />
                <Text style={styles.ktpText}>KTP Terverifikasi</Text>
              </View>
            </View>
          </View>

          {/* Activity Summary Metrics (3 Columns) */}
          <View style={styles.metricsGrid}>
            <Pressable
              onPress={() => router.push('/bookings')}
              style={({ pressed }) => [styles.metricCard, pressed && styles.pressed]}>
              <View style={[styles.metricIconBox, { backgroundColor: Palette.primary[50] }]}>
                <AppIcon name="bed" size={20} color={Palette.primary[600]} />
              </View>
              <Text style={styles.metricValue}>{activeBookingsCount}</Text>
              <Text style={styles.metricLabel} numberOfLines={1}>
                Booking Aktif
              </Text>
            </Pressable>

            <Pressable
              onPress={() => router.push('/bookings')}
              style={({ pressed }) => [styles.metricCard, pressed && styles.pressed]}>
              <View style={[styles.metricIconBox, { backgroundColor: Palette.neutral[100] }]}>
                <AppIcon name="history" size={20} color={Palette.neutral[700]} />
              </View>
              <Text style={styles.metricValue}>{historyCount}</Text>
              <Text style={styles.metricLabel} numberOfLines={1}>
                Riwayat Sewa
              </Text>
            </Pressable>

            <Pressable
              onPress={() => router.push('/explore')}
              style={({ pressed }) => [styles.metricCard, pressed && styles.pressed]}>
              <View style={[styles.metricIconBox, { backgroundColor: Palette.semantic.danger50 }]}>
                <AppIcon name="heart" size={20} color={Palette.semantic.danger600} />
              </View>
              <Text style={styles.metricValue}>{wishlistIds.length}</Text>
              <Text style={styles.metricLabel} numberOfLines={1}>
                Disimpan
              </Text>
            </Pressable>
          </View>

          {/* Group 1: Penyewaan Saya / Manajemen Properti */}
          <View style={styles.groupSection}>
            <Text style={styles.groupTitle}>
              {user.role === 'OWNER' ? 'MANAJEMEN PROPERTI' : 'PENYEWAAN SAYA'}
            </Text>
            <View style={styles.groupCard}>
              {user.role === 'OWNER' && (
                <>
                  <MenuRow
                    icon="add-business"
                    iconBg={Palette.primary[50]}
                    iconColor={Palette.primary[600]}
                    title="Tambah Properti Kost"
                    subtitle="Daftarkan properti baru dalam 4 langkah"
                    onPress={() => router.push('/owner/properties/new')}
                  />
                  <Divider />
                  <MenuRow
                    icon="business"
                    iconBg={Palette.neutral[100]}
                    iconColor={Palette.neutral[700]}
                    title="Daftar Properti Saya"
                    subtitle="Kelola Draf, Terbit, dan Arsip"
                    onPress={() => router.push(ROUTES.ownerProperties)}
                  />
                  <Divider />
                </>
              )}

              {user.role !== 'OWNER' && (
                <>
                  <MenuRow
                    icon="bookmark"
                    iconBg={Palette.semantic.danger50}
                    iconColor={Palette.semantic.danger600}
                    title="Kost Disimpan (Wishlist)"
                    subtitle={`${wishlistIds.length} properti tersimpan`}
                    onPress={() => router.push('/explore')}
                  />
                  <Divider />
                </>
              )}
              <MenuRow
                icon="badge"
                iconBg={Palette.primary[50]}
                iconColor={Palette.primary[600]}
                title="Dokumen Saya"
                subtitle="KTP & Berkas terverifikasi"
                subtitleColor={Palette.semantic.success600}
                onPress={() => showToast('Dokumen KTP Anda sudah terverifikasi.')}
              />
              <Divider />
              <MenuRow
                icon="receipt"
                iconBg={Palette.neutral[100]}
                iconColor={Palette.neutral[700]}
                title="Riwayat Pembayaran Manual"
                subtitle="Bukti transfer & konfirmasi"
                onPress={() => router.push('/bookings')}
              />
            </View>
          </View>

          {/* Group 2: Mode Pengguna (Preview Switcher) */}
          <View style={styles.groupSection}>
            <Pressable
              onPress={() => {
                const nextRole = user.role === 'TENANT' ? 'OWNER' : 'TENANT';
                switchDemoRole(nextRole);
                showToast(
                  nextRole === 'OWNER'
                    ? 'Mode pratinjau beralih ke Pemilik Kost.'
                    : 'Mode pratinjau beralih ke Pencari Kost.'
                );
              }}
              style={({ pressed }) => [styles.switchBanner, pressed && styles.pressed]}>
              <View style={styles.switchLeft}>
                <View style={[styles.rowIconBox, { backgroundColor: Palette.primary[50] }]}>
                  <AppIcon name="swap-horiz" size={20} color={Palette.primary[600]} />
                </View>
                <View style={styles.rowTextWrap}>
                  <Text style={styles.rowTitle}>
                    {user.role === 'TENANT'
                      ? 'Beralih ke Akun Pemilik Kost'
                      : 'Beralih ke Akun Pencari Kost'}
                  </Text>
                  <Text style={styles.rowSub}>
                    {user.role === 'TENANT'
                      ? 'Kelola dan sewakan properti Anda'
                      : 'Cari dan ajukan sewa kamar kost'}
                  </Text>
                </View>
              </View>
              <AppIcon name="chevron-right" size={20} color={Palette.neutral[400]} />
            </Pressable>
          </View>

          {/* Group 3: Akun & Keamanan */}
          <View style={styles.groupSection}>
            <Text style={styles.groupTitle}>AKUN & KEAMANAN</Text>
            <View style={styles.groupCard}>
              <MenuRow
                icon="person-outline"
                iconBg={Palette.neutral[100]}
                iconColor={Palette.neutral[700]}
                title="Edit Informasi Pribadi"
                onPress={openEditModal}
              />
              <Divider />
              <MenuRow
                icon="lock-reset"
                iconBg={Palette.neutral[100]}
                iconColor={Palette.neutral[700]}
                title="Ubah Kata Sandi"
                onPress={() => router.push('/forgot-password')}
              />
            </View>
          </View>

          {/* Group 4: Bantuan & Legal */}
          <View style={styles.groupSection}>
            <Text style={styles.groupTitle}>BANTUAN & LEGAL</Text>
            <View style={styles.groupCard}>
              <MenuRow
                icon="help"
                iconBg={Palette.neutral[100]}
                iconColor={Palette.neutral[700]}
                title="Pusat Bantuan Kostly & FAQ"
                onPress={() => showToast('Pusat bantuan tersedia 24/7 melalui email support@kostly.id.')}
              />
              <Divider />
              <MenuRow
                icon="gavel"
                iconBg={Palette.neutral[100]}
                iconColor={Palette.neutral[700]}
                title="Kebijakan Privasi & Aturan Kost"
                onPress={() => showToast('Kebijakan Privasi & Ketentuan Layanan Kostly v1.4.2.')}
              />
            </View>
          </View>

          {/* Logout Action */}
          <View style={styles.logoutWrap}>
            <Pressable
              onPress={() => setLogoutConfirmOpen(true)}
              style={({ pressed }) => [styles.logoutBtn, pressed && styles.pressed]}>
              <AppIcon name="logout" size={20} color={Palette.semantic.danger600} />
              <Text style={styles.logoutText}>Keluar dari Akun</Text>
            </Pressable>
            <Text style={styles.versionText}>
              Kostly App v1.4.2 • Platform Sewa Kost Transparan
            </Text>
          </View>
        </ResponsiveContainer>
      </ScrollView>

      <ConfirmDialog
        visible={logoutConfirmOpen}
        title="Keluar dari Akun?"
        message="Anda akan diarahkan ke halaman masuk Kostly."
        confirmLabel="Keluar"
        destructive
        onCancel={() => setLogoutConfirmOpen(false)}
        onConfirm={() => {
          setLogoutConfirmOpen(false);
          logout();
          router.replace('/login');
        }}
      />

      <Modal
        transparent
        visible={editOpen}
        animationType="fade"
        onRequestClose={() => {
          if (!savingProfile) setEditOpen(false);
        }}>
        <Pressable
          style={styles.modalBackdrop}
          onPress={() => {
            if (!savingProfile) setEditOpen(false);
          }}>
          <Pressable style={styles.editModalCard} onPress={() => { }}>
            <View style={styles.editModalHeader}>
              <Text style={styles.editModalTitle}>Edit Informasi Pribadi</Text>
              <Pressable
                accessibilityLabel="Tutup"
                disabled={savingProfile}
                onPress={() => setEditOpen(false)}
                style={styles.modalCloseBtn}>
                <AppIcon name="close" size={20} color={Palette.neutral[500]} />
              </Pressable>
            </View>

            {editError && (
              <View style={styles.editErrorBox}>
                <AppIcon name="error-outline" size={17} color={Palette.semantic.danger600} />
                <Text style={styles.editErrorText}>{editError}</Text>
              </View>
            )}

            <View style={styles.editField}>
              <Text style={styles.editLabel}>Nama Lengkap</Text>
              <TextInput
                value={editName}
                onChangeText={setEditName}
                placeholder="Nama lengkap Anda"
                placeholderTextColor={Palette.neutral[400]}
                style={styles.editInput}
              />
            </View>

            <View style={styles.editField}>
              <Text style={styles.editLabel}>Alamat Email</Text>
              <TextInput
                value={editEmail}
                onChangeText={setEditEmail}
                editable={!isAuthenticated}
                keyboardType="email-address"
                autoCapitalize="none"
                placeholder="email@contoh.com"
                placeholderTextColor={Palette.neutral[400]}
                style={[styles.editInput, isAuthenticated && { opacity: 0.65 }]}
              />
            </View>

            <View style={styles.editField}>
              <Text style={styles.editLabel}>Nomor Telepon / WhatsApp</Text>
              <TextInput
                value={editPhone}
                onChangeText={handlePhoneChange}
                selection={phoneSelection}
                onSelectionChange={(e) => setPhoneSelection(e.nativeEvent.selection)}
                editable={!savingProfile}
                keyboardType="phone-pad"
                placeholder="0812 3456 7890"
                placeholderTextColor={Palette.neutral[400]}
                style={styles.editInput}
              />
            </View>

            <View style={styles.editActions}>
              <Pressable
                disabled={savingProfile}
                onPress={() => setEditOpen(false)}
                style={({ pressed }) => [styles.editCancelBtn, pressed && styles.pressed]}>
                <Text style={styles.editCancelText}>Batal</Text>
              </Pressable>
              <Pressable
                disabled={savingProfile}
                onPress={() => void handleSaveProfile()}
                style={({ pressed }) => [styles.editSaveBtn, pressed && styles.pressed]}>
                {savingProfile ? (
                  <ActivityIndicator size="small" color="#FFFFFF" />
                ) : (
                  <Text style={styles.editSaveText}>Simpan</Text>
                )}
              </Pressable>
            </View>
          </Pressable>
        </Pressable>
      </Modal>

      {/* Dedicated Avatar Preview & Delete Modal */}
      <Modal
        transparent
        visible={avatarModalOpen}
        animationType="fade"
        onRequestClose={handleCancelAvatar}>
        <Pressable style={styles.modalBackdrop} onPress={handleCancelAvatar}>
          <Pressable style={styles.editModalCard} onPress={() => {}}>
            <View style={styles.editModalHeader}>
              <Text style={styles.editModalTitle}>Foto Profil</Text>
              <Pressable
                accessibilityLabel="Tutup"
                disabled={savingAvatar}
                onPress={handleCancelAvatar}
                style={styles.modalCloseBtn}>
                <AppIcon name="close" size={20} color={Palette.neutral[500]} />
              </Pressable>
            </View>

            {avatarError && (
              <View style={styles.editErrorBox}>
                <AppIcon name="error-outline" size={17} color={Palette.semantic.danger600} />
                <Text style={styles.editErrorText}>{avatarError}</Text>
              </View>
            )}

            <View style={styles.avatarModalPreviewWrap}>
              <View style={styles.avatarModalCircle}>
                {pendingAvatar?.uri ? (
                  <Image
                    source={{ uri: pendingAvatar.uri }}
                    style={styles.avatarModalImage}
                    contentFit="cover"
                  />
                ) : user.avatarUrl ? (
                  <Image
                    source={{ uri: user.avatarUrl }}
                    style={styles.avatarModalImage}
                    contentFit="cover"
                  />
                ) : (
                  <Text style={styles.avatarLargeText}>{user.initials}</Text>
                )}
              </View>

              <View style={styles.avatarPickerButtons}>
                <Pressable
                  disabled={savingAvatar}
                  onPress={() => void handlePickAvatar()}
                  style={({ pressed }) => [
                    styles.avatarActionBtn,
                    savingAvatar && { opacity: 0.5 },
                    pressed && styles.pressed,
                  ]}>
                  <AppIcon name="camera" size={15} color={Palette.primary[700]} />
                  <Text style={styles.avatarActionText}>Pilih Foto Lain</Text>
                </Pressable>

                {user.avatarUrl && !pendingAvatar && (
                  <Pressable
                    disabled={savingAvatar}
                    onPress={() => void handleDeleteAvatar()}
                    style={({ pressed }) => [
                      styles.avatarDeleteBtn,
                      savingAvatar && { opacity: 0.5 },
                      pressed && styles.pressed,
                    ]}>
                    <Text style={styles.avatarDeleteText}>Hapus Foto</Text>
                  </Pressable>
                )}
              </View>
              <Text style={styles.avatarHint}>JPEG, PNG, atau WebP • Maks. 10 MB</Text>
            </View>

            <View style={styles.editActions}>
              <Pressable
                disabled={savingAvatar}
                onPress={handleCancelAvatar}
                style={({ pressed }) => [styles.editCancelBtn, pressed && styles.pressed]}>
                <Text style={styles.editCancelText}>Batal</Text>
              </Pressable>
              {pendingAvatar && (
                <Pressable
                  disabled={savingAvatar}
                  onPress={() => void handleSaveAvatar()}
                  style={({ pressed }) => [styles.editSaveBtn, pressed && styles.pressed]}>
                  {savingAvatar ? (
                    <ActivityIndicator size="small" color="#FFFFFF" />
                  ) : (
                    <Text style={styles.editSaveText}>Simpan</Text>
                  )}
                </Pressable>
              )}
            </View>
          </Pressable>
        </Pressable>
      </Modal>

      <ToastBanner visible={!!toastMsg} message={toastMsg ?? ''} type="info" />
    </View>
  );
}

function MenuRow({
  icon,
  iconBg,
  iconColor,
  title,
  subtitle,
  subtitleColor,
  onPress,
}: {
  icon: AppIconName;
  iconBg: string;
  iconColor: string;
  title: string;
  subtitle?: string;
  subtitleColor?: string;
  onPress: () => void;
}) {
  return (
    <Pressable
      onPress={onPress}
      style={({ pressed }) => [styles.menuRow, pressed && styles.menuRowPressed]}>
      <View style={styles.menuLeft}>
        <View style={[styles.rowIconBox, { backgroundColor: iconBg }]}>
          <AppIcon name={icon} size={20} color={iconColor} />
        </View>
        <View style={styles.rowTextWrap}>
          <Text style={styles.rowTitle}>{title}</Text>
          {subtitle && (
            <Text style={[styles.rowSub, subtitleColor ? { color: subtitleColor } : null]}>
              {subtitle}
            </Text>
          )}
        </View>
      </View>
      <AppIcon name="chevron-right" size={20} color={Palette.neutral[400]} />
    </Pressable>
  );
}

function Divider() {
  return <View style={styles.divider} />;
}

const styles = StyleSheet.create({
  screen: {
    flex: 1,
    backgroundColor: Palette.neutral[50],
  },
  scroll: {
    flex: 1,
  },
  scrollContent: {
    paddingHorizontal: 16,
    paddingTop: 16,
    paddingBottom: 36,
  },
  profileCard: {
    backgroundColor: Palette.neutral[0],
    borderRadius: 18,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    padding: 24,
    alignItems: 'center',
  },
  avatarWrap: {
    position: 'relative',
    marginBottom: 14,
  },
  avatarLarge: {
    width: 80,
    height: 80,
    borderRadius: 9999,
    backgroundColor: Palette.primary[100],
    alignItems: 'center',
    justifyContent: 'center',
    overflow: 'hidden',
  },
  avatarLargeImage: {
    width: 80,
    height: 80,
    borderRadius: 9999,
  },
  avatarLargeText: {
    fontSize: 26,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.primary[700],
  },
  cameraBadge: {
    position: 'absolute',
    bottom: 0,
    right: 0,
    width: 28,
    height: 28,
    borderRadius: 9999,
    backgroundColor: Palette.primary[600],
    alignItems: 'center',
    justifyContent: 'center',
    borderWidth: 2,
    borderColor: '#FFFFFF',
  },
  userName: {
    fontSize: 20,
    lineHeight: 28,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
    marginBottom: 6,
  },
  verifiedBadge: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    paddingHorizontal: 12,
    paddingVertical: 5,
    borderRadius: 9999,
    backgroundColor: Palette.semantic.success50,
    marginBottom: 14,
  },
  verifiedBadgeText: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.semantic.success600,
  },
  contactList: {
    alignItems: 'center',
    gap: 5,
  },
  contactRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
  },
  contactText: {
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
  },
  dotSep: {
    width: 4,
    height: 4,
    borderRadius: 9999,
    backgroundColor: Palette.neutral[300],
  },
  ktpText: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.semantic.success600,
  },
  metricsGrid: {
    flexDirection: 'row',
    gap: 10,
    marginTop: 14,
  },
  metricCard: {
    flex: 1,
    backgroundColor: Palette.neutral[0],
    borderRadius: 16,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    paddingVertical: 14,
    paddingHorizontal: 8,
    alignItems: 'center',
  },
  metricIconBox: {
    width: 40,
    height: 40,
    borderRadius: 12,
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 6,
  },
  metricValue: {
    fontSize: 17,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
  },
  metricLabel: {
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
    marginTop: 2,
  },
  groupSection: {
    marginTop: 20,
  },
  groupTitle: {
    fontSize: 12,
    letterSpacing: 0.7,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[500],
    paddingHorizontal: 4,
    marginBottom: 8,
  },
  groupCard: {
    backgroundColor: Palette.neutral[0],
    borderRadius: 16,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    overflow: 'hidden',
  },
  menuRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    padding: 15,
    gap: 12,
  },
  menuRowPressed: {
    backgroundColor: Palette.neutral[50],
  },
  menuLeft: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    flex: 1,
  },
  rowIconBox: {
    width: 36,
    height: 36,
    borderRadius: 10,
    alignItems: 'center',
    justifyContent: 'center',
  },
  rowTextWrap: {
    flex: 1,
  },
  rowTitle: {
    fontSize: 14,
    fontFamily: 'Inter_500Medium',
    fontWeight: '500',
    color: Palette.neutral[900],
  },
  rowSub: {
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
    marginTop: 1,
  },
  divider: {
    height: 1,
    backgroundColor: Palette.neutral[100],
    marginHorizontal: 15,
  },
  switchBanner: {
    backgroundColor: Palette.neutral[0],
    borderRadius: 16,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    padding: 15,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 12,
  },
  switchLeft: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    flex: 1,
  },
  logoutWrap: {
    marginTop: 22,
    gap: 14,
  },
  logoutBtn: {
    backgroundColor: Palette.semantic.danger50,
    borderRadius: 16,
    paddingVertical: 15,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 8,
    borderWidth: 1,
    borderColor: '#FECACA',
  },
  logoutText: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.semantic.danger600,
  },
  versionText: {
    textAlign: 'center',
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[400],
  },
  pressed: {
    opacity: 0.78,
  },
  modalBackdrop: {
    flex: 1,
    backgroundColor: 'rgba(15, 23, 42, 0.4)',
    justifyContent: 'center',
    alignItems: 'center',
    padding: 20,
  },
  editModalCard: {
    width: '100%',
    maxWidth: 440,
    backgroundColor: Palette.neutral[0],
    borderRadius: 18,
    padding: 18,
    gap: 14,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
  },
  editModalHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
  },
  editModalTitle: {
    fontSize: 17,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
  },
  modalCloseBtn: {
    width: 32,
    height: 32,
    borderRadius: 9999,
    alignItems: 'center',
    justifyContent: 'center',
  },
  editErrorBox: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    backgroundColor: Palette.semantic.danger50,
    borderRadius: 10,
    paddingHorizontal: 12,
    paddingVertical: 9,
  },
  editErrorText: {
    flex: 1,
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.semantic.danger600,
  },
  editField: {
    gap: 6,
  },
  editLabel: {
    fontSize: 13,
    fontFamily: 'Inter_500Medium',
    fontWeight: '500',
    color: Palette.neutral[700],
  },
  editInput: {
    backgroundColor: Palette.neutral[100],
    borderRadius: 10,
    paddingHorizontal: 14,
    height: 46,
    fontSize: 14,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[900],
  },
  editActions: {
    flexDirection: 'row',
    gap: 10,
    marginTop: 4,
  },
  editCancelBtn: {
    flex: 1,
    height: 46,
    borderRadius: 12,
    backgroundColor: Palette.neutral[100],
    alignItems: 'center',
    justifyContent: 'center',
  },
  editCancelText: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[700],
  },
  editSaveBtn: {
    flex: 1,
    height: 46,
    borderRadius: 12,
    backgroundColor: Palette.primary[600],
    alignItems: 'center',
    justifyContent: 'center',
  },
  editSaveText: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: '#FFFFFF',
  },
  avatarModalPreviewWrap: {
    alignItems: 'center',
    gap: 12,
    paddingVertical: 8,
    marginBottom: 8,
  },
  avatarModalCircle: {
    width: 112,
    height: 112,
    borderRadius: 56,
    backgroundColor: Palette.primary[100],
    alignItems: 'center',
    justifyContent: 'center',
    overflow: 'hidden',
  },
  avatarModalImage: {
    width: 112,
    height: 112,
    borderRadius: 56,
  },
  avatarPickerButtons: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  avatarActionBtn: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    paddingHorizontal: 12,
    paddingVertical: 7,
    borderRadius: 8,
    backgroundColor: Palette.primary[50],
    borderWidth: 1,
    borderColor: Palette.primary[200],
  },
  avatarActionText: {
    fontSize: 13,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[700],
  },
  avatarDeleteBtn: {
    paddingHorizontal: 10,
    paddingVertical: 7,
    borderRadius: 8,
    backgroundColor: Palette.semantic.danger50,
    borderWidth: 1,
    borderColor: '#FECACA',
  },
  avatarDeleteText: {
    fontSize: 13,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.semantic.danger600,
  },
  avatarHint: {
    fontSize: 11,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
  },
});
