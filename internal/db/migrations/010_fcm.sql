CREATE TABLE fcm_devices (
 token TEXT PRIMARY KEY CHECK(length(token) BETWEEN 16 AND 4096),
 user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 binding TEXT NOT NULL CHECK(length(binding)=64),
 cursor_id BIGINT NOT NULL DEFAULT 0,
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 next_attempt TIMESTAMPTZ NOT NULL DEFAULT now(),
 received_at TIMESTAMPTZ
);
CREATE INDEX fcm_devices_owner ON fcm_devices(user_id);
