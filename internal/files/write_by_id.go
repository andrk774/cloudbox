package files

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"
)

// WriteByID replaces an existing ordinary file, never resolving a mutable path.
// actorID is the authenticated user, not the file owner. IfVersion is mandatory.
// Readers, revoked shares, encrypted files and stale editor callbacks fail closed.
func (s *Service) WriteByID(ctx context.Context, actorID int64, nodeID string, r io.Reader, o WriteOpts) (*Node, error) {
	if !ValidID(nodeID) {
		return nil, ErrNotFound
	}
	if !ValidID(o.IfVersion) {
		return nil, ErrConflict
	}
	if len(o.OperationID) > 256 {
		return nil, ErrConflict
	}
	perm, n, err := s.Access(ctx, actorID, nodeID)
	if err != nil {
		return nil, err
	}
	if err := editableVersion(perm, n, o.IfVersion); err != nil {
		return nil, err
	}
	sp, err := s.spool(ctx, r, n.Name)
	if err != nil {
		return nil, err
	}
	defer sp.close()
	if err := s.checkQuota(ctx, perm.Owner, sp.size); err != nil {
		return nil, err
	}
	key := newBlobKey()
	if _, err := sp.f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err := s.St.Put(ctx, key, sp.f, sp.size); err != nil {
		s.queueGC(context.Background(), s.DB, key)
		return nil, fmt.Errorf("storage: %w", err)
	}
	n, err = s.commitWriteByID(ctx, actorID, nodeID, key, sp, o)
	if err != nil {
		// GC verifies references before removal, including an ambiguous SQL commit.
		s.queueGC(context.Background(), s.DB, key)
		return nil, err
	}
	s.kickIndexer()
	return n, nil
}

func editableVersion(perm *Perm, n *Node, expected string) error {
	if !perm.Write {
		return ErrForbidden
	}
	if n.IsDir {
		return ErrIsDir
	}
	if n.E2E {
		return ErrE2E
	}
	if n.VersionID == nil || *n.VersionID != expected {
		return ErrConflict
	}
	return nil
}

// lockAncestors prevents moves, trash and E2EE changes while checking inherited
// grants. Re-reading the path detects a concurrent move while acquiring locks.
func lockAncestors(ctx context.Context, tx *sql.Tx, nodeID string) error {
	const tree = `WITH RECURSIVE a AS (
		SELECT id,parent_id FROM nodes WHERE id=$1
		UNION SELECT n.id,n.parent_id FROM nodes n JOIN a ON n.id=a.parent_id
	) `
	rows, err := tx.QueryContext(ctx, tree+`SELECT n.id::text,n.e2e,n.deleted_at IS NOT NULL
		FROM nodes n JOIN a ON a.id=n.id ORDER BY n.id FOR SHARE OF n`, nodeID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		var encrypted, deleted bool
		if err := rows.Scan(&id, &encrypted, &deleted); err != nil {
			rows.Close()
			return err
		}
		if encrypted || deleted {
			rows.Close()
			if encrypted {
				return ErrE2E
			}
			return ErrNotFound
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var current string
	if err := tx.QueryRowContext(ctx, tree+`SELECT string_agg(id::text,',' ORDER BY id) FROM a`, nodeID).Scan(&current); err != nil {
		return err
	}
	if current != strings.Join(ids, ",") {
		return ErrConflict
	}
	return nil
}

func (s *Service) commitWriteByID(ctx context.Context, actorID int64, nodeID, key string, sp *spooled, o WriteOpts) (*Node, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// A grant/membership cannot disappear between authorization and commit.
	// These short shared table locks also cover concurrent group deletion.
	if _, err := tx.ExecContext(ctx, `LOCK TABLE user_shares, group_members IN SHARE MODE`); err != nil {
		return nil, err
	}
	var locked string
	if err := tx.QueryRowContext(ctx, `SELECT id::text FROM nodes WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, nodeID).Scan(&locked); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := lockAncestors(ctx, tx, nodeID); err != nil {
		return nil, err
	}
	perm, n, err := s.access(ctx, tx, actorID, nodeID)
	if err != nil {
		return nil, err
	}
	if err := editableVersion(perm, n, o.IfVersion); err != nil {
		return nil, err
	}
	if err := s.checkLock(ctx, tx, nodeID, o.LockID); err != nil {
		return nil, err
	}
	// Serialize Mango Docs quota checks for this owner and include retained versions.
	var quota, used int64
	if err := tx.QueryRowContext(ctx, `SELECT quota_bytes FROM users WHERE id=$1 FOR UPDATE`, perm.Owner).Scan(&quota); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(size),0) FROM versions WHERE owner_id=$1`, perm.Owner).Scan(&used); err != nil {
		return nil, err
	}
	if quota > 0 && (sp.size > quota || used > quota-sp.size) {
		return nil, ErrQuota
	}
	vid := NewID()
	if _, err := tx.ExecContext(ctx, `INSERT INTO versions(id,node_id,owner_id,blob_key,size,sha256) VALUES($1,$2,$3,$4,$5,$6)`, vid, nodeID, perm.Owner, key, sp.size, sp.sum); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET current_version_id=$1,size=$2,mime=$3,updated_at=now(),taken_at=$4,media_checked=TRUE WHERE id=$5`, vid, sp.size, sp.mime, sp.taken, nodeID); err != nil {
		return nil, err
	}
	if o.OperationID != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO file_write_operations(operation,node_id,version_id,base_version,actor_id,digest)
			VALUES($1,$2,$3,$4,$5,$6)`, o.OperationID, nodeID, vid, o.IfVersion, actorID, sp.sum); err != nil {
			if isUniqueViolation(err) {
				return nil, ErrConflict
			}
			return nil, err
		}
	}
	if err := s.pruneVersions(ctx, tx, nodeID); err != nil {
		return nil, err
	}
	if err := s.queueIndex(ctx, tx, nodeID, n.Name, sp.mime); err != nil {
		return nil, err
	}
	n, err = s.get(ctx, tx, perm.Owner, nodeID)
	if err != nil {
		return nil, err
	}
	return n, tx.Commit()
}
