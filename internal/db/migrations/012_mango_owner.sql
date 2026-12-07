-- Install in the same schema as users and identity_links. Function bodies use
-- qualified names so a caller's search_path (including pg_temp) cannot change roles.
CREATE TABLE IF NOT EXISTS mango_role_managed (
 user_id text PRIMARY KEY, issuer text NOT NULL, subject text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS mango_owner_grants (
 issuer text NOT NULL, subject text NOT NULL, valid_until timestamptz NOT NULL,
 PRIMARY KEY(issuer,subject)
);
REVOKE ALL ON mango_role_managed,mango_owner_grants FROM PUBLIC;
DO $migration$
DECLARE target_schema text := current_schema();
BEGIN
 EXECUTE format($definition$
  CREATE OR REPLACE FUNCTION %1$I.mango_is_owner(uid text) RETURNS boolean
  LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $body$
   SELECT EXISTS(
    SELECT 1 FROM %1$I.mango_role_managed m
    JOIN %1$I.mango_owner_grants g ON g.issuer=m.issuer AND g.subject=m.subject
    JOIN %1$I.identity_links l ON l.issuer=m.issuer AND l.subject=m.subject AND l.user_id::text=m.user_id
    WHERE m.user_id=uid AND g.valid_until>now()
   )
  $body$
 $definition$, target_schema);
 EXECUTE format($definition$
  CREATE OR REPLACE FUNCTION %1$I.mango_effective_role(uid text, local_role text, owner_role text, ordinary_role text)
  RETURNS text LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $body$
   SELECT CASE WHEN EXISTS(SELECT 1 FROM %1$I.mango_role_managed WHERE user_id=uid)
     THEN CASE WHEN %1$I.mango_is_owner(uid) THEN owner_role ELSE ordinary_role END
     ELSE local_role END
  $body$
 $definition$, target_schema);
END
$migration$;
