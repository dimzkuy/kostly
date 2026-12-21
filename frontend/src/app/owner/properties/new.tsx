import React, { useRef, useState } from 'react';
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
import { useSafeAreaInsets } from 'react-native-safe-area-context';

import { AppIcon } from '@/components/ui/app-icon';
import type { AppIconName } from '@/components/ui/app-icon.types';
import { PropertyMap } from '@/components/map/property-map';
import { ToastBanner } from '@/components/ui/confirm-dialog';
import { ResponsiveContainer } from '@/components/ui/responsive-container';
import { StackHeader } from '@/components/ui/screen-header';
import { ROUTES } from '@/constants/routes';
import { Palette } from '@/constants/theme';
import { useApp } from '@/context/app-context';
import { CITY_OPTIONS } from '@/constants/locations';
import { useFacilities } from '@/hooks/use-facilities';
import {
  ApiError,
  createOwnerProperty,
  mapBackendPropertyToItem,
  type AvatarUploadInput,
} from '@/lib/api';
import type {
  KostGenderType,
  RoomStatus,
} from '@/types/kostly';

interface UploadedPhoto extends AvatarUploadInput {
  id: string;
  tag: string;
}

interface RoomDraft {
  id: string;
  name: string;
  description: string;
  monthlyPriceText: string;
  capacityText: string;
  status: RoomStatus;
  photos: UploadedPhoto[];
}

const MAX_PHOTO_BYTES = 5 * 1024 * 1024;
const ALLOWED_IMAGE_MIMES = new Set(['image/jpeg', 'image/jpg', 'image/png', 'image/webp']);

function createEmptyRoomDraft(index: number): RoomDraft {
  return {
    id: `room-draft-${Date.now()}-${index}`,
    name: index === 1 ? 'Tipe Standar' : `Tipe Kamar ${index}`,
    description: '',
    monthlyPriceText: '',
    capacityText: '1',
    status: 'ACTIVE',
    photos: [],
  };
}

export default function AddPropertyScreen() {
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const { addOwnerProperty } = useApp();
  const {
    facilities: availableFacilities,
    isLoading: facilitiesLoading,
    error: facilitiesError,
    reload: reloadFacilities,
  } = useFacilities();

  const [step, setStep] = useState<1 | 2>(1);
  const [propertyName, setPropertyName] = useState('');
  const [genderType, setGenderType] = useState<KostGenderType>('CAMPUR');
  const [description, setDescription] = useState('');
  const [selectedCityIdx, setSelectedCityIdx] = useState(0);
  const [cityPickerOpen, setCityPickerOpen] = useState(false);
  const [fullAddress, setFullAddress] = useState('');
  const [latitude, setLatitude] = useState<number | null>(null);
  const [longitude, setLongitude] = useState<number | null>(null);
  const [selectedFacilityIds, setSelectedFacilityIds] = useState<string[]>([]);
  const [photos, setPhotos] = useState<UploadedPhoto[]>([]);
  const [rooms, setRooms] = useState<RoomDraft[]>(() => [createEmptyRoomDraft(1)]);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [toastMsg, setToastMsg] = useState<string | null>(null);
  const submittingRef = useRef(false);

  const selectedCity = CITY_OPTIONS[selectedCityIdx];

  const showToast = (msg: string) => {
    setToastMsg(msg);
    setTimeout(() => setToastMsg(null), 2600);
  };

  const toggleFacility = (facilityId: string) => {
    setSelectedFacilityIds((prev) =>
      prev.includes(facilityId)
        ? prev.filter((item) => item !== facilityId)
        : [...prev, facilityId]
    );
  };

  const pickImageAsset = async (): Promise<AvatarUploadInput | null> => {
    const permission = await ImagePicker.requestMediaLibraryPermissionsAsync();
    if (!permission.granted) {
      showToast('Izin akses galeri diperlukan untuk memilih foto.');
      return null;
    }

    const result = await ImagePicker.launchImageLibraryAsync({
      mediaTypes: ['images'],
      allowsEditing: false,
      quality: 0.85,
    });

    if (result.canceled || !result.assets?.length) {
      return null;
    }

    const asset = result.assets[0];
    if (typeof asset.fileSize === 'number' && asset.fileSize > MAX_PHOTO_BYTES) {
      showToast('Ukuran foto maksimal 5 MB.');
      return null;
    }
    if (asset.mimeType && !ALLOWED_IMAGE_MIMES.has(asset.mimeType.toLowerCase())) {
      showToast('Format foto harus JPEG, PNG, atau WebP.');
      return null;
    }

    return {
      uri: asset.uri,
      fileName: asset.fileName ?? 'photo.jpg',
      mimeType: asset.mimeType ?? 'image/jpeg',
    };
  };

  const handlePickPropertyPhoto = async () => {
    if (submitting) return;
    if (photos.length >= 10) {
      showToast('Maksimal 10 foto gedung kost.');
      return;
    }
    const picked = await pickImageAsset();
    if (!picked) return;

    setPhotos((prev) => [
      ...prev,
      {
        ...picked,
        id: `ph-${Date.now()}-${prev.length}`,
        tag: prev.length === 0 ? 'Foto Sampul Utama' : `Area Kost #${prev.length + 1}`,
      },
    ]);
  };

  const handlePickRoomPhoto = async (roomId: string) => {
    if (submitting) return;
    const target = rooms.find((r) => r.id === roomId);
    if (!target) return;
    if (target.photos.length >= 5) {
      showToast('Maksimal 5 foto per kamar.');
      return;
    }
    const picked = await pickImageAsset();
    if (!picked) return;

    setRooms((prev) =>
      prev.map((rm) =>
        rm.id === roomId
          ? {
              ...rm,
              photos: [
                ...rm.photos,
                {
                  ...picked,
                  id: `rph-${Date.now()}-${rm.photos.length}`,
                  tag: `Foto #${rm.photos.length + 1}`,
                },
              ],
            }
          : rm
      )
    );
  };

  const updateRoomField = <K extends keyof RoomDraft>(
    roomId: string,
    field: K,
    value: RoomDraft[K]
  ) => {
    setRooms((prev) => prev.map((rm) => (rm.id === roomId ? { ...rm, [field]: value } : rm)));
  };

  const handleAddRoom = () => {
    if (rooms.length >= 20) {
      showToast('Maksimal 20 kamar per pengajuan.');
      return;
    }
    setRooms((prev) => [...prev, createEmptyRoomDraft(prev.length + 1)]);
  };

  const handleRemoveRoom = (roomId: string) => {
    if (rooms.length <= 1) {
      showToast('Minimal harus ada 1 kamar.');
      return;
    }
    setRooms((prev) => prev.filter((rm) => rm.id !== roomId));
  };

  const validateStep1 = (): string | null => {
    const cleanName = propertyName.trim();
    const cleanAddr = fullAddress.trim();
    if (cleanName.length < 3 || cleanName.length > 120) {
      return 'Nama properti kost harus 3–120 karakter.';
    }
    if (cleanAddr.length < 5 || cleanAddr.length > 300) {
      return 'Alamat lengkap harus 5–300 karakter.';
    }
    return null;
  };

  const handleNextStep = () => {
    const err = validateStep1();
    if (err) {
      setSubmitError(err);
      showToast(err);
      return;
    }
    setSubmitError(null);
    setStep(2);
  };

  const handleSubmitProperty = async (targetStatus: 'DRAFT' | 'PUBLISHED') => {
    if (submittingRef.current) return;

    const step1Err = validateStep1();
    if (step1Err) {
      setSubmitError(step1Err);
      setStep(1);
      return;
    }

    if (rooms.length === 0) {
      setSubmitError('Minimal 1 kamar wajib diisi.');
      return;
    }

    const parsedRooms: {
      name: string;
      description: string;
      monthly_price: number;
      capacity: number;
      status: RoomStatus;
    }[] = [];

    const roomImagesMap: Record<number, AvatarUploadInput[]> = {};

    for (let i = 0; i < rooms.length; i++) {
      const rm = rooms[i];
      const rName = rm.name.trim();
      const price = Number(rm.monthlyPriceText.replace(/\D/g, ''));
      const cap = Number(rm.capacityText.replace(/\D/g, '') || '1');

      if (!rName) {
        setSubmitError(`Nama kamar #${i + 1} wajib diisi.`);
        return;
      }
      if (!Number.isFinite(price) || price <= 0) {
        setSubmitError(`Harga bulanan kamar "${rName}" harus lebih dari 0.`);
        return;
      }
      if (!Number.isFinite(cap) || cap <= 0) {
        setSubmitError(`Kapasitas kamar "${rName}" harus minimal 1 orang.`);
        return;
      }

      parsedRooms.push({
        name: rName,
        description: rm.description.trim(),
        monthly_price: price,
        capacity: cap,
        status: rm.status,
      });
      if (rm.photos.length > 0) {
        roomImagesMap[i] = rm.photos;
      }
    }

    submittingRef.current = true;
    setSubmitting(true);
    setSubmitError(null);

    try {
      const created = await createOwnerProperty({
        name: propertyName.trim(),
        gender_type: genderType,
        description: description.trim(),
        address: fullAddress.trim(),
        city: selectedCity.city,
        province: selectedCity.province,
        latitude,
        longitude,
        status: targetStatus,
        facility_ids: selectedFacilityIds,
        rooms: parsedRooms,
        propertyImages: photos,
        roomImages: roomImagesMap,
      });

      addOwnerProperty(mapBackendPropertyToItem(created, genderType));
      showToast(
        targetStatus === 'PUBLISHED'
          ? 'Properti dan kamar berhasil diterbitkan!'
          : 'Properti dan kamar berhasil disimpan sebagai Draf.'
      );
      setTimeout(() => {
        router.replace(ROUTES.explore);
      }, 450);
    } catch (err) {
      const msg =
        err instanceof ApiError
          ? err.message
          : 'Gagal menyimpan properti ke server. Periksa koneksi Anda dan coba lagi.';
      setSubmitError(msg);
      submittingRef.current = false;
      setSubmitting(false);
    }
  };

  return (
    <View style={styles.screen}>
      <StackHeader title="Tambah Properti" />

      <ScrollView
        style={styles.scroll}
        contentContainerStyle={styles.scrollContent}
        showsVerticalScrollIndicator={false}>
        {/* Stepper Header */}
        <View style={styles.stepperSection}>
          <ResponsiveContainer maxWidth={760}>
            <View style={styles.stepperTop}>
              <View style={styles.stepLabelRow}>
                <View style={styles.stepCircle}>
                  <Text style={styles.stepCircleText}>{step}</Text>
                </View>
                <Text style={styles.stepCountText}>Langkah {step} dari 2</Text>
              </View>
              <View style={styles.draftBadge}>
                <View style={styles.draftDot} />
                <Text style={styles.draftBadgeText}>Status: Draf</Text>
              </View>
            </View>

            <View style={styles.progressTrack}>
              <View style={[styles.progressSeg, styles.progressSegActive]} />
              <View style={[styles.progressSeg, step === 2 && styles.progressSegActive]} />
            </View>

            <View style={styles.stepperFoot}>
              <Text style={styles.stepperCurrent}>
                {step === 1 ? '1. Info Dasar Properti' : '2. Pengaturan Kamar & Tarif'}
              </Text>
              <Text style={styles.stepperNext}>
                {step === 1 ? 'Berikutnya: Kamar & Tarif' : 'Siap disimpan ke server'}
              </Text>
            </View>
          </ResponsiveContainer>
        </View>

        <ResponsiveContainer maxWidth={760}>
          <View style={styles.formContainer}>
            {submitError && (
              <View style={styles.submitErrorBox}>
                <AppIcon name="error-outline" size={18} color={Palette.semantic.danger600} />
                <Text style={styles.submitErrorText}>{submitError}</Text>
              </View>
            )}

            {step === 1 ? (
              <>
            {/* Card 1: Informasi Dasar Kost */}
            <View style={styles.card}>
              <View style={styles.cardHeader}>
                <View style={styles.cardIconBox}>
                  <AppIcon name="business" size={20} color={Palette.primary[600]} />
                </View>
                <View style={styles.cardHeaderText}>
                  <Text style={styles.cardTitle}>Informasi Dasar Kost</Text>
                  <Text style={styles.cardSub}>
                    Nama resmi dan tipe hunian yang dicari penyewa
                  </Text>
                </View>
              </View>

              <View style={styles.fieldGroup}>
                <View style={styles.labelRow}>
                  <Text style={styles.fieldLabel}>
                    Nama Properti Kost <Text style={styles.req}>*</Text>
                  </Text>
                  <Text style={styles.charLimit}>Maks. 60 Karakter</Text>
                </View>
                <View style={styles.inputRow}>
                  <TextInput
                    value={propertyName}
                    onChangeText={setPropertyName}
                    maxLength={60}
                    placeholder="Contoh: Kost Senopati Living Suites"
                    placeholderTextColor={Palette.neutral[400]}
                    style={styles.inputField}
                  />
                  {propertyName.trim().length >= 5 && (
                    <AppIcon
                      name="check-circle"
                      size={20}
                      color={Palette.semantic.success600}
                    />
                  )}
                </View>
                <Text style={styles.helperText}>
                  Gunakan nama yang mudah dikenali dan mencerminkan lokasi.
                </Text>
              </View>

              <View style={styles.fieldGroup}>
                <Text style={styles.fieldLabel}>
                  Kategori Penghuni Kost <Text style={styles.req}>*</Text>
                </Text>
                <View style={styles.genderGroup}>
                  {(
                    [
                      { value: 'CAMPUR', label: 'Campur', icon: 'people' },
                      { value: 'PUTRA', label: 'Putra', icon: 'male' },
                      { value: 'PUTRI', label: 'Putri', icon: 'female' },
                    ] as const
                  ).map((opt) => {
                    const active = genderType === opt.value;
                    return (
                      <Pressable
                        key={opt.value}
                        onPress={() => setGenderType(opt.value)}
                        style={[styles.genderPill, active && styles.genderPillActive]}>
                        <AppIcon
                          name={opt.icon as AppIconName}
                          size={16}
                          color={active ? Palette.primary[700] : Palette.neutral[600]}
                        />
                        <Text
                          style={[
                            styles.genderText,
                            active && styles.genderTextActive,
                          ]}
                          numberOfLines={1}>
                          {opt.label}
                        </Text>
                      </Pressable>
                    );
                  })}
                </View>
              </View>

              <View style={styles.fieldGroup}>
                <View style={styles.labelRow}>
                  <Text style={styles.fieldLabel}>
                    Deskripsi Singkat Kost <Text style={styles.req}>*</Text>
                  </Text>
                  <Text style={styles.charLimit}>{description.length}/500</Text>
                </View>
                <TextInput
                  value={description}
                  onChangeText={setDescription}
                  maxLength={500}
                  multiline
                  numberOfLines={4}
                  placeholder="Jelaskan keunggulan hunian, lingkungan sekitar, dan suasana kost..."
                  placeholderTextColor={Palette.neutral[400]}
                  style={styles.textarea}
                />
              </View>
            </View>

            {/* Card 2: Alamat & Aksesibilitas */}
            <View style={styles.card}>
              <View style={styles.cardHeader}>
                <View style={styles.cardIconBox}>
                  <AppIcon name="location" size={20} color={Palette.primary[600]} />
                </View>
                <View style={styles.cardHeaderText}>
                  <Text style={styles.cardTitle}>Alamat & Aksesibilitas</Text>
                  <Text style={styles.cardSub}>
                    Bantu calon penyewa menemukan hunian dengan akurat
                  </Text>
                </View>
              </View>

              <View style={styles.fieldGroup}>
                <Text style={styles.fieldLabel}>
                  Kota / Area Wilayah <Text style={styles.req}>*</Text>
                </Text>
                <Pressable
                  onPress={() => setCityPickerOpen(true)}
                  style={styles.selectBox}>
                  <Text style={styles.selectText}>{selectedCity.label}</Text>
                  <AppIcon name="chevron-down" size={20} color={Palette.neutral[500]} />
                </Pressable>
              </View>

              <View style={styles.fieldGroup}>
                <Text style={styles.fieldLabel}>
                  Alamat Lengkap & Patokan Terdekat <Text style={styles.req}>*</Text>
                </Text>
                <TextInput
                  value={fullAddress}
                  onChangeText={setFullAddress}
                  placeholder="Contoh: Jl. Senopati Dalam II No. 14"
                  placeholderTextColor={Palette.neutral[400]}
                  style={styles.simpleInput}
                />
                <View style={styles.landmarkPill}>
                  <AppIcon name="location-outline" size={16} color={Palette.primary[600]} />
                  <Text style={styles.landmarkText}>
                    Patokan: 400m di belakang Ashta District 8 Mall
                  </Text>
                </View>
              </View>

              {/* Interactive Location Map */}
              <View style={styles.mapSection}>
                <View style={styles.mapHeaderRow}>
                  <View style={styles.mapPinRow}>
                    <AppIcon name="navigate" size={16} color={Palette.primary[600]} />
                    <Text style={styles.fieldLabel}>Pin Lokasi di Peta (Opsional)</Text>
                  </View>
                  {latitude !== null && longitude !== null ? (
                    <Pressable
                      onPress={() => {
                        setLatitude(null);
                        setLongitude(null);
                        showToast('Pin lokasi direset.');
                      }}
                      style={styles.mapResetBtn}
                    >
                      <Text style={styles.mapResetText}>Reset Lokasi</Text>
                    </Pressable>
                  ) : null}
                </View>

                <PropertyMap
                  latitude={latitude}
                  longitude={longitude}
                  interactive
                  markerTitle={propertyName.trim() || 'Lokasi Kost Baru'}
                  height={250}
                  onChangeCoordinate={(coords) => {
                    if (coords) {
                      setLatitude(coords.latitude);
                      setLongitude(coords.longitude);
                    } else {
                      setLatitude(null);
                      setLongitude(null);
                    }
                  }}
                />

                <View style={styles.mapCoordSummary}>
                  {latitude !== null && longitude !== null ? (
                    <Text style={styles.mapCoordBadge}>
                      Koordinat dipilih: {latitude.toFixed(6)}, {longitude.toFixed(6)}
                    </Text>
                  ) : (
                    <Text style={styles.mapCoordEmpty}>
                      Ketuk peta atau geser marker untuk menentukan titik lokasi kost.
                    </Text>
                  )}
                </View>
              </View>
            </View>

            {/* Card 3: Fasilitas Bersama */}
            <View style={styles.card}>
              <View style={styles.cardHeader}>
                <View style={styles.cardIconBox}>
                  <AppIcon name="room-service" size={20} color={Palette.primary[600]} />
                </View>
                <View style={styles.cardHeaderText}>
                  <Text style={styles.cardTitle}>Fasilitas Kost</Text>
                  <Text style={styles.cardSub}>
                    Pilih fasilitas yang tersedia di kost
                  </Text>
                </View>
              </View>

              {facilitiesLoading ? (
                <View style={styles.facilityStateBox}>
                  <ActivityIndicator size="small" color={Palette.primary[600]} />
                  <Text style={styles.facilitySub}>Memuat daftar fasilitas...</Text>
                </View>
              ) : facilitiesError ? (
                <View style={styles.facilityStateBox}>
                  <Text style={styles.facilityErrorText}>{facilitiesError}</Text>
                  <Pressable onPress={reloadFacilities} style={styles.facilityRetryBtn}>
                    <Text style={styles.facilityRetryText}>Coba Lagi</Text>
                  </Pressable>
                </View>
              ) : availableFacilities.length === 0 ? (
                <View style={styles.facilityStateBox}>
                  <Text style={styles.facilitySub}>Belum ada fasilitas tersedia.</Text>
                </View>
              ) : (
                <View style={styles.facilityGrid}>
                  {availableFacilities.map((fac) => {
                    const checked = selectedFacilityIds.includes(fac.id);
                    return (
                      <Pressable
                        key={fac.id}
                        onPress={() => toggleFacility(fac.id)}
                        style={[styles.facilityOption, checked && styles.facilityOptionActive]}>
                        <View style={[styles.checkSquare, checked && styles.checkSquareActive]}>
                          {checked && <AppIcon name="check" size={13} color="#FFFFFF" />}
                        </View>
                        <View style={styles.facilityTextWrap}>
                          <Text style={styles.facilityLabel} numberOfLines={1}>
                            {fac.name}
                          </Text>
                        </View>
                      </Pressable>
                    );
                  })}
                </View>
              )}
            </View>

            {/* Card 4: Foto Utama Gedung Kost */}
            <View style={styles.card}>
              <View style={styles.photoCardTop}>
                <View style={styles.cardHeader}>
                  <View style={styles.cardIconBox}>
                    <AppIcon name="camera-add" size={20} color={Palette.primary[600]} />
                  </View>
                  <View style={styles.cardHeaderText}>
                    <Text style={styles.cardTitle}>Foto Utama Gedung Kost</Text>
                    <Text style={styles.cardSub}>
                      Maksimal 10 foto (JPG/PNG). Foto fasad & ruang umum
                    </Text>
                  </View>
                </View>
                <View style={styles.photoCountBadge}>
                  <Text style={styles.photoCountText}>{photos.length}/10 Foto</Text>
                </View>
              </View>

              <Pressable
                disabled={submitting}
                onPress={() => void handlePickPropertyPhoto()}
                style={({ pressed }) => [styles.dropzone, pressed && styles.pressed]}>
                <View style={styles.dropzoneIcon}>
                  <AppIcon name="cloud-upload" size={26} color={Palette.primary[600]} />
                </View>
                <Text style={styles.dropzoneTitle}>Ketuk untuk Mengunggah Foto Gedung</Text>
                <Text style={styles.dropzoneSub}>
                  Format JPEG, PNG, atau WebP (maks. 5 MB/foto). Pencahayaan terang menarik penyewa lebih cepat.
                </Text>
              </Pressable>

              <View style={styles.photoGrid}>
                {photos.map((photo, index) => (
                  <View key={photo.id} style={styles.photoTile}>
                    <Image
                      source={{ uri: photo.uri }}
                      style={styles.photoImg}
                      contentFit="cover"
                    />
                    <View
                      style={[
                        styles.photoTag,
                        index === 0 ? styles.photoTagPrimary : styles.photoTagSecondary,
                      ]}>
                      <Text style={styles.photoTagText}>{photo.tag}</Text>
                    </View>
                    <Pressable
                      accessibilityLabel="Hapus Foto"
                      onPress={() =>
                        setPhotos((prev) => prev.filter((item) => item.id !== photo.id))
                      }
                      style={styles.removePhotoBtn}>
                      <AppIcon name="close" size={15} color="#FFFFFF" />
                    </Pressable>
                  </View>
                ))}
              </View>

              <View style={styles.photoNotice}>
                <AppIcon name="verified" size={17} color={Palette.semantic.warning600} />
                <Text style={styles.photoNoticeText}>
                  Foto kamar tidur & kamar mandi pribadi dapat diunggah pada langkah Pengaturan Kamar berikutnya.
                </Text>
              </View>
            </View>
              </>
            ) : (
              <>
                {rooms.map((rm, idx) => (
                  <View key={rm.id} style={styles.card}>
                    <View style={styles.roomHeaderRow}>
                      <View style={styles.cardHeader}>
                        <View style={styles.cardIconBox}>
                          <AppIcon name="bed" size={20} color={Palette.primary[600]} />
                        </View>
                        <View style={styles.cardHeaderText}>
                          <Text style={styles.cardTitle}>Kamar #{idx + 1}</Text>
                          <Text style={styles.cardSub}>Atur tipe kamar, tarif bulanan, dan kapasitas</Text>
                        </View>
                      </View>
                      {rooms.length > 1 && (
                        <Pressable
                          disabled={submitting}
                          onPress={() => handleRemoveRoom(rm.id)}
                          style={({ pressed }) => [styles.removeRoomBtn, pressed && styles.pressed]}>
                          <Text style={styles.removeRoomText}>Hapus</Text>
                        </Pressable>
                      )}
                    </View>

                    <View style={styles.fieldGroup}>
                      <Text style={styles.fieldLabel}>
                        Nama / Tipe Kamar <Text style={styles.req}>*</Text>
                      </Text>
                      <View style={styles.inputRow}>
                        <TextInput
                          value={rm.name}
                          onChangeText={(val) => updateRoomField(rm.id, 'name', val)}
                          editable={!submitting}
                          maxLength={100}
                          placeholder="Contoh: Tipe Deluxe AC"
                          placeholderTextColor={Palette.neutral[400]}
                          style={styles.inputField}
                        />
                      </View>
                    </View>

                    <View style={styles.roomSplitRow}>
                      <View style={[styles.fieldGroup, { flex: 1 }]}>
                        <Text style={styles.fieldLabel}>
                          Harga / Bulan (Rp) <Text style={styles.req}>*</Text>
                        </Text>
                        <View style={styles.inputRow}>
                          <TextInput
                            value={rm.monthlyPriceText}
                            onChangeText={(val) =>
                              updateRoomField(rm.id, 'monthlyPriceText', val.replace(/\D/g, ''))
                            }
                            editable={!submitting}
                            keyboardType="numeric"
                            placeholder="2000000"
                            placeholderTextColor={Palette.neutral[400]}
                            style={styles.inputField}
                          />
                        </View>
                      </View>

                      <View style={[styles.fieldGroup, { width: 110 }]}>
                        <Text style={styles.fieldLabel}>
                          Kapasitas <Text style={styles.req}>*</Text>
                        </Text>
                        <View style={styles.inputRow}>
                          <TextInput
                            value={rm.capacityText}
                            onChangeText={(val) =>
                              updateRoomField(rm.id, 'capacityText', val.replace(/\D/g, ''))
                            }
                            editable={!submitting}
                            keyboardType="numeric"
                            placeholder="1"
                            placeholderTextColor={Palette.neutral[400]}
                            style={styles.inputField}
                          />
                        </View>
                      </View>
                    </View>

                    <View style={styles.fieldGroup}>
                      <Text style={styles.fieldLabel}>Status Kamar</Text>
                      <View style={styles.genderGroup}>
                        {(
                          [
                            { value: 'ACTIVE', label: 'Tersedia' },
                            { value: 'INACTIVE', label: 'Nonaktif' },
                            { value: 'MAINTENANCE', label: 'Perawatan' },
                          ] as const
                        ).map((opt) => {
                          const active = rm.status === opt.value;
                          return (
                            <Pressable
                              key={opt.value}
                              disabled={submitting}
                              onPress={() => updateRoomField(rm.id, 'status', opt.value)}
                              style={[styles.genderPill, active && styles.genderPillActive]}>
                              <Text style={[styles.genderText, active && styles.genderTextActive]}>
                                {opt.label}
                              </Text>
                            </Pressable>
                          );
                        })}
                      </View>
                    </View>

                    <View style={styles.fieldGroup}>
                      <Text style={styles.fieldLabel}>Deskripsi Kamar</Text>
                      <View style={styles.inputRow}>
                        <TextInput
                          value={rm.description}
                          onChangeText={(val) => updateRoomField(rm.id, 'description', val)}
                          editable={!submitting}
                          multiline
                          placeholder="Ukuran kamar, fasilitas dalam kamar, dll."
                          placeholderTextColor={Palette.neutral[400]}
                          style={[styles.inputField, { minHeight: 56, paddingVertical: 8 }]}
                        />
                      </View>
                    </View>

                    <View style={styles.fieldGroup}>
                      <View style={styles.labelRow}>
                        <Text style={styles.fieldLabel}>Foto Kamar ({rm.photos.length}/5)</Text>
                        <Pressable
                          disabled={submitting}
                          onPress={() => void handlePickRoomPhoto(rm.id)}
                          style={styles.facilityRetryBtn}>
                          <Text style={styles.facilityRetryText}>+ Tambah Foto</Text>
                        </Pressable>
                      </View>
                      {rm.photos.length > 0 && (
                        <View style={styles.photoGrid}>
                          {rm.photos.map((rp) => (
                            <View key={rp.id} style={styles.photoTile}>
                              <Image source={{ uri: rp.uri }} style={styles.photoImg} contentFit="cover" />
                              <Pressable
                                accessibilityLabel="Hapus Foto Kamar"
                                disabled={submitting}
                                onPress={() =>
                                  updateRoomField(
                                    rm.id,
                                    'photos',
                                    rm.photos.filter((item) => item.id !== rp.id)
                                  )
                                }
                                style={styles.removePhotoBtn}>
                                <AppIcon name="close" size={15} color="#FFFFFF" />
                              </Pressable>
                            </View>
                          ))}
                        </View>
                      )}
                    </View>
                  </View>
                ))}

                <Pressable
                  disabled={submitting}
                  onPress={handleAddRoom}
                  style={({ pressed }) => [styles.addRoomBtn, pressed && styles.pressed]}>
                  <AppIcon name="add-business" size={18} color={Palette.primary[700]} />
                  <Text style={styles.addRoomText}>Tambah Tipe Kamar Lain</Text>
                </Pressable>
              </>
            )}
          </View>
        </ResponsiveContainer>
      </ScrollView>

      {/* Sticky Bottom Navigation Buttons */}
      <View
        style={[
          styles.stickyFooter,
          { paddingBottom: Math.max(insets.bottom, 14) },
        ]}>
        <ResponsiveContainer maxWidth={760}>
          {step === 1 ? (
            <View style={styles.footerButtons}>
              <Pressable
                disabled={submitting}
                onPress={handleNextStep}
                style={({ pressed }) => [styles.nextBtn, pressed && styles.pressed]}>
                <Text style={styles.nextBtnText}>Lanjut ke Pengaturan Kamar</Text>
                <AppIcon name="arrow-forward" size={19} color="#FFFFFF" />
              </Pressable>
            </View>
          ) : (
            <View style={styles.footerButtons}>
              <Pressable
                disabled={submitting}
                onPress={() => void handleSubmitProperty('PUBLISHED')}
                style={({ pressed }) => [
                  styles.nextBtn,
                  submitting && { opacity: 0.7 },
                  pressed && styles.pressed,
                ]}>
                {submitting ? (
                  <ActivityIndicator size="small" color="#FFFFFF" />
                ) : (
                  <>
                    <Text style={styles.nextBtnText}>Terbitkan Properti</Text>
                    <AppIcon name="check" size={19} color="#FFFFFF" />
                  </>
                )}
              </Pressable>
              <View style={styles.roomFooterRow}>
                <Pressable
                  disabled={submitting}
                  onPress={() => setStep(1)}
                  style={({ pressed }) => [styles.draftBtn, { flex: 1 }, pressed && styles.pressed]}>
                  <Text style={styles.draftBtnText}>Kembali</Text>
                </Pressable>
                <Pressable
                  disabled={submitting}
                  onPress={() => void handleSubmitProperty('DRAFT')}
                  style={({ pressed }) => [styles.draftBtn, { flex: 1 }, pressed && styles.pressed]}>
                  <AppIcon name="bookmark-outline" size={18} color={Palette.neutral[600]} />
                  <Text style={styles.draftBtnText}>Simpan Draf</Text>
                </Pressable>
              </View>
            </View>
          )}
        </ResponsiveContainer>
      </View>

      {/* City Picker Modal */}
      <Modal
        transparent
        visible={cityPickerOpen}
        animationType="fade"
        onRequestClose={() => setCityPickerOpen(false)}>
        <Pressable style={styles.modalBackdrop} onPress={() => setCityPickerOpen(false)}>
          <Pressable style={styles.modalCard} onPress={() => { }}>
            <Text style={styles.modalTitle}>Pilih Kota / Area Wilayah</Text>
            {CITY_OPTIONS.map((city, idx) => {
              const selected = idx === selectedCityIdx;
              return (
                <Pressable
                  key={city.value}
                  onPress={() => {
                    setSelectedCityIdx(idx);
                    setCityPickerOpen(false);
                  }}
                  style={[styles.modalOption, selected && styles.modalOptionActive]}>
                  <Text
                    style={[
                      styles.modalOptionText,
                      selected && styles.modalOptionTextActive,
                    ]}>
                    {city.label}
                  </Text>
                  {selected && (
                    <AppIcon name="check" size={18} color={Palette.primary[600]} />
                  )}
                </Pressable>
              );
            })}
          </Pressable>
        </Pressable>
      </Modal>

      <ToastBanner visible={!!toastMsg} message={toastMsg ?? ''} />
    </View>
  );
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
    paddingBottom: 28,
  },
  stepperSection: {
    backgroundColor: Palette.neutral[0],
    borderBottomWidth: 1,
    borderBottomColor: Palette.neutral[200],
    paddingHorizontal: 16,
    paddingTop: 14,
    paddingBottom: 18,
  },
  stepperTop: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    marginBottom: 10,
  },
  stepLabelRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  stepCircle: {
    width: 24,
    height: 24,
    borderRadius: 9999,
    backgroundColor: Palette.primary[50],
    alignItems: 'center',
    justifyContent: 'center',
  },
  stepCircleText: {
    fontSize: 12,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.primary[600],
  },
  stepCountText: {
    fontSize: 15,
    fontFamily: 'Manrope_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[900],
  },
  draftBadge: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    backgroundColor: Palette.semantic.warning50,
    paddingHorizontal: 10,
    paddingVertical: 4,
    borderRadius: 9999,
  },
  draftDot: {
    width: 6,
    height: 6,
    borderRadius: 9999,
    backgroundColor: Palette.semantic.warning600,
  },
  draftBadgeText: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.semantic.warning600,
  },
  progressTrack: {
    height: 8,
    backgroundColor: Palette.neutral[100],
    borderRadius: 9999,
    padding: 2,
    flexDirection: 'row',
    gap: 4,
    marginBottom: 10,
  },
  progressSeg: {
    flex: 1,
    borderRadius: 9999,
    backgroundColor: Palette.neutral[200],
  },
  progressSegActive: {
    backgroundColor: Palette.primary[600],
  },
  stepperFoot: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
  },
  stepperCurrent: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[600],
  },
  stepperNext: {
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[400],
  },
  formContainer: {
    paddingHorizontal: 16,
    paddingTop: 16,
    gap: 16,
  },
  infoBanner: {
    backgroundColor: Palette.primary[50],
    borderRadius: 14,
    borderWidth: 1,
    borderColor: Palette.primary[100],
    padding: 14,
    flexDirection: 'row',
    alignItems: 'flex-start',
    gap: 10,
  },
  infoTextWrap: {
    flex: 1,
    gap: 3,
  },
  infoTitle: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[800],
  },
  infoDesc: {
    fontSize: 12,
    lineHeight: 18,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[600],
  },
  card: {
    backgroundColor: Palette.neutral[0],
    borderRadius: 16,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    padding: 16,
    gap: 14,
  },
  cardHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    flex: 1,
  },
  cardIconBox: {
    width: 34,
    height: 34,
    borderRadius: 10,
    backgroundColor: Palette.primary[50],
    alignItems: 'center',
    justifyContent: 'center',
  },
  cardHeaderText: {
    flex: 1,
  },
  cardTitle: {
    fontSize: 16,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
  },
  cardSub: {
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
  },
  fieldGroup: {
    gap: 6,
  },
  labelRow: {
    flexDirection: 'row',
    justifyContent: 'space-between',
    alignItems: 'center',
  },
  fieldLabel: {
    fontSize: 13,
    fontFamily: 'Inter_500Medium',
    fontWeight: '500',
    color: Palette.neutral[700],
  },
  req: {
    color: Palette.semantic.danger600,
  },
  charLimit: {
    fontSize: 11,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[400],
  },
  inputRow: {
    backgroundColor: Palette.neutral[100],
    borderRadius: 10,
    paddingHorizontal: 14,
    height: 46,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  inputField: {
    flex: 1,
    fontSize: 14,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[900],
  },
  helperText: {
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
  },
  genderGroup: {
    flexDirection: 'row',
    backgroundColor: Palette.neutral[100],
    borderRadius: 12,
    padding: 4,
    gap: 4,
  },
  genderPill: {
    flex: 1,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 5,
    paddingVertical: 10,
    paddingHorizontal: 6,
    borderRadius: 9,
  },
  genderPillActive: {
    backgroundColor: Palette.neutral[0],
    shadowColor: '#0F172A',
    shadowOffset: { width: 0, height: 1 },
    shadowOpacity: 0.05,
    shadowRadius: 2,
    elevation: 1,
  },
  genderText: {
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.neutral[600],
  },
  genderTextActive: {
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[700],
  },
  textarea: {
    backgroundColor: Palette.neutral[100],
    borderRadius: 10,
    padding: 14,
    minHeight: 100,
    textAlignVertical: 'top',
    fontSize: 14,
    lineHeight: 20,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[900],
  },
  selectBox: {
    backgroundColor: Palette.neutral[100],
    borderRadius: 10,
    height: 46,
    paddingHorizontal: 14,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
  },
  selectText: {
    fontSize: 14,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[900],
  },
  simpleInput: {
    backgroundColor: Palette.neutral[100],
    borderRadius: 10,
    height: 46,
    paddingHorizontal: 14,
    fontSize: 14,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[900],
  },
  landmarkPill: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    backgroundColor: Palette.primary[50],
    padding: 9,
    borderRadius: 10,
    marginTop: 2,
  },
  landmarkText: {
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.primary[700],
    flex: 1,
  },
  mapPreview: {
    borderRadius: 14,
    overflow: 'hidden',
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    backgroundColor: Palette.primary[50],
  },
  mapGridOverlay: {
    height: 112,
    alignItems: 'center',
    justifyContent: 'center',
    gap: 6,
  },
  mapCoordText: {
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.primary[700],
  },
  mapFooterBar: {
    backgroundColor: Palette.neutral[0],
    paddingHorizontal: 12,
    paddingVertical: 10,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    borderTopWidth: 1,
    borderTopColor: Palette.neutral[200],
  },
  mapPinRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
  },
  mapPinLabel: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[800],
  },
  mapChangeLink: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[600],
  },
  facilityGrid: {
    flexDirection: 'row',
    flexWrap: 'wrap',
    gap: 10,
  },
  facilityOption: {
    width: '48.3%',
    backgroundColor: Palette.neutral[50],
    borderRadius: 12,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    padding: 11,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 9,
  },
  facilityOptionActive: {
    borderColor: Palette.primary[200],
    backgroundColor: Palette.primary[50],
  },
  checkSquare: {
    width: 18,
    height: 18,
    borderRadius: 5,
    borderWidth: 1.5,
    borderColor: Palette.neutral[300],
    backgroundColor: Palette.neutral[0],
    alignItems: 'center',
    justifyContent: 'center',
  },
  checkSquareActive: {
    backgroundColor: Palette.primary[600],
    borderColor: Palette.primary[600],
  },
  facilityTextWrap: {
    flex: 1,
  },
  facilityLabel: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[900],
  },
  facilitySub: {
    fontSize: 11,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
  },
  facilityStateBox: {
    alignItems: 'center',
    justifyContent: 'center',
    gap: 8,
    paddingVertical: 16,
  },
  facilityErrorText: {
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.semantic.danger600,
    textAlign: 'center',
  },
  facilityRetryBtn: {
    paddingHorizontal: 14,
    paddingVertical: 7,
    borderRadius: 8,
    backgroundColor: Palette.primary[50],
    borderWidth: 1,
    borderColor: Palette.primary[200],
  },
  facilityRetryText: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[700],
  },
  photoCardTop: {
    flexDirection: 'row',
    alignItems: 'flex-start',
    justifyContent: 'space-between',
    gap: 8,
  },
  photoCountBadge: {
    backgroundColor: Palette.primary[50],
    paddingHorizontal: 9,
    paddingVertical: 4,
    borderRadius: 9999,
  },
  photoCountText: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[600],
  },
  dropzone: {
    backgroundColor: Palette.neutral[50],
    borderRadius: 14,
    borderWidth: 1.5,
    borderStyle: 'dashed',
    borderColor: Palette.primary[200],
    padding: 20,
    alignItems: 'center',
    gap: 6,
  },
  dropzoneIcon: {
    width: 48,
    height: 48,
    borderRadius: 9999,
    backgroundColor: Palette.primary[100],
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 4,
  },
  dropzoneTitle: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[900],
    textAlign: 'center',
  },
  dropzoneSub: {
    fontSize: 12,
    lineHeight: 17,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
    textAlign: 'center',
  },
  photoGrid: {
    flexDirection: 'row',
    flexWrap: 'wrap',
    gap: 10,
  },
  photoTile: {
    width: '48.3%',
    aspectRatio: 4 / 3,
    borderRadius: 12,
    overflow: 'hidden',
    backgroundColor: Palette.neutral[100],
    position: 'relative',
  },
  photoImg: {
    width: '100%',
    height: '100%',
  },
  photoTag: {
    position: 'absolute',
    top: 8,
    left: 8,
    paddingHorizontal: 8,
    paddingVertical: 3,
    borderRadius: 9999,
  },
  photoTagPrimary: {
    backgroundColor: Palette.primary[600],
  },
  photoTagSecondary: {
    backgroundColor: 'rgba(30, 41, 59, 0.8)',
  },
  photoTagText: {
    fontSize: 10,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: '#FFFFFF',
  },
  removePhotoBtn: {
    position: 'absolute',
    top: 8,
    right: 8,
    width: 26,
    height: 26,
    borderRadius: 9999,
    backgroundColor: 'rgba(15, 23, 42, 0.72)',
    alignItems: 'center',
    justifyContent: 'center',
  },
  photoNotice: {
    backgroundColor: Palette.neutral[50],
    borderRadius: 10,
    padding: 10,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  photoNoticeText: {
    flex: 1,
    fontSize: 12,
    lineHeight: 17,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[600],
  },
  stickyFooter: {
    backgroundColor: 'rgba(248, 250, 252, 0.96)',
    borderTopWidth: 1,
    borderTopColor: Palette.neutral[200],
    paddingHorizontal: 16,
    paddingTop: 12,
  },
  footerButtons: {
    gap: 8,
  },
  nextBtn: {
    minHeight: 48,
    borderRadius: 12,
    backgroundColor: Palette.primary[600],
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 8,
  },
  nextBtnText: {
    fontSize: 15,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: '#FFFFFF',
  },
  draftBtn: {
    minHeight: 44,
    borderRadius: 12,
    backgroundColor: Palette.neutral[0],
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 6,
  },
  draftBtnText: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[700],
  },
  modalBackdrop: {
    flex: 1,
    backgroundColor: 'rgba(15, 23, 42, 0.45)',
    justifyContent: 'center',
    alignItems: 'center',
    padding: 20,
  },
  modalCard: {
    width: '100%',
    maxWidth: 400,
    backgroundColor: Palette.neutral[0],
    borderRadius: 16,
    padding: 18,
    gap: 8,
  },
  modalTitle: {
    fontSize: 16,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
    marginBottom: 4,
  },
  modalOption: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 12,
    paddingVertical: 11,
    borderRadius: 10,
  },
  modalOptionActive: {
    backgroundColor: Palette.primary[50],
  },
  modalOptionText: {
    fontSize: 14,
    fontFamily: 'Inter_500Medium',
    color: Palette.neutral[700],
  },
  modalOptionTextActive: {
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[700],
  },
  pressed: {
    opacity: 0.85,
  },
  submitErrorBox: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    padding: 12,
    borderRadius: 12,
    backgroundColor: Palette.semantic.danger50,
    borderWidth: 1,
    borderColor: '#FECACA',
  },
  submitErrorText: {
    flex: 1,
    fontSize: 13,
    fontFamily: 'Inter_500Medium',
    color: Palette.semantic.danger600,
  },
  roomHeaderRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 10,
  },
  removeRoomBtn: {
    paddingHorizontal: 10,
    paddingVertical: 6,
    borderRadius: 8,
    backgroundColor: Palette.semantic.danger50,
    borderWidth: 1,
    borderColor: '#FECACA',
  },
  removeRoomText: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.semantic.danger600,
  },
  roomSplitRow: {
    flexDirection: 'row',
    gap: 10,
  },
  addRoomBtn: {
    minHeight: 46,
    borderRadius: 12,
    borderWidth: 1.5,
    borderStyle: 'dashed',
    borderColor: Palette.primary[300],
    backgroundColor: Palette.primary[50],
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 8,
  },
  addRoomText: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.primary[700],
  },
  roomFooterRow: {
    flexDirection: 'row',
    gap: 8,
  },
  mapSection: {
    gap: 8,
    marginTop: 4,
  },
  mapHeaderRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 8,
  },
  mapResetBtn: {
    paddingHorizontal: 10,
    paddingVertical: 5,
    borderRadius: 8,
    borderWidth: 1,
    borderColor: Palette.neutral[300],
    backgroundColor: Palette.neutral[0],
  },
  mapResetText: {
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.neutral[700],
  },
  mapCoordSummary: {
    paddingHorizontal: 2,
  },
  mapCoordBadge: {
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.primary[700],
  },
  mapCoordEmpty: {
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
  },
});
