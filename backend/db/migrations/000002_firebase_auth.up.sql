
-- ============================================================
-- Kostly Migration 000002: Firebase Authentication
-- ============================================================

BEGIN;

-- 1. Add Firebase identity mapping.
ALTER TABLE public.profiles
    ADD COLUMN firebase_uid TEXT;

CREATE UNIQUE INDEX profiles_firebase_uid_unique
    ON public.profiles (firebase_uid)
    WHERE firebase_uid IS NOT NULL;

COMMENT ON COLUMN public.profiles.firebase_uid IS
    'Unique Firebase Authentication UID mapped to internal profile UUID';

-- 2. Remove legacy Storage policy.
DROP POLICY IF EXISTS kost_photos_read_report_access
    ON storage.objects;

-- 3. Remove legacy application RLS policies.
-- Go backend uses the trusted postgres role with BYPASSRLS.
-- Frontend must not access Supabase PostgreSQL directly.

DROP POLICY IF EXISTS booking_change_requests_read
    ON public.booking_change_requests;

DROP POLICY IF EXISTS bookings_read
    ON public.bookings;

DROP POLICY IF EXISTS facilities_public_read
    ON public.facilities;

DROP POLICY IF EXISTS notification_preferences_read_own
    ON public.notification_preferences;

DROP POLICY IF EXISTS notifications_read_own
    ON public.notifications;

DROP POLICY IF EXISTS profiles_select_own
    ON public.profiles;

DROP POLICY IF EXISTS properties_read
    ON public.properties;

DROP POLICY IF EXISTS property_facilities_read
    ON public.property_facilities;

DROP POLICY IF EXISTS property_images_read
    ON public.property_images;

DROP POLICY IF EXISTS property_report_images_read
    ON public.property_report_images;

DROP POLICY IF EXISTS property_report_owner_responses_read
    ON public.property_report_owner_responses;

DROP POLICY IF EXISTS property_report_status_histories_read
    ON public.property_report_status_histories;

DROP POLICY IF EXISTS property_reports_read
    ON public.property_reports;

DROP POLICY IF EXISTS room_images_read
    ON public.room_images;

DROP POLICY IF EXISTS rooms_read
    ON public.rooms;

-- 4. Remove legacy Supabase Auth trigger.
DROP TRIGGER IF EXISTS on_auth_user_created
    ON auth.users;

-- 5. Remove legacy Supabase Auth functions.

DROP FUNCTION IF EXISTS public.can_access_booking(uuid);
DROP FUNCTION IF EXISTS public.can_access_report(uuid);
DROP FUNCTION IF EXISTS public.can_view_room(uuid);
DROP FUNCTION IF EXISTS public.owns_property(uuid);
DROP FUNCTION IF EXISTS public.owns_report_property(uuid);

DROP FUNCTION IF EXISTS public.is_active_owner();
DROP FUNCTION IF EXISTS public.is_active_tenant();

DROP FUNCTION IF EXISTS public.handle_new_user();
DROP FUNCTION IF EXISTS public.custom_access_token_hook(jsonb);

-- 6. Keep RLS enabled.
ALTER TABLE public.profiles ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.facilities ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.properties ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.property_facilities ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.property_images ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.rooms ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.room_images ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.bookings ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.booking_change_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.notifications ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.notification_preferences ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.email_outbox ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.property_reports ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.property_report_images ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.property_report_status_histories ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.property_report_owner_responses ENABLE ROW LEVEL SECURITY;

COMMIT;
