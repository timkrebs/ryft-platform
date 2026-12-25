## D469 — Launch controls: maintenance per scope, account block, minimum build (2026-12-25)

**What.** The owner's decisions of 25 Dec for the public beta (19 Jan). The contract is `docs/API.md` → Conventions →
Launch controls; the design and tickets are in `docs/work/2026-12-25-launch-controls/plan.md`. Migration 0124.

1. **No invite in the public beta.** `BETA_GATE` stays `off`. `GET /v1/config` gains `invite_required` (true only under
   `on`); a `403 invite_required` stays authoritative. The Garmin cap needs no code: `available[].accepting: false` up
   front and `409 connection_limit` in a race are states, not errors; the app keeps Apple Health.
2. **Maintenance per scope.** A row in `maintenance_pauses` pauses one scope (`sync`, `training`, `imports`,
   `connections`, `scoring`, `push`, or `all`); no row is open, and a row with a scope this build does not know is
   ignored. A covered route answers `503 maintenance` with `Retry-After`, `scope` and `state: "paused"` before it reads
   the body, so nothing is stored half. The state is read on every covered request, with no cache: no timeout or empty
   cache lifts a pause. A failed read answers `503` with `state: "unknown"` for that scope only; it is an error line
   and counts against availability, while a `paused` 503 is expected. A covered request reads within its own time
   limit (review SRE2: folding the read into the user query would need a field on `model.User`, outside this
   round's files; `GET /v1/config` and the workers keep their 3 s bound). Scoring defers the
   events of a pause in `scoring_deferred` and drains them on resume through its idempotent handler (D100), so nothing
   is lost to retries or the dead-letter topic. A push due in a `push` pause is skipped, not sent late, and nothing is
   claimed. Partner pushes are still accepted into the inbox; only their processing waits. Health, admin, the tick,
   webhooks, every `DELETE`, the consent routes and the exports are never paused.
3. **Account block.** `users.blocked_at`, set and cleared only through `POST|DELETE /v1/admin/users/{id}/block`
   (key, or an MFA admin token) with a required reason, audited in the same transaction with the actor. The user row
   is already read on every request of api and ingest (`EnsureUser`), so the next request of every existing session
   answers `403 account_blocked`. Pushes, scoring (deferred, drained after the unblock), coaching and connection
   processing stop for the account. Purges, erasure and the account reconcile keep running. Nothing is deleted because
   of a block.
4. **The narrow path of a blocked account.** Only these routes answer it: every `DELETE` (the account, consent,
   connections, per-item deletions), `POST /v1/me/ai-consent` with `declined` (a `granted` is `403 account_blocked`),
   `POST /v1/me/apple-authorization` (the Apple revocation for a deletion), the exports, and the App Attest routes.
   Review round 1 (the lead's call, the owner may reverse it): also `GET /v1/me`, so the block screen shows the
   consent state, and the reads API.md names as what the data export is built from (`GET /v1/sessions`,
   `GET /v1/sessions/{id}`, `GET /v1/workouts`, `GET /v1/days`, `GET /v1/days/{day}`, `GET /v1/age`,
   `GET /v1/me/status`, `GET /v1/recovery/checkins`). On ingest a sync page of deletions only (no sample, night or
   workout; the device fields and the cursor may ride along) is applied for a blocked account; any other page is
   `403 account_blocked` with nothing stored, decided from the page, so App Attest, the hard minimum and the sync
   pause answer first there. A `granted` AI choice is likewise read after App Attest. The provider callback refuses a
   blocked account (`status=error`, nothing exchanged or stored).
   The allow-list is one table with a test that walks the mux, so a new route is classified or the test fails. A block
   or a pause never hides deletion, withdrawal or export.
5. **Minimum build.** `APP_MIN_BUILD_SOFT` and `APP_MIN_BUILD_HARD` (env, empty by default) are compared component-wise
   with `X-RYFT-App-Build` (D247). A missing or malformed header, or an empty or malformed minimum, admits the request.
   `hard` answers `403 update_required` everywhere but `GET /v1/config` and the narrow path; `soft` never refuses and
   shows in `GET /v1/config` → `app_update`. `hard` is only for a critical problem, once the fixed build is available
   to the affected testers and above the first build that knows the code (runbook).

**Priority.** 401 → `account_blocked` → `app_attest_required` → `update_required` → `maintenance` → `invite_required` →
`consent_required` → `connection_limit`; `soft` never refuses.

**Defaults, both directions.** Absent or unknown optional configuration opens (no pause, no block, no minimum, an
unknown build admitted). A stored block or pause is enforced from the stored state on every request and fails closed
for that account or scope only when it cannot be read.

**Repeats.** A repeat after a lost answer stores nothing new and says so: sync counts it in `ignored.*.duplicate`, a
session `PUT` answers `200`, `complete` the same body, each with `X-RYFT-Already-Stored: true` (`complete` only
when `ended_at` and the bodyweight equal the stored ones).

**Why.** The beta needs a way to stop one part without stopping everything, to stop one account without deleting it,
and an update lever for a critical bug. Reading state on each request is the only way the owner's "never lifted by a
failed read" holds; the cost is one indexed read per covered request.

**Old builds.** They do not know `account_blocked`, `update_required` or `maintenance`. A `503` with `Retry-After` is
retried today; a `403` with an unknown code may drop a queued edit. So `hard` and blocks are meant for builds from the
public beta build on.

**Who writes the block.** Only api's admin routes. `ryft_ingest` keeps its table-wide `UPDATE` on `users` (0009),
which a column-level revoke cannot narrow; ingest's code never writes `blocked_at`. Narrowing that grant is a later
migration.

**Open for the owner.** A block is a new purpose of processing (restricting an account, Art. 6(1)(f)): the privacy
text and the terms should say so, with a `PRIVACY_POLICY_VERSION` bump, before the first block in production. Raw
partner payloads held by a block are kept as long as the block lasts (the owner's "nothing deleted because of a
block"); a hard upper limit is the owner's call. The 5xx alert fires during a planned pause (a log-based metric to
subtract is Terraform, prepared later), and a merge during a `sync` or `scoring` pause fails `smoke-prod` and rolls
back (runbook rule; a `deploy.yml` preflight later).

**Codex.** The brief has Codex write the code. Its CLI needed approval in the headless run, so the fleet wrote it and
the lead verified.

**Rollback.** Resume every pause and unblock every account, then revert the PR. 0124 is additive; its rollback SQL is
in its header.
