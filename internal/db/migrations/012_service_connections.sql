CREATE TABLE service_connections (
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 provider text NOT NULL CHECK(provider IN ('socialnet','messenger')),
 generation text NOT NULL, base_url text NOT NULL, client_id text NOT NULL,
 encrypted_token bytea NOT NULL, remote_id text NOT NULL, account_name text NOT NULL,
 chats boolean NOT NULL DEFAULT false, updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(user_id,provider)
);
CREATE TABLE service_connection_states (
 hash text PRIMARY KEY, user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 session_hash text NOT NULL REFERENCES sessions(token_hash) ON DELETE CASCADE,
 provider text NOT NULL, encrypted_verifier bytea NOT NULL, chats boolean NOT NULL,
 base_url text NOT NULL, client_id text NOT NULL, expires_at timestamptz NOT NULL,
 consumed boolean NOT NULL DEFAULT false
);
CREATE INDEX service_connection_states_expiry ON service_connection_states(expires_at);
