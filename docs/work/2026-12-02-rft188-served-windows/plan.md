# RFT-188 (platform part): served day windows, the shown target (D352)

Follow-up to #305 (D349, deployed 2026-12-02 as `e894ffc`, migration 0092 applied). One PR, branch
`days/rft188-served-windows`, from `origin/main`. Codex writes the draft; the platform lead reviews and owns it.

| # | Ticket | Acceptance | Owner |
|---|--------|------------|-------|
| 1 | Served day windows to `scoring.DayBoundsIn` / `DayStartIn`; date keys moved on civil UTC dates | One test per fixed route on America/Santiago 2026-09-06 that fails on `main`; the stored paths are left as they are and listed in D352 | Codex → lead |
| 2 | `shown_target_kg` on the session exercise (`PUT /v1/sessions/{id}`), migration 0094, `NextTargetKG` judges a delayed attempt against it | `API.md` changelog with JSON first; the finding's sequence credits both sessions; without the field, today's answer stays the same | Codex → lead |
| 3 | `OPERATIONS.md`: a rollback past #305 or past this PR, and the cutoff | One paragraph; it says what the shown target does and does not make obsolete | Codex → lead |
| 4 | `HRRMean` deleted; the day route serves the SQL mean | No float mean on raw readings is left; the coverage moves to the route test | Codex → lead |

**Out of scope.** RFT-186's files (`internal/ryftage`, `scoring/compute.go`, `sources.go`, `heart_zone.go`, `store/ryft_age.go`,
`store/profile.go`, `cmd/api/age.go`) and every path that writes a stored number (the scoring engine).

**Rules.** No stored number moves, no model version and no rescore.

**On merge.** `deploy.yml`'s migrate job applies 0094 (a nullable column) and the api rolls. Nothing for the user to run.

**Rollback.** Revert the PR. The column can stay (nullable, unread). Once the app sends `shown_target_kg`, a rollback
past this PR answers `400` on `PUT /v1/sessions/{id}`: roll forward (see `OPERATIONS.md`).
