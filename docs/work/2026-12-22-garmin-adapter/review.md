# RFT-111 reviews

## PR A (a67d2faa), 2026-12-22

code-reviewer and security-privacy-reviewer: no blocker.

| # | From | Finding | Decision |
|---|---|---|---|
| A1 | both | `cmd/api/connections.go` deregistration: after a refresh rotated the pair, a failed seal or save returns without the DELETE; the stored refresh token is spent, the next attempt meets 401 then `invalid_grant`, counted as gone: the registration at Garmin stays live while the app hears `deregistered: true` | fix: DELETE with the new pair anyway; queue a retry only when that fails too; test with the save failing once |
| A2 | code | refresh answer dropped when the consent changed between claim and save (`RefreshConsentChanged`): the link keeps a spent token and later goes `needs_reauth` | fix: save the rotated tokens anyway under the same compare on `refresh_enc` (credentials, not health data); test |
| A3 | code | `invalid_grant` on the refresh inside a deregistration counts as ended | fix: its own outcome, not ended (`deregistered: false`), retried until the 30-day give-up |
| A4 | code | permission notice order lost across a reconnect (the inbox rows go with the disconnect, so an older delayed notice applies over the confirm's newer list) | fix: `connections.permissions_at` (in 0119), set at confirm and by each applied notice; a notice older than it is `stale`; test both orders across a reconnect |
| A5 | sec | exchange succeeded but the identity or permissions call failed: the grant at Garmin is dropped without a deregistration | fix: best-effort `Deregister` with the access token before returning the error; test |
| A6 | sec | permission strings unbounded in length; `validID` accepts control characters | fix: each permission ≤ 64 printable ASCII; ids refuse `unicode.IsControl` |
| A7 | sec | client secret checked trimmed, sent untrimmed | fix: refuse surrounding whitespace |
| A8 | code | `check_cloudrun.py` `cfg["CONNECT_GARMIN_USER_CAP"]` KeyError | fix: `.get` and `fail()` |
| A9 | code | `ClaimDeregistration`: `DELETE /v1/me` reports "not ended" for a row in back-off | document in API.md (additive) |
| A10 | code | fake `Refresh` strips with `LastIndexByte('.')` | fix (compose only) |
| A11 | sec | the five endpoint URLs would be plain values in `api.yaml` at activation | owner's question (are Garmin's endpoint URLs confidential?); no change now |
| A12 | sec | activation needs the Garmin privacy version (RFT-238) and the agreement | already an owner step |

Re-verification of 2da167db (code-reviewer): A1, A2, A3, A5 fixed. A4 fixed, with one gap: a reconnect of the same
provider account while live lets the confirm overwrite a newer notice. Fixed by the lead: the confirm keeps a newer
stored list, its time and a permission suspension (`keepNewerPermissions`, `TestConfirmKeepsNewerNoticeOfSameAccount`).

## PR B (f23aa1dd), 2026-12-22

code-reviewer, security-privacy-reviewer, sre. One blocker (B1).

| # | From | Finding | Decision |
|---|---|---|---|
| B1 | sec, **blocker** | `dailies` and `activities` are accepted, but the privacy text in force (2026-12-08) names only sleep and nightly HRV from a direct source and says a new version comes before any further data: steps, resting heart rate and workouts would be stored without consent that covers them (Art. 9) | fix: a per-kind minimum policy version in code; `daily` and `activity` have none yet, so their routes are **not registered** and their items are dropped; mapping and fixtures stay; a later PR with a privacy version naming them turns them on. D452 says so |
| B1 follow-up 1 | head architect, 22 Dec | Supersedes B1's temporary route removal. | `dailies` and `activities` require listing in `CONNECT_GARMIN_PUSH_TYPES`, a named policy in force and individual consent from 2026-12-23 (D452–D453). The publication PR adds both names. |
| B2 | sec | held rows survive a consent withdrawal and a permission withdrawal for up to 14 days | fix: the consent withdrawal deletes the account's held data rows (not link notices); the permissions write deletes held rows whose kind is no longer covered; a test each |
| B3 | code, sec | garmin-shapes: booleans written as `!x` (recoverable); non-identifier keys (dates) copied and reused in replacement strings | fix: constant booleans; rename every key not matching `^[A-Za-z][A-Za-z0-9_]*$`; tests; runbook names the role to read payloads |
| B4 | code | a deregistration's record id is per Garmin account; a row kept 30 days collides when the account moved to another RYFT account (`id_collision`, 503 for 7 days) | fix: `ApplyDeregistration` deletes its own inbox row; test the move |
| B5 | code | `over_cap` / `id_collision` items in a delivery that also stored something answer 200 and are lost | fix: 503 with `Retry-After` when any item is `over_cap` or `id_collision` (the store is idempotent) |
| B6 | code, sre | `garmin_push_cidrs` without a default blocks every plan from the merge on | keep no default (the head architect's rule); allow an empty list (rule 950 then refuses the prefix); the owner sets it **before** the merge |
| B7 | code | held rows not in the export (Art. 15); 14 days unprocessed retention | D452 note; owner checks the privacy text |
| B8 | sec | Cloud Trace may record the URL with the segment (outside the log sink) | runbook: check Trace after the first test delivery; disable the API or document |
| B9 | sre | `HoldDirect` never sets `last_data_at`: the stale-connection notice fires daily | fix: set `last_data_at` when a row is held |
| B10 | sre | `busy` answers 503 and counts toward the 5xx alert, whose text points at excluded logs | fix: `busy` answers 429 with `Retry-After`; runbook: Garmin's request entries are excluded, read the `connect push` line |
| B11 | sre | rotation cannot see which segment matched | fix: closed attribute `segment=current|previous` on the `connect push` line; runbook: drop PREVIOUS after 24 h without `previous` (7 days if retries reuse the old URL) |
| B12 | sre | runbook gaps: rollback (old image never purges held rows), verification commands, breach trigger and contact | fix |
| B13 | nits | deregistration payloads stored raw (generic hook stores `{}`); store failure not logged; no signal for items without a version; read timeout logged as `bad_body`; 25 s deadline close to Garmin's 30 s with a cold start; edge rules match an exact Host | fix all: `{}`; log the error class; count `unversioned`; reason `timeout`; 20 s; drop the host condition from rules 900–950 (path prefix on every host) |
| B14 | sre | `-target` plan: 4 to add, 2 to change, 0 to destroy | in the PR body and the report |

## Follow-up 2

Changes against the owner's facts (2026-12-22, PR #464)

- F3 keeps our permissions route and reads `userPermissionsChange` with the summary id and change time.
- F7 sends only the six PKCE authorization parameters and removes the scope setting.
- F8 defaults to HTTP Basic and allows form credentials through the api setting.
- F9 finishes DELETE on 2xx or 403, refreshes once on 401 and retries other failures including 404 and 410.
- F10 acknowledges a deregistration after cleanup without writing or emitting anything.
- Point 7 resolves A11. All five endpoints join the credentials as api-only numbered secret pins.
