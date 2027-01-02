## D480 — The activities contract: manual entries and recordings as account-bound summaries (2026-12-31, proposed)

**What.** `docs/API.md` → Activities defines self-recorded and manually added activities apart from imported
workouts: `PUT`, `GET`, `DELETE /v1/activities/{id}`, `GET /v1/activities?from&to`, `GET /v1/activities/changes`
and `GET /v1/me/activities-export`. Contract only: nothing is served; today's server answers `404` without a
`code`. The Go types are `internal/model/activity.go`; the rules are the pure package `internal/activities`; the
fixtures are `backend/internal/activities/testdata/contract/` (A-03 … C-03, CFG, NEG). P2 stores and serves it
(with its own migration), P3 links activities to workouts and rescores. Plan, design and review are in
`docs/work/2026-12-31-activities-contract/`.

1. **Identity.** The app picks the UUID. Identity is (account, id): another account's identical UUID is another
   activity, and nobody reads or changes another account's row.
2. **Versioning.** `revision` is the server's; a `PUT` carries `base_revision` (0 creates). A retry of the same body
   after a lost answer gets the stored row back, unchanged (create and update), so no second row and no second
   score. A different body at a stale or zero base revision is `409 activity_conflict` with `current`. A tombstone
   answers `410 activity_deleted` to `PUT` and `GET`, so a late write never brings a deleted activity back. `DELETE`
   is conditional on `revision`, idempotent, and always writes a tombstone for an unknown id, so a delete that
   overtakes its create still wins. Beyond 1 000 such tombstones the store evicts the oldest one; it never answers
   `204` without writing. Tombstones stay 90 days; ids are never reused.
3. **Summaries only.** The body is closed: `route`, `hr_samples`, `splits`, ascent and descent are refused with
   `422`, so no coordinates, routes, heart-rate series or device state can be stored. Goals and laps stay on the phone.
4. **Separate dimensions.** `sport` and `variant` are open sets (stored and returned verbatim; scoring reads an
   unknown sport as `other`). `input` (`manual`, `timer`, `gps`) is closed and immutable. Intervals are a `format`,
   not a sport. The 58 prototype terms map to 23 existing and 7 new sports, 13 variants, 1 search term and 14
   deferred, reserved values. Strength with sets stays in the session path; HealthKit stays in sync.
5. **Time.** `start`, `end`, `timezone` (IANA), `active_sec` and `pauses` (`null` unknown, `[]` none). The server
   derives `elapsed_sec` and `days` in the recording's zone, DST-aware. When the pauses are unknown and the activity
   was paused, the share per day stays unknown (`null`); nothing is spread evenly.
6. **Distance.** `distance_source` is `entered` (manual and timer only; can be corrected or cleared), `gps` or
   `gps_partial` (GPS input only; set once, never changed). The derived pace exists only for `entered` and `gps`;
   a partial measurement never gets a whole-session rate.
7. **Effort and notes.** `rpe` uses the workout scale (1–10 in 0.5 steps): the app's integer effort maps to it
   unchanged, and 6.5 is kept. The activity owns its `rpe` and `note`. An imported workout's rating stays on the
   workout. Nothing is invented: no calories, heart rate, set volume or load before the server scores it.
   `scoring.state` reads `stored` until P3.
8. **Consent.** Every write needs a consent to a policy version that names activity summaries. No version does yet
   (12-17, 12-23, 12-31), so P2 will answer `403 consent_required` until the owner publishes one. A write whose
   `client_created_at` (create) or `client_updated_at` (any put) is before the grant in force is
   `409 activity_predates_consent`: the server backstop against uploading old local rows or replaying edits held
   back during a withdrawal. It applies only when the write would change something, so a retry of a stored body
   still gets `200` after a re-grant. Reads, deletes and the export never need consent or a flag. **P2 serves no
   activity write before a withdrawal erases the account's activities** (D442/#432, or P2's own erase).
9. **Manual sleep is not an activity.** It is not part of this contract and never travels under an activity flag.

**Why.** The app's draft (`ActivitiesAPI.swift`) assumed a whole-document `PUT` with client timestamps, integer
effort, a route on the detail and `404` on a repeated delete. Each of those would lose a case in the shared
acceptance tests: a lost answer, a late write after a delete, half-step RPE, partial GPS, the midnight split. The
mapping for A2 is in API.md → Activities → Mapping from the app draft.

**Owner decisions still open.** The privacy version that names activity summaries (its text should also name the
free-text notes, which can hold health details, the time zone and the GPS-derived distance); notes on pure
imported workouts; the 400-day back-dating window (proposed).

**Rollback.** Revert the PR: docs and pure code only, no route and no data.
