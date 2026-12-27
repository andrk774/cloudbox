package db

import (
	"context"
	"database/sql"
	"errors"
)

// CheckSharingRuntime prevents an older server from seeing expired grants.
// Standalone installations use their own access checks and do not require RLS.
func CheckSharingRuntime(ctx context.Context, d *sql.DB) error {
	var valid bool
	err := d.QueryRowContext(ctx, `SELECT current_user='cloudbox_runtime'
 AND row_security_active('public.user_shares'::regclass)
 AND EXISTS(SELECT 1 FROM pg_policies WHERE schemaname='public' AND tablename='user_shares'
 AND policyname='cb_runtime_grant_deadline' AND permissive='RESTRICTIVE'
 AND cmd='SELECT' AND 'cloudbox_runtime'=ANY(roles))
 AND has_function_privilege(current_user,
 'public.cb_renew_expired_grant(uuid,bigint,bigint,bigint,boolean,timestamptz)','EXECUTE')`).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return errors.New("sharing requires cloudbox_runtime and deploy/sharing-runtime.sql")
	}
	return nil
}
