# CloudBox: Mango Ecosystem integration audit and operator guide

## Baseline and changes

The audited checkout used PostgreSQL 16 via lib/pq, PostgreSQL-backed sessions, local password/TOTP and one OIDC provider. Redis was absent. Old OIDC identities were keyed only by subject; username linking and first OIDC user administrator assignment were unsafe for multiple issuers. Schema migrations ran on every startup.

The implementation now supports independent Mango and custom OIDC providers, identity_links keyed by (issuer, subject), explicit linking after password + configured second factor or a recent OIDC auth_time, one-use server-side authorization transactions, PKCE/nonce/state, coreos/go-oidc signature validation, authenticated logout tokens and replay storage. New OIDC users are never automatically administrators. Legacy oidc_sub values require an operator-reviewed migration with a known issuer; they are not silently assigned to a provider. Local roles remain authoritative.

## Configuration

- CB_AUTH_MODE=standalone: local authentication and optional custom OIDC; Mango configuration is rejected.
- CB_AUTH_MODE=hybrid: local authentication, Mango and/or custom OIDC.
- CB_AUTH_MODE=ecosystem: OIDC only; password login, registration, password recovery and Basic authentication are disabled, including administrator exceptions. Old local sessions are rejected.
- CB_MANGO_ISSUER, CB_MANGO_CLIENT_ID, CB_MANGO_CLIENT_SECRET configure Mango ID.
- CB_OIDC_ISSUER, CB_OIDC_CLIENT_ID, CB_OIDC_CLIENT_SECRET configure an independent provider.
- CB_PUBLIC_URL=https://cloud.mangoecosystem.ru determines callback/logout destinations.
- CB_DATABASE_URL is the PostgreSQL connection string. Use separate databases and credentials per application.
- CB_MIGRATE_ON_START=false makes runtime validate schema instead of executing DDL. Execute cloudbox migrate with migration credentials first.
- CB_REDIS_URL enables shared rate limits. CB_REDIS_PREFIX defaults to cloudbox:ratelimit:. Use a unique application prefix, credentials and a private network. Redis is optional for standalone compatibility. When configured, startup fails if unavailable and shared limiter calls fail closed.

Redis is used for API rate limits through an atomic INCR/expiry Lua script. Identity, session, transaction and logout replay authority stays in PostgreSQL. Existing DAV Basic rate limiting remains process-local; Redis does not replace the file/blob store or introduce queues without a consumer.

## Provider registration

Custom redirect: /api/auth/oidc/callback
Mango redirect: /api/auth/oidc/mango/callback
Custom backchannel logout: /api/auth/oidc/backchannel-logout
Mango backchannel logout: /api/auth/oidc/mango/backchannel-logout
Post logout redirect: CB_PUBLIC_URL + /

Register exact HTTPS URLs, not wildcard redirects. Provider discovery and endpoints require HTTPS and public IP destinations. Private destinations require explicit issuer-scoped RFC1918 pins and, for private certificates, a trusted CA as described below. Loopback destinations remain rejected. Never disable verification for production.

Settings offers identity listing, explicit link/unlink and fresh provider login. A final identity cannot be removed unless a local password + required second factor is proven. No identity is linked merely because email or username matches. Provider logout revokes matching issuer/session/subject sessions; replay identifiers are persisted. Active Talk SSE connections recheck session validity every five seconds and disconnect on revocation. RP logout deletes the local session before redirecting to the provider. A provider may request logout confirmation because no ID token is retained for id_token_hint.

HTTPS uses __Host-cloudbox_session, HttpOnly, Secure, SameSite=Lax and Path=/; no shared parent-domain application cookie is introduced. HTTP development retains cb_session.

## Verification and limitations

Full go test ./... passed with isolated PostgreSQL 17 and Redis 7, including concurrent issuer/subject provisioning, no implicit username linking, explicit identity uniqueness, final-method protection, mode guards, JWT checks and shared Redis TTL/failure behavior. Production Keycloak federation, real browser login/logout between all three apps, actual SMTP, Android login and real migrated user data are not established by these tests. Unlink counts only currently configured issuers as remaining login methods. Administrator recovery must be planned before changing a live installation's enabled providers. Existing application passwords are unusable through Basic in ecosystem mode; plan native/WebDAV client authentication accordingly.

No working database was migrated and nothing was pushed or deployed.

Private infrastructure deployment: CB_MANGO_PINNED_IPS (or CB_OIDC_PINNED_IPS) accepts comma-separated literal RFC1918 IPv4 addresses exclusively for that configured issuer hostname. CB_MANGO_CA_FILE (or CB_OIDC_CA_FILE) adds a PEM CA only for that hostname. HTTPS certificate/hostname verification remains enabled, redirects remain rejected, and other hosts retain public-IP/system-CA policy. Local audit uses id.mango.localhost -> 172.29.231.2. No broad private-network or insecure TLS switch is provided. Unlink protection counts remaining identities only for currently configured issuers.

The migration rehearsal engine was PostgreSQL 17.11 from the available postgres:17-alpine image; the ecosystem target 17.12 is separately pinned by infrastructure. The rehearsal is not evidence that 17.12 has been tested by CloudBox.

Live local integration (2026-11-30): the parent browser audit confirmed real Keycloak portal login followed by CloudBox SSO without a second password; GET /api/me returned HTTP 200. This exercised the HTTPS id.mango.localhost issuer, scoped private-IP pin and private CA through Caddy. Global backchannel logout is pending its final browser check. This is an isolated local deployment, not production acceptance.
