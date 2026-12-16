ALTER TABLE public.properties
DROP CONSTRAINT IF EXISTS chk_properties_gender_type;

ALTER TABLE public.properties
DROP COLUMN IF EXISTS gender_type;
