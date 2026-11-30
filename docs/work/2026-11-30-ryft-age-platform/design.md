# RFT-141 · RYFT Age on the platform: the weekly rows, the route, the gates (T1, 2026-11-30)

Owner: platform-architect. Covers T1 of `plan.md`. The numbers, the window rules, the confidence table and
the what-if belong to the scoring-scientist (D333–D335); this note decides only what is stored, where it is
written, the gates, consent, erasure, merge, export and rollback. The decision is **D336** in
`docs/DECISIONS.md` (the authority; this note is its reasoning). Numbers used: D336, migrations **0083** (the
table), **0084** (the flag) and **0085** (the column grant for the strip, from the contract review, S-B2).
Revised after the contract review of 2026-11-30 (`review.md`; the lead's resolutions are folded in below).

Read for this: `plan.md` (this folder), `../2026-11-18-ryft-age/science-and-data.md` §4–8,
`../2026-11-18-ryft-age/plan.md`, D298, D300, D306, D311, D315, D316, D319, D330, D331, D332; the code of
migration 0081/0082, `store/status.go`, `store/merge.go`, `store/store.go` (`eraseUser`, `UpdateUserAt`,
`UpsertDailyScore`), `store/beta.go` (the consent store), `store/locks.go`, `cmd/api/status.go`, `cmd/api/beta.go`
(the beta gate), `cmd/api/tick.go`, `internal/flags`, `internal/db/roles_test.go`, privacy 2026-11-28.

## 1. Problem

`GET /v1/age` returns an age in years from 91 days of habits and fitness, a range, a confidence, the years per
input, a what-if and a weekly history. The product is decided (brief). Open for the platform:

- where the weekly values live and who writes them, without a new service and without an event;
- the gates and their order (flag, beta gate, consent naming RYFT Age, the age rule, locked);
- what happens to stored weeks on a withdrawal, the flag going off, a profile change, a merge, a rescore or a
  model change;
- whether the new per-day heart-zone values are stored for everyone or only under a naming consent, and how they
  are erased;
- what must never leave the database, and which lines the January privacy version needs.

## 2. Constraints

- **Cost:** the beta budget. No new Cloud Run service, no new topic, no new scheduler job. One more step in
  the api's existing 15-minute tick is the most the design may add (D219).
- **One operator.** Every new path needs a runbook line and must be visible in an existing signal.
- **GDPR Art. 9.** The age, its parts and the weekly rows are health data derived from health data. Nothing is
  computed or stored before a consent to a version that names RYFT Age (the D332 pattern). Nothing is computed,
  stored or returned for a date D unless `year(D) − birth_year ≥ 19` (section 7). Data the user cannot see or
  export must not pile up (D332's blocker).
- **The persisted-write rule** (D311 round 2): whatever is persisted is rechecked under `lockApply` against the
  admitting grant; a read-only computation in flight may finish.
- **Roles:** only `ryft_api` reads `recovery_checkins` (D293, roles_test: "no other service reads a check-in"),
  and the age needs check-in nights (estimated sleep).
- **Reads never compute 91 days of raw samples.** The inputs are stored day rows (`daily_scores`, the
  check-ins), one VO₂ max reading per week and the profile.
- **Nothing depends on RYFT Plus.** The route reads no entitlement.

## 3. Options for the writer

| | A. API on read, write-through | B. Scoring, after a day is scored | C. A tick computes the closed week |
|---|---|---|---|
| Inputs | all present: the api reads check-ins, the profile, flags, consent | no grant on `recovery_checkins` (D293); a new grant breaks the check-in's isolation | the api's tick has the grants |
| Unit of work | one account, the weeks that are due | a day pass, but a day sits in 13 weekly windows: a rescore of a year writes about 13 × 365 week rows | every eligible account each Monday, inside the tick's 45 s budget (D219) |
| Gates | one place, the request that already checks flag, consent, age | flag, consent and birth year checked in a second service | as A, but for accounts that never open the screen |
| Data minimisation | rows only for accounts that open RYFT Age | rows for every consenting account | rows for every eligible account |
| Moving parts | none new | none new, more coupling | a batch inside a tick that grows with the user count |
| Latency | the first read backfills about 12 weeks (milliseconds of arithmetic over ≤ 174 day rows) | none on read | none on read |

**Choice: A.** It is the only option with every input already granted, it keeps the gates in one handler,
and it computes nothing for accounts that never look. Its cost (a write on a `GET`) is bounded: an
idempotent upsert of the weeks whose inputs changed, under the account's lock with a short wait, skipped
when the lock is busy. B is rejected for the grant and the write amplification, C for the tick budget and
for computing what nobody asked for. **No event:** nothing consumes the rows, so there is no outbox row and
no topic (D101 does not apply; D100's idempotency is kept by the upsert).

## 4. The table (migration 0083)

### What a row is

One row per account and **closed week**: the result the model gives for the window that ends on the
week's last day. Only results with an age are stored (`ok`, `preliminary`); `locked` and `unavailable` are
never stored. The headline is live (D335: the window ending yesterday), computed on read from the same day
rows and never stored; so is locked progress.

**The week for storage:** seven local calendar days (the dates of `daily_scores.day`, already in the
account's time zone) identified by their **last day**, `week_end`. v1 uses the ISO week (Monday to Sunday),
so `week_end` is a Sunday; the table does not enforce the weekday, and each row records its own window
(`window_from` … `week_end`). The scientist's rules (valid week, 5-week full, the 91-day window, D333) can
change without a migration. A time zone change moves no date.

### SQL

```sql
-- RYFT Age: one row per account and closed week (docs/DECISIONS.md D336; docs/API.md → RYFT Age).
-- Derived from stored rows by the api on GET /v1/age and read by it alone. No row under 18 (the CHECKs;
-- the code's rule keeps a year's margin, year(week_end) - birth_year >= 19) and none without a current consent
-- that names RYFT Age (the api's write under lockApply, the withdrawal, the tick's sweep). Account deletion
-- erases the rows; the cascade is the safety net.
--
-- Additive. Rollback re-pins the previous api image and leaves the table in place (the rows are derived:
-- `DELETE FROM ryft_age_weeks` is always safe, OPERATIONS → RYFT Age).
-- The migrator runs this in a transaction. Bound the wait for the foreign key's lock on users (D116).
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS ryft_age_weeks (
    user_id           uuid             NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    week_end          date             NOT NULL,  -- the week's last local day (v1: the ISO Sunday)
    window_from       date             NOT NULL,  -- the window computed over: window_from … week_end
    status            text             NOT NULL CHECK (status IN ('ok', 'preliminary')),
    chronological_age smallint         NOT NULL CHECK (chronological_age >= 18),
    age               double precision NOT NULL CHECK (age >= 18),
    delta             double precision NOT NULL,  -- the sum of the components' years, unrounded
    interval_low      double precision,
    interval_high     double precision,
    confidence        text             NOT NULL,  -- D335's values; open here on purpose
    valid_weeks       smallint         NOT NULL CHECK (valid_weeks >= 0),
    components        jsonb            NOT NULL,  -- per input: input, value, unit, years, state, quality, source, needs
    model_version     text             NOT NULL,
    inputs_digest     bytea            NOT NULL,  -- SHA-256 of the week's gated day values and VO2 max reading; no profile field
    computed_at       timestamptz      NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, week_end),
    CHECK (window_from <= week_end),
    CHECK ((interval_low IS NULL) = (interval_high IS NULL))
);

GRANT SELECT, INSERT, UPDATE, DELETE ON ryft_age_weeks TO ryft_api;

DROP POLICY IF EXISTS ryft_age_weeks_services ON ryft_age_weeks;
CREATE POLICY ryft_age_weeks_services ON ryft_age_weeks TO ryft_api USING (true) WITH CHECK (true);

-- Supabase only, as in 0064 and 0082: RLS on, nothing for the Data API roles.
DO $$
BEGIN
    IF to_regprocedure('auth.uid()') IS NULL
       OR NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN
        RETURN;
    END IF;
    ALTER TABLE ryft_age_weeks ENABLE ROW LEVEL SECURITY;
    REVOKE ALL ON ryft_age_weeks FROM anon, authenticated, service_role;
END $$;
```

Why these columns:

- **Unrounded doubles** for `age`, `delta` and the interval: the vectors are pinned to ±0.005 and the
  components must sum to the delta (D298's rule: compute on unrounded parts, round on output). The API rounds.
- **`components` as jsonb:** Go owns the shape (a typed struct, validated before the write). Bounded: six inputs.
- **`chronological_age >= 18` and `age >= 18`:** "nothing stored under 18" becomes a database fact that no code
  path can break. The code's rule (`year(week_end) − birth_year ≥ 19`, section 7) is stricter by a year, so a
  stored `chronological_age` is at least 19; the CHECKs stay at the legal line rather than at the code's margin,
  so a later change of the margin needs no migration. The formula's floor (age ≥ 18) makes the second CHECK hold
  for every valid result.
- **`inputs_digest`:** SHA-256 over the canonical input vector of the week after every gate: each day's steps,
  resting heart rate, sleep minutes and source, heart-zone values, sleep start and end, which nights are check-in
  nights, and the VO₂ max reading used. **No profile field** (lead, review S-S1): sex, weight and birth year take
  few values, so with the day values known a digest over them could be guessed back, and a clear (D316) must not
  survive even as a hash. Profile changes reach the rows by other means (section 6): a `PATCH /v1/me` that changes
  `sex`, `weight_kg` or `birth_year` deletes all the account's weeks, and a week is also due when its fitness
  component, recomputed from the current profile, differs from the stored one (a HealthKit weight or
  `sync.fitness_types` that changed without a `PATCH`). The digest decides staleness without timestamps, so a
  scoring commit racing the read cannot be missed. Not returned: a one-way check value with no data of its own.
- **`model_version`:** the model the row was computed with (`GET /v1/model`). Compared by **equality**, so a
  rollback to an older model recomputes too.
- **No sex, no weight, no birth year copied into the row or hashed into the digest.** A clear of sex or weight
  (D316) must not survive in another table. The fitness years and `expected` derived from them are in
  `components`, which is why a change of either deletes the weeks at once.
- **Not stored:** `options[]` and `trend` (pure functions of the live window), `history[]` (the rows themselves),
  locked progress and the headline (live).

### Grants, RLS, deletion, merge, export

- **Grants:** `ryft_api` only, CRUD. `ryft_scoring`, `ryft_ingest`, `ryft_notify`: nothing. `roles_test.go`
  gains the table in `betaTables` and `"ryft_age_weeks": crud` for `ryft_api`.
- **RLS:** on in Supabase, one policy for `ryft_api`, nothing for the Data API roles (0064, 0082).
- **Deletion:** `eraseUser` gains `DELETE FROM ryft_age_weeks WHERE user_id=$1` (next to
  `deleteStatusPeriods`), the foreign key cascades as the safety net, and D330's catalog test finds the anchored
  `user_id` with no list entry. `delete_test.go` seeds a row and expects 0 after `DeleteUser`.
- **Merge:** `from`'s rows are **dropped, never moved** (`MergeTable{Table: "ryft_age_weeks", Dropped: n,
  Rule: "derived: recomputed for the kept account"}`). They are a function of `from`'s data, which the merge
  moves and the caller rescores; `to`'s rows become stale through their digest once that rescore lands and are
  recomputed on `to`'s next read. No consent question arises (contrast D332, which moves user input).
- **Export (Art. 15/20):** the app's export reads `GET /v1/age`. `history[]` lists **every** stored row (at
  most 52, section 6) with every stored value except `inputs_digest`: `week_end`, `window_from`, `status`, `age`,
  `chronological_age`, `delta`, the interval, `confidence`, `valid_weeks`, `components`, `model_version`,
  `computed_at`. The exact JSON is the api-contract-owner's; the rule is "no stored value outside the response".
  The per-day heart-zone values reach the export through the day routes' typed fields (section 8). **While the
  flag is off for the account** the rows are not readable in the app; the operator answers a request with one
  SQL in OPERATIONS → RYFT Age that returns that account's rows in the `history` shape (PR B; lead, review S-S3):

  ```sql
  -- RYFT Age export for one account (Art. 15), the history shape of docs/API.md; run as the owner.
  SELECT week_end, window_from, status, round(age::numeric, 1) AS age, chronological_age,
         round(delta::numeric, 1) AS delta, round(interval_low::numeric, 1) AS interval_low,
         round(interval_high::numeric, 1) AS interval_high, confidence, valid_weeks, components,
         model_version, computed_at
  FROM ryft_age_weeks WHERE user_id = $1 ORDER BY week_end DESC;
  ```

  (PR B aligns the column names with `RyftAgeWeek` in `docs/API.md` and pins the SQL with a test; the digest is
  never selected. `components` comes out as stored, with unrounded years: for a request that is the fuller answer,
  and the app's tenths are only their presentation.)

### Migration 0085: the column grant for the strip

```sql
-- RYFT Age (D336): the api strips the per-day heart-zone keys from daily_scores.details at a withdrawal,
-- at a birth-year change and in its tick's sweep. A column grant: the api may change details and no other
-- column of daily_scores. Additive; a revert leaves the grant unused.
SET LOCAL lock_timeout = '5s';
GRANT UPDATE (details) ON daily_scores TO ryft_api;
```

The RLS policy `daily_scores_services` (0009) already admits `ryft_api` for every command, so no policy
changes. `roles_test.go`: `ryft_api`'s table-level set on `daily_scores` stays `SELECT, DELETE`; the column
cases gain `{"ryft_api", "daily_scores", "details", "UPDATE", true}` and keep `coverage` (and every other
column) `UPDATE` false.

## 5. The flag (migration 0084)

```sql
-- RYFT Age (D336): GET /v1/age and every read and write of ryft_age_weeks.
-- Ships dark: enabled at 0 % with an empty allow-list. Preserve later operator changes.
INSERT INTO feature_flags (key, enabled, rollout_pct) VALUES ('age.enabled', true, 0)
ON CONFLICT (key) DO NOTHING;
```

`model.FlagRyftAge = "age.enabled"`, evaluated with `flags.On` like `today.recommendation`. `GET /v1/config`
lists it with no further code. The flag governs RYFT Age only, never the per-day heart-zone values (section 8).

## 6. Where and when a row is written, and what a read does

```mermaid
flowchart LR
  app[App] -->|GET /v1/age| api[api: gates]
  api -->|one REPEATABLE READ snapshot| pg[(Postgres)]
  pg -->|daily_scores, recovery_checkins,<br/>VO2 per week, users, ryft_age_weeks| api
  api -->|due weeks only:<br/>upsert under lockApply| pg
  api -->|200 JSON| app
  scoring[scoring pass] -->|daily_scores incl. the heart-zone keys<br/>naming grant + adult by the day's year| pg
  tick[api tick, 15 min] -->|sweep: delete rows, strip day keys<br/>no naming grant, no birth year, under the rule| pg
  consent[DELETE /v1/me/consent] -->|same transaction:<br/>delete rows, strip day keys| pg
  patch[PATCH /v1/me sex, weight, birth year] -->|same transaction:<br/>delete rows; birth year: strip failing days| pg
```

### The read (after the gates of section 7)

1. **One snapshot** (a `REPEATABLE READ READ ONLY` transaction, so every input is from one moment): the stored
   rows; the day rows from the oldest considered window's first day to yesterday (`steps`, `rhr`,
   `sleep_actual_min`, `sleep_start`, `sleep_end`, the two heart-zone keys from `details`, never the whole
   `details`); the check-in nights in that range (only while `recovery.checkin` is on for the account, D299's
   kill switch); the newest plausible VO₂ max reading in each window (one statement in the shape of
   `store.LatestSamplePerDay`, only under a `NamesProfileBody` consent, D311); sex and weight as `GET /v1/me`
   resolves them (D306: the HealthKit weight only with `sync.fitness_types` and a naming consent). Bounded: at most
   454 days (the oldest of 52 weeks' 91-day window to yesterday, `6 + 51 × 7 + 91`), four statements, two numeric
   columns per input; no raw heart rate.
2. **The weeks considered:** every closed week from `oldest` to the last closed week, where `oldest` is the
   older of the oldest stored row and the last closed week minus 11 weeks (the backfill: twelve closed weeks on
   the first read; history then grows forward). Weeks with `year(week_end) − birth_year < 19` are skipped.
3. **Due weeks:** no row; or `model_version` ≠ the current model; or `inputs_digest` ≠ the digest of the week's
   inputs now; or the stored fitness component ≠ the one recomputed from the current profile (cheap: arithmetic
   per week, no bootstrap). Only due weeks run the model and its bootstrap. In the steady state nothing is due and
   the read is the four statements plus arithmetic.
4. **The bootstrap is deterministic:** seeded as D335, FNV-64a over the account id's 16 bytes, the bytes
   `ryft-age` and `week_end` as `YYYY-MM-DD` (the headline's seed uses E = yesterday), so the same inputs give the
   same interval and a repeated computation writes nothing (D100's spirit for a non-event write). A model change
   recomputes a row through the version rule, not through the seed.
5. **The write, only if something is due** (a separate `READ COMMITTED` transaction):
   `SET LOCAL lock_timeout = '500ms'`, then `lockApply` (advisory class 7419005; advisory waits obey
   `lock_timeout`). Under the lock: the current consent is the **same grant** the request was admitted under
   (`sameGrant`, D319) and its version is in `NamesRyftAge`; `users.birth_year` is the one computed with. Then
   upsert the due weeks that have an age (`ON CONFLICT (user_id, week_end) DO UPDATE … WHERE` the digest, the
   version or the components differ), delete the considered weeks that now have no age (the data behind them was
   deleted, so a stored age would contradict the stored data), and delete rows older than the newest 52 closed
   weeks.
6. **The response** is built from the computed weeks and the live headline, whether or not the write happened
   (the in-flight rule). The headline (E = yesterday), `options[]` and `trend` come from the same snapshot and are
   never stored.

**Not saved, still 200:** the lock was not granted within 500 ms (a sync applying), the grant changed, the
birth year changed, or the write failed. Each logs one fixed line, `ryft age weeks not saved`, with `reason`
`busy`, `consent_changed`, `birth_year_changed` or `error` (the last at `ERROR`); the next read saves them. Any
failure of the input reads is a `503` with `Retry-After` (an age computed with a missing input would show
wrong years), and nothing is written.

### Idempotency and concurrency

No event, so no handler. The write is an upsert keyed `(user_id, week_end)`, deterministic in its inputs, and
conditional on a changed digest, version or fitness component: the same `GET` twice writes once, then nothing.
Two concurrent reads serialise on `lockApply`; the second finds its upsert a no-op or skips on `busy`. The strip
of the day keys is idempotent by its own `WHERE details ?| …`.

### What happens on each event

| Event | Weekly rows | Per-day keys | Mechanism |
|---|---|---|---|
| A day is synced or rescored (late data, a deletion in Apple Health, a rescore after a model bump or a grant) | the weeks whose window holds that day recompute on the next read | written under the storage gate (section 8) | the digest; `UpsertDailyScore`'s recheck |
| The RYFT Age model changes (D333–D335, a model bump) | every stored week recomputes on the next read | — | `model_version` equality; a rollback recomputes back |
| A VO₂ max reading arrives or is deleted; `recovery.checkin` flips | the affected weeks recompute on the next read | — | the digest |
| A HealthKit weight changes; `sync.fitness_types` flips | the affected weeks recompute on the next read | — | the fitness-component comparison |
| **`PATCH /v1/me` changes `sex` or `weight_kg`** (set or cleared, D316) | **all erased** in the patch's transaction; rebuilt on the next read | — | `UpdateUserAt` already takes `lockApply` for these (D315) |
| **`PATCH /v1/me` changes `birth_year`** (set, changed or cleared) | **all erased** in the patch's transaction; rebuilt on the next read | stripped on every day with `year(day) − new birth_year < 19` (all, when cleared) | `UpdateUserAt` takes `lockApply` when `birth_year` changes too, so the age write's and the scoring upsert's rechecks serialise with it |
| **Consent withdrawn** (`DELETE /v1/me/consent`) | **all erased** in the withdrawal's transaction | **all stripped** in the same transaction | `RevokeConsent` under its `lockApply`: `DELETE FROM ryft_age_weeks WHERE user_id=$1` and the strip (0085) |
| A grant of a version that does **not** name RYFT Age (a policy rollback, D319) | erased within 15 minutes; never read or written meanwhile | stripped within 15 minutes; not served meanwhile | the tick's sweep (below); the route answers 403, the recheck refuses, the day routes do not serve them |
| The flag goes off (or the account leaves the allow-list) | kept, not read, not written, not swept | untouched (a day measure of its own) | the route answers 404; on again, the digest catches up |
| Account merge | `from`'s dropped (counted); `to`'s recompute after the caller's rescore | `from`'s go with its day rows (scores are not moved; `from` is erased); `to`'s days are rewritten by the caller's rescore under `to`'s grant and birth year | `merger.run`; the digest |
| Account deletion | erased | erased with the day rows | `eraseUser`; the cascade |

**The sweep** (a new step of the api's existing tick, D219; two idempotent statements, the version list passed
from Go as an array so no second list exists in SQL):

```sql
-- 1. The weekly rows of accounts without a naming grant or a birth year, and weeks that fail the rule.
DELETE FROM ryft_age_weeks w USING users u
WHERE u.id = w.user_id
  AND (u.birth_year IS NULL
       OR extract(year FROM w.week_end)::int - u.birth_year < 19
       OR NOT EXISTS (SELECT 1 FROM LATERAL (<currentConsentSQL for w.user_id>) c
                      WHERE c.policy_version = ANY($1::text[])));

-- 2. The per-day keys likewise, by the day's year (0085's column grant).
UPDATE daily_scores d
SET details = d.details - 'heart_zone_minutes' - 'hr_minutes_awake'
FROM users u
WHERE u.id = d.user_id
  AND d.details ?| array['heart_zone_minutes', 'hr_minutes_awake']
  AND (u.birth_year IS NULL
       OR extract(year FROM d.day)::int - u.birth_year < 19
       OR NOT EXISTS (SELECT 1 FROM LATERAL (<currentConsentSQL for d.user_id>) c
                      WHERE c.policy_version = ANY($1::text[])));
```

With the list empty (before January) the first deletes every row and the second strips every key, which is
right: none may exist. Together they are the safety net for whatever path changed the consent or the birth year
without erasing (a policy rollback, an image without this code during a rollback, a future writer of `users`).
The strip touches `details` only: it moves no `model_version`, publishes nothing, and the next rescore under a
grant writes the keys again. Its cost at beta size is a scan of `daily_scores` each tick; if that grows, a partial
index on the rows that hold a key is a later additive migration. A failure fails the tick step, which policy 3
(`ryft_ticks`) already reports.

```mermaid
sequenceDiagram
  participant App
  participant API as api (GET /v1/age)
  participant DB as Postgres
  App->>API: GET /v1/age
  API->>API: beta gate, flag, birth year, the age rule, consent (NamesRyftAge)
  API->>DB: snapshot: rows, days, check-ins, VO2 per week, profile
  API->>API: digests, fitness comparison, due weeks, model, bootstrap (due only), live headline
  alt something is due
    API->>DB: lock_timeout 500ms, lockApply, recheck grant and birth year
    API->>DB: upsert due weeks, delete ageless and > 52 weeks
  end
  API-->>App: 200 status, age, components, options, history, ...
```

## 7. The gates and their order

The beta gate is middleware and runs before the handler, so it precedes every check of the route (as it does
for `PUT /v1/me/status`). `GET /v1/age` is **not** in `gateOpen`: computing an age is a feature, and nothing
stored needs an always-open read, because a withdrawal erases the rows (contrast D332's periods, which stay).

1. `401` (auth), App Attest: the existing middleware.
2. `403 invite_required`: the beta gate.
3. `404` without a `code`: `age.enabled` is off for the account ("hide the feature").
4. `200 locked`, reason `birth_year_missing`: no birth year. `history: []`; reads no health table and not
   `ryft_age_weeks` (pinned by a query tracer; a cleared birth year has already erased the rows, section 6). The
   card asks for the year.
5. `200 unavailable`: `year(yesterday) − birth_year < 19`. The body is `{"status": "unavailable"}` and nothing
   else; no health table is read, nothing is computed or stored.
6. `403 consent_required`: the current consent's version is not in `NamesRyftAge`. Independent of
   `CONSENT_ENFORCE` (`warn` and `off` act as `on`, D306, D332).
7. The computation: `200 locked`, reason `not_enough_data` with progress (valid weeks so far and the number
   needed, D333's rule, counted live from the day rows), or `preliminary`, or `ok`.

The route has no query parameter and ignores unknown ones, as every route of the API, so there is no `400` step
(review C-n3).

**The age rule, `year(D) − birth_year ≥ 19`** (lead, review S-S2). The birth date is a year only: in the year
someone turns 18 they can be 17 on any of its days, so `≥ 18` would give a 17-year-old an age for up to a year.
From the year they turn 19 they are certainly 18 on every day. D is the window's end for the headline
(yesterday), `week_end` for a weekly row and the day itself for a per-day value. The cost is that an adult born
late in the year waits up to a year longer; the gain is that no minor is ever computed.

**Why 4 and 5 precede 6 (a change against the brief's list):** an account under the rule must see nothing, not a
consent screen for a feature it cannot have ("Under 18: nothing. No card, no entry, no explanation"), and D332's
own rule is that a hidden feature does not ask for consent first. Neither check reads health data, so nothing is
processed for RYFT Age before the consent. An account without a birth year may be a minor; it sees the locked
card asking for the year, which the product decision of 18 November allows ("only an account without a birth
year … sees the locked card").

**Locked reasons (closed on the server, open for the app):** `birth_year_missing`, `not_enough_data`. No
other reason in v1; a missing input never locks (it is a component with `state` `missing`).

**Each input's own consent** (applied inside step 7, never a separate error):

| Input | Read only when | Otherwise |
|---|---|---|
| Resting HR, steps, sleep, sleep times (`daily_scores`) | the RYFT Age consent (covers them: the January text names them as its inputs) | — |
| Check-in nights (estimated sleep) | `recovery.checkin` on (D299: the flag is the kill switch for counting) | the wearable night only; a night without one is not a complete day |
| Heart-zone values per day | stored only under the storage gate (section 8); the read takes what is stored | `missing` / `limited` per D334 |
| VO₂ max | a current consent in `NamesProfileBody` (D311) | fitness `missing`, `quality` `missing`, `needs` `["consent"]` |
| Sex, weight | a current consent in `NamesProfileBody` (D315); a HealthKit weight also with `sync.fitness_types` (D306) | fitness `missing`, `needs` names what is absent: `sex`, `weight`, `vo2max_reading` (no reading in the window) |
| Birth year | account data (Art. 6(1)(b)); used only after step 6 for anything but the two checks | — |

A test pins that **every version in `NamesRyftAge` is also in `NamesProfileBody`**, so the `["consent"]` case
cannot arise from a published text; the code still handles it.

## 8. The per-day heart-zone values: a day measure for consenting adults

**Decision (lead, review S-B1/S-B2):** `heart_zone_minutes` and `hr_minutes_awake` are stored only while the
scoring pass holds a current grant to a version in `NamesRyftAge` **and** the account's birth year gives
`year(day) − birth_year ≥ 19`. D311's mechanism: the pass computes the keys only with the grant and birth year it
read at its start, and `UpsertDailyScore` keeps them only if, under `lockApply`, that same grant is current and
the birth year still passes for the day (`consentUnderLock`, beside `active_min` and `resting_kcal`); otherwise
the keys are absent and every other value is unchanged. A birth-year `PATCH` takes `lockApply`, so it serialises
with the recheck.

- **Not tied to `age.enabled`.** A rollout switch must neither create nor erase health data. The values are a day
  measure of their own for consenting adults, kept whether or not RYFT Age is shown; privacy §3 names them, and
  §2's "not yet available" covers RYFT Age only.
- **Served** on the day routes as typed optional `DailyScore.heart_zone_minutes` and `hr_minutes_awake` (the
  api-contract-owner's shape), only while the current consent names RYFT Age. So the app's export carries them
  (D332's rule: nothing stored that the user cannot see or export).
- **Erased** at a withdrawal (`RevokeConsent`, same transaction), at a birth-year change for the days that fail
  the new year, and by the sweep (section 6). With the weekly rows, these are the two exceptions to "a withdrawal
  deletes nothing". The strip needs 0085's column grant (section 4).

**The privacy reasoning for the gate:**

- Policy 2026-11-28 §3 itemises what RYFT computes; it names time-based values it stores (active time, the
  training load) and none that is this value. §2 promises "until a part is available to you, RYFT processes
  none of the data it describes"; storing is processing.
- The house precedent is exact: D311 P1 stored `active_min`, also a re-summary of heart-rate samples already
  stored, **only** under a consent whose text names it. `zone_minutes` is stored for everyone because the
  first texts covered the day scores it belongs to; the new value is a different number (other zone limits, the
  vigorous minutes counted twice) for a new purpose, and `hr_minutes_awake` describes how long a watch is worn.
- D331's ungated values (regularity, jetlag, the target) were computed on read and never stored; these are
  stored.

**The cost, and how it is paid:** the 91-day window does not have the value on the day the consent arrives:
days scored before the grant keep no key until they are scored again (D311's "a grant does not fill the days
already scored"). It is not a bias: D334 averages over the days that have the key and marks the component
`missing` below 4 such days; the age is shown either way (the 18 November decision). The history fills in when
the days are rescored:

- the app sends `POST /v1/recompute` for the last 180 days right after a grant to a version that names RYFT Age
  (the existing route: ≤ 400 days, once a minute; no new server flow), which also covers the twelve backfilled
  weeks' windows; and
- the owner runs the rescore that fills the keys once the January privacy version is in force. The rescore after
  PR A's deploy is the routine one of a model bump and fills no key (no account has a naming grant before January).

The digest makes the stored weeks follow as soon as the days carry the value. Queuing that rescore on the
server inside the consent route is the alternative (D311 left it open); it is a new flow on the consent path,
so it is not taken here.

## 9. No outflow; metrics; the January privacy lines

**Nothing of RYFT Age leaves the database except in the owner's response:**

- **Logs:** no age, delta, interval, confidence, status, component, input value, week date or birth year in any
  attribute. The route has no date or id in its path, so D305's redaction is not involved; the access line is
  the pattern and the code. The fixed lines are `ryft age weeks not saved` (`reason` from a closed set) and the
  sweep's tick line (row counts, no user id). A test sends requests that produce each status and asserts the
  access and application lines hold none of the response's numbers (as `TestPrivatePathsLogNoDateOrWorkoutID`).
  **Accepted (review S-N1):** the access line's status and response size tell `unavailable` and
  `birth_year_missing` apart from an age. That is the operator's own access log, as for every route, and holds no
  value; hiding it would mean padding responses.
- **Errors:** a store error never carries its cause in its string (`ageStoreError`, as `statusStoreError`):
  a CHECK violation's message quotes the failing row. Error bodies are fixed strings.
- **Metric labels:** none new in production (Cloud Run serves no `/metrics`, D224). No status label anywhere:
  `unavailable` counted per request would say "a minor asked" in a small beta.
- **Admin views and scripts:** no RYFT Age value (privacy §10 promises no scores there). `scripts/user.sh` may
  count weeks, never show them. The operator export (section 4) is the one owner-run read, for a request.
- **Push, analytics, traces:** none carry a RYFT Age value; the app's analytics events carry none (§7's "never
  sent" already covers "anything calculated from it").

**Signals:** the write path does not fail a request, so its failures are the `ERROR` line in `ryft_errors`
(the dashboard panel; no new policy, the policy cap). The sweep is a tick step, so `ryft_ticks` and policy 3
cover it. Reads that fail are `503`s in the api's existing error and latency policies. OBSERVABILITY gets the
line and the step.

**The lines the January privacy version needs** are in `privacy-note.md` (this folder), the single copy: §2, §3
(RYFT Age with the birth year always, the morning check-in as a sleep source, the per-day heart-zone minutes and
heart-rate minutes outside sleep), §5, §8 (what a weekly row holds; the per-day values' retention), §9 (the export;
the digest not exported), §11 (the age rule in plain words), §12, §13. Its PR adds its version to `NamesRyftAge`
**and** `NamesProfileBody`, with `PRIVACY_POLICY_VERSION`; PR B is in production before it.

## 10. Failure modes

| Failure | Observed by | Recovery |
|---|---|---|
| An input read fails or times out | `503` in the api's error and latency policies | the app retries after `Retry-After`; nothing written |
| `lockApply` busy (a sync applying) | `ryft age weeks not saved` `reason=busy` (info) | the next read saves; the response is complete |
| Consent withdrawn or replaced between read and write | `reason=consent_changed` | nothing saved; the withdrawal already erased the rows and stripped the keys |
| Birth year changed between read and write | `reason=birth_year_changed` | nothing saved; the patch erased the rows; the next read recomputes |
| The write fails (constraint, deadlock, disconnect) | `reason=error` at `ERROR`, `ryft_errors` panel | the next read retries; a CHECK failure is a bug: the test suite pins the invariants |
| The sweep fails (either statement) | the tick step fails, policy 3 | the next tick; both statements are idempotent |
| The strip in `RevokeConsent` or `PATCH /v1/me` fails | the request fails (`500`), the transaction rolls back | the user retries; nothing half-done (one transaction) |
| A HealthKit weight is deleted in Apple Health | none needed | the week's fitness component differs on the next read and recomputes; until then the row is the user's own, readable and exportable |
| A model change | none needed | every stored week recomputes on its owner's next read |
| A stale or wrong week after a scoring bug | the digest catches any rescore of the days | rescore the days; or `DELETE FROM ryft_age_weeks WHERE user_id = …` (derived, rebuilt on read) |

## 11. Migration and rollback

- **Order:** 0083, 0084 and 0085 run with PR B's deploy (`migrate` job first). All additive; the flag ships
  enabled at 0 % with an empty allow-list, and `NamesRyftAge` is empty, so no environment can compute or store an
  age or a day key until the January version (tests inject the list; the smoke asserts the `403`, D332's
  pattern). **PR B is in production before the January privacy version**, so the erasure exists from the first
  naming grant.
- **Rollback of PR B:** turn `age.enabled` off (`PUT /v1/admin/flags/age.enabled`), revert, let `deploy.yml`
  ship. The table, the flag row and 0085's grant stay (no down-migration). An image without this code neither
  erases rows nor strips keys on a withdrawal; so the operator runs `DELETE FROM ryft_age_weeks;` and the sweep's
  strip statement with the naming versions written out (OPERATIONS → RYFT Age) once, then daily until the
  roll-forward, whose first tick takes over. The rows are derived and rebuilt on read; the keys refill on the next
  rescore under a grant. The account-deletion cascade works in any image.
- **Rollback of PR A:** revert; every reader ignores the keys, the age reports the heart-zone component `missing`
  as days are rescored without them (`details` is replaced whole), and the digest recomputes the affected weeks.
- **Model rollback:** the equality rule recomputes stored weeks to the older version on the next read.

## 12. Test strategy

- **Store** (one throwaway Postgres): grants and RLS (`roles_test.go`: the table; 0085's column case `details`
  true, `coverage` false, the table-level set unchanged); deletion (`delete_test.go`, D330's catalog test
  unchanged and green); the merge drops and counts `from`'s rows; `RevokeConsent` erases the rows and strips both
  keys; the sweep erases and strips on a non-naming grant, a missing birth year and the weeks and days under the
  rule (`year − birth_year` 18 stripped, 19 kept), and keeps the rest; `UpdateUserAt` takes `lockApply` on a
  birth-year change and erases **all** weeks on a change of `sex`, `weight_kg` or `birth_year` (not on an unchanged
  value), and strips the keys of the days that fail the new year; the CHECKs refuse a row under 18 and
  `ageStoreError`'s string holds no value.
- **The storage gate of the day keys** (PR A), each reproduced red first: no keys without a naming grant; no keys
  for a day with `year(day) − birth_year` 18, keys at 19; a withdrawal and a birth-year change committed between the
  pass's read and `UpsertDailyScore` store no key (as `TestUpsertDailyScoreActiveMinNeedsCurrentGrant`); the flag
  off changes nothing; the day routes serve the typed fields only under a naming consent.
- **The write's recheck**, each reproduced red first: a withdrawal, a re-grant (same version, new id) and a
  birth-year change committed between the snapshot and the write store nothing; a held `lockApply` gives `200`
  within 500 ms and saves nothing.
- **Idempotency (D100):** the same `GET` twice writes once (`computed_at` unchanged the second time); two
  concurrent `GET`s leave one row per week; a rescored day recomputes exactly the weeks whose window holds it; a
  changed HealthKit weight recomputes the weeks through the fitness comparison; a model change recomputes all;
  the 52-week cap and the 12-week backfill; the digest of two accounts that differ only in sex or weight is equal
  (no profile field in it).
- **Route:** the gate order as a table test (beta, 404, `birth_year_missing` with `history: []` and no statement
  on a health table or `ryft_age_weeks`, `unavailable` at `year(yesterday) − birth_year` 18 whose body is exactly
  `{"status":"unavailable"}` with **no statement on a health table** (a pgx query tracer, as D311's
  `TestDaysRecoverySamplesAreNotReadWithoutACoveringGrant`), an age at 19, `403` under `CONSENT_ENFORCE=off`,
  locked with progress, `preliminary`, `ok`); an unknown query parameter is ignored; no VO₂ max read without a
  `NamesProfileBody` consent (tracer); check-in nights only with `recovery.checkin`; the no-outflow test of
  section 9; no entitlement read.
- **Model lists:** `NamesRyftAge` is empty; every version in it is in `NamesProfileBody`; every privacy version
  from the first naming one on is in it (D332's drift test against `privacy-versions.json`); the `NamesRyftAge`
  row in `TestSensitivePolicyVersionsMatchPublishedPrivacy` (review S-N3).
- **Numbers:** the scientist's vectors (D333–D335) in the pure functions; a synthetic 91 days whose components sum
  to the delta.
- **Operator export:** the OPERATIONS SQL runs against the test schema and returns the `history` columns without
  the digest.
- **Smoke:** `GET /v1/age` with the flag on for the smoke account answers `403 consent_required`, never `200`,
  until January; with it off, `404`.

## 13. Docs to update

`docs/API.md` (api-contract-owner: the route, the shapes, `history[]` as the export, the order of section 7, the
flag, the typed `DailyScore` fields and their serving rule, the two withdrawal exceptions), `docs/SUPABASE.md` (the
table row and grants, 0085's column grant), `docs/OPERATIONS.md` (RYFT Age: the flag, the sweep, `DELETE FROM
ryft_age_weeks` and the strip as the reset after a rollback, the operator export SQL, the two rescores, the merge
rule), `docs/OBSERVABILITY.md` (the line, the tick step), `docs/RYFT_AGE.md` and `docs/SCORING.md` (scientist),
`docs/STATUS.md` (lead), `store/locks.go`'s comment (`lockApply` now also covers a birth-year change and the RYFT
Age write), and the January privacy PR (`privacy-note.md`).

## 14. The open questions, answered

All answered by the lead (`plan.md` → Lead decisions; `review.md`):

1. **Gate order:** the account checks precede `403 consent_required` (section 7).
2. **The headline:** live, the window ending yesterday, never stored (D335).
3. **Filling the day keys after a grant:** the app's `POST /v1/recompute` for 180 days; the owner's rescore after
   the January version is in force.
4. **The key's name:** `heart_zone_minutes`, a neutral key; the copy says "heart-zone minutes".
5. **The flag-off export gap:** the rows stay; on request through the operator export SQL (section 4).
6. **Granularity:** for the legal review (RFT-155): is a per-feature switch needed?
7. **Sick or injured periods (D332):** stay in the window in v1.
