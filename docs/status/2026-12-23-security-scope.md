## Security review, scoped: account scope, catalog test, routes and outbound calls (2026-12-23)

- **PR.** #476
- **Done.** (1) Account scope of the store statements the 23 Dec audit left unproven: every one is bound to the
  token's account or to a row the same transaction already admitted; nothing to fix (proofs in
  `docs/work/2026-12-23-security-scope/review.md`). (2) `TestCatalogClosedToAPIRoles`
  (`backend/internal/db/migrate_catalog_test.go`, Postgres 17+): after all migrations every table in every schema
  but the system ones and Supabase's `auth` has RLS on, and
  `anon`, `authenticated` and PUBLIC hold nothing on any table, column, sequence or function, and no schema
  privilege but `USAGE` on `public`; extensions are a named list (`pg_trgm`). (3) The two tables below, from main
  c7d795fd.
- **Open.** Report only, nothing built: PUT `/v1/journal/{day}` and POST/PATCH `/v1/behaviors` write without the
  consent gate that the Train writes have (D338); the privacy text in force (2026-12-17) names neither Anthropic
  (meal photo, `MEAL_PHOTO_MODEL_CALLS=on`) nor Garmin; partner key ids as plain config; no budget or spend alert in
  `infra/gcp`. See the PR body.
- **Deploy.** Nothing to deploy: the PR adds a test and docs; `deploy.yml` rolls nothing that changes behaviour.

### Routes (api and ingest)

Every `/v1` route of api runs: per-address limit (`internal/app/iplimit.go:22-24`, 20/s, bursts of 50, per
instance) → user JWT → per-account default class (`internal/ratelimit/ratelimit.go:163,168`, 10/s, bursts of 60) →
App Attest (`cmd/api/main.go:402-403`, exemptions `internal/gate/appattest.go:33-57`) → invite gate
(`cmd/api/beta.go:26-50`). In production `APP_ATTEST=warn` and `BETA_GATE=off` (`deploy/run/config.env:32,42`):
both log and refuse nobody. "Only IP" = costs money or writes data and has only the per-address limit.

| service | route | auth | App Attest | gate | extra limit | Plus | cost / write | only IP |
|---|---|---|---|---|---|---|---|---|
| api | GET config, model, me, me/sync, me/status, coach/decisions, exports | JWT | yes | no | – | no | read | |
| api | DELETE me/status, DELETE nutrition/recognition/memory, POST me/consent, me/ai-consent | JWT | yes | no | – | no | write | |
| api | DELETE me/consent, POST feedback | JWT | exempt | no | – | no | write | |
| api | POST me/invite | JWT | yes | no | 5/h per account (`ratelimit.go:174`) | no | write | |
| api | POST app-attest/challenge, token | JWT | exempt | no | burst 10, 1/min per account (`gate/appattest.go:86-89`) | no | write | |
| api | POST app-attest/keys | JWT | exempt | no | 10 per account per 24 h, in the DB | no | write | |
| api | POST me/apple-authorization | JWT | exempt | yes | – | no | Apple token call + write | |
| api | DELETE me/connections/{provider} | JWT | exempt | no | – | no | write + Garmin deregistration | |
| api | POST/DELETE devices/{id}/push | JWT | yes / exempt | yes | – | no | write | |
| api | GET me/connections; POST …/{provider}/start, …/confirm | JWT | yes | yes | start: burst 5, 1/min (`ratelimit.go:178`) | no | write | |
| api | GET me/plus/token; POST me/plus/transactions | JWT | yes | yes | – (flag `plus.enabled`, `cmd/api/plus.go:101`) | no | Apple Status API + write | |
| api | PUT me/status, PATCH me, me/notifications, POST/PATCH behaviors, DELETE behaviors/{id}, PUT journal/{day} | JWT | yes | yes | – | no | write | |
| api | POST recompute | JWT | yes | yes | 1/min per account, in the DB (`main.go:734,761`) | no | write | |
| api | Train writes (exercises, plans, enroll, sessions complete), Train deletes | JWT | yes | yes | – (writes: consent, `recovery.go:80`) | no | write | |
| api | PUT sessions/{id} | JWT | yes | yes | session class 2/s, burst 60 (`ratelimit.go:172`) | no | write | |
| api | all GET reads (age, days, coach/brief, sleep, workouts, trends, insights, Train, behaviors, journal) | JWT | yes | yes | – | no | read | |
| api | nutrition reads and writes (`nutrition.go:126-148`), hydration (`hydration.go:34-44`), coaching (`coaching.go:34-49`), recovery (`recovery.go:41-47`) | JWT | yes | yes | – (feature flags) | no | read / write | |
| api | GET/DELETE nutrition/recognition/{id}, POST …/{id}/confirm | JWT | yes | yes / no | – | no | read / write (no model call) | |
| api | POST nutrition/recognition/image | JWT | yes | yes | 20 a day per account, $150 a month global (`config.env:101`), 4 upload slots | **yes**: `cmd/api/meal_photo.go:131`, again in the dispatch tx (`store/nutrition_recognition.go:506-541`) | **model call** + write | |
| api | POST train/import | JWT | yes | yes | import class 0.2/s, burst 5 (`ratelimit.go:176`) | no | write | |
| api | DELETE me | JWT | no | no | default class | no | Supabase admin delete + Apple revoke + write | |
| api | GET connect/{provider}/callback | one-use state + PKCE | no | no | – | no | Garmin token exchange + write | **yes** |
| api | POST webhooks/app-store | Apple-signed JWS (`plus.go:308`) | no | no | – | no | write after verification | **yes** |
| api | POST webhooks/garmin, webhooks/suunto | provider HMAC; 404 while the secret is unset (unset in `deploy/run`) | no | no | – | no | write | **yes** (×2) |
| api | POST waitlist/confirm, waitlist/remove | Origin + 256-bit token | no | no | – | no | write | **yes** (×2) |
| api | GET waitlist/confirm, remove; POST waitlist/subscribe | Origin | no | no | subscribe: 12 a minute global | no | read; subscribe: write + mail | |
| api | POST /internal/tick, /push/plus.changed | Pub/Sub OIDC | no | no | none, exempt from the per-address limit (`iplimit.go:111-120`) | no | write | |
| api | /v1/admin/* (26 routes, `adminauth.go:451-476`) | admin key, or operator token with MFA | no | no | 10/s, burst 20 per address; the key skips both limits (D222) | no | write | |
| ingest | POST /v1/sync | JWT | yes | yes (+ consent, `cmd/ingest/main.go:260`) | sync class 2/s, burst 60 (`ratelimit.go:170`) | no | write | |
| ingest | POST /v1/wearables/healthkit/sync | JWT | yes | yes | default class 10/s (the sync class matches only `/v1/sync`) | no | write | |
| ingest | POST /connect/{provider}/push | provider signature (`connect.go:183`) | no | no | hook class 50/s, burst 200 per address (`iplimit.go:37-41`) | no | write | |
| ingest | /connect/garmin/{segment}/{summary} | secret path segment + source CIDR (`garmin.go:101-106`) | no | no | hook class | no | write | |
| ingest | POST /internal/tick, /push/inbox.received | Pub/Sub OIDC | no | no | none | no | write | |
| both | /healthz, /livez, /readyz, /ready | none | no | no | exempt | no | read | |

**Only the per-address limit: 6 routes.** Paid capabilities: the Plus feature map has five keys
(`internal/config/plus.go:68-71`); only `nutrition.photo` has a server route and it checks the entitlement twice
(above). `coach.note`, `coach.weekly_review`, `coach.proposals` and `coach.ask` have no route yet, so nothing to
bypass; `plus.May` (`internal/plus/entitlement.go:109`) has no caller, and those routes must call it when they ship.

### Outbound calls

| service | destination | client | data that leaves | key from |
|---|---|---|---|---|
| api | appleid.apple.com (token, revoke) | `internal/apple/apple.go:46,163,168` | auth code / refresh token, client id; no account id | Secret Manager `apple-key-p8` (`deploy/run/api.yaml:111`); key id plain |
| api | api.storekit.apple.com (+ sandbox) | `internal/appstoreapi/client.go:44,150,158` | transaction / order id; the per-account random Plus token, not the account id | `appstore-key-p8` (`infra/gcp/secrets.tf:21`); not pinned in a template yet, so not configured |
| notify | api.push.apple.com (+ sandbox) | `internal/apns/apns.go:182,237,299` | APNs token, the **account UUID** (`ryft.account`), **health values** as loc-args (recovery, readiness, strain, PRs) | `apns-key-p8` v2 (`deploy/run/notify.yaml:47`); key id plain |
| api | `<ref>.supabase.co/auth/v1/admin` | `internal/auth/admin.go:93,154,197` | **account UUID** in the path (the answer holds the email) | `supabase-secret-key` v1 (`api.yaml:60`) |
| api, ingest | Supabase JWKS; Google certs (OIDC) | `internal/auth/supabase.go:90`, `internal/auth/google.go:115` | nothing personal | none |
| api | api.anthropic.com | `internal/aigateway/call.go:135,379` | **meal photo** (JPEG), language and market hint; no account id | `anthropic-api-key` v1 (`api.yaml:92`) |
| api | Vertex AI EU (only with `MEAL_PHOTO_PROVIDER=vertex`, unset) | `internal/aigateway/call.go:362` | same as above | metadata-server token |
| api | Garmin OAuth, user id, permissions, deregistration | `internal/connect/garmin/provider.go:144-202` | auth code, PKCE verifier, tokens; no RYFT id, no health values | `connect-garmin-*` v1 (`api.yaml:99-105`) |
| api | Microsoft Graph sendMail (waitlist) | `internal/waitlistmail/client.go:127,164` | **email address**, locale, confirm/remove tokens | `waitlist-*` (`secrets.tf:54-57`); not pinned in `api.yaml`, so inactive |
| all | europe-west1-pubsub.googleapis.com (outbox) | `internal/events/pubsub/client.go:153` | **account UUID**, days, reason, request id; no health values | metadata-server token |
| all | *.ingest.de.sentry.io | `internal/observability/sentry/sentry.go:30,41` | scrubbed errors, 10% traces; no user info | `sentry-dsn-server`, version pinned (`config.env:19`) |
| all (inactive) | Grafana OTLP | `internal/metrics/otlp.go:143` | metrics | none set; `otlp-token` retired |
| api (refused on Cloud Run) | partner fetch URLs | `internal/wearables/partner.go:255` | provider user and workout ids | `COACHING_PARTNER_FETCH_TOKEN` |
