-- Replace only the two fixed adapter identifiers before installation.
CREATE TABLE IF NOT EXISTS public.mango_role_managed (
 user_id text PRIMARY KEY, issuer text NOT NULL, subject text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS public.mango_owner_grants (
 issuer text NOT NULL, subject text NOT NULL, valid_until timestamptz NOT NULL,
 PRIMARY KEY(issuer,subject)
);
REVOKE ALL ON public.mango_role_managed,public.mango_owner_grants FROM PUBLIC;
CREATE OR REPLACE FUNCTION public.mango_is_owner(uid text) RETURNS boolean
LANGUAGE sql STABLE SET search_path=public,pg_temp AS $$
 SELECT EXISTS(
  SELECT 1 FROM public.mango_role_managed m
  JOIN public.mango_owner_grants g ON g.issuer=m.issuer AND g.subject=m.subject
  JOIN public.identity_links l ON l.issuer=m.issuer AND l.subject=m.subject AND l.user_id::text=m.user_id
  WHERE m.user_id=uid AND g.valid_until>now()
 )
$$;
CREATE OR REPLACE FUNCTION public.mango_effective_role(uid text, local_role text, owner_role text, ordinary_role text)
RETURNS text LANGUAGE sql STABLE SET search_path=public,pg_temp AS $$
 SELECT CASE WHEN EXISTS(SELECT 1 FROM public.mango_role_managed WHERE user_id=uid)
   THEN CASE WHEN public.mango_is_owner(uid) THEN owner_role ELSE ordinary_role END
   ELSE local_role END
$$;
