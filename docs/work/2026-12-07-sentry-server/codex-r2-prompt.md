# PR #339 (Sentry for the Go services), fix round for review r2

You work in this worktree, branch `feat/sentry-server`. It already contains the Sentry integration (D388). This is the
last fix round: four review findings, all four fixed as recommended.

## Ground rules
- Read `CLAUDE.md` and `AGENTS.md` first, then `web/CLAUDE.md` before touching `web/`.
- Tests first: for each finding write one test that fails without its fix, see it fail, then fix.
- Never delete or weaken an existing assertion. Adapt a test only where the behaviour it pins is the one a finding
  tells you to change (for example the plain `SENTRY_DSN` env row), and keep its intent.
- Never write AI attribution text anywhere (no "Generated with", no "Co-Authored-By", no tool or model names).
- Do not commit, push or run `terraform apply`/`destroy`/`init` against the cloud backend. Do not touch
  `terraform.tfstate`. I commit and push.
- Never put a DSN, real or fake-looking-real, in a committed file. Build any test DSN at runtime from parts
  (gitleaks scans the history: `"https://" + strings.Repeat("a", 32) + "@o1.ingest.de.sentry.io/2"` style).
- Do not edit `docs/API.md`. Do not edit any file outside this worktree.

## Findings (Codex r2, verbatim)

- [high] The activation runbook publishes an unthrottled production DSN (docs/OPERATIONS.md:5575-5589)
  The runbook directs #338 to commit the shared production DSN to the public repository and says the client key has no rate limit. The DSN is sufficient to submit events directly to Sentry. Once committed, outsiders can bypass RYFT's request limits and scrubbers, inject false errors, and exhaust the quota used by all four services.
  Recommendation: Use a dedicated server DSN stored in Secret Manager. Use the same explicit enable flag to run the privacy gate and to inject the secret into Cloud Run.
- [high] The live policy gate accepts drafts and future effective dates (web/scripts/check-hosting.mjs:365-375)
  The check passes on HTTP 200 and a matching version string. The English privacy alias serves the newest file even when its front matter marks it as a draft, and the repository's strict policy check treats that state as a warning. A mocked live response labeled Draft and Not yet in force passed the gate. The rollout can therefore enable Sentry before the policy takes effect.
  Recommendation: Require live metadata tied to the approved policy revision that confirms publication, an effective date that has arrived, and the Sentry disclosure. Add cases for matching drafts and future effective dates.
- [medium] Unauthenticated requests can consume the trace quota (backend/internal/observability/sentry/sentry.go:132-155)
  The sampler admits every non-probe request at the production rate of 10%, and the transaction filter drops only 4xx responses. The public connection callback returns 302 even when it rejects missing or invalid state. Expected 503s also remain eligible for traces because the marker only suppresses error events. Anyone reaching those paths can spend the shared trace budget without authenticating.
  Recommendation: Send transactions only after authentication or provider verification succeeds. Give any public route that needs tracing a separate capped budget, and drop expected 503s from transaction capture.
- [medium] Every captured failure waits on the shared telemetry queue (backend/internal/observability/sentry/sentry.go:248-252)
  The request calls Flush on the shared client, so an unrelated trace already in flight can consume the full 500 ms window. The panic path makes the same wait before recovery writes its response. During a failure burst, four waiting requests can occupy every slot on an ingest instance and delay unrelated syncs. The delivery test uses a transport whose flush returns immediately, so it misses this contention.
  Recommendation: Keep shared queue flushing out of requests. If Cloud Run needs an inline delivery attempt, give that error its own cancelable attempt and cap concurrent attempts so other requests can proceed.

## What the owner decided for each (do exactly this)

### 1. The server DSN is a secret
The repo is public. The DSN has never been committed; keep it that way.
- Terraform (`infra/gcp/secrets.tf`): add `"sentry-dsn-server"` to `local.secret_accessors` with read access for
  `ryft-api`, `ryft-ingest`, `ryft-scoring`, `ryft-notify` (container only, no version, no `import`: it is new).
  Comment it like the neighbours. Update `infra/gcp/tests/guards.tftest.hcl` (or whichever test pins the secret
  keys) so the new key is pinned. `terraform -chdir=infra/gcp fmt -check` and `terraform -chdir=infra/gcp test`
  must pass (if `test` cannot run here, say so).
- `deploy/run/config.env`: replace `SENTRY_DSN=` with `SENTRY_ENABLED=off` (exactly `off|on`, required) and a
  `SENTRY_DSN_VERSION=1` key (the Secret Manager version the services pin; a positive integer, never `latest`;
  rotation = add a version and bump this in a PR). Keep `SENTRY_ENVIRONMENT` and `SENTRY_TRACES_SAMPLE_RATE`.
  Mirror in `docker-compose.yml` only what compose needs (compose still reads `SENTRY_DSN` from the shell).
- Templates `deploy/run/{api,ingest,scoring,notify}.yaml`: no plain `SENTRY_DSN` row any more.
- `scripts/cloudrun_render.py`: when `SENTRY_ENABLED=on`, inject into each of the four services
  `- { name: SENTRY_DSN, valueFrom: { secretKeyRef: { name: sentry-dsn-server, key: "<SENTRY_DSN_VERSION>" } } }`;
  when `off`, inject nothing. Keep the existing floor: `on` requires `PRIVACY_POLICY_VERSION` >= `2026-12-08`.
  Drop the `SENTRY_DSN` shape key and its redaction special-cases that no longer apply.
- `scripts/check_cloudrun.py`: `SENTRY_DSN` is an optional secret env for the four services, allowed only with
  `SENTRY_ENABLED=on`, pinned to `sentry-dsn-server` at the configured version; a plain-value `SENTRY_DSN` fails;
  `off` with the pin fails; `on` without the pin fails. Tests in `scripts/tests/cloudrun_render_test.sh` and
  `scripts/tests/check_cloudrun_test.sh` for `on`, `off`, a plain value and a wrong secret/version.
- `.github/workflows/deploy.yml` step "Wait for the live Sentry privacy policy": run the gate only when
  `SENTRY_ENABLED=on` in `deploy/run/config.env`; when `off`, exit 0 at once (deploys never wait). Update
  `scripts/tests/check_workflows_test.sh` for that. Keep the step's error text accurate.
- `docs/OPERATIONS.md` → `## Sentry`: drop every line that says to commit the DSN or that the DSN is plain config.
  Add, in order: (a) the `-target` plan the owner runs for the new container and binding, exactly
  `terraform -chdir=infra/gcp plan -target='google_secret_manager_secret.this["sentry-dsn-server"]' -target='google_secret_manager_secret_iam_binding.accessor["sentry-dsn-server"]'`
  followed by the apply of that plan (the owner runs it, in HCP workspace `ryft-gcp`; match how the runbook
  phrases other targeted applies), (b) the owner's one-line secret add with a `read -rs` prompt in the same form
  as the runbook's existing `put()` lines (zsh `?prompt`, `printf '%s' "$V" | gcloud secrets versions add
  sentry-dsn-server --project=ryftlab-prod --data-file=-; unset V`), using a dedicated server client key, (c) a PR
  that sets `SENTRY_ENABLED=on` (and bumps `SENTRY_DSN_VERSION` if needed). State plainly: "The client key has no
  rate limit; key rate limits need a paid Sentry plan." Rotate = new client key, new secret version, PR bumping
  `SENTRY_DSN_VERSION`, wait for all four services, then disable the old key. Disable = PR `SENTRY_ENABLED=off`.
- Update `docs/OBSERVABILITY.md`, D388 in `docs/DECISIONS.md` (amend D388 with a short "Amended (r2)" paragraph,
  no new D number) and `docs/STATUS.md` where they mention the DSN in config.

### 2. The policy gate checks the right thing
`web/scripts/check-hosting.mjs --policy-only --policy-version V` passes only for the published, in-force version
with the Sentry disclosure. On the live `/privacy` HTML (the page is `web/src/views/Legal.tsx`, strings in
`web/messages/en.json` → `legal.draftTitle`, `legal.version`, `legal.inForce`, `legal.notInForce`; read the
templates from `messages/en.json` like `versionTemplate()` does, with today's strings as fallback):
- HTTP 200 and the first "Version {version}" line equals V;
- not a draft: the draft banner text is absent;
- the effective date has arrived: an "In force since {date}" line is present (not "Not yet in force") and that
  date, parsed as the page renders it (`Intl.DateTimeFormat('en', { dateStyle: 'long', timeZone: 'UTC' })`),
  is on or before today in UTC; allow injecting "now" for tests;
- the version listed in-force: the shown version is the in-force one (the page's in-force line belongs to V, and
  V is in `web/content/legal/privacy-versions.json` when that file is readable);
- the Sentry disclosure: the page text names Sentry.
Each failure reports which condition failed. Tests in `web/tests/hosting.test.ts` (or the file that tests
`check-hosting.mjs` today): a matching draft fails, a future effective date fails, "Not yet in force" fails, no
Sentry mention fails, wrong version fails, and the fully valid page passes. The non-`--policy-only`
`--policy-version` path (the site job) keeps its current meaning unless the same stricter check is clearly right
for it too; if you change it, say why.

### 3. Traces: transactions only for authenticated or provider-verified requests
Unauthenticated, rejected and expected-503 requests send no transaction.
- Add an httpx context marker in the same style as `WithExpectedUnavailable`/`MarkExpectedUnavailable`
  (for example `WithVerified`/`MarkVerified`), called where authentication or provider verification succeeds:
  the user auth middleware in `internal/auth` (Supabase, smoke, apikey), the admin auth in `cmd/api/adminauth.go`,
  Pub/Sub push verification (`GoogleOIDC.VerifyPush` success, and the gate's push path), and the ingest provider
  webhook / connect callback only after the provider's signature or the OAuth state is verified. Find every
  success point; list them in your answer.
- In `internal/observability/sentry`, at the end of the request drop the transaction unless the request was
  marked verified, and drop it for any expected 503. A 302 from a rejected connect callback sends none.
  Error events keep their current rules.
- Tests: a recording transport proves no transaction for: no auth, a rejected token (401), a rejected connect
  callback (302 without valid state), an expected 503; and one transaction for a verified request.

### 4. No shared-queue flush in the request path
- Remove `hub.Flush` from the request path, and stop the panic path's `WaitForDelivery` wait on the shared client.
- If you keep an inline delivery attempt (Cloud Run may throttle CPU after the response), it is per event (only
  that event, not the shared queue), cancelable (bounded by `requestFlushTimeout` and the request context), and
  capped in concurrency (a small semaphore, non-blocking acquire; when full, hand the event to the normal async
  path and return at once). Otherwise rely on the async transport and the shutdown flush, and record that as a
  known residual in `docs/STATUS.md`.
- Test with a stalled transport (blocks until the test releases it) under concurrent failures: N > cap failing
  requests at once all return within a bound well under N × timeout, an unrelated healthy request is not delayed,
  and no goroutine is left blocked after the transport is released (use a WaitGroup/channel, not sleeps where
  avoidable). Fix the existing delivery test if it relied on the shared flush, without weakening what it asserts.

If a finding truly needs a redesign beyond this, do not half-do it: record it as a known residual in
`docs/STATUS.md` under the Sentry entry and say so in your answer.

## Checks to run before you finish (all must pass; report each)
- `cd backend && go vet ./... && go test ./...`
- `make lint` (it runs `scripts/pkgmap.sh --check`; new test files move package counts in `docs/ARCHITECTURE.md`:
  update the counts) 
- `make cloudrun-check`
- `make check-api-doc`
- `bash scripts/tests/cloudrun_render_test.sh`, `bash scripts/tests/check_cloudrun_test.sh`,
  `bash scripts/tests/check_workflows_test.sh`
- web script tests: from `web/`, `npx vitest run tests/hosting.test.ts` (and `npm test` if feasible)
- `terraform -chdir=infra/gcp fmt -check -recursive` and `terraform -chdir=infra/gcp test`

## Answer with
Per finding: what changed (files) and the test name that fails without it. The list of verification success
points. Every check and its result. Anything left as a residual.
