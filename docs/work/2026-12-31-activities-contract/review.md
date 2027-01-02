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

## 2026-12-31 · verify round 1 (on 0bbba1ee)

### code-reviewer
- **B1 blocker** `days.go:36-39`: `Days` never ends where midnight does not exist (DST at 00:00: America/Havana,
  America/Santiago, Asia/Beirut, Africa/Cairo); `time.Date(…,0,0,0,0,loc)` gives 23:00 of the previous day. Havana
  2026-03-08 10:00–11:00 hangs Materialize/DecidePut. Oracle `gDays` has the same bug.
- **S1** `activities.go:261`: a GPS distance can be added on update when the stored distance is null (C-01 row + PUT
  5000 m gps → 200). Expected 422 `distance_m` whenever stored input is gps and the pair differs.
- **S2** `activities.go:135`: missing/null client timestamps decode to zero time and pass; P2 would answer
  `activity_predates_consent` (refused for good). Expected 422.
- **S3** predates check before the idempotency table: lost create → withdrawal → re-grant → retry gets 409 for good
  though the row is stored. Expected 200 for the same content.
- N: pace rounding (`math.Round(a*10000/d)/10`); API.md:4903 `request_id: null` claim; API.md:5399 C-03 step cite;
  API.md:5401 "a case for each rule" (no >200 pauses, `id` key, missing timestamps); API.md:5306 `[]` vs nil list
  (P2 must initialise); sub-second start/end → off-by-one elapsed; after the 90-day prune a base-0 PUT recreates.

### security-privacy-reviewer
- **S4** withdrawal leaves activities stored until D442 merges (Art. 7(3), 17(1)(b)): make erase a P2 precondition.
- **S5** the interim "`activities.recording` off" is procedure only; an admin PUT or `beta_flags.py` run gives
  TestFlight 1.1.0 GPS; production rows unread.
- **S6** past 1 000 unknown-id tombstones a delete answers 204 and writes nothing; an overtaking delete can then lose.
- **S7** = S3.
- N: future `client_*` timestamps bypass the backstop (acceptable, say so); notes may be special-category data
  (name them in the future consent); the app's main export must call the activities export.
- Classes: 1 covered (gaps S3/S4), 2 gap S3, 3 covered, 4 n/a, 5 covered, 6 covered but S6 + prune, 7 covered but
  S5, 8 covered, 9 covered.

### Lead decisions
- B1, S1, S2, S3/S7, pace, sub-second (refuse sub-second start/end/pauses), future `client_*` (≤ now + 5 min): fix now.
- S3: the consent backstop applies only when the decision would write (`Outcome.Write`); a same-content retry is 200.
- S6: no silent no-op: beyond 1 000 the oldest unknown-id tombstone is evicted and the new one written (DecideDelete
  always writes for an unknown id).
- S4: P2 serves no activity write before withdrawal erases activities (D442 or P2's own erase). Doc + D480.
- S5: owner decision (enforce now with an admin guard, or keep the procedure); the pre-merge read is
  `GET /v1/admin/flags` (owner). Not enforced in this PR: it would change a production grant.
- Prune: documented (ids are never reused; a create after 90 days is a new activity).
- Notes as special-category data: added to the owner's privacy decision item.

## 2026-12-31 · re-verify (code-reviewer, at 8097202f)
B1, S1, S2, S3, nits 5–11, S4, S6 fixed; `gDays` independent (second-by-second); the Days loop is bounded
(`maxDays`, `firstInstant` ≤ 4 passes). Two doc gaps, fixed by the lead in the final commit: an evicted or pruned
tombstone lets a late PUT create again (now said, API.md DELETE table); a future `client_created_at` fails on its
own field (rules table). The security reviewer's S5 stays an owner decision.
