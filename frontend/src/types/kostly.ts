export type UserRole = 'TENANT' | 'OWNER';

export type KostGenderType = 'CAMPUR' | 'PUTRA' | 'PUTRI';

export type PropertyStatus = 'DRAFT' | 'PUBLISHED' | 'ARCHIVED';
export type RoomStatus = 'ACTIVE' | 'INACTIVE' | 'MAINTENANCE';
export type BookingStatus = 'PENDING' | 'APPROVED' | 'REJECTED' | 'CANCELLED' | 'EXPIRED';

export interface UserProfile {
  id: string;
  fullName: string;
  initials: string;
  email: string;
  phone: string;
  avatarUrl?: string | null;
  role: UserRole;
  isVerified: boolean;
}

export interface BackendMeProfile {
  id: string;
  role: UserRole;
  full_name: string;
  phone: string | null;
  avatar_path: string | null;
  avatar_url?: string | null;
  email_verified: boolean;
  is_active: boolean;
  created_at: string;
  updated_at: string;
}

export interface FacilityItem {
  id: string;
  name: string;
  created_at: string;
}

export interface BackendImageDTO {
  id: string;
  storage_path: string;
  url?: string | null;
  sort_order: number;
}

export interface BackendRoomResponse {
  id: string;
  property_id: string;
  name: string;
  description: string | null;
  monthly_price: number;
  capacity: number;
  status: RoomStatus;
  images: BackendImageDTO[];
  created_at: string;
  updated_at: string;
}

export interface BackendPropertyResponse {
  id: string;
  owner_id: string;
  name: string;
  gender_type?: KostGenderType;
  description: string | null;
  address: string;
  city: string;
  province: string;
  latitude?: number | null;
  longitude?: number | null;
  status: PropertyStatus;
  has_booking_history: boolean;
  facilities: string[];
  images: BackendImageDTO[];
  rooms: BackendRoomResponse[];
  created_at: string;
  updated_at: string;
}

export interface BackendPropertyListResponse {
  items: BackendPropertyResponse[];
  total: number;
  limit: number;
  offset: number;
}

export interface RoomItem {
  id: string;
  propertyId: string;
  name: string;
  description: string;
  monthlyPrice: number;
  capacity: number;
  status: RoomStatus;
  highlights: string[];
  availableCount: number;
}

export interface PropertyItem {
  id: string;
  ownerId: string;
  name: string;
  description: string;
  address: string;
  landmark?: string;
  city: string;
  province: string;
  latitude?: number | null;
  longitude?: number | null;
  genderType: KostGenderType;
  status: PropertyStatus;
  verified: boolean;
  popularTag?: string;
  rating: number;
  reviewCount: number;
  photoCount: number;
  imageUrl: string;
  gallery: string[];
  startingPrice: number;
  facilities: string[];
  rooms: RoomItem[];
  hasBookingHistory: boolean;
}

export interface BookingItem {
  id: string;
  propertyId: string;
  propertyName: string;
  propertyCity: string;
  propertyImage: string;
  roomId: string;
  roomName: string;
  tenantName: string;
  startDate: string; // YYYY-MM-DD
  endDate: string;   // YYYY-MM-DD
  durationMonths: number;
  monthlyPriceSnapshot: number;
  totalPrice: number;
  status: BookingStatus;
  createdAt: string;
  decisionNote?: string;
}

export interface BackendBookingResponse {
  id: string;
  tenant_id: string;
  tenant_name: string;
  property_id: string;
  property_name: string;
  property_city: string;
  property_province: string;
  property_image?: string | null;
  room_id: string;
  room_name: string;
  start_date: string;
  end_date: string;
  duration_months: number;
  monthly_price_snapshot: number;
  total_price: number;
  status: BookingStatus;
  decision_note?: string | null;
  decided_at?: string | null;
  cancelled_by?: string | null;
  cancellation_reason?: string | null;
  cancelled_at?: string | null;
  created_at: string;
  updated_at: string;
}

export interface BackendBookingListResponse {
  items: BackendBookingResponse[];
  total: number;
  limit: number;
  offset: number;
}

export type NotificationType =
  | 'BOOKING_CREATED'
  | 'BOOKING_APPROVED'
  | 'BOOKING_REJECTED'
  | 'BOOKING_CANCELLED'
  | (string & {});

export interface BackendNotificationData {
  booking_id?: string;
  property_id?: string;
  room_id?: string;
  status?: string;
}

export interface BackendNotificationDTO {
  id: string;
  type: NotificationType;
  title: string;
  body: string;
  data?: BackendNotificationData;
  is_read: boolean;
  read_at?: string | null;
  created_at: string;
}

export interface BackendNotificationListResponse {
  items: BackendNotificationDTO[];
  unread_count: number;
  total: number;
  limit: number;
  offset: number;
}

export interface NotificationItem {
  id: string;
  type: NotificationType;
  title: string;
  body: string;
  bookingId?: string;
  propertyId?: string;
  roomId?: string;
  status?: string;
  isRead: boolean;
  readAt?: string | null;
  createdAt: string;
}
