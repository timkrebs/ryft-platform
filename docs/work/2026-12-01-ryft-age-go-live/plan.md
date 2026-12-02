# RFT-141 RYFT Age go-live (2026-12-01, D337)

The owner, the only tester, wants RYFT Age on for every account now. Legal does not block (conservative wording).

| # | Ticket | Owner | Acceptance | Needs the owner |
|---|---|---|---|---|
| 1 | Privacy 2026-12-01 names RYFT Age | platform-lead (text from privacy-note.md) | page published; list, config.env, compose; `NamesRyftAge` and `NamesProfileBody` hold it; `check_privacy_versions.sh` and CI green | smoke consent forward, then merge |
| 2 | Rescore every account | owner (no runner in the session) | `rescore done`, `failed` 0, `model_version` 2026.11.3 | the job in OPERATIONS.md → Rescoring → Every account on GCP, after his consent |
| 3 | `age.enabled` to 100 % | owner (admin key in Secret Manager) | `GET /v1/admin/flags` shows enabled, 100 | the `adm` PUT |
| 4 | `limited` threshold on the owner's data | scoring-scientist (read-only) | aggregates for 90 days; keep/change verdict | run the SQL in `threshold.md` |

Risks: the version bump asks every user to consent again (expected); a merge between the smoke consent and this
merge fails its smoke and rolls back (OPERATIONS.md → Forward). Rollback: never a revert of this PR (the version list
is append-only, and emptying both gate lists would make the sweep strip every account's keys). Roll the traffic back
(OPERATIONS.md → Deploy, roll back, rotate), run `consent_smoke_account.sql` with 2026-11-28 (Back), turn `age.enabled`
off if it was on, and fix forward with a new version.
