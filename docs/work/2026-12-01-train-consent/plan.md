# Train writes: the consent gate (D338)

Found by a Codex review of the app's #171. Verified on `origin/main` b30d29a: `backend/cmd/api/train.go` has no
`gate.Consent`; only `POST /v1/train/import` (`importGates`, D140), the recovery writes (D300) and nutrition's writes
check consent. A phone whose local gate lags a withdrawal on another device can still store sessions.

## Rule (D338)
Every Train `POST`/`PUT`/`PATCH` stores the user's training data and needs a current consent, with `CONSENT_ENFORCE=warn`
acting as `on` (as `importGates`, `recoveryBeta`, nutrition). The gate runs before the body is read. Every Train
`DELETE` stays open: deleting or archiving one's own data needs no consent (nutrition's method rule; the app's ADR 0008
`.erasure`; `DELETE /v1/me/consent` deletes nothing). Reads stay open ("Reads keep working").

| Route | Gate |
|---|---|
| `POST /v1/exercises` | consent |
| `PATCH /v1/exercises/{id}` | consent |
| `PUT /v1/plans/{id}` | consent |
| `POST /v1/plans/{id}/enroll` | consent |
| `PUT /v1/sessions/{id}` | consent |
| `POST /v1/sessions/{id}/complete` | consent |
| `DELETE /v1/exercises/{id}`, `/v1/plans/{id}`, `/v1/plans/enrollment`, `/v1/sessions/{id}` | open |

## Tickets
1. **backend-engineer**: a `trainConsent` wrapper, the six routes wrapped in `main.go`, one test per route (403
   `consent_required` without consent, body not needed; 2xx/normal path with consent; `warn` acts as `on`) and one
   test that the four DELETEs work without consent.
2. **api-contract-owner**: `docs/API.md`: the six routes in the `consent_required` rows, the DELETEs named as open, a
   changelog entry; `make check-swift`.
3. **lead**: D338, STATUS.

## Risk / rollback
An app build that sends Train writes without consent now gets 403; the app holds the op (TrainSyncService: every 403
holds; APIClient maps `consent_required` to the consent screen). No migration, no flag. Rollback: revert the PR.
Residual: the window between the gate and the commit (D300's in-transaction re-check) is not closed here.

## On merge
`deploy.yml` rolls `api` only; no migration, no site change. Nothing for the user to run.
