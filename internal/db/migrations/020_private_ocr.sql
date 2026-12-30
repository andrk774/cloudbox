-- Never put OCR into node_text. That table is also used by shared search
-- and by the document assistant. Scans are private and explicitly opt-in.
CREATE TABLE private_ocr (
    node_id UUID PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
    version_id UUID NOT NULL REFERENCES versions(id) ON DELETE CASCADE,
    owner_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    content TEXT NOT NULL,
    tsv TSVECTOR NOT NULL
);
CREATE INDEX private_ocr_search ON private_ocr USING gin(tsv);

-- Restoring a deleted file or switching back to an older version must
-- never silently re-enable a previously discarded scan.
CREATE FUNCTION forget_private_ocr() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM private_ocr WHERE node_id = OLD.id;
    RETURN NEW;
END;
$$;
CREATE TRIGGER forget_private_ocr_on_change
AFTER UPDATE OF owner_id, current_version_id, e2e, deleted_at ON nodes
FOR EACH ROW WHEN (
    OLD.owner_id IS DISTINCT FROM NEW.owner_id OR
    OLD.current_version_id IS DISTINCT FROM NEW.current_version_id OR
    OLD.e2e IS DISTINCT FROM NEW.e2e OR
    OLD.deleted_at IS DISTINCT FROM NEW.deleted_at
) EXECUTE FUNCTION forget_private_ocr();
