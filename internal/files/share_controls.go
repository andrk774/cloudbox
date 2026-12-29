package files

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/andrk774/cloudbox/internal/secure"
)

// The split installation stores an upload-only link with a non-URL prefix.
// Keep this marker intact when rotating, including the final guest write check.
const uploadOnlyMarker = "cloudbox-upload-only-link-v1:no-read-access:"

func storedLinkToken(token string) string {
	if len(token) == 40 && strings.HasPrefix(token, "request_") {
		return uploadOnlyMarker + token
	}
	return token
}

// RotateShare replaces the capability, not its policy. Stale tabs cannot rotate
// the replacement. Keeping the row preserves upload-only mode in split installs.
func (s *Service) RotateShare(ctx context.Context, uid int64, id, token string) error {
	return s.changeShare(ctx, uid, id, token, nil)
}

// ShortenShare adds an end date to an unlimited link, or moves it earlier.
// Expired links cannot be reopened by changing the date.
func (s *Service) ShortenShare(ctx context.Context, uid int64, id, token string, until time.Time) error {
	if !until.After(time.Now()) {
		return ErrConflict
	}
	return s.changeShare(ctx, uid, id, token, &until)
}

func (s *Service) changeShare(ctx context.Context, uid int64, id, token string, until *time.Time) error {
	if !ValidID(id) || len(token) < 8 || len(token) > 64 {
		return ErrNotFound
	}
	const eligible = ` FROM nodes n WHERE s.id=$1 AND s.owner_id=$2 AND s.token=$3
        AND n.id=s.node_id AND n.owner_id=$2 AND n.deleted_at IS NULL AND NOT n.e2e
        AND (s.expires_at IS NULL OR s.expires_at>clock_timestamp())`
	query := `UPDATE shares s SET token=$4` + eligible
	var value any
	if until == nil {
		if storedLinkToken(token) != token {
			value = storedLinkToken("request_" + secure.Token(24))
		} else {
			value = secure.Token(24)
		}
	} else {
		value = *until
		query = `UPDATE shares s SET expires_at=$4` + eligible +
			` AND $4>clock_timestamp() AND (s.expires_at IS NULL OR $4<s.expires_at)`
	}
	res, err := s.DB.ExecContext(ctx, query, id, uid, storedLinkToken(token), value)
	if err != nil {
		return err
	}
	if changed, err := res.RowsAffected(); err != nil {
		return err
	} else if changed != 1 {
		return ErrNotFound
	}
	return nil
}

// The preview includes only a count and an opaque fingerprint. No guest URL is
// returned. Cover the folder and active descendant shares, but not invitations,
// links on ancestor folders, other owners' data or previously expired links.
type LinkReview struct {
	Count   int    `json:"count"`
	Version string `json:"version,omitempty"`
}

const shareTree = `WITH RECURSIVE scope AS (
    SELECT id FROM nodes WHERE id=$1 AND is_dir AND owner_id=$2 AND deleted_at IS NULL
    UNION
    SELECT child.id FROM nodes child JOIN scope ON child.parent_id=scope.id
        WHERE child.owner_id=$2 AND child.deleted_at IS NULL
) `
const liveInTree = ` WHERE s.owner_id=$2 AND s.node_id IN (SELECT id FROM scope)
    AND (s.expires_at IS NULL OR s.expires_at>now())`

func (s *Service) ReviewLinks(ctx context.Context, uid int64, folder string) (LinkReview, error) {
	return s.treeLinks(ctx, uid, folder, "")
}

func (s *Service) RevokeLinks(ctx context.Context, uid int64, folder, version string) (LinkReview, error) {
	if len(version) != 64 {
		return LinkReview{}, ErrConflict
	}
	return s.treeLinks(ctx, uid, folder, version)
}

func (s *Service) treeLinks(ctx context.Context, uid int64, folder, version string) (LinkReview, error) {
	var empty LinkReview
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: version == ""})
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	node, err := s.get(ctx, tx, uid, folder)
	if err != nil {
		return empty, err
	}
	if !node.IsDir {
		return empty, ErrNotDir
	}
	rows, err := tx.QueryContext(ctx, shareTree+`SELECT s.id, s.node_id, s.token, s.expires_at FROM shares s`+liveInTree+` ORDER BY s.id`, folder, uid)
	if err != nil {
		return empty, err
	}
	defer rows.Close()
	h := sha256.New()
	fmt.Fprintf(h, "%d/%s\n", uid, folder)
	var reviewed LinkReview
	for rows.Next() {
		var id, nodeID, token string
		var expires sql.NullTime
		if err := rows.Scan(&id, &nodeID, &token, &expires); err != nil {
			return empty, err
		}
		fmt.Fprintf(h, "%s/%s/%q/%s\n", id, nodeID, token, expires.Time.UTC().Format(time.RFC3339Nano))
		reviewed.Count++
	}
	if err := rows.Err(); err != nil {
		return empty, err
	}
	if err := rows.Close(); err != nil {
		return empty, err
	}
	reviewed.Version = hex.EncodeToString(h.Sum(nil))
	if version != "" {
		if version != reviewed.Version || reviewed.Count == 0 {
			return empty, ErrConflict
		}
		res, err := tx.ExecContext(ctx, shareTree+`UPDATE shares s SET expires_at=now()`+liveInTree, folder, uid)
		if err != nil {
			return empty, linkConflict(err)
		}
		if changed, err := res.RowsAffected(); err != nil {
			return empty, err
		} else if changed != int64(reviewed.Count) {
			return empty, ErrConflict
		}
		reviewed.Version = ""
	}
	if err := tx.Commit(); err != nil {
		return empty, linkConflict(err)
	}
	return reviewed, nil
}

func linkConflict(err error) error {
	var failure interface{ SQLState() string }
	if errors.As(err, &failure) && failure.SQLState() == "40001" {
		return ErrConflict
	}
	return err
}

// MoveAudience is an advisory snapshot for the owner's move dialog. Group
// members and direct recipients are counted once. Guest links are separate:
// the number of people who possess such a URL cannot be inferred.
type MoveAudience struct {
	NewRecipients int `json:"new_recipients"`
	NewLinks      int `json:"new_links"`
}

func (s *Service) ReviewMove(ctx context.Context, uid int64, id, parent string) (MoveAudience, error) {
	var report MoveAudience
	if !ValidID(id) || !ValidID(parent) || id == parent {
		return report, ErrNotFound
	}
	// The older split host lacks expires_at on fresh installations. Its
	// production role enforces the same expiry rule through row policies.
	const query = `WITH RECURSIVE paths(id,parent_id,destination) AS (
      SELECT id,parent_id,id=$2 FROM nodes
        WHERE owner_id=$3 AND deleted_at IS NULL AND (id=$1 OR (id=$2 AND is_dir))
      UNION
      SELECT n.id,n.parent_id,p.destination FROM nodes n JOIN paths p ON n.id=p.parent_id
        WHERE n.owner_id=$3 AND n.deleted_at IS NULL
    ), recipients AS (
      SELECT p.destination, COALESCE(g.user_id,u.user_id) AS person
      FROM paths p JOIN user_shares u ON u.node_id=p.id AND u.owner_id=$3
      LEFT JOIN group_members g ON u.group_id=g.group_id
      WHERE COALESCE((to_jsonb(u)->>'expires_at')::timestamptz,'infinity'::timestamptz)>now()
    ), expanded AS (
      SELECT person FROM recipients WHERE destination AND person<>$3
      EXCEPT SELECT person FROM recipients WHERE NOT destination
    )
    SELECT (SELECT count(*) FROM expanded),
      (SELECT count(*) FROM shares s
        WHERE s.owner_id=$3 AND (s.expires_at IS NULL OR s.expires_at>now())
        AND s.token NOT LIKE 'cloudbox-upload-only-link-v1:no-read-access:%'
        AND s.node_id IN (SELECT id FROM paths WHERE destination EXCEPT SELECT id FROM paths WHERE NOT destination))
    WHERE EXISTS (SELECT 1 FROM paths WHERE id=$1 AND NOT destination)
      AND EXISTS (SELECT 1 FROM paths WHERE id=$2 AND destination)`
	err := s.DB.QueryRowContext(ctx, query, id, parent, uid).Scan(&report.NewRecipients, &report.NewLinks)
	if errors.Is(err, sql.ErrNoRows) {
		return report, ErrNotFound
	}
	return report, err
}
