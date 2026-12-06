-- Legacy oidc_sub is deliberately NOT imported: its issuer is unknown.
-- A migration operator must verify the old issuer before linking those users.
CREATE TABLE identity_links (
 id BIGSERIAL PRIMARY KEY,
 user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 provider TEXT NOT NULL,
 issuer TEXT NOT NULL,
 subject TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 last_login_at TIMESTAMPTZ,
 UNIQUE (issuer, subject),
 CHECK (issuer <> '' AND subject <> '')
);
CREATE INDEX identity_links_user_idx ON identity_links(user_id);
CREATE TABLE oidc_transactions (
 state_hash TEXT PRIMARY KEY,
 issuer TEXT NOT NULL,
 link_user_id BIGINT REFERENCES users(id) ON DELETE CASCADE,
 link_session_hash TEXT NOT NULL DEFAULT '',
 expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX oidc_transactions_expiry_idx ON oidc_transactions(expires_at);
ALTER TABLE sessions ADD COLUMN oidc_issuer TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN oidc_subject TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN oidc_sid TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN oidc_auth_time BIGINT NOT NULL DEFAULT 0;
CREATE INDEX sessions_oidc_idx ON sessions(oidc_issuer,oidc_sid);
CREATE TABLE oidc_logout_replays (
 issuer TEXT NOT NULL, jti TEXT NOT NULL, expires_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY(issuer,jti)
);
