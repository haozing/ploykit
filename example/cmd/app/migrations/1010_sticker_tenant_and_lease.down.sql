DROP FUNCTION IF EXISTS app.sticker_sweep_candidates(text, text, int);
DROP FUNCTION IF EXISTS app.sticker_claim_generation(text, text, interval);
ALTER TABLE generations DROP COLUMN IF EXISTS claimed_at;
ALTER TABLE generations DROP COLUMN IF EXISTS claimed_by;
