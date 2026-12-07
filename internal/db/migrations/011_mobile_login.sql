ALTER TABLE oidc_transactions ADD COLUMN mobile_challenge TEXT NOT NULL DEFAULT '';
ALTER TABLE oidc_transactions ADD COLUMN mobile_state TEXT NOT NULL DEFAULT '';
CREATE TABLE mobile_login_codes (
 code_hash TEXT PRIMARY KEY,
 challenge TEXT NOT NULL,
 session_hash TEXT NOT NULL REFERENCES sessions(token_hash) ON DELETE CASCADE,
 encrypted_token BYTEA NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX mobile_login_codes_expiry ON mobile_login_codes(expires_at);
