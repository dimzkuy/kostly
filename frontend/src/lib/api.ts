import { Platform } from 'react-native';

import { ENV } from '@/constants/env';
import { firebaseAuth } from '@/lib/firebase';
import type {
  BackendBookingListResponse,
  BackendBookingResponse,
  BackendMeProfile,
  BackendNotificationDTO,
  BackendNotificationListResponse,
  BackendPropertyListResponse,
  BackendPropertyResponse,
  BookingItem,
  FacilityItem,
  KostGenderType,
  NotificationItem,
  PropertyItem,
  PropertyStatus,
  RoomStatus,
  UserRole,
} from '@/types/kostly';

export type ApiErrorKind = 'unauthorized' | 'http' | 'network' | 'parse';

export interface BackendErrorPayload {
  error?: {
    code?: string;
    message?: string;
    details?: Record<string, string>;
  };
}

export class ApiError extends Error {
  readonly kind: ApiErrorKind;
  readonly status: number;
  readonly code: string;
  readonly details?: Record<string, string>;

  constructor(params: {
    kind: ApiErrorKind;
    status: number;
    code: string;
    message: string;
    details?: Record<string, string>;
  }) {
    super(params.message);
    this.name = 'ApiError';
    this.kind = params.kind;
    this.status = params.status;
    this.code = params.code;
    this.details = params.details;
  }
}

export interface ApiRequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
  body?: unknown;
  headers?: Record<string, string>;
  signal?: AbortSignal;
  requiresAuth?: boolean;
  forceRefreshToken?: boolean;
}

export interface ProvisionProfilePayload {
  role: UserRole;
  full_name: string;
}

export interface UpdateMePayload {
  full_name?: string;
  phone?: string | null;
}

export interface AvatarUploadInput {
  uri: string;
  fileName?: string | null;
  mimeType?: string | null;
}

export interface CreatePropertyRoomPayload {
  name: string;
  description: string;
  monthly_price: number;
  capacity: number;
  status: RoomStatus;
}

export interface CreateOwnerPropertyInput {
  name: string;
  gender_type?: KostGenderType;
  description: string;
  address: string;
  city: string;
  province: string;
  latitude?: number | null;
  longitude?: number | null;
  status: Extract<PropertyStatus, 'DRAFT' | 'PUBLISHED'>;
  facility_ids: string[];
  rooms: CreatePropertyRoomPayload[];
  propertyImages: AvatarUploadInput[];
  roomImages: Record<number, AvatarUploadInput[]>;
}

function buildUrl(path: string): string {
  const base = ENV.apiBaseUrl.replace(/\/+$/, '');
  const cleanPath = path.replace(/^\/+/, '');
  return `${base}/${cleanPath}`;
}

function safeParseJson(raw: string): unknown {
  if (!raw.trim()) return null;
  return JSON.parse(raw) as unknown;
}

export async function apiRequest<T>(
  path: string,
  options: ApiRequestOptions = {}
): Promise<T> {
  const {
    method = 'GET',
    body,
    headers: customHeaders = {},
    signal,
    requiresAuth = true,
    forceRefreshToken = false,
  } = options;

  const headers: Record<string, string> = {
    Accept: 'application/json',
    ...customHeaders,
  };

  if (requiresAuth) {
    const currentUser = firebaseAuth.currentUser;
    if (!currentUser) {
      throw new ApiError({
        kind: 'unauthorized',
        status: 401,
        code: 'AUTH_REQUIRED',
        message: 'Sesi autentikasi tidak ditemukan.',
      });
    }

    let idToken: string;
    try {
      idToken = await currentUser.getIdToken(forceRefreshToken);
    } catch (err) {
      const code =
        typeof err === 'object' && err !== null && 'code' in err
          ? String((err as { code?: unknown }).code)
          : '';
      if (code === 'auth/network-request-failed') {
        throw new ApiError({
          kind: 'network',
          status: 0,
          code: 'NETWORK_ERROR',
          message: 'Gagal terhubung ke Firebase untuk menyegarkan sesi.',
        });
      }
      throw new ApiError({
        kind: 'unauthorized',
        status: 401,
        code: 'AUTH_REQUIRED',
        message: 'Sesi autentikasi tidak valid atau kedaluwarsa.',
      });
    }

    if (!idToken) {
      throw new ApiError({
        kind: 'unauthorized',
        status: 401,
        code: 'AUTH_REQUIRED',
        message: 'Token autentikasi tidak tersedia.',
      });
    }
    headers.Authorization = `Bearer ${idToken}`;
  }

  let requestBody: BodyInit | undefined;
  if (body !== undefined) {
    if (typeof FormData !== 'undefined' && body instanceof FormData) {
      requestBody = body;
    } else {
      headers['Content-Type'] = 'application/json';
      requestBody = typeof body === 'string' ? body : JSON.stringify(body);
    }
  }

  let res: Response;
  try {
    res = await fetch(buildUrl(path), {
      method,
      headers,
      body: requestBody,
      signal,
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') {
      throw err;
    }
    throw new ApiError({
      kind: 'network',
      status: 0,
      code: 'NETWORK_ERROR',
      message: 'Gagal terhubung ke server API.',
    });
  }

  // If the backend rejects with 401 and we used a cached token, retry once with a
  // force-refreshed Firebase ID Token to recover cleanly from mid-flight expiration.
  if (res.status === 401 && requiresAuth && !forceRefreshToken && firebaseAuth.currentUser) {
    return apiRequest<T>(path, {
      ...options,
      forceRefreshToken: true,
    });
  }

  let rawText = '';
  try {
    rawText = await res.text();
  } catch {
    throw new ApiError({
      kind: 'network',
      status: res.status,
      code: 'NETWORK_ERROR',
      message: 'Gagal membaca respons dari server.',
    });
  }

  if (res.status === 204 && !rawText.trim()) {
    return undefined as T;
  }

  let parsed: unknown = null;
  if (rawText.trim()) {
    try {
      parsed = safeParseJson(rawText);
    } catch {
      if (!res.ok) {
        const isUnauthorized = res.status === 401;
        throw new ApiError({
          kind: isUnauthorized ? 'unauthorized' : 'http',
          status: res.status,
          code: isUnauthorized
            ? 'AUTH_REQUIRED'
            : res.status === 404
              ? 'RESOURCE_NOT_FOUND'
              : 'HTTP_ERROR',
          message:
            res.status === 404
              ? 'Endpoint server tidak ditemukan (404). Pastikan backend terbaru sedang berjalan.'
              : `Permintaan gagal dengan status ${res.status}.`,
        });
      }
      throw new ApiError({
        kind: 'parse',
        status: res.status,
        code: 'INVALID_RESPONSE',
        message: 'Format respons server tidak valid.',
      });
    }
  }

  if (!res.ok) {
    const errObj = (parsed as BackendErrorPayload | null)?.error;
    const isUnauthorized = res.status === 401;
    throw new ApiError({
      kind: isUnauthorized ? 'unauthorized' : 'http',
      status: res.status,
      code: errObj?.code ?? (isUnauthorized ? 'AUTH_REQUIRED' : 'HTTP_ERROR'),
      message: errObj?.message ?? `Permintaan gagal dengan status ${res.status}.`,
      details: errObj?.details,
    });
  }

  if (!parsed || typeof parsed !== 'object' || !('data' in parsed)) {
    throw new ApiError({
      kind: 'parse',
      status: res.status,
      code: 'INVALID_RESPONSE',
      message: 'Respons server tidak memiliki field data.',
    });
  }

  return (parsed as { data: T }).data;
}

export function getMe(signal?: AbortSignal): Promise<BackendMeProfile> {
  return apiRequest<BackendMeProfile>('/me', {
    method: 'GET',
    signal,
    requiresAuth: true,
  });
}

export function provisionProfile(
  payload: ProvisionProfilePayload,
  signal?: AbortSignal
): Promise<BackendMeProfile> {
  return apiRequest<BackendMeProfile>('/auth/provision', {
    method: 'POST',
    body: payload,
    signal,
    requiresAuth: true,
    forceRefreshToken: true,
  });
}

export function updateMe(
  payload: UpdateMePayload,
  signal?: AbortSignal
): Promise<BackendMeProfile> {
  return apiRequest<BackendMeProfile>('/me', {
    method: 'PATCH',
    body: payload,
    signal,
    requiresAuth: true,
  });
}

async function appendImageToFormData(
  formData: FormData,
  fieldName: string,
  input: AvatarUploadInput,
  fallbackName: string
): Promise<void> {
  const safeName = input.fileName?.trim() || fallbackName;
  const safeType = input.mimeType?.trim() || 'image/jpeg';

  if (Platform.OS === 'web') {
    const fileResponse = await fetch(input.uri);
    const blob = await fileResponse.blob();
    formData.append(fieldName, blob, safeName);
  } else {
    formData.append(fieldName, {
      uri: input.uri,
      name: safeName,
      type: safeType,
    } as unknown as Blob);
  }
}

export async function uploadAvatar(
  input: AvatarUploadInput,
  signal?: AbortSignal
): Promise<BackendMeProfile> {
  const formData = new FormData();
  await appendImageToFormData(formData, 'avatar', input, 'avatar.jpg');

  return apiRequest<BackendMeProfile>('/me/avatar', {
    method: 'POST',
    body: formData,
    signal,
    requiresAuth: true,
  });
}

export function deleteAvatar(signal?: AbortSignal): Promise<BackendMeProfile> {
  return apiRequest<BackendMeProfile>('/me/avatar', {
    method: 'DELETE',
    signal,
    requiresAuth: true,
  });
}

export function getFacilities(signal?: AbortSignal): Promise<FacilityItem[]> {
  return apiRequest<FacilityItem[]>('/facilities', {
    method: 'GET',
    signal,
    requiresAuth: true,
  });
}

export async function createOwnerProperty(
  input: CreateOwnerPropertyInput,
  signal?: AbortSignal
): Promise<BackendPropertyResponse> {
  const formData = new FormData();
  formData.append(
    'payload',
    JSON.stringify({
      name: input.name,
      gender_type: input.gender_type,
      description: input.description,
      address: input.address,
      city: input.city,
      province: input.province,
      latitude: input.latitude ?? null,
      longitude: input.longitude ?? null,
      status: input.status,
      facility_ids: input.facility_ids,
      rooms: input.rooms,
    })
  );

  for (let i = 0; i < input.propertyImages.length; i++) {
    await appendImageToFormData(
      formData,
      'property_images',
      input.propertyImages[i],
      `property-${i + 1}.jpg`
    );
  }

  for (let roomIdx = 0; roomIdx < input.rooms.length; roomIdx++) {
    const imgs = input.roomImages[roomIdx] ?? [];
    for (let j = 0; j < imgs.length; j++) {
      await appendImageToFormData(
        formData,
        `room_images_${roomIdx}`,
        imgs[j],
        `room-${roomIdx + 1}-${j + 1}.jpg`
      );
    }
  }

  return apiRequest<BackendPropertyResponse>('/owner/properties', {
    method: 'POST',
    body: formData,
    signal,
    requiresAuth: true,
  });
}

function buildPaginationQuery(params?: { limit?: number; offset?: number }): string {
  const qs = new URLSearchParams();
  if (typeof params?.limit === 'number') {
    qs.set('limit', String(params.limit));
  }
  if (typeof params?.offset === 'number') {
    qs.set('offset', String(params.offset));
  }
  const encoded = qs.toString();
  return encoded ? `?${encoded}` : '';
}

export function getOwnerProperties(
  params?: { limit?: number; offset?: number },
  signal?: AbortSignal
): Promise<BackendPropertyListResponse> {
  return apiRequest<BackendPropertyListResponse>(
    `/owner/properties${buildPaginationQuery(params)}`,
    {
      method: 'GET',
      signal,
      requiresAuth: true,
    }
  );
}

export function getProperties(
  params?: { limit?: number; offset?: number },
  signal?: AbortSignal
): Promise<BackendPropertyListResponse> {
  return apiRequest<BackendPropertyListResponse>(
    `/properties${buildPaginationQuery(params)}`,
    {
      method: 'GET',
      signal,
      requiresAuth: true,
    }
  );
}

export function getOwnerPropertyById(
  id: string,
  signal?: AbortSignal
): Promise<BackendPropertyResponse> {
  return apiRequest<BackendPropertyResponse>(`/owner/properties/${encodeURIComponent(id)}`, {
    method: 'GET',
    signal,
    requiresAuth: true,
  });
}

export function getPropertyById(
  id: string,
  signal?: AbortSignal
): Promise<BackendPropertyResponse> {
  return apiRequest<BackendPropertyResponse>(`/properties/${encodeURIComponent(id)}`, {
    method: 'GET',
    signal,
    requiresAuth: true,
  });
}

export interface UpdateOwnerPropertyInput {
  name: string;
  gender_type: KostGenderType;
  description: string;
  address: string;
  city: string;
  province: string;
  latitude?: number | null;
  longitude?: number | null;
  status?: PropertyStatus;
  facility_ids: string[];
  remove_image_ids?: string[];
  coverImage?: AvatarUploadInput | null;
  galleryImages?: AvatarUploadInput[];
}

export async function updateOwnerProperty(
  id: string,
  input: UpdateOwnerPropertyInput,
  signal?: AbortSignal
): Promise<BackendPropertyResponse> {
  const hasFiles = Boolean(input.coverImage) || Boolean(input.galleryImages?.length);
  const payload = {
    name: input.name,
    gender_type: input.gender_type,
    description: input.description,
    address: input.address,
    city: input.city,
    province: input.province,
    latitude: input.latitude ?? null,
    longitude: input.longitude ?? null,
    status: input.status,
    facility_ids: input.facility_ids,
    remove_image_ids: input.remove_image_ids,
  };

  if (hasFiles) {
    const formData = new FormData();
    formData.append('payload', JSON.stringify(payload));
    if (input.coverImage) {
      await appendImageToFormData(formData, 'cover_image', input.coverImage, 'cover.jpg');
    }
    if (input.galleryImages) {
      for (let i = 0; i < input.galleryImages.length; i++) {
        await appendImageToFormData(
          formData,
          'gallery_images',
          input.galleryImages[i],
          `gallery-${i + 1}.jpg`
        );
      }
    }
    return apiRequest<BackendPropertyResponse>(`/owner/properties/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: formData,
      signal,
      requiresAuth: true,
    });
  }

  return apiRequest<BackendPropertyResponse>(`/owner/properties/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
    signal,
    requiresAuth: true,
  });
}

export async function deleteOwnerProperty(
  id: string,
  signal?: AbortSignal
): Promise<{ deleted: boolean; id: string }> {
  return apiRequest<{ deleted: boolean; id: string }>(
    `/owner/properties/${encodeURIComponent(id)}`,
    {
      method: 'DELETE',
      signal,
      requiresAuth: true,
    }
  );
}

export function mapBackendPropertyToItem(
  prop: BackendPropertyResponse,
  genderType: KostGenderType = 'CAMPUR'
): PropertyItem {
  const sortedImages = [...(prop.images ?? [])].sort((a, b) => a.sort_order - b.sort_order);
  const imageUrls = sortedImages
    .map((img) => img.url ?? '')
    .filter((u) => u.length > 0);
  const coverUrl = imageUrls[0] ?? '';
  const galleryUrls = imageUrls.slice(1);
  const rooms = prop.rooms ?? [];
  const prices = rooms.map((r) => r.monthly_price).filter((p) => p > 0);
  const startingPrice = prices.length > 0 ? Math.min(...prices) : 0;

  return {
    id: prop.id,
    ownerId: prop.owner_id,
    name: prop.name,
    description: prop.description ?? '',
    address: prop.address,
    city: prop.city,
    province: prop.province,
    latitude: typeof prop.latitude === 'number' ? prop.latitude : null,
    longitude: typeof prop.longitude === 'number' ? prop.longitude : null,
    genderType: prop.gender_type ?? genderType,
    status: prop.status,
    verified: false,
    rating: 0,
    reviewCount: 0,
    photoCount: imageUrls.length,
    imageUrl: coverUrl,
    gallery: galleryUrls,
    startingPrice,
    facilities: prop.facilities ?? [],
    hasBookingHistory: prop.has_booking_history,
    rooms: rooms.map((rm) => ({
      id: rm.id,
      propertyId: rm.property_id,
      name: rm.name,
      description: rm.description ?? '',
      monthlyPrice: rm.monthly_price,
      capacity: rm.capacity,
      status: rm.status,
      highlights: [],
      availableCount: rm.status === 'ACTIVE' ? 1 : 0,
    })),
  };
}

export interface CreateBookingInput {
  room_id: string;
  start_date: string;
  duration_months: number;
}

export function createBooking(
  input: CreateBookingInput,
  signal?: AbortSignal
): Promise<BackendBookingResponse> {
  return apiRequest<BackendBookingResponse>('/bookings', {
    method: 'POST',
    body: JSON.stringify(input),
    signal,
    requiresAuth: true,
  });
}

export function getTenantBookings(
  params?: { status?: string; limit?: number; offset?: number },
  signal?: AbortSignal
): Promise<BackendBookingListResponse> {
  const qs = new URLSearchParams();
  if (params?.status && params.status !== 'ALL') qs.set('status', params.status);
  if (typeof params?.limit === 'number') qs.set('limit', String(params.limit));
  if (typeof params?.offset === 'number') qs.set('offset', String(params.offset));
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  return apiRequest<BackendBookingListResponse>(`/bookings${suffix}`, {
    method: 'GET',
    signal,
    requiresAuth: true,
  });
}

export function getOwnerBookings(
  params?: { status?: string; limit?: number; offset?: number },
  signal?: AbortSignal
): Promise<BackendBookingListResponse> {
  const qs = new URLSearchParams();
  if (params?.status && params.status !== 'ALL') qs.set('status', params.status);
  if (typeof params?.limit === 'number') qs.set('limit', String(params.limit));
  if (typeof params?.offset === 'number') qs.set('offset', String(params.offset));
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  return apiRequest<BackendBookingListResponse>(`/owner/bookings${suffix}`, {
    method: 'GET',
    signal,
    requiresAuth: true,
  });
}

export function approveOwnerBooking(
  id: string,
  decisionNote?: string,
  signal?: AbortSignal
): Promise<BackendBookingResponse> {
  return apiRequest<BackendBookingResponse>(`/owner/bookings/${encodeURIComponent(id)}/approve`, {
    method: 'PATCH',
    body: JSON.stringify(decisionNote ? { decision_note: decisionNote } : {}),
    signal,
    requiresAuth: true,
  });
}

export function rejectOwnerBooking(
  id: string,
  decisionNote?: string,
  signal?: AbortSignal
): Promise<BackendBookingResponse> {
  return apiRequest<BackendBookingResponse>(`/owner/bookings/${encodeURIComponent(id)}/reject`, {
    method: 'PATCH',
    body: JSON.stringify(decisionNote ? { decision_note: decisionNote } : {}),
    signal,
    requiresAuth: true,
  });
}

export function cancelTenantBooking(
  id: string,
  cancellationReason?: string,
  signal?: AbortSignal
): Promise<BackendBookingResponse> {
  return apiRequest<BackendBookingResponse>(`/bookings/${encodeURIComponent(id)}/cancel`, {
    method: 'PATCH',
    body: JSON.stringify(cancellationReason ? { cancellation_reason: cancellationReason } : {}),
    signal,
    requiresAuth: true,
  });
}

export function mapBackendBookingToItem(b: BackendBookingResponse): BookingItem {
  return {
    id: b.id,
    propertyId: b.property_id,
    propertyName: b.property_name,
    propertyCity: b.property_province ? `${b.property_city}, ${b.property_province}` : b.property_city,
    propertyImage: b.property_image ?? '',
    roomId: b.room_id,
    roomName: b.room_name,
    tenantName: b.tenant_name,
    startDate: b.start_date,
    endDate: b.end_date,
    durationMonths: b.duration_months,
    monthlyPriceSnapshot: b.monthly_price_snapshot,
    totalPrice: b.total_price,
    status: b.status,
    createdAt: b.created_at,
    decisionNote: b.decision_note ?? undefined,
  };
}

export function getNotifications(
  limit = 20,
  offset = 0,
  signal?: AbortSignal
): Promise<BackendNotificationListResponse> {
  const qs = new URLSearchParams({
    limit: String(limit),
    offset: String(offset),
  });
  return apiRequest<BackendNotificationListResponse>(`/notifications?${qs.toString()}`, {
    method: 'GET',
    signal,
    requiresAuth: true,
  });
}

export function markNotificationRead(
  id: string,
  signal?: AbortSignal
): Promise<BackendNotificationDTO> {
  return apiRequest<BackendNotificationDTO>(`/notifications/${encodeURIComponent(id)}/read`, {
    method: 'PATCH',
    signal,
    requiresAuth: true,
  });
}

export function markAllNotificationsRead(
  signal?: AbortSignal
): Promise<{ updated_count: number }> {
  return apiRequest<{ updated_count: number }>('/notifications/read-all', {
    method: 'PATCH',
    signal,
    requiresAuth: true,
  });
}

export function mapBackendNotificationToItem(n: BackendNotificationDTO): NotificationItem {
  return {
    id: n.id,
    type: n.type,
    title: n.title,
    body: n.body,
    bookingId: n.data?.booking_id,
    propertyId: n.data?.property_id,
    roomId: n.data?.room_id,
    status: n.data?.status,
    isRead: n.is_read,
    readAt: n.read_at ?? null,
    createdAt: n.created_at,
  };
}
