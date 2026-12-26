## Ingest user grants and account isolation (2026-12-26, D469)

- **PR.** Local branch `fix/ingest-user-grants-isolation`.
- **Done.** Migration 0125 limits ingest on public.users to INSERT of id, name, email, provider and last_seen_at
  and UPDATE of the same fields except id. SELECT and RLS stay as before. The role tests cover every column,
  a rejected insert and update of blocked_at, and the EnsureUser upsert. The PostgreSQL tests walk the user
  routes of api and ingest. They compare owner rows and response markers, check an ordinary bearer on partner
  endpoints and protect a photo draft. Each admin route must have a distinct bearer matrix case.
- **Open.** Review and merge. The route sweep includes expected feature and validation refusals. It does not
  exercise every feature combination. The narrower grants survive a service rollback.
- **Deploy.** No manual commands. Merging triggers deploy.yml, which runs migrate before rolling the services.
