# P1 · The activities contract: design (platform lead, 2026-12-31)

Binding for the P1 PR (`contract/activities-p1`). Decision files: **D480** (the contract), **D481** (the
recording/GPS access split and the allow-list guard). No migration. Nothing in this PR serves a route.

Base: platform `2cdc0265` (origin/main). The order names `2d7e786c` as the review base; app `2f951c1e`
(#355, #357, #363), pilot README at app `f59864c6`.

## 0. What is served and what is contract

| Part | State after merge |
| --- | --- |
| `docs/API.md` → Activities, the Go types in `internal/model/activity.go`, the pure rules in `internal/activities` | contract, **not served** |
| `GET/PUT/DELETE /v1/activities…`, `/changes`, `/v1/me/activities-export` | **not served**: today's server answers `404` without a `code` (unknown route) |
| Flag keys `activities.manual`, `activities.recording`, `activities.gps.walking`, `activities.gps.running` | open keys in `GET /v1/config` → `flags`; operator rows only; absent = off |
| `flags.AllowListOnly` for the two GPS keys | **live on merge** (admin `PUT /v1/admin/flags/activities.gps.*` with `rollout_pct > 0` → `422`; evaluation ignores rollout) |
| Build floor for `activities.recording` | contract; **P2** serves it |
| Storage, consent gate, change feed, export, erase | **P2** |
| Linking to workouts, rescoring, `scoring` values | **P3** |

## 1. Identity, revision, idempotency

- `id`: a UUID the app picks (v4 or v7, lowercase on output). Identity is **(account, id)**: the same UUID under
  another account is a different, independent activity; nobody ever reads or changes another account's row
  (another account's id answers like an unknown id).
- `revision`: int, server-owned, 1 after the create, +1 per accepted change. The PUT body carries `base_revision`
  (0 = create).
- Content equality ("the same PUT"): every client field of `ActivityPut` except `base_revision` compares equal
  (timestamps to the second, numbers exactly, `pauses` element-wise). `client_updated_at` is part of the content,
  so a retry is the byte-for-byte same body.

### `PUT /v1/activities/{id}` decision table (pure: `activities.DecidePut`)

| Stored | `base_revision` | Content vs stored | Answer | Writes |
| --- | --- | --- | --- | --- |
| nothing | 0 | – | `201 Activity` revision 1 | create |
| nothing | > 0 | – | `409 activity_conflict`, `current: null` | nothing |
| live rev r | 0 | equal | `200 Activity` (rev r, unchanged) — retry of a lost create | nothing |
| live rev r | 0 | different | `409 activity_conflict`, `current` = stored | nothing |
| live rev r | r | equal | `200` unchanged (no-op edit) | nothing |
| live rev r | r | different | `200 Activity` rev r+1 | update |
| live rev r | r−1 | equal | `200` unchanged — retry of a lost update | nothing |
| live rev r | other | – | `409 activity_conflict`, `current` = stored | nothing |
| tombstone | any | – | `410 activity_deleted` (body: error + `deleted_at`) | nothing: **no resurrection** |

Checks before the table, in order: auth (401), App Attest, beta gate, account block, update_required, maintenance
scope `training` (503), body/shape (`422`, closed body: an unknown key such as `route`, `hr_samples`, `splits`,
`ascent_m` is `422`), the field rules (§4, `422`), then **inside the account's transaction**: consent
(`403 consent_required`), capability flag (§2, `403 activities_not_enabled`), the decision table with the
immutable-field rules on update (`input` never changes; on a row whose stored `input` is `gps` the distance pair
never changes, also not from null, `422`), and last, **only when the decision would write**, the consent backstop
(§2.3, `409 activity_predates_consent`). A same-content retry is answered `200` from the table even after a
re-grant (review S3).

### `DELETE /v1/activities/{id}?revision=r` (pure: `activities.DecideDelete`)

| Stored | `revision` | Answer |
| --- | --- | --- |
| live rev r | r | `204`, tombstone at rev r+1 |
| live rev r | other | `409 activity_conflict`, `current` = stored, stays live |
| tombstone | any | `204` (repeat) |
| nothing | any | `204` and a tombstone is written (rev 1), so a PUT that arrives later answers `410` (delete before a late write). At most 1 000 such unknown-id tombstones per account: beyond that the store evicts the **oldest** unknown-id tombstone and writes the new one (never a silent no-op, review S6). |

`revision` missing or not a positive int: `422`. A delete is paused by `maintenance` (scope `training`) like every
write (the item stays queued); it is never gated by consent or flags. Tombstones are kept 90 days (then pruned; the change feed resets cursors older than that).

### Safe next action (the client table; API.md carries it)

| Answer | Class | Client does |
| --- | --- | --- |
| `200`/`201` | done | store `revision`, mark confirmed at that local revision |
| network error, timeout, `5xx`, `429`, `503 maintenance` | transient | keep queued in order; resend the **same body** after `Retry-After`/backoff; never a new id |
| `401` | access | refresh the token, then once more |
| `403 consent_required` | access | stop sending; show consent only if `User.consent.policy_version` ≠ config's version; never auto-resend after a later grant (§2.3) |
| `403 activities_not_enabled` | access | keep the row on the phone (`not available`), no retry until a **fresh** config has the flag on; delete stays possible |
| `403 account_blocked`, `update_required`, `invite_required` | access | as Errors says; keep everything |
| `404` without `code` | not served / not this account's | keep local, send nothing more this launch; never erase the local copy |
| `409 activity_conflict` | conflict | read `current`; if `current` is null → re-read `GET /v1/activities/{id}`; let the user pick or merge; send again with `base_revision = current.revision` |
| `409 activity_predates_consent` | refused for good | mark the row local-only for good; never resend |
| `410 activity_deleted` | gone | drop the local copy (another device deleted it); a user who wants it back creates a **new id** |
| `422` without code | invalid | do not resend unchanged; show the field error |

## 2. Access: four separate things, each checked where it matters

1. **Server availability**: the routes exist. Probe: `GET /v1/activities/changes` → `404` without `code` = not
   served (keep local, send nothing). No config field (avoids a `RemoteConfig` change next to #522).
2. **Account grant**: open flags in `GET /v1/config` → `flags`, absent = off.
3. **Consent**: a consent to a privacy version that **names activity summaries**. **No version does yet**
   (12-17, 12-23, 12-31): every write answers `403 consent_required` until one does. Owner decision (§9).
4. **iOS permission**: location (GPS) is the app's; the server never sees it.

### 2.1 What each capability needs

| Capability | Needs | Never gated by |
| --- | --- | --- |
| Manual entry (Nachtrag), create/update `input: manual` | served ∧ `activities.manual` ∧ consent | – |
| Timer recording, create/update `input: timer` | served ∧ `activities.recording` ∧ consent (∧ build floor, §2.2) | – |
| GPS recording, create/update `input: gps` | served ∧ `activities.recording` ∧ `activities.gps.<sport>` ∧ consent; device: a config answer younger than `ttl_sec` and the location permission | – |
| Start a GPS recording on the phone | the above, and the config fetched within `ttl_sec` (an older cache = GPS off; timer may use the cache) | – |
| Manual sleep | **not part of activities**: no route in P1; reserved key `sleep.manual` (off); a night is never sent under an activity flag | – |
| Read (list, detail, changes) | served | flags, consent |
| Delete | served | flags, consent (deleting one's own data needs neither) |
| Export (`GET /v1/me/activities-export`, P2) | served | flags, consent, beta gate |
| Upload of rows created before upload support (`createdWithUploadSupport != true`) | **never automatic**; the server backstop refuses (§2.3) | – |
| In-flight recording when a grant ends | GPS key off → stop location at once, keep timing; distance becomes `gps_partial` up to that point; timer key off → the recording may finish and save locally; upload follows the write rule (`403 activities_not_enabled` keeps it local) | – |

Flags: `gps.<sport>` exists only for `walking` and `running`. Every other sport with `input: gps` is
`403 activities_not_enabled`. Both GPS keys are **allow-list-only** on the server (D481, served on merge).

### 2.2 The access matrix (first part of the contract)

Builds: **old** = before app #363 (TestFlight 1.1.0 (20261230.083434) and earlier: `activities.recording` = timer
**and** GPS); **timer client** = the first build with #363 (`activities.recording` = timer only, GPS never in
Release); **GPS client** = the C1 build (reads `activities.gps.*`).

| Config the account gets | old build | timer client | GPS client |
| --- | --- | --- | --- |
| nothing (`{}`) | manual local only, no recording | manual local only (no upload: `activities.manual` off), no timer | same |
| `activities.manual` | manual stays local (old build has no upload) | manual entry + upload | same |
| `activities.recording` | **timer and GPS** ← the gap | timer | timer, no GPS |
| `recording` + `gps.walking` + `gps.running` | timer and GPS for every GPS sport ← the gap | timer (ignores gps keys) | timer; GPS for walking and running only |
| `gps.*` without `recording` | nothing | nothing | nothing (GPS needs both) |

**Closing the gap (backward compatibility):** the P2 server evaluates `activities.recording` as **false** for a
request whose `X-RYFT-App-Build` is missing, malformed or below `ACTIVITIES_RECORDING_MIN_BUILD` (env; **unset =
false for everyone**, fail closed). The floor = the first TestFlight build with #363 (owner sets it; decision
need). **Until P2 serves the floor:** `activities.recording` stays off (no row, or `enabled: false`) for every
account; nobody gets timer or GPS from the server. The pilot account gets GPS back after its update by: (1) the
P2 floor deployed, (2) the account on `activities.recording`'s allow-list, (3) the account on the allow-lists of
`activities.gps.walking` and `activities.gps.running` (allow-list-only: no percentage can widen them). Timer
accounts on `activities.recording` by rollout never get GPS: the GPS keys cannot take a rollout.

Validity, expiry, revocation: a grant is "valid" on the phone while the last config answer is younger than
`ttl_sec` (21600). GPS starts need a valid answer; offline beyond `ttl_sec` → no GPS start (timer and manual by the
cached answer). Revocation = the operator removes the account from the allow-list or disables the row; the phone
sees it at the next config fetch (≤ 6 h, or at launch/foreground); the server refuses a GPS create from then on.
Account switch: the config, the queue and every local row are per account; nothing of account A is sent with B's
token; flags are re-read for B before any start.

### 2.3 Consent at the moment of the write (P2, checked inside the transaction)

- No consent, or one to a version that does not name activities: `403 consent_required`; nothing stored.
- `client_created_at` (create) or `client_updated_at` (any PUT) **before** the `granted_at` of the consent in force:
  `409 activity_predates_consent`, nothing stored. This is the server's backstop for "no automatic upload of old
  local rows" and for "a later grant does not replay what was refused during a withdrawal". Clock skew can refuse
  an entry made within minutes of the grant: accepted (it stays on the phone).
- Withdrawal: the app stops recording and sending at once; queued PUTs stay on the phone, unsent; DELETEs are still
  sent. Stored activities are erased with the account's health data after a withdrawal: **P2 serves no activity
  write before that erase exists** (D442/#432, or P2's own erase; review S4).
- The backstop trusts the client's clocks: a hostile client can pick any `client_*` time (it could send anything
  anyway); it stops honest old rows and replays. `client_*` after `now + 5 min` is `422`.

## 3. Shapes (Go: `internal/model/activity.go`)

```go
const (
    FlagActivitiesManual     = "activities.manual"
    FlagActivitiesRecording  = "activities.recording"
    FlagActivitiesGPSWalking = "activities.gps.walking"
    FlagActivitiesGPSRunning = "activities.gps.running"
    ActivitiesContractVersion = "2026-12-31"
)

// ActivityPut is the body of PUT /v1/activities/{id}. Closed: unknown keys are 422.
type ActivityPut struct {
    BaseRevision    *int             `json:"base_revision"`    // required, ≥ 0
    Sport           string           `json:"sport"`            // required, open set, pattern
    Variant         *string          `json:"variant"`          // open set, pattern, null = none
    Input           string           `json:"input"`            // manual | timer | gps (closed on write)
    Format          *string          `json:"format"`           // null | "intervals" (open on read)
    Start           time.Time        `json:"start"`
    End             time.Time        `json:"end"`
    Timezone        string           `json:"timezone"`         // IANA
    ActiveSec       int              `json:"active_sec"`
    Pauses          []ActivityPause  `json:"pauses"`           // null = unknown, [] = none
    DistanceM       *float64         `json:"distance_m"`
    DistanceSource  *string          `json:"distance_source"`  // entered | gps | gps_partial
    RPE             *float64         `json:"rpe"`              // 1–10, 0.5 steps
    Note            *string          `json:"note"`             // ≤ 500 chars, null = none
    ClientCreatedAt time.Time        `json:"client_created_at"`
    ClientUpdatedAt time.Time        `json:"client_updated_at"`
}
type ActivityPause struct { Start, End time.Time } // json start, end

// Activity is what every read answers. A tombstone has id, revision, deleted_at and nothing else (others null).
type Activity struct {
    ID              uuid.UUID        `json:"id"`
    Revision        int              `json:"revision"`
    Sport           *string          `json:"sport"`
    Variant         *string          `json:"variant"`
    Input           *string          `json:"input"`
    Format          *string          `json:"format"`
    Start, End      *time.Time
    Timezone        *string
    ActiveSec       *int
    ElapsedSec      *int             // end − start, server-derived
    Pauses          []ActivityPause  // null = unknown
    DistanceM       *float64
    DistanceSource  *string
    AvgPaceSecPerKm *float64         // derived: only for distance_source entered|gps and distance ≥ 100 m; active_sec / km; null otherwise (never for gps_partial)
    RPE             *float64
    Note            *string
    Days            []ActivityDay    // the local days it touches (server-derived)
    ClientCreatedAt, ClientUpdatedAt *time.Time
    CreatedAt, UpdatedAt *time.Time  // server
    DeletedAt       *time.Time
    Scoring         *ActivityScoring
    Link            *ActivityLink
}
type ActivityDay struct { Day string `json:"day"`; ActiveSec *int `json:"active_sec"` } // null = share unknown
type ActivityScoring struct {
    State        string   `json:"state"`         // open: stored | pending | scored | unscorable
    Reason       *string  `json:"reason"`        // unscorable: no_effort_or_heart_rate
    RPELoad      *int     `json:"rpe_load"`      // Foster: round(active_min × rpe); only when scored
    Strain       *float64 `json:"strain"`        // 0–21, only when scored
    ModelVersion *string  `json:"model_version"`
}
type ActivityLink struct {
    State         string     `json:"state"`          // open: none | suggested | linked | separate
    WorkoutID     *uuid.UUID `json:"workout_id"`
    WorkoutSource *string    `json:"workout_source"` // the workout's `source`, verbatim
}
type ActivityList struct { Activities []Activity `json:"activities"`; NextCursor *string `json:"next_cursor"` }
type ActivityChanges struct { Activities []Activity `json:"activities"`; NextCursor string `json:"next_cursor"`; HasMore bool `json:"has_more"` }
type ActivityConflict struct { Error string; Code string; RequestID *string; Current *Activity } // json error, code, request_id, current
type ActivityGone struct { Error, Code string; RequestID *string; DeletedAt time.Time } // 410
```

`Activity.Scoring` in P2: always `{"state":"stored", others null}` (kept, not part of any score). P3 moves it to
`pending`/`scored`/`unscorable`. `Link` in P2: always `{"state":"none", nulls}`.

## 4. Field rules (pure: `activities.ValidatePut(p, now) []FieldError`)

| Rule | Error field |
| --- | --- |
| `base_revision` present, ≥ 0 | `base_revision` |
| `sport`, `variant` match `^[a-z][a-z0-9_]{0,31}$` | `sport`, `variant` |
| `input` ∈ manual, timer, gps | `input` |
| `format` null or `intervals` (write) | `format` |
| `start < end`; `end − start ≤ 24 h`; `end ≤ now + 5 min`; `start ≥ now − 400 days` | `end`, `start` |
| `timezone` loads (`time.LoadLocation`), not empty | `timezone` |
| `1 ≤ active_sec ≤ elapsed_sec` (elapsed = whole seconds of end − start) | `active_sec` |
| `pauses` ≠ null: each `start < end`, inside `[start, end]`, sorted, non-overlapping, ≤ 200; and `active_sec = elapsed − Σpause` (±1 s) | `pauses` |
| `pauses` = [] means none: then `active_sec = elapsed` (±1 s) | `active_sec` |
| `distance_m` and `distance_source` both null or both set; `0 < distance_m ≤ 1 000 000` | `distance_m` |
| `distance_source`: `entered` only with input manual/timer; `gps`/`gps_partial` only with input gps | `distance_source` |
| `rpe` null or 1–10 in 0.5 steps | `rpe` |
| `note` null or 1–500 characters (runes), no NUL; an empty string is `422` (send null) | `note` |
| `client_created_at ≤ client_updated_at` | `client_updated_at` |
| GPS input only for sports with a GPS key (walking, running) | → `403 activities_not_enabled` (access, not a field error) |

Update-only (in `DecidePut`): `input` differs from stored → `422 input`; stored `distance_source` gps/gps_partial and
the PUT's distance pair differs → `422 distance_m` ("a measured distance cannot be changed").

## 5. Time and days (pure: `activities.Days(start, end, timezone, pauses, activeSec) []ActivityDay`)

- Days are local calendar days in `timezone` (the zone it was recorded in), DST-aware (midnight from the zone
  rules of that date, never `start + 24 h`).
- One local day → `[{day, active_sec}]`.
- Several days: per day, `active_sec` = the part of `[start,end]` on that day minus the pauses on that day, when
  pauses are known (`pauses` ≠ null, `[]` included). Pauses unknown and `active_sec < elapsed` → every day's
  `active_sec` is **null** (share unknown); the days are still listed (the affected days). Pauses unknown and
  `active_sec = elapsed` → as with `[]`.
- A-07: 23:20–00:40 Europe/Berlin, no pause: 2400 + 2400. Pause 23:50–00:10: 1800 + 1800. 3600 active, pauses
  null: null + null. DST: 2026-03-28 23:30 CET → 2026-03-29 03:30 CEST (3 h): 1800 + 9000.
- Moving an activity (a PUT with another start) changes `days`; the rescore covers the union of the old and the new
  days (P3).
- What future recordings need (A2): the pause intervals (`pauses`) for every timer and GPS recording; a manual
  entry sends `[]` when the user enters start and end without a pause, `null` when the user typed a duration
  shorter than the window without saying where the pause was.

## 6. Distance

`distance_source`: `entered` (read off a treadmill/indoor display or typed in; manual and timer only; may be
corrected and cleared, both nulls), `gps` (the whole active time measured), `gps_partial` (a gap of > 10 s without
a fix, or a restored recording; the metres cover only the measured part; never paired with the full duration).
GPS values are set once at create and never change; removing a GPS distance is not possible (delete the
activity). No route, no coordinates, no splits, no laps, no heart-rate series in the contract (summaries only);
goals and laps stay on the phone. `avg_pace_sec_per_km` only for `entered`/`gps` with ≥ 100 m; never for
`gps_partial`, never from a partial distance. B-03: 1800 s, 5000 m entered → 360.0 (6:00 min/km).

## 7. Effort, note, ownership

- `rpe` is the activity's session RPE on the workout scale (1–10, 0.5 steps; `Workout.session_rpe`). The app's
  integer effort 6 is `6` (6.0); a half step (6.5) is kept. A2: `perceivedEffort` becomes a `Double`.
- The activity owns its `rpe` and `note`; only the account's own PUT changes them; nothing else writes them.
- An imported workout's rating stays on the workout (`PUT /v1/workouts/{id}/rpe`, follows the workout to a new
  primary as today). Linked (P3): the visible item shows the activity's `rpe` and `note`; when the activity has
  no `rpe`, the workout's `session_rpe` is shown; neither is overwritten by the other; removing the link keeps
  both. Notes on pure imports (no activity): **not in P1/P2**, decision need.
- Load: Foster `rpe_load` = round(active_min × rpe) only after scoring (P3); nothing is invented: no calories,
  no heart rate, no set volume, no strain from nothing. A time-only `strength` activity has no volume and no
  record (the set volume comes from the session path: 3 × 8 × 60 kg = 1 440 kg on `PUT /v1/sessions/{id}`).

## 8. Late HealthKit, duplicates, linking (P3; the read results are contract)

- Today's workout duplicates (`duplicate_of`, `also_recorded_by`, the 80 % rule) apply among workouts only;
  activities are never a workout, never `duplicate_of`, never in `also_recorded_by`.
- P3 links an activity to one visible workout: same sport family (`running`~`trail_running`~`indoor_running`;
  `walking`~`hiking`; `cycling`~`mountain_biking`~`gravel`~`indoor_cycling`; else exact; the workout's `other`
  matches any), overlap ≥ 80 % of the shorter, exactly one candidate. Then `link.state` `suggested`; the user
  confirms (`linked`) or separates (`separate`, stable across resyncs). Never silent. Two candidates or a sport
  outside the family: no suggestion, `none`.
- Linked: one visible item (the activity; its `id` stays); the workout is hidden from default workout lists
  (`include_hidden=true` shows it with a P3 field). Measured values (hr, kcal, strain) come from the workout;
  the day counts the pair **once** (active minutes are the union; no double energy or load). A-04 isolated
  complete case: 45 active minutes.
- Both orders (activity first, workout later; workout first, activity later) give the same read.
- A workout deleted at the source: the activity stays, `link` back to `none`, `rpe` and `note` kept. The activity
  deleted: the workout is visible again at once.
- Export: activities in their own export (all fields, tombstones not), workouts as today.

## 9. Owner decisions needed (not decided here)

1. A privacy version that names activity summaries (until then every write is `403 consent_required`).
2. The build floor value `ACTIVITIES_RECORDING_MIN_BUILD` (the first TestFlight build with #363).
3. Who is on `activities.recording` / the GPS allow-lists, after P2 (the pilot-flag guard for `beta_flags.py` has no PR).
4. Notes on pure imported workouts.
5. The 400-day back-dating window (proposed).

## 10. The 58 terms (Sportarten.csv) → `sport` / `variant` / search term / deferred

Wave 0 (the app's 23 values): running, trail_running, walking, hiking, cycling, mountain_biking, gravel,
indoor_running, indoor_cycling, rowing, swimming, strength, hiit, yoga, pilates, mobility, climbing, skiing,
ski_touring, football, tennis, padel, other. Wave 1 (new values, the server's workout `activity` names the
import already uses): elliptical, stairs, core, cooldown, xc_skiing, snowboarding, functional_strength.

| # | Term | sport | variant | Kind |
| --- | --- | --- | --- | --- |
| 1 | Laufen | running | – | sport |
| 2 | Gehen | walking | – | sport |
| 3 | Trailrunning | trail_running | – | sport |
| 4 | Wandern | hiking | – | sport |
| 5 | Nordic Walking | walking | nordic_walking | variant |
| 6 | Rucking | walking | rucking | variant |
| 7 | Radfahren | cycling | – | sport |
| 8 | Rennrad | cycling | road | variant |
| 9 | Mountainbike | mountain_biking | – | sport |
| 10 | Gravel | gravel | – | sport |
| 11 | E-Bike | cycling | e_bike | variant |
| 12 | Krafttraining | strength | – | sport (sets: session path) |
| 13 | HIIT | hiit | – | sport |
| 14 | Zirkeltraining | hiit | circuit | variant |
| 15 | Funktionelles Training | functional_strength | – | sport, wave 1 |
| 16 | HYROX | functional_strength | hyrox | variant |
| 17 | Seilspringen | hiit | jump_rope | variant |
| 18 | Laufband | indoor_running | – | sport |
| 19 | Indoor-Rad | indoor_cycling | – | sport |
| 20 | Spinning | indoor_cycling | – | search term |
| 21 | Ruderergometer | rowing | ergometer | variant |
| 22 | Crosstrainer | elliptical | – | sport, wave 1 |
| 23 | Treppensteiger | stairs | – | sport, wave 1 |
| 24 | Laufbandgehen | walking | treadmill | variant |
| 25 | Yoga | yoga | – | sport |
| 26 | Pilates | pilates | – | sport |
| 27 | Mobility | mobility | – | sport |
| 28 | Stretching | mobility | stretching | variant |
| 29 | Core | core | – | sport, wave 1 |
| 30 | Cool-down | cooldown | – | sport, wave 1 |
| 31 | Tanz | dance | – | deferred (reserved value) |
| 32 | Barre | barre | – | deferred |
| 33 | Calisthenics | calisthenics | – | deferred |
| 34 | Fußball | football | – | sport |
| 35 | Tennis | tennis | – | sport |
| 36 | Padel | padel | – | sport (never tennis) |
| 37 | Badminton | badminton | – | deferred |
| 38 | Basketball | basketball | – | deferred |
| 39 | Volleyball | volleyball | – | deferred |
| 40 | Handball | handball | – | deferred |
| 41 | Squash | squash | – | deferred |
| 42 | Tischtennis | table_tennis | – | deferred |
| 43 | Golf | golf | – | deferred |
| 44 | Schwimmen | swimming | – | sport (pool/open unknown: no variant) |
| 45 | Freiwasserschwimmen | swimming | open_water | variant |
| 46 | Rudern | rowing | – | sport (place not from the name) |
| 47 | Kajak | kayaking | – | deferred |
| 48 | Stand-up-Paddling | stand_up_paddling | – | deferred |
| 49 | Klettern | climbing | – | sport |
| 50 | Bouldern | climbing | bouldering | variant |
| 51 | Ski alpin | skiing | – | sport (no GPS start) |
| 52 | Skitour | ski_touring | – | sport (no GPS start) |
| 53 | Langlauf | xc_skiing | – | sport, wave 1 |
| 54 | Snowboard | snowboarding | – | sport, wave 1 |
| 55 | Boxen | boxing | – | deferred |
| 56 | Kickboxen | kickboxing | – | deferred |
| 57 | Kampfsport | martial_arts | – | deferred |
| 58 | Sonstiges | other | – | sport |

Totals: 23 wave-0 sports (rows 1–4, 7, 9, 10, 12, 13, 18, 19, 25–27, 34–36, 44, 46, 49, 51, 52, 58), 7 wave-1
sports (15, 22, 23, 29, 30, 53, 54), 13 variants, 1 search term (20), 14 deferred (reserved values, not offered by
the app until their wave; the server stores any valid value already). Intervals are a `format`, not a sport (an
interval run is `running` + `format: intervals`). Unknown values: the server stores and returns any valid `sport`
and `variant`; the app sends an unknown value back unchanged; scoring treats an unknown sport as `other`.

## 11. Fixtures (`backend/internal/activities/testdata/contract/*.json`) and their runner

One file per case, fixed IDs (`00000000-0000-4000-8000-0000000000xx` style, per case), fixed `now`, account
`a1000000-0000-4000-8000-000000000001` (and `…0002` for the other account). Schema:

```json
{ "case": "A-03", "title": "…", "contract": "2026-12-31", "now": "2026-12-29T09:00:00Z",
  "account": "a1000000-0000-4000-8000-000000000001",
  "flags": { "activities.manual": true }, "consent": "names_activities",
  "given": [ /* Activity, stored before the first step */ ],
  "steps": [ { "label": "…", "account": "…?", "op": "PUT|DELETE|GET|LIST|CHANGES",
               "id": "…", "query": { "revision": "1" }, "body": { /* ActivityPut */ },
               "lost": true,
               "expect": { "status": 201, "code": null, "body": { /* Activity | ActivityConflict | ActivityGone | ActivityList | APIError */ } } } ],
  "then": { "activities": [ /* the live rows a read on another device sees */ ], "tombstones": ["id"],
            "rescore_days": ["2026-12-28"] } }
```

The runner (`internal/activities/fixtures_test.go`) for every file: decodes strictly (unknown keys fail) into the
Go types; runs every step through an in-memory reference store built from `ValidatePut`, `DecidePut`,
`DecideDelete`, `Days` and the access rule `Allowed(input, sport, flags, consent)`; compares status, code and body exactly
(the fixture carries every value; the reference store uses the fixture's `now`, or a step's own `now`, for
`created_at`, `updated_at` and `deleted_at`); then compares `then`. Steps for P3 behaviour (linking) are
`"p3": true` and are decoded and invariant-checked but not executed.

## 12. The pure package `internal/activities` (agreed signatures; tests are written against these)

```go
package activities // imports model, uuid, stdlib only

type FieldError struct{ Field, Message string }

// ValidatePut applies §4 (not the update-only rules). nil = valid.
func ValidatePut(p model.ActivityPut, now time.Time) []FieldError

// Allowed is §2.1's flag rule for a write: manual → activities.manual; timer → activities.recording;
// gps → activities.recording ∧ activities.gps.<sport> (only walking, running). Absent key = off.
func Allowed(input, sport string, flags map[string]bool) bool

// Days is §5. pauses == nil means unknown, a non-nil empty slice means none.
func Days(start, end time.Time, timezone string, pauses []model.ActivityPause, activeSec int) ([]model.ActivityDay, error)

// AvgPace is §6: active_sec / (distance_m / 1000), rounded to 0.1 s, or nil.
func AvgPace(distanceM *float64, source *string, activeSec int) *float64

// Outcome is what a write decides. Activity is the answer body's activity: the stored/new row for 200/201,
// `current` for 409 (nil when nothing is stored), nil otherwise. Write says whether the store changes.
type Outcome struct {
    Status   int
    Code     string // "" or activity_conflict | activity_deleted | the 422 field ("" code, Field set)
    Field    string // for a 422 from the update-only rules
    Activity *model.Activity
    Write    bool
}

// Materialize builds the read of a live row from a valid put (server-derived fields: elapsed_sec, days,
// avg_pace_sec_per_km; scoring {state: stored}; link {state: none}).
func Materialize(id uuid.UUID, p model.ActivityPut, revision int, createdAt, updatedAt time.Time) (model.Activity, error)

// DecidePut is §1's table plus the update-only rules. stored may be a tombstone (DeletedAt set) or nil.
// It assumes ValidatePut passed and access (consent, flags) was checked.
func DecidePut(stored *model.Activity, id uuid.UUID, p model.ActivityPut, now time.Time) Outcome

// DecideDelete is §1's delete table. unknownTombstones is the account's count of tombstones written for
// unknown ids (the 1 000 bound).
func DecideDelete(stored *model.Activity, id uuid.UUID, revision int, now time.Time, unknownTombstones int) Outcome

// SameContent is §1's content equality between a stored live row and a put.
func SameContent(stored model.Activity, p model.ActivityPut) bool
```

A tombstone: `Activity{ID, Revision, DeletedAt}` with every other pointer nil and `Pauses`/`Days` nil.

Cases: A-03, A-04, A-05, A-06, A-07, A-08, A-09, A-10, B-01, B-03, B-04, C-01, C-03, CFG (the five config
examples), NEG (negative: contradictory duration, illegal distance source, version conflicts).
