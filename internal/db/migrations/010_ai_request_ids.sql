CREATE TABLE ai_request_ids(user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE, request_id text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(user_id,request_id));
