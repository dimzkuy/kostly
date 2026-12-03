-- ============================================================================
-- Kostly Migration 000003: Decouple public.profiles.id from auth.users (Down)
-- Database: PostgreSQL (Supabase)
-- Version: 000003
-- ============================================================================
-- ROLLBACK LIMITATION WARNING:
--   Restoring profiles_id_fkey is ONLY safe if EVERY existing row in
--   public.profiles(id) has a matching row in auth.users(id).
--   If any profiles were provisioned via Firebase Authentication (with Go-generated
--   UUIDs that do not exist in auth.users), this rollback will fail with
--   SQLSTATE 23503 (foreign_key_violation) and will not delete profile data.
-- ============================================================================

BEGIN;

ALTER TABLE public.profiles
    ADD CONSTRAINT profiles_id_fkey
    FOREIGN KEY (id) REFERENCES auth.users(id) ON DELETE CASCADE;

COMMIT;
