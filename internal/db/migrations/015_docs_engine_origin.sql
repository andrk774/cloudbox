-- Only hashed, document-scoped grants are persisted. No CloudBox session token.
CREATE TABLE docs_engine_grants (
 session_id text PRIMARY KEY REFERENCES docs_sessions(id) ON DELETE CASCADE,
 login_hash text NOT NULL,
 ticket_hash text NOT NULL,
 ticket_expires timestamptz NOT NULL DEFAULT now()+interval '2 minutes',
 cookie_hash text NOT NULL DEFAULT '',
 expires_at timestamptz NOT NULL DEFAULT now()+interval '2 hours'
);
