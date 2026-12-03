
-- ============================================================
-- Kostly Migration 000002: Firebase Authentication (DOWN)
-- ============================================================
-- WARNING:
-- Restores legacy Supabase Auth policies and functions.
-- Intended only for rollback to the previous Supabase Auth model.

BEGIN;

-- Restore legacy helper functions.

CREATE OR REPLACE FUNCTION public.is_active_owner()
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path TO ''
AS $function$
    SELECT EXISTS (
        SELECT 1
        FROM public.profiles p
        WHERE p.id = (SELECT auth.uid())
          AND p.role = 'OWNER'
          AND p.is_active = true
    );
$function$;

CREATE OR REPLACE FUNCTION public.is_active_tenant()
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path TO ''
AS $function$
    SELECT EXISTS (
        SELECT 1
        FROM public.profiles p
        WHERE p.id = (SELECT auth.uid())
          AND p.role = 'TENANT'
          AND p.is_active = true
    );
$function$;

CREATE OR REPLACE FUNCTION public.can_access_booking(booking_uuid uuid)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path TO ''
AS $function$
    SELECT EXISTS (
        SELECT 1
        FROM public.bookings b
        JOIN public.rooms r ON r.id = b.room_id
        JOIN public.properties p ON p.id = r.property_id
        WHERE b.id = booking_uuid
          AND (
              b.tenant_id = (SELECT auth.uid())
              OR (
                  p.owner_id = (SELECT auth.uid())
                  AND public.is_active_owner()
              )
          )
    );
$function$;

CREATE OR REPLACE FUNCTION public.can_access_report(report_uuid uuid)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path TO ''
AS $function$
    SELECT EXISTS (
        SELECT 1
        FROM public.property_reports pr
        JOIN public.properties p ON p.id = pr.property_id
        WHERE pr.id = report_uuid
          AND (
              pr.created_by = (SELECT auth.uid())
              OR (
                  p.owner_id = (SELECT auth.uid())
                  AND public.is_active_owner()
              )
          )
    );
$function$;

CREATE OR REPLACE FUNCTION public.can_view_room(room_uuid uuid)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path TO ''
AS $function$
    SELECT EXISTS (
        SELECT 1
        FROM public.rooms r
        JOIN public.properties p ON p.id = r.property_id
        WHERE r.id = room_uuid
          AND (
              (
                  r.status = 'ACTIVE'
                  AND p.status = 'PUBLISHED'
              )
              OR (
                  p.owner_id = (SELECT auth.uid())
                  AND public.is_active_owner()
              )
          )
    );
$function$;

CREATE OR REPLACE FUNCTION public.owns_property(property_uuid uuid)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path TO ''
AS $function$
    SELECT EXISTS (
        SELECT 1
        FROM public.properties p
        WHERE p.id = property_uuid
          AND p.owner_id = (SELECT auth.uid())
          AND public.is_active_owner()
    );
$function$;

CREATE OR REPLACE FUNCTION public.owns_report_property(report_uuid uuid)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path TO ''
AS $function$
    SELECT EXISTS (
        SELECT 1
        FROM public.property_reports pr
        JOIN public.properties p ON p.id = pr.property_id
        WHERE pr.id = report_uuid
          AND p.owner_id = (SELECT auth.uid())
          AND public.is_active_owner()
    );
$function$;

-- Restore legacy policies.

CREATE POLICY booking_change_requests_read
ON public.booking_change_requests
FOR SELECT TO authenticated
USING (public.can_access_booking(booking_id));

CREATE POLICY bookings_read
ON public.bookings
FOR SELECT TO authenticated
USING (public.can_access_booking(id));

CREATE POLICY facilities_public_read
ON public.facilities
FOR SELECT TO anon, authenticated
USING (true);

CREATE POLICY notification_preferences_read_own
ON public.notification_preferences
FOR SELECT TO authenticated
USING (user_id = (SELECT auth.uid()));

CREATE POLICY notifications_read_own
ON public.notifications
FOR SELECT TO authenticated
USING (user_id = (SELECT auth.uid()));

CREATE POLICY profiles_select_own
ON public.profiles
FOR SELECT TO authenticated
USING (id = (SELECT auth.uid()));

CREATE POLICY properties_read
ON public.properties
FOR SELECT TO anon, authenticated
USING (
    status = 'PUBLISHED'
    OR public.owns_property(id)
);

CREATE POLICY property_facilities_read
ON public.property_facilities
FOR SELECT TO anon, authenticated
USING (
    EXISTS (
        SELECT 1
        FROM public.properties p
        WHERE p.id = property_facilities.property_id
          AND (
              p.status = 'PUBLISHED'
              OR public.owns_property(p.id)
          )
    )
);

CREATE POLICY property_images_read
ON public.property_images
FOR SELECT TO anon, authenticated
USING (
    EXISTS (
        SELECT 1
        FROM public.properties p
        WHERE p.id = property_images.property_id
          AND (
              p.status = 'PUBLISHED'
              OR public.owns_property(p.id)
          )
    )
);

CREATE POLICY property_report_images_read
ON public.property_report_images
FOR SELECT TO authenticated
USING (public.can_access_report(report_id));

CREATE POLICY property_report_owner_responses_read
ON public.property_report_owner_responses
FOR SELECT TO authenticated
USING (public.owns_report_property(report_id));

CREATE POLICY property_report_status_histories_read
ON public.property_report_status_histories
FOR SELECT TO authenticated
USING (public.can_access_report(report_id));

CREATE POLICY property_reports_read
ON public.property_reports
FOR SELECT TO authenticated
USING (public.can_access_report(id));

CREATE POLICY room_images_read
ON public.room_images
FOR SELECT TO anon, authenticated
USING (public.can_view_room(room_id));

CREATE POLICY rooms_read
ON public.rooms
FOR SELECT TO anon, authenticated
USING (public.can_view_room(id));

-- Restore Storage policy.
CREATE POLICY kost_photos_read_report_access
ON storage.objects
FOR SELECT TO authenticated
USING (
    bucket_id = 'kost-photos'
    AND EXISTS (
        SELECT 1
        FROM public.property_reports pr
        WHERE pr.id::text = (storage.foldername(objects.name))[1]
          AND public.can_access_report(pr.id)
    )
);

-- Restore legacy profile provisioning trigger.
CREATE OR REPLACE FUNCTION public.handle_new_user()
RETURNS trigger
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path TO ''
AS $function$
DECLARE
    assigned_role pg_catalog.text;
    user_full_name pg_catalog.text;
BEGIN
    assigned_role := NEW.raw_user_meta_data->>'role';

    user_full_name := COALESCE(
        NULLIF(
            pg_catalog.btrim(NEW.raw_user_meta_data->>'full_name'),
            ''
        ),
        'User'
    );

    IF assigned_role IS NULL OR assigned_role NOT IN ('OWNER', 'TENANT') THEN
        RAISE EXCEPTION
            'Registration rejected: valid role (OWNER or TENANT) is required.';
    END IF;

    INSERT INTO public.profiles (
        id, role, full_name, created_at, updated_at
    )
    VALUES (
        NEW.id, assigned_role, user_full_name,
        pg_catalog.now(), pg_catalog.now()
    );

    RETURN NEW;
END;
$function$;

CREATE TRIGGER on_auth_user_created
AFTER INSERT ON auth.users
FOR EACH ROW
EXECUTE FUNCTION public.handle_new_user();

-- Restore legacy custom access token hook.
CREATE OR REPLACE FUNCTION public.custom_access_token_hook(event jsonb)
RETURNS jsonb
LANGUAGE plpgsql
STABLE
AS $function$
DECLARE
    claims jsonb;
    verified boolean;
BEGIN
    SELECT email_confirmed_at IS NOT NULL
    INTO verified
    FROM auth.users
    WHERE id = (event->>'user_id')::uuid;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'Auth user not found';
    END IF;

    claims := event->'claims';

    claims := jsonb_set(
        claims,
        '{email_verified}',
        to_jsonb(COALESCE(verified, false)),
        true
    );

    RETURN jsonb_build_object('claims', claims);
END;
$function$;

-- Remove Firebase mapping introduced by UP.
DROP INDEX IF EXISTS public.profiles_firebase_uid_unique;
ALTER TABLE public.profiles DROP COLUMN IF EXISTS firebase_uid;

COMMIT;
