package auth

import (
	"context"
	"errors"
	"fmt"
)

// LinkIdentity is called only after the callback has proved ownership of both sessions.
func (s *Service) LinkIdentity(ctx context.Context, uid int64, issuer, subject string) error {
	if issuer == "" || subject == "" {
		return errors.New("empty identity")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, uid).Scan(&id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO identity_links(user_id,provider,issuer,subject) VALUES($1,'oidc',$2,$3)`, uid, issuer, subject)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// UnlinkIdentity serializes changes for a user and refuses removal of the final login method.
// localProof means a local password (and MFA, when enabled) was just verified by the caller.
func (s *Service) UnlinkIdentity(ctx context.Context, uid, id int64, localProof bool, activeIssuers ...string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var locked int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, uid).Scan(&locked); err != nil {
		return err
	}
	var count int
	query := `SELECT count(*) FROM identity_links WHERE user_id=$1 AND id<>$2`
	args := []any{uid, id}
	if len(activeIssuers) > 0 {
		query += " AND issuer IN ("
		for i, issuer := range activeIssuers {
			if i > 0 {
				query += ","
			}
			query += fmt.Sprintf("$%d", i+3)
			args = append(args, issuer)
		}
		query += ")"
	}
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&count); err != nil {
		return err
	}
	if count == 0 && !localProof {
		return errors.New("cannot remove final login method")
	}
	var issuer, subject string
	if err = tx.QueryRowContext(ctx, `DELETE FROM identity_links WHERE user_id=$1 AND id=$2 RETURNING issuer,subject`, uid, id).Scan(&issuer, &subject); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1 AND oidc_issuer=$2 AND oidc_subject=$3`, uid, issuer, subject); err != nil {
		return err
	}
	return tx.Commit()
}
