ALTER TABLE public.properties
ADD COLUMN IF NOT EXISTS gender_type TEXT NOT NULL DEFAULT 'CAMPUR';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'chk_properties_gender_type'
          AND conrelid = 'public.properties'::regclass
    ) THEN
        ALTER TABLE public.properties
        ADD CONSTRAINT chk_properties_gender_type
        CHECK (gender_type IN ('CAMPUR', 'PUTRA', 'PUTRI'));
    END IF;
END $$;
