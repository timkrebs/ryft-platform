# Review: D338 Train consent gate

## code-reviewer (no blockers)
- S1 `trainConsent` copies `recoveryConsent` and borrows `recoveryBeta()`: Train's rule silently follows recovery's. → neutral helper. **Fix.**
- S2 `train_import_harness_test.go:113-126` registers the six writes without the gate. → wrap them. **Fix.**
- N3 `train_changes_test.go:144` comment wrong (400, not 500). **Fix.**
- N4 DELETE test checks 204 only, not that rows are gone/archived. **Fix.**
- N5 no `CONSENT_ENFORCE=off` case. **Fix.**
- N6 a malformed path UUID now gets 403 before 400 without consent; API.md silent. **Doc.**

## security-privacy-reviewer (no blockers)
- S1 `PUT /v1/sessions/{id}` with `status: discarded` and `PATCH /v1/exercises/{id}` `archived:true` are refused after a withdrawal; DELETE still erases. Write it down in D338/API.md. **Doc.** (The app already holds PUTs at its own gate and erases via DELETE, ADR 0008.)
- S2 duplicate wrapper (same as code S1). **Fix.**
- S3 no `off` test (same as code N5). **Fix.**
- Race gate→commit (≤ 15 s read timeout) acceptable; note that a session past the gate can still be scored after the withdrawal (scoring doesn't check consent). **Doc in D338.**
- Follow-ups (not in this PR): `PUT /v1/journal/{day}`, `PATCH`/`POST /v1/behaviors`, `PATCH /v1/me` fields beyond sex/weight (`max_hr`, `sleep_base_min`, `birth_year`), `POST /v1/recompute` after withdrawal; `DELETE /v1/sessions/{id}` rescores its days (erasure side effect, acceptable, write down).
- No privacy-policy or DPA change.

## Re-verify
Lead, after the fixes: one shared `writeConsent`/`writeConsentBeta` in recovery.go for recovery and Train (code S1,
security S2); the bench registers its Train writes through the gate (S2), and every bench user that writes Train data
is consented (the only unconsented ones call the import); comment fixed (N3); DELETE test checks the rows (N4); an
`off` case (N5/S3); API.md and D338 carry the order, discard/archive, scoring and follow-up notes (N6, S1). `go vet`,
`go test ./...`, `make lint`, `make cloudrun-check` green locally; the Postgres-backed tests first run in CI.
