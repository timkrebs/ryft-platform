# P1 activities contract: review log

## 2026-12-31 · build round 1 hand-backs

**backend-engineer** (model, rules, flag guard): `internal/model/activity.go` + 10 schema snapshots;
`internal/activities` (doc.go, activities.go, days.go, smoke_impl_test.go; `time/tzdata`); flags guard for the two
GPS keys + tests; arch_test R4 row; ARCHITECTURE package map row. Signatures as §12. Error codes live in
`activities` (`CodeConflict`, `CodeDeleted`) because `model.Code*` constants must be served and listed in the
closed Errors table. DecideDelete returns the tombstone in `Outcome.Activity`; revision < 1 → 422 `revision`;
`"Local"` timezone refused. Admin route test for a GPS key skipped (Garmin test not table-driven).
Open: `request_id` on ActivityConflict/ActivityGone (`*string`, no omitempty) vs APIError (omitempty).

**test-engineer** (fixtures, runner): 15 fixtures in `backend/internal/activities/testdata/contract/` (A-03 … NEG,
CFG); runner + generator test (`fixtures_gen_test.go`, computes days/pace independently, `-update`); unit tests
days/validate/decide/allowed. All green, `-race -count=10` green, mutation check bites. No implementation bugs.
Gaps filled (lead decisions below): consent per step; 422 bodies compared by field only; error texts are the
runner's; LIST = inclusive local days by `days`; no GET-of-tombstone and no CHANGES fixture; predates check on
`client_created_at` for base 0; P3 reads don't bump revision; `Allowed` without consent (§12).

### Lead decisions on the gaps
- GET `/v1/activities/{id}` on a tombstone → `410 activity_deleted` with `deleted_at` (same as PUT). Fixture step added.
- CHANGES: documented in API.md with typed examples; not executed by the runner (cursor semantics are P2's).
- Error message texts: the contract fixes only status + `code`; texts are informative (P2 may differ). Said in API.md.
- `request_id`: align with APIError (string, omitempty).
- Predates check: `client_created_at` on create, `client_updated_at` on every PUT (design §2.3) — runner to check both.
