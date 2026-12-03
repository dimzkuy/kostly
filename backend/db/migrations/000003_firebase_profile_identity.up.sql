-- ============================================================================
-- Kostly Migration 000003: Decouple public.profiles.id from auth.users (Up)
-- Database: PostgreSQL (Supabase)
-- Version: 000003
-- ============================================================================
-- Prerequisites:
--   - Migrations 000001 and 000002 have been applied.
--   - All domain foreign keys reference public.profiles(id), not auth.users(id).
--
-- Purpose:
--   - Remove the legacy foreign key constraint profiles_id_fkey so that the Go
--     backend can provision public.profiles rows with internally generated UUIDs
--     for Firebase-authenticated users without requiring rows in auth.users.
--   - Preserves public.profiles.id (UUID PRIMARY KEY) and all domain table FKs.
-- ============================================================================

BEGIN;

ALTER TABLE public.profiles
    DROP CONSTRAINT IF EXISTS profiles_id_fkey;

COMMIT;
