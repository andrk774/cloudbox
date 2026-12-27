-- Existing grants remain valid until revoked. All times are stored as instants.
ALTER TABLE user_shares ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;
