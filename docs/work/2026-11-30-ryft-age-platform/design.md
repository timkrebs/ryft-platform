# RFT-141 · RYFT Age on the platform: the weekly rows, the route, the gates (T1, 2026-11-30)

Owner: platform-architect. Covers T1 of `plan.md`. The numbers, the window rules, the confidence table and
the what-if belong to the scoring-scientist (D333–D335); this note decides only what is stored, where it is
written, the gates, consent, deletion, merge, export and rollback, and stays general wherever D333–D335 may
still move. The full text of **D336** is at the end. Numbers used: D336, migrations **0083** (the table) and
**0084** (the flag). **0085 is not needed** and stays held.

Read for this: `plan.md` (this folder), `../2026-11-18-ryft-age/science-and-data.md` §4–8,
`../2026-11-18-ryft-age/plan.md`, D298, D300, D306, D311, D315, D316, D319, D330, D331, D332; the code of
migration 0081/0082, `store/status.go`, `store/merge.go`, `store/store.go` (`eraseUser`, `UpdateUserAt`),
`store/beta.go` (the consent store), `store/locks.go`, `cmd/api/status.go`, `cmd/api/beta.go` (the beta gate),
`cmd/api/tick.go`, `internal/flags`, `internal/db/roles_test.go`, privacy 2026-11-28.

## 1. Problem

`GET /v1/age` returns an age in years from 90 days of habits and fitness, a range, a confidence, the years per
input, a what-if and a weekly history. The product is decided (brief). Open for the platform:

- where the weekly values live and who writes them, without a new service and without an event;
- the gates and their order (flag, beta gate, consent naming RYFT Age, under 18, locked);
- what happens to stored weeks on a withdrawal, the flag going off, a birth year that makes the account a
  minor, a merge, a rescore or a model change;
- whether the new per-day active-zone-minute value is stored for everyone or only under a naming consent;
- what must never leave the database, and which lines the January privacy version needs.

## 2. Constraints

- **Cost:** the beta budget. No new Cloud Run service, no new topic, no new scheduler job. One more step in
  the api's existing 15-minute tick is the most the design may add (D219).
- **One operator.** Every new path needs a runbook line and must be visible in an existing signal.
- **GDPR Art. 9.** The age, its parts and the weekly rows are health data derived from health data. Nothing is
  computed or stored before a consent to a version that names RYFT Age (the D332 pattern). Under 18 nothing
  is computed, stored or returned. Data the user cannot see or export must not pile up (D332's blocker).
- **The persisted-write rule** (D311 round 2): whatever is persisted is rechecked under `lockApply` against the
  admitting grant; a read-only computation in flight may finish.
- **Roles:** only `ryft_api` reads `recovery_checkins` (D293, roles_test: "no other service reads a check-in"),
  and the age needs check-in nights (estimated sleep).
- **Reads never compute 90 days of raw samples.** The inputs are stored day rows (`daily_scores`, the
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
never stored. The open week is never stored. Locked progress and, if D335 makes the headline live, the
open week's age are computed on read from the same day rows.

**The week for storage:** seven local calendar days (the dates of `daily_scores.day`, already in the
account's time zone) identified by their **last day**, `week_end`. v1 uses the ISO week (Monday to Sunday),
so `week_end` is a Sunday; the table does not enforce the weekday, and each row records its own window
(`window_from` … `week_end`). The scientist's rules (valid week, 5-week full, the 90-day window, D333) can
change without a migration. A time zone change moves no date.

### SQL

```sql
-- RYFT Age: one row per account and closed week (docs/DECISIONS.md D336; docs/API.md → RYFT Age).
-- Derived from stored rows by the api on GET /v1/age and read by it alone. No row under 18 (the CHECKs)
-- and none without a current consent that names RYFT Age (the api's write under lockApply, the withdrawal,
-- the tick's sweep). Account deletion erases the rows; the cascade is the safety net.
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
    inputs_digest     bytea            NOT NULL,  -- SHA-256 of the input vector the model received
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
- **`components` as jsonb:** D333–D335 still settle the inputs and their fields; Go owns the shape (a typed
  struct, validated before the write). Bounded: at most six inputs.
- **`chronological_age >= 18` and `age >= 18`:** "under 18 nothing is stored" becomes a database fact that no
  code path can break. The formula's floor (age ≥ 18) makes the second CHECK hold for every valid result.
- **`inputs_digest`:** SHA-256 over the canonical input vector of the week after every gate (each day's steps,
  resting heart rate, sleep minutes and source, zone value, sleep start and end, which nights are check-in
  nights, the VO₂ max reading used, sex, weight, birth year). It decides when a stored week is stale (section 6)
  without timestamps, so a scoring commit racing the read cannot be missed. A one-way hash over many values; not
  returned (technical, like `computed_at`'s role in a cache).
- **`model_version`:** the model the row was computed with (`GET /v1/model`; D333 decides whether RYFT Age gets
  its own version line). Compared by **equality**, so a rollback to an older model recomputes too.
- **No sex, no weight, no birth year copied into the row.** A clear of sex or weight (D316) must not survive
  in another table. The fitness years derived from them are in `components`; the row is rebuilt when they
  change (the digest).
- **Not stored:** `options[]` (a pure function of the newest row's components), `trend` (from the rows),
  `history[]` (the rows themselves), locked progress (live).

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
  While the flag is off for the account the rows are not readable in the app (section 9, open question 5).

## 5. The flag (migration 0084)

```sql
-- RYFT Age (D336): GET /v1/age and every read and write of ryft_age_weeks.
-- Ships dark: enabled at 0 % with an empty allow-list. Preserve later operator changes.
INSERT INTO feature_flags (key, enabled, rollout_pct) VALUES ('age.enabled', true, 0)
ON CONFLICT (key) DO NOTHING;
```

`model.FlagRyftAge = "age.enabled"`, evaluated with `flags.On` like `today.recommendation`. `GET /v1/config`
lists it with no further code.

## 6. Where and when a row is written, and what a read does

```mermaid
flowchart LR
  app[App] -->|GET /v1/age| api[api: gates]
  api -->|one REPEATABLE READ snapshot| pg[(Postgres)]
  pg -->|daily_scores, recovery_checkins,<br/>VO2 per week, users, ryft_age_weeks| api
  api -->|due weeks only:<br/>upsert under lockApply| pg
  api -->|200 JSON| app
  scoring[scoring pass] -->|daily_scores incl. the zone value<br/>under a naming consent| pg
  tick[api tick, 15 min] -->|sweep: rows without a naming consent<br/>or under 18| pg
  consent[DELETE /v1/me/consent] -->|same transaction:<br/>DELETE rows| pg
```

### The read (after the gates of section 7)

1. **One snapshot** (a `REPEATABLE READ READ ONLY` transaction, so every input is from one moment): the stored
   rows; the day rows from `oldest − window + 1` to today (`steps`, `rhr`, `sleep_actual_min`, `sleep_start`,
   `sleep_end`, the zone value as one `details` key, never the whole `details`); the check-in nights in that range
   (only while `recovery.checkin` is on for the account, D299's kill switch); the newest plausible VO₂ max reading
   of the 90 days before each `week_end` (one statement in the shape of `store.LatestSamplePerDay`, only under a
   `NamesProfileBody` consent, D311); sex and weight as `GET /v1/me` resolves them (D306: the HealthKit weight
   only with `sync.fitness_types` and a naming consent). Bounded: at most 52 × 7 + 90 = 454 days, four
   statements, two numeric columns per input; no raw heart rate.
2. **The weeks considered:** every closed week from `oldest` to the last closed week, where `oldest` is the
   older of the oldest stored row and the last closed week minus 11 weeks (the backfill: twelve closed weeks on
   the first read; history then grows forward). Weeks whose `week_end` year minus `birth_year` is under 18
   are skipped.
3. **Due weeks:** no row, or `model_version` ≠ the current model, or `inputs_digest` ≠ the digest of the week's
   inputs now. Only due weeks run the model (and its bootstrap). In the steady state nothing is due and the read
   is the four statements plus arithmetic.
4. **The bootstrap is deterministic:** seeded from `(user_id, week_end, model_version)`, so the same inputs give
   the same interval and a repeated computation writes nothing (D100's spirit for a non-event write).
5. **The write, only if something is due** (a separate `READ COMMITTED` transaction):
   `SET LOCAL lock_timeout = '500ms'`, then `lockApply` (advisory class 7419005; advisory waits obey
   `lock_timeout`). Under the lock: the current consent is the **same grant** the request was admitted under
   (`sameGrant`, D319) and its version is in `NamesRyftAge`; `users.birth_year` is the one computed with. Then
   upsert the due weeks that have an age (`ON CONFLICT (user_id, week_end) DO UPDATE … WHERE` the digest or
   the version differs), delete the considered weeks that now have no age (the data behind them was deleted,
   so a stored age would contradict the stored data), and delete rows older than the newest 52 closed weeks.
6. **The response** is built from the computed weeks, whether or not the write happened (the in-flight rule).
   The headline is the newest closed week; if D335 makes it live, the open week is computed from the same
   snapshot and never stored. `options[]` and `trend` are pure functions of the components and the rows.

**Not saved, still 200:** the lock was not granted within 500 ms (a sync applying), the grant changed, the
birth year changed, or the write failed. Each logs one fixed line, `ryft age weeks not saved`, with `reason`
`busy`, `consent_changed`, `birth_year_changed` or `error` (the last at `ERROR`); the next read saves them. Any
failure of the input reads is a `503` with `Retry-After` (an age computed with a missing input would show
wrong years), and nothing is written.

### Idempotency and concurrency

No event, so no handler. The write is an upsert keyed `(user_id, week_end)`, deterministic in its inputs, and
conditional on a changed digest or version: the same `GET` twice writes once, then nothing. Two concurrent
reads serialise on `lockApply`; the second finds its upsert a no-op or skips on `busy`.

### What happens on each event

| Event | Rows | Mechanism |
|---|---|---|
| A day is synced or rescored (late data, a deletion in Apple Health, a rescore after a model bump, PR A's backfill) | the weeks whose window holds that day recompute on the next read | the digest |
| The RYFT Age model changes (D333–D335, a model bump) | every stored week recomputes on the next read | `model_version` equality; a rollback recomputes back |
| Sex or weight changes, set or cleared (D316); a VO₂ max reading arrives or is deleted; `recovery.checkin` or `sync.fitness_types` flips | the affected weeks recompute on the next read | the digest (these are inputs to it) |
| **Consent withdrawn** (`DELETE /v1/me/consent`) | **all rows erased** in the withdrawal's transaction | `RevokeConsent` gains `DELETE FROM ryft_age_weeks WHERE user_id=$1` (under its `lockApply`) |
| A grant of a version that does **not** name RYFT Age (a policy rollback, D319) | erased within 15 minutes; never read or written meanwhile | the tick's sweep (below); the route answers 403 and the write's recheck refuses |
| `PATCH /v1/me` changes `birth_year` | rows whose `week_end` year − new birth year < 18 erased in the patch's transaction; the rest recompute (digest) | `UpdateUserAt` takes `lockApply` when `birth_year` changes (it does today only for sex and weight), so the age write's recheck and the patch serialise |
| The flag goes off (or the account leaves the allow-list) | kept, not read, not written, not swept | the route answers 404; on again, the digest catches up |
| Account merge | `from`'s dropped (counted); `to`'s recompute after the caller's rescore | `merger.run`; the digest |
| Account deletion | erased | `eraseUser`; the cascade |

**The sweep** (a new step of the api's existing tick, D219; one idempotent statement, the version list passed
from Go as an array so no second list exists in SQL):

```sql
DELETE FROM ryft_age_weeks w USING users u
WHERE u.id = w.user_id
  AND (u.birth_year IS NULL
       OR extract(year FROM w.week_end)::int - u.birth_year < 18
       OR NOT EXISTS (SELECT 1 FROM LATERAL (<currentConsentSQL for w.user_id>) c
                      WHERE c.policy_version = ANY($1::text[])))
```

With the list empty (before January) it deletes every row, which is right: none may exist. It is the safety
net for whatever path changed the consent or the birth year without deleting (a policy rollback, an image
without this code during a rollback, a future writer of `users`). Its failure fails the tick step, which
policy 3 (`ryft_ticks`) already reports.

```mermaid
sequenceDiagram
  participant App
  participant API as api (GET /v1/age)
  participant DB as Postgres
  App->>API: GET /v1/age
  API->>API: beta gate, flag, birth year, under 18, consent (NamesRyftAge)
  API->>DB: snapshot: rows, days, check-ins, VO2 per week, profile
  API->>API: digests, due weeks, model, bootstrap (due only)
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
3. `400`: a malformed query parameter, if the contract defines one (none is planned).
4. `404` without a `code`: `age.enabled` is off for the account ("hide the feature").
5. `200 locked`, reason `birth_year_missing`: no birth year. Reads no health data; the card asks for the year.
6. `200 unavailable`: under 18 (local today's year − `birth_year` < 18). The body is `{"status": "unavailable"}`
   and nothing else; no health table is read, nothing is computed or stored.
7. `403 consent_required`: the current consent's version is not in `NamesRyftAge`. Independent of
   `CONSENT_ENFORCE` (`warn` and `off` act as `on`, D306, D332).
8. The computation: `200 locked`, reason `not_enough_data` with progress (valid weeks so far and the number
   needed, D333's rule, counted live from the day rows), or `preliminary`, or `ok`.

**Why 5 and 6 precede 7 (a change against the brief's list):** an account under 18 must see nothing, not a
consent screen for a feature it cannot have ("Under 18: nothing. No card, no entry, no explanation"), and
D332's own rule is that a hidden feature does not ask for consent first. Neither check reads health data, so
nothing is processed for RYFT Age before the consent. An account without a birth year may be under 18; it sees
the locked card asking for the year, which the product decision of 18 November allows ("only an account
without a birth year … sees the locked card").

**Locked reasons (closed on the server, open for the app):** `birth_year_missing`, `not_enough_data`. No
other reason in v1; a missing input never locks (it is a component with `state` `missing`).

**Each input's own consent** (applied inside step 8, never a separate error):

| Input | Read only when | Otherwise |
|---|---|---|
| Resting HR, steps, sleep, sleep times (`daily_scores`) | the RYFT Age consent (covers them: the January text names them as its inputs) | — |
| Check-in nights (estimated sleep) | `recovery.checkin` on (D299: the flag is the kill switch for counting) | the wearable night only; a night without one is not a complete day |
| Active-zone minutes per day | stored only under a naming consent (section 8); the read takes what is stored | `missing` / `limited` per D334 |
| VO₂ max | a current consent in `NamesProfileBody` (D311) | fitness `missing`, `quality` `missing`, `needs` `["consent"]` |
| Sex, weight | a current consent in `NamesProfileBody` (D315); a HealthKit weight also with `sync.fitness_types` (D306) | fitness `missing`, `needs` names what is absent: `sex`, `weight`, `vo2max` (no reading in the 90 days) |
| Birth year | account data (Art. 6(1)(b)); used only after step 7 for anything but the two checks | — |

A test pins that **every version in `NamesRyftAge` is also in `NamesProfileBody`**, so the `["consent"]` case
cannot arise from a published text; the code still handles it.

## 8. The per-day active-zone minutes: gated, like `active_min`

**Decision: stored only under a current consent to a version in `NamesRyftAge`**, by D311's mechanism: the
scoring pass computes the value only with the grant it read at the start of the pass, and `UpsertDailyScore`
keeps the key only if that same grant is current under `lockApply` (`consentUnderLock`, beside `active_min`
and `resting_kcal`); otherwise the key is absent and every other value is unchanged. The day routes serve it
only under a covering current consent (D311 finding 7).

**The privacy reasoning:**

- Policy 2026-11-28 §3 itemises what RYFT computes; it names time-based values it stores (active time, the
  training load) and none that is this value. §2 promises "until a part is available to you, RYFT processes
  none of the data it describes" — storing is processing.
- The house precedent is exact: D311 P1 stored `active_min`, also a re-summary of heart-rate samples already
  stored, **only** under a consent whose text names it. `zone_minutes` is stored for everyone because the
  first texts covered the day scores it belongs to; the new value is a different number (other zone limits, the
  vigorous minutes counted twice) for a new purpose.
- D331's ungated values (regularity, jetlag, the target) were computed on read and never stored; this one is
  stored.

**The cost, and how it is paid:** the 90-day window does not have the value on the day the consent arrives:
days scored before the grant keep no key until they are scored again (D311's "a grant does not fill the days
already scored"). It is not a bias if D334 averages the zone value over the days that have it and marks the
component `limited` below its coverage threshold; the age is shown either way (the 18 November decision). The
history fills in when the days are rescored:

- the app sends `POST /v1/recompute` for the last 180 days right after a grant to a version that names RYFT Age
  (the existing route: ≤ 400 days, once a minute; no new server flow), which also covers the twelve backfilled
  weeks' windows; and
- the owner runs the rescore after the January privacy version is in force (it replaces "the rescore after PR
  A's deploy" for this value: before January no account can store it).

The digest makes the stored weeks follow as soon as the days carry the value. Queuing that rescore on the
server inside the consent route is the alternative (D311 left it open); it is a new flow on the consent path,
so it is not taken here (open question 3).

## 9. No outflow; metrics; the January privacy lines

**Nothing of RYFT Age leaves the database except in the owner's response:**

- **Logs:** no age, delta, interval, confidence, status, component, input value, week date or birth year in any
  attribute. The route has no date or id in its path, so D305's redaction is not involved; the access line is
  the pattern and the code. The fixed lines are `ryft age weeks not saved` (`reason` from a closed set) and the
  sweep's tick line (a row count, no user id). A test sends requests that produce each status and asserts the
  access and application lines hold none of the response's numbers (as `TestPrivatePathsLogNoDateOrWorkoutID`).
- **Errors:** a store error never carries its cause in its string (`ageStoreError`, as `statusStoreError`):
  a CHECK violation's message quotes the failing row. Error bodies are fixed strings.
- **Metric labels:** none new in production (Cloud Run serves no `/metrics`, D224). No status label anywhere:
  `unavailable` counted per request would say "a minor asked" in a small beta.
- **Admin views and scripts:** no RYFT Age value (privacy §10 promises no scores there). `scripts/user.sh` may
  count weeks, never show them.
- **Push, analytics, traces:** none carry a RYFT Age value; the app's analytics events carry none (§7's "never
  sent" already covers "anything calculated from it").

**Signals:** the write path does not fail a request, so its failures are the `ERROR` line in `ryft_errors`
(the dashboard panel; no new policy, the policy cap). The sweep is a tick step, so `ryft_ticks` and policy 3
cover it. Reads that fail are `503`s in the api's existing error and latency policies. OBSERVABILITY gets the
two lines and the step.

**The lines the January privacy version needs** (`web/content/legal/en/privacy/<version>.mdx`, with
`PRIVACY_POLICY_VERSION` and its version added to `NamesRyftAge` **and** `NamesProfileBody` in the same PR):

- **§2,** "not yet available": RYFT Age, until it ships.
- **§3, "What RYFT computes":** "RYFT Age, from 18: an age in years that your habits and fitness are worth by
  a published formula, computed from your resting heart rate, steps, sleep duration, how regular your sleep is,
  the minutes you spend each day at a moderate or higher heart rate (higher counted twice) and, where you have
  them, your VO₂ max with your sex, weight and birth year; with the years each of these adds or takes away, a
  range, how sure it is, what changing one habit would do, and one value per week. It compares your habits with
  what is typical; it is not a measurement of your body and not a medical statement." The per-day zone minutes
  are named there as a computed value of their own.
- **§3, "What you enter":** the birth year's purpose gains RYFT Age ("to estimate your maximum heart rate and,
  from 18, for RYFT Age"); the goal, sex and weight bullet's uses gain "and, for RYFT Age, to compare your VO₂
  max with what is typical for your age, sex and weight".
- **§5:** the health-related parts gain RYFT Age, on the explicit consent (Art. 9(2)(a)); no new basis.
- **§8:** "RYFT Age keeps one value per week, at most 52, until you delete your account. They are deleted at
  once when you withdraw your consent, and the weeks before you turned 18 when you change your birth year. The
  current week is worked out from data already stored when you open it." (This is stricter than the general
  "what is stored stays" of 2026-11-28 §8, on purpose.)
- **§9:** the in-app export lists RYFT Age's weekly values (the app reads them from `GET /v1/age`); while the
  feature is not available to the account, on request.
- **§11:** "RYFT Age is not computed for anyone under 18."
- **§12:** RYFT Age joins the scores as information, not a decision; RYFT is not a medical device.
- **§13:** a dated line naming RYFT Age, the per-day zone minutes and the uses of birth year, sex and weight.
- **No change:** §6 (no new processor or location), §7, §10.

## 10. Failure modes

| Failure | Observed by | Recovery |
|---|---|---|
| An input read fails or times out | `503` in the api's error and latency policies | the app retries after `Retry-After`; nothing written |
| `lockApply` busy (a sync applying) | `ryft age weeks not saved` `reason=busy` (info) | the next read saves; the response is complete |
| Consent withdrawn or replaced between read and write | `reason=consent_changed` | nothing saved; the withdrawal already erased the rows |
| Birth year changed between read and write | `reason=birth_year_changed` | nothing saved; the next read recomputes |
| The write fails (constraint, deadlock, disconnect) | `reason=error` at `ERROR`, `ryft_errors` panel | the next read retries; a CHECK failure is a bug: the test suite pins the invariants |
| The sweep fails | the tick step fails, policy 3 | the next tick; the step is idempotent |
| A model change | none needed | every stored week recomputes on its owner's next read |
| A stale or wrong week after a scoring bug | the digest catches any rescore of the days | rescore the days; or `DELETE FROM ryft_age_weeks WHERE user_id = …` (derived, rebuilt on read) |

## 11. Migration and rollback

- **Order:** 0083 and 0084 run with the deploy (`migrate` job first). Both additive; the flag ships enabled at
  0 % with an empty allow-list, and `NamesRyftAge` is empty, so no environment can compute or store an age
  until the January version (tests inject the list; the smoke asserts the `403`, D332's pattern).
- **Rollback of PR B:** turn `age.enabled` off (`PUT /v1/admin/flags/age.enabled`), revert, let `deploy.yml`
  ship. The table and the flag row stay (no down-migration). An image without this code does not erase rows on
  a withdrawal; so after a rollback the operator runs `DELETE FROM ryft_age_weeks;` (every row is derived and
  rebuilt on read after a roll-forward; OPERATIONS → RYFT Age). The account-deletion cascade works in any image.
- **Rollback of PR A:** revert; the `details` key is ignored by every reader, the age reports the zone component
  `missing`, and the digest recomputes the affected weeks.
- **Model rollback:** the equality rule recomputes stored weeks to the older version on the next read.

## 12. Test strategy

- **Store** (one throwaway Postgres): grants and RLS (`roles_test.go`); deletion (`delete_test.go`, D330's catalog
  test unchanged and green); the merge drops and counts `from`'s rows; `RevokeConsent` erases; the sweep erases on
  a non-naming grant, a missing birth year and the under-18 weeks, and keeps the rest; `UpdateUserAt` takes
  `lockApply` on a birth-year change and erases only the under-18 weeks; the CHECKs refuse a row under 18 and
  `ageStoreError`'s string holds no value.
- **The write's recheck**, each reproduced red first: a withdrawal, a re-grant (same version, new id) and a
  birth-year change committed between the snapshot and the write store nothing (as
  `TestUpsertDailyScoreActiveMinNeedsCurrentGrant`); a held `lockApply` gives `200` within 500 ms and saves
  nothing.
- **Idempotency (D100):** the same `GET` twice writes once (`computed_at` unchanged the second time); two
  concurrent `GET`s leave one row per week; a rescored day recomputes exactly the weeks whose window holds it; a
  model change recomputes all; the 52-week cap and the 12-week backfill.
- **Route:** the gate order as a table test (beta, 404, `birth_year_missing`, `unavailable` whose body is exactly
  `{"status":"unavailable"}` with **no statement on a health table** (a pgx query tracer, as D311's
  `TestDaysRecoverySamplesAreNotReadWithoutACoveringGrant`), `403` under `CONSENT_ENFORCE=off`, locked with
  progress, `preliminary`, `ok`); no VO₂ max read without a `NamesProfileBody` consent (tracer); check-in nights
  only with `recovery.checkin`; the no-outflow test of section 9; no entitlement read.
- **Model lists:** `NamesRyftAge` is empty; every version in it is in `NamesProfileBody`; every privacy version
  from the first naming one on is in it (D332's drift test against `privacy-versions.json`).
- **Numbers:** the scientist's vectors (D333–D335) in the pure functions; a synthetic 90 days whose components sum
  to the delta.
- **Smoke:** `GET /v1/age` with the flag on for the smoke account answers `403 consent_required`, never `200`,
  until January; with it off, `404`.

## 13. Docs to update

`docs/API.md` (api-contract-owner: the route, the shapes, `history[]` as the export, the order of section 7, the
flag, the zone key's consent rule), `docs/SUPABASE.md` (the table row and grants), `docs/OPERATIONS.md` (RYFT Age:
the flag, the sweep, `DELETE FROM ryft_age_weeks` as the reset, the rescore after January, the merge rule),
`docs/OBSERVABILITY.md` (the line, the tick step), `docs/RYFT_AGE.md` and `docs/SCORING.md` (scientist),
`docs/STATUS.md` (lead), `store/locks.go`'s comment (`lockApply` now also covers a birth-year change and the
RYFT Age write), and the January privacy PR (section 9).

## 14. Open questions for the lead

1. **The gate order** puts `birth_year_missing` and `unavailable` before `403 consent_required` (section 7),
   against the brief's list. Accept, or keep the brief's order and let a minor without consent see a `403`?
2. **The headline:** the newest closed week (stable for seven days, the paper's cadence) or a live window ending
   today (D335). Storage supports both; the live one is never stored.
3. **Filling the zone value after a grant:** the app's `POST /v1/recompute` (chosen, no server change) or the
   server queuing a rescore on the grant (D311's open item). "Needs you" changes: the rescore after PR A fills no
   zone value; the one that matters runs after the January version is in force.
4. **The key's name:** the capitalised name of this value is another wearable maker's feature name. D334 and the
   contract should pick a neutral key and copy (the policy text above says "minutes at a moderate or higher heart
   rate").
5. **The flag-off export gap:** while `age.enabled` is off for an account, its stored weeks are not readable in
   the app (on request only, §9). Accept, or erase the rows when the flag goes off for good (an operator step).
6. **Granularity:** a user can stop RYFT Age's rows only by not opening it, withdrawing all consent, or asking
   support. Worth a line for the legal review (RFT-155): is a per-feature switch needed?
7. Should sick or injured periods (D332) leave their days out of the window? The scientist's call; storage is
   unaffected.

---

## D336 — RYFT Age: the weekly rows, `GET /v1/age`, the gates, consent, deletion and export (RFT-141, 2026-11-30)

- **Context:** RFT-141 serves RYFT Age (`GET /v1/age`) behind a new flag: an age in years from 90 days of
  stored habits and fitness, with the years per input, a range, a confidence, a what-if and a weekly history
  (the model, the window rules and the confidence are D333–D335). This entry decides storage, the writer, the
  gates, consent, deletion, merge, export and rollback. Design: `docs/work/2026-11-30-ryft-age-platform/design.md`.
- **One row per account and closed week, `ryft_age_weeks`** (migration 0083): keyed `(user_id, week_end)`, the
  week's last local day (v1: the ISO Sunday; the table does not fix the weekday and each row records its window,
  so D333's rules can move without a migration); `status` (`ok`/`preliminary` only), `chronological_age`, `age`,
  `delta` and the interval as unrounded doubles, `confidence`, `valid_weeks`, `components` (jsonb, the Go type),
  `model_version`, `inputs_digest`, `computed_at`. A foreign key to `users` with cascade; `ryft_api` alone, CRUD;
  RLS as 0082. **`CHECK (chronological_age >= 18 AND age >= 18)`** makes "nothing stored under 18" a database fact.
  No sex, weight or birth year is copied into a row (a clear, D316, must not survive elsewhere). Locked results,
  the open week, the what-if and the trend are never stored.
- **The api writes on read** (not scoring, not a tick): scoring has no grant on check-ins (D293) and a day sits in
  13 weekly windows; a tick would compute for accounts that never look, inside its 45 s budget. `GET /v1/age`
  reads one snapshot (the rows, at most 454 day rows' input columns, the check-in nights, the newest VO₂ max per
  week, the profile; no raw heart rate), backfills up to twelve closed weeks on the first read, and runs the
  model only for **due** weeks: no row, another `model_version` (equality, so a rollback recomputes too), or an
  `inputs_digest` (SHA-256 of the week's gated input vector) that no longer matches. The bootstrap is seeded by
  `(user_id, week_end, model_version)`, so equal inputs give an equal row. The write takes `lockApply` with
  `lock_timeout` 500 ms, rechecks the admitting grant (`sameGrant`) against `NamesRyftAge` and the birth year,
  upserts the due weeks, deletes considered weeks that no longer have an age and rows beyond the newest 52. Busy,
  a changed grant or birth year, or a failed write: the response is still served, nothing is saved, one fixed line
  `ryft age weeks not saved` with a closed `reason`. A failed input read is `503`, nothing written. **No event:**
  nothing consumes the rows (no outbox row, no topic); idempotent by the conditional upsert (D100).
- **Order of the checks:** the beta gate (middleware; the route is not in `gateOpen`), `400` (a malformed query,
  if any), the flag's `404` without a code, `200 locked` `birth_year_missing`, `200 unavailable` under 18 (body
  `{"status":"unavailable"}` only; no health table read), `403 consent_required` (ignores `CONSENT_ENFORCE`), then
  `locked` `not_enough_data` with progress, `preliminary` or `ok`. The two account checks precede consent because a
  minor must see nothing, not a consent screen, and a hidden feature does not ask for consent first (D332).
- **Consent:** one new code list, `model.NamesRyftAge`, empty until the January version adds itself in the same PR
  as its text (D306, D332); every version in it is also in `NamesProfileBody` (a test). Per input: VO₂ max only
  under a `NamesProfileBody` consent (D311), sex and weight as D306/D315 resolve them, check-in nights only while
  `recovery.checkin` is on (D299); otherwise the fitness component is `missing` with `needs`. Nothing depends on
  RYFT Plus.
- **The per-day active-zone minutes are stored only under a `NamesRyftAge` consent,** by D311's mechanism (the
  pass's grant, rechecked under `lockApply` in `UpsertDailyScore`; served on the day routes only under a covering
  consent). 2026-11-28 does not name the value, storing is processing, and D311 P1 gated `active_min` on the same
  grounds. Days scored before the grant fill when rescored: the app sends `POST /v1/recompute` for 180 days after
  the grant, and the owner rescores once the January version is in force.
- **Withdrawal erases.** `RevokeConsent` deletes the account's rows in its transaction: they are derived, a 403
  hides them, and keeping them would be data the user can neither see nor export (D332's blocker). A grant of a
  non-naming version, a missing birth year and weeks under 18 are erased by a **sweep**, one idempotent statement in
  the api's tick (the version list passed from Go), which is also the net for a rollback image. A `PATCH /v1/me`
  that changes `birth_year` takes `lockApply` and erases the weeks that are under 18 with the new year; the digest
  recomputes the rest. **The flag off** keeps the rows, unread and unwritten. **A merge** drops `from`'s rows
  (counted; derived) and `to`'s recompute after the caller's rescore. **Deletion:** `eraseUser` and the cascade;
  D330's catalog test covers the table by its foreign key.
- **Export:** `history[]` lists every stored row (at most 52) with every stored value but the digest; the app's
  export reads it. While the flag is off for an account, the weeks are available on request (privacy §9).
- **No outflow:** no age, delta, interval, status, component, input value, week date or birth year in log
  attributes, error strings (`ageStoreError` hides a CHECK violation's row), metric labels, traces, push, admin
  views or analytics events. No new production metric or policy: write failures log at `ERROR` (`ryft_errors`), the
  sweep fails its tick step (policy 3).
- **The January privacy version** names RYFT Age in §2 (until it ships), §3 (what is computed, from which inputs,
  the per-day zone minutes, from 18; the birth year's and the sex and weight's new use), §5 (explicit consent), §8
  (one value per week, at most 52; erased at a withdrawal and, for weeks under 18, at a birth-year change), §9 (the
  export), §11 (not under 18), §12 (information, not a decision) and §13; the lines are in the design note. Its PR
  adds its version to `NamesRyftAge` and `NamesProfileBody`.
- **Flag:** `age.enabled`, enabled at 0 % with an empty allow-list (migration 0084, `ON CONFLICT DO NOTHING`).
- **Rejected:** scoring as the writer (no check-in grant, 13× write amplification); a weekly tick (budget, computes
  for everyone); keeping rows after a withdrawal (D332's way for user input; these are derived); storing the zone
  value for everyone (D311 P1); timestamps for staleness (a scoring commit racing the snapshot is missed; the digest
  is not).
- **Rollback:** the flag off, revert, deploy; the table and the flag row stay (additive, no down-migration); the
  operator runs `DELETE FROM ryft_age_weeks;` because an older image does not erase on a withdrawal. PR A's key is
  ignored when reverted. Migration 0085 is not used.
