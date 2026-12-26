# Launch controls: maintenance, account block, minimum build (D469, migration 0124)

Brief: head architect, 25 Dec (public beta 19 Jan). Branch `feat/launch-controls` from `origin/main` e2f59c04.
One PR: commit 1 = the contract (`docs/API.md`, D469), then the code. Nothing switches on in production by the merge.

Codex: `codex exec` needs approval in this headless run, so the fleet writes (api-contract-owner, backend-engineer,
database-engineer, test-engineer) and the lead verifies. Reported to the head architect.

## Design (decided by the lead; the D469 file carries it)

### State and where it lives
| Control | Stored | Read by | Read failure |
|---|---|---|---|
| Block | `users.blocked_at timestamptz NULL` (migration 0124); audit rows in `admin_audit` written in the same transaction as the change, with actor and reason | api + ingest: `store.EnsureUser` (already one `SELECT` per request, `userColumns`); notify: `store.Recipient` and the candidate queries; scoring: per event and `ActiveUsers`; connect inbox/refresh | the request already fails (5xx); notify sends nothing; scoring retries |
| Maintenance | table `maintenance_pauses(scope PK, retry_after_sec, reason, paused_at, paused_by_*)`; a row = paused, no row = open; unknown scope names in rows are ignored | the scope's routes and workers, one small `SELECT` per covered request (no cache) | **closed for that scope only**: `503 maintenance` with `state: "unknown"`, `Retry-After: 30` |
| Minimum build | env `APP_MIN_BUILD_SOFT`, `APP_MIN_BUILD_HARD` (empty by default, `deploy/run/config.env`) | api + ingest at start-up | malformed = empty + an error log line at start-up (never blocks) |
| Invite | env `BETA_GATE` (exists) | `GET /v1/config` → new `invite_required` | n/a |

No in-process cache for block or maintenance, so no timeout, empty cache or malformed answer can lift either.

### Maintenance scopes (closed set, plus `all`)
- `sync`: ingest `POST /v1/sync`, `POST /v1/wearables/healthkit/sync`.
- `training`: api writes of Train except DELETEs: `PUT /v1/sessions/{id}`, `POST /v1/sessions/{id}/complete`,
  `POST|PATCH /v1/exercises…`, `PUT /v1/plans/{id}`, `POST /v1/plans/{id}/enroll`.
- `imports`: `POST /v1/train/import`.
- `connections`: `POST /v1/me/connections/{provider}/start|confirm`; partner pushes are still **accepted** into the
  inbox (never refused, nothing lost) but the inbox and refresh ticks skip while paused.
- `scoring`: the scoring service defers: an event that arrives while paused is stored in `scoring_deferred`
  (unique on the event id) and acknowledged; the timer pass is skipped; on resume the pass drains the deferred events
  through the same idempotent handler (D100) before its own work.
- `push`: notify sends nothing and claims nothing while paused; a push that falls due in the pause is skipped, not sent late.
- `all`: every scope above.
Never paused: health, admin, the tick, webhooks, every `DELETE`, `DELETE /v1/me`, `/v1/me/consent`, `/v1/me/ai-consent`,
the exports, `GET` routes. `GET /v1/config` reports the pauses.

### Block
- Admin: `POST /v1/admin/users/{id}/block` and `DELETE /v1/admin/users/{id}/block`, body `{"reason": "…"}` (1–200
  chars, required both ways), under `require` + `audited` (key or MFA admin token, as `…/access`). Idempotent: a repeat is 204 and still audited.
- Every user route on api and ingest: `403 account_blocked`, checked right after the user row is loaded.
- The narrow path (the only routes a blocked account reaches): `DELETE /v1/me`, `DELETE /v1/me/consent`,
  `POST /v1/me/ai-consent` with `declined` only (a `granted` is `403 account_blocked`), `DELETE /v1/me/connections/{provider}`,
  `DELETE /v1/nutrition/recognition/memory`, `GET /v1/me/nutrition-export`, `GET /v1/me/hydration-export`. The check is an
  allow-list of route patterns in one place, with a test that walks the mux.
- Jobs: notify, scoring (deferred like a pause, drained after the unblock), coaching/N2R refresh, connect inbox
  (held) and refresh skip blocked accounts. Purges, erasure and account reconcile keep running. No data deleted.

### Minimum build
- The server compares `X-RYFT-App-Build` (CFBundleVersion, sent on every request since AA1, D247), dotted numeric.
  Missing or malformed header, or an empty minimum: admitted. `app_version` in the sync body stays support-only.
- `hard`: `403 update_required` on every user route except `GET /v1/config` and the narrow path's routes.
- `soft`: never refuses; `GET /v1/config` → `app_update`.

### Priority (first that applies wins)
401 → `403 account_blocked` → `403 app_attest_required` → `403 update_required` → `503 maintenance` →
`403 invite_required` → `403 consent_required` → `409 connection_limit`; `soft` never refuses.

### Repeats
Sync: `200` and `ignored.*.duplicate`; `PUT /v1/sessions/{id}`: `200` (not `201`) for a stored session; complete: `200`
with the same body. New response header `X-RYFT-Already-Stored: true` on each of these repeats (additive).

## Tickets
| # | Owner | What | Done when |
|---|---|---|---|
| T1 | api-contract-owner | `docs/API.md`: states, codes, examples, priority, restart, changelog, Swift mirror; D469 file | `make check-api-doc` / `check-swift` green; reviewed |
| T2 | database-engineer | migration 0124 (`users.blocked_at`, `maintenance_pauses`, `scoring_deferred`, grants, RLS) | `TestMigrationVersions`, catalog test (#476) green |
| T3 | backend-engineer | store, middleware, admin routes, config fields, ingest, notify, scoring, connect | criteria below |
| T4 | test-engineer (with T3) | the brief's required tests | below |
| T5 | sre | OPERATIONS.md runbook, OBSERVABILITY.md, config.env defaults, cloudrun-check | review |
| V | code-reviewer, security-privacy-reviewer, sre | read-only reviews → review.md | blockers fixed |

## Acceptance (tests)
1. Absent row / env / header: nothing paused, blocked or refused (each control).
2. Pause → request answers 503 + `Retry-After` + code + scope, nothing written; resume → the same request once → stored; again → one row, repeat answer.
3. Failed maintenance read → 503 `unknown` for that scope only; other scopes and never-paused routes still answer.
4. Block → next request of an existing token is 403 on api and ingest; narrow routes answer; a `granted` AI consent is refused; unblock → served again; audit rows with actor + reason; no data deleted.
5. Notify sends nothing to a blocked account or while `push` is paused; nothing claimed.
6. Scoring paused/blocked → event deferred, acked; resume/unblock → scored once.
7. Lost response: workout via sync, strength session PUT + complete, a sync page: commit, drop the answer, repeat → exactly one, repeat answer says so.
8. Hard build → 403 `update_required`, config still answers; soft → hint only; malformed env → admitted.
9. A mux walk: every registered route is classified (narrow / scope / never paused).

## Risks and rollback
- A missed route in the scope map: the mux walk test fails on any unclassified route.
- Rollback: revert the PR; 0124 is additive (rollback SQL in its header). Unblock / resume before a revert.

## Needs the owner (after merge, in order)
In the status fragment.
