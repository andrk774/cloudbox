-- An office callback's identity and file revision commit together. A caller can
-- recover after a lost response without guessing identity from equal file bytes.
CREATE TABLE IF NOT EXISTS file_write_operations (
    operation TEXT PRIMARY KEY CHECK (length(operation) BETWEEN 1 AND 256),
    node_id UUID NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    version_id UUID NOT NULL REFERENCES versions(id) ON DELETE CASCADE,
    base_version TEXT NOT NULL,
    actor_id BIGINT NOT NULL,
    digest TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS file_write_operations_node_idx ON file_write_operations(node_id);
