CREATE TABLE form_inbox (
 owner_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 submission_id uuid NOT NULL,
 payload_hash text NOT NULL,
 folder_id uuid,
 result jsonb,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(owner_id, submission_id)
);
