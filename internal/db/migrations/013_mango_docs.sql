CREATE TABLE docs_generations (
 key text PRIMARY KEY,
 file_id uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
 version text NOT NULL,
 source_secret text NOT NULL,
 state text NOT NULL DEFAULT 'saved',
 closed boolean NOT NULL DEFAULT false,
 pending text NOT NULL DEFAULT '',
 pending_actor bigint,
 intent_hash text NOT NULL DEFAULT '',
 intent_base text NOT NULL DEFAULT '',
 error text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX docs_generation_active ON docs_generations(file_id) WHERE NOT closed;
CREATE TABLE docs_sessions (
 id text PRIMARY KEY,
 generation text NOT NULL REFERENCES docs_generations(key) ON DELETE CASCADE,
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 writable boolean NOT NULL,
 revoked boolean NOT NULL DEFAULT false,
 expires_at timestamptz NOT NULL DEFAULT now()+interval '2 hours'
);
CREATE TABLE docs_receipts (
 generation text NOT NULL REFERENCES docs_generations(key) ON DELETE CASCADE,
 operation text NOT NULL,
 digest text NOT NULL,
 version text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(generation,operation)
);
