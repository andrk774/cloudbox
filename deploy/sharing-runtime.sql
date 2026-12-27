-- Optional, only for the split CloudBox installation. Run as cloudbox_migrator
-- after migrations 018/019. This is not a migration for standalone deployments.
BEGIN;
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '10s';
DO $guard$
BEGIN
    IF current_user <> 'cloudbox_migrator' OR
       NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='cloudbox_runtime' AND NOT rolbypassrls AND NOT rolsuper)
       OR NOT EXISTS (SELECT 1 FROM pg_class WHERE oid='public.user_shares'::regclass
                       AND relowner=current_user::regrole AND NOT relforcerowsecurity)
       OR EXISTS (SELECT 1 FROM pg_policy WHERE polrelid='public.user_shares'::regclass
                  AND polname NOT IN ('cb_existing_table_privileges','cb_runtime_grant_deadline'))
       THEN RAISE EXCEPTION 'Unexpected roles, owner or policies for user_shares'; END IF;
END
$guard$;

-- The host can still see all non-expiring and active grants. The unrestricted
-- policy retains pre-existing DML permissions. It does not issue any GRANT.
ALTER TABLE public.user_shares ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS cb_existing_table_privileges ON public.user_shares;
DROP POLICY IF EXISTS cb_runtime_grant_deadline ON public.user_shares;
CREATE POLICY cb_existing_table_privileges ON public.user_shares
 FOR ALL TO PUBLIC USING (true) WITH CHECK (true);
CREATE POLICY cb_runtime_grant_deadline ON public.user_shares AS RESTRICTIVE
 FOR SELECT TO cloudbox_runtime USING (expires_at IS NULL OR expires_at > statement_timestamp());

-- ON CONFLICT UPDATE cannot see a row hidden by RLS. Retain the primary key
-- and document review FKs. No active grant or unrelated recipient can be changed.
CREATE OR REPLACE FUNCTION public.cb_renew_expired_grant(
 p_node uuid, p_owner bigint, p_user bigint, p_group bigint, p_write boolean, p_until timestamptz
) RETURNS uuid LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog AS $fn$
 UPDATE public.user_shares AS g
 SET can_write = p_write, expires_at = p_until, created_at = statement_timestamp()
 WHERE g.node_id = p_node AND g.owner_id = p_owner AND g.expires_at <= statement_timestamp()
 AND g.user_id IS NOT DISTINCT FROM p_user AND g.group_id IS NOT DISTINCT FROM p_group
 AND ((p_user IS NULL) <> (p_group IS NULL)) AND p_owner IS DISTINCT FROM p_user
 AND (p_until IS NULL OR p_until > statement_timestamp())
 AND EXISTS (SELECT 1 FROM public.nodes AS n WHERE n.id = p_node AND n.owner_id = p_owner
             AND n.deleted_at IS NULL AND NOT n.e2e)
 RETURNING g.id
$fn$;
REVOKE ALL ON FUNCTION public.cb_renew_expired_grant(uuid,bigint,bigint,bigint,boolean,timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.cb_renew_expired_grant(uuid,bigint,bigint,bigint,boolean,timestamptz) TO cloudbox_runtime;
COMMIT;
