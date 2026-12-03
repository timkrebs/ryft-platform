# Decisions and discrepancies

Where the engagement prompt (`CLAUDE_PROMPT.md`) and the code disagreed, the prompt
won and the difference is recorded here. Judgement calls the prompt left open are
recorded too, so the iOS side and future changes can see why a number is what it is.

## D1 — Container runtime: Docker or Podman

The Makefile called `docker compose` / `docker build` unconditionally. The dev machine
this was built on has Podman only. `make` now uses `docker` when it is on `PATH`,
otherwise `podman` (`podman compose` runs the same `docker-compose.yml`). Override with
`make up CONTAINER=docker` or `COMPOSE="docker compose"`.

## D2 — Stale paths to the iOS app

`model.go` and the README pointed at `ios/Ryft/...` and `../app/RYFT/...`; the app
lives in `../app/Ryft/`. Comments and README fixed, no behaviour change.

## D3 — Readiness penalty shape and missing inputs

The prompt fixes the formula (`round(0.6·recovery + 0.4·sleep)`, "subtract up to 10
points when strain > 14 with recovery < 50") but not how the penalty scales. It ramps
linearly with yesterday's strain: 0 at 14, 10 at 21 (`ReadinessPenalty`), and is only
applied while today's recovery is below 50. "Recovery" is today's recovery — the only
one the prescribed signature `Readiness(recovery, sleepPerf, yesterdayStrain)` receives.

With no sleep recorded last night, readiness uses recovery for both terms (the same
renormalisation `Recovery` does for missing signals). With no recovery it is `null`.

## D4 — `state` is stored, and "calibrating" covers "no score"

`state` is computed at scoring time by `scoring.ReadinessState` and stored next to
`readiness` (migration 0002), so every reader gets the same value without importing
the thresholds. It is `calibrating` whenever the existing `calibrating` flag is set
(fewer than 7 nights of baseline) **or** readiness is `null` — the enum has no
separate "no data" value, and the app should show the calibrating copy in both cases.

## D5 — Sleep quality labels: good ≥ 80, fair ≥ 60

The prompt asks for `good | fair | poor` without thresholds, and its example (and the
brand board) shows quality 82 as "good" — so a stricter 85/70 split (good ≥ 85) cannot be used. The
bands are good ≥ 80, fair 60–79, poor < 60 (`scoring.SleepQualityLabel`).

## D6 — Stage percentages: staged sleep for deep/light/rem, time in bed for awake

The example (`deep 112 / light 261 / rem 95 / awake 10`, total 468, in bed 492 →
24 / 56 / 20 / 2 %) only works if deep/light/rem are shares of sleep and awake is a
share of time in bed. Deep/light/rem use the largest-remainder method so they always
sum to exactly 100. `stages` always has the four entries in fixed order; when the
source has no stages they are 0 min / 0 % and `has_stages` is false.

## D7 — Sleep additions beyond the prompt's shapes (additive)

- `DayDetail.sleep.segments`: the stage timeline. The brand board's Sleep screen
  draws a hypnogram bar, which the app cannot render from totals.
- `SleepRange` carries `from`, `to`, `nights`, `avg_in_bed_min`, `avg_efficiency` and
  `avg_stages` (what the Week/Month tabs show next to the total), and each day carries
  the full night summary, not only totals and stages.
- `GET /v1/sleep` accepts `to=YYYY-MM-DD` to page back, default today; `range`
  defaults to `week`.
- `days` lists only nights with data; the app fills gaps from `from`/`to`. This avoids
  inventing a "no data" encoding for every numeric field.

## D8 — Typed sleep columns instead of reading `details`

Night totals moved into columns on `daily_scores` (migration 0003) rather than being
parsed out of the free-form `details` JSON, which stays as it was for compatibility.
There is no SQL backfill — old rows get the columns on their next recompute, and the
upgrade procedure in `docs/STATUS.md` recomputes 90 days anyway. All timestamps now
scan from Postgres as UTC (`db.Connect`), so the API emits UTC as the contract says.

## D9 — Workout detail: integers on the wire, app values win

- `hr[].bpm`, `zone_min[]` and `trimp` are rounded integers, as in the prompt's example
  (`"bpm":152`, `"zone_min":[0,5,20,30,2]`, `"trimp":77`); storage keeps one decimal.
- `avg_hr` / `max_hr` stay what the app sent (HealthKit's workout statistics). Only
  when they are missing does the detail derive them from the samples in the window.
  The list endpoint is unchanged.
- Down-sampling uses Largest-Triangle-Three-Buckets rather than bucket means: a
  sprint peak is what the user looks for on the curve, and means flatten it.
- A workout scored from `avg_hr` alone (no samples) credits its whole duration to the
  average's zone, so `zone_min` is never misleadingly empty for it.

## D10 — `DayDetail.strain` (additive, not in the prompt)

The Strain screen needs the day's load, not only per-workout load. The day's TRIMP,
minutes of heart-rate data and zone minutes were already computed but only reachable
through the untyped `details`. They are now stored typed (migration 0004, together
with the workout columns) and served as `DayDetail.strain`.

## D11 — Trend baselines are stored, not recomputed on read

"The 30-day baseline for hrv/rhr" is taken to mean the baseline recovery scores
against: up to 30 scored days *before* the day, HRV as a geometric mean because the
model compares HRV in log space. Scoring already computes it, so it is stored per day
(migration 0005) — new columns, no new tables, as the prompt requires. The insight
rules need the same per-night baseline, and storing it keeps all three consumers
(recovery, trends, insights) on one definition. The two baselines are also exposed on
`DailyScore` (`hrv_baseline_ms`, `rhr_baseline`) so the Today tiles can show "vs. your
baseline" (additive).

## D12 — Trend metric `sleep` is sleep performance; `sleep_min` added

The prompt lists `sleep` without a unit. Since the other trend metrics are scores, and
the Today ring shows sleep as a percentage, `sleep` is `sleep_performance` (%).
`sleep_min` (minutes asleep) is added for duration charts. Points are sparse (days
without a value are left out, not sent as `null`), and `range` defaults to `7d` with an
optional `to` like `/v1/sleep`.

## D13 — Insight rule interpretations

- **"Bedtime variance > 90 min"** is read as *spread* (latest − earliest bedtime over the
  last 7 nights), not statistical variance (minutes², meaningless as a threshold) or
  standard deviation (a 90-min SD essentially never happens to non-shift-workers, so
  the card would never fire). Bedtimes are measured on a noon-to-noon axis so 23:30 and
  00:30 are an hour apart. At least 5 of the 7 nights must have data. Switching to SD
  is a change inside `bedtimeConsistency`.
- **Freshness.** "Today's" value is today's, or yesterday's when today has not synced
  yet; older values never produce a card, so a streak that ended days ago stays silent.
- **Consecutive** means consecutive calendar nights; a night without data ends a streak.
- **Calibrating.** Baseline-relative rules (HRV low, RHR up, best HRV) are silent while
  the day is `calibrating` — a 3-night baseline makes "below baseline" noise.
- **Three hard days without a green recovery** counts strain ≥ 14 days in the last 14,
  resetting on any recovery ≥ 67. A day's recovery is its morning, so a green morning
  followed by a hard day starts a new run that includes that day.
- **Sleep debt** uses `DailyScore.sleep_debt_min` (debt carried into last night) so the
  card and the Today screen show the same number.
- **Readiness trend up** = least-squares slope ≥ 1 point/day over the last 7 days on ≥ 5
  days, so one good morning after a bad one does not count as a trend.
- **History window** is 30 days, not the prompt's 14: "best HRV in 30 days" needs 30. The
  other rules only look at the last 14 or fewer days.
- Cards carry the extra `day` field the prompt's `Insight` example shows; `metric` is a
  `/v1/trends` metric so the app can deep-link.

## D14 — Metrics: route patterns, one package, pinned client_golang

- HTTP metrics label by the ServeMux pattern (`r.Pattern`, set by the nested mux behind
  `BearerAuth`), never the path, so day and UUID paths cannot explode cardinality. The
  prompt's "sync requests and latency" are these metrics with `route="POST /v1/sync"`
  rather than a second, sync-only pair.
- All metrics live in `internal/metrics`; service-specific ones are vectors, so a
  service only exports what it records.
- Added beyond the prompt: `ryft_last_sync_timestamp_seconds` (the "is my phone still
  syncing?" alert) and `ryft_events_published_total` (ingest swallows publish errors by
  design — this makes them visible).
- `prometheus/client_golang` is pinned to v1.23.2: v1.25 requires `go 1.26`, which would
  break the `golang:1.25` build image and the module's Go 1.24 floor.

## D15 — Manifests split into `base/` plus two overlays

The prompt wants `deploy/k8s/vault/` "as the alternative to `secrets.yaml`", but a
kustomize overlay cannot remove a resource from its base, and the old flat
`deploy/k8s/kustomization.yaml` listed `secrets.yaml` directly. Everything except the
Secret moved to `deploy/k8s/base/` (history kept with `git mv`); `deploy/k8s` is now the
default overlay (base + `secrets.yaml`), so `kubectl apply -k deploy/k8s` works exactly
as before, and `deploy/k8s/vault` is base + VaultStaticSecret. Image tags are now set in
`base/kustomization.yaml`.

## D16 — NetworkPolicy exceptions beyond "only the Ingress / only the services"

- Prometheus (namespace `monitoring`) may reach :8080 on the three services; otherwise
  the 2.6 metrics could not be scraped.
- The backup CronJob (and the documented restore pod), labelled `app: pg-backup`, may
  reach Postgres.
- Both Traefik (k3s default) and ingress-nginx are allowed out of the box, since the
  Ingress comment names both; a Cloudflare tunnel peer is provided commented out.
- *(Superseded in part by D185: Traefik and the smoke hook only; ingress-nginx removed.)*

## D17 — HPA owns replicas; scoring stays single

- **Amended by D218:** on Pub/Sub, "one consumer" becomes "scoring max-instances 1, one message in flight per user".
  The ordering key `user_id` on scoring's two topics holds a user's later messages until the current one is settled,
  so scoring can run with concurrency 4. The 15-minute timer is a tick step (D219).

api and ingest have no `replicas` in their Deployments (the HPA, min 2 / max 4, owns
it); otherwise every `kubectl apply` would reset them to 1. `minAvailable: 1` PDBs plus a
minimum of 2 replicas means drains never block. scoring is deliberately left at one
replica without HPA/PDB: it runs the 15-minute timer and recompute ranges must be
scored oldest-first by one consumer. Drains proceed without manual steps only on
multi-node clusters; on a single node the PDB blocks the second pod (see
`OPERATIONS.md`).

## D18 — CI does more than the prompt lists

- Also runs on `pull_request` (tests and checks only; images are pushed from `push`
  events, where the token can write packages).
- Two extra gates before images are pushed: `make k8s-validate` (the manifests are
  applied by hand, so CI is the only check they get) and `make up && make smoke` on
  Docker — the prompt calls smoke "the acceptance test", so images should not ship
  without it. `smoke.sh` now waits for `/readyz` so `make up && make smoke` is not racy.
- Images are multi-arch (amd64 + arm64): the Dockerfile's build stage now
  cross-compiles on `$BUILDPLATFORM` (`GOOS/GOARCH` from `TARGETOS/TARGETARCH`), so this
  costs no emulation. Plain `docker build` / `podman build` behave as before.
- Every push gets a short-SHA tag; `latest` only on the default branch, as specified.
  *(Since D107: only pushes to main build images, and none is tagged `latest`.)*
- `.golangci.yml` (v2 format) sits at the repo root; golangci-lint finds it from
  `backend/`. Default `standard` set plus bodyclose, copyloopvar, errorlint, gosec,
  misspell, nilerr, noctx, nolintlint, sqlclosecheck, unconvert, usestdlibvars, and
  gofmt/goimports. The handful of findings it raised were fixed rather than excluded.

## D19 — Error shape everywhere; 404 for wrong methods; stricter ranges

ServeMux's own 404/405 responses are plain text, which broke the `{"error": …}`
contract. A JSON catch-all now answers unknown routes on every service; a wrong method
on a known path is therefore `404`, not `405` (the prompt's status list has no 405).
Three inputs that used to "succeed" now fail fast with `422`: `from > to` on
`/v1/days` and `/v1/workouts` (was `200 []`), and `POST /v1/recompute` over 400 days
(was `202`, after which scoring rejected the event ten times and dropped it).

## D20 — `baseline_days` typed; `details` keys frozen

The iOS app (built in parallel from its own copy of the contract) reads several
`details` keys — `baseline_days` for "N nights to go", `zone_minutes`, `trimp`,
`sleep_start`/`sleep_end`. `details` stays free-form, but those keys are now documented
as frozen, and the calibration progress is a typed field: `baseline_days` =
min(HRV days, resting-HR days) in the baseline window, so `calibrating ⇔
baseline_days < 7` exactly (the `details` value counts HRV days only).

## D21 — The contract is checked from Swift too

`API.md` carries a Swift mirror of every response type. `scripts/check_swift.sh`
(`make check-swift`, macOS) compiles that block straight out of the doc and decodes every
endpoint of the running stack with the app's decoder settings, then compiles the app's
*current* models from `../app` and checks they decode every endpoint the app calls
without silently dropping data (the app's decoders use `try?`). Not in CI: it needs a
Swift toolchain and the app checkout.

Found while doing this: the app's `SleepMath.percent` treats any value ≤ 1 as a 0–1
fraction, so a stage share of 1 % (common for awake time) would render as 100 %. The
API sends whole percentages only; `API.md` now says so explicitly. The fix belongs in
the app.

## D22 — Fixes from an independent review of the change set

A second-pass review of `e4ca28c..HEAD` found nothing that crashes, loses data or breaks
a deploy, and these wrong-result bugs, all fixed:

- Workouts crossing local midnight were scored only on the samples before midnight,
  because scoring filtered the day's samples. Each workout now loads its own window
  (the same one `GET /v1/workouts/{id}` draws); `check_api.py` syncs a 23:20–00:40 run
  and fails without the fix (39 of 80 zone minutes).
- The api counted the 400-day recompute limit in UTC hours, scoring in local hours, so
  a range spanning a DST change could pass the api and fail ten times in scoring. Both
  now use `scoring.RangeDays` (calendar days).
- `DayDetail.strain` was `null` for a day with under 30 s of HR data although
  `score.strain` was `0.0`.
- `PATCH /v1/me` reported database failures as `422`; the timezone is now validated up
  front and store errors are `500`.
- The PDB documentation claimed drains never block; that only holds on multi-node clusters.

## D23 — `ryftapp.de` lives in Route 53, in its own long-lived root

GoDaddy stays the registrar; the whole zone is delegated to Route 53 (the GoDaddy zone
served only its parking page — apex A and `www`, no MX/TXT, no DNSSEC — so nothing had to
be migrated). Every future subdomain is then a Terraform or ExternalDNS change, not a
manual GoDaddy edit. The zone is its own root (`infra/aws/dns`, `prevent_destroy`) so
destroying the cluster to save money never recreates it — a new zone means new
nameservers and another registrar change. CAA allows only Let's Encrypt.

## D24 — Traefik + cert-manager with DNS-01, HTTPS only

As `CLAUDE_FOLLOWUP_EKS_GOLIVE.md` planned (and the user chose over an ALB + ACM edge):
Traefik behind an NLB, certificates from Let's Encrypt via cert-manager. Two deviations
from that note:
- **DNS-01 instead of HTTP-01.** The zone is in Route 53, so no solver pods, no port 80
  and no extra NetworkPolicy rule; certificates can be issued before the API is public.
- **Port 80 is not exposed.** Without a plain-HTTP listener a misconfigured client can
  never send its bearer token in cleartext before a redirect. The app uses `https://`.
Traefik runs in `kube-system`, which the existing `ryft-allow-ingress-controller` policy
already admits, so `deploy/k8s/base` did not change. The NLB comes from the AWS Load
Balancer Controller (`aws-load-balancer-type: external`, IP targets).

## D25 — The edge add-ons are a Terraform root, not a Helm runbook

The go-live note listed `helm install` commands for `docs/OPERATIONS.md`; the user asked
for Terraform. They live in `infra/aws/kubernetes`, a separate root that reads the cluster
by name — the Helm/Kubernetes providers must not be configured from a cluster created in
the same apply. Pod Identity roles are created there too, next to the releases that use
them. ClusterIssuers come from a small local chart because `kubernetes_manifest` needs the
cert-manager CRDs at plan time. Chart versions are pinned in one `locals` block.
Prometheus (go-live step 3.3) is not part of this root yet. Per `CLAUDE.md`, all three
roots are applied by the user; nothing here was applied by the agent.

## D26 — Encrypted default StorageClass; the add-on's default is removed

EBS encryption-by-default is off in the AWS account, and an account-wide setting is not
the platform's to change. The EBS CSI add-on's own default class
(`ebs-csi-default-sc`) would create unencrypted volumes for health data, so it is turned
off and `infra/aws/kubernetes` defines `gp3-encrypted` (default, `Retain`). The EKS
overlay names it explicitly on every `volumeClaimTemplate` and PVC because those fields
are immutable. `Retain` means deleted PVCs leave volumes behind; the teardown in
`infra/aws/README.md` lists them.

## D27 — Overlay layout and secrets for EKS

`deploy/k8s/overlays/eks` (the path `CLAUDE.md` names) keeps everything EKS-specific;
`base/` is unchanged apart from a comment. Its `secrets.yaml` sits next to it because
kustomize refuses files outside the overlay root, hence `.gitignore` now covers
`deploy/k8s/**/secrets.yaml`. Image tags are a deliberate placeholder
(`replace-with-ci-sha`) until CI has pushed SHA-tagged images: applying earlier fails
loudly instead of running `latest`. `make k8s-validate` borrows `secrets.example.yaml` to
render the overlay when no real secret exists.

## D28 — Supabase for Postgres and Auth; the services stay the only data API

As `CLAUDE_FOLLOWUP_SUPABASE.md` decided: the Supabase project is the datastore, Supabase
Auth (Sign in with Apple) replaces the shared `API_KEY`, and the app never talks to
Supabase's Data API. Migration 0007 enables RLS with own-row policies and revokes all
table, sequence and function privileges from `anon`, `authenticated` and `service_role`
(also for future tables), guarded so plain Postgres still migrates. The services connect
as `postgres`, the table owner, which bypasses RLS. `AUTH_MODE=apikey` survives for
compose and `overlays/local-postgres` only and refuses to start without
`ALLOW_INSECURE_APIKEY_AUTH=true`.

## D29 — JWKS refreshed every 10 minutes; 401 only for bad tokens

The spec said "refreshed hourly". Supabase's docs say the JWKS is edge-cached for 10
minutes and clients should not cache longer (revoked keys must stop working), so the
refresh interval is 10 minutes, plus an on-demand refresh at most once a minute for an
unknown key ID. The app refreshes its session once on a `401` and signs the user out if
the retry fails, so every failure that is not the token's fault — no keys loaded, the
JWKS unreachable during an unknown-key lookup, the refresh rate limit, a database error
in the user lookup — answers `503` with `Retry-After` instead. Tokens must also carry
`role = authenticated` and not be anonymous (the anon key is itself a JWT).

## D30 — keyfunc v3.7.0, not the latest

keyfunc v3.8.x and the latest `golang.org/x/time` require Go ≥ 1.25; v3.7.0 (jwkset
v0.11.0, x/time v0.9.0) keeps the module's Go 1.24 floor (as D14 did for
client_golang). `golang-jwt/jwt` v5.3.1 needs Go 1.21.

## D31 — Multi-user schema and scoping details

- `devices` and `workouts` are keyed by `(user_id, id)`: both IDs come from the phone,
  and one iPhone can be signed into by two accounts (`check_api.py` reuses a device and
  a workout UUID across users).
- `EnsureUser` reads the user row on every request (replacing the old per-request
  `GetUser`) and writes only when it is missing, older than five minutes or the token's
  profile changed — no write per request.
- The scoring timer finds active users through `devices.last_sync_at` (indexed), not a
  `DISTINCT` over `samples` as the spec suggested; cheaper and equivalent.
- `POST /v1/recompute` is limited to one per user per minute through a conditional update
  (works across replicas) and published with a JetStream dedup ID.
- The insights cache is keyed by user and local day and bounded.
- `ryft_last_sync_timestamp_seconds` lost its `device` label (unbounded with many users,
  and it published device IDs).

## D32 — apikey mode can act as any user

In apikey mode the bearer `<API_KEY>:<uuid>` acts as that user. That is what lets
`check_api.py` prove isolation with fresh users on every run against compose. The mode is
local-only by construction (D28).

## D33 — Deploy changes for Supabase

`postgres.yaml` moved from `base/` to `overlays/local-postgres` (which also switches to
apikey mode). The project ref is set once in `base/configmap.yaml`; the services refuse
to start while it is the placeholder. The Supabase secret key lives in its own Secret
(`ryft-supabase-admin`, Vault path `secret/ryft-admin`) referenced only by api, so ingest
and scoring never hold it. The backup job dumps `--schema=public` of `DATABASE_URL`
(Supabase or local) instead of the in-cluster Postgres. A new `ryft-egress` policy
allows the services DNS, NATS and TCP 443/5432 out; NetworkPolicy cannot match the
Supabase hostnames.

## D34 — Small pools and transaction-level migration locks

Supavisor session mode holds one server connection per client connection, so each pod
keeps `DB_MAX_CONNS` (default 4, scoring 2) connections, recycled every 30 minutes. Not a
`pool_max_conns` URL parameter: the backup job's libpq `pg_dump` would reject it.
Migrations now take `pg_advisory_xact_lock` inside each migration's transaction and
re-check `schema_migrations` there, so a pod dying mid-migration cannot leave a session
lock behind on a pooled connection.

## D35 — Request IDs are always the server's

Every request gets a UUIDv7 from the outermost middleware. It is returned in
`X-Request-ID` and `request_id` in error bodies, logged on every line of the request,
and carried in the `ryft.ingested` event so scoring's lines for a sync share its ID. A
client-sent `X-Request-ID` is logged as `client_request_id` only if it matches
`[A-Za-z0-9._:-]{1,128}`, and is never adopted: a client-chosen ID could collide with, or
be planted into, another user's log trail. The request ID lives in a mutable
`logx.Fields` struct in the context, which inner layers fill in (route, user) and which
survives `r.WithContext` copies. That is also how the route-pattern metric labels (D14)
reach the outer middleware.

## D36 — Per-user, per-pod token buckets

The rate limit is in memory in each pod, with no Redis. The effective limit is therefore
up to replicas × limit (≤ 4 api, ≤ 4 ingest), which is acceptable for a guard rail. It
is keyed by the verified user ID, not the client IP: mobile clients share carrier NAT
addresses, and behind the load balancer the source IP is not reliable. It runs after
token verification and before `EnsureUser`, so a throttled request costs no database
query. Classes:

- `POST /v1/sync`: 2/s, burst 60. A 90-day first backfill is a few dozen pages.
- Everything else: 10/s, burst 60. App launch is about 10 requests.

`POST /v1/recompute` keeps its own database gate (one per user per minute, D31), which
works across replicas. Unauthenticated floods are not limited by the services; each
costs one signature check at most, and unknown-key JWKS refreshes are themselves
limited (D29). A per-IP limit belongs at the edge (a Traefik `RateLimit` middleware on
the Ingress) if it is ever needed.

## D37 — Generic 5xx, 413 and hardening headers

Before, a database error's text (SQL, table names) went to the client in the `500`
body. Now every unexpected error answers `{"error":"internal error","request_id":…}`,
and the error itself is logged under that request ID (`httpx.Fail`). Request bodies have
explicit limits: 64 KiB in general, 32 MiB for `POST /v1/sync`. Oversized bodies get
`413` instead of a `400` "bad json", so the app can tell them apart. That is a status
change for an existing error, recorded in the API changelog; the app only branches on
401/429/503. Every response sends `Cache-Control: no-store` (health data must not sit in
a shared or on-device HTTP cache), `nosniff`, `X-Frame-Options: DENY`, a `default-src
'none'` CSP, `Referrer-Policy: no-referrer` and HSTS. The server sets
`MaxHeaderBytes` 64 KiB and `IdleTimeout` 120 s.

## D38 — Request deadlines as context timeouts, not `http.TimeoutHandler`

api requests get 15 s and syncs 50 s, as a context deadline inside the server's 60 s
write timeout. `http.TimeoutHandler` would buffer every response and write a plain-text
503 while the handler may still be running. A context deadline instead makes the pgx
calls return `context.DeadlineExceeded`, which `httpx.Fail` answers with `503 "request
timed out"` and `Retry-After`, so the app retries rather than reporting a server error.
Retrying a sync is safe because it is idempotent.


## D39 — Account deletion: hard delete, tombstone, locks, then Supabase

`DELETE /v1/me` hard-deletes every row in one transaction rather than soft-deleting:
nothing in the product needs a deleted account's health data, and an erased row cannot
leak. What remains is a tombstone (`deleted_users`: ID, timestamps). A deleted user's
access token stays valid for up to an hour, and without the tombstone `EnsureUser` would
recreate the account on the next request. Concurrency:

- `EnsureUser`'s write path and `DeleteUser` take the same per-user transaction-level
  advisory lock. A recreate therefore either commits before the deletion (and is then
  deleted with it) or sees the tombstone.
- `DeleteUser` locks the user row `FOR UPDATE` before deleting anything. Syncs in flight
  hold a key-share lock through their foreign keys, so they commit first and their rows
  are deleted too. Later syncs fail the foreign-key check.

The integration tests prove both with a held transaction, and they fail with either lock
removed. The Supabase auth user is deleted after our transaction commits. If that call
fails, the account is still erased on our side, the response says
`auth_user_deleted: false`, and each api pod's reconciler retries it. That reconciler
also re-deletes accounts that have a user row despite a tombstone, which happens after a
restore. `DELETE /v1/me` gets its own auth chain without the user lookup, so a retry
after a deletion still reaches the handler. It runs detached from the client
(`context.WithoutCancel`) with a 2-minute deadline. Apple token revocation is not part
of this (see `SUPABASE.md`).

## D40 — Source de-duplication per hour, and for sleep per night

The spec said to prefer the source with the most samples *that day*. A day-level
winner drops the phone's samples for the hours the watch was charging (and the reverse
for a phone left on a desk), so the winner is chosen per sample type and per clock hour.
Within an hour, "most samples" picks the device that was worn. Ties go to the name that
sorts first, so the result does not depend on row order. A workout's samples are chosen
from the whole hours around it (`SampleWindow`) and then cut to its window, so workout
load, workout curve and day strain always agree on the source.

The spec named `heart_rate`, `steps` and `active_energy`. Sleep has the same flaw and a
larger effect: two trackers' stages were summed, which doubles a night. So sleep is
de-duplicated as well, one source per night, the one with the most asleep minutes. HRV,
resting HR, respiratory rate and SpO₂ are averaged rather than summed and are left as
they are. Choosing the source with the largest total for steps was considered and
rejected: it rewards whichever device over-counts.

## D41 — Steps and active kcal as daily totals

Both are stored as whole numbers on `daily_scores` (migration 0008), summed from the
local day's samples after source de-duplication (D40). A sample counts on the day it
starts, the rule the ingest's dirty-day calculation already uses, and it is not split
across midnight. They are nullable: no samples means `null`, not `0`, so "not tracked"
and "did not move" stay apart. `DayDetail.strain` repeats them for the Strain screen.
It stays `null` without heart-rate data (the invariant fixed in D22), so a phone-only
user sees steps on `score` only. They are informational and do not change the strain
score.

## D42 — Least-privilege database roles and a migrate job

Every namespace used to hold the same owner credential, which can drop tables and read
every user's data. Each service now connects as its own role (`ryft_ingest`,
`ryft_scoring`, `ryft_api`, migration 0009) with only the table privileges its queries
use, derived from the store calls of that service. scoring may update only the load
columns of `workouts`, so the phone's data cannot be rewritten by the scorer. None of the
roles can run DDL, so migrations moved out of the services into `cmd/migrate`. It runs
once per deploy as the owner (Kubernetes Job in `ryft-migrate`, a one-shot compose
service). The services wait for the schema instead of applying it (`db.WaitMigrated`,
up to 10 minutes, then exit so Kubernetes retries).

- **Passwords:** migrations never contain them. The roles are created `NOLOGIN`, and the
  migrate job enables `LOGIN` and sets each password from `DB_PASSWORD_<SERVICE>`.
  Terraform (`infra/vault`) generates the passwords and writes each one only into the
  owning service's Vault namespace, plus the migrate namespace. The job sends a SCRAM
  verifier computed in Go (Go 1.24 `crypto/pbkdf2`, pinned against an independent
  implementation), so the plaintext cannot appear in Postgres's statement log.
- **RLS:** on Supabase, RLS is on and now applies to the services. A permissive
  `<table>_services` policy admits the three roles; the grants are what limit them. This
  is simpler than `BYPASSRLS`, which a non-superuser `postgres` may not be able to grant
  on Supabase.
- **Compose:** compose runs the same roles, so a missing grant fails `make smoke`
  locally, not in production.

## D43 — One NATS user per service, scoring owns the stream

NetworkPolicy only decides who can reach port 4222, and NATS used to accept anyone who
got there. Now every service authenticates as its own user, with the narrowest
permissions that still work:

- **ingest, api:** publish `ryft.ingested` only.
- **scoring:** the JetStream API subjects of stream `RYFT` and consumer `scoring`, plus
  `$JS.ACK.RYFT.scoring.>`. It cannot publish events or delete the stream.

Each client uses a custom inbox prefix, `_INBOX_<service>`, and may subscribe only
there. With the default `_INBOX.>`, any client could read every other client's replies.

Stream creation moved from every service to scoring, the consumer. A publisher that
starts before scoring has ever run gets a publish error. The sync is still stored, the
error is counted in `ryft_events_published_total{result="error"}`, and scoring's
15-minute pass picks the data up.

The server config is one file for compose and Kubernetes, and the passwords come from
the environment (NATS resolves `$VAR` from it). On Kubernetes they are bcrypt hashes
generated by Terraform (`random_password.bcrypt_hash`), so the NATS namespace never
holds a usable password; each service's plaintext exists only in its own namespace.
The bcrypt path was checked against `nats:2.11` with `$2a$` hashes, and
`permissions_test.go` fails against a permissive config.

## D44 — One namespace per workload, default deny both ways

Following `CLAUDE_FOLLOWUP_EKS_GOLIVE.md` step 2b, every workload has its own namespace:
`ryft-ingest`, `ryft-scoring`, `ryft-api`, `ryft-nats` and `ryft-migrate`.

- **Layout:** `base/<service>` holds namespace-neutral manifests, `services/<service>`
  sets the namespace, and `overlays/eks` composes all five.
- **Network policy:** every namespace denies ingress and egress by default and allows
  DNS (`base/common`). Each workload then allows exactly its flows. The old single
  namespace denied only ingress; egress was a port allow-list to anywhere, cluster
  included. Internet egress (443/5432) is now limited to public addresses (RFC 1918,
  CGNAT and link-local excluded), so a compromised pod cannot reach the VPC, the node
  metadata service or other pods on those ports.
- **Namespace selection:** policies match namespaces by `kubernetes.io/metadata.name`
  rather than the spec's `ryft.dev/service` label. The API server sets that label and
  nobody can relabel it; a Terraform-set label can be edited by anyone who may patch
  namespaces.
- **Pods:** they run without an automounted service-account token (no workload talks
  to the Kubernetes API), and Pod Security `restricted` is enforced on every
  namespace. NATS now runs as uid 1000 on a read-only root filesystem (checked with
  `nats:2.11-alpine`).
- **Ingress:** api and ingest each have an Ingress in their own namespace for the same
  host, with their own certificate, since a TLS Secret cannot cross namespaces. Only the
  api Ingress feeds ExternalDNS (`ingress-hostname-source: annotation-only` on ingest).
- **Removed:** scoring lost its Service (nothing calls it). The old root kustomization,
  `deploy/k8s/vault` and `secrets.example.yaml` are gone: EKS gets its Secrets from
  Vault, and `local-postgres` gets them from `scripts/local-secrets.sh`, one env file
  per namespace.
- **Backups:** as the spec says, the in-cluster `pg_dump` job left the EKS path with the
  in-cluster Postgres. On EKS the backups are Supabase's (plan-dependent); the job stays
  for `local-postgres`.

## D45 — infra/vault: corrected paths, generated credentials, one more namespace

- **Amended by D186, D187:** on the CE side the per-namespace HCP layout is replaced by one `auth/kubernetes` mount and a
  mount, policy and role per service; the long-lived `vault-auth` reviewer tokens go at the decommission (#145, #146, #147,
  #151, #152, #153; not applied).

The user's design stays: Kubernetes auth with a TokenReview reviewer per namespace,
the Vault Secrets Operator per namespace, and Terraform owning the namespaces and
service accounts. The user chose this over JWT auth against the EKS OIDC issuer, which
would have needed no reviewer tokens and no network path from HCP to the EKS API. The
changes:

- **Fix:** the generated `VaultAuth.spec.namespace` and the `login_check` output used
  the path relative to the provider (`ryft/api`). On HCP that path is `admin/ryft/api`,
  so every operator login would have failed. The template now uses a plan-time local
  with the parent prefix, and the golden test fails if it regresses.
- **Generated credentials:** the database and NATS passwords are now generated
  (`random_password`, D42 and D43). They are written only where used: a role URL per
  service, the owner and role passwords only to `migrate`, and bcrypt hashes only to
  `nats`. `tfvars` takes the pooler host, the owner password, the project ref and the
  Supabase secret key, which was missing for account deletion (a `check` block warns).
  The project ref stays in Vault, as designed, and left the ConfigMaps so there is one
  source.
- **New namespace:** `migrate`, the only holder of the owner credential.
- **Operator restarts:** `nats` restarts a StatefulSet; the migrate Job restarts
  nothing.
- **Hardening:** Pod Security `restricted` labels on the namespaces, and no automounted
  token for the workload and reviewer service accounts. The reviewer comment no longer
  claims a per-namespace blast radius: `system:auth-delegator` is cluster-wide, and a
  leaked reviewer token can review tokens, not read secrets.
- **Tests:** mocked `terraform test` checks the keys per namespace, that the owner
  password never leaves `migrate`, bcrypt-only NATS, role bindings, policies and
  Pod Security. The golden manifests are also checked against the operator's CRD
  schemas by `make k8s-validate`.
- **Defaults:** `eks_cluster_name` now defaults to `ryft-prod-euc1`, the applied name.

## D46 — The Vault Secrets Operator is a Terraform add-on

- **Amended by D186:** VSO's connection target changes per namespace to the in-cluster Vault, one cutover PR at a time
  (D191); the add-on itself stays.

The go-live spec had it as a manual `helm install`. Like the other add-ons (D25) it is
now a pinned `helm_release` in `infra/aws/kubernetes` (chart 1.6.0, CRDs still
`secrets.hashicorp.com/v1beta1`). Its default VaultConnection and default auth method
are off, so a namespace without its own VaultAuth gets no secrets at all. The `_raw`
key, the whole KV secret as JSON, is excluded globally and on each generated
VaultStaticSecret. Through `envFrom` it would have become one more environment
variable holding every credential, as seen on the first real sync. The chart was
rendered with these values and validated (33 resources).

## D47 — Start-up order and backoff instead of crash loops

On the first EKS deploy, the services started next to the migrate job, tried their
database roles before migrate had set the passwords, and exited, as designed. Kubernetes
restarted them quickly and in lockstep, and Supavisor's circuit breaker blocked the roles
(`ECIRCUITBREAKER … too many authentication failures`) well after the passwords existed.
Five restarts later they came up.

Two changes, either of which would have prevented it:

- **Backoff:** the services retry the database (`db.Open`) and NATS (`events.Open`) with
  backoff, 5 s doubling to 60 s with ±20 % jitter (`internal/retry`), instead of exiting.
  The database step is bounded by `MigrateWait` (10 min) and NATS by 5 min. Reproduced
  locally: with `ryft_api` set `NOLOGIN`, the api logged two retries and connected as
  soon as the role could log in, without a restart.
- **Staged apply:** `make k8s-apply-eks` applies NATS and the migrate Job first
  (`ryft.dev/stage=first`, a label only on those two namespaces' objects), waits for
  them, and only then applies the services.

The same race exists when rotating a database password: the services must not get the
new one before Postgres has it. `OPERATIONS.md` gives the forced order (migrate's Secret
first, the migrate job, then the service's Secret). A restart-free rotation with two
alternating roles was considered and not built; rotation is rare and manual.

## D48 — Apple token revocation: code once, encrypted, in its own table

Apple requires that deleting an account also revokes the app's Sign in with Apple
grant. Supabase's native sign-in keeps no Apple token, and the `.p8` key may not ship
in the app, so the api does it. The app sends the one-time authorization code to
`POST /v1/me/apple-authorization`; the api exchanges it for a refresh token and revokes
that token on `DELETE /v1/me`, before deleting the Supabase user. Deviations from the
spec:

- **Its own table, not `users.apple_refresh_token`.** `ryft_ingest` and `ryft_scoring`
  can read `users`; only `ryft_api` can read `apple_tokens`. While a deletion waits on
  Apple, the encrypted token sits in the tombstone, and ingest's tombstone read narrowed
  to the `id` column. Migration 0010; the grant matrix test pins both.
- **`APPLE_CLIENT_ID` is the bundle ID, not a Services ID.** Native sign-in issues
  codes for the app's bundle ID (`dev.timkrebs.ryft`), and the exchange's `client_id`
  must match. A Services ID only applies to web sign-in.
- **Encryption:** AES-256-GCM with `DATA_ENCRYPTION_KEY`, 32 random bytes generated by
  `infra/vault` into the api namespace only. The user ID is the associated data, so a
  ciphertext copied to another row does not open, and a version byte allows a later
  key rotation. The key must not be replaced casually; tokens sealed with it would no
  longer open, and their accounts would not be revoked at Apple.
- **Identity check:** if the access token carries the Apple identity
  (`user_metadata.provider_id` with Apple's issuer), the exchanged code's `sub` must
  match it (`422` otherwise). That catches a code from another Apple ID or an app bug.
  The `id_token` from the exchange is read without signature verification, since it
  comes straight from Apple over TLS in reply to our own authenticated request.
- **Status codes:** `501` when not configured (local, apikey), `422` for a used or
  expired code (the app does not retry), `503` + `Retry-After` when Apple is
  unreachable. Revocation failures never block the deletion: the data is erased either
  way, and the reconciler retries as it does for Supabase (`step="apple"` in
  `ryft_account_deletions_total`).

## D49 — Recreate the Supabase project in Frankfurt

The first production project landed in eu-west-1 (Ireland), the cluster in
eu-central-1. That is legal (both EU) and works, but every query crosses regions
(~20–25 ms; an API call is 2–5 queries), and a project cannot move. The user decided to
recreate it in Frankfurt before inviting anyone, while the database holds only test
data; `SUPABASE.md` → *Moving the project to Frankfurt* is the runbook. The platform
needs no code change: the region is only in the pooler host and the project ref
(`infra/vault` tfvars), and migrate builds the schema in the new project.

## D50 — Rescoring everyone runs inside scoring, not through the API

The spec suggested one `POST /v1/recompute` per user using the admin key. But that
endpoint acts as the user whose access token it carries, and the Supabase secret key
cannot mint user tokens. Working around that would mean a new admin path into the api.
Instead, the scoring binary has a `rescore` subcommand, run in the scoring pod with
`kubectl exec` (`scripts/rescore_all.sh`). It uses scoring's own least-privilege role,
which may read raw data and write scores and nothing else. It needs no new credential,
no NATS round trip and no per-minute gate, and rescores each user's days oldest first.
Concurrent events for the same days are harmless, since scoring a day is an idempotent
upsert.

No rescore is needed today. The production database was created on 2026-10-18 by the
current code, so no day was scored with older rules (and the Frankfurt project will
start empty as well).

## D51 — Grafana Cloud collector: the onboarding preset, isolated, token in Vault

- **Amended by D201, D202 (decided, not built):** monitoring's operator objects become an Argo CD application in a project of
  their own, and the collector a Terraform add-on that also owns the namespace.

The user chose Grafana Cloud's Kubernetes Monitoring with the onboarding's full preset:
a root, host-network Alloy DaemonSet with node log files, cgroups and storage mounted,
Beyla eBPF, an SDK-injection webhook, and pipelines from Fleet Management. That cannot
run under Pod Security `restricted`. It is kept as chosen, with four changes:

- **Namespace:** `monitoring`, created by `infra/vault` with Pod Security `privileged`,
  instead of the shared `ryft` namespace from the generated command.
- **Token:** the Fleet Management token is a Terraform-managed secret in Vault
  `admin/ryft/monitoring`, synced by the operator. The chart reads it from that Secret
  (`remoteConfig.secret.create: false`), never from a `--set` flag. The token shown
  during onboarding must be rotated.
- **Logs:** RYFT's pod logs carried users' daily scores until D114 and go to CloudWatch (D52), not
  Grafana Cloud. Because the collector can read every log file on the node, this is a
  Fleet Management setting (exclude `ryft-.*`), checked by an empty Logs query, not an
  enforced boundary. Making it one would mean dropping `filesystem-log-reader` from the
  preset.
- **Metrics port:** a host-network collector scrapes from node addresses, and on EKS
  nodes and pods share the VPC range. Opening the API port 8080 to that range would let
  every pod reach the API, so `/metrics` moved to port 9090. Only 9090 is opened to the
  VPC; it carries counters and route labels, no user data.

Beyla still sees RYFT's HTTP traffic (routes, status, durations; trace URLs contain
workout UUIDs). Excluding the `ryft-*` namespaces from Beyla's discovery is the next
step if that matters.


**2026-10-19, as deployed:** the onboarding now names two collectors, `alloy-daemonset`
and `alloy-deployment`, and Fleet Management assigns its Kubernetes pipelines by those
names; a single collector called `alloy` received only self-monitoring and sent no
cluster metrics. The values follow the onboarding (two collectors, node-exporter on),
without Kepler, OpenCost and k8s-manifest-tail (pod slots, and OpenCost would need a
second inline credential). Chart 4.5.3 needs `auth.type: basic` and the user as a
literal `usernameFrom` when the token comes from an existing secret, and the daemonset
advertises its cluster address on `ens5` (Amazon Linux 2023), or the three collectors
never form one cluster.
## D52 — Logs in CloudWatch, not Loki

The spec left the choice open; the cheaper one wins. At alpha volume CloudWatch Logs
costs about €1 a month plus €1 for the KMS key, needs no extra pods on two t3.medium
nodes, and keeps health data in the account and region that already hold the cluster.
Loki would need object storage, pods and upgrades, or Grafana Cloud's hosted Loki, which
means a further processor of health data. Fluent Bit ships only the `ryft-*` namespaces
and Traefik. The group keeps 14 days, encrypted with a key that CloudWatch Logs may use
for `/ryft/*` groups only, and is readable by the account's administrators only
(`OBSERVABILITY.md`).

## D53 — Per-IP limit at the edge, with client IPs preserved

Traefik's `RateLimit` middleware limits each client to 20 requests a second, bursts of
50, before a token is checked; the per-user limit (D36) takes over after it. With
`nlb-target-type: ip` the NLB had hidden client addresses, which would have put every
client into a handful of buckets, one per NLB address. The target-group attribute
`preserve_client_ip.enabled=true` fixes that; the load balancer controller manages the
security-group rules. The middleware is an EKS-overlay object (Traefik-specific), one per
namespace, since Traefik references middlewares within a namespace.

## D54 — Remote state: one bucket, partial backend configuration

*Superseded by D56.* The migration emptied the four local states without writing them
to S3.

`infra/aws/state` creates one S3 bucket for all four roots, each with its own key and S3
lockfiles. The bucket is versioned (90 days of old versions), private, TLS-only and
encrypted with its own KMS key. The backend blocks hold only key, region and locking.
Bucket and key ARN come from a git-ignored `infra/backend.hcl` that the bootstrap root
prints, which keeps the account ID out of the repository. The bootstrap root's own state
stays local: it holds no secrets and can be re-imported.

Retired on 2026-10-19: the bucket was destroyed and `infra/aws/state` and
`infra/backend.hcl` were removed from the repository.

## D55 — Budget in USD; the apex site in the cluster

AWS Budgets alerts in USD: USD 165 ≈ €150, at 80 % actual and 100 % forecast, created
only once a recipient is set, so a plan without one does not fail. The apex site runs as
an unprivileged nginx in `ryft-web`. It reuses Traefik, the DNS-01 certificate and
ExternalDNS, which S3 + CloudFront would duplicate with an ACM certificate in us-east-1.
Its `apple-app-site-association` lists `webcredentials` already, so password AutoFill
works for email accounts, and `applinks` under `/auth/*` for later universal links.
Apple fetches it without following redirects, so `www` redirects to the apex and the app
names `ryftapp.de` itself.

## D56 — State in HCP Terraform, one workspace per root, runs stay local

The S3 attempt (D54) failed in the worst way. `terraform init -migrate-state` emptied
all four local states without writing them to the bucket, and an apply against the
empty Vault state tried to recreate existing namespaces. The last full states survived
only in `terraform.tfstate.backup`. The user moved state to HCP Terraform (organization
`tim-krebs-org`).

- **One workspace per root.** `ryft-prod-euc1-platform` (`infra/aws`),
  `ryft-prod-euc1-dns`, `ryft-prod-euc1-kubernetes` and `ryft-prod-euc1-vault`.
  Merging the three AWS roots into one would have meant cross-root state moves right
  after the incident. It would also have made the Kubernetes and Helm providers depend
  on a cluster being created in the same run, so the separation stays.
- **Local execution.** HCP stores, locks and versions the state and records each run.
  Plans and applies stay on the operator's machine with the operator's credentials, as
  before, so no cloud credentials sit in HCP. `infra/vault` keeps writing the operator
  manifests into the repository, and the providers keep using `aws eks get-token`.
  Remote execution would need dynamic credentials (AWS OIDC, Vault JWT), Kubernetes
  access without the aws CLI, and the manifests as outputs; it can come later.
- **Pinned version.** Terraform is pinned to exactly `1.16.6`, as the user asked, in the
  code, in CI and in the workspaces.
- **Migration with checks.** `make tf-migrate-hcp` refuses unless the workspace exists
  and runs locally, keeps a copy of each state outside the repository, moves the S3
  backend cache aside before `init` so that no partial S3 state can travel (Terraform
  refuses `-reconfigure` with a `cloud` block), pushes only into an empty workspace, and
  compares resource counts.
- **CI** validates, lints and tests every root offline (`init -backend=false`): no HCP
  token and no credentials in GitHub, and CI never writes state. Speculative plans on
  pull requests would need remote execution.

## D57 — Three nodes, one per zone; prefix delegation next

On 2026-10-19 the deploy stopped with the migrate Job Pending: "0/2 nodes are available:
Too many pods". A t3.medium takes 17 pods, one per secondary IP address. Two nodes held
34, and the add-ons, the new Fluent Bit DaemonSet and rollouts stuck on a database
without roles used all of them. The Grafana collector adds about ten more (alloy and
beyla on every node, kube-state-metrics, beyla's cache, the SDK injector).

- **Three nodes** (`min_size = desired_size = 3`). They give 51 slots, the capacity
  `infra/aws/README.md` already planned for metrics. One node per zone also means the
  single-replica NATS, whose EBS volume cannot leave its zone, always has a node to run
  on. The cost is about $35 a month.
- **Not yet prefix delegation.** It raises the limit to 110 pods per t3.medium for
  free. It needs a further node rotation, though, and the kubelet then reserves about
  1 GiB more memory per node, so memory becomes the limit. It is the next step when 51
  slots get tight; the HPA maximums do not fit today.
- **Not bigger instances.** A t3.large takes 35 pods. Two of them (70 slots) would add
  about $70 a month against $35 for the third t3.medium, and they would leave one zone
  without a node. (Superseded by D64: three t3.large.)

## D58 — Train without M3: muscular load only from logged sessions

M3 (strain target: a daily target with bands, and a duration-based muscular-load estimate) is
deferred until the account flows are verified on a device; M3b (Train) was built
first, as the user decided. M3b only needs from M3 a place for muscular load and its
addition to the day's TRIMP, so that is all it takes: `workouts.muscular_load`,
`daily_scores.muscular_trimp`, added before the compression. Only logged sessions fill
it. When M3 comes, its `k[activity] · duration_min` estimate fills `muscular_load`
only for strength-type workouts *without* an attached session, and its target and bands
build on the same strain.

## D59 — The strength load model and its calibration

The spec's formula, `reps × (weight / e1RM)² × muscleFactor`, cannot hit all of its own
reference points. Against the e1RM of its own high-rep sets, a bodyweight set runs at
intensity ≈ 0.7, so a 20-minute circuit scored near strain 15 instead of 5. Twelve
Olympic singles scored near 6 instead of 8.

- **muscleFactor = muscle mass × a load factor per exercise.** The mass comes from the
  muscles (primary in full, secondary half; weights in `SCORING.md`). The load factor
  defaults by kind and is set per built-in where the kind misleads: Olympic lifts
  1.15, weighted pull-ups and dips 0.6. It is a column (`exercises.load_factor`), not
  part of the API.
- **Anchors: strain, not TRIMP.** The spec wrote "TRIMP ≈ 85 → strain ≈ 11". On the
  existing compression (scale 80) TRIMP 85 is strain 13.7, and changing that scale would
  move every heart-rate strain. The strain values are what users see, so they are
  pinned: 11.0, 8.0 and 5.1 (TRIMP 59.3, 38.1, 22.3) with `strengthScale = 0.6`.
- **e1RM as of the session, own sets included.** Rescoring old sessions gives the same
  answer, and intensity cannot exceed 1. A first session is scored against itself, a
  little high (≈ 0.86 for fives) until history exists.
- **Body weight**: the session's, else the last one logged, else 75 kg. HealthKit body
  mass is not synced (yet).
- **Unilateral reps are per side**, so the load counts both sides; warm-ups a quarter;
  time and distance sets the spec's per-minute / per-100 m rates times muscleFactor.

## D60 — Which workout carries a session's load

A HealthKit workout of activity `strength`, `functional_strength` or `crossfit` that
overlaps at least half of the session (largest overlap, then the earlier start; one
session per workout), else a workout scoring creates with a fixed id
(`train.SessionWorkoutID`). The rule runs on every pass for the session's day, because
the watch's workout often syncs after the app completed the session. Then the load moves
to it, the created workout is deleted and `sessions.workout_id` changes; the API says
so. A day's muscular TRIMP comes from its sessions, not from the workouts, so it cannot
be counted twice. Workouts whose session is gone or no longer completed are released
on any pass of that user.

## D61 — Saving sessions: merge while in progress, a 409 that carries the server copy

The app saves the whole session after every set and replays an offline queue, so saves
arrive late and out of order.

- **In progress: merge by id.** Exercises and sets in the body are written; ones only the
  server has are kept. An old queued save therefore never deletes newer sets. The cost:
  deleting a set while in progress is not possible by omission; the app unchecks it
  (`completed_at: null`), and unchecked sets count nowhere.
- **Conflict: per set, by the app's `updated_at`.** If a set exists on both sides and the
  stored `updated_at` is later, nothing is written and the answer is `409` with the
  server's whole `Session` as the body. The app merges by set id (later `updated_at`
  wins) and saves again. Equal timestamps are a replay, not a conflict. The app's clock
  is trusted for ordering its own edits; the server never invents one.
- **Completed: replaced whole**, so edits after the workout can remove sets; `ended_at`
  stays when the body has none. Status moves only forward: `completed` only via
  `…/complete`, never back to `in_progress`; `discarded` takes a session out of every
  total. An edit or delete of a completed session recomputes its records and rescores
  its days (old and new).
- Values are clamped (reps ≤ 100, kg ≤ 500, RPE 1–10, …) rather than rejected; structure
  (positions, set indexes, unknown exercises) is rejected with `422`.
- Session saves get their own rate-limit bucket with the sync budget (2/s, bursts of 60),
  and Train documents a 256 KiB body limit.

## D62 — Built-in content: seeds with fixed ids, loaded by the migrate job

173 exercises (English and German names, muscles, equipment, load type, body-weight and
load factors) and four plans (Full Body 3× 5×5 with linear progression, Upper/Lower 4×
by RPE, Weightlifting 4× as a four-week %-of-e1RM wave, 5/3/1 4× with Boring But Big)
live as JSON in `internal/db/seed` and are embedded in the migrate binary, which loads
them after the migrations.

- **Fixed ids** (UUIDv5 of the slug, and of the plan, week, day and position for plan
  days and exercises). The app caches built-ins, and sessions refer to them, so an id
  never changes; a test pins two of them.
- **Idempotent**: upsert by slug and id, rows touched only when they changed. A
  built-in that leaves the seeds is archived, never deleted (old sessions name it).
  A removed plan day or exercise is deleted; sessions keep their sets and their reference
  becomes `NULL`.
- **Language**: `name` follows `Accept-Language` (German or English); both names are
  always in the response, so a cached library does not depend on the device language.
- Built-ins have `user_id NULL`: readable by everyone, changed only by the seeds (the api
  answers `403`; on Supabase, RLS admits reads only).
- **Numbers as double precision.** 0011 made them `real`, and they read back with float4
  noise (75.1 as 75.0999…). 0012 converts them. It is a new migration because 0011 was
  already applied to local databases.

## D63 — Train ownership: api writes what the user enters, scoring what it derives

The api writes exercises, plans, enrolments, sessions and records (`ryft_api` owns
those tables). Scoring writes what it derives: a session's load columns (column grants
only) and the workout that carries the load. It may create and delete only its own
workouts (`source = 'ryft-session'`; restrictive RLS policies on Supabase) and set only
`muscular_load` and `session_id` on the phone's. The api's `…/complete` computes the
same load with the same code (`Engine.SessionLoadNow`), so the response is final in
practice; scoring's later pass is authoritative and re-runs on every rescore.

## D64 — t3.large nodes for the whole Grafana Cloud stack

Grafana Cloud's onboarding deploys more than the collectors: node-exporter, Kepler,
OpenCost and k8s-manifest-tail, and it now names two collectors (D51). On three
t3.medium (17 pods each, D57) RYFT, the add-ons and the core of that stack left two
slots; the rest and the HPA maximums did not fit. The user chose bigger nodes.

- **3 × t3.large**, still one per zone: 35 pods and 8 GiB each, 105 slots, about 55 in
  use. The HPA maximums and a rotation's surge fit, and memory stops being tight (the
  "large" collector preset requests 1 GiB per collector). This replaces D57's "not
  bigger instances" and its prefix-delegation plan.
- **Cost**: about $105 a month more, roughly $350–370 in all. The budget alarm's
  default ($165) is far below; raise `monthly_budget_usd`.
- **Changing the type replaces the node group** (the instance type cannot change in
  place): the module creates the new one first, then drains and deletes the old one.
  PDBs keep one api and one ingest pod; NATS and scoring restart once.
- **OpenCost's credentials** come from `ryft-secrets` like the token: `GC_TOKEN` (the
  same Grafana token as in the onboarding) and `PROM_USERNAME` (the stack's
  Prometheus user, a number), both from Vault, never in the values file.

## D65 — Sleep quality: performance, efficiency and restorative sleep

Quality was a copy of sleep performance, so a long but restless night looked as good as
a deep one. M4 gives it its own score: `0.6 · performance + 0.2 · efficiency + 0.2 ·
restorative`.

- **Performance keeps the most weight** because it is the part tied to the person's
  need; efficiency and restorative sleep describe how the time was spent.
- **Restorative** is deep + REM against **40 %** of time asleep, capped at 100. Adults
  typically spend roughly 15–20 % in deep and 20–25 % in REM, so 40 % is a good night,
  not an exceptional one. Without stages it equals performance (the formula then
  weighs performance 0.8), rather than punishing older sources.
- **The labels stay** (good ≥ 80, fair ≥ 60). Nights now land a few points higher than
  their performance when they are efficient and deep, lower when not. The brand board's
  82 % "good" corresponds to performance 72.
- **Old rows**: the Sleep screen computes quality from the stored totals until a night is
  rescored, so the app sees one formula at once; `DailyScore.sleep_quality` stays `null`
  for them until the rescore.

## D66 — Naps: the 10:00–20:00 window and splitting the night

The spec's nap window is 10:00–20:00 local, but the night window (D−1 20:00 to D 13:00)
already covers the morning. Choices:

- **A nap is decided by its end**, like the night: sleep ending 10:00–20:00.
- **The night is the block with the most sleep** in its window, blocks ending at a
  60-min pause (a waking hour, not a trip to the bathroom). Only *other* blocks that end
  from 10:00 become naps. Blocks before stay with the night, so a short doze before
  bed changes nothing, and a late sleeper's one long block until 11:30 stays the night.
- **The afternoon** (13:00–20:00), which no night window covers, is all nap. Morning and
  afternoon naps are joined before counting, so a nap across 13:00 is one nap.
- **Counting**: pauses under 30 min join one nap, a nap counts from 20 min asleep, the
  day's credit is capped at 90 min. Shorter dozes are noise or a phone left on the bed.
- **The credit goes to the next night** (the nap's day D credits D+1's need), computed
  from D's raw segments when D+1 is scored, not from D's stored `nap_min`, so the order
  in which days are rescored does not matter.
- **One source per window**, as for nights (D40).

## D67 — The learned baseline: which nights qualify, and rescoring in-process

The baseline (460 min by default) should be the person's own. Estimated from what sleep
the body takes when it is not repaying anything:

- **Qualifying night**: recovery ≥ 67 that morning (green) after a day with strain < 10.
  A green morning after a hard day is often the body catching up; an easy day before
  keeps the strain top-up out of it.
- **Median, not mean**, of those nights, so one 11-hour lie-in does not move it. At least
  14 nights with sleep and 7 qualifying in the last 30 days; clamped to 360–570
  (6–9.5 h) so a broken tracker cannot set an absurd value.
- **Weekly**, Sunday from 04:00 local: often enough to follow a change, rarely enough
  that the need does not wobble. It runs in scoring's 15-minute pass (once per user and
  Sunday per pod, also when there is too little data) and as `scoring learn-baselines`.
- **Manual wins.** `PATCH /v1/me` with `sleep_base_min` sets the source to `manual`;
  the estimate is still stored (`sleep_base_learned_min`) so the app can offer it, and
  `sleep_base_manual: false` switches back. Users who had already changed 460 before
  M4 are marked manual by migration 0013, because they chose that value.
- **Rescore the last 7 days in the same process** when the baseline in use moves,
  rather than publishing a recompute event: scoring is the only writer of scores, the
  week is a few hundred milliseconds, and the debt of the coming nights then chains
  through the new value at once. Older days keep the baseline they were scored with
  until a full rescore.
- **The grant**: scoring may update only the four baseline columns of `users`.

## D68 — The planner's efficiency: the last 7 nights, never below 85 %

`GET /v1/sleep/plan` turns tonight's need into time in bed by dividing by sleep
efficiency. The last 7 nights' mean is the person's own; **90 %** when there are none
(a typical adult value). **Never below 85 %**: a week of poor nights would otherwise ask
for 10+ hours in bed, and lying in bed longer is not how efficiency recovers (sleep
restriction works the other way). The plan uses **today's strain so far**, so the
evening's workout raises the need it shows only after it syncs; the night's own score
uses the day's final strain.

## D69 — Remote config: kill switch, allow-list, stable buckets; an admin key of its own

`GET /v1/config` serves the app's feature flags (M7 core). Choices:

- **A flag is on** for a user when `enabled` and (the user is on `allow_user_ids` or
  `bucket < rollout_pct`). `enabled = false` turns it off for everyone, testers
  included: the kill switch the spec's `enabled` column suggests. Shipping dark is
  `enabled, 0 %` plus an allow-list.
- **Bucket**: SHA-256 of `"<key>:<user id>"`, first four bytes, mod 100. Per flag, so
  two rollouts at 10 % do not hit the same users; stable, so raising a rollout only
  adds users. Written down in `API.md` and pinned in `flags_test.go`, so operations can
  predict who has a flag.
- **Seeds** for the app's six keys (`train.enabled` and `sleep.planner` on, the rest
  dark), inserted once and never overwritten by a later migration.
- **The admin key.** The spec says "behind the existing admin key", but the api has no
  inbound admin credential: `SUPABASE_SERVICE_ROLE_KEY` is what the api presents *to*
  Supabase. Accepting it as a bearer would make the most powerful key also an API
  password and tie its rotation to Supabase's. So `/v1/admin/*` takes its own
  `ADMIN_API_KEY` (48 random characters, generated by `infra/vault` for the api only,
  constant-time compare); without it the routes do not exist.
- **Migration 0014**, not the spec's 0013: that number is the sleep upgrades'.

## D70 — Which pushes, when

- **MORNING_SCORE** when the user's local today first gets a recovery after a night
  with sleep (scoring publishes `ryft.scored` from the day pass). Only for today, so a
  backfill or rescore never notifies, and the text is built from the score at send
  time, not the event's copy. One a day.
- **SESSION_SCORED** once scoring has scored a completed session (so the strain in the
  text is final), within 12 h of its end: an offline queue replayed days later is
  scored, not announced. The body says how many records it set. **PR** is sent instead
  only when the user turned session summaries off but wants records: one
  notification per session, not two.
- **SYNC_STALE** after 20 h without a heart-rate or step sample (the two types every
  watch writes all day), for users with data in the last 7 days (someone who stopped
  using RYFT is left alone), once a day between 09:00 and 21:00 local.
- **A silent refresh** (`content-available`) with each morning event, also when the
  morning alert is muted or held back by quiet hours: the app's data is fresh when it
  is opened. At most one a day (Apple throttles background pushes).
- **Quiet hours** hold the morning alert until they end, if that is still the same
  day, and drop the others (a session summary or a stale reminder is old news by then).
  `from = to` means none; `from > to` spans midnight.
- **Idempotent per user, day and category** (`notifications_sent`), as the spec says:
  a second session the same day gets no second summary.

## D71 — notify reads its own subjects: ryft.scored and ryft.session.scored

The spec has notify consume `ryft.session.completed`. Stream `RYFT` is a work queue
(work-queue retention, `ARCHITECTURE.md` → Events): a message is removed once acked, and JetStream refuses a second consumer whose
subjects overlap another's. scoring consumes `ryft.session.completed`, so notify cannot.
Instead **scoring publishes `ryft.session.scored`** after it has scored the session's day.
That is also the better moment: the load in the notification is final. notify has one
durable consumer filtered to `ryft.scored` and `ryft.session.scored` on scoring's
stream. Its NATS user may create only that consumer, pull and ack; scoring may publish
the two subjects and still not its own inputs. A failed publish loses that one
notification (the day is not "first" again); the score is stored either way. Deferred
messages count as deliveries, so notify's consumer allows 15.

## D72 — Delivery: claim first, release on failure, tokens move with the install

- notify **claims** `(user, day, category)` before it sends. A redelivered event or a
  second pod finds the claim and sends nothing. If no device was reached because APNs
  could not be reached, the claim is released and the event retried in 30 s; if APNs
  answered (even with refusals) the claim stays.
- **Tokens APNs reports gone** (410, `BadDeviceToken`, `DeviceTokenNotForTopic`) are
  deleted at once, also from the event's remaining sends.
- **A token belongs to an app install, not a user**: registering it moves it from
  whichever account or device had it, so a shared phone never shows the previous
  account's scores. Account deletion removes the tokens and the send log.
- **Language**: payloads carry localisation keys the app resolves (`loc-key`), so the
  wording ships with the app. The registered `locale` (`en`/`de`) formats the arguments:
  `82%` / `82 %`, `11.2` / `11,2`, the exercise's English or German name.
  `internal/notify.Catalog` pins each key's English and German text and its arguments;
  `API.md` lists them.

## D73 — An APNs client of our own; notify runs without a key

Token-based APNs is one HTTP/2 POST per device with an ES256 JWT (team ID, key ID, the
.p8). `net/http` speaks HTTP/2 over TLS and the module already has `golang-jwt/jwt/v5`
(Sign in with Apple), so `internal/apns` is about 150 lines and testable against an
`httptest` HTTP/2 server. `sideshow/apns2`, which the spec names, would add
`golang-jwt/jwt/v4` and `golang.org/x/net` for features RYFT does not use
(certificates, its own HTTP/2 client), against `CLAUDE.md`'s dependency rule. The
provider token is reused for 40 minutes (Apple: no older than an hour, renewed at most
every 20) and renewed once on `ExpiredProviderToken`.

The Apple Developer Program membership is pending, so there is no APNs key yet. notify
starts without one, consumes and decides as usual, and counts
`ryft_push_notifications_total{result="unconfigured"}` instead of sending; nothing is
claimed, so nothing is lost for later. The three `APNS_*` values are all-or-none
(validated by `infra/vault` and at start-up). The topic (the bundle ID
`dev.timkrebs.ryft`) is not secret and sits in the ConfigMap.

## D74 — The journal: the morning after, and "unknown" is not "no"

- **An entry is about the day it happened** (the morning sheet asks about yesterday),
  and its effect is the **morning after**: recovery and HRV of day D+1, the sleep
  performance of that night. The roadmap's `mean(recovery | yes)` does not say which
  morning; pairing an entry with its own day would measure the night before the
  behavior, and alcohol at night would seem to improve the previous morning.
- **A saved day is the unit.** `PUT /v1/journal/{day}` replaces the day with what the
  sheet showed, the toggles left off as `value_bool: false`. A behavior not sent that
  day, and a day never saved, is unknown. Without that, every day the user skipped the
  sheet would count as "no alcohol", and every behavior enabled later as "no" for all
  the past days. `journal_days` (beyond the roadmap's tables) records the save; it also
  answers the Today card's "answered yet?".
- **Editable 14 days back** (the app's Sleep → Day), never ahead.
- `value_bool` is the yes for every kind; `value_num` (count) and `value_time`
  (time, stored as minutes after midnight) are details the impact does not use yet.

## D75 — Effects: points, a seeded bootstrap, unlocked at 5 + 5

- **Units.** Recovery and sleep performance are already percentages, so their effect
  is a difference in **points** ("−14 recovery"); a relative change of a percentage
  would read as a second percentage. HRV differs a lot between people, so its effect is
  **relative** to the "no" mornings.
- **90 % percentile bootstrap, 1 000 resamples**, as the roadmap says. The generator is
  seeded with user, behavior and metric: a reload must not move the bar the app shows.
  It is xorshift64* with a multiply-shift bound instead of `math/rand`, whose bounded
  draws made up most of the time; the bias for groups of up to 90 is below 1e-7.
- **Unlocked at 5 yes and 5 no days in 90**, as the roadmap says; HRV and sleep
  performance need 5 + 5 of their own. `significant` (the interval excludes 0) gates
  the insight, not the list: the app shows unlocked but uncertain effects with their
  wide bar.
- Not modelled: confounding (alcohol on weekends, when people also sleep in) and
  autocorrelation of consecutive days. The card says "typically", and the interval is
  honest about the noise, not about causes.

## D76 — Impact on request, not a table, an event and a nightly job

The roadmap stores `behavior_impacts`, recomputes them nightly in scoring and after
every journal write through `ryft.journal.changed`. Computing them when they are
asked for is cheaper than keeping them fresh: ~44 ms of CPU for 75 unlocked behaviors
(25 built-ins and 50 custom, all with enough data, the upper end), under 15 ms for
25, plus two indexed queries. The api has no CPU limit and idles at 1 m. So:

- no table, no subject, no change to scoring's consumer filter (updating it once
  needed a retry, `internal/events`), no nightly pass, no staleness after a journal
  write;
- the insight computes only yesterday's behaviors; the M7 weekly report can call the
  same function;
- **no worker service** (asked for if needed): it would add a namespace, a role, a
  NATS user and a network hop for work shorter than the queries before it.
  `ryft_behavior_impact_seconds{caller}` watches it; if its p95 passes ~100 ms, the
  computation moves into a worker (or scoring) with a stored result.

## D77 — The behavior catalog

- **Built-ins** like the exercises (D62): 25 behaviors in `internal/db/seed/
  behaviors.json`, fixed ids (UUIDv5 of `behavior:<slug>`), English and German names,
  loaded by the migrate job; a built-in that leaves the seeds is archived, so old
  entries keep their behavior. Eight are on by default (alcohol, caffeine after 2 pm,
  late meal, screens in bed, stretching, meditation, feeling sick, work stress): a
  sheet that fits one screen.
- **The user's choice** is its own table (`user_behaviors`), so a changed default
  reaches everyone who never touched it.
- **Custom behaviors** take their id from the app (offline-safe, a repeated POST
  updates), at most 50, slug from the name made unique per user. Deleting one archives
  it: its past entries stay, it leaves the catalog and the impact list.
- The roadmap's ~25 included "melatonin", "magnesium" and "creatine"; sexual activity
  and medication beyond them were left out of the built-ins (custom behaviors cover
  them for whoever wants them).


## D78 — Consent: recorded per policy version, enforced where data comes in and is processed

Heart rate, HRV and sleep are health data (GDPR Art. 9); for a consumer app the basis is
the user's explicit consent (Art. 9(2)(a)), and it has to be provable and withdrawable.

- **A row per grant**, `revoked_at` on withdrawal, nothing ever updated otherwise
  (`consents`, migration 0017): the history answers "what did this user agree to, when,
  in which app version". Repeating a grant for the same version keeps the first row.
- **The policy version** lives in config (`PRIVACY_POLICY_VERSION`, served in
  `GET /v1/config`), not in a table: a new text ships with a deploy, and a POST for any
  other version is a `422` (the app showed an outdated text).
- **Enforced at the two places health data is processed**: ingest refuses a sync with
  `403 consent_required` before it reads the body (no current consent, or one to an older
  version), and scoring computes nothing for a user without an unrevoked consent
  (`ErrNoConsent`; any version, since new data cannot arrive under an old one anyway).
  Reads, export and `DELETE /v1/me` stay open: withdrawing must not lock the user out of
  their own data or out of deleting it. Withdrawal deletes nothing; erasure is its own
  right and its own button.
- **Read with the user row** (scalar subqueries in `userColumns`), never cached: a
  withdrawal stops the next sync and the next scoring pass, not 60 s later.
- **Existing accounts get no consent backfilled**: consent cannot be presumed. Until an
  app build with the consent screen ships, the user's own account consents once with
  `POST /v1/me/consent` and its token; until then its syncs answer `403`.

## D79 — The invite gate: server-side, codes with ~40 bits, one message for every failure

TestFlight's public link travels, and Sign in with Apple lets anyone with the app make an
account, so the gate is the server's: with `BETA_GATE=on` every `/v1` route answers
`403 invite_required` for an account without access, except what onboarding needs
(`GET /v1/me`, `GET /v1/config`, `GET /v1/model`, consent, `POST /v1/me/invite`,
`POST /v1/feedback`, `DELETE /v1/me`). Off by default (local, smoke); production turns it
on through Vault (`BETA_GATE` in the api and ingest secrets).

- **Codes**: `RYFT` + 8 characters from 31 (digits 2–9 and letters without I, L, O, so
  nothing is misread), drawn with rejection sampling from `crypto/rand`: ~40 bits, shown
  `RYFT-7K3M-QX9P`, stored upper case without dashes. Case, spaces and dashes do not matter
  when redeeming. `max_uses` (1–1000), optional `expires_at`, a note for whom it was.
- **No oracle**: unknown, expired and used-up codes get the same `422`; 5 attempts per user
  and hour (per pod), against ~10¹² codes.
- **Redeeming locks the user row**, so two concurrent redemptions use one code once; an
  account that already has access gets `204` without using one.
- **Every account that existed at the migration keeps access** (the user, smoke and test
  accounts), so turning the gate on breaks none of them.
- The operator manages codes with `ADMIN_API_KEY` (`/v1/admin/invites`); admin calls log a
  fingerprint of the key (first 4 bytes of its SHA-256), never the key.

## D80 — A model version per stored row, the changelog in the binary

Beta testers will compare numbers across weeks; when a rule changes, "why did my recovery
move" needs an answer.

- **`ModelVersion` in code** (`internal/scoring/version.go`), `year.month.n`: it names a
  state of the rules, it promises no compatibility, so no semver. Bumped by any change that
  moves a stored number (docs/SCORING.md → Model version).
- **Written on every row scoring writes** (`daily_scores`, the workout load), not per user:
  after a partial rescore, each number still says which model made it. Rows from before
  have `null`; nothing is backfilled, because nobody knows which rules made them.
- **The changelog is embedded JSON**, versioned with the code it describes: no table, no
  admin route, it cannot disagree with the deployed binary. A test pins newest-first, the
  newest entry equal to `ModelVersion`, and `affects` naming real trend metrics. Both
  languages are served; `summary` follows `Accept-Language`.
- Insights and behavior impact are computed on request from the stored scores, so they
  carry no version of their own.

## D81 — Max HR: Tanaka from the birth year, manual wins, a card instead of learning

190 for everyone overstates strain for most people over 30 and understates it for some
younger ones. The beta asks for a birth year in onboarding.

- **Tanaka (208 − 0.7 · age)** over 220 − age: it was fitted on far more people and
  is less biased past 40; both are ± ~10 bpm for an individual, which is why the card
  below exists. Age from the year alone: ± 1 year moves it < 1 bpm, and a birth date
  is more personal data than the formula can use.
- **Three sources like the sleep baseline (D67)**: `default`, `estimated`, `manual`.
  A birth year never overrides a hand-set value; `max_hr_manual: false` goes back. The
  estimate is computed on the PATCH, not re-derived each year: stored numbers move only
  when someone acts (and the model version says why, D80). Accounts with a changed
  `max_hr` before migration 0019 count as manual.
- **Observed, not learned**: two different days with a workout peak ≥ `max_hr` + 3 bpm
  produce the `max-hr-observed` card with the lower of the two highest days; the user
  decides. Raising it automatically would let one bad optical sensor rewrite every
  strain; one day can be a glitch, two days 3 bpm over is a pattern. Peaks come from
  the heart-rate samples inside workouts, not the app's per-workout `max_hr`, so every
  source is treated the same.
- The rule is pure (`internal/scoring/maxhr.go`, integer tenths so 183.5 rounds up);
  the store gets the estimate from the api because it cannot import scoring.

## D82 — Sources: a small table kept by ingest, fixtures for four set-ups

Beta testers will bring an Apple Watch, a ring, a Garmin, or only a phone. "Why is my
strain empty" and "which device does RYFT use" need an answer on the screen and in
support.

- **`user_sources`** (user, HealthKit source name, kind): the bundle id and the latest
  record's end, upserted by ingest from each sync (`store.SourcesOf`). `last_seen` only
  moves forward, a bundle id once sent is kept. The alternative, a `DISTINCT` over
  samples on every `GET /v1/me`, scans a month of heart rate per request. Migration
  0020 backfills the last 30 days (without bundle ids, which were never sent). A failed
  upsert is logged and does not fail the sync: the data itself is stored.
- **Kinds, not sample types**: eight kinds a person recognises (heart rate, HRV,
  breathing, SpO₂, energy, steps, sleep, workouts). VO₂max counts as heart rate (Apple
  estimates it from heart rate); resting heart rate too.
- **Bundle ids are not stored per sample**: only the sources table keeps them. Nothing in
  scoring needs them; source names stay the de-duplication key (D40).
- **`User.sources` is loaded by `GET`/`PATCH /v1/me` only**, not with the per-request
  user row.
- **`app_version` / `os_version`** on the device row, nil keeping the stored value, for
  support (the admin view) and to know which builds are still out there.
- **The `no-heart-rate-source` card**: data in the last 7 days but no `hr` kind. Fixed
  copy; nothing is computed from what is missing.
- **Golden fixtures** (`internal/scoring/testdata/sources`): synthetic HealthKit data for
  Watch + iPhone, Oura + iPhone, iPhone only (eight days) and Garmin one day, Watch the
  next, as declarative series (constant values per stretch), so every expectation, the
  strain included, is worked out by hand in the file instead of snapshotted. They run
  twice: through the pure functions `computeDay` uses (always, in CI), and stored the way
  ingest stores a sync, then scored by the engine (opt-in Postgres, like the other engine
  tests). The handler itself is not in the loop: its part is `validate` and the store
  calls, both tested on their own. No model version bump: they test the rules, they
  change none.

## D83 — Feedback in the database, the admin view as a query

- **A table, not an email or a third-party form**: the report stays next to the data it is
  about, is deleted with the account, and needs no new processor in the privacy policy.
  `request_ids` link it to the logs; `diagnostics` is any JSON object up to 32 KiB, so the
  app can add fields without a contract change. The message is never logged.
- **10 a day, counted in the database** (rolling 24 hours, under the user lock): the
  per-pod token buckets would allow replicas × 10, and a limit that sends a frustrated
  tester away should be exact. `429` with `Retry-After` until the oldest of the ten stops
  counting.
- **Open or resolved**: `resolved_at`, set with `POST /v1/admin/feedback/{id}/resolve`, so
  the report's "open feedback" means something without a ticket system.
- **The admin view is one query per call** (`GET /v1/admin/users`), not a table kept up
  to date: a handful of testers, read by one operator. The 14 days are UTC days; the app
  version is the device that synced last. Emails only with `?emails=1`, every call logged
  with the key's fingerprint and whether emails were shown: the view is for finding
  broken data, not for knowing who the testers are.
- **`scripts/beta_report.sh`** formats it with `jq` and `column`, no web UI.

## D84 — Dead letters in a stream of their own, written by the consumer

A message that fails its last delivery, or cannot be parsed, used to be dropped (logged
and counted). A bad payload from a new device type would vanish.

- **The consumer republishes it** to `ryft.dlq.<subject without "ryft.">` and terminates
  it in `RYFT`, with the original subject, consumer, delivery count and error (≤ 512 bytes)
  in headers. Listening to JetStream's max-deliveries advisories instead would need a
  further subscription, the system account's subjects, and a lookup of the message by
  sequence after the fact. If even the dead-letter publish fails, the message is NAKed
  and stays in `RYFT` (until its 7 days), and an alert says so.
- **`RYFT_DLQ`**: limits retention, 30 days, 64 MiB, oldest first out. Since stream
  subjects may not overlap, `RYFT` lists its four subjects instead of `ryft.>`; a new event
  subject is added to that list (`events.streamSubjects`). scoring updates `RYFT` first,
  then creates the DLQ. A rollback to a release before this one needs `scoring dlq drop`
  first, because that release sets `ryft.>` again.
- **Re-driving is handling again, not republishing**: `scoring dlq redrive` runs scoring's
  handler on its own letters with its own role, and deletes them when that works. No
  service gains the right to publish another's input subject. notify's letters are only
  listed and deleted: a morning push hours late is wrong, and the scores are stored.
- Permanent failures (the user was deleted) are still terminated without a letter:
  nothing to look at.
- **Backlog metrics come from the consumers** (`ryft_nats_consumer_pending`, polled every
  30 s with the consumer-info right each already has), not from a NATS exporter, which
  would need the monitoring port opened to the collector and another pod.

## D85 — Alerts as tested code; the operational checks

- **Prometheus rule format** under `deploy/grafana/alerts`, loaded into Grafana Cloud's
  ruler with mimirtool, rather than Grafana-managed rules exported as JSON: the format
  promtool can unit-test, and the rules are readable in review. `make alerts-check` runs
  promtool and mimirtool from their images, so neither needs installing; the tests make
  each new alert fire on synthetic series and stay quiet under its threshold. Routing
  (email, the Grafana mobile app) is the operator's, in Grafana Cloud.
- **The database alert has its own signal**: every service pings the database every 30 s
  (`ryft_db_up`, `ryft_db_ping_failures_total`). 5xx ratios need traffic; at beta volume
  an outage at night would go unseen until the first morning sync failed.
- **5xx as a ratio** (> 2 %) instead of a rate, and 410 Unregistered is not an APNs
  failure (the app was deleted; the token is dropped). The APNs alert needs ≥ 5 requests in
  its 30 minutes, so one failed push out of two is no page.
- **Sync staleness per tester is a panel, not an alert**, and the metric is aggregate:
  `ryft_users_by_last_sync{age}` counts accounts per bucket, so no user id leaves the
  cluster for Grafana Cloud; who is behind is `scripts/beta_report.sh`.
- **`make smoke-prod` is read-mostly**: one step from a dedicated user, no account
  creation or deletion (that is `smoke-supabase`'s, against throwaway accounts), so it
  can run after every deploy. `SMOKE_TOKEN` lets it run against the compose stack.
- **Push environments** are tested end to end with two fake APNs hosts behind the real
  client: a sandbox token reaches only the sandbox host, production tokens (TestFlight
  builds) only the production one, and 410 drops the token.
- Invite notes are no longer logged: a note may name the person the code is for.

## D86 — Legal drafts from what the system does; a demo account rebuilt per submission

- **The drafts describe the system, not a template**: every data type the app uploads,
  every table that holds personal data, every processor with the region it actually
  runs in (Supabase and AWS in Frankfurt, Grafana Cloud in London, Apple for sign-in and
  push), the retention that is configured (logs 14 days, backups 7 on Supabase Pro, dead
  letters 30). Two facts are easy to miss and are named: push texts carry scores through
  APNs, and the services' logs currently reach Grafana Cloud. What only the operator can
  decide or know is a visible `TODO(user)`, never a guess: controller, contact, DPAs,
  legal bases' review, the authority, minimum age (the API accepts 13, Art. 8 GDPR says
  16 in Germany), liability, governing law. No certification is claimed. Every page is
  marked `DRAFT` and `noindex` until the operator publishes it.
- **English at `/privacy`, German at `/de/privacy`**: `PRIVACY_POLICY_URL` stays the
  stable English URL the app opens; the Impressum is German (§ 5 DDG), with an English
  pointer page.
- **The app's universal-link paths** are the ones its `AppRoute` parses (the app's own
  list, which adds `/train/plan/*` and `/train/history` to the spec's); in a browser they
  get an "Open in RYFT" page instead of a 404.
- **The demo account is recreated, not topped up**: `DELETE /v1/me` and a new account each
  time, so the data always ends today, and the deletion path the reviewer may try is the
  one the script uses. The password is generated in `infra/vault` into an operator-only
  KV mount (no workload policy), so it never needs typing into a file. The account gets an
  invite code whenever the admin key is given, so it keeps working once the gate is on.
  The data is `synth.py --demo` (named sources with bundle ids, workouts three days a
  week); its default output is unchanged, so the smoke's expectations stay.

## D87 — Gate modes: off, warn, on (amended by D238)

The app cannot pass the gates yet (no invite or consent screen), and the operator's own
account was locked out of syncing by the consent check (STATUS → Incidents, 2026-10-20).
Both checks get three modes, `BETA_GATE` and `CONSENT_ENFORCE`:

- **`warn` serves the request** as if the account had access or consent, adds
  `X-RYFT-Gate` with the code(s) it would have refused with, counts it
  (`ryft_gate_refusals_total{mode="warn"}`) and flags the access line (`gate`). An app
  that knows the gates can prompt; one that does not keeps working.
  `GET /v1/me/sync` → `gate` carries it too.
- **Scoring follows `CONSENT_ENFORCE`**: a sync that `warn` lets through is scored as
  well, otherwise `warn` would accept data and show nothing. This processes health data
  without a recorded consent, which is only acceptable while nobody but the operator is
  in: the runbook makes "both `on`" the step before the first external invite, and
  `make smoke-prod` proves it (it takes the smoke user's consent and access away for one
  request each).
- **Defaults stay what production runs:** `BETA_GATE` off (unset today), `CONSENT_ENFORCE`
  on. A new default must not lock anyone out or open a gate on deploy.
- `ryft_beta_denied_total` becomes `ryft_gate_refusals_total{code,mode,service}`;
  refusals in `on` carry `mode="on"`.
- The access line now carries the refusal's `code` (or a 401's reason), and a client that
  hangs up is logged as `499` at info instead of a `500` error (two such "errors" were
  noise in the incident).

## D88 — Every admin call is audited, in the database

`admin_audit` (migration 0022) gets a row for every authorized `/v1/admin` call after it
is answered: the route pattern, the status, the request id, the admin key's fingerprint
(never the key), the user acted on and a few details (counts, the emails flag, a merge's
plan). A middleware writes it, so no handler can forget; handlers only add the target and
details. Calls without the key are not audited (there is no key to name; the metric counts
them). The table is append-only for the api (`SELECT`, `INSERT`) and has no foreign key on
the user, so it outlives deleted and merged accounts; it holds the pseudonymous id only.
Admin routes take a user's full id or its first 8 hex digits (`409` when those are not
unique), the form the logs and `beta_report.sh` show. An operator can grant beta access
without a code (`POST /v1/admin/users/{id}/access`), for an account that exists before
the app can redeem codes.

## D89 — The admin user view: one read answers "why can't this person sync"

`GET /v1/admin/users/{id}` puts together what the incident of 2026-10-20 needed from
four places: how the account signs in, what the gates know of it, what its devices
sent, and whether a second account shares its phone.

- **Identities come from Supabase** (`/auth/v1/admin/users/{id}`), asked on each read
  with the api's existing admin key, not copied into our tables: the source of truth for
  "Apple or email, and which address", and nothing to keep in sync. Without the key
  (apikey mode) the view says so.
- **Emails are masked** to `t***@g***.com` unless `?emails=1`, like the list (D83); the
  view is for finding broken data. Apple relay addresses are flagged, since they are the
  usual reason one person has two accounts.
- **Duplicates by device id**: an install's `device_id` is per install, so two accounts
  on one id within 30 days are one phone signed in two ways (or shared). Counted in the
  list (`dup`), named in the detail. "Data volume" is days scored and the newest record,
  not a row count of a year of heart rate.
- **What a sync carried** is kept on the device row (`last_sync_summary`), and a push
  token's last delivery on the token (`last_success_at`, the only column notify may
  update): two small columns instead of a sync log.

## D90 — Merging accounts: one transaction in the api, then the deletion path

- **In the api, as an admin route**, not a script with database credentials: the
  operator already holds the admin key; the merge is audited like every admin call, and
  the deletion of the merged account goes through the same code as `DELETE /v1/me`
  (Supabase auth user, Apple grant, tombstone). The api's role gains exactly the owner
  column of the raw tables (`UPDATE (user_id)` on samples, sleep, workouts, devices) and
  writes on `user_sources`; it can already read and delete those rows, so moving them adds
  integrity risk, not confidentiality risk.
- **Kept account wins on every conflict**, counted per table: a merge never overwrites
  what the person sees in the account they keep. Rows tied to a parent by `(user_id, id)`
  (sessions with their exercises and sets, journal days with their entries) are copied
  for exactly the parents that move, and the originals go with the deleted account.
  Custom exercises and behaviors of the same slug collapse into the kept one, with the
  moved sessions and entries pointing to it. Scores are not moved but rescored, and
  personal records recomputed.
- **The dry run runs the same transaction and rolls it back**, so its counts are the real
  ones. The direction check (more scored days into fewer needs `force=1`) and the second
  call's `404` keep a typo from merging the wrong way twice.

## D91 — Sync state on the server, so the app can stop guessing

- **`score_queue`** (migration 0025): ingest records the days a sync queued, scoring marks
  each done when a computation that *started after* the queueing finishes (a sync during a
  computation stays pending), and prunes after a day. `GET /v1/me/sync` → `pending_days`
  and today's state come from it; the same rows give the sync-to-score latency without a
  metrics backend in the request path. A small table, not NATS introspection: the queue
  says what is outstanding per message, not per user and day.
- **Today's state, in order:** `pending` (a queued day, or fresh data without a score),
  `stale` (nothing new for 20 h: the watch is off, or the app is not syncing),
  `waiting_for_sleep` (scored, no night yet), `scored`. Past days are `pending` or
  `scored`. `expected_within_sec` is the recent p95 over every account (6 hours, 30 s
  until there are 5 entries), so the app polls at the pace scoring actually keeps.
- **`gate` is reported in `warn` mode too**: that is how an app that knows the gates
  learns to prompt before they are switched on.
- **`account_hint` only for an account without data**, from the device id the app sends
  in `X-RYFT-Device-ID`, and only "another account, its provider, its last sync": no id,
  no email, nothing that tells a stranger on a shared phone more than that someone else
  uses RYFT here. An account that has data is not second-guessed.
- **The sync answer counts what it ignored:** an identical re-send is a `duplicate` (and
  is no longer rewritten: `ON CONFLICT … WHERE … IS DISTINCT FROM`), a record more than a
  day in the future or older than 400 days is `outside_window`, and an unknown sample type
  or sleep stage is `unknown_type` instead of a `422` for the whole page. A new HealthKit
  type in the app must not stop every sync of that user.
- **`resync_requested_at`** is a timestamp, not a flag the server clears: the app compares
  it with its own last full re-sync, so nobody has to tell the server it happened.

## D92 — The sync-to-score time is measured, and the app is told when scores are there

- **`ryft_sync_to_score_seconds`** is observed when scoring marks a queued day done
  (D91): from ingest accepting the sync to the score written, per day. That is the wait
  a tester sees, unlike the scoring duration alone (which leaves out the queue). Alert at
  a p95 over 2 minutes for 15 minutes; the dashboard shows p50 and p95.
- **A silent refresh after every sync's scored days**, not only the morning score: on a
  new subject `ryft.refresh` (scoring → notify, its own consumer filter and permissions),
  the newest day of the sync, collapsed per day. One per account every 5 minutes,
  shared with the morning refresh, in notify's memory (one replica): iOS rations
  background pushes, and a burst of syncs during a backfill needs one, not twenty. Not
  claimed per day and not retried: a refresh minutes late is no use, and the app polls
  `GET /v1/me/sync` meanwhile.
- **A handler panic no longer takes a consumer down.** The first refresh event crashed
  notify in the local smoke (a field lookup assumed only two event kinds); event handlers
  now run guarded, so a panic is an error, retried, and dead-lettered at the last
  delivery (`ryft_event_handler_panics_total`). The NATS permission test had also
  narrowed the live notify consumer to its old subjects; the test and the code now share
  the filter list.

## D93 — migrate writes a role's password only when it changed

- **Why:** the deploy of `4dd5aa1` took the database away from every service for 17
  minutes (STATUS → Incidents). migrate set the four role passwords on every run, each
  time with a new SCRAM salt; Supabase's pooler caches the verifiers, fails each
  connection checked against a stale one once, and blocks a project and client address
  for 120 s after 10 failures in 150 s. All pods share the cluster's NAT addresses, and
  a deploy restarts them right after migrate.
- **How:** before `ALTER ROLE`, migrate logs in as the role, at the owner's host with the
  pooler's user name for it (`ryft_api.<ref>`). That works: nothing is written. The role
  has no LOGIN, or the server refuses the password (`28xxx`): it is set. The pooler
  refuses with "recently changed": one more try after a second. Anything else (network,
  the circuit breaker) fails migrate rather than rewriting credentials blindly.
- **Not chosen:** a salt derived from the password (the same verifier on every run, but
  the salt is handed to anyone who starts a login, and it would be a fast hash of the
  password); a table of password fingerprints (a fast hash at rest, and its first run
  would still rewrite every verifier). The login costs one connection per role per
  deploy; a really rotated password costs one failed login per role, four at most.
- **Still true:** rotating a password (`terraform apply -replace='random_password.db[…]'`)
  fails the running pods' new connections until they restart with it; rotate one role at
  a time.

## D94 — Argo CD: a Terraform add-on that deploys the workloads, private, non-HA

- **Amended by D188:** the Vault server is a Terraform add-on too, not an Argo CD application (#145). **Amended by D202:** the Grafana Cloud collector becomes a Terraform add-on (decided, not built).
- **Why:** deploys were a human pinning `newTag` and running `make k8s-apply-eks`; two
  incidents in two days came from that path (a mistyped SHA, repeated applies during the
  database outage). With Argo CD, git is the only way to `ryft-prod-euc1`, a merged pin
  deploys itself, and drift is corrected.
- **Installed like every add-on:** the `argo-cd` chart 10.10.5 (Argo CD v3.5.6; the chart
  ships v3.5.5) as a Helm release in `infra/aws/kubernetes`. **Argo CD manages workloads
  only**; the add-ons, Argo CD included, stay in Terraform, so no object has two owners
  (also in `CLAUDE.md`).
- **Non-HA:** one replica per component and Redis without a volume (a cache). The HA
  option (redis-ha, two server and repo-server replicas, a sharded controller) is not
  worth it for ten applications on three nodes. Requests are set explicitly (the chart
  sets none) and small: the nodes are CPU-bound (1930m allocatable each; one already has
  1700m requested).
- **No Ingress:** the UI and API through `kubectl -n argocd port-forward svc/argocd-server
  8080:443`. An Ingress on `argocd.ryftapp.de` behind a Traefik IP allow-list with SSO
  (Dex, GitHub) is the later option, once someone besides the operator needs the UI.
- **The admin account stays, with a password Terraform generates** (`random_password`,
  its bcrypt hash in the chart's `argocd-secret`, read with `terraform output -raw
  argocd_admin_password`). The spec offered the initial password moved into Vault; with
  the hash set, Argo CD never writes an `argocd-initial-admin-secret` at all, there is
  nothing to move or delete, and the password lives where every other generated
  credential does (HCP Terraform state). No local operator account: without SSO it would
  be a second password for the same person.
- **The repository is public** (the user keeps it so), so Argo CD reads it over HTTPS
  without a deploy key and nothing goes into Vault for it. Making it private later means
  a read-only deploy key from `infra/vault` and a repository Secret.
- **Pod Security `restricted`** on namespace `argocd` (every chart container complies),
  the chart's NetworkPolicies, and one more that admits the metrics ports from the VPC
  (the collectors scrape from node addresses), like `metrics-from-nodes.yaml`.
- **Health:** `argocd-cm` restores the health of Application objects (removed in Argo CD
  1.8) and adds one for `VaultStaticSecret` (healthy once the operator reports
  `SecretSynced`), so the app-of-apps waits wave by wave (D95). Dex and Argo CD
  notifications are off: alerts come from Grafana Cloud (`argocd_app_info`,
  `argocd_app_sync_total`).
- **Tried on a kind cluster** with the chart and the Terraform values: restricted pods,
  no initial secret, the waves, a failed PreSync blocking a sync, a dry-run sync of the
  whole platform through the project's rules.

## D95 — The app of apps: waves, migrate before, the smoke after, rollback by revert

- **Amended by D200, D201 (decided, not built):** two more applications in wave 4 for the Vault operator objects of the import
  service and of monitoring.

- **Layout:** `deploy/argocd/root.yaml` (applied once by hand) syncs
  `deploy/argocd/apps`, one Application per unit. Wave 0: `vault-<svc>`, the generated
  Vault Secrets Operator objects of each namespace (Terraform writes them, Argo CD applies
  them; healthy when `ryft-secrets` exists). Wave 1: the broker (`broker-nats`, the NATS
  StatefulSet now in its own overlay `eks-nats`). Wave 2: `ryft-platform`
  (`overlays/eks`: services, Ingresses, NetworkPolicies, the web site, image pins).
- **Projects:** `ryft-root` may only create Applications in `argocd`; `ryft` only deploys
  this repository into `ryft-*` namespaces, with `Namespace` the one cluster-scoped kind
  (ryft-web's). The built-in `default` project is emptied, so a typo cannot deploy
  through it. Projects are applied by hand, never synced, so a commit to an application
  cannot widen them. Namespaces stay `infra/vault`'s (`CreateNamespace=false`).
- **Sync:** `automated` with prune and self-heal, server-side apply, `PruneLast`, and
  **server-side diff** on every application: in the kind test the NATS StatefulSet stayed
  OutOfSync forever under client-side diff (the API server adds `status` and `volumeMode`
  to `volumeClaimTemplates`). `ignoreDifferences`: the HPAs' `spec.replicas` and the
  operator's `restartedAt` annotation. No finalizers: deleting an Application leaves its
  objects running.
- **migrate is a PreSync hook** of ryft-platform: every sync migrates first, and a failed
  migration fails the sync before anything rolls (tried in kind: no object was created).
  It runs on *every* sync, also self-heal ones; that is harmless only because migrate no
  longer rewrites unchanged role passwords (D93). Its ConfigMap reference is optional: the
  hook runs before the sync creates the ConfigMap, and in kind a required one left the Job
  waiting until its deadline.
- **The smoke is a PostSync hook** (`/app smoke` in the migrate image, namespace
  `ryft-smoke` from infra/vault with only the smoke user's sign-in): every service's
  `/readyz`, a sign-in, one tiny sync, the day rescored with the served model within 90 s.
  A failure fails the sync, and `ArgoSyncFailed` fires. scoring got a Service and notify an
  `http` port for it; the four services admit `ryft-smoke` on 8080. It reuses the migrate
  image instead of a tools image: one image less to build, pin and promote.
- **Rollback is `git revert` of the pin commit**, which Argo CD deploys like any other.
  *(Since D107 the revert needs a `# hold: <group>` line, or the next push re-pins the
  reverted code.)*
  Argo CD does not roll back by itself, and Argo Rollouts (canaries, automated analysis) is
  not worth it yet: two replicas of api, one of scoring, a few testers; a revert takes
  minutes and the smoke tells whether it helped.
- **Adoption:** ryft-platform starts without `automated`; the first manual sync must show
  no diff against what runs (fixes go into git, not the cluster); the next commit turns
  automation on.
- **A wave that never gets healthy holds every later change**: the root's sync waits on
  it, so a fix to any application is not delivered until that operation is terminated
  (`argocd app terminate-op ryft-root`, OPERATIONS → Deploy). Seen in kind with a NATS that
  could not start.

## D96 — Images reach the cluster by a PR CI opens; Image Updater second

- **CI promotion:** after `images` on a push to main, `promote` (`scripts/promote.sh`)
  pins the five images in `overlays/eks` to that commit on `deploy/<sha>`, opens "deploy:
  images <sha>" with the commits since the running pin, and turns on auto-merge
  (squash). The PR's required checks (`manifests` now also asks ghcr.io for every pinned
  image) gate it; the merge is the deploy, Argo CD syncs it (D95). Git history is the
  deploy log; closing the PR blocks a deploy; reverting the merge rolls back.
- **No deploy without a backend change** *(per image group since D107: services for
  `backend/`, web for `web/`)*: promote skips when nothing under `backend/`
  changed since the running pin, so docs commits do not restart pods, and the merged pin
  commit (whose own images CI builds) does not promote itself. An older open deploy PR is
  closed as superseded: two would edit the same lines and the second would conflict.
- **A GitHub App** (the user's choice) makes the token: PRs opened with `GITHUB_TOKEN` do
  not trigger the workflows auto-merge waits for, and a fine-grained token is tied to a
  person and expires. Client ID as repository variable `RYFT_DEPLOY_APP_CLIENT_ID`, key as
  secret `RYFT_DEPLOY_APP_KEY`; permissions contents and pull requests (write), on this
  repository only. Branch protection on main requires the checks for PRs; the user, as
  admin, may still push directly (enforce_admins off), and such a push deploys through
  its own promote PR.
- **Not Argo CD Image Updater** (v1.3, CRD-based, still writes kustomizations back): our
  tags are short SHAs, so it would need `newest-build`, which orders by the image's build
  date from registry metadata (one manifest pull per tag, and wrong with reproducible
  builds); a bad build would be committed by a controller with no PR to stop, and the
  commit list a reviewer sees would be gone.
- **No `:latest`** from CI or `make push`: nothing should deploy it, and a tag that moves
  hides which code runs. `make images` still tags a local `:latest` for the self-hosted
  overlay, which you build yourself.
- **`make k8s-apply-eks` is break-glass** (Argo CD down): it warns that self-heal reverts
  what git does not hold, applies `eks-nats` and the platform without the PostSync smoke,
  and still checks the registry first.

## D97 — RabbitMQ replaces NATS JetStream (supersedes the messaging review)

- *(Superseded by D218: Pub/Sub replaces RabbitMQ, with a topic per key, push with OIDC and a DLQ per consumer.
  `amqp091-go`, `amqpbus` and `cmd/rabbitmq-topology` are deleted. `deploy/rabbitmq` goes with D3.)*
- **What it reverses:** `docs/MESSAGING_DESIGN.md` (2026-10-19) recommended keeping NATS
  and asked to record that as D48. It never was (D48 is Apple's token revocation); this
  entry supersedes the review itself.
- **Why, in the user's words:** familiarity with RabbitMQ and AMQP; the management UI to
  look at queues, messages and dead letters by hand; and dead-letter exchanges, delivery
  limits and TTL queues that the broker does, instead of code (JetStream needed our own
  dead-letter stream, D84).
- **The costs, as they are:**
  - **Memory:** three Erlang nodes at 1 GiB requested each (1.5 GiB limit), against one
    NATS pod using about 64 MB, plus two operators (128 MiB each requested): about
    3.3 GiB more requested, a sixth of the cluster's memory. CPU: 600m for the nodes
    (not the 1.5 CPU the spec's 500m each would be; below), 40m for the operators.
  - **Storage:** 3 × 10 GiB gp3 instead of 2 GiB, about $2.40 a month.
  - **No publish dedup:** JetStream dropped a repeat within two minutes (`Nats-Msg-Id`);
    RabbitMQ delivers it. Every handler must be idempotent, and the tests must show it
    (D100).
  - **Least privilege rebuilt** from vhost and topic permissions (D99), with a new test.
  - **A cutover** in four releases with both brokers side by side (D102).
- **Kept:** events are triggers, not records; Postgres is the truth; `POST
  /v1/recompute` replays; at-least-once delivery with idempotent handlers.
- **The pieces:** the official RabbitMQ Cluster Operator 2.23.1 and Messaging Topology
  Operator 1.20.4, their release manifests vendored byte for byte
  (`deploy/rabbitmq/operators/SHA256SUMS`, checked by `make k8s-validate`), changed only
  by kustomize patches. Not Bitnami: its images and charts stopped on 2025-08-28
  (`bitnamilegacy` is frozen, there is no `bitnamisecure/rabbitmq`, the chart stops at
  16.0.14). RabbitMQ 4.3.6, pinned by digest, the operator's tested series (its default
  is 4.3.4); 4.4.0 came out the day before and waits for a patch release.
- **The cluster:** named `rabbitmq` (the spec said `ryft`, but its own `AMQP_URL` names
  `rabbitmq.ryft-rabbitmq.svc`); three replicas with required anti-affinity, one per
  node; its own PDB (`maxUnavailable: 1`, the operator makes none); a termination grace
  of 10 minutes instead of the operator's week, which could hold a node drain that long;
  requests 200m / 1 GiB instead of the spec's 500m: the nodes are CPU-bound (1930m
  allocatable each, one had 1700m requested), and RabbitMQ idles far below that at
  under one message a second. The operators' own 200m and 300m are patched to 20m.
- **Two deviations in the client's interface:** `ConsumeIngested`/`ConsumeNotify` stay
  typed instead of one `Consume(queue, handler)`, as the call sites use them; and a
  `Permanent` error is dropped and counted (`dropped`), not dead-lettered: an event for a
  deleted account cannot succeed and need not, and in the DLQ it would page
  (`DeadLetters`) for nothing, as on NATS (D84).

## D98 — TLS inside the cluster from an internal CA in cert-manager

- **Amended by D190:** Vault has a CA of its own, `ryft-vault`, beside `ryft-internal` (#145, #151).
  *(Superseded: the AMQP mutual TLS and the per-user passwords by D218, where Google API TLS, per-SA tokens and push
  with OIDC replace them. The cluster and its CA go with D216.)*
- **The CA:** ClusterIssuer `ryft-internal` in `infra/aws/kubernetes`'s `cluster-issuers`
  chart (cert-manager is Terraform's): a self-signed bootstrap issuer signs one ten-year
  ECDSA root in the `cert-manager` namespace; the CA issuer signs from it. Nothing
  outside the cluster trusts it.
- **One Certificate per namespace that speaks AMQPS:** the broker's server certificate
  (the Service's and each node's names); in each client namespace the service's own
  (Secret `amqp-client`); in `rabbitmq-system` one for the Topology Operator, which talks
  to the management API over HTTPS and trusts the system pool, so its `ca.crt` is
  mounted into `/etc/ssl/certs`.
- **Mutual TLS, found in the kind test:** once a CA is configured the Cluster Operator
  turns on peer verification (`ssl_options.verify = verify_peer`), and a client without a
  certificate is refused in the handshake. So every service presents its namespace's
  certificate as well as its password: two factors, neither enough alone (tried: no
  certificate → refused in the handshake, a wrong password → 403). The client reads the
  key pair at every handshake, so cert-manager's renewal is used on the next connection
  without a restart. The management API verifies but does not require client
  certificates (the Topology Operator connects without one). The certificates could
  later replace the passwords (the EXTERNAL mechanism).
- **Not Vault, not trust-manager:** Vault would need a PKI engine or a CA made by
  Terraform, its private key in Vault and state, and a second synced Secret per
  namespace; trust-manager is one more add-on and, for Secret targets, reads every
  Secret in the cluster. A Certificate per namespace gives the same `ca.crt` with nothing
  new, renewed by cert-manager.
- **Listeners:** AMQP only on 5671 (TLS), the management UI only on 15671 (port-forward);
  plain AMQP is off (`disableNonTLSListeners`). Metrics stay plain on 15692 (counters and
  queue names, no message contents), set back in `additionalConfig`, because the
  collectors scrape by annotation over HTTP and the operator's TLS mode drops 15692.
  Erlang distribution between the nodes is plain TCP inside the namespace's
  NetworkPolicy; inter-node TLS needs the cert-manager CSI driver, not worth it here.
- **Renewal, not yet seen:** the server certificate lives a year and is renewed 30 days
  early. Whether RabbitMQ serves the new one without a restart (Erlang caches PEM
  files) is untested; `CertificateExpiring` fires 14 days before expiry, and a rolling
  restart of the cluster is the fallback (OPERATIONS → RabbitMQ).

## D99 — The broker's topology, retries and rights, defined once in Go

- **Amended by D150:** a replayed dead letter is marked `x-ryft-replayed` and handled as a redelivery; the
  key of a delivery from `ryft.events` is its routing key; `dlq.sh` replays only bound keys. **Amended by D218:**
  on Pub/Sub the rights are IAM per topic (one topic per key, `roles/pubsub.publisher` on its own topics only). The
  topology is in `internal/events/pubsub/topology.go`, and `cmd/pubsub-topology` writes `infra/gcp`'s tfvars and the
  emulator's `init.sh`. The retries are Pub/Sub's retry policy (10–600 s) and 20 attempts.
- **One source:** `internal/events/amqpbus/topology.go`. `go run ./cmd/rabbitmq-topology`
  writes the Topology Operator's objects (`deploy/rabbitmq/topology/topology.yaml`, 63
  objects in sync waves after the cluster) and the definitions compose and the tests
  load (`deploy/rabbitmq/dev/definitions.json`, dev passwords); `make k8s-validate`
  fails when either differs. The client takes its names and tiers from the same code,
  and the tests import the same topology at a hundredth of its TTLs.
- **Exchanges:** `ryft.events` (topic) for the five events, routing keys = today's
  subjects without `ryft.`; `ryft.retry` (topic) into the delay queues; `ryft.requeue`
  (direct), written only by the broker, back from them; `ryft.dlx` (topic) to the dead
  letters. **Queues:** `scoring`, `notify`, their delay queues and `dlq.scoring`,
  `dlq.notify`, all quorum (three replicas), without arguments: delivery limits, TTLs,
  dead-lettering and length limits are **policies**, since the Topology Operator cannot
  change a queue's arguments once it exists. Every queue matches exactly one policy
  (checked).
- **Retries without the delayed-message plugin:** a failed message is acknowledged and
  a copy with `x-ryft-attempt` goes to `<queue>.retry.5s`, `.30s`, then `.5m`; each holds
  it for its TTL and dead-letters it through `ryft.requeue` back to its own queue (not
  through `ryft.events`, so a retry never reaches another consumer). After six attempts
  (about 16 minutes; NATS gave up after ten in 5) it is dead-lettered with the same
  `Ryft-*` headers as on NATS. notify's deferrals (quiet hours) use
  `notify.wait.{1m,15m,1h}`, the longest tier that fits, again until it stops deferring;
  they are not attempts. Not the delayed-message plugin: it is a community plugin, not
  in the official image, and keeps delayed messages outside the replicated queues. Not
  (yet) RabbitMQ 4.3's new delayed retry for quorum queues, which delays rejected
  messages by broker settings: a few months old, and our attempt count and tiers would
  become broker configuration we cannot see per message. The TTL queues are plain,
  visible in the management UI, and tested.
- **The broker's own limit stays as the safety net:** `delivery-limit` 10 on the work
  queues counts what the client does not settle (a consumer that dies holding the
  message, a reject when even the retry publish fails); then the broker dead-letters it
  itself (at-least-once, `overflow: reject-publish`).
- **Publishing:** confirms on, `mandatory` (an event without a bound queue is an error
  and `ryft_events_published_total{result="unroutable"}`, not a silent drop), persistent,
  `message_id` = the old dedup id, `type` = the event key (decoding goes by type, since
  a retry or requeue arrives with another routing key).
- **Least privilege, D43's granularity restored:** no service may configure anything.
  Writes are limited by exchange and, with **topic permissions**, by routing key: ingest
  may publish only `ingested`; api `ingested` and `session.completed`; scoring `scored`,
  `session.scored`, `refresh`, plus its own retry keys (`scoring.*`) and dead-letter key;
  notify only its retry and dead-letter keys. Each reads only its own queue; nobody may
  write `ryft.requeue`. `permissions_test.go` proves the matrix against a broker (and
  fails when one rule is loosened). Users come from the operator's `User` objects, their
  passwords from Vault.
- **The DLQ** keeps letters 14 days (a policy); `scripts/dlq.sh` lists, shows, replays and
  purges them through the management API (OPERATIONS → RabbitMQ).

## D100 — Idempotent handlers instead of publish dedup

- *(Kept by D218: it still holds on Pub/Sub. Push delivers at least once, also after an ack, and has no exactly-once.)*
- JetStream dropped a repeat of the same message id within two minutes; RabbitMQ
  delivers every copy (a publisher retry after a lost confirm, a redelivery after a
  consumer died). The handlers are idempotent, and now tests say so:
  - **scoring:** the same event handled three times leaves every day's row as it was
    (apart from `computed_at`) and announces the morning once
    (`TestTheSameEventTwiceChangesNothing`); `scored` is only published for today's first
    recovery, so duplicates do not cascade into notify;
  - **notify:** a repeated `scored` or `session.scored` sends one push (the claim per
    user, day and category), a repeated `refresh` is throttled (five minutes).
- So no `processed_events` table: it would cost a write per event to protect handlers
  that need no protection. `message_id` stays stable for the same trigger, so one can be
  added if a handler ever stops being idempotent.

## D101 — A transactional outbox in front of the broker

- **Amended by D219:** the relay is inline (`Flush` after the commit, 2 s) plus the tick's `Sweep`; there is no poll.
  The drains are serialised per publisher with a transaction-level advisory lock, so one user's rows keep their
  order. Rows have a not-before time (`available_at`, 0034), and only due rows are drained and counted. notify is a
  publisher too (its deferrals). The broker is Pub/Sub (D218).
- **The gap it closes, there with NATS too:** a sync was stored, then its event
  published; a failed publish (the broker down, a pod killed in between) left days
  stored but never announced, until scoring's 15-minute pass (only yesterday and today)
  or a recompute. Now every event is a row in `outbox` (migration 0026), and each
  publishing service runs a relay that sends its rows with the broker's confirm and
  marks them published.
- **Same transaction where it matters:** ingest writes the sync's queued days and their
  event together (`QueueDaysWith`); the api writes a session's completion and its
  `session.completed` together (`CompleteSessionWith`). The other events (recompute,
  merge, session edits, scoring's `scored`/`session.scored`/`refresh`) are a row of their
  own right after the write: no atomicity with it, but durable across a broker outage,
  which is what loses them today. Moving scoring's writes into one transaction with its
  events would reach deep into the engine for little: a lost morning push is the worst
  case, and the outbox already removes the common cause.
- **The relay:** per publisher, oldest first, 50 rows a pass in one transaction holding
  their locks (`FOR UPDATE SKIP LOCKED`, so replicas never send a row twice), stopping
  at the first failure to keep the order, backing off 1 s → 30 s; a commit kicks it, so
  no poll stands between a sync and scoring (the poll, every 2 s, is for a crashed
  replica's rows and retries). A crash between a send and its mark sends it again;
  the handlers are idempotent (D100). A row that failed 50 times is set aside (an
  event no queue takes) and alerted (`OutboxStuck`) instead of holding up the rest.
  Published rows stay a week, then the relay deletes them; an account's rows go with
  the account (`DELETE /v1/me`, merge).
- **Rows, not a log table elsewhere:** the outbox is the services' own database, written
  with their own least-privilege roles (each may insert and mark, `UPDATE` only of
  `published_at`, `attempts`, `last_error`), so it needs no new credential. It works for
  either broker, which is why it ships before the cutover (D102): the same relay drains
  into NATS today and RabbitMQ tomorrow.
- **Metrics:** `ryft_outbox_pending`, `ryft_outbox_oldest_seconds`, `ryft_outbox_stuck`,
  `ryft_outbox_relayed_total`; alerts `OutboxBacklog` (an event waiting over 5 minutes)
  and `OutboxStuck`.
- **ingest's readiness leaves the broker out** (it failed while NATS was away): with the
  outbox, a sync needs only the database, so Traefik keeps sending syncs during a broker
  outage, as it does to the api, whose readiness never included the broker. scoring and
  notify still report unready without it (they have nothing to do). At start-up every
  service still waits for its brokers (up to five minutes, then exits).

## D102 — The cutover: four releases, configuration only

- *(Superseded by D218: the services speak Pub/Sub only, and `EVENTS_*` and `AMQP_*` are gone. Nothing is cut over in
  place: the platform is rebuilt on GCP (D216).)*
- **Both brokers in one build:** the services carry both clients until the last
  release; which one they publish on (`EVENTS_BACKEND`) and which they consume
  (`EVENTS_CONSUME`, a list) is configuration (`internal/eventbus.PlanFor`). Each
  release is a commit on branch `rabbitmq-cutover`, merged when the one before has been
  verified; none needs a new image, so a rollback is a revert of one merge, and Argo CD
  applies either.
  1. **R1, the broker:** `infra/vault` (namespace `ryft-rabbitmq`, the users' passwords,
     the services' `AMQP_PASSWORD`), `infra/aws/kubernetes` (the internal CA, Argo CD's
     health checks for the RabbitMQ kinds), `project.yaml`; then the merge adds the
     applications `vault-rabbitmq` (wave 0), `rabbitmq-operators` (1), `broker-rabbitmq`
     (2), and `ryft-platform` moves to wave 3. Nothing uses the broker yet.
  2. **R2, dual consume:** scoring and notify consume NATS and RabbitMQ; everything still
     publishes on NATS. Proves the consumers' connections, certificates and rights with
     nothing at stake (`ryft_amqp_connected`).
  3. **R3, publish on RabbitMQ:** ingest, api and scoring publish to RabbitMQ through the
     outbox. The consumers still drain what is left on NATS. A day of normal traffic
     before R4: the sync-to-score latency, queue depths, dead letters, the outbox.
  4. **R4, NATS goes:** once stream `RYFT` has nothing pending and `RYFT_DLQ` was looked
     at (re-driven or deleted, `scoring dlq`): the NATS client, its configuration, the
     `eks-nats` overlay, the applications `broker-nats` and `vault-nats`, the JetStream
     alerts, compose's NATS, the CI step; RabbitMQ becomes the default. Then
     `infra/vault` without the `nats` service (it deletes namespace `ryft-nats` with
     its volume), and `scripts/rescore_all.sh 3` for whatever was in flight.
- **Why not one release:** the order makes every step reversible. Consumers before
  publishers, so no event is published where nobody reads; publishers before removal, so
  NATS drains before it goes. Not a dual publish (both brokers at once): every event
  would be handled twice on purpose, and an outage of either would fail publishes.
- **No finalizer on the applications** (D95): removing `broker-nats` from `apps/` leaves
  NATS running, orphaned, until `infra/vault` deletes its namespace; the StatefulSet's
  volume follows the namespace (its claim is not deleted with the StatefulSet).
- **Rollback after R4** is restoring NATS (revert R4, `infra/vault` with NATS); events
  in RabbitMQ at that moment are lost to the consumers, which `rescore_all.sh` repairs.
- **R4 as built:**
  - `overlays/eks/events.yaml` keeps `EVENTS_BACKEND=amqp` (and `EVENTS_CONSUME=amqp`)
    for every service: Argo CD applies R4's manifests minutes before the promote PR
    pins R4's images, and an older image with the setting unset would fall back to
    NATS. The R4 images refuse anything but `amqp` there, so a stale `nats` fails at
    start-up instead of being ignored.
  - Secret `amqp-client` is no longer optional in the Deployments: without NATS a pod
    without its certificate cannot work, so it waits for cert-manager instead of
    starting and failing its TLS handshakes.
  - `ryft_nats_redeliveries_total` keeps its name: the dashboards and the history read
    it, and a rename buys nothing.
  - `overlays/local-postgres` runs one RabbitMQ node (no anti-affinity, the default
    storage class, 512 MiB) from the same `deploy/rabbitmq`, and needs cert-manager;
    `make k8s-apply-local` adds the internal CA with `helm template` of the EKS chart
    and the operators first. `scripts/local-secrets.sh` upgrades a directory from the
    NATS days in place (Postgres keeps its owner password).
  - `make k8s-rabbitmq` (break-glass and local) applies server-side with
    `--force-conflicts`: the operators' CRDs are too large for client-side apply, and
    break-glass means taking over what Argo CD owned.

## D103 — Argo CD and the RabbitMQ management UI on public hosts (supersedes D94's "No Ingress")

- **The user's call:** log in from anywhere, without a port-forward, at
  `https://argocd.ryftapp.de` and `https://rabbitmq.ryftapp.de`. Not behind an IP
  allow-list (no fixed address) and without SSO for now; D94's "allow-list plus SSO"
  stays the stronger option.
- **The path, as for `api.ryftapp.de`:** Traefik's HTTPS entrypoint only, a Let's
  Encrypt certificate from cert-manager (DNS-01), the record from ExternalDNS. Two
  Traefik middlewares in front of each: a per-IP rate limit (Argo CD 50/s, bursts of
  200, since its UI polls and streams; RabbitMQ 20/s, bursts of 100) and HSTS.
- **Argo CD** (Terraform, `infra/aws/kubernetes/argocd.tf`): the chart's own Ingress;
  `server.insecure`, so argocd-server speaks HTTP behind Traefik like the RYFT services
  (TLS inside the cluster is not covered there either, ARCHITECTURE → Namespaces and
  trust); `global.domain` is the host, which also sets the URL in argocd-cm. The login
  is the local `admin` with its 32-character generated password; Argo CD slows a user
  down after five failures in five minutes. The CLI goes through Traefik with
  `--grpc-web`.
- **RabbitMQ** (git, `deploy/rabbitmq/cluster/management.yaml`, so it comes with R1):
  a Service of its own for the management port (the operator's Service stays as it
  is), Traefik speaking TLS to 15671 and **verifying** the node's certificate against
  the internal CA under the name it holds (a ServersTransport; tested in kind: a wrong
  name fails with an x509 error), the broker's network policy admitting Traefik on
  15671. The login is the operator's default user (Secret `rabbitmq-default-user`, the
  broker's administrator, generated by the Cluster Operator, not Terraform).
- **What it costs:** both logins are exposed to password guessing and to any
  pre-authentication flaw in the two UIs; an Argo CD admin can change projects, so it
  is as powerful as the cluster. The passwords are long and random, and the rate limits
  cap guessing, but a flaw would not care. Restrict later with a Traefik `ipAllowList`
  middleware next to the rate limit (or SSO for Argo CD); both are one change.

## D104 — RabbitMQ: memory request equal to the limit

- *(Superseded by D218: no RabbitMQ.)*
- After R1 (2026-10-21) the Cluster Operator reported `NoWarnings=False`
  (`MemoryRequestAndLimitDifferent`): the broker derives its memory alarm from the limit
  (80 % of it is RabbitMQ's, the alarm at 60 % of that), so with a 1 GiB request and a
  1.5 GiB limit a node could plan with memory the scheduler never reserved for it.
- The limit drops to the request, 1 GiB: the requested memory and the cost stay as in
  D97, the alarm moves from about 0.77 GB to 0.52 GB, four times a node's idle use
  (130 MiB) at under one message a second. Raising both to 1.5 GiB would cost 1.5 GiB more
  requested for nothing measured.
- Done before R2, while nothing uses the broker: the operator replaces the nodes one at a
  time (the PDB), and quorum queues keep two of three members throughout.

## D105 — Argo CD: an autoscaler is healthy unless it cannot scale

- The sync of R4's images (2026-10-21 13:22 UTC) failed once: right after the rollout
  the api's HPA reported `ScalingActive=False` (`FailedGetResourceMetric`, "no metrics
  returned from resource metrics API"), because the metrics server has no samples for
  new pods for about a minute. Argo CD's built-in HPA check calls that Degraded, and a
  Degraded object fails the sync; the retry two minutes later passed. Every rollout of
  api or ingest can hit it.
- A custom check in `argocd-cm` (`infra/aws/kubernetes/argocd.tf`): Degraded only when
  the HPA cannot scale (`AbleToScale=False`) or its scaling is broken for another
  reason (an invalid selector); missing metrics, failed metric computation and disabled
  scaling are Healthy with the reason as message. Tested with luajit (Lua 5.1, as
  Argo CD's gopher-lua) against the conditions seen on the cluster.
- Not a Progressing state for missing metrics: a broken metrics server would then hold
  every sync, although the deploy is fine; the autoscaler's own trouble belongs to the
  metrics (kube-state-metrics), not to the deploy gate.

## D106 — The apex site is the ryft-web image, public

- **What changes:** `ryftapp.de` is served by `ghcr.io/timkrebs/ryft/web:<short-sha>`,
  built in `timkrebs/ryft-web`, instead of ConfigMaps in `deploy/k8s/base/web` (D86). The
  pages, the legal texts, nginx's config and the AASA live there; here only the
  Deployment, Service, NetworkPolicy, Ingress, the `www` redirect, the rate limit and the
  pin. A site change is a PR there plus a one-line pin PR here.
- **Public, by the user's choice (2026-10-21):** pulled anonymously like the service
  images, so no pull secret, nothing in `infra/vault`, Argo CD's project, the CI or
  `check_registry.sh`. ryft-web's D14 records the trade-off: the image holds the Satoshi
  font files, whose licence allows self-hosting but not offering them on public servers,
  and anyone can pull a public image; accepted for now. If it goes private, the variant
  with a Vault-synced `dockerconfigjson` Secret is
  `../web/docs/handoff/platform-web-image.patch`.
- *(Superseded by D107: the site lives here as `web/`, and this repository's promote pins it.)*
- **Who pins web:** ryft-web's own promote job (its PR #11) opens `deploy: web <sha>` on
  branches `deploy/web-<sha>` with the `ryft-deploy` App's token, after its image passed
  Trivy; this repository's `promote.sh` runs only for `backend/` changes and would wait
  for an unrelated one, and "the newest tag" in the registry would be a guess. So
  `promote.sh` closes older `deploy/*` PRs as superseded except `deploy/web-*` (they move
  a different line and never conflict); its test runs the real `--jq` filter.
- **Before the switch:** the anonymous manifest (linux/amd64 and arm64), and the image run
  locally as in the pod (uid 101, read-only root, `/tmp` and `/var/cache/nginx` only):
  every URL of the brief 200, the AASA `application/json` without a redirect, a CSP with
  the script hashes; its AASA is the ConfigMap site's plus `/invite/*`.

## D107 — The site lives here as `web/`; one CI, one promote per image group (supersedes D106's "Who pins web")

- **Why (the user's call, 2026-10-21):** the site's legal texts and AASA belong to the
  platform's releases: a privacy policy version is a ConfigMap here and a page there, the
  AASA follows the app's routes. Two repositories meant two CIs, a cross-repository promote
  and a version check that could only warn. Here a change to both sides is one PR, checked
  by one CI and deployed by one promote. ryft-web is archived.
- **History kept:** a fresh clone of ryft-web's `main` (`d0503ea`) rewritten with `git
  filter-repo --to-subdirectory-filter web --replace-message` (`(#n)` → `timkrebs/ryft-web#n`,
  so GitHub does not link old PR numbers to this repository's), merged with
  `--allow-unrelated-histories --no-ff` and landed as a merge commit (#7; a squash would have
  dropped it). `git log --follow -- web/<file>` reaches into ryft-web. The rewrite gives
  every imported commit a new SHA: ryft-web's SHAs and image tags (`abfbe26`, `f437747`)
  are not in this history.
- **One CI, path filters on pull requests only:** a `changes` job picks the checks a PR
  needs (Go, smoke, manifests, Terraform, web); the others are skipped. The required check
  of `ci.yml` is `ci-ok`, which needs every check, `changes` included, and fails on any
  failure or cancellation, so a skip never stands in for a failure and the Terraform matrix
  needs no name of its own. A push to main runs every check; only main gets pushes and
  images; only pull requests cancel an older run. The title rule (`area: what changed`, any
  lower-case area or path; the denylisted brand neither in the title nor in the PR's commit
  messages, `scripts/check_pr.sh`) is its own workflow, `pr-title`, because it must re-run
  when a title is edited. gitleaks checks the history of every PR and push, with a
  reviewed allowlist (`.gitleaks.toml`: one rule, one file, the exact value per entry); on a
  PR the base branch's config and ignore file count, not the PR's.
- **Two image groups, pinned against what runs:** services (ingest, scoring, api, notify,
  migrate, from `backend/`) and web (from `web/`). On a push to main a group is built when
  its directory differs from its pin in `overlays/eks`; a pin that is no commit of this
  history, or service pins that disagree, count as different (`scripts/deploy_targets.sh`,
  for the build jobs and for `promote.sh`). `promote` pins every built group to that commit
  in one "deploy: images <sha>" PR, closes every older `deploy/*` PR, and runs only when
  every group it needs was built. Comparing with the running pin, not the previous commit,
  keeps a change whose run was cancelled or whose deploy PR was superseded. A
  `workflow_dispatch` on main with `force` rebuilds and pins a group whose files did not
  change (a new `SUPPORT_EMAIL`). promote acts only for main's tip (an older run's re-run
  exits with a notice, so it cannot close a newer deploy PR or miss a newer hold), finds its
  PRs by author (the App), same repository and `deploy/<7 hex>`, reuses its own branch or
  open PR, and never force-pushes.
- **Rollback per group, with a hold:** revert the pin, or set one group's `newTag` back, and
  add `# hold: <services|web> <YYYY-MM-DD> <reason>` to `overlays/eks` in the same commit.
  Without it the next push builds and pins the rolled-back code again (true for the
  services since D96, unnoticed until this design). A line that looks like a hold but does
  not parse fails `manifests`, and so does a deploy PR (the App's `deploy/<sha>`) that moves a
  held group's `newTag`, so an older one cannot undo a rollback; a second rollback by hand
  still can. Every image entry in `overlays/eks` must be exactly the RYFT name and a quoted
  short SHA (no `newName`, no `digest`), so no line can change what runs unseen. A PR that removes the hold deploys main's head for
  that group; while a held group differs, every promote run says so.
- **The web image:** `ghcr.io/timkrebs/ryft/web:<the first seven characters of this
  repository's SHA>`, the same public package, linux/amd64 and arm64, provenance and an
  SBOM, never `latest`. One job builds amd64 into the runner, scans it with Trivy (critical,
  fixed) and only then pushes both architectures from the same builder; Trivy scans the
  pushed digest again before promote may pin it. The build stage runs on `$BUILDPLATFORM`
  (the export is architecture-independent). The build stops when `SUPPORT_EMAIL` is unset:
  it is baked into the HTML, and empty would publish a TODO marker on `/support`. The
  package grants this repository Write ("Manage Actions access"), ryft-web none.
- **The privacy policy check fails instead of warning:** `web/scripts/check-policy-version.mjs
  --strict` runs in `manifests` whenever a privacy page, the check or the api/ingest
  ConfigMaps change: the ConfigMaps' version must be the newest entry of
  `web/content/legal/privacy-versions.json`, and every listed version must exist in English
  and German, so a consented text never disappears. The version and its page go into the
  same PR. Known gaps (STATUS): F1, a ConfigMap-only change rolls no pod; and the page goes
  live with the web deploy about 15 minutes after the ConfigMap.
- **The brand rule's scope:** `web/**`, the built site, and every commit message and PR
  title in this repository. Root `.githooks/` (installed by `make hooks`, no npm `prepare`)
  check staged `web/` files and every message and fail closed without Node, because a
  message cannot be taken back without a force-push; CI checks the tree, the build, the
  PR's title and every commit message, with the base branch's denylist. The internal
  mentions outside `web/` were removed by the user's choice (#6).
- **ryft-web is archived,** frozen at the import (its workflow disabled, so its last README
  commit pushes no image). Its images stay: `f437747` is the rollback point for the first
  site built here; never delete package versions.
- **Superseded or amended:** D106's "Who pins web" (no `deploy/web-*` branches, no exception
  in `promote.sh`); D96's "No deploy without a backend change" holds per group; D95's
  rollback by revert needs the hold; D18's "Every push gets a short-SHA tag" now means every
  push to main.

## D108 — The site's toolchain: stable lines only, majors by hand, ignores in the Dependabot config

- **Why (2026-10-22):** Dependabot's first run on `web/` opened five majors at once (#12–#16); one was red, two were
  mainline or pre-LTS lines, and merging any of them alone would have split what moves together.
- **nginx follows its stable (even) branch.** Patches arrive by Dependabot; a new stable branch (1.32 …) or a new
  Alpine base is a hand PR. Docker tags compare only within the same suffix, so patches stop silently when the base
  image moves to a new `-alpine` suffix: watch for it.
- **Node moves as one unit and only onto an LTS line:** the Docker build stage (tag and digest), `web/.nvmrc`,
  `engines` and `@types/node`, in one hand PR. Node 26 is LTS from 2026-10-28.
- **A major goes in when it needs no code change and the rest of the toolchain declares or demonstrably supports it.**
  ESLint 10 went in (#19): its support for eslint-plugin-react and -import relies on eslint-config-next's
  `fixupPluginRules` shim; those plugins don't declare ESLint 10 yet. TypeScript 7 waits for typescript-eslint (peer
  `<6.1.0`).
- **The skipped updates are `ignore` rules in `.github/dependabot.yml`** (`update-types`, not `versions: N.x`, which
  the docker ecosystem does not understand), and every ecosystem has a 7-day `cooldown` (version updates only;
  security updates are not delayed).

## D109 — Synthetic Monitoring checks ryftapp.de from outside

- **Why (2026-10-22, the user's choice):** nothing outside the cluster checked the site: a page that is wrong but
  healthy, a broken AASA (universal links, password AutoFill) or the certificate Traefik serves raised no alert.
- **Grafana Cloud Synthetic Monitoring, free tier:** four HTTP checks (home; `/privacy` with a marker only the policy
  has; the AASA, `application/json`, no redirect, the app ID; `www` → apex), every 5 minutes from two EU probes,
  ≈69,000 of 100,000 executions a month. TLS required, no redirect followed; certificate expiry from the same runs.
- **As code, applied by hand:** `deploy/grafana/synthetics/ryftapp.json`, `scripts/synthetics.sh` and
  `make synthetics-check` / `synthetics-apply` (an upsert by job name; unchanged checks are skipped), like
  `alerts-apply`. Not Terraform: a provider and a state for four checks, and the token in tfvars. The SM token is
  tenant-wide: one per session, deleted afterwards.
- **Guards:** `synthetics.sh check` (CI job `monitoring`) validates the regexps with RE2 (Go), refuses anything but
  ryftapp.de targets and allow-listed keys, and asserts the body markers against the repository's AASA and newest
  privacy page, so a rewording fails its PR instead of paging after the deploy.
- **Alerts** (`deploy/grafana/alerts/ryft.yaml`): SiteDown (critical, every probe failing 10 minutes), a single probe
  failing now and then (warning, quiet after a full outage), the `www` redirect, the certificate (< 14 days), and a
  check that stopped reporting (per job). No new processor: the probes fetch public pages.

## D110 — The deploy key lives in a `deploy` environment; a daily watch; holds are written by a script

- **Why (2026-10-22):** the App key that opens auto-merging deploy PRs was a repository secret any workflow run could
  read; a promote that failed or never ran left no mark; nothing noticed a forgotten hold.
- **Environment `deploy`:** only `main`, no admin bypass, no reviewers (the promote stays unattended); only `promote`
  names it (`scripts/check_workflows.sh` in `lint`, which also refuses `pull_request_target` and `workflow_run`). Set
  up by rotating the key: a new key in the environment, the repository copy deleted right after the merge, the old key
  revoked in the App.
- **`deploy-watch.yml`, daily, read-only token:** fails (a GitHub mail to whoever last edited the cron line) on a hold
  older than 7 days or dated in the future, an App deploy PR open longer than 2 hours, or a group that differs from
  its pin on a main tip older than 2 hours with no deploy PR. It reuses `deploy_targets.sh`.
- **`scripts/hold.sh add|rm`** writes the hold line; reasons are public, one line of printable ASCII, no `@` and no
  closing keywords (they reach the deploy PR's body).
- **The EKS overlay is printable ASCII only** (`deploy_targets.sh` fails closed on any other byte): a review showed
  that U+2028, U+2029, NEL or CR inside a comment are line breaks to the YAML parser and could add an `images:`
  entry. `check_registry.sh` accepts only `ghcr.io/timkrebs/ryft/` and compares the rendered tags with the pins.
- **Runbook** (OPERATIONS → Deploy and roll back) rewritten from the drill preparation: services rollback with
  `pin_images.sh`, merge by hand (no `--auto`) when someone must approve, release as two merges, verification, rollback
  limits, the undo path; a selective `argocd app sync --resource` skips the hooks (Argo CD v3.5.6) and is user-only.

## D111 — A service's configuration rolls its pods; the privacy policy goes into force with its page (amends D78, D107)

- **Why (F1, 2026-10-22):** api, ingest, scoring and notify read the plain ConfigMap `ryft-config` through `envFrom`,
  so an edit rolled no pod; after a new `PRIVACY_POLICY_VERSION` api and ingest disagreed until restarted by hand.
  Consent is recorded against that version (D78). Rolling alone would have switched the version ~3 minutes after the
  merge and the page 25–40 minutes later.
- **Hashed ConfigMaps:** `ryft-config-<hash>` from `deploy/k8s/base/<service>/config.env` for the four; migrate's
  stays plain (its PreSync hook runs before a new name exists). Argo prunes the old one only after a healthy sync
  (`PruneLast`); roll back in git, never with `kubectl rollout undo`.
- **The version in force on EKS** is a pin next to web's image (two literals, api and ingest). Promote sets it to the
  base version of the commit it pins web to, so page and version go live in one sync (the user's choice, 2026-10-22);
  a hold or a failed web build keeps the old pair. A web rollback moves the version back with it (`pin_images.sh
  <old> web` reads the version at `<old>`, the newest page for commits before this change).
- **`scripts/check_policy_in_force.sh` (`manifests`, also on the App's deploy PRs):** api and ingest agree; a real
  date; listed; the in-force version is the page `/privacy` serves (the newest, en and de) in the pinned web commit;
  nothing else (a container `env`, another ConfigMap) can set it; a web pin is exactly one commit here or the known
  foreign `f437747`. **Drafts:** the version may change only to a page marked `published` in both languages (a policy
  PR with a draft is red), or back to one that was in force before. A withdrawal is durable only as a new version or
  with web held.
- **No default in Go:** api and ingest refuse to start without a valid date, in every mode, before they connect; the
  web check accepts only `PRIVACY_POLICY_VERSION=YYYY-MM-DD` with a real calendar date.
- **`/privacy` and `/de/privacy` are `no-cache`** (the version pages stay cacheable), so the text in force is the one
  shown.
- **web gets a PodDisruptionBudget** (`maxUnavailable: 1`, unhealthy pods always evictable).
- **Not chosen:** `replacements` into an annotation (dates became timestamps; overlay changes unseen), the version in
  each Deployment's env, kustomize's internal hash annotation, Reloader.
- **Known gap (the user's Terraform):** a `PRIVACY_POLICY_VERSION` key in Vault's `service_secrets` would override the
  ConfigMap (the secret comes later in `envFrom`); a validation in `infra/vault` should refuse it.

## D112 — A change in a day's history re-scores the days after it, in the handler

- **Why (2026-10-22, found while investigating the app's calibrating report):** baselines,
  sleep debt and need, consistency and yesterday's strain come from the 30 stored rows before
  a day (`ScoreHistory`). Nothing re-scored later days when an earlier one changed, so a day
  scored before its history (a backfill arriving newest first, a late HRV sample, a replayed
  range, two consumers in a rollout surge) kept `baseline_days = 0` or stale baselines for
  good. Production had no such row yet (checked 2026-10-22).
- **Detected on the write:** `UpsertDailyScore` reports whether one of `store.historyInputs`
  changed (the columns later days read, compared in SQL on the stored values; presence of
  steps and active energy after D113). Results such as `recovery` and `baseline_days` are left
  out, so a re-score settles. A guard test fails when `store.History` gains a field that is
  neither compared nor left out with a reason.
- **In the handler, not through the outbox:** `Engine.ComputeDays` scores the asked days, then
  the next 30 stored days after the last change, oldest first, never past the user's today,
  each day once, at most 400 extra. The outbox (D101) tells other services; a range sent back
  to scoring itself could interleave with the user's next events. A duplicate changes nothing
  and stops (D100); a retry or broker redelivery (`events.Redelivered`) re-scores the 30 days
  after its days, so a cascade interrupted half-way is finished. A DLQ replay arrives as a first
  delivery: follow it with `POST /v1/recompute` (until D150: `dlq.sh` marks a replay since then).
- **Safety net:** the 15-minute pass re-scores about 50 days a pass, round robin, whose stored
  counts are below the nights their window holds or whose baselines are missing. It compares
  counts, not values.
- **No push for a past day** (the morning push is for the user's today and the first recovery
  only, D70), and **no `ModelVersion` bump**: the rules did not change; past numbers can change
  after the fact with the same version (SCORING.md → Model version).

## D113 — `calibrating_reason` says why a day is calibrating

- **Why (the app's request, 2026-10-21):** the reporter's account has no HRV source at all;
  `baseline_days = min(HRV nights, RHR nights)` stays 0 and "0 of 7 nights" never ends by
  waiting. The app could not tell that from a short history.
- **Contract (additive, API.md → `#### calibrating_reason`):** `baseline_hrv_days`,
  `baseline_rhr_days` and `calibrating_reason` (`short_history | no_hrv | no_rhr`, a closed
  enum). The rule, in order: null when both counts are ≥ 7; `short_history` when the day brings
  a signal its window never had (a new watch writes HRV at night and resting HR later in the
  morning); `no_hrv` when the window has ≥ 7 days with data, no HRV night, and the day itself
  has none (it wins when both are missing); `no_rhr` likewise; else `short_history`.
- **W counts days with data,** not stored rows: a rescore stores empty rows before an
  account's first data, and counting them would say `no_hrv` on a watch user's first night.
  The data columns are one list (`store.dataColumns`), each compared as a history input.
- **Storage:** migration 0027, three nullable columns without a default, a CHECK on the reason,
  no cross-column constraint (an older image writing after a rollback must not fail),
  `lock_timeout` 5 s. Rows the server can't vouch for (before 0027, or rewritten by an older
  image so that the fields disagree with `baseline_days`/`calibrating`) are served as null
  ("unknown"). No stored number moved; `ModelVersion` stays.

## D114 — The logs hold no health values (amends D51's "Logs")

- **Why (2026-10-23):** the `scored day` line logged every day's recovery, readiness, strain,
  sleep, HRV and resting HR since the scaffold, against OPERATIONS → Data protection (logs);
  D112's cascades and every rescore multiplied it.
- **Decision:** `scored day` keeps only `day`, `model_version`, `inputs_changed` (plus
  `request_id`, `user_id`; the line `trace.sh` follows, so Info). No learned sleep minutes; no
  APNs device token in transport errors (it reached the retry/dead-letter lines and the DLQ
  header); decode errors name field and type, not the value; GoTrue admin errors keep status
  and `error_code`; no email in the smoke's error. Tests allowlist the keys of each log line
  and seed distinctive values. The full `user_id` stays (pseudonymous, as the privacy text
  says).
- **Known exceptions, documented:** a panic's stack trace can show arguments as hex; a pgx
  encode error can quote an argument. A hand-run rescore prints to the operator's terminal.
- **Old lines** leave CloudWatch 14 days after the deploy (2026-11-06). The privacy text still
  says scoring logs the daily scores (now more than happens); its correction goes into the next
  policy version after that date — a new version asks every user to consent again.

## D115 — Checks read what the parsers read

- **Why (2026-10-22/23):** kustomize, Argo CD and GitHub treat U+0085, U+2028, U+2029 and a lone
  CR as line breaks while grep and awk do not, and kustomize reads field names case-insensitively,
  decodes `!!binary`, follows symlinks and reads files without a `.yaml` extension. A comment line
  or a renamed key could carry content no reviewer sees (a sidecar with `envFrom: ryft-secrets`, a
  remote base, an allow-all NetworkPolicy) — each reproduced by the security review.
- **Decision: allowlists instead of denylists**, at three levels.
  - **Bytes:** `scripts/check_bytes.sh` (one character policy, `scripts/lib/charpolicy.py`) reads
    every tracked file by content — invalid UTF-8, controls, format and default-ignorable
    characters (reserved ranges included), separators, BOM; a variation selector only after a
    symbol; no symlinks or submodules; binary extensions skipped except under `deploy/` and
    `.github/`; no path exemptions (escapes in source instead). It runs in a `bytes` job with no
    path filter that `ci-ok`, `images` and `web-image` need, and in pre-commit.
  - **Structure:** kustomizations and Argo CD applications are parsed by yq against an exact,
    case-sensitive key schema whose path-typed fields drive the reference walk, and a YAML tag
    allowlist; every decoded key and string under `deploy/` passes the character policy; inline
    patches are literal blocks; references are plain paths below `deploy/` with no dotted
    segment (no remote base, even behind a decoy directory); env lines need `=`; only `root.yaml`
    uses the `ryft-root` project; the EKS overlay has its own allowlist. `check_workflows.sh`
    parses workflows (no external reusable workflows, `secrets: inherit`, dynamic secrets, merge
    or binary tags, or the scripts' test hooks).
  - **Render:** one Argo CD application per path, each project bound to its paths (`ryft-root` to
    `root.yaml`, `ryft-operators` to the operators); every app is rendered with
    `GIT_ALLOW_PROTOCOL=file` (no remote fetch; job-wide in `manifests` and `smoke`) and checked
    for a small set of production invariants (`scripts/lib/renderpolicy.py`): only the pinned ryft
    images (and the broker's digest-pinned RabbitMQ image); `AUTH_MODE=supabase` in the effective
    container environment (no `envFrom` prefix, no `valueFrom` for the auth variables, no API key,
    insecure flag or `USER_ID`, Secrets included); default-deny intact in every `ryft-*` namespace
    and no empty allow-all rule; no `argoproj.io` object outside `apps/`. `check_registry.sh`
    checks the pins exist; empty renders fail.
  - **Not a policy engine:** pod security (privileged, host*, hostPath, PSA labels), images per
    namespace and command overrides, NetworkPolicy rule shapes, the VSO objects and the operators
    project's cluster power are not covered by these CI checks — they belong in an admission
    policy in the cluster (open, STATUS).
- **Tools:** yq is a sha256-checked release binary from one install script for every job.
- **Script tests build their fixtures** (holds stripped, a fixed policy version, no live
  `deploy/` file), so a hold or a manifest cleanup on main can't turn `smoke` red (the drill).
- **Consequence:** a new kustomization key, tag, reference shape, label or invariant exception is a
  schema change in the same PR (OPERATIONS → "What a kustomization or an Argo CD app may contain").
  `.gitattributes` and `.gitmodules` may not exist. Argo CD's own repo-server isn't constrained by
  these checks; they gate what reaches `main`.

## D116 — The migrator bounds every lock wait (5 s `lock_timeout`)

- **Why (2026-10-23):** a migration that needs a strong lock on a busy table waited without
  limit, and every later query on that table queued behind its lock request (the shape of the
  2026-10-20 outage). Only 0027 set its own `lock_timeout` (D113).
- **Decision:** `locked()` sets a transaction-local `lock_timeout` of 5 s (`set_config(…,
  true)`) right **after** `pg_advisory_xact_lock`, so a second migrator still waits for the first
  (bounded by `cmd/migrate`'s context and the Job's deadline). Every migration and Seed run
  under it; a migration's own `SET LOCAL` runs later and wins. A constant with a test hook, no
  env setting. No `statement_timeout`: backfills legitimately run long.
- **Failure:** the timed-out migration rolls back (earlier ones of the run stay applied); the
  error names the file, the lock timeout and where to look; the PreSync hook fails, the sync stops
  before anything rolls, Argo CD retries, the running pods keep serving. Each attempt can stall
  queries on that table for up to 5 s (up to about 15 times over 10 minutes; no alert): find and
  end the blocker first (OPERATIONS → Deploy and roll back), then sync.
- **Consequence:** an `ALTER` on a table with long writers (`samples` under sync load) fails fast
  instead of waiting: run it off-peak, or give that migration its own `SET LOCAL lock_timeout`
  with the reason in its header. The repo targets Postgres 17; the hosted version is the user's
  to confirm (SUPABASE.md).

## D117 — Log tests pin each value's kind, not only its key (amends D114)

- **Why (2026-10-23):** D114's tests allowlisted the keys of each log line, so a health value
  under an allowed key (a recovery score as `applied`, `days` or a duplicate `user_id`) passed.
- **Decision:** `internal/logx/logcheck` (test-only; a depguard rule keeps it out of the
  services) gives every allowed key a kind: UUID, day, RFC 3339 time, bool, enum, a count with a
  bound where one is known, a pattern, or text with a length limit. A line with a duplicate key
  fails (slog writes both, `encoding/json` keeps the last); the known-values scans read the raw
  line. Each test pins the exact counts it can know (rescored days, the sync's days, the
  feedback id, the statuses in order) and each package has mutation tests that must fail on the
  key they break. notify's lines are covered the same way (scores, readiness, device tokens).
- **Third-party errors:** GoTrue, Sign in with Apple and APNs refusals are logged as the
  response's status code, the standard phrase (`logx.StatusLine`) and a bare code that matches
  a fixed pattern — never the status line's text or the body; a GoTrue body that doesn't decode
  is a fixed error. The AMQP URL is logged without its password.
- **Accepted gaps (OPERATIONS → Data protection (logs)):** an integer health value under a count
  key without a known bound passes by type (the known-values scans still look); `err` is free
  text up to 1 KiB (pgx's encode error can quote an argument, D114); `client_request_id` accepts
  what httpx accepts (the contract); the broker and panic lines, auth, httpx and several handler
  lines have no allowlist test yet (STATUS).

## D118 — Text the database can't store is refused at the edge; the sync strips NUL instead

- **Why (2026-10-23):** Postgres can't store U+0000 in text (22021) or jsonb (22P05), nor bytes that
  aren't UTF-8; such a request was a 500 (feedback, Train sessions and plans, exercises, behaviors,
  consent, the exercise search, the sync).
- **Decision:** `httpx` checks every request: `ReadJSON` scans the body lexically, so `\u0000` in any
  string, value or key, is `422` with the error shape and no `code` (`"\\u0000"` is six ordinary
  characters); `WithRoutes` refuses `%00` or non-UTF-8 in the path or query with `400`, after auth;
  raw JSON fields (`json.RawMessage`, feedback `diagnostics`) are decoded and encoded again, so bad
  UTF-8 and lone surrogates become U+FFFD and an out-of-range number is a `422`; `Fail` answers
  SQLSTATE 22021/22P05 with `422` as a backstop, counted in `ryft_http_text_refused_total{at="database"}`
  and alerted (`TextRefusedByDatabase`), never logged (D114, D117).
- **The sync strips instead (`POST /v1/sync`):** its strings come from HealthKit and the device (source
  and device names, bundle ids), which the user can't change, and the app advances a stream's anchor
  only after an accepted page and doesn't retry a `422`; one NUL would stall that stream for good. So
  the sync removes U+0000 from every string and accepts the page (`ryft_http_nul_stripped_total`).
  User-authored text elsewhere keeps the `422`: a silent edit of what someone wrote is worse.
- **Not chosen:** mapping the errors in the store (about 100 query functions, and its errors also feed
  scoring and notify); adding 22P02/22003 to the backstop (they also mean server bugs).
- **Consequences:** the app should strip U+0000 from text the user enters (low priority; the sync needs
  no change). A `database` count above 0 means a path the checks missed or a server-side bug producing
  bad text. Numbers in `diagnostics` are stored as double precision.

## D120 — Admission: Pod Security labels plus ValidatingAdmissionPolicy, owned by Terraform (amends D95)

- **Amended by D180:** Argo CD's ClusterRoles are an allowlist and the values that decide what Argo CD may do are guarded
  (merged in #47, not yet applied). **Amended by D182:** how the operators are namespace-scoped (T12-g, #51).
  **Amended by D195:** the layer covers namespace `vault` and the chain of the `ryft-vault` issuer (P13); 12 policies, 17 bindings
  (#147, #153, not enabled).
- **Why (2026-10-23):** D115's CI checks hold a small set of render invariants. Pod security, images
  per namespace, commands, NetworkPolicy and Traefik shapes, the VSO objects, the operators' cluster
  power and the Argo CD objects are not checked, and whatever is written in the cluster (Argo CD's
  public UI, the operators, VSO, a break-glass apply, the hand-applied projects) never passes CI.
- **Decision:** Pod Security Admission stays the pod-security mechanism (`restricted` on every `ryft-*`
  namespace, `rabbitmq-system` and `argocd`; `monitoring` privileged, D51). Eleven
  ValidatingAdmissionPolicies (GA since 1.30; EKS 1.36) cover the rest. No Kyverno or Gatekeeper: pods
  on CPU-bound nodes and a webhook that blocks or fails open, for features not needed yet.
  Design and rule set: `docs/work/2026-10-23-admission/design.md`.
- **Owner:** the chart `infra/aws/kubernetes/charts/admission-policy` with a committed values file, in a
  `helm_release` the user applies. **The AppProjects and `root.yaml` are rendered by Terraform** from
  `deploy/argocd/project.yaml` and `root.yaml` (the user's choice), the same decoded value P7 compares
  against: one file, one owner, no hand apply (amends D95's "applied by hand"; an apply during a pause
  resumes the root). Bindings are exempt from admission, so RBAC guards them: Argo CD's ClusterRoles
  are narrowed first, in an apply of their own.
- **Rollout:** Warn+Audit until an exercise checklist and 7 days pass, then Deny+Audit in four steps by
  blast radius (small config apps; what Argo applies; runtime Pods and the operators; Argo CD's own
  objects last). P7 skips the controller's status writes; P10 judges only requests that set or change
  an operation, so terminate-op, pause and refresh always work. Signals: the audit log in CloudWatch,
  two API server metric families, and KSM series of each binding's actions.
- **Testing:** CI job `admission`, **required in `ci-ok`**: kind at EKS's minor with Argo CD's CRDs, the
  chart, every render as a server-side dry run under Argo CD's identity, one refused fixture per rule;
  a kind e2e with Argo CD, the operators and the broker before production and on every upgrade.
- **Break-glass:** the user only: patch or delete a binding (always possible), restored by Terraform;
  drift alerts and a `check` block catch one left behind. No separate IAM role.
- **Operators (D97, the user's consent):** both RabbitMQ operators are namespace-scoped (T12-g), so
  neither reads Secrets outside its namespaces.
- **Accepted:** operator images by tag; no image signatures; cross-object invariants in CI only; the
  operators' cluster-wide Secret reads until T12-g lands; and, until it is verified what argocd-server
  writes as a sync's revision, `argocd app sync --revision <sha>` after a pause (rollback and `--local`
  are refused).
- **Consequences:** a change to `project.yaml` reaches the cluster with the user's apply. A new
  Argo-made namespace, a new mutating webhook on RYFT pods (the SDK injector excludes `ryft-*`), a
  Vault address change, or an operator upgrade that renames an object or adds an image needs the chart
  first. A new service doesn't (images and app paths are patterns).
- **Signals (amended 2026-10-26, T12-e):** two design claims were false — kube-state-metrics'
  custom-resource-state reads CRD kinds only (claim m), and clean passes aren't counted (claim e).
  So: KSM's native `validatingadmissionpolicybindings` collector (existence and live actions, no
  labels); the committed action per binding is a recording rule generated from
  `admission-values.yaml` (`scripts/admission_intended.sh`, an equality check in CI, keys equal to
  the chart's); break-glass is read from the live actions; liveness is the scrape's `up`. Pod
  Security enforce refusals alert today (ungated, critical); the Pod-capable bindings (workloads
  pods, operator reach, auth env) page critical, violations are info (Argo's refreshes repeat
  them); an evaluation error is critical only where it refuses. `GC_TOKEN` (the Fleet token) also
  writes the admission series; the check-duration family keeps `_sum`/`_count` only. A step change
  applies Terraform first, then the rules.

> **Note (D151, 2026-10-26):** the kind run (T12-d) answered claim k, so the "Accepted" risk above that
> `argocd app sync --revision <sha>` passes until k is verified is closed: argocd-server writes the full
> SHA of the synced revision, and P10 refuses any other revision from it. The design's claims table and
> §2 P10 say so; the rest of D120 stands.

## D121 — Argo CD's custom health checks run without the string library; a harness proves it

- **Why (2026-10-26):** the kind e2e showed that the RabbitMQ health checks (D97) fail in a real Argo
  CD as soon as a wanted condition is False with a reason (AllReplicasReady=False during a node
  roll): `attempt to index a non-table object(nil) with key 'find'`, and the application goes to
  ComparisonError. The script called `string.find(c.reason, "Fail")`. Argo CD v3.5.6 builds its Lua
  state with `SkipOpenLibs` and opens only `package`, `base` and `table` (`util/lua/lua.go`,
  `runLua`); its safe `os` registers into `table`, so `os` is reachable only through
  `require("os")`. `string` (and with it the string metatable, so `s:find` fails too, and `math`)
  exists only with `resource.customizations.useOpenLibs.<group_kind>: true`. Neither
  `terraform validate`, `terraform test` nor reading the script could see it.
- **Decision:** no pattern matching and no `useOpenLibs` (it would open the whole standard library for
  each kind to save an equality test). Healthy: every wanted condition True (RabbitmqCluster:
  AllReplicasReady and ReconcileSuccess; topology kinds: Ready). **Degraded: every
  `ReconcileSuccess=False` of a RabbitmqCluster and every `Ready=False` of a topology object, whatever
  the reason**, as Argo CD's own built-in RabbitmqCluster check does. `AllReplicasReady=False` never
  degrades (NotAllPodsReady during a node roll, ScaledToZero): Progressing, with the condition's
  message. While `status.observedGeneration` is behind `metadata.generation` the object is
  Progressing too: after a spec change the old conditions stay True until the operator has
  reconciled it, and both operators set observedGeneration on success only.
- **Why not a list of failure reasons:** the Cluster Operator v2.23.1 writes `ReconcileSuccess=False`
  only for a failed reconcile, and what reaches the generic `Error` (a `Build()` failure, or an
  update that survived `RetryOnConflict`: additionalConfig parse errors, API validation and admission
  rejections, immutable StatefulSet fields) is mostly permanent. Progressing would hold wave 1
  forever with no alert (`controller.sync.timeout.seconds` is 0 and no alert fires on
  Synced+Progressing). The Messaging Topology Operator v1.20.4 writes `FailedCreateOrUpdate` for
  every `Ready=False`, **transient ones included** (a DeclareFunc error, a cluster that is scaled to
  zero); those degrade the object too. The sync's `retry: {limit: 2}` and the `ArgoAppDegraded`
  alert's 10-minute `for` absorb them. Source locations are in the comment in `argocd.tf`.
- **Test:** `infra/aws/kubernetes/argocd-luatest` (`make argocd-luatest`, CI job `argocd-luatest`)
  parses `argocd.tf`, evaluates every `resource.customizations.health.*` script in gopher-lua v1.1.2
  (Argo CD v3.5.6's version) with exactly Argo CD's libraries (`oslib_safe.go` copied unchanged, and
  probes that `string`, `s:find`, `math` and a global `os` fail while `require("os")` works) and checks
  table-driven objects. It fails on the old code with the production error, and on a health key it
  cannot evaluate statically. A `terraform test` assertion rejects `string.` and `useOpenLibs` in the
  health keys and in `resource.customizations`.
- **Consequences:** an Argo CD upgrade that changes the library set or gopher-lua is a harness change
  (bump the module and `oslib_safe.go`). A new health check is covered only once it has cases: the
  harness fails on a script without them.

## D124 — The training import is one batch endpoint with per-item results (TI-1)

- **Why (2026-10-26):** the app imports another app's CSV export: up to years of history, 5 plans,
  sessions in batches. One call per session (`PUT` + `…/complete`) would complete each session with its
  own event, push and rescore, and a lost answer would have no safe retry.
- **Decision:** `POST /v1/train/import` takes `{source, plans ≤ 5, sessions ≤ 50}` (1 MiB) and answers
  `200` with one result per item (`created` / `unchanged` / `updated` / `rejected` + `code`), so a bad
  item never fails the batch. Whole-request failures are only structural (`400` unknown field, `413`,
  `422` unknown `source` / over the counts / duplicate ids, the gates, `429`, `503`). Every item is its
  own unit of work (a transaction per item; savepoints inside one outer transaction are the same
  semantics, the database engineer's call), plans first, sessions oldest first. A database failure stops
  the request with `503`: the app resends everything, and stored items come back `unchanged`.
  `ImportResult.kind` also lists `exercise`, reserved for a later `exercises` array; the app creates
  custom exercises with `POST /v1/exercises` first.
- **Not chosen:** all-or-nothing (one odd session in a 50-session file would block the user's whole
  history); a result per set (the unit the app can act on is a session); `207` (clients treat any 2xx as
  "read the body").
- **Consequences:** `results` is the app's source of truth, always one entry per item in request order.
  The server never decides to drop a reference: an unknown `plan_day_id` rejects the session (as the
  `422` of `PUT` does) and the app resends it without.

## D125 — Origin belongs to the endpoint; imports are silent (T1, T6)

- **Decision:** `sessions` gain `origin` (`app` | `import`, default `app`) and `import_source`
  (nullable, set exactly when `origin` is `import`). The import endpoint writes both from `source`;
  its request type has neither field, so a request that carries one is `400` (unknown field);
  `PUT /v1/sessions/{id}` accepts and ignores them. An import never publishes `session.completed`:
  it writes one `ingested` event with `reason: "import"` and no `session_id`. Scoring publishes
  `session.scored` only for an event with a session id, so no `SESSION_SCORED` and no `PR` push can
  follow; notify additionally refuses a session whose origin is `import` (a `POST …/complete` on an
  imported session would carry an id), counted as result `import`.
  The silent refresh push, sent after a `sync` event's days, is also sent after `import`.
- **Records** of imported history are recomputed with the existing `ReplacePRs` and stay silent:
  `PRsSince` (the insight cards) skips records of imported sessions. Whether the newest may surface once
  as an info card is open for the scoring-scientist.
- **Enrolment:** `AdvanceEnrollment` runs only in `POST …/complete`; the import does not call it.
- **Not chosen:** a per-session `origin` in the request (a client could label an import as live);
  `session.completed` with a flag (one more field every consumer must honour, and scoring would rescore
  per session).

## D126 — Idempotency: compare what the request determines; the app's later edits win (T3, T10)

- **Decision:** a stored id is compared with the request after the same clamping and defaults, over every
  field the request sets and nothing the server computes. Set `updated_at` and `completed_at` are content
  (the app derives them from the file, so a resend is identical); a set without `updated_at` takes its
  `completed_at`, not `now()`. `weight_kg` and `assist_kg` `null` equal `0`. `import_source` is content.
  Equal → `unchanged`, nothing written, nothing rescored. Different → `updated`, the item replaced whole
  (as a completed session or a plan is by `PUT`). Only a session with `origin: import` can be replaced; a
  session logged in the app is `id_taken`. A stored imported session whose set has a later `updated_at`
  than the request's, or that was discarded, is `rejected` / `newer_on_server` (the rule of `train.Merge`),
  so a resend after a lost answer never undoes the user's edit.
- **T3, differing from the user's proposal:** the user proposed normalising `null` → `0` on write. The
  code already treats them alike (`EffectiveWeight`, `PersonalRecords`, the e1RM chart skips both), and a
  rewrite would make a read differ from the live path (live sets send `null`) for nothing the scoring or
  the comparison needs. So the equivalence lives in the comparison and in a test.
- **Known limit, closed in the review of PR #59 (D141):** an edit to a title or a note (no set changed)
  used to go unseen, so a resend reverted it. Now every imported session and plan carries `imported_at`,
  and any change in the app after it (`updated_at` later) is `newer_on_server`, for plans too.

## D127 — `assist_kg` instead of a negative load; scoring decides later (T4)

- **Decision:** `Set.assist_kg` (number?, clamped 0–200, bodyweight exercises only, not together with a
  `weight_kg` above 0; `422` / `invalid` otherwise) is stored in `session_sets.assist_kg` and returned.
  `weight_kg` keeps its 0–500 meaning. **It changes no number yet:** scoring, volume, records and the e1RM
  chart ignore it until `SCORING.md` defines the effective load (proposal: `max(0, bodyweight_kg ×
  bodyweight_factor − assist_kg)`). That is a scoring change (model version, rescore), the scoring-scientist's.
- **Why not a negative `weight_kg`:** it would widen a range every consumer clamps and compares at 0, and
  "added load" would mean two opposite things.
- **Consequences:** until then an assisted set counts like an unassisted bodyweight set (overstated), as
  a reps-only import does today.

## D128 — One rescore per request, over explicit days; imports older than 400 days are stored, not scored (T7)

- **Decision:** after the last item the request (a) recomputes records once per affected exercise,
  (b) queues the days in `score_queue` (so `GET /v1/me/sync` → `pending_days` shows them) and (c) writes
  **one** outbox `ingested` event, `reason: "import"`, `days` = the explicit sorted list (not the
  recompute range form: a file spanning two years has 50 sessions, not 400 days to score). Each item's
  own transaction already queues its day, so a request that dies after some items leaves those days
  pending, and the retry (its items `unchanged`) puts the pending ones into the answer and the event.
  `days_touched` also holds the days of the user's other completed sessions after the oldest imported one
  that share an exercise (their load is measured against the e1RM history as of their end, which the
  import changed). Only days in the 400 local days ending today are queued, as a sync's window;
  older sessions keep `muscular_trimp` / `strain` / `volume_kg` / `workout_id` `null`.
  The api computes no load for an imported session; scoring fills it when it scores the day.
  `expected_within_sec` = the sync estimate + 2 s per queued day, at most 300.
- **Consequences:** `ryft_api` needs INSERT and UPDATE on `score_queue`. Imported days show up on the
  Strain screen like any logged session (a `ryft-session` workout). A day with a session and no sleep or
  HRV is what a day with a logged session already is; what such a history does to baselines and the
  strain average is for the scoring-scientist to confirm.

## D129 — The import's gates, limits and concurrency (T9)

- **Decision:** the invite gate is the api's (every route). **Consent is new on this route:** today only
  `POST /v1/sync` checks it and the Train writes do not (scoring simply refuses an unconsented user), but
  an import is a bulk upload of health data, so it answers `403 consent_required` under the same rule as
  the sync; **amended (D141):** on this route `warn` acts as `on`, and the flag `train.import` is checked
  after the gates (`403 import_not_enabled`). Body 1 MiB, 5 plans, 50 sessions, 50 s. One token however
  many items, **amended (D141):** from the import's own rate class (bursts of 5, then one every 5 s). At most **one import per user at a time across all pods**: a
  second one is `429`, `code: import_in_progress`, `Retry-After: 10`, nothing processed. `429` (not
  `409`): the app already treats `429` as "wait and send the same thing", and the request is not in
  conflict with a state, it is early. The per-pod token bucket cannot do this; a lease row in the
  database does, and works through a transaction pooler (a session advisory lock would not). New closed
  `code` `import_in_progress`.
- **Privacy:** no bodies, titles, notes or values in logs, metrics or `message`s (D114). The import is
  health data the user already holds, stored under the existing consent and processors; no new
  processor. A line in the privacy text that training data from other apps can be imported is the user's
  call (a text change moves `PRIVACY_POLICY_VERSION` in the same PR).

## D130 — Small answers that change behaviour (T8, T11, T12)

- **T8:** `POST /v1/plans/{id}/enroll` takes an optional `{started_at?, current_week?, current_day_index?}`.
  With a field set, an active or paused enrolment of that plan is moved in place (`200`); a new one starts
  at the position (`201`). The target day must exist (`422` otherwise); no body is today's behaviour.
- **T11:** a `bodyweight` plan target's `target_value` is `null` or an added load of 0–500 kg. The server
  stores it as sent and never uses it (`target_kg` stays `null`); the doc said `null` only. The 0–500
  range is checked now (it was not), as for `kg`.
- **T12:** `POST /v1/exercises` with an archived custom exercise's id un-archives it. That is what the
  code does (the update writes `archived = false`); documented and pinned with a test.

## D131 — One transaction per import item, not savepoints in one (TI-2)

- **Decision:** `ImportPlan` and `ImportSession` each run in their own transaction (`pgx.BeginFunc`), and
  a deadlock or serialization failure (`40001`, `40P01`) is retried once in a fresh one. A rejection is
  an error that rolls the item back (`importReject`), so a rejected item leaves no row, and the next item
  is unaffected. The queue rows of an item's day are written in the item's transaction (D128).
- **Why not savepoints in one request transaction** (same semantics, as D124 allowed): (1) the item's
  locks (`pg_advisory_xact_lock` on the session, `FOR UPDATE` on its row and its plan) would be held until
  the end of a request that may run 50 s, so a live save of any session in the file would wait that long;
  (2) one open transaction pins the connection and the snapshot (vacuum cannot clean up behind it) for
  the whole request, on a pooler that gives a small number of server connections to all pods; (3) a
  connection that dies at item 40 would lose items 1-39, which D124 says stay stored and the retry
  would have to redo; (4) a failed statement inside a savepoint leaves its dead tuples either way, so
  there is no storage argument for one transaction. The cost is one commit per item (at most 50 plus
  5 plans); measured locally a 50-session, 2 500-set request takes 1.9 s (create), 1.3 s (resend).
  On Supabase expect about a dozen round trips per item, so a few seconds, far inside the 50 s.
- **Idempotent by id:** `(user_id, id)` is the key, `lockSession` serialises with a live `PUT` of the same
  id, `unchanged` writes nothing (checked with `xmin` in the tests).
- **Rejections the store decides:** `id_taken` (another origin, or an exercise or set id of another
  session), `unknown_exercise`, `unknown_plan_reference`, `newer_on_server`. A value Postgres refuses
  (class 22, not-null, check) is `invalid` for that item (it fails the same way next time); anything else
  (connection, timeout, a foreign-key violation from a concurrent delete, a deadlock after the retry) is
  returned as an error, which the handler turns into the `503` that stops the request.
- **The comparisons are not in the store:** `SameSession`, `SamePlan` and `ImportConflict` are
  `internal/train`'s pure rules (design §3); the store takes them as `ImportRules`
  (`Store.WithImportRules`) and refuses to run without them (`ErrImportRules`). Its tests use
  stand-ins.

## D132 — The import lease is a column on `users`, fenced by its own value (TI-2)

- **Decision:** `AcquireImportLease` is one statement: `UPDATE users SET import_lease_until = now() +
  ttl WHERE id = $1 AND (import_lease_until IS NULL OR import_lease_until < now()) RETURNING
  import_lease_until`. No row: busy (or `ErrNotFound` when the account does not exist). TTL 70 s
  (`ImportLeaseTTL`; 120 s before the review of PR #59, D141). The database's clock decides, so the pods need no clock agreement; no session state
  is involved, so it works through Supavisor's transaction pooler where a session advisory lock does not.
- **Release is fenced:** `UPDATE users SET import_lease_until = NULL WHERE id = $1 AND import_lease_until =
  <the value we set>`. An import that overran its lease and finishes after another took it cannot free the
  other's lease. The returned `release` runs on `context.WithoutCancel` with its own 5 s, because the
  request's context is usually the thing that ended. A failed release is ignored: the lease expires.
- **Why the column and not a `train_import_leases` table:** no new table means no new deletion, export,
  retention and RLS surface (the column dies with the `users` row); the update is HOT (the column is
  not indexed) so it creates no index churn; the two writes per import are negligible next to the import.
  The lease row lock contends with other updates of the same `users` row only for the statement's
  duration.
- **Limit:** a pod that dies mid-import (a rollout) blocks that user's next import for up to 70 s (the
  client gets `429 import_in_progress`, `Retry-After: 10`, and retries). The lease is not renewed: the
  request is bounded by 50 s, the finish included, and its release has 5 s more, so 70 s cannot run out
  while it works.

## D133 — Migration 0028 is additive, NOT VALID, and leaves one constraint unvalidated (TI-2)

- **Decision:** `0028_train_import.sql` adds `sessions.origin` (`NOT NULL DEFAULT 'app'`, constant default:
  no rewrite on Postgres 11+) and `import_source`, `session_sets.assist_kg`, `users.import_lease_until`,
  the `train.import` flag row (enabled, 0 %), and two grants: `INSERT, UPDATE` on `score_queue` to
  `ryft_api` and `SELECT (origin)` on `sessions` to `ryft_notify`. Nothing is dropped or renamed, so the
  images before the migration run against the new schema; rollback is re-pinning them.
- **Locks:** the migrator runs a file in one transaction under the 5 s `lock_timeout` (D116, repeated
  in the file as 0027 does), so the `ACCESS EXCLUSIVE` of `ADD COLUMN` is held to the commit and a
  `VALIDATE` in the same file scans under it. Therefore every `CHECK` is added `NOT VALID` (catalog only;
  still enforced for new and updated rows), the small `sessions` table is validated in the file (all rows
  are `'app'`), and `session_sets_assist_kg_check` is **left `NOT VALID`**: `session_sets` is the largest
  train table and every existing row is `NULL`, which passes. `CHECK` inline on `ADD COLUMN` would have
  scanned it. A test proves 0028 gives up on a held `sessions` table after 5 s and leaves nothing behind.
- **Optional, not required:** `ALTER TABLE session_sets VALIDATE CONSTRAINT session_sets_assist_kg_check;`
  takes only `SHARE UPDATE EXCLUSIVE` (writes continue) and may be run from the SQL editor in a quiet
  minute; it only flips `convalidated`. The planner does not use the constraint.
- **No index:** the lookups are by `(user_id, id)`, `sessions_user_started` and
  `session_exercises_exercise`. `EXPLAIN (ANALYZE, BUFFERS)` of the dependent-days query on a user with
  1 500 sessions (6 years) among 37 500 sessions and 750 000 sets: 6 ms for the 400-day window (273
  sessions, bitmap scans on `sessions_user_started` and `session_exercises_exercise`, hash semi join),
  1.4 ms with no window cut. Nothing lists by `origin`; no index on it.
- **Deletion, export, retention:** no new table. `DELETE /v1/me` and the merge cover the columns because
  they live on rows both already handle (the merge copies columns generically); `delete_test` and
  `merge_test` now hold an imported session, an assisted set, a record, an imported plan and a held lease.
  Export is built from `GET /v1/sessions*`, which carry the new fields. No retention changes.

## D134 — Assisted sets: the support comes off the moved weight; they hold no record (TI-4, open point 1)

- **Why (2026-10-26):** D127 stored `assist_kg` and left its meaning to scoring; until now an
  assisted pull-up counted as an unassisted one, overstating its volume and, worse, giving its
  reps the `max_reps` record. The import makes these sets common (assistance machines and bands
  are a standard entry in training apps).
- **Decision:** a `bodyweight` set's weight is `max(0, body weight × bodyweight_factor + added −
  assist_kg)`: the support acts on the moving body, so it comes off kilogram for kilogram. Volume
  and muscular load follow with no special case (`reps × (weight / e1RM)²` is relative to the
  athlete). An assisted set counts towards the e1RM reference with that weight (a user who only
  does assisted pull-ups needs one; an unassisted set outweighs it), gives no e1RM chart point
  (as every unloaded bodyweight set) and **holds no record**. `assist_kg` null or 0 is exactly
  the old model; a weight exercise's `assist_kg` (refused by validation) is ignored. Calibration
  in `SCORING.md` → Assisted sets (3 × 8 with 30 kg: TRIMP 3.9 alone, 1.8 a week after 5
  unassisted reps; volume 1200 instead of 1920 kg).
- **Not chosen:** `(body weight − assist) × factor` (the support does not act on the part of the
  body that stays put); a `min_assist` record (a new kind in a closed enum, for one exercise
  family); leaving assisted sets out of the e1RM reference (an assisted-only exercise would have
  no load at all).
- **Consequences:** model **2026.10.2** with D135 and D138. Nothing stored before migration 0028
  has an `assist_kg`, so D134 alone moves no stored number; the bump is D135's. The built-in
  `assisted-dip` is a `weight` machine exercise whose number the machine shows as support, so a
  higher number there is *less* work: the app maps an imported assisted dip or pull-up to `dip` /
  `pull-up` with `assist_kg`. Re-modelling `assisted-dip` itself (load type, a data migration of
  its logged sets) is a separate change with the app.

## D135 — The e1RM reference is the last 90 days; an import moves the days that depend on it (TI-4, open point 4)

- **Why (2026-10-26):** D59 measured every set against the best e1RM ever logged. With RYFT's own
  few weeks of history that was the recent best. An import brings years: a lifter whose squat
  peaked two years ago would see every later squat session's load drop by about half (5 × 5 at
  100 kg: strain 6.9 → 3.9) until the old peak is beaten. Strength fades within weeks to months
  without training (Mujika & Padilla 2000; Bosquet et al. 2013), so an old best is not today's
  capacity. Open point 4 asked whether queueing later sessions' days (D128) is right and enough.
- **Decision:**
  - The reference is the best e1RM over the completed working sets in the **90 days** before the
    session's history ends, its own sets always included (`E1RMWindow`, `E1RMsAsOf`). The history
    ends at `ended_at` or at the session's last completed set, whichever is later
    (`HistoryUntil`; D138). Records stay all-time. `pct_1rm` targets use the same 90-day e1RM (none
    without a set in the window), so a plan never prescribes 80 % of a max from long ago.
  - Queueing the dependent days is right: a stored load must equal the rule applied to the stored
    history, or it moves later at an unexplained time (a rescore, an edit). "Stored load is final"
    would make the number depend on the order data arrived in. It was **not enough**: a later
    session without its own `bodyweight_kg` takes the last one logged before it, which an imported
    session can now be. The scope is `scoring.DependentScope` (`ScopeOf` the created and updated
    sessions plus the versions they replaced; `Covers`): later sessions sharing an exercise that
    start before the newest changed session's end + 90 days, or later sessions without a body
    weight that hold a bodyweight exercise, after the oldest changed session with one. The store's
    query may return a superset.
- **Not chosen:** a decay (a weighted best: opaque, one more constant to fit, no published curve to
  take it from); 180 or 365 days (an old peak still halves loads for that long); a window on the
  records (they are records); "stored load is final once scored".
- **Consequences:** model **2026.10.2**; `scripts/rescore_all.sh` after the deploy. In the beta it
  moves only sessions with sets more than 90 days before them (none expected: the beta began on
  2026-10-20) and sessions with a set after `ended_at`. The dependent days of an import end 90
  days after its newest session instead of reaching today. Both follow-ups ship in the same
  release (TI-6): `store.DependentDays` takes the scope's fields (the 90-day bound and the
  body-weight clause; a test compares it with `Covers`), and the api's `pct_1rm` target calls
  `E1RMsAsOf(…, now, uuid.Nil)` (`null` without a set in the window).

## D136 — Imported records stay silent, also the newest one (TI-4, open point 2)

- **Decision:** no `pr` card and no push for a record held by an imported session, however recent;
  no "newest imported record" card. `store.PRsSince` leaves them out (TI-2), so the rule needs no
  column and no state. They remain records everywhere else.
- **Why:** an imported record is history the user already saw in the other app, not news; and an
  import arrives in batches (≤ 50 sessions), so a record shown after one batch can move to an
  older session in the next, which is a card that contradicts itself within a minute. A "once"
  card needs a stored "shown" mark, for a summary the app's import screen can give from the file
  it parsed.
- **Consequences:** an import can take a record (and its card) away from a session logged in
  RYFT; that is correct. Pushes are already impossible (no `session.scored` for an import, D125).

## D137 — Days with only imported sessions are logged-session days; nothing more feeds on them (TI-4, open point 3)

- **Decision:** such a day is scored like a day with only a logged session: strain from the muscular
  load alone (a floor), `strength_min`, `volume_kg`, a `ryft-session` workout, no recovery, no
  readiness, state `calibrating`. Imported strain feeds what a logged session's feeds: the next
  day's sleep need and readiness penalty, `strength_week`, the learned sleep baseline's qualifier,
  and `calibrating_reason`'s `W`. There is no strain baseline or rolling strain load in the model
  to feed; HRV, resting-HR and breathing baselines cannot be crowded (one row per day; imported
  days are days without a night). Sessions older than the 400-day window stay stored, not scored.
- **Why:** they are the user's training, and the inputs that read strain are about training, not
  about the sensor. Treating them differently would make a day's numbers depend on which app the
  set was typed into.
- **Not chosen:** keeping import-only days out of `W` (it needs a per-day origin in `daily_scores`
  for a reason that is then true of the account anyway: the first synced day after a long import
  can say `no_hrv`, and a first night with HRV is still `short_history`); de-duplicating a
  session logged both in RYFT and in the file (both count today, strain 11 twice is 16): the app's
  import skips a file workout that overlaps a RYFT session and says so; a scoring rule follows
  only if the beta shows such pairs.
- **Consequences:** the walk after an import crosses every stored row from the oldest imported day
  on (≤ 400 days and the dependent days, seconds to a minute per request). A future rolling strain
  load (acute/chronic) must decide how days without heart rate count before it uses them.

## D138 — An assumed duration needs no contract flag; the load no longer reads `ended_at` (TI-4, open point 5)

- **Decision:** no flag now. Strain, muscular load, volume, e1RM and records do not depend on a
  session's duration: a set's load comes from its reps and weight, and the history a session is
  measured against ends at its last set when that is after `ended_at` (`HistoryUntil`, part of
  model 2026.10.2; before, a top set stamped after an assumed end was cut off its own session's
  e1RM: 30.2 instead of 28.1 in the calibration). The assumed 60 minutes show only as minutes
  (`strength_min` and its trend, `strength_week.minutes`, `duration_min`) and in the session's
  workout window (matching a HealthKit workout by half an overlap; the created workout's span).
- **Why:** a flag would buy a `null` instead of 60 in a display total and its trend; that is worth
  a contract field only if many files lack durations, which only the app can measure.
- **Consequences:** the app derives `ended_at` from the last set's time when the file has set times,
  keeps sets within `[started_at, ended_at]`, and reports how often it assumes. If it is most
  imports, an optional `duration_assumed` on the import's session lets scoring leave those minutes
  out.

## D140 — The import handler's own calls: order, budget, a resumed request's dependent days (TI-3)

(D139 is unused: D134–D139 were set aside for the scoring branch, which needed D134–D138.)

- **Consent before the body.** API.md says both gates are checked "before anything in the body is
  read"; design §4 listed the decode first. The contract wins: `gate.Consent` runs first (a refused
  upload costs no 1 MiB parse, as in ingest), so a malformed body without consent is a `403`, not a `400`.
- **One consent rule, `internal/gate`.** Ingest's `admitted`, the api's invite gate, `GET /v1/me/sync`'s
  `gate` and the import share `gate.Consented` / `gate.Apply` (design §4 offered `internal/beta` or
  `httpx`; a small package keeps `httpx` free of `config` and `model`). Behaviour of the existing routes
  is unchanged, `ryft_gate_refusals_total` included.
- **The finish fits inside the 50 s.** The items run on a context that ends 10 s before the request's
  deadline; the finish (records, queue, event) then has its own 10 s on `context.WithoutCancel`. So the
  answer, `503 "request timed out"` included, goes out by 50 s, inside the server's 60 s write timeout,
  instead of a finish that could overrun it and cut the connection.
- **A resumed request finds the dependent days too.** Design §7 takes `DependentDays` from the created and
  updated sessions only. After an interrupted attempt the retry's items are all `unchanged`, so the days
  of the user's later sessions (whose load depends on the imported e1RM history) would never be queued.
  An `unchanged` session whose day is still pending (`PendingAmong`) counts like a changed one: it
  joins the sessions `scoring.ScopeOf` gets (D135: the created and updated ones and the versions
  they replaced, `ImportOutcome.Replaced`). Cost: a few more days rescored when a sync's pending day
  happens to be an imported session's; harmless.
- **Smaller calls.** A plan or a session without an id is that item's `invalid`, not a whole-request
  `422`; the duplicate check skips the nil id. `train.Problem` gets no `Code`: the store's rejections
  carry their codes (`importReject`, D131) and every `Problem` from `internal/train` is `invalid`.
  `ryft_train_imports_total` adds `result="invalid"` (whole-request refusals after authentication) to
  the design's `ok`, `busy`, `timeout`, `error`; a client that went away counts as `timeout`. A database
  failure is `503 "the database is unavailable; send the same request again"` with `Retry-After: 5`,
  logged as httpx's `request failed`. The lease is given back before the answer is written, so the app's
  next request does not meet its own lease. `assist_kg` on a set of an exercise that is not `bodyweight`
  is `422` / `invalid` for any value, `0` included (API.md's wording); `null` passes.
- **Enrolment (T8).** With only `started_at` the stored or default position is kept and not checked
  against the plan's days; the day lookup (`CurrentPlanDay`) runs when `current_week` or
  `current_day_index` is given, on the resulting position, inside `Enroll`'s transaction, so a refused
  position also leaves the other plan's enrolment active.

## D141 — The import's review round: the app's edits win, ids per account, the server's own checks (PR #59)

- **Edits win, for sessions and plans (B1).** `sessions.imported_at` and `plans.imported_at` (migration
  0028, not yet applied anywhere, so edited in place) are set with `updated_at` by the import's write, in the
  same statement. `updated_at` **different from** `imported_at` (a `PUT` of any field, a completion,
  archiving a plan) or no `imported_at` (a plan the app made under that id) is `newer_on_server`: a
  resend never overwrites it. Not "later": a `PUT` whose transaction began just before the import's
  commits an earlier `now()` after it, which "later" would read as untouched (the final review's
  probe pins that ordering). Any save counts, even one back to the imported content
  (`train.ImportConflict`, `train.PlanConflict`, pure). Scoring's load write does not touch
  `updated_at`, so being scored is no edit. Decided for plans as well: an imported plan edited or archived in
  the app is the user's.
- **Ids per account (B2).** Plan ids are global (session ids are per account), so the app derives every id
  under `UUIDv5(import namespace, user id)`; the same file in two accounts gives two plans. `id_taken` keeps
  one message whoever holds the id (a built-in, another plan, another account).
- **The server checks what the app does (S1-S4).** Time bounds per session (≤ 24 h long, ending ≤ 24 h
  ahead, sets within an hour of it, `updated_at` ≤ 24 h ahead) as the item's `invalid`. Its own rate class,
  bursts of 5, then one every 5 s. Consent `warn` acts as `on` on this route: every app build that calls it
  has the consent screen. The flag `train.import` is evaluated after the gates (`403 import_not_enabled`,
  a new additive code; `ryft_train_imports_total{result="disabled"}`), so a kill switch does not depend on
  the app's cached config.
- **Set caps (N1), my call:** at most 300 sets in a session (that item's `invalid`, like the other
  per-session limits) and 2 500 in a request (a whole-request `422`, like the counts: it is a property of
  the batch, and the app splits it).
- **Finish order (SF1):** the days and their event are queued first, the records after, so a slow records
  step cannot strand stored days without a queue row; its `503` is repaired by the resend.
- **Smaller:** lease 70 s (above the 50 s budget plus the 5 s release, so a rollout leaves no long `429`);
  `score_queue` grants for `ryft_api` per column (`INSERT (user_id, day, queued_at, scored_at)`, `UPDATE
  (queued_at, scored_at)`); 0028 takes `users` first, the services' order; queued days are upserted sorted;
  no `source` in the log line (it says which other app the user trains with); `ImportKind` decodes unknown
  kinds as `.unknown` in the Swift mirror.
- **Not changed, documented:** `expected_within_sec` is the p95 over every `score_queue` row of the last 6
  hours, imports included, so a large import raises the estimate for a while for everyone (one queue, one
  scoring consumer: that is what a sync then waits for too). Keeping import rows out needs a reason column;
  not worth a schema change now.
- **Open points** (follow-ups, not in PR #59):
  - *A merge and a re-import duplicate history.* The app derives import ids from the account id, so after
    an operator's merge (D90) an import of the same file into the kept account stores it again under
    other ids. Documented for the app (API.md) and the operator (OPERATIONS → Two accounts). The fix is a
    server-held `import_namespace` on `GET /v1/me` that the app derives from and a merge carries over to
    the kept account.
  - A sweeper for `score_queue` rows left pending by an item whose request died before its finish (no
    event names those days until the app resends; `GET /v1/me/sync` shows them pending meanwhile); the
    api's shutdown drain (10 s) against an import's 50 s budget, which a rollout can cut (the lease then
    expires after 70 s); a per-account secret namespace instead of the account id.

## D142 — Mail for ryftapp.de is Google Workspace; its records live in Terraform

- **Chosen by the user: Google Workspace.** AWS WorkMail was ruled out: closed to new customers since
  2026-04-30, end of life 2027-03-31, and the platform role has no `workmail:*`. The data-processing and
  transfer lines of the privacy texts (Google Workspace, Cloud Data Processing Addendum, DPF + SCCs) are the
  user's own wording.
- **Records in `infra/aws/dns`**, next to the CAA records: MX `1 smtp.google.com`; the apex TXT as **two
  values** (the `google-site-verification=…` string and `v=spf1 include:_spf.google.com ~all`; the hand-made
  record had both inside one quoted string, which resolvers read as one broken value); DKIM TXT at
  `google._domainkey`, split into strings of at most 255 characters (Route 53's limit) by the record, joined as `chunk1" "chunk2` with **no outer quotes** (the AWS provider adds them; wrapping the value too failed the first apply with `InvalidCharacterString`);
  `_dmarc` TXT. The records were created by hand first, so they are **imported**, not recreated.
- **The DKIM value is a variable without a default** (`dkim_record`): the selector's key is the user's
  to rotate, and a default I could not read from the live record would plan a change to a working key.
- **SPF `~all` (soft fail)** as set up; tighten to `-all` with DMARC. **DMARC `adkim=s; aspf=s`** (strict):
  the only sender is Workspace on `ryftapp.de` itself, so strict costs nothing and a spoof from a subdomain
  fails; relax to `r` if a sub-domain sender is ever added.
- **DMARC ramp:** `p=none` with `rua=mailto:support@ryftapp.de` now; after 2–4 weeks of clean aggregate
  reports `p=quarantine` (the `dmarc` variable), then, if still clean, `p=reject`.
- **TTL 3600** on all of them (as the CAA records); lower to 300 for the day of a DKIM rotation.

## D143 — The minimum age is 16 (amends D81's range)

- **Chosen by the user** for the public beta: `scoring.MinAge = 16` (was 13). `PATCH /v1/me` accepts
  `birth_year` from 1920 to the current year − 16 and answers `422` otherwise. The range is one pure function,
  `scoring.ValidBirthYear`, with a boundary test (year − 16 accepted, year − 15 rejected).
- **Stored birth years are not touched.** No migration, no clearing: a value saved while the limit was 13 stays,
  and so does the `max_hr` derived from it. Only a new `PATCH` is checked. The few TestFlight accounts with
  such a value are friends and testers; rewriting a health-adjacent field silently would be the worse surprise.
- The privacy texts (2026-10-26 on) say 16 in the same place; the API contract has a changelog entry.

## D144 — HealthKit ids are deletion handles; the natural key stays the identity

- **`hk_id` (nullable uuid) on `samples` and `sleep_segments`, unique per user where set** (partial index, its
  own migration 0030; 0029 adds the columns). A record that arrives with an `id` first **adopts** the stored row with
  its natural key (this backfills rows sent before the app had ids, and follows a source that re-writes a record
  under a new UUID), then inserts target-less with `ON CONFLICT DO NOTHING`: no unique index can ever fail a sync.
  An id already held by another row (a renamed source) is a `duplicate`.
- **Why not the id as the identity:** Garmin re-writes a sample under a new UUID and deletes the old one. If the
  first UUID won, that deletion would remove a record Health still has. Latest upload owns the id.
- **Accepted risks:** two live HealthKit objects with one natural key leave one row whose id is the last uploaded,
  so deleting that object removes the row while the other copy exists until the next upload restores it; a second
  device uploading an old object after the rewrite flips the row back. Both heal on the next sync of the record.
- Workouts keep the HealthKit UUID as their `id`. Merge (D90) moves a row unless the target holds its `hk_id`.
- Merge runs as `ryft_api`, which may update `user_id` of the raw tables and nothing else (0024), so the merge
  does not copy an `hk_id` onto the kept row. Where both accounts hold the same natural key, to's row is kept as
  it is and the dropped row's id is lost; a later deletion of that id finds nothing (`unknown_id`) and the record
  stays until the next sync re-uploads it under its id. The guard on the moves (the id is not already held by
  to) is what prevents the unique violation. No grant was widened for this.

## D145 — A sync's deletions, queued days and event commit in one transaction, under a per-user lock

- Upserts first, then one apply transaction under `pg_advisory_xact_lock(7419005, hashtext(user))` (a class of its
  own; 7419004 is the plan-enrolment lock): deletes, the touched days into `score_queue`, the outbox event.
  Everything is scoped to the token's user; a foreign id and a missing id both count as `unknown_id`, so ids
  cannot be probed. A failed apply is a `503` with `Retry-After` and a re-send is harmless (before, a queue
  failure was swallowed).
- **`ryft_ingest` gets `DELETE`** on `samples`, `sleep_segments` and `workouts` (0029). `ryft-session` workouts
  are refused in the SQL and, on Supabase, by a restrictive RLS policy; the workouts upsert no longer overwrites
  such a row. Deleting a Train session's workout is the detach: scoring re-creates the row under a new id.
- **Accepted, security review:** a compromised ingest pod can now erase raw rows, not only overwrite them; the
  feature needs the grant and Supabase's backups cover it. No privacy-text change (a pseudonymous technical id
  for the existing purpose; deletions shorten retention). The device id in the `sync` log line predates this and
  is not named in the text; for the next privacy revision.
- **One-way door:** after an app build sends `deleted` or `id`, ingest cannot be rolled back past this change
  (OPERATIONS → Deploy and roll back).

## D146 — The same-source fold lives in ingest, not scoring

- **Rule:** two workouts of one user with the same `source` (the name; `workouts` stores no bundle id, so the
  brief's bundle-id key is not available), the same `activity`, `|Δstart| ≤ 120 s` and `|Δend| ≤ 120 s`, **and an
  overlap of at least 50 % of the shorter one** are one workout (connected components, so a chain of copies is
  one). The overlap clause is the code review's: without it, six 45-second interval workouts a minute apart, which
  never overlap, folded to one and five were deleted for good. Real copies overlap about 100 %. Keep the highest `created_at` (the most recent
  upload, which the upsert never changes), ties to the higher id; delete the rest; `ryft-session` rows are never
  folded. `session_id` is not moved: the fold deletes and queues the days, and the re-score re-attaches the session
  to the kept workout, the same path a deletion takes. The rule is a pure function (`scoring/workoutdup`, which
  imports only `model`, so the store and ingest use it without a cycle).
- **Where:** in the sync's apply transaction (D145's lock, so two syncs that each insert a copy converge on one),
  and as `ingest fold-workouts [-user <id> | -all] [-dry-run]`. Not in scoring: its RLS allows deleting only `ryft-session`
  workouts (0011), so a scoring subcommand would have deleted nothing in production while its dry-run listed the
  folds. Ingest is the one writer of raw rows and has `DELETE` since 0029.
- Folded ids answer `404`, are not counted in `SyncResponse.deleted`, and a later deletion of one is `unknown_id`.
  A fold cannot be undone by the platform. The brief's plan to save the rows to a CSV was dropped on the security
  review: it puts health data on an operator's laptop outside the 7-day retention the privacy text promises, and
  the dry-run's ids can differ from what a later run deletes. The real run prints what it deleted (ids and days, no
  health values); recovery is Supabase's own 7-day backup. A folded copy overlapped the kept one and started and
  ended within two minutes of it, so what is lost is a near-identical record.
- **The subcommand is guarded:** unexpected positional arguments exit 2 (a mistyped `-dry-run` once meant a real
  run over every user), the destructive run over all users needs `-all`, and users without consent are skipped, as
  `rescore` does. It is a one-off process and serves no metrics, so only syncs' folds show on
  `ryft_workouts_folded_total{reason="same_source"}`.
- **Cost caps:** at most `MaxWorkouts` workouts per request (`422`), the fold is skipped above a row count in scope
  (`ryft_workouts_fold_skipped_total`), and the clustering checks its context.
- **Accepted risk, ties:** copies that arrive new in one request share a `created_at` (one transaction), so the
  higher id is kept. If Health later deletes exactly that object while still holding the other, the next sync's
  deletion removes the last row and the other copy returns with the next upload of it. This needs both copies
  alive in Health at the same anchor, which a rewriting source does not do.
- **Known, not changed:** a client can still upload a workout with `source: "ryft-session"`; it is the user's own
  data, such a row is never folded, hidden or deletable through sync.

## D147 — `duplicate_of` is a scoring output without a foreign key

- **Rule (the user's decision):** different `source`, the same `activity` (or either is `other`), and an overlap
  of at least 80 % of the shorter workout. The primary is the one with at least 2 heart-rate samples **from its own
  source** inside its window (the window itself is by time over every source, so "has heart rate in its window"
  decides nothing for overlapping workouts), then the longer, then the lower id. **Decided by the user on the
  code review (U3b): a workout with a specific activity ranks above one recorded as `other`, before heart rate and
  length.** `other` still matches as a duplicate but can only hide behind a specific one. Otherwise a longer Garmin
  `other` hid the Watch's real strength workout, the one that carries the Train session.
- **Greedy primary, not connected components (scoring-scientist's refinement, accepted):** the best-ranked workout
  becomes the primary and hides only the workouts that overlap it directly; then the next best, and so on. There
  are no chains. With plain components a Watch run split in two halves would hide the second half behind a Garmin
  recording it does not overlap whenever the Garmin has no own-source heart rate.
- **No hard deletion:** the duplicate is hidden, not deleted (`GET /v1/workouts/{id}` still answers 200 for it).
  It is recomputed on every scoring of the day, which heals late heart rate and a deleted primary; until then a
  primary deleted through sync shows its duplicate at once, because a duplicate is hidden only while its primary
  exists **and is itself visible** (two days' passes can disagree around midnight, and a chain must never hide a
  run completely). `GET /v1/workouts?include_hidden=true` returns the hidden ones with `duplicate_of`, so the
  in-app export stays complete (privacy text §7). `ryft-session` workouts are never hidden. Day strain is unchanged: it uses the de-duplicated heart rate.
- **No FK:** merge moves workouts by `UPDATE user_id`, and a self-reference `(user_id, duplicate_of)` would fail
  when a primary moves and its duplicate stays. Scoring alone writes the column (`UPDATE (duplicate_of)` for
  `ryft_scoring`, 0031). `ryft_ingest` holds table-level `UPDATE` on `workouts` (0009) and so technically could;
  that cannot be narrowed additively, so a test fails if ingest code ever names the column.
- **Cost and reach:** above 200 workouts near a day, scoring skips the cross-source decision for that day (it logs
  the count only and clears the day's `duplicate_of`); one heart-rate query serves every matched workout. Scoring
  reads from 36 h before the window, so a workout up to 48 h long that started earlier is seen whole.
- **Model 2026.10.3 ships with this PR** (not with the coverage PR): CI promotes every merge, so the stored numbers
  this can move (`details.workouts`, which workout carries a session's link, muscular load and strain, and the new
  `duplicate_of`) must not change under the old version. The changelog entry has an empty `affects` (no score
  metric moves; `GET /v1/model` documents that it may be empty). The coverage PR bumps again; one
  `scripts/rescore_all.sh` after the last of the two deploys covers both.

## D148 — Go coverage: a relative gate on internal/, no floor

The `test` job writes a coverage profile (still `-race`), prints a per-package table in the job summary and uploads
it as the `coverage` artifact. On a pull request `coverage-gate` fails when the `internal/` total is more than
1.0 percentage point below main's (`scripts/coverage.sh`, tests in `scripts/tests/coverage_test.sh`).

- **No absolute threshold.** A floor would pin today's gaps (store, amqpbus and db only count where Postgres and
  RabbitMQ run) and invite padding tests. The gate only stops a drop. **Honestly:** a drop of up to 1 point per PR
  passes, so many PRs in a row can still slide coverage down; the run summary on main shows the number, and
  `docs/STATUS.md` records it. If that happens, lower `MAX_DROP` or add a floor then.
- **Baseline = the newest successful `push` run of `ci.yml` on main** (run by this repository), then that run's own
  `coverage` artifact. Not the merge base of the PR: that would need the artifact of an arbitrary old commit, which
  is often expired or never built. The cost: a PR is compared with main's tip, so a PR behind main can look worse
  or better than it is; rebase before judging a borderline result.
- **Only `internal/` counts** (statement-weighted). `cmd/` is thin wiring and is in the table, not in the number.
  The module path is read from `backend/go.mod`; a profile without any `internal/` statement fails the report
  (exit 2) instead of reading as 0 %.
- **Infrastructure errors pass with a warning.** No successful run or no artifact yet: the gate passes and says so.
  An API error, a failed download or an unreadable `total.txt`: it passes with `::warning`, and the reason is in
  the log and the summary. A gate that fails on an artifact outage would block unrelated merges; the upload step is
  `continue-on-error` for the same reason (it must not hold back `images` on main). Malformed numbers in the
  current total or `MAX_DROP` fail (exit 2); a malformed baseline is dropped with the warning.
- **No override** besides editing `MAX_DROP` in the PR's own `ci.yml` (visible in the diff and reviewed). The
  `test` job has `actions: read` at job level only, to list and download main's artifact; no secret.

## D149 — Scoring golden files: what they pin, how they move, what they leave out

`internal/scoring/testdata/golden` holds six synthetic users × 30 days (2026-10-05 .. 2026-11-03, both autumn DST
changes) as everything scoring stores: every `daily_scores` column, the `workouts` and `sessions` rows, and what each
sync's `ApplySync` returned (the days it queued, the copies the fold removed; SCORING.md → Model version).
`TestGoldenScores` regenerates them from a fixed seed through the store calls ingest and the api make and the real
Engine, and fails with the changed fields grouped by field.

- **Numbers rounded to 1e-6, printed shortest.** Postgres renders floats with `extra_float_digits = 1` (shortest
  exact), but a last-bit difference between arm64 and amd64 (fused multiply-add, `math` on different CPUs) would
  otherwise fail CI for a refactor that moved nothing. No stored score is shown with more than one decimal, so 1e-6
  hides nothing a user could see; a real change moves a number by far more. Ids are replaced by readable labels
  (`workout Garmin Connect 2026-10-18T00:01`), so the files never look like secrets to the scanner and a diff says
  which workout moved.
- **The update guard.** `make golden-update` (mode `1`) refuses while `ModelVersion` is the manifest's, unless the
  generator's inputs changed; then only for those users, and every other user may only gain fields or rows. The
  inputs' digest is a SHA-256 over canonical `field=value` lines of what the generator sets (not the JSON of the
  model structs), so a new model field the generator leaves zero does not reopen every user. `GOLDEN_MODE=additive`
  takes new fields and rows only; `GOLDEN_MODE=init` makes the first set and nothing else. Every update starts from
  the committed manifest (on disk = `HEAD`'s), so two updates in a row cannot stack a model change behind a
  generator change. An update refuses a database host that is not loopback or a socket unless
  `GOLDEN_ALLOW_REMOTE_DB=1`: the run creates a database and the service roles on that server.
- **The digests are checked, not trusted.** `TestGoldenManifest` (no database, always runs) recomputes every user's
  input digest from the generator as it is and requires exactly one manifest entry per user, and recomputes the field
  digest from the files. Before that, a regeneration with a generator edit that was then reverted (or a digest edited
  by hand) left a moved digest that let any value change pass without a `ModelVersion` bump; that gap is closed.
- **`scripts/golden_guard.sh <base>`** re-checks the rule on a pull request against the merge base: a changed
  `user-*.json` needs a `ModelVersion` bump (the manifest's `model_version` at both refs, which `TestGoldenManifest`
  ties to `version.go`), a moved input digest for that user, or a moved field digest (additive); a file kept without
  its digest fails. It exits 2 when it cannot check (no `jq`, the base is not a commit here, no merge base in a
  shallow checkout). Manifest values and paths are printed only in their expected form (digits, `YEAR.MONTH.N`,
  `user-<name>`), never raw: a `::` in a printed string would be a workflow command. CI runs it as the `golden-guard` job
  (pull requests only, whole history, path-filtered, in `ci-ok`'s needs). **Honestly:** the field digest is one value for all files, so a PR that adds a column lets
  every user file change in the script's eyes; the Go guard's additive mode is what stops a moved value there, and
  review does the rest. A deleted user file (a rename counts as a deletion plus an addition) fails unless
  `ModelVersion` or the manifest's `users` list changed. The job runs the PR's own copy of the script, so it is a
  tripwire for accidental regenerations, not a security boundary: a PR that touches `scripts/golden_guard.sh`, the
  `golden` filter, the `golden-guard` job or `ci-ok.needs` says so in its description and gets that diff reviewed
  explicitly.
- **CI fails instead of skipping.** Locally the test skips without `RYFT_TEST_POSTGRES_URL`, as every engine test.
  With `GITHUB_ACTIONS=true` or an update mode it fails: a CI job that lost its Postgres must not read as green.
- **Superuser pool.** The run uses the test's admin pool (migrate, seed, then a `Store` on a superuser, or at least
  the tables' owner: RLS is not `FORCE`d, so either bypasses it), not the `ryft_scoring` role. The golden files pin
  numbers, not grants: the roles' privileges and RLS are `internal/db/roles_test.go`'s (`TestServiceRoleGrants`,
  `TestServiceRolesLogInAndPassRLS`), not this test's. A scoring query that needs a grant the role lacks would pass
  here.
- **Not covered.** HealthKit deletions (`Apply.Deleted`, and the days they queue) are not part of the generator; the
  ingest handler's `validate`, `screen` (its 400-day window reads the wall clock) and `touchedDays` run before the
  point the harness starts, so the apply gets no days and the pinned `syncs` hold the fold's days only.
  `train.ImportOrder` only decides the order an import stores its sessions in, which only `personal_records` depend
  on, and those are not pinned: a mutation that sorts the import newest first passes. Newest-first scoring is
  checked on the last ten days only (the whole month costs ~465 day passes a user). The generator is the coverage:
  a scenario it does not have is not pinned.
- **Not marked as generated.** `linguist-generated` would collapse the files in GitHub's diff view, but it needs a
  `.gitattributes`, which `scripts/check_bytes.sh` refuses by name (D115: a `working-tree-encoding` can turn text
  into a hidden line break). The files stay expanded; the failing test's grouped report, not the raw JSON diff, is
  what a reviewer reads first.

## D150 — A replayed dead letter is a redelivery; operator scripts name their cluster (amends D99, D112)

- **Amended by D218:** on Pub/Sub the marker is the attribute `ryft-replayed=true`, exactly `true`; anything else is
  ignored and logged. `scripts/dlq.sh` pulls from the hold subscription with `gcloud` and republishes to the original
  topic. The replay rule stays: only the keys the consumer handles, and only a letter whose key is its topic's. The
  `x-death` and `Ryft-*` handling below is RabbitMQ's and goes with it.
- **Why (2026-10-23):** `dlq.sh replay` stripped every header that said a letter had been handled
  before, so scoring took it as a first delivery and a re-score left half-done by the failed attempts
  stayed so (D112's open item). And while building the fix, an agent ran `dlq.sh` to read its usage:
  the script set up its cluster access before parsing the command, and kubectl's current context was
  production — two Secrets read, a port-forward opened, nothing written (reported to the user).
- **The marker:** `x-ryft-replayed`, boolean `true`, set by `dlq.sh` on every replayed letter;
  `amqpbus` marks the ctx with `events.WithRedelivery`. Not a faked `x-ryft-attempt` (the retry count:
  a replay would start in a later tier or dead-letter on its first failure). Strict: only the exact
  name with a boolean `true` counts; anything else is ignored and logged with its type, never its
  value. A replay gets all six attempts again and counts in the redeliveries metric.
- **What may be replayed:** per dead-letter queue only the keys its consumer is bound for (scoring:
  `ingested|session.completed`; notify: `scored|session.scored|refresh`), and only a letter whose
  type equals its key; anything else goes back unchanged and is named. A delivery from `ryft.events`
  is handled and filed by its routing key (topic permissions constrain it); a type that is neither
  empty nor that key is a bad event. So a forged type can't be laundered past the permissions by
  the operator's replay, nor reach another handler.
- **Letters the broker dead-lettered** (its delivery limit, or the consumer's own copy into the DLQ
  failed) carry no `Ryft-*` the consumer wrote, so a replay ignores any such header on a letter with an
  `x-death` entry for the consumer's own queue: the key is that entry's routing key, taken only when the
  entry's exchange is `ryft.events`, and the type must be empty or equal it. A letter that was retried and
  then dead-lettered by the broker has an entry from `ryft.requeue` with routing keys `[consumer]` (a
  retry's copy carries the queue's name); its key is its type, if that is a key the consumer is bound for
  (the consumer wrote it, checked against the routing key on the first delivery; only consumers may publish
  into the retry tiers). Anything else is "dead-lettered by the broker: check by hand", with what is wrong
  named; OPERATIONS has the manual publish. amqpbus drops `x-death`, its `x-first-death-*`/`x-last-death-*`,
  `Ryft-*` and `x-ryft-attempt` from a first delivery from `ryft.events`, because a publisher sets any
  header: a forged `x-death` would pick the key, and a forged attempt count of -1 crashed the consumer
  (`RetryTiers[-1]`) or, large, skipped the retries. `attemptOf` and `tierFor` clamp as a second line.
- **Residual:** a letter dead-lettered by an image from before this has `Ryft-Subject` = the type its
  publisher set, not the routing key it arrived with. That image also copied every header the publisher
  sent, so such a letter can carry a forged `x-death` entry for the consumer's queue too; the script then
  reads the key from the entry and requires the type to equal it, so the outcome is the same: a letter
  whose type, `Ryft-Subject` or entry say one bound key and nothing contradicts it is replayed under that
  key. ingest, which may publish only `ingested`, could have sent a `session.completed` under `ingested`
  with type `session.completed`, which the old image filed as `session.completed`. OPERATIONS asks for
  `show` or `purge` before the first replay after the rollout; the DLQ's 14-day TTL ends the window.
- **No letter lost:** each taken letter is written to its own files, put back on any failure or
  signal (an uninterruptible way out), or kept with its path printed (`dlq.sh put-back <dir>`);
  credentials sit in a mode-600 curl config, never in argv; bodies go from files.
- **Operator scripts name their cluster:** `dlq.sh`, `rescore_all.sh`, `trace.sh` and every Makefile
  target that reaches a cluster require `KUBE_CONTEXT` (checked against the kubeconfig, announced,
  passed as `--context` on every call; `scripts/lib/kube.sh`, `kube.mk` with `override`s and the
  guard in each call's own shell line, so `make -e`/`-i` can't skip it). `k8s-apply-local`,
  `k8s-delete-local` and a non-production `k8s-rabbitmq` refuse a context that looks like EKS (name,
  cluster ARN, server, token exec: a heuristic, not a proof; a context that reaches EKS by none of these
  signs is taken for a local one). `k8s-rabbitmq` takes exactly `deploy/rabbitmq` or the local overlay.
  A directory a failed replay kept records its source (context or broker URL) and `put-back` refuses
  another. Arguments are checked before any cluster access.
- **Consequences:** no `POST /v1/recompute` after a replay once scoring runs an image with this
  (OPERATIONS says so for the window before). A replay can cost up to six full catch-up re-scores per
  letter that keeps failing; OPERATIONS has the checklist (one letter first, 16 minutes, the alerts).
  Plain `kubectl` lines in the runbooks still use the
  current context: the user's kubeconfig default should not be production (STATUS).

## D151 — The kind run of the admission policies: what it found and what was decided (T12-d; amends D120 by a note)

- **Amended by D183:** the "Claim m disproved" bullet's consequence ("T12-e needs another binding-state signal") no
  longer holds: T12-e shipped with kube-state-metrics' native collector (#55).
- **Why (2026-10-26):** the policies were only ever evaluated offline (D120's CEL harness). The kind run
  (`scripts/admission_e2e.sh`, CI job `admission`, workflow `admission-e2e`) put them in front of a real
  API server, a real Argo CD and the real operators, and found things the harness could not.
- **P10 changed intent (chart 0.2.2).** The controller's automated sync carries a copy of the
  Application's `spec.source`, so "no `operation.sync.source`" refused Argo CD's own auto-sync. P10 now
  admits a source equal to the Application's own `spec.source`/`spec.sources`. Consequences: `argocd app
  rollback` is refused **only for argocd-server, through the revision rule** (a history entry's
  revision is not the synced one); "no foreign source" rests on **P7**, which pins the whole `spec`.
  **P7 must not go to break-glass on the assumption that P10 blocks `--repo`, `--path` or a changed
  source.** The header comment of the template and design §2 say so; D120 is amended by the note above,
  not rewritten.
- **P11 is an allowlist (chart 0.2.3).** The Cluster Operator's defaulting webhook writes
  `secretBackend.externalSecret.name: ""` into every RabbitmqCluster; 0.2.2 exempted the empty name by
  matching on `vault` and a non-empty name. Now `secretBackend` may hold only `externalSecret`, and that
  only with an empty (or absent) name and no other field, so a Vault block next to the default, a named
  secret and any key a later CRD version adds are refused. The harness pins each shape.
- **Claim k, answered.** argocd-server writes `operation.sync.revision` = the full commit SHA of the
  revision the Application was compared with (`status.sync.revision`), not `""` and not `main`. P10's
  third alternative is what admits a manual sync, so D120's `--revision <sha>` risk is closed.
- **Claim i needs one more rule.** With `resource.respectRBAC: strict` the controller must also get,
  list and watch `applications.argoproj.io` cluster-wide, or the app-of-apps waits for the health of its
  children for ever. #47 (`infra/argocd-rbac`) lacks it; add `{ apiGroups = ["argoproj.io"], resources =
  ["applications"], verbs = ["get", "list", "watch"] }` to `argocd_controller_rules` before Step 0.
- **Claim m disproved.** kube-state-metrics' custom-resource-state exports CustomResourceDefinitions
  only ("no matching CRD found for configured GVK"), so it cannot export the bindings. T12-e needs
  another binding-state signal (the manifest tail with the bindings in its object list and a log alert,
  or an exporter of its own); the `claim-m` line of the kind run stays INFO until a version can.
- **`admission` is skipped on a promote merge to main too** (the design said "every push to main"): the
  diff is the pins the PR carried, which `scripts/promote_only.sh` (the base branch's copy; a base
  without one means "no") recognises line by line; any doubt runs the job. The generated fixtures no
  longer contain the overlay's pins (`0000000`), otherwise every release made them stale.
- **Not done (and said so in the docs):** a node drain, three workers (the broker runs one replica on the
  default StorageClass), claims f (SSD comparison error), j (`take_ownership`) and l (the VPC). The
  large-Pod CEL-cost fixture is harness-only.
- **Stubbed in the full mode:** Vault and VSO (the CRDs are real, a loop writes dummy Secrets and marks
  them synced), the service images (busybox, tagged inside the node under the exact names, none left in
  the local image store), the git remote (a smart-HTTP server in the cluster, the Applications rewritten
  to it), Ingress status.

> **Amendment (2026-11-04, security review of #47; replaces the wording "waits for ever" in the bullet
> "Claim i needs one more rule" above).** The first kind run of #47's tree passed claim i without the
> rule, so "waits for ever" was wrong. What happens: under `resource.respectRBAC: strict` the controller's
> cache lists each kind in all namespaces; when that is forbidden it asks a self-subject access review
> for namespace `*`, is denied, and **drops the kind without a log line**. The chart's Role in `argocd`
> (full rights on Applications there) does not count, and `GetManagedLiveObjs` falls back to a GET by
> name. Without the cluster-wide `applications.argoproj.io` get, list and watch: a child's change does
> not refresh the root until its periodic reconcile (about 3 minutes; the run showed the root
> Progressing for about 6 while every child was Healthy), a child whose file was deleted from git is
> **not pruned**, and a hand edit of a child is seen only at the root's reconcile. The general pattern:
> under strict mode any kind without a cluster-wide `list` is silently dropped (no tree, no prune, no
> log). The rule is now in #47; the check is `kubectl auth can-i list <kind> -A
> --as=system:serviceaccount:argocd:argocd-application-controller`, which the kind run does for the
> kinds of the apps (`claim-i-list`). A missing `get` on a rendered kind is a `ComparisonError` (sync
> status Unknown, `ArgoAppOutOfSync` after 30 minutes, the old release keeps running); a missing write
> is a failed sync (`ArgoSyncFailed`, critical, after the retries).

## D152 — The tree under test is code (T12-d)

- **Amended by D181:** the Terraform scan is a tripwire (a lexer with a longer refusal list, not "refuses a module with a
  provisioner, ..."), and a tree that is not this checkout needs its provenance (#114, #116).
- **Decision:** the kind run reads a tree (`--repo`, the workflow's `ref`) that kustomize renders,
  Terraform evaluates and Argo CD syncs, so the scripts treat it as code: only files git tracks are
  copied (no tfplan, tfvars, `.terraform` or git-ignored `secrets.yaml`; a tracked symbolic link is
  refused); Terraform runs under `env -i` with no cloud, HCP Terraform or Kubernetes credential and
  refuses a module with a provisioner, `data "external"`, `data "http"` or a `*.tf.json`, or a lock file
  naming other providers; every name, path, image reference and label taken from the tree is validated
  before it reaches a command line; `kc`, `kca` and `hc` refuse arguments that would choose another
  cluster or user; the guard accepts only `https://127.0.0.1:<port>` (or `[::1]`) with one `kind-*`
  context, no proxy, no plugin user, not in `~/.kube` (links resolved), and with `--kubeconfig` the file
  must equal `kind get kubeconfig`.
- **Not a sandbox.** An untrusted tree runs in the `admission-e2e` workflow or on a machine without
  production credentials, never on the laptop whose kubectl points at production. The workflow with a
  `ref` must be dispatched from the branch under test (not the default branch), refuses `refs/pull/*` and
  commits on no branch of the repository, and has no cache.
- **Pinned:** kind, kubectl (the EKS minor), helm and yq by version and sha256 in `scripts/install_*.sh`;
  their versions are printed in the summary. The chart's `version:` must go up when its templates or values
  change (`scripts/check_chart_bump.sh`, a pull request).

## D153 — Admin sign-in by Supabase token: claim, allow-list and fresh MFA (admin web, PR1)

- **Decision:** `/v1/admin/*` accepts `ADMIN_API_KEY` (compared first, SHA-256 then constant time) or a Supabase
  access token that verifies like every `/v1/*` token **and** carries `app_metadata.role == "admin"` (never the
  top-level `role`, never `user_metadata`, which the user can write) **and** whose user has a row in
  `admin_accounts` and no tombstone in `deleted_users` **and** has `aal == "aal2"` with a `totp` `amr` entry at
  most 12 h old (30 s of skew). Every other bearer gets one identical `401`; a real admin without a fresh second
  factor gets `403 mfa_required` (and an audit row); a token that cannot be checked now gets `503` with
  `Retry-After: 5`. The new claims are parsed leniently (`Principal.AppRole`, `AAL`, `MFAAt`): a claim of an odd
  shape reads as empty and never rejects an app user's token.
- **Why:** a JWT cannot be revoked before `exp` (1 h), and a Supabase session never expires by itself. Granting is
  two statements in one trust domain (the Supabase project owner), not two parties that must agree; the
  owner-written, api-readable row exists so that revoking takes effect on the next request, whatever the token's
  lifetime. The 12 h rule bounds what a stolen refresh token is worth without the second factor.
- **`admin_accounts` is operator configuration, not user data:** no foreign key, deliberately not part of account
  deletion (the tombstone check covers a deleted admin); the api role can only `SELECT` it (migration 0032).
- **Least privilege for the browser:** a token reaches only the routes the page needs and gets a server-side
  projection of the users list and the feedback (`AdminUserBrief`, `FeedbackBrief`: no health-derived, device,
  consent, request-id or diagnostic fields). Merge, flag writes, user detail and resync-hint stay key-only (`403`,
  audited). The routes are classified in one table (`admin.routes()`, zero value key-only), pinned by tests.
  `FeedbackBrief.message` is free text a tester wrote and may fill with health statements; it stays in the
  token's answer by design (the operator reads it to answer the tester), as `Feedback.message` is for the key.
- **Known and accepted:** a token with an unknown key id inside the one-a-minute JWKS refresh limit answers `503`
  (`jwks_refresh_limited`) instead of `401`, because `auth.classify` cannot tell a rotation from a forged id; it is
  kept out of `AuthUnavailable` and documented (API.md), and fixing the classification is a follow-up.
- **Would change with:** a second admin (then flag writes for tokens), or Supabase session introspection.
- Design: `docs/work/2026-11-05-admin-web/design.md` §2.1, §3, §4.2–§4.3.

## D154 — CORS on the admin routes only, from `ADMIN_WEB_ORIGINS`

- **Decision:** `httpx.CORS` wraps `/v1/admin/` and nothing else: exact origins (no `*`, no `null`, no wildcards),
  methods `GET, POST, DELETE`, headers `Authorization, Content-Type`, exposes `X-Request-ID, Retry-After`,
  `Max-Age 600`, `Vary: Origin`, no credentials. A preflight is answered before any auth, limiter, audit or metric;
  a refused one is `204` without any `Access-Control-*`.
- **Config:** `ADMIN_WEB_ORIGINS` is a comma-separated list of at most five bare origins in
  `deploy/k8s/base/api/config.env` (public, reviewable, the hashed ConfigMap of D111), not Vault. Empty means no
  CORS; a malformed value stops the api at start-up (before it waits for any dependency), and a test parses the
  committed line so it cannot merge. `PUBLIC_WEB_URL` has its default in code.
- CORS is not the access control; the bearer is. There are no cookies, so no CSRF.

## D155 — A per-address limiter on `/v1/admin/*`, keyed by the address Traefik appends

*Amended by D222 (Cloud Run) and D240 (`httpx.ClientKeys`, `ratelimit.Capped`, shared with the edge limit).*

- **Decision:** 10 requests a second, bursts of 20, per api pod, before the bearer check (so a flood of bad
  credentials costs no token verification and no database call); over the limit `429` with `Retry-After`. The key
  is `httpx.ClientIP`: the rightmost `X-Forwarded-For` entry, IPv6 masked to /64, else the peer.
- **Why the rightmost entry is the client:** the NLB keeps the client address (`preserve_client_ip`), Traefik
  trusts no forwarded header (no `trustedIPs`) so it drops what a client sent and appends the peer it saw, and the
  api's NetworkPolicy admits only Traefik and the smoke pod. Never the leftmost entry or `X-Real-Ip`.
- **The address lives in memory only** (a map key, evicted after 10 idle minutes): never logged, never a metric
  label. The map has no cap, which is fine for IPv4 and needs one before IPv6 clients arrive.
- It is the documented exception to D36's per-user keys: before the bearer check there is no user.

## D156 — `mfa_required` is an operator-only `403` code

- **Decision:** `model.CodeMFARequired` is in the Errors `code` table of `docs/API.md` and in its Swift mirror
  (`APIErrorCode.mfaRequired`), which the doc test ties to the code. The app never calls `/v1/admin/*` and never
  receives it, so the closed `code` enum grows only on routes the app does not use and the app needs no change.
- **Rejected:** exempting operator codes from the doc test (more test machinery for no gain).

## D157 — The admin actor: who made an admin call

- **Decision:** `admin_audit.actor_user` (migration 0032) next to `key_fingerprint`; a key call stores its
  fingerprint, a token call `''` and the user id, and one CHECK (`admin_audit_one_actor`) pins exactly one actor.
  `GET /v1/admin/audit` gains `actor {kind: key | user, id}` (closed `kind`); `key_fingerprint` stays. Log lines
  carry `admin_actor` (`key:3fa1c2d9`, `user:1b2c3d4e`, the first 8 hex digits), `admin_key` stays on the key's
  lines. A real operator's `mfa_required` refusal is audited too (user actor, `403`, route pattern, no details),
  bounded to a burst of 3 and then one a minute per operator and pod.
- **`key_fingerprint` was not made nullable:** an image from before 0032 scans it into a Go `string`, and a NULL
  would break `GET /v1/admin/audit` after a rollback. The migration is additive; the old image's inserts satisfy
  the CHECK.

## D158 — Admin alerts without personal data

- **Decision:** `AdminUnauthorized` (warning: more than 20 requests with a bad bearer in 10 minutes) and
  `AdminWebUsed` (info: any token-authorized request in 10 minutes) replace a per-user digest. No metric or label
  holds a user id or an address; who acted is in `GET /v1/admin/audit`, not in Grafana Cloud. The api never sees a
  guessed password (that is Supabase Auth, read in Supabase → Logs → Auth), and `mfa_required` is deliberately in
  neither alert (audit rows and CloudWatch).
- **`AuthUnavailable` no longer matches `jwks_refresh_limited`** (a forged key id anyone can send); the failed admin
  allow-list check counts as `internal`, which it watches. The `ryft_admin_*` series are created at 0 at start-up,
  because `increase()` of a counter born at 1 would miss the first use of a pod's life.
- **The rules reach Grafana only through `make alerts-apply`** (the user's manual step), which therefore comes
  before the first `admin_accounts` row: `AdminWebUsed` is the lost-phone detection.

## D159 — Invites for a person: bound to a confirmed email, revoked not deleted, with who redeemed (admin web, PR2; the design's D-F)

- **Decision:** migration 0033 adds to `beta_invite_codes` `email` (lower-case, printable ASCII; a code for one email
  has `max_uses` 1 and an `expires_at`), `created_by` (`key`, `key:<fingerprint>` or `user:<uuid>`; `DEFAULT 'key'`)
  and `revoked_at`, and the table `beta_invite_uses (code, user_id, at)` with primary key `(code, user_id)`,
  backfilled from `users.beta_invite_code` (`at` = `beta_access_at`). Redeeming is one transaction under the
  account's row lock and one statement that spends the use and records it; **every** refusal (unknown, expired, used
  up, revoked, another email, an unconfirmed email, redeemed by this account before) is the same
  `422 "invalid or used code"`. A bound code is compared with the email **Supabase** holds for the account (admin API
  `GET /auth/v1/admin/users/{id}`), and only when `email_confirmed_at` is set; never the token's `email` claim, never
  `users.email` (a copy of that claim), never `user_metadata`. The comparison is byte for byte after lower-casing the
  ASCII letters: no trimming (an address with a space or a newline around it is refused as it is), no plus-address or
  dot folding, no Unicode case folding (a Kelvin sign would otherwise match an ASCII `k`), and an address outside
  printable ASCII never matches. Supabase is asked only for a code that exists, is open and is bound, outside any
  transaction; if it cannot answer, `503` with `Retry-After: 5` and no `code`, for that case only. An account that
  already has access gets `204` first and nothing is looked up. `DELETE /v1/admin/invites/{code}` **revokes**
  (idempotent `204`, `404` for an unknown code) and caps `expires_at` at the revoke time. A hard delete is not offered.
- **Bound codes need *Confirm email* ON (security-critical).** With *Confirm email* off, Supabase marks a new
  sign-up's address confirmed at once (`email_confirmed_at` set), so anyone holding a leaked link could sign up with
  the victim's address and redeem the code; the design's sentence that the check holds "whatever the project's
  Confirm email setting is" was wrong and is corrected. So: (a) the user records *Confirm email* **on** and *Secure
  email change* **on** before the first bound code (OPERATIONS → Beta, SUPABASE.md); (b) the api enforces it: it reads
  the project's public auth setting `mailer_autoconfirm` (`GET {auth}/settings`, with the admin key as the apikey) at
  start and every hour, and **while it is true, unknown (not read yet, unreadable, older than 3 hours) or the api has
  no Supabase admin client**, a bound code is neither created (`422` with the reason) nor redeemed (`422`, the same
  single refusal, when Confirm email is off or there is no admin client; `503` + `Retry-After: 5` when the setting is
  unknown). A failed read is unknown at once; the last good answer is not kept. Metric `ryft_invite_binding_available`
  and log line `invite binding` (state `ok`, `autoconfirm`, `unknown`, `no_admin_client`). Unbound codes never
  depend on it. The field name `mailer_autoconfirm` is GoTrue's; it is read from the live project by the first
  `invite binding` line after the deploy (state `ok` on a project with Confirm email on).
- **Why:** a code in a chat can be forwarded; a binding to an address the tester has proven makes a forwarded code
  useless to anyone else, without a new service. Every refusal is one status and one body, so a guesser cannot tell
  *why* a code fails or tell an unknown code from a revoked, used or bound one. **There is no oracle before a correct
  guess of a live bound code**: the Supabase lookup (50-150 ms, and a possible `503`) happens only for a code that
  exists, is open and is bound, so a timing or status difference appears only after such a guess. The guess budget is
  31^8 = 8.5e11 codes (about 39.6 bits), 5 attempts an hour per account and pod, and fewer than about 100 open codes:
  about 1e-10 per guess, and every guessing account costs a confirmed email behind Supabase's sign-up limits. Revoke
  keeps the row so that `uses_by` and the audit still say what happened.
- **A bound code ends:** `expires_at` is required for a code with an `email` (the database CHECK
  `beta_invite_codes_bound_expires`): 14 days when the caller names none, at most 90 days away (`422` beyond).
  Otherwise the address of a non-user would be kept for ever by a code nobody redeems (the purge, D161, only clears
  codes that can no longer be redeemed).
- **Rollback stays safe, with one step before it:** `created_by` has a default, so an older image's `INSERT` works; a
  revoke sets `expires_at`, so an older image refuses a revoked code too; `ON DELETE CASCADE` on `code` keeps an older
  image's hard `DELETE` working. **Deviation from the design text:** `user_id` cascades too. The design relied on
  `DeleteUser` removing the rows first, but an older image's `DeleteUser` does not know the table, and the backfill
  gives every account that redeemed a code a row, so after a rollback their erasure (`DELETE /v1/me`) would fail on
  the foreign key. The current `DeleteUser` still deletes the rows explicitly. **But an older image's redeem
  statement ignores `email`**, so every open bound code would turn into a code anyone can use. **Before re-pinning an
  older image run** `UPDATE beta_invite_codes SET revoked_at = now(), expires_at = LEAST(COALESCE(expires_at, now()),
  now()) WHERE email IS NOT NULL AND revoked_at IS NULL;` (OPERATIONS → Beta → Rollback of 0033) and make new codes
  after the roll forward. The same holds during an ordinary rolling deploy: while pods of the older image still serve,
  they spend a bound code for any account. **Create the first bound code only after the rollout of the image with
  this migration is complete** (all api pods on it); a bound code made earlier is revoked with the SQL above.
- **Erasure:** `DeleteUser` removes the account's `beta_invite_uses` rows and, for a bound code it redeemed, clears
  the code's `email` and `note` (the code identifies the person). `MergeUsers` moves the rows; the merged-away
  account's deletion then clears as above. `beta_invite_uses` appears in no `/v1/me` read and is not in an export:
  it holds a code, an account id and a time, nothing the account entered; the rows are deleted with the account. If
  an export is added it gets this table (a code and a time).
- **Known and accepted:** an account whose access the operator took away cannot redeem the same code again (it
  already used it); the operator grants access by hand or makes a new code. `uses_by` lists accounts that still
  exist, `uses` stays the count. A Sign in with Apple relay address matches only a code made for exactly that
  address; the page says so and recommends an unbound code when unsure.
- **Needs the user (U3):** a bound email is data about someone who may never become a user (and the `note` may name
  them). The privacy text needs a sentence and a new `PRIVACY_POLICY_VERSION` (a separate PR, the user's decision on
  timing): the new category (an email address, possibly a name in a note, of a person who may never become a user;
  Art. 14 information if someone else asked for the invite), the purpose (sending that person an invitation, and
  redeeming it only for that address), the legal basis, the retention (until redeemed, at most 90 days to
  expiry, then 30 days; address and note), and what is compared at redemption (the address Supabase holds for the
  account, confirmed). **Bound codes are not to be created in production before it is published.** The api does not
  enforce that: a flag would be one more moving part for a single operator, and the operator decides who gets a bound
  code.
- Design: `docs/work/2026-11-05-admin-web/design.md` §6.1–§6.3; contract `docs/API.md` → Invites for a person.
  The design's D-G (the page) and D-H (sending the invite by email) take the numbers of the PRs that implement them.

## D160 — Emails in the invite answers: masked unless `?emails=1`, whichever bearer asks

- **Decision:** `GET /v1/admin/invites` shows the bound `email` and every `uses_by[].email` masked
  (`a***@e***.com`, the `maskEmail` of `/v1/admin/users`) unless the request says `?emails=1` (exactly `1`), for the
  admin key **and** for an operator's token. `uses_by` keeps `user_id`, `short_id`, `private_relay` and `at` either
  way. The call is audited with `emails`. Unlike users and feedback there is no second view for the token: the
  invite answer holds no health-derived, device or diagnostic field, so the only sensitive field is the address, and
  the one switch covers it (the token's projection rule: nothing a token does not need, no address unless asked for).
  The create answer shows the address in its **stored form** (trimmed, ASCII lower-cased), not masked, because the
  caller just sent it; nothing else about an address is returned by `POST`. `note` is free text the operator wrote and is returned as written; it may name the person
  (D161).
- **Why:** the token path is the browser, and an address that is not on the screen cannot be shoulder-surfed or
  left in a screenshot; the page asks for `?emails=1` because the operator needs the address to match a tester. A
  test pins that the default answer of both bearers has no `@` outside a mask.
- **Audit and logs:** the audit `details` of a create or revoke hold the `code` (the database only, for the
  operator), never an address; the log lines say `bound: true|false` and carry no code, note or address. The access
  line of `DELETE /v1/admin/invites/{code}` logs the pattern `/v1/admin/invites/{code}` as its `path` (the code is
  the last path segment; `RequestInfo.LogPath`), and the Supabase client's errors carry no URL, which holds the
  user id.

## D161 — A bound email and its note are kept 30 days after the code stopped being redeemable

- **Decision:** an hourly, idempotent job in each api pod (`PurgeInviteEmails`) sets `email` to NULL and `note` to ''
  on every bound code that has not been redeemable for 30 days (revoked, expired, or used up; a used-up code whose
  account is gone uses the creation time), and sets `revoked_at` on such a code that is not used up, so it stays dead
  even if someone edits `expires_at` in SQL later (a used-up code keeps its status; an expired one then reads
  `revoked`). Clearing is safe: a code that cannot be redeemed cannot be widened by losing its binding. An open code
  keeps its address; a bound code always expires (D159), so none is kept for ever. The note of an **unbound** code
  is the operator's label for a group and is not touched; there is no hard delete of a code, so a note that names a
  person on an unbound code stays until the operator edits it in SQL (`UPDATE beta_invite_codes SET note = ''
  WHERE code = '…'`) - do not put names in the note of an unbound code.
- **Amended by D249 (2026-11-20):** the note of an unbound code is cleared too, 30 days after that code stopped being
  redeemable; an open unbound code keeps its note.
- **Observable:** `ryft_invite_email_purge_total{result}` (`ok`, `error`; created at 0) and the warning
  `InviteEmailPurgeFailing` (three failed passes in three hours); the log line `invite emails purged` when a pass
  cleared something.
- **Why:** the privacy text (once U3 is decided) can state a retention that is enforced, instead of "until the
  operator remembers", and a failing job is seen, not silent.

## D162 — The /admin page on ryftapp.de and its CSP exception (admin web, PR3)

- **Decision:** the operator's page is `https://ryftapp.de/admin`, part of the static site (`web/`, D107), not
  a service of its own: one esbuild-bundled inline script in its own document, Supabase Auth by REST with TOTP,
  then only the `/v1/admin/*` routes of D153 with the operator's token. It is the one exception to the site's
  "no script beyond the theme, `connect-src 'none'`, no forms, `localStorage` for the theme only": its own nginx
  location and CSP (`connect-src` path-scoped to `<supabase>/auth/v1/` and `https://api.ryftapp.de/v1/admin/`,
  `trusted-types 'none'`), the session in `sessionStorage`, cleared when the tab leaves `/admin` (a reload signs
  out), English-only strings. Every other page keeps its policy unchanged. The details and the reasons are web
  D15 (document, script, CSP), web D16 (storage) and web D17 (forms, origins, language) in
  `web/docs/DECISIONS.md`; the PR is timkrebs/ryft-platform#128.
- **Why on the site and not a separate origin:** no new image, Deployment or certificate for a page used by one
  person; the marketing pages run no dynamic code, which keeps the shared origin acceptable. A subdomain is the
  v2 hardening if the site ever gets more dynamic pages.
- **Preconditions to use it:** D154's `ADMIN_WEB_ORIGINS=https://ryftapp.de` live on the api, the invite fields
  of D159-D160 live, the Data API off (`docs/SUPABASE.md` step 4), at most one TOTP factor per account
  (`max_enrolled_factors = 1`), and a check that a second factor cannot be enrolled at aal1 (the design's V-MFA-1).

<!-- D163-D183 were written at the close-out of the 2026-11 production hardening run (docs/work/2026-11-04-production-hardening/),
from the "Decision text" sections and descriptions of the pull requests named in each entry. The decision was taken in
the cited PR; the number was given here. D162 is reserved for the /admin page (#128, open). -->

## D163 — Import rules are a test over `go list`; one owner per rule (R1–R13) (hardening Phase 1; #99, #105)

- **Decision:** `backend/internal/arch_test.go` (stdlib only, `go list`) checks the non-test import graph, and a
  failure names the rule, the offending edge and why the rule exists. R1: `model` imports nothing internal. R2: `store`
  imports no `scoring/...`, `notify`, `httpx`, `auth`, `gate`, `eventbus`, `amqpbus`, `apns`, `apple`, with
  `scoring/workoutdup` the one exception (D146). R3: `cmd/*` importing each other is not encoded (the compiler refuses
  it). R4: the pure rule packages do no I/O and import no internal package but `model` and `train`. R5: only
  `eventbus` and `cmd/rabbitmq-topology` import `amqpbus`; only `amqpbus` imports amqp091. R6: `events` and `outbox`
  know no transport, store or db. R7: `pgxpool` only in `db`, `store`, `outbox` and (since #105) `internal/app`, `pgx`
  only there plus `testsupport` and the named entries `cmd/api` and `cmd/ingest` (`pgx.Tx`, `pgconn`), each with a
  reason. R8: `auth`, `httpx`, `gate` hold no storage. R9: the eight leaf packages import nothing internal. R10:
  `sealed` is imported by `cmd/api` only. R11 (`testsupport` is tests-only) is a depguard rule next to
  `logcheck-tests-only` (D114). R12: the documentation shape (D164). R13 (#105): only the four service commands import
  `internal/app`.
- **To allow an edge, add an entry with a reason; do not loosen a pattern.** A rule whose pattern matches no package
  of the module and nothing it imports fails (a rename, a pgx v6 or amqp091-go v2 bump cannot leave a vacuous rule); a
  self-test feeds the checkers a graph that breaks each rule.
- **`scripts/pkgmap.sh`** generates the package table (package, owns, depends on, tested by) between markers in
  `docs/ARCHITECTURE.md`; `--check` exits 1 with a diff when it is stale and 2 when it cannot work. "Depends on" lists
  **direct** imports (`go list -deps` would change on every edit). `make lint` runs golangci-lint, then the check, and
  warns instead of failing on a golangci-lint other than the CI pin; the CI check is a step of the `lint` job, and a
  `pkgmap` path filter selects only that job for a doc-only edit.
- **Rejected:** a new linter (go-arch-lint) or one depguard rule per edge: a new dependency, or one YAML list per edge
  without a reason column.
- **Not proven by it:** that the edge is a good one. Every rule held against the graph before it was encoded (#99).

## D164 — Package docs live in `doc.go`; its first sentence is the package map (hardening Phase 1; #94, #95, #96, #99)

- **Decision:** every package with Go files has exactly one `doc.go` holding the only package comment and no
  declaration. Its first paragraph is one sentence ending in a period, at most 160 characters; `scripts/pkgmap.sh`
  puts it into the "owns" cell (D163, R12). revive `exported` and `package-comments` are on in `.golangci.yml` with
  the stutter check **on**; one rule of `exclusions.rules` (a text match on revive's stutter message) exempts exactly
  `model.ModelInfo` and `model.ModelChangeEntry`, which keep the names API.md and the Swift mirror use. Nothing else may
  stutter. No `//nolint:revive`, `//nolint:all` or bare `//nolint` anywhere (the arch test reads the comments; nolintlint
  `require-specific` is on too); other linters have named `//nolint` comments.
- **Why:** the old package comments were stale in places the review found by checking each claim against the code
  (`scoring` said "pure functions" while only the formulas are; `workoutdup` said ingest uses it while only `store`
  and `scoring` import it, D146; `store` claimed RLS as a second line for the service roles, D42). Comments only: the
  diff of #94 stripped of comments, blank lines and package clauses is one trailing comment.
- **Cost:** 43, 39 and 23 exported identifiers got a why-comment in #96, #94 and #95.

## D165 — Every decision is findable from the code it governs; the check warns (hardening Phase 1; #102)

- **Decision:** `scripts/decision_refs.sh` lists the `D<n>` of this file that no tracked source or config file
  mentions. Markdown, `docs/`, test data, lock files, generated outputs, the vendored operator releases and `web/` (the
  site numbers its own decisions in `web/docs/DECISIONS.md`) do not count; a range counts for each member. It is
  **warning-only** (exit 0; `--strict` exits 1 for a later promotion; exit 2 only when the script itself cannot work, so
  a broken check never reads as "all linked"). `scripts/decision_refs.skip` holds the decisions without a code
  consequence, one reason each; a skipped decision that later gets mentioned is reported as stale.
- **Where it runs:** `make lint`, and in CI as a step of the unfiltered `bytes` job (not the path-filtered `lint` job),
  so a PR that only edits this file or the skip list runs it and a renumbered `D` shows up on the PR that renumbered it.
  One `::warning` summary annotation, not one per decision.
- **Result at #102:** 40 unreferenced before, 0 after (33 linked or already cited, 7 skipped with a reason); 34
  decisions got a one-line link. Comments that cited the wrong decision were corrected. A first scan without the `web/`
  exclusion said 37: D1, D2 and D4 only looked linked because the site's decisions and test labels matched.
- **Consequence:** a new entry in this file is reported until code or config cites it or the skip list gives a
  reason. D163–D183 were added without a code change (documentation only) and are reported by the script until then.

## D166 — The load baseline is local, recorded, and gated on the error rate only (hardening Phase 0; #97)

- **Decision:** `scripts/load.sh` / `make load` runs k6 (`grafana/k6:2.3.0`, pinned by tag and index digest) in a
  container on the compose network against the local stack: 50 synthetic users, each syncs one full day (about 1 250
  records, seeded) and reads `GET /v1/days` over 30 days 20 times; one warm-up run, 3 measured. It refuses any target
  that is not localhost unless `LOAD_ALLOW_REMOTE=1`, and never `*.ryftapp.de` or `*.supabase.co`. It uses
  `AUTH_MODE=apikey`'s `<API_KEY>:<uuid>` bearer, so no auth code changed. It exits 1 above 1 % errors.
- **The numbers are not a capacity statement.** `docs/OBSERVABILITY.md` → Baselines records the median run and says why
  a laptop is not production; the runs are bimodal (sync p95 1.3 to 4.6 s over three runs of one invocation, and 83 and
  73 ms on a quieter machine), so **only the error rate is a gate**; latency is reported until a quieter runner exists.
  The nightly job is not built (`verdict()` is where a later `--compare` goes).
- **Rate limits were checked:** the test stays under them (0 client `429`, 0 `ryft_rate_limited_total`), no override.

## D167 — The contract is tested against the code: schema snapshots, API.md examples, error tables (hardening Phase 0 and 1; #87, #100)

- **Decision:** schema snapshots of the `model` types (104 in #87, 108 on main now; reflection, `go test ./internal/model -run TestSchemaSnapshots
  -update`); `TestAPIDocExamples` decodes the json blocks of `docs/API.md` (45 blocks at #87: 39 tied by
  `<!-- type: model.X -->`, 23 of them decoded strictly and 16 field-checked, 6 allow-listed with reasons; a failure
  names the API.md line). #100 adds tests that tie the Errors tables of API.md (status, `code`, the **Do** column) to
  the `model.Code*` constants, the Swift `APIErrorCode` cases and the `WriteError`/`WriteCodedError`/`gate.Apply` calls,
  and every message API.md quotes verbatim to what the code answers; `make check-api-doc` runs them uncached (the test
  cache does not see edits of `docs/API.md`).
- **Known drift is recorded, not hidden:** `docDrift` in the test lists what API.md documents and the Go types lack
  (`User.sources[].samples_7d`, `DailyScore.coverage` / `ScoreCoverage`), as TODOs for the api-contract-owner. A symlink
  to API.md is refused by `check_bytes.sh`, so there is no `testdata/API.md`. The Do wording itself is only checked for
  being present.

## D168 — Services start and stop through `internal/app` (hardening Phase 2, A1; #105)

- **Decision:** `app.Run(ctx, Spec)` / `app.Main(Spec)` owns a long-running service's lifecycle: the settings
  (`Spec.Load`, before any connection), the pool and its watch, the broker, `/metrics`, what the service builds on them
  (`Build` returns routes, checks, consumers and timers), the outbox relay, the timers, the consumers and the HTTP
  server last, so the start-up probe still covers the database wait. `/metrics` stays after the broker as today
  (moving it first is A5's behaviour change). `app` may import `pgxpool` (R7, no other driver package) and `eventbus`;
  only the four service commands import it (R13, D163). Subcommands and `migrate` stay outside.
- **A signal while the start waits** (database, broker, `Build`) is a clean stop (reason `signal`, exit 0); a start
  failure without a signal stays exit 1. A `Build` that ignores its context ends at the kubelet's SIGKILL.
  `ConfigError{Msg, Err}` keeps today's messages. The contexts `Build` and every task get end with the shutdown's own
  steps, not at the signal, **except that until A4 a consumer's context still ends when its own step begins**.
- **Rejected:** static `Spec` fields for routes and consumers (they need the opened pool); the mains opening the
  dependencies and handing them in (each main stays over 40 lines).
- **Status:** scoring and notify run through it since #117 (D174). api and ingest (A3) do not yet.

## D169 — Shutdown order and a budget that a test pins (hardening Phase 2, A1; #105)

- **Decision:** on the first signal or a failing part: `/readyz` reports `draining`; timers stop; an optional drain
  delay (`Spec.DrainDelay`, default none; A7 would make it 5 s for api and ingest); consumers (`Deps.ConsumerDrain`,
  15 s, the step waits it plus 1 s); HTTP `Shutdown` (10 s for an Edge service, 1 s for health-only), then `Close`
  and carry on; timers waited; relay and db watch; broker; pool; `/metrics`. Every step is bounded, all bounds live in
  one struct, and a step's bound includes the waits after it. One `shutdown step` line per step with `dur_ms`.
- **The watchdog** logs `shutdown overdue` (`step`, `elapsed_ms`) and exits at `Spec.Grace` (default 30 s) minus 4 s:
  exit 1, or 2 if a panic was recorded. **Worst case** of the bounds: api and ingest 18 s (23 s with A7), scoring and
  notify 25 s, against 26 s; `TestShutdownStaysInBudget` fails unless each is strictly below the watchdog's time. The
  design's earlier numbers (27, 32 and 29 s) did not count the waits after `Close` or the metrics stop.
- **A request still running after its HTTP budget is cut.** That is safe because syncs, imports and deletions are
  idempotent or transactional (D39, D126, D131, D144, D145), not because it is waited for.
- **Rejected:** a grace period long enough for D129's 50 s (about 75 s on every rollout, drain and scale-down, to save
  one retry); a `preStop` sleep (an exec hook in four manifests and the admission policy, where a constant in the
  process does the same).

## D170 — `/readyz` names its dependencies (hardening Phase 2, A1; #105)

- **Decision:** the body gains `checks` (one string per dependency named `db`, `auth`, `broker`: `"ok"`, `"stale 3m"` or
  `"down: <short reason>"`; a stale check counts as ok) and `status` (`ready`, `unready`, `draining`); `error` keeps its
  meaning. Status codes are exactly today's, 503 while draining, `/healthz` stays 200 until the listener closes. A check is
  required or reported: the broker is **reported, not required**, in api and ingest (D101). Checks that are not required
  wait at most 500 ms. A panic in a check is counted and logged (stack at most once a minute per check) and the service
  keeps running. Probes, the PostSync smoke and the scripts read the status code only.
- **Rejected:** a separate `/livez` or `/drainz` (a second endpoint for the same state); an object per check (no reader
  needs more than the reason).
- **Where it is live:** scoring and notify since #117 (they serve health only). api and ingest keep today's body until A3.

## D171 — `errgroup` and `goleak` (hardening Phase 2, A1; #105)

- **Decision:** `golang.org/x/sync` becomes a direct requirement for `errgroup` (one group per shutdown tier); it is
  already compiled into every binary through pgxpool's puddle. `go.uber.org/goleak` becomes a test-only requirement
  (depguard `goleak-tests-only` enforces it); it was already in `go.sum` through amqp091-go's and client_golang's tests.
  No new module in the graph.
- **Rejected:** a home-made WaitGroup supervisor (an idiom reviewers know beats 20 lines they must read); goroutine
  counts through `runtime.NumGoroutine` (flaky).

## D172 — Shutdown is measured in the log, not in a metric (hardening Phase 2, A1; #105)

- **Decision:** the `shutdown step`, `shutdown overdue` and `shut down` lines (CloudWatch, D52; the last carries `exit`)
  are the record. A histogram observed by a pod that exits seconds later is almost never scraped, and the exit code of
  a rolled pod is not a Grafana signal either: kube-state-metrics drops deleted pods. The queries are in OPERATIONS →
  "A deploy: what the old pod logs".
- **Rejected:** `ryft_shutdown_seconds` (from the brief).

## D173 — A recovered task panic exits 2; the log line and the restart are the signal (hardening Phase 2, A1; #105)

- **Decision:** a panic in a service's own goroutine (a `Task`) is recovered so the shutdown runs in order, logged as
  `panic` with `task`, `panic` and `stack` (the documented exception in OPERATIONS → Data protection (logs)), counted in
  `ryft_goroutine_panics_total` (no label), and the process exits 2, as an unrecovered panic does; the watchdog exits 2
  too after a recorded panic. The counter is best effort (the process is about to exit), so an alert rests on the log
  line and on a restart (`ServiceExited`, D174). A Job or Consumer must log and swallow a transient error and return
  only a fatal one, because a returned error stops the whole service.
- **Rejected:** exit 1 for a panic (it would hide a bug among ordinary failures).

## D174 — scoring and notify start through `app.Run`: four behaviour changes accepted, two alerts (hardening Phase 2, A2; #117)

- **Decision:** `cmd/scoring` and `cmd/notify` hand `app.Main` a `Spec` (`Name`, `BrokerRequired`, `Outbox` for scoring,
  `Load`, `Build`) and keep no lifecycle code (`main()` 132 to 24 lines and 81 to 16); the engine, handler, timer and
  consumer live in `service.go`. Subcommands stay outside. Four behaviour changes, titled in the PR and accepted:
  (1) an HTTP port that cannot be bound ends the service with exit 1 (it was logged, and the service ran without probes
  until the start-up probe killed the pod); (2) one ordered signal handler replaces two, and the event in hand is **not**
  yet protected from the signal (A4), so `handle event failed, will retry` and `amqp: could not retry, rejecting for
  redelivery` on a deploy are still expected; (3) the shutdown lines and `ryft_goroutine_panics_total` exist here, and
  a recovered panic exits 2; (4) `/readyz` answers 503 `draining` from the start of the shutdown.
- **Loops check the context:** scoring's `refreshActive` logged one `periodic: user` error per remaining user after a
  SIGTERM; it now stops between two users (`eachUser`) and skips the queue pruning and the gauges once the context has
  ended. notify's `CheckStale` does the same and returns the context's error.
- **Alerts (the gate):** `Panics` now covers `ryft_http_panics_total`, `ryft_event_handler_panics_total{subject}` and
  `ryft_goroutine_panics_total` joined with `or` (a `+` empties the sum when one series is absent); the two labelled
  counters get TextRefusedByDatabase's `unless last_over_time(... offset)` term for their first panic. New
  `ServiceExited` (critical): any restart of a container in `ryft-(api|ingest|scoring|notify)` over 15 minutes. It does
  not look at the exit code: the services exit 0 on SIGTERM, a probe kill can end with exit 0, and the exit-code series
  may not be in Fleet's allow-list. Known holes until the counters are created at 0 (Phase 3): a first panic during a
  collector outage of about 75 minutes, and a second within about 75 minutes of a pod restart.
- **Rejected:** a label on the goroutine counter (the log line names the task); an exit-code condition on `ServiceExited`.
- **Rules reach Grafana only through `make alerts-apply`** (the user's step). See D175 for the order and for what
  happened on 2026-11-05.

## D175 — A change to shutdown or alerts is staged by holding its image group, not by leaving one promote PR open (hardening Phase 2, A2; #117; amended by #124, #130, #131)

- **The order #117 asked for:** merge the PR alone and **do not** merge the promote PR; load the alert rules
  (`make alerts-apply`) and check them; read the restarts (`kubectl --context ryft-prod-euc1 get pods -A`); merge the
  promote PR; watch 30 minutes after Healthy (restarts, `ryft_amqp_connected`, `ryft_db_up`, queue depth under 100,
  `increase(ryft_goroutine_panics_total[30m]) == 0`, sync-to-score p95 under 120 s, PostSync smoke); look at the
  shutdown lines in CloudWatch; soak at least 1 hour before A3. Rollback: `./scripts/pin_images.sh 10bc4d0 services` and
  `./scripts/hold.sh add services "A2 rollback, see #117"` in one commit (10bc4d0 is after the D144/D145 one-way door).
- **What happened (timestamps from GitHub):** the promote PR #124 `deploy: images ab87021` (services `10bc4d0` to
  `ab87021`, whose only backend commit was A2, #117) had its auto-merge switched off at 06:53:06 UTC by the owner, which is
  why it sat open and unmerged. At 10:19:28 UTC on 2026-11-05 promote closed it
  with the comment "Superseded by deploy: images dc1fcd4" and, 4 seconds later, opened #130, which pinned the same A2 commit
  and nothing else from `backend/`; #130 merged itself at 10:22:25 UTC when its checks passed. That is what the
  deploy flow does (OPERATIONS → Deploy and roll back: promote "closes every older open `deploy/*` PR as superseded", and
  the newest merges itself): **one unmerged promote PR is not a hold.** At 10:47 UTC #131 recorded that `make alerts-apply`
  had been refused by Grafana Cloud's 20-rule group limit (D179), so `ServiceExited` and the extended `Panics` were **not
  live** while the A2 images were already pinned. Whether the rules were applied afterwards, and what the 30-minute watch
  showed, is not recorded in any PR and is **not verified** here.
- **Rule (decided in the close-out PR #137, after that supersede; it replaces #117's step "do not merge the promote PR".
  #124, #130 and #131 are the evidence, not the decision: #124 and #130 are promote PRs opened by the bot, and #131 split
  the alert group):** to stage a backend change whose promote must wait, hold the
  group **before** the merge that would build it: `./scripts/hold.sh add services "<reason>"` in a PR that reaches main
  first. While the hold stands CI builds nothing for the group and no promote PR opens; the change merges; the user does
  the steps that must come first; then the hold is released (`hold.sh rm`, two merges, OPERATIONS → Release a hold). A
  newer promote PR supersedes an older one and merges itself; the staging must not depend on someone not merging it.
  Switching auto-merge off on one promote PR (what was done to #124) is not a hold; OPERATIONS → "Staging a backend
  change" says so in that case.
- **One group at a time:** the five service images roll together (D107). Stage A3 (api and ingest through `app.Run`)
  and A4 (the in-hand delivery) as separate rollouts with the soak between them.
- **Consequences:** the checks above are a precondition of the pin moving, not a watch after it, for any change that
  adds an alert the change needs. The alert-rule load can fail for reasons unrelated to the change (D179).

## D176 — A pure move is exempt from the ~600-line limit when a tool proves it (hardening Phase 2, B1; #110)

- **Decision:** a PR that only moves declarations between files of one package is exempt from the ~600-line size rule
  (the design's J8) when `scripts/check_pure_move.sh <base> <package>` exits 0 and its output is in the PR. The tool
  (`scripts/pure_move.go`, tested by `scripts/tests/check_pure_move_test.sh` in `make test-scripts`) proves that every
  top-level declaration has the same exact source text including its doc comment, the comments attached to each
  declaration and before the package clause, the imports and what each selector resolves to, the declarations in four
  build contexts (linux/amd64, darwin/arm64, windows/amd64, linux/amd64 with cgo), the order of initialisers that run
  code, the multiset of lines outside package clauses and imports, the same for the `_test.go` files as a second set,
  the non-Go files of the directory, `go test -list .` and `go doc -all -u` (const and var entries sorted, because a
  split necessarily changes their source order). Exit 1 is not a pure move, 2 is cannot tell.
- **What it does not prove:** that the code type-checks (the compiler and the tests do), the meaning of a name through a
  package whose name differs from the last element of its path (the import set still covers the path), and whether a
  reordering of initialisers matters (it flags one). It does not replace review.
- **First use:** `model/model.go` (1 453 lines) became 14 files of 13 to 250 lines (`sync`, `train`, `plans`, `admin`,
  `sleep`, `journal`, `days`, `account`, `push`, `events`, `trends`, `beta`, `config`, `common`); a const or var block that
  mixes two domains moved whole with its first use. Rejected: fourteen 300-line move PRs. Follow-ups a pure move cannot
  do are listed in the PR (grouping of `ModelInfo`, `Base*`, `HRSource*`, `InvitePost`).

## D177 — A refactor of numbers or stored state is two PRs: characterisation tests on the old code, then the steps (hardening Phase 2, C1, C2, C4; #111, #112, #119, #120, #122, #123)

- **Decision:** when a function split and its tests together exceed the size rule, the tests come first as their own PR,
  recorded on the **unsplit** code, and the refactor is stacked on it with the recorded files unchanged
  (`git diff` of `testdata` empty). The proof is: the characterisation and the golden fixtures (D149) pass unchanged,
  and a table of hand-made mutants each killed by a named test. A surviving mutant is stated.
  - **C1 `computeDay`** (#111, #112): 13 cases pinned on what the engine stores; `computeDay` 278 lines to a 28-line
    runbook over named steps in `compute_steps.go` (I/O in `Engine` methods, the rest pure), store reads and writes in the
    same order (the strength pass still follows the duplicate pass, D147/D60). Golden unchanged three times;
    `ModelVersion` stays 2026.10.3; no rescore. The brief's `pickSources` step was **dropped**: source picking happens
    inside the steps that read the data. **`scoring rescore -dry-run` does not exist** (`rescore` takes `-days` only), so
    the golden comparison of every stored column stands in. Observed, unchanged and pre-existing: `mean` and `last` read a
    store error as a missing value in `loadNight` (HRV, respiratory rate, SpO2, resting HR); changing that is its own PR.
  - **C4 `trainImport`** (#119, #120): 15 golden cases plus a lease test (status, headers, raw body, stored state,
    outbox rows, metrics, log lines), `trainImport` 101 to 45 lines and `finishImport` 69 to 21; the goldens of #119 pass
    unchanged. `sync.Once` was restored after the first version used `sync.OnceFunc` (it re-panics).
  - **C2 `ApplySync`** (#122, #123): tests plus a statement trace of 16 scenarios (`testdata/applysync_trace.golden`,
    `RYFT_UPDATE_TRACE=1` regenerates); `ApplySync` 136 to 14 lines, longest step 27. The trace and the lock-first
    checks pass against the golden recorded on the old code. One mutant survived and is equivalent (duplicate ids not
    skipped in `dedupeDeletions`: `= ANY($2)` deletes the row once).
- **Why:** golden fixtures catch a moved number, not a moved statement order or a moved lock; the characterisation catches
  those.
- **Remaining long functions** are not decided here (L1, see STATUS).

## D178 — The clock-change days are characterised as they are, not fixed (hardening Phase 2, C2; #122)

- **Finding (pre-existing, found while characterising `ApplySync`):** the next day and the day before of a row are
  computed as the start plus or minus 24 absolute hours, in `ApplySync`'s deletions (`store/apply.go`), `planFold`
  (`store/fold.go`) and the ingest handler's `touchedDays` (`cmd/ingest/main.go`). On a day with a clock change that is
  not the neighbouring local day, so a neighbouring day is not queued. Four shapes in Europe/Berlin 2026: autumn next day
  (00:30 CEST 10-25, +24 h = 23:30 CET 10-25, so 10-26 is not queued); autumn day before (23:30 CET 10-25, -24 h = 00:30
  CEST 10-25, so 10-24); spring next day (23:30 CET 03-28, +24 h = 00:30 CEST 03-30, so 03-29 is skipped); spring day
  before (00:30 CEST 03-30, -24 h = 23:30 CET 03-28, so 03-29). The day before applies to a workout with a session; the
  autumn next-day shape is also pinned for a night HRV sample. Effect: a score is not recalculated after a deletion or an
  upload on the neighbouring day until something else queues it.
- **Decision:** #122 and #123 are refactors and pin the behaviour **as it is** in `TestApplySyncDeletedRowsDays`; the pins
  do not endorse it. The code at `origin/main` cd7970c still has `Add(24 * time.Hour)` in the three places (checked; the same at d924dd7).
- **Follow-up, not built:** one helper that computes the neighbouring local date from the date (`AddDate(0, 0, ±1)` on
  the local date), used in `touchedDays`, `deleteSamples`/`deleteWorkouts` and `planFold` together, with its own `D`
  entry; the pinned autumn case then flips to two days and the others to the full set. The `touchedDays` table of C3 pins
  the same four shapes so the three places cannot drift apart.

## D179 — A Grafana alert rule group holds at most 20 rules; a script guards it (#131)

- **Why (2026-11-05):** `make alerts-apply` was refused by Grafana Cloud's ruler: `per-user rules per rule group limit
  (limit: 20 actual: 39)` for group `ryft`. mimirtool rejected the load, so nothing was written and the live group
  stayed the older, smaller set (D175).
- **Decision:** the 39-rule group `ryft` became three groups along the file's own section comments: `ryft` (11 rules),
  `ryft-pipeline` (14), `ryft-ops` (14 in #131; 17 on main now, with the admin and invite alerts of #126 and #127). With
  `ryft-admission` (13) and `ryft-admission-intended` (12, in its own file `admission-intended.yaml`), both unchanged,
  `ryft.yaml` holds four groups; counts from `scripts/check_rule_groups.sh` on main: `ryft-ops` has room for one more
  under the 18 guidance. Only
  `- name:` / `rules:` header lines were inserted; no rule moved or changed, and the first group keeps the name `ryft`,
  so the load replaces the live group with a disjoint subset and adds two. `scripts/check_rule_groups.sh` counts `alert:`
  and `record:` items per group (block and flow style, comments ignored) and fails above 20 (`RULE_GROUP_LIMIT`) and on a
  group named twice in a file; `make alerts-check` runs it on `ryft.yaml` and `admission-intended.yaml` before promtool,
  so the CI `monitoring` job fails too. `docs/OBSERVABILITY.md` → Alerts: keep a group at 18 or fewer.
- **Consequences:** a renamed or dropped group stays live in Grafana until it is deleted there. Nothing is deployed to the
  cluster by the change; the rules reach Grafana only through the user's `make alerts-apply`.

## D180 — Argo CD's ClusterRoles are an allowlist, and everything else that decides what it may do is guarded (T12-f; amends D120; #47, merged 2026-11-05, **not applied**)

- **Decision:** the application controller's and argocd-server's ClusterRoles in `infra/aws/kubernetes/argocd.tf` are
  explicit rules derived from every synced render (25 controller rules, 13 server rules at merge; server read-only
  cluster-wide), not the chart's `*`. No `escalate` on any ClusterRole, `bind` on one name only
  (`messaging-topology-metrics-auth-role`), `escalate`/`bind` on the four operator Roles by name, nothing on VAP/VAPB,
  `secrets`, `pods/exec`, `impersonate` or `deletecollection`; `resource.respectRBAC: strict`, `exec.enabled: false`,
  the ApplicationSet controller at 0 replicas.
- **Amends D120** (the rules-only allowlist is not the whole surface): `extraObjects`, `controller.roleRules`,
  `createClusterRoles`, Argo CD's own RBAC and login settings, any `{{`, non-ASCII or control character in a value (the
  chart renders values with `tpl`, and a line break, U+2028, U+2029 or U+0085 starts another YAML document), a `set` or a
  second values document, and role bindings written in Terraform all decide what Argo CD may do. They are guarded by
  `modules/argocd-values-guard` as a **precondition** of `helm_release.argocd` (an error of plan and apply; a `check` block
  only warns); the release takes the guard's output as its only values, and a postcondition requires that (a plan-time check
  only while its inputs are known: no computed value in the release's values or `set*`). The kind run adds `argo-bindings`,
  `argo-extra-objects`, `argo-inventory` (the whole render counted by kind and namespace) and `argo-tf-bindings` (a
  tripwire, not a guard). The key allowlist is two levels deep plus a few listed maps; the dangerous variants are canned
  test cases, so a variant nobody wrote down is not tested for, and the guard edited together with its tests is caught only
  by review (`.github/CODEOWNERS`).
- **Update/patch/delete on the four RBAC kinds stays without `resourceNames`** (a fresh cluster needs `create`): limiting
  them narrows but does not close the route of a written ClusterRole bound to `system:serviceaccounts` or
  `system:authenticated` (or an aggregation-labelled ClusterRole). Not applying it is a scoping choice, not a proof of
  unsafety; it is documented as open (OPERATIONS → "What stays open", item 6).
- **What is true once this is applied (today the chart's `*` role is the live one):** a stolen controller token can no
  longer grant itself write on the admission policies through RBAC. "Argo CD cannot switch off the admission layer" is **not** true until P6 and P12 are both in Deny and this
  change is applied (P12 is #121, open; P12 judges names only, so the RBAC route needs P6 and P12 together). With
  authentication mode `API` (#118, open) the `aws-auth` route closes too.
- **Rollback** is `git revert <squash-sha>` (this repository squash-merges), which also removes the guard; a partial hand
  rollback is refused by it on purpose. A new operator Role needs Server-Side Apply; the UI no longer shows the live
  manifest of a webhook configuration. The plan's human view hides the values but the saved plan holds them in clear (the
  admin password's bcrypt hash): never commit or paste `argocd-rbac.tfplan`, delete it after the apply.
- **State:** merged; `terraform apply` of `infra/aws/kubernetes` is the user's Step 0 (OPERATIONS → Deploy and roll back →
  "What Argo CD may no longer do", and the PR body). **Kind runs:** the last full-mode `admission-e2e` run on #47 was
  42004329007 on `c5af15b` (success). The final head `0f1402c` changed the comments of `argocd.tf` only (plus 23 lines of
  tests and docs); there was **no full-mode run on it**. The ci-mode `admission` job passed on `0f1402c`. The PR was marked
  ready at 10:11:33 UTC and merged at 10:12:20 UTC on 2026-11-05.

## D181 — The Terraform scan of the kind run is a tripwire, and a foreign tree needs its provenance (amends D152; #114, #116)

- **Amends D152's wording** "refuses a module with a provisioner, `data "external"`, `data "http"` or a `*.tf.json`":
  `scripts/lib/tf_scan.py` is a small HCL lexer (comments removed, strings and heredocs blanked) that stops at
  `provisioner`, `alias`, `exec`, `config_path(s)`, `shared_config_files`, `shared_credentials_files`,
  `credential_process`, `postrender`, `web_identity_token_file`, `local-exec`/`remote-exec`, `data "external"`,
  `data "http"`, a `\u` escape, any `*.tf.json`, and (#116) the file-reading functions (`file`, `templatefile`,
  `filebase64`, `filemd5`, `filesha*`, `fileset`, `fileexists`, `pathexpand`, `abspath`), `path.cwd`, `path.root`, any `::`
  function and the data sources `local_file`, `local_sensitive_file`, `terraform_remote_state`, also in downloaded
  modules. `*.tftest.hcl`, `*.tftest.json`, `*.tfmock.*` and tfvars of the tree are deleted. A file is exempt from the
  function check only when byte-identical to this checkout's; in GitHub Actions the file functions are allowed with a
  logged notice (the runner holds none of the user's credentials) and the downloaded modules' `examples/`, `tests/` and
  `test/` directories are not scanned (Terraform does not load them).
- **This is a tripwire, not a refusal to rely on:** an aliased provider is not mocked by the test header, `env -i` does not
  stop an absolute-path read of `~/.aws` or `~/.kube`, and HCL is a language. What contains the risk is a runner or a
  machine without credentials (D152's "Not a sandbox").
- **Provenance:** a `--repo` that is not the running checkout is refused unless its HEAD commit is on an `origin/*` branch
  of this checkout (`origin/pr/*` and `origin/pull/*` never count; a `remote.origin.fetch` other than the default refspec
  is refused) and its tracked files are unmodified; the copy is made with `git archive` from that commit. `--force` /
  `FORCE=1` overrides with a loud warning. `TF_VALUES_CONTAINER=<terraform image by digest>` optionally runs Terraform in a
  container that mounts only the work directory (`--cap-drop ALL`, `no-new-privileges`, `--network none` for the test); that
  path is tested with a fake engine only and has **not** been run against a real container (#114).
- **`scripts/promote_only.sh`** (the predicate that can skip the required `admission` job) reads the diff in two states
  (the four exact header lines of a plain change of the one overlay file, then content lines checked against fixed shapes),
  balances each hunk's pins and policy literals, and answers no on more than one merge base, an invalid calendar date, more
  than one hold per group, or `$(` or a backtick in a reason.

## D182 — The RabbitMQ operators are namespace-scoped by kustomize patches over the vendored release (T12-g; implements D120; #51)

- **Decision:** `OPERATOR_SCOPE_NAMESPACE=ryft-rabbitmq` on both Deployments (Cluster Operator 2.23.1, Messaging Topology
  Operator 1.20.4) as strategic-merge patches keyed by container name; their cluster-wide ClusterRole and
  ClusterRoleBinding (`rabbitmq-cluster-operator-role`, `messaging-topology-manager-role`) are deleted by kustomize patches
  and replaced by Roles and RoleBindings with the same rules in `ryft-rabbitmq` (`scoped-rbac.yaml`). The vendored files
  and `SHA256SUMS` are untouched (D97: an upgrade stays a file swap). Neither operator can then read Secrets
  (`DATA_ENCRYPTION_KEY`, database URLs, `ADMIN_API_KEY`) or update or exec pods outside `ryft-rabbitmq`; admission cannot
  see reads, so this is the only control for them.
- **A check, because kustomize does not fail on an unmatched patch target:** `scripts/check_operators_scope.sh` in
  `make k8s-validate` fails if a ClusterRole grants `secrets`, `pods`, `pods/exec` or `*`, if any ClusterRoleBinding other
  than the metrics token-review one remains, if either Role or RoleBinding is missing, or if a manager container lacks the
  scope. `ryft-rabbitmq` became a destination of the `ryft-operators` project. Rollback: revert and let Argo sync it
  first; leave the project's extra destination in place.
- **Needed live:** each Role carrying every verb the operators need is visible only in a running cluster (symptom:
  `forbidden` in an operator log); OPERATIONS → RabbitMQ has the post-sync checks.

## D183 — T12-e's binding-state signal is kube-state-metrics' native collector; claims m and o (amends D151; #55, #121)

- **Amends D151's "Claim m disproved" bullet,** whose consequence "T12-e needs another binding-state signal" no longer
  holds: T12-e shipped in #55 (merged 2026-11-04) with kube-state-metrics' **native** `validatingadmissionpolicybindings`
  collector (existence and live actions; the chart adds the RBAC), which is what `deploy/monitoring/k8s-monitoring.yaml`
  enables and what `AdmissionBindingMissing`, `AdmissionBindingNotDenying`, `AdmissionBindingDrift` and
  `AdmissionBreakGlass` read (D120's "Signals" bullet already says so). What D151 recorded stays true: custom-resource-state
  exports CustomResourceDefinitions only.
- **Observed on the open #121** (draft; kind run 42004326289, workflow `admission-e2e`, mode full, head 4b9f739: 83 pass,
  0 fail, 2 skipped): `claim-m-native` passes (for each of the 13 `ryft-*` bindings the info series exists and the
  `validation_action` series are exactly one per entry of `spec.validationActions`, value 1). **Claim o is disproved
  for the policy as it was tested:** with P12 in Deny on that kind cluster (kube-apiserver 1.36.4), neither the controller's
  nor argocd-server's SelfSubjectAccessReview was refused. That is all the run measured. The reason #121 gives is that the
  review kinds (`selfsubjectaccessreviews`, `subjectaccessreviews`, `localsubjectaccessreviews`, `selfsubjectrulesreviews`,
  `tokenreviews`, `selfsubjectreviews`) are on kube-apiserver's hard-coded exclusion list, which the policy plugin consults,
  since Kubernetes 1.30; that is **read from the sources** of release-1.30 and v1.36.0, not measured. What P12 does with
  it is decided in #121, not here.
- **Alerts:** the series budget is about 300 of the free tier's 10k; the admission alerts stay quiet until the chart is
  enabled, except Pod Security refusals and the liveness alerts.

## D184 — A client that hangs up no longer fails the JWKS fetch; the admin `503` for an unknown key id stays (amends D153)

- **Considered and rejected: the admin routes answering an unknown key id inside the refresh limit with the generic
  `401`** (D153's "Known and accepted" bullet; built in the first version of #141 and withdrawn after its security
  review). Two reasons:
  - **Its premise was false.** It assumed that with the mapping a `503` on `/v1/admin/*` proves an outage. It does not:
    the key lookup ran on the request's context, jwkset fetches an unknown key id on `context.WithTimeout(requestCtx,
    1 s)`, and the transport recorded the cancelled fetch of a client that hung up as a failed fetch. Anyone could so make
    the last fetch "failed", get the `503` back, and count `jwks_unavailable`, which `AuthUnavailable` pages on (true on
    every route on main before this entry).
  - **It is worse in the case it is for.** During a key rotation the operator was not told about, a flood of forged key
    ids holds the global refresh limiter, so the operator's own token with the new key id would get `401`, refresh,
    `401` again, and the page signs out (a local revoke), where the `503` asks for a retry.
- **The `503` stays** on the admin routes as on the user routes. It means "the api could not complete a key fetch (or the
  database check) for this token", not that an outage is proven; API.md, OPERATIONS and OBSERVABILITY say so.
- **Decision instead, the root cause in `internal/auth` (api and ingest):**
  - `Supabase.Verify` calls the keyfunc with `context.WithoutCancel(ctx)`: a fetch an unknown key id starts no longer
    ends with the client. It stays bounded by jwkset's 1 s (`RateLimitWaitMax`, which also bounds the fetch) and the
    HTTP client's 10 s; the context's values stay. A request whose client left may finish its key lookup (at most 1 s).
  - The transport records only a `200`. A failure is recorded by jwkset's refresh error handler
    (`RefreshErrorHandlerFunc`, keyfunc's log line kept word for word), which sees the whole refresh: no answer, another
    status, or a `200` whose body is not a key set (that was counted as a working fetch). A refresh cut short by its
    own context being cancelled (the service stopping) is not recorded. One that ran out of its time is: after the
    detach that can only be the fetch's own bound, a JWKS slower than 1 s, and treating it as healthy would answer a
    real rotation with `401 unknown_key` on the user routes (a sign-out).
  - Behaviour change: a client that disconnects mid-refresh no longer makes later unknown key ids `jwks_unavailable`,
    and a `200` with an undecodable key set now makes an unknown key id a `503` instead of `401 unknown_key`. Nothing
    changes for a valid token, an expired one, an unknown key id inside the limit (`503 jwks_refresh_limited`) or an
    outage (`503 jwks_unavailable`). `AuthUnavailable` and its test are unchanged.
- **Not done:** a refresh limiter per caller (the limiter stays global, so a flood of forged key ids still delays a
  rotated key by up to a minute, answered with retryable `503`s); JWKS stale-while-revalidate (STATUS, Phase 3).

## D185 — Only Traefik and the smoke hook reach the services on 8080; the ingress-nginx peer is gone (supersedes D16's third bullet; #140)

- **Decision:** port 8080 of the services is admitted from exactly two peers. **Traefik** in `kube-system` (pods
  `app.kubernetes.io/name: traefik`) for api, ingest and web, and **the PostSync smoke pod** (namespace `ryft-smoke`,
  `app: smoke`, `deploy/k8s/base/smoke`) for api, ingest, scoring and notify (`deploy/k8s/base/<service>/networkpolicy.yaml`
  on `origin/main` at `da869d0`). No other peer reaches 8080.
- **What changed (#140, merged 2026-11-05 17:27 UTC):** api, ingest and web also admitted 8080 from namespace
  `ingress-nginx` / pods `app.kubernetes.io/name: ingress-nginx` ("if you run that instead"). Nothing deploys
  ingress-nginx: the only Ingress controller is Traefik in `kube-system` (the `helm_release.traefik` in
  `infra/aws/kubernetes/addons.tf`; k3s's default locally, D24). The peer was an unused way around Traefik: a pod in a
  namespace named `ingress-nginx` with that label could call the services directly and set the rightmost
  `X-Forwarded-For` entry, which `httpx.ClientIP` and the admin per-address limiter (D155) take as the one Traefik
  appended. #140 removed that one peer from the three policies and nothing else; `grep ingress-nginx` over `deploy/` and
  `infra/` now finds nothing.
- **D16 is out of date elsewhere too:** its first bullet says Prometheus reaches `:8080`; the metrics collector scrapes
  `/metrics` on **9090**, from namespace `monitoring` (base policies) and, on EKS, from the VPC range
  (`deploy/k8s/overlays/eks/metrics-from-nodes.yaml`, the host-network collector, D51), not on 8080. Its Cloudflare tunnel
  peer no longer exists in `deploy/`. Its backup bullet is not re-checked here.
- **Would change:** moving to another Ingress controller changes the policies and this decision in the same PR.
- **Verification after the sync** (#140's body, the owner's read-only checks: `grep -c ingress-nginx` on the three
  namespaces' NetworkPolicies `0`, `argocd app get ryft-platform` Synced and Healthy, `GET /v1/me` `401` and `/` `200`
  through Traefik, `make smoke-prod`): given to the owner; the result is **not verified**.

## D186 — Vault Community Edition in the cluster replaces HCP Vault Dedicated (amends D45, D46; #145, #146, #147, #151, #152, #153; the owner, 2026-11-05/06)

- **Decision:** RYFT's secrets move from HCP Vault Dedicated (Enterprise namespaces `admin/ryft/<svc>`, public endpoint) to
  Vault Community Edition **2.2.1** in namespace `vault` on ryft-prod-euc1: three replicas with integrated storage (Raft),
  auto-unseal by AWS KMS (D189), Raft snapshots to S3 (D192). Reasons: the HCP cost line goes, the public Vault endpoint and
  HCP's TokenReview calls into the EKS API go, and the whole secret path lives in git and Terraform. Workloads keep reading
  the Kubernetes Secrets that VSO syncs, so Vault is not on the request path: an outage stops syncs and rotations, not
  running pods. HCP Terraform stays the state store (D56) and is the second copy of every value.
- **The owner decided (plan.md, 2026-11-05/06):** the server is a Terraform add-on, not an Argo CD app (D188); **dual-write**
  to both Vaults until decommission (D191), not a freeze of HCP; **BUSL-1.1 accepted** (internal use) and CE's "latest minor
  only" support, so a minor upgrade is planned every few months; **Vault 2.2.1** by digest with chart 0.34.1, which is
  tested up to Vault 2.0.4 and so runs outside the chart's matrix; the operator logs in with **OIDC and Google Workspace**,
  not the design's userpass with TOTP (D193); recovery keys **2-2-1** over three places (D203); Vault's logs go to Grafana
  Cloud (D197); the import service's and monitoring's operator objects move to automatic apply (D200-D202); the EKS public
  endpoint is narrowed after HCP is gone (D205).
- **Order and gates.** `infra/aws` keys and bucket (#146) before the add-on (#145); then the bootstrap, then `write_k8s`
  (PR 3b), then one cutover PR per group (`vso_on_k8s`, one name per PR), a 14-day soak, then the decommission of HCP (PR 6, 6b),
  **only on the owner's explicit go**, after a fresh `vault_diff.sh` with zero differences and a restore drill. Before the
  bootstrap and before PR 3b four gates must hold (OPERATIONS → Vault → Hard gates):
  - **G1** D180 Step 0 (#47) applied, and P12 (#121), P13 and the `vault` branches of P1, P2 and P3 in **Deny**. Merged
    means disabled, then Audit; neither stops an Argo CD controller token from running a pod in `vault` as the service
    account `vault`. P12 cannot go to Deny alone: #121's chart render and `admission.tf` precondition refuse it unless P6
    (`operators-cluster`), P1 (`namespaces`) and P2 (`workloads-templates`) are in Deny too, the **general** `ryft-*` bindings.
    #121 is a stale draft (`4b9f739`; a trial merge with `main` conflicts in 19 files). Order: #47's Step 0 applied; #121 rebased
    (it merges second: above chart 0.5.1, 18 bindings, 13 policies, P1's in-scope list reconciled); a fresh full-mode
    `admission-e2e` run on a tree containing #47; #121 marked ready, reviewed, merged, its decision given a number (D206 is
    next); the chart enabled; P6, P1, P2 to Deny, then P12. The `vault` bindings and P13 can go to Deny at any time.
  - **G2** the monitoring stack sits inside Vault's trust boundary (D194). Accept that or reduce it: the owner's call, **no
    decision is recorded here**.
  - **G3** never `vault login` through `kubectl exec`; `Initialized true` before the owner's own init means stop and wipe.
  - **G4** `prevent_destroy` on the namespace and both Helm releases (done in #145).
- **Amends D45** (one Vault namespace, one `auth/kubernetes` mount and one long-lived `vault-auth` reviewer token per
  service: replaced by D187 on the CE side; the nine tokens and their cluster role bindings go at the decommission) **and
  D46** (VSO's connection target changes per namespace; the add-on itself stays).
- **State (2026-11-06):** #146 applied by the owner; #145, #151, #153 merged, **not applied**; nothing reads the in-cluster
  Vault. STATUS → Vault CE migration (2026-11) has the ordered steps.

## D187 — Isolation by mount, role and policy instead of namespaces (amends D45; #151; reserved names #147, #153)

- **Decision:** CE has no namespaces. Each service gets a KV v2 mount `kv-<svc>`, a policy `<svc>` that reads only
  `kv-<svc>/data/config` (rabbitmq also `kv-rabbitmq/data/amqp-user-*`; no `metadata`), and a role `<svc>` in the **one**
  `auth/kubernetes` mount, bound to exactly its namespace and service account with audience `vault` and today's TTLs (3600 s,
  maximum four times that). One auth mount, because per-service mounts would share the same reviewer and cluster and add no
  isolation. The demo password moves to `kv-operator`, which no role's policy names.
- **Kubernetes auth is in-cluster:** `kubernetes_host = https://kubernetes.default.svc`, Vault reviews tokens as its own
  service account (`system:auth-delegator`), no reviewer JWT, no CA. The same `random_*` values feed both Vaults (D191).
- **The snapshot job's identity** (differs from the design, which named the policy `vault-snapshot`): role `vault-snapshot`,
  bound to `vault/vault-snapshot`, audience `vault`, revocable **service** tokens of 10 minutes (TTL and maximum 600), policy
  **`snapshot`** only and **no default policy**: `read` on `sys/storage/raft/snapshot` and nothing else (restore stays
  break-glass). Created in `infra/vault` (`k8s.tf`, written from PR 3b on), not by the snapshot PR. Such a token cannot revoke
  itself, so the job does not try (D192).
- **Names:** service names must be canonical (`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`) and `default`, `root`, `admin`, `terraform`,
  `vault-snapshot`, `snapshot` and `operator` are refused (a validation; `vso.reservedServices` of the admission chart refuses
  the matching `kv-` mounts in the namespace that would map to them: #147, and `snapshot` in #153). The mount formula maps
  `ryft-monitoring` and `monitoring` to the same `kv-monitoring`; admitted, because the role binds the namespace.
- **State:** merged, nothing written: `committed_write_k8s = false`.

## D188 — The Vault server is a Terraform add-on, not an Argo CD application (amends D94's list of add-ons; #145)

- **Decision:** `helm_release.vault` (`hashicorp/vault` 0.34.1, tarball sha256 pinned in the tests, image
  `docker.io/hashicorp/vault:2.2.1@sha256:962a…`) and `helm_release.vault_extras` (the local chart `charts/vault-extras`: the
  Certificates, NetworkPolicies, PDB, service-registration Role and, from #153, the snapshot CronJob) in
  `infra/aws/kubernetes/vault.tf`, beside VSO and cert-manager. Argo CD would have needed write on StatefulSets and CronJobs,
  a binding to `system:auth-delegator`, a project for a namespace that is not `ryft-*` and an image outside renderpolicy:
  each widens what a stolen controller token can do, and the server holding every credential is the worst place to widen it.
- **How it is held:** 3 replicas, `updateStrategy: OnDelete`, `wait = false` (an uninitialised Vault is not ready by design,
  D196, and waiting would fail every first apply), `prevent_destroy` on the namespace and both releases (removal is two
  reviewed steps), Pod Security `restricted`. Five **preconditions** (plan and apply fail): the alias resolves to a key of this
  account and region; none of the words the chart's start script `sed`-replaces is in the config; a tripwire against AWS
  credential paths in the values (a tripwire, not a proof); one certificate name per replica; no LoadBalancer or NodePort.
- **Before the apply (#145, #153):** the SDK injector webhook's `excludedNamespaces` gain `vault` and
  `vault-secrets-operator-system` (`deploy/monitoring/k8s-monitoring.yaml`, rolled out by the monitoring apply), and the
  Fleet Management pod-log pipeline and Beyla must exclude `vault` (D197); Beyla's probes read process memory.
- **Consequences:** a chart or image change needs the owner's apply, and OnDelete updates are manual anyway (D204). The
  association, namespace, extras and chart order themselves in one apply. Disaster-recovery order: Argo CD's wave 0 waits for
  VSO. Chart 0.34.1 with Vault 2.2.1 is **not verified at runtime**.
- **State:** merged, **not applied**. Plan expectation **from `main`: 11 to add, 1 to change, 0 to destroy**: #145's seven plus
  #153's four (`module.vault_snapshot_pod_identity`: role, policy, attachment, association); `vault_extras` is created at 0.2.0 with
  the snapshot CronJob, which fails until the role `vault-snapshot` is written (D187); `cluster_issuers` 0.2.0 → 0.3.0 is the change.

## D189 — KMS auto-unseal through EKS Pod Identity; the keys and the bucket outlive the cluster (#146, #145, #153)

- **Decision:** the seal is `awskms` with the key **ARN** (from the alias, never the alias; a precondition requires this
  account and region) and the region in the stanza. SDK v2's default chain finds the Pod Identity credentials: no static keys,
  no IRSA annotation. Role `<cluster>-vault-unseal` may `kms:Encrypt`, `kms:Decrypt`, `kms:DescribeKey` on that key only,
  through the association `vault/vault`; its trust policy also requires the session tags `kubernetes-namespace=vault`,
  `kubernetes-service-account=vault` and `eks-cluster-arn` = this cluster.
- **In `infra/aws` with `prevent_destroy` (#146):** the unseal key, a **separate snapshot key** (so the snapshot job never holds
  the key that unwraps Vault's root key) and the bucket `ryft-prod-euc1-vault-snapshots-<account>`: private, versioned,
  SSE-KMS with the bucket key, `BucketOwnerEnforced`, current objects kept 30 days and old versions 7 more. The bucket denies
  non-TLS requests and any put that does not name the snapshot key's ARN; #153 adds a third deny, `DenyPutWithoutIfNoneMatch`
  (a put without `If-None-Match` is refused: create-only).
- **Key policy:** the account administers (IAM decides who uses a key, so roles can be rebuilt without touching the keys), and
  `NoDeletionOrDisable` denies `kms:ScheduleKeyDeletion` and `kms:DisableKey` to every principal, root included, because
  `prevent_destroy` disappears with its block. An **optional** allowlist (`vault_unseal_allowed_principal_arns`, default
  empty) limits the unseal key's cryptographic use to named principals, with a `check` that warns when Vault's role is
  missing; it stays off until Vault has unsealed with its role, because a wrong list keeps Vault sealed.
- **Consequences:** losing the unseal key makes Vault's data and snapshots unreadable; recovery is a fresh Vault plus
  `infra/vault` from state (hours, no credential lost). A teardown of `infra/aws` targets the cluster and the network and
  leaves the keys and the bucket. Rolling back #146 after the apply is wrong: deleting the blocks destroys the aliases and the
  bucket settings (infra/aws README → Destroying). Cost about +$2 a month. A `check` warns on a non-`ON_DEMAND` node group (D204).
- **State:** **applied by the owner on 2026-11-06: 11 added, 7 changed, 0 destroyed.** The 7 were drift of the node group and the
  add-ons (ENI/CNI, CoreDNS, kube-proxy, EBS CSI, pod identity agent, metrics-server, node group release 1.36.4-20261012 →
  1.36.5-20261031), applied by mistake against #146's stop rule; the cluster stayed healthy and `make smoke-prod` was green (the
  owner's report, not verified here; the seven addresses are in the HCP Terraform run log). The pod-identity role and the association
  come with #145 (not applied). **Not verified:** the credentials reaching the seal at runtime; that EKS sets the three
  request tags for this association; `UploadPart` is probably denied by the key-header rule (the job uses one `put-object`).

## D190 — Vault's TLS comes from a CA of its own; every namespace requests its own `vault-ca` (amends D98; #145, #151, #147)

- **Decision:** a second cert-manager CA, `ryft-vault` (a self-signed bootstrap issuer, the root `ryft-vault-ca` in
  `cert-manager`, ECDSA P-256, ten years; `charts/cluster-issuers` 0.3.0, `ryft-internal` untouched), signs
  `vault/vault-tls` (the 18 service and pod names plus `127.0.0.1`; one year, renewed 30 days before) and one `vault-ca`
  Certificate per RYFT namespace. That Secret's `ca.crt` is the VaultConnection's `caCertSecretRef`; Argo CD cannot write
  Secrets, and a literal CA in git would need it. The leaf is inert (`commonName: vso.<ns>`, no SAN, and `ryft-vault` is no
  CA the broker trusts). A separate CA, because leaves of `ryft-internal` are a TLS factor at the broker (D98).
- **Amended in #151:** the generator writes the `vault-ca` Certificate into every overlay on **both** targets, before any
  namespace moves, and the literal CA Secret (`vault_ca_bundle_b64`) is retired at once (a validation refuses it: it would
  fight cert-manager). The Argo CD project `ryft` ignores the Secret `vault-ca` as an orphan, which also hides a hand-made one.
- **Reload:** the Secret is mounted as a directory and `tls_reload_interval = "5m"` (new in 2.2.0) picks up renewals, no
  sidecar. **Not verified:** that renewal is picked up. P13 (D195) limits what `ryft-vault` may issue; **until P13 is in Deny
  any namespace can issue from it.**
- **Amends D98:** its internal CA is no longer the only one; the broker's rule is unchanged.
- **State:** the Certificates exist after #145 is applied and the overlays are applied and committed (STATUS).

## D191 — One `infra/vault` root writes both Vaults during the migration; git says which namespace reads which (#151)

- **Decision:** a second configuration of the `vault` provider (alias `k8s`) reaches the in-cluster Vault only through the
  owner's `kubectl port-forward`: a loopback address (validated), a CA file of its own, `skip_tls_verify = false`, and an
  **ephemeral** 1-hour token in `TF_VAR_vault_k8s_token` (in neither plan nor state). Every CE object is a new address that
  reads the same locals and `random_*`, so the values reach both Vaults and the migration is a copy, not a rotation. Every
  apply writes both Vaults until the decommission, so a rollback never hands out a stale credential.
- **Two committed locals** switch the CE writes on (`committed_write_k8s`) and move namespaces (`committed_vso_on_k8s`, a list
  of service names). **One switch per PR.** Preconditions: a name must be a service and needs `write_k8s`; `write_k8s` needs
  the token. `test_override_targets` exists for `terraform test` only and warns if set.
- **While `write_k8s` is false the plan makes no request to the CE Vault**, pinned by a test with the real provider against a
  closed port. The two shells (vault and Terraform) are never mixed.
- **Rejected:** a second root, which needs either a cross-state move of the secret values (D56's failure) or a second state
  holding every credential.
- **State:** merged; both switches off. Expected plan with the committed defaults: 9 to add, 9 to destroy, all generated files.

## D192 — Raft snapshots every 6 hours to S3 by two pinned upstream images; the upload is create-only (#153, #146, #151, #155)

- **Decision:** a CronJob `vault/vault-snapshot` in `vault-extras` (`17 */6 * * *`, `concurrencyPolicy: Forbid`, Job deadline
  600 s, Pod Security `restricted`). RPO is 6 hours. An init container (the server's own image) logs in with Kubernetes auth as
  role `vault-snapshot` (D187), saves from `vault-active` (a save through a standby fails), runs `raft snapshot inspect`, and
  **does not revoke** its token (no default policy; it expires in 10 minutes). The snapshot lives in a memory-backed
  `emptyDir` and is removed on every exit, SIGTERM included. An upload container (AWS CLI 2.39.5, multi-arch index digest) does
  one `aws s3api put-object` with `--if-none-match '*'`, `--expected-bucket-owner`, `--server-side-encryption aws:kms
  --ssekms-key-id <full ARN>`, `--bucket-key-enabled` and `--checksum-sha256`. Not a custom image or Go code.
- **The checksum (#155, vault-extras 0.2.1):** the init container hashes the snapshot (SHA-256, hex, a file beside it in the
  `emptyDir`) between the save and the inspect. The upload checks that hash (64 lowercase hex characters), converts it to
  base64 of the raw digest with POSIX `printf` octal escapes (no `xxd` in the CLI image), checks the result is 44
  characters, and sends it as `--checksum-sha256`; the hex value stays in the metadata `sha256`. S3 stores the object only if
  the bytes it receives have that hash, so the stored object is what was hashed and then inspected. Replaces
  `--checksum-algorithm SHA256`, with which the CLI hashed the stream itself at upload time (an unsigned trailer) and so
  checked the transfer only. With a precomputed checksum the CLI signs the payload, so `XAmzContentSHA256Mismatch` is
  possible again beside `BadDigest` (OPERATIONS → Vault → Snapshots).
- **The job's AWS role** (`vault_snapshot_pod_identity`, `infra/aws/kubernetes`): `s3:PutObject` on `<bucket>/snapshots/*`
  (with `s3:ResourceAccount` and the key-ID condition) and `kms:GenerateDataKey` on the snapshot key (`kms:ViaService` = S3,
  encryption context = the bucket). No get, list, delete or decrypt. The Pod Identity token is mounted in **both**
  containers, so the init container could use the role too; the role can put snapshots and nothing else.
- **Guards:** P2 admits the AWS CLI image **only in a pod whose service account is `vault-snapshot`** (D195); the bucket
  refuses a put without `If-None-Match` (D189), so a stolen job identity cannot overwrite a snapshot; the template refuses to
  render without digests, with an alias, or with a key of another account or region.
- **Alerts:** `VaultSnapshotStale` (critical, 13 h) and `VaultSnapshotFailing` (D194). The lifecycle deletes the last good
  snapshot after 37 days without a new one, so this alert is the only thing between a broken job and an empty bucket.
- **Restore** needs the same KMS key. A restore drill in kind is a ticket, not built.
- **State:** merged, **not applied**. **Not verified:** S3 conditional writes and the SHA-256 checksum against this bucket
  policy; whether S3 asks for `kms:Decrypt` when it reuses a cached bucket key; Pod Identity credentials in a CronJob pod;
  that `kubectl create job --from=cronjob` sets `lastSuccessfulTime`.

## D193 — Vault administration: port-forward, OIDC with Google Workspace, no root token, an hour-long Terraform token that is admin-equivalent (#151; amended by D197, D203)

- **Decision:** no Ingress and no LoadBalancer; the API is reachable only by `kubectl port-forward`, from a standalone terminal,
  never an agent's shell. Init gives 5 recovery keys with threshold 3 (D203). The **root token is revoked** after the bootstrap.
- **Departure from the design (userpass with TOTP) by the owner's decision:** OIDC against Google Workspace, an internal OAuth
  client with the CLI's loopback redirect only. The role `admin` binds `hd = ryftapp.de`, the operator's numeric `sub`
  (`bound_subject`, checked **fail-closed** after every write), and `max_age` 10 minutes. Tokens last 1 hour (2 at most) and are
  bound to `127.0.0.1`. The second factor is 2-Step Verification with security keys. An `enroll` role (5-minute tokens, deleted
  after use) reads the `sub`. No policy is attached to identity entities or groups. A login must not depend on Google alone
  during an incident, so **break-glass is `vault operator generate-root`** with the recovery keys; a use is to page
  (`VaultRootTokenUsed`, D199, **not built**: until then nothing pages and the drill finds the two root logins in the audit log),
  and a foreign attempt in progress is cancelled and treated as an incident.
- **Which Google account** (a dedicated Workspace user such as `vault-admin@ryftapp.de`, recommended, or the existing account
  hardened) is **an open question to the owner**, not decided.
- **The bootstrap files** (OIDC config, policies `admin` and `terraform`, the token role `terraform`) are committed in
  `infra/vault/bootstrap/`, held to an exact allowlist by tests, and written into Vault by hand.
- **The Terraform token** comes from the token role: policies `default` and `terraform` (allowed: `terraform`; disallowed: `admin`, `root`), 1 hour, **not renewable**, `token_bound_cidrs
  127.0.0.1/32`. The policy is generated and uses **exact paths only**, because Vault canonicalises policy names on write but
  matches ACL paths as written, so the design's globs were bypassable (`ADMIN`, `Terraform`, `admin%20`). It may write only
  the services' policies and `snapshot`, and only the services' roles and `vault-snapshot`, each role with its own policy,
  namespace and service account only; the auth mount stays `kubernetes` and in-cluster; no tune may switch audit HMAC off
  (`audit_non_hmac_*`, `passthrough_request_headers`, `allowed_response_headers`, `listing_visibility`, and `token_type` on the
  auth mount). It has nothing on audit, seal, Raft, generate-root, OIDC or identities, and on tokens only what `default` gives (look up, renew
  and revoke itself; the role's token is not renewable).
- **The token is still admin-equivalent for its hour:** it reads every credential, and a rewritten policy plus that role's
  Kubernetes token is any right. Residual: `vault secrets enable -audit-non-hmac-request-keys=…` succeeds under the token,
  because the keys travel inside `config` at creation. Covered by a `k8s.tf` test, the post-apply baseline and (not built) the
  Loki rules of D199.
- **State:** the files are merged; the bootstrap is **not run**. **Not verified:** that 2.2.1 still enables audit devices over
  the API with these options; Google's `iss`, `hd` without the `email` scope and `auth_time` for `max_age`; that the Admin
  console user ID equals the OIDC `sub`; the loopback binding (the connection's peer as `127.0.0.1` through containerd's
  port-forward: if it is `::1`, all three bound files fail at the first login, which does not lock the bootstrap out);
  generate-root under auto-unseal.

## D194 — Vault metrics without a token, admitted by NetworkPolicy to named peers; the alerts are gated on "initialised" (#145, #153, #155)

- **Decision:** `unauthenticated_metrics_access` on the listener lets every node answer `/v1/sys/metrics` (standbys would
  redirect, and a scrape token would live where Fleet's remote config can read it, D51). The `alloy-deployment` collector
  scrapes it over TLS with `vault-ca` from `monitoring`, behind a keep list (`ryft/vault`), and a second scrape of
  kube-state-metrics for namespace `vault` (`ryft/vault-state`) adds `kube_pod_labels` with the pod labels `vault-initialized`,
  `vault-sealed`, `vault-active`. Sealed is read from readiness (a sealed pod exports nothing).
- **The NetworkPolicy names pod-network peers:** the snapshot job's pods and the Raft peers (8200/8201); VSO and the collector
  each behind a value, **off by default**. The collector peer is the Terraform variable `vault_collector_peer` (default
  `false`), set to `true` only after the owner's own init, the root token revoked and G1-G4 holding, and false again before a
  restore into a fresh cluster. `peers.vso` stays off until the first cutover. No ipBlock ingress.
- **Correction to the design:** the policy governs pod-network peers only, not `kubectl port-forward` or traffic from a node's
  own address (kubelet, very likely host-network pods). And even initialised, port 8200 answers more than the metrics without
  a token: `sys/health`, `sys/seal-status`, `sys/leader`, starting or cancelling a generate-root or rekey attempt (completing
  one needs recovery shares) and the login endpoints. Before the init the collector peer would reach the unauthenticated
  `PUT /v1/sys/init`, hence the variable.
- **Trust boundary (G2, D186):** alloy-daemonset is privileged with hostPID and can read the memory of every pod; alloy-operator
  and VSO read Secrets cluster-wide. Vault is therefore as safe as the monitoring stack and VSO. The Art. 32 description must
  not say Vault is isolated from the monitoring vendor. Accepting or reducing this is the owner's decision (open).
- **Alerts:** group `ryft-vault`, 11 rules (D179's limit is 20), each with a firing and a quiet promtool test: `VaultSealed`
  (warning), `VaultSealedQuorum`, `VaultUnavailable`, `VaultNoActiveNode` (critical), `VaultRaftPeersBelow3`,
  `VaultSnapshotStale` (critical), `VaultSnapshotFailing`, `VaultAuditFailing` (**critical**), `VaultVolumeFilling`,
  `VaultUpdatePending` (info, D204) and `VaultScrapeDown`. The 7-day readiness gate is replaced by "this Vault has been
  initialised" (a pod labelled `vault-initialized=true` in the last hour, or a CronJob success, which outlasts an outage of
  every pod), so an uninitialised Vault (D196) pages nothing.
- **Amended (#155): the label half is not durable.** Vault's Kubernetes service registration starts every process as
  initialized=false, sealed=true and sets `vault-initialized=true` again only on unseal (as read from Vault's source in the
  #153 re-read; to verify in the kind drill). The label therefore means "unsealed at least once since this process
  started": after every pod restarts and stays sealed it lapses an hour after the last unsealed sample, and only the
  snapshot success holds the gate. So the **first snapshot, by hand, is a precondition of the alerts**: right after the
  init and PR 3b's apply, before `make alerts-apply`, and again after every restore or re-bootstrap (a rebuilt CronJob
  has no `lastSuccessfulTime`). The collector peer closes the pod-network path only; the host-network `alloy-daemonset`
  very likely still reaches 8200 (to verify), so G3's "`Initialized true` before your own init: stop" covers the rest.
  Known gap: with the StatefulSet gone, `VaultUnavailable` and the server and kubelet branches of `VaultScrapeDown` are
  silent by design. `PodRestarting` covers `ryft-.*|vault`; `CertificateExpiring`
  covers `vault/vault-tls`. Series budget under 65.
- **State:** merged (#145, #153), **not applied**. **Not verified in the cluster:** the scrape, the `alloy-deployment` and
  VSO pod labels, KSM's endpoint labels, `kube_pod_labels` with Vault's labels, `kubelet_volume_stats_*` from Fleet (if absent,
  drop `VaultVolumeFilling` and the kubelet branch of `VaultScrapeDown`), `vault_token_count*`.

## D195 — The admission layer covers namespace `vault` and the chain of the `ryft-vault` issuer (amends D120; #147, #153)

- **Decision:** the chart `admission-policy` goes 0.2.3 → 0.5.0 (#147) → 0.5.1 (#153): **12 policies, 17 bindings**. P1 holds
  `vault` to Pod Security `restricted`. P1, P2 and P3 get **bindings of their own for `vault`** (`<name>-vault`; the general
  ones are `NotIn [vault]`), in step A on `audit`, so that the `vault` bindings can go to Deny independently of the `ryft-*`
  rollout and gate G1 can be met on its own. `AdmissionPodDenied` covers `ryft-workloads-pods-vault`; `admission_intended.sh
  --check` now fails when `AdmissionBindingMissing`'s threshold differs from the binding count.
- **P2 in `vault` judges images only:** every container, init, ephemeral container and image volume must match `images.vault`
  (2.2.1 by exact digest) or `images.awsCli`, each one literal reference with a full digest (no alternation, group or
  repetition in the chart guard). #153 pins `images.awsCli` and admits it **only in a pod whose `serviceAccountName` is
  `vault.snapshotServiceAccount`** (`vault-snapshot`). Commands and service accounts in `vault` are bounded by RBAC (only
  Terraform writes there) and P12; the Vault image is refused in `ryft-*`.
- **P3 in `vault`:** no ingress ipBlock; egress ipBlocks only the public shape on 443 (no 5432), the VPC CIDR on 443 (API
  server) and the Pod Identity agent `169.254.170.23/32` on 80: tightenings of the design text.
- **P4** admits the union of the HCP and CE fields during the cutover, judged field by field (address list, `caCertSecretRef`
  absent or `vault-ca`, Vault namespace absent or under `admin/ryft/`, mount `kv` or `kv-<service>`); **the pairing is not
  enforced** (a mix fails closed at TLS or login). It refuses the reserved mounts (D187). The decommission empties
  `vso.kvMount` and `vso.vaultNamespacePrefix`, and then only the CE fields pass.
- **P13 `ryft-vault-trust`** (step A, `audit`) guards the chain: Certificates with `secretName` `vault-ca`, `vault-tls` or
  `ryft-vault-ca`, every Issuer and ClusterIssuer, and Kubernetes CSRs for a `ryft-vault*` signer. Only `vault/vault-tls` and
  `<ns>/vault-ca` (no SAN-bearing key) may be issued from the issuer; the chain's Secrets may be written only by those
  Certificates; the ClusterIssuers `ryft-vault` and `ryft-vault-bootstrap` are pinned; **Argo CD's identities may write only
  Issuers that are exactly `selfSigned: {}`** (an Issuer of type `vault` or `acme` would make cert-manager send a Secret's
  value to a server); CertificateRequests for the issuer and their status only as the cert-manager service account. **Not held
  by P13:** a Secret written directly (RBAC), and Argo CD writing a well-shaped Certificate in `vault` (P12).
- **Amends D120:** its eleven policies become twelve; `vault` and the `ryft-vault` chain are inside the layer.
- **State:** merged with `enabled: false` in `admission-values.yaml`: **nothing is live**, and the first apply of the chart
  starts all 17 bindings on `audit`. `make admission-celtest`: 960 cases, 0 failures. **Merge order with #121 (P12, chart
  0.3.0, an open stale draft):** #147 and #153 merged first, so #121 bumps above 0.5.1 and sets 18 bindings and 13 policies
  (`--check` fails if missed); D186's G1 has the order for enabling and for Deny. The VSO and alloy pod labels in the NetworkPolicy fixtures are placeholders.

## D196 — Vault's probes, budget and placement: alive when sealed, ready only when serving (#145)

- **Decision:** liveness is `/v1/sys/health?standbyok=true&sealedcode=204&uninitcode=204&haunhealthycode=204&removedcode=204`
  after 60 s, 6 × 5 s (so a sealed or uninitialised pod, a standby that cannot reach the leader (474) and a removed node (530)
  are alive, not killed); readiness is `/v1/sys/health?standbyok=true` (initialised, unsealed, active or standby). The
  user's draft had the two paths the other way round. The Services publish ready pods only; `vault-internal` publishes all.
  Standbys advertise `https://<pod>.vault-internal.vault.svc:8200` (`$(VAULT_K8S_POD_NAME)`, not `$(HOSTNAME)`, which the
  chart defines after `VAULT_API_ADDR`).
- **Own PDB** in `vault-extras` (the chart's PDB is off): `minAvailable` 2 (quorum) with `unhealthyPodEvictionPolicy:
  AlwaysAllow`. The trade-off: a pod that is not Ready can always be evicted, which keeps an uninitialised or sealed Vault
  from blocking every drain, but an unsealed voter that flaps NotReady can be evicted while another pod is down. **Amended by D204.**
- **Placement:** one pod per node (the chart's anti-affinity) and per zone (`topologySpreadConstraints`, `minDomains` = the
  replicas, `DoNotSchedule`: with nodes in fewer zones than pods a pod stays Pending). `terminationGracePeriodSeconds: 30`.
  The service-registration Role is `get, update, patch` on `vault-0..2` only (the chart's had every pod in the namespace).
- **Consequences:** an uninitialised Vault is three pods Running and `0/1` ready, by design, and nothing alerts (D194).
  **Not verified:** the PDB and zone spread under a real drain; service registration at runtime (a failure is silent: only
  the pod labels and `auth can-i` show it).

## D197 — Vault's logs go to Grafana Cloud through the collector's own pipeline, shipped off until the DPA is accepted (amends D193; D52 and D51 unchanged for `ryft-*`; #153, #145)

- **Decision (the owner accepted the recommendation):** Vault's server log (JSON, `info`) and its `stdout` audit device are
  shipped by `alloy-daemonset` from the node's container log files to the stack's hosted Logs (14 days). The pipeline
  (`podLogsViaLoki`) is in the collector's values in git, limited to namespace `vault`, with the labels `cluster`,
  `namespace`, `pod`, `container`, `job="ryft/vault"` and `stream`, no structured metadata. **No CloudWatch sink.** The PVC
  audit file stays the complete local record. The audit log holds no app user's data; the operator is a pseudonymous OIDC
  `sub` (D198).
- **Shipped OFF.** It is switched on by a later PR (the Loki URL, `podLogsViaLoki.enabled: true`, the key `LOKI_USERNAME` in
  `infra/vault`) only after the owner has accepted Grafana Labs' DPA and added the **record of processing** entry. The record
  must name the transfer mechanisms: the UK is a third country with an adequacy decision and the DPA lists US entities and
  sub-processors (**to verify**). Vault also holds the smoke user's and the App Review demo account's e-mail addresses as KV
  values (HMAC'd in the audit log).
- **Mandatory before the add-on is applied (D188):** Fleet Management's pod-log exclusion `ryft-.*` → `ryft-.*|vault` and a
  Beyla exclusion of `vault` (OPERATIONS → Fleet exclusions of vault; the heading was "Before the Vault add-on is applied"), then an Explore check that `{namespace="vault"}`,
  Beyla series and Tempo return nothing.
- **Limits:** the Loki copy is not tamper-proof (anyone with `logs:write` can push `stream="audit"` lines); operator sessions
  show `127.0.0.1`. **Not verified:** the Fleet UI paths and Beyla's exclusion syntax, the pipeline end to end.
- **State:** merged (#153), switched off.

## D198 — Vault's audit: two file devices, raw logging off, no request headers, nothing over the network (#151, #153)

- **Decision:** the bootstrap enables `file` at `/vault/audit/audit.log` and `file` with `file_path=stdout`, both with
  `log_raw=false hmac_accessor=true format=json` set explicitly; Vault serves while one device records. No `socket` or `syslog`
  device and no sidecar (an undrained socket stalls Vault). The three request headers a fresh Vault audits (`correlation-id`,
  `x-correlation-id`, `user-agent`) are deleted, so no request header is audited. No mount sets `audit_non_hmac_*` (D193).
- **The operator's identity:** the OIDC roles use `user_claim = "sub"` and `bound_subject`, map no email, name or groups, request
  no extra scopes and set `verbose_oidc_logging = false`, so every audit line names the operator by a pseudonymous number.
  `log_raw` on would hand every credential to a third party; `vault audit list -detailed` is the check.
- **State:** the options are written by the bootstrap, **not run**. `VaultAuditFailing` is critical (D194).

## D199 — Log-based Vault alerts in a Loki rule group of their own (#153; **decided, not built**)

- **Decision:** the log rules that metrics cannot give (a sealed pod exports nothing, a hung audit device counts no failure)
  are a group `ryft-vault-logs` in the stack's Loki ruler, counted by `check_rule_groups.sh` (D179). Proposed content, not
  final: `VaultAuditConfigChanged` and `VaultUnsealFailing` (critical); `VaultRootTokenUsed`, `VaultPermissionDeniedBurst`,
  `VaultRaftTrouble` and `VaultAuditLogsMissing` (warning); from #151: any write naming `audit_non_hmac` (critical), and writes
  to `sys/policies/acl/*`, `auth/kubernetes/(role|config)`, `sys/auth/*`, `sys/mounts/*` outside an apply window or by a token
  other than display name `token-terraform` (warning).
- **Not built:** mimirtool cannot check Loki rules; the follow-up needs `lokitool` and a test over lines captured in the kind
  run. Until it exists and the logs are switched on (D197), nothing watches `sys/audit*`, and a use of the root token or of
  generate-root pages nothing today.

## D200 — The import service's operator objects are an Argo CD application (amends D95's waves; the owner; **decided, not built**)

- **Decision:** `deploy/argocd/apps/vault-<key>.yaml`, project `ryft`, wave 4 (ticket V7a). Nothing waits on it. P7's `vault-<x>`
  pattern, the project's `ryft-*` destinations, the controller's ClusterRole and P12 already admit it, so it gains no power.
  The owner's `kubectl apply -k` for it ends; its workload is not in git yet.
- **State:** not built. Acceptance: the app Synced and Healthy with no diff at adoption, before cutover 5i.

## D201 — monitoring's operator objects are an Argo CD application in a project of their own (amends D51, D95; the owner; **decided, not built**)

- **Decision:** `vault-monitoring`, wave 4, project `ryft-monitoring`: destination `monitoring`, and only VaultConnection,
  VaultAuth, VaultStaticSecret and Certificate; no cluster-scoped kind. P7 gets a fixed entry, P12 a carve-out for those four
  kinds in `monitoring`, and renderpolicy binds the project to that path (ticket V7b). The monitoring cutover is then a merge,
  like every other group. **Rejected:** deploying the collector chart on merge through Argo CD or a CI identity.
- **State:** not built; the project is applied by hand (D95), and the admission values change with an apply of
  `infra/aws/kubernetes`.

## D202 — The Grafana Cloud collector is a Terraform add-on in `infra/aws/kubernetes`, which also owns namespace `monitoring` (amends D51, D94's add-on list; the owner; **decided, not built**)

- **Decision:** `helm_release.grafana-cloud` (k8s-monitoring, pinned; values in `infra/aws/kubernetes/values/`), adopted by an
  `import` block, `wait = false`. The namespace (Pod Security `privileged`) moves from `infra/vault` (the owner's `state rm`)
  to `infra/aws/kubernetes` (`import`). The monitoring apply target is removed (ticket V7c). Chart and values changes take the
  owner's apply, like every add-on. DR order: namespace and chart, then `infra/vault`, then Argo CD.
- **Why not Argo CD:** the chart needs privileged host DaemonSets, cluster roles that list Secrets and a mutating webhook; a
  stolen controller token would be node root. A CI deploy identity was rejected: cluster admin, reachable from a public
  repository, and it would keep the API endpoint open to GitHub's address ranges.
- **State:** not built. Until it is, the monitoring apply target stays the way the collector, the injector exclusion (D188) and
  the Vault scrape (D194) reach the cluster.

## D203 — Vault's recovery keys: one custodian, three places, no place holds a threshold (amends D193; #151, the owner)

- **Decision:** five shares, threshold 3, in three places: one password-manager vault and two on paper, one of them off site. The
  split is **2-2-1**; no place holds more than two, so losing any one place leaves three and stealing any one yields at most
  two (with all five in one password manager the threshold protects only against a corrupted item). **The map of which share is
  where is in the password manager, not in the repository.** Paper shares are written from the screen, never through the
  clipboard. PGP-encrypted shares only with two hardware keys.
- **Break-glass** is `vault operator generate-root` through a port-forward (D193). A yearly drill with two sets of three shares
  covering all five proves every share (the page, `VaultRootTokenUsed`, is D199 and not built: until then the drill finds the two
  root logins in the audit log). A lost or exposed place means a rekey the same day.
- **Note:** `docs/work/2026-11-05-vault-ce/addendum-1.md` §3 still names the places; the public docs are generic.

## D204 — Vault runs on on-demand nodes; node maintenance only with a rolled StatefulSet (amends D196; #146, #145, #153, the owner)

- **Decision:** the node group stays `ON_DEMAND` (checked with `kubectl --context ryft-prod-euc1 get nodes -L eks.amazonaws.com/capacityType`); a `check`
  in `infra/aws` (`stateful_quorum_needs_on_demand`, #146) warns on Spot, because two interruptions at once lose the Raft
  (and RabbitMQ quorum-queue) quorum. Updates are `OnDelete`, so a drain recreates a pod from the current template: every chart
  or image change is rolled by hand (standbys first, step-down, the old active last) **before** node maintenance, and
  `VaultUpdatePending` (info) fires after 24 h (#153). Managed node group updates are never forced. The soak drill replaces a
  standby's node, then the leader's, then runs one node group version update.
- **Open, not decided:** the design proposed a PDB of `maxUnavailable: 1` with the default eviction policy. What shipped in
  #145 (D196) is `minAvailable` 2 with `AlwaysAllow`, and #151 asks whether to keep it or move to `IfHealthyBudget`.
  This entry records the shipped one.
- **Consequences:** a manual drain leaves a Vault pod Pending when no other node is in its zone (the zonal volume pins it); a
  NotReady node keeps its pod Terminating (force-delete only once the node is confirmed down); a lost PVC needs `raft
  remove-peer` first.

## D205 — After HCP, the EKS public endpoint admits the operator's addresses only (the owner; **decided, not built**; ticket PR 6c)

- **Decision:** once HCP's TokenReview calls are gone (PR 6), the only outside clients are the operator's tools and local
  Terraform runs. `endpoint_public_access_cidrs` becomes the operator's IPv4 `/32`s plus the NAT gateway addresses, and a
  `check` warns while `0.0.0.0/0` is listed. The precondition is private endpoint access, without which the nodes lose the API.
  `infra/aws` uses only the AWS provider, so a wrong list is fixed from anywhere with AWS credentials (Terraform or `aws eks
  update-cluster-config`). **Rejected:** a fully private endpoint (VPN, bastion) as new moving parts; CI gets no cluster
  credentials.
- **State:** after the decommission (PR 6), as PR 6c, in one reviewed tfvars edit, a plan with one in-place update, the
  owner's apply and a 24-hour watch. Not started.

*D206 is the shutdown of 2026-11-10 (`docs/DECOMMISSION.md`, branch `infra/decommission`; not merged into this
history). The rebuild of 2026-11-13 follows (`docs/REBUILD.md`, `docs/work/2026-11-13-rebuild/`).*

## D207 — The rebuild: the in-cluster Vault is the only Vault (supersedes D191 and the cutovers of D186; amends D187, D190; the rebuild PR)

- **Context:** HCP Vault Dedicated was deleted with the shutdown, and every Terraform state but the zone's is empty. The
  migration machinery of D186 and D191 (dual-write, `write_k8s`, `vso_on_k8s`, cutovers 5a-5i, `vault_diff.sh`'s HCP mode,
  PR 6/6b) has nothing left to migrate from.
- **Decision:** `infra/vault` writes the in-cluster Vault only, from an empty state. There is one provider (the
  port-forward's loopback address, the CA file, `TF_VAR_vault_k8s_token`, pinned against the environment fallbacks), one
  `auth/kubernetes` mount reviewed by Vault's own service account, and one `kv-<svc>` mount, policy and role per service
  (D187). No Vault namespaces, no reviewer JWTs or their ClusterRoleBindings, and no `ryft.dev/vault-namespace` label.
  Every generated VaultConnection names `https://vault.vault.svc:8200`. VSO's peer on 8200 is the variable
  `vault_vso_peer` (the twin of D194's `vault_collector_peer`, default `false`): both stay closed until the operator's
  own init is done and the root token revoked, then open together in one tfvars edit (OPERATIONS → Vault → Bootstrap
  step 11, plan 1 to change), and both go back to `false` before a restore or a lost volume's rebuild. So during the
  init window no other namespace's pod reaches the unauthenticated `sys/init`. The HCP variables are retired with a validation that fails the plan and names the line to delete. Every
  `random_*` keeps its address, so the data key and the demo password can be imported (D211).
- **Order:** the committed overlays are generator output (the repo guard admits no hand edit), so this PR keeps the
  old ones. The user's first `infra/vault` apply (REBUILD step 7) writes the new ones, and a follow-up PR commits them,
  adds back the test that holds them to the generator, and drops HCP's address from `vaultAddresses`
  (`docs/work/2026-11-13-rebuild/followup-overlays.md`). Argo CD's root app is applied only after that merge (step 8).
- **Kept from main:** the add-on (D188), the CA (D190), the audit devices (D198), metrics and alerts (D194), snapshots
  (D192), probes and placement (D196, D204). **Moot:** D199 is still not built; D200-D202 and D205 stand as decided, not
  built.

## D208 — Vault's seal: Shamir by default, `awskms` one variable away (amends D189, D203; **the user confirms**)

- **The user's words:** "I keep the unseal keys local in 1Password." Built as the default: `vault_seal = "shamir"` in
  `infra/aws/kubernetes` renders no seal stanza, no unseal Pod Identity role or association, and no lookup of the KMS
  alias. The server pods have no AWS identity and no egress out of the cluster (vault-extras 0.3.0). The init is
  `-key-shares=5 -key-threshold=3`, and the shares and the initial root token go to 1Password.
- **Consequence:** every Vault pod that starts (node rotation or loss, eviction, OOM) stays sealed until it is unsealed
  by hand with three shares. A sealed pod does not vote, and two sealed pods lose the Raft quorum. The workloads keep
  their synced Secrets (VSO only syncs), so the users notice nothing, but nothing syncs or rotates until the quorum is
  back. The PDB (`minAvailable` 2 of ready pods) stops a second drain, so node maintenance needs the operator.
  `VaultSealed` pages for every restart.
- **Custody (amends D203):** an unseal needs three shares each time, so 1Password holds a threshold (one item per share).
  The paper copies are the backup against losing 1Password. Whoever has 1Password (three shares) and any path to 8200
  (a port-forward, a pod or a node that reaches it) has Vault. D203's 2-2-1 split stays right for `awskms`, where the
  shares are recovery keys and rarely used.
- **What Shamir does not protect:** a running, unsealed Vault holds its keys in the server's memory, so node root and
  privileged hostPID pods (alloy-daemonset, G2) can read them under either seal. Shamir protects a stopped or sealed
  Vault and its volumes and snapshots: nothing outside the shares opens them.
- **The alternative, built (D189):** `vault_seal = "awskms"`, one `infra/aws/kubernetes` apply (the role, the association,
  the stanza and the KMS egress), then `vault operator unseal -migrate` pod by pod. After that the shares are recovery
  keys. The unseal key stays in `infra/aws` under Shamir (about $1 a month), so the switch needs no `infra/aws` apply.
- **Why Shamir by default:** it is what the user asked for. It also takes the parts of D189 that were never verified
  (Pod Identity reaching the seal on 2.2.1, the session-tag trust) off the rebuild's critical path, and no AWS
  administrator can unseal Vault. **Recommendation:** Shamir for the rebuild. Move to `awskms` if unseals by hand
  become a burden (more than one a week, or nights).

## D209 — The operator's login without Google Workspace: a generate-root session, no OIDC (amends D193; **the user confirms**)

- **Decision:** there is no standing login. A session is `vault operator generate-root` with three shares (an OTP; the
  token decoded locally), then a one-hour orphan admin token bound to `127.0.0.1` (token role `admin`,
  `bootstrap/token-role-admin.json`), and the root token is revoked at once. The terraform token is the admin token's
  child (token role `terraform`). In the audit stream every session is a root token followed by one admin token, and
  any other pattern is an incident.
- **The admin token cannot outlive its session** (`bootstrap/admin.hcl`, pinned by an exact-allowlist test): it denies
  `auth/token/create`, `auth/token/create-orphan` and `auth/token/create/*` except `auth/token/create/terraform` (a
  deny of the glob, because ACL paths match case-sensitively and a deny of `create/admin` would let `create/ADMIN`
  through), every `auth/token/roles/*`, `sys/auth/*` and `sys/remount` (a moved auth mount would escape the blocks
  below), and it may only read and list policies (with `path "*"` a policy write would let it lift its own denies),
  every auth method's roles and config (`auth/+/role/*`, `auth/+/config`: a Kubernetes role with `token_policies =
  ["admin"]`, or a re-pointed `kubernetes_host`, is a login that outlives the session), and `identity/*` (an entity or
  group with policies). It saves a snapshot but restores none (`snapshot-force` denied, the plain restore read-only:
  either brings back or hands over who logs in). A tune of an auth mount stays: it changes the lifetime of a login that
  exists, capped by each role's `token_max_ttl`, and adds none. Writing any of the others is a root token's, in a
  generate-root session before it mints the admin token: the bootstrap, adding a service (the policy `terraform`), the
  403 repair and the disaster recovery (its throwaway root token) say so. Found by the security re-review of the PR.
- **Trade-off:** about two minutes of ceremony per session, and no credential at rest besides the shares. It needs a
  port-forward, so cluster access as well.
- **Alternatives, each a reviewed change before use:** (1) the initial root token kept in 1Password: simpler, but a
  standing credential that never expires and works without any share; (2) OIDC with a personal Google account later
  (the `oidc-*.json` files stay as that option, now without the `hd` binding and needing a Google Cloud project of the
  user's own); it adds Vault's egress to Google. **Recommendation:** the session, as built.

## D210 — The hard gates for a rebuild "as it was" (amends the gates of the Vault CE plan; **G2 is the user's**)

- **Blocking:** G3 (never `vault login` through `kubectl exec`; `Initialized true` before the user's own init, or an
  `already initialized` init, means stop and wipe, and a follower that does not show vault-0's cluster identity gets no
  share) and G4 (`prevent_destroy` on the namespace and both releases, in the code; and on `random_bytes.data_key`,
  D211).
- **Blocking procedure in G1's place: a verified pod.** The security review found the gap G1 leaves: without admission in
  Deny, a pod created in `vault` with Vault's labels joins `svc/vault-active`'s endpoints, and a share or a token sent
  there goes to it. So no share and no token goes anywhere but a port-forward to `pod/vault-N`, checked first to be
  controlled by the StatefulSet `vault` (by uid), to run only the pinned image digest and, for a login or Terraform, to
  carry `vault-active=true`, and checked again after the forward starts (OPERATIONS → Vault → **A verified pod**, the
  session shell's `vault_forward`). The two peers stay closed until the init is done (D207).
- **Not blocking, follow-up:** G1, the admission layer in Deny for `vault`. In production the chart was disabled before
  the shutdown (`enabled: false`), and under Shamir no pod can reach a seal key or decrypt the Raft data. An Argo CD
  token could already create a pod in any `ryft-*` namespace and mount its `ryft-secrets`. Follow-up: the chart on in
  Audit, then the `vault` bindings and P13 in Deny (they can go alone), then #121's P12. **Recommendation:** do that
  follow-up soon after the testers are back, and before `vault_seal = "awskms"` (then G1 blocks again: a pod in `vault`
  as the service account `vault` reaches KMS). Putting the bindings in Deny before step 7 would be safer still, but the
  chart was disabled in production before the shutdown, so switching it on and into Deny would add a second unknown to
  the rebuild's critical path.
- **The user's call:** G2, the monitoring stack inside Vault's trust boundary (alloy-daemonset privileged with hostPID,
  alloy-operator and VSO reading Secrets cluster-wide). **Recommendation:** accept it for the rebuild, with D197's Fleet
  exclusions of `vault` (pod logs, Beyla) checked before the collector starts (REBUILD step 9). The Art. 32 description
  must not claim Vault is isolated from the monitoring vendor.

## D211 — The data key and the demo password come back from the old state (**the user confirms**)

- **Decision:** `scripts/recover_data_key.sh` reads the newest state version of `ryft-prod-euc1-vault` that still holds
  `random_bytes.data_key["api"]` (and with `--demo`, `random_password.demo`). It goes through the HCP Terraform API
  (the token and every request URL, the signed state download URL included, in curl's stdin config, never in argv) and
  writes a 0600 file, after `tmutil addexclusion` on its directory on macOS (a local snapshot taken while the file exists
  still keeps it for about a day). It prints a version, a date, a fingerprint and the key's length, never the value. A
  404 says that the workspace is gone **or** hidden from this token, and the user confirms in the HCP Terraform UI
  before treating the key as lost. `random_bytes.data_key` has `prevent_destroy` (the state is its only copy after the
  import); the demo password does not, so it can still be rotated with `-replace`. The user imports both values before the first plan, with the
  output sent to `/dev/null`, and compares fingerprints (OPERATIONS → Vault → The first apply). The values then live in
  their resources' state, with nothing to remember on later applies. The stored Apple tokens keep decrypting, and App
  Store Connect's demo login stays valid.
- **If the versions are gone:** the plan creates a new key. A one-off statement in the SQL editor (REBUILD step 8, before
  the api starts) deletes the tokens sealed before 2026-11-11 and clears them from tombstones, so the reconcile loop no
  longer retries revocations it cannot decrypt (an ERROR per tombstone every 15 minutes, and `AccountDeletionIncomplete`
  without end). A tester's token comes back at their next interactive Sign in with Apple. Accounts deleted before then
  are not revoked at Apple, and the tester can remove the grant in iOS Settings. **No migration:** a migration would run
  in every database, including those whose key is fine.
- **Recommendation:** recover. The fallback is the cost of losing it.

## D212 — No mail for ryftapp.de until a provider is chosen (amends D142; **the user picks the provider**)

- **Decision:** the mail records in `infra/aws/dns` are variables whose default says "no mail": a null MX `0 .` (RFC
  7505), SPF `v=spf1 -all`, DMARC `v=DMARC1; p=reject; adkim=s; aspf=s` (no `rua`, since no mailbox exists), and no
  DKIM and no site verification. Google Workspace's values are the example in `terraform.tfvars.example`. From the
  current state the plan is 0 to add, 3 to change, 1 to destroy (the DKIM record). Nobody can send mail as the domain,
  and every mail to it bounces at once, instead of reaching a deleted mailbox.
- **Consequence:** the Impressum (§5 DDG) and the privacy policy name `support@ryftapp.de`, so mail must work again
  before, or soon after, the testers are back. Supabase Auth SMTP, the budget alerts and `acme_email` need an address
  that receives mail. A new provider is one tfvars block and an apply, with DMARC starting at `p=none` and a real `rua`.
- **Update 2026-11-14 (D213, D214): the mail decision is made.** `support@ryftlab.de` runs on Microsoft 365 through
  GoDaddy, live since 2026-11-14, on the new domain. Its records are code in `infra/aws/dns/mail.tf`; the no-mail
  default and its variables are gone, and so is the old zone.

## D213 — The domain is `ryftlab.de`, a hard cut (**the user's decision**, 2026-11-14)

- **Decision:** `ryftlab.de` replaces `ryftapp.de` everywhere, before any apply of the rebuild (PR #161): the hosts
  `api.ryftlab.de`, `argocd.ryftlab.de` and `rabbitmq.ryftlab.de`; the contact `support@ryftlab.de`;
  `PRIVACY_POLICY_URL` `https://ryftlab.de/privacy` (base `config.env` and the code default); the push payloads' links,
  the invite link base and the operator page's origin (`ADMIN_WEB_ORIGINS`, CORS). **A hard cut:** no alias, no
  redirect, no AASA on the old domain. Both domains stay registered at GoDaddy. `ryftlab.de` is delegated to a new
  Route 53 zone. `ryftapp.de` keeps GoDaddy's nameservers and leaves Terraform: the old zone `Z08455293REDHBC9QW5MZ` and
  its six records are destroyed by the next DNS plan (the block `aws_route53_zone.this` is removed, and
  `prevent_destroy` guards only a configured block). The new zone is `aws_route53_zone.ryftlab_de`, again with
  `prevent_destroy`. ExternalDNS's and cert-manager's IAM stays scoped to one zone, the one `var.domain` names in
  `infra/aws/kubernetes` (now `ryftlab.de`, looked up by name).
- **Legal texts:** only the domain and the contact change, in the text in force (2026-10-26), the Impressum and the
  support pages. No new `PRIVACY_POLICY_VERSION`; `status` and `effective` stay. The archived 2026-10-20 text keeps its
  words, as the record of what was consented to. D214 names what this leaves wrong.
- **Kept on purpose:** the scoring golden generator's UUID namespace seed (`golden_gen_test.go`) is a constant string,
  not a host; changing it would move every golden ID. Dated history (this file, changelogs, `docs/work/`, `web/docs/`)
  keeps the old name.
- **Consequences, outside this repository:** the app needs a build whose base URL is `https://api.ryftlab.de`, that
  accepts only `ryftlab.de` hosts in links and names `ryftlab.de` in its associated domains; the TestFlight build from
  before does not reach the rebuilt production. The demo account is `review@ryftlab.de` (`seed_demo.sh` creates it;
  App Store Connect's review login changes). `SMOKE_EMAIL` may stay as it is (a Supabase sign-in needs no mailbox).
  Supabase's Site URL, the repository variable `SUPPORT_EMAIL` and App Store Connect's URLs move to the new domain.
- **Order** (REBUILD step 1): the DNS apply, every record dug against the new nameservers, the nameservers set at
  GoDaddy, `dig NS ryftlab.de @a.nic.de` shows Route 53, then the rest of the runbook.

## D214 — Mail on Microsoft 365 through GoDaddy, its records as code (amends D212; **the user's decision**, 2026-11-14)

- **Decision:** `support@ryftlab.de` runs on Microsoft 365, bought through GoDaddy, and is live. `infra/aws/dns/mail.tf`
  publishes its records exactly as GoDaddy's DNS shows them: MX `0 ryftlab-de.mail.protection.outlook.com.`, one apex
  TXT set (`NETORGFT21311797.onmicrosoft.com` and `v=spf1 include:secureserver.net -all`), DMARC `p=quarantine` with
  relaxed alignment and reports to `dmarc_rua@onsecureserver.net` (GoDaddy), the DKIM CNAME `selector2._domainkey`,
  `autodiscover`, `email`, `lyncdiscover`, `sip`, `msoid` and the SRVs `_sip._tls` and `_sipfederationtls._tcp`. They are
  public, so they are code, not tfvars; the domain is a local too. CAA stays Let's Encrypt only, now as one set at the
  apex with `issue` and `issuewild` (security review of the domain diff). The old zone's `*.` CAA set is not carried
  over: under RFC 8659 it answered for every name that does not exist, and since it held only `issuewild`, which a CA
  ignores for a normal certificate, those names were unrestricted.
- **Left out:** GoDaddy's parking A records on the apex, `www` (no web, D215), and `selector1._domainkey`, which did not
  resolve on 2026-11-14. The user checks it at GoDaddy; adding it is one commented line in `mail.tf`. Until then a day on
  which Microsoft signs with selector1 fails DKIM (DMARC can still pass on SPF's alignment).
- **Plan:** `infra/aws/dns` 13 to add (the zone, CAA, MX, apex TXT, DMARC, six CNAMEs, two SRVs), 0 to change, 7 to
  destroy (the old zone and its six records). Counted from the code and the old state, not planned.
- **Open, the owner's legal call:** the privacy policy in force (2026-10-26, §5 "Email") says that what is sent to the
  support address is received and stored by Google Workspace. Since this decision it is Microsoft (through GoDaddy),
  and GoDaddy receives the DMARC reports. Correcting that is a change of the text's meaning, so a new version and
  everyone's consent again (`web/CLAUDE.md`); this change does not make it ("only the domain and the contact"). For
  that text the review names what to settle first: GoDaddy is the contracting processor (its DPA, with Microsoft as
  sub-processor); where the tenant stores mail, and on what transfer basis, is unverified, and support mail can carry
  health data (Art. 9). Mail sent to the old support address is no longer received; deletion and export in the app
  still cover Art. 17 and 20.
- **The old domain** (security review): it leaves Terraform, so its safety rests on GoDaddy. Before the destroy, its
  delegation must be GoDaddy's, not the old zone's awsdns servers, or the delegation dangles and can be claimed.
  No-mail records and the transfer lock at GoDaddy are the user's (REBUILD step 1).

## D215 — No web frontend in the rebuild, only the services (**the user's decision**, 2026-11-14)

- **Decision:** `deploy/k8s/overlays/eks` no longer lists `../../services/web` and `web.yaml`. Not deployed: the
  namespace `ryft-web`, the site's pods, the apex and `www` Ingress, their certificate, ExternalDNS's records for them
  and the AASA. The manifests and `web/` stay, on `ryftlab.de`; the image is still built and promoted, and its pin stays
  in the overlay. Adding the two lines back deploys the site (REBUILD → **Optional: the web pod for the legal pages**).
  The user has not chosen a host for the legal pages.
- **Checks kept with the smallest changes:** `check_policy_in_force.sh` reads the overlay's web pin when no web
  Deployment renders and still requires that commit to serve the version in force; `check_registry.sh` allows web to be
  pinned without being rendered and still asks the registry for the pin; the CEL harness appends the `ryft-web`
  Namespace file for P1's cases (as the kind harness already did); `make k8s-validate` validates `services/web` and
  `web.yaml` on their own. P1 still lets Argo CD write the `ryft-web` Namespace.
- **Consequences:** `https://ryftlab.de` has no address. `privacy_policy_url` and the Impressum do not load until a
  host serves them, so the app's links to them fail; no universal links and no password AutoFill association (no AASA);
  the invite links do not open the app. The site's Synthetic Monitoring checks stay unapplied, and the `ryft-site`
  rules (with `SyntheticsMissing`) are silenced until the site is back (REBUILD step 10). Consent to a text nobody can
  open, and an Impressum that is not available (§5 DDG), are not acceptable for anyone but the owner, so REBUILD step 12
  stops before any tester or App Review signs in until `/privacy`, `/de/privacy` and `/impressum` load somewhere.

## D216 — RYFT runs on GCP serverless, its Terraform in HCP org `ryft-lab` (**the user's decision**, 2026-11-14)

- **Decision:** RYFT moves from EKS to GCP serverless. That means Cloud Run, Pub/Sub, Secret Manager, Cloud Scheduler,
  Artifact Registry and Cloud DNS, in project `ryftlab-prod` (no organisation, billing on). The site goes on Firebase
  Hosting in a project of its own, `ryftlab-site` (D225). Nothing stays in the HashiCorp AWS account.
- **Terraform:** it runs in HCP Terraform org `ryft-lab` (`org-aus6gvWumndxZixQ`, the user's own account), with
  CLI-driven workspaces, remote execution and GCP dynamic credentials. The old org `tim-krebs-org` is used only for the
  retirement, one prefixed command at a time.
- **The design:** `docs/work/2026-11-14-gcp/design.md`, accepted by the user the same day (§13).
- **Why:**
  - Since 2026-11-14 an SCP of the HashiCorp org denies `eks:CreateCluster` in account 173003892479.
  - EKS cost about $400–450 a month, and that cost caused the shutdown on 11-10 (D206).
  - In the user's words: "für eine pre-alpha absolut ausreichend". The target is a few euros a month for about ten
    testers.
- **Unchanged:** Supabase (Postgres and Auth, Frankfurt), Grafana Cloud, the Apple keys, the domain `ryftlab.de`
  (D213, D214), the contract's shapes (`docs/API.md`), the outbox (D101) and idempotent handlers (D100).
- **Who decided what (§13):** the platform, the project and the org are the user's. Putting the site in a separate
  project without billing is head-architect's default, and the user can still choose `ryftlab-prod`.
- **Consequences:**
  - PR A1 replaces RabbitMQ with Pub/Sub (D218) and every timer with one tick (D219).
  - A2 brings the Cloud Run runtime and writes D220–D227.
  - B prepares `infra/gcp` and `deploy.yml`, applied by the user only.
  - D3 removes Kubernetes, Argo CD, Vault and `deploy/rabbitmq` once production on GCP passes the smoke (design §10).
  - The decisions of design §10's list are marked superseded or amended by the PR that makes them false.

## D217 — europe-west1 with Cloud Run domain mappings, two API hosts, `min-instances 0` (**the user's decision**, 2026-11-14)

- **Decision:**
  - **Region:** everything regional runs in europe-west1: Cloud Run, Pub/Sub's message storage, the secrets,
    Artifact Registry, Scheduler and the log bucket.
  - **Domains:** the custom domains are Cloud Run domain mappings, which are Preview.
  - **Two API hosts:** `https://api.ryftlab.de` (api) and `https://ingest.ryftlab.de` (ingest, `POST /v1/sync`). The
    app's ingest URL becomes required (`API.md` → Base URLs; a documentation change, no shape change).
  - **Scaling:** `min-instances 0` on every service.
  - **Accepted gaps:** design §5.2's gaps are accepted for the pre-alpha: no Cloud Armor, TLS 1.0 and 1.1 on the
    mapped hosts, no organisation, the one Grafana SA key, request logs at Google, unrestricted egress, and rate
    limits per instance.
- **Why:**
  - The user first said Frankfurt, then chose west1 once he saw the cost. europe-west3 has no domain mappings, and
    its alternative, a global load balancer (~$18 a month *(unchecked)*), would cost several times the rest of the
    bill. west1 is also Tier 1 pricing.
  - A mapping points a host only at `/`, so Traefik's `/v1/sync → ingest` on one host has no equivalent. Hence two
    hosts.
  - The price: a sync about 0.15 s slower and scoring a few days about a second slower *(estimate, unmeasured)*.
    Both stay inside the sync-to-score target (p95 2 min).
- **Who decided what (§13):** the region, the mappings and the two hosts are the user's answers, and so is the
  Grafana SA key. `min-instances 0` and the other gaps of §5.2 are head-architect's defaults, which the user can
  still object to.
- **Revisit if** (design §1):
  - a mapping fails or is withdrawn, or its latency hurts. Then move to europe-west3, or stay in west1, either way
    behind a load balancer;
  - Supabase moves;
  - scoring latency starts to matter (a rescore of many days).
- **Consequences:**
  - Cold starts take roughly 0.5–1.5 s after idle *(unmeasured)*. The app already retries 503s.
  - With request-based CPU nothing runs between requests, so every timer becomes a tick (D219).
  - The 32 MiB sync needs HTTP/2 end to end (D220, A2). Runbook step 9 tests it.

## D218 — Events on Pub/Sub: a topic per key, push with OIDC, a dead-letter topic per consumer (supersedes D97, D102, D104 and D98's AMQP TLS; amends D17, D99, D150; PR A1)

- **Decision:**
  - **Topology:**
    - One topic per event key: `ryft-ingested`, `ryft-session-completed`, `ryft-scored`, `ryft-session-scored`,
      `ryft-refresh`.
    - Each publisher service holds `roles/pubsub.publisher` on its own topics only (D99's matrix).
    - Two more topics: `ryft-notify-wait` and `ryft-tick` (D219).
    - A dead-letter topic per consumer, `ryft-dlq-scoring` and `ryft-dlq-notify`, each with a pull hold subscription
      that keeps letters 14 days.
    - The topology is defined once, in Go (`internal/events/pubsub/topology.go`). `go run ./cmd/pubsub-topology` writes
      `infra/gcp/pubsub.auto.tfvars.json` and `deploy/pubsub-emulator/init.sh`, and `-check` fails on drift.
  - **Delivery:**
    - Push subscriptions to each service's `run.app` URL, with an OIDC token of `ryft-push` and `oidc_token.audience`
      set explicitly to that URL.
    - Retry policy 10–600 s. For push, Pub/Sub may use its push backoff instead.
    - 20 delivery attempts, then the consumer's DLQ.
    - Per-user ordering (`ordering_key = user_id`) on scoring's two topics, published through the regional endpoint
      `https://europe-west1-pubsub.googleapis.com`.
  - **Transport:** `internal/events/pubsub`, stdlib only. It publishes over REST with a token from the metadata
    server, and uses no Google client library. `amqp091-go`, `internal/events/amqpbus` and `cmd/rabbitmq-topology` are
    deleted. `deploy/rabbitmq` stays until D3.
  - **Interface:**
    - `events.Handler` is `func(ctx, key, data) error`, called by the push handler.
    - `Bus` has no `Ready` and no `Close`: a REST publish holds no connection.
    - The status mapping:
      - `nil` → 204.
      - `Permanent` → 204, dropped.
      - Any other error or a panic → 500.
      - The new `events.Bad` → the consumer's own DLQ topic with `ryft-error`, then 204, or 500 when that publish
        fails. A decode failure is `Bad`, and so is a `ryft-key` that isn't the push path's key (filed under the
        path's key).
      - `Defer` → an outbox row with a not-before time (D219), then 204.
  - **The token check (the messaging part of D222):**
    - It runs in the app on every `/push/*` and `/internal/*` of all four services: RS256 only, `exp` required.
    - `iss` must be `https://accounts.google.com` or `accounts.google.com`, which Google's own verifiers also accept.
    - `aud` must equal `PUSH_AUDIENCE` exactly, never the `Host` header.
    - `email` must equal `PUSH_SA_EMAIL`, with `email_verified` true, and `sub` must equal `PUSH_SA_ID`.
    - The keys are Google's JWKS, through `internal/auth`'s keyfunc, not the Supabase parser.
    - A refusal is a 401, or a 503 while the token cannot be checked: no keys loaded, or an unknown key id while
      the last fetch failed. Refusals count in `ryft_auth_failures_total` with the existing reasons.
    - While no keys are loaded, a token fetches them first: at most once every 10 s per instance, within the
      request's deadline and at most 5 s. A cold instance (`min-instances 0`) whose first fetch failed would
      otherwise answer 503 until the hourly refresh, and Pub/Sub would dead-letter the pushes.
    - An unknown key id after the minute's refresh is a 401 `unknown_key` while the last fetch worked, not a 503
      `jwks_refresh_limited`: anyone can send one to the public api and ingest, and a 503 would feed the
      availability alerts. Pub/Sub retries a 401 as well, so a real rotation inside that minute is delivered on a
      later attempt. The Supabase verifier keeps its 503 (A2's runtime ticket).
    - On api and ingest it is the only gate. On scoring and notify it is the backstop behind ingress `internal` and
      Cloud Run IAM (`roles/run.invoker` for `ryft-push` only).
    - `config.Load` refuses `ALLOW_INSECURE_PUSH=true` and `PUBSUB_EMULATOR_HOST` when `K_SERVICE` or `CLOUD_RUN_JOB` is
      set, and a `PUBSUB_ENDPOINT` that is not `https://<name>.googleapis.com` (no port, path or userinfo): the
      access token goes with every publish.
  - **What a message holds and what is taken from it:**
    - No health value in a body. `scored` is `{user_id, day, request_id}`; notify reads the score when it sends.
      A message sits in Google's Pub/Sub up to 7 days, in a dead-letter hold 14 and in notify's waiting rows until
      quiet hours end. Older images' `scored` messages, with the values, still decode.
    - The envelope is the pusher's: a `messageId` that is not 1 to 32 decimal digits is a 400, the subscription
      and a `ryft-key` that is not a key are cut in log lines, and a deferral keeps at most 256 bytes of
      `ryft-message-id`.
    - The `reason` label of `ryft_events_handled_total` is the event's reason only when it is one of
      `events.Reasons`, else `unknown`: an ingested event's reason is in its body.
    - A send no retry can deliver is `events.Rejected` (no topic for the key, an ordered event without a user,
      Pub/Sub's 400, 403, 404 or 413); the outbox sets its row aside at once (D219).
- **Why:**
  - RabbitMQ needs a cluster: three nodes and two operators (D97, D104). The services no longer run on one (D216).
  - Pub/Sub grants publishing per topic, not per attribute, so one topic per key keeps D99's rule ("ingest cannot
    publish `session.completed`") without a broker.
  - Push needs no consumer loop, which request-based CPU wouldn't run (D219).
  - REST on the stdlib adds no dependency, which this repository's rule asks for.
- **Kept:**
  - Events are triggers, and the outbox stays (D101).
  - Idempotent handlers (D100). Pub/Sub delivers at least once and can redeliver after an ack, and exactly-once
    delivery isn't available for push. `ryft-message-id` stays stable per trigger, and nothing dedups on it.
  - `Permanent` is dropped, not dead-lettered (D97's deviation).
  - The key rule: the path's key, which the publisher can't change.
  - D150's replay rule. The marker is `ryft-replayed=true`, and `scripts/dlq.sh` runs on `gcloud`.
  - The name `ryft_nats_redeliveries_total`.
- **Alternatives:**
  - One topic per consumer with the key as an attribute: one binding would let ingest publish any key.
  - Pull subscriptions: they need CPU between requests, so instance-based billing (D217, D219).
  - Exactly-once delivery: not available for push.
- **Consequences:**
  - The retry spacing isn't ours to fix (push backoff), and the attempt count is best effort.
  - Pub/Sub's own dead letters carry no `ryft-error`. The last error is in the consumer's log, by `messageId`.
  - With a dead-letter topic, order "might not be" kept, because forwarding is best effort.
  - A 429 from a saturated scoring counts as an attempt. `PushBacklog` alerts first.
  - A captured token is valid for its hour, and D100 makes a replay harmless.
  - The emulator checks no IAM and no OIDC: Terraform tests pin the matrix, and Go tests with signed tokens pin the
    check.
  - `ryft_amqp_*` and the `unroutable` result are gone. A key without a topic is an `error`.
  - D17 becomes "scoring max-instances 1, one message in flight per user" (concurrency 4, set by the Cloud Run
    runtime, A2/B).
  - Details: `MESSAGING_DESIGN.md`, design §2.

## D219 — One Scheduler tick replaces every timer; the outbox relays inline and has a not-before time (amends D101; PR A1)

- **Decision:**
  - **The tick:**
    - Cloud Scheduler job `ryft-tick`, every 15 minutes, publishes `{}` with `ryft-key=tick` to topic `ryft-tick`.
    - A push subscription per service delivers it to `POST /internal/tick`, whose token is checked as on a push (D218).
    - The service's steps run in order within a budget: api, ingest and notify 45 s, scoring 240 s.
      - api: db ping, outbox sweep, account reconcile, invite settings refresh, invite email purge.
      - ingest: db ping, outbox sweep.
      - scoring: db ping, outbox sweep, the scoring pass and housekeeping.
      - notify: db ping, outbox sweep, the stale check.
    - The answer is 204 after auth, whatever a step did. A tick that arrives while one runs in the same process gets
      204 and counts as `overlap`. `ryft_ticks_total{service,result=ok|error|overlap}` is counted before the final hook
      (A2's metrics push).
    - A failed tick isn't retried: its subscription keeps a message 10 minutes and has no DLQ.
  - **No timers in the services:** no tickers, no `db.Watch`, no outbox poll. The tick's db ping sets `ryft_db_up` and
    `ryft_db_ping_failures_total`.
  - **No Supabase call at start:** the api's invite settings refresh is a tick step, plus one lazy refresh on the
    first bound invite. Bound invites are refused until a refresh succeeds (fail closed). A tick's read that the
    tick's budget cuts short records nothing (as the db ping), so it neither makes the state unknown nor spares the
    next request its lazy read.
  - **The outbox, inline:**
    - `Flush` runs after the commit and before the answer, with a 2 s budget, detached from the request's cancel. It
      replaces `Kick`. `Send` is `Insert` plus `Flush`.
    - `Sweep` runs in the tick.
    - `Run` is for tests and local tools only.
    - A failed send stops the drain and is recorded in `last_error`. Only a `Sweep` counts it as an attempt
      (`MaxAttempts` 50, about 12 hours of ticks): a `Flush` runs per request, and during a Pub/Sub outage fifty
      requests would set the head row aside in seconds. An `events.Rejected` send sets the row aside at once, from
      either, and the rows after it go in the same drain.
  - **Order:**
    - The drains of each publisher are serialised with `pg_advisory_xact_lock(7419006, hashtext(publisher))`, with
      `lock_timeout` taken from the drain's budget. Both are transaction-scoped, as the transaction pooler requires.
      So one user's rows go out in id order across goroutines and instances.
    - A `Flush` that loses the race waits for the lock within its 2 s budget, then takes what is due, its own row
      included.
    - `FOR UPDATE SKIP LOCKED` stays, so an older binary in a rollout never sends a row twice at once.
  - **Not before:**
    - Migration `0034_outbox_available_at.sql` adds `outbox.available_at timestamptz NOT NULL DEFAULT now()`.
    - Only due rows are drained, and only they count in `ryft_outbox_pending` and `ryft_outbox_oldest_seconds`.
    - The age is measured from the later of `created_at` and `available_at`.
    - notify's deferral is a row of publisher `notify`, due at now + d. notify's tick sweep relays it to
      `ryft-notify-wait` under its original key, and `/push/wait` hands it back to the handler.
    - 0034 also widens the publisher CHECK to `notify`, adds the index `outbox_due`, and grants `ryft_notify` the
      outbox with an RLS policy `publisher = 'notify'`.
  - **Local:** compose runs the same runtime as Cloud Run (the emulator, `ALLOW_INSECURE_PUSH=true`, a ticker every
    60 s), not a second mode.
- **Why:**
  - With request-based billing, "CPU is allocated when instances are processing requests". A timer goroutine, or a
    relay after the response, may never run (design §3).
  - Pub/Sub has no per-message delay, and backing off counts as attempts, so RabbitMQ's wait tiers have no
    equivalent. The outbox already has rows, a relay and a sweep.
  - With inline flushes, `SKIP LOCKED` alone let a second drain send a later row while the first still held an earlier
    one.
  - The due-only gauges: a deferral that came due after a night of quiet hours is no backlog of hours.
- **Alternatives:**
  - `min-instances 1` with instance-based billing for CPU outside requests: several euros a month *(unchecked)*.
  - A Scheduler job per timer: the free tier has three jobs per billing account (design §7). One job fanned out
    through a topic costs nothing.
  - Deferring by nack: every back-off is an attempt, and a long quiet night would dead-letter the push.
- **Consequences:**
  - Precision is the tick. A deferred push can be up to 15 minutes late; the knob is a second Scheduler job every 5
    minutes for `tick-notify`.
  - The invite email purge runs every 15 minutes instead of hourly. It is idempotent.
  - The old jobs' state in memory (`learner.tried`, `catchUp.failed`, `catchUp.next`) is per instance. A failing user
    is retried every tick instead of once a day, and a pass starts from the first user. That is harmless at ten users,
    and a `job_state` table would fix it.
  - A row whose `Flush` failed waits for a tick.
  - Absence is a signal: without ticks there is no sweep, no scoring pass and no `ryft_db_up`. `TickMissing` reads
    `ryft_ticks_total`.
  - Rollback: 0034 is additive, and older images ignore `available_at`. But no older image relays publisher `notify`,
    so notify's waiting rows stay unsent until the images come back.
  - `Grace` stays 30 s in A1. D169's 10 s comes with A2.
  - Details: `MESSAGING_DESIGN.md` → The tick, The outbox.

## D220 — The Cloud Run HTTP runtime: h2c, listen before the pool, `/health/*`, Grace 10 s (amends D169; PR A2)

- **Decision:**
  - **HTTP/2 end to end.** `httpx.Server` serves HTTP/1.1 and h2c with prior knowledge on one port
    (`http.Server.Protocols`, stdlib). Cloud Run runs `--use-http2` (the port is named `h2c` in `deploy/run`), so a
    32 MiB `POST /v1/sync` isn't cut by the front end's HTTP/1 limit. `httpx.MaxBodySync` is unchanged
    (`TestH2CCarriesAFullSync`). Runbook step 9 sends 33 MiB through the mapping and must get our JSON 413.
  - **All four services on `internal/app`.** api and ingest hand app their whole mux (`Parts.Handler`), so one start
    and one shutdown cover every service.
  - **The port opens before the pool.** Order: settings (OTLP's too), the transport (its one network call is the first
    fetch of Google's JWKS, at most 10 s, so the port may open that late, within the startup probe's 20 s), the
    listener, then the pool, the outbox and `Build`, and the start gate opens (`app/gate.go`). Until then:
    - `/health/live` and `/healthz` answer `200 {"status":"ok"}`: Cloud Run's startup (1 s × 20) and liveness probe.
    - The ready paths answer 503 (`{"error":"starting"}` locally, `{"error":"not ready"}` on Cloud Run).
    - Any other request waits up to 5 s (and its own context), then gets `503 {"error":"temporarily unavailable,
      send the request again"}` with `Retry-After: 5`.
    - A tick that waits in vain checks its token, sets `ryft_db_up{service}` 0, counts a failed tick, pushes the
      metrics and gets that 503, so `DatabaseDown` fires during a Supabase outage instead of no instance and no signal.
  - **Health paths.** `GET /health/live` and `GET /health/ready` have `/healthz`'s and `/readyz`'s handlers; the old
    paths stay for compose. With `K_SERVICE` set, both ready paths answer `503 {"error":"not ready"}` without
    `Retry-After`, log the cause at warn, and reuse their answer, ok or not, for 5 s.
  - **Grace 10 s.** Cloud Run's SIGTERM-to-SIGKILL. The watchdog fires at 9 s. The budget:

    | step | api, ingest | scoring, notify |
    |---|---|---|
    | http (Shutdown + wait) | 3 + 1 s | 2 + 1 s |
    | metrics push | 2 s | 2 s |
    | pool | 1 s | 1 s |
    | `/metrics` (local only) | 1 s | 1 s |
    | worst case | 8 s | 7 s |

    When Shutdown runs out, every handler's context is cancelled, so a push or tick in flight gives its pool
    connection back before the pool closes (review-a1 finding 6, `TestAnInFlightRequestGivesItsConnectionBack`).
    There is no drain delay: Cloud Run stops routing to an instance before SIGTERM.
- **Why:**
  - Cloud Run's quotas: 32 MiB for an HTTP/1 request, no limit over HTTP/2 (design §3).
  - Cloud Run's known issues: avoid paths ending in `z` (users report Google's own 404 on `/healthz`).
  - A startup probe on `/health/ready` would let no cold instance start during a Supabase outage, so no tick would ever
    report `ryft_db_up 0` (ticket B's review).
  - A public `/readyz` showed `err.Error()` to the internet, and every hit costs a pooler round trip.
- **Alternatives:** a 31 MiB cap (a contract change, the fallback if step 9's 413 isn't ours); a load balancer
  (paid); keeping the listener last (the startup probe would cover the database wait, see Why).
- **Consequences:** `docs/API.md` 2026-11-15: two health paths and the start's 503, additive. The early tick's 503
  is a nack; the tick subscription keeps a message 10 minutes, so a failed tick is dropped (D219).

## D221 — The transaction pooler, `exec` mode and `verify-full`; migrate on session mode (PR A2)

- **Decision:**
  - **Services on Supavisor's transaction pooler (6543)** with `default_query_exec_mode=exec`; `migrate` on session
    mode (5432). The URLs are `ticket-b.md`'s, rendered from `deploy/run/config.env`.
  - **TLS verified:** `sslmode=verify-full&sslrootcert=/etc/ryft/supabase-ca.crt`. The Supabase Root 2021 CA is
    public and baked into every image (`backend/certs/supabase-ca.crt`, sha256 `70072358…2c3b7`, valid until
    2031-04-26). `internal/db`'s `ca_test.go` pins the hash and fails 90 days before the expiry.
  - **`DATABASE_URL` has no password**; it comes as `PGPASSWORD` from the role's secret (pgx reads it).
  - **`db.Open` refuses on Cloud Run** (`K_SERVICE` or `CLOUD_RUN_JOB`): a password in the URL, any `sslmode` but
    `verify-full`, no `sslrootcert`. A service (`K_SERVICE`) also needs port 6543, `exec` mode and no startup parameter
    except `application_name` (PgBouncer and Supavisor refuse unknown ones). The error names the setting, never the
    userinfo. A refused URL fails at once.
  - **A refused login or `ECIRCUITBREAKER` is not retried in a loop;** one retry for Supavisor's "recently changed".
    Failed logins trip the breaker for the whole role (design §4).
  - **On a refusal the instance stays up and holds** (`db.LoginRefused`, `app.holdLogin`). An exit would be a crash
    loop: each new instance logs in once more and keeps the breaker shut, and no tick would report the outage.
    While it holds, every request but the health paths gets the start's 503 at once, the ready paths' logged cause
    says the login was refused, and a tick reports `ryft_db_up 0`. A tick with a valid token gets one login retry at
    most every 5 minutes (in practice one per 15-minute tick), bounded to 20 s; a tick is when the instance has
    CPU. A retry that passes opens the gate and that tick is served.
  - **`exec` mode sends Go types as their own OIDs:** a `[]byte` goes as `bytea`, which a `jsonb` column refuses. The
    store's five jsonb parameters are strings now, and `[]uuid.UUID` is registered in `db`.
  - **Session state is checked:** `scripts/check_session_state.sh` (in `make lint`) fails on a session `SET`,
    `set_config(…, false)`, `LISTEN`, temp tables, session advisory locks, `PREPARE` and `WITH HOLD` cursors outside
    migrations, tests and `testsupport`. Today's code is clean; the outbox's locks are transaction-level (D219).
  - **CI's `pooler` job** runs the store's integration tests through PgBouncer (Ubuntu's package) in transaction mode
    with `exec`, plus `TestPooler`'s representative queries. It is in `ci-ok`, so it gates `images`.
  - **Step 7's check:** `make pooler-check` runs `TestPooler` once against Supavisor on 6543 as the owner, read-only,
    in a rolled-back transaction, one connection. The services can't run there before step 8's migrate. Amended by
    D228: `exec` mode reads floats as text, and Supabase's `extra_float_digits` is 0, so the service roles set 1
    (migration 0035), step 7 reports the owner's value, and step 9's role login checks the role's.
- **Why:** Cloud Run's churn makes many short-lived clients, and transaction mode holds a server connection only per
  transaction. Supabase's shared pooler doesn't support prepared statements in transaction mode. The link crosses
  the internet from Google to AWS with health data and the SCRAM login, so `require` (unverified) isn't enough.
- **Alternatives:** `simple_protocol` (client-side parameters; the fallback if `exec` fails on Supavisor); session
  mode for the services (a server connection per client: 26 clients at the maximum would fit, but scale-out churns);
  the IPv4 add-on for direct connections (paid).
- **Consequences:** a store change that passes a `[]byte` to `jsonb` fails CI's `pooler` job, not production. The CA
  file is renewed by a PR before 2031-01-26.

## D222 — Secret Manager, one SA per service, pins by number; P5 in the code; `ClientIP` behind Google (amends D155; PR A2)

- **Decision:**
  - **Secrets:** Secret Manager, one runtime SA per service with `secretAccessor` on each secret it reads, never at
    project level. Versions are pinned by number in `deploy/run`, never `latest`. Values are added by the user
    (`gcloud secrets versions add`) and never pass through Terraform state, a terminal or argv. The data key's path is
    design §5.3. A role password moves in one commit with `scripts/rotate_db_password.sh` (design §4).
  - **P5 in the code:** with `K_SERVICE` or `CLOUD_RUN_JOB` set, `config.LoadAuth` refuses `AUTH_MODE=apikey`,
    `ALLOW_INSECURE_APIKEY_AUTH`, `API_KEY` and `USER_ID` (`TestLoadAuthRefusesAPIKeyOnCloudRun`); `config.Load`
    refuses `ALLOW_INSECURE_PUSH` and the emulator (D218). `scripts/check_cloudrun.py` rejects the names in
    `deploy/run`.
  - **Push and tick tokens are checked in the app on all four services** (D218).
  - **Jobs:** with `CLOUD_RUN_JOB` (and no `K_SERVICE`) the push identity and `GCP_PROJECT` are optional, but checked
    when set. A `scoring rescore` job needs `DATABASE_URL`, `PGPASSWORD`, `CONSENT_ENFORCE`, `LOG_LEVEL`. There is no
    such job in `deploy/run` yet.
  - **`httpx.ClientIP`:** walk `X-Forwarded-For` from the right, skip only Google's front-end ranges (35.191.0.0/16,
    130.211.0.0/22 and their IPv6 /64s), and take the next entry as it is, else `RemoteAddr`; never the leftmost
    entry. A private, CGNAT, link-local or loopback entry is a client (one inside a VPC), not a hop: skipping it would
    let the forged entry to its left be the key (security review of A2). IPv6 is cut to /64.
    `TestStepNineUnderGoogleFrontEnd` proves the choice for each shape Google could send. *Amended by D240:* it is
    `httpx.ClientKeys` now, the `XFF_TRUSTED_HOPS`-th entry, with no `RemoteAddr` (a shared fallback key instead),
    `picked` is `xff`|`fallback`, and the limits key by an HMAC of the address.
  - **No IP address in any log line** (head-architect's rule, 2026-11-15): the privacy text in force promises logs
    without them, so no address is logged, whole or as a /24 or /48. The `client address` line (info, at most once
    a minute per instance, no request ID, user, route or header) holds `picked` (`xff`|`remote`), `xff_index` (the
    picked entry's position from the left) and `xff_entries`. Runbook step 9 sends three forged entries and checks
    `xff_index` is 3. The keys are in the log tests' allowlists (`clientAddressKeys`, `adminLogKeys`).
  - **The admin limiter is capped** at 4,096 addresses; new ones beyond that share one bucket (`adminlimit_test.go`).
    A request bearing `ADMIN_API_KEY` passes before the limiter (constant-time check), so a flood that fills the
    cap and the shared bucket can't lock the break-glass key out (`TestAdminKeyPassesTheLimit`).
- **Why:** design §5.1: Vault, admission and Traefik are gone, so their guarantees move to IAM, the code and CI.
  Domain mappings give IPv6 clients, and one /48 is about 65k /64 keys.
- **Alternatives:** Binary Authorization (price unchecked); a per-instance limit keyed by the leftmost entry
  (forgeable); logging the picked address's /24 or /48 for step 9 (refused: still an address under the rule above).
- **Consequences:** limits are per instance and reset at a cold start; the aggregate is bounded by max-instances.
  Under a flood of new addresses the admin route's newcomers share one bucket, so they may wait; the known ones keep
  theirs.

## D223 — CI owns the revisions and jobs; Terraform owns the rest (supersedes D94–D96; PR B, PR A2)

- **Decision:**
  - `deploy/run/<svc>.yaml` and `migrate.yaml` are rendered by `scripts/cloudrun_render.py` from
    `deploy/run/config.env` (values in git, no repository variables) and applied by `deploy.yml` on push to main after
    `ci-ok`: WIF auth, build and scan, push by digest, `migrate` (stop on failure), then scoring, notify, ingest, api,
    then `make smoke-prod`. Rollback: `gcloud run services update-traffic`.
  - Terraform (`infra/gcp`, workspace `ryft-gcp`, applied by the user) owns IAM, secrets' containers, the topology, the
    Scheduler job, Artifact Registry, the WIF pool, the mappings, DNS, the log bucket and the Grafana-managed rules.
    Not in Terraform: the budget (D226), HCP Terraform's own WIF pool and SAs, the Grafana SA's key.
  - HCP Terraform signs in with dynamic credentials: a pool pinned to `ryft-lab`'s org ID and `ryft-gcp`'s workspace
    ID, a plan SA and an apply SA, each usable only in its run phase.
  - B's design fixes (`ticket-b.md` → Design fixes) are part of this decision: the deployer's project-wide
    `run.developer` only while `serve = false`; a WIF condition on IDs that admits `push` and `workflow_dispatch` on
    main from GitHub-hosted runners; `migrate` with `maxRetries: 0`; ticks without a DLQ; subscriptions that never
    expire; Artifact Registry keeping 30 days and the 5 newest; `deploy.yml` deploying only main's head after
    `ci.yml`'s own run.
  - The bootstrap's values (project number, `PUSH_SA_ID`, the Supabase ref and pooler host, the Apple key IDs) are in
    `config.env` since A2 (2026-11-15). Apple's one key serves both Sign in with Apple and APNs, so `APPLE_KEY_ID` and
    `APNS_KEY_ID` are equal.
- **Why:** one owner per object (D94's rule kept); a reviewed commit is the only way to change a running revision.
- **Consequences:** `GCP_DEPLOY=on` turns the deploy on (runbook step 8). The EKS `images`/`promote` jobs keep running
  until C1 removes them.

## D224 — Logs stay in Google; Grafana reads Cloud Monitoring and gets the app metrics by OTLP (supersedes D52; PR A2)

- **Decision:**
  - **Logs:** stdout JSON to Cloud Logging, a regional bucket `ryft-logs` (europe-west1, 14 days), the `_Default`
    sink off. With `K_SERVICE` or `CLOUD_RUN_JOB` set, `level` is `severity` (DEBUG, INFO, WARNING, ERROR), `msg` is
    `message`, and request lines carry `logging.googleapis.com/trace` from `traceparent` or `X-Cloud-Trace-Context`.
    Locally the keys stay `level` and `msg`: `scripts/trace.sh`, `logcheck` and the runbooks read them.
  - **Platform metrics:** Grafana Cloud reads Cloud Monitoring through `grafana-reader` (`monitoring.viewer`, the one
    SA key, accepted by the user).
  - **App metrics:** OTLP/HTTP JSON from the Prometheus registry's `Gather()`, stdlib only, pushed at the end of each
    tick and once on SIGTERM. Resource `service.namespace=ryft`, `service.name`, `service.instance.id` (random per
    process), so Mimir's `job` is `ryft/<svc>`. Names as registered, no unit, no scope, so `ryft_ticks_total` arrives
    as such with or without Mimir's suffixes. One gzipped request, no retry, no redirect.
  - **Config:** `OTLP_ENDPOINT` and `OTLP_USER` both empty means no push; one without the other is refused. The
    endpoint must be exactly `https://otlp-gateway-<zone>.grafana.net/otlp`, because the token goes with every push and
    other `grafana.net` names belong to whoever creates a stack. `OTLP_TOKEN` (secret `otlp-token`) is required then.
  - On Cloud Run there is no `:9090` listener; locally `/metrics` stays.
- **Why:** with request-based CPU nothing can be scraped between requests; logs at Google keep the privacy text's
  "Grafana: metrics without personal data" true.
- **Unchecked** (runbook step 11 checks them after the first push): that the gateway takes JSON, whether it promotes
  resource attributes to labels, and whether it writes a zero at a series' start (then `increase()` would count a
  fresh instance's first sample).
- **Consequences:** `OBSERVABILITY.md` → The metrics push, Health paths.

_Grafana half superseded by D236._

## D226 — One budget, made by hand; the €20 stop line is a runbook action (**the user's decision**, 2026-11-14)

- **Decision:** one budget, "RYFT 50 EUR", on the billing account, made by hand and not in Terraform, with rules at
  10, 50, 90 and 100 % that mail the user. At €20 the user runs the stop line (invokers off, the tick paused;
  `OPERATIONS.md` → GCP → The €20 stop line). `max-instances` is the hard cap.
- **Why:** a budget needs billing-account rights that the Terraform SAs shouldn't hold, and an alert doesn't stop
  spending.
- **Consequences:** retention (the invite email purge, deletion retries) pauses with the tick (review-a1 finding 13).

## D227 — The removal order and what GCP supersedes (PR A2 writes it; D1, E, D2, D3 carry it out)

- **Decision:** the order is the user's: the data key first (into 1Password, then Secret Manager), then Cloud DNS and
  the NS switch, Route 53 (≥ 48 h later), the AWS keys, bucket and budget, and last the old workspaces in
  `tim-krebs-org` (design §10, §11).
- **Superseded** once GCP serves production: D16, D17 (amended by D218), D24, D27, D43, D45, D46, D51, D52 (by D224),
  D55 (by D226; the site on Hosting without billing), D57, D64, D94–D96 (by D223), D97, D98, D99 (amended: Pub/Sub
  IAM), D102–D105, D107 (amended: Firebase Hosting, D225), D120, D121, D151, D155 (amended by D222), D169 (amended by
  D220: 10 s), D175 (amended: the hold in `deploy.yml`), D180, D182, D183, D185, D186–D205, D207–D210, D211 (amended:
  design §5.3), D215 (superseded by D225).
- **Kept:** D100 and D101 (amended by D219), D213 (no `argocd.` and `rabbitmq.` hosts, plus `ingest.`), D214 (the
  records in Cloud DNS; CAA adds `pki.goog`).
- **Why:** nothing is removed before its replacement serves, and a step that can't be undone (the KMS keys) comes
  after the data key is safe.
- **Consequences:** D3 deletes the code and manifests of the superseded decisions; until then they stay as history.
- **Amended 2026-11-19 (PR D1):** step 13's first apply is **targeted** at the two keys and the bucket. `infra/aws`
  still declares the VPC and EKS, and no cluster is in its state (destroyed on 11-10, and the SCP refuses
  `eks:CreateCluster`), so the design's plain `apply` would plan to create one. The second apply (after D2) stays
  untargeted: an empty root destroys everything in the state, leftovers of the rebuild's apply included. Before
  step 14 deletes `ryft-prod-euc1-vault`, the data key in Secret Manager is compared with that state's
  (`recover_data_key.sh --dry-run`), not with step 0's note. The guarded commands are in OPERATIONS → GCP 12–14.

## D228 — Exact floats through the pooler: the service roles set `extra_float_digits = 1` (amends D221)

- **Context:** runbook step 7 failed `make pooler-check` on 2026-11-15. Supavisor on 6543 as `postgres` (PostgreSQL
  17.11) gave `extra_float_digits 0`, and `float8 0.3 (want 0.30000000000000004 exactly)`; everything else passed.
  `pg_settings` says `0 | configuration file` on 5432 and 6543, and `pg_db_role_setting` has no entry, so it's
  Supabase's server config, not Supavisor or a role. On EKS it never showed: pgx's default mode reads results in
  binary. D221's `exec` mode reads them as text, and with 0 Postgres prints a float8 with 15 significant digits.
- **Decision:**
  - **Migration 0035** (additive) runs `ALTER ROLE … SET extra_float_digits = 1` for `ryft_ingest`, `ryft_scoring`,
    `ryft_api` and `ryft_notify`. A role's setting outranks the configuration file, and Supavisor logs in as the
    role when it opens a server connection, so the setting applies there. 1 is Postgres's default since 12: the
    shortest text that reads back as the same float8. The owner needs CREATEROLE and ADMIN OPTION on each role
    (PG ≥ 16), the right that migrate's `ALTER ROLE … PASSWORD` uses whenever a password changes. Creating a role
    grants it only since 16, and roles made before an upgrade may lack it, so step 7's `TestPooler` checks it
    read-only. Roles are cluster-wide, and CI migrates many databases on one server at once, so 0035 skips a role
    that has the setting, catches a lost race (`unique_violation`, "tuple concurrently updated"), and fails if a
    role still lacks it.
  - **Not the owner** (`ALTER ROLE CURRENT_USER`): migrate logs in on the session pooler in pgx's default mode,
    which reads results in binary, and its own reads are versions, booleans and role names, never a float. No
    service SQL turns a float into text on the server (no `::text`, `to_json` or `format` of a float column). The
    owner's defaults are also Supabase's dashboard's.
  - **Step 7** (`TestPooler` as the owner, before 0035) reports `extra_float_digits` and its source. It checks the
    float8 exactly when the setting is ≥ 1, and otherwise at the 15 + n digits Postgres prints. A service role
    (`db.ServiceRoles`) needs ≥ 1. Everything else is checked as before, plus the owner's right to run 0035.
  - **Step 9's role login** as `ryft_api` on 6543 checks it: `select current_user,
    current_setting('extra_float_digits')::int >= 1, '0.30000000000000004'::float8` must print
    `ryft_api|t|0.30000000000000004`.
  - **CI:** `internal/db`'s `TestServiceRolesReadExactFloats` sets the test database to 0 (that ranks above the
    configuration file and below a role, so it stands in for Supabase's file; `ALTER SYSTEM` would change the
    server under other packages' tests). The owner must read 0.3 there, the proof that the stand-in holds. Each
    service role must read `0.30000000000000004` in `exec` mode, with the setting's source `user`. The `pooler` job
    runs `TestPooler` with `ALTER SYSTEM SET extra_float_digits = 0`, as on Supabase, checks that the 0 was in force,
    and resets it before the store's tests, which log in through the bouncer as the owner.
- **Why:** it's one additive migration, no change to the services, and `exec` mode stays (D221). The role's setting
  is the narrowest place with the right owner.
- **Alternatives:**
  - `default_query_exec_mode=cache_describe`: binary results and unnamed statements, one round trip once cached.
    A cached description goes stale when a migration changes a column's type, until the connection is recycled
    (30 minutes), and the first use of a statement costs a second round trip. It's the fallback if step 9 shows
    the setting doesn't hold through Supavisor. If step 7 shows the owner lacks ADMIN OPTION, it's no fallback,
    because migrate's password writes need the same right. Supabase must grant it first (OPERATIONS → step 7).
  - `ALTER DATABASE postgres SET`: it ranks below a role and would also change every Supabase role's sessions.
  - A startup parameter: `serviceFindings` refuses it, and PgBouncer and Supavisor refuse unknown ones.
  - `SET LOCAL` in every transaction: one more statement each time.
- **Consequences:** a new service role needs the setting in its migration (`TestServiceRolesReadExactFloats` ranges
  over `db.ServiceRoles`). A future migration that turns a float into text on the server runs as the owner with
  Supabase's 0, so it must not rely on more than 15 digits. A server connection Supavisor already has open keeps
  the old value until it closes. At the first deploy there are none, because migrate runs before the services.

## D229 — The Go dependencies are checked before the merge: govulncheck as shipped, plus the deploy gate's Trivy rule (pgx 5.9, Go 1.27)

- **Context:** runbook step 8 stopped on 2026-11-15. `deploy.yml` run 43756793439's Trivy gate (critical, with a fix)
  found CVE-2026-33815 and CVE-2026-33816 in the api image's pgx v5.7.5 (fixed in 5.9.0). Nothing was pushed. Three
  gaps let it get that far: Dependabot didn't watch Go, a pull request's CI never scanned the services (`images` and
  its Trivy run on main only), and two flakes on main had held the run before (tflint's plugin download, an h2c test).
- **Decision:**
  - **pgx v5.9.2**, the latest 5.9.x. It also fixes GO-2026-5004, a SQL injection through dollar-quoted strings in
    pgx's sanitizer (fixed in 5.9.2), which our code reaches. go.mod's floor moves to Go 1.25.0, pgx 5.9's minimum.
    Nothing in the changelog touches `exec` mode, text results or how a DSN and `PGPASSWORD` are read. New since
    5.8: `min/max_protocol_version` (default 3.0), and `channel_binding` (default `prefer`, as in libpq). So over TLS,
    SCRAM's first message now says the client supports channel binding (`y,,`, not 5.7.5's `n,,`). Supavisor must
    accept that. CI's pooler runs without TLS, so the proof is step 7's `make pooler-check` (pgx, `verify-full`,
    6543), run again after the merge and before step 8. `channel_binding=disable` in the URL restores the old message
    (`serviceFindings` allows it: it isn't a startup parameter).
  - **golang.org/x/text v0.41.0**: govulncheck reaches GO-2026-6629 and GO-2026-5970 through pgx's SCRAM login.
    golang.org/x/sys stays: its only finding (GO-2026-5024) is in `x/sys/windows`, not called.
  - **The build image moves from Go 1.25 to 1.27** (`golang:1.27-alpine`, digest read off this PR's `vulns` log).
    In go1.25.14, govulncheck reaches 11 standard-library vulnerabilities, in net/http (two HTTP/2 server crashes
    among them), crypto/x509, crypto/tls and net/textproto. Go 1.25 got no more fixes after 1.27's release, so they're
    fixed only in 1.26.9+ and 1.27. The images running now carry them. go.mod's floor stays 1.25.0, so the GODEBUG
    defaults stay 1.25's. A `toolchain` line names the image's Go, so CI's setup-go tests with it, not with 1.25.0.
  - **A `vulns` job in ci.yml, required by `ci-ok`**, when the Go changes and on every push to main:
    - **govulncheck v1.9.0**, in backend/Dockerfile's build image by its digest, so it judges the standard library we
      ship. Any reachable finding fails, whatever its severity. Its version must build with the image's Go (v1.9.0
      needs 1.26; v1.7.0 was the last for 1.25). An unpinned golang tag fails the job and prints the digest to pin.
    - **Trivy**, the deploy gate's image and flags, `fs` on backend/go.mod. A pull request now fails on what would stop
      `deploy.yml`.
  - **Dependabot `gomod` on /backend**, grouped minor and patch, like the npm block.
  - **tflint `--init` gets the job's token** (`contents: read`), for GitHub's API limit.
  - **The cut has a cause** (`errCut`, wrapping `context.Canceled`). The in-flight test waits for the request's
    context and checks its cause, so it no longer reads the context at a racing moment.
- **Why both scanners:** govulncheck puts the two CVEs in a package we import (pgproto3) but in no function we call.
  Alone, it would not have stopped what the gate stops. Trivy has no reachability, can't see the build image's
  standard library from a go.mod, and its critical-only rule let GO-2026-5004 through. Together, a pull request fails
  on what the gate would refuse, and on anything our code reaches.
- **Alternatives:**
  - govulncheck with setup-go reading go.mod: that's go.mod's Go, not the image's, and the two drift apart when
    Dependabot moves the image's digest. The image is what ships.
  - Raising go.mod's floor to 1.27.0 with the image: that changes the GODEBUG defaults of two releases at once. The floor
    moves when we choose it, not when a security fix needs a supported line.
  - The newest 1.26 instead of 1.27: it fixes the same 11, but its support ends half a year earlier.
  - govulncheck `-scan package`: closer to Trivy, but it also fails on any standard-library advisory in a package we
    import, reachable or not. Trivy's critical-only module rule is the narrower match for the gate.
  - Building the images on a pull request and scanning them as `deploy.yml` does: the exact gate, but five image
    builds per Go PR.
- **Consequences:** a vulnerability published after a merge turns the next push's `ci-ok` red, and `deploy.yml` then
  deploys nothing until the fix lands (OPERATIONS → The vulns job went red). Go 1.27's support ends with 1.29's
  release (about August 2027). After that, the next reachable standard-library finding means a new Go line in the
  image, and the `toolchain` line moves with it. When Dependabot moves the image's digest to a new patch, the
  `toolchain` line lags until a hand edit. CI then tests one patch behind what ships, and govulncheck still judges
  the image. Trivy on go.mod also sees test-only modules, which the images don't contain, so it is a little stricter
  than the gate.
- **Amended by D232:** go.mod's floor moves to 1.26.0 (client_golang v1.25.0 and x/sync v0.23.0 need it), so the GODEBUG
  defaults are 1.26's. The image and the `toolchain` line stay Go 1.27.

## D230 — The site is English only: the privacy guards read the English page, `/de/…` is a 301 (amends D78, D107)

- **Context:** the user's decision of 2026-11-14: the site is English only, like the app, and the restyle that #142 was
  for (light only, Inter) is dropped. The site's own record is web D18 (`web/docs/DECISIONS.md`). D78's and D107's
  guards and REBUILD step 12's check of `/de/privacy` assumed a page in each of two languages.
- **Decision:**
  - `scripts/check_policy_in_force.sh` (the EKS part and B2's Cloud Run part), `scripts/pin_images.sh` and
    `web/scripts/check-policy-version.mjs` read `web/content/legal/en/privacy/<version>.mdx` only. A German page in
    an older commit is ignored, a draft there or none at all. The language loops stay loops of one, for the day German
    comes back.
  - `/de` and `/de/<path>` answer 301 to `/` and `/<path>`, through the trailing-slash rule's safe capture (#156): a
    letter or digit first, then letters, digits and `/ . _ -`, else 404. So the Location can't leave the site. It is
    cached for an hour, not forever, so the paths stay free if German comes back. Older app builds link
    `/de/privacy`, `/de/terms` and `/de/impressum`.
  - nginx carries the rule for now. C1 (Firebase Hosting) must carry the same 301 in `firebase.json`.
    `docs/work/2026-11-14-gcp/design.md` §8 and runbook row 10 now say so.
  - `privacy-versions.json` keeps every version (2026-10-20, 2026-10-26), each with its English page. The version in
    force and its text don't change.
- **Alternatives:** keep the German privacy pages alone, for the consent screen of older builds. Rejected: two texts
  of one version must say the same thing, and C2 is written in English. A 410 for `/de/…`: older builds would show an
  error where the English text is one hop away.
- **Consequences:** a policy PR is one page, the list, `deploy/run/config.env` and its copies. `docs/API.md` says
  English for `privacy_policy_url` (no field changes). Bringing German back means the pages, the messages, a `[locale]`
  segment and a second loop entry, from this change's parent commit.

## D231 — The api serves the app's analytics target: `GET /v1/config` → `analytics` and the flag `analytics.enabled`

- **Context:** the app's product analytics go to PostHog EU Cloud: opt-in, pseudonymous, a fixed event list, no IP
  (the analytics plan of 2026-11-16, decisions 4–6 and "Order" step 1, approved by the user). Both repositories are
  public, so the project key must not be compiled into the app. PostHog's project key is a client key, sent with
  every event; what it must never be confused with is a personal API key (`phx_…`), which reads and changes the
  organisation.
- **Decision:**
  - **Contract (additive):** `RemoteConfig.analytics`, always present, `{host, project_key}` or `null` while the api
    has no key, and the flag `analytics.enabled`, seeded enabled at 0 % (migration 0036, never overwritten), so testers
    get it by the allow-list as with `train.import`. The two are independent; the app sends only when the flag is on,
    `analytics` is set and the user opted in, and drops its queue when any of them stops holding. No route checks the
    flag.
  - **Config:** `POSTHOG_PROJECT_KEY` (optional; trimmed; when set it must match `phc_[A-Za-z0-9_-]{20,128}`, so a
    personal key or a pasted wrong secret stops the start instead of reaching every app) and `POSTHOG_HOST` (default
    `https://eu.i.posthog.com`; exactly `https://<host name>`, lower case, no IP address, port, path, query or
    fragment; checked with or without a key). Both are read in the api's `Load`, before anything connects. Neither
    value appears in an error, a log line (the start logs `analytics configured=<bool>`) or a metric label. The
    code doesn't pin the host to PostHog's EU name, so a first-party proxy can front it later. On Cloud Run it is the
    default: `deploy/run` doesn't set `POSTHOG_HOST`, and `check_cloudrun.py` refuses it until a reviewed PR adds it
    to `api.yaml` and to the check's table.
  - **Secret:** `posthog-project-key` in `infra/gcp/secrets.tf`, accessor `ryft-api` only, like the other 11.
  - **Deploy safety: the pin follows the first version.** Cloud Run refuses a revision that reads a missing secret
    version, and `deploy.yml` replaces api last, so a pin merged before the user's `apply` and `put` would leave every
    deploy red until then. The deployer can't read Secret Manager (its roles are pinned), so the deploy has no check
    that could catch it, and a `FILL_ME_IN` in `config.env` would hold every deploy. So this PR adds no pin:
    `check_cloudrun.py` knows the secret and accepts `POSTHOG_PROJECT_KEY` in `api.yaml` as optional (pinned by
    number, from that secret, api only). The pin is a one-line PR after `apply` and `put` (OPERATIONS → GCP →
    PostHog's project key). Until it merges, `analytics` is `null`.
- **Alternatives:**
  - The pin in this PR, with the runbook order apply → put → merge: no follow-up PR, but a merge out of order turns
    the deploy red, also for every other PR merged after it.
  - Compiling the key into the app: public repository.
  - A check in `deploy.yml` that every pinned version exists: needs `secretmanager.versions.get` for the deployer.
  - Serving the key only when the flag is on for the caller: the app needs both anyway, and the plan keeps them
    independent.
- **Consequences:** the app reads `analytics` from the newest config; a key change is a new version and a pin move.
  The kill switch is the flag (the app's next config, within six hours). This changes no privacy text: naming PostHog
  there is a step of the analytics plan, not of this PR. Nothing is sent until the flag, the key and the opt-in are
  all there.

## D232 — pgx 5.12's text arrays are taken as they are; go.mod's floor moves to Go 1.26.0 (amends D229)

- **Context:** Dependabot #176 bumps the backend's minor and patch modules: pgx v5.9.2 → v5.12.0, client_golang
  v1.25.0, client_model v0.6.3, x/sync v0.23.0, x/time v0.15.0, jwkset v0.11.4, keyfunc/v3 v3.9.1. It failed one test,
  `internal/db` `TestExecModeEncoding/[]string,_quoted_where_needed`. In `exec` mode (D221, Supavisor in transaction
  mode) a `[]string` goes out as a text array literal, so its text is what the server parses.
- **Cause:** pgx 5.12's `quoteArrayElementIfNeeded` quotes an element that holds whitespace anywhere, or the
  type's delimiter. 5.9.2 quoted whitespace only at either end. So `b c` now goes out as `"b c"`. Postgres's
  `array_in` reads both as the same element, and the text quoting was already correct for `""`, `NULL`, `{`, `}`,
  `,`, `"` and `\`. The change only adds quotes Postgres accepts. It doesn't change which values reach a query.
- **Decision:** take all 7 updates.
  - `TestExecModeEncoding` pins 5.12's text: `{a,"b c","","NULL"," x","{,}"}`, plus a case for tab, quote and
    backslash.
  - `store`'s `TestPooler` (CI's pooler job, `make pooler-check`) reads every one of those forms back through the
    pooler, inner whitespace and the delimiter included (`pull-up bar` among them).
  - No Dependabot `ignore`.
  - The login doesn't change (`go doc` on 5.12's `pgconn.Config`): `MaxProtocolVersion` and `MinProtocolVersion`
    still default to 3.0, and `ChannelBinding` to `prefer` (D229). The new `SSLCertMode` defaults to `allow`, and we
    hold no client certificate. `RequireAuth` empty accepts every method. `TestPoolConfigHooks` still finds no
    startup parameter. CI's pooler runs without TLS, so the Supavisor login over TLS is first proved by the
    deploy's `make smoke-prod`. The startup probe is `/health/live`, so a revision that can't log in still takes
    the traffic and answers 503. If the smoke fails, roll back by traffic (OPERATIONS → GCP → Deploy, roll back,
    rotate), then revert.
- **The `[]string` parameters in production:**
  - `queueDays` (`unnest($2::text[])`, on every sync, import, fold and recompute) and `PendingAmong`: dates.
  - The journal's `array_position($n::text[], category)`: `model.BehaviorCategories`.
  - Exercises' `primary_muscles`, `secondary_muscles` and `equipment` (the store's INSERT/UPDATE, and migrate's
    upsert of the built-in catalogue).
  - Feedback's `request_ids`.
  - `ReplacePRs` (`kind = ANY`).
  - The fold's `source = ANY`, on every sync with workouts: HealthKit source names such as `Tim’s Apple Watch`.
  - migrate's seed slugs and role names.
  - Three of them carry inner spaces, so their text on the wire changes: the fold's sources (on the hot path),
    `equipment` (1 to 40 characters) and `request_ids` (1 to 64). The values Postgres reads don't change, and
    `TestPooler` reads a source-shaped and an equipment-shaped element back through the pooler.
- **go.mod's floor moves from 1.25.0 to 1.26.0.** client_golang v1.25.0, x/sync v0.23.0, x/sys, x/text and
  prometheus/common require Go 1.26. D229 said the floor moves when we choose it; this is the choice. The image stays
  `golang:1.27-alpine` and the `toolchain` line stays go1.27.4, so only the GODEBUG defaults move:
  - `cryptocustomrand`: crypto ignores a custom random reader. Every key and signature in the code and tests uses
    `crypto/rand.Reader`.
  - `tlssecpmlkem`: the SecP256r1/384r1 ML-KEM hybrids join the TLS key exchanges a client offers (Supabase, Pub/Sub,
    APNs, PostHog). The server still picks one it supports.
  - `urlstrictcolons`: `url.Parse` refuses a second colon in an unbracketed host. Every URL we parse has one host and
    at most one port (the DSN, OTLP, Pub/Sub, the config's https checks).
  - `httpservecontentmaxranges`: caps the ranges `http.ServeContent` serves. The services don't call it.
- **Alternatives:**
  - The other six, with pgx held at 5.9.2 by an `ignore` for `>=5.12`. Rejected: the encoding is correct, and holding
    pgx means missing its next security fix. pgx had two security releases in 2026 (5.9.0 and 5.9.2, D229).
  - Testing for semantics alone (round trip only, no pinned text). Rejected: the pin is what told us pgx changed what
    it sends through the pooler. Keeping it costs one line per pgx change.
  - Holding the floor at 1.25.0 by holding the five modules. Rejected: it holds the Prometheus client and x/sys
    back for a GODEBUG delta that touches nothing we do.
- **Consequences:** the next pgx release that changes a text encoding fails `TestExecModeEncoding` again, as it
  should. Check the new text against Postgres's input rules and `TestPooler`, then re-pin. A module that needs Go 1.27
  moves the floor again, with its own GODEBUG list. There's no date to look again: nothing is held back.

## D233 — The site on Firebase Hosting: deployed by `deploy.yml` behind `SITE_DEPLOY`; CI loses the EKS jobs (C1; amends D107, D223, D225)

- **Context:** since 2026-11-16 the services run on Cloud Run (runbook steps 1–9). No host serves ryftlab.de, so
  `/privacy`, `/terms`, `/support`, `/impressum`, the AASA and `/admin` are all down. Design §8 (D225) puts the whole
  export on Firebase Hosting in `ryftlab-site` (Spark, no billing). ci.yml still built GHCR images and opened
  `deploy: images` PRs that merged themselves, for a cluster that no longer exists.
- **Decision, the site** (the Hosting rules themselves are web D19):
  - `deploy.yml` has three jobs next to `deploy`, gated by the repository variable **`SITE_DEPLOY`**:
    - `site-off` runs when `SITE_DEPLOY` isn't `on`. It prints a notice and the run stays green. Until the user creates
      `ryftlab-site` (step 10), a merge deploys the services and never goes red because of the site.
    - `site-build` builds without a token: `npm ci`, the build, the brand check and the SUPPORT_EMAIL checks (moved
      from web-image). It passes `out/` and `firebase.json` on as an artifact. Every step of a job with
      `id-token: write` can mint a token, so no npm install script and no build runs next to one.
    - `site` runs in its own environment `site` (main only, no secrets; **the split** below), after the tip
      check, and signs in by WIF as `site-deployer@ryftlab-site` (the same pool and condition as `ryft-deployer`,
      its own principal set, no key). It runs
      `firebase deploy --only hosting --message "web <sha>"` with the one pinned firebase-tools
      (`web/.firebase-tools-version`, 15.35.0, install scripts off). Then `web/scripts/check-hosting.mjs` checks
      ryftlab.de and www live, and the policy version of `deploy/run/config.env` on `/privacy`. It runs that
      check on every run from main's tip, deployed or not, so drift shows.
    - The artifact is data, never code for `site`. It's unpacked into `$RUNNER_TEMP/site`, not over the
      checkout. Anything in it besides `firebase.json` and `out/`, and any link, fails the step. npx would read an
      `.npmrc` or a `node_modules/` there, and npm code in `site-build` could plant either (the review of #194).
  - The site deploys when `web/` differs from the commit named in the live release's message, and on every run by
    hand. Otherwise it's "unchanged". A superseded run can't lose a web change: the next run compares against what's
    live, not against the previous push. Deploying on every push would add a version per push to Spark's 10 GB.
  - `site` refuses a `firebase.json` with `predeploy`/`postdeploy` hooks, `hosting.source` or `frameworksBackend`.
    The file comes from npm code in `site-build`, and those keys would run commands next to the token.
  - `DEPLOY_HOLD_SERVICES` doesn't hold the site; `SITE_DEPLOY` off does. One exception: while the services are
    held, `site` refuses (red) a deploy that moves `PRIVACY_POLICY_VERSION` against the live release's commit.
    It also refuses every deploy while that commit is unknown (fail closed, from the re-review), a run by hand
    included. Otherwise `/privacy` could show a version the held api doesn't ask users to consent to.
    - Not covered: a run whose `deploy` fails at migrate while `site` publishes a new version. The two jobs run in
      parallel, so the window lasts until the services' fix ships.
  - `scripts/check_workflows.sh` pins the shape:
    - an environment only on `deploy` (in `deploy`) and `site` (in `site`), never the other's;
    - no token in `site-build`;
    - in `site`, only checkout, setup-node (no cache key, `package-manager-cache: false`) and download-artifact, by
      SHA;
    - `firebase deploy` and the live check only after `tip`.

    Its `firebase … deploy` rule reads one `run` line at a time. A deploy hidden behind an env indirection, a line
    continuation or curl to the REST API would pass it; review catches those.
  - **The emulator needs the native `re2`** (observed in #194's first CI run). Its static server falls back to
    JavaScript's `RegExp` without it, can't parse RE2's `(?P<name>…)`, and dies on the first request.
    `web/scripts/hosting.mjs` installs the pinned CLI into `web/node_modules/.cache/` with install scripts off,
    then runs `npm rebuild re2` alone, and stops unless `re2` loads (web D19). The deploy doesn't serve, so it
    keeps every install script off.
  - **The split** (amended 2026-11-16 after #194; head-architect's decision, branch `infra/wif-split`):
    - **The problem:** as C1 merged, `site-deployer` was to bind the same WIF principal set as `ryft-deployer`, the
      repository's (`attribute.repository_id/<id>`), that is, every principal of the repository that passed the
      condition. Code in `site` could mint its own token and impersonate `ryft-deployer`: Cloud Run and migrate in
      production. That code is firebase-tools and its dependency tree, which npx resolves at run time with no
      lockfile. Splitting `site-build` from `site` kept npm's install scripts and the build away from the token,
      but not this.
    - **The decision:** one GitHub environment, and so one principal set, per deploy account.
      - `site` runs in the environment `site` (main only, no secrets, no admin bypass).
      - The condition admits `assertion.environment in ['deploy', 'site']`. The mapping already carried
        `attribute.environment`.
      - `ryft-deployer` is bound to `principalSet://…/attribute.environment/deploy` alone, and `site-deployer` (by
        hand in ryftlab-site, runbook 10a.3) to `…/attribute.environment/site` alone.
      - `check_workflows.sh` pins each job to its environment. `tests/iam.tftest.hcl` pins:
        - the condition and the mapping;
        - the deployer's member;
        - the two outputs (`deployer_principal_set`, `site_principal_set`; `github_principal_set` is gone);
        - that no `.tf` file names the repository's set;
        - that `deployer_workload_identity` is replaced create-before-destroy;
        - one pool and one provider. `…/attribute.environment/deploy` spans the pool, so it is only as narrow as
          the one provider's condition (repository and owner by ID). The brief named this member form. The
          alternative, a mapped `repository_id:environment` attribute, is safe against a second provider too, but
          it would change the mapping and every member for a pool that has no second provider.
    - **Order, so the services always deploy:**
      1. The user creates the environment `site`, before the merge (a job naming a missing environment creates it
         without a branch policy).
      2. The merge: `SITE_DEPLOY` is off, so `site` doesn't run, and `deploy` signs in under the old condition and
         binding.
      3. The apply: 1 to add, 1 to change, 1 to destroy. The condition is changed in place and still admits
         `deploy`. The new binding is made before the old one goes (`+/-`), and both admit the deploy job's token.
      4. A dispatched run proves the services still sign in.
      5. `site-deployer` is bound to the `site` set, or swapped to it from C1's binding.
      6. 10f, at least ten minutes after the apply. Nothing orders the condition's update before the old binding's
         removal, and IAM takes up to seven minutes to apply each, so `SITE_DEPLOY` stays off until then. 10f
         re-checks both accounts' members, because 10a.2's fallback (the old member back by hand) undoes the
         split.
    - **Rejected:**
      - Keeping one environment and narrowing by `job_workflow_ref` or `sub`: the two jobs share both.
      - A second provider: it would carry the same claims, so it adds nothing an environment doesn't.
      - Two PRs (add the new binding, then remove the old): create-before-destroy gives the same no-gap order in
        one apply.
- **Decision, the DNS:** `infra/gcp/site.tf` holds five variables for the records the Firebase wizard shows:
  `site_apex_a`, `site_apex_txt` (`hosting-site=…`, which joins the apex TXT set), and `site_www_a` with
  `site_www_txt`, or `site_www_cname` instead (exclusive, validated). Their values live in the committed
  `site.auto.tfvars`, like the gates: a reviewed PR, then apply 3. Empty adds nothing, and `tests/site.tftest.hcl`
  holds the file to its five keys.
- **Decision, CI without EKS:**
  - The `images`, `web-image`, `promote` and `admission` jobs are gone, and so are the `changes` outputs that only
    they read, the `force` input and every GHCR push.
  - Also gone: `admission-e2e.yml` and `infra/aws/kubernetes/admission-celtest/` (nothing on GCP admits anything;
    Dependabot's security PRs #180/#181/#183/#186/#187 on its go.mod close), the Makefile's `admission-celtest` and
    `admission-e2e`, `.github/actionlint.yaml` (it only silenced promote's App action), and `deploy-watch.yml`.
    Without promote every group stays "different from its pin", so the watch would have gone red every day.
  - `web-e2e` builds the site and runs the pinned Hosting emulator (`npm run e2e:hosting`). There is no nginx
    container and no Trivy of an nginx image.
  - The scripts behind the removed jobs (`promote.sh`, `deploy_targets.sh`, `hold.sh`, `pin_images.sh`,
    `check_registry.sh`, `deploy_watch.sh`, `admission_e2e.sh`) and the nginx image (`web/Dockerfile`,
    `web/nginx/`) stay until D3, with their tests.
- **Not done:** the brief asked for `"terraform-version":"1.16.6"` in OPERATIONS 2b. The line already says `1.16.7`,
  which `infra/gcp/terraform.tf` pins exactly (`required_version = "1.16.7"`, and the 2b note says the workspace
  follows it). Applies 1 and 2 ran, so the workspace is on 1.16.7, and a 1.16.6 workspace would refuse to init. Left
  as it is, for the user to confirm.
- **Unchecked until the first run by hand (step 10f):**
  - whether firebase-tools takes WIF's `external_account` credentials;
  - whether `roles/firebasehosting.admin` is enough;
  - what message a console rollback carries. The runbook sets `SITE_DEPLOY` off first, so it doesn't matter.
  - Hosting's header merging, Content-Type on the AASA and bare `/de` were settled against the emulator, with RE2,
    in #194's `web-e2e` (run 43857046841; web D19). They're checked again live after every deploy:
    - one CSP per response, the admin one on `/admin` only;
    - the AASA served as `application/json`, byte-identical;
    - bare `/de` → `/` by its exact rule;
    - one Cache-Control, the last matching rule's;
    - query strings kept;
    - no Location off the site.

    The emulator also showed two things the docs don't say. The `redirects` rules' 301s carry no header rules
    (cleanUrls' 301s do). `/%61dmin` serves `admin.html` under the marketing CSP, where it is inert.
- **Consequences:**
  - Rollback: `SITE_DEPLOY` off, Firebase console → Release history → Roll back, the revert merged while it's
    off, then `SITE_DEPLOY` on and a run by hand.
  - A run by hand deploys the services and the site.
  - **C2 inherits one change:** `scripts/check_policy_in_force.sh`'s EKS half wants the `overlays/eks` web pin to
    serve the version in force. Nothing moves that pin any more, so C2's version bump must drop that half (D3 would
    have).
  - D3 removes the leftover scripts and the nginx image.
- **Amended 2026-11-17 (the first deploy, run 44101115872, step 10f):**
  - firebase-tools takes WIF's `external_account` credentials.
  - `roles/firebasehosting.admin` isn't enough. `firebase deploy` also reads whether the Hosting API is on
    (serviceusage `services.get`), so `site-deployer` also has `roles/serviceusage.serviceUsageConsumer`, and
    nothing else (OPERATIONS 10a.3).
  - Live Hosting differs from the emulator on the admin redirects and on `//`, so `check-hosting.mjs` expects
    production by default and the emulator under `--emulator` (web D21).

## D234 — The site's checks read the app at a pinned commit, `web/.app-ref` (head-architect's decision, 2026-11-16; amends D107, web D10)

- **Context:** `web-checks` checked out `timkrebs/ryft-app` at its main. App PR #112 (Nocturne PR 1, the app's ADR
  0016) changed `Typography.swift`'s shape, so `tokens:check` threw "Typography.swift → size not found". Main has
  been red since #194, and `deploy.yml` deploys nothing while `ci-ok` is red. A merge in another repository broke
  this one, with no PR here to review it.
- **Decision:**
  - `web/.app-ref` holds one full commit SHA of the app and nothing else. `web-checks` reads it, refuses anything but
    40 lowercase hex characters (a branch or a tag would move under the pin), and checks the app out at that commit.
    The value goes through a step output, never into a `run` line.
  - The first pin is `7358f0c99b7a6eb544521e87407b7d2c9bc09556`, app main at #114 (2026-11-17), the commit the
    Nocturne tokens were generated from.
  - Nothing moves the pin automatically. A token update is a PR that moves the pin, regenerates what follows from
    it and passes the drift checks against the new commit (OPERATIONS → GCP → Deploy, roll back, rotate → The app
    pin).
  - Local runs still read whatever `RYFT_APP_DIR` (or `../app`) has checked out. CI's checks against the pin catch
    outputs made from another commit, so the local tools don't check the pin themselves.
- **Rejected:**
  - Dependabot or a scheduled bump. The app's main moves while a design runs over several PRs, and the site
    follows a design once it's done.
  - A git submodule. It would pin the same commit, but it adds a checkout mode to every clone, the hooks and the
    agents' worktrees.
- **Consequences:** app merges no longer turn platform main red. The site can trail the app by design; that gap
  is visible as the pin. Every check that reads the app, in CI, sees the same commit: tokens, Swift licences, the
  AASA's paths, the admin config and the mark.

## D235 — The workflow checks' test reads the pins, and `manifests` runs it on every `.github/` change (2026-11-17)

- **Context:**
  - #198 (Dependabot: `actions/download-artifact` 7.0.0 → 8.0.2 in `deploy.yml`) was green on its PR. Main went red
    at `09b50b4` (run 44117122278): `scripts/tests/check_workflows_test.sh` named the old pin's line verbatim, and
    `job_swap` didn't find it ("the test is stale"). `deploy.yml` deploys nothing while `ci-ok` is red.
  - On the PR, `changes` didn't select `smoke`, the job that runs `make test-scripts`. Its filter has `ci.yml` and
    `scripts/**`, but not `deploy.yml`. Main was the first to run the test.
- **Decision:**
  - The test writes no pin of the repository's workflows. For each of `deploy.yml`'s `deploy`, `site-build` and
    `site` jobs, it reads every SHA-pinned step `uses:` from `deploy.yml` as it is. It swaps each one for the same
    action on its tag (the version in the pin's comment) and expects `check_workflows.sh`'s message for that step's
    `uses:`. A job with no pinned line fails as stale. The lint job's golangci-lint version is read from the
    Makefile's `GOLANGCI_LINT_VERSION` the same way.
  - `manifests` runs `bash scripts/tests/check_workflows_test.sh` right after `./scripts/check_workflows.sh`. Its
    filter has `.github/**` and `scripts/**`, so every change to a workflow, to the script or to its test runs the
    test on the PR. `manifests` already installs the pinned yq the test needs.
- **The selection rule:** a script test that reads the repository's real workflows runs in `manifests`, not only in
  `smoke`. Today that is `check_workflows_test.sh` alone; the others build fixtures of their own.
- **Rejected:**
  - Adding `.github/workflows/**` to `smoke`'s filter. That costs the compose stack, about 7½ minutes, for every
    action bump, to run one test that needs only yq.
  - Keeping the test only in `manifests`. `make test-scripts` stays the whole suite locally, so `smoke` runs it too:
    twice on main and on PRs that select both jobs.
- **Consequences:** a Dependabot bump of an action anywhere under `.github/` runs the test on its own PR, and the next
  bump of a pinned action doesn't touch the test.

## D236 — Cloud Monitoring is the only observability; Grafana Cloud out (**the user's decision**, 2026-11-17; supersedes D224's Grafana half; amended by D237, D244)

- **Context:** D224 had Grafana Cloud read Cloud Monitoring through `grafana-reader` (a service-account key) and take
  the app metrics by OTLP push. Runbook step 11, which would have made the key, the data source, the push, the
  synthetics and the app rules, never ran: `grafana-reader` exists without a key, `OTLP_ENDPOINT` and `OTLP_USER`
  were empty, nothing was ever pushed. A second vendor, a key and a stack for a one-person beta weren't worth it.
- **Decision (the user's):** Grafana Cloud goes for RYFT on GCP; Cloud Monitoring is the only observability. About
  €6 a month for alerting is fine. Two channels, both made by hand in the console: the email `ryft-timkrebs` and the
  Google Cloud app's. D224's logs half stays (`ryft-logs`, 14 days).
- **How (`infra/gcp/monitoring.tf`, `alerts.tf`):**
  - **Signals:** what Cloud Run and Pub/Sub measure themselves; two log-based counters of lines the services already
    write, `ryft_ticks` (the `tick` line, label `result`) and `ryft_errors` (`severity>=ERROR`, no label); five uptime
    checks (the home page, `/privacy`, the AASA always; api's and ingest's `/health/ready` only while they're
    public), every 300 s from three locations; the dashboard "RYFT · Overview". **No label carries an IP, a user id,
    an email or a message id** (`tests/monitoring.tftest.hcl` pins the label set).
  - **Five conditions, one policy each** (the cap is a test: a sixth is a decision and a price): (1) uptime
    `check_passed`, `REDUCE_COUNT_FALSE` by check and host over 1200 s `> 1`, held 600 s; (2) api's or ingest's 5xx
    share over 10 min `> 0.02` and at least 3 5xx, held 600 s; (3) a service with no `result="ok"` tick in 45 min,
    an absent series included, only while the tick runs; (4) a dead-letter hold subscription holds a message; (5) an
    event subscription's oldest unacked message is older than 900 s. The subscriptions come from the topology's
    tfvars, not from a pattern. **Why (5), the lead's pick of the free fifth slot:** scoring and notify have no
    public 5xx condition and no uptime check, and (4) fires only after 20 failed deliveries with backoff. A consumer
    that is down, failing or saturated shows first as an event that ages. SyncSlow and Saturated (`alerts.tf`
    before D236) became dashboard panels instead.
  - **Channels** are data sources, never resources. The app channel's display name is personal data: a sensitive
    variable `alert_app_channel_name` (default `""`), set only in the HCP workspace's UI. Not ephemeral: a data
    source's argument can't take an ephemeral value. `local.alerting = nonsensitive(var.alert_app_channel_name !=
    "")` is the gate (the boolean shows only whether it is set): off, no channel is read and no policy exists; the
    metrics, checks and dashboard are free and stay.
  - **App metrics from logs**, not by pushing the registry to Google (`telemetry.googleapis.com`: a token client,
    resource attributes, a role, unverifiable here) or writing `timeSeries.create` from Go (the most code, a write
    role, a series per instance). The log-based metrics need no Go change and no role and carry the two signals the
    policies need. The OTLP code stays, dormant.
- **Cost a month** (prices not verified here): reading A, $1.50 a condition: **$7.50**. Reading B, possibly from May
  2026, $0.10 a condition and $0.35 per million time series returned: $0.50 + at most about 0.6 M series ≈ **$0.70**.
  Uptime: 5 × 3 × 12 × 730 = 131,400 executions (free up to 1 M). The log-based metrics: at most about 4 MB of
  points (150 MiB free). The dashboard: free.
- **Lost** (no alert, nothing reads the app registry on Cloud Run): TextRefusedByDatabase, NoSync, the APNs and push
  alerts, NewFeedback, the admin alerts, OutboxStuck, the www redirect and probe-flapping checks. The rest map onto
  the five or onto panels (`OBSERVABILITY.md` → What D236 dropped). The admin alerts were the lost-phone detection
  (`AdminWebUsed`): an admin sign-in you didn't make is now noticed only by reading the audit or the `admin_actor`
  lines (OPERATIONS → the admin page).
- **Removed:** the `grafana` provider, its resources, variables and mocks; `grafana-reader` and its
  `monitoring.viewer` (two destroys, no data); `deploy/grafana/synthetics`, `scripts/synthetics.sh`,
  `synthetics_re2.go`, their test, `make synthetics-*` and CI's steps; `deploy/grafana/alerts/ryft.yaml`, its tests
  and `make alerts-apply`; `OTLP_*` in `deploy/run` and `config.env` (`cloudrun_render.py` now refuses the keys).
- **Kept:** the secret `otlp-token` and its accessor, until no serving revision reads it: a rollback to an older
  revision needs it. Its removal is a PR of its own in two applies, because of `prevent_destroy` (runbook GCP 11.6).
  Until D3: `eks-admission.yaml` and its test, `admission-intended.yaml`, `admission_intended.sh`,
  `check_rule_groups.sh`, `make alerts-check` and `alerts-retire-eks`, the `k8s-monitoring` collector, the stack.
- **The lead's design, changed:** the 5xx condition got a floor of 3 (one failed uptime request at night is no
  outage); the subscriptions are derived, not matched; the apply SA needs four Monitoring roles, granted by hand
  (11.2); Error Reporting isn't turned on here (its API isn't on the keep list, it doesn't read the `panic` line's
  `stack` key, its retention is unchecked against the privacy text), so 11.5 makes enabling it the user's decision,
  in a PR of its own; the
  stack can go only once EKS stops sending (D3), and the app rule groups still live in its ruler go by hand (11.7).
- **Unchecked:** both price readings and the free uptime quota; that `increase()` over the log-based DELTA counter
  answers after the first counted tick; the app channel's delivery (11.4 tests it).
- **Privacy:** no new processor (Monitoring is Google's, like Cloud Run and Logging). The metrics are counts by
  service and result; alerts name policies, services, subscriptions and checks. The dashboard's logs panel reads
  `ryft-logs` with the reader's own log permissions, and only the services' stdout and stderr: Cloud Run's request
  log has ERROR entries for every 5xx, with the caller's IP. For RYFT on GCP, C2 need not name Grafana.
- **Consequences:** `OBSERVABILITY.md` → Cloud Monitoring; `OPERATIONS.md` → GCP → 11 and When an alert fires;
  `infra/gcp/README.md`.

## D237 — The app alert channel by id: `alert_app_channel`, null as unset, and a plan that fails on the email channel (2026-11-18; amends D236)

- **Context (found on 2026-11-18, read-only, through the API):** every alert policy lists the same channel twice,
  the email channel `ryft-timkrebs` (type `email`). The project has no other channel in the API and no mobile type
  among its channel descriptors: the Google Cloud app's device ("Mobile Devices" in the console) is no channel the
  API lists or a data source can find, and only the console can pick it. D236's app data source, looked up by
  display name alone, resolved to the email channel. Nothing failed: not the plan, not the apply, not `checks.tf`'s
  enabled check.
- **Decision:**
  - **By id.** The app channel comes in by its full resource name, `alert_app_channel` (a string,
    `^projects/[a-z0-9-]+/notificationChannels/[0-9]+$`). The user attaches the device to one policy in the console
    and reads the name from that policy's `notificationChannels` (runbook GCP 11.1; once, 11.8). The app data source
    and D236's display-name variable go. 11.1 reads the policies with a projection (`displayName`,
    `notificationChannels`), so their edit records, which name who edited them, stay off the screen.
  - **Null is unset.** `default = null`; the validation is `var.alert_app_channel == null || can(regex(…))`. With no
    default at all, every plan, every `terraform test` run and CI would need a value: the gate (unset, no policy and
    no channel read) would be gone, and a value would have to sit in a file. "No default" meant no committed value:
    there is none, and a test fails on one. An empty string is refused, not taken for unset, so an HCP variable
    saved empty fails the plan instead of turning alerting off quietly.
  - **Not sensitive** (HCP's Sensitive off to match). The name is an opaque id, the project and a number: it grants
    nothing, and the device's display name, the personal part, stays in the console. Not sensitive, it drives
    `local.alerting` without `nonsensitive()`, and the plan shows it in every policy, which is where the user checks
    it against 11.1. It is per device, so it is a workspace variable and in no committed file.
  - **A postcondition on the email channel's data source, not a `check`.** A check only warns, and the finding passed
    every plan with its warnings. The postcondition fails the plan when the app channel is the email channel: one
    place, evaluated when the email channel is read at plan time, where a precondition would sit on both policy
    blocks and fail five instances with five identical errors.
  - **By the channel number**, the name's last segment. `projects/<id>/…` and `projects/<number>/…` are the same
    project, so a comparison of the whole names could miss the same channel. The whole number is compared, never its
    end (`11` is not `1`). Another project's channel with the same number fails too, which is harmless: a policy
    takes this project's channels.
  - **Order `[email, app]`** in every policy. `notification_channels` is an ordered list, so the policies applied
    under D236 (`[email, email]`) change in place once: 11.8's plan is 0 to add, 5 to change, 0 to destroy, or 4 to
    change if the console saved the policy the user edited as exactly `[email, app]` (then it already matches).
- **Rejected:** a lookup with a `type` (no mobile type among the descriptors to name); the channel as a resource (only
  the console makes a device channel); sensitive (it would hide the one value the user must check in the plan, and
  protect no secret); a `check` (see above).
- **Lost:** `checks.tf`'s enabled check covers the email channel only, since no data source reads the app's. 11.4's
  test alert is its check, and 11.8 runs it again.
- **Tests** (`tests/monitoring.tftest.hcl`, mocked, plan only): unset, no policy and no data source; set, every
  policy's channels exactly [the email's name, the variable], not sensitive; equal to the email channel's, also
  under the project number, the plan fails (`expect_failures` on the data source); `…/11` beside `…/1` plans; the
  validation refuses a display name, `""`, `…/alertPolicies/1` and a trailing slash; no committed tfvars sets it, no
  `.tf` or tfvars holds a channel id, and every test value is in the fake project `fake-for-tests`.
- **Consequences:** `OPERATIONS.md` → GCP → 11.1, 11.2, 11.4 and 11.8 (once); `infra/gcp/README.md`;
  `OBSERVABILITY.md`; STATUS's 11.1 and 11.2.
  
## D238 — The beta gate on GCP: `warn` first, `on` after a stop rule, in `deploy/run/config.env` (2026-11-18; amends D87; amended by D241)

- **Context:** on Cloud Run `BETA_GATE` was set nowhere, so the code's default (`off`, D87) held: any Supabase
  account could sync. The first testers (5–10, TestFlight, heart rate and sleep: GDPR Art. 9) come next. `on`
  straight away would refuse every account without a redeemed code at the first request after the deploy: the
  operator's own and the smoke user's, if they have none, and `deploy.yml`'s smoke would go red, since it has
  no admin key to make one.
- **Decision:**
  - `BETA_GATE` is a required key of `deploy/run/config.env` (shape `off|warn|on`, lower case), rendered into
    api and ingest only, the two services that run the gate. scoring calls `LoadBeta` but reads only the
    consent mode, so it gets no such line. The mode in force is always the one in git, never the code's
    default.
  - **`warn` first.** It serves every account as before and flags each one without access (`X-RYFT-Gate:
    invite_required`, the access line's `gate`, `GET /v1/me/sync` → `gate`), so the merge refuses nothing and the
    app, which knows the header, asks for a code. In that time the operator redeems a code for their own account
    (in the app, which also proves the TestFlight build takes one) and for the smoke user, and every invited
    tester redeems theirs.
  - **`on` needs** (OPERATIONS → GCP → The beta gate, step 5): 7 days of warn lines with nothing but the smoke
    probe's, every code handed out used, no account without access that should keep it, the testers' build the
    one that took the operator's code (or newer), and `make smoke-prod` green with the key (`gates: invite warn`).
    Then the flip is a PR of one line, and its rollback is the same line back to `warn`.
  - Codes are unbound, single use, expire in 14 days, and their notes name nobody (an unbound code's note was
    never cleared; since D249 it is, 30 days after the code stopped being redeemable). No bound code before the privacy text names the stored address (U3).
  - **`CONSENT_ENFORCE` is unchanged:** not in `config.env`, so the default `on` holds in every step. A sync
    without consent to the current policy is refused throughout, and nothing is scored without one.
- **Amends D87:** D87's runbook made "both `on`" the step before the first external invite, because `warn`
  in the consent gate processes health data without a recorded consent. With the consent gate `on` throughout,
  that reason doesn't apply to the beta gate. So invited testers may redeem while it is still `warn`: under warn
  an account without a code is served, never processed without consent. `on` still comes before the beta is
  opened to anyone not invited.
- **Rejected:**
  - `on` in this PR. It would lock out whichever of the operator's account and the smoke user has no code,
    with no way to tell in advance which: `ryft_gate_refusals_total` isn't read on Cloud Run (D236).
  - Leaving the key optional, with the code's default. A deploy's mode would then be what the code says, not
    what the reviewed PR says.
  - The admin key in `deploy.yml`'s smoke, so CI could redeem or probe by itself. That puts the operator's
    break-glass key into a CI environment for a one-time step.
- **Unchecked here:** that the TestFlight build shows the invite screen on a `403 invite_required` (the app's
  code reads so; the throwaway check after the flip proves it); that the operator's and the smoke user's accounts
  lack access today (the count in step 5 says).
- **Privacy:** no new processor and no new data. The warn lines carry `user_id` like every access line; the
  runbook's prints leave it out, and the count goes through `sort` and `wc`. A code's note names nobody.
- **Consequences:** `scripts/cloudrun_render.py` (the key and the placeholder), `scripts/check_cloudrun.py` (the
  env of api and ingest), their tests, `deploy/run/{config.env,api.yaml,ingest.yaml}`; `OPERATIONS.md` → GCP →
  The beta gate: warn, then on.

## D239 — Before testers: auth mail through Microsoft 365 as a bridge, the restore drill on a new project, feedback by a proposed sixth condition (2026-11-18)

- **Context:** the first testers (5 to 10 friends, TestFlight) come next, and their heart rate and sleep are Art. 9
  data. Three gaps: email sign-up needs mail outside the Supabase team (*Confirm email* is on, D159), Supabase Pro's
  backups were never restored, and since D236 no alert tells the operator about feedback. The research used search
  results only, because WebFetch was refused. Every external claim in `OPERATIONS.md` → GCP → 14a names its page and
  is marked *(search)*.
- **Decision 1, auth mail (Microsoft 365 is the user's choice; the how is the lead's):**
  - Supabase's custom SMTP sends through `smtp.office365.com:587` as a dedicated, licensed user,
    `no-reply@ryftlab.de`. SMTP AUTH is enabled for that mailbox only, and the tenant's default stays as it is.
  - **A bridge, not a home.** The Exchange Team blog (2026-01-27) disables Basic auth for SMTP AUTH by default for
    existing tenants at the end of December 2026, lets admins enable it again, and announces the final removal date
    in the second half of 2027. Supabase documents no OAuth for SMTP. So 14a.5 tests again in January 2027, and
    14a.6 is the way out.
  - Not a shared mailbox: SMTP AUTH signs in with the account's password, and a shared mailbox has no sign-in of its
    own. Not `support@`: its password would sit in Supabase's settings, and every tester's mail sits behind it.
  - **Security defaults:** GoDaddy's SMTP switch turns them off for the whole organisation. The other accounts keep a
    second factor through per-user MFA, turned on first. If they can't, the route stops and the fallback runs.
  - **Sent Items:** Exchange keeps every SMTP AUTH submission there, so each tester's address and a one-time link
    stay in the mailbox. They get a 7-day retention or a weekly emptying, and C2 names the copy.
  - **The fallback:** an EU transactional sender (Brevo, Mailjet or Scaleway Transactional Email), with records in
    `infra/gcp/dns.tf`, in a PR of its own with C2's text. There is no pick here: the providers' DPAs and
    subprocessors weren't read.
  - **Rejected:** High Volume Email (internal recipients only); sending as `support@`; building Supabase's Send
    Email hook now to send through Microsoft Graph with OAuth. That hook is the way to keep Microsoft past 2027, but
    it is a build, not the beta's start.
- **Decision 2, the restore drill:** the newest daily backup goes to a new project ("Restore to a new project": the
  same region, the same processor, compute billed by the hour). A counts-only query runs in both SQL editors, judged
  by plausibility rules, because production moves on after the backup. Then the copy is deleted. **Rejected:** a
  download into a local Postgres. It puts Art. 9 data on a laptop, physical backups can't be downloaded, and the CLI
  dump reads production. On GCP this replaces `OPERATIONS.md` → Backups → Restore drill, monthly, all of it: no
  service or compose stack connects to the copy, and the counts stay on Supabase's pages.
- **Decision 3, feedback:** today the operator hears of feedback only by looking (`/admin` → Feedback,
  `scripts/beta_report.sh feedback`). **Proposed, not built:** a log-based counter `ryft_feedback` of the line
  `feedback received`, with the label `category` only, and a sixth condition "RYFT · New feedback". The line holds
  `feedback_id`, `category`, `request_ids` (a count), the common keys and logx's request keys (`request_id`,
  `client_request_id`, `user_id`, `route`, the trace), and never the message
  (`writeLogKeys`). No id becomes a label. The price is $1.50 a month under D236's reading A; Google's pricing page
  now says alerting is charged from no sooner than 2027-09-01, at $0.35 a month per metric reference. The cap of five
  is a test, so the sixth condition is the user's decision. **Rejected:** a log-match condition, whose notification
  may carry the line's fields.
- **Placement:** a new step 14a. The step table at the top of GCP, step 11 and step 15 stay as they are, because
  other open PRs edit them.
- **Unchecked:** every external page was read through search excerpts only. Also unchecked: whether the December 2026
  default also turns off an explicitly enabled mailbox; whether a GoDaddy tenant offers the Microsoft 365 admin
  center, Exchange Online PowerShell or per-user MFA; the SMTP error codes; whether a copy on physical backups is
  offered for this project; `secureserver.net`'s SPF lookup count; and both alerting prices.
- **Privacy:** the Microsoft route adds a processor for the sign-in mails that the text in force (2026-10-26)
  doesn't name: it names Google Workspace for `support@` and nobody who sends sign-in mail. C2 must name the sender
  (Microsoft through the GoDaddy tenant, with the Sent Items copy, or the fallback provider) and Microsoft for
  `support@` (D214). The drill adds no processor and no place. The proposed counter carries no personal data.
- **Consequences:** `OPERATIONS.md` → GCP → 14a; `STATUS.md`.

## D240 — D53's per-IP limit on GCP: in api and ingest themselves, keyed by `XFF_TRUSTED_HOPS` (2026-11-18; amends D53, D155, D222)

- **Context:** D53's limit (20 requests a second per client address, bursts of 50, before any token) was Traefik's
  middleware on EKS. On Cloud Run nothing in front does it, so requests without a token reached api and ingest
  unthrottled; max instances (api 3, ingest 2) cap the bill, not availability. `API.md` still documented it. The
  user decided on 2026-11-18 to bring it back now; an external Application Load Balancer with Cloud Armor follows
  in a later PR, so the limit must keep working behind it.
- **Decision:**
  - **Where:** `internal/app`, Edge services only (api, ingest), between SecurityHeaders and the start gate:
    `Instrument → Recover → SecurityHeaders → limit → gate`. So the `429` carries `X-Request-ID`, the security
    headers and an access line, and a flood during a cold start is refused at once instead of waiting for it.
  - **Values:** D53's, 20/s, bursts of 50, a token bucket per client key, in memory per instance (stdlib).
  - **The answer:** Traefik's, as `API.md` documents it. Status `429`, body `Too Many Requests` (no newline,
    `text/plain; charset=utf-8`, no JSON) and no CORS headers. `Retry-After` is the wait rounded up, at least 1
    (with 20/s it is always 1). `X-Retry-In` is the wait as a Go duration (`37.5ms`).
  - **The client** (`httpx.ClientKeys`, one per process, shared by this limit, `/v1/admin`'s limit and the
    sampled `client address` line, so they agree):
    - walk `X-Forwarded-For` from the right over all its lines;
    - skip Google's front-end ranges without counting them (as D222);
    - the client is the `XFF_TRUSTED_HOPS`-th remaining entry, and nothing left of it is read;
    - IPv6 is cut to its /64.
  - **`XFF_TRUSTED_HOPS`** is 1–8, default 1. A required key of `deploy/run/config.env`, rendered into api and
    ingest only (D238's pattern), so the count in force is the one in git. It is 1 today: Cloud Run's front end
    appends the caller's address. Behind the external Application Load Balancer it is 2: the LB appends
    `<client>,<lb-ip>`, which that PR's step-9-style `xff_index` check confirms.
    - **2 only with ingress `internal-and-cloud-load-balancing`**, in the same PR. With ingress `all`, a caller
      that reaches `run.app` or the domain mapping directly arrives with one appended entry, and a count of 2
      would take the forged entry left of it. `scripts/check_cloudrun.py` refuses that combination.
  - **The fallback:** a missing header, fewer countable entries than the hop count, or an entry that doesn't parse
    before the client's is reached: one shared key (`RemoteAddr` is no longer read; it was the admin limit's
    fallback). It is safe because on Cloud Run every request through Google's front end carries the entry Google
    appended. Only a wrong hop count or a path that isn't Google's front end lands in the fallback. Those requests
    share one bucket, so the limit still holds (it fails closed) and nothing a client controls becomes a key of
    its own. `RemoteAddr` on Cloud Run is Google's front end anyway, a key every client would share.
  - **Memory bound:** `ratelimit.Capped`, the admin limit's `addrLimit` moved into `internal/ratelimit` with a
    configurable idle time and one map. The edge limit keeps at most 65,536 keys per instance, about 6.3 MiB at
    the cap (measured). A key idle for a minute is dropped: its bucket is full again after 2.5 s, so nothing is
    lost. The sweep runs every 1,024 calls, and at most once a second while the map is full.
    - **When the map is full:** a known key keeps its bucket. Every new key shares one overflow bucket (20/s
      together), so a flood of new addresses fails closed for the newcomers and leaves the known ones alone.
    - The admin limit keeps its values (10/s, bursts of 20, 4,096 keys, 10 minutes) on the same type.
  - **Keys are HMACs:** HMAC-SHA256 of the normalized address under a random 32-byte key made at start, cut to
    16 bytes. Neither limit's map, nor a heap dump of it, holds a plain address, and a key means nothing outside
    the process.
  - **Exempt** (they take no token):
    - the health paths (`/health/live`, `/health/ready`, and compose's `/healthz` and `/readyz`): Cloud Run's
      probes arrive without `X-Forwarded-For` and would share the fallback, and the uptime checks must not fail
      because someone floods. `/health/ready` reuses its answer for 5 s, so a flood there costs no database
      call;
    - `POST /internal/tick`: Pub/Sub's push of the tick, the only push api and ingest take. Its token is the
      tick's to check. `TestEdgeLimitExemptsEveryPushOfApiAndIngest` fails if the topology gains a push to
      either service on a path the limit counts;
    - on api, a request to `/v1/admin/*` bearing `ADMIN_API_KEY`, compared in constant time by the admin
      chain's own code (`Spec.LimitExempt`, `adminKey`). This keeps D222's guarantee that a flood can't lock
      the break-glass key out.
    - Preflights are counted like any request (Traefik counted them too).
- **Privacy (D222):** the limit logs nothing. A refusal shows only as `ryft_rate_limited_total{class="ip"}` and as
  the access line's `code` `ip_limit`. No address is in any log line, metric label or store, and the limit sets
  no trace attribute (`TestEdgeLimitLogsNoAddress`). The `client address` line's `picked` is `xff` or
  `fallback` (was `remote`).
- **Rejected:**
  - Counting hops without the Google-range skip. That changes what D222's step 9 proved for today's shape and
    gains nothing at hops 1.
  - Evicting the oldest key when the map is full (an LRU). A caller rotating /64s would evict real clients and
    get a fresh burst of 50 for each new key: the limit fails open.
  - `RemoteAddr` as the fallback, which keys nothing useful on Cloud Run.
  - Plain addresses as map keys.
  - A production switch to turn the limit off for tests.
  - Waiting for Cloud Armor, which is the next PR and per-LB, not per-instance.
- **Unchecked here:** the shape behind the LB (`<client>,<lb-ip>` with nothing more from Cloud Run's front end) is
  Google's documented header for the external Application Load Balancer, not observed. That PR's `xff_index`
  check decides between 2 and another value.
- **Consequences:**
  - The limits are per instance and reset at a cold start. One address gets at most max-instances × 20/s, and
    with scale to zero usually one instance's worth.
  - **The map can be held full from one IPv6 /48** (65,536 /64s, free from a tunnel broker). Touching each of
    them once a minute takes about 1,100 requests a second per instance, and a little more traffic from
    elsewhere drains the shared bucket. While that lasts, every client that is new or was idle for over a
    minute, testers included, gets `429` on api and ingest. The known keys keep their buckets. Keying IPv6 by
    /48, or counting a /48 once against the cap, would raise that bar. It is left for a follow-up if it is
    ever seen. Cloud Armor's rules in front (the next PR) are the answer.
  - **The tick is the one public path the limit doesn't guard.** A flood of fake ticks costs a token check (a
    parse, an RSA verification for a real Google key id) and two log lines each, bounded by max instances like
    any flood. Limiting it would let a flood that fills the map push Google's real tick into the shared
    bucket, and the brief exempts what Google pushes.
  - **Multi-line `X-Forwarded-For` is read last line first.** Whether Google's front end appends to the last
    line when a client sends several isn't documented. The runbook's burst 2b sends two forged lines and
    would show it.
  - Requests without `X-Forwarded-For` share the fallback bucket: local compose, `make smoke`, `make load`.
    The smoke is sequential and stays under it. `scripts/load/day.js` gives each k6 user an address of its
    own in 198.18.0.0/15, so the load test measures the services, not this limit.
  - Files: `internal/httpx` (`ClientKeys`; `Instrument` takes it), `internal/ratelimit` (`Capped`, `Idle`,
    `Clock`), `internal/app` (`iplimit.go`, `Spec.LimitExempt`, `Deps.Clients`), `internal/config`
    (`XFFTrustedHops`), `cmd/api` (`adminKey`, the admin limit on `Capped`), `scripts/cloudrun_render.py`,
    `scripts/check_cloudrun.py`, `deploy/run/{config.env,api.yaml,ingest.yaml}`, `API.md` (2026-11-18),
    `OBSERVABILITY.md`, `OPERATIONS.md` → GCP → The per-IP limit.

## D241 — `BETA_GATE` off: the beta has no invite codes (**the user's decision**, 2026-11-18; amends D238)

- **Context:** D238 set `BETA_GATE=warn` on api and ingest, with `on` after a stop rule and a code for every
  account that keeps access. On 2026-11-18 the user decided the beta gets no invite codes. The two unused
  codes (`beta 1 operator`, `beta 1 smoke`) were already revoked.
- **Decision:** `deploy/run/config.env` sets `BETA_GATE=off`. The key stays required (D238's reason holds: the
  mode in force is the one in git). Under `off` every signed-in account is served as under `warn`, and nothing
  is flagged as missing a code: no `X-RYFT-Gate: invite_required`, and `GET /v1/me/sync` → `gate` is never
  `invite_required` (it still says `consent_required` until the user consents). Access on
  the server is to come with App Attest, which is still to be decided. Until then nothing on the server tells
  the TestFlight app from any other client with a confirmed Supabase account.
- **Unchanged:** `CONSENT_ENFORCE` (not in `config.env`, so the default `on` holds): nothing is synced or
  scored without consent to the current policy. Also unchanged are the per-user limits, the code routes
  (`POST /v1/me/invite`, `/v1/admin/invites`) and the stored grants. An account that redeemed a code keeps
  its row. The per-IP limit on GCP (#211, D240) is merged and deployed (2026-11-19), with `XFF_TRUSTED_HOPS=1`.
- **Amends D238:** its "`on` before the beta is opened to anyone not invited" no longer holds. Who gets the
  app is TestFlight's list. The server admits any confirmed account. OPERATIONS → GCP → The beta gate keeps
  its steps for a later `warn` or `on`, behind a note that the gate is `off`.
- **Rejected:** staying on `warn`. It flags every tester (the app shows "Action needed: enter your invite
  code") for codes nobody will hand out.
- **The risk, which the user confirms with the PR:** anyone who signs up with Supabase (*Confirm email* is on,
  D159) and has the API's address can sync their own data after consenting. Each new account gets its own
  per-user budget, so the per-user limits don't cap many accounts; the per-IP limit (D240) and max instances
  cap the load and the bill. What is stored is theirs, under the same consent and deletion rules. App Attest is
  the answer that is still to be decided.
- **Privacy:** no new processor and no new data.
- **Consequences:** `deploy/run/config.env`; `OPERATIONS.md` → GCP → The beta gate (the note) and Beta → The
  gates and their modes (the GCP note); `scripts/smoke_prod.sh`'s header comment; `STATUS.md`. The merge's
  `deploy.yml` rolls api and ingest with `BETA_GATE=off`. The rollback is the same line back to `warn`.
- **Open, not here:** the site still tells testers the beta needs an invite code (`web/messages/en.json`,
  `web/content/legal/en/support.mdx`). Under `off` the app never asks for one. That text is a web PR of its
  own (the site is out of this one's scope).

## D242 — The edge: an external Application Load Balancer with Cloud Armor in front of api and ingest, in four phases (2026-11-18; amends D217, D222's logging rule, D224, D226; **the user's decisions, 2026-11-19:** the stop line €45 from `built` on, Cloud Run's request log of api and ingest excluded below 5xx, about €28 a month)

- **Context:** api and ingest are public on Cloud Run through domain mappings (D217), ingress `all`, and limit each
  address per instance (D53, D240). Nothing sits in front of them: no WAF, no limit across instances, and a flood
  spread over instances meets each instance's own bucket. The head-architect's brief (2026-11-18) asks for an edge
  with Cloud Armor, built so that nothing moves until it is proven, and merged with nothing planned. Prices and
  Google's limits below were read from search results (WebFetch was not available); each is marked *(search)* with
  its page.
- **The user's decisions (2026-11-19), no longer open:**
  1. the stop line is **€45 from `built` on**: the budget "RYFT 50 EUR"'s existing 90 % mail, so no new threshold
     rule (below, The stop line);
  2. **Cloud Run's request log of api and ingest is excluded below 5xx** (exclusion (2), `run-requests`, with
     `built`);
  3. **about €28 a month is accepted** (below, Cost).
- **Decision:**
  - **A gate, four phases** (`edge` in `infra/gcp/gates.auto.tfvars`, `off | built | live | locked`, default `off`,
    refused unless `serve` is true; each flip a reviewed one-line PR, never a workspace variable):

    | Phase | The apply | One step back |
    | --- | --- | --- |
    | `off` | nothing: the plan of the merge is today's (no edge resource, 16 APIs, the sink and dashboard as they are) | — |
    | `built` | the load balancer, Cloud Armor, the certificates, `compute` and `certificatemanager` on the keep list, the sink's two exclusions, two log-based metrics, four dashboard tiles. Nothing points at it | `off`: all destroyed; the two APIs stay on (`disable_on_destroy = false`) |
    | `live` | `api.` and `ingest.` become A records at its IPv4 address (TTL 300); the mappings stay as the way back | `built`: A back to CNAME |
    | (deploy PR) | ingress `internal-and-cloud-load-balancing` and `XFF_TRUSTED_HOPS=2` on api and ingest, within the hour after `live` | revert it |
    | `locked` | the two domain mappings destroyed, after 7 clean days | `live`: the mappings come back, but their certificates issue only once DNS points at ghs again |
  - **The load balancer** (`infra/gcp/edge.tf`): global external Application LB (`EXTERNAL_MANAGED`), one global IPv4
    address (Premium, as every global address is), a serverless NEG and a backend service per service (the policy,
    `log_config` 1.0, no health check, no `timeout_sec`, no CDN; protocol `HTTP`, the API's default, because Google's
    setup with a serverless NEG passes none and documents it as ignored *(search)*), a URL map by host (any other host
    is a 301 to `https://ryftlab.de/` and reaches no backend), an SSL policy `MODERN` with TLS 1.2 at least (Google's
    default admits 1.0), Certificate Manager certificates by DNS authorization in one certificate map (both go ACTIVE
    while DNS still names the mappings), 443 and a redirect on 80 on the same address.
  - **The policy** (Cloud Armor Standard, one policy, rules inline): six WAF rules, one per preconfigured set
    (`sqli`, `xss`, `lfi`, `rce`, `scannerdetection`, `protocolattack`, all `v33-stable`, sensitivity 1,
    `deny(403)`), **in preview**, at priorities 1000 to 1005, each enforced on its own later by one line of a local
    map; one **enforced** `rate_based_ban` at 2000 keyed on `IP`; the default rule allow (no geo blocking); JSON
    parsing `STANDARD`, log level `NORMAL` (VERBOSE would log matched body snippets: health data). The WAF rules come
    first because a throttle's conform action `allow` ends the evaluation.
  - **The rate values:** 300 requests per 10 s per address, then `deny(429)`; a ban at 6,000 per 300 s, for 600 s.
    300 is above the most D53's in-process bucket admits in 10 s (50 + 20 × 10 = 250), so the instance's limit acts
    first; above one user's per-user ceilings on both hosts together (API.md: api 60 + 10/s = 160 per 10 s, ingest's
    sync 60 + 2/s = 80: 240); below three api instances' worth (750), so a flood spread over instances ends at the
    edge. The ban counts only the requests over the rate limit (the API reference *(search)*): 6,000 of them in five
    minutes is about 50 a second sustained, which no app does. Within Google's limits *(search)*:
    `interval_sec` one of 10, 30, 60, 120, 180, 240, 300, 600, 900, 1200, 1800, 2700, 3600; a `rate_based_ban`'s counts
    1 to 10,000; `ban_duration_sec` one of 60, 120, 180, 240, 300, 600, …. The uptime checks (2 hosts × 3 locations
    every 5 minutes), the smoke (sequential) and the tick (Pub/Sub to `run.app`, never through the edge) are nowhere
    near it.
  - **IPv4 only:** no IPv6 address and no AAAA. Cloud Armor documents no prefix key for a rate limit *(search: ALL,
    IP, HTTP-HEADER, XFF-IP, HTTP-COOKIE, HTTP-PATH, SNI, REGION-CODE, TLS JA3/JA4, USER-IP, ASN)*, so an IPv6 client
    would get a key per address of its /64. IPv6-only phones come in through their carrier's NAT64. Once `locked`, no
    /48 can fill D240's map.
  - **Logs** (`logging.tf`): the load balancer logs every request (sample 1.0), and from `built` on the sink
    `ryft-logs` takes everything except two exclusions: (1) the load balancer's entries that are neither a Cloud Armor
    denial nor a preview match, `resource.type="http_load_balancer"` and `NOT (jsonPayload.enforcedSecurityPolicy.outcome="DENY"
    OR jsonPayload.previewSecurityPolicy.outcome="DENY")` (field names from Cloud Armor's request-logging page
    *(search)*: a throttle that exceeds logs outcome DENY with `rateLimitAction`; `previewSecurityPolicy` appears only
    when a preview rule matched); (2) **the user's decision (2026-11-19)**, Cloud Run's request log of api and ingest
    below 5xx (`logName=…/logs/run.googleapis.com%2Frequests`, `resource.labels.service_name=("api" OR "ingest")`,
    `httpRequest.status<500`). Today it keeps every caller's IP, URL and user agent for 14 days. Their 5xx stay: they
    are the only record of a failure Cloud Run makes itself (a request timeout, no instance), which the services'
    access line never sees, and the 5xx alert's text reads them (`alerts.tf`, unchanged). scoring's and notify's request
    logs stay whole: their callers are Pub/Sub's pushes from Google's addresses, and the event backlog alert reads their
    429s. Without (2), an IP would be kept for every request to api and ingest. What no sink takes is stored nowhere
    (`_Default` is off, `_Required` takes audit logs only).
  - **Enforcing a WAF rule** (runbook 16 → Enforcing a WAF rule): after 7 days with no preview match, at that rule's
    priority, on a request the backend answered below 400. The app's real requests carry a token and succeed;
    scanners probe a public host every day and get 401 or 404. "No match at all" would never come.
  - **Metrics and tiles** (`monitoring.tf`, from `built` on): `ryft_edge_denials` and `ryft_edge_preview_matches`,
    counted from the kept entries, one label `priority` (a closed set: 1000 to 1005, 2000), never the IP (the rate
    rule's `rateLimitAction.key` holds it), a URL or a user agent; tiles for the load balancer's requests by backend
    and code class, its 429s by backend, Cloud Armor's blocked or not by backend, and the denials and preview matches
    by priority. **No alert policy** (the cap of five stays). At `off` the dashboard is today's, byte for byte.
  - **DNS** (`dns.tf`): one record set per host whose type and data follow the gate (`google_dns_record_set.host`,
    moved from `.mapping`), because Cloud DNS can't hold a CNAME and an A at one name, and two resources could create
    the A first. `type` isn't ForceNew: the provider writes the change as one Cloud DNS change (delete the CNAME, add
    the A), so `live`'s plan is 0/2/0. A `-/+` would leave a gap that resolvers cache as NXDOMAIN: the runbook makes it
    a stop.
  - **The order, and why:** `built` → `live` → the deploy PR within the hour → `locked` after 7 clean days. In `live`
    with `XFF_TRUSTED_HOPS=1` every request through the load balancer keys the in-process limit on the load balancer's
    own address (the LB appends `<client>,<lb-ip>`; `clientip_test.go`'s "hops 1 behind the load balancer" pins
    it, `xff_index` 4 of 5): one bucket per
    instance for everyone, so the deploy PR follows at once. The mappings go last: until then reverting the deploy PR
    and `live` → `built` is the whole way back with valid certificates. In `live` the mappings' certificates can no
    longer renew (DNS doesn't point at ghs), so `live` is not a place to stay for months either.
  - **check_cloudrun's order rule** (`scripts/check_cloudrun.py`, added once #211 had merged; it reads `edge` from
    `infra/gcp/gates.auto.tfvars`, `off` when no line sets it, and refuses a value outside the four or a second
    line): ingress `internal-and-cloud-load-balancing` on api or ingest is refused unless `edge` is `live` or
    `locked` (with `off` or `built` DNS names the mappings, which that ingress refuses: everyone locked out), and
    with `XFF_TRUSTED_HOPS=1` (every client in the load balancer's one bucket); `edge = "locked"` is refused unless
    both have it. With D240's rule (a count above 1 only with that ingress) the deploy PR is exactly the pair. So
    the order built → live → deploy PR → locked holds in CI, and the reverse for a rollback (`live` → `built` is
    red until the deploy PR is reverted). CI's `smoke` (its test) and `manifests` (`make cloudrun-check`) jobs run
    when `gates.auto.tfvars` changes.
  - **The apply account's roles** (runbook GCP 16.1, as 2d): `roles/compute.loadBalancerAdmin`,
    `roles/compute.securityAdmin` (security policies; the attach needs `compute.backendServices.setSecurityPolicy` and
    `compute.securityPolicies.use`) and `roles/certificatemanager.editor` (includes `certmaps.use` and
    `dnsauthorizations.create` *(search)*), with a `gcloud iam roles describe` check. The plan account's
    `roles/viewer` covers the reads (16.1 checks it).
- **Rejected:**
  - Two WAF rules with three sets each: $4 a month cheaper, but a set could not be enforced on its own.
  - `XFF_IP` as the rate key: a client writes `X-Forwarded-For`.
  - IPv6 on the load balancer: no prefix key (above).
  - The throttle before the WAF rules (a lower priority number): its conform `allow` would end the evaluation, and the
    WAF rules would never run.
  - A custom role for the apply account: one more object to maintain by hand for an account that already holds
    `projectIamAdmin` (2d's note: owner-equivalent in effect); predefined roles, the narrowest that cover it.
- **The Compute Engine API's side effects** (a project without an organisation): enabling it creates the default
  service account `<number>-compute@developer.gserviceaccount.com` with **Editor** *(search,
  docs.cloud.google.com/compute/docs/access/service-accounts)* and usually the network `default` with four firewall
  rules. Nothing here uses either. Runbook 16.3, right after `built`'s apply, removes the binding, disables the
  account and deletes the rules and the network. `infra/gcp` manages no project-level binding authoritatively
  (`tests/iam.tftest.hcl` refuses a `google_project_iam_binding` or `_policy`), so nothing fights that.
- **Cost a month** (prices *(search)*):
  - forwarding rules: $0.025 an hour for the first 5 (both rules fit) = **$18.25** at 730 hours; $0.01 an hour for
    each beyond (cloud.google.com/load-balancing/pricing);
  - data processing: $0.008 per GiB in and out on that page's example; outbound $0.008–0.012 by region (Google's 2022
    announcement); europe-west1's rate unverified; under $0.10 at the beta's volume;
  - Cloud Armor Standard (cloud.google.com/armor/pricing): a policy $0.006849315 an hour (**$5.00**), a rule
    $0.001369863 an hour ($1.00), $0.75 per million requests. The page bills rules in preview the same. 8 rules (6 WAF,
    the rate rule, the default) = **$8**;
  - Certificate Manager: the first 100 certificates $0 (cloud.google.com/certificate-manager/pricing); 2 used: $0;
  - **total about $32 a month (≈ €28)**: $18.25 + $5 + $8 + under $1 of requests and data. $2 above the brief's
    $25–30, because every rule is billed. **Accepted by the user (2026-11-19).**
  - In a flood, every denial and ban is a kept entry (about 1.5 KB): a million is about 1.4 GiB of Cloud Logging, inside
    the free 50 GiB a month, and about $0.72 a million beyond it (on top of Cloud Armor's $0.75 a million).
  - Unverified: whether the default rule is billed as a rule (counted here); whether preconfigured WAF evaluation adds
    a per-request fee in Standard; the global address while a forwarding rule uses it (taken as $0); DNS
    authorizations and certificate maps (no price found); europe-west1's processing rate; egress (paid through Cloud
    Run today, the same bytes).
- **The stop line** (D226): the €20 line is below the edge's fixed ~€28, so once `built` the edge alone would cross
  it. **The user's decision (2026-11-19): from `built` on the line is €45**, which is the budget "RYFT 50 EUR"'s
  existing 90 % mail: no new threshold rule. An optional €20 mail (`percent=0.40`) is not part of the runbook; if
  one was added, it is removed (runbook → The stop line). Below `built` (and back at `off`) the line stays €20. The
  stop line's commands still close api and ingest (the load balancer calls Cloud Run as `allUsers`), but the load
  balancer keeps billing under it; cutting its cost means going back `live` → `built` → `off` (and from `locked`
  first to `live`).
- **Privacy:** the load balancer's entries hold the client's IP, the URL and the user agent. With the user's decision
  (2) the stored IPs are only those of blocked, flagged or failed requests, 14 days, in `ryft-logs` (EU). **What the
  privacy text (C2, not this PR) must name:**
  - the load balancer's and Cloud Armor's logs (Google Cloud, already a processor), only for requests Cloud Armor
    denied or a preview rule flagged;
  - Cloud Run's request log, only for requests that failed with a 5xx;
  - in each: the IP, the URL and the user agent;
  - kept 14 days.

  The purpose is security: blocking attacks and abuse, and finding server errors. This **amends the head-architect's
  "no IP in any log line"** (D222's context) for Google's logs only: our own lines still hold none. Design §8's
  planned C2 line ("the IP address and user agent of every API request, in Google's request logs, 14 days") is
  untrue from `built` on and needs this list instead. Until `built` the text in force is unchanged (no edge, and
  Cloud Run's request log is kept whole, as today).
- **Unverified here:** every external page (search excerpts only); the backend protocol's effect on the hop to Cloud
  Run (built's 33/31 MiB check decides); that the load balancer appends exactly `<client>,<lb-ip>` (built's XFF check
  decides); that the provider changes a record set's type in place (read in its source; the plan shows it, and a
  `-/+` is a stop); the
  Cloud Monitoring name of the log-based metrics' resource (the tile has no `monitored_resource` selector);
  `networksecurity…/https/request_count`'s labels; which certificate an unknown SNI gets; how long a
  domain-mapping certificate lasts once it can't renew; that Pub/Sub's push from this project counts as internal
  traffic under the new ingress *(search: docs.cloud.google.com/run/docs/securing/ingress)*, which the deploy PR's tick
  check decides.
- **Consequences:** `infra/gcp/{edge.tf,variables.tf,gates.auto.tfvars,locals.tf,project.tf,run.tf,dns.tf,logging.tf,
  monitoring.tf,outputs.tf}`, `tests/edge.tftest.hcl` and the other tests pinned to `edge = "off"`;
  `OPERATIONS.md` → GCP → 16 (and 2a, 2d, the stop line, When an alert fires); `OBSERVABILITY.md`;
  `infra/gcp/README.md`; `STATUS.md`; and, once #211 (D240) had merged, in the same PR: `scripts/check_cloudrun.py`
  and `scripts/tests/check_cloudrun_test.sh`, CI's `smoke` and `manifests` path filters, one `clientip_test.go`
  case.
- **Status:** `live` since 2026-11-19 (#216 applied, the deploy PR #217 merged); `locked` after 7 clean days.

## D243 — On a push to main, the web jobs run only when the web paths changed since main's last green commit (**the user's decision**, 2026-11-19; amends D107)

- **Context:** D107 runs every check of `ci.yml` on a push to main, `web-checks` and `web-e2e` included.
  `web-e2e`'s Lighthouse step flakes on Total Blocking Time (#214: a median of 154 ms against 100). That turned
  `ci-ok` red and stopped `deploy.yml` at "wait for ci-ok" on a commit that changed no web file. The edge's next
  steps (`live`, the deploy PR, `locked`) are non-web pushes, and the deploy PR is time-bound. The user decided
  that on main the web jobs run only when the web paths changed. The 100 ms budget stays for web changes.
- **Decision:**
  - On a push to main, the `changes` job's step `since-green` takes the newest green `ci` run on main. That is
    a push or a manual run, other than the current one.
  - The step compares that run's commit with this one through the compare API (`actions: read`,
    `github.token`, no new secret).
  - `web-checks` and `web-e2e` are skipped only when none of the web paths changed, a rename's old name
    included. The web paths are the PR filter's `web` list: `web/**`, `docs/SCORING.md` and `ci.yml`.
  - The list gains `.githooks/**`, `scripts/check_bytes.sh` and `scripts/lib/charpolicy.py`.
    `web/tests/hooks.test.ts` runs them, and until now only main's every-push run did when a PR changed
    them alone.
  - When they are skipped, a `::notice` "web checks skipped" names the base commit and its run.
  - Main's commit message keeps its brand check: a step in `manifests`, which runs on every push. Until now
    `web-checks`' `npm run brand` did that check; its file scan covers only `web/`.
- **Why since the last green commit, not the parent:** `deploy.yml`'s `site` job ships `web/` whenever it
  differs from the live release. A red web commit followed by a non-web one would ship the red `web/`
  unchecked. Counted from the last green commit, the induction holds: every green commit's web paths passed
  `web-e2e` on a commit with the same ones.
- **Fail-safe:** the web jobs run when:
  - the runs or the compare can't be read;
  - no run is green;
  - the base commit isn't an ancestor of this one (`ahead` or `identical`, behind by 0);
  - the compare lists no files, or 300 or more (its cap, so the list may be truncated);
  - the step breaks or hangs (`continue-on-error`, a 2-minute timeout; `skip` is written last).

  A manual run executes everything, as before. Every other job keeps running on every push to main.
- **Accepted:**
  - Only green runs count, so a newer red run on the same web paths doesn't stop a later skip. This covers
    a manual run that went red after a repository variable baked into the site changed (`TESTFLIGHT_URL`,
    `SUPPORT_EMAIL`, which are no path).
  - After changing such a variable, run `gh workflow run ci.yml --ref main`. Don't start `deploy.yml` by
    hand until that run is green.
- **Consequences:**
  - `.github/workflows/ci.yml`: the `changes` job, the `web` filter, the two web jobs' `if`, and `manifests`'
    message check.
  - `OPERATIONS.md` → GCP → Deploy, roll back, rotate → The site; `STATUS.md`.
  - The paths in `since-green` and in the PR filter's `web` list change together (a comment at both).

## D244 — The sixth condition: feedback and admin access, one log-based counter (**the user's decision**, 2026-11-19; amends D236, builds D239's decision 3)

- **Context:** since D236 no alert told the operator of a feedback (Grafana's NewFeedback) or of an admin
  sign-in (`AdminWebUsed`, the lost-phone detection). D236's cap of five conditions is a test. D239's
  decision 3 proposed a sixth for feedback alone and left it to the user. The user said yes on 2026-11-19,
  with the admin page in the same condition. PR A builds it: ticket A1 the api's new line
  (`backend/cmd/api`), ticket A2 the metric and the policy (`infra/gcp`).
- **The kinds, and the events behind each.** All three are INFO lines on api's stdout:
  - `feedback received` (`feedback.go`): once per report stored. Its keys (`feedback_id`, `category`,
    `request_ids`, logx's request keys) stay in the log.
  - `admin signed in` (A1): once per operator admin session per instance, when an operator's token passes
    with a TOTP at most 10 minutes old. A fresh TOTP marks a session's start. The page asks for the code
    at sign-in and again after 12 hours (`mfa_required`), and a token keeps the time of its TOTP (`amr`)
    through its refreshes, so every later request of the session carries an older one. The line has no
    key of its own (no `user_id`, no `admin_actor`).
  - `admin auth rejected` (`adminauth.go`'s `reject`), but not for `reason` `missing` (no bearer: crawlers
    on `/v1/admin/*`) or `expired` (the operator's own page with an old access token; it refreshes once and
    goes on). A negative list on purpose: a reason added later counts by default.
  - **Not counted:** the key's use (scripts, `make smoke-prod` with the key; each call is audited, and
    counting it would make every script run a notice), and `admin second factor required` (a real operator
    without a fresh second factor: an audit row, and the page handles every 12-hour re-challenge itself).
- **The metric** `ryft_notices` (`monitoring.tf`): `DELTA`, `INT64`, like `ryft_ticks`. Its filter is
  `resource.type="cloud_run_revision"`, `resource.labels.service_name="api"`, the stdout log, and the three
  messages with the two reasons left out. Every OR group has its parentheses, because in Logging's query
  language OR binds tighter than AND. One label, `kind` = `EXTRACT(jsonPayload.message)`: the three
  messages, a closed set by the filter. Not gated, free like the others.
- **The policy** "RYFT · Feedback and admin access" (`alerts.tf`, a third block, `count = local.alerting ?
  1 : 0`, both channels, severity WARNING). A classic threshold on
  `logging.googleapis.com/user/ryft_notices`: `ALIGN_SUM` over 300 s, `REDUCE_SUM` by `metric.label.kind`,
  `> 0`, held 60 s, trigger 1, `evaluation_missing_data` `EVALUATION_MISSING_DATA_INACTIVE`, `auto_close`
  1800 s, `notification_prompts` `["OPENED"]`. The documentation's subject is `RYFT · ${metric.label.kind}`.
  Its text gives the first look per kind: `/admin` → Feedback or `scripts/beta_report.sh feedback`; the
  lost-phone runbook (OPERATIONS → Beta → Admin sign-in → Lost phone, or any doubt about the admin account)
  and `/admin` → Audit; Logs Explorer for the reason. It holds "First look" and `alert_look` like the others.
  - **Why a classic threshold:** D236 left `increase()` over a sparse `DELTA` counter unverified, and one
    feedback is one point. A 5-minute sum `> 0` holds for that one point.
  - **Why missing data inactive:** without it, an incident opened by one feedback stays open until
    `auto_close` (30 minutes without data), and a second feedback in that time falls into the open incident
    without a notification. With `INACTIVE`, missing data counts as not firing. The incident closes once the
    5-minute window is empty, and the next line opens a new one and notifies again. Google says the setting
    needs a duration of at least 60 s (it is ignored at 0), hence 60 s. Only the opening is notified, so
    there is no closing mail for every feedback.
  - A flood (a scanner's bearers) stays one incident while the lines keep coming: the series stays above 0.
  - **Schema:** `terraform validate` checked every field against the pinned provider, 8.11.0
    (`.terraform.lock.hcl`). `notification_prompts`, `documentation.subject` and `evaluation_missing_data`
    are in it, and none was left out. `terraform providers schema -json` needed an approval this headless run
    didn't have, so validate was the check: it fails on any argument the schema lacks.
- **The price** *(search)*: Google's pricing page (https://cloud.google.com/products/observability/pricing)
  was read only through search snippets, on 2026-11-19. Monitoring charges for alerting no sooner than
  2027-09-01. Then it charges $0.35 a month per metric reference in a policy, and $0.50 per million points
  returned. This policy has one metric reference and at most three series (one per kind), usually none. So
  it costs $0 until then and about $0.35–0.45 a month after. At most 3 series × 43,800 one-minute
  evaluations ≈ 0.13 M points ≈ $0.07, if it is evaluated every minute. The brief's $1.50 is D236's
  reading A, which is no longer on the page. **Unverified:** the date and both rates from the page itself,
  how often a threshold condition is evaluated (the points), and whether the free allotment applies.
- **Rejected:**
  - A log-match condition: its notification may carry the line's fields, `user_id` among them (logx's
    request keys).
  - Three metrics, one per line: three metric references, three prices, the same signal.
  - PromQL: `increase()` over the sparse counter is unverified (D236).
  - A key added to each line to filter on: a change to two existing lines and their key tests, for nothing
    the message doesn't already say.
  - Counting the key: every script run would notify.
  - A dashboard tile: it would change the dashboard in this plan. It is a free follow-up PR.
- **Lost, or unchecked:**
  - Per-instance dedupe. Two instances that serve a session's first 10 minutes write two `admin signed in`
    lines. Within 5 minutes they are one incident; further apart, two notices. An instance that joins
    later sees an older TOTP and writes nothing.
  - A stolen access token whose TOTP is over 10 minutes old writes no `admin signed in`. The audit read
    stays (OPERATIONS → Beta → Admin sign-in).
  - A `LOG_LEVEL` above `info` silences all three lines, and the policy with them (as with condition 3).
  - The rendering of `${metric.label.kind}` in the subject and the text. Google's documentation-variables
    page says a label kept by `group_by` is available, and a value that doesn't start with a letter is left
    out (all three start with one). 14a.9 checks it.
  - The latency: a log-based metric's points arrive a minute or two after the line. With the 60 s hold
    and the evaluation, that is about 5 minutes.
  - One incident per kind: while one is open (its line in the last 5 minutes), another line of that kind
    notifies nothing of its own. A second sign-in within about 5 minutes of yours, someone else's, is no
    second notice: read the incident's chart (two points) and the audit after every sign-in alert.
  - The policy is created right after its metric, and a "Cannot find metric(s)" error is likely while
    Monitoring doesn't know the new descriptor yet: the pinned provider (8.11.0) retries only concurrent
    edits, not that error (the review read it in the provider). 14a.9 plans again then. Not seen here.
  - The price (above).
- **Privacy:** no new processor: Monitoring, Logging and the Google Cloud app are Google's, as since D236.
  `admin signed in` has no key of its own. The label holds the message only, a closed set, and no id
  becomes a label. The mail and the push carry the policy's name, the kind and the documentation's text,
  which names no account, no report and no reason. A test pins that: no `user_id`, `email`, `feedback_id`,
  `request_id` or `admin_actor`, and no `${log.…}` variable. The privacy text needn't change.
- **Plan counts:** with alerting on, 2 to add, 0 to change, 0 to destroy (`google_logging_metric.notices`,
  `google_monitoring_alert_policy.notices[0]`). With it off, 1 to add. The same under the stop line and
  with `serve = false`. No existing resource's address or attribute changed (comments only). The
  `monitoring` output gains the policy and the metric. A rebuild's apply 1 is 123 to add.
- **Tests** (`tests/monitoring.tftest.hcl`, `tests/edge.tftest.hcl`; `terraform test` 76 passed):
  - `six_conditions_at_most`: six with every gate open, three policy blocks.
  - Every loop over the policies includes the new one, and the output lists six.
  - Gate off: no notices policy, and the metric exists. The stop line keeps it (five policies), and so
    does `serve = false`.
  - The metric's filter exactly, its one label, and the forbidden-label regex.
  - The three messages and the two excluded reasons are the strings the api writes (`feedback.go`,
    `adminauth.go`, `internal/auth/supabase.go`), so a rename in Go fails the test instead of silencing
    the condition.
  - Go (`backend/cmd/api`): one `admin signed in` per operator and TOTP time, the window's edges and the
    30 s skew, and the line holds no `user_id` or `admin_actor`.
  - The condition's aggregation, comparison, threshold, duration, missing data, `group_by` and trigger.
  - The documentation's kinds, `/admin`, the script and the lost-phone runbook, with no identifier and
    no `${log.`.
- **Consequences:**
  - `infra/gcp/{monitoring,alerts,outputs}.tf` and `README.md`.
  - `OBSERVABILITY.md` → Cloud Monitoring: the third metric, six conditions, What D236 dropped, Cost.
  - `OPERATIONS.md` → GCP → 4 (123), 11, 14a.8 (built), 14a.9 (new: the plan, the apply, a test), and
    When an alert fires; Beta → Admin sign-in; Data protection (logs).
  - The user's apply is 14a.9.

## D245 — App Attest: the contract first, `403 app_attest_required`, an HMAC app token checked without a database read (**the user's decision**, 2026-11-19; amends D241; amended by D247)

- **Context:** since D241 the server admits any confirmed Supabase account, and nothing tells the TestFlight app
  from a script with a valid session. The user decided on 2026-11-19: App Attest, yes; the contract first and docs
  only, so the app can start; the server in a brief of its own, shipped in mode `off`. The head architect's draft
  is the base; every change to it is listed below with its reason. The contract's author read no external page:
  there was no web search tool, and `curl` needs approval. Apple's behaviour was written from Apple's documentation
  as known. The lead then confirmed part of it through search snippets on 2026-11-19 (*(search)*, listed below); the
  rest stays *unverified*, and the server PR checks it against a real device's attestation before `warn`.
- **Decision (the contract):** `API.md` → Conventions → App Attest, the Errors paragraph, the Swift mirror and the
  changelog of 2026-11-19:
  - `POST /v1/app-attest/challenge` (no body) → `200 {challenge, expires_at}`. Opaque, single use, for the account,
    5 minutes; at most 5 open per account. Any call that names it uses it up, whatever it answers.
  - `POST /v1/app-attest/keys` `{key_id, attestation, challenge}` → `201 {key_id}`. Apple's seven attestation checks:
    the chain to Apple's App Attestation Root CA, held by the server; the nonce in extension
    `1.2.840.113635.100.8.2`; the key id against the certificate's key and the credential id; the RP ID hash of
    `M77SKHKG63.dev.timkrebs.ryft` (the AASA's and `infra/gcp/monitoring.tf`'s `local.app_id`); counter 0; the AAGUID.
    The key is stored per account and key id. At most 10 keys per account (the eleventh deletes the least recently
    used), and a key unused for 90 days is deleted.
  - `POST /v1/app-attest/token` `{key_id, challenge, assertion}` → `200 {token, expires_at, ttl_sec}`, 3600 s. The
    key is looked up (`404 app_attest_key_unknown`), then the challenge, the signature over the nonce, the RP ID
    hash, and a counter above the stored one, which is then kept.
  - **Client data, byte-exact:** `clientDataHash` = SHA-256 of the UTF-8 bytes of the challenge string as received,
    for the attestation and the assertion alike. The challenge is never decoded. Today it is 32 random bytes in
    base64url without padding (43 characters), which the server PR keeps; the app may not rely on that. `key_id` is
    `generateKey()`'s string unchanged, standard base64 with padding (44 characters, 32 bytes). The attestation and
    the assertion are `base64EncodedString()` of the CBOR. One rule for both steps, so the app has one hash to get
    right.
  - **The header** `X-RYFT-App-Token` on every request to api and ingest, opaque to the app (at most 512 characters).
- **The token (the server's, opaque to the app):**
  - **Format:** `v1.<kid>.<body>.<mac>`. `kid` is 8 lower-case hex digits naming a ring key. `body` is base64url
    without padding of 48 bytes: the account id (16), the first 16 bytes of SHA-256 of the decoded key id, and the
    issue and expiry times (8 each, Unix seconds, big-endian). `mac` is HMAC-SHA256 under the ring key of
    `ryft-app-token/v1/` ‖ `kid` ‖ `.` ‖ `body`, in base64url (43 characters). About 120 characters in all.
  - **The check** (api and ingest, stdlib only, no database, no network): the version; a known `kid`; the MAC with
    `hmac.Equal`; not expired; issued at most 60 s in the future; the account id equals the bearer's `sub`. A
    deleted key's tokens run out within the hour: the price of no lookup.
  - **The ring:** the Secret Manager secret `app-attest-token-keys` in `ryftlab-prod`. The container is `infra/gcp`'s,
    the user's Terraform; the value is the operator's, never in git. It holds 1 to 3 lines `<kid>:<base64 of 32 random
    bytes>`. The first line signs (api); every line verifies (api and ingest). It is rendered as
    `APP_ATTEST_TOKEN_KEYS` into both services at a pinned version, as `posthog-project-key` is (D231).
  - **Rotation, planned:** three version pins in three PRs, so no token meets a service that cannot verify it:
    1. the new key as a second line (verify only);
    2. the new key first (api signs with it, ingest already verifies it);
    3. at least an hour after (2) is deployed, without the old key.
  - **Rotation in an emergency** (a leaked key): one version with a fresh key alone. Every token in use fails, and
    under `on` each install gets one `403 app_attest_required`, fetches a token and sends again: one challenge and
    one token per device. A leaked ring key alone opens nothing, since the bearer is still required: it is App
    Attest `off` for whoever also holds a session.
- **Modes and configuration** (required lines of `deploy/run/config.env`, D238's reason: the mode in force is the one
  in git):
  - `APP_ATTEST=off|warn|on`, api and ingest.
    - `off`: no check, the header is not read; the three routes serve once the ring is set.
    - `warn`: the token is checked and nothing is refused. The access line gets `app_attest` with the reason
      (`missing`, `invalid`, `expired`, `other_account`); a valid token adds nothing. The counter
      `ryft_app_attest_refusals_total{reason,mode,service}` counts it too.
    - `on`: `403 app_attest_required`, logged the same way.
  - `APP_ATTEST_EXEMPT_USERS`, api and ingest: comma-separated lower-case UUIDs, at most 5, may be empty. On GCP it
    holds the smoke user's id, so `deploy.yml`'s smoke and `make smoke-prod` pass under `on`. The id of a test
    account names nobody and is no secret.
  - `APP_ATTEST_APP_ID=M77SKHKG63.dev.timkrebs.ryft` and `APP_ATTEST_ENVIRONMENTS=production` (`production` or
    `production,development`), api.
  - The code's defaults (local compose): `off`, no exempt user, `production,development`. The routes answer `501`
    without a ring.
  - **No `warn` or `on` without the ring** (a requirement of the server PR). Without it every token would fail
    and the routes would answer `501`, so the app would send no header. Under `on` that refuses every app
    request, a lockout of everyone but the exempt routes and users. So:
    - api and ingest refuse to start when `APP_ATTEST` is not `off` and `APP_ATTEST_TOKEN_KEYS` is missing,
      empty or malformed (not 1 to 3 lines `<kid>:<32 bytes in base64>`, or a `kid` twice);
    - `scripts/check_cloudrun.py` refuses the same in CI: `APP_ATTEST` other than `off` while the rendered api or
      ingest has no `APP_ATTEST_TOKEN_KEYS` pinned to a version.
    - **What the app sees meanwhile:** nothing new. A revision that refuses to start never takes traffic; Cloud Run
      keeps serving the previous one, and `deploy.yml` goes red at the rollout. Under `off` without a ring, the
      routes answer `501` and the app sends no header, which `off` doesn't read.
  - **Order** `off` → `warn` → `on`. The rollback is the line back.
- **Exempt** (as written in `API.md`):
  - the health paths (`/health/live`, `/health/ready`, `/healthz`, `/readyz`) and `/metrics`: no bearer;
  - `POST /internal/tick`: Pub/Sub's push with its own token, the only push api and ingest take (D240);
  - **all** of `/v1/admin/*` with either bearer, preflights included: the site's `/admin` page calls it from a
    browser (`web/scripts/lib/csp.mjs`: `connect-src` is the Supabase auth path and `<api>/v1/admin/` only), which
    can never attest. The other pages' `connect-src` is `'none'`, so the site calls nothing else;
  - the three App Attest routes, which are how a token is had;
  - `DELETE /v1/me`, `POST /v1/me/apple-authorization` and `DELETE /v1/me/consent`, which covers the lead's
    "data-subject routes". Erasure, its Apple half (Apple requires the revocation at deletion, and the code
    expires in 5 minutes, which a failed attestation must not eat) and the withdrawal of consent (Art. 7(3)) may
    not depend on Apple's service, the device, or the server's token path. A bug in the token path under `on` must
    never trap someone who wants out. They only remove, and they still need a valid session. A stolen session can
    already change the account's email at Supabase, so the exemption adds little to it;
  - `DELETE /v1/devices/{id}/push` (the route in `cmd/api/main.go`; the lead's review): sign-out's
    unregistering only removes a push token. A device that has no token at sign-out would otherwise keep
    getting the account's pushes;
  - `POST /v1/feedback`: the report path has to work exactly when attestation fails. It is capped at 10 a day per
    account;
  - the accounts in `APP_ATTEST_EXEMPT_USERS`.
  - **Not exempt: the export.** The app has no export route; it builds the file from `GET /v1/me`, `/v1/days`,
    `/v1/workouts` and `/v1/sessions` (`DataExport.swift`), the reads App Attest is for. Portability from a device
    that cannot attest goes through support, as any request from outside the app does.
- **Changed from the draft:**
  1. `403`, not `401`, for `app_attest_required`. Today's builds refresh the session on a `401` and sign out on
     the second (`APIClient.swift`, API.md → Authentication). A `403` with a code they don't know reads to them as a
     built-in's `403`, never a sign-out. The same shape as `invite_required` and `mfa_required`.
  2. `app_attest_key_unknown` (`404`) is answered only on `POST /v1/app-attest/token`. Data routes check the
     token without a database read, so they cannot know it, and their own `404`s mean something else (a resource,
     an unknown route). The challenge and keys routes have no key to miss. The app branches on the code before its
     "404 = not live" rule.
  3. `422`, not `400`, for `app_attest_invalid`. API.md's `400` is a malformed request (a client bug), `422` a
     well-formed value that fails, as for the refused credentials of `POST /v1/me/apple-authorization` and
     `POST /v1/me/invite`. A malformed field stays `400` without a code.
  4. `challenge_expired` became `app_attest_challenge_invalid` (`422`). It follows the codes' feature prefix
     (`import_in_progress`, `import_not_enabled`), and one code covers unknown, used, expired and another
     account's, whose remedy is the same.
  5. The token answer gains `ttl_sec` (3600): the app counts the hour on its own clock, as with `GET /v1/config`'s
     `ttl_sec`, instead of comparing `expires_at` with a device clock that may be off.
  6. The exemptions above: all of `/v1/admin/*` and not only the key; the three data-subject routes;
     `DELETE /v1/devices/{id}/push`; `POST /v1/feedback`.
  7. The three routes are outside the beta gate. Under `BETA_GATE=on`, `POST /v1/me/invite` needs a token and a
     token needs the routes, so a gated route would be a deadlock. The `invite_required` row's route list gains
     them in the server PR.
  8. Refusing `off` → `on` is a new check, not "as D238 did". D238 states the order in the runbook and in
     `config.env`'s comment, and no check enforces it: `scripts/check_cloudrun.py` reads `BETA_GATE` only to render.
     The server PR adds a rule in `check_cloudrun.py` against the PR's base (`git show <base>:deploy/run/config.env`).
  9. `warn` logs a reason, not one code `app_attest`. The stop rule must tell "no header" (a simulator, an old
     build) from "a bad token" (a bug, or a forgery). The counter isn't read on Cloud Run (D236), so the access
     lines are the record.
  10. Keys are capped at 10 per account and deleted 90 days after their last use, not only at the account's
      deletion: data minimisation. The app's `app_attest_key_unknown` path covers it, and a TestFlight build expires
      in 90 days anyway.
  11. Development attestations are a config list, `APP_ATTEST_ENVIRONMENTS`, `production` on GCP. The app sets the
      entitlement to `production` in every build that talks to production, so a debug build from Xcode attests in
      production too *(search, the lead, 2026-11-19)*. TestFlight, App Store and Enterprise builds use production
      whatever the entitlement says.
  12. Until the privacy text names App Attest, the routes answer `501` (no ring). So nothing is stored before the
      text is in force, and the app, which calls the challenge route first, never attests at Apple before then.
- **Changed in the lead's review (2026-11-19):**
  - **Refused writes are kept.** `app_attest_required` never drops a queued write and never commits a HealthKit
    anchor: the app holds them as for a gate, renews once and sends again (`API.md` → Errors → App Attest, and the
    app's rules). Today's app drops a queued Train write on a `403` with a code it doesn't know
    (`../app/Ryft/Train/TrainSyncService.swift`, `isRetryable`). Under `on`, an old build loses its unsent
    `PUT /v1/sessions/{id}` and `POST /v1/sessions/{id}/complete`, so the stop rule for `on` counts `missing` lines
    from app builds (below).
  - **No `warn` or `on` without the ring:** a start refusal and a `check_cloudrun.py` rule (Modes above).
  - **One renewal per account and key at a time.** Requests refused meanwhile wait for it, so assertion counters
    don't collide and re-attestations don't use up `POST /v1/app-attest/keys`' 10 a day.
  - `DELETE /v1/devices/{id}/push` is exempt (above).
  - The signature check and the extension's structure are written out in `API.md` (the token and keys routes).
- **The checkers (this PR is docs only):**
  - `TestAPIDocExamples` (`backend/internal/model/apidoc_examples_test.go`) needs a `model` type for every fenced
    `json` block. Its mechanism for a documented type the code lacks (`docExampleAllowList` with `missingType`) is an
    edit of that Go test file. So the examples are fenced `http` exchanges, as in Admin routes, with their JSON
    bodies. The server PR adds the model types, turns them into annotated `json` blocks, and drops "not served yet".
  - `TestAPIDocErrorCodesMatchCode` pins Errors' `code` table and the mirror's `APIErrorCode` to the `model.Code*`
    constants, and the status table to the codes the services send. So the four codes are a paragraph in Errors, a
    table in App Attest and a comment after the enum, not rows or cases. The server PR adds them with the constants.
  - `scripts/decision_refs.sh` warns that no code mentions D245 until the server PR (a warning, exit 0).
- **Rejected:**
  - `401` (above).
  - A response header under `warn`, or `app_attest_required` in `X-RYFT-Gate`. The app renews by `ttl_sec`, so there
    is nothing for it to do; the app reads `X-RYFT-Gate`'s values as onboarding screens; and an additive header can
    come later.
  - A database read per request (a token table, or an assertion on every request): the brief wants none, and an HMAC
    costs microseconds.
  - A signed JWT (ES256): api would hold the private key and ingest the public one, which separates them a little
    better, at the cost of a JOSE library or hand-rolled JOSE. Both services are ours, and HMAC is the stdlib's.
  - Apple's receipt and fraud metric. At the beta's size there is nothing to act on, and it adds a call to Apple and
    stored data per device.
  - A purpose tag in the assertion's client data. The challenge is single use and per account, so a tag guards
    nothing, and one hashing rule for both steps is the fewer bug.
  - A token from `POST /v1/app-attest/keys`: one way to a token, so the counter's first step is always an assertion.
  - Exempting the export's reads (above).
- **Privacy, what the privacy text (C2) must say before the ring is set:**
  - The app uses Apple's App Attest to prove to RYFT's servers that a request comes from the genuine app on a genuine
    Apple device. The device talks to Apple for the attestation, under Apple's terms; RYFT's servers never contact
    Apple for it. C2 decides how to name Apple's role; there is no new processor on the server side.
  - RYFT stores, per account and app install: the key id (per device and install), the public key, a counter, the
    environment, and when the key was attested and last used. Challenges are kept 5 minutes. There is no receipt, no
    device model and no address; the app holds the token for an hour, and the server stores none.
  - Kept until the account is deleted, the key is replaced, or 90 days after the key's last use.
  - The purpose is security: refusing requests that do not come from the app (scripted access with a valid account,
    abuse).
  - **The account wipe:** `DELETE /v1/me` deletes the keys and the challenges; an account merge
    (`POST /v1/admin/users/{id}/merge-into/{to}`) deletes the merged account's keys. `delete_test.go`'s `owned` count
    covers both tables. The app's export doesn't include them (a device credential, like push tokens); an Art. 15
    request lists them.
  - The text and `PRIVACY_POLICY_VERSION` change in the same PR (`CLAUDE.md`), before `warn`.
- **Stop rules** (proposed; the server PR writes them into OPERATIONS → GCP):
  - `off` → `warn`: the text is in force, the ring is set, the attesting build is on TestFlight, and the operator's
    own device shows accepted tokens (its lines carry no `app_attest`).
  - `warn` → `on`:
    - **zero `missing` warn lines from app builds for 7 days in a row**. A request from an app build carries
      `X-RYFT-Device-ID`: every build sends it on every request (`APIClient.swift`), and scripts don't. So the warn
      line records whether that header was present, as a boolean, never its value (the server PR). A request without
      a token from an app build is a write that an old build would lose under `on`;
    - nothing else but known non-app clients (the simulator);
    - every tester on the attesting build (TestFlight's list);
    - `make smoke-prod` green.
- **Confirmed by search snippets (the lead, 2026-11-19, *(search)*: Apple's "Validating apps that connect to your
  server" and "Preparing to use the App Attest service", and reference implementations):**
  - the nonce = SHA-256(`authData` ‖ SHA-256(challenge)) in the OID `1.2.840.113635.100.8.2`;
  - counter 0 at attestation;
  - the AAGUIDs `appattestdevelop` and `appattest` + seven `0x00`;
  - an assertion's counter must exceed the stored one;
  - TestFlight, App Store and Enterprise builds always use production, whatever the entitlement says; the
    entitlement `production` makes a development build use production too;
  - development keys and receipts don't work in production, nor the reverse.
- **Unverified (Apple, as known; no page was read by the author):**
  - the rest of the attestation's seven steps (the chain, the key id against the certificate's key and the
    credential id, the RP ID hash), and the extension's structure `SEQUENCE { [1] { OCTET STRING } }`;
  - that the assertion's signature is ECDSA P-256 in DER over the message `nonce` with SHA-256, i.e.
    `ecdsa.VerifyASN1(pub, sha256(nonce), sig)` (the server PR pins it with a real assertion);
  - that "SHA-256 of the public key" means the 65-byte uncompressed point;
  - that `generateKey`'s id is standard base64 with padding;
  - `DCError.invalidKey` after a reinstall or a restore onto another device; `serverUnavailable` → the same key
    later; any other error → a new key; whether an attested key can be attested again;
  - that `generateAssertion` needs no network, and works in the background (HealthKit's background delivery);
  - Apple's advice of one key per user per device;
  - the receipt and its risk metric;
  - an attestation's size (a few KiB).
- **Consequences:**
  - This PR: `API.md` (Screens, Conventions → App token, Errors → App Attest, Conventions → App Attest, Endpoints,
    the Swift mirror, the changelog of 2026-11-19).
  - **The server PR:**
    - a pure `internal/appattest` (the checks, Apple's root pinned, tests from a real device's attestation and
      assertion) and the token functions with a calibration test of the format;
    - a migration of `app_attest_keys` and `app_attest_challenges` (only the challenge's SHA-256 stored), grants, RLS,
      the deletion and the merge;
    - the middleware in api and ingest, with tests for each exempt route and for the order (`401` before `403`).
      `POST /v1/train/import` sits outside the `/v1/` chain (`importRoute`, `cmd/api/main.go`), as `DELETE /v1/me`
      does, so the server PR wires the check into it itself, with a test that it answers `app_attest_required`;
    - the start refusal without a ring and its `check_cloudrun.py` rule;
    - the `model.Code*` constants, Errors' rows, the mirror's cases and the model types;
    - `deploy/run/config.env`, `scripts/cloudrun_render.py` and `scripts/check_cloudrun.py` (the keys, the pin, the
      order rule), and the secret's container in `infra/gcp` (the user's Terraform);
    - `OBSERVABILITY.md`, `OPERATIONS.md` and `STATUS.md`.
  - **D241's** "access on the server is to come with App Attest, which is still to be decided" is decided here.
    Until `on`, D241's risk stands.

## D246 — The AWS rest retired by hand; D3 removes the EKS era's code (**the user's retirement**, 2026-11-19; amends D227, closes the design's D2 as obsolete)

- **Context:** D227's order ended with Terraform: step 12 (E) destroys the Route 53 zone, step 13 (D1, D2) the
  Vault keys, the snapshot bucket and the budget, and step 14 the four old workspaces in `tim-krebs-org`. On
  2026-11-19 the user deleted that org, and every old state with it, so none of those plans can run. The user then
  deleted RYFT's AWS rest by hand, by ID, after a read-only inventory of account `173003892479` (eu-central-1 and
  the global services).
- **Decision (the retirement, done):**
  - deleted: the Route 53 zone `ryftlab.de` (`Z0847310CSDZ20OKMOUQ`, 12 record sets); the bucket
    `ryft-prod-euc1-vault-snapshots-173003892479` (it was empty); the budget `ryft-prod-euc1-monthly`; the aliases of
    the two Vault keys;
  - the KMS keys `2960364e…` (vault-unseal) and `90b5cce6…` (vault-snapshots): `NoDeletionOrDisable` removed from
    their policies, PendingDeletion until 2026-11-26; the EKS key `fb345db3…` was already PendingDeletion, until
    2026-12-14;
  - the user's re-check found no RYFT resource left: no EKS, VPC, NAT, EIP, instance, log group, IAM role or policy,
    OIDC provider, SES or ECR. The tag index still lists two pod-identity associations whose clusters don't exist;
  - the data key: its old-state copy went with the org. Secret Manager's pinned `data-key` version and the user's
    1Password item from step 0 remain; step 5 compared the two. Step 14.1's comparison with the state can't run
    any more, and nothing replaces it;
  - D2 (#223, `infra/aws: empty the root`) is obsolete and closed: there is no state left to empty.
  - OPERATIONS → GCP 12–14 is a done-note with these IDs. 14.3, the GitHub secrets and variables no workflow reads,
    is the one step left.
- **Decision (D3, this PR):** the code and manifests of the decisions D227 supersedes are deleted: `infra/aws` (with
  `dns`, `kubernetes`, the modules, the admission charts, `admission-e2e`, `argocd-luatest`), `infra/vault`,
  `deploy/k8s`, `deploy/argocd`, `deploy/rabbitmq`, `deploy/monitoring`, `deploy/grafana`, the kubectl, EKS, Vault,
  admission, chart, registry, promote and hold scripts with their tests (`trace.sh` too: it read only a cluster's pod
  logs; OPERATIONS has its `gcloud logging read` query), `recover_data_key.sh`, `dns_compare.sh`, CI's `monitoring`
  and `argocd-luatest` jobs and the four EKS-era terraform roots, `make k8s-*`, `tf-migrate-hcp`,
  `monitoring-apply`, `alerts-*`, `images`/`push` (GHCR), `web-image`/`web-serve`, the nginx web image (web D25),
  `docs/REBUILD.md`, the EKS-era runbooks and the EKS halves of ARCHITECTURE and OBSERVABILITY. Kept: `infra/gcp`,
  `deploy/run`, `deploy/pubsub-emulator`, `web/` (Firebase Hosting), `backend/`, compose (Postgres and the Pub/Sub
  emulator; it used no RabbitMQ since A1).
- **Kept on purpose, with their reason:**
  - `.gitleaks.toml`'s allowlists for removed paths: the `secrets` job scans the whole history (`--log-opts=HEAD`)
    with main's config, and old commits still hold those files;
  - generic `.gitignore` rules (`secrets.yaml`, `secrets/`, `terraform.tfvars`, `*.tfstate*`, `.terraform/`): a clone
    keeps its git-ignored files in the removed folders, and with their own `.gitignore` gone they must stay out of
    `git add -A`;
  - `scripts/rescore_all.sh` and `scripts/lib/kube.sh`: the compose mode (`RESCORE_LOCAL=1`) serves local work; its
    cluster mode has no cluster;
  - `infra/gcp/outputs.tf`'s `godaddy_instructions` still names `scripts/dns_compare.sh`: a new text shows as a change
    to outputs in the next plan, and the runbook's checks after each apply expect "No changes". It moves with the
    next `infra/gcp` change that is applied anyway;
  - the DECISIONS entries before this one and `docs/work/**`: history, as written.
- **Open (removed without a GCP successor):** a bulk rescore on Cloud Run (`scoring rescore`; until then
  `POST /v1/recompute` per account, OPERATIONS → Rescoring), `scoring learn-baselines` for everyone and
  `ingest fold-workouts` as Cloud Run jobs, an alert on a service that exits or panics, runbooks for Cloud Run scaling
  and for adding a service. `seed_demo.sh` takes the App Review account's password from `DEMO_PASSWORD` (it was in
  Vault).
- **Why:** nothing serves from the removed code, and no state is left that its Terraform could plan against. A
  repository that still holds the EKS rules invites an agent or a person to follow them.
- **Consequences:** D227's last step is the user's deletion of `tim-krebs-org`. `CLAUDE.md` loses the EKS, Argo CD
  and Vault rules. Nothing in AWS is RYFT's; the three keys finish their waiting periods by themselves.

## D247 — App Attest, the server: shipped in `off`, `501` until the ring is pinned, the challenges in Postgres, no new module (2026-11-20; amends D245; the user's AA1–AA4 decisions)

- **Context:** D245 is the contract; the head architect's brief of 2026-11-19 asked for the server in one PR, in mode
  `off`, with the app's four requests decided (AA1 yes, AA2 only if cheap, AA3 yes, AA4 yes). The app client is built
  (app repo `feat/app-attest`, ADR 0023): `clientDataHash` = SHA-256 of the challenge's UTF-8 bytes, production
  attestations in every build, one key per account and install, the token renewed with under `min(300, ttl_sec / 2)`
  s left, a probe at most every 6 h after a `404` without a code or a `501`. The plan, the interfaces and the reviews
  are in `docs/work/2026-11-20-app-attest-server/` (`plan.md`, `edge.md`).
- **Decision:**
  1. **`off`'s routes:** served when the token ring is configured, `501` without it. The `off` deploy pins no secret
     version, so production answers `501` and the app waits (D245's "nothing stored before the privacy text"). The
     `warn` PR pins the ring in api and ingest, so the routes start serving and tokens flow in the same deploy;
     `warn` refuses nothing, so the ramp costs nothing. An operator may pin the ring under `off` first (both
     services, one version) to see tokens before `warn`.
  2. **The ring** is the secret **`app-attest-token-key`** (the brief's name; D245 wrote `app-attest-token-keys`), read
     as `APP_ATTEST_TOKEN_KEYS`, D245's value format (1–3 lines `<kid>:<base64 of 32 bytes>`, the first signs, all
     verify) and rotation. Accessors api and ingest (`infra/gcp/secrets.tf`); no value in Terraform.
     `check_cloudrun.py` refuses `warn`/`on` without the pin in both, a pin in one service only, and two versions.
  3. **Production attestations only.** The AAGUID must be `appattest` + seven `0x00`; `APP_ATTEST_ENVIRONMENTS` is
     dropped from D245 (every build's entitlement is `production`). Development attestations are
     `422 app_attest_invalid`.
  4. **The App ID** is `APPLE_TEAM_ID` + `.` + `APPLE_CLIENT_ID`, the values Sign in with Apple already has on api
     (`M77SKHKG63.dev.timkrebs.ryft`); no `APP_ATTEST_APP_ID` key. api refuses to start with a ring and either empty.
  5. **The challenge store** is Postgres: `app_attest_challenges` keeps only SHA-256 of the challenge, single use by
     `DELETE … RETURNING`, 5 minutes, at most 5 open per account. Cloud Run runs up to three api instances, so memory
     was no option. A call gets past the `429` and the JSON decoding before it uses a challenge up (API.md says so).
  6. **The keys** are `app_attest_keys` (migration 0037; `ryft_api` only, RLS as 0033): key id, public key, counter,
     environment, attested and last used. The caps (5 challenges, 10 keys) hold across instances under an advisory
     lock (class 7419007); the counter is a compare-and-set; the api tick purges expired challenges and keys unused for
     90 days. **Deletion:** `DELETE /v1/me` deletes both tables in its transaction, and their foreign keys cascade from
     `users` as well; the merge deletes the merged account's rows (device credentials of the old account, not moved).
  7. **The token** is D245's `v1.<kid>.<body>.<mac>` HMAC-SHA256, checked in api and ingest without a database read.
     `Check` verifies the version, kid, MAC (`hmac.Equal`), expiry, issue time ≤ 60 s ahead and the account; the key
     hash in the body is carried, not checked (API.md says so). **`ttl_sec` 3600, pinned ≥ 600 by a test (AA3).**
  8. **Modes:** `APP_ATTEST=off|warn|on` and `APP_ATTEST_EXEMPT_USERS` are required keys of `deploy/run/config.env`
     (`off`, empty). api and ingest refuse to start in `warn`/`on` without a valid ring; `check_cloudrun.py` refuses
     `off` → `on` against the PR's base (CI passes the base's `config.env` on pull requests, `make cloudrun-check
     CLOUDRUN_BASE=…`), the rule D245's item 8 asked for. Order in the chain: bearer → per-user limit → user → App
     Attest → beta gate → routes.
  9. **The `warn` line** (under `warn` and `on`, one per request without a valid token): `message` `app attest`,
     `code`, `reason` (`missing|invalid|expired|other_account`), `mode`, `service`, `route_group` (7 fixed values),
     `method`, `app_build`, `app_device` (a bool) and `request_id`. It is written without the request's log fields, so
     it carries **no `user_id`**, email, address, key id, token or device id (a test). The `request_id` joins it to the
     request's access line, which carries `user_id` as every access line does, so C2 must not call these lines
     anonymous. Counter `ryft_app_attest_refusals_total{reason,service}` (the brief's labels; D245 had `mode` too).
  10. **AA1:** `X-RYFT-App-Build`, optional, `^[0-9]+(\.[0-9]+){0,3}$`, at most 24 characters, otherwise ignored, never
      refused; a field of the warn line, never a label. The stop rule's query is OPERATIONS → GCP → 17.4.
  11. **AA2:** `GET /v1/config` gains `app_attest` (`off|warn|on`). It is cheap: the handler has the mode. No new
      route. The mirror's field is optional, so a config from a server before D247 (a rollback) still decodes.
  12. **AA4:** every refusal of the three routes has a fixed `error` text; neither the answers nor the logs carry the
      challenge, key id, attestation, assertion or token (tests in `internal/appattest` and `cmd/api`).
  13. **No new Go module.** A strict minimal CBOR decoder (definite lengths, depth 8, 32 KiB, no tags or floats,
      preallocation capped at 16, fuzzed) is about 200 lines; `fxamacker/cbor` would be the obvious module and was not
      worth a dependency for two fixed shapes. X.509, ASN.1, ECDSA and HMAC are the stdlib's. `internal/config`
      imports `internal/appattest` (to parse the ring at start), an exception to its leaf rule in `arch_test.go`:
      `appattest` is pure and imports nothing of ours.
  14. **Apple's root** (`backend/internal/appattest/apple_root.pem`) was written from the lead's memory: WebFetch and
      `curl` were refused in the run. Its self-signature, subject and validity verify, so no byte is wrong, but a
      self-signed look-alike would pass the same test. The SHA-256 `1cb9823b…c932` is pinned; the user compares it
      with Apple's download before `warn` (OPERATIONS → GCP → 17.3, precondition 4).
- **The edge** (`edge.md`): of the six preview sets, `sqli` (942100, libinjection: base64's `+`, `/`, `=` and a
  base64url challenge's `--`) can match the two body routes, certainly for a challenge that starts with digits then
  `--`; `xss` (941100) plausibly, rarely; `lfi`, `rce`, `scannerdetection` and `protocolattack` no. Exclusion needed:
  yes, for `sqli` and `xss` on `^/v1/app-attest/(keys|token)$`, by scoping those rules' expressions, a prepared
  0/1/0 change applied before the `sqli` enforcement PR (OPERATIONS → GCP → 17.6). Not in this PR. The preview logs
  could not be read (the command needed approval). An attestation passes the API's 64 KiB and the edge (no body
  limit; Cloud Armor inspects the first 8 KB, *unverified*).
- **Rejected:** a challenge in memory (three instances); development attestations behind a key (no build needs them);
  a token from `POST /v1/app-attest/keys` (D245); `mode` as a metric label (the brief's bounded pair); a new route for
  AA2; a hex challenge to dodge libinjection (the exclusion covers the device's blobs too, which a server choice can't).
- **Unverified:** a real device's attestation and assertion (the tests use generated vectors from a test CA with real
  P-256 signatures); the root against Apple's file; Cloud Armor's behaviour on base64 JSON values.
- **Privacy (for C2):** per account and app install: the key id, the public key, a counter, the environment
  (`production`), when the key was attested and last used; open challenges as SHA-256 for 5 minutes; no receipt,
  device model, address or token. The purpose: refusing requests that don't come from the genuine app on a genuine
  Apple device. Apple's role: the device talks to Apple for the attestation under Apple's terms; RYFT's servers never
  call Apple, so no new processor on the server side. Deleted with the account (`DELETE /v1/me`), when the key is
  replaced or evicted (10 per account), or 90 days after its last use. The warn lines (above) are logs under the
  existing retention. The text and `PRIVACY_POLICY_VERSION` change together, before the ring's first version.
- **Consequences:** `internal/appattest` (+ `appattesttest`), migration 0037, `internal/store/appattest.go`,
  `internal/config/appattest.go`, `internal/gate/appattest.go`, `cmd/api/appattest.go`, the wiring in api and ingest,
  `deploy/run` (two keys, `off`), the scripts' rules, `infra/gcp/secrets.tf`, API.md (changelog 2026-11-20),
  OBSERVABILITY, OPERATIONS → GCP → 17, STATUS. The user's steps: 17.1 (apply 2/0/0) → C2 → 17.2 → 17.3 (`warn`) →
  17.4 (7 days) → 17.6 (the edge, before `sqli` is enforced) → 17.5 (`on`).

## D249 — Account deletion clears the flags' allow-lists; an unbound invite note expires 30 days after its code (2026-11-20; amends D69, D161)

_Numbered after D248, which PR #228 (C2, draft) holds._

- **Context:** the C2 draft (D248) found two gaps: `DeleteUser` left the account id in `feature_flags.allow_user_ids`,
  and the note of an invite code without an email was never deleted (D161 left it to the operator).
- **Decision 1, allow-lists:** `DeleteUser` removes the id from every flag's `allow_user_ids` in its transaction
  (`array_remove`, only on lists that hold it, so a repeated deletion updates nothing). Migration 0038 removes from
  every list the ids that have a tombstone in `deleted_users`, keeping the order of the rest; a second run updates no
  row. **Not** "every id without a `users` row": an operator may allow-list a tester's Supabase id before that user's
  first API call creates the row, and that entry must stay. An id that is in neither table is left alone.
- **Decision 2, invite notes:** the purge (`PurgeInviteEmails`, D161, a step of the api's tick) also sets `note = ''` on an unbound code
  that has not been redeemable for **30 days** (revoked, expired or used up that long ago; a used-up code whose
  accounts are gone uses its creation time): the same period and the same clock as a bound code. For an unbound code
  it leaves `revoked_at` alone, so an expired code still reads `expired`. An open unbound code keeps its note: the
  note lives as long as the code can be used, then 30 days. Same job, same metric
  (`ryft_invite_email_purge_total`), same alert.
- **Rejected:** a separate job or period for unbound notes (one rule is easier to state in the policy); a hard delete
  of dead codes (the admin list and the audit name them); removing ids without a `users` row (above).
- **Left open:** `PUT /v1/admin/flags/{key}` still accepts a deleted account's id (an operator pasting an old list
  puts it back, and a PUT racing a deletion can too), and nothing removes it again. An account merge moves beta
  access to the target but not the source's allow-list entries, so deleting the source drops them (as before this
  PR; the operator adds the target's id). Both small (testers, the operator's hand), not fixed here.
- **Order:** the allow-list update runs last but one in `DeleteUser` (before `DELETE FROM users`), so the shared flag
  rows are locked only briefly, not behind the large deletes, and 0038's 5 s `lock_timeout` doesn't meet a long
  deletion.
- **Privacy (for C2):** the two sentences the policy can say are in this PR's description; the C2 work folder is
  not touched here.
- **Consequences:** `internal/store/store.go` (`DeleteUser`), `internal/store/beta.go` (`PurgeInviteEmails`),
  migration 0038, tests in `internal/store` (`delete_test.go`, `invites_test.go`), `internal/db`
  (`migrate_flags_test.go`) and `cmd/api` (`invites_test.go`); API.md (changelog 2026-11-20, admin only),
  ARCHITECTURE, OBSERVABILITY, OPERATIONS → Beta, STATUS.

## D250 — The training import is on for everyone (**the user's decision**, 2026-11-22; ends the dark rollout of D133)

- **Context:** the flag `train.import` shipped dark with migration 0028 (D133: enabled, 0 %), testers by the
  allow-list, from 2026-10-26.
- **Decision:** every account can import: `{"enabled": true, "rollout_pct": 100}`, set by the user with
  `PUT /v1/admin/flags/train.import`. No code, migration or deploy; the flag stays as the kill switch
  (`{"enabled": false, "rollout_pct": 100}`), and the endpoint keeps checking it (D141).
- **What still applies to an ordinary account:** consent (`403 consent_required`, `warn` acts as `on`, D129/D141),
  the import's rate class and the per-account lease (D129, D132), the per-IP limit (D240), the invite gate and
  App Attest as on every route (both `off` today).
- **Consequences:** STATUS, API.md (the flag's paragraph), OPERATIONS (the import's table, `import_not_enabled`).

## D257 — Direct connections: OAuth in api, a push inbox in ingest, no token on the processing path, and a connection's data goes with it (2026-11-23; supersedes ARCHITECTURE "Why HealthKit and not the Garmin API" and "What to build next" item 6; amends D48, D69, D101, D218, D240, D242, D244)

- **Context:**
  - A Garmin reaches RYFT only through Apple Health, and that path carries no HRV, respiration or SpO₂. HRV is 45 %
    of Recovery.
  - Suunto writes no sleep, HRV or resting HR to Apple Health at all.
  - The head architect's brief of 2026-11-23 (the root plan §3–§4) asks for a provider-agnostic foundation, built and
    shipped dark against a fake provider, with Garmin's adapter in a phase 2 that waits for the programme's approval
    and documentation.
  - The starter tier is push only, has no history, and caps the users.
  - The design, the tables, the flows and the file split are `docs/work/2026-11-23-connections/design.md`.
- **Superseded:**
  - ARCHITECTURE's "Why HealthKit and not the Garmin API" said the programme was closed and suggested an unofficial
    Connect client for Garmin-only metrics. HealthKit stays the default source and the only one with history.
  - A direct connection through the official programme is now the way to a vendor's data that Apple Health does not
    carry.
  - **An unofficial client is ruled out:** it holds the user's password, breaks without notice, and no agreement
    covers it.
  - "What to build next" item 6 is removed.
- **Decision:**
  1. **Roles and the sealing invariant.**
     - api owns connections and tokens: start, callback, confirm, exchange, refresh, deregistration.
     - ingest owns the provider inbox and processes pushes.
     - scoring gets no new grant.
     - Tokens and PKCE verifiers are sealed with `internal/sealed`; only api holds `DATA_ENCRYPTION_KEY` (D48's
       invariant, unchanged).
     - **Processing a push needs no token.** A provider that ever needs one to deliver data (a pull callback) is a new
       architecture decision, not an adapter detail.
  2. **Tables** (migration 0042, additive):
     - `connections`: metadata. ingest may read the provider-user lookup and write only status and `last_data_at`.
     - `connection_tokens`, `connection_pending` (a grant waiting for its confirm, kept apart from the live
       connection), `connection_states` and `connection_deregistrations`: api only, like `apple_tokens` (D48).
     - One live link per provider account: the unique index on `connections` covers only `connected` and
       `needs_reauth`. A `revoked` row keeps no provider user id and no permissions.
     - `provider_inbox`: unique on (provider, kind, record id), ingest's.
     - On existing tables:
       - `origin` and `vendor` on `samples` and `sleep_segments`, plus `record_id`, and `record_state` on the sleep;
       - `origin` on `user_sources`;
       - `hrv_metric` on `daily_scores`, plus the data-quality design's never-built coverage columns (`coverage`,
         `score_status`, `final_at`, `first_recovery_at`), so PR 3 needs no migration.
     - Every new CHECK on an existing table is `NOT VALID`, and no index is built on `samples` or `sleep_segments`.
     - Direct rows use the reserved source `ryft-direct-<provider>`. The sync drops records with that prefix.
  3. **The contract:**
     - `GET /v1/me/connections`, with each connection's `provider_user_id` and `permissions` (Art. 15);
     - `POST /v1/me/connections/{provider}/start`: `409 connection_limit`, and `403 consent_required` with `warn`
       acting as `on` (D141);
     - `GET /v1/connect/{provider}/callback`: no bearer, no App Attest, no invite gate. It answers `302
       ryft://connect/{provider}?status=ok|denied|expired|error`;
     - `DELETE /v1/me/connections/{provider}`;
     - `connections_deregistered` on `DELETE /v1/me` and `deregistered` on a disconnect, over every grant ended,
       unconfirmed pending ones included: `null` none, `true` each deregistered or skipped as live elsewhere, `false`
       retried in the background;
     - `origin` on `User.sources[]` and `coverage.sleep_origin`;
     - `coverage.hrv_metric`;
     - the sample type `hrv_rmssd` (ms).
     - Statuses `connected`, `needs_reauth` and `revoked` are a closed set.
  4. **A confirm step (a deviation from the brief):**
     - `status=ok` carries a one-time `ticket`;
     - the link becomes `connected` only when the app sends `POST /v1/me/connections/{provider}/confirm` with the
       ticket and the bearer of the account that started it, within 10 minutes.
     - Without it, a bearer-less callback lets anyone send their own `authorize_url` to someone else and receive that
       person's health data.
     - The ticket is a binding nonce, worthless without that bearer. It is not a token and not health data, so "nothing
       sensitive in the URL" holds.
     - A repeat confirm with the same ticket answers 200 until 10 minutes after the callback.
     - **Until the confirm, the live connection and its tokens are untouched.** The swap happens in one transaction
       at confirm: the same provider account refreshes the live row; a different provider account disconnects the old
       connection first (its data deleted as on any disconnect); a provider account linked to another RYFT account
       moves (that link ends as `revoked` / `relinked`, its data deleted, its tokens deleted with no deregistration
       call, because that call would end the new grant too).
     - **No deregistration ever ends a live grant.** Before every call to the provider, for every reason (an expired
       or replaced pending grant, the cap, a missing permission, a disconnect, a deleted account), api checks whether
       any account holds that provider account as `connected` or `needs_reauth`. If one does, it deletes the tokens
       and calls nothing. Otherwise an attacker's own authorize URL, completed by a connected victim and left to
       expire, would end the victim's connection and, by the rule below, delete the victim's data. Pinned by
       `TestDeregisterSkipsALiveGrant`.
  5. **OAuth:**
     - state: 32 random bytes as hex. Only its SHA-256 is stored. Single use, 10 minutes, bound to the account, at
       most 3 open per account and provider;
     - PKCE S256;
     - redirect URI `CONNECT_CALLBACK_BASE` + `/v1/connect/<provider>/callback`;
     - no state, code or ticket in any log line (a test).
  6. **The user cap** is config, `CONNECT_<PROVIDER>_USER_CAP` (a required key of `config.env`, `0` for Garmin
     until phase 2).
     - It counts the provider's pending, connected and needs-reauth links plus the accounts holding an open state.
       Start reserves a slot.
     - It is checked at start, callback and confirm under the advisory lock 7419009 (7419008 is open PR
       `push/activity-scored`'s).
  7. **The hook:**
     - `POST /connect/{provider}/push` on ingest, outside `/v1/`;
     - order: served provider → per-IP class `hook` → the body bounded by the provider (at most 4 MiB) → the provider's
       own verification over the raw body → split into items → the users resolved through `connections`;
     - one transaction: an inbox row and its outbox event per new or changed item. The conflict update is guarded by
       `user_id`, so a record-id collision never writes one account's data into another's row (counted, logged as an
       error);
     - at most 500 `pending` inbox rows per account; items beyond are not stored;
     - flush, then 200;
     - nothing is processed inline. A repeat is the same row: an identical body is a no-op, a changed one (version not
       lower) goes back to pending with `revision`+1.
     - Items for nobody, for a pending link, or for an account without consent to the policy in force are not
       stored, and still answered 200.
  8. **The event** `inbox.received`:
     - topic `ryft-inbox-received`, unordered, published by ingest;
     - consumed by ingest at `/push/inbox.received`, a third consumer with `ryft-dlq-ingest` and `dlq-ingest-hold`
       (amends D218's two consumers);
     - its body holds ids only.
     - The consumer:
       - checks consent again, mode-independent, and checks the connection;
       - parses with the adapter's pure `ParseRecord`;
       - stores through `store.ApplyDirect`: the apply lock, the record's earlier rows replaced, the upserts, the
         queue, `ingested` (reason `connect`) and the inbox row marked processed, in one transaction.
     - Idempotent, with a test (D100).
  9. **The inbox's life:**
     - `pending` → `processed` or `dropped` (payload deleted at once, the row kept 30 days for dedupe);
     - or → `failed` (parse error, 20 attempts, or 7 days pending), kept 7 days, then deleted by ingest's tick
       (`ryft_connect_inbox_purged_total`).
     - Pending rows older than an hour are published again.
  10. **The hook's traffic class:**
      - in process (D240): class `hook`, 50/s, bursts of 200, apart from `ip`;
      - at the edge (D242): Cloud Armor rule 1900, a throttle on `ingest.` + `/connect/` at 6,000 per 60 s per
        address, ahead of the ban at 2000;
      - prepared in Terraform, applied by the user;
      - the six WAF rules are scoped away from the callback and `/connect/` in the same change, so no preview match
        logs the callback's URL with its `state` and `code`;
      - a third log exclusion, `connect-callback` (`logging.tf`), unconditional (not tied to the edge's phase),
        drops every load balancer and Cloud Run request-log entry whose URL contains `/v1/connect/`. The api's own access line, which has no query, still records it.
  11. **Flag** `connect.garmin`: shipped dark (`enabled`, 0 %, allow-list), listed in `GET /v1/config`. It gates
      `available`, start and confirm: a confirm while it is off answers 404, and the pending grant is handled like an
      expired one (deregistered unless a live connection elsewhere holds it). It never gates a disconnect, which also
      skips App Attest and the invite gate.
      - The cap never counts the caller's own connection, open states or pending grant.
      - `CONNECT_PROVIDERS` (in git, api and ingest equal) is the per-deploy switch, empty in phase 1.
      - The fake provider exists only under `CONNECT_FAKE=on`, which config refuses on Cloud Run.
  12. **Alerts within the cap of six (D244):**
      - inbox age and poison rows come from policies 5 and 4 through the topology;
      - the hook's outcomes are the log-based counter `ryft_connect_pushes`;
      - `ryft_notices` gains `connect capacity` (80 % of the cap), `connect no data` (a connected account without data
        for 36 h), `connect inbox failed` and `connect deregistration stuck`, each written at most once a day;
      - policy 6 is renamed "Notices: feedback, admin access, connections".
      - No seventh policy.
  13. **Scoring (PR 3):**
      - two HRV metrics, never mixed: a baseline per metric, the night's metric for Recovery, a device change
        calibrating as `short_history` from the new metric's own nights;
      - one night one record: a direct source beats Apple Health for the same vendor, and today's most-asleep rule
        decides across vendors;
      - the provider's "light" is `core`;
      - a re-sent night replaces the earlier one, and `night_complete` follows its validation state;
      - the model version moves once, together with the coverage work PR 3 builds.
- **What happens to stored data when a connection ends:** **RYFT deletes everything it received through that
  connection, and rescores the days it touched.**
  - **When:** the user disconnects in RYFT, the user removes RYFT at the provider, the provider account is relinked
    to another RYFT account, or the RYFT account is deleted.
  - **Deleted:**
    - the direct sleep and HRV rows;
    - the inbox rows;
    - the direct `user_sources` entry;
    - the tokens, which go to a deregistration queue first, retried by api's tick for 30 days, then given up and
      counted.
  - **Rescored:** the touched days, so no stored score or baseline keeps a value from that source.
  - **Kept:**
    - the same vendor's data that arrived through Apple Health (HealthKit data, under the Health permission and the
      account, not this connection);
    - every other source's data;
    - a `revoked` row (provider, status and times; no token, provider user id or permissions) for 90 days, so the
      app can say "removed at the provider";
    - Supabase's backups until they expire. The restore runbook deletes direct rows without a live connection.
  - **Why:**
    - the root plan's data card promises "disconnect deletes";
    - users read "disconnect" as stop and remove;
    - minimisation leaves no purpose for an ended source's raw records;
    - keeping the scores would keep the provider's HRV in `hrv_ms`.
  - **To be confirmed in phase 2 against Garmin's API agreement:** whether deletion on deregistration is required and
    within what time, and whether derived scores count as Garmin data. A lesser requirement leaves this rule as it
    is; a stricter one extends it.
  - `needs_reauth` and a withdrawn consent end nothing. Pushes are dropped while consent is not to the policy in
    force, and stored data stays readable as today (SCORING → Consent).
- **Rejected:**
  - **Hook and processing in api.** api would become a raw-data writer, and the tokens would sit on the data path.
  - **Processing in ingest's tick.** Up to 15 minutes late, a home-made retry, no backlog signal.
  - **One table for connections and tokens with column grants.** D48 chose an own table for the same reason.
  - **An index on `record_id`.** It is a scan of `samples` under the migration's locks; the existing indexes with
    time bounds suffice.
  - **An ordered topic.** A poison row would stall a user's later records; the apply lock already serialises.
  - **Keeping data on disconnect, or asking the user.** Covered above.
  - **A new `calibrating_reason` for a metric change.** A closed enum; `short_history` is true.
  - **A seventh alert policy.**
  - **The unofficial Connect client.** Covered above.
- **Phase 2 precondition:** a cryptographic signature over the push body, or an equivalent the programme documents.
  Without one, a forged deregistration notice would delete an account's data. If the programme offers only an
  unsigned push, a secret in the URL or an address list, that is a new decision before Garmin ships.
- **Unverified / phase 2, from the programme docs:**
  - Garmin's endpoints, scopes and token lifetimes;
  - its push verification, and whether ingest then needs a secret;
  - its record ids, versions and validation states;
  - its deregistration and permission notices, and its retry policy for a push answered 5xx;
  - whether it publishes source ranges;
  - its brand rules;
  - the cap's number;
  - the bundle id `com.garmin.connect.mobile` → `garmin` mapping (from our own API.md example; check it against
    `user_sources`).
- **Privacy (for C2, before the first real connection):**
  - **The new flow:** RYFT receives the user's sleep and HRV from the provider at the user's request (the role of
    Garmin to be confirmed in phase 2).
  - **Kept:**
    - the provider's user id, the granted permissions, the connection times;
    - the tokens, encrypted, api only;
    - each record in the inbox until processed (a failed one 7 days), its digest 30 days;
    - the records as health data.
  - **Deleted:** as above. The deregistration retry runs 30 days. No address is stored.
  - The text and `PRIVACY_POLICY_VERSION` change together.
- **Consequences:**
  - migration 0042;
  - `internal/connect` (+ `fake`);
  - `internal/store/{connections,inbox,direct}.go`;
  - api's routes and four tick steps, ingest's hook, consumer and tick step;
  - the topology (+ outputs);
  - `internal/app`'s `hook` class;
  - `internal/config/connect.go`;
  - `deploy/run` (`CONNECT_PROVIDERS`, `CONNECT_GARMIN_USER_CAP`, `CONNECT_CALLBACK_BASE`) and `check_cloudrun.py`;
  - compose's fake;
  - `infra/gcp` (`edge.tf` rule 1900 and the WAF scope exclusion, `logging.tf` `connect-callback`, `secrets.tf`
    `connect-garmin-client-secret`, monitoring, policy 6);
  - the smoke;
  - API.md (changelog 2026-11-23), ARCHITECTURE, SUPABASE, OBSERVABILITY, OPERATIONS, SCORING (PR 3), STATUS.
  - **The user's steps:** the Terraform apply (rule 1900, the WAF scope, the log exclusion, the secret container,
    monitoring); in phase 2 the secret
    value, the cap, the privacy text, then the allow-list.

## D258 — Direct connections get their own dashboard, and the hook's counter is by provider, kind and outcome (2026-11-23; amends D236, D244, D257)

- **Context:** D257 §12 keeps the connections inside the cap of six policies. Its tiles on the overview would move
  the overview's layout, which the edge tests pin, and the feature ships dark. The brief asks for pushes counted by
  provider, kind and outcome; the design's `connect push` line had no kind.
- **Decision:**
  - A dashboard of its own, "RYFT · Connections" (`infra/gcp/monitoring.tf`): hook requests by provider and
    outcome, the inbox's oldest unacked event, the dead letters held, and the hook's log lines. No new policy.
  - The `connect push` line carries `kind`: the push's record kind when its items share one, `mixed` when they
    differ, `none` when the request is refused before parsing. `ryft_connect_pushes` extracts it as a label. The
    kinds are the adapter's closed set, so the label's cardinality stays small.
- **Rejected:** tiles on the overview (the edge tests and the overview's purpose: the live system, not a dark
  feature); a label per item outcome (the per-item counts stay on the line and in the local Prometheus counter).

## D259 — Direct connections: pushes follow a consent cutoff, a revocation at the provider deletes, the notices stay in policy 6 (**the user's decisions**, 2026-11-23; answers D257 design §17 Q1–Q3; amends D78 for the hook only)

- **Context:** a provider keeps no history, so a push dropped is lost for good. D257 dropped every push of an
  account whose consent is to an older policy version than the one in force, which would cost every such account
  its nights after each policy change until the user opens the app again (the C2 text is the next one). The
  security review reads health-data consent as bound to its purpose, not to the text's version.
- **Decision:**
  1. **The consent cutoff.** `CONNECT_MIN_POLICY_VERSION` (ingest, `deploy/run/config.env`, a `YYYY-MM-DD` date not
     after `PRIVACY_POLICY_VERSION`; empty would mean the policy in force, the D257 behaviour). It ships pinned to
     `2026-10-26`, the version in force, so a policy PR that forgets the line keeps older consents instead of
     dropping them. The hook and the
     consumer accept an account's push while its health-processing consent is not withdrawn and is to that version
     or a later one. The operator moves the cutoff only when a policy change touches how health data is processed;
     a wording change leaves it. A withdrawn consent always drops. `start` and `confirm` keep requiring consent to
     the policy in force (the app asks for it there). The lawyer reviewing C2 (#228) confirms the reading before
     phase 2's first real connection.
  2. **A revocation at the provider is a disconnect** (D257 §8): the connection's data is deleted and the touched
     days rescored; the same vendor's data from Apple Health stays. The app shows the connection as ended with its
     data removed and offers to reconnect. Revisited against Garmin's agreement in phase 2; keeping the data until
     a RYFT disconnect would be a one-line change if the agreement allows it.
  3. **The connection notices stay in policy 6** (capacity, no data for 36 h, failed inbox rows, stuck
     deregistrations), each at most once a day, to the email and app channels. No seventh policy.
- **Rejected:** dropping on any version gap (permanent loss on every text change); holding pushes in the inbox
  until re-consent (stores data under a consent the design treated as lapsed, and adds a state); keeping data after
  a provider-side revocation (likely against the provider's terms; decided in phase 2); a seventh policy (one more
  channel set to keep, no gain at beta scale).

## D260 — Direct connections: the hook keeps room for sync, the consumer batches an account's pending rows, the api tick budgets each step (2026-11-23; amends D257 §7.2, §7.3, §6.3; review P2-2, P2-3, P2-4)

- **Context:** ingest serves `/v1/sync` and the hook on 4 slots an instance, 2 instances at most, and the hook reads
  a body before it can verify it. Every inbox row emitted its own `ingested` event on the per-user ordered topic
  that sync shares, so a push of N records put N rescore walks ahead of the user's next sync (up to ~15 min). The
  api's connection tick ran its steps under one shared deadline, so a slow provider starved the daily notices and
  could drop a grant the provider had already rotated.
- **Decision:**
  - The hook takes at most 2 requests in flight per instance (`maxHookInflight`); the excess answers `503` with
    `Retry-After` before reading (outcome `busy`). A body has 10 s to arrive (`hookReadTimeout`; `408`, outcome
    `timeout`, nothing stored). The 2 other slots stay for sync.
  - The consumer stores the account's other pending sleep and HRV rows in the same transaction (at most 25
    records, 1500 rows) and emits one `ingested` event for the union of their days; a failing batch falls back to
    the row alone. Idempotency (D100) and the outbox (D101) hold per batch.
  - The api tick runs purge → gauges (the daily notices) → refresh → deregister, each under its own deadline
    (8 s for a database step, 25 s for a provider step, within the tick's 45 s). A refreshed grant is saved on a context detached from the
    step's deadline (5 s of its own).
  - A provider call (refresh, deregister) runs on a context detached from its step, bounded by its own timeout, and
    the step starts no refresh it has no room to finish; a rotated grant is never cut off mid-call. The one
    exception is `DELETE`'s inline attempt, which keeps API.md's 5 s: a cut there leaves its queue row for the tick.
  - `SaveRefresh` is a compare-and-swap on the claimed token, so a relink or replace meanwhile is never
    overwritten; 0 rows queues the rotated tokens for deregistration. A relinking confirm takes both accounts'
    apply locks, then both rows, in user-id order (the order `StoreInbox` locks in).
- **Rejected:** raising ingest's concurrency for the hook (makes the slow-body case cheaper to mount); a separate
  topic for direct data (one more subscription and ordering scope for a dark feature; batching removes the
  backlog); one longer tick deadline (still lets a provider starve the notices).
- **Follow-up, not here:** notify's silent-refresh throttle is per user, so a connect refresh can swallow a sync's
  that follows within 5 min (review P2-23).

## D265 — Nutrition uses the API, PostgreSQL and an isolated catalog importer (2026-11-24)

- **Storage.** Structured food and meal data belongs in a dedicated schema in the current Supabase PostgreSQL database. Joins, constraints, transactions and indexes support its access patterns; reserve private Supabase Storage for binary assets when their workflow ships.
- **Nutrients.** Registry codes fix canonical units and distinguish materially different measurements. Sparse rows retain source and basis. Missing measurements remain unknown.
- **Meal snapshots.** Calculation versions and selected source evidence travel with each item. PostgreSQL commits each meal and its items atomically. Date-scoped aggregates read snapshots on demand. Edits preserve explicitly retained items.
- **Provenance.** Provider and external ID identify a source. Multiple sources and conflicting barcodes remain distinguishable. Promotion of future moderated submissions requires an explicit operator process with its own lineage.
- **Search.** Use PostgreSQL prefix, full-text and pg_trgm indexes, with Unicode-normalized names. Order exact matches before fuzzy candidates. Keep queries and barcode text in request bodies.
- **Authorization.** Reuse the App’s existing identity, admission and consent gates. Bind the verified account to the transaction, enforce repository predicates and RLS, and leave Food Data API roles without grants. Gate release with `nutrition.enabled`.
- **Imports.** Use a one-shot Go command with finite, checksum-pinned staging, set-based child writes and transactional checkpoints. Require explicit writes. Plan a dedicated writer role and production import schedule only after licensing and throughput are validated.
- **Recognition.** Keep provider extraction, candidate matching, review and deterministic nutrient computation as separate responsibilities. A provider cannot write a meal or supply its authoritative nutrients.

## D266 — Nutrition Score uses meal snapshots, current calorie goals and account-scoped CGM (2026-11-24)

- Compute on demand beside Nutrition totals. Save food classification with each new meal snapshot. Keep unknown contributions and measurements nullable. Use the current calorie goal and publish the calculation version.
- Apply the explicit positive formula at all unsaturated fat percentages. Use 9 kcal/g for both fat indicators and one combined class for red or processed meat.
- Store CGM in Nutrition because the existing ingestion contract has no glucose sample type. Use authenticated, consent-gated batch upserts and the Nutrition account isolation controls. Use inclusive measurement windows and the last available in-window measurement for recovery.
- Make the timing penalty an opt-in query option. Use the following wake day's known sleep onset when available and the saved meal timezone for the 21:00 fallback.

## D267 — Scheduled catalog imports use a standalone Python ETL (2026-11-24)

- Stream the official OFF Parquet release with DuckDB HTTP ranges and stage only the selected USDA tables under `/tmp`. Apply per-100-g validation before writes and report source-specific rejects.
- Keep the Go catalog schema, stable source identities and transaction lock. Use PostgreSQL COPY and merge source records in bounded transactions. Preserve manual classifications and snapshots. Grant the scheduled importer a catalog-only role.
- Deploy the import as an opt-in Cloud Run Job with separate scheduler identity. Install pgvector and run the public-catalog embedding worker separately. See the [ETL runbook](../scripts/etl/README.md).

## D268 — Nutrition-to-Recovery is an opt-in, versioned model (2026-11-24)

- Add N2R as a versioned object after account setup and current consent. The existing `nutrition.enabled` rollout covers N2R. Treat the entered calorie goal as a base energy target and add reported workout energy once. Keep unknown AHEI measurements nullable and expose the inputs used by each adjustment.
- Attribute meal intake to its captured day, workouts to the account timezone and next-morning outcomes to `wake_date`. Classify duration with the 30/75/150 minute boundaries. Use 12 on either recorded workout strain or muscular load as the high-intensity proxy. A recorded next session or explicit planned start can extend the window. Use expected bedtime for live advice and measured sleep onset when available for completed days.
- Preserve source units and nullable evidence. Store labeled OFF beverages per 100 mL when volume is supported. Derive ethanol grams from documented ABV on that basis. Keep GI dimensionless across portion sizes and outside summed daily totals. Reserve known glucose-context exceptions for recorded qualifying sessions.
- Use seven preceding calendar days of RMSSD for the sample SD, CV and SWC. The bounded morning step runs on the existing API tick and pairs the previous intake day with the wake day. Step the model's caffeine decay parameter only with repeated, newly observed associations. No separate Cloud Run service or per-request embedding calls are required.
- Retrieve suggestions from a bounded public catalog shortlist with nutrient constraints. Rank eligible foods by cosine similarity to an eligible catalog anchor when its current embedding exists. The catalog filters also support installations without pgvector. See the [N2R model and use cases](architecture/nutrition/10-nutrition-to-recovery.md).

## D269 — Update the notices metric in place (2026-11-24)

The failed production apply requested deletion of `ryft_notices` because Google provider 8.11 marked the `metric_descriptor[0].labels` change for replacement. The dependent alert policy kept the metric in use. Keep the existing label descriptor and add deletion protection so filter expansions can update the metric in place. Resume from a fresh plan after partial applies. [Recovery runbook](../infra/gcp/README.md#recover-the-ryft_notices-plan)

## D270 — Deploy Nutrition through the existing API and a Terraform-owned monthly job (2026-11-24)

- The API and tick serve N2R. Reuse their existing GitHub deploy workflow and database migration job. Publish the catalog image on explicit dispatch through the existing Artifact Registry writer, with a scan before sign-in. Terraform owns and pins the ETL job image separately.
- Run one Cloud Run task with bounded retries, temporary staging and project-local Scheduler OAuth. Start paused with a bounded import. The existing stop line pauses the schedule. Separate the invoker from the runtime and pin the catalog login's Secret Manager version.
- Use the same Postgres as the API. An existing Cloud SQL instance can supply a native socket. Embeddings are an optional offline step. [Nutrition rollout](../infra/gcp/README.md#nutrition-on-cloud-run)

## D271 — Training-to-Nutrition plans feed opt-in N2R (2026-11-24)

The platform derives an adult coaching plan from account-scoped meals, body mass and reconciled
workouts. Existing N2R accounts keep their current target path until they set a goal profile. HealthKit
uses the existing anchored ingest route and keeps SDNN distinct from genuine RMSSD. New native partner
records are normalized beside existing HealthKit workouts. The API verifies signatures and enqueues
work on PostgreSQL. The existing Cloud Run tick fetches FIT using the configured partner bridge and
applies records idempotently. No additional always-on worker is needed.

Calorie reductions require sufficient availability evidence. Estimates use net modelled expenditure,
with cycling mechanical work preferred where present. The guardrail thresholds are app decision rules.
The IOC REDs CAT2 clinical assessment combines more evidence. The evaluation uses persisted forecasts,
dated feedback and outcomes and bounds parameter changes. Athlete metrics stay account-scoped and
operator cohorts suppress small groups. [IOC REDs consensus](https://bjsm.bmj.com/content/57/17/1073)

## D272 — Coaching queue claims follow the API revision's configured providers (2026-11-25)

The tick passes the providers with configured webhook keys to a scoped form of
`nutrition.claim_wearable`. The query filters providers before it locks a delivery or advances a
retry attempt. Keep the prior signature for compatible rollbacks while both connectors are dark.
Before removing a key on a future enabled rollout, stop routing requests and ticks to every
revision that still has that key. An already running revision keeps its own configuration.

## D273 — Bind Apple revocation credentials to linked identities (2026-11-25)

The authorization-code exchange requires an Apple linked identity supplied by
Supabase Auth Admin. Compare its provider identifier or provider-owned identity
subject to the non-empty subject returned by Apple's exchange for this client.
A generic identity record ID
does not prove the provider subject. User-editable access-token metadata carries
display information only. If linked identity verification is unavailable, decline
to save the refresh token and let the app retry within the authorization-code
lifetime. [Supabase Auth identities](https://supabase.com/docs/guides/auth/identities)

## D274 — Keep coaching inbox retention running with callbacks disabled (2026-11-25)

The bounded inbox purge runs on the existing API tick before the provider eligibility
check. Disabling providers still stops new deliveries and leases, and the retention
period continues to apply to existing health payloads and replay records.

## D275 — Constrain coaching relays to local fixtures and complete active leases atomically (2026-11-25)

Cloud Run fails configuration if any existing coaching relay signing key or fetch
setting is present. RYFT-02/03 define the provider approval and adapter work before
any hosted activation. Local fixtures retain the signed relay envelope with explicit
media types and a separate key per provider.

Migration 0049 checks the current link and consent at enqueue. The worker rechecks
ownership and consent and finishes the exact lease with the account-scoped domain
writes in one transaction. Domain write failure rolls back completion. Coaching
opt-out serializes with application on the goal row and deletes the link and inbox
through the existing foreign keys. Consent withdrawal scrubs pending payloads
while retaining replay markers, so regrant cannot reopen an earlier delivery.
Keep the older queue functions for dark rollback.

## D277 — Check consent inside the Nutrition scoring transaction (2026-11-25)

Daily and range summaries return the owner's meal counts and nutrient totals.
Fresh scores require current health-processing consent. A shared lock on the
grant orders scoring and the nightly N2R refresh against withdrawal. The summary
keeps its consistent read snapshot and retries serialization conflicts. Without
current consent, it returns the existing empty score shape and skips CGM, sleep
and contextual score inputs. The caller can still erase records.

## D278 — Use source identifiers and measured household servings (2026-11-25)

Common German and English generic names add one alternate search term while keeping the food ID and catalog label. Exact names rank ahead of translated matches. When match quality ties, the requested market and language determine preference. The Python importer accepts measured USDA gram weights and Open Food Facts servings with a known mass or volume on the same reference basis. Updates keep existing equivalent portion IDs and change only Python-owned portion rows. Meal snapshots keep the quantities and nutrients in use when the meal was saved.

## D279 — Serialize HealthKit write phases with consent changes (2026-11-25)

Keep the cheap admission check before reading the request body. Before either write phase, acquire the existing account sync lock, then check that the grant that admitted the request is still active. Grant and withdrawal use the same lock. Store the optional cursor in the apply transaction with the queue and deletions. Replaying an old request across a same-policy regrant fails. Records already committed with valid consent retain the documented retry behavior when apply fails.

## D280 — Separate the beta diary from the protected Nutrition pilot (2026-11-25)

`nutrition.diary_enabled` defaults off and permits meals, catalog reads, private foods and diary totals independently of `nutrition.enabled`. The existing protected pilot flag still governs scoring, CGM writes, coaching, submissions and optional HealthKit weight collection. Enable the diary flag only for the approved pilot cohort. Keep authenticated owner erasure routes available independently of those flags. The existing beta gate governs API admission.

## D281 — Deliver notices by email (2026-11-25)

Use the existing `ryft-timkrebs` email channel alone for the `ryft_notices` policy. Uptime and the four PromQL policies use the email and the Google Cloud app channel. Keep the same alerting gate, policy identity and incident settings. Review the existing policy's in-place channel update in the saved Terraform plan, then confirm delivery with a synthetic notice.

## D282 — Verify production smoke authentication before rollout (2026-11-25)

When smoke is enabled, check the dedicated session after the tip check and before replacing or running the migrate job. Accept the existing password login where available or a short-lived Supabase access token for the configured dedicated fixture UUID. Keep the verified session in a private runner file and validate it against the rolled API before sync and consent writes. Report the HTTP status and allowlisted Auth error code on sign-in failure.

## D285 — Release Nutrition selection in two steps; a meal PATCH copies retained item rows (2026-11-26)

The API before D285 deletes and reinserts every meal item on PATCH from its typed snapshot, so a rollback or a mixed-version rollout across a release that adds item columns or source fields erases them. This step copies each retained item row as stored (`to_jsonb` and `jsonb_populate_record`: every column, the sources JSON unchanged), only moves its position, and writes no new snapshot fields. It adds the two portion label columns empty (0053, constraints `NOT VALID`, validated by 0054). The catalog selection release (D284) writes the labels and ships only after this build is live; its rollback target is this build, never an earlier one.

## D290 — Privacy policy 2026-11-26 and terms 2026-11-26: today's RYFT, the planned connections, no personal details (2026-11-26; supersedes the C2 draft of #228; published now under the user's rule of 2026-11-27: open points stay `TODO(user)`, the legal review comes later, RFT-155)

**Not legal advice:** the texts state facts with their sources (`docs/work/2026-11-26-legal-partners/facts.md`);
the bases they propose and every legal reading stay with the user and their reviewer.

- **Context:** the policy in force, 2026-10-26, describes the AWS era (AWS, Grafana Cloud, Google Workspace mail,
  Vault, the site's own access log). C2 (#228, `docs/work/2026-11-20-privacy-c2/`) rewrote it for GCP but was never
  published and still describes email and password sign-in. Since then: the user turned email sign-in off
  (2026-11-26; sign-in is Apple or Google), nutrition landed dark (D265-D285), the Garmin and Suunto connections'
  foundation landed dark (D257-D260), and the Garmin and Suunto partner programs need a public policy, terms and
  contact (`…/partners.md`).
- **Decision:**
  1. **A new version, `2026-11-26`**, in one PR: `web/content/legal/en/privacy/2026-11-26.mdx`, appended to
     `privacy-versions.json`, `PRIVACY_POLICY_VERSION=2026-11-26` in `deploy/run/config.env` and
     `docker-compose.yml`. It is `status: published`, `effective: '2026-11-26'`: `scripts/check_policy_in_force.sh`
     refuses a pull request that moves the version to a page that is not exactly published, `check-policy-version.mjs
     --strict` needs the newest page to equal the version and the list's last entry, and `web/tests/legal.test.ts`
     needs a date in `effective` for a published page. A draft would turn CI red; a published page with
     `TODO(user)` passes every guard (no guard reads markers in published pages; LEGAL_CHECKLIST P7). Since
     2026-11-27 the PR is not held back for the markers (see "Amended 2026-11-27"), and the user sets `effective`
     to the merge date if it is later.
  2. **Consequence: the merge puts it into force.** `deploy.yml` rolls api and ingest (the two services that read
     `PRIVACY_POLICY_VERSION`, `deploy/run/api.yaml:55`, `ingest.yaml:45`), the `site` job deploys the page and its
     live check expects `/privacy` to show 2026-11-26, and **every user is asked to consent again** before the next
     upload (D78).
  3. **The old versions stay as published:** 2026-10-20 and 2026-10-26 keep their pages and words. **Amended
     2026-11-27 (the user's rule: no personal details online):** privacy 2026-10-20 §1, privacy 2026-10-26 §1 and
     terms 2026-10-20 §1 lose the operator's name and home address, replaced by "[Provider details removed on
     2026-11-27; the provider is named in the current legal notice.]"; every other word stays. The original text
     stays in git history (the files at `origin/main` before this PR) as the record of what users consented to; no
     guard pins the archived pages' content, so none changes.
  4. **Against 2026-10-26** (and as C2 had it): Google Cloud in Belgium, Firebase Hosting, Microsoft 365 through
     GoDaddy instead of AWS, Grafana Cloud and Google Workspace; App Attest, PostHog, the full feedback
     diagnostics, Google's firewall logs; no site access log and no browser storage; the controller, the
     authority and the transfer bases as `TODO(user)`.
  5. **Against C2:** sign-in is Apple, with Google as a `TODO(user)` until the app offers it (the user turned
     email sign-in off on 2026-11-26; C2's sign-up and password-reset emails and `no-reply@` are gone; older email
     accounts keep their address and password hash at Supabase until deleted, with a marker for what happens to
     them; the Google details carry markers in privacy, terms and support, because neither the app at ea52758 nor
     the platform has a Google sign-in yet, and the unversioned support page must not state it as fact); the analytics events, identifier and menu path
     come from the app (two C2 markers resolved); the food diary (stored data, not live, catalog sources; CGM, N2R
     and coaching deferred to a later version); a new §4 on the Garmin and Suunto connections; the export's real
     contents; feedback's path; C2's "flag allow-lists keep the id" removed (D249); a sentence that unavailable
     parts process nothing until they arrive. Sections renumbered (§4 connections; §5-§12 follow).
  6. **The connection commitments** (privacy §4, §7, terms §7, support): only at the user's request, after the
     app shows what is read; sleep and overnight HRV only; tokens encrypted for the api; deliveries emptied once
     processed, failed ones ≤ 14 days (7 pending, then purged 7 days after failing, `store/inbox.go:355,366`),
     the arrival record (kind, record id, checksum, times) 30 days; disconnecting in the app, a revocation at the
     provider and deleting the account each delete what the connection delivered and end RYFT's access at the
     provider, retried up to 30 days keeping the sealed tokens, the account id and the provider's user id; an
     in-app disconnect deletes the row at once, a provider-side end keeps it listed 90 days; further data from a
     provider needs a new version first. **Gap, open for the backend before phase 2:** the consent gate sets a
     provider's deregistration notice aside like any other item while consent is withdrawn
     (`store/inbox.go:139-140`, `cmd/ingest/connect.go:305-308`), so the revocation sentence carries a
     `TODO(user)` until `KindDeregistration` is exempt. Everything is described as not yet available (no real adapter on main,
     `CONNECT_PROVIDERS=` empty).
  7. **No personal details:** the Impressum (edited in place, a single page), terms 2026-11-26 §1 and privacy
     2026-11-26 §1 carry `TODO(user)` markers that name what § 5 DDG, § 18(2) MStV, Art. 13(1)(a) GDPR and the
     partner applications ask for, and why it is open (LEGAL_CHECKLIST section 0). Contact everywhere:
     `support@ryftlab.de`.
  8. **Terms 2026-11-26** (new file; `/terms/2026-10-20` stays): the provider as `TODO(user)`, minimum age 16
     (the platform's `MinAge`, not 13), Apple or Google sign-in, the food diary and its catalog attribution, the
     planned connections and other services (new §7, §8); §9-§12 unchanged in words.
  9. **`CONNECT_MIN_POLICY_VERSION` moves to `2026-11-26`** (decided 2026-11-27 under the user's rule, LEGAL_CHECKLIST
     U14). The runbook moves it when a policy change touches health-data processing, which this one does (D259); no
     connection is live, so it changes nothing today. It equals `PRIVACY_POLICY_VERSION`, which `check_cloudrun.py`
     allows (not after it).
- **Rejected:** a draft page (CI refuses it, and the version would sit in force with a draft); editing 2026-10-26
  in place (it is the record of consents given); describing CGM, N2R and coaching now (not in the app, and their
  data model may still move); naming the BLS (excluded on main pending review,
  `docs/architecture/nutrition/06-data-source-licensing.md:10`; superseded by the import of D296, see the
  amendment); a trademark notice for Garmin (none mandated was
  found; the site names Garmin only as a source). Amended by the lead: BLS 4.0 is named as "once German staples
  are added", with draft #248's attribution (`scripts/etl/transform.py:95` there, CC BY 4.0), because the brief
  asks for it and #248 carries it.
- **Open:** the 24 `TODO(user)` in the four files (LEGAL_CHECKLIST U1-U15; 28 before the amendment below), Google
  sign-in in the app, the legal review (RFT-155), the partner requirements still missing (partners.md).

**Amended 2026-11-27** (the user's rule of that day: legal questions don't block work; the most conservative sound
text is published now, open points stay `TODO(user)` or a PR note, a lawyer reviews it later, Linear RFT-155). The
PR is no longer a draft held for the answers. The version stays `2026-11-26`: it was never in force anywhere, so the
id is re-used, and `PRIVACY_POLICY_VERSION`, `privacy-versions.json`, `config.env` and `docker-compose.yml` do not
change. Merging still bumps `PRIVACY_POLICY_VERSION` from 2026-10-26, so every user is asked to consent again. The
privacy text now matches today's RYFT (sources: `docs/work/2026-11-26-legal-partners/revision-2026-11-27.md`):
- **App Attest goes to `warn` (#263, after this merge).** §2 no longer lists the device check as not yet available.
  §3 says RYFT is introducing it: at first a request without a valid check is only recorded and still answered,
  later it is refused (`on`). That holds under `off` (until #263), `warn` and `on`; §10 says the check "helps
  protect" the servers "as it is introduced". The recorded line names the reason, the app's build number, the
  device header's presence, the method and route group, and the request id that links it to the request's log
  entry (`backend/internal/gate/appattest.go`; no account, key or token). The `TODO(user)` for the § 25 TDDDG basis
  stays in §5.
- **The no-watch morning check-in** (code live, flag off; D291-D295, D299): the text of
  `docs/work/2026-11-26-no-watch-recovery/implementation.md` → Privacy, verbatim, in §2, §3 (a new bullet, and what
  RYFT computes), §5 (the health-data basis names the check-in, Art. 9(2)(a)), §9 (morning check-ins by request)
  and §12 (an estimate is not a measurement); §3 also names the stored components, the drop flag and reason, the
  evening's journal confounders and the model version (migration 0064). Not in it: what waits for the version that
  describes N2R and coaching, so until then no tester on `recovery.checkin` who is in the N2R or coaching pilot.
- **BLS 4.0 (CC BY 4.0, imported, D296).** §6 names the Bundeslebensmittelschlüssel (BLS) 4.0 of the Max
  Rubner-Institut as an imported source (no more "once German staples are added", also in terms and support). The
  licences page has a new "Data sources" group with the citation, the licence link and the DOI link.
- **Usage analytics (PostHog), a section of its own.** New §7 "Usage analytics (only if you say yes)" after §6,
  from `app/docs/ANALYTICS.md`, with the sync event covering the Home screen's sync button too. Sections 7-12
  became 8-13 and every "Section N" reference was updated. The transfer basis is the EU Standard Contractual
  Clauses (Art. 46(2)(c) GDPR, module 2 of the 2021/914 clauses) in PostHog's DPA; PostHog Inc.'s certification
  under the EU-U.S. Data Privacy Framework could not be confirmed, so the DPF is not named. IP discarded and no
  location derived, no screen recordings, retention 12 months, the DPA accepted. §3 and §5 point to §7; §6 and §8
  carry the settled facts. Deleting an account does not reach the events at PostHog: their random id is not linked
  to the account and the app does not show it (Art. 11 GDPR; the app's text said "if you give us the ID", which a
  user cannot do). Error events name their type or error code.
- **Re-consent:** the version bump stays, the conservative path. The check-in adds Art. 9 data under the existing
  explicit consent (same purpose: computing scores), so no new consent purpose is needed, but the consent must
  name it, and the check-in writes require consent to the policy in force (D300). App Attest (Art. 6(1)(f)) and
  the analytics section (its own opt-in) are information duties and would not need it on their own.
- **`TODO(user)` closed: 4** (PostHog's GeoIP and session recording, its retention, its transfer basis, and what
  deleting an account does to its events). 24 remain in the four files (privacy 18, terms 2, Impressum 3, support
  1), plus 3 in `messages/en.json`. The markers that need the user's details (controller, Impressum, Microsoft and
  GoDaddy, Supabase, DPO, authority) are unchanged.

**Amended 2026-11-27, before the merge** (head architect, on the same rule):
- **U14 decided:** `CONNECT_MIN_POLICY_VERSION=2026-11-26` (item 9).
- **Effective 2026-11-27** on privacy and terms (the planned merge day); the version id stays `2026-11-26`, which
  consents reference. No guard ties the two: `legal.test.ts` only wants a date, `check-policy-version.mjs` and the
  live check read the version.
- **No `TODO(user)` renders on the site** (supersedes "open points stay `TODO(user)`" for page text). **The
  Impressum carries no personal details** (item 7 stands; a brief that kept the live page was corrected the same day):
  the service name RYFT, `support@ryftlab.de`, and "A postal address for service of documents is available on request
  by email." in place of the address; no name, address or phone. **The Impressum is incomplete under § 5 DDG until a
  business or service address exists (Linear RFT-156 A1).** Privacy §1 and terms §1 say "the provider named in the
  legal notice". The transfer sentences keep the facts the markers carried; Art. 77 names the member state where the
  user lives or works; every other marker is dropped without a replacement sentence (nothing invented). `/support`
  loses the response-time line, `/licenses` names the provider in the legal notice as rights holder, the styleguide's
  demo loses its literal marker. `beta.missingEmail` stays: `deploy.yml` refuses a build without `SUPPORT_EMAIL`, so it
  never renders in production. The open points stay in LEGAL_CHECKLIST U1-U15 and RFT-155.

## D286 — The production smoke signs in as a Google service account, mapped to the smoke account only (2026-11-26)

Supabase's email provider is off for good (the user's decision, 2026-11-26), so the smoke account cannot get a Supabase session and every deploy stopped in its auth preflight (run 45777989628). api and ingest now also accept a Google-signed ID token of the service account `ryft-smoke` (RS256 from Google's JWKS, `aud` exactly `ryft-smoke`, `email` and `sub` the account's, `email_verified`, `exp`) and treat it as `SMOKE_USER_ID` and nothing else: no email, provider, operator role or second factor. The route is chosen from the unverified `iss` (Google's or not), and each verifier checks the whole token, so a forged `iss` can only fail. All four settings or none. `/readyz` stays the Supabase verifier's. `ryft-smoke` holds no role; `roles/iam.serviceAccountOpenIdTokenCreator` on it goes to ryft-deployer and to the operators in `smoke_token_creators`. The smoke mints its token through `generateIdToken` and checks the claims before any call. There is no secret: Google rotates the keys, and revoking means removing a binding or disabling the account. A leaked token is good for at most an hour, and only as the smoke account. Its worst case is writing synthetic data into that account through the smoke's own routes (it can neither give nor withdraw consent); it cannot delete the account (see the allowlist below). The smoke principal never creates a users row: a missing or deleted account is a 401 (`smoke_unknown_user`).

After an independent security review:
- **Server-side binding.** The UUID in config.env is not trusted alone. The database must also name the account in `smoke_account` (migration 0060): one row at most, readable by api and ingest, writable by no service role. The operator writes it once with `scripts/sql/bind_smoke_account.sql`, which refuses an account without a users row, with a non-email identity, or tombstoned. Every smoke request checks it and fails closed with 401 `smoke_unbound`. A real user's UUID copied into config.env therefore yields only 401s. The script does not trust the pasted UUID either, since it comes from the same place as config.env. It resolves the account on its own, by its email `smoke@ryftapp.de` in `auth.users`, and refuses unless exactly one row has that email and its id is the pasted one (second review).
- **Route allowlist.** A smoke principal reaches only the routes `smoke_prod.sh` calls (api: me, invite, days, config, model, connections; ingest: `/v1/sync`). Everything else gets 403 `smoke_route`, including `DELETE /v1/me`, export, train import and nutrition. The admin auth refuses the smoke principal outright.
- **No consent by machine** (second review). POST and DELETE `/v1/me/consent` are off the allowlist. Consent is a person's act, and with a wrong binding a machine credential would fabricate one. The smoke no longer probes the consent gate (it reports `not probed`; `SMOKE_EXPECT_GATES=on` checks the invite gate only). The preflight requires the account to hold an unrevoked consent, so a missing one stops a run before migrate. A consent for another version than the commit's `PRIVACY_POLICY_VERSION` only warns. The sync's gate takes any unrevoked consent, and an exact match would let a consent recorded ahead of a bump, or for a reverted one, block every deploy (the code review). When the version moves, the operator records the smoke account's consent before the merge with `scripts/sql/consent_smoke_account.sql`, which writes only for the bound account and re-checks its email. Rejected: an admin consent route, because an operator key that can create consent for any user is worse; and exempting the smoke principal from the consent gate, because a gate bypass in production would then go unsmoked.
- **Startup.** The Google key set loads in the background, so a slow Google never delays a cold start or a Supabase request. Smoke tokens get 503 until it is in.
- **Where tokens go.** The helper mints and sends a Google smoke token only to `https://api.ryftlab.de` and `https://ingest.ryftlab.de`.
- **The deploy.**
  - The post-rollout smoke always runs, with a fresh token. When it fails, traffic returns to the revisions recorded before the rollout.
  - The replace, the smoke and the rollback run in one step, with one EXIT trap as the only rollback handler. Each service is recorded before its replace is issued. A failed replace, a failed smoke or any unexpected error (a failed `describe`, say) therefore sends every recorded service back. The lookup of a new revision is no longer best effort (third review): a failed one rolls back, and no later replace starts.
  - **Bounded** (third review). Every gcloud call of the record step, the rollout and the rollback runs under `timeout`. The forward calls (replace, lookup, smoke) never run past the job's 60 minutes minus the restores' reserve (4 × 90 s + 180 s). Each restore has its own 90 s and is tried whatever the others did. `smoke_prod.sh` bounds every curl and itself (600 s). Persisting the rollback state across a killed runner was ruled out of scope. Instead the step prints the hand-restore commands before anything moves.
  - **Proof from the image** (third review). Labels and env can drift from the code, so the record step reads which commits built the serving api image: the registry tags of its digest (`<sha7>`, plus a run-unique `<sha7>-<run>-<attempt>` that a rebuild of the same commit can't move), each resolved in the full history. #249 (`4bca49d`) is the pin: D285's change and main's last commit before #250. D285 = the label AND an image commit containing #249. The bootstrap = none of the four smoke settings AND an image commit at #249 or older. A newer image with missing, empty, partial or secret-backed settings is config drift, an error in every mode, never a bootstrap. Rejected: pinning api-00044-5lh's digest (one more value to copy by hand, and it proves nothing for the next rollback target); image labels read by a pull (the legacy image has none, so the tags would be needed anyway). Limit: the proof lives as long as the tags, which the registry's 30-day rule deletes with the image (OPERATIONS → The D285 floor).
  - `migrate_only` also skips site-build and site (third review): a migrations-only run publishes nothing.
  - **Replacing the smoke account** is a deadlock by design: the preflight compares the serving api with the commit's `SMOKE_USER_ID`, and only a rollout changes the api's. The way out (OPERATIONS → Replacing the smoke account; untested): the config PR, `migrate_only` for its migrations, the rebind, and the env of api and ingest set by hand. It is rare enough not to warrant a bypass in the workflow.
  - No input picks the smoke authentication (`auth_preflight` is gone; second review). The record step reads the serving api revision before migrate. With `SMOKE_OIDC_SA_ID` in its env the run uses the preflight. Without it, a dispatch runs the bootstrap check, which also requires the running api to reject the token, and a push stops before migrate ("the D286 bootstrap is pending"). So once D286 serves, the bootstrap cannot be chosen. Skipping the preflight against the old revision is safe because the new revisions are still smoked, and rolled back on failure.
  - The dispatch input `migrate_only` runs migrate and stops: no smoke authentication, no rollout, no smoke. Migrations are expand-only and run before every rollout anyway, so it opens nothing new.
  - **The D285 floor** (second review). An api from before D285 erases the meal portion labels on PATCH, and the serving api is the automatic rollback's target. Every api built from #250 on carries the revision label `ryft-meal-patch=d285` (a #249 build is D285 but unlabelled; none ever served, since its deploy failed) (`deploy/run/api.yaml`, required by `check_cloudrun.py`). The record step refuses before migrate, in every mode, when the serving api lacks the label and the commit writes `portion_label_snapshot`/`portion_short_label_snapshot`. That is a `git grep` of `backend/` without tests and without 0053/0054, and a failed grep counts as a writer. Today no file writes them, so a rollback to api-00044 stays allowed. #248 can ship only after a labelled api serves. A label rather than a revision number or commit, because a label states the property itself and survives a rebuild.

Rejected:
- A signing key imported into Supabase. Standby keys are published in the JWKS, so it would have worked against the running API at once, but it can mint any user, any `app_metadata` role and `role: service_role` for the Data API.
- The legacy HS256 secret. The API accepts no HS256, and it is the same kind of master key.
- Admin `generate_link` plus `verify`. It needs the service-role key in the deploy job, and nobody confirmed without a production test whether `verify` works with email off.
- Supabase's `id_token` grant with a service-account token. It needs a provider change and a second identity on the smoke account, and it depends on GoTrue accepting such a token.

Cost: api-00044 does not know the new token, and the binding table exists only once a migrate has run. The bootstrap is therefore four steps, and the only red run is the push run, which changes nothing:
1. The push run of the merge stops before migrate ("bootstrap pending"). Nothing changes.
2. `gh workflow run deploy.yml --ref main -f migrate_only=true` applies 0053, 0054 and 0060.
3. The operator binds the account.
4. `gh workflow run deploy.yml --ref main` runs the bootstrap check, the rollout and the smoke.
The next run uses the preflight by itself. The other way, running 0060 by hand in the SQL editor before the merge, would also work, since the migrate job runs as the same owner, `postgres`. It was not chosen: schema changes reach production only through the migrate job. The first version, two dispatches of which the first rolled, failed `smoke_unbound` and rolled back, was replaced after the second review.

Correction (2026-11-26, after step 2). #250 named the smoke account `smoke@ryftlab.de` (from an old `smoke_prod.sh` comment) and `SMOKE_USER_ID=5258f5d1-…`. That account was created on 2026-11-26 and never used, and step 3 refused it ("not in public.users"). The production smoke account is `smoke@ryftapp.de`, `671779e8-9634-4964-b3a6-4445c6ad1c5f`, in `public.users` since 2026-10-20. `config.env` and the `v_email` of both SQL scripts now name it. The bind's refusal worked as designed: nothing was bound, and no rollout had happened (the #250 push run stopped at "bootstrap pending", api-00044-5lh still serves), so this is still the bootstrap and not **Replacing the smoke account**. The email is one constant per language: `v_email` in each SQL file (each is pasted alone) and `smokeEmail` in the Go test, which pins both files to it. A test now also refuses an otherwise valid account that holds the retired address or a near-miss of the right one.

## D283 — Use one bilingual catalog term for Nutrition suggestions (2026-11-25)

After preserving exact dictionary matches, expand prefixes of at least four normalized characters when the shortest alternate is a prefix of every other alternate. This lets `Apfe` find English apple and apple juice entries without requiring German catalog labels. Competing alternates without a shared dictionary term fall back to primary search. The existing query ranks direct lexical matches ahead of the generic-only alternate and returns catalog labels and IDs.

## D284 — Localize catalog selections and preserve logged portion labels (2026-11-25)

Catalog metadata identifies supported staple forms and measured defaults. Prioritize whole foods on broad staple searches, preserve explicit variant intent, and rank eligible records with account-scoped favorites and 90 days of remaining diary history. Preview amounts through the meal calculator. Reuse a retired or changed portion by its stored compatible mass or volume. Snapshot item labels and only recover a linked legacy label when the existing unit and measurements still agree. Keep source IDs, BLS CC BY attribution and the old search functions through rollout.

Amended 2026-11-26 after review, before release:
- Only a staple group's name or a single word of at least four letters that starts a staple's name makes a query broad and promotes the group. An exact name match alone doesn't. An exact variant (`Milch 1,5 Prozent`) therefore ranks ahead of favourites and history. The group's other forms (apple juice) rank just below cultivars, ahead of brand and prefix matches.
- A keyed source portion's ID includes its unit and measure. A refresh that changes the grams issues a new ID and retires the old row, so a stale selection fails with 422 instead of logging the new amount.
- A food has at most one default portion (a partial unique index); the ETL clears its defaults before re-marking.
- Favourites block an account merge and are exported on the first page of `GET /v1/me/nutrition-export`.
- The schema change is split so that no file holds ACCESS EXCLUSIVE while it scans, backfills or builds an index: 0055 adds columns and `NOT VALID` checks, 0056 validates them, 0057 backfills labels, 0058 builds indexes, 0059 the ranking function. The migrator runs each file in one transaction, so indexes are built without `CONCURRENTLY`; the label columns come from D285.

## D287 — The USDA extract aggregates without ORDER BY and sorts in Python (2026-11-26)

The SR Legacy dry run `--source sr-legacy --limit 10000` on image `d53bb29` (execution `nutrition-etl-job-q6v66`) failed both attempts after ~15 s with DuckDB `OutOfMemoryException`. The cause is the ordered aggregate `list(… ORDER BY …)` in `extract.usda_rows`. DuckDB keeps each group's rows in a small linked list up to 16 rows. Past that it allocates a pair of 2048-row chunk buffers for the group (arguments and sort keys, ~150 KB with the struct's three VARCHARs). These buffers come from the buffer allocator, count against `memory_limit` and can't spill. An SR Legacy food has ~30 of the 39 tracked nutrients, so every group crosses the threshold. At 7,793 foods that's ~1.1 GB, over the ETL's explicit `--memory-mb 768` (the default; `temp_directory` on `/tmp` and `max_temp_directory_size` were already set, so DuckDB's 80 % default isn't involved). The 2026-11-24 run succeeded at `--limit 1000` (~150 MB). The step that matters is the tenfold limit. #248 added struct fields and the staples-first `ORDER BY … LIMIT` in `selected` (a top-N, bounded by the limit). The ordered `measures` aggregate already existed, and its groups are mostly under 16 rows.

`labels` and `measures` now use plain `list()`, which appends to arena-backed segments in proportion to the data. `usda_rows` sorts each row's lists in Python with the old keys: nutrients by `(nutrient_id, amount DESC NULLS LAST)` (NaN first, as DuckDB orders it), so `usda_food`'s first-entry-wins rule still picks the larger amount of a duplicate row; portions by their window `priority`. The container stays at 4 GiB and DuckDB at 768 MB: the data doesn't need more, and a larger `memory_limit` would only move the cliff. `test_sr_legacy_sized_release_fits_the_smallest_memory_limit` pins the bound with 8,000 foods × 30 nutrients at `--memory-mb 128`.

Not reproduced locally: the headless session that wrote this couldn't run Python. The buffer threshold comes from DuckDB's sorted-aggregate implementation, and the 1000-vs-10000 contrast fits it. The CI test runs the SR Legacy shape at a sixth of the production limit.

Staples: all 13 USDA staples are SR Legacy IDs, and bounded runs order them first (`ORDER BY list_contains(staples, fdc_id) DESC`). Any `--limit` ≥ 13 reaches them. SR Legacy has 7,793 foods, so `--limit 10000` already reads the whole release, and `--full` adds nothing for it.

## D288 — Clean USDA portion labels catalog-wide; staples match source portions, not guessed IDs (2026-11-26)

Outside the 16 curated staples, a USDA portion's `label` was the raw source text (`1 medium (3" dia)`) and `labels` was empty, so Go's `portionLabels` showed the raw text in both languages. The ETL now cleans every non-curated USDA portion (`transform.clean_portion`):
- **What it removes:** placeholder measures (`undetermined`, …), parentheticals with imperial measures, and inch marks outside them.
- **How it maps:** the amount, head and qualifier map through three pinned tables (`SIZES`, `UNITS`, `QUALIFIERS`) to an English label, a German label, short labels and a sort order. Sizes: Klein 10, Mittel 20, Groß 30, Sehr klein 5, Sehr groß 35, Jumbo 38. Household units from 40 up: Stück 40/41, Scheibe 42 … EL 70, TL 72, US-Tasse 80. Unknown heads keep `100 + priority`.
- **Fallback rules:** a cup stays a "US cup"/"US-Tasse", as in the staples. `oz` and `lb` become grams and `fl oz` becomes ml. If any qualifier word is unmapped, there's no German label at all, and Go falls back to the clean English one, so labels are never half translated. Two labels that collide with different grams get ` (<g> g)`.
- **Curated stays curated:** staples keep precedence. `is_default` stays curated-only, because `default_portion` promises a measured, explicit default and a heuristic ("Mittel if present") would move people's logged amounts.

IDs don't move. A keyed portion's ID hashes the USDA portion ID and the measure, not the label. An unkeyed portion's ID hashes `legacy_label`, which stays byte-identical. The raw dedupe key is unchanged, so the set of portions per food is unchanged. `legacy_label` now also goes into the staging row, so the merge's manual-twin check matches the Go importer's rows (label = raw text) as before.

The four new staples (Kartoffeln gekocht 170440, Avocado 171705, Tomate 170457, Karotte 170393) and four extras (Salatgurke 168409, rote Paprika 170108, Zwiebel 170000, Naturjoghurt 171284) match their portions **by G1 key, text prefix or grams, never by a USDA portion ID**. The session that wrote them couldn't fetch FDC, and guessing an ID risks a curated label on the wrong measure. They also carry a `source_description` guard: a wrong FDC ID leaves a plain USDA food, and the dry run reports it. Weights always come from the source row, so the user's reference numbers (Kartoffel 60/100/150 g, Avocado ½ 75 g / ganz 150 g, Tomate 90/120/180 g, Karotte 50/70/100 g) are shown for comparison, not imported. Avocado ½ is derived (`half_of`) from the measured whole fruit and is its default.

The staples version goes from 1 to 2. The merge treats a changed checksum under an unchanged `dataset_version` as a conflict, so without the bump the rerun would write nothing. Also in the merge: a curated `portion_key` that moves between surviving rows is released before the upsert, as defaults already are (unique `nutrition_portions_semantic_key`).

Not covered: USDA portions written by the Go importer (`origin='manual'`) keep their raw labels. RLS keeps the ETL role off them by design. The runbook has a read-only count, and cleaning them would be a separate, reviewed operator step.

## D296 — Import BLS 4.0 in full from a committed, reviewed extract; curated synonyms, no machine translation (2026-11-27)

The user decided on 2026-11-27 to import the Bundeslebensmittelschlüssel fully, with curated aliases and no machine translation. OFF at scale (G3) is deferred. Only about 130 production foods have a German name today.

**Licence.** BLS 4.0 is published under **CC BY 4.0** (Creative Commons Namensnennung 4.0 International). The Max Rubner-Institut must be named as publisher ([blsdb.de/download](https://blsdb.de/download), [OpenAgrar](https://www.openagrar.de/receive/openagrar_mods_00112643), both from search snippets: the session could open neither page). The FAQ names app and software development as a use ([blsdb.de/faq](https://blsdb.de/faq), search). CC BY 4.0 allows commercial use, storage, adaptation and redistribution, including serving the data through our API and showing it in the app. It needs credit, a licence link and a note that we changed the data (CC BY 4.0 §3(a)), "in any reasonable manner" for the medium. Nothing blocks our use. The user confirmed the terms on the download page on 2026-11-27 (the file needs no registration): "Die Daten des Bundeslebensmittelschlüssels (BLS) stehen als Open Data zur freien Verfügung. Die Nutzung ist unter der Lizenz CC BY 4.0 (Creative Commons Namensnennung 4.0 International) gestattet. Bei Verwendung ist das Max Rubner-Institut als Herausgeber zu nennen." Citation, verbatim from that page: **Max Rubner-Institut (2025): Bundeslebensmittelschlüssel (BLS), Version 4.0 — Deutsche Nährstoffdatenbank. Karlsruhe. DOI: 10.25826/Data20251217-134202-0**. Where it appears:
- **Per food:** `food_sources.attribution` carries the exact citation above (`transform.BLS_ATTRIBUTION`), with `license_identifier` `CC-BY-4.0` and `source_url` `https://doi.org/10.25826/Data20251217-134202-0`, served as `sources[].attribution`. The attribution is part of each food's checksum, so the change ships together with the CSV. Without the CSV the three staples keep the version `staples2`, and a new checksum on the same version would be a `conflict`.
- **The site's licences/legal page (#252) and the app's About/licences screen:** DE: "Enthält Daten aus dem Bundeslebensmittelschlüssel (BLS), Version 4.0, Max Rubner-Institut (2025), Karlsruhe, DOI 10.25826/Data20251217-134202-0, lizenziert unter CC BY 4.0 (https://creativecommons.org/licenses/by/4.0/deed.de). RYFT hat eine Auswahl der Nährstoffe in eigene Einheiten umgerechnet, Suchbegriffe ergänzt und Lebensmittel ausgelassen, die ein kuratiertes Grundnahrungsmittel doppeln." EN: "Contains data from the German Nutrient Database Bundeslebensmittelschlüssel (BLS), Version 4.0, Max Rubner-Institut (2025), Karlsruhe, DOI 10.25826/Data20251217-134202-0, licensed under CC BY 4.0 (https://creativecommons.org/licenses/by/4.0/). RYFT converted a selection of nutrients to its units, added search terms and left out foods that duplicate a curated staple."
- **The repository:** `scripts/etl/data/README.md`.

**Source of the data.** The job does not download BLS. `scripts/etl/bls_convert.py` (stdlib only, a streaming xlsx reader) turns the official `BLS_4_0_Daten_2025_DE.xlsx` into `scripts/etl/data/bls_4_0.csv`: code, German name, English name, and our registry nutrients in our units. It also writes `bls_4_0.manifest.json`: the source sha256, the header → component → unit mapping, unparsed cells and counts. Both are committed after review. Why: the download page's layout and links are unknown to us, and a committed extract gives a reviewable diff, deterministic input and stable IDs. The image needs no new dependency, no DuckDB and no network for BLS. The converter fails closed. It exits without output on unknown units, missing macros, name columns that don't look like code/German/English, or unparsable numbers in required components, and it lists what it found. The session that built this could download neither the file nor its documentation, so the layout comes from documentation snippets (columns 1–3: code, German and English name; three columns per component: value per 100 g, origin, reference; EuroFIR-style codes such as ENERCC, PROT625, FAT, CHO).

**Import.** Provider `bls`, external ID = the BLS code, food UUID uuid5(`bls:<code>`), so IDs are stable across reruns. `canonical_name` is the German name, with `de` and `en` names and `markets` `DE`. Nutrients are per 100 g edible portion. BLS gives no density or volume basis that we found, so no BLS food has a per-100-ml basis. The categories come from `classify` with the BLS main group (the code's first letter) as a hint. They are discovery only and carry no `ryft_nutrition` scoring profile, the same as OFF, because the BLS names give no single-ingredient evidence we have reviewed. `food_form` comes from a German state word in the name (`roh`, `gekocht`, `gegart`, `gebraten`, `gebacken`, `getrocknet`, `tiefgefroren`). BLS foods get no `canonical_group_key`, so the forms never move a row in the ranking. Version: `py-etl4:bls_4_0:staples<v>:<sha256 of CSV, curation, staples and BLS_TRANSFORM_VERSION>`. Changed inputs give `updated`, never `conflict`, and a rerun gives `unchanged`. Without the CSV (or with `--no-bls-csv`), `--source bls` imports the 3 staples under `py-etl4:bls_4_0:staples2`. Since the data commit's attribution change that gives 3 `conflict` over the old rows, and `--write` refuses when the catalog holds a full import before any source runs (`refuse_staples_over_full_bls`, a read-only check for any `bls` source outside the curated staples, so it holds under any later version), so it never replaces the staples' CSV nutrients with the curated subset.

**Staples and duplicates.** The curated BLS staples (M111300, M111200, M713100) keep their names, aliases, portions, group, form and density. Their nutrients now come from the CSV, and the dry run reports `staple_nutrient_drift`. A BLS food that is the same food as a curated USDA staple (a *twin*, e.g. "Möhre, roh" next to the staple Karotte) is listed in `scripts/etl/bls_curation.v1.json` → `twins`, with its expected German name as a guard. It is **not imported**, so a German query shows the staple once. On a name mismatch it imports as a normal food (`twin_mismatch`). The code PR shipped the list empty because nobody had seen the file yet; the data commit fills it (below). The dry run proposes `twin_candidates` (the first name segment equals a staple's German name or alias). They are reviewed with the data commit, before the first write. The merge never retires rows, so a twin added after a write stays visible (`stale_twins` in the dry run) until it is retired by hand.

**Aliases.** `bls_curation.v1.json` → `synonyms`: 40 curated DACH synonym groups (Möhre/Karotte/Mohrrübe/Rüebli, Speisequark/Quark/Topfen, Brötchen/Semmel/Schrippe/Weckle, Sahne/Rahm/Obers, Blumenkohl/Karfiol, Tomate/Paradeiser, Aprikose/Marille, Hackfleisch/Gehacktes/Faschiertes, Porree/Lauch, Rotkohl/Rotkraut/Blaukraut, Rote Bete/Rote Rübe, Feldsalat/Rapunzel/Nüsslisalat, Frikadelle/Bulette/Fleischpflanzerl, …). Each is applied case-sensitively to whole words of the BLS German name, with at most 6 aliases per food. Case sensitivity keeps German nouns apart from adjectives ("Paprika, orange" gets no "Apfelsine"), and whole words keep compounds such as "Lauchzwiebel" and "Sauerrahm" out. This is substitution, not translation. Pairs we weren't sure of were left out: Pflaume/Zwetschge, Pfannkuchen/Eierkuchen, Krapfen/Berliner, Paprika/Peperoni, Champignon/Egerling.

**Portions.** None for BLS foods: they get `reference_portion` (100 g) and the app's g/ml input. We don't link BLS foods to USDA portion sets: there is no reviewed crosswalk, and those sets are US sizes. Twins are skipped, so the staple's curated portions serve that food. The three BLS staples keep theirs.

**Ranking (migration 0061).** For `de`, BLS German names reach match 7 (exact), 6 (prefix) or 4 (text). SR Legacy rows have only English names and reach a German query only through the D283 alternate term (tier 2), so BLS ranks above SR Legacy ("Linsen" → "Linsen, getrocknet" before "Lentils, raw"). Staples keep tiers 10/9 through promoted groups ("Apfel", "Gurke", "Karotte"). One gap needed a change: a BLS row whose German name equals the query and a staple whose alias equals it both land in tier 7, and the tie-break read `preferred_market` first (BLS `DE`, USDA none), so BLS won ("Möhre"). 0061 replaces `search_foods_v2` with `c.is_canonical_staple DESC` right after `c.match DESC`. The signature is unchanged, so older API binaries keep working. For `en`, BLS English names and SR Legacy compete as equals. On a tie, a caller in market DE gets BLS first, and others get language, quality, completeness and similarity order. D283 and D284 are otherwise unchanged.

**Size.** About 7,140 foods × (1 food, 1 source, ~2.1 names, ~30 nutrient values, 1 classification) ≈ 250k rows. That is ~30–45 MB with indexes (the research note's per-row sizes), against the 8 GB of the Pro plan. The job reads a ~1.5–2.5 MB CSV and uses no DuckDB for BLS, so the 4 GiB job and the 768 MB DuckDB cap (D287) are untouched. The offline converter streams the sheet. A CI test parses a full-size synthetic sheet (7,140 × 418) and asserts peak RSS under 512 MiB, with `RLIMIT_AS` 1 GiB on Linux.

**Not done (code PR).** The extract itself: the session could not download the file. There is no English-name crosswalk to SR Legacy and no scoring profile for BLS foods. Both are follow-ups. Migrations 0061–0063 are taken (0062/0063 below), so the no-watch recovery implementation (D291–D295) starts at 0064.

**The data commit (2026-11-27).** The user downloaded `BLS_4_0_Daten_2025_DE.xlsx` from blsdb.de, with no registration (14,093,078 bytes, sha256 `524bbefe25b691f5cb3de7a9f3e27fa2967aebfeabf217d99414ba7806e78c60`; one sheet, header in row 1, columns `BLS Code`, `Lebensmittelbezeichnung`, `Food name`). The layout matched the documentation, but three of our guesses about it were wrong. The converter now follows the file, and each fix has a test:
- **Markers.** Value cells hold `TR`, `<LOD`, `<LOQ`, `<LOD or <LOQ` or `-` (23 protein and 26 fat cells among them, so the converter failed closed). Each marker's data-origin cell says what it means: `TR` comes with "Spuren", the limit markers with "Analyse"/"Literatur"/"Nährstoffdatenbank"/"Labelangabe", and `-` with origin `-`. So the trace and limit markers are stored as **0**, as a measured trace would be, and `-` is **unknown**. Afterwards a measured 0 and "below the limit" look the same; the manifest's per-component counts are the only record. Only the exact spellings count: any other text in a required component still stops the run. The manifest counts the markers per component, and `converter_version` is 2. Three additives have `-` as fat (R172000 glutamate, R411000, R421300), so the ETL rejects them as `missing_or_invalid_macro`.
- **Codes.** 772 foods have a capital letter in position 3 or 4 (`M5B1600` Gorgonzola, `P2A3000` Rotwein trocken, `M1A5200` lactose-free UHT milk, `U57B100`). The pattern `[A-Z][0-9]{6}` skipped them as non-food rows. The new pattern is `[A-Z][0-9][0-9A-Z]{2}[0-9]{3}`, in the converter, in `transform.BLS_ID` and in `nutrition_bls_attribution`. Migration **0062** swaps that constraint in `NOT VALID` in one ALTER, so the check never lapses, and **0063** validates it. They are two files because the runner wraps each file in one transaction, the same split as 0055/0056. The new pattern is a superset of the old one, so every existing row passes.
- **EPA/DHA.** The headers are `F20:5CN3` and `F22:6CN3` (g/100g). The header-code pattern now accepts a colon inside a code. There is no selenium, trans-fat or caffeine column in BLS 4.0.

Result: 7,140 foods, 0 skipped rows, 33 components, 0 unparsed cells, a 1.58 MB CSV that passes the `bytes` character policy. **Twins** (20), filled only where the BLS food and the staple are clearly the same food in the same state. Review found that the first candidate rule (the first comma segment) missed most of them, because BLS 4.0 writes the state after a space ("Banane roh"). `twin_keys` now also compares the whole name, the name without state words and that without spaces. The candidates were then checked against the CSV by hand, and five twins whose names differ from the staple (Karotte/Möhre, Speisezwiebel, Gemüsepaprika rot, Rapsöl/Rüböl, Kartoffel geschält) were found by search:
- `B111000` Weizenvollkornbrot → 172690; `C133000` Hafer Flocken → 173904 (rolled oats, dry)
- `C352000` Reis poliert, roh → 169756; `C352032` Reis poliert, gekocht → 169757 (9.8 mg sodium, so unsalted, as the staple is)
- `E111100` Hühnerei roh → 171287; `E111132` Hühnerei gekocht → 173424
- `F110100` Apfel roh → 171688; `F110600` Apfelsaft → 173933 (vitamin C 0, as the staple's "no added ascorbic acid" says); `F502100` Avocado roh → 171705; `F503100` Banane roh → 173944
- `G480100` Speisezwiebel roh → 170000; `G520100` Gurke roh → 168409; `G543100` Gemüsepaprika rot, roh → 170108; `G561100` Tomate roh → 170457; `G620100` Karotte/Möhre, roh → 170393
- `K110132` Kartoffel geschält, gekocht → 170440 (2.6 mg sodium; the staple is boiled without skin and salt)
- `Q120000` Olivenöl → 171413; `Q180000` Rapsöl/Rüböl → 172336
- `V416100` Hähnchen Brustfilet, roh and `V4A6100` Hähnchen Brust, ohne Haut, roh → 171077 (two BLS rows for the same raw breast meat)

Not twins, and they stay separate foods:
- `B101000` Vollkornbrot: in Germany usually a rye–wheat bread, while the staple is whole-wheat.
- `X820162` Reis gekocht: a dish, salted (101 mg sodium).
- `V416162` Hähnchen Brustfilet, gebraten ohne Fett (Ofen): close to the roasted staple 171477, but not clearly the same preparation.
- The plain yoghurts (`Joghurt mind. 3,5 % Fett` appears in several rows, and none is clearly the staple's plain whole-milk yoghurt).
- Every other state (dried, cooked, baked, frozen) and every dish (X/Y codes).

The dry run without a database gives processed 7,140, accepted 7,026, skipped 20, rejected 94, `aliases_added` 1,554, no staple drift and no staple missing. The X and Y codes (dishes, about 2,000) have no `BLS_MAIN_GROUPS` hint, so they are classified from the name alone. That was already so before this commit.

**The 91 `atwater_deviation` rejects** are kept for now. The rule (4/4/9 kcal per g, ±30 %, exceptions for alcohol and ≥ 15 g fibre) is the ETL's shared quality gate. BLS energy follows Regulation (EU) 1169/2011: fibre at 2 kcal/g, organic acids at 3 and polyols at 2.4. So the rule rejects kale (9 forms), raspberries, currants, celeriac, artichoke, shallots, oyster mushrooms, rhubarb, plain coffee and tea (1 kcal against 0), and also acids, polyols and sweeteners. Proposed follow-up, a BLS-only check: 4P + 4C + 9F + 2·fibre + 7·alcohol, ±30 % with a 5 kcal floor. By hand that accepts kale, raspberries and coffee, and keeps lemon concentrate and polyols out. It changes a quality rule, so it isn't part of the data commit. Rejected rows are never written, so the follow-up adds them as `inserted`.

## D291 — Recovery without a watch: three tiers, the wearable wins, a check-in is the fallback (2026-11-26; contract only)

The brief reserved D290–D294; the legal PR #252 already takes D290, so this work uses **D291–D295**.

- **Context:** a user who does not wear a watch at night has no `DailyScore.recovery` (no overnight HRV or
  resting heart rate) and today gets nothing in its place. The product spec proposes a morning check-in and
  session RPE. Contract: `docs/API.md` → Recovery without a watch. Implementation outline:
  `docs/work/2026-11-26-no-watch-recovery/implementation.md`.
- **Decision:**
  1. **One rule, the wearable night:** the night ending on the day has asleep stages (not `in_bed` only) or HRV
     readings in the sleep window, **and** `DailyScore.recovery` is not null. Recovery alone is not enough: it is
     computed from resting heart rate too (`scoring/compute_steps.go`), which a watch worn only by day writes
     every day (review #1). The tiers, `needs_checkin`, `superseded` and the readiness path all use this rule.
  2. **Tiers** (`RecoveryStatus.confidence`, closed): `high` = a wearable night; `medium` = a check-in and wearable
     heart rate in at least 8 distinct hours of the day before (the "day watch"); `low` = a check-in only;
     `null` = nothing. 8 hours is a RYFT heuristic.
  3. **Precedence:** wearable night > check-in > nothing, per wake day. A later sync that brings a wearable night
     **supersedes** the check-in: it stays stored (`superseded: true`, still in the history and the export) and
     every consumer (status, briefing, periodization) uses the wearable. Deleting the wearable data makes the
     check-in current again. Never averaged: a subjective score next to a measured one would read as a second
     measurement.
  4. **`needs_checkin`:** 04:00 local or later, no wearable night, no check-in yet, and the flag on. The sync
     carries no `was_user_entered` on sleep segments, so a night typed into Apple Health with asleep stages
     counts as measured (review #2; decided 2026-11-27: kept so, no sync field for now).
  5. **Routes, mapped to what exists** (the spec named `/api/v1/…` and other paths): `/v1/recovery/checkins/{date}`
     (`PUT` upsert, `GET`, `DELETE`) and `GET /v1/recovery/checkins?from&to` with the `/v1/days` range rules;
     `{date}` is the wake day, as every day in v1.
  6. **`GET /v1/recovery/status` next to `CoachingBriefing.recovery` (a deviation):** the briefing needs the
     Nutrition-to-Recovery profile (`store/n2r_guidance.go`: no profile, no briefing), so it reaches only the
     protected pilot. The no-watch user is mostly not in it. The same `RecoveryStatus` object therefore has its
     own route, and the briefing embeds it.
  7. **Suggested bed and wake times are a pre-fill** of the check-in form (median of the last 7 days' check-ins,
     at least 3; else the N2R `expected_bedtime` and 8 h later; else none), never advice; the Sleep Planner stays
     the recommendation.
- **Rejected:** writing a check-in score into `DailyScore.recovery`: it would change what an existing v1 field
  means and mix a subjective estimate into the measured trend and baselines.
- **Decided by the user, 2026-11-27** (the open questions in `docs/work/…/implementation.md`):
  - **The Today ring shows the check-in score**, visibly marked as estimated. The app fills the ring from
    `RecoveryStatus.recovery_score` while `source` is `checkin` and labels it from `source` and `confidence`;
    `DailyScore.recovery`/`readiness` stay wearable-only (so the rejection above stands), and trends, baselines
    and insights never contain a check-in.
  - **Sleep-only trackers, no special case** (conservative default): the one rule applies, so a night with asleep
    stages but no recovery (no heart rate, no HRV) is not a wearable night, its user is asked, and the check-in is
    scored on the reported times; measured sleep is not blended into a check-in. (The question was written before
    review #1 made recovery part of the rule; under the rule no measured-sleep user is left without an estimate.)
  - **Hand-typed sleep** (conservative default): counts as measured, as the sync cannot tell; no additive sync
    field in this work. Adding one is its own contract change with the app.
  - **Apple's workout effort score** (conservative default): not read; `session_rpe` is only the rating given in
    RYFT (Apple's score is its own construct, and a second source would need its own field and calibration).
  - **Rollout** (conservative default): allow-listed testers only, not before a published privacy version names
    the check-in; no percentage rollout, neither to the beta at large nor to the Nutrition pilot as a whole,
    without a new decision.

## D292 — The check-in score: a hybrid of wellness, duration, regularity and N2R, every constant versioned (2026-11-26; contract only)

- **Decision:** a pure function in `internal/scoring` with calibration tests, computed when a check-in is saved,
  carrying the scoring `ModelVersion`; the implementation bumps it (the next `2026.11.N`, a `changelog.json` entry,
  `affects: []` since no trend metric moves) and a newer model rescores stored check-ins. Constants:
  - `wellness_absolute = (0.65·quality + 0.35·freshness − 1) / 9 · 100` (1 → 0, 10 → 100).
  - Personal blend from **5 check-ins in the 14 days before**: `z = (absolute − mean) / max(SD, 6)`,
    `personal = clamp(50 + 25·z)`, `wellness = 0.7·absolute + 0.3·personal`.
  - `duration`: plateau 100 from `L` to `L + 120` min, linear to 40 at 300 min, 40 below; above the plateau
    −10 per hour, floor 75. `L = 450`, or `sleep_base_min` clamped to 360–600 when it is learned or manual.
  - `regularity`: midpoint vs the circular mean of up to 7 prior nights (at least 3; wearable night first),
    100 at ≤ 30 min, 50 at ≥ 120 min, linear.
  - `recovery_score = 0.50·wellness + 0.30·duration + 0.10·regularity + 0.10·n2r`, missing parts dropped and
    the weights renormalised, rounded, clamped 0–100.
  - `acute_drop`: `z ≤ −1.5`, or quality ≤ 4 and freshness ≤ 4.
- **Sources:** self-reported wellness as a training-response monitor: Hooper & Mackinnon (1995, Sports Med 20:321)
  and Saw, Main & Gastin (2016, Br J Sports Med 50:281), who find subjective measures track training stress at
  least as well as common objective ones. **Every number above is a RYFT heuristic:** the 65/35 split, the 70/30
  blend, the SD floor, the 50 + 25·z mapping, the duration curve, the regularity band and the 50/30/10/10 weights
  come from the product spec, not from a study, and are named as such in `docs/SCORING.md` when they ship.
- **Where it deviates from the spec, and why:** the spec's `0.65·quality + 0.35·freshness` "scaled to 0–100" is
  fixed as `(x − 1)/9` so 1 is 0 and 10 is 100; its duration band "100 in 7.5–9 h, decay above 9.5 h" left
  9–9.5 h undefined, now 100 (plateau `L` to `L + 120`); "gentle decay" is −10 per hour; the z mapping
  `50 + 25·z` is new (the spec gave none); a missing part is renormalised rather than counted as 0 (most
  no-watch users have no N2R and no regularity in their first week, and a 0 would punish that); `soreness` is
  stored and shown and adds a readiness reason but does not move the score (the spec gave it no weight; a
  weight without data to calibrate it would be invented). **Decided by the user, 2026-11-27:** soreness is
  recorded with zero weight, captured for a later calibration: it moves neither the score, `acute_drop` nor the
  readiness state, and only adds `soreness_reported`. `docs/SCORING.md` says so when it ships.
- **Pinned cases:** 5 h, quality and freshness 3, no history → 29; 8 h, 9 and 9 → 93; 14 days of check-ins
  at 6 and 6 (absolute 55.6, SD 0 → floored to 6), then 5 and 5 (44.4) → `z` −1.85, `personal` 3.7,
  `wellness` 32, `acute_drop` by `z` alone; 4 check-ins in 14 days → no personal part.

## D293 — Session RPE on the workout id, mapped onto the TRIMP scale; a check-in's bedtime retroactively feeds N2R (2026-11-26; contract only)

- **Session RPE (Foster et al. 2001, J Strength Cond Res 15:109):** `PUT /v1/workouts/{id}/rpe`, 1–10 in halves,
  stored per workout id; `Workout.session_rpe` and `session_rpe_load` (minutes × RPE, arbitrary units).
  - **Why the workout, not the Train or sync bodies (a deviation):** `PUT /v1/sessions/{id}` and
    `POST /v1/sessions/{id}/complete` decode strictly and are queued writes, so a new field sent to a server
    that doesn't know it is a `400` and today's builds drop such a write; `POST /v1/sync` is the HealthKit
    mirror, and the rating is the user's input in RYFT. The workout route covers both kinds of manual workout:
    a HealthKit workout entered by hand (`was_user_entered`) and a Train session (`Session.workout_id`, its
    `ryft-session` workout when no HealthKit one matched).
  - **Load:** the coaching load (`energy.Load`: acute 7 d, chronic 28 d, ACWR, TSB) counts a rated workout with
    neither usable heart rate (no TRIMP) nor power (no TSS) as Banister's TRIMP with `r = session_rpe / 10` in
    place of the heart-rate-reserve fraction: `minutes × r × a × e^(b·r)`, with `energy.Workout`'s constants
    for the user's sex (0.64/1.92 male, 0.86/1.67 female, 0.75/1.795 otherwise). Measured load wins. Reading
    RPE × 10 as the reserve percentage is a RYFT heuristic. The spec's "duration × RPE, mapped onto the
    internal scale" is kept as `session_rpe_load` (AU) for display. A flat factor was rejected (review #4):
    TRIMP per AU is `0.075·e^(0.1795·RPE)` with the default constants, 0.13 at RPE 3 and 0.32 at 8, so one
    factor overstates easy sessions up to 2.3×. So 60 min at RPE 8 = 480 AU → 151 (unspecified sex),
    143 (male), 157 (female).
  - **Day strain stays HR-based** (`DailyScore.strain`, `WorkoutDetail.trimp`): putting reported effort into the
    0–21 strain and its sleep-need top-up moves stored numbers for every user and needs its own calibration.
    **Decided by the user, 2026-11-27:** session RPE does not feed day strain; it feeds acute and chronic load,
    ACWR and TSB only, as drafted.
- **Retroactive N2R:** the N2R bedtime precedence becomes the measured sleep start (`daily_scores.sleep_start`
  of the next day, as `nutritionBedtimes` reads it) > the next morning's check-in `bedtime` > `expected_bedtime`.
  `N2RScore.bedtime_source` (`expected`/`wearable`/`checkin`; absent when `bedtime` is null) says which.
  **Explicit, and live rather than stored** (review #5): the N2R the app reads (`yesterday_n2r`, the Nutrition
  daily summaries via `addN2RDays`) is computed on read from `nutritionBedtimes`, so the check-in bedtime as a
  fallback there changes D − 1's alcohol, caffeine and late-meal penalties as soon as the check-in is saved or
  deleted. The stored night record (`daily_biometric_baselines.n2r_score_breakdown`) is written only by the tick
  and only for nights with overnight biometrics, i.e. wearable nights, where the measured bedtime wins anyway.
  So it never needs the check-in bedtime, and no recompute job or event is added. The check-in path's
  confounders are taken from the live D − 1 N2R, not from that record. What makes it explicit: `bedtime_source`
  on the N2R and `n2r_bedtime_applied` on the check-in. The N2R formula and `n2rVersion` do not change; only an
  input does.

## D294 — Readiness without overnight HRV: reported state names, no diagnosis (2026-11-26; contract only)

- **Decision:** `CoachingBriefing.readiness` uses a current check-in where the HRV path yields `UNKNOWN` (no
  overnight HRV, or not enough for its baseline, `availability.go`), after the availability guardrail, and only
  with a coaching plan, as today. No `acute_drop` → `OPTIMAL`. `acute_drop` with a confounder
  of the evening before → `ACUTE_LIFESTYLE_SUPPRESSION` (the existing value; reasons the confounders, then
  `checkin_below_usual` or `checkin_low_quality_and_freshness`). `acute_drop` without one → the new
  **`LOW_RECOVERY_UNEXPLAINED`**, which `periodization.Plan` treats like the HRV path's unexplained drop
  (deficit suspended, carbohydrate floor 4.5 g/kg). `soreness` adds `soreness_reported`.
- **Confounders:** the N2R tags the HRV path already uses (`alcohol_above_035gkg`, `caffeine_bed_high`,
  `late_satfat_meal`, from the live D − 1 N2R with the reported bedtime, D293) **and, a deviation, the journal of the day before**
  (`alcohol`/`alcohol_drinks`, `caffeine_after_2pm` or `last_caffeine` within 8 h of the reported bedtime,
  `late_meal` → `journal_alcohol`, `journal_late_caffeine`, `journal_late_meal`): most no-watch users are not in
  the N2R pilot but can keep the journal. **Decided by the user, 2026-11-27:** `sick`, `travel` and `work_stress`
  of the day before are explanations too (`journal_sick`, `journal_travel`, `journal_work_stress`), so a drop
  with one of them is `ACUTE_LIFESTYLE_SUPPRESSION`, not `LOW_RECOVERY_UNEXPLAINED`. A judgement call on top:
  with `journal_sick` the plan stays protective (no deficit, the 4.5 g/kg carbohydrate floor), because
  `ACUTE_LIFESTYLE_SUPPRESSION` alone keeps a fat-loss deficit (`periodization/plan.go` suspends it only for
  the unexplained state) and a deficit while ill is the riskier default. These three apply to the check-in path
  only; the HRV path's confounders do not change (that would move what `AUTONOMIC_FATIGUE` means today).
- **Names:** no diagnostic label. `AUTONOMIC_FATIGUE` claims a nervous-system cause that a questionnaire cannot
  show, so the check-in path never emits it; the new name says what was observed (low, unexplained) and nothing
  about why. App copy for both check-in states repeats what the user reported and names no physiological cause.
  `AUTONOMIC_FATIGUE` stays on the HRV path (v1 renames nothing).
- **The neutral name, decided by the user 2026-11-27; the form is ours:** a new field
  `CoachingBriefing.readiness_display`, always present from the implementation PR on (not behind the flag; it
  carries no check-in data). It equals `readiness`, except that `AUTONOMIC_FATIGUE` is displayed as
  `LOW_RECOVERY_UNEXPLAINED`, the same observation the check-in path names. `readiness` keeps its value set, so
  the pilot app keeps decoding and branching on `AUTONOMIC_FATIGUE`, and the plan logic keeps reading
  `readiness`. The app keys copy on `readiness_display` and falls back to `readiness` when it is absent.
  - **Rejected:** emitting a new state in place of `AUTONOMIC_FATIGUE` (behind the flag or a negotiation header):
    an existing build would read it as `UNKNOWN` and lose the protective message, a negotiation header is a new
    mechanism for one value, and the flag would tie an HRV-path name to the check-in feature. An alias inside
    `readiness_reasons`: reasons are evidence, not the state's name, and copy keyed on them would be fragile.
- **Compatibility:** `readiness` was never declared closed; the contract now says to read an unknown value as
  `UNKNOWN`. `CoachingBriefing` is not in the Swift mirror; the pilot app is the only reader.

## D295 — The check-in's consent, flag, deletion, export and privacy text (2026-11-26; contract only)

- **Consent:** the check-in and the session RPE are health data (Art. 9 GDPR: perceived sleep, freshness,
  soreness). Both writes need consent to the policy in force (`403 consent_required`, `warn` acting as `on`, as
  for Nutrition writes); the reads and deletes do not, so a user who withdrew can still see and erase.
- **Flag:** `recovery.checkin`, enabled at 0 % (testers by the allow-list; decided 2026-11-27 as the rollout:
  allow-listed testers only, after the privacy version, no percentage without a new decision; D291). Off: the two writes and the status
  route answer `404` without a `code` (what an older server answers too, so the app has one rule: hide the
  feature, never drop local data), and the briefing's `recovery` is `null`. Reads and deletes keep working.
  It is a **kill switch**: stored check-ins and ratings count nowhere while it is off (readiness, load, the N2R
  bedtime), and turning it off deletes nothing. No new error `code`.
- **Deletion and export:** `DELETE /v1/me` deletes check-ins and ratings with the account; a HealthKit deletion of
  a workout deletes its rating; the account merge moves both; `GET /v1/recovery/checkins` (≤ 400 days a call)
  feeds the app's export, and the workout export carries `session_rpe` already.
- **Examples as `http` blocks** until the model types exist (as for Connections, D257): the doc test ties every
  `json` block to a Go type, and this PR adds no Go. The implementation PR turns them into typed `json` blocks.
- **Privacy:** the policy in force (2026-10-26) and #252's draft 2026-11-26 do not name subjective sleep times,
  ratings, soreness or session RPE, and #252 defers N2R and coaching to a later version. The sentences #252
  needs, and what waits for the N2R version, are in `docs/work/2026-11-26-no-watch-recovery/implementation.md`
  → Privacy. The feature stays dark until a published version names it.

## D298 — The check-in score's open details: which drop reason wins, and how the numbers are computed (2026-11-27)

- **Context:** implementing D292–D294 (`internal/scoring/checkin.go`, `internal/energy`, `internal/periodization/checkin.go`)
  left details the contract does not fix. None changes a pinned case of `docs/API.md` or D292.
- **Decision:**
  1. **Both drop rules hold → `checkin_below_usual`.** A check-in can be both 1.5 SD below the user's usual and
     rated ≤ 4 twice. One reason is emitted (the contract's table names one), and the personal comparison wins:
     it is what `acute_drop` is about ("well below the user's usual"), and for a user whose ratings are always
     low it is the one that says something; the absolute rule is the fallback for the first weeks, when there is
     no `z`. Copy for both says what the user reported, so neither choice claims more than the other.
  2. **The score uses the unrounded parts**; the components are reported rounded. The pinned cases (29, 93, 32,
     77, 31) come out the same either way; unrounded avoids double rounding.
  3. **Personal SD is the sample SD (n − 1)** of the prior absolutes, recomputed from their quality and freshness
     (the stored component is rounded: 14 × 6/6 then 5/5 gives the pinned `z` −1.85 only unrounded), then floored
     at 6. The mean and SD exclude the day itself.
  4. **`sleep_duration_min` truncates** to whole minutes (`wake − bed`), as "in whole minutes" reads.
  5. **Regularity without a mean direction is `null`:** prior midpoints that cancel out on the clock (e.g. 00:00,
     06:00, 12:00, 18:00) have no circular mean; the part is left out rather than scored against noise. Only the
     newest 7 midpoints count (the caller passes them newest first).
  6. **Late caffeine:** `last_caffeine` counts when it is at most 8 h before the reported bedtime, the boundary
     included, and also when it is after the bedtime (a report that late is late caffeine).
  7. **`confounders` are `[]` without `acute_drop`** (`periodization.CheckinConfounders` takes the drop), so the
     stored check-in and the readiness reasons cannot disagree.
  8. **sRPE load takes the workout's moving time** (`Workout.Seconds()`, as the heart-rate TRIMP does) and a
     rating outside 1–10 counts as none; heart rate counts as usable only with a reserve (resting and max heart
     rate known), as on the heart-rate path, so a workout with `avg_hr` but no resting heart rate takes the
     rating.
- **Rejected:** emitting both drop reasons (the contract's table and the app's copy key on one).

## D299 — The no-watch recovery implementation: the details the contract leaves to the store and the routes (2026-11-27)

- **Context:** the implementation of D291–D295 and D298 (`internal/store/recovery.go`, `cmd/api/recovery.go`). None of this
  changes a sentence of `docs/API.md`.
- **Decision:**
  1. **The score is injected into the store.** `internal/scoring` imports `internal/store`, so the store cannot call
     `scoring.CheckinScore`. It gathers the facts (`CheckinFacts`: the report, the sleep base, the prior ratings and
     nights, yesterday's N2R and tags, the journal of the day before) and takes a `CheckinScorer`; the api passes
     `scoreCheckin`. One transaction holds the upsert and the rescoring of the later check-ins within 14 days
     (`lockCheckin`, advisory class 7419010). The store's tests use a stand-in scorer; the real numbers (29, 93, 77,
     the z blend, 62 with regularity) are pinned through the api.
  2. **`wearableNightSQL` is the contract's rule:** the day's `daily_scores.recovery` is not null, and the night has
     asleep stages or an overnight HRV. The stages are `sleep_segments` of stage `asleep`, `core`, `deep` or `rem`
     ending in scoring's night window of the day (local 20:00 before to 13:00, `scoring.NightWindow`); an `inbed`-only
     night has none. `daily_scores.sleep_has_stages` (core, deep or rem when it was scored) and `hrv_ms` (the stored
     sleep-window HRV) answer first, so the `sleep_segments` lookup (index `sleep_user_end`) runs only for a day that has
     a recovery and neither, such as the older Garmin firmware that writes `asleep` alone. The one rule is a SQL
     fragment used by the range read, the status, the readiness states and the regularity's nights.
  3. **Confounders are those of the save.** They are computed from the live D − 1 N2R (with the check-in's bedtime) and
     the journal of the day before when the check-in is saved or rescored, and stored; the briefing reads the stored
     ones. A meal logged afterwards moves D − 1's N2R at once but the check-in's confounders at the next rescore (a
     later check-in, a recompute, a model bump).
  4. **Suggestions** take the check-ins of the 7 days **before** today (`today − 7 … today − 1`, at least 3); medians
     are taken across midnight (the clock shifted by 12 h), over each check-in's own clock (`tz_offset_sec`).
  5. **The flag is a kill switch for counting, not for showing.** While it is off the status, the readiness path, the
     load, the N2R bedtime and `n2r_bedtime_applied` ignore check-ins and ratings; `Workout.session_rpe` and the check-in
     reads still show what is stored (the owner's access, as for the DELETEs). `GET /v1/workouts` and the day read
     `RatedWorkoutsBetween`; scoring reads `VisibleWorkoutsBetween`, which has no rating (its role cannot read the value).
     A check-in's bedtime goes into N2R only: not into the nutrition diary's meal-timing score, and not into a stored
     N2R night (`refreshN2RNight` reads its history with the flag off), which would outlive the kill switch.
  6. **Required fields:** `tz_offset_sec` and `soreness` are pointers in `RecoveryCheckinPut` and `session_rpe` in
     `WorkoutRPEPut`, so a missing one is a `422` and not a silent 0 or false. A malformed `{id}` is `400` as in
     `GET /v1/workouts/{id}`.
  7. **A model bump** rescores stored check-ins at the next `POST /v1/recompute` of the account
     (`RescoreStaleCheckins`; best effort, never fails the recompute), and any `PUT`/`DELETE` rescores the later ones.
  8. **Migration 0065 is corrected before it ships:** the foreign key to `workouts(id)` cannot exist (the key of
     `workouts` has been `(user_id, id)` since 0007), so it is `(user_id, workout_id) REFERENCES workouts (user_id, id)
     ON DELETE CASCADE ON UPDATE CASCADE`. That also keeps a rating its workout's owner's in the database, and the
     merge's `UPDATE workouts SET user_id` carries the rating with it. The grants end up as follows. `ryft_ingest`
     (the fold): `SELECT (user_id, workout_id, updated_at)` and `UPDATE (workout_id, updated_at)`, no `DELETE` (a dropped
     copy's rating goes with its workout through the foreign key, as the owner), never the value. `ryft_scoring`:
     `SELECT (user_id, workout_id)` and `UPDATE (workout_id, updated_at)` on `workout_ratings`, and
     `UPDATE (start_at, end_at)` on `workouts` (per column, not per row: the statement is limited to source
     `ryft-session`). `ryft_api` has the table.
  9. **A rating follows its session.** A Train session's own workout whose times are edited is **updated in place**
     (`EnsureSessionWorkout`; its load columns start over and the day's pass scores it again, as for a new row),
     where it used to be deleted and inserted under the same id, so the cascade no longer drops the rating. When
     scoring attaches a session to another workout, `ReleaseSessionWorkouts` moves the rating **from the workout the
     session had before this pass** (`sessions.workout_id` as read at its start, passed in as `previous`) and from its
     own workout, to the one chosen: own to HealthKit, HealthKit to HealthKit, HealthKit back to own. A target that has
     a rating keeps it, and of two ratings for one target the previous workout's wins. The move and the releases run
     in one transaction.
- **Rejected:** a `scoring` grant to insert ratings (a service that derives numbers writing a user's input); keeping
  the confounders live in the briefing (the N2R history read would run per check-in on every briefing).

## D300 — The no-watch recovery's second pass: consent at the write, a recovery-free plan, one strength transaction, no times grant (2026-11-27)

- **Context:** a static adversarial review of #260 against `main` found six holes. All six were checked in the code,
  confirmed, and fixed with a test (`docs/work/2026-11-26-no-watch-recovery/review-codex.md`). This entry amends D299.
- **Decision:**
  1. **Consent is checked again at the write.** `PutCheckin` and `PutWorkoutRating` take the admitting consent grant
     and revalidate it in their transaction under the consent lock `RevokeConsent` takes (`lockApply` before
     `lockCheckin`), as the HealthKit sync does. A withdrawal committed in between answers `consent_required` and stores
     nothing.
  2. **A saved plan carries a recovery-free twin.** When a check-in changed the day's plan, `daily_energy_states.plan`
     also holds the plan as it would be with recovery off (`recovery_off`; jsonb, no schema change). Readers with the
     flag off and the stored N2R night restore it. The capture computes projection, the evaluation's history and calibration
     with the flag off. The evaluation's adherence and availability are measured against the plan the user was
     shown, which is the `recovery_off` one once the flag is off. So a check-in leaves no trace in any number stored
     after the flag goes off.
  3. **Reconcile keeps a rating.** When `wearables.Reconcile` drops a rated copy of a session, the kept copy takes its
     session RPE if it has none. Measured HR or power load still wins over the rating, and the rating counts once.
  4. **The day's strength pass is one transaction** (`Store.ApplySessionPass`): attachments, session loads, rating
     moves and releases, planned from the mapping read before the pass. A failure rolls it all back, and the retry starts
     from the same mapping. Rating moves follow chains of reassignments. A swap of two rated workouts leaves both
     ratings where they are.
  5. **Scoring has no grant on workout times** (amends D299 item 8). 0065 is changed in place (unmerged, applied
     nowhere): the `UPDATE (start_at, end_at)` column grant and its trigger are gone (the file revokes and drops them, so
     a rerun stays clean). `public.scoring_follow_session_times(user, workout)` is SECURITY DEFINER with
     `search_path = pg_catalog` and EXECUTE for `ryft_scoring` only. It takes no times: it reads them from the owner's
     completed session of that workout. `EnsureSessionWorkout` calls it.
  6. **The outermost log redactor covers the recovery paths** (`redactPrivatePath`, formerly `redactNutritionPath`):
     `/v1/recovery/checkins/{date}` and `/v1/workouts/{id}/rpe` log their pattern even when auth, the rate limit, App
     Attest, the beta gate or the mux rejects the request.
- **Rejected:** rebuilding a flag-off plan on every read (the stored plan is what was shown; a second copy is cheaper
  than replaying the day); a trigger that checks ownership on the times (it still lets the caller pick the times).

## D297 — The sync button reads `GET /v1/me/sync`: per-source status and "scores pending", no new route (2026-11-27; contract only)

- **Context:** the home screen gets a sync button (syncing, up to date < 30 min, stale ≥ 30 min, error; a long
  press lists Apple Health, Garmin and Suunto). The user's spec asked for `synced_at`, `sources`
  (`last_sync_utc`, `status` OK/PENDING/ERROR) and `data_freshness` (`UP_TO_DATE`/`SYNCING_CLOUD`/`STALE`), and
  for the button not to turn green before the scores, readiness, N2R and the briefing include the new data.
- **Where:** `GET /v1/me/sync` (D91), which already says what the server has and what it is doing with it
  (`last_sync_at`, `pending_days`, `expected_within_sec`), is behind a 10 s cache and passes the beta gate. A new
  `GET /v1/sync/status` would be a second answer to the same question. `GET /v1/me` is heavier (`samples_7d`,
  `account_hint`), uncached, and the Profile screen's. `POST /v1/sync` cannot say when scoring ends (below).
  So the route gains three fields: `sources`, `freshness`, `scores_pending_since`.
- **Names follow the contract, not the spec:** `synced_at` is the existing `last_sync_at` (no second field for
  the same time); `last_sync_utc` is `last_sync_at` (every time in the API is UTC with an `_at` name); the status
  values are lower case like every closed enum here. `data_freshness` becomes `freshness` with only what the
  server knows: `current` or `scores_pending`. `UP_TO_DATE` and `STALE` are the app's 30-minute rule on
  `last_sync_at`; the server reports times and work in progress, never a colour.
- **"Scores pending", the server's rule:** either of:
  1. a `score_queue` row with `scored_at IS NULL` (in `pending_days`) for today or yesterday (local), or for a
     day of the last 30 queued in the last 10 minutes. Scoring a past day rescores up to 30 stored days after
     it in the same pass (`baselineDays`), today included, before the row is marked;
  2. a `provider_inbox` row of the user in state `pending` (a connection's delivery not stored yet).

  Readiness is part of the day's score. A sync stores its records, then its apply transaction queues their
  days (`ApplySync` → `queueAndEmit`), both before the `200`. The window between the two lies inside the
  uploading app's own request, which shows syncing anyway. A direct delivery is stored, its days queued and
  its inbox row processed in one transaction (`ApplyDirect`).
- **Why the day window:** a day queued long ago that scoring never clears (a dead letter, or an account that
  scoring skips for consent) would otherwise keep the button off green for good, and a 400-day recompute would
  spin it for minutes. Such days stay in `pending_days`; the home screen does not show them.
- **What it does not track, and why:** for accounts with Nutrition-to-Recovery, the morning N2R baseline
  (`daily_biometric_baselines`, written by the api tick's `RefreshN2RNights`) and the coaching briefing built
  on it; and the coaching pilot's partner deliveries (`nutrition.wearable_inbox`, drained by
  `processWearables` on the same tick). They follow within one 15-minute pass, and the contract says so. The
  first version tracked them (a baseline older than its day's score, an uncompleted job), but review showed
  the baseline term fires almost always. Scoring's 15-minute pass rewrites today and yesterday for every
  active user and moves `computed_at` even when nothing changed. The same scheduler job ticks scoring and the
  api, so `processed_at < computed_at` recurs every tick, and the button would never turn green. The job term
  would have needed `claim_wearable`'s conditions and a new grant for a pilot-only path. Tracking them exactly
  needs an event-driven N2R refresh after scoring, or `computed_at` moving only on a change: a question for
  the user, not decided here.
- **Not exact, and why it is acceptable:** `MarkScored` clears a day queued before its run started
  (`queued_at <= started`). `queued_at` is the queueing transaction's start time (`now()`), and `started` is
  the scoring instance's clock. A run that starts while `ApplyDirect`'s transaction is open, before its
  commit, does not see the records, but marks the day done. The delivery's own event then rescores it seconds
  later, and the silent refresh push follows. The contract says so. Making it exact (clear only when
  `queued_at` still equals the value the run read at its start) is a scoring change, follow-up F1 in the
  implementation outline. `scores_pending_since` restarts when a day is queued again (`queued_at = now()` on
  conflict), so it measures the current wave, not the first arrival.
- **Per source:** `healthkit` always, with `last_sync_at` from `devices.last_sync_at`, `ok`, or `error` with the
  code of the gate that refuses it, each gate checked against its own mode (beta `warn` with consent `on` and
  no consent is `consent_required`); `warn` lets syncs through and stays `ok`. The server never says `pending`
  for it: an upload in flight is the app's state. A provider is listed when its connection is `connected` or
  `needs_reauth`, the server serves the provider and `connect.<provider>` is on for the account. The rule is
  written out, not "what `GET /v1/me/connections` lists", because that route filters only `available` by
  flag. It has `last_data_at`, `error`/`needs_reauth`, `pending` while an inbox row waits, else `ok`. So Garmin
  and Suunto are absent, not `error`, until Connections is live. A `revoked` connection is absent; the Connect
  screen explains it. A `failed` inbox row (one record ingest could not parse) is no source error: the user can
  do nothing about it, and the operator's gauges show it. The coaching pilot's partner links (D271) are not
  sources: they are operator-provisioned, pilot-only, and a second Garmin entry next to a Connections one would
  confuse.
- **The sync does not wait for scoring:** scoring is another service behind Pub/Sub (D218), taking seconds to
  tens of seconds (`expected_within_sec`), more for a backfill; a held `POST /v1/sync` would hold a Cloud Run request slot and the app's background time,
  and a timeout retry would send the page again. A sync is many pages too. The app takes `scoring.queued_days`
  from the response as pending at once, polls `GET /v1/me/sync` no sooner than `max(expected_within_sec, 10)` s
  (the cache) at that interval for at most 3 minutes, and reloads today and the briefing when `freshness` turns
  `current`. The silent refresh push ends the wait early, but it comes at most once per 5 minutes. A long-poll
  (`?wait=`) was rejected for the same request-slot reason.
- **The bound:** pending work older than 3 minutes shows stale with "Scores are still being calculated", not
  syncing forever and not an error: the data is stored. `scores_pending_since` lets the app apply that after a
  relaunch too.
- **Enums:** `freshness` and `status` are closed (Swift enums); `source` and `reason` are open, so Suunto and new
  reasons need no `/v2`.
- **Examples as `http` blocks** until the model types exist (as D257, D291). The implementation is outlined in
  `docs/work/2026-11-27-sync-status/implementation.md`: one indexed query more behind the cache, a column grant
  on `provider_inbox.received_at` for the api and a partial index, no new table.

## D301 — The sync status is served: `closed_reason`, scoring closes the queue of an account without consent, five queries (2026-11-27)

- **Context:** D297 fixed the contract (#258); this is the implementation PR (`feat/sync-status`), and the
  calls it made that the outline left open. The user's answers of 2026-11-27: the N2R baseline, the briefing and
  the pilot's partner deliveries stay untracked, withdrawn consent makes scoring close the queue rows, offline is
  the app's concern.
- **`score_queue.closed_reason` (migration 0067):** `NULL` or `'no_consent'`, a closed set (a new reason is a new
  migration). It means something only together with `scored_at`: scoring sets both when it closes a row without
  scoring it (`Store.CloseQueue`), and `MarkScored` sets it back to `NULL` when a day is really scored. A row
  queued again (`scored_at = NULL`) may keep a stale value; every reader asks `scored_at IS NULL` first, so a
  stale value on a pending row is never read. That is why the queue upserts of ingest and the api (`queueDays`)
  do not change: no new grant for them and no change of the golden trace. `ExpectedScoreSec` counts only rows
  with `closed_reason IS NULL`: a closed row has `scored_at - queued_at` of however long the account had been
  without consent, which says nothing about how long scoring takes, and would pull the p95 that
  `expected_within_sec` shows to every account.
- **Consent closing lives in `cmd/scoring`, not in `internal/scoring`:** where scoring answers `ErrNoConsent`
  (`handleEvent`) it now calls `CloseQueue` first, and the timer pass does the same for an active user the
  engine does not admit (`refreshActive`). No scoring rule changes: `internal/scoring` is untouched, so no
  `ModelVersion`, no `SCORING.md`, no rescore. A failure of `CloseQueue` is logged and the event is still acked
  (D78: nothing to retry); the next event or the next 15-minute pass closes the rows. Closing twice closes
  nothing the second time (the `WHERE` is `scored_at IS NULL`), so a redelivery is idempotent (D100). If the
  account consents again, the next sync queues its days again and they are scored; closed days are not scored
  retroactively. A closed day leaves
  `pending_days` and stops holding `freshness`; the `healthkit` source shows `consent_required` while the consent
  gate is `on`. Scoring closes the rows of an account with **no consent recorded** (`Admits`: `Consent != nil`
  while the consent gate is `on`); an account that consented to an older policy is still scored while `healthkit`
  shows `consent_required`, and nothing of it is closed. `CloseQueue` takes a cutoff and closes only rows with
  `queued_at <=` it (as `MarkScored` does with `started`), taken before the account is read: a re-consent and a
  sync racing the close queue their days again after the cutoff, and those days stay pending and are scored.
- **"A day of the last 30" (D297's window) means today − 30 through today:** `syncFreshness` holds the button for
  a day in that range queued in the last 10 minutes, and for no day after today (a timezone change can leave
  one). The lower bound is today − 30 because scoring's rescore reaches 30 stored days after a changed day, so
  today − 30's rescore reaches today.
- **Why not a retention of the old rows instead:** the day window of D297 already stops such a row holding the
  button after two days. Closing it also removes it from `pending_days` (which the app's fallback for an older
  server reads), and it records why the row never got a score.
- **Migration number:** 0067. Main ends at 0063 (#259); #260 holds 0064 to 0066 and merges first.
- **Cost of the route, uncached:** 5 queries, up from 4: the user row with its last device and today's score;
  the kinds; the queue (`pendingQueue`, the same primary-key range as before, with `queued_at` as one more
  column, and `PendingDays` reads it too); the connections (`SyncConnections`: the `connections` primary key,
  and per listed connection one probe of `provider_inbox_user_pending`, at most two today); the global p95.
  On top, `served` reads the flag table (`Store.Flags`, one small query, not cached) once per listed
  connection, as `available` does; none when the account has no connection or `h.conn` is nil (Connections not
  wired), so 5 queries today and at most 7 with two providers. Reading the flags once per request would need a
  `served` variant that takes them; not done, the table has a dozen rows. The index
  holds only `state = 'pending'` rows, so it stays small while the processed rows stay as dedupe keys for 30
  days. The 10 s per-user cache stays: ingest cannot invalidate the api's cache, and the contract's polling rule
  (first call no sooner than `max(expected_within_sec, 10)` s after the sync) is built on it.
- **Evaluation of the gates:** `healthkit` is `error` with `invite_required` only when the beta gate is `on` and
  the account has no access, else `consent_required` only when the consent gate is `on` and the account has
  not consented; each against its own mode. `gateFor` (the `gate` field) is untouched: it answers the first
  failing gate whatever its mode, as D91 says.
- **A `needs_reauth` connection with a delivery waiting is `pending`, not `error`:** API.md's status table lists
  `pending` for "`connected` or `needs_reauth`" with a delivery not stored yet, and `freshness` follows a
  `pending` source. Ingest stores the delivery whatever the grant's state, so the data is on its way into the
  scores; the `error` shows again once it is stored (usually seconds). Error first would have let `freshness`
  say `current` for data no score has.
- **Where the window lives:** `syncFreshness` in `cmd/api/syncstatus.go`, a pure function of the queued days
  with their `queued_at`, the user's local today and `now`. The `score_queue` primary key lists only the
  account's unscored rows, so the filtering happens in Go, not in SQL.
- **Not changed:** `MarkScored`'s `queued_at <= started` (F1 stays a follow-up), `POST /v1/sync`, the events,
  the Cloud Run templates. Rollback: revert the api and scoring commits; the migration stays (a column, an
  index and two grants nothing old reads or writes).

## D304 — The contract for goal, training load, net energy and the Fitness tiles (2026-11-27)

- **Context:** the user approved a new app structure on 2026-11-27 (a Fitness tab in place of Strain, Nutrition
  as tab 4, a goal step in onboarding, Profile as a sheet). Head-architect's brief C1 asks for the contract
  first: `docs/API.md` only, additive, implementation in later PRs. The design and the inventory of what
  exists are in `docs/work/2026-11-27-fitness-contract/plan.md`. D302 is taken by `fix/merge-race` (#262), and
  D303 is left for the revision of #252.
- **Goal on `User`, separate from `GoalProfile.goal`:** `User.goal` is the app-wide goal (`health`,
  `endurance`, `strength`, `body_composition`, `performance`, or `null` for "decide later"). The pilot's
  `GoalProfile.goal` (`HYPERTROPHY`, `MARATHON`, `CYCLING_RACE`, `FAT_LOSS_RECOMP`) is a nutrition plan goal
  that needs height, race date and the rest. Merging them would force every user into the pilot's profile, or
  give the pilot's plan a goal it can't compute targets for. Neither one writes the other. A table in API.md
  maps one to the other, and the app pre-fills Nutrition's picker from it. `health` and `performance` have no
  Nutrition default, because no deficit or surplus follows from them. `endurance` pre-selects by the dominant
  activity of 28 days. The value is **open** in responses, so a sixth goal needs no `/v2`. `PATCH` accepts
  only the five values or `null`.
- **Sex and weight on `User`:** no RYFT Age contract exists, and `N2RProfile` is pilot-only, so they go on the
  profile. `sex` uses N2R's vocabulary (`female`, `male`, `unspecified`), plus `null` for never asked, and is
  closed. `weight_kg` is one weigh-in. **The newest weigh-in wins**, whether manual (`PATCH`, recorded at the
  request time) or HealthKit `body_mass` (at the sample's `start`). There is no manual pin like
  `max_hr_manual`, because a pinned weight goes stale. `weight_kg: null` clears the manual value and falls back
  to the newest HealthKit reading, and a deleted `body_mass` sample hands over to the next newest weigh-in.
  `sex` feeds RYFT Age and the resting estimate. `N2RProfile` keeps its own sex and body mass, and the pilot
  path does not change. Today's server refuses unknown body fields (`400`), so the app sends the new fields
  only once `GET /v1/me` carries the key `goal`. A `PATCH` with `sex` or `weight_kg` needs consent to the policy
  version that names them, else `403 consent_required`. `goal` is not gated.
- **Training load on `DailyScore`, computed on read:** the Fitness tab already reads `GET /v1/days/{day}` and
  `GET /v1/days?from&to`. A new route would add a request and its own pending state. Computed on read from
  stored day values (`strain.trimp`, `muscular_trimp`, session ratings), a late sync of an old day moves the
  next 28 days at once. Storing the value would need a cascade of rescores, and no stored number moves this
  way. **Cardio** is the heart-rate TRIMP plus the TRIMP of rated workouts without usable heart rate (fewer
  than 2 heart-rate samples in the window and no `avg_hr`, scoring's rule), so a user without a watch has a
  load. The rating counts on `strain.trimp`'s scale (its constants and its 0.25 reserve floor), not on
  `energy.RatedWorkout`'s scale (sex constants, no floor), because summing the two scales would mix units.
  The implementation PR pins the conversion in SCORING.md. Day strain still ignores the rating (D293 stands). **Muscular** is the
  existing session load (`muscular_trimp`). Per-set RPE is too sparse to build on. The windows are 7 days
  acute and 28 days chronic in weekly units, named `chronic_28d_weekly` like `energy.Load`. Today counts so
  far. The optimal band is 0.8–1.3 × chronic (Gabbett
  2016), a RYFT display heuristic. `state` shows from 21 of 28 days with data. It is not the coaching load:
  `CoachingBriefing.training_load` stays the pilot's workout-based number with power and TSS, and the doc says
  so next to both.
- **Net energy on `DailyScore`:** intake is the day's logged meals, behind the diary flag. Active energy is
  `active_kcal`. Resting energy is HealthKit `basal_energy` when synced, else a weight-only estimate (Henry
  2005: needs `weight_kg` and `birth_year`, no height, which `User` does not have). `net_kcal` is `null` when
  any part is missing. `missing` and `confidence` say why: confidence drops a step when a logged item has no
  known kcal (`complete_for_logged_items: false`). `partial_day` marks today. A missing part is never counted
  as 0.
- **Tiles:** VO₂ max is synced but read nowhere, so it gets day fields with a 7-day delta
  (`null` without a reading in those 7 days, so that it is never a false 0). Heart-rate recovery
  is a new HealthKit type and a day mean. Active time is derived (workouts ∪ minutes ≥ 50 % HRR), so it needs
  no new HealthKit type and no privacy change. The zones and active energy exist. Muscle freshness goes on
  `DayDetail` (all 18 muscles of the closed vocabulary), because it describes one moment. It is a decay model
  over completed sets, and the scoring PR pins it as a RYFT heuristic.
- **New HealthKit types are gated by the policy version:** the policy of 2026-10-26 lists neither basal
  energy, nor heart-rate recovery, nor body mass from Apple Health. From the implementation PR on, the server
  stores them only while the flag `sync.fitness_types` is on for the account **and** its consent is to a
  policy version that names them. Otherwise they count as `unknown_type`, and a cursor for such a stream is
  skipped. A `200` moves the app's HealthKit anchor, so samples ignored that way are lost. That is why the app
  sends the types only while `GET /v1/config` → `flags["sync.fitness_types"]` is `true`: the flag is the app's
  signal and the kill switch, so no ordering is left to an operator. A source that sends only `body_mass` is
  not listed in `User.sources`, because the `kinds` enum stays closed. The text,
  `PRIVACY_POLICY_VERSION`, the consent list and App Privacy change together in one bundled privacy update,
  with sex, weight and goal. That update is not part of this PR.
- **The four open questions, answered (head-architect, 2026-11-27, on the user's rule "take the best sound
  option, don't block"):** (1) The goal names stand as they are (`health`, `endurance`, `strength`,
  `body_composition`, `performance`, `null`). `health` and `performance` get no Nutrition default: the user
  picks the Nutrition training goal separately, as today. (2) The newest weigh-in wins, manual or HealthKit, as
  in Apple Health. A manual entry is a new weigh-in with `weight_source: manual`, with no separate override flag.
  (3) The band is 0.8–1.3 × the 28-day weekly average (the usual acute:chronic range), and `state` shows only
  with ≥ 21 of 28 days of data. It is a training guide, not a medical or injury-risk claim, and API.md says so.
  (4) The privacy carrier is **neither #228 nor #252**. #252 merges first, as it is. Resting energy, heart-rate
  recovery and body weight from Apple Health, and sex, weight and goal, go into the **next** privacy version, a
  bundled update made when PR 3 (the sync types) is ready. Until then `sync.fitness_types` stays off and the
  guard holds: the server stores none of the three sample types and refuses `sex` and `weight_kg` (`403
  consent_required`). `goal` is not consent-gated in this contract; the policy text names it in that update.
- **Old builds:** they ignore every new field. Every new field is optional to decode, because a server before
  the implementation PRs omits it. The examples are `http` blocks until the model types exist.
- **Implementation order:** (1) profile fields, (2) training load, (3) the sync types with the gate, (4) net
  energy, (5) VO₂ max, HRR and active time, (6) muscle freshness. About 9–10 days. 2 and 6 can run beside 1.
  Rollback: this PR is docs only.

## D308 — Training load on read: the rounding, the rated-workout rule, no model bump (2026-11-27)

- **Context:** D304 implementation PR 2 adds `DailyScore.training_load` to both day reads. The API
  fills every scored row and returns null on the never-scored detail placeholder.
- **Rounding:** round the 7-day sum and the 28-day sum divided by 4 to one decimal first. Derive
  both band edges from rounded chronic load, then round them to one decimal. The ratio divides
  the two rounded loads and rounds to two decimals. Compare the values the app sees so equality
  at either band edge is `optimal`. Each part needs 21 data days before showing the band and state.
  At zero rounded chronic load, the ratio is null and the available band is 0–0.
- **Rated workouts:** count valid ratings on visible workouts by the local date of the start,
  **only while `recovery.checkin` is on for the account**: the flag is the ratings' kill switch
  (D298, D299) and no published privacy version names the rating yet, so a Fitness read must not
  be the one place that counts them. A rated day is a cardio data day even at zero load, and also
  when it has no score row (a phone-only day is the case the rating exists for). The rating adds
  TRIMP only when there is no `avg_hr` and fewer than two heart-rate samples after scoring's window
  and source selection. Convert elapsed minutes and session RPE with the day-strain formula
  (`trimpPerMinute(rpe / 10)`), including its 0.25 floor, so ratings 1–2.5 add none. The same
  scale applies to every account (no sex constants, unlike `energy.SessionRPETRIMP`). A rating on a
  hidden duplicate does not count; the visible copy carries the load (usually by heart rate). The
  workout of a Train session (`session_id` set, or the `ryft-session` source) is left out of the
  rated cardio part and makes no cardio data day: its sets already are the muscular part, so a
  phone-only lifter rating a session 8 would otherwise gain about 115 cardio TRIMP for lifting
  (code-reviewer, `docs/work/2026-11-27-training-load/review.md`).
- **Read path:** the API shares one lookback per request, from 27 days before the first returned
  row to the last (the rows, not `?from=`, so a wide range reads no more than the scored days
  need): the stored load columns, the flag, the visible rated workouts (read padded by a day each
  side, bucketed by local date, so no timezone or DST edge drops one), one batched heart-rate read
  (`SamplesInWindows`) for the rated workouts without an average heart rate, and the first
  completed session start. A fixed number of queries whatever the range. Muscular coverage starts on the
  account's first completed session's local date and counts calendar dates from there, including
  gaps in scores.
- **Model version:** the new field uses read-time calculations only, with no migration or new flag.
  This leaves stored values and the scoring model version intact.

## D302 — The account merge moves and erases `from` in one transaction (RFT-88, 2026-11-27)

- **Context:** the merge (D90) committed the move, and the handler then erased `from` in a second transaction.
  In the gap `from` was a live account: a sync, a journal save or a Train write that passed `EnsureUser` landed
  on it and was erased with it. Inside the merge, `copyRows` read sessions and journal days without row locks, and
  a save of an existing session or journal day locks no `users` row (an upsert that updates checks no foreign
  key), so `users … FOR UPDATE` did not wait for it: the merge copied the old version and the new entries went
  with `from`.
- **Decision:** `MergeUsers` (real run) runs `eraseUser` (the body of `DeleteUser`: tombstone, Apple token to the
  tombstone, connection tokens to the deregistration queue, every delete) on `from` in the same transaction as the
  move, then commits. `DeleteUser` is `lockUser` plus `eraseUser`, unchanged. Supabase auth user, Apple
  revocation and the provider grants run after the commit (`afterErase`, shared with `DELETE /v1/me`); the
  handler's "the data is moved, deleting failed (run the merge again)" 500 is gone, because the erasure is
  atomic with the move and the reconciler retries Apple and Supabase.
- **Lock order:** `lockUser` for both accounts, then `lockApply` for both, each pair in uuid-string order; then
  (real run only) `from`'s `users` row `FOR UPDATE`, then `from`'s rows `FOR UPDATE` in `sessions`,
  `session_exercises`, `session_sets`, `journal_days`, `journal_entries`, before `m.run` reads them. `lockApply`
  waits for a sync, HealthKit write or fold in flight; the `users` row for an insert that references `from`; the
  row locks for a save of an existing session or day. The other paths that take `lockApply` on two accounts (the
  connection confirm, which orders with `bytes.Compare`, and the inbox, `ORDER BY user_id`) use the same uuid
  order as the merge, so the advisory locks do not invert. **Deadlocks are still possible**: scoring's
  `ApplySessionPass` updates a `sessions` row and then inserts a workout (a key-share lock on `users`), the reverse
  of the merge's `users` then `sessions` order. Postgres detects it (`40P01`) and aborts one side, usually the
  merge; `MergeUsers` rolls back and runs the whole transaction once more (the dry run too), and a second
  deadlock is an error (`500`, run it again). The merge does not check that `to` or `from` has no nutrition data
  or connections inside the transaction (the handler checks before it); moving the checks in is a follow-up.
- **What a late writer sees** (it waits for the commit, then fails; no data is lost):
  (a) a request whose `EnsureUser` runs after the commit finds no row and the tombstone: `401` with the reason
  `deleted`, as after `DELETE /v1/me`; (b) a plain write in flight across the commit (a journal or Train save,
  `UpsertSamples`) fails its foreign key to `users` (`23503`): `500`, and the app's retry gets the `401`; (c) a
  HealthKit sync or a check-in with a grant waits on `lockApply` and then gets `consent_required`, because
  `requireGrant` finds the consents erased, so the app may show the consent screen briefly before the `401`.
  Before, these writes answered `2xx` and their data was erased. No new status or `code`: `API.md` is
  unchanged.
- **Cost:** the merge transaction now also deletes `from`; it is bounded by `deleteTimeout` and the route is
  admin-only. Rollback: revert; no migration.

## D309 — Muscle freshness: hard sets, a decay per muscle size (implementation PR 6 of D304, 2026-11-27)

**Context.** D304 defines a per-muscle recovery figure for the Fitness tab. The API serves it on `DayDetail`
for unscored as well as scored days. It returns `null` until the account has any completed session, then
returns all 18 muscles in contract order. (D306–D308 are left for #266, #267 and #268, which all number
themselves D306 at the time of writing.)

**Decision.** Evaluate at request time for today and at the next local midnight for a past or future day: the
first instant of the next civil date (`scoring.DayStartIn`). Where that midnight is skipped (America/Santiago springs
forward at 00:00), `time.Date` answers the instant an hour early, on the day before, and the day would lose its last
hour; the evaluation time is then the zone transition. A repeated midnight takes its first occurrence.

- Count sets completed strictly before that time in a completed session, excluding warm-ups. Use the
  exercise's current muscle tags when it is built-in or belongs to the account. Primary muscles get 1,
  secondary muscles get 0.5, and primary wins if both lists contain the muscle. Each unilateral set counts
  once. Ignore names outside the muscle vocabulary.
- A set of an exercise of kind `cardio` (rowing, jump rope, the sled) weighs `× 0.3` in the fatigue, Strength's
  cardio load factor (`DefaultLoadFactor`): ten jump-rope rounds leave the calves at 76, not at 40 like ten heavy
  calf raises. It is still a working set for `sets_7d` and `last_trained_at`, as the contract defines them.
- Sum the weighted sets over the last 14 × 24 h, with both endpoints excluded, decaying each weight by
  `exp(−age / τ_m)`. Use `τ_m = 24 h + 24 h × muscleMass[m]` from Strength. A set at the outer edge contributes
  about 0.00091 fatigue at the longest time constant.
- Convert fatigue `F` to freshness with `round(100 × exp(−F / K))`, clamped to 0–100, using `K = 10 / ln(2.5)`.
  Ten primary working sets give 40 immediately after the session. The rounded score determines the state:
  `fresh` ≥ 80, `recovering` 50–79, `fatigued` < 50.
- Keep the latest qualifying set of the last 90 × 24 h before the evaluation time in `last_trained_at`
  (`FreshnessLookback`); a muscle not trained in that time has `null`, "not recently". (First written as all history;
  bounded after Codex's review of #269, so the read does not grow with the account's age. Nothing older than 14 days
  moves the freshness, so only `last_trained_at` can change: from an old date to `null`.)
  Count each set loading the muscle once in `sets_7d` over the open interval of 7 × 24 h. Compute the result
  on read from existing rows without a model-version bump.

**Alternatives.** An e1RM-weighted load would require exercise intensity history on the read path. Hard-set
volume follows how training volume is prescribed and requires only completed sets and muscle tags. One time
constant for all muscles would apply the same recovery curve regardless of size. The existing `muscleMass`
weights let the heuristic vary the curve with the size of the muscle.

**Known limits.** A past day is computed from today's rows: re-tagging a custom exercise, discarding or editing a
session moves the figures of the days before it (nothing is stored, so there is nothing to rescore). **Cost:** one statement per request (`store.MuscleHistory`): the account's
working sets of the 90-day lookback are read once (a CTE used twice) for the 14-day sets, the latest time per muscle
and the completed-session check, through the partial index `session_sets_user_completed (user_id, completed_at)`
(migration 0078, completed sets without warm-ups). The read is bounded by the lookback, not the account's age: a
multi-year (imported) history costs what 90 days cost. `TestMuscleHistoryPlan` seeds four years for eight accounts and
fails when the plan reads `session_sets` another way. The index is a plain `CREATE INDEX` (SHARE lock on
`session_sets` for the build, as 0030 and 0058). The constants are a RYFT heuristic,
open to the beta's feedback like the Strength anchors.

**Accepted: 0078's lock** (Codex round 2). The build blocks writes to `session_sets` (Train's set saves wait) for its
length, at beta size well under a second; the transactional migrator rules out `CONCURRENTLY`, as for D284's 0058. A
build on a large table needs its own maintenance step first.

**Rollback.** Revert this change; 0078's index stays (no down migration) and costs only its upkeep.

## D313 — Nutrition ETL follow-ups: BLS energy with fibre, two preset portions, the newest USDA release only, more portion heads (2026-11-27; amends D288, D296)

- **BLS energy (`bls2`).** BLS `ENERCC` counts fibre at 2 kcal/g (Regulation (EU) 1169/2011, Annex XIV) and BLS
  `CHO` is available carbohydrate, so the plain Atwater sum missed fibre-rich vegetables, fruit and mushrooms by
  more than 30 %. The data is right and the rule was wrong: for BLS rows only, a row that fails the existing paths
  passes when `|P×4 + CHO×4 + F×9 + fibre×2 − kcal|` is within 30 % of kcal **or** within 2 kcal (BLS rounds kcal;
  coffee and tea at 0–2 kcal). It runs after the existing paths, so no accepted row changes or loses a warning.
  USDA (whose total carbohydrate already holds fibre) and OFF are unchanged. Over the committed extract:
  94 → 15 rejected, 7,026 → 7,105 accepted, 20 skipped twins (by design, D296). Recovered 79: 72 fall inside the 30 % band
  once fibre counts (52 of them also within 2 kcal), 7 pass only by the 2 kcal floor (fibre included). Left on purpose: 6 organic acids (3 kcal/g, no `OA` column in the
  extract), 6 polyols and sweeteners (in `CHO` at 2.4 kcal/g, no polyol column), 3 additives without a fat value.
  Adding `OA` and polyols to the extract would recover 12 more; that is a converter change for later.
- **Preset portions (`preset_grams`, staples 3; amends D288's "weights always come from the source row").**
  SR Legacy has no fitting measure for Salatgurke (168409) or Naturjoghurt (171284): US container sizes and a US
  slicing cucumber. They get curated preset weights with no USDA portion ID, ID from `portion_key` and grams like
  `half_of`: ½ Salatgurke 200 g (half of a typical 400 g German Salatgurke), 1 Becher Naturjoghurt 150 g (the usual
  German single cup). Both are the default of their food and sort first (order 1). An entry with more than one
  source (`match`, `half_of`, `preset_grams`) or a non-numeric, non-finite or non-positive weight is `unmatched`. These are documented typical values, not measurements;
  they apply only to these two foods, and any further preset needs the same written reason.
- **The newest USDA release only.** `stage_usda` used to take the previous release after two stale ZIPs (#240),
  so a write could read 2026-04-30 (469 Foundation rows) after a dry run read 2026-10-29 (498). Importing older
  data silently is worse than failing: now three attempts on the newest release, each with a fresh query parameter
  and no-cache headers, then the USDA kind fails naming the release. A later run picks it up. Under `--source all`
  that failure ends the run (sources before it have written). The merge does not retire sources missing from a
  release, so Foundation foods whose FDC IDs USDA replaced in 2026-10-29 stay next to their successors; retiring
  them is a separate, reviewed step.
- **More portion heads.** About 40 SR Legacy count words (fruit, wedge, stalk, clove, bunch, tortilla, package, …) with
  plurals and 11 qualifiers join `UNITS`/`QUALIFIERS`. The USDA summary gains `unmapped_heads` (top 25 with counts)
  so the next extension is data-driven. No local before/after: no USDA sample is committed and the session had no
  network; the user's dry run reports `portions.localized_de` and `unmapped_head` against the earlier 3,375.
- **What the write does.** The row checksum excludes the version, so only rows whose content changed are
  `updated`: BLS 79 `inserted`, the rest `unchanged`; USDA the two preset foods and the relabelled foods
  `updated`. No migration, no API change; portion IDs of existing portions do not move.

## D307 — The new sync types behind sync.fitness_types: how the guard is wired (C1 PR 3, 2026-11-27)

- **Context:** D304 lets `POST /v1/sync` store `basal_energy`, `heart_rate_recovery` and `body_mass` (for every
  account) only while `sync.fitness_types` is on **and** the consent is to a policy version that names them. D306
  (profile, PR 1, #266) is the parallel PR that reads the same flag and the same policy list.
- **One policy list, shared with PR 1:** `model.NamesProfileBody` over `profileBodyPolicyVersions` (empty), in
  `model/account.go` from #266; this PR's copy (`model/fitness_types.go`) was deleted when main was merged in. The
  bundled privacy update (#274) adds its version there, so the profile gate and the sync gate open together.
  `GET /v1/config` uses the api handler's `profilePolicy()`, the same hook the profile routes test with.
- **Ingest reads the flag through a function, not the table:** `public.sync_fitness_types_rollout(uuid)` (migration
  0069, `SECURITY DEFINER`) returns the caller's allow-list membership and the percentage, as
  `healthkit_body_mass_rollout` (0052) does. Ingest gets no grant on `feature_flags`, so it sees no other flag and no
  allow-list. The lookup runs only when a request carries one of the three types or their cursor.
- **`body_mass`:** stored when the pilot allows it (unchanged) or the Fitness gate does. Otherwise the three types,
  and a cursor for their stream, are dropped as `ignored.samples.unknown_type`. The answer is `200` and the rest of
  the request is unchanged. No new `422`. `basal_energy` and `heart_rate_recovery` get a per-sample bound that drops
  and counts, never refuses (D312). `was_user_entered` stays dropped for every type but `body_mass`.
- **The grant is re-checked whenever the gate admits a type:** with `CONSENT_ENFORCE` off or `warn` a sync normally
  writes without a grant. When the Fitness gate admits a stream, the request runs as under `on`: both write
  transactions require the exact consent the gate read (`requireGrant`, under the withdrawal lock). A withdrawal
  between the phases then ends in `403 consent_required`, as it does under `on`. The refusal is counted under the
  configured mode (`ryft_gate_refusals_total`), so an `off` deployment shows no `on` refusal.
- **Direct connections never store the three types:** `screenRecord` fails a record that carries one (`parse`),
  because D304 gates them on sync only. No adapter emits them today.
- **Order:** screening runs before the gate, as on the pilot path. A gated sample outside the window is counted
  `outside_window`, not `unknown_type`: either way it is not stored.
- **`GET /v1/config` reports the whole gate:** `flags["sync.fitness_types"]` is `true` only when the flag is on **and**
  the active consent names the types. API.md defines the flag as true "when the server stores" the types "for this
  account", and the app moves its HealthKit anchors on it. A tester allow-listed before consenting to the new policy
  therefore sees `false` and loses no samples. API.md is unchanged.
- **Kinds:** `basal_energy` → `energy`, `heart_rate_recovery` → `hr`, `body_mass` none (D304). A source that sends only
  recovery samples therefore counts as a heart-rate source for the "no heart rate" insight; one that records recovery
  records heart rate too. `samples_7d` is not
  served on main yet (a known drift), so its new keys wait for it.
- **Erasure and merge:** both are type-agnostic on `samples` (`DELETE FROM samples WHERE user_id`, the merge's move). A `deleted` entry still removes a stored sample
  after the flag is turned off (tested).
- **Rollback:** revert. Migration 0069 only adds a flag row and a function, and nothing is stored while the policy
  list is empty.

## D312 — A per-sample bound for basal_energy and heart_rate_recovery: dropped and counted, not refused (C1 PR 3, 2026-11-27)

PR 4 (#270) sums `basal_energy` into the day's resting energy and PR 5 (#271) averages `heart_rate_recovery` into
`hrr_bpm`, so one garbage sample would move a served number. Ingest now bounds both per sample (`implausible` in
`cmd/ingest/fitness_types.go`, applied in `screen`):
- **Bounds:** `basal_energy` 0–5 000 kcal (no single sample holds more than a day's resting energy, and 5 000 kcal is
  above any adult's day); `heart_rate_recovery` 0–120 bpm (a one-minute drop above that is a sensor or unit error).
  Both ends are inclusive. No rate bound per minute of span: HealthKit slices vary in length and point samples exist.
- **Dropped, not refused:** an out-of-range sample is not stored and is counted `ignored.samples.unknown_type`, as a
  user-entered sample of these types is. A `422` would refuse the whole page, and the app does not retry a `422`, so
  one bad slice would stall the stream (the same reasoning as the NUL strip). `body_mass` keeps `validate`'s `422`
  outside 25–350 kg: that is the pilot's rule, unchanged here.
- **Order:** screening runs before the gate, so a bounded sample counts `unknown_type` for a gated account too: it
  is not stored either way, and the response is `200`.
- **Contract:** the counter is reused rather than a new `IgnoredCounts` field added: the D304 types are not served
  yet, and `unknown_type` already counts the samples of these types the server does not store (the gate, user-entered
  ones). API.md's `unknown_type` row, the D304 sync paragraph and a changelog row say so; no shape changes.
- **Rollback:** revert; no migration, nothing stored changes.

## D306 — Goal, sex and weight on the profile (implementation PR 1 of D304, 2026-11-27)

- **Context:** the first implementation step of the D304 contract: `GET`/`PATCH /v1/me` serve `goal`, `sex`,
  `weight_kg`, `weight_source` and `weight_measured_at`. Migration `0068_profile_goal_body.sql`. The guard of D304
  holds: no policy names sex and weight yet, so they cannot be set, and no HealthKit weight is shown.
- **One manual weigh-in on `users`, HealthKit read from `samples` on read:** `weight_manual_kg` (numeric(4,1)) and
  `weight_manual_at` hold the latest `PATCH`; the HealthKit side is the newest `samples` row with `type = 'body_mass'`,
  `origin = 'healthkit'` and `start_at <= now()`, never copied. A deleted sample is a deleted row, so "the next newest
  takes over" needs no bookkeeping, and nothing goes stale when a sample arrives late. A future-dated sample (a wrong
  clock) is ignored until its time, so it cannot pin the weight. Direct-connection samples are not a HealthKit weigh-in.
- **Ties:** equal times go to the manual entry (the user's explicit act); among HealthKit rows with the same start,
  the larger row id (the later write). `weight_measured_at` of a manual entry is the request time in whole UTC
  seconds. `weight_kg` is rounded to one decimal half away from zero (`scoring.RoundWeightKG`), before storage and on read.
- **Which policy versions name the data: a code constant, empty** (`model.NamesProfileBody`). That a version names
  sex, weight and the new HealthKit types is a fact of its text, so the privacy PR that ships the text adds its version
  here and is reviewed together with it; an env var could name a version whose text does not, and there is nothing
  to misconfigure in `deploy/run`. Ingest (PR 3) uses the same helper.
- **The gate is independent of `CONSENT_ENFORCE`:** `CONSENT_ENFORCE` rolls out the beta's consent screen. This guard
  keeps data the current policy does not name from being stored at all, so `warn` and `off` do not relax it. The
  handler checks the request's user, and the store checks again under `lockApply` (the lock consent changes take, D300)
  in the transaction that writes, so a withdrawal in between refuses the whole patch. A body without `sex` and
  `weight_kg` takes neither check; `goal` is a preference and not gated (the next privacy version names it anyway).
- **The HealthKit weight also needs `sync.fitness_types`:** pilot accounts already store `body_mass` under the
  Nutrition pilot's consent. Showing it as the profile weight (RYFT Age, resting energy) is a new purpose, so the read
  waits for the same flag and policy that will gate the sync types. The flag is not seeded here (PR 3 seeds it); a
  missing row is off.
- **Merge and deletion:** the merge keeps the destination's goal, sex and manual weigh-in (as for `birth_year`); the
  source's values go with its `users` row, and its HealthKit samples move with the other samples. Deletion erases the
  `users` row and the samples, so nothing is added to `eraseUser`.
- **The goal→Nutrition table** is `scoring.NutritionGoalFor` with `scoring.DominantIsCycling`, pinned by tests; no
  route calls it yet (the app pre-fills from the same table). Cycling is every variant `wearables.Sport` maps to
  `cycling`, plus Nutrition's `ride`; a tie for the most minutes is not cycling.
- **Open, to decide before a policy names the data (review finding 1):** the contract gates a clear (`null`) like a
  value, so an account that set `sex` or a weight under a naming version and then withdrew, or moved to a version
  that does not name them, could clear them only by deleting the account. That cannot happen while the set is empty.
  The privacy update / PR 3 decides, with api-contract-owner: clears without consent, or `RevokeConsent` clears both.
  **Decided in D316:** clears pass without consent.
- **Rollback:** revert the code. The migration only adds nullable columns, so it can stay.

## D305 — The access line redacts every date in a path: the journal, the day and the coaching feedback (RFT-75, 2026-11-27)

- **Context:** #260 (D300) made `redactPrivatePath`, the outermost wrapper of `/v1/`, log nutrition's prefix and the
  recovery check-in's pattern, but `GET|PUT /v1/journal/{day}` and `PUT /v1/coaching/feedback/{date}` still logged the
  raw date on every 401, 429, 404/405 and gate refusal, and the journal on its answers too.
- **Decision:** one table in `privateLogPath` (`cmd/api/nutrition.go`), whatever follows the prefix logged as the
  placeholder: `/v1/recovery/checkins/{date}`, `/v1/journal/{day}`, `/v1/days/{day}`, `/v1/coaching/feedback/{date}`.
  **`GET /v1/days/{day}` is added too**, which #260 pinned as out of scope: a grep of the router for `{day}`/`{date}`
  finds it, and the day a user reads is as private as the day they write. The list routes without a date (`GET
  /v1/days`, `GET /v1/coaching/daily-briefing`) keep their path. Opaque ids (plans, sessions, exercises, behaviors,
  devices, `GET /v1/workouts/{id}`) stay as they are: a random uuid, not a date or a value.
- **The redactor moves out of `/v1/` to wrap the whole mux** (`newMux` returns `redactPrivatePath(mux)`), and a path
  is matched in its `path.Clean` form too: `ServeMux` answers `/v1//journal/2026-11-26` or `/v1/x/../days/…` with a
  redirect (307 on these routes) before the `/v1/` handler runs, so before this the line logged the raw path, on
  #260's routes as well (the review, `docs/work/2026-11-27-log-redaction/review.md`). `/v1/workouts/{id}/rpe//`
  now logs the pattern too (#260 pinned it as unredacted).
- **Pinned by** `TestPrivateLogPath` and `TestPrivatePathsLogNoDateOrWorkoutID` (renamed from
  `TestRecoveryRejectionsLogNoDateOrWorkoutID`): an authorized request (closed-pool store), a 401, the redirect of an
  unclean path, the wrong method and the 429 each log the redacted path and the log holds no date. A handler that sets
  `LogPath` to its mux pattern (`PUT /v1/coaching/feedback/{date}`, the recovery routes) keeps doing so; both forms
  carry no date.
- **Not covered:** a path that is no route (`/v1/sleep/2026-11-26`, `/v1/Journal/…`: the mux is case-sensitive) is a
  404 that logs its raw path; only a broken client sends one. Cloud Run's own request log has the full URL; below 5xx
  it is excluded from `edge = "built"` on (D242). No `API.md` change. Rollback: revert; no migration.

## D314 — The remote flag `app.structure_v2`, off (app #155, 2026-11-28)

- **Context:** app #155 (the new tabs, Profile behind the avatar, Quick log; the structure the user approved on
  2026-11-27, D304) ships dark behind a remote flag. The head-architect's brief: register it like the other app
  flags, default off, 0 %, an empty allow-list. Open PRs hold 0068–0071 (#266, #267/#270/#271) and D305–D313
  (#266–#272), so this takes migration **0072** and **D314**.
- **Off means enabled at 0 %, as `recovery.checkin` (0066) and `analytics.enabled` (0036):** the evaluation is
  `false` for every account, and the allow-list turns it on for testers without a second step; the kill switch
  stays `{"enabled": false, "rollout_pct": 100}`. `ON CONFLICT DO NOTHING`, so a rerun keeps what the operator set.
- **Server-blind:** no endpoint checks it, so no model constant and no gate; `GET /v1/config` and
  `GET /v1/admin/flags` list it because they read the table. The routes the new structure uses are the ones the
  old one has (D304's contract), so turning it off loses nothing.
- **Gap in the numbers:** 0072 may land before 0068–0071. The migrator applies every embedded version not in
  `schema_migrations` in numeric order (`db.Pending`, a set, not a high-water mark), so a later 0068 still applies;
  0072 depends on nothing after 0014.
- **Privacy, for the next privacy version (D304's bundle):** "which action you chose in Quick log" joins the
  analytics event list. The app sends that event only once that version is published, and only under the analytics
  rule (`analytics.enabled`, `analytics`, the opt-in). Recorded in `docs/work/2026-11-27-fitness-contract/plan.md`
  → Privacy. The flag itself needs no privacy change: it is evaluated from the user ID as every flag is.
- **Pinned by** `TestMigrateStructureV2Flag` and `TestRemoteConfig`'s seeded list. Rollback: revert the PR, then
  `DELETE /v1/admin/flags/app.structure_v2` (the row stays otherwise; harmless, `false` for everyone).

## D315 — A change to the opt-in analytics list is a new privacy version: privacy 2026-11-28, D304's bundle (2026-11-28; draft, the user's decision A)

**Not legal advice:** the reading below is the conservative one; the legal review (RFT-155) may relax it.

- **Context:** app #137 (the PostHog SDK) sends #151's sync events, and app #155 (P2, `app.structure_v2`, D314 on
  #273) adds "which action you chose in Quick log". Privacy 2026-11-26 (#252, in force since deploy 46173015897)
  names neither: its §7 has only "the sync button on the Home screen and Profile → Sync now".
- **The question:** does a change to the opt-in analytics list move `PRIVACY_POLICY_VERSION` (and so ask every user
  to consent to health processing again, D78), or can it be an edit of the text in force with a dated line?
- **What the records say:** D290's amendment of 2026-11-27 holds that the analytics section, with its own opt-in, is
  an information duty and would not need re-consent on its own. Against an edit in place: D290 rejected editing a
  published version in place ("it is the record of consents given"); the only in-place edits of a text in force were
  the domain and contact (D213, `ryftlab.de`) and the removal of personal details (D290 amendment 3), neither of
  which changed what is processed; the text in force promises in §13 that "a changed policy gets a new version
  number"; and `docs/OPERATIONS.md` and `web/CLAUDE.md` know only one mechanism for a new text, the version bump.
  There is no minor version that leaves consent alone (D78 refuses a sync whose consent is to an older version).
  The records do not settle it in favour of an edit, so the **conservative reading** holds.
- **Decision:** a new version, `2026-11-28` (`web/content/legal/en/privacy/2026-11-28.mdx`, appended to
  `privacy-versions.json`, `PRIVACY_POLICY_VERSION` in `deploy/run/config.env` and `docker-compose.yml`). `effective`
  is `2026-11-28`; the user moves it to the merge date if later (the id is re-used until it is in force, as D290's
  amendment did).
- **Rejected:** editing 2026-11-26 in place with a dated changelog line (the reasons above; it would also change the
  text that today's consents were given to, hours after it went into force).

**Amended 2026-11-28 (the user's decision A: one version for everything, users consent once).** 2026-11-28 is
D304's bundled "next privacy version" (D304 point (4)); #274 carries it. Against 2026-11-26:
- **§2:** the profile's goal, sex and weight and the three Apple Health types join the parts "not yet available".
- **§3, health data:** resting (basal) energy, heart rate recovery and body weight from Apple Health, where
  available. **What RYFT computes:** the training load (cardio and muscular, 7 against 28 days, D308), muscle
  recovery (D309), net energy with the resting-energy estimate from weight, birth year and sex (D310, #270), VO₂ max
  with its 7-day change, heart rate recovery and active time (D311, #271). **A new bullet, goal, sex and weight**
  (D306): the values and closed lists, manual or Apple Health weigh-in with source and time, the newest wins; use:
  the resting-energy estimate, the goal for suggestions and the Nutrition pre-fill. **Not named:** RYFT Age (API.md,
  no contract yet; the review: naming it ahead is not the conservative reading), so it needs its own text later.
- **§5:** sex and weight are health data under the explicit consent (Art. 9(2)(a)), as the gate treats them; the goal
  is a setting (Art. 6(1)(b)), not gated (D306).
- **§7:** the sync bullet in the app's wording, verbatim (app #137), and "which action you chose in Quick log" (D314).
- **§8:** goal, sex and weight until changed, removed or the account is deleted; an Apple Health weight like other
  health data, and it stays while syncs are refused (withdrawn consent, `sync.fitness_types` off); values computed
  on read (training load, net energy) use only stored data. The text promises no removal after a withdrawal (the
  review's blocker: `PATCH` with `null` is `403` then).
- **§13:** a dated line naming the change.
- **`CONNECT_MIN_POLICY_VERSION` moves to `2026-11-28`:** the bundle changes what health data is collected, so the
  runbook's rule moves it (OPERATIONS → Moving the consent cutoff); no connection is live, so nothing changes today.
- **The gate (#266 D306, #267 D307):** an exact-match list, `profileBodyPolicyVersions` (space-separated, empty)
  behind `model.NamesProfileBody`, defined byte for byte in both PRs (`model/account.go` in #266,
  `model/fitness_types.go` in #267; whichever merges second drops its copy). 2026-11-28 satisfies it once the list
  holds `"2026-11-28"`. That line cannot land here (neither file exists on `main`), so **#274 merges after #266 and
  #267**, rebased, with the one-line change and a test that `NamesProfileBody("2026-11-28")` is true. The gates and
  the text then open in the same deploy, as plan.md row "privacy bundle … 3 merged" intends; `sync.fitness_types`
  stays off until the operator turns it on.
- **Recommended in #266 (not a precondition of #274):** `{"sex": null}` and `{"weight_kg": null}` pass without a
  naming consent (should-fix 1 of #266's review, deferred to "before a policy names the data"; Art. 7(3), 17; a
  relaxed `403`, so api-contract-owner words it in API.md). Once served, a later text may promise removal after a
  withdrawal. Optional in #268/#270: `training_load` and `energy` `null` after a withdrawal (the review's
  should-fix 3; the text is accurate either way).
- **Worth fixing with it:** an exact list closes both gates at the next policy bump unless that PR adds its version
  too. Either keep the rule "every later version that still names the data appends itself" (OPERATIONS → A new
  policy text) or switch to a minimum version (`>= "2026-11-28"`, dates compare as strings).
- **Deferred items checked (D305-D314):** D308's "no published privacy version names the rating yet" is overtaken:
  2026-11-26 §3 already names the workout rating and "the training load of workouts without heart rate"; the flag
  rule (`recovery.checkin` as kill switch) stays. D306, D307, D314 are in the bundle. D305, D309-D313 defer nothing to
  a privacy version. **Not in the bundle:** CGM, N2R and coaching (deferred by D290, "their data model may still
  move", not in D305-D315 and not the user's decision A); a later version describes them.

**Amended 2026-11-29 (after #266, #267 and D316 merged).** #274 is merged with `main` (not rebased: a merge commit, so
the reviewed commits stay) and sets the one list, `profileBodyPolicyVersions` in `model/account.go` (#267 shares it, no
second copy), to `"2026-11-28"`. The exact match stays (a minimum version would also open both gates for a later text
that no longer names the data); the rule "every later policy PR adds its version" is a comment at the list and a line
in OPERATIONS → A new policy text. Pinned by `TestNamesProfileBody`, `TestProfilePolicy20261128` (a 2026-11-28 consent
sets `sex`/`weight_kg`, a 2026-11-26 one is `403`, a clear needs none, D316) and `TestSyncFitnessTypes`, which now
runs on the real list (2026-11-28 stores the three types with the flag, 2026-11-26 does not). The text needed no
change: D316 makes §3's "you can change or remove" hold after a withdrawal too.

## D316 — Clearing sex or weight needs no consent (D306's open item, #266, 2026-11-28)

- **Context:** D306 gated a `PATCH /v1/me` with `sex` or `weight_kg` on consent to a policy version that names them,
  a `null` included, so an account that set them and then withdrew (or moved to a version that does not name them)
  could remove them only by deleting the account. #274 (privacy 2026-11-28) adds the first naming version after
  #266 and #267 merge; its lead recommended this before that, and it was accepted.
- **Decision:** only a **value** needs the consent: `model.UserPatch.SetsProfileBody` (was `ChangesProfileBody`) is
  `sex` or `weight_kg` non-null. A body whose `sex` and `weight_kg` are absent or `null` takes neither the handler's
  check nor the store's (`requireProfileConsent` under `lockApply`), so the clear is a plain update of `users.sex` and
  `weight_manual_kg`/`weight_manual_at`. Removing data never needs consent (GDPR Art. 7(3), 17). A body that sets one
  and clears the other is still refused whole (`403 consent_required`, nothing applied), as any refused body is.
- **Not chosen:** `RevokeConsent` clearing both. A withdrawal of the health-processing consent is not a request to
  erase the profile; the user keeps the choice, and the clear stays available after any policy change.
- **What a clear removes:** `sex` and the manual weigh-in. A HealthKit weigh-in is not touched (it is a sample, removed
  in Apple Health, D306) and is shown only with a naming consent and `sync.fitness_types`, so after a withdrawal the
  three weight fields read `null`.
- **Pinned by** `TestProfileClearWithoutConsent` (after `RevokeConsent`: sets and mixed bodies `403` with the stored
  values unchanged; `{"sex":null}` and `{"weight_kg":null}` `200` with the columns `NULL`), `TestProfileGoalAndDefaultConsent`
  and `TestProfilePatchValidation`. API.md: `PATCH /v1/me`, the `code` table, the Swift comment and a changelog entry
  (relaxes a refusal; no shape changes). Rollback: revert; no migration.

## D317 — The smoke has two todays: the synthetic (UTC) day and the user's day; the product keeps the user's (2026-11-29)

- **What broke:** main's CI on 8d42b04 (#266, run 46200139309) ran at 23:08–23:17 UTC on 2026-11-28, already 2026-11-29
  in Berlin. `make smoke` refused the `sleep-debt` card dated 2026-11-29 (`check_api.py`: `day <= TODAY`, TODAY the
  runner's UTC date), and `TestAdminMerge` expected the merge's `rescore.from` on the sample's UTC day (2026-11-25)
  where `rescoreRange` gave its Berlin day (2026-11-26). #266's own PR run was green earlier that day.
- **Which side was wrong: the tests.** Every day in the contract is the user's local day (API.md: `days_touched`,
  `steps`, the sessions' day), and the insights handler and `rescoreRange` use it. Nothing in the product changes.
- **The smoke's days:** `synth.py` lays its days on UTC midnights, so `smoke.sh`'s FROM/TO are UTC dates on any machine
  (`scripts/lib/smoke_days.py`; before, `date +%F` was the machine's zone, which broke a Berlin laptop between 00:00 and
  01:00). Where `check_api.py` checks the product's own today (the cards' day, `GET /v1/me/sync`'s `today.day`, that
  day's `scoring_state`), it compares with the user's day from `GET /v1/me`'s `tz`.
- **Not chosen:** anchoring `synth.py` on the user's midnights. In that hour the user's today has no finished night yet,
  so the checks on today's sleep could not hold whichever way the data is laid.
- **Pinned by** `TestTodayInAtTheDayBoundary` and `TestRescoreWindow` (`cmd/api/day_boundary_test.go`, the pure
  `todayIn` and `rescoreWindow` split out of the handlers) and `scripts/tests/smoke_days_test.sh`: the clock in the hour
  either side of local midnight, Berlin (east of UTC) and Los Angeles (west), in winter, summer and the days of the
  four 2026 clock changes; the merge rows' first record lies 72 hours back, across the change for some.
  Rollback: revert; no migration, no contract change.

## D324 — Training load: average-heart-rate workouts, what the rollup saw, a count-only read, the year-1 clamp (2026-11-29)

Numbered D320 until #268 merged main after #276 (#276 holds D320, migrations 0073 and 0074); the architect assigned
D324, and #268's migration is 0075. D321 keeps its number.

- **Context:** the adversarial review of PR #268 (D308) found four holes in the cardio read and one in the rounding. Additive on the contract,
  computed on read, no migration, no model version.
- **Average-heart-rate workouts count.** A visible, non-Train workout with an `avg_hr` and fewer than two usable
  heart-rate samples has its load from scoring's `LoadFromAverage` (D9), stored in `workouts.trimp`; the day's
  `daily_scores.trimp` integrates samples only and never holds it, and D308 ignored the rating because `avg_hr` is
  present, so the workout was zero cardio load and, with the flag off, not even a data day. The read now adds the
  *stored* `workouts.trimp` (null: not scored yet, zero) to that local date's cardio and marks the date a
  heart-rate data day, flag on or off: it is scoring's own number, not a second formula in the API, and it is not a
  rating, so the kill switch (D298, D299) does not apply. A rating still never adds on top of an `avg_hr` or samples.
  Not chosen: recomputing it in the API (a second copy of the calibration), or a new `daily_scores` column (a migration
  and a rescore for a number that is already stored).
- **Only what the rollup saw.** Eligibility used the live samples while the day's TRIMP is the stored rollup: samples
  uploaded after the day was scored suppressed the rating before the rescore put them into `daily_scores.trimp`, so a
  60 minute workout at RPE 8 lost about 115 from every window until the rescore ran. A sample now counts only if
  `samples.created_at <= daily_scores.computed_at` of the score row of the sample's local date (no row: none counts).
  A sample's load lives in the row of its own date and ingest rescores only that date, so a workout across local
  midnight is judged per date: a rated 23:58-00:40 workout whose after-midnight samples arrive late is rescored on the
  next date only, and judging them by the start date's older `computed_at` would count the rating on top of the next
  date's TRIMP until the start date is rescored. The window is cut at local midnights, one stretch per date.
  Before the rescore the rating or the average counts, after it the samples in the day's TRIMP do, so the sum never dips. The limit:
  a sample whose transaction commits after the scoring run read the samples (older `created_at`, invisible to the run)
  is counted by neither side until the rescore its own event triggers; it is transient and bounded by that rescore.
  Not chosen: a per-sample "scored" marker (a write path in scoring and a migration for a transient case).
- **Count only.** The batched read shipped every heart-rate sample of every window to the API to run
  `WorkoutSamples` there. `HeartRateCountsInWindows` returns one count per window and does the same selection in SQL:
  per UTC clock hour (`floor(epoch / 3600)`, Go's `Truncate(time.Hour)`) inside the whole-hour window the source with
  the most samples, ties to the byte-wise smallest name (`COLLATE "C"`), then the samples starting in
  `[start, end + 1µs)`. Only samples created by the `computed_at` of their own local date exist for it (the window comes
  as one stretch per local date, `HRSeen`; a date without a row has no stretch), and the source selection runs over
  those only. The eligibility is `count >= 2`. Parity with
  `scoring.WorkoutSamples` is pinned by a store test with hand-computed cases and an api test against scoring on the
  same random rows; if `DedupSources` changes, the SQL changes with it.
- **Year-1 clamp.** A score row on 0001-01-15 put the lookback at 0000-12-19, which Postgres rejects: `500` on both day
  reads. The lookback's first day stops at 0001-01-01 (a date string, which is what the date column takes); the padded
  workout bound is a timestamp and needs no clamp. Non-finite load sums count as zero (`loadMicro`).
- **Decimal rounding.** `trainingLoadPart` rounded binary floats: acute 13.2 with 27.4 on the older days gives chronic
  10.15, which float64 rounded to 10.1 (band to 13.1, `above`) where the documented decimal rule gives 10.2 (13.3,
  `optimal`). Each sum is now snapped to whole millionths and every rounding after that is integer arithmetic, half up
  (SCORING.md → Training load). Pinned in `internal/scoring/trainingload_test.go`.
- **Queries:** still a fixed number per request: the day values (with `computed_at`), the flag, the workouts (with
  rating and stored trimp, whether or not the flag is on; ratings are ignored while it is off), one count read when any
  workout needs it, the first completed session.
- **Pinned by** `TestDaysCountAverageHeartRateWorkouts`, `TestDaysLookbackStopsAtYearOne`
  (`cmd/api/trainingload_test.go`) and `TestTrainingLoadWorkoutsCarryStoredTRIMP`
  (`internal/store/trainingload_test.go`). Rollback: revert; nothing stored changes.
- **Superseded in part by D321 (same day, same PR):** "Only what the rollup saw" and "Count only" above are
  replaced by the rows' own record of the curves they integrated (`daily_scores.hr_workouts`); the `computed_at`
  judgement, `HeartRateCountsInWindows` and the tests that pinned them are gone. The average-heart-rate rule, the
  year-1 clamp and the decimal rounding stand.

## D321 — Training load: a workout's fallback follows what each rollup integrated (`daily_scores.hr_workouts`) (2026-11-29)

- **Context:** the second adversarial review of PR #268 found that D324's eligibility re-derived the sample counts in
  SQL and so differed from what the daily scorer integrated: (1) the requested end date limited the score rows read, so
  a workout on D across midnight got its fallback in a read ending on D but not in one through D+1 (list and day view
  disagreed); (2) the SQL picked one source per UTC hour across both local dates where the scorer picks per date
  (`Strain(hrPoints(DedupSources(the date's samples)))`): (a) in Asia/Kolkata (+05:30) three source-a samples just
  before midnight beat two source-b samples inside a workout just after it, so D+1's row integrated b while the API
  also added the fallback; (b) one sample on each side of midnight counted 2 and suppressed the fallback although
  neither row integrated a pair, so the load was dropped; (3) deleting one of two samples dropped the live count at
  once while the row's trimp kept the curve until the rescore: the load was doubled; (4) the count query's cost on
  dense histories was never measured.
- **Decision (the root fix, by the lead):** the rollup records which curves it integrated, and the API reads that
  record instead of recounting. Migration **0075** adds `daily_scores.hr_workouts uuid[]`. The scorer's strain step
  computes `scoring.HRCoveredWorkouts(day, workouts)` from the same de-duplicated slice `Strain` integrates: a workout
  is covered by the date when at least 2 of the date's samples start in `[start, WorkoutWindowEnd)` (two is where
  `workoutLoad` has a curve instead of the average). The workouts are this date's and the day before's that reach into
  it (a second `WorkoutsBetween` with a one-day lookback, for this list only; `out.workouts` and its uses are
  unchanged); hidden duplicates are included, the API looks only at visible ones. The list is sorted byte-wise and
  stored through the daily upsert with the row's trimp; an empty list is stored as `{}`, never NULL. The API reads
  `hr_workouts` with the day values through **the day after the last row** (so the next date's coverage of a workout
  that crosses midnight is always seen), and adds a candidate's fallback (the stored average-heart-rate `trimp`, or
  the rating's TRIMP) only when no row read covers it (`scoring.HRCoverage`). The extra date is never summed:
  `TrainingLoadOn` walks back from each row's own date only (pinned by `TestTrainingLoadOnIgnoresLaterDates`).
- **Why it holds:** ingest rescores a sample's own date and, for a workout, its start date and +24 h; deletions rescore
  the same dates. A row's list and its trimp are written in one statement, so they always describe the same curve: on
  a deletion the row keeps both until its rescore (no double); a late sample on D+1 rescores D+1, which then lists the
  workout; a late upload's fallback counts until the rescore swaps it for the curve (no dip, D324's property kept).
  Finding 1 goes because every read sees D+1; finding 2 because each date judges its own de-duplicated samples, as its
  `Strain` did; finding 3 because the decision moves with the trimp, not with the live samples. **Finding 4 is gone:**
  `HeartRateCountsInWindows`, `HRWindow`, `HRSeen`, `seenSpans` and the `computed_at` plumbing are removed; the read is
  one more column on the day-values query (and one more date), no sample is read on the request path.
- **NULL semantics (rows rolled up before 0075):** such a row says nothing about which curves its trimp holds. A NULL
  row with a **positive trimp** covers every workout whose window touches its local date (start date through the date
  of `end`): the fallback is withheld, so the load can be short until the row is rescored, never counted twice. A NULL
  row with **no trimp** covers nothing: it integrated no curve (`strainScore` stores a trimp only with heart-rate
  minutes; a zero trimp holds no load to double), so a phone-only date keeps its ratings and average loads. This
  refines the lead's default ("a NULL row covers every workout that starts on its date"): the default would withhold
  every rating on every pre-0075 date, including the phone-only dates that ratings are for, and would miss a NULL D+1
  that may hold the after-midnight part of D's workout; the refinement withholds exactly where a double is possible.
  A date without a row covers nothing (unchanged).
- **The crossing workout's stored load (code-reviewer should-fix 2, same PR):** `workoutLoads` stored only the loads of
  the workouts that start on the scored date, and a change on D+1 alone (a sample added or deleted after midnight)
  rescores only D+1. The stored `workouts.trimp` of D's workout across midnight then kept its old curve, and the
  fallback added that stale number: one sample at 23:50 and one at 00:10 store the two-sample curve; after the 00:10
  sample is deleted the load must become the average heart rate's. Now the strain step also stores `workoutLoad` for
  the workouts of its one-day lookback whose `WorkoutWindowEnd` is after the date's midnight (`crossingLoads`), with
  **the resting HR of the workout's own start date** (`strainRHROn`: the same `restingHR` and resting-HR baseline D's
  rollup uses), so whichever of D and D+1 is scored last stores the same number and a rescore is idempotent.
  `out.workouts` (duplicates, the details' `workouts` count, sessions) is unchanged. **No stored number moves** for
  data that was scored with both dates after its last change: the golden files gained only the new `hr_workouts`
  field (`GOLDEN_MODE=additive`, the field digest moved, the input digests and every stored value did not), so no
  model version bump. Pinned by `TestEngineCrossingWorkoutFollowsADeletionAfterMidnight` (through
  `ApplyHealthKit`'s deletion path, which queues D+1 alone; it also answers the nit that the API's deletion test
  deletes in raw SQL within one date).
- **Backfill (required after the deploy):** training load is new on main, so at the deploy every `daily_scores` row
  has `hr_workouts` NULL. On a date with a heart-rate `trimp` the NULL rule withholds the ratings and average-heart-rate
  loads of its workouts until the row is rescored: the load reads short (never doubled) until then. A rescore writes
  the lists; nothing else moves (no model version bump, the column is new and no response shows it). **Production
  (Cloud Run) has no bulk runner** (D246: `scripts/rescore_all.sh` is kubectl only and no Cloud Run job runs `scoring
  rescore`), so the command is per account, with that account's own access token, once (one request a minute per
  account, up to 400 calendar days):

  ```bash
  curl -fsS -X POST https://api.ryftlab.de/v1/recompute -H "Authorization: Bearer $ACCESS_TOKEN" \
    -H 'Content-Type: application/json' \
    -d "{\"from\":\"$(date -v-399d +%F 2>/dev/null || date -d '-399 days' +%F)\",\"to\":\"$(date +%F)\"}"
  ```

  Locally `RESCORE_LOCAL=1 scripts/rescore_all.sh 400` (the `scoring rescore -days 400` subcommand). An account whose
  token the operator does not hold gets its lists from its own recompute (the app's profile) or date by date as its
  syncs rescore them; every new event rescores its dates anyway. **Open:** an operator-side backfill for every account
  (a scoring-tick pass over rows with `hr_workouts IS NULL`, as the pass over days behind their history, or a Cloud
  Run job for `scoring rescore`) is not built; STATUS.md lists it.
- **Residual edges:** (a) a workout window longer than a day: the scorer looks back one day and the API reads one
  date past the last row, so a curve on the second date after the start is not seen (the fallback can then add on top
  of it). (b) The ≥ 2-samples rule counts samples, not usable minutes: `Strain` caps a gap at `maxSampleGap` (5 min),
  so two samples an hour apart cover the workout with 5 minutes of curve; and one sample inside the window still
  integrates its pair with a neighbour outside it while the fallback counts too. Both are as `workoutLoad` has always
  decided (curve vs average), so the day and the workout agree. (c) A rollback to an image before this one: its upsert
  leaves `hr_workouts` as it was while it rewrites the trimp, so a row it rescores can carry a stale list until the
  next rescore by this image (as `knownCalibration` handles for the calibration columns; not handled here, a transient
  case). (d) A sample whose transaction commits after the scoring run read the samples is in neither the trimp nor the
  list until its own event's rescore: its workout's fallback counts meanwhile, which is the right answer for the stored
  trimp. Accepted after code-reviewer's pass on d5cdbfe: (e) `cmd/ingest/main.go`'s `touchedDays` adds a workout's
  start + 24 h, not the next local date (pinned as is by D178). On a spring-forward night (D+1 is the 23-hour day) a
  start after 23:00 plus 24 h falls on D+2, so D+1 is not rescored when a workout across midnight syncs after its samples: D+1's `hr_workouts`
  then lacks it, and its load is counted twice (D+1's curve and the fallback) until D+1 is touched again. (f) No DST
  tests for `Covers`, the scorer's one-day lookback (and `crossingLoads`) or `touchedDays`; all three step by local
  calendar dates (`AddDate`, `time.Date` with the day + i) except `touchedDays`' + 24 h, but no test pins a 23- or
  25-hour day. (g) Rolling-deploy overlap: while Cloud Run shifts traffic, an old scoring revision can rescore a date
  and write its trimp while the list stays the one the new image wrote (the old upsert leaves `hr_workouts` alone), so
  that row's list can describe an older curve until the next rescore by the new image; transient, like (c). (h) Launch
  state: every row is NULL after the deploy (training load is new on main), so on dates with heart rate the ratings
  and average-heart-rate loads are withheld until those rows are rescored; the rescore is a required post-deploy step
  (Backfill above), not an option.
- **Not chosen:** keeping the SQL recount and patching each case (it re-derives the scorer and drifts with it); a
  per-sample "scored" marker (a write path on samples for every rollup); storing per-workout coverage on `workouts`
  (a workout's coverage belongs to each date's row, and a date is rescored without its workouts' start date).
- **Grants:** none needed: `daily_scores` grants are table-level (0009: scoring `SELECT, INSERT, UPDATE`, api
  `SELECT, DELETE`); notify's column grant (0015) does not include it. Account deletion removes the rows with the
  column; the merge rescores the kept account's days, which rewrites the lists.
- **Pinned by** `TestHRCoveredWorkouts`, `TestHRCoveredWorkoutsPerDate`, `TestHRCoverageCovers`,
  `TestTrainingLoadOnIgnoresLaterDates` (`internal/scoring/hrcoverage_test.go`), `TestEngineStoresHRCoveredWorkouts`
  and `TestEngineCrossingWorkoutFollowsADeletionAfterMidnight` (`internal/scoring/hrcoverage_engine_test.go`), `TestUpsertDailyScoreStoresHRWorkouts`,
  `TestTrainingLoadReadsAreUserScoped` (`internal/store/trainingload_test.go`), `TestMigrateDailyHRWorkouts`
  (`internal/db/migrate_hr_workouts_test.go`: NULL on older rows, the service roles' access, a rerun) and, per finding, in
  `cmd/api/trainingload_test.go`: (1) `TestDaysAgreeOnAWorkoutAcrossMidnightWhateverTheEnd`, (2a)
  `TestDaysCompetingSourcesAcrossMidnightCountOnce`, (2b) `TestDaysOneSampleEachSideOfMidnightKeepsTheFallback`, (3)
  `TestDaysSampleDeletionNeverDoublesTheLoad`; plus `TestDaysLateSamplesReplaceTheFallbackAtTheRescore` and
  `TestDaysRowsBeforeTheListWithholdTheFallbackOnlyOverACurve`. Rollback: revert the code; migration 0075 stays
  (additive), nothing reads the column then.

## D318 — Nutrition ETL writes are pinned to the dry run's archive, staged before the first write, and may retire superseded Foundation foods (2026-11-29; amends D313)
Codex's adversarial review of #272 (at 5050461) found four gaps; all four were confirmed (log:
`docs/work/2026-11-27-etl-followups/review.md`).
- **The archive a write reads is the one the dry run read.** A write of an official USDA download needs
  `--foundation-sha256`/`--sr-legacy-sha256` (the dry run's `sha256`), compared on the downloaded bytes before
  extraction. A mismatch fails at once, with no retry: rerun the dry run. A ZIP whose `FoodData_Central_<kind>_csv_<date>`
  folder names a date strictly before the release's (and neither date is a prefix of the other) is stale and retried
  like an incomplete one. The URL's date alone does not prove the content.
- **Stage first, OFF last.** Every selected source is resolved and checked before the first `load_batch`: the OFF
  revision, the BLS extract, every USDA archive and the superseded list. Then the USDA kinds, BLS and OFF are
  processed in that order, so a failure in the small local sources comes before OFF writes. The residual risk: a DB
  error, or a failure while OFF streams, after earlier sources committed. Batches are idempotent and a rerun completes
  them.
- **The job's default execution is a dry run.** The Terraform default args drop `--write`, so the job and the monthly
  schedule print digests and counts. A write is always explicit, per source, with `--args`. Not chosen: pinning
  digests in tfvars, which would turn every USDA release into a Terraform change, and unattended unpinned writes,
  which is the gap above.
- **BLS mass guard counts fibre.** BLS `CHO` excludes fibre (D313), so with `bls=True` the 105 g guard is protein +
  carbohydrate + fat + fibre, checked before any energy path. One extract row flips: H764400 Sojamehl vollfett
  (107.8 g plus 4.9 g of water) is now `macro_mass_exceeds_105_g`. The extract gives 7,104 accepted, 16 rejected and
  20 skipped. The copy written before stays in the catalog unchanged. `bls2` is kept (unreleased).
- *(Withdrawn by D323 before merge: no retirement mechanism, no migration 0074. The bullet stays as history. The
  0074 on `main` is #276's `provider_inbox.consent_id` (D320), unrelated to this withdrawn grant.)*
- **Superseded Foundation foods: the mechanism, with an empty list.** `foundation_superseded.v1.json` lists
  reviewed `{fdc_id, successor_fdc_id, release, ndb_number}` entries. An entry is applied only on a `--full`, staged,
  digest-pinned official Foundation release equal to its `release`, whose rows contain the successor (accepted) and
  not the predecessor. The predecessor's food must have a Foundation source, no owner, no other visible source, and an
  active successor. Staple IDs are refused. Applying an entry sets `nutrition.foods.status='inactive'`; nothing is
  deleted, and logged meals are snapshots. Migration 0074 grants the ETL role `UPDATE (status)`, and RLS `etl_foods`
  keeps owned foods out of reach. Known limits: the role cannot see `ryft`/`user` sources (`etl_sources`), so the
  reviewer checks that before listing an ID. A food USDA republishes stays inactive until the migration owner
  reactivates it. The list itself was not derivable here (no network): it is a later ticket that compares
  `foundation_food.csv` of 2026-04-30 and 2026-10-29 by NDB number.
  Rollback: revert, and pin the previous ETL image. 0074 is a grant only and can stay.

## D319 — A consent grant makes its version current, also after a policy rollback (2026-11-29)

- **What broke:** `GrantConsent` inserted a `health_processing` row only when no unrevoked row of that version existed.
  The user's current consent is the **newest** unrevoked row (`userColumns`, `requireProfileConsent`: `ORDER BY
  granted_at DESC LIMIT 1`), and the gate (`gate.Consented`) compares it exactly with the one `PRIVACY_POLICY_VERSION`
  the revision requires. A user who granted 2026-11-26 and then 2026-11-28 during a policy rollout, with the services
  then rolled back to the revision that requires 2026-11-26, got `204` from `POST /v1/me/consent {2026-11-26}` and no
  row: the newest stayed 2026-11-28 and every sync was `403 consent_required`. The user could not get out of it.
- **Decision:** a grant is a no-op only when the requested version already is the newest unrevoked grant (the same
  ordering as the readers); its `granted_at` stays then. Otherwise it inserts a row, which becomes current. Older rows
  are not revoked: the history stays, and the 2026-11-28 grant is current again by a later grant of its version, which
  now inserts too. `granted_at` is `clock_timestamp()`, taken after `lockApply`, not the transaction's `now()`, so two
  grants that wait for each other are ordered as they run (before, the one that started first could get the older time
  and lose to the one it waited for). No migration: `consents` has no unique index, only the partial `consents_current`.
- **Other readers:** `requireProfileConsent` has the ordering of `userColumns`, so it follows. `MergeUsers` only asks
  whether a side has an unrevoked consent and copies the newest, so it is unchanged. No `API.md` change (`204` as before;
  the contract never promised that a grant of an older version leaves the newest as it is).
- **Order of merging:** this must land and be deployed **before #274** (privacy 2026-11-28) merges. #274's rollback
  target is the revision that requires 2026-11-26, and that revision must already contain this fix, or a user who
  granted 2026-11-28 is locked out by the very rollback.
- **Pinned by** `TestConsentGrantAfterRollback` (2026-11-26, 2026-11-28, 2026-11-26 again: the current consent is
  2026-11-26; a rerun inserts nothing and keeps `granted_at`; the roll-forward grant is current again; a grant after a
  withdrawal inserts) and `TestConsentHistory`. Rollback: revert; no migration.
- **Amended after Codex's review of #276 (three findings, each first reproduced red in CI against the unfixed code):**
  - **A delayed grant from the retiring revision** (the old API checked `policy_version` against its own 2026-11-26
    and then waited for the lock while the user's 2026-11-28 grant on the new revision committed) would have
    replaced the newer grant. In the database it looks exactly like the rollback grant. What tells them apart is
    what each request **saw**: the auth middleware reads the user row, consent included, at the start of every
    request. `GrantConsentSeen` (the handler's grant) records only when the current consent under the lock is
    still the one the request saw, or when it already is the requested version (a no-op). Otherwise the request is
    **superseded**: nothing is recorded, `204` as before #276, and `ryft_consents_total{action="superseded"}` counts it.
    The rollback grant saw 2026-11-28 and lands; the delayed one saw the state before 2026-11-28 and does not. A
    withdrawal that committed after a grant request read the account also wins (the conservative side). **No
    shared active-policy marker:** it would have to move back with deploy.yml's rollback, which is a second
    source of truth and needs a migration. The seen-check closes the case the marker would close. The leftover:
    an old instance takes a request before the traffic switch and reads the user row only after a 2026-11-28 grant
    committed elsewhere (a second device). That needs a stall of seconds between Cloud Run's routing and the auth
    read, bounded by the api's request timeout (`timeoutSeconds: 60`). The result heals itself: `GET /v1/me` shows
    2026-11-26, the 2026-11-28 app asks again, and that grant sees 2026-11-26 and lands. Accepted.
  - **A waiting withdrawal stamped before the grant it withdraws:** `revoked_at` was `now()`, the waiting
    transaction's start. It is now `GREATEST(clock_timestamp(), granted_at)`, taken after the lock.
  - **A database clock step:** a grant's `granted_at` is `GREATEST(clock_timestamp(), current granted_at + 1 µs)`.
    A later grant is always the newer one, and no user has two unrevoked rows with the same `granted_at` from a
    grant. Ties were possible only from other writers, and those leave a single unrevoked row: the merge copies one
    row into an account with none, and the smoke SQL revokes the others.
  - **One selection:** `currentConsentSQL` (newest unrevoked by `granted_at`) is read by the grant, the sync's and
    the recovery writes' recheck (`requireGrant`) and the profile gate (`requireProfileConsent`) through
    `currentConsent`. `userColumns` (the confirmation read, `GET /v1/me`) and the SQL functions of 0046–0049 use
    the same order. Applied migrations are not edited, so the rule lives in the writers' invariant.
    `TestConsentGrantAfterClockStep` checks that the three agree.
  - **Pinned by** `TestConsentDelayedGrantFromRetiringRevision` (two connections and the lock; also the rollback,
    double-tap and withdrawal cases), `TestConsentRevokeAfterWaitingGrant` (two connections) and
    `TestConsentGrantAfterClockStep`.
- **Amended after Codex's second pass on #276 (four findings, each first reproduced red in CI against 81aa6f1):**
  - **A withdrawal undone by a delayed grant.** The seen-check compared consent states, and "no consent" before
    another device's grant and withdrawal equals "no consent" after them. A grant read before both would land
    and undo the withdrawal. Fix: a **durable per-account consent revision**, `users.consent_rev` (migration
    `0073`, `bigint NOT NULL DEFAULT 0`; 0070 and 0071 are held by #270 and #271). Every grant that records, every withdrawal (also one with no active grant),
    the merge's consent copy and the smoke SQL move it under `lockApply`. Auth reads it with the user row, and
    `GrantConsentSeen` records only while it is still the revision the request read (a compare-and-set). The
    no-op for an already-current version stays ahead of the check, so a double tap stays `204`. This replaces the
    state comparison rather than adding another special case.
  - **A regrant dated before the withdrawal it follows; a same-time regrant taken for the withdrawn grant.** Grants
    and withdrawals take a **consent event time**, `consentEventAtSQL`: `clock_timestamp()` after the lock, but
    strictly after every `granted_at` and `revoked_at` the account has. Events keep the lock's order across clock
    steps, and two of a user's events never share a time. The rechecks (`requireGrant`) compare grants by their
    immutable **`consents.id`**, which `userColumns` now carries (`model.Consent.ID`, not in JSON). The one selection
    orders `granted_at DESC, id DESC`. 0046–0049 order by `granted_at` alone and pick the same row, because times are unique.
  - **`204` for a superseded grant.** It is now **`409 consent_changed`** (`API.md`, additive error code). Today's
    TestFlight build was checked read-only (`OnboardingCoordinator.agree()`, `ConsentState.consented()`,
    `APIErrorBody`). On `204` it calls `consented()`, which ends a withdrawal and clears the refusal, then starts the
    sync, which is refused `403`. So a `204` would have told the app something false. On the `409` the unknown code
    decodes to `nil` and the consent step shows its generic error. Nothing is recorded locally, and the next tap is a
    new request with a fresh revision, so it lands. Nothing strands: the build treats only `204` as success, and
    the `409` reaches it only in the rare race.
  - **The smoke consent SQL** made a version current only when no unrevoked row of it existed (so A, B, A left B
    current), used the transaction's `now()` and had no final check. Now it is a no-op only when the version
    already is the current consent. Otherwise it revokes every other unrevoked row and adds one, dated by the
    event time, and moves the revision. It raises (all or nothing) unless exactly one unrevoked row, for the
    version, remains. #274 had its own copy (revoke the others, `now()`). This one is a superset, and #274 takes it
    when it merges main.
  - **Residual:** during #276's own rollout the old revision writes consents without moving the revision. A
    grant on the new revision read before such a write lands as in 81aa6f1. This lasts only as long as the traffic
    switch and is accepted. Rollback: revert the code. `0073` stays (an unused column with a default is harmless to
    the old code, which does not read it).
  - **Pinned by** `TestConsentGrantReadBeforeGrantAndWithdrawal` (sequential, waiting on the lock, and an empty
    withdrawal), `TestConsentRegrantAfterWithdrawal`, `TestConsentChangedConflict` (cmd/api) and
    `TestConsentSmokeAccountScript` (forward, back over an older unrevoked row, a clock step, the final check).

## D320 — #276's third Codex pass: four races closed in code, the cutover overlap bounded, no further code round (2026-11-29)

The architect scoped this round: these four findings are fixed in code, the two overlap findings get this record, and
later edge cases get a D-record, not another code round. Each fix was first reproduced red in CI against 10673cd.
- **Auth's consent and revision come from one snapshot** (finding 2). EnsureUser's refresh upsert (and the `MustExist`
  update) could wait behind a withdrawal's `UPDATE users`. Under Read Committed, `RETURNING` then gave the new
  `consent_rev` but the consent subqueries' older snapshot: active consent with the post-withdrawal revision, which a
  POST carried into its compare-and-set. Now the write returns nothing, and a plain `SELECT userColumns` in the same
  transaction reads the row. It is a new statement with one snapshot, and the transaction's row lock keeps every
  later consent write out until it commits. Pinned by `TestEnsureUserConsentAndRevisionOneSnapshot` (both paths).
- **The admin merge keeps the destination's withdrawal** (finding 3). It copied `from`'s active grant whenever `to`
  had no active one, also after `to` withdrew. It now copies only into an account with no `health_processing` row
  and `consent_rev = 0` (never decided). `to` with an active grant is `kept`. Any other `to` is **`withdrawn`**:
  nothing is copied, and the user grants again under `to`. It is a new value of the admin merge's `consent` field
  (an operator route, not `API.md`). Pinned by `TestMergeKeepsDestinationWithdrawal`.
- **DeleteUser takes `lockApply`** after `lockUser`, the merge's order (D302), before it locks the users row
  (finding 4). A withdrawal locks the consent rows and then the users row, and the deletion held them the other way
  round, so the two deadlocked. Pinned by `TestDeleteUserWaitsForWithdrawal`.
- **An inbox revision is bound to the grant it was admitted under** (finding 6). Migration `0074` adds
  `provider_inbox.consent_id`, nullable with no backfill. `StoreInbox` writes the current qualifying grant's id under
  `lockApply`. `lockInbox` applies a revision only while that grant is unrevoked and the current policy still
  qualifies. A withdrawal revokes every active row, so a regrant never revives a revision admitted before it, and a
  policy-upgrade grant without a withdrawal keeps it valid. `granted_at <= received_at` is gone for bound rows, so a
  regrant dated ahead of wall time (`consentEventAtSQL` after a clock step) no longer drops what it admits. Rows
  without a binding (stored before `0074`, or by a rolled-back ingest) keep the time rule. A rolled-back ingest's
  re-push keeps the row's earlier binding. If that grant has been withdrawn, the revision is dropped, which is
  the safe side. `ryft_ingest`'s table-level grant on `provider_inbox` (0042) covers the column. Pinned by
  `TestInboxRegrantAfterClockStep`, `TestInboxRevisionNotRevivedByRegrant`, `TestInboxRevisionSurvivesPolicyUpgrade`
  and `TestInboxRowWithoutGrantKeepsTheTimeRule`.
- **Old and new writers overlapping at a traffic switch (findings 1 and 5): bounded, not fenced.**
  - **How long the overlap lasts.** `deploy.yml` issues `services replace`, which waits for the new revision to be
    ready and then sends it 100% of traffic (`api.yaml`: `traffic`). The rollback is `update-traffic
    --to-revisions=<prev>=100`. After the switch, the retiring revision takes no new request. Only requests it
    had already accepted still run, and the api's `timeoutSeconds: 60` ends each one. So two writers overlap
    for at most 60 s per switch.
  - **Finding 1** (a legacy `DELETE` that does not move the revision, between a new POST's read and its lock)
    needs, within that minute, a withdrawal on one device in flight on the old revision and a grant on another
    device of the same account on the new one. It exists only at #276's own rollout and at a revert past #276;
    #274's rollout and rollback are between two revision-aware binaries.
  - **Finding 5** (a retiring revision-aware request that stalls before its account read) needs the same minute.
    Its result is an older policy's grant made current, which the new revision's exact gate refuses: no
    processing, only a re-prompt that heals it (D319). No privacy harm.
  - **No pause switch:** none exists, and a new one would be read only by the new binary. The old writer is the
    one that matters, so a flag cannot fence it. A shared policy-activation generation (Codex's fix for 5) is the
    marker D319 already rejected: a second source of truth that `deploy.yml`'s rollback would have to move.
  - **Detection instead:** one read-only query after #276's deploy, and again after any revert past it (STATUS →
    the #276 entry). It lists accounts with a withdrawal inside the deploy window and a later-inserted grant, dated
    within two minutes of it, that is still active. It matches by `id`, not by time, because a legacy grant that
    waited behind the withdrawal is dated at its transaction's start. Those are the only accounts that finding 1
    can have reached. Expected: none. For each row, ask the tester; if they
    meant to withdraw, they withdraw again in the app, which `DELETE /v1/me/consent` records with the revision.
- **Accepted leftovers (the reviews of this round):**
  - **Unbound inbox rows.** Rows without a binding keep the time rule, and with it the old clock-step revival of a
    revision after a regrant. Only rows stored before `0074`, or by a rolled-back ingest, have no binding.
  - **A withdrawal on the merged-away account.** A merge into a `to` with an active grant keeps that grant, even when
    `from` withdrew later (behaviour from before #276). Operator rule: if the dry run shows `consent: kept` and
    `from` has withdrawn, do not merge until the user grants again under `to`.
  - **Other `RETURNING userColumns` writes.** `push.go` and `store.go`'s settings update can still mix snapshots the
    way EnsureUser did. `ConsentRev` is never served, and the grant takes it from EnsureUser alone, so this is
    harmless.
- **Rollback:** revert the PR. `0073` and `0074` stay; both columns are additive and nullable or defaulted, and the
  old code does not read them.
- **Codex's final pass (on 248bbf7): one fix, one accepted risk. No further Codex rounds on #276.**
  - **Fixed: the grant's precondition is the first read's revision.** The first bullet above went one step too far.
    EnsureUser returned the consent and revision of its second `SELECT`, after the last-seen refresh. That refresh can
    wait for a withdrawal, so a POST that read revision N, with the grant active, carried N+1 and passed the
    compare-and-set: it undid a withdrawal it never saw. For an existing row, EnsureUser now keeps the consent and
    `consent_rev` of its first read, a single statement and so one snapshot. The refresh supplies only the other
    fields. A new row has no earlier read, so its insert's read is the first. `TestEnsureUserConsentAndRevisionOneSnapshot`
    now posts `GrantConsentSeen` with the revision EnsureUser returned. The withdrawal survives and the grant is
    `ErrConsentChanged` (red in CI against 248bbf7 first).
  - **Accepted, not fixed: a legacy `DELETE` with no active grant during the cutover overlap.** The pre-#276 `DELETE
    /v1/me/consent` revokes active rows and does not move `consent_rev`. With no active grant it changes nothing at
    all. Suppose a new-revision POST reads the account, and a legacy `DELETE` from another device runs before the
    POST takes its lock. Then the grant lands, and the user's later withdrawal is lost. The new code cannot see that
    withdrawal, because it left no row and no revision. **The cutover check above cannot detect it either.** It looks
    for a revoked row, and this case writes none. The case needs one user to tap Agree on one device and Withdraw on
    another inside the ≤60 s overlap of #276's own rollout (or of a revert past it). We accept that as residual risk.
    If a tester reports it, the remedy is the same: withdraw again in the app, and the new code records the revision.

## D322 — Codex's adversarial review of #274: a version switch is exact, so the smoke switches with it; the conservative readings (2026-11-29)

Numbered D318 until #274 merged main after #276 (#272 holds D318 and D319, #268 D320 and D321). Codex reviewed #274
at 881d2cd read-only. platform-lead checked each finding against the code
(`docs/work/2026-11-28-privacy-bundle/codex-triage.md`, which lists each finding with its class).
- **The consent gate is an exact match on the newest unrevoked grant** (`gate.Consented`). The smoke tooling said
  "any unrevoked consent" and only warned. Now the preflight (`smoke_auth.py prepare`, before the migration) and
  the post-rollout smoke fail on a mismatch. `consent_smoke_account.sql` makes the given version the smoke
  account's only current consent, which it may do because the account is synthetic (D286), so it switches
  forward before the merge and back after a rollback. Without this, a bump with the old grant fails after the
  traffic switch and rolls back, and a pre-seeded grant cannot be switched back. Since the merge with main the file
  and its test (`TestConsentSmokeAccountScript`) are #276's (D319, D320): the same switch, also dated and revised
  as the app's own grant and withdrawal.
- **A grant after a rollback must make its version current** (D319, #276). #276 merged and deployed
  **before** #274, because #274's rollback target must already contain it.
- **Text:** health data names Art. 6(1)(a) next to Art. 9(2)(a). The sync position (`nutrition.wearable_sync_cursors`)
  and the sync log line (installation ID, record counts) are disclosed. The sync event's duration is described as
  what the app shows. Health data is erased on request after a withdrawal, within one month (Art. 17(1)(b)).
- **The user's open questions, with the default in force until answered:**
  - A 2026-11-28 grant from an older build does not cover the new types. The build that uses them records a new
    grant, and `sync.fitness_types` stays off until then.
  - The Nutrition pilot's coaching stays limited to the operator's own accounts until a text names coaching.
  - Erasure after a withdrawal is on request, done by the operator; automatic erasure is a later brief.
- **Not blockers for #274, briefed for later:**
  - B-3: the versioned `privacy_policy_url`, and the site published before the traffic switch.
  - B-4: the pilot's `body_mass` in coaching.
  - B-5: a flag-off that drops streams with a 200. Until it is fixed, nobody is turned off in `sync.fitness_types`
    once turned on.
  - B-6: an erasure tool.
  - B-7: the app's analytics gate on `privacy_policy_version`.
- **The operator sequence** is in #274's body. In short: #276 deployed and D320's cutover check with no rows; seed
  the smoke account's 2026-11-28 grant with nothing else merging; merge; check the deploy and site jobs and
  `make smoke-prod`. On a rollback, roll the site back and switch the smoke grant back to 2026-11-26.

## D323 — Nutrition ETL: no Foundation retirement yet, every source checked before the first write, a digest on every USDA write, OFF written by hand (2026-11-29; amends D318)
Numbered D319 until #272 merged main after #276 (which holds D319). Codex's second pass over #272 (at 137e9e1; log:
`docs/work/2026-11-27-etl-followups/review.md`, round 2). The architect's conservative scope; the remaining medium
items are recorded here instead of another review round.
- **No retirement, no grant.** D318's superseded-Foundation mechanism and migration 0074 are removed before merge.
  `GRANT UPDATE (status)` would have reached every unowned catalog food (OFF, BLS, curated; RLS `etl_foods` checks
  only `owner_user_id IS NULL`), and an inactive food breaks quantity edits and re-logging of saved meal items
  (`makeNutritionItems` → `nutritionFood` rejects inactive IDs). Replaced Foundation FDC IDs stay active beside their
  successors. The later work (a restricted database operation, the reviewed list, a successor mapping for saved
  items) is briefed in `docs/work/2026-11-29-foundation-retirement/brief.md`.
- **Every selected source is read before the first `load_batch`.** The staging phase now also checks the OFF Parquet
  schema (`off_projection`) and reads, normalises and counts every USDA and BLS row into memory (`prepare`); the
  writes then run USDA kinds, BLS, OFF. A bad later-source schema or row leaves the catalog untouched (tests in
  `test_staging.py`). Residual: a database error, or a failure while OFF streams (too large to hold), after earlier
  sources committed; batches are idempotent and a rerun completes them. The Postgres connection now idles while
  USDA and BLS are prepared (seconds; it matters only behind a pooler with a short idle timeout).
- **Every USDA write needs its digest**, a local ZIP included. A local ZIP is copied into the run's staging directory,
  and that copy is hashed, checked and extracted, so the checked bytes are the imported bytes.
- **OFF is written by hand.** The monthly execution stays a dry run (D318), so OFF no longer refreshes by itself. The
  operator (the user) runs the explicit OFF write after a scheduled dry run whose OFF line shows a new revision, at
  the latest monthly; the last imported revision is read from `nutrition.food_sources` (`infra/gcp/README.md`,
  Nutrition, step 5). Not chosen: scheduling an OFF-only write, which would bring back an unattended write before
  OFF has a pin.
- **Known, not fixed (medium or lower):** OFF has no revision pin, so the write resolves Hugging Face's current
  revision, which may be newer than the dry run's (the version string names it; compare before trusting the
  counts). A local `--off-parquet` is hashed in `resolve_off` and read later (local runs only). Both belong with
  any OFF pin, if one is wanted.
- Rollback: revert, and pin the previous ETL image.

## D311 — Read fitness samples on the day routes and store active time (C1 PR 5, 2026-11-27)

- **VO₂ max, its 7-day change and heart-rate recovery are readings.** The two day routes fill
  the three fields only on stored scores, using each sample's start in the caller's local calendar.
  One user-scoped VO₂ max query covers the span from 37 days before the first score to midnight
  after the last. One user-scoped recovery query covers the scored rows' span, with the same end.
  The sample reads keep a fixed query count even across long ranges. Late and deleted samples show
  on the next request. Same-start VO₂ max ties take the larger reading, and the change used the
  original readings before rounding (the shown, rounded values since the amendment below). The
  never-scored placeholder has four `null` fitness fields.
- **Bounds and sources.** As D307 promised, the readers filter implausible values. VO₂ max counts from
  10 to 100 ml/kg/min and recovery from 1 to 120 bpm (0 since the amendment below), both inclusive; a
  value outside is ignored. The tile shows the newest reading from any source. The 7-day change compared
  it only with an earlier reading from the same source (replaced by the amendment below: the value shown
  for day − 7).
- **The read uses the samples already stored for the caller.** The ingest flag and policy gate
  control storage (D307). A day request can return the caller's stored readings after the flag
  turns off (the derived fields only under a covering grant since the amendment below). The feature
  adds no sample-value logging.
- **Active time belongs in the scoring pass.** It already has the de-duplicated heart-rate points
  and reserve used for day Strain, plus the day's workouts and duplicate decisions. Counting the
  union of visible workout time and zone time there keeps raw heart rate off the unbounded day
  range route. Migration 0077 (0071 until the merge with main of 2026-11-30; 0072–0076 were taken) adds a nullable `active_min` with a nonnegative check. `NULL` on
  earlier scores persists until rescore. Active time is a result, so changing it does not trigger
  a rescore of days later in its history window.
- **Model 2026.11.2** records active time. Existing score values stay the same, and `affects` is
  `[]`. Rescoring fills historical active time. The migration can remain if the code is reverted.
- **Split from the contract plan.** The contract's plan (#264, PR 5 row) put all four in the scoring pass,
  and the brief asked for all four on read. Each half takes the cheaper path: the readings on read, and
  active time in the pass, because `GET /v1/days` has no range cap and raw heart rate per request would be
  unbounded.
- **Known edges** (as first merged; both closed by the amendment below). Workouts counted on the day they
  start, so the minutes after midnight of a late workout counted on the next day only through its heart
  rate. After a rollback to an older scoring image, that image's upsert does not write `active_min`, so a
  re-scored row keeps the newer value, possibly stale, under the older `model_version`.
- **Amended after Codex's review of #271 (round 1, five findings, each first reproduced by a test committed
  red; `docs/work/2026-11-27-fitness-contract/review-pr5.md`).** None moves a shipped number: model
  2026.11.2 is this PR's own, so no version bump; the goldens are regenerated for the changed active time.
  - **Consent on read (7).** `vo2max_delta_7d`, `hrr_bpm` and `active_min` are derived for the Fitness
    tiles and are served only while the caller's current consent (the auth middleware's read) is to a policy
    version that covers them: `model.NamesProfileBody`, the one list ingest's Fitness gate and the profile
    gate read; no second list. Otherwise they are `null`, whatever `CONSENT_ENFORCE` says, and the recovery
    samples are not read. `vo2max` is a stored reading synced and counted since 2026-10-31, before D304, and
    stays readable as stored. The storage gate (D307) is unchanged; this closes the read side: a stored
    recovery reading from a covered period is not served under a withdrawal or a non-covering version.
    Smoke is unaffected: it asserts none of the three, and the local stack consents to 2026-11-28.
  - **Active time across midnight (8).** The pass counts every visible workout that overlaps the local day,
    clipped to it: this date's (with the duplicates it decides) and those that started up to `dupLongest`
    (36 h) before midnight and run past it, visible as their own date's pass stored them. On the ingest side a
    workout queues its end date besides its start and the next date (`touchedDays`, the deletion and the
    same-source fold), and a workout **moved** under its id queues the dates it left (old start, the next,
    old end, and the day before when a session sits on it): `movedWorkoutDays` reads the stored times under
    the apply lock before the upsert, and the write's own transaction queues them and writes their ingested
    event, so a failed apply and an identical re-send (which moves nothing) cannot lose them. Edge: a workout
    longer than 36 h that started before the lookback is not counted on its later dates (48 h and stated
    exactly since the verify pass below).
  - **Rollback (9).** The routes serve `active_min` only from rows whose `model_version` is
    `scoring.ActiveMinModel` (2026.11.2) or later, compared as numbers (`ModelAtLeast`): the column an older
    image left behind is `null` until a 2026.11.2 pass rescores the row.
  - **VO₂ change (10).** The change is from the value **shown for day − 7** (that day's own `vo2max`, any
    source), both rounded as shown, as `API.md` promised ("the same value as of 7 days earlier"). The
    same-source rule above is replaced: a device switch is a change the user saw, and the shown change is
    exactly the difference of the two tiles (the 0.1 rounding gap is gone). The window is day − 36 to
    day − 6, as before, and the change still needs a reading in the last 7 days.
  - **Recovery 0 bpm (11).** The reader's lower bound is 0, the bound ingest stores (D312); NaN and
    negatives stay out.
- **Amended after the verify pass on the round-1 fixes (2026-11-30; no blockers; the table is in
  `review-pr5.md`).** No shipped number moves: 2026.11.2 is still this PR's own model, so no version bump.
  - **Active time is stored only under a consent that names it (P1).** The 2026-11-26 policy does not name
    active time; 2026-11-28 does. Scoring computes and stores `active_min` only when the user's current
    consent (the row `GetUser` reads at the start of the pass) is to a version in `model.NamesProfileBody`,
    whatever `CONSENT_ENFORCE` says (`activeGranted`, its own file, so it sits beside #270's `restingGrant`
    without touching it); otherwise the column is `NULL`, and the day's other values are unchanged. A
    consent to an older version clears the column on the day's next pass. The other way round, a grant of
    2026-11-28 does not fill the days already scored without it: they keep `null` until they are scored
    again (a later sync of the day, or the rescore that ships 2026.11.2 if it runs after the grant). Not
    changed here: queuing a rescore on a grant would be a new data flow on the consent route; open in
    `docs/STATUS.md`. **Accepted residual (withdrawn by Codex round 2 below: the value is now rechecked
    under the consent lock): no recheck under the consent lock when the row is stored.** A withdrawal (or a grant of an older version) that
    commits between the pass's read of the user and its upsert leaves the value computed under the old
    consent in the row until the day is scored again. It is never served: the day routes serve
    `active_min` only under a covering current consent (finding 7 above), and that read already sees the
    withdrawal. The read side has its own residual, also accepted: the auth middleware reads the consent
    once per request, so a withdrawal that commits during a request's handling is honoured from the next
    request on (one response window). Unlike #270's resting energy, active time is not rechecked
    under the lock: the served value is what matters, and it is gated on read; active time also feeds no
    other number (not a history input).
  - **VO₂ max stays served under any consent (P2; overruled by the architect in Codex round 2 below).** No code change. Every published policy, 2026-11-26
    included, lists VO₂ max among the collected data, and the tile shows a stored reading as it was
    recorded, with no derivation. Only its 7-day change is new in 2026-11-28 (a derived trend), and that is
    gated with recovery and active time.
  - **Moved dates are queued and announced once (C2).** The write's transaction queues the dates a moved
    workout left and writes their ingested event; the handler no longer adds them to `Apply.Days` (that
    queued them again and named them in a second event). They join the apply's days in the response only
    (`days_touched`, `scoring.queued_days`), and the outbox is flushed when either has days. The double
    queue was harmless (idempotent handler, D100); this removes the second event.
  - **The cross-midnight lookback is 48 h (C3):** `activeLookback` = `dupMargin` + `dupLongest`, the
    longest workout the duplicate decision sees whole. **Remaining edge, exactly:** a workout counts on a
    date only if it started at most 48 h before that date's local midnight, so a workout longer than 48 h
    is not counted on the dates whose midnight is more than 48 h after its start; and ingest queues a
    workout's start date, the date 24 h after its start and its end date, so the dates in between (only
    a workout longer than 48 h has any) are not rescored when it is added, moved or deleted. The goldens'
    longest workout is 17.5 h.
  - **Tests (C1, C6) and a comment (C4).** `TestWorkoutMoveQueuesTheOldDates` adds the write-commits,
    apply-fails, identical-re-send case with an old end date that is not the start + 24 h date;
    `TestDaysRecoverySamplesAreNotReadWithoutACoveringGrant` spies on the handler's statements (a pgx query
    tracer) and finds no recovery read without a covering consent. The comment in `movedWorkoutDays` now
    says that `upsertWorkouts` sorts by (start, id) and why comparing the request's last copy is harmless.
  - **Goldens.** The golden users now consent to 2026-11-28 (`goldenPolicy`) instead of the placeholder
    `golden`, so the files keep pinning `active_min`; no stored value in them moves (the 48 h lookback
    finds no workout the 36 h one missed). The generator has no basal energy, so #270's `resting_kcal`
    stays `null` in the files after the two merge.
- **Amended after Codex's review of #271 at `fcb865f` (round 2, five medium findings; 2026-11-30).** No shipped
  number moves and the goldens stay as they are: 2026.11.2 is still this PR's own model, so no version bump.
  - **The rule for consent races (the architect's, for this PR and the next).** Whatever is **persisted** is
    rechecked under the consent lock (`lockApply`) at write time. A read-only computation in a request admitted
    before the withdrawal committed may finish (in flight, as D320).
  - **VO₂ max under a covering grant only (1).** The architect overrules P2 above: the 2026-11-28 policy lists the
    VO₂ tile and its change as computed. Both day routes serve `vo2max` and `vo2max_delta_7d` only under a covering
    current consent, like recovery and active time; otherwise both are `null` and no VO₂ sample is read
    (`TestDaysFitnessTilesNeedACoveringGrant`, `TestDaysRecoverySamplesAreNotReadWithoutACoveringGrant`).
  - **No change against an unscored day − 7 (2).** `vo2max_delta_7d` is `null` when day − 7 has no stored score:
    no tile was published for it, so there is no value the user saw. The rule is in the pure function
    (`VO2MaxOn(…, weekAgoScored)`, `TestVO2MaxDeltaNeedsAScoredWeekAgo`); the routes read the stored days with one
    `ScoredDaysAfter` query over first − 7 … last − 7, so the query count per request stays fixed
    (`TestDaysVO2DeltaNeedsAScoredWeekAgo`).
  - **Every local date a workout overlaps (3).** Start, start + 24 h and end missed a day a workout covered whole
    when that day is 23 h long (spring forward): 23:30 the day before to 01:00 the day after. One helper,
    `model.LocalDatesOverlapping(start, end, loc)` (stepped by calendar date, an end at local midnight adds no
    date; bounded by active time's horizon, since ingest bounds no workout's length: the start date, every later
    overlapped date whose local midnight is at most 48 h after the start (`model.MaxOverlapSpan`, pinned equal to
    `activeLookback` by `TestActiveLookbackIsTheRescoreHorizon`), and the last overlapped date, so a malformed
    months-long record queues about four dates, not hundreds), now gives the dates on
    insert (`touchedDays`), delete (`deleteWorkouts`), move (`movedWorkoutDays`, the old interval) and fold
    (`planFold`; `TestLocalDatesOverlapping`, `TestPlanFoldQueuesEveryDateTheRemovedCopyOverlaps`,
    `TestWorkoutMoveQueuesTheOldIntervalAcrossAClockChange`). The start + 24 h date (sleep need) and start − 24 h with a session (D178) stay as their own
    rules. C3's queueing edge stays as exact as before: the dates a workout longer than 48 h covers beyond the
    lookback are not queued, and are not counted either; its end date is still queued.
  - **A Train edit across midnight (4).** `rescoreDays` (session edit and delete) queues the dates the old and
    the new interval (`StartedAt` to `scoring.SessionEnd`) overlap, by the same helper
    (`TestRescoreDaysQueuesEveryDateTheSessionOverlaps`). **Remaining edge:** completion announces one date (`session.completed`'s `Day`, the
    start), so a session completed across midnight has its end date rescored only when something else queues
    it; and the training import (`ImportSession`) queues start dates only. Both open in `docs/STATUS.md`; neither
    changes an event shape here.
  - **`active_min` rechecked under the lock (5).** Replaces the accepted residual above, by the rule. Scoring
    hands the grant it computed active time under with the row (`activeGrant`, `store.ScoreRow.ActiveGrant`).
    With a value to store, `UpsertDailyScore` runs in a read-committed transaction that takes `lockApply`, reads
    the current consent and keeps `active_min` only if it is the same grant (by id, `sameGrant`); otherwise the
    row is stored with `active_min` `NULL` and every other column as computed. A withdrawal or a re-grant between
    the pass's read of the user and the write therefore stores nothing. Without a value the write stays one
    statement on the pool. The same shape as #270's resting energy (`restingUnderGrant`), so the two merge side
    by side (`TestUpsertDailyScoreActiveMinNeedsCurrentGrant`, `TestScoreRowCarriesTheActiveGrant`).
- **Amended after Codex's review of #271 at `aafa0eb` (round 3, one high finding; 2026-11-30).** No number moves,
  no model version change, the goldens stay as they are.
  - **Bounded tile reads.** The two day routes no longer load every VO₂ max and recovery sample of the span (with
    its unbounded `unit` and `source` text) into memory: one user-scoped VO₂ statement returns the newest plausible
    reading of each local day in day − 36 … day of every row (`store.LatestSamplePerDay`, a lateral `LIMIT 1` per
    day on `samples_user_type_start`), and one recovery statement returns the mean of each row's day's plausible
    readings, averaged in PostgreSQL (`store.MeanSamplePerDay`). Each returns at most one row per needed day, only
    timestamps and numbers; the bounds come from scoring (`VO2MaxBounds`, `HRRBounds`), which applies them again.
    The values are the same: the newest reading of a window of whole local days is the newest of its days'
    newest, and `HRRMean` of a day's one mean is that mean (half-up rounding of a float mean can differ in the
    last place only on a .x5 edge, as before). Still two statements per request, whatever the span or density
    (`TestDaysFitnessTilesReadBoundedRows`: about 3 700 VO₂ and 1 440 recovery readings and two rows with a
    1 MiB unit; no statement naming either type returns more rows than needed days or selects `unit`/`source`).
  - **Units capped at ingest.** `POST /v1/sync` drops a `vo2max` or `heart_rate_recovery` sample whose `unit` is
    longer than 32 bytes and counts it in `ignored.samples.unknown_type`, like a sample outside its D312 bound
    (`maxFitnessUnitLen` in `implausible`, `TestScreenDropsOversizedFitnessUnit`, `TestSyncDropsOversizedFitnessUnit`).
    Not a `422` (app request SV1, RFT-126): the app does not retry a `422`, so one bad record would refuse the whole
    sync and a build in the field would loop on it. Drop, not truncate: the app sends `ml/kg/min` and `bpm`, so only
    a broken or hostile client meets it, and a truncated unit would be stored as if it were valid. Other types are
    unchanged; rows already stored keep their unit, which the day routes no longer read.
  - **Merged with #270 (main, 2026-11-30).** `UpsertDailyScore` holds both consent-bound columns: with active minutes
    or a `RestingGrant`, one read-committed transaction takes `lockApply` once, reads the current consent once
    (`consentUnderLock`) and checks `active_min` against `ActiveGrant` and `resting_kcal` against `RestingGrant`, each
    as before (D310's keep-the-stored-total and its two counters unchanged). The golden files carry both columns;
    the manifest's `fields` digest is the union's.
- **Amended after Codex's review of #271 at `5c4bc54` (round 4; the architect's decision; 2026-11-30).** No number
  moves, no model version change, the goldens and the contract stay as they are.
  - **The tile reads are optional.** The three tile statements (the VO₂ max per day, the recovery mean per day,
    `ScoredDaysAfter`) share one short deadline, `optionalReadTimeout` (2 s, the constant #270's net-energy reads
    already use, renamed from `energyDiaryTimeout`; one deadline per group, not per read). On a timeout or an error
    both day routes still answer `200`, with `vo2max`, `vo2max_delta_7d` and `hrr_bpm` `null` for every row, and log
    one fixed warn line, `fitness tiles unavailable` with `reason` `deadline` or `read_error` (never the error,
    which could carry database values). `active_min` is a column of the stored row, read by the route's required
    score read, not by a tile statement, so it is served as before (`TestDaysFitnessTilesBlockedReadIsNull`: the
    `samples` table locked, both routes `200` within the deadlines, the three tiles `null`, `active_min` 24, one
    warn line per route). The VO₂ max plausibility bounds were already applied in SQL in round 3 (scoring's
    `VO2MaxBounds`), so an implausible reading is never scanned past in Go.
  - **Accepted risk: the scan cost (no rollups now).** The per-day statements still scan up to every sample of a
    needed day on `samples_user_type_start` (the VO₂ lateral stops at the first plausible row per day; the
    recovery mean reads all of a day's). At beta scale (a handful of readings per day) that is milliseconds; the
    deadline caps the cost of a pathological history at 2 s of one of the API's four pooled connections and costs
    only the three tiles. **Not done:** a per-day rollup of the newest VO₂ max and the recovery mean, written by
    the scoring pass, which would make the read one indexed row per day; revisit if the warn line shows up in
    production or the beta grows past the scale the pool is sized for.

## D310 — Net energy on read: a stored resting total, Henry by age band, no model bump (C1 PR 4, 2026-11-27)

- **Context:** implementation PR 4 of D304: `DailyScore.energy` on `GET /v1/days` and `GET /v1/days/{day}`.
  D307 and D308 are left for other C1 PRs (PR 6 took D309); migration `0076_daily_resting_kcal.sql` (0070 until the merge with main of 2026-11-30:
  #276 holds 0073–0074, #268 0075; PR 3 is on main as #267, its decision D307).
- **The resting total is stored, the rest is read:** scoring writes `daily_scores.resting_kcal`, the day's
  `basal_energy` total with `DayTotal`'s one-source-per-hour rule, as for `active_kcal`, so the two parts of the
  burn are counted the same way. A day total outside 0–20 000 kcal (`MaxRestingKcal`) is stored as missing: one
  broken sample must neither move `net_kcal` nor stop the day from scoring (ingest bounds each sample too, D312, and
  drops a `basal_energy` sample that is not in kcal, below). Intake comes from the diary at request time (one
  `NutritionEnergyTotals` read for the whole range: its own query, one pass grouped by date over the energy key
  only, so a long range stays cheap; only when `nutrition.enabled` or `nutrition.diary_enabled` is on for the
  account), so a logged meal moves `net_kcal` at once. **A failed diary read degrades** to unknown intake with a
  fixed warn line: the day routes never touched the nutrition schema before and must not fail on it.
  `resting_kcal` joins `dataColumns` and the history inputs by presence, like `active_kcal`, so a day with only
  resting energy counts as having data.
- **A stored day after local today** (the user travelled west) is `partial_day: true` with nothing elapsed.
- **No model bump:** no stored number of an existing day changes (the goldens only gain `resting_kcal: null`), the
  column fills only from `basal_energy` samples, which cannot be stored while the D304 guard holds, and a sync of
  them rescores the days they touch. `ModelVersion` stays `2026.11.1`, so no account is rescored on deploy.
- **The estimate:** Henry (2005), the weight-only Oxford equations in three adult bands (18–29, 30–59, 60+), MJ/day
  × 239.006, age = the day's year − `birth_year`. `sex` `unspecified`, `null` or unknown: the mean of the two
  equations. No estimate without a weight or a birth year, or under 18 (adult equations). **Today is pro-rated** by the
  elapsed share of the local day (DST-safe), so it is a total so far like `active_kcal`, and `net_kcal` of today is
  not biased to a deficit in the morning. The coefficients are pinned in `scoring/energy_test.go` and `SCORING.md`;
  check them against the paper before the estimate is first served.
- **Weight and sex from the profile, under a consent that names them** (#266 is on main; Codex round 1, finding 2):
  `restingInputs` passes the profile's manual `weight_kg` and `sex` when the account's current consent is to a policy
  version in `model.NamesProfileBody` (the list the profile gate and ingest's Fitness gate read; no second list), and
  only the `birth_year` otherwise, which gives no estimate. A withdrawn consent reads as not naming. The birth year
  is not profile body data (it is older than this list) and stays. HealthKit `body_mass` samples never feed the
  estimate: they stay behind `sync.fitness_types`. **The weight is the newest weigh-in the profile serves** (verify
  pass V1, 2026-11-30): the day routes read it with the profile's own selection (`currentWeighIn`, shared with
  `GET /v1/me`; policy §3, the newest weigh-in counts), and the estimate uses it only when that weigh-in is the manual
  one. When a newer HealthKit weigh-in exists there is no estimate and `resting` stays in `missing`, not one from an
  older manual weight. The read runs only for a day without a measured total and under a naming consent, shares the
  2 s deadline, and a failure is no estimate with a fixed warn line. The weight is the profile's one-decimal one.
  A measured total stored under a consent is still served after a withdrawal (retained data, policy §8); the estimate
  is not. Until the flag is on for an account, `resting_source:
  "healthkit"` cannot occur; `"estimated"` occurs for an account that consented to 2026-11-28 and set weight and
  birth year.
- **`missing` is in lexicographic order** (`active`, `intake`, `resting`): the contract says "sorted", which in the
  API means lexicographic (as `kinds`); API.md now says so.
- **Confidence:** the three conditions of the contract, counted; the incomplete-intake drop also applies when a day
  has items but none carries kcal (`intake_kcal: 0`, a lower bound). A day with meals but no items is complete.
- **Rollback:** revert. The migration only adds a nullable column, so it can stay.
- **Codex round 1 (2026-11-30), six findings** (`docs/work/2026-11-27-fitness-contract/review-pr4.md`; each first
  reproduced by a test that was red against 36ed4f3):
  - **Resting energy is scored only under a consent that names it** (high). Scoring reads `basal_energy` only when the
    user's current consent is to a version in `model.NamesProfileBody` (`restingGrant`), whatever `CONSENT_ENFORCE` says:
    in `off` or `warn` mode an account with no consent, or an older policy, scores its day with no resting total.
    `UpsertDailyScore` then stores the total under `lockApply`, the lock a withdrawal takes (as `PutCheckin`,
    D300): it re-reads the current consent and stores `resting_kcal` only while it is still the grant the day was computed
    under (`ScoreRow.RestingGrant`, compared by id as `requireGrant` does, so a regrant is another grant). If the grant
    changed, the row is stored without the pass's total (`ryft_resting_energy_skipped_total{reason="consent_changed"}`, counted once the row is committed; NULL then, the stored total kept since Codex round 2 below),
    **not** failed or dropped: the rest of the row rests on the admission check scoring has always made when it loads the user
    (D78), a window the withdrawal already had for every other column, and a resting total is the one column
    whose basis is a specific policy version. A total with no grant is stored NULL too (`no_grant`, a bug). After
    a regrant or a policy upgrade the total is not recomputed by itself: the next scoring of the day does it,
    and a day stored NULL at the change is rescored by the next sync that touches it or `POST /v1/recompute`. No
    grant was missing for `ryft_scoring`: 0017 grants `SELECT` on `consents` and a row policy names the role
    (`TestScoringRoleReadsConsents`), and `pg_advisory_xact_lock` needs none. Pinned by
    `TestEngineRestingNeedsNamingConsent`, `TestEngineRestingWithdrawalBetweenComputeAndPersist` (a withdrawal that
    holds the lock and has not committed: the row is stored only after it, without a total) and
    `TestUpsertDailyScoreRestingNeedsCurrentGrant`.
  - **The unit** (medium). `basal_energy` is kcal by the contract. Ingest drops a sample in any other unit (kJ, "Cal",
    none) and counts it `ignored.samples.unknown_type`, as it does a value outside 0–5 000 (D312): `200`, the
    rest of the request stored, not a `422` (the app does not retry one, and the anchor moves on). Scoring also leaves
    stored samples that are not kcal out of the sum, before the hourly source choice, so one cannot win an hour from a
    kcal one; none left is no total. Pinned by `TestScreenDropsBasalEnergyNotInKcal`, `TestEngineRestingCountsKcalSamplesOnly`.
  - **The diary read has its own deadline** (medium). The flags read and the diary's totals share a context of
    `energyDiaryTimeout` (2 s) and run after the day's required reads. Either failing or running out of time makes intake
    unknown with the fixed warn line: `GET /v1/days` and `GET /v1/days/{day}` never fail or wait on the diary (the flags read
    could fail the route before). 2 s: both are indexed reads that take milliseconds, so it is generous for a cold
    pooled connection and still far below the client's timeout; the degrade costs only `intake`, and the next
    request tries again. Pinned by `TestDaysDoNotWaitOnTheDiary` (an `ACCESS EXCLUSIVE` lock on the meals).
  - **Residual risk accepted: basal history from before 0076 is not scored** (medium). A day scored before this
    migration has `resting_kcal` NULL even if `basal_energy` samples are stored for it, because scoring read none
    then. Only an account with `sync.fitness_types` on has such samples; the flag is operator-only (D307) and
    off for every account at this writing, so none is affected. Before the flag goes on for an account that already
    has samples, rescore it (`POST /v1/recompute` per account, `docs/OPERATIONS.md` → Rescoring).
  - **Residual risk accepted: a deletion across a timezone change** (medium). A deleted sample queues its local date in the
    account's **current** timezone (`applyTx`, `daySet`), so a day row scored in the old zone keeps its
    `resting_kcal` (and the other sums) until it is scored again. Not a few lines: `users.tz` holds only the current
    zone, so the old date can only be guessed (the neighbouring dates, every deletion of every type), and the queued
    dates are the contract's `days_touched`/`queued_days` in the sync response, which a guess would widen for every
    deleting account; a timezone change rescores nothing today, so every column of a past day has the same
    staleness, and resting energy adds none of its own. The right fix is a rescore when the timezone changes. It
    needs its own decision; the recompute path above clears a stale day by hand. Bounded to the days around a
    change of zone and to an account that deletes `basal_energy` samples.
- **Codex round 2 (2026-11-30, on 0a8b13c), four findings.** The architect's rule for consent races, applied here: whatever
  is **persisted** is rechecked under the consent lock at write time; a **read-only, unstored** computation in a request
  or a scoring pass that was admitted before the withdrawal committed may finish (in-flight semantics, as D320's overlap).
  - **Accepted: a Henry estimate in an in-flight day request after a withdrawal** (high). The request read the user,
    with the naming consent, before the withdrawal committed; the estimate is computed on read, never stored, and
    returned only to the same user. The next request reads the withdrawn consent and has no estimate.
  - **Accepted: basal samples read by a scoring pass admitted before a withdrawal** (medium). The read is in flight;
    what it would persist goes through the locked grant check in `UpsertDailyScore`, which stores nothing of it.
  - **A skipped resting total keeps the column** (medium, fixed). Before, a pass whose grant was no longer current, or
    that had none, stored `resting_kcal` NULL: a withdrawal in flight erased the total stored under the grant (data
    §8 retains), and a pass admitted before a regrant that finished after the regrant's pass erased the newer total.
    Now `UpsertDailyScore` tells **skipped** (no `RestingGrant`, or not the current consent under `lockApply`: the
    row's other columns are stored and `resting_kcal` keeps what it held, NULL for a new row) from **authorized**
    (the grant is current under the lock: the pass's total is stored, NULL included when it found no usable samples,
    so a deletion of the day's samples clears it). Every pass with a grant now takes the lock, with or without a
    total: telling a stale "none" from a current one needs it. `ryft_resting_energy_skipped_total` still counts only
    a computed total that was not stored. Residual: a day keeps its stored total after a withdrawal until the next
    pass under a grant or the account's deletion (retained data, as the paragraph on serving after withdrawal says;
    under `CONSENT_ENFORCE=on` no sample deletion can arrive without a consent). Pinned by
    `TestUpsertDailyScoreRestingNeedsCurrentGrant` (a superseded pass with or without a total, and one without a grant,
    leave the regrant's newer total) and `TestEngineRestingWithdrawalBetweenComputeAndPersist` (the stored 175 stays,
    neither the withdrawn pass's 225 nor NULL).
  - **One deadline for the optional reads** (medium, fixed). The diary's reads and the weigh-in's each had their own
    2 s, so a route could wait 4 s. `withDayEnergy` now sets one `energyDiaryTimeout` context for both; a read that
    finds it spent degrades like a timeout (its fixed warn line). Pinned by `TestDayEnergyOptionalReadsShareOneDeadline`
    (a lock on `feature_flags` blocks both reads; the step must end within 1.5 × the deadline).

## D325 — The next SR Legacy portion heads (ear, roast, quart, inch); #272's Foundation expectation corrected (2026-11-29; amends D313)
After #272's writes (2026-11-29) SR Legacy's `portions.unmapped_head` is 1,332 (3,375 before D313). This pass maps
the heads the brief named from that run's `unmapped_heads`, each decided on its own. Labels only; the grams stay USDA's.
- **ear, ears** (sweet corn): count, "1 ear" / "1 Kolben", **only on corn**: the food's description names `corn` as a
  word (`Unit.food`, `transform.CORN`; not popcorn, cornmeal or corned beef). On any other food, raw pork ears for one,
  the portion keeps its source label in English, with no German label, and counts as an unmapped head: "Kolben" on a
  pig's ear would be wrong, and the dry run's `unmapped_heads` shows how many such ears are left (Codex round 1).
  The other three heads were checked for the same ambiguity and have none: a roast is a joint of meat on every food
  with the head, a quart is named and not converted, an inch reads in grams.
- **roast, roasts**: count, "1 roast" / "1 Braten".
- **quart, quarts**: count, named and not converted, "1 US quart" / "1 US-Quart", like "US cup". Not the `volume`
  kind: that converts with the fluid-ounce factor. And SR Legacy uses the quart for both liquids (946 ml) and
  berries (a US dry quart is 1,101 ml), and the text does not say which.
- **inch, inches** ("1 inch cube", "1 inch slice"): `mass` like `cubic inch`. The label reads the grams, because a
  length is not an amount. `cubic inch` still wins (longest spelling first).
- Not mapped: the other heads in the list. The session could not read `../docs/work/2026-11-29-etl/sr-legacy-unmapped-heads.json`
  (outside the repository's allowed directory) or download SR Legacy (no network). So there is no local count and
  no per-head decision beyond these four. The expected count is 1,332 minus the counts of these eight spellings
  in that file. The next dry run confirms it.
- **Foundation, 0 inserted / 40 updated / 379 unchanged** is correct. The merge key is `(provider, external_id)`,
  where `external_id` is the FDC ID, and `Food.checksum` leaves out the dataset version. So an accepted row whose FDC
  ID already has a `food_sources` row is never `inserted`. 0 inserted means all 419 accepted FDC IDs were in the
  catalogue already. #272's "at least 29 inserted" was 498 − 469 *processed* rows, and it was wrong in two ways.
  It counted rejected rows (498 processed, 419 accepted), and it assumed the catalogue held only 2026-04-30 IDs.
  Earlier Foundation writes (portions v2 step 4, ETL memory step 4) could already have read the complete 2026-10-29
  ZIP, and a new ID among the 79 rejects is never written at all. Nothing is wrong: 0 `conflict`, every accepted
  row is in the catalogue. The 40 `updated`
  are known IDs with new content; #272's new heads and qualifiers relabel portions, and portions are in the
  checksum. The query in `docs/STATUS.md` shows which ZIP each stored Foundation row came from.
- **A label version for USDA, `usda2`.** The labels are in the checksum, and `merge_catalog.sql` makes a changed
  checksum under an unchanged dataset version a `conflict`. The SR Legacy ZIP and staples 3 are unchanged, so the
  version needs a new part: `py-etl4:staples3:<kind>:usda2:<sha256>` (98 characters at most, under the column's
  100). Bump `USDA_TRANSFORM_VERSION` with every label-table change, as BLS bumps `bls2`. Not chosen: bumping
  `PIPELINE_VERSION`, because that would also move the OFF and BLS versions for no change of theirs. Found by
  code-reviewer on #277.
- No migration, no API change, no image in this PR. The heads take effect with the next ETL image. Its SR Legacy and
  Foundation writes then show the relabelled foods as `updated`, and portion IDs do not move (the measure is unchanged).
- Rollback: revert. Rows written with the new labels keep them until a write with the reverted image relabels them back.
- **Accepted: an older image's write restores the old labels** (Codex round 1, medium). After a `usda2` write, a write
  with an image from before it computes the old labels under its old dataset version, which `merge_catalog.sql`
  takes as `updated`, so the labels go back. Not guarded in code: the ETL writes are manual, run by one operator, and
  no schedule runs an old image. **The rule: never run an older image's write after a newer one.** To undo a label
  change, revert it in the code and run a new image (its own `USDA_TRANSFORM_VERSION` bump), not the old image.

## D327 — A push token and an install belong to at most one account (2026-11-30)

- **I1 and I2.** Keep the unique constraint on `push_tokens.token` and enforce device ID uniqueness with
  `push_tokens_one_account_per_device`. Migration 0079 keeps the newest row per device by `updated_at DESC`,
  breaking exact ties by the lowest `user_id`. Account merge moves each existing row to the destination account
  with its device ID intact. 0079 first takes `SHARE ROW EXCLUSIVE` on `push_tokens` and holds it to the commit,
  under the migrator's `lock_timeout`: no registration can add a second binding of a device between the cleanup
  and the index build (which would fail the build and stop the deploy), and notify's reads go on.
- **I3.** Registration takes transaction-scoped advisory locks for the token and device ID in ascending hash
  order. Requests for either key wait their turn on the transaction pooler. The transaction locks existing
  matching rows in device order as well, since requests that swap two existing tokens can touch the same rows
  with disjoint advisory keys. It then deletes conflicting bindings and upserts the caller's binding. Taking
  the locks up front gives deterministic serialization and avoids a retry loop on `23505` or a 500 from that
  registration race.
- **I4.** Sign-out deletes only the caller's binding for the specified device. Account deletion removes all the
  account's bindings.
- **I5.** When APNs reports a token gone, notify deletes by token, user ID, device ID and the exact stored
  `updated_at` from the send. Re-registration advances the timestamp of an existing binding, and a new owner
  also changes the user ID. A `410` carries the time APNs last found the token invalid (`timestamp`, ms): a
  binding registered at or after it is kept, since the app registered the token again after that. A `400`
  `BadDeviceToken` carries none and deletes the exact row. `PushTokensPruned` counts only rows actually deleted.
- **I6.** Notify reads the binding again right before **each** APNs send (the silent refresh and the alert are
  separate sends): the exact row it loaded (account, install, token, `updated_at`). One that changed since (a
  handoff to another account, or the same account registering again) is skipped and logged
  (`push binding changed`); one it cannot read is not sent to (`check push binding`, and the event is retried
  when no device took it). A redelivered or deferred event loads the recipient afresh. The APNs client's one
  resend after `403 ExpiredProviderToken` counts as a send: it runs the same check first
  (`Notification.BeforeResend`), and a binding that changed during the first request, or cannot be read, gets no
  resend (Codex round 2 of #283).
- **I7.** A registration is ordered by the `iat` of the access token that sent it, stored as
  `push_tokens.auth_iat` (migration 0080; NULL when unknown: apikey mode, rows from before 0080 or written by an
  older revision). One account at a time is signed in on an install, and a signed-out account cannot mint a
  token there, so a `POST` older than another account's binding of the same install or token was sent before its
  account signed out (a retry, a slow network). It answers `204` and changes nothing (`ErrPushSuperseded`, log
  `push registration superseded`); before, it evicted the newer account's binding and sent the old account's
  alerts to the new account's lock screen. An account's own re-registration never moves its `auth_iat` back. An
  account's own `POST` that would move its token to another install ID is refused the same way (`204`, no change)
  when its `iat` is older than the token's stored `auth_iat`: moved back, the row would carry the older `iat`,
  and a signed-out account's delayed `POST` newer than that, but older than the binding it replaced, would take
  the token (Codex round 3 of #283). A newer sign-in of the first account takes the install back. Server-only: the app sends nothing new.
- **I8.** An alert that shows health values (`MORNING_SCORE`: recovery and readiness; `SESSION_SCORED`: strain;
  `PR`: the record) goes out with `apns-expiration: 0`, deliver now or never (`apns.Immediately`,
  `Message.Expiration`). Otherwise APNs stores an alert it accepted for an offline phone and delivers it when the
  phone comes back, possibly after another account took over the install's token, past I6's check. Silent
  refreshes (6 hours) and the value-free `SYNC_STALE` (6 hours) keep their expiration. Cost: a phone that is
  offline at send time never gets that day's score or session alert; the app shows the values when opened, and
  the silent refresh still arrives later (Codex round 4 of #283, the architect's choice).
- A refused or failed `POST` (for example, an invite gate or an offline install) leaves the previous account's
  binding in place until registration by the new account succeeds. The claim-on-authenticate in open PR #231
  covers that case and is compatible with device uniqueness.
- **Accepted risks** (privacy review of #283, round 1):
  - *Check to APNs.* A handoff in the instant between I6's read and APNs taking the push still delivers that one
    push to the install. Closing it needs a lock held across the APNs call; the window is one round trip.
  - *An online phone right after the handoff* (I8). APNs passes an alert straight to an online phone, so an
    alert for account A that APNs takes just before B registers on the same install (or the same token) reaches
    B's lock screen with A's values. `apns-expiration: 0` closes only the stored-while-offline path. The window is
    that same round trip plus the device's delivery.
  - *Open product option, the user's decision:* alerts with generic text ("Your morning score is ready") and the
    values fetched in the app after it is opened under the signed-in account. That closes every handoff path for
    health values, at the cost of the values on the lock screen. Not done here: alert texts are unchanged.
  - *A delayed `POST` after the sign-out but before the next account registers.* It binds the install to the
    signed-out account again (no newer binding to order against), until the next account registers there. That
    is the outcome of a sign-out `DELETE` that never arrived (offline at sign-out), which no server can tell
    apart either. The account's own alerts, on the phone it was just signed in on.
  - *Equal `iat` seconds or NULL.* Two accounts' tokens issued in the same second on one install are not
    ordered (the later request wins, as before); nor is a binding without `auth_iat`. Both need a sign-out and
    a sign-in within a second, or a binding written before 0080 or by an older revision during a rollout.
  - *Rollback below D327 with the index in place.* An older api revision deletes conflicts by token only, so its
    registration that moves an install to another account **with a new token** fails on
    `push_tokens_one_account_per_device` (`23505`, a `500`; the app retries and fails again) and the previous
    account keeps the install: its alerts reach the new account's lock screen. Same token, or no handoff:
    unaffected. Recovery: roll forward (revert the revert; `deploy.yml` redeploys). A rollback that must stay
    longer drops the index by hand, `DROP INDEX CONCURRENTLY IF EXISTS push_tokens_one_account_per_device;`
    (Supabase SQL editor, as the owner), and the roll-forward re-creates it by running 0079's statements in one
    transaction before the api rolls. Accepted: a rollback below D327 is rare, and rolling forward ends it.
- **Rollout.** `deploy.yml` runs 0079 and 0080 before the services roll. Until the api revision with I3 serves,
  an old revision's registration that moves an install to another account fails on the device index (`500`);
  the app sends the registration again. Its rows have no `auth_iat` (I7 does not order them). Until the notify
  revision with I6 serves, an alert can follow a handoff as before. Accepted: a window of minutes during a
  rollout, and no binding is lost. Alerts APNs queued **before** this rollout (stored under the old expiration, up
  to 12 hours; morning alerts until local midnight) can still arrive after a handoff, since I8 covers only alerts
  the new revision sends. Accepted as a one-off window (Codex round 5 of #283).

## D326 — A sync page drops and counts invalid records (RFT-126, 2026-11-30)

The app commits its HealthKit anchor only after a `200`. A single zero-duration workout could keep the same
page at the front of every backfill. Ingest now stores the rest of the page and returns `200` even when every
record is dropped, so the app can advance its anchor.

- **Samples:** drop a missing or zero `start`, an `end` before `start`, and `body_mass` with a unit other than
  `kg` or a value outside 25–350 inclusive. A point sample with equal start and end is valid.
- **Sleep segments:** drop an `end` at or before `start`.
- **Workouts:** drop a missing or nil UUID `id`, or an `end` at or before `start`. A present `tz_offset_sec`
  outside −64800 to 64800 inclusive is cleared, not a drop (amended after Codex round 1 on #286): HealthKit
  replaces an edited workout with a new UUID and the old one in `deleted` of the same page, so dropping the new
  copy for its optional offset would lose both for good. A null offset is what an app that sends none stores
  already; nothing computes with a HealthKit workout's offset (days come from the account's time zone, the
  coaching read takes it as 0, `wearables.Workout.Valid` accepts 0). A kept workout with an empty activity still
  gets `other`.
- **Order:** the Fitness gate first (amended after Codex round 1 on #286): a Fitness sample the account may not
  sync is dropped unread and counted `unknown_type`, so nothing derived from its value (a body mass out of
  range) reaches the counts or the log. Then unknown types or reserved sources (samples, sleep and workouts), then
  `invalid`, then `outside_window`, then the existing plausibility and user-entered rules. This gives a missing
  sample start the `invalid` reason before a zero timestamp can be treated as outside the window.
- **Counters:** `ignored.<kind>.invalid` distinguishes unusable content on recognised records from the
  record types, sources and Fitness rules covered by `unknown_type`. The app can report malformed records
  separately. `ryft_sync_ignored_total` gains `reason="invalid"` for the same drops.
- **Optional metadata:** clear `source_bundle_id` over 255 bytes on every kept record. Clear `app_version`
  and `os_version` over 64 bytes so the device receives no new value for the field. These strings are ancillary
  metadata and the underlying records are usable. Neither clear increments `ignored`.
- **Envelope:** a missing or nil `device_id`, invalid `cursor`, more than 5 000 workouts, or more than 2 000
  deletions still returns `422` before storage. JSON decoding errors still return `400` before screening.
  NUL stripping still runs as part of decoding.
- **Logs:** a page with a drop or clear under these rules emits one `sync records invalid` warning. It carries
  counts per kind and per cleared field only (`invalid_samples`, `invalid_sleep`, `invalid_workouts`,
  `tz_offset_out_of_range`, `source_bundle_id_too_long`, `version_too_long`; no per-record reason, since
  one such as "body mass out of range" says something about a weight) and the request's own keys (`request_id`, `route`, `user_id`,
  as every ingest line does, so it joins its access line), never a value, a time, an id, a source or a version
  string. `logs_test.go` pins it with the value-leak checker.
- **Not changed here:** a reserved source stays `unknown_type`, screened before `invalid`: samples and sleep
  (D257) and workouts (D330, #284, merged in). #271's oversized Fitness unit (D311) stays `unknown_type` too, inside
  `implausible` with the value bounds. Moving either to `invalid` would split D257's reserved-source rule across two
  counters and move contract rows the app already has (merge of main, 2026-11-30). A sleep segment or
  workout with a zero `start` but a real `end` is still stored, as before: a new rule the app does not mirror
  yet, its own change if wanted.
- **SV1's question:** besides the envelope `422`s, only a JSON decode error refuses a page: a time Go's decoder
  cannot parse (RFC 3339, years 0000–9999) or a number beyond `float64` is a `400` for the whole body, before
  any record is looked at. The app mirrors those limits.

## D331 — M3: today's strain target from recovery and the Fitness load; sleep regularity and social jetlag beside it (RFT-145, 2026-11-30)

- **Context:** RFT-145 (M3) asks for a recommended strain target for today from today's recovery, shown on Today, and
  for two pure functions: a load model (42-day/7-day TRIMP averages, form = their difference) and sleep regularity /
  social jetlag. The app asked for a target twice (`API_REQUESTS.md`: R-N1 `strain_target_min`/`_max`, and the Today
  redesign's `strain_target_lo`/`_hi`). #268 (D304, D308, D321, D324) already serves the Fitness load: cardio and
  muscular, 7-day acute against the 28-day weekly chronic, with a band. This PR is the contract; the implementation
  PR follows (Codex drafts, behind `today.recommendation`).
- **No second load model; 28/7, not 42/7.** The target reuses `training_load` and adds its parts. A 42-day
  fitness / 7-day fatigue model next to it would be a second set of windows, data-day rules and lookback for the same
  workouts, and would keep a new account without a load signal for ~6 weeks instead of 3. The issue's "form =
  difference" is kept: `form = chronic − acute` in weekly units, both from the 28/7 windows, and its state uses the
  Fitness band (0.8–1.3 × chronic). The issue does not need 42/7 for anything else.
- **Only parts with 21 data days are added** (code-reviewer, blocker on #281): muscular data days count from the
  first session, so in a first lifting week the muscular chronic load is about a quarter of its acute load and the sum
  would read as overload. A part without a `state` is left out; with neither, no form. The sum's state can differ from
  each part's (cardio `above` plus muscular well `below` can be `neutral`): the tiles show the parts, Today the whole.
- **The load of the day before.** Day D's target uses `training_load` of D − 1, computed for D − 1 whether or not it
  has a score row, so training today never moves today's target (the Fitness tile's "today so far" would make the
  target drift down as the user trains).
- **The range** (RYFT heuristic, pinned in SCORING.md with vectors): centred on `6 + 0.1·recovery`, 4.0 wide, in exact
  tenths; −1.5 when `fatigued`, +1.0 when `fresh` and only on a green recovery (≥ 67). A green morning (67–100)
  gives 10.7–14.7 … 14.0–18.0, so it overlaps the app's moderate band 10–14 and reaches into high; a red one stays
  light to moderate. Readiness is not the input: the brief says recovery, and readiness already folds in sleep and
  yesterday's strain, which the load term covers.
- **One object, not two flat numbers.** `DailyScore.strain_target` `{min, max, recovery, recovery_source, form,
  form_state, reasons}` instead of the app's `strain_target_lo`/`_hi`: the app needs to say why (reasons) and which
  recovery it rests on, and one nullable object keeps "both set or both null" a type-level fact.
- **No-watch users.** Without `DailyScore.recovery`, the day's current check-in `recovery_score` is used while
  `recovery.checkin` is on (D291–D299; its 0–100 range, so 0 is a valid input). A wearable recovery is withheld only
  while the day calibrates with `short_history` (or an unknown reason): `no_hrv` and `no_rhr` never end by waiting,
  and withholding on them would leave such a watch user without a target for good. A check-in recovery is used
  whatever `calibrating` says (a phone-only account is always calibrating, `no_hrv`).
- **The field is `athlete_status`, not `status`** (code-reviewer on #281): `DailyScore` already has `state`,
  `scoring_state` and `coverage.status`.
- **Sleep regularity and social jetlag** are new day fields, computed on read from the stored main-night window: a
  Sleep Regularity Index approximation over 7 pairs of nights (0–100, ≥ 4 pairs), and weekend-vs-weekday midpoint
  distance over 28 nights (≥ 2 + 5). They do **not** move the target: neither measures readiness to train, and a
  penalty for a late Saturday would read as a judgement. `sleep_consistency` (SD of bed and wake times) stays as it
  is; the two answer different questions (how alike consecutive nights are; how far the weekend shifts the clock).
- **Computed on read, no model bump, no migration for M3 itself.** Like D308: nothing stored moves. The read path
  needs one more day of lookback than `training_load` (28 before the first row) for the load of D − 1, the stored
  nights of the same window, and the status periods (D332).
- **Flag:** `today.recommendation`, enabled at 0 % with an empty allow-list (migration 0081), for all four fields and
  D332's routes. Off: the fields are `null`.
- **Privacy:** the target, regularity and jetlag are derived from data the current policy already covers, so no new
  data category and no consent gate. But §3 of the policy itemises what RYFT computes, so the January version names
  the three there (security-privacy-reviewer on #281; the lines are in D332). D332's status is a new category.
- **Rollback:** the contract PR is docs only; the implementation is dark behind the flag and read-only for M3.

## D332 — The status switch: periods per account, one status for Today, Trends and the Nutrition sick mode (RFT-166, 2026-11-30)

- **Context:** RFT-166: normal, sick, injured, travelling, on a break, with an optional end date; anything but normal
  hides the strain target and marks days in Trends; it shares one status with the Nutrition "sick" mode. Today the
  only "sick" the platform knows is the journal's one-day behaviour `sick`, which the coaching plan reads as
  `journal_sick` only on the check-in path's explained drop (D294).
- **Periods, not a field on `User`.** Trends must mark past days, and an end date must end the status without a
  request, so the store keeps periods `(user, status, from, until?)` in a new table `athlete_status_periods`
  (migration 0082; grants and RLS like `recovery_checkins`; account deletion and merge cover it). Today's
  status is the period that covers the user's local today (`users.tz`), so an elapsed `until` returns to normal
  with no job. `GET` returns **every** stored period (security-privacy-reviewer, blocker on #281: a 365-day cut would
  have kept data the user can neither see nor export, Art. 15/20); they are kept until the user removes them or the
  account, like the journal.
- **`PUT` paints a range.** `PUT /v1/me/status {status, from?, until?}` replaces whatever covered `[from, until]`
  (truncating or splitting neighbours; a same-status period ending on `from − 1` or covering `from` is joined, and
  the part of a same-status period after `until` is dropped, so `PUT sick until X` sets an end date on a running sick
  period instead of re-joining it; found reviewing Codex's draft), so the same body twice gives
  the same periods (D100's spirit for a non-event write) and periods never overlap. `normal` paints "no status" over
  the range by the same rule (code-reviewer on #281: one rule, and a wrong past entry can be corrected without
  `DELETE`ing the history). A status may start 30 days back ("sick since Monday"), never forward; `normal` may start
  any day up to today; `until` at most 180 days ahead. The write runs in one transaction under the account's lock.
- **Order of the checks:** 400 / 422, then the flag's 404, then 403 `consent_required` (a hidden feature does not
  ask for consent first).
- **Values:** `sick`, `injured`, `travelling`, `on_break` (`break` is a Swift keyword), closed on input and open in
  responses, so a sixth status needs no `/v2`.
- **The Nutrition sick mode is this status.** While the status of the briefing's `local_date` is `sick` (and the flag
  is on; the briefing's day can still be yesterday before the expected bedtime), the coaching plan
  is protective — no deficit, the carbohydrate floor, no train-low (Codex round 1 on #287: optimal readiness could
  still set `train_low` on a sick day) — as for `journal_sick`, with `readiness_reasons` gaining
  `status_sick`. `readiness` itself does not change: the status is what the user said, not a measured state.
- **A frozen plan holds no status** (Codex round 1 on #287, high: the first cut froze a sick day's protective plan,
  which then outlived the flag, a withdrawal and the status's deletion). `nutrition.daily_energy_states.plan` is the
  status-independent plan, with a `protective` variant (and `protective_recovery_off`, as `recovery_off`) saved
  beside it for **every** day whatever the status, so the row is byte-for-byte the same with or without a sick period.
  Every reader decides per date at read time, in its own snapshot: the variant counts only where the flag, a current
  grant whose policy names the status and a sick period covering that date all allow it (`sickStatusDays`), frozen or
  live. The evaluation's adherence (`model_evaluation_logs`) is measured against the status-independent plan, so no
  persisted row derives from a status (accepted: a sick day's adherence reads low against a plan the user was not
  shown). A row captured before this change has no variant; the live protective plan stands in, as before.
- **The write keeps its admitting grant** (Codex round 1 on #287, medium). The handler passes the grant the request was
  admitted under; under `lockApply` a non-`normal` write lands only while that same grant row (by its immutable id,
  `sameGrant`, D319) is current and names the status, so a withdrawal and a regrant between the read and the write
  refuse it (`403 consent_required`; the app retries with a fresh read). The persisted-write rule of D300.
  `injured`, `travelling` and `on_break` hide the target but leave the plan alone (an injury is no reason to eat
  less carbohydrate, and the existing rules already handle low load). The journal's one-day "Feeling sick" stays.
- **Effects are read-time:** `DailyScore.athlete_status`, `strain_target: null` on such days,
  `Trend.status_periods`. No stored score, no event: no handler reads the status, so no outbox entry and no Pub/Sub
  topic.
- **Consent.** A status says the user is sick or injured: health data under Art. 9 GDPR. Storing one needs consent
  to a policy version that names it: one code list, `model.NamesAthleteStatus`, for all four values, empty until the
  January version adds itself in the same PR as its text (as D306's `NamesProfileBody`). The check ignores
  `CONSENT_ENFORCE` (`warn`/`off` act as `on`) and is repeated in the writing transaction under the account's lock, so
  a withdrawal in between refuses the write. `normal` and `DELETE` are never refused (removing needs no consent,
  D316). The write re-checks the consent under the lock, not the flag: a flag switched off in between lets one write
  through, which stores a status that counts nowhere while the flag is off (accepted). A `403` or `404` tells the
  server's own access log that a non-`normal` status was attempted, never which one (accepted; the body is not
  logged). **An account merge** moves periods only into a target whose consent names the status (the target's grant
  as it stands before the merge copies any consent), and drops them otherwise (counted as dropped); a source period
  that overlaps any target period is dropped whole, not clipped. The implementation adds a test that every privacy version from the first one that
  names the status on is in the list, so the two code lists cannot drift from `privacy-versions.json`.
- **No status in any outflow:** no status value or period date in log attributes, error bodies, metric labels, trace
  attributes, push text or the operator's admin views (§10 promises no health values there); the app's analytics
  events carry none either. A test sends a `PUT` body and asserts the access line holds neither (as
  `TestPrivatePathsLogNoDateOrWorkoutID`). The route has no date in its path, so D305's redaction is not involved.
- **The lines the January privacy version needs** (`web/content/legal/en/privacy/<version>.mdx`; with its
  `PRIVACY_POLICY_VERSION` and `NamesAthleteStatus` in the same PR):
  - §2, the "not yet available" list: the status switch and today's suggested strain range, until they ship.
  - §3 "What you enter", after the journal: "your status, if you set one (sick, injured, travelling or on a break),
    with the days it applies to. RYFT uses it to pause today's suggested strain range, to mark those days in your
    trends and, while you are sick, to keep the nutrition coaching from planning a calorie deficit." The coaching
    plan itself must be described there too (security-privacy-reviewer: §3 says the coaching that links training and
    food is not yet part of the policy); a stored status implies consent to this version, so the sick mode can never
    act before the text that describes it.
  - §3 "What RYFT computes": "a suggested strain range for the day, how regular your sleep is from night to night,
    and how far your sleep shifts at weekends (social jetlag)" (D331).
  - §5: the health-related parts gain "your status".
  - §8: "Your status periods are kept until you change or remove them or delete your account", and the status joins
    the list erased on request after a withdrawal of consent.
  - §9: the in-app export lists the status (the app builds the export; it reads `GET /v1/me/status`).
  - §12: "a suggested strain range" joins the scores as information, not a decision.
- **Flag and kill switch:** `today.recommendation` (D331). Off: a non-`normal` `PUT` is `404` without a code; `GET`,
  `PUT normal` (any range) and `DELETE` keep working so a stored status can always be seen and removed (D298's rule), and
  stored periods count nowhere (no hidden target, no `status_sick`). **The same holds without a consent that names
  the status** (security-privacy-reviewer, re-verify of #281): a withdrawal, or a consent to a version that does not
  name it, stops every use of stored periods (Art. 7(3)); they stay listed and removable. Effects need the flag
  **and** that consent. The January PR adds a §13 changelog line for the status and the three computed values.
- **Tests before January:** `NamesAthleteStatus` is empty and the gate ignores `CONSENT_ENFORCE`, so no environment
  can store a non-`normal` status until the January version: tests inject the list (`statusPolicyNames`, as
  `profilePolicyNames`; in the store, the `PutStatus`/`CoachingBriefing` override and the package variable
  `namesAthleteStatus`, which production never sets), and the smoke asserts the `403`, never a `200`.
- **`GET` and `DELETE /v1/me/status` are outside the beta gate** (code-reviewer on #287), like the Nutrition export:
  seeing and erasing the status never needs an invite. `PUT` stays gated.
- **Rollback:** the contract PR is docs only. The implementation's table is new and read only by its own routes and
  the read paths behind the flag; turning the flag off stops every effect, and the migration is additive.

## D328 — Flag writes refuse deleted account ids (2026-11-30)

- **Context:** RFT-100 closes the flag write gap left open in D249.
- **Decision:** `PUT /v1/admin/flags/{key}` returns `400` and names the first deleted id in request order.
  `400`, not the `422` of the field checks: the body is well formed, but it names an id that can never be valid
  again. The existing `422` checks run first. Only `deleted_users` decides whether an id is refused, so an id
  with neither a user row nor a tombstone can still be added for a new tester.
- **Rejected:** silently dropping the id would leave the operator unaware of the refusal.
- **Residual:** a PUT racing the deletion of the same account can still store the id. The check and the
  write are two statements, and D249's `DeleteUser` removes ids only from rows that hold them at that moment.

## D330 — Aikido RFT-78 and RFT-74: deletion is complete and now enforced by the catalog; a synced workout may not claim a reserved source (2026-11-30)
Two Aikido "AI code analysis" findings without a file or line. A read-only Codex audit of `origin/main` (692fca4),
then each hit read again in the code. The triage is in `docs/work/2026-11-30-aikido/triage.md`.
- **RFT-78, incomplete data deletion: refuted.** Every table holding an account's data in `public` and `nutrition`
  is erased by `eraseUser` or by an `ON DELETE CASCADE` chain to `users`. Supabase auth, the Apple grant and the
  provider grants follow with retries (D39, D257). What stays is bounded and decided: the tombstone (D39), the admin
  audit and allow-list (D88, 0032), the deregistration queue (≤30 days, D257), published events (≤7 days, DLQ 14),
  logs (14 days). PostHog's random id is not linked to the account. A withdrawal keeps data until deletion or a
  request (privacy §8; automatic erasure is the privacy bundle's open B-6).
- **But the coverage was a convention.** `owned()` in `delete_test.go` is a hand-kept list that misses the whole
  `nutrition` schema. **Decision:** `store/delete_coverage_test.go` walks `pg_catalog`. Every uuid column that names
  a user, or references `users`, must be anchored by a foreign key into `users` (directly or through anchored tables;
  any delete action, because `NO ACTION` fails loudly instead of leaking). Otherwise it must be listed with its
  reason in `erasedWithoutForeignKey` (`outbox.user_id`, `feature_flags.allow_user_ids`) or `keptOnPurpose`
  (`admin_audit.target_user`/`actor_user`, `admin_accounts.user_id`, `connection_deregistrations.user_id`). A
  second test deletes a seeded account and requires 0 rows in every such column, with the other account unchanged.
  **A new table that holds a user id now needs a foreign key or a written reason.** Text-keyed data (an invite's
  email, a provider's user id) stays covered by the explicit statements and their own tests.
- **RFT-74, data authenticity: one real gap, fixed in #284.** `POST /v1/sync` screened the reserved
  `ryft-direct-` source for samples and sleep (D257) but not for workouts. It also let a client label a workout
  `ryft-session`, the source only scoring writes. Such a workout is now counted `ignored.workouts.unknown_type`.
  Every other boundary authenticates and fails closed: Google OIDC on pushes and ticks verified in Go (D218), the
  Supabase JWKS on `/v1`, the admin key or aal2 TOTP, and an HMAC or the adapter's signature over the raw body on
  webhooks. The `ParseUnverified` of Apple's `id_token` reads a token received directly from Apple's token endpoint
  over TLS, which OIDC Core §3.1.3.7(6) allows; issuer, audience and the account's linked Apple identity are checked.
- **Codex's other hits** (14), with the verdicts in the triage: accepted or bounded (the outbox row of an account
  erased meanwhile, ≤7 days; in-memory caches; a millisecond withdrawal race; a personal record surviving a failed
  refresh after a session delete), by design (unredeemed invite codes are the operator's record, D161; the device
  hint, D91's `account_hint`), or owned elsewhere: a provider's deregistration notice dropped after a withdrawal goes
  to the connect owner for Garmin phase 2 (D259); the merge's transactional recheck is D302's follow-up; the APNs
  token's ownership is #231.
- No migration, no API change in this PR (#284 carries its own API.md entry). Rollback: revert; the tests go.

## D333 — RYFT Age, model v1: the published formula as pure functions, the window and what is left out (2026-11-30)

- **Context:** RFT-141. The user fixed the formula on 18 November: the paper's four core inputs, VO₂max and sleep
  regularity when available, the paper's weights, no input of RYFT's own. What remained open was how RYFT's stored
  days become the formula's inputs.
- **Decision: the mapping.** One pure function per input in `internal/scoring` (a sibling file `ryft_age.go`), each
  returning `ln R` (the published ratio's logarithm) so the years are `10 · w · ln R` and the table tests read like
  §3; the delta is their sum and the age `max(18, calendar_age + delta)`:

  | Function | Input | `ln R` | `w` |
  |---|---|---|---|
  | `AgeRHR(bpm)` | mean resting HR | 0 to 60; 60–70: `(r−60)/10 · ln 1.08`; above 70: `ln 1.08 + (r−70)/20 · (ln 1.33 − ln 1.08)`, no cap | 0.7066 |
  | `AgeSteps(steps)` | mean steps a day | `(min(s, 9000) − 8000)/1000 · ln 0.88`, no floor | 0.4773 |
  | `AgeSleep(hours)` | mean main-night sleep | below 6: `(6 − h) · ln 1.20`; above 9: `(h − 9) · ln 1.34`; else 0 | 0.8790 |
  | `AgeZone(minPerWeek)` | heart-zone minutes a week | linear between (115, 0), (245, ln 0.76), (418, ln 0.71), (500, ln 0.68); 0 below 115, flat from 500 | 0.6950 |
  | `AgeVO2(measured, age, female, kg)` | latest VO₂max | `(m − e)/3.5 · ln 0.88`, `e = 79.9 − 0.39·age − 13.7·female − 0.127·kg·2.2046226`, no cap | 1.0 |
  | `AgeRegularity(sdMin)` | SD of the sleep midpoint | linear between (30, 0), (60, ln 1.16), (90, ln 1.52), (120, ln 2.11); 0 to 30, capped at 120 | 1.0 |

  `delta` is the sum of the counted components, unrounded. A missing input contributes **0 years** with the
  published weights unchanged (no renormalisation; §5 names the bias) and is reported `missing`.
- **Left out, and why.**
  - **Insulin resistance** (the paper's third optional input): it needs the paper's prediction model from blood
    markers, which RYFT neither has nor collects.
  - **Strength:** no strength term in the paper's model; adding one would be RYFT's own weight (the user's decision:
    none).
  - **HRV:** not an input of the paper's model; and an HRV level is device- and person-relative (RYFT scores it only
    against the user's own baseline, log-space z), so it has no published per-unit ratio to plug in.
- **Decision: the window.** `E` (the window's end) is a finished local day: never today, whose steps and heart rate
  are still arriving. The window is **13 weeks = 91 days, E − 90 … E**, cut into **seven-day blocks counted back from
  E**: block k is `E − 7k − 6 … E − 7k`, k = 0 … 12. The weekly rows (D336) use E = the last day of an ISO week
  (Sunday in the account's timezone), so for stored rows the blocks are the calendar weeks Monday–Sunday. RYFT
  differs by one day from the science file's "90 days" on purpose: 13 whole blocks, so every week has the same
  seven days to become valid (a 90-day window would leave a 6-day block). The window length is a RYFT data rule,
  not a paper constant.
  - **Complete day:** `daily_scores.steps` is not null and above 0 (a step source arrived and counted something;
    a 0-step day is a phone left on a desk, not a day of data), **and** the day has a main night: a measured one
    (`details.sleep_start`/`sleep_end` and `sleep_actual_min > 0`) or, when it has none, the morning check-in stored
    for that wake day (`recovery_checkins.wake_date`, superseded or not). Heart rate is not required (18 November).
    A measured night wins over a check-in for the same day even when the night has no recovery: D291's "wearable
    night" (which needs a recovery) decides the recovery tier; here only the night's length and timing matter, and
    asleep time is the better measure of both.
  - **Valid week:** a block with **≥ 2 complete days** (the paper's rule via §4).
  - **Status:** **full** with ≥ 5 valid weeks (the paper's five weeks), **preliminary** with 2–4 (RYFT, 18 November),
    **locked** with 0–1, carrying the progress: `valid_weeks` and the weeks still needed (2 for preliminary, 5 for
    full). Also locked: no `birth_year`. **Unavailable** (nothing computed, nothing stored, §8): **year(E) −
    `birth_year` < 19** (lead, 2026-11-30). The birth date is a year only, so in the year someone turns 18 they can
    be 17 on any of its days; from the year they turn 19 they are certainly 18 on E. The shown calendar age is
    therefore at least 19; the formula's floor stays 18 (§3).
  - **Counted days:** the complete days that lie in valid weeks. Every mean runs over the counted days only, so all
    components describe the same days and the bootstrap (D335) resamples one unit. A complete day alone in its block
    is not counted (the paper's weekly rule; one day is not a week).
  - **Calendar age** = year(E) − `birth_year`. At most one year high (§5); E's year, so the first week of January
    moves it.
- **Decision: each input from the counted days.**
  - **Resting HR:** mean of `daily_scores.rhr` over the counted days that have one; **missing** with fewer than 4
    (the fewest counted days a shown age can have: 2 valid weeks × 2 days).
  - **Steps:** mean of `daily_scores.steps` (every counted day has steps).
  - **Sleep:** mean hours of the counted days' nights: a measured night's `sleep_actual_min` (asleep), a check-in's
    `sleep_duration_min` (time in bed as reported).
  - **Heart-zone minutes a week:** 7 × the mean of `details.heart_zone_minutes` (D334) over the counted days that
    hold the key in a row of model ≥ 2026.11.3; **missing** with fewer than 4 such days. A day of an older model is
    not a day with 0 minutes.
  - **VO₂max:** the latest plausible reading (10–100 ml/kg/min, the fitness tile's bounds) whose start lies in the
    window; ties at one start time take the larger value (as the tile). Needs `sex` `female` (1) or `male` (0) and
    `weight_kg`, both read only under the consent that names them (D306, D315). `unspecified`, `null`, no weight or
    no reading: **missing**. No value is guessed for `unspecified`: that would be an input of RYFT's own.
  - **Sleep regularity:** each counted night's midpoint, `SleepMidpointMin(start, end, offset)` (measured night: the
    zone's offset at the midpoint; check-in: `tz_offset_sec`), moved onto a noon-to-noon axis, `a = (m + 720) mod
    1440`, so 23:50 and 00:10 are 20 minutes apart (`SleepMidpointMin` itself counts from midnight; the science file's
    "noon-to-noon" needs this shift). The sample SD (n − 1) of `a` over the counted nights, then capped at 120 by the
    formula. **Missing** with fewer than **7 nights**: the source (MESA) measured regularity over one week of
    actigraphy, so fewer nights than one week is below its own basis. Edge: a sleeper whose midpoints straddle noon
    (night shifts) reads irregular; documented, not corrected.
- **Decision: quality and state per input.** `quality` ∈ `measured`, `estimated`, `missing`; `state` ∈ `ok`,
  `limited`, `missing` (only heart-zone minutes can be `limited`, D334).

  | Input | `measured` | `estimated` | `missing` |
  |---|---|---|---|
  | Resting HR | ≥ 4 counted days with a value | — | otherwise |
  | Steps | always (complete days need steps) | — | — |
  | Sleep | check-in nights < 25 % of the counted nights | check-in nights ≥ 25 % | — (complete days need a night) |
  | Heart-zone minutes | ≥ 4 counted days with the key, and some heart rate or a counted workout (D334) | — | otherwise |
  | VO₂max | a reading, sex `female`/`male`, a weight | — | otherwise |
  | Regularity | ≥ 7 nights, check-in nights < 25 % | ≥ 7 nights, check-in nights ≥ 25 % | < 7 nights |

  **Basis of 25 %:** a check-in is time in bed, about 1 h more than time asleep at a typical 85–90 % sleep efficiency
  over 8 h. A quarter of the nights moves the mean by at most ~15 min; that costs nothing inside 6–9 h and at most
  0.4 years below 6 h (`0.25 h · ln 1.20 · 8.79`) or 0.64 above 9 h. From a quarter on, the label says so.
- **Pins** (`ryft_age_test.go`): every §7 vector, ±0.005; and the window:

  | Case (E = Sunday 2026-11-29, window 2026-08-31 … 2026-11-29) | Expect |
  |---|---|
  | 13 blocks × 2 complete days | full, 13 valid weeks, 26 counted days |
  | 5 valid weeks, the other 8 blocks with 1 complete day each | full; the 8 single days are not counted |
  | 4 valid weeks | preliminary |
  | 2 valid weeks (4 complete days) | preliminary, 4 counted days |
  | 1 valid week | locked, `valid_weeks` 1, needs 1 more for preliminary, 4 for full |
  | a day with 9,000 steps and heart rate but no night and no check-in | not complete |
  | a day with steps and a check-in only | complete; its sleep is the check-in's time in bed |
  | a day with a measured night and a check-in | complete; the measured night's asleep time |
  | a day with 0 steps and a night | not complete |
  | resting HR on 3 of 26 counted days | resting HR `missing`, 0 years |
  | `birth_year` 1990 | calendar age 36 |
  | `birth_year` 2008 / 2007 | `unavailable` (2026 − 2008 = 18: possibly 17 on E) / calendar age 19 |
  | `birth_year` 2008, E = 2027-01-03 | calendar age 19 (the year of E) |
  | 59 measured nights + 1 check-in / 46 + 14 / 45 + 15 | sleep `measured` / `measured` / `estimated` |
  | midpoints 23:50 and 00:10 on alternate nights, 14 nights | SD 10.4 min (n − 1: `sqrt(14·100/13)`), regularity 0 years |
  | 6 counted nights | regularity `missing` |
  | sex `unspecified`, a reading and a weight | VO₂max `missing`, 0 years |
- **Rejected:** calendar weeks for the live value too (a mid-week E then has a partial first block); means over all
  days that hold an input (components from different days, and a day without a night is often a day the watch was
  off); a guessed VO₂max term for `unspecified`; renormalising the weights over the inputs present (the weights were
  estimated for the four together; a renormalised set is a weight of RYFT's own); availability from year(E) −
  `birth_year` ≥ 18 (a 17-year-old could get an age for up to a year).

## D334 — Heart-zone minutes per day: the integration, the coverage key, `limited`, model 2026.11.3 (2026-11-30)

- **Context:** the formula needs minutes a week at a moderate or vigorous effort by Fitbit's rule (§5: a minute at
  40–59 % of heart-rate reserve counts 1, at ≥ 60 % counts 2). RYFT stores `zone_minutes` (five zones from 50 %), so
  the 40–49 % band is not in any stored number: the value must be computed when a day is scored, and the history
  needs a rescore.
- **Decision: the daily value.** In the day's strain step, from **the same points Strain integrates** (the local
  day's heart rate after `DedupSources`, sorted) with **the same `rhr` and `maxHR`** (`strainRHR`: the day's resting
  HR, else the baseline mean, else 60):
  1. Each interval is `strainInterval`'s: from a point to the next, **capped at 5 minutes** (`maxSampleGap`), at the
     point's reserve `clamp((bpm − rhr)/(maxHR − rhr), 0, 1)`. Weight **1** for `0.40 ≤ hrr < 0.60`, **2** for
     `hrr ≥ 0.60`, else 0. The day's last point credits nothing (no next point in the day), exactly as for
     `zone_minutes`. `maxHR ≤ rhr`: the curve credits 0.
  2. **Average-only workouts** (`LoadFromAverage`'s case) count: a **visible** workout (not a hidden duplicate,
     `d.dups`) with `avg_hr`, **not covered** by the day's curve (fewer than two of the day's de-duplicated samples
     in `[Start, WorkoutWindowEnd)`, the `HRCoveredWorkouts` test), overlapping the local day: this date's and the
     earlier dates' visible workouts that run past midnight (the active-time lookback, 48 h, D311). It contributes
     its duration **clipped to the day** at the weight of its average's reserve (same `rhr`/`maxHR`). Where two such
     workouts overlap, the time counts once at the higher weight. A curve interval whose point lies inside a counted
     average-only workout's window is not added (the average replaces it; there is at most one such point, since two
     would make the workout covered). Basis: the 18 November hint "recorded workouts count in full"; a logged run
     with an average heart rate is real effort, and the formula's input can only earn years.
  3. A workout with neither samples nor `avg_hr` (a logged strength session, a rating): 0. RPE never counts
     (D293 stands).
  4. **Rounding:** the sum in fractional minutes, rounded once to a whole number, half away from zero
     (`math.Round`, as `active_min`).
  - **Across midnight:** each date integrates its own samples, so a sampled run loses the one interval that spans
    midnight (≤ 5 min), as `zone_minutes` does today; an average-only run is clipped and counts on both dates (as
    `active_min`).
- **Decision: the keys.** Two integers in `daily_scores.details`, present on every row of model ≥ 2026.11.3 that is
  stored under the gate below (0 is a value; an absent key means an older model, no naming grant, or a day before
  the account's adult rule holds): **`heart_zone_minutes`** (next to `zone_minutes`, which keeps its five zones
  unchanged; lead, 2026-11-30: a neutral key, because the brand rule keeps another maker's feature name out of code
  and the API as well as copy) and **`hr_minutes_awake`**: the heart-rate minutes (the same intervals, unweighted,
  every reserve) whose point lies **outside the day's main night** `[sleep_start, sleep_end)`; without a measured
  night, all of them. `hr_minutes` cannot do this job: it includes the night, so a watch worn only in bed reads 420+
  minutes. The evening part of the next night counts as awake (that night belongs to the next date), at most the
  time between bedtime and midnight. User-facing name: **"heart-zone minutes"** ("Herzzonen-Minuten"), RYFT's own
  words; the brand rule forbids the source's feature name in copy.
- **Decision: `limited`.** A counted day is **heart-rate covered** when `hr_minutes_awake ≥ 300`. Heart-zone minutes
  are **`limited`** when **fewer than half** of the counted days with the key are covered (`2 · covered <
  counted`), and **`missing`** when the window has fewer than 4 counted days with the key, or when every one of them
  has `hr_minutes = 0` and `heart_zone_minutes = 0` (no heart rate and no counted workout: nothing could be
  measured). Otherwise `ok`. A `limited` component still counts its measured minutes (it can only earn years, so it
  never hides the age; 18 November).
  - **Basis of 300 min (5 h):** a RYFT heuristic between the two cases it must separate. A watch worn only in bed
    leaves at most the evening before bedtime awake (≈ 60 min in the pin below, rarely above 120); a watch worn all
    day credits `16 h × 60 × 5/c` minutes at a background cadence of c minutes (the 5-minute cap), i.e. 960 at c ≤ 5
    and 480 even at a sparse c = 10. 300 sits 2.5 × above the first and 1.6 × below the second, and leaves room for a
    two-hour charging break (420 at c = 10). Production was not read (headless); the threshold is checked on the
    user's own two weeks before testers (plan step 5), and moving it moves only a label, never a stored number.
  - **Basis of "half":** below half of the days covered, more than half of the window's daytime effort can be
    unseen, so the weekly number may be under half of the true one; at or above half the label would mostly be
    noise.
- **Decision: the version.** **`ModelVersion = "2026.11.3"`**, `affects: []` (no stored score or trend metric moves;
  two new `details` keys). A reader of the keys accepts rows of model ≥ 2026.11.3 only (`ModelAtLeast`, as
  `ActiveMinModel`); `details` is replaced whole on every upsert, so an older image's rescore drops the keys. Golden
  files change in `details` and `model_version` only: bump, then `make golden-update`, reviewed diff in PR A. The
  science needs only that a day without the grant has **no key**, never a 0; the storage gate is D336's (below).
  - **changelog.json** (date = PR A's merge day, ≥ 2026-11-27):
    - `summary_en`: "Heart-zone minutes. Once you have agreed to the privacy policy that covers them (adults only),
      each day records your heart-zone minutes: a minute with your heart rate at 40 to 59 % of your heart-rate
      reserve counts once, a minute at 60 % or more counts twice, with the same resting and maximum heart rate as
      strain. A workout recorded with only an average heart rate counts at that average for its whole length. The
      day also records how many minutes of heart rate it has outside your main sleep, so a watch worn little during
      the day can be told apart from a quiet day. No existing score changes."
    - `summary_de`: "Herzzonen-Minuten. Sobald du der Datenschutzerklärung zugestimmt hast, die sie abdeckt (nur für
      Erwachsene), hält jeder Tag deine Herzzonen-Minuten fest: Eine Minute mit Herzfrequenz bei 40 bis 59 % deiner
      Herzfrequenzreserve zählt einfach, eine Minute bei 60 % oder mehr doppelt, mit derselben Ruhe- und
      Maximalherzfrequenz wie bei der Belastung. Ein Training, für das nur eine durchschnittliche Herzfrequenz
      vorliegt, zählt mit diesem Durchschnitt über seine ganze Dauer. Außerdem hält der Tag fest, wie viele Minuten
      Herzfrequenz außerhalb deines Hauptschlafs vorliegen, damit eine tagsüber wenig getragene Uhr von einem
      ruhigen Tag unterschieden werden kann. Kein bestehender Score ändert sich."
    - `affects`: `[]`.
  - **Two rescores.** After PR A's deploy the **routine** rescore of a model bump runs (SCORING.md → Model version;
    OPERATIONS.md → Rescoring): it moves `model_version` and fills no key, because no account has a naming grant
    before January. The rescore that **fills the keys** runs once the January privacy version is in force: every
    account with consent, 400 days, per account with its own token:

    ```bash
    curl -fsS -X POST https://api.ryftlab.de/v1/recompute -H "Authorization: Bearer $ACCESS_TOKEN" \
      -H 'Content-Type: application/json' \
      -d "{\"from\":\"$(date -v-399d +%F 2>/dev/null || date -d '-399 days' +%F)\",\"to\":\"$(date +%F)\"}"
    ```

    Locally: `RESCORE_LOCAL=1 scripts/rescore_all.sh 400`. The age needs 91 days for its current value; 400 also
    fills the weekly history. A naming grant after that rescore is covered by the app's `POST /v1/recompute` for
    180 days (D336). Until a day is rescored under a grant it has no key and the component reads `missing` (never
    0 minutes).
- **Pins** (`rhr` 60, `maxHR` 190, reserve 130; one sample a minute unless stated):

  | Case | `heart_zone_minutes` | `hr_minutes_awake` |
  |---|---|---|
  | 61 samples, 60 min at 118.5 bpm (45 %) | 60 | 60 |
  | the same at 131.5 bpm (55 %) | 60 | 60 |
  | the same at 144.5 bpm (65 %) | 120 | 60 |
  | 30 min at 118.5 then 30 min at 144.5 (61 samples) | 90 | 60 |
  | boundaries: 112 bpm (exactly 40 %) / 138 bpm (exactly 60 %) / 111 bpm (39.2 %), one minute each | 1 / 2 / 0 | |
  | two samples 30 s apart, the first at 45 % / 20 s apart | 1 (0.5 rounds up) / 0 | |
  | samples at 12:00 (65 %) and 12:12: the gap capped at 5 min | 10 | 5 |
  | `maxHR` ≤ `rhr` | 0 | (minutes still counted) |
  | **sparse day:** night 23:00–07:00 without samples; a sample every 15 min 07:00–22:00 (61) at 86 bpm (20 %), those at 12:00 and 12:15 at 118.5 | 10 | 300 (covered: the boundary) |
  | the same from 07:15 (60 samples) | 10 | 295 (not covered) |
  | **night-only watch:** night 23:00–07:00, a sample every 5 min 00:00–07:00 and 23:00–23:55 at 60 bpm | 0 | 60 (`hr_minutes` 480; not covered) |
  | **run across midnight, sampled:** a sample a minute 23:20:00–00:40:00 at 151 bpm (70 %), nothing else | D: 78, D+1: 80 (the 23:59→00:00 interval is lost, as in `zone_minutes`) | D: 39, D+1: 40 |
  | **run across midnight, average only:** 23:20–00:40, `avg_hr` 144.5, no samples | D: 80, D+1: 80 | 0 |
  | average-only 10:00–10:30 at 125 bpm (50 %), one sample at 10:10 (151) and one at 11:00 | 30 (the 10:10 interval replaced) | 5 |
  | the same workout with only a sample each minute 10:00–10:30 at 151 (31 samples: covered) | 60 (the curve; the average ignored) | 30 |
  | an average-only workout hidden as a duplicate | 0 from it | |
  | window: 40 counted days, 20 covered / 19 covered | `ok` / `limited` | |
  | window: 60 counted days, `hr_minutes` 0 and 0 minutes on all | `missing`, 0 years | |
  | window: 60 counted days, the key on 3 (before the rescore) | `missing` | |
- **The storage gate** (D336, lead, 2026-11-30): a day measure of its own for **consenting adults**. The scoring
  pass computes both keys only with a grant whose version is in `model.NamesRyftAge` **and** a `birth_year` with
  `year(day) − birth_year ≥ 19` (D333's rule, by the day's year); `UpsertDailyScore` rechecks both under `lockApply`
  with the grant, as `active_min` (D311). Without either the keys are absent and every other value is unchanged. Not
  tied to `age.enabled`. Served on the day routes (typed `DailyScore.heart_zone_minutes`, `hr_minutes_awake`) only
  while the current consent names RYFT Age; stripped at a withdrawal, by the api's sweep and at a birth-year change
  that fails the rule (D336).
- **The name** (lead, 2026-11-30): the brief's name for the measure is another maker's feature name, and the brand
  rule keeps such names out of code and the API, not only out of copy. The key and the component are
  `heart_zone_minutes`; the copy says "heart-zone minutes".
- **Rejected:** deriving the value from `zone_minutes` (no 40–49 % band); a fixed daytime clock window such as
  08:00–20:00 (misses early and late training, and a different wake time is not less wear); D291's "8 distinct
  hours" day-watch rule (a watch worn only in bed covers hours 23–06, eight hours); hiding or locking the age on thin
  coverage (decided 18 November).

## D335 — RYFT Age: confidence, the interval, the trend and the what-if (2026-11-30)

- **The headline is live** (lead, 2026-11-30): the window ending **yesterday** (E = the last finished local day),
  computed on every read from the stored day rows and never stored; the trend and the what-if come from it. The
  weekly rows (D336) are the same computation with E = a Sunday; on a Monday the two coincide. A user who changes a
  habit sees it the next day, not after the week closes.
- **Confidence** (words, never a percentage; §6's proposal, made exact). One **point** for each core input (resting
  HR, steps, sleep, heart-zone minutes) whose quality is `estimated` or `missing` or whose state is `limited`, and one
  for a `preliminary` status. **0 points → `high`, 1 → `medium`, ≥ 2 → `low`**; `locked` and `unavailable` have
  none (`null`). VO₂max and regularity never add a point. The proposal left "preliminary and one input limited"
  open; counting both makes it `low` (two independent reasons for doubt).

  | Status | Resting HR | Sleep | Heart-zone minutes | Optional inputs | Confidence |
  |---|---|---|---|---|---|
  | full | measured | measured | ok | both present | high |
  | full | measured | measured | ok | both missing | high |
  | full | measured | measured | limited | — | medium |
  | full | measured | estimated | ok | — | medium |
  | full | missing | measured | ok | — | medium |
  | full | measured | measured | missing | — | medium |
  | preliminary | measured | measured | ok | — | medium |
  | full | missing | measured | limited | — | low |
  | full | measured | estimated | limited | — | low |
  | preliminary | measured | measured | limited | — | low |
  | full | missing | estimated | missing | — | low |
  | locked / unavailable | — | — | — | — | `null` |

- **The interval:** a **90 % percentile bootstrap over the counted days**, `B = 1000` (`behavior.Resamples`).
  - Order fixed so a test can pin it: the counted days sorted by date ascending; generator xorshift64* as
    `behavior.Effect`, seeded with **FNV-64a over the account id's 16 bytes, the bytes `ryft-age` and E as
    `YYYY-MM-DD`**, `| 1`: the same account and week give the same range; the next week has its own seed.
  - Each resample draws n = (counted days) indexes with replacement (`below(n)`, n draws in sequence) and recomputes
    **every day-mean** (steps, sleep, resting HR over the drawn days that have one, heart-zone minutes over the drawn
    days with the key) and the **regularity SD** over the drawn nights (repeats included, n − 1), then the delta.
  - What an input is and its state are decided once on the full data: a resample never adds or drops an input. A
    counted input that a resample happens to draw no day for (resting HR on few days) takes its point value in that
    resample. VO₂max is one reading, not a mean: constant across resamples.
  - The range is `sorted[50]` and `sorted[949]` (`B·5/100`, `B·95/100 − 1`, as `behavior.Effect`), widened to contain
    the point (a plateau can leave the point at the edge of the resampled spread), then `max(18, calendar_age + ·)`.
    A preliminary age gets its wider range from its fewer days; no extra widening.
- **Rounding and the sum.** Internally unrounded. The age, the delta, both bounds and the trend are rounded to 0.1
  year (half away from zero). The components are shown in tenths that **sum exactly to the rounded delta**: each
  floored to a tenth, then the missing tenths go to the largest remainders (ties in the order resting HR, steps,
  sleep, heart-zone minutes, VO₂max, regularity). Worked example: steps −0.610, zone −2.388 → delta −3.0, shown
  steps −0.6, zone −2.4. §7 row 4: resting HR 0.435, steps 2.136, sleep 0.801 → delta 3.4, shown 0.4, 2.2, 0.8 (the
  one tenth goes to steps, remainder .36 against .35 and .01). With the floor of 18 the components still sum to the
  delta, and the response says the floor applied.
- **The trend:** `trend = delta(4 newest blocks) − delta(13 blocks)`, both unrounded, then rounded to 0.1;
  negative means the last four weeks are worth more years younger than the 13-week number. **None** while the age is
  preliminary, and none unless **≥ 3 of the 4 newest blocks are valid** (the 28-day window's own minimum: most of its
  weeks, so it is not a two-week mean). **Like with like:** an input counts in both deltas only when both windows
  have it (VO₂max: a reading inside the 28 days; regularity: ≥ 7 nights in them); otherwise it is left out of both.
  The short window uses the same counted-day rule on its 4 blocks. Pins: 13-block delta −1.20, 4-block −1.62 →
  −0.4; a VO₂max reading only 60 days back → left out of both; 2 of the 4 newest blocks valid → `null`.
- **The what-if:** a pure function of the counted days, over **steps, sleep and heart-zone minutes only**; never
  resting HR, VO₂max or regularity (not behaviours one sets a target for).
  - **The unit** per behaviour is the user's own **week-to-week spread**: the sample SD (n − 1) of the valid weeks'
    means (steps a day; hours of sleep; heart-zone minutes a week = 7 × the week's daily mean), with a **floor**:
    500 steps a day (half the formula's 1,000-step step; about five minutes of walking), 15 minutes of sleep (the
    resolution people set bedtimes to), 30 heart-zone minutes a week (one brisk 30-minute walk, or 15 vigorous
    minutes). `unit = max(SD, floor)`; an SD of zero gives the floor.
  - **The target:** `current + n · unit` (sleep below 6 h up, above 9 h down; inside 6–9 h no option), with **n the
    smallest whole number ≥ 1 whose target gains ≥ 0.1 years** (the screen's precision; this carries heart-zone
    minutes below 115 across the flat start), **capped at the plateau** (9,000 steps; 6.0 or 9.0 h; 500 min). The
    target is rounded before its gain is computed (steps to 100, sleep to 5 min, heart-zone minutes to 5 a week), so
    the shown target and the shown years match. Capped with a gain below 0.1 years, or already on the plateau: no
    option.
  - **Rank** by **gain per effort**, effort = `(target − current)/unit` (n, or less when capped); ties by gain, then
    steps, heart-zone minutes, sleep. At most three (one per behaviour). Each option: the behaviour, the current
    value, the target, the years it gains and the age it gives. The copy says the what-if is static (§5): more
    activity also lowers resting HR later, which it does not show.
  - Pins:

    | Case | Option |
    |---|---|
    | steps 6,000, weekly SD 800 | 6,800, n 1, gains 0.488 (0.8 · 0.127833 · 4.773) |
    | sleep 5.5 h, weekly SD 0.25 h | 5.75 h (345 min), n 1, gains 0.401 (0.25 · 0.182322 · 8.790) |
    | sleep 5.6 h, weekly SD 0.3 h | 5.9 h = 354 min rounds to 355 (5.917 h): gains 0.507, not 0.481 (the rounding rule) |
    | heart-zone 150/week, weekly SD 40 | 190, n 1, gains 0.587 (−0.5135 → −1.1004) |
    | steps 6,000/800, sleep 5.5/0.25, zone 150/40 together | ranked zone 0.587, steps 0.488, sleep 0.401 |
    | heart-zone 50, SD 10 (floor 30) | 80 and 110 gain 0, 140 gains 0.367 → n 3, per effort 0.122 |
    | steps 8,800, SD 900 | capped at 9,000, gains 0.122, effort 0.222, per effort 0.549 |
    | steps 8,900 | capped, gains 0.061 < 0.1: no option |
    | sleep 9.5 h, SD 0 (floor 15 min) | 9.25 h, gains 0.643 |
    | sleep 7.5 h | no option |
    | steps SD 0 | unit 500 |
- **Rejected:** a confidence percentage (false precision); renormalising the bootstrap per resample (an input that
  appears and vanishes inside one interval); a trend while preliminary (two windows that overlap almost entirely);
  population-based effort units (the user's own spread is the honest measure of what a week can move); a resting-HR
  option (not a behaviour; it follows activity with a lag the static model cannot show).

## D336 — RYFT Age: the weekly rows, `GET /v1/age`, the gates, consent, deletion and export (RFT-141, 2026-11-30)

- **Context:** RFT-141 serves RYFT Age (`GET /v1/age`) behind a new flag: an age in years from 91 days of
  stored habits and fitness, with the years per input, a range, a confidence, a what-if and a weekly history
  (the model, the window rules and the confidence are D333–D335). This entry decides storage, the writer, the
  gates, consent, the storage of the per-day heart-zone values, deletion, merge, export and rollback. Design:
  `docs/work/2026-11-30-ryft-age-platform/design.md`; the review and the lead's resolutions: `review.md` there.
- **Adults only, by the year: `year(D) − birth_year ≥ 19`.** Everything RYFT Age computes or stores for a date D
  needs a `birth_year` that passes this rule: the headline (D = E = yesterday), each weekly row (D = `week_end`),
  each per-day value (D = the day). The birth date is a year only, so in the year someone turns 18 they can be 17
  on any of its days; from the year they turn 19 they are certainly 18 on every day (lead, 2026-11-30). The shown
  calendar age is therefore at least 19. The `CHECK`s below stay at 18: they pin the legal line as a database
  fact, the rule keeps a year's margin above it.
- **One row per account and closed week, `ryft_age_weeks`** (migration 0083): keyed `(user_id, week_end)`, the
  week's last local day (v1: the ISO Sunday; the table does not fix the weekday and each row records its window,
  so D333's rules can move without a migration); `status` (`ok`/`preliminary` only), `chronological_age`, `age`,
  `delta` and the interval as unrounded doubles, `confidence`, `valid_weeks`, `components` (jsonb, the Go type),
  `model_version`, `inputs_digest`, `computed_at`. A foreign key to `users` with cascade; `ryft_api` alone, CRUD;
  RLS as 0082. **`CHECK (chronological_age >= 18 AND age >= 18)`** makes "nothing stored under 18" a database fact.
  No sex, weight or birth year is copied into a row or hashed into its digest (a clear, D316, must not survive
  elsewhere). Locked results, the live headline, the what-if and the trend are never stored.
- **The api writes on read** (not scoring, not a tick): scoring has no grant on check-ins (D293) and a day sits in
  13 weekly windows; a tick would compute for accounts that never look, inside its 45 s budget. `GET /v1/age`
  reads one snapshot (the rows, at most 454 day rows' input columns, the check-in nights, the newest VO₂ max in
  each week's window, the profile; no raw heart rate), backfills up to twelve closed weeks on the first read, and
  runs the model only for **due** weeks: no row; another `model_version` (equality, so a rollback recomputes
  too); an `inputs_digest` that no longer matches (SHA-256 of the week's gated day values and VO₂ max reading;
  **no profile field**: sex, weight and birth year take few values, so a digest over them could be guessed back);
  or a fitness component that, recomputed from the current profile, differs from the stored one (a HealthKit
  weight or `sync.fitness_types` that changed without a `PATCH`). The bootstrap is seeded as D335 (FNV-64a over
  the account id's 16 bytes, the bytes `ryft-age` and `week_end` as `YYYY-MM-DD`), so equal inputs give an equal
  row. The write takes `lockApply` with `lock_timeout` 500 ms, rechecks the admitting grant (`sameGrant`) against
  `NamesRyftAge` and the birth year, upserts the due weeks, deletes considered weeks that no longer have an age and
  rows beyond the newest 52. Busy, a changed grant or birth year, or a failed write: the response is still served,
  nothing is saved, one fixed line `ryft age weeks not saved` with a closed `reason`. A failed input read is
  `503`, nothing written. **No event:** nothing consumes the rows (no outbox row, no topic); idempotent by the
  conditional upsert (D100).
- **Order of the checks:** the beta gate (middleware; the route is not in `gateOpen`), the flag's `404` without a
  code, `200 locked` `birth_year_missing` (`history: []`; reads no health table and not `ryft_age_weeks`, pinned
  by a query tracer), `200 unavailable` while year(yesterday) − `birth_year` < 19 (body `{"status":"unavailable"}`
  only; no health table read), `403 consent_required` (ignores `CONSENT_ENFORCE`), then `locked`
  `not_enough_data` with progress, `preliminary` or `ok`. The route has no query parameter and ignores unknown
  ones, as every route of the API, so there is no `400` step. The two account checks precede consent because a
  minor must see nothing, not a consent screen, and a hidden feature does not ask for consent first (D332).
- **Consent:** one new code list, `model.NamesRyftAge`, empty until the January version adds itself in the same PR
  as its text (D306, D332); every version in it is also in `NamesProfileBody` (a test). Per input: VO₂ max only
  under a `NamesProfileBody` consent (D311), sex and weight as D306/D315 resolve them, check-in nights only while
  `recovery.checkin` is on (D299); otherwise the fitness component is `missing` with `needs`. Nothing depends on
  RYFT Plus.
- **The per-day heart-zone values are a day measure of their own for consenting adults.** `heart_zone_minutes`
  and `hr_minutes_awake` (D334) are stored only while the scoring pass holds a current grant to a `NamesRyftAge`
  version **and** the account's birth year passes the rule for that day (`year(day) − birth_year ≥ 19`);
  `UpsertDailyScore` rechecks both under `lockApply` with the grant (D311's mechanism, beside `active_min`; a
  birth-year `PATCH` takes the same lock). They are **not tied to `age.enabled`**: a rollout switch must neither
  create nor erase health data, so the values are kept for consenting adults whether or not RYFT Age is shown to
  them; privacy §3 names them, and §2's "not yet available" covers RYFT Age only. Served on the day routes as
  typed optional `DailyScore.heart_zone_minutes` and `hr_minutes_awake` only while the current consent names RYFT
  Age, so the app's export carries them. Why gated at all: 2026-11-28 does not name the values, storing is
  processing, and D311 P1 gated `active_min` on the same grounds. Days scored before the grant fill when rescored:
  the app sends `POST /v1/recompute` for 180 days after a naming grant, and the owner rescores every account once
  the January version is in force; the rescore after PR A's deploy is the routine one and fills no day (no
  account has a naming grant before January).
- **Erasure.** A withdrawal (`RevokeConsent`, in its transaction under `lockApply`) **deletes the account's weekly
  rows and strips both day keys** (`details - 'heart_zone_minutes' - 'hr_minutes_awake'`): derived values that a
  `403` hides would be data the user can neither see nor export (D332's blocker). These are the two exceptions to
  "a withdrawal deletes nothing". The strip needs **migration 0085: `GRANT UPDATE (details) ON daily_scores TO
  ryft_api`**, a column grant only: in `roles_test.go` `ryft_api`'s table-level set on `daily_scores` stays
  `SELECT, DELETE`, and the column cases gain `UPDATE` on `details` (true) while `coverage` and every other column
  stay false. **Any `PATCH /v1/me` that changes `sex`, `weight_kg` or `birth_year`** deletes all the account's
  weekly rows in its transaction (it holds `lockApply`, as for sex and weight today, D315, and now for the birth
  year); a birth-year change also strips the day keys of every day the new year fails (all of them when it is
  cleared). The rows are rebuilt on the next read. The **sweep**, one idempotent step of the api's tick with the
  version list passed from Go, deletes the weekly rows and strips the day keys of every account without a current
  naming grant or without a birth year, and of every week and day that fails the rule; it is the net for a policy
  rollback (D319), a rollback image and any other writer of `users`. **The flag off** keeps the rows, unread and
  unwritten, and leaves the day keys alone. **A merge** drops `from`'s rows (counted; derived) and `to`'s
  recompute after the caller's rescore. **Deletion:** `eraseUser` and the cascade; D330's catalog test covers the
  table by its foreign key.
- **Export:** `history[]` lists every stored row (at most 52) with every stored value but the digest, a one-way
  check value that holds no data of its own; the app's export reads it, and the per-day values with the day
  routes' typed fields. While the flag is off for an account, its weeks are available on request: OPERATIONS →
  RYFT Age carries one SQL that returns one account's rows in the `history` shape (PR B), so the operator answers
  an Art. 15 request without code.
- **No outflow:** no age, delta, interval, status, component, input value, week date or birth year in log
  attributes, error strings (`ageStoreError` hides a CHECK violation's row), metric labels, traces, push, admin
  views or analytics events. No new production metric or policy: write failures log at `ERROR` (`ryft_errors`), the
  sweep fails its tick step (policy 3). **Accepted:** the access line's status and response size tell
  `unavailable` and `birth_year_missing` apart from an age; that is the operator's own access log, as for every
  route, and holds no value.
- **The January privacy version** names RYFT Age in §2 (until it ships; RYFT Age only), §3 (what is computed and
  from which inputs: the birth year always, the morning check-in as a sleep source, sex and weight for VO₂ max;
  the per-day heart-zone minutes and the heart-rate wear time outside sleep as a day measure of their own), §5
  (explicit consent), §8 (what a weekly row holds, at most 52, deleted at a withdrawal and at a change of sex,
  weight or birth year; the per-day values kept like the day scores until account deletion or a withdrawal), §9
  (the export with the per-day values; the digest not exported), §11 (from the year one turns 19), §12
  (information, not a decision) and §13; the lines are in `privacy-note.md` beside the design. Its PR adds its
  version to `NamesRyftAge` and `NamesProfileBody`; PR B (the erasure and 0085) is in production before it.
- **Flag:** `age.enabled`, enabled at 0 % with an empty allow-list (migration 0084, `ON CONFLICT DO NOTHING`).
- **Rejected:** scoring as the writer (no check-in grant, 13× write amplification); a weekly tick (budget, computes
  for everyone); keeping rows or day keys after a withdrawal (D332's way for user input; these are derived);
  storing the per-day values for everyone (D311 P1) or from the year one turns 18; tying them to the flag; profile
  fields in the digest (guessable; a clear must not survive in a hash); timestamps for staleness (a scoring commit
  racing the snapshot is missed; the digest is not); a `400` for unknown query parameters (the API ignores them).
- **The contract's choices** (api-contract-owner, accepted by the lead, 2026-11-30): the age rule is judged by the
  year of `window.to` (yesterday), the same year D333's calendar age uses, so 1 January opens no gap; `DELETE
  /v1/me/consent` erasing the weekly rows and stripping the day keys are the two exceptions to "a withdrawal
  deletes nothing"; `source` is `apple_health` (a direct connection too), `check_in` or `both`, never a device
  name; `confidence`, `state` and `quality` are closed, `status`, the locked reason, `input`, `source`, `needs` and
  `unit` open; `needs` has nine values (`sex`, `weight`, `vo2max_reading`, `consent`, `watch_resting_hr`,
  `watch_sleep`, `more_nights`, `more_days`, `daytime_heart_rate`); sleep and its targets are in minutes; an
  option's `age` is the headline `age` minus its `years_gained`, not below 18.0; a missing input gets no option;
  `history` is in every answer but `unavailable`, rounded, and `[]` for `birth_year_missing`.
- **Sick or injured periods (D332) stay in the window in v1** (lead): the status has its own consent, and a sick
  week is still a week of data. Revisited with the user's own two weeks.
- **Rollback:** PR B: the flag off, revert, deploy; the table, the flag row and 0085's grant stay (additive, no
  down-migration). An older image erases nothing on a withdrawal, so the operator runs `DELETE FROM
  ryft_age_weeks;` and the sweep's strip statement with the naming versions written out (OPERATIONS → RYFT Age)
  once, then daily until the roll-forward, whose first tick takes over. PR A: revert; every reader ignores the
  keys, and a day loses them at its next rescore (`details` is replaced whole).
- **Codex round 1 on PR B (#293, 2026-12-01), lead.** (1) *Recheck at the answer, not only at the write.* The
  route ran the save only when a week was due, and served its answer whatever the save said, so a withdrawal or a
  birth-year correction that committed during the read still got a health value. Now **every answer with a value
  runs the save**, also with nothing due: under `lockApply` it rechecks the grant, the adult rule with the
  **current** birth year (`ErrAgeNotAdult`) and the profile, writes only when there is something to write, and
  reads the history back in its own transaction. Any refusal sends **no value**: a changed grant answers `403
  consent_required`, a birth year that now fails the rule `unavailable`, everything else (busy, a birth year or a
  profile corrected but still adult, a timeout, an error) `503` with `Retry-After: 5`. This replaces "busy, a
  changed grant or birth year, or a failed write: the response is still served" above. Cost: every answer takes
  `lockApply` for one short transaction (500 ms lock wait), so a `GET` that meets a long sync apply of the same
  account is a `503` it retries. (2) *The manual weight's time is part of the profile basis.* `ageProfile` carries
  `weight_manual_at` (µs): a same-value manual weigh-in can overtake a different HealthKit weight, so it is a
  change; a `PATCH` that sends `weight_kg` again now erases the weeks, and a save from before it is refused. (3)
  *`history` comes from committed rows* (read under the lock after the write), never from the plan; a save that
  times out answers `503`. (4) *0085's plain `CREATE INDEX` on `daily_scores`* is accepted under D284's
  convention (as #269's 0078, D309): the migrator runs each file in a transaction, so no `CONCURRENTLY`; the
  build holds a SHARE lock on `daily_scores` (scoring's writes wait) for one pass over a beta-size table that
  writes no entry; `lock_timeout` 5 s bounds the wait. Revisit with a separate maintenance step before
  `daily_scores` is large.
- **Codex round 2 on PR B (#293, 2026-12-01), lead.** *A withdrawal recorded during a rollback.* A revision
  before #293 revokes the grant and erases nothing; a re-grant after the roll-forward but before the next tick made
  the account eligible again, and the sweep kept the old weeks and day keys for good. The sweep now also erases
  every week and strips every day key **computed before the account's last withdrawal** (`max(revoked_at)` of its
  `health_processing` consents), whatever the current grant. No migration: both tables already have `computed_at`
  (`daily_scores`: the upsert's `now()`, under `lockApply`, after the grant that admits the keys;
  `ryft_age_weeks`: the api's clock at computation, so a skew can only drop a week early, and the next read
  rebuilds it). Left open: between the re-grant and that tick, a `GET` may still show such a week (an unchanged
  digest is not rewritten); the next tick erases it.

## D337 — RYFT Age goes live: privacy 2026-12-01 names it, a one-off Cloud Run job rescores, the flag to 100 % (RFT-141, 2026-12-01)

- **Context:** RYFT Age is on main (#290, #292, #293), dark behind `age.enabled` at 0 % and computing nothing until an
  account consents to a version in `model.NamesRyftAge` (empty). The owner, the only tester, wants it on for every
  account at once, and legal review does not block (the conservative wording is taken; the review stays RFT-155).
- **Decision: the version.** Privacy **2026-12-01**, published, with the lines of
  `docs/work/2026-11-30-ryft-age-platform/privacy-note.md` (§2, §3, §5, §8, §9, §11, §12, §13), the RYFT Age inputs named
  one by one and "an estimate, not a diagnosis". It is added to `NamesRyftAge` (the first) **and** `NamesProfileBody`
  (else every account consenting to it would lose the profile body gates; `TestRyftAgePoliciesNameProfileBody` pins
  it). `athleteStatusPolicyVersions` stays empty (the text does not name athlete status). Two deviations from the
  note, both on the conservative side: §2 says the heart-zone minutes per day are kept from the consent on whether or
  not RYFT Age is available (they are computed under the grant alone, D336), and §9 promises the day keys and weekly
  rows in the export only "where the app includes them, and otherwise on request" (the shipped app has no RYFT Age
  and may not carry unknown day keys into its export file).
- **Decision: `CONNECT_MIN_POLICY_VERSION` moves to 2026-12-01.** The runbook's rule (D259): a new purpose of health
  data moves the cutoff. No effect today (`CONNECT_PROVIDERS` is empty).
- **Decision: the rescore is a one-off Cloud Run job.** No route rescores another account (`POST /v1/recompute` takes
  the account's own token), `rescore_all.sh` needs the gone cluster, and the shipped app does **not** recompute on a
  grant (it only syncs; OPERATIONS.md said otherwise, corrected). `scoring rescore` was built to run as a job
  (`CLOUD_RUN_JOB`, D246's config), so the operator creates `rescore` from the live scoring image with scoring's
  account, role and pinned password, executes it once and deletes it (OPERATIONS.md → Rescoring → Every account on
  GCP). Not kept in git or Terraform: a standing job would be a second scoring writer to keep in step with every
  deploy, for a step that runs once per model or policy change. Rejected: a new admin route (a write path into every
  account for a one-off), keeping the job (drift).
- **Order:** smoke account's consent forward → merge (deploy) → the testers consent in the app → the rescore job →
  `age.enabled` to 100 %. The flag before the consent would harm nothing (`403 consent_required`), but the app has no
  RYFT Age screen yet (app RFT-142), so the flag changes nothing a user sees until that build.
- **The app:** its consent screen takes the version from `/v1/config` and asks again on `consent_required`, so a new
  version needs no app change. Its summary list of data types names neither RYFT Age nor heart-zone minutes; the
  conservative step is to add them to that line in RFT-142's build. The RYFT Age screen itself is RFT-142.

## D338 — Train writes need a current consent; Train deletes and reads do not (2026-12-01)

- **Found:** a Codex review of the app's #171. Only `POST /v1/train/import` (D140) checked consent among the Train
  routes; `PUT /v1/sessions/{id}`, `POST /v1/sessions/{id}/complete` and the exercise and plan writes stored data
  without one, so a phone whose local gate lagged a withdrawal on another device could still upload workouts.
- **Decision:** `POST /v1/exercises`, `PATCH /v1/exercises/{id}`, `PUT /v1/plans/{id}`, `POST /v1/plans/{id}/enroll`,
  `PUT /v1/sessions/{id}` and `POST /v1/sessions/{id}/complete` answer `403 consent_required` without a consent to
  the current policy. The gate is a wrapper (`trainConsent`) around the route, so it runs before the body is read
  (D129), and `CONSENT_ENFORCE=warn` acts as `on`, as for the import, the recovery writes and nutrition: no app build
  that sends these lacks the consent screen.
- **Open on purpose:** every Train `DELETE` (`/v1/exercises/{id}`, `/v1/plans/{id}`, `/v1/plans/enrollment`,
  `/v1/sessions/{id}`) and every read. The existing rule: nutrition gates `POST`/`PUT`/`PATCH` only, withdrawing
  deletes nothing, and the app's ADR 0008 sends `DELETE` as erasure without a consent. Deleting one's own data after
  a withdrawal must keep working.
- **The app:** no change. `APIClient` maps `403 consent_required` to the gate on every route; `TrainSyncService`
  holds every `403` (an exercise is passed over and resent) and replays after consent.
- **Not closed here:** the window between the gate and the commit (D300 re-checks the grant inside the recovery
  write's transaction). A withdrawal landing in that window lets one write through; the same holds for the import.
  A follow-up if the Train writes ever need D300's guarantee. A session that passed the gate is still scored after
  the withdrawal (scoring does not check consent), as for an import in the same window.
- **Consequences:** without a consent the gate answers before the path and the body are validated (a malformed `{id}`
  gets `403`, not `400`). Discarding through `PUT /v1/sessions/{id}` (`status: discarded`) and archiving through
  `PATCH /v1/exercises/{id}` (`archived: true`) are writes and are refused too; `DELETE` removes the same data
  without a consent. `DELETE /v1/sessions/{id}` rescores the session's days: a side effect of the erasure, kept.
- **One wrapper:** the Train writes and the recovery writes share the gate (warn acts as on), so neither silently
  follows the other's helper; the import and nutrition keep their inline checks.
- **Follow-ups (not here):** other health-data writes without a consent check: `PUT /v1/journal/{day}`,
  `POST`/`PATCH /v1/behaviors`, `PATCH /v1/me` beyond `sex`/`weight_kg` (`max_hr`, `sleep_base_min`, `birth_year`),
  and `POST /v1/recompute` after a withdrawal.
- **Rejected:** gating `DELETE` too (it would lock a user out of erasing their own sessions after withdrawing).

## D339 — RYFT Age inputs as documented: missing heart rate, carried resting HR, in-bed nights, no minute twice (RFT-173, 2026-12-02)

- **B-14, missing heart rate.** Six days at 60 heart-zone minutes and six days without heart rate gave 210 min/week
  (−1.394 years) when the missing days were stored as zero. The measured days alone give 420 min/week (−2.388 years).
  Both day keys require a positive sample interval or a counted average-only workout, plus the existing grant and
  adult rule. A lone sample supplies no interval. A stored zero now represents a day with heart-rate data.
- **B-3, own resting HR.** The sequence 70, carried 70, 62, carried 62 gave four measured days at 66 bpm.
  Scoring marks the two carries with `details.rhr_carried: true`, so RYFT Age counts two own readings and reports
  `missing` with `watch_resting_hr`. Recovery still uses `daily_scores.rhr`, including the previous day's value.
- **B-4, in-bed-only nights.** A device recording only 390 min in bed gave 351 min measured and +0.240 years.
  Scoring marks the fallback with `details.sleep_in_bed_only: true` and stores next to it
  `details.sleep_in_bed_union_min`, the union of the night's in-bed intervals. RYFT Age reads only that union
  (390 min, 0 years in this case; amended in the review round below) and keeps the device start, end and `apple_health` source. Sleep and regularity
  are estimated when at least a quarter of nights are in-bed-only or check-ins. A check-in fills a day that
  lacks an admitted device night. `sleep_actual_min` and the 0.9 fallback still serve Recovery and Sleep.
  Estimated, not missing (scoring-scientist, 2026-12-02): an in-bed night carries what a check-in carries, with
  recorded rather than recalled times, and dropping it would lock in-bed-only users out for nothing; time in bed,
  not 0.9 × in bed, keeps one documented bias instead of a second unvalidated constant. "Never measured" is about
  the night; `quality` labels the window, as it does for check-ins. In-bed nights from a fixed sleep schedule can
  make regularity look better; the 25 % estimated rule is the guard (RYFT_AGE.md §10).
- **B-15, disjoint minutes.** The vigorous workout from 00:01 to 23:59 and vigorous samples at 00:00 and 00:10
  gave 2,886 weighted minutes. Clipping the workout to the day and subtracting the union of average-only workouts
  from capped sample intervals gives 2,878. Overlapping workouts use the highest weight. Sampled awake time
  uses the same intervals as before. Weighted minutes are bounded by twice the local day's length.
- **The hint for a missing component (lead).** With the zeros gone, an iPhone-only window has no zone values at all.
  Fewer than 4 counted days with any heart rate (a zone value, or `hr_minutes` on a day scored without the grant)
  says `daytime_heart_rate`; heart rate on 4 or more days but fewer values says `more_days` (scored before the
  consent; a rescore fills them). A window whose days all hold a measured 0 is `limited` with 0 years, no longer
  `missing`: a 0 is now a measurement, and both cost one confidence point.
- **Model 2026.12.1.** The API and RYFT Age require this model for the two day keys. RYFT Age also requires it
  for resting HR and device nights because earlier rows lack provenance. Steps and the check-in fallback are
  still available from older days. The paper’s constants and all current trend metrics stay the same
  (`affects: []`). The two new booleans are stored in the existing `details` JSON, present only when true.
  The change needs no migration.
- **Rescore.** After deploy and before turning on `age.enabled`, run the one-off 455-day Cloud Run rescore
  (OPERATIONS.md → Rescoring → Every account on GCP, referenced in RYFT_AGE.md §12). The next eligible age read
  rebuilds the weekly rows using the rescored days and the new model version.
- **Rollback.** Revert the PR and deploy the older image. Its RYFT Age reader ignores both provenance keys,
  accepts heart-zone values present under the old floor and uses persisted resting HR and asleep minutes as before.
  Its day API passes the provenance keys through as free-form details. An older scoring pass replaces
  `details` and restores the old rules on each day it rescored. **Deploying forward again** after such a rollback
  leaves 2026.11.3 rows that the new reader takes no resting HR, device night or zone keys from: a stored week
  recomputed from them would turn locked; the guard below keeps such a week as stored until the 455-day rescore,
  which runs again before anyone reads RYFT Age (harmless while `age.enabled` is off with an empty allow-list).
- **Review round (the architect's Codex review of #301, 2026-12-02).** Four rules, each at one choke point:
  - *A missing reading is not a measurement.* A heart-rate sample interval counts for the zones, the awake time and
    "has heart rate" only with a reading above 0 and a positive duration (`heartRateInterval`); a workout average
    only when above 0. Sync accepts `avg_hr = 0` and samples with a 0 or omitted value; before, such a day stored a
    measured 0 and halved the RYFT Age mean (B-14 again). Strain and the other scores keep their rules.
  - *Samples cover a workout only with a usable interval* (`sampledWorkout`): two samples at one instant no longer
    drop a valid average (a 30-minute vigorous workout gave nothing instead of 60 weighted minutes).
  - *In-bed time once.* Storage allows overlapping same-source in-bed segments (23:00–05:00 and 00:00–06:00 summed
    to 720 for a 420-minute night, +7.7 years on the sleep component). RYFT Age uses `sleep_in_bed_union_min`;
    without it the row is not a device night. `in_bed_min`, Sleep and Recovery stay as they are.
  - *The rescore covers the retained history.* The oldest retained week ends 357 days before the newest closed
    Sunday (which is 1–7 days before today) and needs 91 days of inputs: 455 dates back from the local today
    (`ryftage.RescoreDays`). `rescore -days` takes 1–455 (default 455) and runs the engine in chunks of at most 400
    (D22's cap stays). **A stored week is neither rewritten nor deleted while its 91-day window holds a day row
    scored before 2026.12.1**; it is served as stored. So a partial or failed rescore loses no week: the same command
    again finishes it. A week not stored whose window holds such a row is neither computed nor stored until the
    rescore reaches it, and while yesterday's window holds one there is no live age: the newest closed week, when
    stored, is the held headline (D351), else `locked` `not_enough_data` without `window` or `progress` (Codex #311
    r2: a first materialization or a live age from mixed-version rows would be wrong and, once stored, kept).

## D340 — Time in bed alone estimates Sleep (RFT-176, 2026-12-02)

- **Rule.** Keep the 90 % fallback for Sleep and expose `sleep_estimated`. Exclude that performance from Recovery
  and Readiness, and exclude estimated nights from the learned sleep base. A day with only estimated sleep does not
  add to calibration's `W`. The Today target uses D291's wearable-night rule and the eligible check-in fallback.
- **R2/P3.** 475 minutes in bed gives 427 estimated asleep and 89 performance. Recovery and Readiness go from
  89 to null. With resting HR 60 alone and no baseline, both scores are 50. A current check-in of 60 drives the
  target on a non-wearable night.
- **What moves.** Recovery, Readiness, their calibration reason, and the learned base can change. Today selects its
  target on read; the strain target is `null` on a day without a recovery and without an eligible check-in (the app
  keeps its fixed band). The MORNING_SCORE push needs a recovery (`notify/service.go` counts the day `stale`
  without one), so it stops on in-bed-only nights without HRV, resting HR or respiratory rate, the usual
  phone-only case. RYFT Age keeps the stored in-bed union under D339. Whether to change the 90 % estimate remains
  open.
- **The learned base in the rollout (Codex #311 r1, finding 1).** An older model may have learned the base from
  phone nights, and the weekly estimate keeps a stored base when it finds too few nights, so the rescore alone left
  it. The rescore job now reconciles it first, per account (`ReconcileLearnedBase`): it
  rescores the learner's window (30 dates through today and the day before) with the base in use and runs the
  estimate on those rows. A confirmed estimate is stored as the weekly one is; an unconfirmed one is dropped
  (`sleep_base_learned_min` / `_at` cleared) and a base not set by hand returns to 460. A base set by hand is never
  changed, though its unconfirmed estimate is dropped too, so turning manual off cannot bring it back. The 455-day
  range then runs with the base this leaves. It also resets a base learned from a watch the account no longer wears
  (fewer than 14 measured nights in 30 days): the rule is "confirmed by measured nights", and the weekly estimate
  learns again once there are enough. When the base moves and the range is shorter than the window (`-days` below
  31), the range starts at the window, so no day keeps the old base. The weekly estimate keeps its "too few nights
  keeps the base" rule (D67).
- **One decision per rollout (Codex #311 r2, findings 1 and 3).** The window is scored with the base in use before
  the estimate, and the base reaches recovery through sleep performance, so a retry that learned again from rows
  scored with the new base could end on another one (nights near the recovery threshold of 67: 540 → 450, then 430).
  The decision is therefore stored per model version: migration 0095 adds `users.sleep_base_reconciled_model` and
  `_outcome`, written in the statement that sets or resets the base (`store.ReconcileSleepBase`). A rerun or a retry
  for the same version gets the stored outcome back without rescoring the window or learning again, widens a short
  range the same way, and so ends on the first run's base and rows; the decision is rechecked under the row lock, so
  of two concurrent runs one decides. The next model version reconciles afresh; the weekly estimate ignores it. The
  history read, the estimate and the write run in one transaction under lockApply, and with consent enforcement on
  the grant that admitted the account must still be the current one: after a withdrawal (or a new grant) nothing
  changes and the account fails with `ErrNoConsent` for this run.
- **Rollback.** Revert D340 and rescore with the restored model to restore the previous scores and history inputs.
  The optional API field can be absent, and the existing JSON keys need no migration. 0095's two columns stay
  (nullable, read by nothing older); a rescore of a later model reconciles afresh.

## D341 — Calendar history for baselines and Sleep (RFT-177, 2026-12-02)

- **Rule.** Baselines and `W` use the preceding 30 calendar days. The learned Sleep base uses 30 dates through
  today. Debt applies 0.7 decay per calendar night for seven nights, with missing nights contributing zero. The
  planner uses seven calendar nights through today for debt and available efficiency readings.
- **Vectors.** D2 gives 42 minutes of debt (was 60). D5 gives 0 (was 126). Planner efficiency is 95 % with
  505 minutes in bed (was 85 % and 565). In the 40-day history with a ten-day gap, `W` is 20 and the HRV baseline
  is 40 ms with or without stored empty rows.
- **What moves.** Baselines, calibration, debt, need and scores that use them can change after a rescore.
  The planner changes on read. The decay and window lengths stay fixed. Recalibration of the decay remains open.
- **The learned base's window (Codex #311 r1, finding 4).** The estimate's candidates are the 30 dates through
  today; the day before them is read for its strain only, so the oldest night is judged like the others (it used to
  count as after an easy day).
- **RYFT Age (Codex #311 r1, finding 2).** The calendar window also moves the resting-HR fallback (the baseline mean
  on a day without its own resting HR) behind Strain and the heart-zone minutes. RYFT Age's input floor
  (`ryftage.FirstZoneModel`) is now 2026.12.3, not 2026.12.1: a day row of an older model is unrescored, so a stored
  week whose window holds one is served as stored (D339's hold) until the rescore reaches all 91 days, and a
  partially rescored week never mixes the two fallbacks. Chosen over keeping the old row-count fallback for the zone
  input: that would keep a second history read and a rule nothing else uses, for one rollout. The cost is that
  stored weeks wait for the rescore after the deploy, as they did for 2026.12.1. The API's heart-zone keys keep
  their 2026.12.1 floor (`scoring.HeartZoneModel`): a single day mixes nothing.
- **Rollback.** Revert the calendar bounds and rescore with the restored model. Both models read the same rows.

## D342 — Use one source per overnight signal (A-23, 2026-12-02)

- **Rule.** For each of SDNN, respiratory rate and SpO₂, average the sleep winner's samples in the overnight
  window. If that source has none or the night has no sleep record, use the source with the most samples of
  that type, with ties ordered by source name. Resting HR continues to use D351.
- **Vector.** Three watch readings at 42 ms and 24 ring readings at 70 ms previously gave 66.9 ms.
  Ring sleep gives 70.0 ms, watch sleep gives 42.0 ms, and a night without sleep gives 70.0 ms.
- **Unusable readings (Codex #311 r1, finding 3).** A reading ≤ 0 is none: it neither ranks a source nor enters the
  mean, and a night with no usable reading has `null`. Five zeros from the sleep winner beside two ring readings of
  55 and 57 ms gave 0.0 ms; they now give 56.0. The wearable-night rule (`wearableNightSQL`) needs `hrv_ms > 0`, so a
  stored 0 from an older model makes no wearable night.
- **What moves.** Overnight readings, their baselines, Recovery and Readiness may change on multi-device nights
  and on nights with zero readings. Comparing readings from different devices on successive nights remains open.
- **Rollback.** Revert the source selection and rescore with the restored model to return to pooled readings.

## D343 — Use the profile sex for heart-rate strain (RFT-183, 2026-12-02)

- **Rule.** One set of coefficients feeds coaching and scoring. Day and workout TRIMP and the Fitness RPE
  fallback use 0.64 / 1.92 for male, 0.86 / 1.67 for female and RYFT’s 0.75 / 1.795 midpoint otherwise.
  The profile's sex counts only once the account's current consent is to a policy version that names sex for
  strain (`model.NamesSexInStrain`); that list is empty today, so every account gets the midpoint until then.
  The profile-body consent (`model.NamesProfileBody`, D310) does not open it: its §3 lists sex's uses as resting
  energy and RYFT Age only, and an Art. 9(2)(a) consent must name the purpose (security-privacy review, round 2).
  The effective intensity floor and scale of 80 stay fixed.
- **S1.** At 75 % heart-rate reserve for 60 minutes (resting HR 60, max HR 190), male gives 92.07 TRIMP and
  14.4 Strain, female gives 104.73 and 15.3, and the midpoint gives 99.27 and 14.9.
- **What moves now.** Every account moves to the midpoint: men's Strain rises by about 0.5 in S1 (14.4 → 14.9),
  women's by about 0.5 as well (from the male curve's 14.4 to the midpoint's 14.9, not to 15.3). A 60-minute
  rated workout at RPE 8 counts 123.1 TRIMP in Fitness for everyone. The higher Strain can raise the next night's
  need by the existing three minutes per point and increase the Readiness penalty; workout loads and Fitness load
  rise too. Nutrition's strain budget (`nutrition/score/strain_budget.go`) still compares workout strain with the
  male curve's 0.7317 TRIMP/min at 60 % HRR, so the same session's higher midpoint Strain raises its intensity
  weight and can move refuel and carb targets.
- **When the policy ships.** The privacy policy PR (the owner's) adds the §3 sentence that names sex for strain
  and adds its version to `NamesSexInStrain` in the same PR (and updates the published-versions pin in
  `scoring/profile_test.go`, which fails until it does); a rescore then moves accounts consenting to that
  version and with a profile sex to their curve (men back to 14.4, women to 15.3 in S1). The 13 Dec–1 Jan model
  freeze applies to that rescore's timing; the owner decides when it runs.
- **Open.** The scoring scientist calibrated the scale of 80 and its anchors on the male curve. Validation of the
  anchors on the female curve remains open. A per-sex reference in Nutrition's strain budget is the Nutrition
  owner's call. Once sex counts, a sex change (or a consent that lets it count) moves stored days and workout
  loads only after a recompute or rescore, while the Fitness rating fallback reads the current sex at once. Sex is
  not re-checked under the consent lock at save (accepted, review round 2 item 3). Coaching's load reads sex from
  the n2r profile outside `StrainSex` and without a consent check, and neither privacy text names sex for training
  load; that is pre-existing, out of scope here (item 4) and needs its own ticket.
- **Rollback.** Revert the scoring change and rescore with the restored model to return to the male curve.

## D344 — Coaching macros fit the energy budget (RFT-173, 2026-12-02)

- **Context.** The full class carbohydrate target could raise the day's energy above expenditure while the plan
  still showed a calorie deficit (C-01, D271).
- **Decision.** Set the energy target first, then fit protein, the fat floor and the carbohydrate floor. Use
  a 3 g/kg carbohydrate floor for moderate and key days, a 4.5 g/kg floor for protective and RED or YELLOW days,
  and the full class target for race and taper days, and never less than 130 g (the adult carbohydrate RDA, added
  after the scoring-scientist's review: a 60 kg rest day at FFM 45 and base 1,300 otherwise got 78 g). Pause a
  fat-loss deficit when the floors require it and raise energy only as needed to fit them. Publish the first
  applicable reason in the open `deficit_suspended_reason` field. The day's carbohydrate floor also covers the
  planned session's minimum fueling (30 or 60 g/h × hours): the fueling card is computed before the macro fit, so
  it can never ask for more carbohydrate than the day holds (the architect's review, H1: 223 g budgeted against
  240 g during a four-hour key ride). A planned session counts as projected exercise from its start until measured
  exercise replaces it or the local day ends; before, it dropped out at its start while the card stayed active.
  The 130 g floor is the adult RDA (Institute of Medicine, Dietary Reference Intakes for Energy, Carbohydrate,
  Fiber, Fat, Fatty Acids, Cholesterol, Protein, and Amino Acids, 2005). [Training-to-Nutrition plan](SCORING.md#training-to-nutrition-plan)
- **Rejected.** Letting the full class target raise energy on ordinary training days; capping energy at maintenance
  and cutting carbohydrate below its floor (the floors are guardrails, the raise is reported).
- **What moves.** New coaching plans (`coachingModelVersion` 1.1.0), the budgets they feed in N2R and new adherence
  calculations. Plans frozen under D295 stay as served.

## D345 — N2R carb tiers use intensity-weighted minutes (RFT-173, 2026-12-02)

- **Context.** Long easy workouts inherited high carb targets and short walks could trigger ultra (C-02, C-23).
- **Decision.** Invert measured strain and use the resulting rate to weight each workout against RYFT's strain
  model at 60% heart-rate reserve (0.7317 TRIMP/min), capped at 1; unknown intensity weighs 0.5, HIIT or strength
  load ≥ 12 without strain 1; a strain of 0 with a heart rate is a measured 0. Count the highest active weight
  during overlaps. A turnaround is two demanding sessions: the first starts on the day and opens a refuel window,
  the next is a later workout that opens one too (or the planned `next_workout_start_at`), less than ten hours
  after; it extends the first workout's window to four hours and raises a `high` day to `ultra`, never a lighter
  day (the scoring-scientist's review: a 65-minute easy jog and a walk 8 h later had gone from low to ultra).
  `ultra` from load alone also needs a qualifying session on the day: a 301-minute walk of unknown intensity
  caps at `high` (the architect's review, M1). Reconciliation slices one recording into contiguous pieces, so
  pieces of the same activity at most one minute apart (`sessionJoinGap`) are one session for qualification,
  refuel windows and turnaround; their strain combines as the product of `1 − strain/21` (the inverse of the
  slice), and load and energy still sum per piece (a 122-minute run split 61 + 61 had become a zero-gap
  turnaround, 105 g → 406 g).
  Under coaching, reconciliation slices strain with the TRIMP share and carries the Apple copy's strain to the
  partner file that replaces it; coaching keeps SQL NULL and a measured 0 strain apart through the query,
  reconciliation and the model (`StrainKnown`, M2), so a measured 0 with a heart rate weighs 0 as in plain N2R.
  Sweat sodium uses wall-clock minutes. [Nutrition-to-Recovery scoring](SCORING.md#nutrition-to-recovery)
- **Rejected.** Using unweighted duration alone for tiers; counting any closely spaced workouts as a turnaround;
  a 50% HRR reference (it would put a 90-minute easy ride in `high`); 0 for unknown intensity (a run without heart
  rate would count as rest).
- **Open.** Partner workouts that have no Apple copy carry no strain (weight 0.5); "hiking" maps to "walking" under
  coaching and leaves the endurance list (verdict on C-24).
- **What moves.** N2R's load tier, carbohydrate target outside coaching, fuel multiplier and stored score.

## D346 — Coaching shares N2R calibration and carries workout and forecast evidence (RFT-173, 2026-12-02)

- **Context.** Coaching kept a second set of caffeine and alcohol coefficients, lost Train's strength data in
  workout conversion, and lost its learned expenditure when yesterday's forecast was absent (C-03, C-27, C-24, C-26).
- **Decision.** Use the N2R caffeine calibration for all enrolled accounts, with a five-hour exposure reference
  and measured exposures only. Alcohol uses the common rule. Coaching calibration continues for energy and
  sweat. Keep Train muscular load and the session link on the reconciled workout. Use the most recent positive
  frozen expenditure of any age: inside the 45-day window from the loaded rows, before it from one indexed
  lookup on the primary key (the architect's review, M3: a 46-day consent lapse had restarted from the prior).
  A measured exposure is a complete one: a night's calibration pair (`caffeine_calibration_mg`) is written only
  when every item logged up to bedtime has a known caffeine amount; another item's explicit 0 mg is no evidence
  of a true zero (H2). The display subtotal stays partial. A saved half-life is kept only from a 1.1.0 night:
  a night with no version or at 1.0.0 has no recorded provenance and is rebuilt from the current N2R calibration,
  whatever the account's enrolment or setting is now (M5).
- **Rejected.** Continuing the separate coaching regression, counting a missing exposure as zero, or falling back
  immediately to the prior estimate when yesterday has no forecast.
- **What moves.** N2R caffeine settings and nightly scores, workout refuel allowances and new coaching plans.
  Accounts whose logs leave caffeine out of ordinary foods add fewer calibration pairs and stay nearer the 5 h
  prior (learning less, never from a false zero). `user_goal_profiles.caffeine_half_h` and
  `alcohol_sensitivity` stay in the schema, unread and unwritten (no migration).

## D347 — Share the omega-3 scale and refresh older N2R nights (RFT-173, 2026-12-02)

- **Context.** EPA+DHA scored differently between N2R and the Nutrition Score, and the tick only refreshed the
  last two local wake dates (C-04, D268).
- **Decision.** Use the Nutrition Score's EPA+DHA scale in N2R, with linear points from zero to 10 at 250 mg.
  Release N2R and coaching 1.1.0 and keep the Nutrition Score at 1.0.0. The API's one-off
  `n2r-recompute` command uses the tick's consent and flag gates and rebuilds each account in one transaction:
  it resets the learned half-life, its watermark and every saved calibration exposure (older code saved partial
  caffeine subtotals, H2), then rewrites the daily-score wake dates in chronological order with tuning, so the
  half-life is relearned only from complete pairs. The reset's update holds the profile row the tick locks, so the
  tick waits and sees the finished account (the architect's review, M4); a failure rolls the account back and a
  rerun gives the same result. [Rescoring runbook](OPERATIONS.md#nutrition-to-recovery-nights-api-n2r-recompute)
- **Rejected.** Keeping a separate point scale or advancing the Nutrition Score version for shared code.
- **What moves.** N2R omega-3 points, scores and stored night breakdowns. The owner's job refreshes the selected
  history with the current model.

## D348 — RYFT Age: the same manual weight sent again erases the weeks only when it changes the weight they use (amends D336, Codex round 1 item 2; 2026-12-02)

- **Found:** `TestUpdateUserErasesAgeWeeksOnlyOnAChange` failed once on main (4ba727e, the `pooler` job; P1's
  session saw it too): "the same weight: 0 weeks left, want 2". Every manual weigh-in stores its request time in
  whole seconds (`weight_manual_at`, D306), and since #293 the "changed" check compares that time too. So the same
  weight sent again erased the weeks whenever it landed in a later second than the stored one. The test passed only
  when its first `PATCH` and its eighth case fell in the same second; behind PgBouncer they cross the boundary more
  often. In production the request times are always seconds apart, so **every** re-entry of an unchanged weight
  erased the account's weeks: up to 52 stored, of which the next `GET /v1/age` rebuilds only the last 12
  (`ryftage.BackfillWeeks`). No loss so far: the shipped app sends no `weight_kg`.
- **Decision:** one rule in one place (`store.ageInputsChanged`, called by `eraseAgeAfterProfileChange`): a `PATCH`
  erases when the sex, the birth year or **the weight the weeks use** changes. That weight is the reading `GET /v1/age`
  picks (`ageWeight`: `scoring.CurrentWeighIn` of the manual entry and, with `sync.fitness_types` on as in
  `readAgeFitness`, the newest HealthKit weigh-in; the newest, manual on a tie), to the tenth, computed before and after
  the `PATCH` against the same HealthKit reading (`store.usedWeightTenths`). Codex's case (a same-value entry overtaking
  a different HealthKit weight) changes it; a re-send that overtakes nothing does not.
- **Amended after the architect's review of #303 (item 1, 2026-12-02):** the first version still treated every set,
  clear and new manual value as a change. With no manual weight and HealthKit 70.0, `{"weight_kg":70.04}` (stored as
  70.0) erased every week though the weight the weeks use stayed 70.0; a clear over a HealthKit weight of the same tenth,
  and a new value under a newer HealthKit weight, did the same. Now the set, clear and replacement cases follow the
  same rule: they erase only when the used weight changes or disappears. **No unconditional purge on clear:** the
  privacy text 2026-12-01 deletes the weeks "at once when you … change your sex or weight in your profile" (Section 8),
  and the profile's weight is "the newest weigh-in … whether you entered it or Apple Health has it" (Section 3). The
  weeks store the weight as that value and nothing of its source (the components and the digest take
  `Profile.WeightKG` only), so a clear that leaves the same value leaves no trace of the removed entry in them. A clear
  that changes the value, or leaves no weight, still erases at once. `sex` keeps its own rule (no fallback source).
- **Amended for item 2 (the save guard):** the save compared the profile tuple, which a series of `PATCH`es can
  restore: a read computes from HealthKit 70, a `PATCH` sets 75 (erase), sync deletes the sample, a `PATCH` clears
  (erase), and the read's save found the tuple it saw and wrote a week from the deleted weight back (also on `main`).
  Migration **0091** adds `users.age_rev` (a counter, no health value); every erasing `PATCH` advances it under
  `lockApply`, `ageProfileOf` reads it into the profile the snapshot carries, and the save's `now != in.Basis` refuses
  a moved revision (`ErrAgeProfileChanged`, `503`, the next read recomputes). Not covered, for the owner: a
  `sync.fitness_types` change racing a read (flag writes take no consent lock).
- **Unchanged:** the save's recheck (`now != in.Basis`) still compares the time, so a save computed before a
  same-value re-entry is refused (`503`, the next read retries). That costs a retry, not data. Weeks whose HealthKit
  weight or flag changed without a `PATCH` are recomputed through the digest (`fitnessCurrent`), as before.
- **Tests:** `TestUpdateUserSameWeightLaterKeepsAgeWeeks` fixes the request times (its first case fails on every run
  without the rule) and pins the flag, the overtake, the same tenth, a HealthKit weight that stays newer and a tie
  (the manual entry wins it).
  `TestRyftAgeSaveRechecksSexAndWeight` now seeds the HealthKit weight its Codex comment describes; it had asserted
  an erase with none. The flaky case keeps its body and becomes deterministic.
  `TestUpdateUserWeightErasesAgeWeeksOnlyWhenTheUsedWeightChanges` (item 1: initial set, clear and replacement with
  HealthKit on, each kept and erased, and with the flag off) and `TestRyftAgeSaveRefusedAfterErasesThatRestoreTheProfile`
  (item 2: a snapshot held across set, HealthKit deletion, clear) failed on `af38cb2c` (commit `773af698`).
- **Amended after the architect's narrow review of the fix round (privacy, high; 2026-12-02): a clear always erases.**
  The "no unconditional purge on clear" above was wrong. Weeks saved with a manual 80 kg, then a newer HealthKit
  70 kg synced, then the manual entry cleared: the clear compared 70 to 70 and kept the weeks, but their VO₂max
  components still held the expected value computed from the cleared 80 kg, and the operator export reads those
  components directly. The weeks do keep more of the weight than its rounded value. Now a `PATCH` that **clears** a
  set manual weight always erases the weeks and advances `age_rev`, whatever the fallback weight
  (`ageInputsChanged`, before the used-weight comparison). Deleting an input deletes what was derived from it. Setting,
  re-sending or replacing a weight keeps the used-weight rule (to the tenth); a `null` with no manual weight set
  erases nothing. Test: `TestUpdateUserWeightErasesAgeWeeksOnlyWhenTheUsedWeightChanges` gains the review's 80 →
  HealthKit 70 → clear case (erased), flips the clear over the same HealthKit weight to erased, adds a re-send of an
  unchanged weight (kept) and a clear with no manual entry (kept), and asserts `age_rev` advances exactly on an erase.

## D349 — Served numbers as shown: plan targets scored against the shown weight, HRR rounded once, the day share from the local date (RFT-173, 2026-12-02)

Metrics audit part B, findings B-13 (S1), B-16 and B-17 (`docs/work/2026-12-01-metrics-audit/findings-b-body.md`).
All three are computed on read: no stored number moves, no model version, no rescore, no `changelog.json` entry
(`TestChangelog` ties every entry to a model version); the `API.md` changelog has the line.

- **B-13, the rule (chosen with the scoring-scientist).** The weight a plan shows for a session is the weight the
  session is scored against. `NextTargetKG` keeps the unrounded target as an accumulator, never served or compared:
  before each replayed attempt `shown = round25(target)`, and the attempt is met with at least `sets` completed working
  sets at `reps_max` or more and `weight ≥ shown − 0.01` (the tolerance absorbs float noise; the grid is 2.5 kg wide).
  A met attempt adds `increment_kg` to the unrounded target; the deload is `round25(shown × 0.9)`, 10 % off the weight
  the user was shown and missed. Before, 3 × 5 at `target_value` 100 with `increment_kg` 1 and the user lifting what
  was shown served 100, 100, 100, 100, 90 (the second attempt compared 100 with 101); now 100, 100, 102.5, 102.5,
  105, 105, so an increment below 1.25 kg still moves about 1 kg a session on average. `target_value` 101 with 2.5
  now serves 100, 102.5, 105 … instead of 100 for ever and a deload to 90. **Rejected:** rounding the target itself
  after every step (an increment below 1.25 kg would round back and never move: 100 + 1 → 100) and serving the
  unrounded target with one decimal (breaks the 2.5 kg plate grid `API.md` and `SCORING.md` promise, and plates
  cannot load 101 kg). The existing `TestNextTargetKG` cases are unchanged; `TestNextTargetKGAsShown` pins both
  sequences and a deload that tells "shown" from "unrounded" (start 101.25: shown 102.5, deload 92.5, not 90).
  Plans whose targets stay on the 2.5 kg grid serve what they served. Others move to what the rule gives: mostly a
  higher target or no deload, but not always (a deload from shown 115 is 102.5, was 105 from 116; a target that
  rounds up, 111.3 → 112.5, now needs 112.5, where 111.5 counted before).
- **B-16, one rounding rule.** `hrr_bpm` is the sum of the day's plausible readings divided by their number, rounded
  once to one decimal **half away from zero** (`round1`, the rule of every served one-decimal figure in `API.md` and
  the audit's specs; the app shows the value as served and does not round it again). `HRRMean`'s incremental mean
  gave 10.04999… for one 11 and nineteen 10s and 10.0; it now sums, divides and rounds: 10.1
  (`TestHRRMeanSumsThenRounds`). **The served tile does not change:** the day routes read one PostgreSQL
  `avg()` per day (`store.MeanSamplePerDay`, Codex round 3 on #271), already the sum divided by the count, and pass
  `HRRMean` that single value; the audit's "served from `days.go:367`" missed that (code review of this PR). The fix
  makes the Go rule the one documented, for any caller that hands it raw readings.
- **B-17, the local day.** `energyDayProgress` (today's pro-rated resting estimate) takes the day's start and the next
  day's start from `scoring.DayStartIn`, not `time.Date(…, 0, 0, …)`, which resolves a skipped midnight to 23:00 the
  day before. America/Santiago, 2026-09-06, 12:00: elapsed 11/23 = 0.478, was 12/23 = 0.522
  (`TestEnergyDayProgressSkippedMidnight`).

**Amended after the architect's review of #305 (one fix round, 2026-12-02).** Each finding has a test that failed on
`5788d74c` (the two through PostgreSQL in a commit of their own, before the fixes).

- **Finding 1 (high): the B-13 rule only for attempts from its release on.** `NextTargetKG` replays every attempt on
  each read; the logged sets do not record the weight the user saw, so replaying old history under the new rule moved
  targets already shown. Start 150 kg, +1 kg, deload after 3, the user lifting every target `main` served (4 × 150,
  4 × 135, 3 × 122.5): the new rule turned the last nine into misses and served 112.5, `main` 122.5. **The rule:**
  migration 0092 adds `plans.progression_as_shown_from timestamptz NOT NULL`, the migration's one instant for every
  existing plan (built-ins included; `DEFAULT now()` on the add, a fast default, no rewrite), then `-infinity` as the
  default: a plan made later has no legacy attempts, also one re-created with the same id or restored by import
  after its sessions (code review of the round). `PlanExerciseAttempts` marks an attempt `Legacy` when its session started before that instant; a legacy attempt
  is compared with the unrounded target and deloads 10 % off it (`main`'s rule, line for line), any other with the
  shown weight. Legacy attempts give exactly the state `main` reached, and the first new attempt is compared with
  round25 of that state, which is what `main` served: the target served right after the deploy is the one served
  before it, whichever revision served it. The sequence above serves 122.5, and an attempt at it after the cutover
  steps to 125 where the old rule deloaded to 110 (`TestNextTargetKGLegacyHistory`,
  `TestPlanTargetKeepsTheRuleItWasShownUnder`, which also pins 112.5 for the same history on a plan made after
  0092). The test is when the session started: one started before the deploy and synced after it is legacy. Server-only: not in the API, never written by a handler, the import
  or the seed; a plan edit keeps it. **Rejected:** storing the shown prescription with each attempt (it needs the
  server to snapshot a target at session start or completion, which the app does not report, and sessions also arrive
  by import and sync) and a cutover constant in code (it must not precede the deploy, whose time the merge decides).
  **Limit:** the column is set when the migrate job runs, minutes before the api revision rolls. A session that
  starts in between is scored under the new rule against round25 of the legacy state, which is what the old revision
  showed; only a second attempt of the same plan exercise inside the window could have been shown a different weight.
  If the roll fails and the old revision keeps serving, its attempts after the migration count as new once the new
  revision runs, so from the second of them on a target may differ from what that revision showed; nothing before
  the migration is re-scored. `deploy.yml` rolls the services right after the migrate job.
- **Finding 2 (medium): the recovery day from `DayStartIn`.** `scoring.DayBoundsIn(day, loc)` is `DayStartIn` of the
  date and the next; the day routes build the SQL windows (`MeanSamplePerDay`), select the readings and `HRRMean`
  filters them with it. America/Santiago, 2026-09-06 (midnight skipped): the day ran 23:00 on 09-05 to 23:00 on
  09-06 and served the 20 bpm of 09-05 23:30; now 01:00 to midnight, the 60 bpm of 09-06 23:30; 09-05 lost its own
  23:30 reading and gets it back (`TestHRRMeanSkippedMidnight`, `TestDaysFitnessTilesHRRDayAndRounding`). VO₂ max and
  the other served places that still build days from `ParseInLocation`/`AddDate` are a follow-up.
- **Finding 3 (low): the served mean rounded in `numeric`.** `MeanSamplePerDay` answers
  `round(avg(value::numeric), 1)`: half away from zero on the exact decimal mean. `avg(double precision)` of 19.8,
  18.0, 18.3 and 18.1 gave 18.549999999999997 and 18.5; now 18.6. So B-16's "the served tile does not change" no
  longer holds: such a day moves by 0.1 bpm. `HRRMean` on raw readings (no production caller; the routes hand it the
  one rounded mean per day) still divides in `float64` and would give 18.5 there: left for the owner.

## D351 — RYFT Age input and history follow-ups before testers (RFT-186, 2026-12-02)

1. **Resting HR.** Daily scoring takes the latest positive same-day reading, with the previous date's latest
   positive reading as a carry for daily scores. RYFT Age admits only a day's own positive stored RHR. Both a
   sync value of zero and an omitted value represent missing data. Two positive readings at that latest instant
   (two sources) give the higher, so a rescore cannot flip between them by row order (review of RFT-186).
2. **Rescore dates.** Enumerate civil dates in UTC and resolve local bounds with `DayStartIn` when scoring
   each date, including skipped midnights; the neighbouring days (yesterday's night and naps, the carried resting HR,
   the strength week, the VO₂max tile's 30 and 7 days) step by local date too. The job bounds history propagation to each chunk, since the next
   chunk explicitly scores its own dates. Keep the 455-day range for the oldest retained week's inputs.
3. **Check-in deletion.** Under the apply lock, delete the age rows whose stored inclusive windows contain the
   wake date and advance `users.age_rev` in the same transaction. The revision prevents a save prepared from
   an earlier snapshot from writing the erased weeks back. A repeated delete leaves the revision alone.
   The same statement records the earliest erased week in `users.age_rebuild_from` (0093, `LEAST` with one already
   there). The next read reaches back to it, clamped to the 52-week keep range. A save clears it, behind the same
   revision guard, only when its read saw it. Otherwise a delete on the oldest week's Sunday would erase 13 rows and move
   the rebuild boundary (12 weeks or the oldest stored row) past them, so they would never come back (the architect's
   Codex review of #306, item 1). The profile erase keeps its 12-week rebuild (D348).
4. **Simultaneous heart rate.** After hourly source selection, keep the highest BPM at each timestamp. This
   preserves a positive reading in the presence of zero and resolves competing positives independent of row
   order. Day and workout Strain, heart-zone minutes, active minutes and workout coverage use the same collapse.
5. **Sleep sources.** A source with time in bed and no asleep minutes ranks by the exact union of its in-bed
   intervals. Staged nights retain their existing ranking, Sleep and Recovery calculations.
6. **Missing and held data.** (a) Nonpositive BPM cannot start a measured interval, so zero-only days give
   the same missing-input hint as days without HR. Left: `workoutdup.CrossSourceDuplicates` still counts two samples
   of a workout's own source as coverage (a duplicate mark, not a RYFT Age input). (b) If the live window lacks enough data during a rescore,
   the latest held closed week can supply the headline, using the age and status committed to history. Trend,
   live window counts and what-if options are unavailable while held. (c) Consent grants keep their existing
   flow. A catch-up needs an ordered, durable rescore tied to the grant and bounded to 455 dates.
7. **Weigh-in eligibility.** The PATCH uses one post-lock query timestamp to select the HealthKit weigh-in for
   both sides of the used-weight comparison. Clearing a set manual weight continues to erase the weeks.
8. **Fitness-flag race: described, no code.** The admin flag write (`PutFlag`/`DeleteFlag`) takes no per-user lock
   and does not advance `age_rev`, so a weight re-send that read `sync.fitness_types` just before a flip can skip an
   erase it would have made after it. What bounds it: the flag is global and flipped by hand, and the next read
   recomputes every stored week whose VO₂max component no longer matches the current profile (`fitnessCurrent`), so
   only a held week keeps the old component, and holds end with the rescore. The full fix serialises effective
   flag changes with profile writes and age saves (a per-account revision bump on every flag write, including
   creation, deletion and rollout changes): more than this ticket; left for the owner.
9. **Rollback.** Every current rollback target includes the `age_rev` guard deployed with #303. 0093 is additive and a
   nullable column. An earlier revision never reads or clears it, so a marker set before a rollback still works after
   the roll forward.
10. **Sleep cutoffs by the clock** (review item 2). Night (D−1 20:00 to D 13:00) and nap (to D 20:00) cutoffs are the
   civil date plus a fixed local clock time, not elapsed hours from the day's start. `localClockIn` gives the first
   instant whose clock reads at or after the time: a skipped time goes to the transition, a repeated one to its first
   occurrence. At midnight it agrees with `DayStartIn` (`internal/localday`, D352). Consecutive days' windows tile on every date, and days without a
   transition are unchanged. Before this, in America/Santiago on 2026-09-06 a 40-minute block ending 20:30 counted as
   that day's nap and in the next night.
11. **Each heart-rate minute once in the training load** (review item 3). **Reverted** (the owner, 2026-12-02, after the
   architect's narrow review of #306): `workouts.trimp` is again the average's TRIMP over the whole workout, as before
   the fix round; user-b's five rides go back to 30.6, 28.7, 55.5, 46.0 and 86.6. The split opened two worse cases than
   the one it closed: (a) in a zone off the whole hour (Asia/Kolkata) the workout read picks one source per UTC hour and
   the daily rollup per local date, so a 00:01–00:09 workout could drop from 9.4 TRIMP to 0 while the rollup counts 0
   for that time; (b) a workout across local midnight (Berlin fixture 23:58–00:30) lost fallback minutes before the next
   day's rollup counted them (16.5 → 13.9), and a training load ending on the first date never got them back. The
   double count of a span crossing a workout's start or end (cardio 11.0 for the review case, D321's edge) stays, left
   for a follow-up that reads the curve the rollups stored rather than recomputing it. The text below is what was tried.
   A workout without its own heart-rate curve
   keeps `strain` and `zone_minutes` from its average over its whole length (D9). Its `workouts.trimp`, which is all the
   training load adds for an unlisted workout (`cmd/api/days.go` untouched), is the average's TRIMP only over the time
   the date's curve does not credit (each interval up to 5 minutes, within one local date). Review case: a workout
   ending 18:10, with readings 0 at 18:00 and positive at 18:07 and 18:12. Cardio TRIMP goes 11.0 → 9.46. The row keeps
   strain 1.3, and its trimp is 3.6 over 7 minutes. `GET /v1/workouts/{id}` `trimp` can therefore be below what
   `strain` implies, down to 0 (API.md). Heart-zone minutes stay on D339, which never counted a minute twice. A first
   version split them too: rejected, because it moved a contract rule and a RYFT Age input the finding did not touch.
   Left: an own-curve workout gets no average for an uncovered head, tail or a gap over 5 minutes (D9). A span across
   local midnight counts on neither date's curve, and the average covers it. Two overlapping average-only workouts not
   marked as duplicates are both added (as before).
12. **One night rule in SQL** (code review of the fix round). `store.wearableNightSQL` (D291) builds the night from the
   same clock times (`(day − 1) 20:00` to `day 13:00` local). Before, it added hours to local midnight, and on clock-change
   days it would disagree with item 10. A rebuild marker stays set while an unstored week in its range still waits for
   a rescore (D339), so a week the rescore makes valid is rebuilt then.

Scoring advances to **2026.12.2**. The first model with the input provenance that RYFT Age admits stays
**2026.12.1** (D339). The existing window boundaries, the revision column and `age_rebuild_from` (0093) cover the data
changes.

## D352 — Served day windows from the local date, the shown target (RFT-188, 2026-12-02)

- **Served day windows.** Keep calendar arithmetic on civil dates in UTC and resolve each instant boundary
  from its date in the user's zone. September 6 in Santiago begins at 01:00 and ends at the next midnight.
  Fitness tiles, workout and session lists, Sleep Planner and ranges, Insights, journal ranges, morning
  notifications, and live Nutrition-to-Recovery and coaching reads use these dates. The day hypnogram keeps
  the scoring engine's midnight so it shows the night used for the stored score. The day's `strain.sessions`
  uses the scoring window for the same reason: it lists the sessions behind the stored muscular load
  (architect's review, finding 2). On such a day the two lists of one response can differ: a Santiago session at
  23:30 on 09-05 is in 09-06's `strain.sessions`, its workout in 09-05's `workouts`. The stored coaching forecasts, caffeine calibration, check-in scoring and
  import dependencies keep their original windows. A wall time on a day whose midnight is skipped is compared
  with the day's first instant before `time.Date` resolves it. Go resolves skipped times an hour early in
  Santiago and an hour late in Cairo (2026-04-24: 00:30 became 01:30), so both now resolve to the transition
  (finding 3).
- **Shown target: stored, not used (amended after the architect's review, finding 1).** The app can send the
  target it displayed once a session response carries the key. Migration 0094 stores it on the exercise. An old
  build's omitted or null value preserves it, and an out-of-range number clears it. Imports ignore it.
  `NextTargetKG` does not read it and is the #305 (D349) rule again. The first version credited a late attempt
  against its displayed target when the replay had served that weight before. The review found a sequence with
  no plan edit where that loses a served target: `target_value` 101, +1 kg, deload after one miss; B meets 100
  (102.5 served), C lifts 100 against 102.5 (92.5 served), then an earlier missed A syncs. The rule advanced B
  from the rounded 100, no longer recognised C's 102.5, credited C's miss, and served 102.5. A rounded snapshot
  carries neither the unrounded target, the miss streak nor the plan revision that produced it. Every rule on it
  alone that the scoring-scientist and the lead checked either loses a plan edit (a deload off a shown weight from
  before the edit) or a served target (a deload off the replay weight ends that sequence at 80). So this PR takes
  option (b): store the field and leave the late-sync improvement out. The replay gives that sequence 92.5
  (`TestNextTargetKGLateSyncAfterDeload`). A late attempt is still judged against the replay's weight, not the
  one it was shown: in the original case (100 kg + 5, both met at 100, the first synced late) the next target is
  105 kg with one miss counted. **For the owner:** fixing that needs the progression state and plan revision
  stored with each prescription, either a token the app echoes or a server-side prescription log. That is a
  contract and model change for a later ticket.
- **Not moved.** `GET /v1/days`' default `from` stays today − 29 (now stepped on the civil date), whatever `to`.
- **Overlap with RFT-186 (#306).** Both fix `scoring.VO2MaxOn` the same way. Whichever merges second takes either
  version.
- **Rollbacks (amended, finding 4).** The runbook no longer moves the 0092 cutoff. The cutoff is plan-wide, so
  moving it also reclassified the plan's attempts from before the window (one went from 102.5 next to 90). A
  rollback past #305 is the owner's decision: after a roll forward, the window's sessions replay under the
  shown rule, and repairing that needs a separate record of rollback intervals. Roll forward once an app sends
  the new field, because an older revision rejects that save.
- **Heart-rate recovery.** The day tiles take the day's PostgreSQL mean directly, with one decimal rounding in
  SQL. The raw floating-point `HRRMean` helper is removed.
- **What moves.** Served boundaries only; the progression target is the one main serves. No stored score or model
  version moves and no rescore is needed.

## D354 — Verified bedtime caffeine exposure and bounded N2R rebuilds (RFT-187, 2026-12-03)

- **Context.** Legacy caffeine pairs could describe a partial subtotal. The intake date alone missed a
  coffee after midnight before bed. A bounded rebuild also erased verified evidence beyond its window.
- **Decision.** Tune only from breakdown versions that verify complete exposures, initially 1.2.0. Use the
  selected measured or expected bedtime for both the caffeine subtotal and its completeness check, including
  meals after midnight through bedtime. The rebuild clears pairs inside its window and unverified pairs
  outside it. Eligible older pairs still enter the 29-day lookback of an early rewritten night. Live refresh
  keeps the saved shared N2R half-life snapshot from 1.1.0 onward.
- **Rejected.** Treating every non-null pair as complete, ending the caffeine window at midnight, and clearing
  all exposures before a bounded replay.
- **What moves.** N2R advances to 1.2.0. Late caffeine subtotals, calibration pairs and future half-lives can move.
  The bounded rebuild refreshes the selected nights.
- **Rollback.** Revert the model and query together. The older query admits legacy pairs again. Re-run the
  bounded rebuild under 1.2.0 after rolling forward. [Runbook](OPERATIONS.md#nutrition-to-recovery-nights-api-n2r-recompute)

## D355 — Preserve recording groups and measured zero strain (RFT-187, 2026-12-03)

- **Context.** Nearby workouts of the same activity could merge into a single refuel session. A replacement
  recording without average heart rate lost the evidence that a transferred zero strain was measured.
- **Decision.** Each reconciliation result gives fragments of one session a shared in-memory identity: the
  pieces of one recording, and a recording that was cut around another one of the same sport joins that one's
  group (a FIT file over the first hour of a longer Apple run and the Apple tail are one session, the D345 M1
  case; review finding). Refuel qualification, windows and turnaround join nearby fragments only within that group. Carry measured
  zero strain from the original recording through the replacement and its fragments into the load budget.
- **Rejected.** Using activity and a short gap to infer recording identity or supplying heart rate to a
  replacement solely to signal a measured strain.
- **What moves.** N2R and coaching advance to 1.2.0. Separate workouts have separate refuel windows when
  eligible, and a transferred measured zero has weight 0.
- **Rollback.** Revert the calculation and rebuild stored N2R nights with the restored version as needed.

## D356 — Cover the pre-race carbohydrate minimum in the day plan (RFT-187, 2026-12-03)

- **Context.** The daily floor could cover the minimum during a long race while leaving too little for the
  prescribed pre-race meal.
- **Decision.** Add the fueling plan's minimum grams for the pre-race meal to its in-race minimum before
  fitting the day's macros.
- **Rejected.** Using only the hourly rate or the class target as the race fueling floor.
- **What moves.** New coaching 1.2.0 targets can rise when the race fueling minimum exceeds the class target.
  Frozen plans retain their served values.

## D357 — Coaching gates profile sex on the current health-processing consent (RFT-204, 2026-12-03)

- **Context.** Coaching used the N2R profile sex for resting energy, workout physiology and availability
  without checking the consent's policy version.
- **Decision.** Resolve one effective sex per coaching load from the current health-processing grant.
  `model.NamesSexInStrain` admits profile sex for the named versions. The default `unspecified` path uses the
  midpoint physiology and the existing unspecified availability thresholds. N2R continues to use its own
  profile for its dose rules.
- **Rejected.** Taking profile sex as evidence of consent or using the mere presence of a grant as permission.
- **What moves.** New coaching 1.2.0 calculations use the sex-neutral path under every published policy
  version. The plan history follows the existing forecast freeze.
- **Open.** One gate covers coaching's resting energy as well as its training physiology, because the sex
  comes from the N2R profile and feeds the training load; the profile-body consent (D310) names the account
  profile's sex for resting energy, not this use. When the owner's policy names sex for Strain, coaching
  follows with no code change. Closes the gap noted in D343's Open item.
- **Superseded in part by D375.** Coaching no longer reads `model.NamesSexInStrain`; it has its own list.

## D358 — The daily brief: one read, its own route, free, computed on read; the two notifications (RFT-170, 2026-12-03)

- **Context.** The owner's build brief of 2026-12-03, package A1 (plan of 2026-11-30, sections 4, 13.6, 14): one
  object per account and day that joins training, recovery and fuel, from which the app draws the brief card, the
  Why sheet, the coach rows and the morning notification. Contract only; A2 (the read) and A3 (the fuel term, the
  decision log, the notification) are drafted by Codex against it.
- **Its own route, `GET /v1/coach/brief[?day=]`, not a field of the day read.** It joins scoring, the coaching
  plan, the status and the decision log; it is per account and day, not per stored day row; and it has its own
  lifecycle (C1 adds the Plus fields). `GET /v1/coaching/daily-briefing` stays the Nutrition pilot's read, unchanged;
  `/v1/coach/*` is the coach's prefix (the note, the review and the AI consent later).
- **Gates as the day read:** bearer, App Attest, the beta gate; no consent gate on a read. Behind the existing flag
  `today.recommendation` (`404` without a `code` when off, after `400`/`422`), the flag the app's card already uses.
  **The flag stays allow-list-only until the January privacy version is live** (the owner's decision of 2026-12-03):
  no percentage rollout and no account outside the allow-list before that version is in force.
  `day` is optional, today − 13 … today. Without it the server serves today once today has a morning input (a
  wearable night with a recovery, or a current check-in), before that yesterday's brief with `stale: true`, so the
  card is never empty before the night syncs. `stale` is an explicit field rather than the app comparing `day` with
  its own clock: the account's timezone decides "today", not the phone's.
- **The fuel pillar takes the Nutrition pilot's consent check** (Codex r1 on #316, finding 4). The read stays
  ungated, but the coaching plan and the food log are read for the brief only while the account passes the check
  `n2rConsent` applies to `GET /v1/coaching/daily-briefing` (the current grant is to the version in force, whatever
  `CONSENT_ENFORCE` says). Otherwise `fuel` is `null` with `setup.missing` `consent`, and the brief is D331's range
  with the load shift: a profile and a food log kept after a withdrawal must not feed a fresh recommendation the
  pilot itself refuses to compute (SCORING vector E17). **The check also covers `yesterday`** (Codex r2 on #316,
  finding 2): a decision row is an earlier read of the plan and the food log and survives a policy change (only a
  withdrawal deletes it), so without the check `yesterday.strain_target` is D331's range for yesterday, `stance`,
  `energy_kcal` and `energy_target_kcal` are `null`, and `effect` keeps only the load's (SCORING vector E17b: a
  retained `recover` row at 6.0–10.0 gives 9.8–13.8 and no stance). The row stays stored and exported.
  **Every producer runs the same check** (A3): the decision
  log row, its outcome's intake and `COACH_GUARDRAIL` are computed outside the api, and `notify` and `scoring` have
  no `PRIVACY_POLICY_VERSION` today, so A3 adds one shared store-level check that every producer calls, the env to
  each service that produces brief data (each calls `RequirePolicy`, so it refuses to start without one), and its
  rows in `scripts/check_cloudrun.py` (security-privacy-reviewer).
- **Free.** No field asks the entitlement; Free and Plus see the same brief. `plus` is not in this contract: C1 adds
  it additively, so A1 commits to no note state before C1 has decided them.
- **Codes and numbers only, every enum open, every field present.** The app writes every sentence; the server
  sends no display text in the brief. Unknown stance → shown like `hold`.
- **Served without the nutrition feature.** Without a coaching plan (no goal profile, no Nutrition-to-Recovery
  profile, no adult birth year, or not on the Nutrition allow-list) the brief is served with `fuel: null`,
  `confidence.fuel` `missing` and `setup` saying what is missing (`setup.state` `ready`, `incomplete`,
  `not_started`). Two pillars still give a brief, and a missing pillar never hides it.
- **The app's five goals and the plan.** `GoalProfile.goal` keeps winning for nutrition targets (D304). `User.goal`
  alone makes no plan in A1–A3: `health` and `performance` have no coaching goal, so their fuel block stays `null`
  with `setup.missing` `goal` until A5 ("a plan for every goal", February) adds a maintenance plan for them; D304's
  pre-fill table (`endurance` → `MARATHON`/`CYCLING_RACE`, `strength` → `HYPERTROPHY`, `body_composition` →
  `FAT_LOSS_RECOMP`) stays the way the app fills the goal profile. Recorded now so that A5 starts from it.
- **Wire types in the contract PR.** Until now a docs-only contract used `http` blocks until the server had the
  model types. Here the Go wire types (`model.CoachBrief` … `model.CoachOutcome`, types only, no behaviour) land with
  the contract, so the nine examples are ```json fixtures decoded strictly by `TestAPIDocExamples`, frozen by the
  schema snapshots, and decoded by the Swift mirror in a new offline step of `scripts/check_swift.sh`
  (`FIXTURES_ONLY=1`). The build brief asks for examples the app decodes as fixtures, and Codex drafts A2 against a
  shape it cannot drift from.
- **Notifications (A3).** With the brief on, `MORNING_SCORE` says the brief is ready in one new body key
  (`MORNING_SCORE_BODY_BRIEF`, no argument, every stance), same category, same title, same timing: still one
  morning notification. The stance and the range stay in the app (D361, "No outflow"). A new category
  `COACH_GUARDRAIL`: at most once per guardrail period, never in quiet hours, no health value and no argument in its
  text. **A3 sends it**, beside `MORNING_SCORE` (the owner's decision of 2026-12-03), on the first day the brief lists
  a guardrail within its guardrail period (none while the fuel pillar is `missing`, D360), so a gate that opens late
  or flaps sends it once. **The period is the run of days the brief's availability is `YELLOW` or `RED`, either**
  (Codex r2 on #316, finding 4): when `YELLOW` → `RED` started a new period, a second push told an escalation from a
  guardrail that held on the lock screen. Only a `GREEN` day ends it; `CoachGuardrail.since` is its first day. A3's
  test: `YELLOW` → `YELLOW` and `YELLOW` → `RED` give byte-equal notification sequences.
- **What moves.** Nothing: docs and wire types. No stored score, no scoring-model version, no rescore, no migration.
- **Rollback.** Revert the PR; no route serves these types yet.

## D359 — Stance, confidence, levers, calibration and the sleep window (RFT-170, 2026-12-03)

- **Context.** The plan's decision matrix (4.2) and its rules (14.3), as pure functions on stored values, pinned in
  `SCORING.md` → **Daily brief** with vectors that include the two sample people (Mara `build` 11.2–15.2, Jonas
  `ease` 6.7–10.7) and the nine API fixtures.
- **Stance, first match wins:** a counted status (flag and a naming consent, D332) → `paused`; availability `RED`
  (from complete days, D360) with the fuel pillar `measured` (D360's two-day gate) → `recover`; fuel low and (load above usual or recovery
  not high) → `ease`; recovery < 34 → `ease`; recovery ≥ 67, load not above usual, no fuel flag, overall
  confidence not `low`, not calibrating → `build`; otherwise `hold`.
  D331's recovery bands and `form_state` are the inputs, so the brief speaks Today's vocabulary (plan 4.4.3); the
  coaching `readiness` states are not a second verdict. "Recovery not high" includes a missing one.
- **A `null` recovery** (D340–D343: a phone-only night without a check-in) is the pillar `missing`: no range, and
  the overall confidence is `low`, so it can never be `build`. Never read as zero.
- **Confidence per pillar** (`measured`, `estimated`, `missing`): training measured with a load part of 21 data
  days; recovery measured from a wearable outside `short_history`, estimated from a check-in or a wearable while
  `short_history`; fuel measured with at least 2 of the last 3 completed days credible and complete. `estimated` is
  reserved for training, and for fuel until A5's estimated fat-free mass. **Overall** `high` when all three are
  measured, `low` when recovery is missing or two pillars are, else `medium`. So "no food log" alone still allows
  `build`: most testers have no diary until RFT-105, and a missing pillar must not hide the brief or flatten it.
- **Calibration** is served as progress (`load_days` of 21, `nights` of 7) and is never `build`.
- **Levers:** at most two behaviours, never an outcome: `eat_to_plan` (with the days that bring the 3-day balance
  back within the margin, `null` when only availability or the tag fired), `sleep_window`, `easy_day`, `check_in`.
  `paused` has none.
- **Sleep window:** tonight's planner for the usual wake time (the median of the last 7 days' wake times, at least
  3 nights), from the full-need bedtime floored to the quarter hour, 30 minutes wide.
- **Not adopted from the plan's table:** maintenance for `injured` and `on_break` (4.2 row 1). D332 stands: those
  statuses hide the target and leave the plan alone; only `sick` is protective.
- **What moves.** Nothing stored; computed on read; no model version.

## D360 — The fuel term and the class from the target (RFT-170, 2026-12-03)

- **Fuel only lowers or holds.** Fuel is low on credible, complete intake only (`energy.CredibleIntake` and the
  day's `intake_complete`): availability `YELLOW` or `RED`, yesterday tagged `underfueled_high_strain`, or the mean
  daily balance over the counting days of the last three completed (at least 2) below `−max(300 kcal, 15 % of the
  mean plan target)`. Effect: −1.0 on both ends of D331's range; with the load shift at most −2.5 in total; a fresh
  week's +1.0 is dropped on such a day, not netted. RED then caps the range at 10.0, 4.0 wide. No log, no signal:
  without two counting days the pillar is `missing` and nothing shifts.
- **The two-day gate comes before every fuel signal** (Codex r1 on #316, finding 1). `CheckAvailability` reads
  credible intake but not `intake_complete`, so seven credible, incomplete logs can make the plan `YELLOW` or `RED`,
  and a tagged yesterday is one day. So availability, the tag and the balance act on the brief only with at least 2
  counting days of the last 3: without them no `fuel_low`, no `recover`, no guardrail, no fuel reason (SCORING
  vectors E15a–c: `YELLOW`, `RED` and the tag alone at recovery 60 give `hold`, 10.0–14.0, fuel `missing`). The
  plan's own availability still shapes the plan it serves; the brief only stops acting on it.
- **The availability the brief acts on reads complete days only** (Codex r2 on #316, finding 1). An open gate is
  not enough: two complete days on target beside five credible, incomplete low-carbohydrate days still made the
  plan `YELLOW` and the brief `ease`. So the brief runs `CheckAvailability` (unchanged) with every day lacking
  `intake_complete` passed as unlogged: it needs 7 complete days, else `UNKNOWN`, no signal. SCORING vector E15d
  (pinned against `CheckAvailability`): the plan `YELLOW` at 2.41 g/kg, the brief's `UNKNOWN`, `hold`, 10.0–14.0,
  no guardrail. The guardrail period and `since` follow the same availability (D358).
- **The constants** (scoring-scientist): 15 % sits above self-report's usual under-reporting of about 12–14 % (Subar
  2003), and 300 kcal keeps one forgotten snack from firing on a small target; 2 of 3 days because one day is one log
  and requiring 3 would let one unlogged day hide a deficit; −1.0, the size of D331's upward step and smaller than its
  −1.5, because fuel is evidence about the inputs and the load about the body's response; −2.5 as a guard equal to the
  two shifts' sum. RYFT heuristics, to be checked against the owner's own data before the term is switched on.
- **The balance is measured against the rule-independent plan**, never the plan the brief served: otherwise each
  brief depends on the one before, and a paused deficit keeps itself paused. So the balance's reference is not
  `CoachYesterday.energy_target_kcal` (the served closing target, which `fuel.delta` keeps using); the API said it
  was until Codex r1 on #316 (finding 2). SCORING vector E16: 1,880 kcal on two days against 2,200 is −320 within a
  margin of 330, and yesterday's served 2,600 does not make it fire.
- **The deficit moves only when signals coincide** (Amended, the owner, 2026-12-03: replaces the first draft's
  "fuel low pauses the deficit" and E18's consequence, a deficit paused by `macro_floors` on most rest days, which
  would stall users with 3–4 rest days a week). A rest day alone, a class from the target alone and fuel low alone
  never pause or loosen it. Signals: `load_above_usual` (`fatigued`), `recovery_low` (`R` < 34, D331's low band,
  already "below usual" because the score is relative to the person's baselines; the medium band would make every
  middling day a signal), `fuel_low` (this decision's fuel term). Two coincide → **loosened**, half the deficit
  (`fuel.deficit` `loosened`); three → **paused** at maintenance; both with `deficit_reason` `signals` and
  `fuel.deficit_signals` naming them. Half, a RYFT heuristic: on E18's body 172.5 kcal, all carbohydrate (+43 g) for
  the glycogen the load or the night calls for, about 22 g of fat-loss progress for the day, so the trust cost is
  small; the full pause needs all three pillars. Order: the plan's own reasons (D344, `macro_floors` for the
  session-derived class included) keep theirs, then the brief's `avail` `RED` → paused, `availability`, whatever
  the count (**the architect's reading of the owner's rule, awaiting the owner's confirmation in #316**), then
  `signals`. The extra energy goes to carbohydrate first; protein stays constant (Helms 2014: 2.3–3.1 g/kg fat-free
  mass in a deficit; Phillips 1997: synthesis raised up to 48 h after resistance work); fat at the plan's floor.
  SCORING → Deficit decision, vectors (a)–(d): E18's rest day keeps 1,955 kcal at 224.75 g carbohydrate (a recorded
  moderate hour: 2,243 kcal, 292.6 g), protein 156 g on both; `fatigued` at recovery 30 → 2,128 kcal, 268 g.
- **Class from the target** (plan 4.4.1): with no planned or recorded session and no race window, the plan's class
  follows the brief's range instead of `REST`: midpoint < 9 → `ZONE2_LOW`, else `MODERATE` (the light 3–5 and the
  moderate 5–7 g/kg bands of Thomas, Erdman & Burke 2016); never `KEY_HIGH_INTENSITY`, `TAPER_CARB_LOAD` or `RACE`
  from a target; no range → `REST`. A recorded session replaces it. **It only sets the carbohydrate ceiling within
  the energy the plan has for `REST` after the deficit decision** (Amended, the owner, 2026-12-03: replaces "the
  class goes through the plan's own macro solver", Codex r1 on #316, finding 6): carbohydrate = max(the `REST`
  floor, min(max(the `REST` target, the class's g/kg × mass), the room after protein and the fat floor)). No 3 g/kg training floor, never
  more energy, never `macro_floors`, for every goal.
- **How A3 builds the plan side: D332's pattern.** The frozen plan (`nutrition.daily_energy_states.plan`) stays
  rule-independent; the brief's variants (deficit loosened or paused, class from target) are saved beside it and chosen per date
  at read time where the flag allows. The Nutrition-to-Recovery budget and the evaluation's adherence keep reading
  the rule-independent plan, so no stored N2R score moves. If a variant ever fed the N2R budget, that would be an N2R
  version and a rescore: stop and ask, not in A3 during the model freeze. The **coaching** version moves with A3;
  the scoring model does not.
- **No `sex`.** The brief reads none; the plan's availability comes as the plan computes it (sex-neutral since #314,
  D357).

## D361 — The decision log: health data, named before it is written, exported, deleted on withdrawal (RFT-170, 2026-12-03)

- **What.** One row per account and local day: the brief as it was produced (its `reasons` carry the inputs the
  decision used, with their values and the user's usual), the scoring-model and coaching versions, and once the day
  is over its outcome (strain reached, intake against the target the day closed with, the status **as it counted**:
  `null` unless the flag and a consent that names the status held, D332). It feeds `yesterday.stance` and
  `yesterday.effect`, the weekly review (C5), and the calibration of the constants **in aggregate only** (no operator
  reads a person's rows; security-privacy-reviewer). Phase 2's model snapshot may read it only under C1's AI consent
  and its processor terms, decided in C1, not here. The table, its migration, grants and RLS are A3's (a migration
  number assigned with A3).
- **When.** The row is written through the outbox (D101) when D's score row is first `final` in the morning (the
  moment of `MORNING_SCORE`), or at the latest when D is over; idempotent on `(user, day)` (D100: a replayed event
  writes nothing new). The outcome is added once D is over (when D + 1 is first final, or at the latest at the end of
  D + 1), again idempotent. The event carries the account and the day only, never a brief value (Pub/Sub and its
  dead-letter retention would outlast an erasure). The consent is checked again under the account's lock in the
  writing transaction (D332's rule), so a withdrawal in between writes nothing. A test per replay.
- **Pending work keeps its admitting grant** (Codex r1 on #316, finding 3; D332's `sameGrant` rule, D319). A
  current-policy check alone is not enough: write under grant A, withdraw (the row is deleted, the key `(user, day)`
  is free), grant the same policy again as B, then replay the old event, and B passes. So:
  1. The transaction that enqueues the event writes a **pending record** keyed `(user, day, kind)` (`kind` the row or
     the outcome) in its own private table, not on the outbox row (the relay deletes those), holding the immutable id
     of the grant that admitted it. The Pub/Sub payload stays account and day.
  2. **A grant admits only the days whose row falls due after it**: D's due moment is the earlier of D's first final
     scoring and the end of D, fixed once it has passed (a first final scoring after the end of D, from a late sync,
     never moves it and never queues D again). A row is enqueued only while the grant current at that moment names
     the log and its `granted_at` is before it. A regrant after the due moment does not admit D, so neither the
     end-of-D fallback nor a late final scoring can rebuild a day a withdrawal erased; a day whose due moment comes
     after the regrant had no row to erase and falls due normally.
  3. The writer, under the account's lock, writes only while the pending record exists and its grant is the same
     current grant naming the log (`sameGrant`); it deletes the record in the same transaction, and refuses a `day`
     older than today − 399 (a late dead-letter redrive). The row keeps its admitting grant id (not exported).
  4. **A re-consent without a withdrawal re-admits what is pending** (Codex r2 on #316, finding 3: under item 3 alone
     an outcome queued under grant A and delivered after the account accepted version B was refused, and the row
     never got its outcome). The transaction that records the new grant, under the account's lock, **rebinds the
     account's pending records to it** when its version names the log, and deletes them when it does not (nothing
     could be written for them). A pending record that exists survived every withdrawal since it was queued (item 5
     deletes them all), so a rebind rebuilds nothing erased; it carries only records that exist and admits no new
     day (item 2 still decides what is queued). The event in flight then passes item 3 under the new grant.
     **The outcome only updates** an existing row, while the current grant names the log; it never inserts. A row
     that exists survived every withdrawal since it was written (a withdrawal deletes them all), so a re-consent to a
     new policy version does not cost yesterday its outcome.
  5. A withdrawal deletes the account's rows and pending records in one transaction; an **account merge** drops the
     source's pending records (never rebinds them), and the rows it moves (as below) take the target's current grant.
  A3's tests: write → withdraw → regrant → replay, the end-of-D fallback and a late first final scoring →
  `GET /v1/coach/decisions` is `[]`; and write the row, queue its outcome under A, accept B (it names the log, no
  withdrawal), deliver the outcome event twice → one row with one outcome.
  The table shape is A3's (database-engineer).
- **Consent.** Health data (Art. 9 GDPR): written only while the account's current consent is to a privacy version
  that names it, `model.NamesCoachDecisions`, empty until the January version adds itself in the same PR as its text
  (the `Names…` pattern of D306, D332; the check ignores `CONSENT_ENFORCE`). Every version in it must also be in
  `NamesAthleteStatus`, since a row can hold a status (a test, as D332's drift test). The brief is served either way,
  with `yesterday.stance` `null` and `effect` `[]`.
- **Kept 400 days.** A row whose day is older than today − 399 is deleted, so one `GET /v1/coach/decisions` with
  `from` = today − 399 is the whole export (Art. 20) and nothing is kept without an end (Art. 5(1)(e)). 400 days cover
  a year's review and the model's 28 rows with room.
- **Account merge.** Rows move only into a target whose current consent names the log; otherwise they are dropped
  (D332's rule for status periods).
- **Withdrawal deletes the rows**, unlike the status periods (D332), which stay listed and removable: the log is
  RYFT's derived record, not something the user entered, and it has no use without the consent. Account deletion
  deletes them (a foreign key to `users`; D330's delete-coverage test insists), and the export reads them through
  `GET /v1/coach/decisions` (whatever the flag, outside the beta gate, like `GET /v1/me/status`). The app offers the
  export before a withdrawal or a deletion.
- **No outflow.** No brief value, stance or status in a log line, metric label, trace attribute, error body or
  analytics event. **The morning body names no stance and no range**: `MORNING_SCORE` keeps its title (the recovery,
  as today) and every brief sends one argument-free body. `recover` would name an availability guardrail and
  `paused` a status on the lock screen (security-privacy-reviewer, blocker), and so can any per-stance body (Codex r1
  on #316, finding 5, and its re-verify). Next to the title's
  recovery a range is checkable (at 72 an ordinary range tops out at 12.7 or more, the cap gives 6.0–10.0; a `hold`
  1.0 below D331's base shows the fuel shift), and so is a stance word: which stances are ordinary at a recovery
  depends on whether the account's fuel pillar is measured (`ease` at 72 needs a heavy week and low fuel), so for
  an account without a food log "72 %, ease" could only be a status, and no word for `recover` and `paused` is both
  ordinary for every account and safe to tell someone sick or in a guardrail. So every brief sends one
  argument-free `MORNING_SCORE_BODY_BRIEF` ("Your brief for today is ready."); API.md's payload table at recovery 72
  (five stances, byte-equal) is A3's test. The lock screen loses the stance; the app shows it on opening.
- **Declined: a consent gate on the brief read** (security-privacy-reviewer, should-fix 4). The brief is computed from
  data the current policy covers (the coaching plan already reads the food log for the allow-listed Nutrition pilot),
  like D331's strain target; the status and the log count only under their naming consents; and the flag stays at its
  allow-list until the January version is in force (the owner's decision, D358). Reads keep working without consent,
  as on every route. **Narrowed by Codex r1 on #316** (finding 4): the read is still ungated, but its fuel pillar
  takes the Nutrition pilot's consent check (D358), so a withdrawal stops the food log from feeding the brief.
- **The lines the January privacy version needs** are in `docs/work/2026-12-03-coach-brief-contract/privacy-note.md`
  (the daily brief and its fuel term, the decision log and its retention, the stance on the lock screen).
- **Rollback.** Nothing is stored before A3 and the January version; A3's table is additive.

## D362 — RYFT Plus: the platform's entitlement, one pure function, one gate (RFT-144, 2026-12-03)

The contract for RYFT Plus (`docs/API.md` → **RYFT Plus**; plan section 15 of the closed-loop coaching plan, package
B1). Nothing is served or stored by it; package B2 implements it, B3 is the app.

- **The platform decides.** Whether an account has Plus is computed by the platform from what it has verified: App
  Store purchases (sent by the app, `POST /v1/me/plus/transactions`, and by Apple, `POST /v1/webhooks/app-store`) and the
  operator's grants. The app shows `GET /v1/me` → `plus` and never unlocks from a local StoreKit purchase alone. Why: a
  jailbroken or patched client can fake StoreKit's answer; the server's gate cannot be faked, and the coach's model
  calls cost money per call.
- **One pure function over stored events.** `Entitlement(purchases, grants, config, now)` gives `Plus`; B2 pins it with
  a table test that has one row per line of plan 15.4 (purchase, renewal, resubscribe, grace, expiry, refund, refund
  reversed, revoke, auto-renew off, Family Sharing, sandbox while refused, sandbox on and off the allow-list, unlinked
  purchase, no history and Apple refunded, unknown type, duplicate, out of order, grant, merge, deletion). Facts are kept per transaction (`transactionId`) and per subscription's renewal info; the current
  period is the transaction with the latest `purchaseDate` (ties by `transactionId`), and `signedDate` orders only the
  versions of the same object (a transaction re-signed with a `revocationDate`, a newer renewal info), so an older
  version never overwrites a newer one, whichever route brought it, and an old transaction Apple signed again at a
  restore never replaces a later period; Apple's `notificationUUID` makes notifications idempotent. The
  app may send the subscription's signed renewal info with the transaction; until renewal info is known, a
  subscription in its period counts as renewing. No leeway at `expires_at`.
- **What unlocks.** Only a purchase Apple marks `PURCHASED`. `FAMILY_SHARED` unlocks nothing (Family Sharing stays off in
  App Store Connect, plan 15.1). `ASSIGNED` (an organisation's purchase, in production since 2026-10-23) unlocks nothing
  either: RYFT sells to people, and Apple's Set App Account Token endpoint does not support either kind. Any
  `revocationDate` ends Plus at once (all four `revocationType`s, prorated refunds included: RYFT has no partial Plus);
  `REFUND_REVERSED` restores it until the period's end. A billing grace period keeps it on (`in_grace`), billing retry
  without grace does not.
- **Grants.** One per account, with an end date (at most 730 days ahead), a closed reason and an optional note that never
  leaves the operator's tools; audited with the actor. Independent of the store; revoking a grant never touches a
  purchase.
- **`plus` is always present** on `GET /v1/me` (and `GET /v1/config` → `plus`), whatever the flag, so the app never
  infers anything from its absence on a current server. `source` reports `app_store` when both a purchase and a grant
  hold.
- **The gate.** One function `May(account, feature)` from the feature map (server configuration, served as
  `GET /v1/config` → `plus.features`, changeable without an app release) and the entitlement. Features today:
  `coach.note`, `coach.weekly_review`, `coach.proposals`, `coach.ask`, `nutrition.photo`. A refused call is
  `403 plus_required`. **Rule 5 of the build brief's 4.1:** no field outside the `plus` objects (and the fields a later
  contract names as Plus fields) ever depends on the entitlement; no guardrail, target, reason, score, history or export
  asks the gate. B2 pins it: the brief of a free and of a Plus account are equal outside `plus`. When Plus ends nothing
  is deleted; only new Plus work stops.
- **The flag `plus.enabled`** (enabled, 0 %, an empty allow-list; seeded by B2's migration) gates the purchase surface
  and the two purchase routes only. Not `plus` itself, not Apple's notifications, not grants: turning the flag off must
  not take Plus from someone who paid, and Apple's refunds must still arrive. Its allow-list (not its percentage) is
  also the cohort whose sandbox purchases count (D364).
- **Account lifecycle.** `DELETE /v1/me` deletes the purchase records, the tokens and the grants (the delete-coverage
  test lists the tables); RYFT cannot cancel an App Store subscription, so the app tells the user to cancel first. A
  merge moves purchases, tokens and grants to the account that stays (when both hold a grant, the later end wins). The
  operator's export for an access request carries them; the app's export takes `GET /v1/me` → `plus`.
- **No price, currency, storefront or product name** is stored, served or written in the repository. Apple's
  transaction carries `price`, `currency` and `storefront`; B2 does not store them. Product IDs are configuration.
- **Codes.** `403 plus_required` (a Plus feature without Plus), `409 plus_other_account` and `409 plus_unlinked`
  (D365). The Errors tables and `APIErrorCode` are checked against the code's constants, so the contract names them in
  prose and in literal error bodies; B2 adds the constants, the table rows and the enum cases together. The mirror's
  `APIErrorBody` decodes `code` leniently (Codex r1 on #317: a synthesized optional enum throws on an unknown string,
  so "a build reads an unknown code as no code" was false): an unknown code is `nil`, kept as `rawCode`, with `error`
  and `request_id` intact. **B3 test:** the documented `409 plus_other_account` body decodes to `.plusOtherAccount`,
  and a body with an unknown code decodes with `code == nil` and `requestId` kept.
- **Literal fixtures.** Every Plus response shape and the three error bodies are literal `json` blocks (no ellipsis),
  allow-listed in the API doc test as literal until B2 adds the types (they are parsed now; each entry fails once its
  type exists). **B2 test:** annotate each block with its `model.*` type, so the test decodes it strictly; B3 decodes
  the same blocks with the mirror.
- **Privacy.** Purchase data is personal data: Apple's original transaction ID and transaction IDs, the product ID,
  purchase, expiry and revocation dates, the environment, the ownership type, the renewal state and the app account
  token, kept while the account exists, deleted with it. **Nothing raw is stored** (Codex r1 on #317): no JWS and no
  decoded payload from the app or Apple is written to a table, a queue, the outbox or a log; Apple's `price`,
  `currency`, `storefront` and the renewal info's `renewalPrice` are dropped in memory. The webhook verifies the outer
  and inner JWS in the request and commits the notification row, the allowed facts and the outbox event in one
  transaction before its `200` (D363). Apple's notifications are received whatever `plus.enabled` says, so purchase
  facts can be stored while the flag is dark (the notice says so). A notification's ID, type, subtype, times and
  outcome are kept 30 days (the duplicate check, support) and deleted with the account; a purchase no account holds is
  deleted 60 days after it became unbound. **B2 test:** a notification whose transaction carries `price`, `currency`
  and `storefront`, with the outbox worker paused: the committed rows hold none of them and no JWS. The
  lines for the privacy text are in `docs/work/2026-12-03-plus-contract/privacy-lines.md`; the privacy text and
  `PRIVACY_POLICY_VERSION` change in the owner's PR. Purchase data is not health data: the purchase routes need no
  health-data consent (Art. 6(1)(b), performance of the contract).
- **Alternatives not taken.** A third-party entitlement service (RevenueCat and the like): a new processor that would see
  every purchase and the account, and a dependency for the gate of the coach. The app as the authority: see the first
  point. A stored `plus_active` column updated by handlers: a second source of truth that drifts; the pure function over
  stored rows is recomputed on read and on each event.

## D363 — RYFT Plus: Apple's signed data verified on the standard library (RFT-144, 2026-12-03)

- **What is verified.** Every JWS from Apple: the signed transaction the app sends, the notification's `signedPayload`,
  and inside it `signedTransactionInfo` and `signedRenewalInfo`. Each is JWS compact serialisation (three base64url parts)
  whose header carries `alg` and `x5c`, the certificate chain: the leaf (the App Store's signing key), Apple's
  intermediate with the extension `1.2.840.113635.100.6.2.1` (Apple Worldwide Developer Relations), and an Apple root
  (Apple, `JWSDecodedHeader` and `JWSTransaction`). B2 checks, in order, with `crypto/x509`, `crypto/ecdsa` and
  `encoding/json` only: the header's `alg` is `ES256`; the chain has three certificates and verifies to **Apple's root
  pinned in the repository** (byte-equal to the embedded PEM; the system roots are never used), with the intermediate's
  marker extension and the leaf's marker extension; the signature over `header.payload` with the leaf's P-256 key; then
  the payload, per kind. A **transaction**: `bundleId` equals the app's (`dev.timkrebs.ryft`, configuration),
  `environment` is `Production` or `Sandbox` (D364), `productId` is a configured Plus product (offered or retired), and
  `appAccountToken` against the account (D365). A **notification**: `data.bundleId` equals the app's, `data.environment`
  as for a transaction. **Renewal info has no `bundleId`** in Apple's shape (`JWSRenewalInfoDecodedPayload`, read
  2026-12-03; Codex r1 on #317: requiring it would have marked every genuine `DID_RENEW` invalid and ended Plus for
  paying subscribers): it is verified on its own (chain, signature, kind) and tied to the app through its transaction:
  its `environment` and `originalTransactionId` must equal the transaction's (the one in the same notification, or the
  `signed_transaction` of the same request). **B2 test:** a valid `DID_RENEW` whose renewal info has no `bundleId`
  extends Plus; renewal info whose `environment` differs from its transaction's is refused (`invalid`, `422` on the
  app's route). The pattern of `internal/appattest`, with its own package, its own root and its own tests: a test
  chain, a wrong root, a chain of two, an expired leaf, a bad signature, a wrong bundle, a wrong environment, an unknown
  product, `alg: none`, a P-384 key, and a JWS of the wrong kind on each route.
- **Limits before parsing.** A header of at most 16 KiB; exactly three certificates in `x5c`, each at most 4 KiB; the
  leaf's key ECDSA P-256 and nothing else; `x509.Verify` with a pool holding only the pinned root, `x5c[1]` as the only
  intermediate, and `KeyUsages: [Any]` (Go's default, server authentication, would refuse Apple's leaf, and the
  temptation would then be to loosen the check).
- **Kinds.** The transaction, the renewal info and the notification are signed by the same leaf, so each route checks
  the kind by its required fields: a notification has `notificationType`, `notificationUUID`, `version` `2.0` and
  `data.bundleId` and `data.environment` (or Apple's `summary` or another documented payload, which change nothing);
  a transaction has `transactionId`, `originalTransactionId`, `bundleId`, `productId`, `type`, `inAppOwnershipType`;
  renewal info has `originalTransactionId`, `autoRenewStatus`, `productId`. A JWS of another kind is refused. Inside a
  notification the transaction gets every check and its `bundleId` and `environment` must equal the outer payload's;
  the renewal info gets the checks of its kind, and its `environment` and `originalTransactionId` must equal the
  transaction's (it has no `bundleId`, above). Unknown fields are ignored in Apple's shapes.
- **Nothing in the logs.** No JWS, no Apple transaction or original transaction ID, no `notificationUUID`, no app
  account token in a log line, an error body or a metric label; a refusal logs a fixed step name (`chain`,
  `signature`, `kind`, `bundle`, `environment`, `product`, `stale`), as App Attest does. The outbox event and the
  Pub/Sub message carry the notification row's id only. The counter's `type` label is the known types plus `other`.
- **Time.** The chain is checked at the payload's `signedDate` (a genuine JWS stays verifiable when the app sends an old
  transaction at a restore), and `signedDate` may not be more than five minutes in the future. Revocation (OCSP) is not
  checked in the request path: no network call there. Accepted risk, recorded: a revoked Apple leaf would still verify
  until the pin changes.
- **Not verified from Apple's pages in this session, B2 confirms before pinning:** the root's name and file (Apple Root
  CA - G3 from `https://www.apple.com/certificateauthority/`), `ES256`, and the leaf's marker OID
  `1.2.840.113635.100.6.11.1`. Apple's PKI page and the App Store Server Library's source could not be fetched here; the
  intermediate's OID and the three-certificate chain are on Apple's page. B2 reads Apple's library (its
  `SignedDataVerifier`) and the PKI page, and records what it pinned in this entry's amendment.
- **The notification route.** `POST /v1/webhooks/app-store` verifies the outer `signedPayload` before it stores anything
  (cheap, local); a payload that fails is `400` and not stored, so the route stores nothing an attacker sends. Then it
  verifies the inner transaction and renewal info **in the same request, in memory**, and commits in one database
  transaction the row per `notificationUUID` (outcome `invalid` and no facts when an inner object fails), the purchase
  facts D362 allows and the outbox event; `200` only after that commit. The raw payload is never stored, not even
  until processing (Codex r1 on #317: it carries `price`, `currency` and `storefront`, which D362 never stores). The
  entitlement is recomputed from the stored facts through the outbox, idempotent (D100, D101). An outer payload signed
  more than 30 days ago is answered `200` and not applied (`stale`):
  the rows that catch duplicates are kept 30 days, and Apple's retries end after about 6.5 days. Apple treats 200–206 as success and retries a V2 notification five times (1, 12, 24, 48, 72
  hours apart) in production only; the sandbox sends once. Missed notifications are caught by a daily reconcile against
  Apple's App Store Server API (Get All Subscription Statuses), which needs Apple's in-app purchase key and is skipped
  without one, like APNs before its key; the key is a precondition of selling beyond the pilot (D365).
- **Types.** Apple's list today has 24 types; four arrived since 2025 (`METADATA_UPDATE` and `MIGRATION` on 2025-03-24,
  `RESCIND_CONSENT` on 2025-11-04, `UNCLAIM_SEATS` on 2026-11-03), and `PRICE_CHANGE` is listed without a changelog
  entry. **The plan's "Apple added two in April 2026" does not hold:** the 2026-04-27 entry adds commitment fields, no
  type. Every type is stored, the subscription types update the entitlement, the rest and any unknown type are counted
  and ignored, so a new type never fails the route.
- **Why no library.** Apple's App Store Server Library is published for Swift, Java, Python and Node, not for Go (as
  known; not re-checked in this session); a third-party Go module would sit in the gate of a paid feature and see every
  purchase, and the rule is to add a dependency only when it clearly pays for itself. The check is about 300 lines on the standard
  library, the same shape as App Attest's (D245, D247), which already embeds an Apple root.
- **Apple's pages read on 2026-12-03** (the HTML is rendered by script; the JSON of each page under
  `https://developer.apple.com/tutorials/data/documentation/<page>.json` was read):
  `appstoreserverapi/jwstransactiondecodedpayload`, `appstoreserverapi/jwsrenewalinfodecodedpayload`,
  `appstoreserverapi/appaccounttoken`, `appstoreserverapi/environment`, `appstoreserverapi/inappownershiptype`,
  `appstoreserverapi/revocationreason`, `appstoreserverapi/revocationtype`, `appstoreserverapi/jwstransaction`,
  `appstoreserverapi/jwsdecodedheader`, `appstoreserverapi/get-transaction-info`,
  `appstoreserverapi/get-all-subscription-statuses`, `appstoreserverapi/set-app-account-token`,
  `storekit/product/purchaseoption/appaccounttoken(_:)`, `appstoreservernotifications/responsebodyv2`,
  `appstoreservernotifications/responsebodyv2decodedpayload`, `appstoreservernotifications/notificationtype`,
  `appstoreservernotifications/subtype`, `appstoreservernotifications/data`, `appstoreservernotifications/status`,
  `appstoreservernotifications/receiving-app-store-server-notifications`,
  `appstoreservernotifications/responding-to-app-store-server-notifications`,
  `appstoreservernotifications/enabling-app-store-server-notifications`,
  `appstoreservernotifications/app-store-server-notifications-changelog`,
  `appstoreserverapi/app-store-server-api-changelog`. Not read: `storekit/transaction/jwsrepresentation` (404),
  Apple's PKI page and the library source (fetch refused).

## D364 — RYFT Plus: the sandbox rule (RFT-144, 2026-12-03)

- **The sandbox counts per account, read at evaluation** (amended by Codex r1 on #317 and the architect's ruling:
  the purchase is visible only to accounts in the Plus pilot, and the same cohort decides whether a sandbox purchase
  unlocks, never globally). `PLUS_SANDBOX` (env-only config) takes `refuse` (no sandbox purchase counts), `allowlist`
  (production) or `accept` (every sandbox purchase counts: local compose and CI only). Under `allowlist` a verified
  sandbox purchase counts only for an account that is **on the allow-list of `plus.enabled` when Plus is computed**:
  the list itself, never the rollout percentage, so raising the rollout for the launch does not open the sandbox. The
  rule is applied by the entitlement function on every computation, not when a purchase is stored or bound: every
  verified sandbox purchase is stored with `environment: sandbox` (a webhook may still bind it by its token), and an
  account taken off the list loses its sandbox Plus at its next read, with nothing to migrate. A sandbox purchase that
  does not count shows as `not_counted` to the operator and `active: false` to the app. B2 refuses to start with
  `accept` on Cloud Run (`K_SERVICE` set), and `scripts/check_cloudrun.py` pins `allowlist` in `deploy/run`. Why not
  a global `accept`: TestFlight runs in the sandbox (Apple, "Testing subscriptions and in-app purchases in TestFlight",
  read 2026-12-03), a public TestFlight link lets anyone in, and a tester removed from the pilot could still have a
  delayed `SUBSCRIBED` bind a free purchase that unlocks paid, per-call-costed features in production. **B2 test:** the
  same valid sandbox purchase unlocks for an account on the allow-list, not for one removed from it (and not for one
  inside the rollout percentage only); a production purchase is unaffected by the list.
- **App Review.** App Review buys in the sandbox against the production server (Apple's long-standing guidance for
  receipt validation, production first and then the sandbox; as known, not re-read in this session). Its accounts are
  **named on the same allow-list** by the operator (audited, with the reason), so one list answers both "who sees the
  purchase" and "whose sandbox purchase counts"; a second list (an env var of App Review accounts) would need a deploy
  to change and could drift from the first. Risk, recorded: a reviewer who signs in with a fresh account of its own is
  on no list and would see a purchase that does not unlock. The owner gives App Review a demo account in App Store
  Connect (App Review Information → sign-in required) and allow-lists it before each submission that shows Plus.
- **What `allowlist` costs.** Only the pilot's testers get Plus free in TestFlight; a public TestFlight tester outside
  the list sees no purchase surface (the flag) and, if a purchase reaches the server anyway, no Plus.
- **Xcode's local StoreKit testing** (a StoreKit configuration file) signs transactions with a local certificate, not
  Apple's: they fail D363's chain on every server (`422`). The app tests those flows with `StoreKitTest`, without the
  server.
- **Shown, not hidden.** `plus.environment` tells the app a Plus is a sandbox one, so it can say "test purchase".

## D365 — RYFT Plus: the purchase token is its own route, and the token decides who owns a purchase (RFT-144, 2026-12-03)

- **A route, not a field.** `GET /v1/me/plus/token` answers the account's app account token, a random version-4 UUID,
  minted on the first call and stable after. Not a field of `GET /v1/me`: (1) the token is minted only behind
  `plus.enabled`, so no account gets one while Plus is dark, and `GET /v1/me` stays a read that writes nothing; (2) the
  route can answer `404` while the flag is off without changing `User`; (3) the plan's 15.3 names the route. The cost is
  one call before a purchase, which the app caches.
- **Not the account ID.** Apple stores the token with every transaction and sends it back in every notification and
  renewal; the account ID would then sit in Apple's records and in the device's transaction history. A separate token
  can be moved by a merge and is deleted with the account, after which Apple's records point at nothing.
- **Stable, never rotated.** Renewals carry the token of the purchase that started them; a rotated token would only add
  mappings. An account can hold several tokens (its own, and those a merge moved to it); the route always answers its
  own.
- **Who owns a purchase** (a purchase is Apple's `originalTransactionId`, which its renewals share and which, as known,
  stays the same when the same Apple Account resubscribes in the group; B2 confirms on the sandbox):
  1. **The token decides.** A verified transaction whose app account token a live account holds belongs to that
     account. When it is a later purchase than the transaction the binding was made from (by its `purchaseDate`, ties by
     `transactionId`; never by `signedDate`, since Apple signs old transactions again when they are fetched at a restore
     or from the history, and an old one would otherwise move the purchase back: re-check of the security review), the
     binding moves to that account, in one conditional update (only if still later), so two moves cannot both win. So an Apple ID that resubscribes while signed in to another RYFT account moves the subscription
     there with the purchase it paid for; the review found the first-sender rule alone would have answered that buyer
     `409` and given the renewals to the old account.
  2. **No token, or one no live account holds** (bought outside the app's flow, an offer code redeemed in the App
     Store, or the account was deleted): the purchase stays with the account it is bound to (by an earlier token, or
     by support's link). **When it is bound to none, nobody gets it from a submission** (amended by Codex r1 on #317:
     the first-sender rule gave Plus to whoever sent the JWS first, which proves possession of a copy, not the
     purchase; Apple confirms that an offer code redeemed in the App Store yields a transaction without a token, Set
     App Account Token, read 2026-12-03). `POST /v1/me/plus/transactions` answers `409 plus_unlinked`; the purchase's
     facts are kept as for any unbound purchase. It is linked only by a later transaction that carries a live account's
     token (rule 1), or by support with `POST /v1/admin/users/{id}/plus/link`: the buyer gives the **order ID** from
     Apple's receipt e-mail (which only the buyer receives), the server looks it up with Apple's Look Up Order ID,
     verifies the signed transactions it returns, asks Apple for the purchase's current state, and links it in the
     audited steps of **Support's link** below, stamping the account's token on it with Set App Account Token, so its
     renewals carry the owner from then on. Look Up Order ID
     is production only and needs the in-app purchase key; without the key the route answers `501`. The cost: an offer
     code redeemed in the App Store, and a restore after the account was deleted, need support once. **B2 test:** the
     same unbound signed fixture (no token) sent by two accounts: both get `409 plus_unlinked`, neither unlocks, the
     purchase stays unbound with its facts; the link route with a stubbed Apple binds it to the named account only.
  3. **The caller is not the owner** that 1 or 2 names: `409 plus_other_account`. The verified transaction is still
     applied to the owner's record (it is Apple's data about that purchase), and nothing changes for the caller. The
     answer never says which account.
  The bind (by a token, or by support's link) is one atomic insert or conditional update (unique on
  `originalTransactionId`), so two binds at once get exactly one owner. Ownership moves otherwise only by a merge (with
  the tokens), by the account's deletion (the binding goes; the purchase is unbound, see 2), or by the operator's
  key-only, audited `POST /v1/admin/users/{id}/plus/purchases/{original_transaction_id}/unbind` for a purchase that
  landed on the wrong account. An unbind of a purchase whose next transaction carries a live account's token is undone
  by that transaction (rule 1).
- **Unbound purchases keep their facts.** Apple's notifications for a purchase no account holds are applied to the
  purchase's record, deleted 60 days after the purchase became unbound (bought without a token, or its account was
  deleted), however many notifications follow. When it is bound (rule 1 or support's link), the record (a refund
  included) comes with it; an older transaction never overwrites it. Without this a refund that arrived while unbound
  would be lost (security review).
- **No history: Apple decides, not an old JWS** (Codex r1 on #317: once the 60-day record is gone, a JWS saved before a
  refund still shows months left). When the server holds **no Apple-confirmed fact** for a purchase and the
  transaction the app sends has a `purchaseDate` more than 24 hours before it arrives, its facts are stored
  **unconfirmed** and unlock nothing until Apple confirms the purchase's current state: the server's call to Apple's
  App Store Server API (Get All Subscription Statuses, with the in-app purchase key; in the request, or the daily
  reconcile) or a notification Apple signs for the purchase after the record was made. The flag is on the record, not
  on the request, so **sending the same JWS again never confirms it** (the internal review of this round: keyed on "no
  record", a resend after the `503` would have found the record from the first send and skipped Apple). While Apple
  cannot be asked, the app's route answers `503` with `Retry-After` (the transaction stays unfinished). A transaction
  bought within 24 hours, and every fact from a notification, count as confirmed: no record of such a purchase can
  have been purged yet (purging takes 60 days unbound), so its JWS is the newest fact there is. Support's link always
  asks Apple. **B2 test:** an otherwise authorised claim (the caller's own token) with a pre-refund fixture whose
  purchase has no record and an old `purchaseDate`: with Apple stubbed as refunded, `active: false`; with Apple
  unavailable, `503` and nothing unlocked, **and the same JWS sent again is still `503`**; a later notification for
  the purchase confirms it; a fresh first purchase activates without the call.
- **Confirmation is per period, not per purchase** (amended by Codex r2 on #317: renewals share the original
  transaction ID, so a confirmation kept on the purchase let an Apple notification about an older renewal T1 confirm
  a pre-refund JWS of the later renewal T2, which D362 then selects as the current period by its `purchaseDate`). The
  unconfirmed flag is kept **per transaction**: T is stored unconfirmed when the server holds no Apple-confirmed fact
  for T or a later period and T's `purchaseDate` is more than 24 hours old. Such a T counts only with Apple's evidence for T's period:
  (a) Get All Subscription Statuses, whose item per subscription is "the most recent App Store-signed transaction
  information and App Store-signed renewal information" with its `status` (`appstoreserverapi/lasttransactionsitem`,
  read 2026-12-03): Apple's most recent transaction becomes the current period, and its `status` says whether it
  unlocks (1 active, 4 billing grace) or not (2 expired, 3 billing retry, 5 revoked); or (b) a notification signed
  after T's record was made whose transaction is **T itself or a later period** (by `purchaseDate`). A notification
  about an earlier transaction of the same purchase (a refund of T1, a late `DID_RENEW` of T1) confirms that
  transaction only; its `data.status` ("as of the signedDate", `appstoreservernotifications/data`) names no period and
  confirms nothing. **B2 test:** two renewals T1, T2 under one original transaction ID, no record: send T2 (old
  `purchaseDate`) with Apple unavailable → `503`; apply a later-signed notification for T1 → T2 sent again is still
  `503` and Plus stays off; a notification for T2, or the status API stubbed with T2 active, then activates.
- **An expiry seen only in an unconfirmed transaction is provisional** (amended by Codex r2 on #317:
  `Transaction.currentEntitlements` holds "the latest transaction for each auto-renewable subscription that has a
  RenewalState state of subscribed or inGracePeriod", read 2026-12-03, so a restore sends a transaction whose paid
  period has ended while Apple still grants Plus in billing grace). A transaction past its `expiresDate` is **over**
  only when Apple's renewal state for that period is confirmed (a notification as in (b), or the status API); the
  app's `signed_renewal_info` does not confirm it (it may predate a refund just as the transaction does). Until then
  the expiry is provisional: the order of answers does not stop at step (2) and asks Apple at step (4): grace →
  `active: true, in_grace: true`; expired, billing retry without grace or revoked → `200` with `active: false`;
  Apple not reachable → `503`. This holds for a transaction bought within 24 hours too (its purchase is confirmed,
  not an expiry it shows without renewal state; a sandbox period lasts minutes). **B2 test:** a restore with the
  caller's own token, `expiresDate` past, no renewal info, no confirmed history: Apple unavailable → `503` (not a
  terminal `200`); Apple stubbed in grace → `200`, `active: true`, `in_grace: true`; stubbed expired → `200`,
  `active: false`.
- **The order of the answers** on `POST /v1/me/plus/transactions` (the internal review: a transaction can match
  several rules): (1) verify (`400`, `413`, `422`), store the facts, confirmed or not; (2) a purchase that can unlock
  nothing for anyone through this request (`FAMILY_SHARED`, `ASSIGNED`, a sandbox purchase not counted for the
  caller, or one that is over by the newest facts, a provisional expiry excepted, above) → `200` with the caller's `Plus`, nothing bound, so a family member
  is never sent to support for an order ID they do not have; (3) the owner: another account `409 plus_other_account`,
  none `409 plus_unlinked`; (4) unconfirmed and Apple not reachable → `503`; (5) bind or keep, `200`. **B2 test:** one
  row per step, including an unbound `FAMILY_SHARED` fixture (`200`, not `409`) and an unconfirmed purchase of another
  account (`409 plus_other_account`, not `503`).
- **The in-app purchase key is a precondition of selling** beyond the pilot (the internal review: the no-history
  check, the reconcile and the link route all need it). `plus.enabled` may hold accounts on its allow-list without it;
  its rollout percentage stays 0 until the key is in Secret Manager and wired as a pinned secret (B2 adds the
  template row and its `check_cloudrun.py` check, as for APNs). Without it a late first send answers `503` and support
  cannot link; in the pilot the operator's grant covers a tester meanwhile.
- **Support's link** (`POST /v1/admin/users/{id}/plus/link`; amended by Codex r2 on #317). Set App Account Token
  `PUT`s the token on the original transaction ID and "replaces the existing value"; for a subscription it "applies
  … to the current renewal transaction and subsequent renewals" (`appstoreserverapi/set-app-account-token`, read
  2026-12-03). So a link that only checked the local binding could replace a live owner's token at Apple before that
  owner's transaction or notification reached RYFT, and a write to Apple cannot share a database transaction. The
  steps, in order:
  1. **Read Apple, write no binding.** Look Up Order ID, verify each transaction (D363), Get All Subscription
     Statuses. Apple's facts are applied to the purchase's record as any Apple data. A failure here: `501` (no key),
     `502` (Apple did not answer), `404`, `422`; no binding and no link change.
  2. **The owner check, both sides.** The **app account token of Apple's most recent verified transaction** (the
     status API's item) and the local binding. Either naming a live account other than `{id}`, or a pending link for
     another account: `409 plus_other_account`, audited (outcome `refused`), **no binding change and no write to
     Apple**. A token of `{id}`, of no live account, or none, with no other binding: go on.
  3. **A pending link** is recorded, audited: one row per original transaction ID (unique), the target account, the
     time, state `pending`. It binds and unlocks nothing.
  4. **Set App Account Token** with `{id}`'s token. Apple's `200`: in one database transaction the purchase is bound
     to `{id}` (conditional: still unbound, or already `{id}`) and the link is `done`; `200` with the account's
     `Plus`. A definite refusal (Apple's `400`, `404`): the link is `failed`, audited, nothing bound, `502`. **No
     answer, a timeout, `429` or `5xx`: the outcome is unknown**; the link stays `pending` and the route answers `502`.
  **Resolving an unknown outcome.** The same request again (same `{id}`, the same purchase) resumes the pending link:
  it reads Apple's status; when Apple's most recent transaction already carries `{id}`'s token, it completes step 4's
  database transaction without writing to Apple; otherwise it sends Set App Account Token again (the same value
  replaces itself: repeating it is harmless). The daily reconcile does the same read for every pending link and
  completes the ones whose token Apple holds; a link still pending after 7 days becomes `failed` (audited). Apple and
  RYFT converge either way: once Apple holds `{id}`'s token, every later transaction and notification carries it and
  binds `{id}` by rule 1. The link row is purchase data: shown on the key-only read, deleted with the account.
  **B2 tests:** (i) Apple's current transaction carries live account A's token, no local binding, a link to B →
  `409 plus_other_account`, audited, no binding, the Set App Account Token stub never called; (ii) the stub applies
  the token and then times out → `502`, the link `pending`, nothing bound; the same link again → `200`, one owner, and
  the stub's token equals B's; (iii) a pending link to B, then a link to C → `409`; (iv) the reconcile completes a
  pending link whose token Apple holds. Residual risk, recorded: a new purchase made with A's token between step 2
  and step 4 would have its token replaced by `{id}`'s; when it was bound to A meanwhile, the conditional bind fails,
  the link ends `failed`, audited, and support resolves it with both accounts' owners.
- **Accepted residual risk: the order ID is a bearer secret too.** It sits in Apple's receipt e-mail, which can be
  forwarded. Support links only a purchase bound to none (a bound one answers `409`; it is never moved by a link), so
  the worst case is that someone holding a forwarded receipt links an unlinked purchase first; the buyer then
  contacts support, who unbinds and links again (both audited). Stronger proof (the receipt's e-mail address against
  the requester's) is support's practice, not the route's.
- **Set App Account Token** (App Store Server API 1.16, 2025-06-09) is used by support's link (above); it supports
  neither `FAMILY_SHARED` nor `ASSIGNED`, which unlock nothing anyway.
- **On the wire** the token is lower case; the server compares UUIDs, never strings (Swift's `uuidString` is upper case).

## D375 — Coaching stays honest about consent and evidence (#314 Codex r1, RFT-187, RFT-204, 2026-12-03)

- **Context.** Codex r1 on #314 found that a Strain-only policy would have switched on sex in coaching; that live
  calibration kept a half-life learned from unverified pairs; that one after-midnight coffee fed two nights; that
  `n2r-recompute` could commit a partial reset when a consent changed mid-run; that a skipped midnight shifted the
  wake and intake keys; that overlap trimming joined different Train sessions; that a measured zero from a sampled
  heart-rate curve read as unknown; and that a pre-1.2.0 (possibly sex-shaped) expenditure still seeded forecasts.
- **Decision.**
  - **Consent.** Coaching reads profile sex only under `model.NamesSexInCoaching`, coaching's own list (the owner's
    rule, 2026-12-03). It is empty until a published privacy version names that use, so coaching is sex-neutral.
    The Strain list never applies to coaching.
  - **Calibration provenance.** `nutrition.n2r_profiles.calibration_version` and `calibration_verified_through`
    (migration 0096) are written by `tuneN2R` with the half-life and watermark. A half-life and watermark count
    only when the stamp is verified and the pair matches. An older revision that tunes during the rollout moves
    the watermark without the pair, so its value reads as the prior. A saved night's snapshot is kept only from
    verified versions.
  - **Caffeine window.** Each night's caffeine evidence is (previous bedtime, this bedtime] by instant. The
    subtotal and the completeness check use that one slice.
  - **Rebuild.** `RecomputeN2RNights` takes the account's apply lock first. Consent grants and withdrawals take
    the same lock, so they serialize with the rebuild. A lost consent or profile inside a rebuild is an error that
    rolls the account back.
  - **Dates.** Wake, intake and coaching keys are civil dates.
  - **Sessions.** Reconcile still trims overlaps but never groups recordings of different Train sessions, and
    `joinSessions` rechecks.
  - **Measured strain.** Scoring writes `workouts.strain_measured` (0096) with the strain. Coaching counts a stored
    zero as measured by it; NULL rows use the old average-heart-rate rule.
  - **Seeding.** Only frozen expenditure from coaching 1.2.0 (`seedingModelVersions`) seeds a new forecast.
    Frozen plans stay served as shown.
- **Rejected.**
  - Making `n2r-recompute` the only guard against legacy learning: deploying alone must be honest.
  - A stamp without the watermark pair: an older revision could overwrite a stamped row.
  - Ending the caffeine window at midnight.
  - Rewriting frozen plans: the served history stays as served.
- **What moves.**
  - Accounts with a half-life learned before 1.2.0 drop to the prior (5 h) until verified pairs support a raise.
  - An item after the previous bedtime counts for the next night only.
  - Separate Train sessions keep separate refuel windows.
  - A sampled zero strain has weight 0.
  - The first forecast after the rollout restarts from the prior where only pre-1.2.0 rows exist. `coach.enabled`
    is on for nobody, so no user sees this.
  - Scoring numbers do not move (`ModelVersion` unchanged).
- **Accepted.**
  - A rebuild holds the account's apply lock for its duration: seconds in practice, two minutes at most. That
    account's syncs and consent changes wait (runbook: off-peak).
  - Pre-1.2.0 frozen plans still set the energy target when N2R rewrites their nights, as served.
  - Projected nights take the expected bedtime above and the measured one below.
  - Workouts scored before 0096 keep the old rule until they are scored again.
- **Open.**
  - `workouts.strain` is weighted by the Strain sex list once that list names a version, and N2R's refuel tiers
    read it. Decide before any Strain-sex version ships.
  - When `NamesSexInCoaching` first names a version, record sex use per frozen row or bump the coaching version,
    so a sex-shaped expenditure cannot seed under a non-naming grant.
- **Rollback.** Revert the code; the 0096 columns stay, unused. Re-run `n2r-recompute` under the restored code.
  [Runbook](OPERATIONS.md#nutrition-to-recovery-nights-api-n2r-recompute)
- **Amended after Codex r2 (2026-12-03).**
  - **Shared boundary.** A saved night's breakdown records where its caffeine window opened
    (`caffeine_window_from`, null when it opened at the start of the intake date). Readers parse it into
    `model.N2RScore` and drop it, so the API does not change. Every write of a night that has a bedtime checks both
    neighbours before tuning. A night without one has no window and leaves its neighbours alone. The earlier night loses its verified exposure when its saved `bedtime` is not this window's floor. The
    later night loses its exposure when its saved floor is not this night's bedtime. Their scores stay.
    So a bedtime measured after one side was saved (a backfill, with the other night outside the tick's two
    dates) cannot leave one coffee in two verified nights.
  - **Rejected:** recomputing the stale neighbour in the tick. Its own other boundary can be stale too, so the
    tick would cascade back through the 30-day tuning window.
  - **Meals across zones.** The night's meal load takes every meal consumed by the last bedtime that is logged
    under a date up to two days after the range. Zones are at most 26 hours apart and the bedtime is before noon.
    A coffee logged in a zone a day ahead still counts once.
  - **Train identity before deduplication.** Recordings of different Train sessions are never one recording,
    however closely they coincide. They go to the overlap trimming: the shared time counts once, both ids
    survive in their own groups, and each session's refuel qualification judges its own uncovered time. D345's
    105 g stays pinned.
  - **N2R without coaching.** The shared workout read carries the same measured-zero rule as coaching
    (`strain_measured`, else a positive average heart rate).
  - **Coaching evaluation.** The capture's civil date key drives the evaluation, the frozen-plan lookup, the
    sleep-stage window (`localday.DayStartIn`) and the calibration date.
  - **Known, rollback only (follow-up).** Two r2 findings matter only after a rollback:
    - A legacy rebuild could restore a watermark date that matches `calibration_verified_through`.
    - Legacy scoring rewrites `strain` without clearing `strain_measured`.

    A rollback must therefore also clear `calibration_version`/`calibration_verified_through` and
    `strain_measured`, then re-run `n2r-recompute`.
