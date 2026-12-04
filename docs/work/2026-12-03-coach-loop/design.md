# A3 design · the brief for every producer, the decision log, the guardrail (RFT-170)

platform-architect, 2026-12-03. Ticket 3 of `plan.md`. Binding inputs: D358 ("Every producer runs the same check"),
D360 (plan-side variants), D361 items 1–5, D376; API.md → `GET /v1/coach/decisions`, Push notifications, consent;
SCORING.md → Daily brief. Numbers: migrations **0097**, **0100**; decisions **D379**, **D380**. No scoring
`ModelVersion` bump; the **coaching** version moves to `1.3.0`.

## 1. Problem and constraints

Three producers outside `GET /v1/coach/brief` need the same brief: the decision-log writer (D361), the `MORNING_SCORE`
body and `COACH_GUARDRAIL` (D358). Today the brief is built in `cmd/api` (package main) from handler helpers.
Constraints: one operator, beta budget (no new service, prefer no new topic); GDPR Art. 9 (no brief value in an
event, a log line or a metric label; erasure must hold against replays); additive schema; Terraform is the owner's.

**Fact the design rests on.** COACH_GUARDRAIL needs the fuel term (`avail` on complete days, the fuel gate), so the
service that sends pushes must compute the brief, and so it must read the brief's inputs, the nutrition schema included. Nothing
else can tell notify "send a guardrail" without putting a health fact on Pub/Sub. That decides where the writer goes.

## 2. Options (where the log is written)

| | A. notify writes, `scored` reused (chosen) | B. new topic `ryft-coach-due` → api | C. new topic → scoring |
| --- | --- | --- | --- |
| Terraform | none | topic, push sub, DLQ + hold, IAM: owner apply first | same as B |
| Grants | notify reads the brief inputs (0100) | api has them; **notify still needs them** for the guardrail | scoring + notify both need them |
| Moving parts | 1 tick step in scoring, 1 in notify | + a consumer in api, a DLQ, alert rows | + a consumer, a DLQ |

B and C don't remove notify's grant expansion, and they add a topic. **A** reuses the `scored` event, which is
already published through scoring's outbox at exactly the `MORNING_SCORE` moment and already consumed by notify.

## 3. Choices (each binding for Codex)

1. **`internal/coach`** owns the brief assembly. api, notify and the log writer call one function.
2. **notify is the coach producer.** It writes the decision rows and outcomes, picks the morning body and sends
   `COACH_GUARDRAIL`. It gets `PRIVACY_POLICY_VERSION` + `RequirePolicy` and the read grants (0100). scoring computes
   no brief value and gets no policy env.
3. **Triggers are the existing `scored` event.** scoring enqueues, in one transaction, a due marker, the pending
   records and the outbox row. This happens at the morning hook and, for the end-of-day fallback, in a new scoring tick step.
   The body is `model.ScoredEvent` plus an additive `due` field (`""` | `"end_of_day"`).
4. **Pending records are the work; events are nudges.** A delivery for `(user, X)` drains every pending record of
   the user with `day ≤ X`, ordered `(day, kind)` with `row` before `outcome`. A lost or late event is healed by the next one.
5. **A due marker table** fixes each day's due moment. It survives withdrawal, so the end-of-day fallback can't
   rebuild an erased day (D361 item 2). There are three tables in 0097, and the grant expansion is its own file, 0100.

## 4. Where the brief is assembled: `internal/coach`

**Moves out of `cmd/api`** (moved, not copied; the day read calls the moved code, so D331's range can't drift):
`readCoachBrief` → `coach.Coach.Day`; `assembleCoachBrief`, `briefSetup`, `briefYesterday`, `briefMorningInput`,
`statusOnDay`; `trainingLoadInputs` (`days.go`) → `coach.TrainingLoadInputs`; `targetRecovery`,
`shortRecoveryHistory` (`today.go`); `sleepPlanHistoryEnd`, `loadLocation` (→ `coach.Location(tz)`, the cached
`sync.Map`); `effectiveStatusPeriods` (→ `coach.StatusPeriods(ctx, st, user, from, to, policy)`). Add `internal/coach`
to the package map (`scripts/pkgmap.sh`): it may import `model`, `scoring`, `periodization`, `store`, `flags`, `localday`.

```go
package coach
type Store interface { // *store.Store implements it
	Flags(ctx) ([]model.FeatureFlag, error)
	CoachSubject(ctx, user uuid.UUID) (model.User, error) // id, tz, birth_year, sleep_base_min, current consent (+ID)
	CoachBriefMorning(…); TrainingLoadDays(…); TrainingLoadWorkouts(…); FirstCompletedSessionStart(…)
	ConsentedStatusPeriods(…); StoredNights(…); ScoreHistory(…); ReadCoachBriefNutrition(…)
	CoachDecision(ctx, user uuid.UUID, day string) (*model.CoachDecision, error) // yesterday's row (A3)
}
type Policy struct {
	Version     string            // PRIVACY_POLICY_VERSION in force: the Nutrition pilot check
	NamesStatus func(string) bool // model.NamesAthleteStatus (tests override)
	NamesLog    func(string) bool // model.NamesCoachDecisions (tests override)
}
type Coach struct { St Store; Policy Policy; Now func() time.Time }
type Result struct {
	Brief           model.CoachBrief
	Plan            *model.CoachingPlan // the plan served for the day, the brief's variant applied; nil without one
	YesterdayStatus string              // D-1's status as counted (D332), for the outcome
	GuardrailOpen   bool                // the period walk reached its window's first day (§9)
}
func (c Coach) Day(ctx, u model.User, all []model.FeatureFlag, day string, explicit bool) (Result, error)
```

- **What stays in the handler:** query parsing, `400`/`422`, the flag `404`, the `503` with
  `coachBriefUnavailable`'s SQLSTATE/class log line, and `userOf(r)`. The handler calls `coach.Day(ctx, userOf(r), all, day, explicit)`.
- **Clock:** `Coach.Now` (api: `h.coachingNow`; notify: `Service.Now`). **Location:** `coach.Location(u.TZ)`.
  **Flags:** the caller reads `St.Flags` once per request or message and passes them. **Consent policy:** `Policy`,
  built at start from `config.Beta.PrivacyPolicyVersion` (api, notify).
- **The one producer check (D358).** `store.NutritionPilotGrant(c *model.Consent, version string) *model.Consent`
  returns `c` only when `version != ""` and `c.PolicyVersion == version`. `coach.Day` is its only caller for the brief.
  api's `n2rConsented` becomes a call to it. `ReadCoachBriefNutrition` keeps its `sameGrant` recheck inside its snapshot.
  So every producer (route, writer, outcome, guardrail, the daily-briefing variant) passes one check, at the store, under one snapshot.
- **`yesterday` from the log:** `stance` and `effect` come from D−1's row only when the current grant names the log
  (`Policy.NamesLog`) **and** the Nutrition check passes (D358 + D361 "served either way"). `effect` is the
  scoring-scientist's pure function (seam `scoring.BriefYesterdayEffect`). The row is read with `CoachDecision`.

## 5. The decision log

```mermaid
sequenceDiagram
  participant S as scoring (persist / tick "coach due")
  participant DB as Postgres
  participant PS as Pub/Sub ryft-scored
  participant N as notify /push/scored
  S->>DB: tx: lockApply · due marker (X) · pending (X,row),(X-1,outcome) if admitted · outbox scored{user,day[,due]}
  S->>PS: outbox Flush (tick Sweep as fallback)
  PS->>N: scored{user_id, day}
  N->>DB: read pending ≤ X (day, kind)
  N->>N: coach.Day(...) per record, outside the lock
  N->>DB: tx: lockApply · current grant == pending grant == brief grant · names log · insert row / update outcome · delete pending
  N->>N: MORNING_SCORE (body by flag), then COACH_GUARDRAIL (not for due=end_of_day)
```

**Enqueue** (`store.EnqueueCoachDue(ctx, user, day X, at *time.Time, trigger, emit func(pgx.Tx) error)`; `at` nil = the
database clock), in one transaction:
1. `lockApply`; `todayRecommendationOn(tx, user)`. If the flag is off, only `emit` runs (the existing `scored` row).
2. `INSERT INTO coach_decision_due … ON CONFLICT DO NOTHING RETURNING`. If nothing was inserted, X's due moment is already
   fixed: only `emit` runs.
3. Admission: `current := currentConsent(tx)`; admitted iff `current != nil && NamesLog(current.PolicyVersion) &&
   current.GrantedAt < due_at`.
4. If admitted: insert pending `(X,'row',current.ID)`. Insert pending `(X−1,'outcome',current.ID)` when a row or a
   pending row exists for X−1. Insert pending `(X,'outcome')` too when X+1's marker already exists (the sweep ran late).
   Every insert is `ON CONFLICT DO NOTHING`.
5. `emit` inserts the outbox row (`outbox.Insert(tx, publisher, events.Scored(ev))`), the `Emit` pattern of `apply.go`.
   Then commit, then `Outbox.Flush`.

**Triggers.**
- *Morning:* `cmd/scoring` `onScored` calls `EnqueueCoachDue(user, D, nil, "scored", emit)` in place of
  `pub.PublishScored`. That is the hook `MORNING_SCORE` already uses (`written.FirstRecovery && asleep > 0 && D == today`).
  The due moment follows the push's moment by construction (see §15, item 1).
- *End of day (row of X, outcome of X−1):* a new scoring tick step, **`coach due`**, runs before `scoring pass` so
  that the pass can't starve it. It runs only when `model.CoachDecisionPolicyVersions()` is non-empty. Candidates
  are `store.CoachDueCandidates(versions)` (users whose current grant is to a naming version), filtered by
  `flags.Enabled(today.recommendation)`. For X in today−3 … today−1 (user-local), it calls
  `EnqueueCoachDue(user, X, endOf(X), "end_of_day", emit{due:"end_of_day"})`, where `endOf(X) = localday.DayStartIn(X+1, loc)`.
  **Bound:** the end of X plus one tick (15 min) normally. Missed ticks are covered for 3 days; after that X gets no
  row (documented). The same step prunes markers older than 7 days.
- A late sync after the end of X can't queue X: the hook fires only for today, and the marker is fixed.

**Writer** (`coach.Coach.Drain(ctx, user, upTo X)`, called by notify for every `scored` event):
- Read the pending records with `day ≤ X`, `(day, kind)`. For each: refuse `day < today−399` (user-local; this is a late DLQ
  redrive): delete the pending record and write nothing.
- *row:* `coach.Day(day, explicit=true)` outside the lock (`stale` false, `as_of` = now). Then
  `store.WriteCoachDecision(ctx, user, day, decision, briefGrant, names)`: `lockApply`, `current := currentConsent`.
  Write only if the pending record exists, `sameGrant(current, pending)`, `sameGrant(current, subject's consent used
  for the brief)` and `names(current.PolicyVersion)`. Then `INSERT … ON CONFLICT (user_id, day) DO NOTHING` with
  `grant_id = pending.grant_id`, delete the pending record, commit. If the pending record exists but the grant
  differs from the brief's (a rebind in between): return a retryable error (nack; the redelivery recomputes). If
  the pending record is gone (withdrawal): no-op.
- *outcome:* computed from `coach.Day(day+1, explicit=true)`: `strain`, `energy_kcal` and `energy_target_kcal` from its
  `Yesterday` (so the target is the one D closed with, "as `CoachYesterday`", under the same Nutrition check);
  `athlete_status` from `Result.YesterdayStatus`. `store.WriteCoachOutcome` uses the same lock and checks, then
  `UPDATE … SET outcome=$, final_at=now() WHERE user_id=$ AND day=$ AND outcome IS NULL`. **It never inserts.** If
  no row exists and a pending row record exists, it returns a retryable error. If neither exists, it deletes the
  pending record.
- Memoize `coach.Day` per day within one drain. **Budget:** stop after 40 s with a retryable error, so the
  redelivery continues (notify's request timeout is 60 s).
- **Idempotency:** the pending record is consumed in the writing transaction. `ON CONFLICT DO NOTHING` and
  `outcome IS NULL` guard the row. A replay finds nothing to do (D100).
- **Logs:** a failed write logs `op` `coach_log_write` plus SQLSTATE or class (D376's rule). There is no day, no kind and no brief.

**Retention** (notify tick step **`coach log retention`**, after `stale check`): `DELETE FROM coach_decisions d USING users u
WHERE d.user_id=u.id AND d.day < (now() AT TIME ZONE u.tz)::date − 399`. The same statement runs for pending records.
It deletes at most 5,000 rows per tick and loops on the next tick.

## 6. Tables and grants

**0097_coach_decisions.sql** (tables, RLS, the log's own grants):

| Table | Columns | Keys / checks |
| --- | --- | --- |
| `coach_decisions` | `user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE`, `day date`, `brief jsonb NOT NULL`, `model_version text NOT NULL`, `coaching_version text NOT NULL`, `written_at timestamptz NOT NULL DEFAULT now()`, `outcome jsonb`, `final_at timestamptz`, `grant_id bigint NOT NULL REFERENCES consents(id) ON DELETE CASCADE` | PK `(user_id, day)`; `CHECK (jsonb_typeof(brief)='object')`; `CHECK ((outcome IS NULL) = (final_at IS NULL))`; index `(day)` for retention |
| `coach_decision_pending` | `user_id … ON DELETE CASCADE`, `day date`, `kind text CHECK (kind IN ('row','outcome'))`, `grant_id bigint NOT NULL REFERENCES consents(id) ON DELETE CASCADE`, `queued_at timestamptz DEFAULT now()` | PK `(user_id, day, kind)`, separate from `outbox` |
| `coach_decision_due` | `user_id … ON DELETE CASCADE`, `day date`, `due_at timestamptz NOT NULL`, `trigger text CHECK (trigger IN ('scored','end_of_day'))` | PK `(user_id, day)`; no health value, kept 7 days |

RLS is enabled on all three, with one policy per table `TO <the roles granted below> USING (true) WITH CHECK (true)` (0015's
service pattern). `anon`/`authenticated` get nothing. Grants:

| Role | `coach_decisions` | `coach_decision_pending` | `coach_decision_due` |
| --- | --- | --- | --- |
| `ryft_api` | SELECT, UPDATE (grant_id, user_id), DELETE | SELECT, UPDATE (grant_id), DELETE | SELECT, DELETE |
| `ryft_scoring` | SELECT (user_id, day) | SELECT, INSERT | SELECT, INSERT, DELETE |
| `ryft_notify` | SELECT, INSERT, UPDATE (outcome, final_at), DELETE | SELECT, DELETE | — |

**0100_coach_producer_grants.sql** (the privilege change in one reviewable file):
- `ryft_notify` gets read-only access: USAGE on schema `nutrition`, EXECUTE on `nutrition.account()`, and SELECT on exactly the
  tables and columns that the moved code's queries read. Codex derives them from `CoachBriefMorning`, `TrainingLoad*`,
  `StoredNights`, `ScoreHistory`, `ConsentedStatusPeriods`, `ReadCoachBriefNutrition`/`loadCoaching`, `CoachSubject` and
  `feature_flags`, column-scoped on `users` and `daily_scores` as in 0015. It also gets SELECT policies
  `TO ryft_notify USING (user_id = nutrition.account())` on each nutrition table it reads, mirroring api's.
  **No** INSERT/UPDATE outside §6's table.
- `ryft_scoring`: SELECT on `feature_flags` (if absent).

**Coverage.** *Deletion:* all three tables are FK-anchored, so `TestDeleteUserCoversEveryUserKeyedColumn` passes with no
exception entries, and `TestDeleteUserLeavesNoUserKeyedRow` seeds a row in each. *Export:* `GET /v1/coach/decisions`
serves `day, brief, model_version, coaching_version, written_at, outcome` (with `final_at`) and never `grant_id`. The
markers and pending records are operational, carry no health value and are not exported (like `outbox`).
*Merge* (`merger.run`, next to `moveStatusPeriods`, reading the target's consent **before** the consent copy):
delete the source's pending records ("dropped, never rebound"). Move rows only if the target's current grant names
the log, with `NOT EXISTS same day` and `grant_id = target grant`; otherwise drop them. Source markers are dropped. Each
appears in `MergeResult.Tables`.

## 7. Consent (D361 items → code)

- `model.NamesCoachDecisions(version)` over `coachDecisionPolicyVersions = ""` and `CoachDecisionPolicyVersions()`. There is
  a drift test that every listed version is in `athleteStatusPolicyVersions`. The store takes the function as a field,
  `Store.CoachLogNames` (default `model.NamesCoachDecisions`, which tests override). The check ignores `CONSENT_ENFORCE`.
- Item 1: pending table (§6), payload `{user_id, day[, due]}`. Item 2: marker + `GrantedAt < due_at` (§5).
  Item 3: the writer checks (§5); the row keeps `grant_id`.
- Item 4: `grantConsent` changes to `INSERT … RETURNING id`, then calls `rebindCoachPending(tx, user, id, version)`:
  `UPDATE coach_decision_pending SET grant_id=$id` if the version names the log, else `DELETE`. Rows are untouched. The
  merge's consent copy calls the same helper. The early return for an unchanged version leaves pending bound (same grant).
- Item 5: `RevokeConsent`, in its transaction, also runs `DELETE FROM coach_decisions` and `DELETE FROM coach_decision_pending`
  for the user, plus `DELETE FROM notifications_sent WHERE category='COACH_GUARDRAIL'` (D380). Markers stay.

## 8. Plan-side variants (D360; the scientist builds the arithmetic)

- **Seam.** `periodization.BriefBasis` (JSON-tagged; the inputs the variant functions need that `model.CoachingPlan`
  lacks: mass, maintenance, deficit, the `REST` carbohydrate floor and target, the fat floor; the scientist fixes the
  fields) and `periodization.BriefVariant(plan, basis, decision, class) model.CoachingPlan`. The decision is
  `none|loosened|paused`, the reason is `signals|availability`, and the class is `REST|ZONE2_LOW|MODERATE`.
- **Frozen rows** (`captureCoachingDay`) save `brief_basis` beside `recovery_off`/`protective` in `frozenPlan`, and
  `brief_basis_recovery_off` when the scientist's basis depends on readiness. They save bases, not plans, because the class
  depends on the brief's range, which only exists at read time. Materializing every variant would mean 18 plans per row.
- **Readers.** `frozenCoachDay.plan()` and `protectivePlan()` are unchanged and stay rule-independent: `ref(d)`, the N2R
  budget, `writeCoachingEvaluation`'s adherence and `model_evaluation_logs` read only them. A new `briefPlan(withRecovery,
  sick, decision, class)` serves the brief. The protective plan wins (the plan's own reasons come first). A row
  without `brief_basis` (before 1.3.0) needing a variant takes the live walk, as D376 r1 does for a missing
  protective plan. The bounded frozen path (D376) is kept only while the fuel gate is closed. With the gate open,
  `avail` needs per-day intake, carbohydrate and strain, so the live walk runs.
- **`GET /v1/coaching/daily-briefing`:** when `today.recommendation` is on for the account, the handler runs
  `coach.Day(local_date, explicit)` and replaces `out.Plan` with `Result.Plan`. Loosened → `deficit_suspended` false
  and reason `null`. Paused by signals → true, `signals`. Brief `RED` → true, `availability`. The variant sets these
  fields. Flag off: unchanged. This accepts a second coaching walk on that route.
- `coachingModelVersion` → `"1.3.0"`; **add `"1.3.0"` to `seedingModelVersions`** (expenditure is unchanged, or new
  rows would stop seeding forecasts).
- **`since`** (seam `scoring.GuardrailPeriod(avail [14]string) (since int, open bool)`, D−13 … D, `""` for a day
  without `avail`). It extends the brief's intake read to D−19 so that each of the 14 days has its window. A run that
  reaches D−13 without a `GREEN` gives `since` = its first Y/R day in the window and `open` true. API.md gets the
  bound as a changelog clarification.

## 9. Notifications

- **Morning body:** `notify.Morning(…, brief bool)`. With `brief` true: body `MORNING_SCORE_BODY_BRIEF`, `BodyArgs`
  nil, the title unchanged. `brief = flags.Enabled(all, today.recommendation, user)`. "The day has a brief" is implied
  by `MORNING_SCORE`'s own precondition, today's wearable recovery, which is `briefMorningInput` (pinned by a test), so
  the morning push never computes or waits on the brief, and a failing brief read can't hold it back.
- **Handler order** for `scored`: (a) `Drain` (error kept); (b) `morning` (may `Defer`); (c) `guardrail`. A `Defer`
  wins (the redelivery reruns a and c, which are idempotent), else `errors.Join(a, b, c)`. With `due="end_of_day"`
  only (a) runs. In the morning it counts nothing as `stale`.
- **`COACH_GUARDRAIL`:** only on the morning path, for today, with the flag on and `Allowed(prefs, COACH_GUARDRAIL)`.
  `coach.Day(today)` then decides: it sends if `Brief.Guardrails` is non-empty. `since` = min of their `since`
  values. Quiet hours: `Defer` until they end if that is still today, else drop (no claim is taken, so the next
  morning in the period sends). **Once per period:** `store.ClaimGuardrail(user, D, since, open)`:
  `INSERT INTO notifications_sent … SELECT … WHERE NOT EXISTS (COACH_GUARDRAIL row with day >= (open ? D−60 : since))
  ON CONFLICT DO NOTHING`. `notifications_sent` is the existing table, with no migration, and `ReleaseNotification`
  undoes it on an APNs failure. `since` is stable from `YELLOW` to `RED` (same period), and a `GREEN` day moves it
  past the previous send. Days with an `UNKNOWN`/missing `avail` neither start nor end the period.
  `notify.Guardrail(day, now)`: title/body keys with no args, URL `/day/<D>`, collapse `COACH_GUARDRAIL-<D>`,
  `Expires` now+6 h (not in `Expiration()`'s immediate list). Catalog: the three keys in en/de from API.md.
- **No outflow:** `deliver`/`sendAll` take a `redact` flag. For `COACH_GUARDRAIL` the `push`, `apns refused` and
  `binding changed` lines write `category` `"coach"`, and `ryft_push_notifications_total` uses label `coach`. No line
  carries a stance, range, status or guardrail code.
- **"Served"** = the flag `today.recommendation` is on for the account (the brief's own flag; no new flag).
  `model.NotifyCategoriesFor(served bool)` drives `GET /v1/me`'s `categories` and `PATCH /v1/me/notifications`'
  validation (`cmd/api/push.go:85`: `422` when not served). Stored preferences stay if the flag goes off.
- notify: `config.LoadBeta()` + `RequirePolicy()` in `Load`; `deploy/run/notify.yaml` gets
  `PRIVACY_POLICY_VERSION: "${PRIVACY_POLICY_VERSION}"`; in `check_cloudrun.py`, `PLAIN["notify"]` adds
  `"PRIVACY_POLICY_VERSION": None`, plus a test in `scripts/tests`. Raise notify's memory to `512Mi` (template + `EXPECT`),
  because it now runs the coaching walk.

## 10. Failure modes

| Failure | Observed by | Recovery |
| --- | --- | --- |
| Outbox row not relayed | the tick Sweep; "Event backlog" alert | automatic; the row persists |
| A writer error repeats | DLQ hold "Dead letters held"; `coach_log_write` line | fix, then `scripts/dlq.sh` replay (idempotent; 399-day guard) |
| `coach due` / retention step fails | `tick` result `error` → "Tick missing" after 45 min | the next tick; 3-day lookback |
| Withdrawal during a write | none needed | the lock recheck writes nothing |
| notify OOM / timeout on the walk | Cloud Run 5xx on `/push/scored`, backlog alert | 40 s drain budget, 512Mi, retry |
| Pending records stuck (no later event) | OPERATIONS query: `pending` older than 26 h | the next morning drains them; the operator can `dlq.sh` |

Runbook lines go in OPERATIONS.md → GCP → "Coach decision log" (the two queries, the redrive). No new alert policy:
the existing DLQ, backlog and tick alerts cover every new part, so there's no Terraform change.

## 11. Tests the draft must contain

*store (DB):* `TestEnqueueCoachDueFixesTheDueMoment` (morning then sweep → one marker, one pending; a late scoring
of X after its end queues nothing) · `TestEnqueueRefusesGrantAfterDue` · **`TestCoachLogWithdrawRegrantReplay`**
(D361 scenario 1: write under A → withdraw → regrant B → replay the event, run the end-of-D sweep, a late first scoring →
`GET /v1/coach/decisions` `[]`) · **`TestCoachLogOutcomeAcrossReconsent`** (D361 scenario 2: row, outcome queued under A,
accept naming B with no withdrawal, deliver the outcome twice → one row, one outcome) · `TestCoachLogReplayWritesNothingNew` ·
`TestCoachLogRecheckUnderLock` (withdrawal injected between compute and write → no row) · `TestOutcomeNeverInserts` ·
`TestCoachLogRefusesDayOlderThan399` · `TestCoachLogRetention` (today−400 deleted, today−399 kept; one request with
`from` = today−399 returns all) · `TestRevokeDeletesLogKeepsMarkers` · `TestGrantRebindsOrDropsPending` ·
`TestMergeCoachLog` (pending dropped; rows only into a naming target, with its `grant_id`; same day → target kept) ·
delete coverage (extend both tests).
*db:* `TestServiceRoleGrants` updated; `TestCoachProducerAsNotifyRole` (`coach.Day` and `Drain` run as `ryft_notify` on a
migrated DB; `ryft_notify` can't write the nutrition tables or `daily_scores`).
*model:* `TestNamesCoachDecisionsEmpty`, `TestCoachDecisionVersionsNameAthleteStatus` (drift).
*coach:* `TestDayEqualsRoute` (the nine fixtures and E15d through `coach.Day` = the route) ·
`TestProducerCheckFailsClosed` (`Policy.Version` empty or not the grant's → `fuel` null, `consent`, `guardrails` `[]`) ·
`TestYesterdayNeedsNamingConsent` (E17b plus a non-naming grant → `stance` null, `effect` `[]`).
*notify:* **`TestMorningBriefBodyByteEqual`** (the five stances at recovery 72 → identical payloads; flag off → the
readiness bodies byte-unchanged) · `TestMorningScoreImpliesBriefMorningInput` · **`TestGuardrailYellowYellowVsYellowRed`**
(the full sequences byte-equal; one guardrail on day 1, none on day 2) · `TestGuardrailPeriod` (GREEN ends it, UNKNOWN or
missing neither starts nor ends it; a late gate sends once; a flapping gate sends once; `open` with a send ≤ 60 days back
blocks) · `TestGuardrailQuietPrefsExpiry` · `TestEndOfDayScoredSendsNoPush` · `TestNoCoachValueInLogs` (captured
slog: no `COACH_GUARDRAIL`, stance, range, status or day on a coach line).
*api:* `TestCoachDecisionsRoute` (400/422, 30-day default, outside the beta gate and whatever the flag, no `grant_id`) ·
`TestDailyBriefingServesBriefVariant` (loosened, three signals, RED, flag off) · `TestVariantsLeaveN2RAndAdherence`
(budget and `model_evaluation_logs` equal with and without `brief_basis`) · the #321 residual
`TestFrozenShownVsRecoveryOff` · `TestGuardrailCategoryServedByFlag` · `TestNewCoachingVersionSeeds` · the golden A3
mask table empty. *cmd/notify:* it refuses to start without `PRIVACY_POLICY_VERSION`.
4.1 invariant 9 maps to: the FK and delete-coverage tests, the retention/export route test, `TestRevokeDeletesLogKeepsMarkers`,
the naming-version drift test and `TestNoCoachValueInLogs`.

## 12. Owner steps, rollout, rollback

- **Terraform: none.** No topic, subscription or IAM change (`go run ./cmd/pubsub-topology -check` stays clean). To confirm:
  `cd infra/gcp && terraform plan` → "No changes".
- **Env:** none by hand. notify's `PRIVACY_POLICY_VERSION` renders from `deploy/run/config.env`. The merge deploys:
  migrate (0097, 0100) first, then the services. No flag moves.
- **Before rows can exist:** the January privacy PR adds its version to `coachDecisionPolicyVersions` and
  `athleteStatusPolicyVersions`, in the same PR as the text.
- **Rollback.** *Before any version names the log:* revert the PR. The tables are empty, and 0097/0100 stay
  (additive). Optionally a forward migration revokes 0100's grants. *After a version names it:* **do not revert
  alone**, because reverted code would neither delete rows on withdrawal nor run retention. Roll back by removing the
  version from `coachDecisionPolicyVersions` (no new rows; withdrawal and retention still run), or revert **with** a
  forward migration `DELETE FROM coach_decisions; DELETE FROM coach_decision_pending;` and a privacy note.

## 13. Docs to update

API.md (changelog: decisions served; `COACH_GUARDRAIL` served behind the flag; categories by flag; the `since` window;
the `MORNING_SCORE_BODY_BRIEF` example gains `"loc-args": []`, see §15) · ARCHITECTURE.md (`internal/coach`; notify as
coach producer) · OPERATIONS.md (runbook) · OBSERVABILITY.md (tick steps `coach due` and `coach log retention`, the
`coach` label) · SUPABASE.md (three tables) · SCORING.md (seams, by the scientist) · D376 "closed by A3" · STATUS.

## 14. Decision drafts

**D379 — The decision log: notify writes it from the `scored` event; pending work, due markers (RFT-170, 2026-12-03)**
- **Context.** D361 fixes what the log is and its consent rules. A3 has to place the writer and the triggers without a
  new topic, and make an erased day impossible to rebuild.
- **Decision.** scoring enqueues and notify writes. The morning trigger is the `MORNING_SCORE` hook, and the
  end-of-day trigger is a scoring tick step (end of X plus one tick, 3-day lookback). Both publish the existing `scored`
  event (`due` field) through scoring's outbox, in one transaction with a due marker (`coach_decision_due`,
  survives withdrawal, 7 days) and pending records (`coach_decision_pending`, grant id). A delivery drains every
  pending record ≤ its day. The writer rechecks under `lockApply`, and the outcome only updates. notify's tick
  deletes rows and pending records older than today−399. The brief moves to `internal/coach`. notify gets read
  grants on the brief's inputs (0100) and `PRIVACY_POLICY_VERSION`.
- **Rejected.** A topic to api or scoring (Terraform, and notify would still need the reads for the guardrail);
  admission by current policy alone (D361 item 1); a marker inside the pending table (a withdrawal would erase it).
- **What moves.** Nothing user-visible until a privacy version names the log. Coaching version 1.3.0 (`brief_basis`
  in frozen rows), still seeding. No scoring `ModelVersion`.
- **Rollback.** §12: revert only while no version names the log; after that, un-name it.

**D380 — The morning body by flag, the guardrail period in `notifications_sent`, one producer check (RFT-170, 2026-12-03)**
- **Context.** D358's two notifications and "every producer runs the same check".
- **Decision.** `MORNING_SCORE_BODY_BRIEF` iff `today.recommendation` (its precondition is the brief's morning input).
  `COACH_GUARDRAIL` is sent from the morning path. It is claimed in `notifications_sent` on the send day, only if no
  claim exists on or after `since` (60 days back when the 14-day walk is open), defers through quiet hours, expires
  after 6 h and is logged and counted only as `coach`. A withdrawal deletes the account's `COACH_GUARDRAIL` claims.
  The category is served per account with the flag. `store.NutritionPilotGrant` is the one Nutrition check. `coach.Day`
  is the only caller for the brief, and notify requires `PRIVACY_POLICY_VERSION`. scoring computes no brief value and
  doesn't get it.
- **Rollback.** Revert. The claims rows stay harmless.

## 15. Findings in D358 / D361 (for the lead)

1. **"First `final`" doesn't exist in code.** `ScoreCoverage`/`status final` is documented in API.md and absent from Go
   (STATUS, `docDrift`). `MORNING_SCORE` fires on the first recovery with sleep for today. The design binds the due moment to
   that hook, so the two can't diverge when `final` lands.
2. D358 names "notify and scoring" for `PRIVACY_POLICY_VERSION`. In this design only notify produces brief data.
3. The API's `MORNING_SCORE_BODY_BRIEF` example omits `loc-args`, but `Message.Payload` always writes `"loc-args": []`.
   Fix the doc, not the payload (every existing alert carries it).
4. `since` is unbounded in D358/API, while the brief reads finite history. §8 sets a 14-day walk, with `open` handled by notify.
5. D361 item 2 needs a third, withdrawal-proof table (the marker). D361 names only the row and pending tables.
6. Check-in-only accounts never reach the morning path, so they never get `COACH_GUARDRAIL` ("beside `MORNING_SCORE`").
7. A `COACH_GUARDRAIL` row in `notifications_sent` is a stored inference of a guardrail. D380 deletes it on withdrawal,
   and the January privacy text should mention it.
