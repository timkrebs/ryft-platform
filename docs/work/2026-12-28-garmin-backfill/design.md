# Design: owner-run Garmin re-delivery of sleep and HRV (T0)

Plan: `plan.md` (this folder). Decision: D(tbd). No migration. Written from code and config only; nothing here
describes the provider's interface. Endpoints, method, time unit, range semantics and limits are the owner's,
taken from his agreement into Secret Manager and `config.env`.

## Problem and constraints
Older nights are missing or were dropped (parse failures before D468, purged rows). The owner wants to ask the
provider to send them again for his account. Constraints: one operator; Cloud Run api at beta cost (one call per
request, no new service, no queue); GDPR Art. 9 (no bodies, tokens, hosts or values in logs or answers); the api
is the only token holder and the only refresher (D451); a lost refresh rotation is a dead grant.

## Options
1. **Call in the api through a key-only admin route, with a thin cmd client (chosen).** Reuses the sealed tokens,
   `served`, the consent SQL, the block and pause reads and the admin audit. No second refresher.
2. Standalone cmd with `DATA_ENCRYPTION_KEY` and DB access. Rejected: a second token holder; it would have to
   refresh, which races `refreshStep` and can lose a rotation.
3. A scheduled tick step. Rejected: the brief says owner-run only, never automatic.

## Shape (confirmed, with four changes marked Δ)
```mermaid
sequenceDiagram
  participant O as owner: cmd/garmin-backfill
  participant A as api: POST /v1/admin/users/{id}/garmin/backfill (key-only)
  participant DB as Postgres
  participant G as provider
  participant I as ingest push routes
  O->>A: {type, from, to, dry_run}
  A->>DB: account, block, pause, connection, token row, current consent, audit
  A-->>O: dry run: state, checks, limits, counts (never a call)
  A->>DB: consent re-check right before the call (RefreshConsentCurrent)
  A->>G: one request from the type's template; body drained, never read or kept
  A-->>O: state from the status class only
  G->>I: deliveries later, by the normal push
  I->>DB: StoreInbox (dedupe, version), outbox event, consumer ApplyDirect (D468 ranking), days to rescore
```
- Route as planned, in `routes()` with `tokenOK=false` (wrapped by `keyOnly`, audited). One provider call per
  request at most, no retry inside the route; the provider client keeps its 10 s timeout and no-redirect rule.
- Secrets `connect-garmin-backfill-sleep-url` and `connect-garmin-backfill-hrv-url`, api only, pinned by version,
  each a template containing `{start}` and `{end}` exactly once. Both optional: absent = that type is
  `not_configured`. Validated at start-up like the five endpoints (https, host, no userinfo, no fragment), on the
  template with both placeholders replaced by digits. The code fills digits only and never logs the result.
- Limits in api env from `config.env`, empty by default = refuse: `CONNECT_GARMIN_BACKFILL_MAX_DAYS`,
  `CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS`, `CONNECT_GARMIN_BACKFILL_SPACING` (seconds). Start-up refuses
  non-integers and a max age over 399 days: ingest's screen drops anything ending more than 400 days ago as
  `stale` (`pastWindow`, `cmd/ingest/main.go`), so older requests could only produce dropped rows.
- An expired access token (`connection_tokens.access_expires_at` past, or within the call budget) is refused
  `token_expired`, never refreshed inline. The dry run returns `access_expires_at` and `refresh_due_at` so the
  owner can run right after a scheduled refresh.
- Δ1 **Range starts no earlier than the local date of `connections.connected_at`** (`before_connection`).
  `docs/API.md` documents `history: "none"` as "only data from the connection on", and `Provider.History()` says
  the same. Going further back is a contract and privacy-text question for the owner, not a flag.
- Δ2 **Spacing and repeats are enforced in the api, from `admin_audit`**, not only in the client: the route reads
  the account's earlier backfill rows (route, target, details `{type, from, to, state}`) and refuses `too_soon`
  inside the spacing, and `already_requested` when an earlier `accepted` row of the same type overlaps the range,
  unless the body sets `repeat: true`. Cross-instance, no migration (the audit row is written after the handler,
  so two concurrent calls can still both pass; the client is sequential and that gap is accepted).
- Δ3 **Pause and preview.** Refuse while `connections` (or `all`) is paused (D469, `controls.Paused`), like the
  refresh step. `served()` already covers the preview account and the `connect.garmin` flag.
- Δ4 The client takes limits only from the dry-run answer and stops on the first state other than `accepted`,
  including `unknown_outcome`; it never repeats a chunk by itself.

## Checks before a call (all in `cmd/api`, in this order; the dry run runs all of them and stops before the call)
| # | Check | Source | State on failure |
|---|---|---|---|
| 1 | provider served, flag on for the account, preview account | `c.served(ctx, "garmin", id)` | `not_served` |
| 2 | user cap is exactly 1 | `c.cfg.Caps["garmin"] == 1` | `cap_not_one` |
| 3 | type is `sleep` or `hrv`, its template and all three limits set | config | `not_configured` |
| 4 | from ≤ to, length ≤ MAX_DAYS, from ≥ today − MAX_AGE_DAYS, from ≥ connection date, to ≤ yesterday (account zone) | body, `GetUser` location | `range_invalid`, `range_too_long`, `range_too_old`, `before_connection` |
| 5 | account not blocked | `model.User.Blocked()` | `account_blocked` |
| 6 | connections not paused | `controls.Paused(..., model.ScopeConnections)` | `paused` |
| 7 | connection `connected` (not `needs_reauth`), token row present | new store read | `not_connected`, `needs_reauth` |
| 8 | current consent names Garmin (named or preview version) | new store read with `currentConsentSQL` + `connectConsentSQL` | `no_consent` |
| 9 | permission for the type | `prov.Covers(connect.KindSleep/KindHRV, permissions)` | `not_shared` |
| 10 | access token opens and is not expired | `c.open(enc, adAccess("garmin", id))`, `access_expires_at` | `token_unreadable`, `token_expired` |
| 11 | spacing, repeat | `admin_audit` | `too_soon`, `already_requested` |
| 12 | immediately before the call: consent still the one read in 8 | `RefreshConsentCurrent(ctx, id, consentID, "garmin", c.connectGate())` | `no_consent` |

The dry run never calls. Arrival is gated again independently: `StoreInbox` admits a delivery only with a live
link, a current grant at or above `CONNECT_MIN_POLICY_VERSION` and the permission, under the apply lock.

## Answer (always 200 for an evaluated request; 400/422 malformed body, 404 unknown account)
`{"type":"sleep","from":"…","to":"…","dry_run":true,"state":"ready","checks":{"served":true,…},
"limits":{"max_days":n,"max_age_days":n,"spacing_seconds":n},"token":{"access_expires_at":"…","refresh_due_at":"…"},
"stored_nights":n,"earlier_requests":n,"retry_after_seconds":null}`. States are a closed set (the table above plus
`ready`, `accepted`, `unknown_outcome` and the provider ones below). Counts only; no provider text, URL, host,
status line or token. `stored_nights` counts days in the range with direct Garmin records of the type.

**Provider refusal by status class only** (the body is drained up to a bound and discarded, never parsed):
2xx `accepted`; 429 `provider_rate_limited` (with a bounded numeric `Retry-After` passed as a number, else null);
409 `provider_duplicate`; 401 `provider_token_rejected` (never `needs_reauth`, never a refresh; the refresh step
owns that); 403 `provider_forbidden`; other 4xx `provider_refused`; 5xx or a transport error before sending
`provider_unavailable`; a timeout or cut after sending `unknown_outcome`. Whether 409 is how the provider signals a
repeat is the owner's to confirm; if not, it falls under `provider_refused` with no code change.

## Can a range be requested twice; what our inbox does (from code)
Yes. Nothing in code or config stops a second request today (no ledger; Δ2 adds the audit-based guard). Deliveries
are keyed `(provider, kind, record_id)`, record id = account hash prefix + the provider's summary id (`splitItem`):
- **Same id, identical body** (SHA-256 equal) while the row exists: `duplicate`; no revision, no event, nothing
  applied (`storeItem` guard, `classify`). Rows stay 30 days after processing or dropping (digest kept, payload
  nulled), held rows 14 days from receipt, failed rows 7 days (`PurgeInbox`). A failed row stays failed.
- **Same id, different body:** updated only if the version is not lower. Sleep version is rank<<40 | change time
  (provisional 1, final 2): a provisional copy of a final night is `stale`; a final with an equal or later change
  time is `updated`, new revision, `pending`, its `inbox.received` event in the same transaction. HRV compares the
  change time (0 when absent, so it always updates). The consumer applies with `ReplaceOverlap`: the night's
  earlier direct records are replaced, never summed, and the days queue for rescore.
- **Row purged, or another id for the same night:** `stored` as new. The store ranks: provisional over a stored
  final is dropped `stale`; otherwise the later arrival replaces the overlapping records (a stored record whose
  inbox row is purged does not count). No sum in any case.
- Bounds: a push over 500 pending rows for the account gets `over_cap` and 503 (provider retries); records ending
  over 400 days ago are dropped `stale`; with `CONNECT_GARMIN_APPLY` off deliveries are held as today.

## Failure modes
| Failure | Observed | Recovery |
|---|---|---|
| limit or template empty | dry run `not_configured` | config PR or secret version |
| token expired | `token_expired` with expiry times | wait for the scheduled refresh; never inline |
| refresh rotates during the call | `provider_token_rejected` | retry after the next refresh; nothing stored |
| provider 429 / 5xx / timeout | state, `retry_after_seconds` | client stops; owner repeats later with `repeat` if needed |
| deliveries never arrive | `garmin-inventory.sh` (not in this tree; owner's), push item metrics | none needed; nothing was written |
| arrival floods the inbox | `over_cap` outcome metric, 503 at ingest | MAX_DAYS small; the provider retries |
| consent withdrawn between request and arrival | ingest `no_consent` | by design; nothing applied |
| ingest's push types lack the type | deliveries refused at ingest | T3: `check_cloudrun.py` requires the type in ingest's `CONNECT_GARMIN_PUSH_TYPES` when its template is pinned |

Rollback: remove the pins or empty a limit (config PR); the route then answers `not_configured`. No migration, no
stored state beyond audit rows. Requests already accepted deliver as normal pushes. Reverting the api image is
safe (the route disappears); never revert ingest (D468).

## Review classes
1 Consent: check 8 read and check 12 re-check right before the call; arrival re-gated under the apply lock.
2 Stale state: every read is fresh per request; consent re-checked by id before sending; no local cache; the dry
run's answer is advisory and every request re-runs all checks.
4 Once only: one call per request, no retry inside the route, `unknown_outcome` stops the client, Δ2 refuses a
repeat without `repeat: true`; the inbox makes a repeat harmless (above).
7 Flags/config: cap must be 1; flag `connect.garmin` via `served`; empty limits refuse; templates optional per
type; start-up validation; `check_cloudrun.py` rows (T3).
8 Secrets/logs: templates only from Secret Manager, never logged, never in metric labels or answers; filled URL
never logged; tokens never logged; logs carry route, short user id, type, state, status class; metric
`ryft_connect_backfill_requests_total{type,state}`. No alert: never unattended; arrival uses the existing push
and inbox signals (T1 confirms an alert exists for `over_cap` and inbox age in `docs/OBSERVABILITY.md`).

## T1 files
- `backend/cmd/api/garmin_backfill.go` (new): handler on `admin`, calls a `connectAPI.backfill` method; reuses
  `served`, `connectGate`, `open`, `adAccess`, `GetUser`, `controls.Paused`, `RefreshConsentCurrent`, `a.resolve`,
  `auditTarget`, `metrics.AdminRequests`.
- `backend/cmd/api/adminauth.go`: one row in `routes()`, `tokenOK=false`; the pinned classification test.
- `backend/cmd/api/connections.go`: `connectStore` gains the new reads.
- `backend/internal/store/connections.go`: `GarminBackfillState(ctx, user, gate)` (status, permissions,
  connected_at, access_enc, access_expires_at, refresh_due_at, current consent id) and a stored-nights count;
  `backend/internal/store/admin.go` (or the audit file): earlier backfill rows for the account.
- `backend/internal/connect/garmin/provider.go`: `Config.BackfillURL map[kind]string`, `Backfill(ctx, kind, start,
  end, access) (status int, retryAfter int, err)`, its own bounded drain (not `request`, which keeps the body).
- `backend/internal/config/connect.go`: templates and the three limits, validated.
- `backend/cmd/garmin-backfill/` (new: `main.go`, `doc.go`, test); tests in `cmd/api/garmin_backfill_test.go`
  with `httptest` and the fake store, `provider_test.go`.
- `docs/API.md` admin section **must change**: a table row (key yes, token 403), a section with request, dry-run,
  accepted and refused JSON examples, the closed state list, a changelog entry. `docs/OPERATIONS.md` (Garmin)
  runbook; `docs/OBSERVABILITY.md` the metric.

## Open questions for the owner
1. HTTP method, time unit and inclusive/exclusive end: confirm from the documents (the code makes them one
   constant each, unnamed in docs); the plan's unit is an assumption until then.
2. Do re-deliveries arrive as ordinary pushes on the existing sleep and HRV routes? If not, the shape fails.
3. Δ1: nights only from the connection date on, or earlier (then `history`, the privacy text and the version)?
4. Re-delivered nights requeue rescoring of past days during the freeze: acceptable?
5. Is 409 the provider's repeat signal?
