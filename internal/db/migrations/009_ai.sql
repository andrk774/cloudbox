CREATE TABLE ai_settings (
 id integer PRIMARY KEY CHECK (id=1), config jsonb NOT NULL DEFAULT '{}', secret text NOT NULL DEFAULT ''
);
INSERT INTO ai_settings(id) VALUES(1);
CREATE TABLE ai_usage (
 month date NOT NULL, user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 reserved_microusd bigint NOT NULL DEFAULT 0, calls bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(month,user_id)
);
CREATE TABLE ai_chunks (
 node_id uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
 version_id uuid NOT NULL REFERENCES versions(id) ON DELETE CASCADE,
 model text NOT NULL, ordinal integer NOT NULL, content text NOT NULL, embedding jsonb NOT NULL,
 PRIMARY KEY(node_id,model,ordinal)
);
