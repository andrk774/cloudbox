-- Existing grants included contacts. Messenger now permits messages alone.
ALTER TABLE service_connections ADD COLUMN IF NOT EXISTS contacts boolean NOT NULL DEFAULT true;
ALTER TABLE service_connection_states ADD COLUMN IF NOT EXISTS contacts boolean NOT NULL DEFAULT true;
