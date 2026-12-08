# RYFT HTTP API — v1

<!-- Tests read this file: every json code block needs `<!-- type: model.X -->` on the line before the fence (or an allow-list entry), see backend/internal/model/apidoc_examples_test.go; known doc/code drift is listed in docDrift there. The Errors tables are checked against the code by backend/internal/model/apidoc_errors_test.go: the `code` values and their statuses, the statuses the services answer with (each needs a row), and that every row has a Do line (non-empty only: the wording is reviewed by people). The messages Errors quotes verbatim are checked by backend/internal/httpx/apidoc_messages_test.go and backend/internal/gate/apidoc_messages_test.go: change a quoted message in code and in this file together. `make check-api-doc` runs these after an edit of this file (go test does not notice it, the file is outside the module). -->

This file is the contract between the platform and the RYFT iOS app. The app's
wire types (`../app/Ryft/Networking/Models.swift`) mirror the shapes below and
`backend/internal/model/*.go` 1:1.

**Compatibility rule.** v1 only changes additively: new endpoints, new optional
query parameters, new response fields. A field is never renamed, removed or
retyped without moving to `/v2`. Clients must ignore response fields they do not
know. Response enums are **closed** in v1 — `state`, `quality_label`, sleep `stage`,
`severity`, `calibrating_reason` will not gain values without `/v2`, so they can be decoded as Swift enums;
so are the operator routes' `actor.kind` (`key` or `user`, Admin routes → The actor) and `BetaInvite.status`
(`open`, `used`, `expired`, `revoked`, Admin routes → Invites for a person).
`Insight.id`, `Insight.metric`, `Workout.activity` and `User.goal` are **open** strings. In RYFT Age (`GET /v1/age`, not served yet) `status`, `locked.reason`, `input`, `source`, `needs` and `unit` are open; `confidence`, `state` and `quality` are closed. In the daily brief (`GET /v1/coach/brief`, not served yet) and the decision log (`GET /v1/coach/decisions`) **every string enum is open**, `confidence.*` and `quality` included (unlike RYFT Age's): `stance`, `setup.state`, `setup.missing`, `train.shift`, `fuel.deficit`, `deficit_reason`, `deficit_signals`, `session_class`, `session_class_source`, `delta.reason`, `reasons[].code`, `pillar`, `unit` and `quality`, `confidence.overall` and the three pillars, a guardrail's `code` and `changed`, a step's `code`, `yesterday.stance` and `effect`, and `outcome.athlete_status`; the coach note's (D366, not served yet) `note_state`, `unavailable_reason`, `kind`, `language`, `stance`, `generated_by`, a segment's `unit` and `reasons[].source` are open too. The AI choice (D367) is open in `User.ai_consent.choice` and **closed** in the request `AIConsentPost.choice`, as is `CoachNotePost.language`. In meal recognition from a photo (D370–D374, not served yet) the draft's `state`, `failure_reason` and `generated_by`, an item's `kind`, `unit`, `recognition_confidence` and `portion_confidence`, a candidate's `match_confidence` and `match_basis`, and, with the AI consent per purpose (D372), the keys of `User.ai_consents` and each one's `choice` are **open**; the request enums `NutritionRecognitionImagePost.input_method` (`photo_capture`, `photo_import`) and `meal_type`, `AIConsentPost.purpose` (`coach`, `meal_photo`) and a confirm item's `unit` (`g`, `ml`, `portion`, `serving`) are **closed**.

## Screens → endpoints

| Screen | Numbers | Endpoint |
| --- | --- | --- |
| Home — the sync button (D297, D301) | syncing, up to date, stale, error; a long press: each source's last sync (Apple Health, Garmin, Suunto) | `GET /v1/me/sync` → `last_sync_at`, `sources`, `freshness`, `scores_pending_since` (**The sync button** there), `POST /v1/sync` → `scoring` |
| Today | readiness ring + state, Sleep / Recovery / Strain tiles, HRV, RHR, sleep need and debt, why a day is calibrating (`calibrating_reason`, `baseline_hrv_days`, `baseline_rhr_days`) | `GET /v1/days/{today}` → `score` |
| Today — provisional night, "based on …", which source won | `Provisional` line while the night is incomplete, hours of heart rate and HRV readings behind the numbers, the sleep and heart-rate sources | `GET /v1/days/{today}` → `score.coverage` |
| Today — Trends card | 7-day readiness line | `GET /v1/trends?metric=readiness&range=7d` |
| Sleep — Day | total, stage bar (hypnogram), stage minutes and %, quality | `GET /v1/days/{day}` → `sleep` |
| Sleep — Week / Month | nightly totals and stages, consistency, bedtime / wake strip, averages | `GET /v1/sleep?range=week` / `month` |
| Sleep — Planner | three bedtimes for a wake time, the need behind them | `GET /v1/sleep/plan?wake=07:00` |
| Strain | day strain, zones, TRIMP, steps, active kcal, activities (a workout two sources recorded is listed once, `also_recorded_by`) | `GET /v1/days/{day}` → `score.strain`, `strain`, `workouts` |
| Strain — workout | HR curve, zones, avg/max HR, TRIMP, strain | `GET /v1/workouts/{id}` |
| Today — strain target (M3; D331, served behind the flag) | today's recommended strain range from today's recovery and the training load up to yesterday, why, and the sleep regularity and social jetlag beside it | `GET /v1/days/{day}` → `score.strain_target`, `score.sleep_regularity`, `score.social_jetlag_min`, `score.athlete_status`; `GET /v1/days?from&to` per day (**Today: strain target, sleep regularity, status** under `GET /v1/days`); behind `flags["today.recommendation"]` |
| Today / Profile — status switch (D332, served behind the flag) | normal, sick, injured, travelling, on a break, with an optional end date; anything but normal hides the strain target, marks the days in Trends, and `sick` is the Nutrition sick mode | `GET`/`PUT`/`DELETE /v1/me/status`; `DailyScore.athlete_status`; `Trend.status_periods`; behind `flags["today.recommendation"]` |
| Today — the daily brief (D358–D361, served behind the flag) | the stance (build, hold, ease, recover, paused), today's strain range, the fuel plan and what changed since yesterday, tonight's sleep window, the Why sheet (the reasons with their numbers and how sure the brief is), calibration progress, how yesterday went against it, up to two things to do; the app writes every sentence | `GET /v1/coach/brief[?day=]` (**Coach — the daily brief** below); behind `flags["today.recommendation"]`; a `404` without a `code` hides it; the notification: **Push notifications** → *The morning notification with the brief* |
| Profile — Privacy: the coach's decision log (D361) | what each brief said and what the day turned out to be, as history and as the data export; deleted with a withdrawal and with the account | `GET /v1/coach/decisions?from&to` (**The decision log** below); whatever the flag, outside the beta gate; rows exist only under a consent to a version that names the log |
| Today / Profile — RYFT Age (D333–D336, served behind the flag; not served yet) | an age in years from the last 91 days (the calendar age plus or minus the years each input is worth), its range and how sure it is, the years per input with where each came from and what is missing, what changing one habit would do, the 4-week trend, the weekly history (the export); locked with its progress, preliminary | `GET /v1/age` (**RYFT Age** under `GET /v1/age`); behind `flags["age.enabled"]`; from the calendar year the user turns 19 (`year − birth_year ≥ 19`; `unavailable` below); needs a consent to a privacy version that names RYFT Age (`403 consent_required`; 2026-12-01 is the first, D337); `DailyScore.heart_zone_minutes`, `DailyScore.hr_minutes_awake` (typed; the same two keys in `details`) and `POST /v1/recompute` after the grant |
| Today — the coach note (RYFT Plus; D366–D368, not served yet) | a short written note on the brief card, in the user's language, with its numbers placed by RYFT and a mark that an AI wrote it; whether it is ready, being written, not written, outdated, discarded or not available and why; "write today's note" | `GET /v1/coach/brief` → `plus` (`note_state`, `unavailable_reason`, `note`), `POST /v1/coach/note` (**Coach — the note** below); behind `flags["coach.enabled"]` and the feature `coach.note` (`GET /v1/config` → `plus.features`); the brief is complete without it |
| Profile — Privacy: the AI consent (D367, D372) | whether the user was asked whether the coach, and separately the photo meal, may send their data to an AI model, and what they chose for each purpose; two answers of equal weight, changeable at any time | `GET /v1/me` → `ai_consent` (the coach) and `ai_consents` (per purpose), `POST /v1/me/ai-consent` with an optional `purpose` (**The AI consent** below); a `granted` needs `flags["coach.enabled"]` for `coach` and `flags["nutrition.recognition"]` for `meal_photo` |
| Nutrition — log a meal from a photo (D370–D374, alpha) | take or choose a photo; an AI suggestion to review as an editable list (what it saw, how sure it is, the amount, the catalog matches with their calories); remove, add or change items; save as a meal | `POST /v1/nutrition/recognition/image` → `NutritionRecognitionDraft`, `GET`/`DELETE /v1/nutrition/recognition/{id}`, `POST /v1/nutrition/recognition/{id}/confirm` → `NutritionMeal` (**Meal recognition from a photo** under Nutrition); behind `flags["nutrition.recognition"]`, the diary flag, `plus.features["nutrition.photo"]` and the AI consent for `meal_photo`; the request carries `ai_consent_revision` = `GET /v1/me` → `ai_consents.meal_photo.revision` as read when the photo was taken or chosen (`409 consent_changed` otherwise) |
| Profile — Privacy: the coach's notes (export; D366, not served yet) | every note the coach wrote for the account, as history and as the data export; deleted with a withdrawal of either consent and with the account | `GET /v1/coach/notes?from&to` (**Coach — the note** below); whatever the flag, outside the beta gate |
| RYFT Plus — the Plus introduction, Profile → Plus, Restore purchases (D362–D365, behind the flag; not served yet) | whether the account has Plus, from where (the App Store or a grant), until when, whether it renews, a billing grace period, a test (sandbox) purchase; which products to load from StoreKit; which features need Plus | `GET /v1/me` → `plus`; `GET /v1/config` → `plus`; `GET /v1/me/plus/token` before a purchase; `POST /v1/me/plus/transactions` after every verified transaction, and after Restore purchases (`409 plus_purchase_not_found`: "Plus could not be confirmed with the App Store", offer Restore purchases) (**RYFT Plus** below); behind `flags["plus.enabled"]` |
| Fitness — load tiles (D304, D308) | cardio and muscular training load: the last 7 days against the 28-day norm, the optimal band, below / optimal / above, and how many days of data stand behind it; the 28-day chart | `GET /v1/days/{day}` → `score.training_load`; `GET /v1/days?from&to` → `training_load` per day (**Training load** under `GET /v1/days`) |
| Nutrition — net energy (D304, D310) | intake, active and resting energy and the day's balance, what is missing, how sure it is, whether the day is still going | `GET /v1/days/{day}` → `score.energy`; `GET /v1/days?from&to` → `energy` per day (**Net energy** under `GET /v1/days`) |
| Hydration sticker / quick add (D390–D395, not served yet) | sticker setup, drink logging, daily total and guide value | `GET` / `PUT /v1/hydration/tags/{tag_id}`, `POST /v1/hydration/logs`, `GET /v1/hydration/daily?date=YYYY-MM-DD` |
| Fitness — VO₂ max, heart-rate recovery, active time, zones, muscle freshness (D304, D309) | VO₂ max with its 7-day change, heart-rate recovery, active minutes, active kcal, the five heart-rate zones, a freshness figure per muscle | `GET /v1/days/{day}` → `score.vo2max`, `vo2max_delta_7d`, `hrr_bpm`, `active_min`, `score.active_kcal`, `strain.zone_min`, `muscles` (**Fitness tiles** under `GET /v1/days`) |
| Insights | cards; charts behind them | `GET /v1/insights`, `GET /v1/trends?metric=…` |
| Profile | timezone, max HR, sleep baseline (learned or set by hand); apply & recompute | `GET`/`PATCH /v1/me`, `POST /v1/recompute` |
| Profile — Delete account | erase all data and the sign-in | `DELETE /v1/me` |
| Onboarding — invite | redeem the beta invite code | `POST /v1/me/invite`, `User.beta_access` |
| Onboarding — consent; Profile → Privacy | agree to (or withdraw) health-data processing for the current policy | `GET /v1/config` → `privacy_policy_*`, `POST`/`DELETE /v1/me/consent`, `User.consent` |
| Onboarding — about you | birth year, max HR | `PATCH /v1/me` (`birth_year`, `max_hr`, `max_hr_manual`) |
| Onboarding — goal step; Profile sheet (D304, D306) | the goal (or "decide later"), sex (or "prefer not to say"), weight and where it came from | `GET`/`PATCH /v1/me` → `goal`, `sex`, `weight_kg`, `weight_source`, `weight_measured_at` (**Goal, sex and weight** under `GET /v1/me`); `PATCH` only when the last `GET /v1/me` had the key `goal`; setting `sex` or `weight_kg` needs consent to a policy version that names them (`403 consent_required`); clearing them to `null` does not (D316) |
| Profile — Data sources; tracker setup | which apps and devices send what, and how much of it in the last 7 days (a source without HRV shows `hrv_sdnn: 0`), and whether it arrives through Apple Health or a direct connection | `User.sources` (`kinds`, `samples_7d`, `origin`) |
| Devices & sync — Connect (a direct connection; D257, not served yet) | which providers can be connected and whether there is room, the data card, the provider's sign-in sheet, connected / reconnect / removed at the provider, when data last arrived, Disconnect (and what it deletes) | `GET /v1/me/connections`, `POST /v1/me/connections/{provider}/start`, the redirect `ryft://connect/{provider}?status=…` from `GET /v1/connect/{provider}/callback`, `POST /v1/me/connections/{provider}/confirm`, `DELETE /v1/me/connections/{provider}` (**Connections** below) |
| Onboarding — tracker setup: the first setup card for a tracker with a direct connection | offer the connection first when the provider is in `available`, else the Apple Health setup as today | `GET /v1/me/connections` → `available`, then the Connect flow above; `GET /v1/config` → `flags["connect.<provider>"]` |
| Profile — Report a problem | message, diagnostics, request IDs | `POST /v1/feedback` |
| (any score) | which model computed it, and what changed | `model_version`, `GET /v1/model` |
| Profile — Notifications | per-category toggles, quiet hours | `User.notifications`, `PATCH /v1/me/notifications` |
| (launch, then every 6 h) | feature flags | `GET /v1/config` |
| (after the first sync, on every token change; sign-out) | push registration | `POST` / `DELETE /v1/devices/{id}/push` |
| Notifications | morning score (with the brief's stance and range while the brief is served), scored session, record, no new data, a guardrail change (not served yet); silent refresh | **Push notifications** below |
| (after Sign in with Apple) | let deletion revoke the Apple grant | `POST /v1/me/apple-authorization` |
| (after sign-in, then about hourly; D245, D247: `501` until the server has its token key) | App Attest: one key per account and install, an app token for every request | `POST /v1/app-attest/challenge`, `POST /v1/app-attest/keys`, `POST /v1/app-attest/token`; the headers `X-RYFT-App-Token` and `X-RYFT-App-Build`; `GET /v1/config` → `app_attest` (Conventions → **App Attest**) |
| Strain — Train | start a workout, today's plan, live session, summary with load and PRs | `GET /v1/plans/today`, `PUT /v1/sessions/{id}`, `POST /v1/sessions/{id}/complete` |
| Strain — Train: plans | list, detail, plan builder, enrol / pause | `GET /v1/plans`, `GET`/`PUT`/`DELETE /v1/plans/{id}`, `POST /v1/plans/{id}/enroll`, `DELETE /v1/plans/enrollment` |
| Journal (Today card, morning push) | yesterday's behaviors as toggles, a count or a time; edit 14 days back | `GET`/`PUT /v1/journal/{day}` |
| Insights — Behaviors | "Alcohol · −14 recovery (n = 12/31)" with its interval; locked ones with the days still needed | `GET /v1/behaviors/impact` |
| Profile — Journal | choose behaviors, add or remove custom ones | `GET`/`PATCH`/`POST /v1/behaviors`, `DELETE /v1/behaviors/{id}` |
| Today — morning check-in (no watch at night; D291; served from 2026-11-27 behind `recovery.checkin`) | whether to ask, the form pre-filled with bed and wake times, the recovery estimate with its source and confidence (it fills the Today ring, marked as estimated, when there is no wearable night); history; delete | `GET /v1/recovery/status` (or `CoachingBriefing.recovery`), `PUT`/`GET`/`DELETE /v1/recovery/checkins/{date}`, `GET /v1/recovery/checkins` |
| Strain — workout without heart rate: "How hard was it?" | session RPE 1–10 and its load | `PUT`/`DELETE /v1/workouts/{id}/rpe`, `Workout.session_rpe`, `session_rpe_load` |
| Strain — Train: library, history | exercise search, custom exercises, e1RM chart and PRs, past sessions | `GET`/`POST /v1/exercises`, `PATCH`/`DELETE /v1/exercises/{id}`, `GET /v1/exercises/{id}/history`, `GET /v1/sessions` |
| Strain — Train: import | plans and workout history from another training app's export; label imported sessions; start the imported plan where the user is | `POST /v1/train/import`, `Session.origin` / `import_source`, `POST /v1/plans/{id}/enroll` (optional position) |
| (background) | HealthKit upload, and the deletions HealthKit reports | `POST /v1/sync` (`deleted`, `Sample.id`); from D304 (not served yet) `basal_energy`, `heart_rate_recovery` and `body_mass`, sent only while `GET /v1/config` → `flags["sync.fitness_types"]` is `true` |
| Operator web page `https://ryftlab.de/admin` (not an app screen; Supabase sign-in with TOTP) | invites for a person (create, copy and share the link, list, revoke, who redeemed), users (beta access), feedback, flags (read-only), audit (read-only, last 7 days) | **Admin routes** below: `POST`/`GET /v1/admin/invites`, `DELETE /v1/admin/invites/{code}`, `GET /v1/admin/users`, `POST`/`DELETE /v1/admin/users/{id}/access`, `GET /v1/admin/feedback`, `POST /v1/admin/feedback/{id}/resolve`, `GET /v1/admin/flags`, `GET /v1/admin/audit` |

## Conventions

| Topic | Rule |
| --- | --- |
| Base URLs | Two services on two hosts. **ingest** serves only `POST /v1/sync`; **api** serves everything else. Production: **`https://api.ryftlab.de`** (api) and **`https://ingest.ryftlab.de`** (ingest), HTTPS only, no path (every path below starts with `/v1`). One host per service because a Cloud Run domain mapping points one host at one service and cannot route by path (D217). Configure the app with **both** URLs; the ingest URL is required in production: left empty, the sync goes to the api host, which answers `404` to `POST /v1/sync` (unknown route), and the ingest host answers `404` to every other `/v1/*` route. Neither host is served until the GCP runbook has run (D217). Local development with `docker-compose.yml`: ingest on `http://localhost:8081`, api on `http://localhost:8082` (from a device, the development machine's address with the same ports), so the app needs both URLs there too. |
| Auth | Every `/v1/*` request carries `Authorization: Bearer <access token>`: the Supabase Auth access token of the signed-in user (a JWT; Sign in with Apple through Supabase). See **Authentication** below. `/health/live`, `/health/ready`, `/healthz`, `/readyz`, `/metrics` are unauthenticated. The one `/v1/` route without a bearer is `GET /v1/connect/{provider}/callback` (Connections, not served yet): a provider's sign-in page sends the browser there, never the app. **RYFT Plus (D362, not served yet)** adds `POST /v1/webhooks/app-store`: Apple's server calls it, never the app, and the signature of its payload is the authentication (**RYFT Plus** → Apple's notifications). |
| Users | Every response is scoped to the token's user. There is no sign-up call: the platform creates the user on the first authenticated request. |
| Content type | Requests and responses are `application/json`, UTF-8. Request bodies reject unknown fields (`400`). Max request body 32 MiB for `POST /v1/sync`, 1 MiB for `POST /v1/train/import`, 5 MiB for `POST /v1/nutrition/recognition/image` (not served yet; D371), 256 KiB for `PUT /v1/sessions/{id}` and `PUT /v1/plans/{id}`, 64 KiB for everything else (`413`). |
| Text | Strings never contain U+0000 (NUL), which the database cannot store: a `\u0000` in a string of a request body is `422`, `%00` in the path or query `400` (Errors → **NUL**). Strip it from every string the app sends (typed text and HealthKit-derived names); `POST /v1/sync` removes it itself and accepts the page. |
| Keys | `snake_case`. The app decodes with `.convertFromSnakeCase`. |
| Timestamps | RFC 3339 strings, e.g. `"2026-10-18T05:12:00Z"`; fractional seconds may appear. |
| Days | `YYYY-MM-DD`, a calendar day in the user's timezone (`users.tz`, see `GET /v1/me`). The night that *ends* on day D belongs to D. |
| Nullability | A field typed `T?` below is `null` when unknown; a few `Workout` fields are *omitted* instead (noted per field), so decode every `T?` as optional. Fields not marked `?` are always present and non-null. |
| UUIDs | Every id in the body of `POST /v1/train/import` (plan, day, plan exercise, exercise, session, set, `exercise_id`, `plan_day_id`, `plan_exercise_id`) is parsed as a UUID, so **upper or lower case is accepted** (Swift's `JSONEncoder` writes upper case) and means the same id: comparisons, `id_taken`, `newer_on_server` and the stored value do not depend on the case sent. Every id the server writes, `results[].id` of `POST /v1/train/import` included, is **lower case**; compare ids as UUIDs, not as strings. |
| Request IDs | Every response, success or error, carries `X-Request-ID` (generated by the server; a client-sent `X-Request-ID` is only logged next to it, as `client_request_id`). Error bodies repeat it as `request_id`. Show or log it when a request fails: it finds the request in the server logs. |
| Device | Send `X-RYFT-Device-ID: <device_id>` (the install's id, the one in `POST /v1/sync`) with every request. Optional; `GET /v1/me` uses it for `account_hint`. |
| App token | Send `X-RYFT-App-Token: <token>` with every request to both hosts once the app has one (Conventions → **App Attest**, D245, D247). What the server does with it follows its mode (`GET /v1/config` → `app_attest`): under `off` the header is not read, under `warn` a request without a valid token is served and logged, under `on` it is refused with `403 app_attest_required`. The exempt routes (Conventions → App Attest → Exempt) ignore it in every mode. |
| App build | Send `X-RYFT-App-Build: <CFBundleVersion>` (e.g. `X-RYFT-App-Build: 20261119.091500`) with every request to both hosts (AA1, D247). Optional. The value is digits and dots, `^[0-9]+(\.[0-9]+){0,3}$`, at most 24 characters; a missing or malformed value is ignored and never refused. The server writes it only into its App Attest warn line (a request without a valid token, under `warn` and `on`), never into a metric label, and reads it nowhere else. |
| Response headers | Every response sends `Cache-Control: no-store` (health data is never cached), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'`, `Referrer-Policy: no-referrer` and `Strict-Transport-Security`. |
| Rate limits | Per client address, before any token is checked: bursts of 50 requests, then 20 per second, on every route but the health paths (Errors → `429`: a plain-text answer). Per user: bursts of 60 requests, then 10 per second (`POST /v1/sync` and `PUT /v1/sessions/{id}`: 2 per second each, their own budgets). Normal app use never gets near it. Over the limit: `429` with `Retry-After` (whole seconds). `POST /v1/train/import` has its own budget, bursts of 5, then one every 5 seconds (one token however many items a request carries), and **one import per user runs at a time**: a second one while the first is running is `429` with `code` `import_in_progress` and `Retry-After: 10`. `POST /v1/me/connections/{provider}/start` has its own budget per account too (Connections, not served yet): bursts of 5, then one a minute. |
| Import limits | `POST /v1/train/import`: body ≤ 1 MiB (`413`), ≤ 5 plans and ≤ 50 sessions per request (`422`), ≤ 2 500 sets per request (`422`); each session ≤ 50 exercises, ≤ 50 sets per exercise and ≤ 300 sets in all (else that session is `rejected` `invalid`), each plan as `PUT /v1/plans/{id}`. |
| Timeouts | The server gives an API request 15 s, a sync and an import 50 s of database work; past that it answers `503 {"error":"request timed out"}` with `Retry-After`. Sync is idempotent, so retrying it is safe. `POST /v1/nutrition/recognition/image` (not served yet) waits for a model and has a budget of its own, longer than 15 s (D2 sets it inside D368's 20 s model timeout, plus intake and matching): the app waits up to 45 s for it (a connection still open then is abandoned and not resent; any `503` on it is resent under one rule, Nutrition → Meal recognition from a photo → Answers). |
| Units | Durations in whole minutes (`*_min`), heart rate in bpm, HRV in ms (SDNN; RMSSD on a day whose `coverage.hrv_metric` is `rmssd`, Connections), strain on the 0–21 scale, scores 0–100. Percentages (`pct`, `efficiency`, `quality`, scores) are whole numbers 0–100, **never** 0–1 fractions: `1` means 1 %. |

### Errors

Error responses share these fields. A goal-profile `412` can also include `current`.

```json
{ "error": "human-readable message", "request_id": "01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c" }
{ "error": "consent to the privacy policy 2026-10-26 is required before uploading health data", "code": "consent_required", "request_id": "01a1…" }
```

`code` (string?) is present when the client should do something specific; branch on it,
not on the message. Closed enum:

| `code` | Status | Do |
| --- | --- | --- |
| `invite_required` | `403` | The beta is invite-only and this account has no access yet: show the invite screen, `POST /v1/me/invite`. Every `/v1/*` route answers it except `GET /v1/me`, `GET /v1/me/sync`, `GET /v1/config`, `GET /v1/model`, `POST /v1/me/invite`, `POST`/`DELETE /v1/me/consent`, `POST /v1/feedback`, `DELETE /v1/me`, `DELETE /v1/me/connections/{provider}` (Connections, not served yet), `GET`/`DELETE /v1/me/status` (D332), `GET /v1/coach/decisions` (D361, not served yet), `GET /v1/coach/notes` (C2), a `declined` choice for `meal_photo` of `POST /v1/me/ai-consent`, and `DELETE /v1/nutrition/recognition/{id}`, `DELETE /v1/nutrition/recognition/memory`, `POST /v1/app-attest/challenge`, `POST /v1/app-attest/keys` and `POST /v1/app-attest/token`. The two account exports, `GET /v1/me/nutrition-export` and `GET /v1/me/hydration-export`, are also exempt from the beta gate. |
| `consent_required` | `403` | `POST /v1/sync`, `POST /v1/train/import`, `POST /v1/me/connections/{provider}/start` or `/confirm`, **D338:** the six Train writes `POST /v1/exercises`, `PATCH /v1/exercises/{id}`, `PUT /v1/plans/{id}`, `POST /v1/plans/{id}/enroll`, `PUT /v1/sessions/{id}` and `POST /v1/sessions/{id}/complete` (`warn` acts as `on`; the Train `DELETE`s and every Train read are never refused for consent: deleting one's own data needs no consent), and (behind the flag `recovery.checkin`) `PUT /v1/recovery/checkins/{date}` or `PUT /v1/workouts/{id}/rpe` without a consent to the current privacy policy (`GET /v1/config` → `privacy_policy_version`): show the consent screen, `POST /v1/me/consent`, then send again. Reads keep working. **D306:** also `PATCH /v1/me` whose body sets `sex` or `weight_kg` to a value without a consent to a policy version that names them; the whole request is refused, so `goal`, a `null` and the other fields in it are not applied (a body whose `sex` and `weight_kg` are absent or `null` is never refused for consent: clearing needs no consent, D316). **D332 (not served yet):** also `PUT /v1/me/status` with a status other than `normal` without a consent to a policy version that names the status (`normal` is never refused). **D336 (not served yet):** also `GET /v1/age` (RYFT Age) while the account's current consent is not to a policy version that names RYFT Age, whatever the enforcement mode (`warn` and `off` act as `on`); 2026-12-01 is the first version that names it (D337), so every account gets it until it consents to that version or a later naming one. If `User.consent.policy_version` already equals `GET /v1/config` → `privacy_policy_version`, that version does not name RYFT Age: show nothing, do not show the consent screen again. (For an account the route answers `unavailable` to, there is no consent step: the check on the year comes first.) |
| `ai_consent_required` | `403` | Read the account’s `meal_photo` choice before asking again. |
| `recognition_quota` | `429` | Offer catalog search and honor `Retry-After`. |
| `image_unsupported` | `422` | Ask the user for another photo. |
| `recognition_not_open` | `409` | Read the draft and offer manual logging. |
| `consent_changed` | `409` | `POST /v1/me/consent` (D319), and a `granted` choice of `POST /v1/me/ai-consent` for the AI choice (D367, not served yet: its `revision` is no longer the account's `ai_consent_revision`, because another AI choice was accepted after the screen read it; a `declined` is never refused; then read `GET /v1/me` → `ai_consent` and `ai_consent_revision` and show the AI choice again, the rest of this row is about the health-data consent): another grant or a withdrawal of this account (another device, an earlier request still on its way) was recorded after this request read the account, so **nothing was recorded**, and a withdrawal is never undone by a grant sent before it. Read `GET /v1/me` again. If its `consent` still does not match `GET /v1/config` → `privacy_policy_version`, keep the consent screen and let the user agree again (a new request); never send the same request again on your own. Builds without the case read it as no code: an error on the consent step, which the user taps again. **It also answers `POST /v1/nutrition/recognition/image` (not served yet; D370, check 11a)**: the request's `ai_consent_revision` is not the account's current `ai_consents.meal_photo.revision`; nothing was sent or counted, and the app never sends that `client_request_id` again (Errors → Meal recognition). |
| `import_in_progress` | `429` | `POST /v1/train/import` while another import of this account is still running (this device's earlier request, or another device): wait `Retry-After` (10) seconds and send the same request again. It is safe: nothing of this request was processed. |
| `import_not_enabled` | `403` | `POST /v1/train/import` for an account the feature flag `train.import` is off for (`GET /v1/config` → `flags`): hide the import; it is not an error to retry. Nothing of the request was read. |
| `mfa_required` | `403` | Only on `/v1/admin/*` (the operator's web page and scripts); the app never calls these routes and never receives it. The admin token has no second factor, or its TOTP is older than 12 hours: run a TOTP challenge (Supabase MFA) and send the request again with the new token (Admin routes → Who may call). |
| `app_attest_required` | `403` | Only under `APP_ATTEST=on` (`GET /v1/config` → `app_attest`), on every route the check covers (Conventions → App Attest → Exempt lists the others): the request had no valid app token. Get a new token (Conventions → App Attest, step 3; from step 1 when this account has no key on this install) and send the request again, once; refused again: stop and show `request_id`. **Not a gate and never "drop the edit":** a refused Train write or sync page stays queued, and no HealthKit anchor is committed for a refused page. |
| `app_attest_challenge_invalid` | `422` | `POST /v1/app-attest/keys` and `POST /v1/app-attest/token` only: the challenge is unknown, used up, expired or another account's. Get a new challenge (`POST /v1/app-attest/challenge`), then the same step again, once. |
| `app_attest_invalid` | `422` | `POST /v1/app-attest/keys` (the attestation fails a check; a development attestation included) and `POST /v1/app-attest/token` (the assertion fails a check, its counter included): drop the `key_id` and attest a new key, once; refused again: stop until the next launch. |
| `app_attest_key_unknown` | `404` | `POST /v1/app-attest/token` only: `key_id` is not one of the account's keys (never attested here, replaced, unused for 90 days, or deleted with the account's data). Drop the `key_id`, attest a new key (step 1), then get a token. |
| `unknown_provider` | `404` | `POST /v1/me/connections/{provider}/start` and `/confirm` only (Connections): the provider is not served here, or its flag `connect.<provider>` is off for the account (it does not say which). Hide that provider's Connect entry and refresh `GET /v1/me/connections`; don't retry. On `/confirm` the grant waiting for it is dropped. |
| `connection_limit` | `409` | `POST /v1/me/connections/{provider}/start` and `/confirm` only (Connections): the provider's user cap is full (other accounts only; the caller's own open states, grant and connection never count). Say the provider is full for now; no automatic retry; `available[].accepting` is `false` until there is room. |
| `connect_ticket_invalid` | `409` | `POST /v1/me/connections/{provider}/confirm` only (Connections): the ticket is unknown, another account's or another provider's (also an expired ticket already cleaned up), or a repeat of a confirm that worked once that connection has ended (moved to another RYFT account, replaced, removed at the provider or disconnected). Nothing changed. Don't resend it; read `GET /v1/me/connections`; not connected: start again. |
| `connect_expired` | `410` | `POST /v1/me/connections/{provider}/confirm` only (Connections): more than 10 minutes after the callback, a repeat of a confirm that worked included; the grant waiting for it is dropped. Read `GET /v1/me/connections`; not connected: start again. |
| `merge_has_connections` | `409` | Only on `/v1/admin/*` (`POST /v1/admin/users/{id}/merge-into/{to}`, also with `force=1`); the app never receives it. The account `{id}` still holds a connection: ask the user to disconnect first, then merge again. |
| `plus_required` | `403` | Show the Plus introduction where offered. |
| `plus_other_account` | `409` | Sign in to the account that owns the purchase or contact support. |
| `plus_unlinked` | `409` | Contact support for a production purchase. For a test purchase, buy again through the app. |
| `plus_purchase_not_found` | `409` | `POST /v1/me/plus/transactions` only: Apple answered that it knows no such subscription. Say Plus could not be confirmed with the App Store and offer "Restore purchases"; no automatic retry. |
| `precondition_failed` | `412` | A condition on `PUT` or `DELETE /v1/users/goal-profile` failed (D381). **Nothing was written.** `current` is present when the account can read the goal profile. See [Conditional writes](#training-to-nutrition-coaching) for retry guidance. |
| `hydration_tag_limit` | `409` | The account already has 100 live tags. Offer to delete one before setting up another. |
| `hydration_conflict` | `409` | A log create reused an ID with different create fields, or a create or patch targeted a tombstone. Refresh `GET /v1/hydration/changes` before resolving the queued write. |
| `revision_conflict` | `409` | A tag put, restore or delete, or a log patch, conflicts with the saved revision or fields. Refresh the change feed before retrying an edit, restore or delete. |
| `hydration_tag_deleted` | `409` | A revision-zero tag setup targeted a tombstone. Refresh the change feed and use the explicit restore route if the user wants to set up the sticker again. |
| `hydration_sync_reset` | `409` | The change-feed cursor is from an old format or generation, its sequence is ahead of the account's head, or it is older than the oldest retained tombstone (below the last pruned change). Drop the server mirror, keep unsent writes and read the change feed without `since`. |

`request_id` equals the `X-Request-ID` response header. It is present on every error the
services produce; decode it as optional anyway (a proxy in front may answer on its own).
It is a UUID (8-4-4-4-12 hex digits): show and copy it exactly as received, since support
searches the logs for that string.

**Gates in `warn` mode.** Before the beta opens, the operator can run either gate in
`warn` (OPERATIONS.md → Beta): the request is served as if the account had access or
consent, and the response carries `X-RYFT-Gate` with the code(s) it would have been
refused with (`invite_required`, `consent_required`; several are comma-separated, or the
header repeats). An app that knows the gates prompts for what is missing; one that does
not keeps working. `GET /v1/me/sync` → `gate` says the same.

**App Attest (D245, D247).** Four `code`s come with App Attest (Conventions → **App Attest**):
`app_attest_required` (`403`, only under `APP_ATTEST=on`, on every route the check covers: get a new
app token and send the request again once), and on `/v1/app-attest/*` only
`app_attest_challenge_invalid` (`422`), `app_attest_invalid` (`422`) and `app_attest_key_unknown`
(`404`). The three routes answer only where the server has its token key; until then (production, in
mode `off` until the `warn` PR) they answer `501`, which the app treats like a `404` without a `code`,
so none of the four reaches the app. Under `off` and `warn` no route answers `app_attest_required`.
**`app_attest_required` never drops a queued write and never commits a HealthKit anchor:** the
`403` row's "drop the edit" is for a `403` without a `code` only. The app holds a refused Train write
or sync page as it does for a gate, renews the token once, and sends it again. A build that does not
know `app_attest_required` decodes it as no `code`, which reads as the `403` of a built-in: it never
signs out on it, but **today's builds drop a queued Train write** (`PUT /v1/sessions/{id}`,
`POST /v1/sessions/{id}/complete`) on such a `403`, so under `on` an old build loses its unsent
sessions (Conventions → App Attest → Old builds). `app_attest_required` is not a gate in the sense
above: it never appears in `X-RYFT-Gate` or `GET /v1/me/sync` → `gate`.

**Connections (D257).** Five `code`s come with direct connections (**Connections** below; served from the
platform PR `connect/foundation`), and the status `410`: `unknown_provider` (`404`: the provider is not served here or not enabled for
the account; hide its Connect entry), `connection_limit` (`409`: the provider's user cap is full; say so, no
automatic retry), `connect_ticket_invalid` (`409`: the confirm's ticket is unknown or another account's;
start again), `connect_expired` (`410`: the confirm came more than 10 minutes after the callback; start
again), and on `/v1/admin/*` only `merge_has_connections` (`409`; the app never receives it).
`consent_required` (`403`) is answered by `POST /v1/me/connections/{provider}/start` and `/confirm` too, and
on both `warn` acts as `on` (as for the import). They are in both tables above and below, and in the mirror's
`APIErrorCode`. A build that does not know them reads them as no `code`; it only meets them on the
Connections routes, which it does not call.

**RYFT Plus (D362, D365; not served yet).** Four `code`s come with RYFT Plus (**RYFT Plus** below; the fourth,
`plus_purchase_not_found`, since 2026-12-04). They join the
two tables of this section and the mirror's `APIErrorCode` with the implementing PR (B2), which adds their constants:
the tables are checked against the code, so they cannot be listed before it. The bodies, literally (B2 writes the
`error` texts and pins them; branch on the `code`, never on the text):

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "code": "plus_required", "request_id": "00000000-0000-7000-8000-000000000403" }
```

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "code": "plus_other_account", "request_id": "00000000-0000-7000-8000-000000000409" }
```

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "code": "plus_unlinked", "request_id": "00000000-0000-7000-8000-000000000410" }
```

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "code": "plus_purchase_not_found", "request_id": "00000000-0000-7000-8000-000000000411" }
```

- **`plus_required` (`403`)**: a route or a field that needs Plus, for an account without it (`GET /v1/me` →
  `plus.active` is `false`). Meal photo recognition answers it when the feature requires Plus and the account lacks an active entitlement. Do: show the Plus
  introduction where the app offers one (`flags["plus.enabled"]` is `true` and the feature's own flag is on), else hide
  the feature; refresh `GET /v1/me` if the app believed the account had Plus. Not an error to show with a
  `request_id`; don't retry. It is never answered for a guardrail, a target, a reason, the history or an export
  (D362).
- **`plus_other_account` (`409`)**: `POST /v1/me/plus/transactions` only. The App Store purchase in the signed
  transaction belongs to another RYFT account (it carries that account's purchase token, or it is bound there and
  carries none; D365). Nothing changed for the caller. Do: say that this App Store subscription is linked to another RYFT account and that signing in with that
  account unlocks it; never say which account. Finish the StoreKit transaction; don't retry.
- **`plus_unlinked` (`409`)**: `POST /v1/me/plus/transactions` only. The purchase is genuine but carries no app account
  token of a live RYFT account and is bound to none (bought outside the app's purchase flow, an offer code redeemed in
  the App Store, or its account was deleted; D365): sending it proves nothing about who bought it, so it unlocks
  nothing from the submission alone. Nothing changed for anyone. Do: say that this App Store purchase is not linked to
  a RYFT account yet and that support can link it with the order ID from Apple's receipt e-mail (a test purchase cannot
  be linked: buy again in the app); finish the StoreKit transaction; don't retry.
- **`plus_purchase_not_found` (`409`; since 2026-12-04)**: `POST /v1/me/plus/transactions` only, at step 4 of the
  order of answers. The server asked Apple (Get All Subscription Statuses) and Apple answered that it knows no such
  subscription (not found). Nothing unlocks, nothing is bound, and the purchase's facts stay unconfirmed; nothing
  unlocks until Apple confirms (a later notification, the status API on a later send, support). Do: finish the StoreKit
  transaction; say that Plus could not be confirmed with the App Store and offer "Restore purchases"
  (`AppStore.sync()`, then send every verified entry of `Transaction.currentEntitlements`); no automatic retry.

**A code the build does not know** (these four for a build before them, any later one for every build) must never
fail the decoding of the error body: the mirror's `APIErrorBody` decodes `code` leniently (an unknown string is
`code: nil`, kept as `rawCode`, with `error` and `request_id` intact), so the build falls back to the status: `403`
as a built-in refusal, `409` as a conflict not to resend unchanged. **A build from before 2026-12-04 reads
`plus_purchase_not_found` as no code and branches on the `409`**: it does not resend the same request, and it
finishes the transaction as it does for the other two. Only builds with the Plus surface call the routes that
answer the three `409`s.

**Meal recognition (D370).** Four `code`s come with the photo meal (**Nutrition → Meal recognition from a photo**). Like RYFT Plus's, they join the two tables of this section and the mirror's `APIErrorCode` with the implementing change (D2), which adds their constants: the tables are checked against the code, so they cannot be listed before it. The bodies, literally (D2 writes the `error` texts and pins them; branch on the `code`, never on the text):

<!-- type: model.APIError -->
```json
{ "error": "AI consent for meal photos is required", "code": "ai_consent_required", "request_id": "00000000-0000-7000-8000-000000000412" }
```

<!-- type: model.APIError -->
```json
{ "error": "meal photo recognition quota reached", "code": "recognition_quota", "request_id": "00000000-0000-7000-8000-000000000413" }
```

<!-- type: model.APIError -->
```json
{ "error": "image must be a supported JPEG", "code": "image_unsupported", "request_id": "00000000-0000-7000-8000-000000000414" }
```

<!-- type: model.APIError -->
```json
{ "error": "recognition draft is not open", "code": "recognition_not_open", "request_id": "00000000-0000-7000-8000-000000000415" }
```

- **`ai_consent_required` (`403`)**: `POST /v1/nutrition/recognition/image` only, check 7: the account's AI choice for the purpose `meal_photo` is not a `granted` to a privacy version that names meal photos (`null` = never asked, a `declined`, or a `granted` to a version that no longer names them). **Also the answer when the grant is withdrawn while the request is being answered** (a `declined` for `meal_photo` sent during the model call): the draft is stored only under the account's lock and only while the admission row and both admitting grants (the `meal_photo` AI grant and the health-data grant) are still current, so nothing is stored, **the call still counts against the quota**, and the answer is this `403` (`403 consent_required` when it was the health-data grant); no draft exists afterwards. **Not `consent_required`**, which stays the health-data consent on every route: the two have different screens. At check 7 nothing was read or sent. Do: show **the AI consent for `meal_photo`** (**`POST /v1/me/ai-consent`**, `purpose` `meal_photo`), never anything else with it, and only to a user who has not declined (a user who declined changes the answer in Profile → Privacy). **After any `403` or `409` from this route the app never sends that `client_request_id` again**, `403 app_attest_required` alone excepted (one resend after the token's renewal, within 45 s of the first send: **What the app does** under Meal recognition) (the request carries the revision of the choice it was taken under, and a new grant replaces it): after a `granted` it reads `GET /v1/me` and the user takes or chooses the photo again (a new `client_request_id`, the new `ai_consents.meal_photo.revision`). No automatic retry.
- **`consent_changed` (`409`) also answers `POST /v1/nutrition/recognition/image`** (check 11a; not a new code, Codex r1 on #334, H2): the request's `ai_consent_revision` is not the account's current `ai_consents.meal_photo.revision` (a choice for `meal_photo`, or a grant or withdrawal of the health-data consent, was recorded after the app read it, or between the check and the dispatch). Nothing was sent, nothing is counted. Do: never send that `client_request_id` again; read `GET /v1/me` and, when the photo log is still open, let the user take or choose the photo again (a new `client_request_id`, the revision just read); a user whose `meal_photo` choice is no longer `granted` is asked as the `403 ai_consent_required` says.
- **`recognition_quota` (`429`)**: `POST /v1/nutrition/recognition/image` only, check 12 (after a replay is ruled out): the account's photos of the local day are used up (20, configuration), or the global monthly ceiling is; **also** the account's refused images of the local day (20 `422 image_unsupported` answers, configuration; the cap is checked before the next image is decoded). `Retry-After` is whole seconds until the account's next local midnight (for the ceiling, until its next period). The image was not decoded, nothing was sent and nothing is counted. Do: say that the photo log is used up for now and offer search; **no automatic retry**.
- **`image_unsupported` (`422`)**: `POST /v1/nutrition/recognition/image` only, after the gates: the `image` is not base64 of one JPEG within the limits (valid standard base64, magic bytes `FF D8 FF`, at most 3 MiB, each edge at least 256 px, the long edge at most 2048 px, at most 4,194,304 pixels, decodable); **bad base64 is this `422`, not a `400`** (the server decodes the text only here). Nothing was sent to the model and nothing is counted against the photo quota; **the refusals have a daily cap of their own** (20 per account and local day, configuration), after which the answer is `429 recognition_quota`. Do: say this photo cannot be used and ask for another one; don't send the same photo again.
- **`recognition_not_open` (`409`)**: `POST /v1/nutrition/recognition/{id}/confirm` only: the draft is not `ready` (it is `no_food`, `failed`, `expired` or `discarded`; a `confirmed` one is the replay's `200`). Nothing was stored. Do: read `GET /v1/nutrition/recognition/{id}`, say what became of the suggestion and offer to log the meal by hand; don't send the same confirm again.

A build that does not know them reads them as no `code`: `403` as a built-in refusal, `409` as a conflict not to resend unchanged, `422` as a field error, `429` as a wait for `Retry-After`. It only meets them on routes it does not call.

| Status | `code` | When | Do |
| --- | --- | --- | --- |
| `400` | — | Malformed JSON (a raw 0x00 byte in the body included), unknown body field (in `POST /v1/train/import` also `origin` and `import_source` on a session), malformed date / UUID in query or path, a path or query holding `%00` or bytes that are not UTF-8 | Fix the request: sent again unchanged it fails the same way. A client bug, not for the user to fix; log `request_id`. Do not retry. |
| `401` | — | The token is missing, malformed, expired, not signed by the project, or not a signed-in user's token, or the account was deleted (checked before routing, so any `/v1/*` path). `/v1/admin/*` has its own rules (Admin routes → Who may call): there a `401` also means a valid token that is not an operator's. | Refresh the session and send the request again once; a second `401` means sign in again (Authentication). A `503` is never a reason to sign out. |
| `403` | `ai_consent_required`, `plus_required`, `invite_required`, `consent_required`, `import_not_enabled`, `app_attest_required`, `mfa_required`, or none | Changing a built-in exercise, plan or behavior; and the `code`s of the table above: `invite_required` (no beta access), `consent_required` (sync, import, a connection's start or confirm, since D338 the six Train writes `POST /v1/exercises`, `PATCH /v1/exercises/{id}`, `PUT /v1/plans/{id}`, `POST /v1/plans/{id}/enroll`, `PUT /v1/sessions/{id}`, `POST /v1/sessions/{id}/complete` (the Train `DELETE`s and reads are not refused for consent), a recovery check-in or a session RPE without consent to the current policy; since D306, a `PATCH /v1/me` that sets `sex` or `weight_kg` to a value without consent to a policy version that names them; a `null` is never refused, D316; D336, `GET /v1/age` without a consent to a version that names RYFT Age), `import_not_enabled` (the import is off for the account), `app_attest_required` (under `APP_ATTEST=on`, no valid app token); on `/v1/admin/*` only: `mfa_required` (no recent second factor), or no `code` for a route that needs the admin key | Without a `code` the target is a built-in: do not retry, drop the edit. With a `code`, act on it as in the `code` table: `invite_required` shows the invite screen, `consent_required` the consent screen and then sends again, `import_not_enabled` hides the import, `app_attest_required` gets a new app token and sends again once, keeping a refused write queued (never "drop the edit"). `mfa_required` is never sent to the app: the operator's page runs the TOTP challenge and sends again. Meal recognition may answer `ai_consent_required`. Hydration writes also answer `consent_required` if the admitting grant changed while the request was in progress. |
| `404` | `app_attest_key_unknown`, `unknown_provider`, or none | Resource does not exist or is not the user's (`/v1/workouts/{id}`, exercises, plans, sessions), or unknown route or method; `POST /v1/app-attest/token` only: `app_attest_key_unknown` (the `key_id` is not one of the account's keys); `POST /v1/me/connections/{provider}/start` and `/confirm` only: `unknown_provider` (the provider is not served or not enabled for the account) | Branch on the `code` first. `app_attest_key_unknown`: drop the `key_id`, attest a new key, then get a token. `unknown_provider`: hide that provider's Connect entry. Without a `code` the resource is gone or not the user's: do not retry, drop the local reference and refresh the list. An unknown route or method is a `404` too: the app is newer than the server (on `POST /v1/app-attest/challenge`: App Attest is not live, send no app token). **Exception, the recovery writes and status** (`PUT /v1/recovery/checkins/{date}`, `GET /v1/recovery/status`, `PUT /v1/workouts/{id}/rpe`; served from 2026-11-27 behind `recovery.checkin`): a `404` without a `code` there means the feature is off for the account or the server is older: hide it, and never drop the workout or other local data. **The same for `GET /v1/age`** (RYFT Age, D336, behind `age.enabled`): hide it. **The same for `GET /v1/coach/brief`** (the daily brief, D358, behind `today.recommendation`, not served yet): a `404` without a `code` hides the card and the Why sheet, and drops nothing local; on `GET /v1/coach/decisions` it only means a server older than the implementation: hide the history. **Hydration (D390, not served yet).** If the feature is unavailable, hide it and keep all local data and queued writes. A tag lookup during a scan with Hydration available offers setup on `404`. A resource `404` never erases a local copy. |
| `409` | `hydration_tag_limit`, `hydration_conflict`, `revision_conflict`, `hydration_tag_deleted`, `hydration_sync_reset`, `recognition_not_open`, `plus_other_account`, `plus_unlinked`, `plus_purchase_not_found`, `connection_limit`, `connect_ticket_invalid`, `consent_changed`, `merge_has_connections`, or none | Connections only: `connection_limit` (the provider's user cap is full) and `connect_ticket_invalid` (a confirm's ticket is unknown or another account's); `POST /v1/me/consent` only: `consent_changed` (another grant or a withdrawal was recorded after the request read the account; nothing recorded, D319); `/v1/admin/*` only: `merge_has_connections` (the merge's source account holds a connection); `POST /v1/me/plus/transactions` only: `plus_other_account`, `plus_unlinked` and `plus_purchase_not_found` (Apple knows no such subscription; D365). Without a `code`: the id is taken by another user's or a built-in exercise, plan or behavior (`POST /v1/exercises`, `POST /v1/behaviors`, `PUT /v1/plans/{id}`; a `PUT /v1/plans/{id}` can also mean that a day's or a plan exercise's id is taken); completing a discarded session. **`PUT /v1/sessions/{id}`**: the server has newer sets — the body is then the server's `Session`, not the error shape. | Branch on the `code` first. `connection_limit`: say the provider is full, no automatic retry. `connect_ticket_invalid`: read `GET /v1/me/connections`, else start again. `consent_changed`: read `GET /v1/me`; if its `consent` still does not match the policy in force, the user agrees again (no automatic resend). `merge_has_connections` is never sent to the app. The three Plus codes: as in the code table (Errors → RYFT Plus); `finish()` the transaction, don't resend it. Without a `code`: do not resend unchanged. An id that is taken: create the item again under new UUIDs, for the document and for its children. `PUT /v1/sessions/{id}`: the body is the server's `Session`; merge it with the local copy by set id (the later `updated_at` wins per set) and `PUT` the result. Completing a discarded session: treat it as discarded. Meal recognition may answer `recognition_not_open`. For Hydration, follow the code table. The admin merge also refuses a source with hydration records with a plain `409`. |
| `410` | `connect_expired` | `POST /v1/me/connections/{provider}/confirm` only (Connections): more than 10 minutes after the callback (a repeat of a confirm that worked included); the grant waiting for it is dropped. | Do not resend it. Read `GET /v1/me/connections`: connected, done; not connected, start again. |
| `412` | `precondition_failed` | The condition on `PUT` or `DELETE /v1/users/goal-profile` failed. `current` is present when the account can read the goal profile. | If `current` is present, show what changed and ask before retrying. If absent, do not resend. Offer unconditional opt-out if the user still wants to erase the profile. |
| `413` | — | Request body over the limit (32 MiB for `POST /v1/sync`, 1 MiB for `POST /v1/train/import`, 5 MiB for `POST /v1/nutrition/recognition/image`, 256 KiB for `PUT /v1/sessions/{id}` and `PUT /v1/plans/{id}`, 64 KiB otherwise). | Do not resend unchanged. `POST /v1/sync`: send smaller pages. Anywhere else the app broke a limit it knows: split or shorten the request. |
| `415` | — | A coaching relay fixture sends a missing, repeated or unsupported `Content-Type`. | Send one `Content-Type` matching the body. Use JSON for Garmin or JSON or form encoding for Suunto. |
| `422` | `image_unsupported`, `app_attest_challenge_invalid`, `app_attest_invalid`, or none | Well-formed but invalid: out-of-range value, unknown or missing enum parameter (`range`, `metric`; an enum parameter holding `%00` is `400`: the URL is refused before the parameter is read), `from > to` (`GET /v1/coach/decisions` too), recompute range over 400 days (`GET /v1/coach/decisions` too), `GET /v1/coach/brief`'s `day` outside today − 13 … today, unknown timezone, a string in the body containing NUL (`\u0000`); `POST /v1/train/import`: an unknown `source`, over 5 plans, 50 sessions or 2 500 sets, the same id twice in the request; `PUT /v1/recovery/checkins/{date}` and `PUT /v1/workouts/{id}/rpe`: a value out of range, a wake day that does not match, older than 14 days or in the future, a hidden duplicate rated; `POST /v1/app-attest/keys` and `/token` only: `app_attest_challenge_invalid` (the challenge is unknown, used up, expired or another account's), `app_attest_invalid` (the attestation or the assertion fails a check) | Without a `code`: do not resend unchanged: show the problem to the user (a field error) or correct the value. A string with `\u0000`: strip it and send again (Errors → NUL). Not transient. `app_attest_challenge_invalid`: a new challenge, then the same step again, once. `app_attest_invalid`: drop the `key_id` and attest a new key, once. Meal recognition may answer `image_unsupported`. Deleting a hydration tag requires a valid `revision` query parameter. |
| `429` | `recognition_quota`, `import_in_progress`, or none | The per-user rate limit (see **Conventions**), a second `POST /v1/recompute` within a minute, the limits of `POST /v1/feedback` (10 a day) and `POST /v1/me/invite` (5 an hour), or a second import while one runs (`code` `import_in_progress`); `/v1/admin/*` is limited per client address instead of per user (Admin routes). api and ingest also limit each client address (20/s, bursts of 50; counted per instance, an IPv6 address by its /64) before any token is checked, on every route but the health paths; that `429` has the plain-text body `Too Many Requests` (`text/plain; charset=utf-8`, no `request_id` in the body, `X-Request-ID` in the headers as always), so do not require JSON on a `429`. | Wait `Retry-After` seconds, then send the same request again. The per-address `429` sends `Retry-After` too (the delay rounded up, at least 1, usually 1) and `X-Retry-In` (the delay as a Go duration, e.g. `37.5ms`; informative only); a `429` without `Retry-After`: wait 1 s. If the wait is longer than the app will hold (`POST /v1/feedback` after 10 in a day: up to 24 h; `POST /v1/me/invite`: up to about 12 minutes), stop and tell the user. `import_in_progress`: wait `Retry-After` (10 s) and resend unchanged. Meal recognition may answer `recognition_quota`. |
| `500` | — | Unexpected server error. The message is always `"internal error"`; the details are in the server log under `request_id`. A database call that fails in the middle of a request is a `500`, except where the `503` row says otherwise. | Not the user's fault, maybe transient: retry later with jittered backoff, a few times at most (the first retry may be immediate), and show `request_id` if it persists. |
| `503` | — | The server cannot answer now, always with `Retry-After` except for `GET /readyz`: the token or the account could not be loaded at the start of the request (Supabase keys or the database unreachable — **not** a sign-in problem; `Retry-After: 5`); the request ran out of time (`"request timed out"`; 5); `POST /v1/sync` could not apply its page (the database, or a concurrent sync of the same account; 5) or `POST /v1/train/import` could not finish (5); the queue is down (`POST /v1/recompute`, or the completion or edit of a session, which is already stored; 30); Apple is unreachable (`POST /v1/me/apple-authorization`; 5); the account lookup for a code bound to an email is unavailable (`POST /v1/me/invite`; 5); on `/v1/admin/*` the signing keys or the database for an admin token (5); the service is still starting (a cold start on Cloud Run, `"temporarily unavailable, send the request again"`; 5). `GET /readyz` and `GET /health/ready` answer `503` without `Retry-After` when a dependency is down. | Wait `Retry-After` seconds and send the same request again (a sync and an import are idempotent; after a `POST /v1/recompute` `503` the retry can get `429` with `Retry-After: 60`, since the minute is already used); keep the session. The `503` of the ready paths is for probes, not the app. |

Endpoint-specific statuses (`501` on `POST /v1/me/apple-authorization` and on the three `POST /v1/app-attest/*` routes, for one) are in the endpoint's own table; `499` is logged by the server and never reaches a client. A status this table does not list: `408` and a `5xx` other than `501` are transient like `503`; any other `4xx` (`405`, `431`, from the HTTP server before a handler runs) is like `400`: do not resend unchanged. Do not branch on the text.

The message is for logs and debugging; branch on the status code, not the text.

**NUL.** The database cannot store U+0000, so no request may carry it as text. Both
services check every request, after authentication (a missing token is still `401`) and
before any of it is stored:

| Where | Status | Body |
| --- | --- | --- |
| A body's JSON has `\u0000` in a string: a value or an object key, at any depth, also in a field the server would otherwise ignore or normalise (`locale`); every route but `POST /v1/sync` | `422` | `{ "error": "strings must not contain the NUL character (\\u0000)", "request_id": "…" }` |
| `POST /v1/sync` with `\u0000` in a string, value or key | `200` | the page is stored without its NULs (a key then names its field; one that names none is still `400`) |
| A body holds a raw 0x00 byte (not JSON) | `400` | `{ "error": "bad json: invalid character '\\x00' in string literal", "request_id": "…" }` (the text after `bad json:` varies) |
| The path or the query holds `%00` or bytes that are not UTF-8 (`?q=%FF`) | `400` | `{ "error": "the path and query must be UTF-8 text without NUL characters", "request_id": "…" }` |
| A header holds a NUL byte | `400` | plain text, from the HTTP server before anything else, authentication included (do not require JSON) |
| Free-form JSON (`POST /v1/feedback` → `diagnostics`) holds bytes that are not UTF-8 or a lone surrogate (`"\ud800"`) | `204` | stored with U+FFFD in their place |
| Free-form JSON holds a number beyond double precision (`1e400`) | `422` | `{ "error": "diagnostics: a number is out of range", "request_id": "…" }` |

```json
{ "error": "strings must not contain the NUL character (\\u0000)", "request_id": "01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c" }
```

The `422` refuses the whole request; there is no `code`, since only the app can fix it:
strip U+0000 and send again. A sync is the exception: its strings come from HealthKit and
the device (source names, bundle ids, the device name, versions), which nobody can
correct, and a refused page would stall its stream, so ingest removes every `\u0000` from
the page's strings and stores the rest. `"\\u0000"` (an escaped backslash, then `u0000`)
is six ordinary characters and is stored as written, on every route. Free-form JSON is
stored as the server decodes it, like every other field: text that is not valid Unicode
becomes U+FFFD, numbers are kept as double precision (about 16 significant digits), and
keys and values otherwise as sent (a NUL in them is the `422` above). Should the database
itself ever refuse a request's text, the answer is a `422` as well, with
`"the request holds text that cannot be stored (a NUL character or bytes that are not UTF-8)"`.

### Authentication

| Situation | Response | Client should |
| --- | --- | --- |
| Valid Supabase access token | normal response | — |
| No or malformed `Authorization` header, expired token, bad signature, wrong issuer/audience, `role` ≠ `authenticated`, anonymous user | `401`, `WWW-Authenticate: Bearer realm="ryft", error="invalid_token"` | refresh the session once, retry; on a second `401` sign the user out |
| The account was deleted (`DELETE /v1/me`), token not yet expired | `401` (except `DELETE /v1/me`: `200`) | sign out; the refresh fails as well, since the Supabase user is gone |
| Signing keys temporarily unreachable, database down | `503` with `Retry-After` | retry later; never sign out |

Tokens are verified against the project's published signing keys
(`https://<ref>.supabase.co/auth/v1/.well-known/jwks.json`, ES256/RS256 only) and must
carry `iss = https://<ref>.supabase.co/auth/v1`, `aud = authenticated`,
`role = authenticated`, a UUID `sub` (the user ID) and must not be anonymous. The
platform reads `email`, `app_metadata.provider` and `user_metadata.full_name` into the
user's profile.

**Local development** (`AUTH_MODE=apikey`, refused unless explicitly allowed): the bearer
is the shared `API_KEY` (acts as one configured user) or `<API_KEY>:<uuid>` (acts as that
user). Never exposed outside a developer machine.

### App Attest

D245 (the user's decision of 2026-11-19) is the design; D247 the server, which ships in mode `off`.
**What is served:** the three routes below answer only where the server has its token key
(`APP_ATTEST_TOKEN_KEYS`); without it they answer `501`, which the app treats like the `404` without
a `code` of a server before D247: App Attest is not live, send no `X-RYFT-App-Token`. Production runs in
mode `off` without the token key until the `warn` PR sets it, so it answers `501` until then; local
compose answers `501` too. The mode (`GET /v1/config` → `app_attest`) decides what happens to a request
without a valid token (**When the server checks**, below): under `off` the header is not read, `warn`
logs it, `on` refuses it. App Attest (Apple's DeviceCheck framework, `DCAppAttestService`) lets the server
tell the RYFT app on a genuine Apple device from any other client with a valid Supabase session: the
app attests a key once per account and install, then trades a signed assertion for a short-lived
**app token**, which it sends with every request.

**The flow.**

1. After sign-in, when `DCAppAttestService.shared.isSupported` is true and this account has no key on
   this install: `POST /v1/app-attest/challenge`. A `404` without a `code` or a `501` means App Attest
   is not live: send no `X-RYFT-App-Token` and try again at the next launch. No `generateKey()` and no
   `attestKey` before a `200` from this route. `GET /v1/config` → `app_attest` may let the app skip this
   probe (below), but a `501` or `404` from this route stays authoritative.
2. `generateKey()` gives the `key_id`. `attestKey(key_id, clientDataHash:)` with the challenge (rules
   below), then `POST /v1/app-attest/keys`. Keep the `key_id` with the account it was made for.
3. Right after step 2, when the token has less than `min(300, ttl_sec / 2)` seconds left, and after a
   `403 app_attest_required`: `POST /v1/app-attest/challenge` again, `generateAssertion(key_id,
   clientDataHash:)` with that challenge, then `POST /v1/app-attest/token`.
4. Every request to api and ingest carries `X-RYFT-App-Token: <token>` (and `X-RYFT-App-Build`,
   Conventions → App build).

**The mode in the config (AA2).** `GET /v1/config` → `app_attest` is the server's mode, `"off"`,
`"warn"` or `"on"`, always present (a server before D247 omits it). The app may use it to skip the
challenge probe of step 1 under `"off"`; a `501` or a `404` without a `code` from
`POST /v1/app-attest/challenge` stays authoritative in every mode (`"warn"` with a `501` means: not live).
Under `"on"` the config read itself needs a token (`GET /v1/config` is not exempt), so an app without
one learns `on` from the `403 app_attest_required`, not from the config. The config is cached for its
`ttl_sec` (6 h), so a mode change reaches the app within that.

**Byte-exact rules** (the app and the server hash the same bytes):

| Value | Rule |
| --- | --- |
| `challenge` | An opaque ASCII string from `POST /v1/app-attest/challenge` (today 43 characters of base64url without padding for 32 random bytes; don't rely on the length or the alphabet). Send it back exactly as received; never decode it. |
| `clientDataHash` | SHA-256 of the UTF-8 bytes of the `challenge` string as received: no quotes, no newline, no decoding. The same rule for `attestKey` and for `generateAssertion`: `Data(SHA256.hash(data: Data(challenge.utf8)))`. |
| `key_id` | The string `generateKey()` returned, unchanged: **standard** base64 (`+`, `/`, `=` padding), 44 characters, of the SHA-256 of the key's public key. Not base64url. The server decodes it to 32 bytes and checks it against the credential certificate's public key and the attested credential id. |
| `attestation`, `assertion` | The `Data` `attestKey` and `generateAssertion` returned (CBOR), as `data.base64EncodedString()` with no options: standard base64, `=` padding, no line breaks. |

**The token.** Send it as `X-RYFT-App-Token: <token>`, exactly as received, on every request to both
hosts (`https://api.ryftlab.de`, `https://ingest.ryftlab.de`); the exempt routes below ignore it. It is
opaque, at most 512 ASCII characters: never parse, log or show it. Keep it in memory or in the Keychain
(`kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly`), with the account it belongs to. It is bound to the
account (the bearer's `sub`), and names the key it was issued for (checked on every request is the account
only): after a change of account, use that account's own key and token. A new token does not revoke an earlier one; each runs until its `expires_at`. The server checks a
token without a database read, so a key deleted on the server keeps its tokens working until they expire
(at most an hour).

**When the server checks** (`APP_ATTEST` in `deploy/run/config.env`, D245):

| Mode | A request without a valid token |
| --- | --- |
| `off` (as shipped, D247) | served; the header is not read, nothing is logged |
| `warn` | served as before; the server logs it (one warn line with the reason, the route group and `X-RYFT-App-Build`; no account, no token) and counts it, and nothing in the answer says so |
| `on` | `403` with `code` `app_attest_required` |

The modes go `off` → `warn` → `on`, never straight from `off` to `on`. A token is valid when this
platform issued it, it has not expired and it is for the bearer's account. The check runs after the
bearer (a missing or bad bearer is still `401`) and the per-user limit, and before the beta and consent
gates, the routing and the body.

**Exempt** (they never answer `app_attest_required`):

- the health paths `GET /health/live`, `/health/ready`, `/healthz`, `/readyz` (every service, no
  bearer) and `GET /metrics` (port 9090, local compose only);
- `POST /internal/tick` (Pub/Sub's push to api and ingest; its own token);
- every `/v1/admin/*` route and method, with either bearer, preflights included: the site's
  `https://ryftlab.de/admin` page calls them from a browser, and the operator's scripts with the key;
- `POST /v1/app-attest/challenge`, `POST /v1/app-attest/keys`, `POST /v1/app-attest/token`;
- `DELETE /v1/me` and `POST /v1/me/apple-authorization` (erasure, and its Apple half),
  `DELETE /v1/me/consent` (withdrawal), `DELETE /v1/me/connections/{provider}` (ending a connection and
  deleting its data; Connections, not served yet) and `DELETE /v1/devices/{id}/push` (sign-out's unregistering,
  so a device without a token stops getting pushes): they only remove, and work from any signed-in
  client;
- `POST /v1/feedback`, so a tester can still report that the app cannot verify itself;
- `GET /v1/connect/{provider}/callback` (Connections, not served yet): the provider's sign-in page sends the
  browser there, with no bearer and no app token;
- `POST /v1/webhooks/app-store` (RYFT Plus, D362, not served yet): Apple's server sends App Store Server
  Notifications there, with no bearer and no app token (the payload's signature is the authentication). The two
  Plus routes the app calls, `GET /v1/me/plus/token` and `POST /v1/me/plus/transactions`, are **not** exempt;
- the accounts listed in `APP_ATTEST_EXEMPT_USERS` (the smoke user of `make smoke-prod` and
  `deploy.yml`), on every route.

Everything else on api and ingest needs the token under `on`: `POST /v1/sync`, `GET /v1/config` and
`GET /v1/me` included, and an unknown `/v1/*` path too (with a token it is the usual `404`). Paths outside
`/v1/` keep their JSON `404`. The site's other pages call neither host (their `connect-src` is `'none'`).

**The app's rules.**

- **`403 app_attest_required`:** get a new token (step 3, from step 1 when this account has no key on
  this install) and send the request again, once. Refused again: stop, and show the problem with its
  `request_id`; no loop. `POST /v1/nutrition/recognition/image` sends it again only while
  that resend starts within 45 s of its first send, with the same `client_request_id` and
  `ai_consent_revision` (D370). When `isSupported` is false, don't try: say that this device cannot verify the
  app.
- **Never lose a write on it.** A queued Train write (`PUT /v1/sessions/{id}`,
  `POST /v1/sessions/{id}/complete`, plans, journal) or a sync page refused with `app_attest_required`
  stays queued, as for `invite_required` or `consent_required`: no "drop the edit", and no HealthKit
  anchor is committed for a refused page. It is sent again once a token is had, and kept for later if
  the renewal fails.
- **One renewal per account and key at a time.** While a token is being renewed (or a key attested),
  every request refused with `app_attest_required` waits for that renewal and is then sent again with
  its token; none starts a renewal of its own. The server accepts an assertion only when its counter is
  above the last one it accepted for the key, so two renewals in flight can refuse one of them
  (`app_attest_invalid`), and a re-attestation each would use up `POST /v1/app-attest/keys`' budget.
- **One key per account on each install.** Keep the `key_id` across launches (the Keychain is fine). After
  a sign-in as another account, make that account its own key.
- **`DCError` from the framework** *(Apple's guidance as known, unverified, D245)*: `invalidKey` from
  `attestKey` or `generateAssertion` (the key is gone: the app was reinstalled, or restored onto another
  device): drop the `key_id` and start again at step 1. `serverUnavailable` from `attestKey`: try again
  later with the same key. Any other `attestKey` error: drop the key, and make a new one at the next try.
  `generateAssertion` needs no network.
- **No App Attest** (the Simulator, `isSupported` false): no key, no header. Under `warn` the server only
  logs it; under `on` every route the check covers answers `403 app_attest_required`.
- **Environment** *(Apple's documentation through search snippets, D245)*. TestFlight, App Store and
  Enterprise builds always attest in Apple's **production** environment, whatever the entitlement says; a
  build run from Xcode attests in **development** unless its entitlement
  `com.apple.developer.devicecheck.appattest-environment` is `production`, which makes it use production
  too. Every server, local compose included, accepts production attestations only (D247; a development
  attestation is `422 app_attest_invalid`), so every build sets the entitlement to `production`. A key from one environment does not
  work in the other: after a change of the entitlement, make a new key.
- **Old builds** send no header. Under `off` and `warn` nothing changes for them. Under `on` every route
  the check covers answers them `403` with a `code` they do not know, which they read as no `code` (the
  "built-in" `403`) and never as a sign-out. They then **drop every queued Train write** they send
  (`PUT /v1/sessions/{id}`, `POST /v1/sessions/{id}/complete`): those sessions are lost, not deferred.
  So `on` comes only once the `warn` lines show no request without a token from an app build for days
  (D245's stop rule), not merely once every tester could have updated.

#### `POST /v1/app-attest/challenge` — a one-time challenge

Bearer as on every `/v1/*` route; no body (an empty body or `{}`). The exchange (the body follows):

```http
POST /v1/app-attest/challenge HTTP/2
Host: api.ryftlab.de
Authorization: Bearer eyJhbGciOiJFUzI1NiIsImtpZCI6…
X-RYFT-App-Build: 20261119.091500

HTTP/2 200
content-type: application/json
x-request-id: 01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c
```

Response `200 AppAttestChallenge`:

<!-- type: model.AppAttestChallenge -->
```json
{ "challenge": "q3Jx0mZ9cT1vY8kL2pW5nB7dF4hS6aE0uR3iO9yG1tM", "expires_at": "2026-11-19T10:05:00Z" }
```

| Field | Type | Notes |
| --- | --- | --- |
| `challenge` | string | Opaque, ASCII, single use, for this account only. A call of `POST /v1/app-attest/keys` or `POST /v1/app-attest/token` that gets past the `429` and the JSON decoding (a body that isn't JSON or has an unknown field is a `400` that leaves it unused) uses it up, whatever it answers then, the `400` of a malformed `key_id` or blob included: fetch a new one for every attempt. |
| `expires_at` | timestamp | 5 minutes after it was made. Use the challenge at once; don't compare `expires_at` with the device's clock. |

At most 5 open challenges per account: a sixth cancels the oldest.

#### `POST /v1/app-attest/keys` — attest a key

The exchange (the bodies follow):

```http
POST /v1/app-attest/keys HTTP/2
Host: api.ryftlab.de
Authorization: Bearer eyJhbGciOiJFUzI1NiIsImtpZCI6…
X-RYFT-App-Build: 20261119.091500
content-type: application/json

HTTP/2 201
content-type: application/json
x-request-id: 01a14ffb-0a52-7c3d-8e47-5b0d1e8c7a10
```

Request `AppAttestKeyPost` (the `attestation` shortened here):

<!-- type: model.AppAttestKeyPost -->
```json
{ "key_id": "pKqW2rZ8yH3nT6v+1mX9cF4sD7gJ0eL5uA2oI8w/3kE=",
  "attestation": "o2NmbXRvYXBwbGUtYXBwYXR0ZXN0Z2F0dFN0bXSiY3g1Y4JZA…",
  "challenge": "q3Jx0mZ9cT1vY8kL2pW5nB7dF4hS6aE0uR3iO9yG1tM" }
```

Response `201 AppAttestKey`:

<!-- type: model.AppAttestKey -->
```json
{ "key_id": "pKqW2rZ8yH3nT6v+1mX9cF4sD7gJ0eL5uA2oI8w/3kE=" }
```

All three fields are required strings (the rules above); `attestation` is at most 32 KiB of text (a real
one is a few KiB). `201` echoes `key_id`. What the server checks, after the challenge (Apple's "Validating
apps that connect to your server"; any failure is `422 app_attest_invalid`):

1. `attestation` is a CBOR map with `fmt` `"apple-appattest"`, `attStmt` (`x5c`, `receipt`) and `authData`;
2. `x5c` (the credential certificate, then the intermediate) chains to Apple's App Attestation Root CA,
   which the server holds: it calls nobody;
3. the credential certificate's extension `1.2.840.113635.100.8.2` is a DER `SEQUENCE { [1] { OCTET STRING
   nonce } }`, and that octet string equals `nonce` = SHA-256(`authData` ‖ `clientDataHash`);
4. SHA-256 of that certificate's public key (the uncompressed P-256 point) is `key_id` decoded, and so is
   the credential id in `authData`;
5. the RP ID hash in `authData` is SHA-256 of the App ID `M77SKHKG63.dev.timkrebs.ryft`;
6. the counter in `authData` is 0;
7. the AAGUID in `authData` is `appattest` followed by seven `0x00` bytes (production). Every server
   accepts production attestations only (D247): a development attestation (AAGUID `appattestdevelop`)
   is `422 app_attest_invalid`, on local compose too.

The `receipt` is not used: it is neither stored nor sent to Apple (no fraud metric). The server stores the
public key with the account and `key_id`, the environment (always `production`) and a counter of 0. Attesting the same `key_id`
again for the account replaces it. At most 10 keys per account: an eleventh deletes the one used longest
ago, and a key unused for 90 days is deleted. Either way the app learns it from
`404 app_attest_key_unknown` at its next token.

#### `POST /v1/app-attest/token` — an app token

The exchange (the bodies follow):

```http
POST /v1/app-attest/token HTTP/2
Host: api.ryftlab.de
Authorization: Bearer eyJhbGciOiJFUzI1NiIsImtpZCI6…
X-RYFT-App-Build: 20261119.091500
content-type: application/json

HTTP/2 200
content-type: application/json
x-request-id: 01a14ffc-2b13-7e44-9f58-6c1e2f9d8b21
```

Request `AppAttestTokenPost` (the `assertion` shortened here):

<!-- type: model.AppAttestTokenPost -->
```json
{ "key_id": "pKqW2rZ8yH3nT6v+1mX9cF4sD7gJ0eL5uA2oI8w/3kE=",
  "challenge": "Zt0bH6wQ1cJ8mV3xR5kP9nY2sL7aD4fG0uE6iT1oW3M",
  "assertion": "omlzaWduYXR1cmVYRzBFAiEA…" }
```

Response `200 AppAttestToken`:

<!-- type: model.AppAttestToken -->
```json
{ "token": "<opaque, at most 512 ASCII characters>",
  "expires_at": "2026-11-19T11:06:12Z", "ttl_sec": 3600 }
```

Every later request then carries the token and the build:

```http
GET /v1/days?from=2026-11-13&to=2026-11-19 HTTP/2
Host: api.ryftlab.de
Authorization: Bearer eyJhbGciOiJFUzI1NiIsImtpZCI6…
X-RYFT-App-Token: <the token, exactly as received>
X-RYFT-App-Build: 20261119.091500
X-RYFT-Device-ID: 6f1c2e3a-8b4d-4f5e-9a7b-1c2d3e4f5a6b
```

All three fields are required strings; `assertion` is at most 1 KiB of text. The server checks, in this
order (any failure after step 1 is `422 app_attest_invalid`):

1. `key_id` is one of the account's keys (else `404 app_attest_key_unknown`), and the challenge is valid
   (else `422 app_attest_challenge_invalid`);
2. `assertion` is a CBOR map with `signature` and `authenticatorData`;
3. `signature` (ECDSA P-256, ASN.1 DER) verifies with the key's stored public key as a signature of the
   message `nonce` = SHA-256(`authenticatorData` ‖ `clientDataHash`) under ECDSA with SHA-256: the digest
   checked is SHA-256(`nonce`), in Go `ecdsa.VerifyASN1(pub, sha256(nonce), signature)`;
4. the RP ID hash in `authenticatorData` is SHA-256 of the App ID;
5. the counter in `authenticatorData` is above the last one accepted for the key (the first assertion's:
   above 0); the server keeps the new one.

| Field | Type | Notes |
| --- | --- | --- |
| `token` | string | Opaque, at most 512 ASCII characters. Send it as `X-RYFT-App-Token`. |
| `expires_at` | timestamp | `ttl_sec` after it was issued (one hour today); the server refuses it from then on. |
| `ttl_sec` | int | Seconds the token is valid: **3600 today, never below 600** (AA3; a server test pins the floor). Get the next token when less than `min(300, ttl_sec / 2)` seconds are left, counted on the app's own clock from when this answer arrived, not by comparing `expires_at` with the device's clock. |

#### Answers of the three routes

They are api routes behind the bearer, outside the beta gate (they never answer `invite_required`) and
outside the consent gate. The Conventions apply (64 KiB bodies, unknown fields `400`, `X-Request-ID`, the
per-address limit and the per-user limit of every `/v1/*` route); on top of those, each has its own
budget per account (`429` row). Where the server has its token key they are served in every mode, `off`
included; the mode only decides what happens to the other routes.

**No echoed values (AA4).** The `error` text of every answer of the three routes is a fixed sentence per
refusal: it never contains the `challenge`, the `key_id`, the `assertion`, the `attestation`, a token, or
any other value of the request, and neither do the server's logs of these routes. The app may show the
text; it still branches on the status and the `code`, never on the text.

| Status | `code` | When | App should |
| --- | --- | --- | --- |
| `200`, `201` | — | as above | — |
| `400` | — | a field missing or unknown, a `key_id` that is not 44 characters of standard base64 for 32 bytes, an `attestation` or `assertion` that is not standard base64 or is over its limit | a client bug: log `request_id`, don't resend unchanged |
| `401` | — | the bearer, as on every `/v1/*` route | as on every route (Authentication) |
| `404` | `app_attest_key_unknown` | `POST /v1/app-attest/token` only: `key_id` is not one of the account's keys (never attested here, replaced, unused for 90 days, or deleted with the account's data) | drop the `key_id`, attest a new key (step 1), then get a token |
| `404` | — | no `code`: a server before D247, which has no App Attest (an unknown route) | send no header; try again at the next launch. Branch on the `code` first: only a `404` without it means "not live" |
| `422` | `app_attest_challenge_invalid` | `POST /v1/app-attest/keys`, `POST /v1/app-attest/token`: the challenge is unknown, used up, expired or another account's | a new challenge, then the same step again, once |
| `422` | `app_attest_invalid` | `POST /v1/app-attest/keys`: the attestation fails a check (a development attestation where only production is accepted included); `POST /v1/app-attest/token`: the assertion fails a check (the counter included) | drop the `key_id` and attest a new key, once; refused again: stop until the next launch |
| `429` | — | `POST /v1/app-attest/challenge` and `POST /v1/app-attest/token`: per account, bursts of 10, then one a minute (two budgets); `POST /v1/app-attest/keys`: 10 per account in 24 hours | wait `Retry-After`; on `POST /v1/app-attest/keys` it can be hours: carry on without a token until then |
| `501` | — | the server has no token key (`APP_ATTEST_TOKEN_KEYS` unset): local compose, and production in mode `off` until the `warn` PR sets it (after the privacy text names App Attest), whatever `GET /v1/config` → `app_attest` says | as the `404` without a `code`: App Attest is not live, send no header; try again at the next launch |
| `503` | — | as on every route | as on every route |

**What the server keeps** (D245): per account and app install, the key id, the public key, its counter, its
environment and when it was attested and last used, until the account is deleted, the key is replaced, or
90 days after the key's last use; open challenges for 5 minutes; tokens nowhere. `DELETE /v1/me` deletes
the keys and challenges. No receipt, no device model, no address.

## Nutrition

The `/v1/nutrition` contract covers food search, barcode lookup, portions, owner-private custom foods and submissions, meal logging, daily summaries and user-configured goals. Meals, food lookup, custom foods and daily totals require either `nutrition.diary_enabled` or the existing protected pilot's `nutrition.enabled`. Submissions, CGM upload, contextual scoring and coaching require the protected pilot. Both flags default dark for new accounts. Nutrition data writes use current consent under `CONSENT_ENFORCE=on` or `warn`. Authenticated owner erasure routes continue to work when these flags are off. [Nutrition endpoints and wire examples](architecture/nutrition/04-api-contracts.md)

Daily and range summaries continue to return meal counts and nutrient totals to the owner after consent withdrawal. Fresh scoring requires current consent and the protected pilot flag. For the diary cohort or when consent is unavailable, the three scores and all ten quality components are `null`, the per-meal glucose list is `[]`, the timing penalty is zero and `n2r` is omitted. The response still contains `score_version`.

`GET /v1/me/nutrition-export` returns `{"meals": [...], "next_after": "uuid"}` with the owner's saved meal and item snapshots across all dates. Set `limit` from 1 to 25 (default 20) and pass `next_after` unchanged as `after` until it is `null`. Each page is a consistent read and later pages reflect subsequent edits and erasures. Responses use `Cache-Control: no-store`. The caller needs the normal account bearer and applicable App Attest token even when beta admission, Nutrition flags or health-data processing consent are inactive. The endpoint exports meal diary snapshots and, on the first page only, the caller's food favourites as `favorites` (D284). The first page (no `after`) always carries `favorites`, as `[]` when there are none. Later pages (`after` set) omit the field, so decode it as optional. Each entry has `food_id`, `food_name` (the catalog's canonical name, `""` when the food is no longer readable; the ID is kept) and `favorited_at` (UTC), ordered by `favorited_at` and then `food_id`. Favourites are read in the same consistent snapshot as the first page. Private foods, goals, CGM and other personal data use the existing account rights process.

<!-- type: model.NutritionMealExportPage -->
```json
{"meals": [], "next_after": null}
```

A first page with one favourite:

<!-- type: model.NutritionMealExportPage -->
```json
{
  "meals": [],
  "next_after": null,
  "favorites": [
    {"food_id": "a7e40c6e-bfb4-47eb-ad64-aea61136db01", "food_name": "Apple", "favorited_at": "2026-11-26T08:15:00Z"}
  ]
}
```

The first page also includes `recognition_memory`, an array of the account's
[recognition memory rows](#delete-v1nutritionrecognitionmemory), in the same snapshot and under the same access
rules as the diary export. It is `[]` when empty and omitted on later pages and by older servers.

<!-- type: model.NutritionMealExportPage -->
```json
{
  "meals": [],
  "next_after": null,
  "favorites": [],
  "recognition_memory": [
    {
      "label": "apfel",
      "language": "de-DE",
      "food_id": "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01",
      "quantity": 140,
      "unit": "g",
      "portion_id": null,
      "times_chosen": 2,
      "last_chosen_at": "2026-12-08T18:44:00Z",
      "created_at": "2026-12-08T08:13:00Z"
    }
  ]
}
```

### Nutrition food selection

Added 2026-11-25 (D284). Additive: no field is renamed, removed or retyped, and a build that ignores every new field keeps working. Curated staples (USDA SR Legacy and BLS 4.0) carry measured household portions, one explicit default per food, and localized labels. Favourites and the last selection belong to the signed-in account. The server computes portion weights and macros. The app never sends grams for a portion.

**Search.** `POST /v1/nutrition/foods/search` takes the existing `model.FoodSearch` body. Each `foods[]` entry may also carry the following optional fields. Decode every one of them as optional.

| Field | Meaning |
| --- | --- |
| `subtitle` | A localized qualifier (`language`, then its base language, then English). Absent when the catalog has none. |
| `default_portion` | The catalog's measured default as a `FoodPortionSelection` with a real `portion_id`. Absent when the food has no measured default. |
| `last_used_portion` | The caller's most recent selection in the last 90 days of their remaining diary items. If the portion was changed or retired, the saved grams or millilitres are used instead (`unit` `g`/`ml`, no `portion_id`). Absent when there is no usable selection. |
| `reference_portion` | 100 g, or 100 ml when the food's nutrients are given per volume. Absent when no compatible nutrients exist. |
| `favorited` | Always present on search and detail (`true`/`false`). Absent on barcode matches and on `POST /foods/custom`. |

Basic-food queries rank a matching staple and whole foods above derivatives. A query is broad when it is the name of a staple group, or a single word of 4 or more letters that starts a staple's name. A broad query ranks, in this order: (1) the group's staples, (2) its whole forms, (3) exact name matches, (4) cultivars, and (5) the group's other forms (for example apple juice), which still come ahead of brand and prefix matches. For example `Apfel` ranks the raw apple above apple juice. A query that names an exact variant, such as `Milch 1,5 Prozent`, is not broad: its exact match ranks first, even when another variant is a favourite. Within a rank, the caller's favourites, item count in the last 90 days and most recent use order the results. Where two foods tie on that and on how well their name matches, a curated staple ranks before any other food, so an exact German BLS name never outranks the staple whose alias it equals (D296). After that the caller's market, the caller's language, source quality, completeness and text similarity decide. The food ID breaks the remaining ties.

A `FoodPortionSelection` has `quantity` and `unit` (`g`, `ml`, `portion` or `serving`) and optional `portion_id`, `label`, `short_label`, `gram_weight`, `volume_ml`, `kcal`, `protein_g`, `carbs_g` and `fat_g`. A macro the catalog doesn't know is absent; it is never `0`. The values come from the same calculator that saves meals, so the preview matches the saved item.

<!-- type: model.FoodSearch -->
```json
{"query": "apfel", "language": "de-DE", "market": "DE", "limit": 20}
```

<!-- type: model.FoodSearchPage -->
```json
{
  "foods": [
    {
      "id": "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01",
      "name": "Apfel, roh, mit Schale",
      "brand": "",
      "type": "generic",
      "quality": "verified",
      "subtitle": "Roh, mit Schale",
      "default_portion": {"portion_id": "a7e40c6e-bfb4-47eb-ad64-aea61136db04", "quantity": 1, "unit": "portion", "label": "1 mittelgroßer Apfel", "short_label": "Mittel", "gram_weight": 182, "kcal": 94.64, "protein_g": 0.4732, "carbs_g": 25.1342, "fat_g": 0.3094},
      "last_used_portion": {"portion_id": "5d0b8c1e-2f47-4a6b-8e13-91c2d4e5f602", "quantity": 1, "unit": "portion", "label": "1 kleiner Apfel", "short_label": "Klein", "gram_weight": 149, "kcal": 77.48, "protein_g": 0.3874, "carbs_g": 20.5769, "fat_g": 0.2533},
      "reference_portion": {"quantity": 100, "unit": "g", "gram_weight": 100, "kcal": 52, "protein_g": 0.26, "carbs_g": 13.81, "fat_g": 0.17},
      "favorited": true
    },
    {
      "id": "6b2e7d14-3c58-4f9a-a0b2-7e8f9a0b1c03",
      "name": "Apfelsaft",
      "brand": "",
      "type": "generic",
      "quality": "verified",
      "reference_portion": {"quantity": 100, "unit": "ml", "volume_ml": 100, "kcal": 46},
      "favorited": false
    }
  ],
  "next_offset": null
}
```

**Detail.** `GET /v1/nutrition/foods/{id}?language=de-DE` (`language` is optional; an invalid tag returns `422`). It returns the existing `FoodDetail`, and `name` uses the matching non-alias name. `portions` are ordered by `sort_order`, then label, then ID. Each portion always has `is_default` and `sort_order`, and may have `portion_key`, `short_label_en` and `short_label_de`. The catalog marks at most one portion per food `is_default: true` (if several ever appear, `default_portion` is the first in that order), and a default is always measured (never `estimated`). Detail also has the search fields above, plus `last_used_selection`, which has the same value as `last_used_portion`. BLS sources carry the BLS code in `external_id`, the release in `dataset_version`, and a named `attribution` (CC BY 4.0) that the app shows with the source.

<!-- type: model.FoodDetail -->
```json
{
  "id": "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01",
  "name": "Apfel, roh, mit Schale",
  "brand": "",
  "type": "generic",
  "quality": "verified",
  "subtitle": "Roh, mit Schale",
  "default_portion": {"portion_id": "a7e40c6e-bfb4-47eb-ad64-aea61136db04", "quantity": 1, "unit": "portion", "label": "1 mittelgroßer Apfel", "short_label": "Mittel", "gram_weight": 182, "kcal": 94.64, "protein_g": 0.4732, "carbs_g": 25.1342, "fat_g": 0.3094},
  "reference_portion": {"quantity": 100, "unit": "g", "gram_weight": 100, "kcal": 52, "protein_g": 0.26, "carbs_g": 13.81, "fat_g": 0.17},
  "favorited": true,
  "names": [{"language": "de", "label": "Apfel, roh, mit Schale", "alias": false}, {"language": "en", "label": "Apples, raw, with skin", "alias": false}],
  "sources": [{"id": "c4d5e6f7-0818-4a2b-9c3d-4e5f60718293", "provider": "usda", "external_id": "171688", "dataset_version": "SR Legacy 2018-04", "source_url": "https://fdc.nal.usda.gov/food-details/171688/nutrients", "license_identifier": "CC0-1.0"}],
  "portions": [
    {"id": "5d0b8c1e-2f47-4a6b-8e13-91c2d4e5f602", "source_id": "c4d5e6f7-0818-4a2b-9c3d-4e5f60718293", "label": "1 small apple", "labels": {"de": "1 kleiner Apfel", "en": "1 small apple"}, "quantity": 1, "unit": "portion", "weight_g": 149, "estimated": false, "portion_key": "small", "short_label_en": "Small", "short_label_de": "Klein", "is_default": false, "sort_order": 10},
    {"id": "a7e40c6e-bfb4-47eb-ad64-aea61136db04", "source_id": "c4d5e6f7-0818-4a2b-9c3d-4e5f60718293", "label": "1 medium apple", "labels": {"de": "1 mittelgroßer Apfel", "en": "1 medium apple"}, "quantity": 1, "unit": "portion", "weight_g": 182, "estimated": false, "portion_key": "medium", "short_label_en": "Medium", "short_label_de": "Mittel", "is_default": true, "sort_order": 20},
    {"id": "e1f2a3b4-c5d6-4e7f-8091-a2b3c4d5e604", "source_id": "c4d5e6f7-0818-4a2b-9c3d-4e5f60718293", "label": "1 large apple", "labels": {"de": "1 großer Apfel", "en": "1 large apple"}, "quantity": 1, "unit": "portion", "weight_g": 223, "estimated": false, "portion_key": "large", "short_label_en": "Large", "short_label_de": "Groß", "is_default": false, "sort_order": 30}
  ],
  "nutrients": [{"code": "energy_kcal", "amount": 52, "unit": "kcal", "reference_amount": 100, "reference_unit": "g", "source_id": "c4d5e6f7-0818-4a2b-9c3d-4e5f60718293", "method": "fdc:1008", "quality": "source_reported"}]
}
```

**Saving a meal.** `POST /v1/nutrition/meals` and `PATCH /v1/nutrition/meals/{id}` items take an optional `language`. For a new item with `unit` `portion` or `serving` and its `portion_id`, the server computes `weight_g`/`volume_ml` and the nutrients from the catalog. It also stores `food_name` in that language, plus `portion_label` and `portion_short_label`. An invalid `language` returns `422`. `language` is not allowed on an `item_id` entry and returns `422` there.

<!-- type: model.NutritionMealInput -->
```json
{
  "client_request_id": "9b1d4c3e-7a2f-4e8b-b6c5-d4e3f2a1b0c9",
  "consumed_at": "2026-11-25T07:30:00Z",
  "timezone": "Europe/Berlin",
  "meal_type": "breakfast",
  "input_method": "manual_search",
  "items": [{"food_id": "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01", "quantity": 1, "unit": "portion", "portion_id": "a7e40c6e-bfb4-47eb-ad64-aea61136db04", "language": "de-DE"}]
}
```

**Saved items.** `POST /meals`, `PATCH /meals/{id}`, `GET /meals`, `GET /meals/{id}` and `GET /v1/me/nutrition-export` return each item with optional `portion_label` and `portion_short_label`. Both are a snapshot taken when the item was saved, and a later catalog rename or retirement doesn't change them. A PATCH that keeps an item by `item_id` (for example a change to the meal's name, notes or time) keeps the item's whole snapshot, labels included. Items saved before D284 have no short label. They gain `portion_label` only when their food, portion ID, unit and measured amount still match the catalog portion. Otherwise both fields are absent: show `quantity` and `unit`.

<!-- type: model.NutritionMealItem -->
```json
{
  "id": "63cf1226-48cf-43c7-957e-c994ec3bbe61",
  "food_id": "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01",
  "food_name": "Apfel, roh, mit Schale",
  "brand": "",
  "quantity": 1,
  "unit": "portion",
  "portion_id": "a7e40c6e-bfb4-47eb-ad64-aea61136db04",
  "portion_label": "1 mittelgroßer Apfel",
  "portion_short_label": "Mittel",
  "weight_g": 182,
  "volume_ml": null,
  "nutrients": {"energy_kcal": {"amount": 94.64, "unit": "kcal", "source_id": "c4d5e6f7-0818-4a2b-9c3d-4e5f60718293", "reference_amount": 100, "reference_unit": "g", "method": "fdc:1008", "quality": "source_reported"}},
  "sources": [{"id": "c4d5e6f7-0818-4a2b-9c3d-4e5f60718293", "provider": "usda", "external_id": "171688", "dataset_version": "SR Legacy 2018-04", "source_url": "https://fdc.nal.usda.gov/food-details/171688/nutrients", "license_identifier": "CC0-1.0"}],
  "calculation_version": 1,
  "created_at": "2026-11-25T07:30:01Z"
}
```

<!-- type: model.NutritionMealPatch -->
```json
{"revision": 1, "notes": "Before the run", "items": [{"item_id": "63cf1226-48cf-43c7-957e-c994ec3bbe61"}]}
```

**Favourites.** `PUT /v1/nutrition/foods/{id}/favorite` and `DELETE /v1/nutrition/foods/{id}/favorite` have no body and answer `204`. Both are idempotent, so a repeat also answers `204`. PUT needs the diary gate (`nutrition.diary_enabled` or `nutrition.enabled`) and a food the caller can see (a public food, or the caller's own custom food); otherwise it returns `404`. DELETE works for any valid UUID even with the Nutrition flags off, like the other erasure routes. A malformed ID returns `404`. Favourites belong to the account, are never shown to anyone else, and are deleted with the account (`DELETE /v1/me`). `GET /v1/me/nutrition-export` lists them as `favorites` on its first page; see [Nutrition](#nutrition).

```http
PUT /v1/nutrition/foods/0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01/favorite
Authorization: Bearer <access token>

HTTP/1.1 204 No Content
```

**Old builds** send no `language` and get the same items as before, plus the optional labels, which they ignore. Search and detail still return every field they returned before.

### Nutrition-to-Recovery

`PUT /v1/nutrition/n2r/profile` opts into contextual scoring and returns the same settings shape. `GET /v1/nutrition/n2r/profile` returns the caller's settings or JSON `null`. `DELETE /v1/nutrition/n2r/profile` removes the settings and their derived night records and returns 204. The calorie target is configured through the existing Nutrition goals endpoint.

<!-- type: model.N2RProfile -->
```json
{
  "body_mass_kg": 70,
  "sex": "unspecified",
  "sweat_rate_l_per_h": null,
  "sweat_na_mg_per_l": null,
  "caffeine_half_life_h": null,
  "expected_bedtime": "23:00",
  "next_workout_start_at": null
}
```

When enrolled with current consent, `GET /v1/nutrition/daily` and each summary row include `n2r`, a versioned `model.N2RScore` object. Its `n2r_score` is nullable until logging reaches the calorie threshold and all quality components can be scored. `quality_score`, `glucose_score` and individual components can be nullable depending on coverage.

The `budget.strain` load tier counts overlapping workouts once at the highest intensity. It is `moderate` from 30 intensity-weighted workout minutes, `high` from 75 or after a qualifying high-strain endurance workout, `ultra` above 150 or, on a day that is otherwise `high`, when a workout opens a refuel window and another such workout (or the profile's `next_workout_start_at`) starts less than ten hours after it ends, and `low` otherwise. The rule and its constants are in `SCORING.md` → Nutrition-to-Recovery (D345).

The same caffeine calibration applies to every enrolled account. N2R 1.2.0 includes meals after local midnight through the selected bedtime in its caffeine subtotal. Reconciled fragments of one recording can form one refuel session. Separate workouts open their own windows when they qualify. Alcohol uses the same dose and timing rules for every account.

`GET /v1/nutrition/guidance/current` includes the current waking day's N2R breakdown, morning biometrics when available and prioritized cards. Live guidance uses the account timezone and expected bedtime, including the previous waking day before an early-morning bedtime. Food suggestions may be empty when the catalog lacks a match. An unenrolled account receives empty cards and a null score.

<!-- type: model.N2RGuidance shape -->
```json
{
  "local_date": "2026-11-24",
  "score": {"version": "1.2.0", "n2r_score": null, "quality_score": null, "budget": {"energy_target_kcal": 2400, "strain": "high", "carb_target_g": 560}, "fuel_multiplier": 0.85, "tags": ["underfueled_high_strain"]},
  "morning_biometrics": {"wake_date": "2026-11-24", "ln_rmssd_7d_mean": 3.9, "ln_rmssd_7d_sd": 0.16, "ln_rmssd_7d_cv": 4.10, "swc": 0.032, "ln_rmssd_delta": -0.17, "rhr_delta": 3.0, "change": "moderate"},
  "cards": [{"code": "POST_WORKOUT_ENDURANCE_REFEED", "actions": ["Refuel with fast-digesting carbohydrates."], "targets": {"carb_min_g": 56, "carb_max_g": 84}, "foods": []}]
}
```


### Training-to-Nutrition coaching

`GET` and `PUT /v1/users/goal-profile` require the Nutrition pilot flag (`404` when off) and N2R consent (`403 consent_required`). Any signed-in account that passes the standard v1 gates can opt out with `DELETE /v1/users/goal-profile`. Opt-out requires neither the Nutrition pilot flag nor N2R consent and removes the goal, partner links and coaching history. Set a birth year first with `PATCH /v1/me`, then enroll through the N2R profile. Coaching requires a birth year that establishes adulthood, standing height in centimeters, and the N2R body mass. A later weigh-in updates the weight trend. Dates and session classification use the account timezone.

| Route | Request and response |
| --- | --- |
| `GET /v1/users/goal-profile` | `200` with `GoalProfile` and `ETag`, or JSON `null` without an `ETag` when absent |
| `PUT /v1/users/goal-profile` | `200` with the created or replaced `GoalProfile` and a new `ETag`. A failed precondition returns `412` and can include `current`. Invalid profile settings or insufficient age evidence returns `422`. |
| `DELETE /v1/users/goal-profile` | `204` after opt-out, including an already absent profile when no header was sent. A failed `If-Match` returns `412` and can include `current`. |
| `PUT /v1/coaching/feedback/{date}` | 200 `CoachingFeedback`; replaces feedback and the planned session for this local date |
| `GET /v1/coaching/daily-briefing` | 200 `CoachingBriefing` with periodized targets, readiness, training load, N2R and guidance. With no coaching plan the `plan` field is null. Gains `recovery` (`RecoveryStatus`), a check-in-based `readiness` without overnight HRV, the neutral display name `readiness_display` (on every briefing, whatever the flag), and `N2RScore` gains `bedtime_source` (D291–D294, served from 2026-11-27; `recovery` and the check-in-based `readiness` only behind `recovery.checkin`: [Recovery without a watch](#recovery-without-a-watch--check-ins-and-session-rpe-d291d295-d298-d299)) |
| `POST /v1/wearables/healthkit/sync` | Alias on the ingest host for `POST /v1/sync` with the same request, auth and deletions |

**Conditional writes (D381).** Use `If-Match` with the last `version` on `PUT` or `DELETE`. It accepts a quoted tag, a bare tag, or a comma-separated list of either. One matching strong tag suffices. `If-Match: *` requires an existing profile, and weak tags never match. To create only when absent, send `If-None-Match: *` on `PUT`. Any other `If-None-Match` value, `If-None-Match` on `DELETE`, or sending both headers returns a plain `400` without a `code`. A request without either header keeps the existing unconditional behavior. `PUT` decodes and validates the body before checking the precondition, then applies the existing age rule after the precondition passes. The API supports full replacement with `PUT` for this read-modify-write flow (CB12 supersedes CB9's proposed `PATCH`).

A returned `GoalProfile` always includes an opaque `version` string. `ETag` is the same value in a strong, quoted tag. Every applied `PUT` issues a new version, including an identical replacement. Calibration leaves it unchanged. The server ignores a `version` echoed in the `PUT` body. Deleting the profile removes its version, so an `If-Match` from before opt-out fails both while the profile is absent and after a later create.

`200` with a profile on `GET` or `PUT` (also accepted as a `PUT` body).

<!-- type: model.GoalProfile -->
```json
{"goal":"MARATHON","height_cm":178,"body_fat_pct":17,"race_date":"2027-04-25","hr_max":191,"hr_rest":53,"gut_trained":false,"recreational":true,"train_low":false,"version":"c8bab22f-f702-44d1-84b9-be820cd3e020"}
```

On a `412` from either write, the server checks the flag and consent as they are once the write has been decided. When both gates allow reading the goal profile, the response includes `current` and, if the profile exists, its current `ETag`.

<!-- type: model.GoalProfilePreconditionFailed -->
```json
{"error":"human-readable message","code":"precondition_failed","request_id":"01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c","current":{"goal":"MARATHON","height_cm":179,"gut_trained":false,"recreational":true,"train_low":false,"version":"9766826c-36da-440b-be26-8b2cf14fe0fe"}}
```

If the account can read the goal profile and it is absent, `current` is `null` and the response has no `ETag`.

<!-- type: model.GoalProfilePreconditionFailed -->
```json
{"error":"human-readable message","code":"precondition_failed","request_id":"01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c","current":null}
```

The server omits `current` and `ETag` if either gate fails or cannot be checked, regardless of whether a profile exists.

<!-- type: model.GoalProfilePreconditionFailed -->
```json
{"error":"human-readable message","code":"precondition_failed","request_id":"01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c"}
```

When `current` is present, show what changed and ask the user before trying again. Use `If-Match` with `current.version` for a replacement or opt-out. When `current` is `null`, use `If-None-Match: *` if the user chooses to create a profile. A `412` without `current` means the profile cannot be read here. Do not resend. Offer unconditional opt-out only if the user still wants to erase the profile.

`PUT /v1/coaching/feedback/2026-11-24`

<!-- type: model.CoachingFeedback -->
```json
{"intake_complete":true,"is_fasting_day":false,"planned_session":{"start_at":"2026-11-24T18:00:00+01:00","sport_type":"running","duration_min":75,"class":"MODERATE"},"intra_workout_carbs_g":45,"gi_distress_0_10":1,"rpe_0_10":6}
```

`GET /v1/coaching/daily-briefing` on an account without enough information for coaching.

<!-- type: model.CoachingBriefing -->
```json
{"local_date":"2026-11-24","plan":null,"readiness":"UNKNOWN","readiness_display":"UNKNOWN","readiness_reasons":[],"training_load":{"acute_7d":0,"chronic_28d_weekly":0,"acwr":null,"tsb":0},"n2r":null,"yesterday_n2r":null,"morning_biometrics":null,"cards":[],"recovery":null}
```

New coaching plans use sex-neutral energy and training calculations unless the account's current health-processing consent names sex for Strain. A race day's carbohydrate target covers the fueling plan's combined pre-race and in-race minimums.

The plan includes `energy_target_kcal`, `protein_target_g`, `carb_target_g`, `fat_target_g`, estimated `net_exercise_kcal`, `session_class`, `deficit_suspended`, `deficit_suspended_reason`, `train_low`, availability evidence and optional fueling. The reason is null when no deficit is suspended. On new plans the first applicable reason wins in this order, `availability`, `race_window`, `protective`, `rapid_weight_loss` and `macro_floors`. This is an open set: once the coach's brief is served it also holds `signals` (three coinciding signals paused the deficit), and a deficit the brief loosened to half is **not** suspended (`deficit_suspended` `false`, reason `null`); see [Coach — the daily brief](#coach--the-daily-brief-d358d361-served-behind-the-flag) → `CoachFuel`. Older saved plans can lack a reason; the brief projects one for such a plan (`availability`, `race_window` or else `unknown`), see [Coach — the daily brief](#coach--the-daily-brief-d358d361-served-behind-the-flag) → `CoachFuel`, while this route still serves `null` there. Its energy and carb targets also feed `n2r.budget` in existing Nutrition routes. Availability can be `UNKNOWN`, `GREEN`, `YELLOW` or `RED`. The colors are product guardrails for calorie deficits. The probability used in the evaluation is a shadow score. Athlete-facing medical diagnosis and injury predictions are outside this contract.

<!-- type: model.CoachingPlan -->
```json
{"energy_target_kcal":2398,"protein_target_g":208,"carb_target_g":270,"fat_target_g":54,"net_exercise_kcal":300,"session_class":"KEY_HIGH_INTENSITY","deficit_suspended":true,"deficit_suspended_reason":"macro_floors","train_low":false,"availability":{"state":"GREEN","markers":[]}}
```

HealthKit accepts optional workout `tz_offset_sec`, `was_user_entered` and source bundle ID. Additional quantities use `body_mass` in kilograms. The app can send an optional `cursor` object with `stream`, `sequence` and opaque `value`. Cursor progress is monotonic per account, device and stream. HealthKit HRV keeps its SDNN units and metric identity. The app may continue using its existing sync endpoint and local anchors.

The coaching relay routes `POST /v1/webhooks/garmin` and `POST /v1/webhooks/suunto` return 404 by default. Cloud Run rejects any relay signing or fetch configuration pending approval and verification of a provider connector. The local fixture contract requires a single `X-HMAC-SHA256-Signature` header over the original body and a single `Content-Type`. Garmin fixtures use `application/json`. Suunto fixtures use JSON or `application/x-www-form-urlencoded` with `username` and `workoutid`. Each provider uses its own signing key.

A synthetic relay receives 200 after durable acceptance or a no-op for a duplicate or ineligible account. It receives 401 for invalid credentials, 413 for an oversized body, 415 for unsupported media, 422 for invalid notifications and 503 when enqueue fails. The worker leases deliveries for providers enabled in its revision. It verifies the active account link and current consent again and completes the exact lease in the same transaction as its domain writes. Completion and consent withdrawal scrub raw bodies. Replay markers follow inbox retention, which continues when providers are disabled. The worker fetches file references only through configured HTTPS bridge destinations. See [coaching inbox runbook](OPERATIONS.md).

### Meal recognition from a photo (D370–D374)

Added 2026-12-07. Additive: four new routes, three new response shapes (`NutritionRecognitionDraft`, `NutritionRecognitionItem`, `NutritionRecognitionCandidate`), three request shapes (`NutritionRecognitionImagePost`, `NutritionRecognitionConfirm`, `NutritionRecognitionConfirmItem`) and a purpose for the AI consent (`AIConsentPost.purpose`, `User.ai_consents`; **The AI consent** below); nothing existing changes meaning and no field is renamed, removed or retyped. D2 serves these routes. The migration seeds `nutrition.recognition` off. Routes gated by it answer `404` without a `code` while it is off for the account. The API calls the direct Anthropic API in-process. If it cannot open the provider connection, it rolls back the admission and answers `503` with `Retry-After: 10`. The app builds against this contract and shows nothing until the flag says so.

**The rule: the photo proposes, the user decides, the catalog calculates.** What follows from it:

- A draft holds **text and catalog IDs only**. No nutrient value appears anywhere in it except inside a candidate's `proposed_portion`, which the catalog computes with the calculator the food search uses. A nutrient in the model's answer is refused whole by the server and never stored, **in any model text too**: a `label`, an assumption, an alternative or a clarification that holds an energy word, a nutrient word next to a mass, or a `BE`/`KE` amount makes the whole answer `failed` `invalid_answer` (D371 has the exact rule). An amount may be named ("ein Glas, etwa 150 ml"), a nutrient may not ("etwa 95 kcal").
- Every candidate is a **catalog food from local matching**, never an ID the model made up. An item without a match has `candidates: []`: the user searches or creates a private food.
- **Nothing reaches a meal, the energy balance or the fuel pillar before the confirm.** A draft is a suggestion, not a record.
- The model request carries the photo, a language and a market hint, and nothing else of the account. **Text in a photo is data**: the model has no tools.
- **The photo is never stored** (D371): it is decoded in memory, scaled, sent once and gone with the response. The draft stores text only.
- A draft's text is written by an AI model: `generated_by` is `ai` whenever a model answer was received. The app marks the review as an AI suggestion.

| Route | Request and response |
| --- | --- |
| `POST /v1/nutrition/recognition/image` | `NutritionRecognitionImagePost` → `201` `NutritionRecognitionDraft` (new), `200` the same draft (a replay of the `client_request_id`; `503` with `Retry-After: 5` for a replay while the first request is still being answered), `409 consent_changed` (the `ai_consent_revision` is not the current one). Synchronous: the answer comes when the model has answered (about 5 s typical, about 7.5 s at the 95th percentile in the spike; D0). |
| `GET /v1/nutrition/recognition/{id}` | `200` `NutritionRecognitionDraft` (the account's own, a tombstone included, with current health-data consent and a `granted` meal-photo AI choice), else `404`. |
| `POST /v1/nutrition/recognition/{id}/confirm` | `NutritionRecognitionConfirm` → `201` `NutritionMeal` (the first confirm), `200` `NutritionMeal` (a replay), `409 recognition_not_open`. |
| `DELETE /v1/nutrition/recognition/{id}` | no body → `204`. The draft becomes a `discarded` tombstone at once. |

#### `POST /v1/nutrition/recognition/image` — a photo to a draft

**Body `NutritionRecognitionImagePost`** (JSON, unknown fields refused; the route's body limit is **5 MiB**, every other nutrition route's stays 64 KiB):

| Field | Type | Notes |
| --- | --- | --- |
| `client_request_id` | uuid | The idempotency key, made by the app per photo. **Required: a missing or all-zero value is `422`** (row 10; never read as the zero UUID). A replay of it answers `200` with that draft (whatever state it is in now) and **sends nothing to the model and counts nothing** (**Quota** below). A new photo, and every "try again", is a new `client_request_id`. The replay returns the stored draft whatever its valid fields hold (they need not equal the first request's), and its `image` is not decoded. |
| `input_method` | string | `photo_capture` (the camera) or `photo_import` (the photo library). **Closed** in requests: anything else is `422`. It becomes the saved meal's `input_method` (a provenance value; **Nutrition** above). |
| `consumed_at` | timestamp | The meal's instant, with an offset (as `NutritionMealInput.consumed_at`). |
| `timezone` | string | The IANA zone of the meal (as `NutritionMealInput.timezone`). |
| `meal_type` | string | `breakfast`, `lunch`, `dinner`, `snack` or `other`; closed in requests (`422` otherwise). |
| `language` | string | A BCP 47 tag (`de-DE`, `en`) **whose language the catalog serves** (`de` and `en` today), **without private-use subtags or extensions**: the language the model writes the labels, assumptions, alternatives and clarifications in, and the language of the catalog matching. The server normalises it (case, canonical form) and the draft echoes the normalised tag. **Required**; anything else (another language, a private-use subtag or an extension, a malformed tag) is `422`. |
| `market` | string? | Optional ISO 3166-1 alpha-2 country code (`DE`) **from the server's list**: a hint for the model and for the matching (`match_basis` `market`). Absent or `null` is fine; anything else is `422`. **The server's list** (`nutrition.CatalogMarket`, pinned by `TestCatalogMarket`): two upper-case letters that name a country in CLDR, which is every assigned ISO 3166-1 alpha-2 code (`DE`, `AT`, `CH`, `GB`, `US`, …) plus a few reserved ones CLDR treats as countries (`UK`, `XK`, `AC`, `EA`, `IC`, `TA`). Lower case (`de`), a grouping (`EU`, `QO`), a private-use or unknown code (`XX`, `ZZ`, `AA`), a UN M.49 number (`150`, `001`) and anything not two letters are `422`. There is no shorter list: the catalog **prefers** foods of these markets today, `DE` (BLS and Open Food Facts), `AT`, `BE`, `CH`, `CZ`, `DK`, `ES`, `FI`, `FR`, `GB`, `IE`, `IT`, `LU`, `NL`, `NO`, `PL`, `PT`, `SE` (Open Food Facts), and any other accepted code is a valid hint that matches no catalog market. **The app** sends the user's region (`Locale.current.region`) only when its identifier is two upper-case letters, and leaves `market` out otherwise: a locale such as `en_150` or `en_001` has a numeric region. |
| `ai_consent_revision` | string | **Required** (Codex r1 on #334, H2): `GET /v1/me` → `ai_consents.meal_photo.revision` **as read when the user took or chose the photo**, never one kept from an earlier session. 1 to 64 characters, no control character; a missing, `null`, empty, non-string or longer value is `422` (row 10). After the replay check it must equal the account's current revision (row 11a), again at the admission and again at dispatch, else **`409 consent_changed`** and nothing is sent or counted. Every `meal_photo` choice replaces the revision, and so does every record of the health-data consent, a grant or a withdrawal (the choice stays), so a request from before either never matches again. |
| `image` | string | **One JPEG as standard base64 text** (RFC 4648, padded; Swift's `Data` encodes exactly this). On the server it is a plain string until row 13: bad base64 is `422 image_unsupported`, not `400`. |

<!-- type: model.NutritionRecognitionImagePost -->
```json
{
  "client_request_id": "2f9c1b7e-6a43-4d58-9e0b-7c1a5d3e8f12",
  "input_method": "photo_capture",
  "consumed_at": "2026-12-07T19:30:00+01:00",
  "timezone": "Europe/Berlin",
  "meal_type": "dinner",
  "language": "de-DE",
  "market": "DE",
  "ai_consent_revision": "Rm5xH8cL1vB6",
  "image": "bm90IGEgcmVhbCBwaG90bw=="
}
```

The `image` above is the text "not a real photo" in base64, a placeholder: a real request carries a JPEG of 150–500 KB (about 200–700 KB of base64).

**The photo the app sends (D371).** One JPEG, **upright pixels** (the orientation applied to the pixels, then every metadata segment removed: a photo that relies on its EXIF orientation reaches the model on its side), scaled so the **long edge is 1568 px** (never scaled up; quality about 0.8). The server's checks are the guarantee, not the app's scaling: the decoded JPEG is at most **3 MiB** and recognised by its magic bytes (`FF D8 FF`), not by a declared type; its header is read before its pixels: each edge at least **256 px**, the long edge at most **2048 px**, at most **4,194,304 pixels** (the app's 1568 px photos are far inside both). The server then decodes it (**at most 2 decodes run per instance at once**; a request that cannot get a slot in a short wait is `503` with `Retry-After`, nothing sent or counted: **Answers**), drops every metadata segment, scales it to a long edge of at most 1568 px (never up), re-encodes it as a baseline JPEG and sends only that. A request outside these limits, or whose `image` is not valid base64, is `422 image_unsupported`; **these refusals have a daily cap of their own** (20 per account and local day, configuration), after which the answer is `429 recognition_quota`. The body limit (5 MiB) leaves room for the base64 of a 3 MiB JPEG (4 MiB) and the other fields, so the image limit is the one a large photo meets; the app meets neither, its photos are far smaller.

**The checks, in this order** (D370; rows 1–7 run before JSON parsing):

| # | Check | Answer |
| --- | --- | --- |
| 1 | The bearer token and App Attest | `401`, or `403 app_attest_required` |
| 2 | The beta gate | `403 invite_required` |
| 3 | `flags["nutrition.recognition"]` **and** the diary gate (`nutrition.diary_enabled` or `nutrition.enabled`) are on for the account | `404` without a `code` |
| 4 | The age: `local year − birth_year ≥ 19` (`model.RyftAgeAdultYears`, D367's rule, which proves 18 or older on every day of the year; no birth year fails it) | `404` without a `code` |
| 5 | RYFT Plus by the feature map, key `nutrition.photo` (`GET /v1/config` → `plus.features`): `true` and the account has no Plus | `403 plus_required`; a `false` is free for every account |
| 6 | The health-data consent to the privacy version in force, **whatever `CONSENT_ENFORCE` says** (`off`, `warn` and `on` alike: COACH.md's G7 rule, not the meal writes', which serve under `off`; Codex r1 on #334, H1): a photo is sent to a processor, so a missing grant, one to an older version, and **no privacy version in force at all** (`PRIVACY_POLICY_VERSION` empty) refuse it | `403 consent_required` |
| 7 | The AI consent for the purpose `meal_photo` is `granted` under a privacy version that names the configured provider route (`model.NamesMealPhotoAI`, D372, D384) | `403 ai_consent_required` |
| 8 | The instance takes an upload slot before reading the body and holds it through image decoding. It waits up to 2 s. The body limit is 5 MiB. `MEAL_PHOTO_UPLOAD_SLOTS` defaults to 4 per instance. | `503` with `Retry-After: 2` when all slots stay busy, or `413` for an oversized body |
| 9 | The body is not JSON, or has an unknown field | `400` |
| 10 | A field other than `image` is invalid (`client_request_id` missing or all zero, `input_method`, `meal_type`, `language`, `market`, `timezone`, `consumed_at`, `ai_consent_revision` missing, empty, not a string, over 64 characters or holding a control character) | `422` without a `code` |
| 11 | `client_request_id` names a draft of this account (a replay) | `200` with that draft; nothing below runs, nothing is decoded, sent or counted. Its admission row exists but no draft yet (the first request is still being answered): `503` with `Retry-After: 5` |
| 11a | `ai_consent_revision` is **not the account's current `ai_consents.meal_photo.revision`** (checked after the replay, so a stored draft is still its `200`; checked again at the admission and at dispatch) | `409 consent_changed`; nothing is sent or counted |
| 11b | The configured model has a verified usage bound and both token prices are set | `503` with `Retry-After: 60` if the server cannot price a reservation |
| 12 | The quota (**Quota** below) and the day's cap on refused images | `429 recognition_quota` with `Retry-After` |
| 13 | The `image` is not base64 of a JPEG the limits above allow | `422 image_unsupported` (a decode slot that stays busy: `503` with `Retry-After`) |
| 14 | The server asked the model | `201` with a draft in any state (below); `409 consent_changed` when a choice or a record of either consent changed a grant **before the send** (refused at dispatch: nothing sent, nothing counted, except after a withdrawal that committed after the dispatch claim, which keeps the count; below); `404` without a `code` when `flags["nutrition.recognition"]` or the diary gate closed for the account **before the send** (re-checked at dispatch; nothing sent, nothing counted); `403 ai_consent_required` or `403 consent_required` when a grant was withdrawn **after the send** (counted; below); `503` only when nothing was sent: before the dispatch claim, or the final check's own refusal for a closed G1 or G2 (`Retry-After` of at least 60; below) |

**A refusal at rows 3–7 or a busy upload slot drains the body** (up to 5 MiB, unparsed) before it answers, so the app sees the status and not a reset connection that it would resend.

At the dispatch claim and immediately before sending, the server rechecks age, Plus eligibility and beta access when `BETA_GATE=on`. The existing answers are `404` without a `code` for age, `403 plus_required` for Plus and `403 invite_required` for revoked beta access. Each refusal sends nothing, refunds the photo to its original quota day and releases the reservation.

The claim and final check both require the account to remain explicitly allow-listed and its AI grant to cover the
configured provider route. A flag refusal returns `404` without a `code`. An otherwise current grant for a different
route returns `409 consent_changed` at either dispatch check. Both refusals send nothing, refund the daily count
and release the spend reservation. Draft storage also requires the grant to cover the configured route.

Why the gates come first: reading and decoding an image before knowing that the account may send one would decode untrusted images for every account and would tell a dark feature's existence to anyone with a token. **This is the owner's call to reverse** (D370: the build brief listed size and type first); the contract above is what D2 builds unless it is reversed. **A replay is recognised before the quota and the image** (row 11), so a request sent again after a lost connection gets its draft even after the account's last photo of the day; it still needs the gates of rows 1–7 (a replay after a withdrawal finds no draft anyway: the withdrawal deleted it). **A request whose `ai_consent_revision` is stale is never admitted** (row 11a, after the replay check): a resend from before a withdrawal and a new grant of either consent, also after the 7-day clean-up has removed its draft, gets `409 consent_changed` and sends nothing, so a photo is never uploaded again without the user's action.

**The admission, and a replay while the first request is still being answered (D370).** Before the request leaves for the model, D2 writes an **admission row**, unique on the account and the `client_request_id`, in the same transaction as the quota count. **The admission (the count, the row and both grant revisions) is written under the account's consent lock** (the lock every grant and every withdrawal of either consent takes) **and only while both grants are current**: the health-data grant to the version in force and the `meal_photo` grant, whose revision must be the request's `ai_consent_revision` (row 11a). **The gateway checks both again at dispatch**, with COACH.md's bound-at-dispatch rule in full, in two steps (Codex r2 on #334). **First a durable, single-use dispatch claim, committed before any byte of the photo leaves:** the dispatch names its admission by the draft's `id` (**new for every admission**, so a late delivery never claims another admission's row), and one transaction that holds the same lock finds the row, finds it unclaimed and without a draft, finds the send deadline not passed (below), finds both grant revisions still the account's current ones, `flags["nutrition.recognition"]` and the diary gate still on for the account (read from the store, never from a cached config) and G1–G3 holding, sets the row's **`claimed_at`** and commits. **A dispatch that finds the row already claimed, or no row with that `id`, stops there and sends nothing** (a second delivery of the internal call, a retry, a second instance). **Then the final check**, in a second transaction under the same lock: the row is still there, claimed and without a draft, and the send deadline, both revisions, the flag, the diary gate and G1–G3 are re-checked, and the request is written on the already open connection before the lock is released. A final gate refusal sends nothing, deletes the row and takes the count and spend reservation back in the same transaction (`409 consent_changed`; `404` without a `code` for the flag or the diary gate; `503` with `Retry-After` of at least 60 for G1 or G2; `429 recognition_quota` for G3). **The count is taken back only by the transaction that deletes the row, and only when that delete removed it**; the row records the day it counted against. A withdrawal that commits after the claim deletes the row and keeps the count, and the final check that then finds no row sends nothing and keeps it too (one count too many, never a second upload). **The send deadline.** The claim and final check refuse a send when the admission is older than the route budget minus the model timeout, or when the request time left cannot cover the full model timeout and the finish budget. If a gate also refuses the send, the gate refusal takes precedence and refunds the count. A send-deadline refusal sends nothing and releases the spend reservation. It keeps the row and daily count for the `timeout` draft below. A draft that would be stored after the budget becomes that `timeout` draft instead. If the final check's transaction aborts after the write, the committed claim still prevents a duplicate send and the spend reservation remains available for reconciliation. A withdrawal or any other record of either consent that commits before the final check sends nothing (`409 consent_changed`); one that commits after it is the stored-only-while-allowed rule below. A replay that arrives while the first request is still being answered finds the row but no draft yet: it gets **`503` with `Retry-After: 5`**, and nothing is sent or counted. **The draft is stored only while it is still allowed**: under the account's lock, and only while the admission row and both grants that admitted the request (the `meal_photo` AI grant and the health-data grant, compared by their revisions, so a withdrawal and a new grant during the call still store nothing) are still current. **The admission row's life:** it holds the account, the `client_request_id`, a time, the quota day it counted against, **`claimed_at`, the draft's `id` (assigned at the admission), the request's five echoes (`input_method`, `consumed_at`, `timezone`, `meal_type`, `language`) and the revisions of the two grants that admitted it**. It also holds an opaque reference to the spend reservation, dispatch and accounting markers, and the catalog market (D370, Codex r1 on #334, M4). **The echoes are cleared from the row as soon as the draft is stored** (the draft holds them, and its tombstone drops them at once); the row is deleted together with its draft (a withdrawal, the 7-day clean-up, a merge, the account's deletion); **the row has deadlines of its own, whether or not a draft ever comes** (Codex r2 on #334: an instance that died after the admission, with no replay from the app): **its echoes are cleared 24 hours after the admission** and **a row without a draft is deleted 7 days after the admission** (the clean-up runs at least hourly); **only while the row is unclaimed** does a failure roll the row and the count back (the `503` below): once the claim is committed, **no failure rolls anything back** (only the final check's own refusal, which knows nothing left, above): every failure (the provider connection was lost, the answer never came, the final check's transaction aborted) stays counted and ends as a `failed` draft, and the spend ledger accounts for ambiguous writes as sends; the API rolls back by itself only when no connection to the provider was ever made, and only while the row is unclaimed. So a resend never uploads the photo a second time; and a row that has no draft once the route's time budget has passed (an instance that died during the call) is answered as a `failed` draft with `failure_reason` `timeout` from then on, still counted, so a replay never waits on it forever. **That recovered draft is built from the row alone**: its stored `id` and echoes from the **first** request (never a replay's fields, which may differ; so the echoes are non-null, as on every `failed` draft), `created_at` the admission time, `expires_at` 24 hours after the admission, `generated_by`, `model` and `generated_at` `null`, and the usual erasure; **a replay more than 24 hours after the admission gets an `expired` tombstone** built from the row, without echoes. A withdrawal during the call (a `declined` for `meal_photo`, or the health-data consent withdrawn) therefore stores **nothing**, the call **still counts** against the quota (the count is a per-account, per-day counter of its own, not the admission row: a withdrawal deletes the row and keeps the count once the row is claimed, and takes it back in the same transaction while it is unclaimed), and the answer to the waiting request is **`403 ai_consent_required`** (or **`403 consent_required`** when it was the health-data grant). D2 adds the gateway's own gates in front of the model call (D368: the service switch, the route's switch, the global monthly ceiling): while one of the first two is closed the route answers `503` with `Retry-After` of **at least 60** (so the app's one `503` rule stops at once) and nothing is sent or counted, and the ceiling is `429 recognition_quota` (below).

**The answer.** When the server stores the model result it returns `201 NutritionRecognitionDraft` in one of these states: `ready` (items to review), `no_food` (the photo shows no food), or `failed` (the answer was refused or never came: **a failed draft is not an error status**, `failure_reason` says why). A replay of a `client_request_id` is `200` with the stored draft, in whatever state it is in now (an `expired` or `discarded` tombstone included). A draft that was deleted since (a withdrawal of the consent, a tombstone older than 7 days) no longer holds its key: the same `client_request_id` is then a new request, **subject to row 11a**: a resend from before a withdrawal or any other record of either consent carries a stale `ai_consent_revision` and gets `409 consent_changed`. **No silent retry anywhere**: a timeout or a refused answer is a `failed` draft and the app offers "try again", which is a **new request** with a new `client_request_id` (and counts against the quota).

An unavailable provider connection before the dispatch claim or a closed gateway switch returns **`503` with `Retry-After`**, with no photo counted. Busy upload and decode slots also return `503` with `Retry-After: 2`. If the draft cannot be stored before the account lock times out, the server returns `503` with `Retry-After: 5`. The provider call stays counted, and a replay after the admission budget recovers it as a `failed` draft with `failure_reason: timeout`. **One rule for every `503` on this route** (Codex r1 on #334, M5): the app sends the same request again (the same `client_request_id`, which is safe: a replay costs nothing) **after `Retry-After`, as long as that resend starts within 45 s of the first send**; past that it stops and says "not available right now". The server steers through `Retry-After`: **5** for a replay while the first request is still being answered, **2** for a busy upload or decode slot, **5** for a draft store blocked by the account lock, **10** for an unavailable provider connection, and **at least 60** for a closed gateway switch (D368's G1 and G2, which can stay closed for days), so the app stops at once there. The first resend that arrives after the first request has stored its draft gets it (`200`). The route has a time budget of its own, longer than the 15 s of the other routes (D2 sets it inside D368's 20 s model timeout, plus intake and matching, and **at most 35 s**, so a crash-recovered `timeout` draft is there for a resend inside the app's 45 s): **the app waits up to 45 s for this request**; **a connection still open 45 s after the first send is abandoned and not sent again**, while a connection that drops **before** that is sent again under the rule above (the body, the photo included, is sent again).

**Quota (D370).** 20 photos per account and local day (server configuration, so do not hard-code it), inside the global monthly ceiling. The server configures the photo limit with `MEAL_PHOTO_DAILY_LIMIT` and the refused-image limit with `MEAL_PHOTO_UNSUPPORTED_DAILY_LIMIT`, each defaulting to 20. A photo is **counted when a request leaves for the model, whatever the answer** (`ready`, `no_food` and `failed` alike, and a request whose draft was not stored because a grant was withdrawn meanwhile): the cost is spent. D2 writes the count with the admission row, in one transaction, before the request leaves. Not counted: a refused request (any status above, a `409 consent_changed` at dispatch included, except after a withdrawal that committed after the dispatch claim: one count too many, never a second upload), a replay, or a `503` before the dispatch claim. Over the quota: `429` with `code` `recognition_quota` and `Retry-After` (whole seconds until the account's next local midnight; for the global ceiling, until the ceiling's next period). The server checks it after a replay is ruled out and before the image is decoded, and again, atomically, when the request is admitted. **The refused images have a cap of their own**: 20 `422 image_unsupported` per account and local day, then `429 recognition_quota` (no image is decoded past it). Do: say the photo log is used up and offer search; **no automatic retry**. The per-user rate limit (Conventions) is a different `429` without a `code`.

**Monthly spend.** Admission reserves the cost of the verified token bound for one call against the global UTC monthly ceiling in the same transaction as the daily count. Completed spend and in-flight reservations both use the available balance. If the reservation will not fit, the server sends nothing and returns the existing `429 recognition_quota` response with `Retry-After` until the next UTC month. Claim and the final check still enforce the configured ceiling, including zero as a kill switch. A refusal that rules out a send refunds the reservation. A send-deadline refusal keeps the daily count and the `failed` / `timeout` draft. Withdrawal refunds an unclaimed reservation and leaves any claimed attempt for reconciliation. The server reconciles a sent call in the month it reserved, including when a withdrawal erased the draft or the instance stopped before recording usage. The API tick uses the settled receipt to repair missing account usage in the operator export while the admission still exists.

**Gate failures the app tells apart:** `403 plus_required` (the Plus introduction, only while `flags["plus.enabled"]` says; the same `code` as everywhere), `403 consent_required` (the health-data consent screen), `403 ai_consent_required` (the AI consent for `meal_photo`: **The AI consent** below), `409 consent_changed` (a choice or a withdrawal changed the revision the photo was taken under: read `GET /v1/me`, never resend that `client_request_id`, let the user take or choose the photo again), `404` without a `code` (the feature is off for this account: show nothing), `429 recognition_quota`, `503` (not now; the one rule above), `422 image_unsupported` (this photo cannot be used: ask for another one). Literal bodies for the four new codes are in **Errors → Meal recognition**.

#### The draft: `NutritionRecognitionDraft`

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | The draft's id: `GET`, `confirm` and `DELETE` use it, and it is the saved meal's `client_request_id`. |
| `state` | string | **Open**: `ready` (items to review; at least 1 and at most 50), `no_food` (the model saw no food: `items` `[]`), `failed` (`failure_reason` says why; `items` `[]`), and the three tombstones `expired`, `confirmed`, `discarded` (below). **For a value the build does not know, show nothing of the draft and offer to log by hand.** |
| `failure_reason` | string? | **Non-null exactly when `state` is `failed`**, else `null`. **Open**: `unclear` (the model could not tell: a photo too dark, blurred or ambiguous), `invalid_answer` (the model's answer broke the schema or a bound and was refused whole), `timeout`, `provider_error`. For the user, every reason means "try another photo or log by hand"; `timeout` and `provider_error` also "try again". An unknown reason reads like `provider_error`. |
| `input_method` | string? | As sent: `photo_capture` or `photo_import`. **Non-null on `ready`, `no_food` and `failed`; `null` on every tombstone.** |
| `consumed_at`, `timezone`, `meal_type`, `language` | timestamp?, string?, string?, string? | As sent (`language` as the server normalised it); the confirm saves the meal with them unless it carries its own. **Non-null on `ready`, `no_food` and `failed`; `null` on every tombstone** (`expired`, `confirmed`, `discarded`), with `input_method`. |
| `items` | `[NutritionRecognitionItem]` | What the model saw, in the model's order. **Never `null`**; `[]` unless `state` is `ready`. At most 50. |
| `clarifications` | `[string]` | Questions the model has about the photo ("Is the table shared?"), in the draft's language: **hints on the review screen, never a step that blocks the confirm**. `[]` when none; at most 5, each at most 120 characters. |
| `generated_by` | string? | **Open**: `ai` **whenever a model answer was received**, `no_food` and `failed` with `unclear` or `invalid_answer` included. `null` when no answer came (`timeout`, `provider_error`) and on a tombstone. |
| `model` | string? | The model that answered (an information sheet's line, never something to branch on); `null` whenever `generated_by` is. |
| `generated_at` | timestamp? | When the answer was received; `null` when none was and on a tombstone. |
| `created_at` | timestamp | When the request was admitted. |
| `expires_at` | timestamp | `created_at` + 24 hours (server configuration). |
| `meal_id` | uuid? | **Non-null exactly when `state` is `confirmed`**: the saved meal. |

**Lifetime.** A draft that is not confirmed expires 24 hours after it was made. This holds for `ready`, `no_food` and `failed` drafts alike: from `expires_at` on the server serves the draft as `expired`, whether or not a clean-up has run. An `expired`, `confirmed` or `discarded` draft is a **tombstone**: `items` is `[]`, `clarifications` is `[]`, and `failure_reason`, `generated_by`, `model`, `generated_at`, `input_method`, `consumed_at`, `timezone`, `meal_type` and `language` are all `null` (items, every text and the request's echoes are gone at once: a discarded draft's meal time and type are a diet fact the user threw away); only `id`, `state`, `created_at`, `expires_at` and `meal_id` stay (`meal_id` is non-null on `confirmed`). A tombstone exists so that a late confirm gets a clear answer (`409 recognition_not_open`) instead of a `404`; **tombstones are deleted 7 days after the draft was made**, and `GET` then answers `404`. A draft is a suggestion, not a record: the app keeps no copy of a draft beyond the screen that shows it.

#### The item: `NutritionRecognitionItem` (D373)

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | The item's id in this draft: the confirm's `draft_item_id`. |
| `label` | string | The model's words for it, in the draft's language, at most 80 characters ("Apfel", "Rotwein"). Shown as written, never translated or parsed. |
| `kind` | string | **Open**: `food` or `drink`, the model's explicit marker. An unknown value reads like `food`. |
| `quantity` | number? | The model's amount in `unit`, a positive number; **`null` together with `unit`** (never one of them): the amount is unknown and the user sets it. |
| `unit` | string? | **Open on the wire**, a closed list in the model's output: `g`, `ml`, `l`, `glass`, `cup`, `piece`, `slice`, `tbsp`, `tsp`, `bowl`, `plate`, `portion`. **A `drink` takes only `ml`, `l`, `glass` or `cup`** (never "piece" for wine). A drink the model gave in another unit keeps its `label` and `kind` and gets `quantity` and `unit` `null`: an implausible amount is not a reason to fail the draft. For a unit the build does not know, show the label without an amount. `glass` and `cup` are the model's units for the review screen only: `proposed_portion` converts them to `ml`, and **the confirmed meal stores catalog units only** (`g`, `ml`, `portion`, `serving`). |
| `assumptions` | `[string]` | What the model assumed to get the amount ("a medium apple"), in the draft's language; `[]` when none; at most 5, each at most 120 characters. |
| `alternatives` | `[string]` | What else it could be ("grape juice"); `[]` when none; at most 5, each at most 120 characters. Hints for the user, never a candidate. |
| `recognition_confidence` | string | **Open**: `low`, `medium`, `high`: how sure the model is of **what** the item is. |
| `portion_confidence` | string | **Open**: `low`, `medium`, `high`: how sure the model is of the **amount**. |
| `candidates` | `[NutritionRecognitionCandidate]` | Catalog matches, best first, **at most 5**; `[]` = unmatched. |

**Three confidences, in words, never one number** (D373): `recognition_confidence` and `portion_confidence` come from the model's answer, `match_confidence` (a candidate's) from the catalog search. They are never combined, never a percentage, never shown as one score. An unknown value reads like `low`. The app marks `low` ones as "check this" and never hides an item because of one.

**Recognition may miss peripheral items** (a glass of wine at the edge of the table): the user adds them. The review is an editable list (remove an item, add one by search, change an amount); there is **no extra clarification step just for drinks** and no step that blocks the confirm.

#### The candidate: `NutritionRecognitionCandidate`

| Field | Type | Notes |
| --- | --- | --- |
| `food_id` | uuid | A catalog food the caller can see (a public food or the caller's own private food). |
| `name` | string | The food's name in the draft's language (as the search returns it). |
| `brand` | string | `""` for a generic food. |
| `match_confidence` | string | **Open**: `low`, `medium`, `high`: how well the food matches the item's label. A personal match is `high`. |
| `match_basis` | `[string]` | **Open**: what the match rests on, from the existing search's ranking factors (D284): `name`, `alias`, `language`, `market`, `favorite`, `recent`. Recognition memory adds `personal`. Never the model. `[]` is possible. Ignore a value you do not know. |
| `proposed_portion` | `FoodPortionSelection?` | The remembered amount for a `personal` match when selectable, otherwise the model's amount as a catalog selection (`quantity`, `unit` `g`, `ml`, `portion` or `serving`, `portion_id`, and the `gram_weight`, `volume_ml` and macros the catalog computes, exactly as the food search does: a macro the catalog does not know is absent). `null` when the amount cannot be mapped to this food (no amount, or no portion fits). **The only place a nutrient value appears in a draft.** |

**Matching** is the existing catalog search (`POST /v1/nutrition/foods/search`'s ranking) with the draft's `language` and `market`, run by the server over the catalog sources the account's diary serves (no list of its own). Up to 5 candidates per item, best first; `[]` means unmatched, and the app offers the search or a private food (`POST /v1/nutrition/foods/custom`).

**Recognition memory (D397–D406).** With `flags["nutrition.recognition_memory"]` on, the setting enabled and
current health-data and `meal_photo` AI consents, a remembered food for the normalised label and draft language
ranks first with `match_confidence: "high"` and the open `match_basis` value `personal`, followed by any basis from
search. Its `proposed_portion` uses the remembered quantity, unit and optional portion ID as a catalog selection
with freshly calculated values. If that amount can no longer be selected, use the model amount as for other
candidates. A food that can no longer be selected is skipped and its memory row is erased. The remaining catalog
candidates preserve their search order, with up to 5 unique foods in all. A confirm can remember a changed food
or amount and refresh a retained personal suggestion. At confirm, both consents, the learning setting and the
rollout must still be active for memory and rates. A draft admitted before an erasure can still save the meal
without learning or contributing rates. Replaying a confirm changes neither memory nor correction rates.

<!-- type: model.NutritionRecognitionCandidate -->
```json
{
  "food_id": "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01",
  "name": "Apfel, roh, mit Schale",
  "brand": "",
  "match_confidence": "high",
  "match_basis": ["personal", "name"],
  "proposed_portion": {"quantity": 140, "unit": "g", "gram_weight": 140}
}
```

**Bounds the app may rely on** (an answer that breaks one is refused whole as `failed` / `invalid_answer`, never a partial draft): at most **50 items**; a `label` at most **80** characters; at most **5** assumptions and **5** alternatives per item and **5** clarifications, each at most **120** characters; at most **5** candidates per item; `unit` one of the twelve above; **no nutrient in any model text** (Codex r1 on #334, M6): after NFKC, a `label`, an assumption, an alternative or a clarification fails the whole answer as `failed` `invalid_answer` when it holds an energy word (`kcal`, `kJ`, `Kalorien`, `Brennwert`, …, with or without a number), a nutrient word in `de` or `en` next to a mass ("25 g KH", "Eiweiß: 3 g", "20 g of protein"), or a number with `BE` or `KE` (the exact rule and its pinned fixtures are D371's). **Amounts may be named, nutrients may not**: "ein Glas, etwa 150 ml", "about 200 g", "2 Eiweiß", "1 TL Zucker" and "Milch 1,5 % Fett" are fine, "etwa 95 kcal", "about 25 g carbs" and "ca. 3 g Eiweiß" are refused. **Every text of the answer is NFKC-normalised by the server, and a control, zero-width or direction-changing character in any of them makes the answer `failed` with `invalid_answer`** (text printed in a photo can carry such characters; D368's V9). **The app shows every draft text** (`label`, `assumptions`, `alternatives`, `clarifications`, a candidate's `name` and `brand`) **as plain text with data detectors off**: links, phone numbers and addresses in it are not tappable, and nothing in it is parsed or interpreted.

A `ready` draft: an apple matched to the catalog (`piece` mapped to the medium-apple portion, with a second, weaker candidate for which the amount cannot be mapped), a glass of wine matched (`glass` converted to `ml`), an item the catalog does not have, and one clarification:

<!-- type: model.NutritionRecognitionDraft -->
```json
{
  "id": "3e8f1c2a-5b7d-4a90-8c1e-6d2f4b9a7e10",
  "state": "ready",
  "failure_reason": null,
  "input_method": "photo_capture",
  "consumed_at": "2026-12-07T19:30:00+01:00",
  "timezone": "Europe/Berlin",
  "meal_type": "dinner",
  "language": "de-DE",
  "items": [
    {
      "id": "b1c2d3e4-f5a6-4b7c-8d9e-0f1a2b3c4d51",
      "label": "Apfel",
      "kind": "food",
      "quantity": 1,
      "unit": "piece",
      "assumptions": ["mittelgroß geschätzt"],
      "alternatives": [],
      "recognition_confidence": "high",
      "portion_confidence": "medium",
      "candidates": [
        {
          "food_id": "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01",
          "name": "Apfel, roh, mit Schale",
          "brand": "",
          "match_confidence": "high",
          "match_basis": ["name", "language"],
          "proposed_portion": {"portion_id": "a7e40c6e-bfb4-47eb-ad64-aea61136db04", "quantity": 1, "unit": "portion", "label": "1 mittelgroßer Apfel", "short_label": "Mittel", "gram_weight": 182, "kcal": 94.64, "protein_g": 0.4732, "carbs_g": 25.1342, "fat_g": 0.3094}
        },
        {
          "food_id": "6b2e7d14-3c58-4f9a-a0b2-7e8f9a0b1c03",
          "name": "Apfelsaft",
          "brand": "",
          "match_confidence": "low",
          "match_basis": ["name"],
          "proposed_portion": null
        }
      ]
    },
    {
      "id": "b1c2d3e4-f5a6-4b7c-8d9e-0f1a2b3c4d52",
      "label": "Rotwein",
      "kind": "drink",
      "quantity": 1,
      "unit": "glass",
      "assumptions": ["ein Glas, etwa 150 ml"],
      "alternatives": ["Traubensaft"],
      "recognition_confidence": "medium",
      "portion_confidence": "low",
      "candidates": [
        {
          "food_id": "7c1d3e5f-9a2b-4c4d-8e6f-1a2b3c4d5e07",
          "name": "Rotwein",
          "brand": "",
          "match_confidence": "medium",
          "match_basis": ["name", "language", "market"],
          "proposed_portion": {"quantity": 150, "unit": "ml", "volume_ml": 150, "kcal": 124.5, "protein_g": 0.15, "carbs_g": 3.9}
        }
      ]
    },
    {
      "id": "b1c2d3e4-f5a6-4b7c-8d9e-0f1a2b3c4d53",
      "label": "Kräuterquark",
      "kind": "food",
      "quantity": 2,
      "unit": "tbsp",
      "assumptions": ["als Dip neben dem Teller"],
      "alternatives": ["Joghurt-Dip"],
      "recognition_confidence": "medium",
      "portion_confidence": "low",
      "candidates": []
    }
  ],
  "clarifications": ["Teilen Sie den Tisch? Dann nur das eigene Essen übernehmen."],
  "generated_by": "ai",
  "model": "claude-haiku-5-5",
  "generated_at": "2026-12-07T18:41:19Z",
  "created_at": "2026-12-07T18:41:12Z",
  "expires_at": "2026-12-08T18:41:12Z",
  "meal_id": null
}
```

The model's third result, "unclear", is a `failed` draft with `failure_reason` `unclear`. The photo shows no food (`no_food`; a model answer was received, so `generated_by` is `ai`):

<!-- type: model.NutritionRecognitionDraft -->
```json
{
  "id": "4b5c6d7e-8f90-4a1b-9c2d-3e4f5a6b7c81",
  "state": "no_food",
  "failure_reason": null,
  "input_method": "photo_import",
  "consumed_at": "2026-12-07T12:10:00+01:00",
  "timezone": "Europe/Berlin",
  "meal_type": "lunch",
  "language": "de-DE",
  "items": [],
  "clarifications": [],
  "generated_by": "ai",
  "model": "claude-haiku-5-5",
  "generated_at": "2026-12-07T11:12:05Z",
  "created_at": "2026-12-07T11:11:59Z",
  "expires_at": "2026-12-08T11:11:59Z",
  "meal_id": null
}
```

The model did not answer in time (`failed`, `timeout`; no answer, so `generated_by`, `model` and `generated_at` are `null`; the photo was sent, so it counted against the quota):

<!-- type: model.NutritionRecognitionDraft -->
```json
{
  "id": "5a6b7c8d-9e0f-4a1b-8c2d-3e4f5a6b7c82",
  "state": "failed",
  "failure_reason": "timeout",
  "input_method": "photo_capture",
  "consumed_at": "2026-12-07T19:30:00+01:00",
  "timezone": "Europe/Berlin",
  "meal_type": "dinner",
  "language": "de-DE",
  "items": [],
  "clarifications": [],
  "generated_by": null,
  "model": null,
  "generated_at": null,
  "created_at": "2026-12-07T18:35:40Z",
  "expires_at": "2026-12-08T18:35:40Z",
  "meal_id": null
}
```

The ready draft after 24 hours, as `GET /v1/nutrition/recognition/{id}` serves it (an `expired` tombstone: the five echoes, `generated_by`, `model`, `generated_at` and `failure_reason` are `null`; a `discarded` one is the same with `state` `discarded`):

<!-- type: model.NutritionRecognitionDraft -->
```json
{
  "id": "3e8f1c2a-5b7d-4a90-8c1e-6d2f4b9a7e10",
  "state": "expired",
  "failure_reason": null,
  "input_method": null,
  "consumed_at": null,
  "timezone": null,
  "meal_type": null,
  "language": null,
  "items": [],
  "clarifications": [],
  "generated_by": null,
  "model": null,
  "generated_at": null,
  "created_at": "2026-12-07T18:41:12Z",
  "expires_at": "2026-12-08T18:41:12Z",
  "meal_id": null
}
```

And after the confirm below (a `confirmed` tombstone, with the meal):

<!-- type: model.NutritionRecognitionDraft -->
```json
{
  "id": "3e8f1c2a-5b7d-4a90-8c1e-6d2f4b9a7e10",
  "state": "confirmed",
  "failure_reason": null,
  "input_method": null,
  "consumed_at": null,
  "timezone": null,
  "meal_type": null,
  "language": null,
  "items": [],
  "clarifications": [],
  "generated_by": null,
  "model": null,
  "generated_at": null,
  "created_at": "2026-12-07T18:41:12Z",
  "expires_at": "2026-12-08T18:41:12Z",
  "meal_id": "d4f6a8b0-2c3e-4f50-9a1b-2c3d4e5f6a70"
}
```

#### `POST /v1/nutrition/recognition/{id}/confirm` — save the corrected list as a meal

**Body `NutritionRecognitionConfirm`** (the 64 KiB limit): the list the user ended with, not a diff against the draft.

| Field | Type | Notes |
| --- | --- | --- |
| `items` | `[NutritionRecognitionConfirmItem]` | **1 to 50** (`422` otherwise). An item the user removed is simply absent. |
| `consumed_at`, `timezone`, `meal_type` | timestamp?, string?, string? | Optional: absent keeps the draft's. Valid as in `NutritionMealInput` (`422` otherwise). |
| `name`, `notes` | string?, string? | Optional, as in `NutritionMealInput`; absent is `""`. |

Each **`NutritionRecognitionConfirmItem`** is a meal item under the rules of `POST /v1/nutrition/meals` (**Nutrition food selection** above): `food_id`, `quantity` (positive), `unit` (**`g`, `ml`, `portion` or `serving` only**: the model's `glass`, `cup`, `piece` and the rest are never sent), `portion_id` (required for `portion` and `serving`, absent for `g` and `ml`) and an optional `language` (resolves the saved labels). Add **`draft_item_id`**: the `id` of the draft item the line came from, **absent or `null` for an item the user added** (the Swift mirror omits `nil`). A `draft_item_id` that is not an item of this draft, or one used twice, is `422`. It lets the server record per item whether the amount was confirmed unedited (D374); the wire carries no marker on the meal yet.

For an item the app takes `quantity`, `unit` and `portion_id` from a candidate's `proposed_portion` (as the search's `default_portion` is used), or from the user's own choice in the portion picker. The server **recomputes everything from the chosen catalog records**: no weight, energy or nutrient the app or the draft showed is trusted.

**What the server does** (Codex r1 on #334, H3): **one transaction under the account's lock** (the lock `DELETE …/{id}` and both withdrawals take). It checks that the draft is the account's, is `ready` and has `expires_at` later than the transaction's time, checks the health-data consent (the rule of `POST /v1/nutrition/meals`), saves the meal through the meal store's idempotent insert with the draft's `input_method` and **the draft's `id` as the meal's `client_request_id`**, replaces the draft with its `confirmed` tombstone (with `meal_id`) and commits. A crash before the commit leaves the draft `ready` and no meal; after it, both are written. **The races, as the app sees them:** a discard that committed first is `409 recognition_not_open` and no meal; a withdrawal (of `meal_photo` or of the health-data consent) that committed first is `404` and no meal; **a confirm that committed first** keeps the meal: a later `DELETE …/{id}` is `204` on the tombstone, and a later withdrawal deletes the tombstone, not the meal (a confirmed meal is a meal like any other).

**Answers.** `201 NutritionMeal` for the first confirm; **`200 NutritionMeal` for a replay** (a second confirm of the same draft, from a dropped connection: the meal as it is stored now, including later edits, and nothing stored again; **a `confirmed` tombstone is a replay's `200` before any expiry check**, so a replay after `expires_at` still gets its meal). **`409 recognition_not_open`** when the draft is not `ready` (a `confirmed` one is the replay's `200`): it is `no_food`, `failed`, `expired` (also a confirm that arrives at or after `expires_at`, by a millisecond too) or `discarded`, and nothing is stored. `404` without a `code` for an unknown id, another account's, a draft a withdrawal deleted, a tombstone the 7-day clean-up already deleted, and while the diary gate is off. **The gates are those of `POST /v1/nutrition/meals` and no more**: the beta gate (`403 invite_required`), the diary gate (`nutrition.diary_enabled` or `nutrition.enabled`) and the health-data consent (`403 consent_required`; `warn` acts as `on`). Not the flag `nutrition.recognition`, not RYFT Plus, not the age rule and not the AI consent: no model is called, and the user's own suggestion can still be saved after the flag is turned off. A replay after the meal was deleted returns `404` without a `code`. The confirm never creates a second meal from the draft.

<!-- type: model.NutritionRecognitionConfirm -->
```json
{
  "items": [
    {"draft_item_id": "b1c2d3e4-f5a6-4b7c-8d9e-0f1a2b3c4d51", "food_id": "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01", "quantity": 1, "unit": "portion", "portion_id": "5d0b8c1e-2f47-4a6b-8e13-91c2d4e5f602", "language": "de-DE"},
    {"draft_item_id": null, "food_id": "9d4e6f80-1b2c-4d3e-8f50-7a8b9c0d1e09", "quantity": 30, "unit": "g", "language": "de-DE"}
  ],
  "name": "Abendessen"
}
```

The user changed the apple to a small one (the draft proposed a medium one, so this line is edited and keeps its `draft_item_id`), removed the wine and the quark, and added walnuts by search (`draft_item_id` `null`). `201`, the saved meal (`input_method` `photo_capture`, `client_request_id` the draft's `id`; the energy values are the catalog's, an example):

<!-- type: model.NutritionMeal -->
```json
{
  "id": "d4f6a8b0-2c3e-4f50-9a1b-2c3d4e5f6a70",
  "client_request_id": "3e8f1c2a-5b7d-4a90-8c1e-6d2f4b9a7e10",
  "consumed_at": "2026-12-07T18:30:00Z",
  "timezone": "Europe/Berlin",
  "local_date": "2026-12-07",
  "meal_type": "dinner",
  "input_method": "photo_capture",
  "name": "Abendessen",
  "notes": "",
  "revision": 1,
  "created_at": "2026-12-07T18:44:30Z",
  "updated_at": "2026-12-07T18:44:30Z",
  "items": [
    {
      "id": "e7f8091a-2b3c-4d4e-8f50-6172839405a1",
      "food_id": "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01",
      "food_name": "Apfel, roh, mit Schale",
      "brand": "",
      "quantity": 1,
      "unit": "portion",
      "portion_id": "5d0b8c1e-2f47-4a6b-8e13-91c2d4e5f602",
      "portion_label": "1 kleiner Apfel",
      "portion_short_label": "Klein",
      "weight_g": 149,
      "volume_ml": null,
      "nutrients": {"energy_kcal": {"amount": 77.48, "unit": "kcal", "source_id": "c4d5e6f7-0818-4a2b-9c3d-4e5f60718293", "reference_amount": 100, "reference_unit": "g", "method": "fdc:1008", "quality": "source_reported"}},
      "sources": [{"id": "c4d5e6f7-0818-4a2b-9c3d-4e5f60718293", "provider": "usda", "external_id": "171688", "dataset_version": "SR Legacy 2018-04", "source_url": "https://fdc.nal.usda.gov/food-details/171688/nutrients", "license_identifier": "CC0-1.0"}],
      "calculation_version": 1,
      "created_at": "2026-12-07T18:44:30Z"
    },
    {
      "id": "f8091a2b-3c4d-4e5f-9061-728394a5b6c2",
      "food_id": "9d4e6f80-1b2c-4d3e-8f50-7a8b9c0d1e09",
      "food_name": "Walnüsse",
      "brand": "",
      "quantity": 30,
      "unit": "g",
      "weight_g": 30,
      "volume_ml": null,
      "nutrients": {"energy_kcal": {"amount": 196.2, "unit": "kcal", "source_id": "d5e6f708-1929-4b3c-8d4e-5f6071829304", "reference_amount": 100, "reference_unit": "g", "method": "fdc:1008", "quality": "source_reported"}},
      "sources": [{"id": "d5e6f708-1929-4b3c-8d4e-5f6071829304", "provider": "usda", "external_id": "170187", "dataset_version": "SR Legacy 2018-04", "source_url": "https://fdc.nal.usda.gov/food-details/170187/nutrients", "license_identifier": "CC0-1.0"}],
      "calculation_version": 1,
      "created_at": "2026-12-07T18:44:30Z"
    }
  ]
}
```

#### `DELETE /v1/nutrition/recognition/memory`

Erases all recognition memory rows for the caller and removes personal candidates from open drafts. Returns
`204` with an empty body, including on repeat. Turning the setting off also removes those candidates.
The usual account authentication and applicable App Attest token apply. This route is exempt from the beta
gate and consent checks and works with the feature flag off. The learning switch keeps its current value.

Each memory row holds a normalised `label`, the draft's `language`, a catalog `food_id`, `quantity`, `unit`,
nullable `portion_id`, `times_chosen`, and the UTC timestamps `last_chosen_at` and `created_at`. Retention is
12 months after last use. Disabling learning, withdrawing either consent, deleting the account or merging it
away also erases its rows.

#### `GET /v1/nutrition/recognition/{id}` and `DELETE /v1/nutrition/recognition/{id}`

**`GET`** is the account's own draft, in whatever state it is now (a tombstone is `200` with `state` `expired`, `confirmed` or `discarded`); **another account's id, an unknown id and a tombstone older than 7 days are `404`** without a `code`. The standard bearer, App Attest and beta gates apply. The account must hold the current health-data consent and have a `granted` AI choice for `meal_photo`. A missing or withdrawn consent yields the same `404` as a missing draft. The app can read an eligible draft after the flag is turned off or Plus ends.

**`DELETE`** answers **`204` for any well-formed id**, another account's included (which it does not touch), also with the flag off, without Plus, without either consent and **outside the beta gate** (never `invite_required`). The standard bearer and App Attest checks apply. A malformed id is `404`. It turns the account's own `ready`, `no_food` or `failed` draft into a `discarded` tombstone at once (items, every text and the request's echoes gone); a tombstone stays as it is (a `confirmed` one keeps its `meal_id`, and the meal is deleted with `DELETE /v1/nutrition/meals/{id}`). Repeating it is `204`. The app deletes a draft when the user leaves the review without saving.

#### Data rights, cost (D374)

Drafts belong to the account: `DELETE /v1/me` deletes them, a merge drops the source account's, and **a withdrawal of the AI consent for `meal_photo` or of the health-data consent deletes every draft of the account** (the coach's notes and the coach's choice are untouched by the first, and both AI choices stay as they were after the second, **but the second replaces `ai_consents.meal_photo.revision`**, **The AI consent** below). A confirmed meal is a meal like any other: it is in `GET /v1/me/nutrition-export` with its `input_method`. **The app's export does not list drafts** (D374): a draft is a model's suggestion that lives at most 24 hours, and the user's decision, the confirmed meal, is in the nutrition export; **the operator's access export (Art. 15) is captured when the operator runs it** (on the day the request is verified): it lists what exists then (open drafts with their text, tombstones, admission rows through the same filter, so a row older than 24 hours appears without its echoes whether or not it ever got a draft, the AI choice per purpose and the quota counters) and the categories with their retention, and **nothing is held back from expiry, withdrawal, discard or deletion for it** (the export applies the draft expiry rules, so a draft that expired before the run appears as its tombstone; the clean-up runs at least hourly; D374). No log line, trace attribute, queue message or error body carries image bytes, a label or any other text from the model's answer. Tokens and cost are counted per call and per account, never per account in a metric label; the user sees no cost.

#### What the app does

- **Offer the photo log only while all of these hold**: `flags["nutrition.recognition"]` and the diary flag are `true` in the last `GET /v1/config`, `plus.features["nutrition.photo"]` is a key (an absent key: not offered; the compiled default is off) and, when its value is `true`, `GET /v1/me` → `plus.active` is `true` (else the Plus introduction, only while `flags["plus.enabled"]` says), and the user is at least 19 by their birth year. The server decides again at every request.
- **The first time the user opens the photo log**, while it is otherwise available, ask the AI consent for the purpose `meal_photo` (**`POST /v1/me/ai-consent`**): never at sign-up, never in the same sheet as the coach's ask or the health-data consent, two buttons of equal weight. The text says what is sent (the photo and the language), to whom (**Anthropic (USA), its model Claude, called directly through Anthropic's API** (D384); not Google Cloud's Vertex AI, which an earlier draft of this contract named; the details are the privacy text's, 2026-12-08 §4a), that the photo is not kept and that the draft's text lives 24 hours. A `403 ai_consent_required` sends the user to that screen.
- Send **upright, metadata-free pixels, 1568 px on the long edge**, one photo per request, one `client_request_id` per photo (never the zero UUID). Send `language` as a tag of `de` or `en` (`de-DE`, `en`) and a `market` only from the ISO list the user's region gives. **Send `ai_consent_revision`**: `GET /v1/me` → `ai_consents.meal_photo.revision` as read when the user took or chose the photo (offer no photo without one: a `null` `ai_consents` means no photo log). Keep the request open for up to 45 s; **a connection that drops before then is sent again with the same `client_request_id`, one still open at 45 s is abandoned and not sent again**: say "not available right now" and offer "try again", which is a new request with a new `client_request_id` (it may count against the quota; the abandoned one may have counted too).
- **One rule for every `503` on this route.** D2 writes an admission row (unique on the account and `client_request_id`) with the quota count before the request leaves. After **any** `503` (a replay while the first request is still being answered: `Retry-After: 5`; a busy upload or decode slot: 2; a draft store blocked by the account lock: 5; an unavailable provider connection: 10; a closed gateway switch: at least 60) **send the same request again (the same `client_request_id`) after `Retry-After`, as long as that resend starts within 45 s of the first send**; past that stop and say "not available right now". A `Retry-After` of 60 or more therefore stops the app at once.
- **`403 app_attest_required` is the one exception** (Codex r2 on #334): row 1 refuses before anything is read, admitted, sent or counted, so App Attest's rule applies (**App Attest → The app's rules**): renew the token, then send **the same request once more**, the same body with the same `client_request_id` and the same `ai_consent_revision`, **as long as that resend starts within 45 s of the first send**. Refused again, or past 45 s: stop, say "not available right now" and offer "try again" (a new request with a new `client_request_id`).
- **After any other `403`, and after any `409`, from this route never send that `client_request_id` again.** A **`403 ai_consent_required`** (or **`403 consent_required`**) can also arrive for a request that passed the gates: the user withdrew the grant while the model was being called. Nothing was stored, the photo counted; show the screen the `code` names and let the user decide. After a new grant (or a **`409 consent_changed`**, nothing sent or counted) read `GET /v1/me` and let the user take or choose the photo again: a new `client_request_id` and the revision just read. The app never resends a photo the user did not just take or choose.
- **Draft texts are plain text**: show `label`, `assumptions`, `alternatives`, `clarifications` and candidate names with data detectors off (links and phone numbers not tappable). On a tombstone, `input_method`, `consumed_at`, `timezone`, `meal_type` and `language` are `null`: read them only on `ready`, `no_food` and `failed`.
- Show the review as **an AI suggestion** (label it, as the coach's note is labelled): the items with their label, amount, `assumptions` and a mark on `low` confidences; the user removes an item, adds one by search, changes an amount or the food. `clarifications` are hints on the same screen, never a step that blocks the confirm. An item with `candidates: []` offers the search and a private food. **Never compute, add up or show a nutrient from anywhere but `proposed_portion` and the catalog's own previews**; the totals are the saved meal's.
- `no_food`, `failed` and an unknown `state`: say that nothing could be recognised and offer another photo or logging by hand; for `failed` with `timeout` or `provider_error` also "try again" (**a new request**, with a new `client_request_id`; it counts against the quota). `expired`: say the suggestion has expired.
- `429 recognition_quota`: say the photo log is used up for now and offer search; no automatic retry (wait at least `Retry-After`). `503`: not now; the one rule above (resend the same request after `Retry-After` while the resend starts within 45 s of the first send, else stop).
- Confirm with the list as the user left it: one `POST …/confirm`, once; on a dropped connection send it again unchanged (a replay is `200`). After a `409 recognition_not_open` read the draft with `GET` and say what happened.
- **Old builds** never call the routes and ignore `ai_consents`. A build that does not know the four new codes reads them as no `code` and falls back to the status (`403`: a built-in refusal, `409`: a conflict, `422`, `429`: wait `Retry-After`).

## Endpoints

| Method | Path | Service | Returns |
| --- | --- | --- | --- |
| `POST` | `/v1/sync` | ingest | `SyncResponse` |
| `GET` | `/v1/config` | api | `RemoteConfig` |
| `GET` | `/v1/model` | api | `ModelInfo` |
| `POST`, `DELETE` | `/v1/me/consent` | api | `204`, `204` |
| `POST` | `/v1/me/invite` | api | `204` |
| `POST` | `/v1/feedback` | api | `204` |
| `GET` | `/v1/me` | api | `User` |
| `GET` | `/v1/me/sync` | api | `SyncStatus` |
| `PATCH` | `/v1/me` | api | `User` |
| `PATCH` | `/v1/me/notifications` | api | `NotificationPrefs` |
| `POST`, `DELETE` | `/v1/devices/{id}/push` | api | `204`, `204` |
| `GET` | `/v1/days?from&to` | api | `[DailyScore]` |
| `GET` | `/v1/days/{day}` | api | `DayDetail` |
| `GET` | `/v1/sleep?range&to` | api | `SleepRange` |
| `GET` | `/v1/sleep/plan?wake` | api | `SleepPlan` |
| `GET` | `/v1/workouts?from&to` | api | `[Workout]` |
| `GET` | `/v1/workouts/{id}` | api | `WorkoutDetail` |
| `GET` | `/v1/trends?metric&range&to` | api | `Trend` |
| `GET` | `/v1/insights` | api | `[Insight]` |
| `POST` | `/v1/recompute` | api | `202 {status:"queued"}` |
| `GET`, `POST` | `/v1/exercises` | api | `[Exercise]`, `Exercise` |
| `PATCH`, `DELETE` | `/v1/exercises/{id}` | api | `Exercise`, `204` |
| `GET` | `/v1/exercises/{id}/history?limit` | api | `ExerciseHistory` |
| `GET` | `/v1/plans` | api | `PlansOverview` |
| `GET`, `PUT`, `DELETE` | `/v1/plans/{id}` | api | `Plan`, `Plan`, `204` |
| `POST` | `/v1/plans/{id}/enroll` | api | `Enrollment` (optional body `EnrollPost`) |
| `DELETE` | `/v1/plans/enrollment` | api | `204` |
| `GET` | `/v1/plans/today` | api | `PlanToday` or `204` |
| `GET` | `/v1/sessions?from&to&status` | api | `[SessionSummary]` |
| `GET`, `PUT`, `DELETE` | `/v1/sessions/{id}` | api | `Session`, `Session` (`409`: the server's `Session`), `204` |
| `POST` | `/v1/sessions/{id}/complete` | api | `Session` |
| `POST` | `/v1/train/import` | api | `TrainImportResponse` |
| `GET`, `PATCH`, `POST` | `/v1/behaviors` | api | `[Behavior]`, `[Behavior]`, `Behavior` |
| `DELETE` | `/v1/behaviors/{id}` | api | `204` |
| `GET` | `/v1/behaviors/impact` | api | `BehaviorImpacts` |
| `GET`, `PUT` | `/v1/journal/{day}` | api | `JournalDay` |
| `POST` | `/v1/app-attest/challenge` | api | `AppAttestChallenge` (`501` until the token key is set; D245, D247; Conventions → App Attest) |
| `POST` | `/v1/app-attest/keys` | api | `201 AppAttestKey` (body `AppAttestKeyPost`; `501` until the token key is set) |
| `POST` | `/v1/app-attest/token` | api | `AppAttestToken` (body `AppAttestTokenPost`; `501` until the token key is set) |
| `GET` | `/v1/recovery/status` | api | `RecoveryStatus` (D291; behind `recovery.checkin`) |
| `GET` | `/v1/recovery/checkins?from&to` | api | `[RecoveryCheckin]` |
| `GET`, `PUT`, `DELETE` | `/v1/recovery/checkins/{date}` | api | `RecoveryCheckin`, `RecoveryCheckin` (body `RecoveryCheckinPut`), `204` |
| `PUT`, `DELETE` | `/v1/workouts/{id}/rpe` | api | `Workout` (body `WorkoutRPEPut`), `204` (D293; the `PUT` behind `recovery.checkin`) |
| `GET` | `/v1/me/connections` | api | `ConnectionsResponse` (Connections, D257; not served yet) |
| `POST` | `/v1/me/connections/{provider}/start` | api | `ConnectStart` (no body) |
| `GET` | `/v1/connect/{provider}/callback` | api | `302` to `ryft://connect/{provider}?status=…` (no bearer; the provider's sign-in page calls it, not the app) |
| `POST` | `/v1/me/connections/{provider}/confirm` | api | `Connection` (body `ConnectConfirmPost`) |
| `DELETE` | `/v1/me/connections/{provider}` | api | `ConnectionDeleted` |
| `GET` | `/v1/me/plus/token` | api | `PlusToken` (RYFT Plus, D365; not served yet; behind `plus.enabled`) |
| `POST` | `/v1/me/plus/transactions` | api | `Plus` (body `PlusTransactionPost`; D362, D363; behind `plus.enabled`) |
| `POST` | `/v1/webhooks/app-store` | api | `200`, no body (Apple's App Store Server Notifications V2; no bearer, not called by the app; D363) |
| `GET` | `/health/live`, `/health/ready` | all | health on Cloud Run: the probes and the synthetics (no auth; Endpoints → Health) |
| `GET` | `/healthz`, `/readyz`, `/metrics` | all | health and Prometheus for local compose (no auth; `/metrics` on port 9090, not on Cloud Run) |

### `POST /v1/sync` — upload HealthKit data

Request `SyncRequest`:

| Field | Type | Notes |
| --- | --- | --- |
| `device_id` | uuid | Required. Stable per app install. |
| `device_name` | string? | Optional, shown nowhere yet. |
| `app_version` | string? | The app's version and build, e.g. `0.9.0 (41)`. Stored on the device row for support if it is at most 64 bytes. |
| `os_version` | string? | e.g. `iOS 26.1`. Stored on the device row if it is at most 64 bytes. |
| `samples` | `[Sample]` | May be empty. |
| `sleep` | `[SleepSegment]` | May be empty. |
| `workouts` | `[Workout]` | May be empty, at most **5 000** entries (`422` above, nothing of the request is stored, and the app never retries a `422`: split a larger backfill into more requests). `strain` and `also_recorded_by` are ignored on input. |
| `deleted` | `[DeletedRecord]?` | HealthKit objects that were deleted in Apple Health: `{"kind": "sample" \| "sleep" \| "workout", "id": uuid}`, at most **2 000** per request (`422` above; send more in the next request). Optional and may be empty; a request with only `deleted` is valid. See **Deletions** below. |
| `cursor` | `HealthKitCursor?` | Optional anchor. `stream` is 1–48 bytes, `sequence` is nonnegative, and the opaque `value` is at most 4 096 bytes. |

`Sample`: `type` (enum below), `start`, `end` (timestamps, `end ≥ start`), `value`
(number), `unit` (string, informational; on `vo2max` and `heart_rate_recovery` at most 32 bytes: a longer one
drops that sample, counted in `ignored.samples.unknown_type`, the rest of the request is stored, D311), `source`
(string, HealthKit source name),
`source_bundle_id` (string?, the HealthKit source's bundle identifier, e.g.
`com.ouraring.oura`; `User.sources` shows it), `id` (uuid?, the HealthKit object's UUID,
`HKObject.uuid`; see **HealthKit ids** below). `SleepSegment` and `Workout` take
`source_bundle_id` too, and `SleepSegment` takes `id` too. A `source_bundle_id` longer than 255 bytes
is cleared to `null`. The record is kept and the clear adds nothing to `ignored`. An `app_version` or
`os_version` longer than 64 bytes is treated as omitted. The device gets no new value for that field.

| `type` | Unit of `value` |
| --- | --- |
| `heart_rate` | bpm |
| `hrv_sdnn` | ms |
| `hrv_rmssd` | ms (RMSSD; Connections, from the platform PR `connect/foundation`) |
| `resting_hr` | bpm (one per day) |
| `respiratory_rate` | breaths/min |
| `spo2` | percent 0–100 |
| `vo2max` | ml/kg/min |
| `active_energy` | kcal |
| `steps` | count |
| `basal_energy` | kcal (D304; not served yet; HealthKit `basalEnergyBurned`; below) |
| `heart_rate_recovery` | bpm (D304; not served yet; the 1-minute drop, HealthKit `heartRateRecoveryOneMinute`; below) |
| `body_mass` | kg (every account from D304, gated by the policy version; the protected pilot's before; below) |

**`hrv_rmssd`** is the HRV a direct connection delivers (Connections). It is never the same number as
`hrv_sdnn`: the two are different measures of the same thing, and scoring keeps them apart (a baseline per
metric, `coverage.hrv_metric`). `POST /v1/sync` accepts it too, additively, from the platform PR
`connect/foundation` on; a server before it counts such a sample as `ignored.samples.unknown_type` (never
an error). Apple Health has no RMSSD type, so the app has nothing to send as `hrv_rmssd` today: never
convert or relabel an SDNN as RMSSD.

**Reserved source names.** A `source` that starts with `ryft-direct-` is the server's own name for the
records of a direct connection. From the platform PR `connect/foundation` on, a sample or sleep segment of a
sync whose `source` starts with it is not stored and is counted as `ignored.samples.unknown_type` or
`ignored.sleep.unknown_type`,
so no Apple Health source can be mistaken for a connection or overwrite its records. From the platform PR
`fix/sync-workout-reserved-source` (RFT-74) on, the same holds for a workout: a workout whose `source` starts with
`ryft-direct-`, or is exactly `ryft-session` (the server's name for the workout of a Train session), is not stored
and is counted as `ignored.workouts.unknown_type`. HealthKit source names never look like that; the app does nothing.

`SleepSegment`: `start`, `end` (`end > start`), `stage` ∈ `inbed | asleep | core | deep | rem | awake`
(HealthKit's vocabulary; `asleep` = unspecified stage), `source`.

Uploads are idempotent: samples are unique on `(type, start, end, source)`, sleep
segments on `(start, end, stage, source)`, workouts on `id`; a sample or sleep segment
that carries an `id` is also unique on `(user, id)`. Re-sending a page is harmless.

When consent enforcement is on, both the raw record transaction and the later apply transaction require the active grant that admitted the request. The server returns `403 consent_required` if that grant is withdrawn between phases. The server keeps records that already committed with active consent and stops the later deletions, cursor update and scoring queue. Send a fresh request after consent is granted again.

Optional `body_mass` samples require the protected pilot's `nutrition.enabled` flag. Outside that cohort, sync reports them as `ignored.samples.unknown_type` and skips an explicit body-mass cursor. Other streams use the normal HealthKit consent rules. **From D304 (not served yet), `body_mass` is also stored for an account outside the pilot, under the policy-version gate below; the pilot's own path is unchanged.**

**`basal_energy`, `heart_rate_recovery` and `body_mass` for every account (D304; not served yet).** Three
sample types the Fitness tab, net energy and the profile's weight need. `basal_energy` is the resting energy
HealthKit records in slices (kcal; the day's resting energy is their sum); `heart_rate_recovery` is the 1-minute
drop in beats per minute after a workout (bpm); `body_mass` is a weigh-in in kilograms. They come from Apple
Health, so they change the privacy text, and the server therefore stores them **only for an account whose
consent is to a policy version that names them** (`User.consent.policy_version`; a version names them when
its text does, and the server lists it in the release that ships that text, D306) **and while the flag `sync.fitness_types` is on for the account**
(`GET /v1/config` → `flags["sync.fitness_types"]`). For any other account, and on a server before the
implementing change, each such sample is counted `ignored.samples.unknown_type`: `200`, never an error, and
nothing in the request is refused. A `cursor` whose `stream` is one of the three types is skipped under the
same condition, as the pilot's `body_mass` cursor is today. A `basal_energy` sample outside 0–5 000 kcal or in a
`unit` other than `kcal`, or a `heart_rate_recovery` sample outside 0–120 bpm (both inclusive), is counted
`ignored.samples.unknown_type` too, for every account (D312, D310). For an account that may sync it, a `body_mass` sample
outside 25–350 kg or with a unit other than `kg` counts as `ignored.samples.invalid` (D326). **Ignored samples are lost, not queued:** the
response is `200`, so the app's HealthKit anchor moves on and the sample is not sent again. That anchor loss
is the reason for the flag. The app therefore sends `basal_energy`, `heart_rate_recovery` and `body_mass`
**only while `flags["sync.fitness_types"]` is `true`** in its last `GET /v1/config` (absent or `false`: send
none of them and do not advance the anchors of those three types), and the operator turns the flag on for an
account only once the policy version that names the types is in place and the account has consented to it
(privacy note in the changelog entry of 2026-11-27). A stored `body_mass` newer than the
account's current weigh-in becomes `User.weight_kg` (`GET /v1/me` → **Goal, sex and weight**). Excerpts of a
request (an `http` block until the server has the types):

```http
POST /v1/sync HTTP/2
host: ingest.ryftlab.de
authorization: Bearer <access token>
content-type: application/json

{ "device_id": "0E6B2E54-9C6D-4F7B-8A55-4E3F3B7C1D20", "workouts": [], "sleep": [],
  "samples": [
    { "id": "6B1E9C34-0A52-4D7B-8C41-5F2A9D3E7B10", "type": "basal_energy", "start": "2026-11-26T10:00:00Z", "end": "2026-11-26T11:00:00Z",
      "value": 71.4, "unit": "kcal", "source": "Tim's Apple Watch", "source_bundle_id": "com.apple.health.81E2…" },
    { "id": "C2D7A8E1-4B93-4F10-9E65-1A0B3C5D7F22", "type": "heart_rate_recovery", "start": "2026-11-26T17:42:00Z", "end": "2026-11-26T17:43:00Z",
      "value": 34, "unit": "bpm", "source": "Tim's Apple Watch", "source_bundle_id": "com.apple.health.81E2…" },
    { "id": "9F4A6D12-7C3E-4B85-A2D0-8E1F5B6C3A44", "type": "body_mass", "start": "2026-11-26T06:40:00Z", "end": "2026-11-26T06:40:00Z",
      "value": 78.2, "unit": "kg", "source": "Health", "source_bundle_id": "com.apple.Health" } ] }
```

**HealthKit ids.** `Sample.id` and `SleepSegment.id` are optional (uuid, upper or lower
case; stored lower case). Records without one behave exactly as before. Health objects
are immutable, and a source that changes a value (a watch app re-writing its resting heart
rate) writes the same `(type, start, end, source)` under a **new** UUID and deletes the old
one. So the id is a handle for deletions, and the latest upload owns it:

- A record with an `id` whose natural key (`(type, start, end, source)`, or
  `(start, end, stage, source)`) is already stored **adopts** that row: the row takes the new
  `id` and, for a sample, the new `value`. That counts as stored (`accepted`) when the id or
  the value changed, else as `duplicate`. This also gives the id to rows uploaded before the
  app sent ids.
- A record whose `id` is already stored on a different row of the user (the source was
  renamed) is `duplicate`; the old row stays.
- A `SyncRequest` can therefore be re-sent with ids after it was sent without, and no row
  doubles.

Response `200 SyncResponse`:

<!-- type: model.SyncResponse -->
```json
{ "samples": 1380, "sleep": 14, "workouts": 1, "days_touched": ["2026-10-17", "2026-10-18"],
  "accepted": { "samples": 1380, "sleep": 14, "workouts": 1 },
  "ignored": { "samples":  { "duplicate": 58, "outside_window": 0, "unknown_type": 2, "unknown_id": 1, "invalid": 0 },
               "sleep":    { "duplicate": 0,  "outside_window": 0, "unknown_type": 0, "unknown_id": 0, "invalid": 0 },
               "workouts": { "duplicate": 0,  "outside_window": 0, "unknown_type": 0, "unknown_id": 0, "invalid": 1 } },
  "deleted": { "samples": 3, "sleep": 0, "workouts": 6 },
  "scoring": { "queued_days": ["2026-10-17", "2026-10-18"], "expected_within_sec": 20 } }
```

`samples`/`sleep`/`workouts` (and `accepted`) count records stored new or changed. Each
record that is not counted there is in `ignored`, per reason:

| Reason | The record |
| --- | --- |
| `duplicate` | is identical to one already stored (a page sent twice, a re-sync). Harmless. |
| `outside_window` | starts more than 24 h in the future (a wrong clock) or ended more than 400 days ago (no score reaches back that far). |
| `unknown_type` | has a sample `type` or sleep `stage` the server does not know, or (from the platform PR `connect/foundation`) a reserved `source` starting with `ryft-direct-` (above; for workouts from RFT-74's fix on, also the source `ryft-session`), or (D304, D312; not served yet) a `basal_energy` value outside 0–5 000 kcal or in a `unit` other than `kcal`, or a `heart_rate_recovery` value outside 0–120 bpm. Ignored instead of failing the whole sync, so an app that reads a new HealthKit type keeps syncing. |
| `unknown_id` | is an entry of `deleted` (counted under its `kind`: `sample` → `ignored.samples`, `sleep` → `ignored.sleep`, `workout` → `ignored.workouts`) that names nothing the server can delete for this user. Not a record of `samples`/`sleep`/`workouts`. See **Deletions**. |
| `invalid` | **Sample** with a missing or zero `start`, `end` before `start`, or `body_mass` with a unit other than `kg` or a value outside 25–350 inclusive. **Sleep segment** with `end` at or before `start`. **Workout** with a missing or nil UUID `id`, or `end` at or before `start`. A `tz_offset_sec` outside −64800 to 64800 inclusive does not drop the workout: it is stored with the offset unknown (`null`, as when the app sends none) and adds nothing to `ignored`. |

An invalid record is dropped on its own. The server stores the rest of the page and returns `200` even if
every record is dropped. The app can advance its anchor. Screening checks unknown types and reserved sources
first, then `invalid`, then `outside_window`, then the existing plausibility and user-entered rules. The Fitness
gate runs before screening: a Fitness sample the account may not sync counts as `unknown_type` whatever its
content. `invalid` is present in each `IgnoredCounts` from D326. Decode it as zero when absent.

`unknown_id` is present in every `IgnoredCounts` (0 when none) from 2026-10-31; a client
decodes it as optional. `deleted` (`SyncDeleted`: `samples`, `sleep`, `workouts`) is present in
every response from the same date and counts the entries of `deleted` that removed a row.

#### Deletions

`deleted` tells the server which HealthKit objects no longer exist. For each distinct
`(kind, id)` of the request, for this user only:

| `kind` | Removes | Counted |
| --- | --- | --- |
| `sample` | the sample stored with that `Sample.id` | `deleted.samples`, else `ignored.samples.unknown_id` |
| `sleep` | the sleep segment stored with that `SleepSegment.id` | `deleted.sleep`, else `ignored.sleep.unknown_id` |
| `workout` | the workout with that `Workout.id` | `deleted.workouts`, else `ignored.workouts.unknown_id` |

For each kind, `deleted.<kind> + ignored.<kind>.unknown_id` equals the number of distinct ids of that
kind in the request (a repeated pair is counted once).

- **Order.** Deletions apply **after** the same request's `samples`, `sleep` and `workouts`
  are stored. The Garmin pattern (a new UUID uploaded, the old one deleted) in one request
  keeps the new record; a record uploaded and deleted in one request ends up deleted.
- **Idempotent.** A deletion sent twice, or for an object the server never had (it was
  deleted before the app uploaded it, or uploaded before ids existed), is `unknown_id` and `200`,
  never an error. An id of another account is `unknown_id` too, and nothing of that account is
  touched or revealed: the server cannot be asked whether an id exists.
- **Tolerant.** An entry with a `kind` this version does not know is skipped and not counted
  (a later app keeps syncing); a nil UUID (`00000000-0000-0000-0000-000000000000`) under a
  known `kind` is `unknown_id`. Only more than 2 000 entries is a `422`. A string that is not a UUID is `400` (bad JSON shape).
- **Workouts made by RYFT.** A workout with `source` `ryft-session` (created for a Train
  session that has no matching HealthKit workout) is not deletable here: its id is
  `unknown_id`. Delete the session instead (`DELETE /v1/sessions/{id}`). Likewise, re-uploading a workout with a `ryft-session` workout's id changes nothing: it is a no-op, counted as `duplicate`.
- **A workout with a Train session.** Deleting the HealthKit workout keeps the session. The
  day is rescored: the session loses its HealthKit match, scoring creates a `ryft-session`
  workout for it (`Workout.session_id` set, `source` `ryft-session`) and its muscular load
  stays on the day. The workout's old id then answers `404` on `GET /v1/workouts/{id}`.
- **Heart rate stays.** Heart-rate samples that lie in a deleted workout's window are separate
  HealthKit objects and are only deleted by their own entries.
- **Rescoring.** The local days of every deleted row (and of every workout folded, see
  `Workout.also_recorded_by`) are queued: they are in `days_touched` and `scoring.queued_days`
  like the days of stored records. A deletion changes the day's numbers and moves `scoring_state`
  to `pending` until scoring is done. Every workout queues every local date it overlaps (a whole
  23-hour clock-change day included) and the date 24 hours after its start, and a workout sent again
  under its `id` with other times (moved) also queues the dates it left.
- **Failure.** If the server cannot apply a request's deletions, the whole request answers
  `503` with `Retry-After: 5` and the records of the same request are stored (they are idempotent). The same
  `503` covers a conflict between two concurrent syncs of one user (a deadlock or serialization failure); nothing is half-applied and a re-send is harmless. Send the same
  request again; deletions that already happened come back as `unknown_id`. Keep a deletion until
  a `200` carried it.
- **Logs** hold counts, never ids.

Example request (a rewritten workout and a deleted resting heart rate):

<!-- type: model.SyncRequest -->
```json
{ "device_id": "0E6B2E54-9C6D-4F7B-8A55-4E3F3B7C1D20", "samples": [], "sleep": [], "workouts": [],
  "deleted": [ { "kind": "workout", "id": "5C3F0B9E-52B1-4E55-AE0A-7B1C2D3E4F50" },
               { "kind": "sample",  "id": "A41D7E02-6F1B-4C58-9B3A-0D5E8F7A6B21" },
               { "kind": "workout", "id": "5C3F0B9E-52B1-4E55-AE0A-7B1C2D3E4F50" } ] }
```

answers (the two distinct ids; the workout was held, the sample was already gone):

<!-- type: model.SyncResponse -->
```json
{ "samples": 0, "sleep": 0, "workouts": 0, "days_touched": ["2026-10-20", "2026-10-21"],
  "accepted": { "samples": 0, "sleep": 0, "workouts": 0 },
  "ignored": { "samples":  { "duplicate": 0, "outside_window": 0, "unknown_type": 0, "unknown_id": 1, "invalid": 0 },
               "sleep":    { "duplicate": 0, "outside_window": 0, "unknown_type": 0, "unknown_id": 0, "invalid": 0 },
               "workouts": { "duplicate": 0, "outside_window": 0, "unknown_type": 0, "unknown_id": 0, "invalid": 0 } },
  "deleted": { "samples": 0, "sleep": 0, "workouts": 1 },
  "scoring": { "queued_days": ["2026-10-20", "2026-10-21"], "expected_within_sec": 20 } }
```

A sample or sleep segment with an `id`, as the app sends it from 2026-10-31:

<!-- type: model.Sample -->
```json
{ "id": "A41D7E02-6F1B-4C58-9B3A-0D5E8F7A6B21", "type": "resting_hr", "start": "2026-10-20T00:00:00Z", "end": "2026-10-20T00:00:00Z",
  "value": 49, "unit": "bpm", "source": "Garmin Connect", "source_bundle_id": "com.garmin.connect.mobile" }
```

`days_touched` (and `scoring.queued_days`) are the local days queued for rescoring;
`scoring.expected_within_sec` is how long scoring has recently taken from a sync to the
score (the 95th percentile over every account and the last 6 hours; 30 until it knows).
`GET /v1/me/sync` says when they are done. The server strips `\u0000` from strings (Errors → NUL).
A JSON decode error returns `400` for the whole body before record screening. `422` is reserved
for a missing or nil `device_id`, an invalid `cursor`, more than 2 000 `deleted` entries or more
than 5 000 `workouts`. On `403 invite_required` or `403 consent_required`, keep the HealthKit anchors
and send the same pages again once that is resolved.

### `GET /v1/me` — user settings

<!-- type: model.User -->
```json
{ "id": "5f0e8c1a-6c1b-4a4e-9d55-1f1d2f6a3b7c", "name": "Tim K", "email": "tim@example.com",
  "provider": "apple", "tz": "Europe/Berlin", "max_hr": 190, "sleep_base_min": 455,
  "sleep_base_source": "learned", "sleep_base_learned_min": 455, "sleep_base_learned_at": "2026-10-18T02:00:04Z",
  "notifications": { "categories": { "MORNING_SCORE": true, "SESSION_SCORED": true, "PR": false, "SYNC_STALE": true },
                     "quiet_hours": { "from": "22:30", "to": "07:00" } },
  "beta_access": true,
  "consent": { "policy_version": "2026-10-20", "granted_at": "2026-10-20T09:12:44Z" },
  "ai_consent": null, "ai_consent_revision": null,
  "ai_consents": { "meal_photo": { "choice": null, "policy_version": null, "decided_at": null, "revision": "Yq3v9TzKmP2w" } },
  "recognition_memory": {"enabled": true, "applies": false},
  "birth_year": 1990, "max_hr_source": "estimated", "account_hint": null,
  "goal": null, "sex": null, "weight_kg": null, "weight_source": null, "weight_measured_at": null,
  "sources": [ { "name": "Tim's Apple Watch", "bundle_id": "com.apple.health.81E2…", "kinds": ["energy", "hr", "hrv", "resp", "sleep", "spo2", "workout"], "last_seen": "2026-10-20T06:58:00Z",
                 "samples_7d": { "heart_rate": 9800, "hrv_sdnn": 41, "resting_hr": 7, "respiratory_rate": 212, "spo2": 160, "vo2max": 1, "active_energy": 1893, "steps": 0 } },
               { "name": "Tim's iPhone", "bundle_id": "com.apple.health.3F0A…", "kinds": ["steps"], "last_seen": "2026-10-20T08:40:00Z",
                 "samples_7d": { "heart_rate": 0, "hrv_sdnn": 0, "resting_hr": 0, "respiratory_rate": 0, "spo2": 0, "vo2max": 0, "active_energy": 0, "steps": 5230 } },
               { "name": "Garmin Connect", "bundle_id": "com.garmin.connect.mobile", "kinds": ["energy", "hr", "sleep", "steps", "workout"], "last_seen": "2026-10-20T03:02:00Z",
                 "samples_7d": { "heart_rate": 9112, "hrv_sdnn": 0, "resting_hr": 7, "respiratory_rate": 0, "spo2": 0, "vo2max": 0, "active_energy": 640, "steps": 1180 } } ] }
```

The user is created on the first authenticated request with `tz = Europe/Berlin`,
`max_hr = 190` (`max_hr_source: default`), `sleep_base_min = 460`; set real values with
`PATCH /v1/me`.

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | Supabase user ID (`sub` of the token). |
| `name` | string | From the sign-in (`user_metadata.full_name`, the Apple name); `""` until known. |
| `email` | string? | From the token; for Sign in with Apple possibly a private relay address. |
| `provider` | string? | Sign-in provider, e.g. `apple`. |
| `tz` | string | IANA zone; defines every day boundary in this API. |
| `max_hr` | int | bpm, used for heart-rate reserve in strain and zones. |
| `sleep_base_min` | int | Baseline sleep need in minutes before strain and debt top-ups and the nap credit: the one in use, see `sleep_base_source`. |
| `sleep_base_source` | string | `default` (460 min, nothing learned yet), `learned` (the weekly estimate below), `manual` (set with `PATCH`). Closed enum. |
| `sleep_base_learned_min` | int? | The latest learned estimate, also while `manual` (for "learned 7 h 35 min · override"); `null` until there is one. |
| `sleep_base_learned_at` | timestamp? | When that estimate was computed. |
| `beta_access` | bool | The account redeemed an invite code (or existed before the gate). Without it, and with the gate on, other routes answer `403 invite_required`. |
| `consent` | `Consent?` | The latest consent to health-data processing that was not withdrawn: `{policy_version, granted_at}`; `null` when there is none. Syncing needs `policy_version` to equal `GET /v1/config` → `privacy_policy_version`. |
| `ai_consent` | `AIConsent?` | **The AI consent (D367; not served yet).** The account's current choice about the coach's model: `{choice, policy_version, decided_at}`. `null` = never asked (the default, and every account today). **Always present** from the implementing server on (`null` or an object); absent from a server before it: decode as optional, absent means `null`. `choice` is `granted` or `declined` (**open** in responses: show an unknown value like `declined`, the safe reading). Separate from `consent`: the health-data consent never grants this, and a withdrawal of it does not change it. See **The AI consent** below (`POST /v1/me/ai-consent`). |
| `ai_consent_revision` | string? | **The AI choice's revision (D367, Codex r1 on #330; not served yet).** An opaque string (at most 64 characters; a random value, never derived from anything) that **exists before the first choice** and is replaced by every accepted choice, `granted` or `declined`. The AI consent screen sends it back with a `granted` (`AIConsentPost.revision`); never parse, compare or store it beyond the screen. **Always present** from the implementing server on; `null` from every server before the coach service (C2), and absent before this field: then no `granted` can be sent. **Both `ai_consent` and `ai_consent_revision` mean the `coach` purpose, exactly as before** (D372): they equal `ai_consents.coach`'s choice and revision. |
| `ai_consents` | `{string: AIConsentPurposeState}?` | **The AI consent per purpose (D372; served since D2 with the `meal_photo` key only, D385: the `coach` key comes with C2).** One entry per purpose the server serves (`meal_photo` today, `coach` with C2; the **keys are open**: ignore one you do not know, and a purpose that is not a key was never offered): `{choice, policy_version, decided_at, revision}`. `choice` is `granted` or `declined` (**open**: show an unknown value like `declined`) and `null` while the purpose was **never asked**, with `policy_version` and `decided_at` `null` then; `revision` is **always a string**, exists before the first choice, and is replaced by every accepted choice **of that purpose** (a `declined` for one purpose never makes a pending `granted` for the other fail). **Always present** from the implementing server on (D2: an object with the `meal_photo` key; C2 adds `coach`); **`null` from every server before D2**, and absent before this field: decode as optional, read `null` and absent as "no per-purpose state" and **fall back to `ai_consent` and `ai_consent_revision` for the coach**; offer no `granted` for `meal_photo` without an `ai_consents.meal_photo.revision`. See **The AI consent** below. |
| `birth_year` | int? | For the max-HR estimate; nothing finer is stored. `PATCH /v1/me` accepts 1920 to the current year − 16. |
| `max_hr_source` | string | `default` (190, nothing known), `estimated` (208 − 0.7 · age, Tanaka, from `birth_year`), `manual` (set with `PATCH`). Closed enum. |
| `sources` | `[UserSource]` | Apps and devices that sent data in the last 30 days, newest first: `name` (HealthKit source name), `bundle_id` (string?, when the app sent it), `kinds` (closed enum, sorted: `energy`, `hr`, `hrv`, `resp`, `sleep`, `spo2`, `steps`, `workout`; `hr` covers heart rate, resting heart rate and VO₂max; from D304 `energy` also covers `basal_energy` and `hr` also `heart_rate_recovery`, and `body_mass` adds no kind, so a source that sends only `body_mass` is not listed in `sources` at all; the `kinds` enum does not change), `last_seen` (the latest record's time), `samples_7d` (see below), `origin` (see below). `[]` when nothing arrived. |
| `notifications` | `NotificationPrefs` | Push preferences: every category (`MORNING_SCORE`, `SESSION_SCORED`, `PR`, `SYNC_STALE`) with whether it is on (default on), and `quiet_hours` (`{from, to}`, local `HH:MM`, or `null`). Change with `PATCH /v1/me/notifications`. |
| `account_hint` | `AccountHint?` | Set when this account has no data yet and the device in `X-RYFT-Device-ID` synced **another** account in the last 30 days: probably the same person signed in another way (Apple vs. email). `{"kind": "other_account_on_device", "other_provider": "email", "other_last_sync": "2026-10-20T06:58:00Z"}`: `kind` closed enum (one value so far), `other_provider` string? (`apple`, `email`), `other_last_sync` timestamp. Never an id or an email. Offer "sign in with email instead" and the support contact; the operator can merge accounts. `null` otherwise. |
| `goal` | string? | Served since D306. The app-wide goal: `health`, `endurance`, `strength`, `body_composition`, `performance`. `null` = not chosen, or "decide later" (the default). **Open** enum in responses: a later version may add a value, so show an unknown one like `null`. `PATCH` accepts only the five or `null`. See **Goal, sex and weight** below. |
| `sex` | string? | Served since D306. `female`, `male`, `unspecified` (the user chose not to say); `null` = never asked. **Closed** enum. `PATCH` accepts the three or `null`. |
| `weight_kg` | number? | Served since D306. Body weight in kg, one decimal, 25–350. `null` until there is a weigh-in. |
| `weight_source` | string? | Served since D306. Where `weight_kg` comes from: `manual` (set with `PATCH`) or `healthkit` (a `body_mass` sample). **Closed** enum. `null` exactly when `weight_kg` is. |
| `weight_measured_at` | timestamp? | Served since D306. When that weigh-in was taken: the `PATCH` request's time for `manual`, the sample's `start` for `healthkit`. `null` exactly when `weight_kg` is. |
| `plus` | `Plus` | **RYFT Plus (D362; not served yet).** Whether the account has Plus, from the platform's entitlement: **always present** from the implementing server on, for every account and whatever `flags["plus.enabled"]` says; `active: false` for everyone today. Absent from a server before it: decode as optional and read absent as "no Plus". See **RYFT Plus: `plus`** below. |

**`UserSource.samples_7d`** (`{string: int}`) counts the **samples** (not sleep segments or workouts, which `kinds` covers) stored for that source with `start` in the last 7 × 24 hours, per sample `type`: the keys are the `Sample.type` values (since 2026-10-31 `heart_rate`, `hrv_sdnn`, `resting_hr`, `respiratory_rate`, `spo2`, `vo2max`, `active_energy`, `steps`; later additions follow below), **all present on every source, `0` when none arrived**. That is how the app tells a tracker that writes heart rate but no HRV (`hrv_sdnn: 0` next to `heart_rate` in the thousands) from one that writes both. The source is matched by `name`; the counts are after the sync's duplicate handling (each stored row once). The type keys are an open set (a later version may add one): ignore keys you do not know and treat a missing key as `0`. **D304 (not served yet) adds the keys `basal_energy`, `heart_rate_recovery` and `body_mass`**, present on every source and `0` when none, like `hrv_rmssd`: where the server does not store a type for the account (the flag and the policy-version gate in `POST /v1/sync`), its key is `0`. (A source that sent only `body_mass` is not listed, so its count is not visible here.) The counts are exact as of the response or taken from the last scoring pass (at most about 15 minutes old); do not compare them to a sync's `accepted`. The field is absent only from a platform that predates 2026-10-31; decode it as optional. There is no way to choose which source feeds which metric yet.

**`UserSource.origin`** (string, Connections; from the platform PR `connect/foundation`) says how the source's
data reached RYFT: `healthkit` (through Apple Health, uploaded by the app) or `direct` (a direct connection,
`GET /v1/me/connections`). A **closed** enum. Absent from a server before it: read absent as `healthkit`. A
`direct` source has `name` = the provider's display name (`"Garmin"`), `bundle_id: null`, its `kinds` and its
`samples_7d`, and appears once the connection has delivered (a connection without data yet is only in
`GET /v1/me/connections`). The same vendor can appear twice, once per origin (the example below): the
`healthkit` entry is what its app wrote to Apple Health, the `direct` one what the connection delivered.
`samples_7d` gains the key `hrv_rmssd` with the same release (present on every source, `0` when none), as the
open-keys rule above allows. When the connection ends, the `direct` entry is deleted with its data. The direct
entry next to the Apple Health one, in `GET /v1/me` → `sources` (an excerpt; a type-checked `json` block once the
server has the field):

```http
HTTP/2 200
content-type: application/json

{ …, "sources": [
    { "name": "Garmin", "bundle_id": null, "kinds": ["hrv", "sleep"], "last_seen": "2026-11-24T05:02:11Z", "origin": "direct",
      "samples_7d": { "heart_rate": 0, "hrv_sdnn": 0, "hrv_rmssd": 7, "resting_hr": 0, "respiratory_rate": 0, "spo2": 0, "vo2max": 0, "active_energy": 0, "steps": 0 } },
    { "name": "Garmin Connect", "bundle_id": "com.garmin.connect.mobile", "kinds": ["energy", "hr", "sleep", "steps", "workout"], "last_seen": "2026-11-24T03:02:00Z", "origin": "healthkit",
      "samples_7d": { "heart_rate": 9112, "hrv_sdnn": 0, "hrv_rmssd": 0, "resting_hr": 7, "respiratory_rate": 0, "spo2": 0, "vo2max": 0, "active_energy": 640, "steps": 1180 } } ] }
```

**Learned baseline.** Every Sunday from 04:00 local time, scoring estimates the
baseline from the 30 calendar days ending today. A *measured* night has recorded minutes asleep; a night recorded only
as time in bed (`sleep_estimated`) and a day without a night do not count. It needs at least 14 measured nights, of which at
least 7 *qualify*: the morning's recovery was ≥ 67 after a day with strain < 10. The
estimate is the median minutes asleep of the qualifying nights, clamped to 360–570. Unless
the source is `manual`, `sleep_base_min` takes the estimate when it changes, and the last
seven days are rescored with it.

#### Goal, sex and weight (D304, D306)

Five fields on `User`, all `null` by default, added for the app's goal step, its Profile sheet, the Fitness
tab and net energy. **Absent from a server before the implementing change: decode all five as optional.**
Old builds ignore them. **From the implementing server on, the key `goal` is always present** (`null` or a
value), as are the other four, so **the key `goal` in the last `GET /v1/me` is how the app knows the server
has these fields**: a server before it omits the key, and a decoded `nil` cannot tell an absent key from
`"goal": null`. A server before D306 answers `400` to a `PATCH /v1/me` with an unknown field (`goal`, `sex`,
`weight_kg`), and the whole request fails, so **the app sends `goal`, `sex` and `weight_*` only when the last
`GET /v1/me` had the key `goal`** (the Swift mirror shows the check). An excerpt of `GET /v1/me` follows.

<!-- type: model.User shape -->
```json
{ …, "birth_year": 1990, "max_hr_source": "estimated",
  "goal": "endurance", "sex": "male",
  "weight_kg": 78.2, "weight_source": "healthkit", "weight_measured_at": "2026-11-26T06:40:00Z", … }
```

- **`goal`** is **open** in responses (`User.goal`'s value set may grow within v1: show a value you do
  not know like `null`, and never send it back); `PATCH` accepts exactly the five values or `null`, else `422`.
  `null` is "not chosen" and is what "decide later" sends.
- **`sex`** is **closed**: `female`, `male`, `unspecified` or `null`. `unspecified` is an answer ("prefer not to
  say"); `null` means the user was never asked. `PATCH` accepts the three or `null`, else `422`.
- **Weight.** `weight_kg` is a number with one decimal. `PATCH` accepts 25–350 (`422` outside) and records a
  **manual weigh-in at the time of the request**: `weight_source: "manual"`, `weight_measured_at` = now.
  **The newest weigh-in wins.** A `body_mass` sample (`POST /v1/sync`, gated by the policy version) measured
  *after* the current weigh-in replaces it (`weight_source: "healthkit"`, `weight_measured_at` = the sample's
  `start`), and a manual entry replaces any older HealthKit reading. A sample measured before the current
  weigh-in changes nothing. There is no "manual pin" as `max_hr_manual` has: a weight changes, so a pin would
  go stale. `PATCH` with `"weight_kg": null` **clears the manual weigh-in**; the account then has its newest
  stored HealthKit reading (`weight_source: "healthkit"`) if there is one, else `weight_kg`, `weight_source` and
  `weight_measured_at` are all `null`. Clearing when the current weigh-in is HealthKit's changes nothing.
  When HealthKit deletes the `body_mass` sample behind `weight_kg` (`POST /v1/sync` → `deleted`), the next
  newest weigh-in takes over (manual or HealthKit, by `weight_measured_at`); with none left, `weight_kg`,
  `weight_source` and `weight_measured_at` are all `null`.
  Equal measurement times favor the manual weigh-in. The API considers HealthKit readings only when
  `sync.fitness_types` is on for the account and its current consent names the data.
- **Use.** `sex` and `weight_kg` feed the RYFT Age fitness input (`GET /v1/age`; changing either erases the account's stored weekly values, see `PATCH /v1/me`) and the resting-energy estimate
  of **Net energy** (`GET /v1/days`). They do **not** feed the training load. The Nutrition
  pilot's `N2RProfile` (`body_mass_kg`, `sex`) **keeps its own values and is not synced with these**; changing
  one never writes the other.
- **`goal` and Nutrition.** `User.goal` is the app-wide goal (it will drive a daily recommendation).
  `GoalProfile.goal` (`PUT /v1/users/goal-profile`: `HYPERTROPHY`, `MARATHON`, `CYCLING_RACE`,
  `FAT_LOSS_RECOMP`) stays the plan goal of the Nutrition pilot and **wins for nutrition targets**. Changing
  one never writes the other; the app pre-fills the Nutrition goal picker from this table, and Nutrition
  confirms:

  | `User.goal` | Nutrition training goal (`GoalProfile.goal`) | Why |
  | --- | --- | --- |
  | `health` | none (maintenance; Nutrition asks) | no deficit or surplus implied |
  | `endurance` | `MARATHON` or `CYCLING_RACE`: pre-select by the dominant workout activity of the last 28 days (cycling → `CYCLING_RACE`, else `MARATHON`) | both are endurance fueling |
  | `strength` | `HYPERTROPHY` | surplus, 2 g/kg protein |
  | `body_composition` | `FAT_LOSS_RECOMP` | deficit with the guardrails |
  | `performance` | none (Nutrition asks) | sport-specific; no default is safe |

#### RYFT Plus: `plus` (D362–D365; not served yet)

The account's RYFT Plus state, as the platform computes it from the App Store purchases it has verified and the
operator's grants (D362). **The app shows what this field says and never unlocks from a local purchase alone**: a
purchase StoreKit reports shows "activating" until `POST /v1/me/plus/transactions` (or the next `GET /v1/me`) returns
`active: true`. Cache it with the rest of `User` for offline use. Each block below is the value of `GET /v1/me` →
`plus`, literally (one `Plus`; the B2 PR ties each block to its Go type so the API doc test decodes it strictly, and
B3 decodes the same blocks with the mirror). An account without Plus (every account today):

<!-- type: model.Plus -->
```json
{ "active": false, "source": null, "product": null, "expires_at": null, "will_renew": false, "in_grace": false, "environment": null }
```

A monthly App Store subscription that renews; the product IDs in these examples are examples, the real ones are
configuration (`GET /v1/config` → `plus.product_ids`). A purchase in a TestFlight build has `"environment": "sandbox"`
(Apple's sandbox, D364, which shortens the periods: a TestFlight subscription renews about daily):

<!-- type: model.Plus -->
```json
{ "active": true, "source": "app_store", "product": "dev.timkrebs.ryft.plus.monthly", "expires_at": "2027-01-03T09:41:07Z", "will_renew": true, "in_grace": false, "environment": "production" }
```

The renewal failed and Apple's billing grace period runs (Plus stays on until its end):

<!-- type: model.Plus -->
```json
{ "active": true, "source": "app_store", "product": "dev.timkrebs.ryft.plus.yearly", "expires_at": "2027-12-19T08:00:00Z", "will_renew": true, "in_grace": true, "environment": "production" }
```

An operator's grant:

<!-- type: model.Plus -->
```json
{ "active": true, "source": "grant", "product": null, "expires_at": "2027-06-30T00:00:00Z", "will_renew": false, "in_grace": false, "environment": null }
```

| Field | Type | Notes |
| --- | --- | --- |
| `active` | bool | The account has Plus now. The only field the app branches on to unlock; the others are for display. |
| `source` | string? | Why it is on: `app_store` (a verified App Store purchase) or `grant` (the operator's grant, Admin routes → RYFT Plus for an account). **Closed** enum. `null` exactly when `active` is `false`. When both hold, `app_store` is shown (it carries the renewal state), and `expires_at` is the later of the two ends (below). |
| `product` | string? | The App Store product ID of the current period (one of `GET /v1/config` → `plus.product_ids`, or an ID configured earlier). `null` unless `source` is `app_store`. An identifier, never a name or a price: show the name and the price StoreKit gives for this ID. |
| `expires_at` | timestamp? | When Plus ends unless something renews it: the end of the paid period, during a billing grace period the end of the grace period, for a grant its end date; when a purchase and a grant both hold, the later of the two. `null` when `active` is `false`, and for an active purchase without an end (a lifetime product; none is offered today). |
| `will_renew` | bool | The App Store subscription renews at the end of its period (the user has not turned auto-renew off). `false` for a grant alone and when `active` is `false`. With `false` and `active: true` the app says "ends on …", not "renews on …". Until the server has the subscription's renewal info, a subscription in its period counts as renewing. |
| `in_grace` | bool | A renewal failed and Apple's billing grace period runs: Plus stays on until `expires_at`. The app may say that the payment needs attention and offer Manage subscription (Apple's sheet). `false` otherwise. |
| `environment` | string? | `production` or `sandbox` (a TestFlight, App Review or Xcode-sandbox purchase, which costs nothing). **Closed** enum. `null` unless `source` is `app_store`. The app may mark a `sandbox` Plus as a test purchase. A sandbox purchase counts only for an account on the allow-list of `flags["plus.enabled"]` when Plus is computed (D364). |

**The rules** (D362; the implementing PR pins each row with a test):

| What happened | `plus` |
| --- | --- |
| First purchase, renewal, resubscribe | on until the period's end (`expires_at`), `will_renew` as Apple says |
| The user turned auto-renew off | stays on until `expires_at`, `will_renew: false` |
| A renewal failed, within Apple's billing grace period | stays on, `in_grace: true`, `expires_at` the grace period's end |
| A renewal failed without a grace period, or the grace period ended, or the subscription expired | off at that time |
| A refund or a revocation (any `revocationDate`) | off at once; a refund Apple reverses turns it back on until the period's end |
| A purchase shared through Family Sharing or assigned by an organisation (Apple's `FAMILY_SHARED`, `ASSIGNED`) | unlocks nothing |
| A sandbox purchase for an account that is not on the allow-list of `flags["plus.enabled"]` when Plus is computed, or while the server refuses the sandbox (D364) | unlocks nothing; it counts while the account is on the allow-list (removed from it: off at the next read) |
| A grant by the operator | on until its end date, independent of the store |
| The purchase belongs to another RYFT account (D365) | unlocks nothing here; `409 plus_other_account` |
| The purchase carries no live account's token and is bound to none (D365) | unlocks nothing from a submission; `409 plus_unlinked`; support links it after checking the buyer's order ID with Apple |
| Apple knows no such subscription when the server asks about an unconfirmed purchase (D365, step 4) | unlocks nothing, binds nothing; `409 plus_purchase_not_found`; the app offers "Restore purchases" |
| A purchase the server holds no Apple-confirmed fact for, bought more than 24 hours ago (D365) | counts only once Apple confirms its current state (Apple's App Store Server API, or a later notification); until then nothing unlocks (`503`, sent again later); sending it again does not confirm it |
| Plus ends | **nothing is deleted**: notes, reviews and everything else stay readable; only what needs Plus stops |

**No other field depends on it (D362).** Every field of every answer outside the `plus` objects (`User.plus`,
`RemoteConfig.plus`) and the fields a later contract names as Plus fields is the same for an account with Plus and one
without. No guardrail, target, reason, score, history or export is gated by Plus. A feature that needs Plus says so in
`GET /v1/config` → `plus.features` and is refused with `403 plus_required` (Errors → RYFT Plus).

**The account.** `DELETE /v1/me` deletes the account's purchase records, tokens and grants with everything else
(D362): every purchase bound to it, every unbound one whose transactions carry its token, its token on other accounts'
transactions, the stored facts, links and notification rows; **nothing is kept in their place** (no hash, no
tombstone). Apple keeps notifying RYFT about a subscription that was not cancelled; each notification creates a new
record without an account (Apple's transaction IDs and the deleted account's token, which names nobody), purged 60 days
after it became unbound. It cannot cancel the App Store subscription: **before deleting, the app tells a user whose `plus.source`
is `app_store` and `will_renew` is `true` to cancel it in the App Store** (Manage subscription) first; RYFT cannot do
it. A later account is treated as for any purchase (D365 rule 1): a transaction that carries the later account's own
token binds to it; a new account restoring the same purchase gets `409 plus_unlinked` (its transactions carry the
deleted account's token): support links it after checking the buyer's order ID with Apple (D365). When the operator merges two accounts, the purchases and the tokens
move to the account that stays, and so does the grant (when both hold one, the one that ends later stays).

**Learn from my corrections.** `GET /v1/me` includes the optional `recognition_memory` object when
`flags["nutrition.recognition_memory"]` is on for the account. Older servers and servers with the flag off omit
the key. `enabled` is the account's setting (defaults to `true`). `applies` reports whether the account holds a
current `granted` AI consent for `meal_photo`. Reading and writing memory also requires current health-data consent
and the setting to be enabled.

### `PATCH /v1/me` — change settings

Body `UserPatch`, every field optional: `tz` (IANA zone name; an empty string, `Local` or any other value that is
not an IANA name is `422`), `max_hr` (int, 100–230;
sets `max_hr_source` to `manual`), `max_hr_manual` (bool; `false` goes back to the
estimate, or to 190 without a birth year), `birth_year` (int, 1920 to this year − 16, `422` otherwise;
a birth year stored earlier stays as it is, even when it is outside the range now; while the source is not `manual`, `max_hr` becomes `round(208 − 0.7 · (this year −
birth_year))` and the source `estimated`),
`sleep_base_min` (int, 240–720; sets `sleep_base_source` to `manual`, so learning no
longer changes it), `sleep_base_manual` (bool; `false` goes back to the learned estimate,
or to the default 460 when there is none; `true` keeps the current value as manual).
**Served since D306.** `goal` (`health`, `endurance`, `strength`, `body_composition`, `performance`, or
`null`), `sex` (`female`, `male`, `unspecified`, or `null`) and `weight_kg` (number 25–350, or `null`). For these
three, a field that is **absent** is left alone and an explicit **`null` clears** it (`goal`, `sex`; `weight_kg`
clears the manual weigh-in only, see **Goal, sex and weight** above); a value outside the lists or the range is `422`.
**Send them only when the last `GET /v1/me` had the key `goal`:** a server before the implementing change
answers `400` (unknown field) and applies nothing, the other fields of the body included. **Setting `sex` or
`weight_kg` to a value needs a consent to a policy version that names them** (`User.consent.policy_version`), else
`403` with `code` `consent_required` and the whole request is refused, a `null` in the same body included;
**`goal` is not gated**. **Clearing needs no consent (D316):** a body whose `sex` and `weight_kg` are absent or
`null` is never refused for consent, so an account without that consent (withdrawn, or a version that does not
name them) can always remove both, e.g. `PATCH /v1/me` `{"sex": null, "weight_kg": null}` → `200` with `"sex": null`
and, unless a HealthKit weigh-in is shown, `"weight_kg": null`. **No policy version names them yet** (the next
privacy version will): until the build that ships with it, send `goal` in a body of its own and no `sex` or
`weight_kg`. A `403 consent_required` to a body with `sex` or `weight_kg` while `User.consent.policy_version`
already equals `GET /v1/config` → `privacy_policy_version` means that version does not name them: do not show
the consent screen again or re-send; keep the values on the device. A `weight_kg` sets `weight_source` to `manual` and `weight_measured_at` to the request's time; `weight_source`
and `weight_measured_at` are not accepted in the body (unknown fields are `400`).
Returns the updated `User`, including the same `ai_consents` projection as `GET /v1/me`. `422` on an unknown zone, an out-of-range value,
`sleep_base_min` together with `sleep_base_manual: false`, or `max_hr` together with
`max_hr_manual: false` (and, from D304, an unknown `goal` or `sex`, or a `weight_kg` outside 25–350); `500` if the update itself fails. Changing a setting does **not** rescore history; follow with
`POST /v1/recompute`. **RYFT Age (D336, not served yet):** `birth_year` is the calendar age's input, so changing it moves the age of the next `GET /v1/age`. **Any `PATCH /v1/me` that changes `sex` or `birth_year` (to another value, or for `sex` to `null`), or the weight RYFT Age uses, deletes all the account's stored RYFT Age weekly values in the same transaction;** they are rebuilt from the days on the next `GET /v1/age`, so `history` may be shorter right after the change (it grows back with the reads) and a cleared value leaves no trace in a stored week. The weight RYFT Age uses is the one `GET /v1/me` serves as `weight_kg` (the newest of the manual entry and, with Apple Health weight on, the newest Apple Health weigh-in), to the tenth: a `weight_kg` set, sent again or replaced erases the weekly values only when that weight changes value; one that leaves it as it was (for example `70.04` over an Apple Health `70.0`, or the same value sent again) erases nothing (D348). **A `weight_kg: null` that clears a manual weight always erases them**, whatever weight remains (also an Apple Health weigh-in of the same tenth): a stored week may hold values derived from the cleared entry. A `null` with no manual weight set erases nothing. A body that leaves the three as they are (absent, or the same `sex` or `birth_year` again) erases nothing. `GET /v1/age` answers `unavailable` while `year(window.to) − birth_year` is below 19 and, with no `birth_year`, the locked `birth_year_missing` with `history: []`. The goal step sends the following body and receives the changed fields shown below.
The example assumes the account has consented to a policy version that covers sex and weight.

<!-- type: model.UserPatch -->
```json
{ "goal": "strength", "sex": "female", "weight_kg": 64.5 }
```

<!-- type: model.User shape -->
```json
{ …, "goal": "strength", "sex": "female",
  "weight_kg": 64.5, "weight_source": "manual", "weight_measured_at": "2026-11-27T08:15:03Z", … }
```

With the recognition memory flag on, the following `UserPatch` turns off learning and erases the account's
memory in the same transaction. Use `true` to enable it again. The object requires a boolean `enabled` and the
updated `User` includes the setting. Sending `recognition_memory` while the flag is off returns `422`.

<!-- type: model.UserPatch -->
```json
{"recognition_memory": {"enabled": false}}
```

And `{ "goal": null, "weight_kg": null }` clears the goal and the manual weigh-in.

### `DELETE /v1/me` — delete the account

No body. Erases everything stored for the user, in one transaction: samples, sleep,
workouts, scores, devices, direct connections (Connections: every connection and what it
delivered; the provider's tokens are kept, sealed, only to end the grant at the provider)
and the profile. Then it revokes the app's Sign in with Apple
grant (if `POST /v1/me/apple-authorization` stored one), asks each connected provider once to
end its grant, and deletes the user's
Supabase Auth account with its identities and sessions. Responds `200`:

```json
{ "status": "deleted", "auth_user_deleted": true, "apple_token_revoked": true, "connections_deregistered": null }
```

| Field | Type | Notes |
| --- | --- | --- |
| `status` | string | Always `"deleted"`: the data is gone. |
| `auth_user_deleted` | bool | `false` if Supabase could not be reached. The platform retries in the background (every 15 minutes), so the app has nothing to do. |
| `apple_token_revoked` | bool? | `null` when no Apple token was stored (email accounts, or the app never sent a code). `false` if Apple could not be reached; retried in the background like `auth_user_deleted`. |
| `connections_deregistered` | bool? | Connections (from the platform PR `connect/foundation`; absent before it, read absent as `null`). `null` when the account had nothing to end (no connection and no grant waiting for its confirm, or only `revoked` connections). A grant waiting for its confirm counts as something to end. `true` when every provider ended its grant in the one attempt (at most 5 seconds in all). `false` when one was not ended: a provider could not be reached (the platform retries in the background for up to 30 days, then gives up), or another RYFT account holds that provider account live (ending the grant would end that account's connection, so only RYFT's copy is deleted; not retried). The app has nothing to do either way. The data the connections delivered is deleted either way, with the rest of the account. Same semantics as `apple_token_revoked`. |

From then on, every request with that user's token gets `401`, including tokens that
have not expired yet. The exception is `DELETE /v1/me` itself, which answers `200` again,
so retrying after a network error is safe. A large account can take several seconds. The
deletion completes even if the app is closed, and a retry waits for it. `503` (with
`Retry-After`) means nothing was deleted; retry.

**App:** after `200`, sign out locally and clear any cached data. For Sign in with Apple
accounts, the revocation Apple requires happens here, provided the app sent the
authorization code after sign-in (next section).

### `POST /v1/me/apple-authorization` — enable Apple token revocation

Apple requires apps that use Sign in with Apple to revoke the user's tokens when the
account is deleted. That takes a refresh token, which only the sign-in's one-time
authorization code yields. Send the code once, right after a successful Sign in with
Apple; the platform exchanges it with Apple and keeps the refresh token encrypted, for
`DELETE /v1/me` only. The exchanged Apple subject must match an Apple identity that
Supabase Auth links to the signed-in account.

```json
{ "code": "c1b2…" }
```

`code` is `ASAuthorizationAppleIDCredential.authorizationCode` as UTF-8. It is valid for
five minutes and only once. Responds `204` (no body). Sending a code again later (a new
sign-in) replaces the stored token.

| Status | When | App should |
| --- | --- | --- |
| `204` | stored | — |
| `422` | `code` missing, invalid, expired or already used; or the code is for a different Apple ID than the signed-in account | not retry with the same code; it is fine to carry on (deletion then cannot revoke at Apple) |
| `501` | the platform is not configured for Apple revocation or Supabase linked identity checks (local development) | ignore |
| `503` | Apple could not be reached or Supabase could not verify the linked identity (`Retry-After`) | retry once within the code's five minutes |

Never log the code; it is a credential until used.

### Connections — direct sources (D257; not served yet)

A **connection** links the account to a provider's own service, so that the provider delivers the user's
data to RYFT directly instead of through Apple Health: data Apple Health does not carry (overnight HRV as
RMSSD) and the provider's own sleep record. The provider is a path parameter, `{provider}`: an id
`^[a-z][a-z0-9]{1,31}$`, an **open** set; `unknown` is reserved and never a provider id (the redirect uses it). The first is `garmin`. `fake` exists only in local compose
(`CONNECT_FAKE=on`), for development and the smoke test; production never lists it. Apple Health stays the
default source and the only one with history: a connection delivers data from the moment it is connected
on, nothing from before (`history: "none"`).

**When it is served.** The five routes, `DELETE /v1/me` → `connections_deregistered`, `User.sources[].origin`,
the sample type `hrv_rmssd` and the flag `connect.garmin` arrive with the platform PR `connect/foundation`;
`coverage` itself, with `sleep_origin` and `hrv_metric`, and the HRV metric rules arrive with the platform PR
`connect/scoring`. Until the first, every route here answers `404` without a `code` (an unknown route): hide
every Connect entry. After it, production still serves no provider until phase 2 (the provider's programme
approval, D257): `available` is `[]` and `start` answers `404 unknown_provider`. A provider is then turned on
for allow-listed testers first (flag `connect.<provider>`, `GET /v1/config`).

The provider delivers the data to ingest, on a route outside `/v1/` that is not part of this contract; the app
never calls it. A delivery is processed within seconds and scored like a sync (the silent refresh push follows,
Push notifications).

**The flow.**

1. `GET /v1/me/connections`. Offer Connect for a provider in `available` that this build has copy and artwork
   for (ignore any other id). `accepting: false`: the provider is full right now; say so and do not call
   `start`.
2. Show the data card (what RYFT receives and keeps, and that disconnecting deletes it: below), then
   `POST /v1/me/connections/{provider}/start` → `authorize_url`.
3. Open `authorize_url` in `ASWebAuthenticationSession` with the callback scheme `ryft`. The user signs in at
   the provider and grants access; the provider sends the browser to `GET /v1/connect/{provider}/callback` on
   api, which answers `302` to `ryft://connect/{provider}?status=…`, and the session hands that URL to the app.
   A session the user cancels ends with no URL: nothing to do (the flow expires on its own).
4. `status=ok`: at once `POST /v1/me/connections/{provider}/confirm` with its `ticket`, from the same account.
   Only the confirm connects. The other statuses: the callback's table below.
5. Data then arrives on the provider's schedule. `last_data_at` says when RYFT last stored a record.

**Consent.** `start` and `confirm` need consent to the policy in force (`403 consent_required`; on both
`CONSENT_ENFORCE=warn` acts as `on`, as for the import). A delivery that arrives while the account's consent
is not to the policy in force (a new `privacy_policy_version` not yet agreed to, or a withdrawn consent) is
**dropped, not stored**, and because there is no history it cannot be fetched later. So when
`privacy_policy_version` changes, ask for consent at the next launch, before anything else. A withdrawn
consent does not end the connection, and stored data stays readable as today.

**Statuses** (`Connection.status`, a **closed** enum of three):

| `status` | Means | App |
| --- | --- | --- |
| `connected` | Linked; the provider delivers. | Show it connected, with `last_data_at` and Disconnect. |
| `needs_reauth` | The provider's grant needs renewing: it could not be refreshed, or a permission RYFT needs was withdrawn at the provider. The stored data stays. | Show Reconnect: the same flow from `start`; the confirm replaces the grant. |
| `revoked` | Ended outside RYFT: the user removed RYFT at the provider, or the same provider account was connected to another RYFT account. RYFT has deleted what it received through it (below). `provider_user_id` is `null` and `permissions` `[]`. Listed for 90 days after it ended, then gone. | Say it was removed at the provider; Connect starts over. |

A flow that was started but not confirmed is not a connection and is never listed.

**What happens to stored data when a connection ends** (D257). **RYFT deletes everything it received
through that connection, and rescores the days it touched.**

- **When:** the user disconnects in RYFT (`DELETE /v1/me/connections/{provider}`); the user removes RYFT at
  the provider (`revoked`); the same provider account is connected to another RYFT account (`revoked` on the
  first); a reconnect confirms a **different** provider account (the old connection is replaced, `confirm`
  below); the RYFT account is deleted (`DELETE /v1/me`).
- **Deleted:** every sample and sleep record received through the connection; the records still waiting to
  be processed; its entry in `User.sources` (`origin: "direct"`); the provider's tokens, once the provider has
  confirmed the deregistration (retried in the background for up to 30 days, then given up).
- **Rescored:** every day that held that data, so no stored score or baseline keeps a value from it.
  `GET /v1/me/sync` → `pending_days` lists them until scoring is done.
- **Kept:** the same vendor's data that arrived through Apple Health (it is HealthKit data, under the Health
  permission, not this connection); every other source's data; scores, journal and Train data from them; a
  `revoked` connection's entry (provider, status and times; no token, no provider user id, no permissions)
  for 90 days.
- **Not at once:** the platform's database backups, until they expire.
- `needs_reauth` and a withdrawn consent end nothing.

**Answers common to the four bearer routes.** They are api routes under the Conventions: the bearer, the
per-address and per-user limits, the App Attest check (`403 app_attest_required` under `on`), the beta gate
(`403 invite_required`), 64 KiB bodies with unknown fields `400`, `X-Request-ID`, `401`, `503` with
`Retry-After`. **Except** `DELETE /v1/me/connections/{provider}`, which is exempt from the App Attest check
and the beta gate, like `DELETE /v1/me/consent`: ending a connection and deleting its data works from any
signed-in client, with or without beta access. Their `error` texts never contain a ticket, a state, a URL or a provider value.

#### `GET /v1/me/connections` — connections and what can be connected

The response also contains `providers`, a catalog of known direct providers with their availability for the caller. `partner_onboarding` means RYFT has not configured the provider, `unavailable` means the caller cannot start a link, `full` means new links are at capacity, and `available` permits a link. Consult `connections` for an existing account link and `available` for the capabilities and new-link capacity of an offered provider. The Apple Health connection remains managed on the device.

<!-- type: model.ConnectionsResponse -->
```json
{"connections":[],"available":[],"providers":[{"provider":"garmin","availability":"partner_onboarding"},{"provider":"suunto","availability":"partner_onboarding"}]}
```


No consent needed (a read). The exchange (the body follows):

```http
GET /v1/me/connections HTTP/2
Host: api.ryftlab.de
Authorization: Bearer eyJhbGciOiJFUzI1NiIsImtpZCI6…
X-RYFT-App-Token: <the token>

HTTP/2 200
content-type: application/json
x-request-id: 01a1502c-6d41-7a3e-8c52-3f4e5a6b7c8d

{ "connections": [
    { "provider": "garmin", "status": "connected", "connected_at": "2026-11-23T07:10:00Z",
      "last_data_at": "2026-11-24T05:02:11Z", "provides": ["hrv", "sleep"], "history": "none",
      "provider_user_id": "a1b2c3d4e5f6", "permissions": ["read_sleep", "read_hrv"] } ],
  "available": [
    { "provider": "garmin", "provides": ["hrv", "sleep"], "history": "none", "accepting": true } ] }
```

A connection removed at the provider, while the provider is full (a `revoked` connection is not live, so
reconnecting meets the cap like a new one):

```http
HTTP/2 200
content-type: application/json

{ "connections": [
    { "provider": "garmin", "status": "revoked", "connected_at": "2026-11-23T07:10:00Z",
      "last_data_at": "2026-11-30T05:01:40Z", "provides": ["hrv", "sleep"], "history": "none",
      "provider_user_id": null, "permissions": [] } ],
  "available": [
    { "provider": "garmin", "provides": ["hrv", "sleep"], "history": "none", "accepting": false } ] }
```

Production until phase 2, and every account the flag is off for: `{ "connections": [], "available": [] }`.

`ConnectionsResponse`:

| Field | Type | Notes |
| --- | --- | --- |
| `connections` | `[Connection]` | The account's connections, one per provider at most, in `connected`, `needs_reauth` or `revoked`. `[]` when none. Listed whatever `available` says (a provider turned off since keeps its entry). |
| `available` | `[AvailableConnection]` | The providers this account may connect now, connected or not: served by this server, its flag `connect.<provider>` on for the account, and configured. `[]` when none. **Authoritative**: the flag alone does not mean a provider is served. |

`Connection` (also the answer of `confirm`):

| Field | Type | Notes |
| --- | --- | --- |
| `provider` | string | The provider id (open; `garmin`). |
| `status` | string | `connected`, `needs_reauth`, `revoked` (closed; the Statuses table above). |
| `connected_at` | timestamp | When the link was confirmed; set again by a reconnect's confirm. |
| `last_data_at` | timestamp? | When RYFT last stored a record from this connection. `null` until the first one. |
| `provides` | `[string]` | What it delivers, in the `User.sources[].kinds` vocabulary (closed: `hrv`, `sleep` today), sorted. |
| `history` | string | `none`: only data from the connection on. An **open** set for later tiers: read a value you do not know as `none`. |
| `provider_user_id` | string? | The provider's id of the user's account there, as the provider gave it (1–128 characters), kept to tell provider accounts apart (and part of the account's data, GDPR Art. 15). `null` on a `revoked` connection. Show it if the screen wants to; do not interpret it, never log it. |
| `permissions` | `[string]` | What the user granted at the provider, in the provider's own words (an **open** set, at most 32). `[]` on a `revoked` connection. Show them, don't interpret them: a missing permission RYFT needs shows as `needs_reauth`, not here. The values in the examples are illustrative. |

`AvailableConnection`:

| Field | Type | Notes |
| --- | --- | --- |
| `provider`, `provides`, `history` | | As in `Connection`. |
| `accepting` | bool | `false` while the provider's user cap is full: `start` would answer `409 connection_limit`. The cap never counts this account's own open states, grant waiting for its confirm or connection, so its own flow never makes it `false`. Always `true` for a provider this account has a `connected` or `needs_reauth` connection to (a reconnect never meets the cap). |

| Status | `code` | When | App should |
| --- | --- | --- | --- |
| `200` | — | as above | — |
| `404` | — | a server before `connect/foundation` (an unknown route) | hide every Connect entry; ask again at the next launch |
| others | | the common answers above | as on every route |

#### `POST /v1/me/connections/{provider}/start` — begin a connection

No body (an empty body or `{}`). After the common checks, in this order: consent to the policy in force
(`403 consent_required`, `warn` acts as `on`), the provider (`404 unknown_provider`), the user cap
(`409 connection_limit`). Its own budget per account: bursts of 5, then one a minute (`429`). The exchange
(the body follows):

```http
POST /v1/me/connections/garmin/start HTTP/2
Host: api.ryftlab.de
Authorization: Bearer eyJhbGciOiJFUzI1NiIsImtpZCI6…
X-RYFT-App-Token: <the token>

HTTP/2 200
content-type: application/json
x-request-id: 01a1502d-1f72-7b05-9d63-4a5b6c7d8e9f

{ "authorize_url": "https://provider.example/oauth/authorize?client_id=…&state=…&code_challenge=…&code_challenge_method=S256&redirect_uri=https%3A%2F%2Fapi.ryftlab.de%2Fv1%2Fconnect%2Fgarmin%2Fcallback",
  "expires_at": "2026-11-23T07:20:00Z" }
```

`ConnectStart`:

| Field | Type | Notes |
| --- | --- | --- |
| `authorize_url` | string | `https://`, the provider's sign-in and consent page with RYFT's one-time `state` and PKCE challenge (the example's host and parameters are placeholders). **Opaque:** open it as it is, in `ASWebAuthenticationSession` (callback scheme `ryft`); never parse, show, log or store it. Single use. |
| `expires_at` | timestamp | 10 minutes after the start. A callback after it is `status=expired`. Start again rather than reuse an old URL; don't compare it with the device's clock. |

- Each start makes a new flow and reserves a place under the provider's cap for its 10 minutes. At most 3 open
  states per account and provider: a fourth start cancels the oldest, whose callback then answers `expired`.
- **The cap never counts the caller's own** open states, grant waiting for its confirm, or live connection: a
  second start, the callback and the confirm of the account's own flow never meet the cap because of the
  account's own reservation, and neither does `accepting`. Only other accounts fill it.
- **A reconnect** (a start while `connected` or `needs_reauth`) is allowed and never meets the cap. Until its
  confirm, the live connection, its grant and its data stay exactly as they are, and `GET /v1/me/connections`
  shows no change. The confirm replaces it (below).

| Status | `code` | When | App should |
| --- | --- | --- | --- |
| `200` | — | as above | open `authorize_url` |
| `403` | `consent_required` | no consent to the policy in force (`warn` acts as `on`) | the consent screen, `POST /v1/me/consent`, then start again |
| `404` | `unknown_provider` | the provider is not served here, or not enabled for this account (it does not say which) | hide its Connect entry; refresh `GET /v1/me/connections` |
| `404` | — | a server before `connect/foundation` | hide every Connect entry |
| `409` | `connection_limit` | the provider's user cap is full (other accounts only: the caller's own open states and grants never count) | say the provider is full for now; no automatic retry; `available[].accepting` is `false` until there is room |
| `429` | — | more than 5 starts in a burst, then one a minute per account (or the common limits) | wait `Retry-After` |
| others | | the common answers above | as on every route |

#### `GET /v1/connect/{provider}/callback` — the provider's redirect (not called by the app)

The provider's page sends the browser here; the redirect URI registered with the provider is
`https://api.ryftlab.de/v1/connect/{provider}/callback`. **No bearer, no App Attest token, no beta or consent
gate:** the only `/v1/` route without them, so it never answers `401` or `403`, and the app never calls it.
Query: `state`, and `code` or `error` (the provider's). The per-address limit applies (its plain-text `429`
would show in the sign-in sheet; normal use never meets it).

It always answers `302`, with no body, also for an unknown provider and a missing, used or old `state`:

```http
GET /v1/connect/garmin/callback?state=…&code=… HTTP/2
Host: api.ryftlab.de

HTTP/2 302
location: ryft://connect/garmin?status=ok&ticket=9f2c4e1a7b3d5f6081a2c3d4e5f60718
cache-control: no-store
referrer-policy: no-referrer
```

The redirect:

| Part | Rule |
| --- | --- |
| `ryft://connect/{provider}` | The path's provider id when it is a well-formed id (served or not); anything else is replaced by `unknown`, which is reserved and never a provider id. A provider the app did not start a flow for: treat it as `error`. |
| `status` | `ok`, `denied`, `expired` or `error` (**closed**). |
| `ticket` | With `ok` only: 32 lowercase hex characters, single use, for `confirm` within 10 minutes. Worthless without the bearer of the account that started the flow; still, never log or store it beyond the confirm. |
| anything else | Ignore query parameters you do not know. |

The URL never carries a token, the provider's code, the provider's user id or a health value.

| `status` | Means | App should |
| --- | --- | --- |
| `ok` | The provider granted access; RYFT holds the grant, but the account is not connected yet. | `POST /v1/me/connections/{provider}/confirm` with the `ticket`, at once, from the account that started. |
| `denied` | The user declined at the provider, or did not grant a permission RYFT needs (that grant is handed back). | Not connected. Say RYFT needs that access; Connect may be tried again. |
| `expired` | The flow is unknown, used, cancelled by a later start, or older than 10 minutes (indistinguishable on purpose). | Start again. |
| `error` | Anything else: the provider could not be reached or refused the exchange (not retried), the cap filled meanwhile, the account was deleted or its consent withdrawn meanwhile, an unknown provider. | Not connected. Offer to try again; refresh `GET /v1/me/connections`. |

#### `POST /v1/me/connections/{provider}/confirm` — finish a connection

After the common checks: consent to the policy in force (`warn` acts as `on`), the provider as for `start`
(served, and its flag `connect.<provider>` on for the account), then the ticket. Request `ConnectConfirmPost`, response `200 Connection` (`status` `connected`). The exchange:

```http
POST /v1/me/connections/garmin/confirm HTTP/2
Host: api.ryftlab.de
Authorization: Bearer eyJhbGciOiJFUzI1NiIsImtpZCI6…
X-RYFT-App-Token: <the token>
content-type: application/json

{ "ticket": "9f2c4e1a7b3d5f6081a2c3d4e5f60718" }

HTTP/2 200
content-type: application/json
x-request-id: 01a1502e-3a83-7c16-8e74-5b6c7d8e9fa0

{ "provider": "garmin", "status": "connected", "connected_at": "2026-11-23T07:11:02Z",
  "last_data_at": null, "provides": ["hrv", "sleep"], "history": "none",
  "provider_user_id": "a1b2c3d4e5f6", "permissions": ["read_sleep", "read_hrv"] }
```

- `ticket` (string, required) is the redirect's, unchanged. It must come from a flow this account started for
  this provider, and the confirm must come within 10 minutes of the callback.
- **Repeats.** The same ticket again answers `200` with the connection, until 10 minutes after the callback,
  as long as that connection is still this account's: once it has ended (moved to another RYFT account,
  replaced, removed at the provider or disconnected: `revoked` or gone) a repeat answers
  `409 connect_ticket_invalid`. After the 10 minutes a repeat answers `410 connect_expired`, even though the
  account may be connected. So after a network error, send the
  confirm again once; on a `409` or `410` after an earlier attempt, `GET /v1/me/connections` tells whether it
  is connected.
- **A refusal for consent** (`403 consent_required`) leaves the ticket usable: after the consent, confirm again
  with it within the 10 minutes, else start again.
- **What the confirm replaces.** The provider account the user signed in to decides:
  - the account's live connection is with the **same** provider account: it gets the new grant and
    permissions, `connected` again; its data stays;
  - the account's live connection is with a **different** provider account: that connection is disconnected
    first, **its data deleted** and its days rescored (as `DELETE` below), then the new one is connected;
  - the provider account is connected to **another RYFT account**: that connection ends there (`revoked`, its
    data deleted, its days rescored), and it is connected to this account. A provider account belongs to one
    RYFT account at a time.

| Status | `code` | When | App should |
| --- | --- | --- | --- |
| `200` | — | connected, or a repeat within 10 minutes of the callback while that connection is still this account's | show it connected |
| `400` | — | `ticket` missing, or an unknown body field | a client bug: log `request_id`, don't resend unchanged |
| `403` | `consent_required` | no consent to the policy in force (`warn` acts as `on`) | the consent screen, then confirm again with the same ticket within the 10 minutes, else start again |
| `404` | `unknown_provider` | the provider is not served, or its flag is off for the account (turned off since `start`). The grant waiting for this confirm is then handled as an expired one: dropped, and ended at the provider unless another RYFT account holds that provider account live. Nothing of a live connection of this account changes. | not connected; hide its Connect entry |
| `409` | `connect_ticket_invalid` | the ticket is unknown, another account's, or for another provider (also an expired ticket the server has already cleaned up); or a repeat within the 10 minutes of a confirm that worked, once that connection has ended (moved to another RYFT account, replaced, removed at the provider or disconnected). Nothing changes. | don't resend it; `GET /v1/me/connections`; not connected: start again |
| `409` | `connection_limit` | other accounts filled the cap between `start` and `confirm` (rare; the caller's own flow never counts) | as for `start` |
| `410` | `connect_expired` | more than 10 minutes after the callback; the grant waiting for this confirm is dropped | `GET /v1/me/connections` (a repeat of a confirm that worked lands here too); not connected: start again |
| others | | the common answers above | as on every route |

#### `DELETE /v1/me/connections/{provider}` — disconnect

No body; no consent, no app token and no beta access needed (it only removes: App Attest → Exempt, and the
`invite_required` row's exceptions). It works for any well-formed provider id, whether or not the provider is
served or its flag is on now, so a connection can always be ended. In one transaction it deletes the
connection and everything received through it (**What happens to stored data when a connection ends**,
above), cancels a flow of this account for the provider that waits for its confirm, and queues the touched
days for rescoring; then it asks the provider, once (at most 5 seconds), to end the grant. The exchange:

```http
DELETE /v1/me/connections/garmin HTTP/2
Host: api.ryftlab.de
Authorization: Bearer eyJhbGciOiJFUzI1NiIsImtpZCI6…
X-RYFT-App-Token: <the token>

HTTP/2 200
content-type: application/json
x-request-id: 01a1502f-4b94-7d27-8f85-6c7d8e9fa0b1

{ "status": "disconnected", "deregistered": true, "data_deleted": true }
```

The provider could not be reached (retried in the background):

```http
HTTP/2 200
content-type: application/json

{ "status": "disconnected", "deregistered": false, "data_deleted": true }
```

A second call (nothing left to end):

```http
HTTP/2 200
content-type: application/json

{ "status": "disconnected", "deregistered": null, "data_deleted": true }
```

`ConnectionDeleted`:

| Field | Type | Notes |
| --- | --- | --- |
| `status` | string | Always `"disconnected"`. |
| `deregistered` | bool? | `true`: the provider ended the grant (or no longer knew it). `false`: the grant was not ended at the provider, for one of two reasons: the provider could not be reached (RYFT retries in the background for up to 30 days), or another RYFT account holds the same provider account live (ending the grant would end that account's connection, so RYFT only deletes its own copy; not retried). Either way the app has nothing to do, and nothing more is stored for this account (a delivery for an ended connection is dropped). `null`: there was nothing to end (no connection and no grant waiting for its confirm, or `revoked`). A grant waiting for its confirm (a flow at `status=ok`, not yet confirmed) counts as something to end, alone or next to a connection: `true` or `false` as above. |
| `data_deleted` | bool | Always `true`: the data received through the connection is gone when this answers. |

Idempotent: a second call answers the same shape with `deregistered: null`. Afterwards refresh the touched
days (`GET /v1/me/sync` → `pending_days`); the night and HRV from the connection are gone from them.

| Status | `code` | When | App should |
| --- | --- | --- | --- |
| `200` | — | as above | show it disconnected |
| `404` | — | the provider id is not well-formed, or a server before `connect/foundation` | drop the local entry |
| `503` | — | nothing was deleted (`Retry-After`) | send it again |
| others | | the common answers above | as on every route |

### RYFT Plus — the entitlement, purchases and Apple's notifications (D362–D365; not served yet)

RYFT Plus is the subscription that unlocks the coach's note, the weekly review, later proposals and Ask, and meal
recognition from a photo (`GET /v1/config` → `plus.features`). The loop, the brief, the guardrails and the targets stay
free. **The platform decides whether an account has Plus** (D362): the app buys with StoreKit 2, sends the signed
transaction, and shows `GET /v1/me` → `plus`; Apple's server notifications keep it current (renewals, expiry, refunds).
Nothing here is served yet: the implementing PR (package B2) serves the routes, and everything the app shows is behind
`flags["plus.enabled"]` (enabled, 0 %).

```
app: GET /v1/me/plus/token ─► StoreKit purchase(options: [.appAccountToken(token)])
  └─► Transaction (verified by StoreKit) ─► POST /v1/me/plus/transactions { signed_transaction }
        └─► the platform verifies Apple's signature, the bundle, the environment, the product, the token (D363)
              └─► entitlement ─► 200 Plus { active: true, … } ─► transaction.finish()
Apple: renewal, expiry, refund, billing retry ─► POST /v1/webhooks/app-store ─► stored once, verified
  └─► entitlement updated ─► the app's next GET /v1/me sees it
```

No price, currency, storefront or product name is stored, served or sent by the platform: StoreKit shows them,
localised by Apple. The App Store is the seller (Apple's Paid Apps agreement); RYFT keeps only what it needs to know
whether Plus is on (privacy: the purchase records, D362).

#### `GET /v1/me/plus/token` — the account's purchase token

The **app account token** the app passes to StoreKit with every purchase
(`Product.PurchaseOption.appAccountToken(_:)`), so that the purchase, its renewals and Apple's notifications about it
carry the RYFT account (D365). A random UUID, **not** the account ID. No body. The answer `200 PlusToken`, literally
(the B2 PR ties the block to its Go type):

<!-- type: model.PlusToken -->
```json
{ "app_account_token": "00000000-0000-4000-8000-000000000001" }
```

- **The same token every time** for the account: minted on the first call, then stable (it is never rotated). Cache it
  with the account (the Keychain is fine) and get it again after a change of account. Lower case on the wire; Swift's
  `UUID` reads either case, and the server compares UUIDs, not strings.
- **Call it before a purchase** and pass the result: `try await product.purchase(options: [.appAccountToken(token)])`.
  **A purchase without the token unlocks nothing by itself** (D365: sending it answers `409 plus_unlinked`, and only
  support can link it); the token is what decides the owner (a resubscribe under another RYFT account moves the
  purchase there) and what ties Apple's notifications to the account before the app has sent the transaction.
- `404` without a `code`: `flags["plus.enabled"]` is off for the account, or the server is older: show no purchase
  surface. The beta gate (`403 invite_required`) and App Attest apply as on other routes; there is no consent check
  (purchase data is not health data). `401`, `429`, `5xx` as everywhere (Errors).

#### `POST /v1/me/plus/transactions` — a verified transaction from the device

Body `PlusTransactionPost`: the transaction exactly as StoreKit 2 signed it, the JWS of
`VerificationResult<Transaction>.jwsRepresentation` (header, payload and signature, base64url, separated by dots),
and for a subscription, when StoreKit has it, the signed renewal info of the same subscription
(`Product.SubscriptionInfo.Status.renewalInfo.jwsRepresentation`) as `signed_renewal_info` (optional). Answer `200`
with the account's `Plus` after the server has verified the transaction and written the entitlement: the unlock is
immediate, without waiting for Apple's notification. Unknown body fields are `400`, as everywhere.

```http
POST /v1/me/plus/transactions HTTP/2
content-type: application/json

{ "signed_transaction": "eyJhbGciOiJFUzI1NiIsIng1YyI6WyJNSUlFTURDQ0E3YWdBd0lCQWdJUWZUbGZk…",
  "signed_renewal_info": "eyJhbGciOiJFUzI1NiIsIng1YyI6WyJNSUlFTURDQ0E3YWdBd0lCQWdJUWZUbGZk…" }

HTTP/2 200
content-type: application/json
```

The answer's body, literally (a `Plus`):

<!-- type: model.Plus -->
```json
{ "active": true, "source": "app_store", "product": "dev.timkrebs.ryft.plus.monthly", "expires_at": "2026-12-03T09:46:07Z", "will_renew": true, "in_grace": false, "environment": "sandbox" }
```

(A purchase with a sandbox Apple Account: Apple's sandbox shortens a monthly period to minutes, hence the near
`expires_at`.)

**What the server checks** (D363; a failure is `422` without a `code`, nothing stored): the JWS's certificate chain up
to Apple's root pinned in the repository, the signature, that it is a signed transaction, the bundle ID (the app's),
the environment (`Production` or `Sandbox`; a transaction signed by Xcode's local StoreKit testing fails here on every
server), the signature segment (it must decode to exactly 64 bytes, `r||s`; anything else is refused), and the product ID (one of the configured Plus products, offered or retired). `signed_renewal_info` is
verified on its own (chain, signature, the kind): Apple's renewal info carries **no bundle ID**, so it is tied to the
app through the transaction instead: its `environment` and `originalTransactionId` must equal the transaction's. The
server keeps only the purchase facts D362 lists: the JWS itself is never stored, and its price, currency and
storefront are dropped in memory. A transaction that passes is stored once (by Apple's transaction ID; sending it
again is safe and gives the same answer).

**The order of the answers** (D365; B2 pins it with a test, one row per step), for a transaction that passed the
checks above:

1. **Its facts are stored** on the purchase's record, whoever owns it. A purchase the server had **no Apple-confirmed
   fact** for and whose `purchaseDate` lies more than 24 hours before the request (a restore whose history was
   deleted, a send that came late) is stored **unconfirmed**: it unlocks nothing until Apple confirms its current
   state, either the server's call to Apple's App Store Server API (in this request, or the daily reconcile) or a
   notification Apple signs for the purchase after the record was made. Sending the same JWS again never confirms
   it. A purchase bought within the last 24 hours, and every fact Apple's notifications bring, count as confirmed.
   **Confirmation is per period** (D365): the flag is kept per transaction, and only Apple's evidence for that
   period confirms it, the status API's most recent transaction and its status, or a notification about this
   transaction or a later one. A notification about an earlier renewal of the same purchase confirms nothing here.
2. **It can unlock nothing for anyone through this request**: shared through Family Sharing or assigned
   (`FAMILY_SHARED`, `ASSIGNED`), a sandbox purchase the sandbox does not count for the caller (D364), or a purchase
   that is over (revoked, or expired by Apple's confirmed renewal state): `200` with the caller's `Plus`; nothing
   is bound. Not an error: show what it says. **An expiry seen only in a transaction's own `expiresDate`**, without
   Apple's renewal state for that period (a notification or the status API; the request's `signed_renewal_info`
   does not count), **is provisional and does not stop here**: a restore of a subscription in billing grace
   (`Transaction.currentEntitlements` includes it) goes on to step 4, which asks Apple.
3. **The owner** (D365): the transaction's app account token, when a live account holds it, names the owner (rule
   1); without one, the purchase stays with the account it is bound to (by an earlier token, or by support's link;
   rule 2). Another account: `409 plus_other_account`. **Bound to none: nobody gets it from this request**,
   `409 plus_unlinked` (its facts stay on the unbound record); support links a production purchase after checking
   the buyer's order ID with Apple. A test (sandbox) purchase cannot be linked by support (Apple's order lookup is
   production only): the tester buys again through the app, with the token.
4. **Unconfirmed** (step 1) **or a provisional expiry** (step 2): the server asks Apple (Get All Subscription
   Statuses). Active, or in billing grace (`in_grace: true`): go on to step 5. Expired, billing retry without grace,
   or revoked: `200` with the caller's `Plus`, nothing unlocked. Apple cannot be asked now (no answer):
   `503` with `Retry-After`, nothing unlocked. **Apple answers that it knows no such subscription (not found):
   `409 plus_purchase_not_found`** (since 2026-12-04): nothing unlocks, nothing is bound, the facts stay unconfirmed,
   and nothing unlocks until Apple confirms (a later notification, the status API on a later send, support). The app
   finishes the transaction, says that Plus could not be confirmed with the App Store and offers "Restore purchases";
   no automatic retry. Only Apple's explicit transaction-not-found answers count as not found (its error codes
   `4040005` and `4040010`); any other `404` from Apple (an app- or account-level code, a body the server cannot
   read) is no answer about the purchase: `503`, nothing recorded.
5. Otherwise the binding is made or kept and the answer is `200` with the caller's `Plus`.

The server needs Apple's in-app purchase key for step 4 (and for the reconcile and support's link): it is a
precondition of selling Plus beyond the allow-list (D365), so `503` for want of a key happens only in the pilot.

Without `signed_renewal_info`, a subscription in its period counts as renewing (`will_renew: true`, `in_grace: false`)
until renewal info arrives, from a later request or from Apple's notification. **Renewal info describes the period
that was current when Apple signed it** (since 2026-12-04): it counts for the current period only when its
`signedDate` is at or after that period's `purchaseDate`. Renewal info signed earlier (a billing retry or a grace
period of an earlier period) is ignored for the new period, which counts as renewing (`will_renew: true`,
`in_grace: false`) until newer renewal info arrives; so a fresh paid period activates despite an earlier billing
failure. Facts are kept per transaction: the
current period is the transaction with the latest `purchaseDate` (ties by `transactionId`), and `signedDate` orders
only versions of the same object (a transaction re-signed with a revocation, a newer renewal info). An old transaction
that Apple signs again at a restore never replaces a later period, and an older version never overwrites a newer one.

| Status | `code` | When | The app does |
| --- | --- | --- | --- |
| `200` | — | Verified; the body is the account's `Plus` | Show it. `finish()` the transaction. |
| `400` | — | Not JSON, an unknown field, `signed_transaction` missing | A client bug; don't resend unchanged. Keep the transaction unfinished. |
| `404` | — | `flags["plus.enabled"]` is off for the account, or the server is older | Keep the transaction unfinished (StoreKit offers it again at the next launch); show no purchase surface. Apple's notification still reaches the server. |
| `409` | `plus_other_account` | The purchase belongs to another RYFT account (D365) | Say that this App Store subscription is linked to another RYFT account (never which); `finish()` it; don't retry. |
| `409` | `plus_unlinked` | The purchase carries no live account's token and is bound to none (D365) | Say that it is not linked to a RYFT account yet and that support links it with the order ID from Apple's receipt e-mail (for a test purchase: buy again in the app); `finish()` it; don't retry. After support has linked it, `GET /v1/me` shows it. |
| `409` | `plus_purchase_not_found` | Step 4: the server asked Apple and Apple knows no such subscription (since 2026-12-04). Nothing unlocked, nothing bound, the facts stay unconfirmed | `finish()` it; say that Plus could not be confirmed with the App Store and offer "Restore purchases" (`AppStore.sync()`, then send `Transaction.currentEntitlements`); no automatic retry. |
| `413` | — | Body over 64 KiB | A client bug: a JWS is a few KiB. Don't resend unchanged. |
| `422` | — | Not a valid RYFT transaction: malformed, the chain, the signature, the kind, the bundle, the environment or the product fails (D363) | Keep the transaction unfinished; show "could not activate" with `request_id`; send it again at the next launch, not before (a server whose configuration is fixed then accepts it). |
| `403`, `401`, `429`, `5xx` | as in Errors | The beta gate, App Attest, the bearer, the limits, the server; `503` also for an unconfirmed purchase Apple cannot be asked about now (step 4 above) | As in Errors. On `429` and `5xx` keep the transaction unfinished and send it again later. |

**The app's rules** (package B3).

- **A listener from launch.** Iterate `Transaction.updates` from app launch, and `Transaction.unfinished` once after
  sign-in; send every **verified** transaction whose `productID` is in `GET /v1/config` → `plus.product_ids` or whose
  `subscriptionGroupID` is `plus.subscription_group_id` (a retired Plus product is no longer offered but still renews)
  to this route, with the subscription's signed renewal info when StoreKit has it. StoreKit's own verification
  (`.verified`) is a precondition, not the decision: the server verifies again.
- **Finish after the platform's answer**, not before: after `200` and any of the three `409`s. Leave it unfinished after `400`, `404`,
  `422`, `429`, `5xx` or no answer; it comes back through `Transaction.unfinished` (send each at most once per launch).
- **Restore purchases**: `try await AppStore.sync()`, then send every verified entry of `Transaction.currentEntitlements`
  that is a Plus purchase (as above), then read `GET /v1/me`.
- **A cached `plus` past its `expires_at` is stale**: read `GET /v1/me` again before showing Plus as on. Offline, show
  the cached state with its date and unlock nothing locally: the server gates every Plus feature. The server has no
  leeway: Plus ends at `expires_at` unless a renewal has arrived (Apple renews before the period ends).
- **"Activating"**: between a successful StoreKit purchase and the `200`, show that Plus is being activated; never show
  Plus as on from StoreKit alone.
- **One account at a time.** Send transactions with the bearer of the signed-in account. After a change of account, get
  that account's token; a purchase made under another account answers `409 plus_other_account`.
- **Error bodies with a code the build does not know** decode with `code: nil` (Errors → RYFT Plus); branch on the
  status then.
- **Prices and names** come from StoreKit (`Product.displayName`, `displayPrice`, the subscription period), never from
  the platform.

#### `POST /v1/webhooks/app-store` — Apple's notifications (not called by the app)

App Store Server Notifications **version 2**, configured in App Store Connect (the owner's step). Apple sends
`{"signedPayload": "<JWS>"}` (Apple's camel case; this is the one request body in the API that does not use snake case,
and it is Apple's to change, not ours). One URL for production and the sandbox: `https://api.ryftlab.de/v1/webhooks/app-store`;
the payload says which environment it comes from. No bearer, no app token, no gate: **the signature is the
authentication** (D363). Exempt from App Attest (Conventions → App Attest → Exempt); the per-address rate limit and the
64 KiB body limit apply (Apple sends a few notifications per subscription and month, far below either; a `429` is
retried by Apple in production, and the daily reconcile catches a sandbox notification Apple sends only once).
**Unlike every other route, unknown fields are ignored** in this body and in every payload inside it: the shapes are
Apple's, and a field Apple adds must never fail the route.

```http
POST /v1/webhooks/app-store HTTP/2
content-type: application/json

{ "signedPayload": "eyJhbGciOiJFUzI1NiIsIng1YyI6WyJNSUlFTURDQ0E3YWdBd0lCQWdJUWZUbGZk…" }

HTTP/2 200
```

| Situation | Answer |
| --- | --- |
| The outer JWS verifies (chain, signature, a notification's fields, bundle ID) | The inner signed transaction and renewal info are verified **in memory in the same request**; then one database transaction commits the notification's row (by Apple's `notificationUUID`), the purchase facts D362 lists and the outbox event; `200`, no body, **only after that commit**. The entitlement is recomputed from the stored facts through the outbox |
| An inner object fails (D363) | The row with outcome `invalid` and no purchase facts; `200` (Apple's retry would fail the same way), counted, alerted |
| The same `notificationUUID` again (Apple's retry) | `200`, no change |
| The outer JWS verifies but was signed more than 30 days ago (longer than Apple's retries and than the rows are kept) | `200`, not applied, counted (`stale`) |
| The body is not JSON, has no `signedPayload`, or the JWS fails verification (a JWS that is not a notification included) | `400`, the error shape with a fixed message, nothing stored (Apple retries; a forged request gets nothing) |
| Over 64 KiB | `413` |
| The database cannot commit | `503` with `Retry-After`, nothing stored (Apple retries) |

**Nothing raw is stored.** Neither the `signedPayload` nor an inner JWS nor any decoded payload is written anywhere (a
table, a queue, the outbox, a log): a notification's transaction carries Apple's `price`, `currency` and `storefront`,
and its renewal info `currency` and `renewalPrice`, and those are dropped in memory. The stored facts are the ones
D362 lists, whatever the flag `plus.enabled` says (the route is not behind it).

**Processing** (D362, D363): every notification type and subtype Apple documents is stored; the ones that change a
subscription's state (`SUBSCRIBED`, `DID_RENEW`, `DID_CHANGE_RENEWAL_STATUS`, `DID_CHANGE_RENEWAL_PREF`,
`DID_FAIL_TO_RENEW`, `GRACE_PERIOD_EXPIRED`, `EXPIRED`, `REFUND`, `REFUND_REVERSED`, `REVOKE`, `RENEWAL_EXTENDED`,
`OFFER_REDEEMED`) update the entitlement from the signed transaction and renewal info they carry. `TEST` (the owner's
check of the URL) and the types that never change whether Plus is on (`CONSUMPTION_REQUEST`,
`REFUND_DECLINED`, `PRICE_INCREASE`, `RENEWAL_EXTENSION`, `EXTERNAL_PURCHASE_TOKEN`, `ONE_TIME_CHARGE`, `METADATA_UPDATE`,
`MIGRATION`, `PRICE_CHANGE`, `RESCIND_CONSENT`, `UNCLAIM_SEATS`) and **a type the server does not know** are stored,
counted and otherwise ignored: Apple adds types (four since 2025), and a new one must never fail the route. The app's
identity is checked on the outer payload (`data.bundleId`) and on the inner signed transaction (its `bundleId` equals
the outer one and the app's, its `environment` the outer `data.environment`). The inner renewal info has **no
`bundleId`** in Apple's shape: it is verified on its own (chain, signature, the kind) and tied to the transaction by
its `environment` and `originalTransactionId`, which must equal the transaction's (a `DID_RENEW` whose renewal info
lacks a bundle ID is valid and extends Plus). An inner object that fails is not applied (`invalid`, counted, alerted).
Duplicates and notifications out of order change nothing: idempotent on `notificationUUID`, and facts ordered as for
`POST /v1/me/plus/transactions` (the period by `purchaseDate`, versions of one object by `signedDate`; renewal info
counts for a period only when signed at or after that period's `purchaseDate`, above). **A missed `DID_RENEW` is
recovered by the daily reconcile** (D363, D378): a bound subscription stays in it after its period (or billing grace)
has ended until Apple has answered successfully after that end; a failed call does not count, and neither does an
answer about an older period than the latest one stored (a stale answer retires nothing newer).

**A purchase no account holds** (bought without a token, or with the token of an account deleted since): its
notifications are applied to the purchase's record, which is deleted 60 days after the purchase became unbound,
however many notifications follow. It is bound to an account only by a transaction that carries a live account's
token, or by support after it has checked the buyer's order ID and the purchase's current state with Apple (D365),
never by a submission alone; the record, with any refund or expiry it has learned, then goes with it, and a
transaction older than the record never overwrites it.

**What is kept.** Per notification the server keeps Apple's
`notificationUUID`, the type, subtype, environment, signed time, received time and outcome, and the purchase it
concerned, for 30 days (the duplicate check and support); they are deleted with the account. The outcome is one of
`applied`, `duplicate`, `ignored` (a type that changes nothing, or one the server does not know), `unbound` (no account
holds the purchase yet), `invalid` (an inner object failed), and `stale`, which is only counted (no row).

### `GET /v1/config` — remote config

Feature flags, evaluated for the caller. Load on launch and again after `ttl_sec`; keep
the last answer (and compiled-in defaults) when offline.

<!-- type: model.RemoteConfig -->
```json
{ "flags": { "train.enabled": true, "sleep.planner": true, "today.redesign": false,
             "coach.enabled": false, "push.enabled": false, "physiology.card": false,
             "train.import": false, "analytics.enabled": true, "connect.garmin": false,
             "sync.fitness_types": false, "age.enabled": false, "hydration.enabled": false },
  "evaluated_at": "2026-11-20T06:12:00Z", "ttl_sec": 21600,
  "privacy_policy_version": "2026-10-26", "privacy_policy_url": "https://ryftlab.de/privacy",
  "analytics": { "host": "https://eu.i.posthog.com", "project_key": "phc_…" },
  "app_attest": "off" }
```

Without a project key on the server, `analytics` is `null` (the field is always present); this
server runs App Attest in `warn`:

<!-- type: model.RemoteConfig -->
```json
{ "flags": { "analytics.enabled": false }, "evaluated_at": "2026-11-20T06:12:00Z", "ttl_sec": 21600,
  "privacy_policy_version": "2026-10-26", "privacy_policy_url": "https://ryftlab.de/privacy",
  "analytics": null, "app_attest": "warn" }
```

| Field | Type | Notes |
| --- | --- | --- |
| `flags` | `{string: bool}` | Every flag the platform has, on or off for this user. Keys are **open**: ignore unknown ones, and use the compiled default for one that is missing. |
| `evaluated_at` | timestamp | When this answer was computed. |
| `ttl_sec` | int | How long to use it: 21600 (6 h). |
| `privacy_policy_version` | string | The privacy policy in force. Consent (`POST /v1/me/consent`) is given to this version; when it changes, every user consents again before the next sync. |
| `privacy_policy_url` | string | Where it is published, in English (the site is English only since 2026-11-16; `/de/privacy` answers 301 to `/privacy`). |
| `analytics` | `AnalyticsConfig?` | Where the app sends its product analytics (PostHog EU Cloud, D231): `{host, project_key}`, or `null` while the server has no project key. Independent of the flag `analytics.enabled`: the app combines the two with the user's opt-in (below). |
| `analytics.host` | string | The ingestion origin, `https://eu.i.posthog.com` by default; always `https://`, no path. |
| `analytics.project_key` | string | PostHog's project API key (`phc_…`), a client key. It is served here, not compiled into the app, because the app's repository is public. Don't log it, and don't persist it beyond the cached config. |
| `app_attest` | string | The server's App Attest mode (AA2, D247), always present: `"off"`, `"warn"` or `"on"`, a **closed** enum (Conventions → App Attest → When the server checks); the same for every account. The app may use `"off"` to skip the challenge probe; a `501` or a `404` without a `code` from `POST /v1/app-attest/challenge` stays authoritative in every mode. Under `"on"` this read itself needs a token, so an app without one learns `on` from `403 app_attest_required`. A server before D247 omits the field, and a value the app doesn't know is treated as missing: probe as before. |
| `plus` | `PlusConfig` | **RYFT Plus (D362; not served yet).** What the app needs to sell and gate Plus: the product IDs, the subscription group and the feature map. **Always present** from the implementing server on, the same for every account and whatever `flags["plus.enabled"]` says. Absent from a server before it: decode as optional; absent means "no Plus on this server". See **`plus`** below. |

**`flags["sync.fitness_types"]` (D304, not served yet).** `true` when the server stores `basal_energy`,
`heart_rate_recovery` and `body_mass` for this account (`POST /v1/sync` → **`basal_energy`, `heart_rate_recovery`
and `body_mass` for every account**). The app sends those three types, and moves their HealthKit anchors, only
while the flag is `true` in its last answer; absent counts as `false`. The reason is the anchor loss: an
ignored sample is answered `200`, the anchor moves on, and the sample is never sent again. The server
additionally requires a consent to a policy version that names the types, so a `true` flag with an older consent
still ends in `ignored.samples.unknown_type`.

**`plus` (RYFT Plus, D362; not served yet).** The value of `GET /v1/config` → `plus`, literally (one `PlusConfig`; the
B2 PR ties each block to its Go type; the product IDs are examples, the real ones are the server's configuration):

<!-- type: model.PlusConfig -->
```json
{ "product_ids": ["dev.timkrebs.ryft.plus.monthly", "dev.timkrebs.ryft.plus.yearly"], "subscription_group_id": "21480001", "features": { "coach.note": true, "coach.weekly_review": true, "coach.proposals": true, "coach.ask": true, "nutrition.photo": true } }
```

A server without product IDs configured (local compose, or before the owner has created the products):

<!-- type: model.PlusConfig -->
```json
{ "product_ids": [], "subscription_group_id": null, "features": { "coach.note": true, "coach.weekly_review": true, "coach.proposals": true, "coach.ask": true, "nutrition.photo": true } }
```

| Field | Type | Notes |
| --- | --- | --- |
| `plus.product_ids` | `[string]` | The App Store product IDs to load with StoreKit (`Product.products(for:)`), in the order to offer them. The server's configuration, changeable without an app release; never compiled into the app. `[]` while none is configured: show no purchase surface. A product StoreKit does not return is not shown. Today: the monthly and the yearly subscription; a lifetime product is supported and is listed only once it is switched on. |
| `plus.subscription_group_id` | string? | The App Store subscription group of those products (App Store Connect's group ID), for StoreKit's subscription views and status (`SubscriptionStoreView(groupID:)`, `Product.SubscriptionInfo.status(for:)`). `null` while none is configured. |
| `plus.features` | `{string: bool}` | **The feature map**: per feature, whether it needs Plus (`true`) or is free (`false`). Keys are **open** (a later version adds features); a feature that is not a key is one this server does not offer: hide it. The app asks this map, never a list of its own. Today `coach.note`, `coach.weekly_review`, `coach.proposals`, `coach.ask` and `nutrition.photo`, all `true`. The server's configuration, changeable without a release; the server gates by the same map (`403 plus_required`). |

**Whether a feature is usable** is three things together: the feature's own flag (`coach.enabled` for the coach's
features; `nutrition.recognition` for the photo meal, D370), the feature map, and the account: a feature whose map value is
`true` needs `GET /v1/me` → `plus.active`. The map says nothing about the free parts: the loop, the brief, the
guardrails, the targets and the history are never in it (D362). Neither `product_ids` nor anything else in the config
holds a price, a currency or a product name: StoreKit gives them, localised by Apple.

**Analytics: when the app sends anything.** Only while all three hold: `flags["analytics.enabled"]`
is `true`, `analytics` is not `null`, and the user opted in (off until they do). Send to
`analytics.host` with `analytics.project_key` from the newest answer. When any of the three stops
holding (the flag off, `analytics` null, the opt-in withdrawn), stop sending and drop what is queued.
The event list, the pseudonymous identifier and the opt-in screen are the app's (the analytics
plan, decisions 4–6); no IP is stored (D231).

Most flags are on for a user when enabled and the user is on the allow-list or in the
first `rollout_pct` of 100 buckets: bucket = the first four bytes of SHA-256 of
`"<key>:<user id>"` (the lowercase UUID), big-endian, modulo 100. The bucket is stable per
user and flag, so raising a rollout only adds users. For `nutrition.recognition`, the flag
must be enabled and the account must be on its explicit alpha allow-list (D384).
Every evaluation ignores a stored `rollout_pct` for this key, including `GET /v1/config`.
The operator sets flags in the admin routes (`OPERATIONS.md` → Feature flags). Shipped with:

| Key | Default |
| --- | --- |
| `train.enabled`, `sleep.planner` | on (100 %) |
| `today.redesign`, `push.enabled`, `physiology.card`, `train.import`, `analytics.enabled`, `connect.garmin` | off (enabled, 0 %: on only for allow-listed testers) |
| `coach.enabled` | off (enabled, 0 %, an empty allow-list; seeded since migration 0014; D366–D368). Gates **every call to a language model**, `CoachBrief.plus`, `POST /v1/coach/note` and a `granted` AI choice (`POST /v1/me/ai-consent`); not the exports (`GET /v1/coach/notes`) and not a `declined`. It is one of eleven gates (`docs/COACH.md` → The gates) |
| `nutrition.recognition` | off (enabled, 0 %, an empty allow-list: **alpha testers only**, no percentage rollout without a new decision; seeded by D2’s migration, so a server before it omits the key; D370). Gates meal recognition from a photo: `POST /v1/nutrition/recognition/image` (with the diary gate) and a `granted` AI choice for the purpose `meal_photo`; not `GET`, `confirm` or `DELETE` of a draft and not a `declined` |
| `nutrition.enabled` | off (enabled at 0% with the existing protected pilot allow-list) |
| `nutrition.diary_enabled` | off (disabled at 0% until the diary cohort is authorized) |
| `recovery.checkin` | off (enabled, 0 %: on only for allow-listed testers, and only after a published privacy version names the check-in; no percentage rollout without a new decision; served from 2026-11-27, D295) |
| `app.structure_v2` | off (enabled, 0 %, an empty allow-list: on only for allow-listed testers; from 2026-11-28, D314) |
| `today.recommendation` | off (enabled, 0 %, an empty allow-list; D331, D332). The strain target, sleep regularity, social jetlag, the status switch and the Nutrition sick mode; the status itself needs a privacy version that names it. Later also the daily brief (D358), so it **stays allow-list-only until the January privacy version is live** (the owner's decision of 2026-12-03) |
| `age.enabled` | off (enabled, 0 %, an empty allow-list; D336, migration 0084; not served yet). RYFT Age (`GET /v1/age`): an age in years from the last 91 days; it needs a privacy version that names RYFT Age |
| `hydration.enabled` | off (enabled, 0 %, an empty allow-list; D390, migration 0104; not served yet). Hydration sticker setup, logging, sync and daily totals with the guide value |
| `plus.enabled` | off (enabled, 0 %, an empty allow-list; D362; not served yet: the implementing PR's migration seeds it). The RYFT Plus purchase surface and the two purchase routes |

`plus.enabled` (D362; not served yet) gates the **purchase surface** of RYFT Plus: the app shows the Plus
introduction, the Profile's Plus row, Restore purchases and every StoreKit purchase only while it is `true` in its last
answer, and `GET /v1/me/plus/token` and `POST /v1/me/plus/transactions` answer `404` without a `code` while it is off for
the account. It does **not** gate `GET /v1/me` → `plus`, `GET /v1/config` → `plus`, Apple's notifications
(`POST /v1/webhooks/app-store`), the operator's grants or the gate of a Plus feature: an account that bought Plus keeps it
when the flag is turned off, and Apple's renewals and refunds still reach it. Turning it off stores nothing new from the
app and deletes nothing; Apple's notifications are still received and their purchase facts stored (D362). **Its
allow-list is also the sandbox cohort** (D364): a sandbox (TestFlight, App Review) purchase counts only for an account
on the allow-list when Plus is computed, never through the rollout percentage; removing an account from the list ends
its sandbox Plus at the next read. A server without it omits the key: use the compiled default, off.

`coach.enabled` (D366–D368; not served yet) is the kill switch of the coach's model features: the daily note first, the weekly review and Ask later. While it is off for the account, `GET /v1/coach/brief` serves `plus` `null`, `POST /v1/coach/note` and a `granted` choice of `POST /v1/me/ai-consent` answer `404` without a `code`, and the server calls no model for the account. **The note also needs `today.recommendation`** (the brief's flag): with that off, `POST /v1/coach/note` answers `404` too and no note is written, since the account cannot read the brief it belongs to. It does **not** gate the brief itself (that is `today.recommendation`), `GET /v1/coach/notes` (the export), a `declined` choice (a withdrawal never fails), `GET /v1/me` → `ai_consent` or the deletions a withdrawal triggers. Turning it off stops new work and deletes nothing; a note already stored is still exported. The flag on is not enough: a birth year that makes the user at least 19, the feature map (`coach.note` a key of `plus.features`, and RYFT Plus when its value is `true`: `403 plus_required`), the health-data consent, the AI consent and the budgets are separate gates, reported by `plus.unavailable_reason`. The app shows the note, its introduction and the first ask for the AI consent only while the flag is `true` in its last answer **and** `CoachBrief.plus` is not `null`; the flag is the app's first read, `plus` the server's. **Profile → Privacy shows the AI choice whenever `User.ai_consent` is not `null`, whatever this flag or Plus says** (Art. 7(3): a user who said yes can always say no, and the notes are deleted with it). A server without the key: use the compiled default, off.

`nutrition.recognition` (D370) is the switch of the photo meal. While it is off for the account, `POST /v1/nutrition/recognition/image` and a `granted` choice of `POST /v1/me/ai-consent` with the purpose `meal_photo` answer `404` without a `code` (nothing read, recorded or sent), and the app shows no photo log. It does **not** gate `GET /v1/nutrition/recognition/{id}`, `POST /v1/nutrition/recognition/{id}/confirm` (the user's own suggestion can still be saved after the flag is turned off; the diary gate and the health-data consent still apply), `DELETE /v1/nutrition/recognition/{id}` (erasing one's own data needs no flag), a `declined` choice of any purpose, `GET /v1/me` → `ai_consents` or the deletions a withdrawal triggers. Turning it off stops new photos and deletes nothing; an open draft lives out its 24 hours and can be confirmed or deleted. The flag on is not enough: the diary gate (`nutrition.diary_enabled` or `nutrition.enabled`), an age of at least 19, the feature map (`plus.features["nutrition.photo"]` a key, and RYFT Plus when its value is `true`: `403 plus_required`), the health-data consent, the AI consent for `meal_photo` and the quota are separate gates, in the order of **Nutrition → Meal recognition from a photo**. The app offers the photo log only while the flag is `true` in its last answer, the diary flag is, and `plus.features` has `nutrition.photo`; the server decides again at every request. **Profile → Privacy shows the photo meal's AI choice whenever `User.ai_consents.meal_photo.choice` is not `null`, whatever this flag or Plus says.** A server without the key: use the compiled default, off.

`age.enabled` (D336; not served yet) gates RYFT Age ([`GET /v1/age`](#get-v1age--ryft-age-d333d336-served-behind-the-flag)): while it is off for the account the route answers `404` without a `code`, the server computes and stores nothing for it, and the app shows no RYFT Age entry. The endpoint checks it too, so the app offers RYFT Age only while it is `true` in the last answer. Turning it off keeps the account's weekly values stored (unread, unwritten); they are available on request. A server without it omits the key: use the compiled default, off. The flag does not depend on RYFT Plus, and on is not enough: the account also needs a consent to a privacy version that names RYFT Age (`403 consent_required`) and a birth year that makes it at least 19 in the calendar year of `window.to` (`unavailable`). **The flag does not gate the per-day values** `DailyScore.heart_zone_minutes` and `hr_minutes_awake`: they are a day measure of their own for consenting adults (`DailyScore` → rule below), served whatever the flag says.

`hydration.enabled` (D390, not served yet) gates [Hydration](#hydration) for each account. The app shows sticker setup,
quick add and the daily guide while its latest config says `true`. Treat an absent key as off. With the flag off, the
hydration reads and writes answer `404` without a `code`. Tag and log erasure and `GET /v1/me/hydration-export` remain
available under their own gates. Hide the feature and preserve local data. Hydration is free and has no age gate.

`app.structure_v2` (D314; migration 0072) is the app's switch for its new structure (app #155: the new tabs, Profile behind the avatar, Quick log). No endpoint checks it, and every route answers the same whatever its value; the app shows the new structure only while it is `true` in its last answer, and the old one when it is `false` or absent (a server before 2026-11-28). Turning it off returns the app to the old structure at its next config (within `ttl_sec`) and deletes nothing.

`train.import` is the switch for the training import (`POST /v1/train/import`): the app shows the import only while it is on, and the endpoint checks it too, so an account it is off for gets `403 import_not_enabled` whatever the app does. It shipped dark (enabled, 0 %: testers by the allow-list); since 2026-11-22 it is on for every account (100 %, D250), so `403 import_not_enabled` means the operator has turned it off again.

`analytics.enabled` is the switch for the app's product analytics (`analytics` above). It ships dark the same way: testers by the allow-list, the kill switch by `enabled: false`. No endpoint checks it; the app does.

`recovery.checkin` (D295; served from 2026-11-27, enabled at 0 %: allow-listed testers only, after a published privacy version names the check-in) gates the morning check-in and the session RPE ([Recovery without a watch](#recovery-without-a-watch--check-ins-and-session-rpe-d291d295-d298-d299)): while it is off, `PUT /v1/recovery/checkins/{date}`, `GET /v1/recovery/status` and `PUT /v1/workouts/{id}/rpe` answer `404` without a `code`, and `CoachingBriefing.recovery` is `null`; the reads of stored check-ins and both `DELETE`s keep working. Turning it off stores nothing new and deletes nothing. The endpoints check it too, so the app shows the check-in and the RPE prompt only while it is on.

`connect.garmin` (Connections, D257; from the platform PR `connect/foundation`) gates the direct connection to the provider `garmin`: `GET /v1/me/connections` → `available` lists the provider and `POST /v1/me/connections/{provider}/start` and `/confirm` accept it only while it is on for the account (`404 unknown_provider` otherwise). A confirm while it is off answers `404 unknown_provider`, and the grant waiting for that confirm is handled as an expired one: dropped, and ended at the provider unless another RYFT account holds that provider account live. It ships dark (enabled, 0 %): testers by the allow-list first. One flag per provider, `connect.<provider>`; `fake` has none (compose only). **The flag on does not mean the provider is served:** in production no provider is served until phase 2, so decide what to show by `available`, not by the flag; the app may use the flag only to skip the `GET /v1/me/connections` call while it is off. Turning it off hides the provider from `available` and refuses new starts; existing connections stay, and `DELETE /v1/me/connections/{provider}` still ends them.

### `PATCH /v1/me/notifications` — push preferences

Body `NotificationPatch`, both fields optional: `categories` (`{category: bool}`, merged
into the stored ones; the four categories above, and `COACH_GUARDRAIL` once it is served), `quiet_hours` (`{"from": "22:30", "to":
"07:00"}`, local times; `from` later than `to` spans midnight, equal times mean none;
`null` clears them, leaving the field out keeps them). Returns `NotificationPrefs`:

<!-- type: model.NotificationPrefs -->
```json
{ "categories": { "MORNING_SCORE": true, "SESSION_SCORED": true, "PR": false, "SYNC_STALE": true },
  "quiet_hours": { "from": "22:30", "to": "07:00" } }
```

`422` for an unknown category or a time that is not `HH:MM`; `400` for unknown fields.

### `POST /v1/devices/{id}/push` — register for push

`{id}` is the install's device ID, the same UUID the app sends as `device_id` with
`POST /v1/sync`. Body `PushRegistration`:

<!-- type: model.PushRegistration -->
```json
{ "token": "8a5e…c41f", "env": "production", "locale": "de-DE" }
```

| Field | Type | Notes |
| --- | --- | --- |
| `token` | string | The APNs device token as hex (64+ characters, any case). |
| `env` | string | `sandbox` or `production`: the build's `aps-environment` (Xcode debug builds `sandbox`, TestFlight and the App Store `production`). |
| `locale` | string | The app's language, e.g. `de-DE`; `de…` is kept as `de`, everything else as `en`. It picks the language of names and number formats in the notification's arguments. |

`204`. Send it again whenever the token or the language changes. Registration
atomically removes every other account's binding of the same token or the same
install ID `{id}`. A `POST` for the same `{id}` by the same account replaces the
token it held. A `POST` sent before its account signed out of the install, which
arrives after another account registered the same install or token (a retry, a slow
network), answers `204` and changes nothing: the newer access token wins.
`422` for a malformed token or `env`, `400` for a malformed `{id}`.
`DELETE /v1/devices/{id}/push` → `204` (on sign-out; also when there is none). Deleting
the account removes every token.

### Push notifications

RYFT's notifications come from the platform's `notify` service over APNs, with the app's
bundle ID as topic. **Until the APNs key is configured** (Apple Developer Program,
`STATUS.md`) nothing is sent; registration and preferences already work.

| Category | Sent when | Title · body keys (arguments) | Opens (`ryft.url`) |
| --- | --- | --- | --- |
| `MORNING_SCORE` | Today's day is **final** (`score.coverage.status`) with a recovery and a night's sleep for the first time: not on a provisional scoring (a 03:00 sync of half a night sends nothing), but when the night is complete or at 10:00 local, whichever comes first; if sleep only arrives after the 10:00 ceiling, when it does. Once a day; during quiet hours it waits until they end, the score as it is then. | `MORNING_SCORE_TITLE` (recovery `82%`) · `MORNING_SCORE_BODY_BALANCED`, `_STRAINED`, `_DEPLETED` or `_CALIBRATING` by `state` (readiness); **while the daily brief is served** the body is `MORNING_SCORE_BODY_BRIEF`, one key for every stance, no argument (**The morning notification with the brief** below) | `https://ryftlab.de/day/<day>` |
| `SESSION_SCORED` | A completed strength session has its load (scoring has run), within 12 h of its end. The first one each day; not during quiet hours. | `SESSION_SCORED_TITLE` (session title) or `SESSION_SCORED_TITLE_UNTITLED` · `SESSION_SCORED_BODY` (strain), `_PR` (strain) or `_PRS` (strain, number of records) | `https://ryftlab.de/train/session/<id>` |
| `PR` | Instead of `SESSION_SCORED` when that category is off and the session set a record. | `PR_TITLE` (exercise name) · `PR_BODY_E1RM`, `_MAX_WEIGHT`, `_MAX_REPS` or `_MAX_VOLUME` (value) | `https://ryftlab.de/train/session/<id>` |
| `SYNC_STALE` | No heart-rate or step sample for 20 hours (users with data in the last 7 days), once a day between 09:00 and 21:00 local, not during quiet hours. | `SYNC_STALE_TITLE` · `SYNC_STALE_BODY` (hours) | — |
| `COACH_GUARDRAIL` | The daily brief lists a fuel guardrail (`CoachGuardrail`) for the first time in its period (the run of days the brief's availability is `YELLOW` or `RED`, either, from `since`; a change between `YELLOW` and `RED` stays in the same period, only a `GREEN` day ends it): **at most once per guardrail period**, never during quiet hours. | `COACH_GUARDRAIL_TITLE` · `COACH_GUARDRAIL_BODY`, **no arguments and no health value** | `https://ryftlab.de/day/<day>` |

With every `MORNING_SCORE` event, also when that category is off or quiet hours hold
it back, a **silent** push (`content-available`, background priority) tells the app to
refresh the day: `{"aps": {"content-available": 1}, "ryft": {"kind": "refresh", "day":
"2026-10-19"}}`. The same silent push follows **every sync once scoring has finished its
days** (`day`: the newest day the sync touched; collapsed per day), so the app shows the
new scores without polling. The same silent push follows an **import** once scoring has finished its days (`day`: the newest of `days_touched`); an import sends no `SESSION_SCORED` and no `PR` alert, whatever it contains (`POST /v1/train/import`). Together at most one every 5 minutes per account: iOS
budgets background pushes, so poll `GET /v1/me/sync` as the fallback.

The silent push is **not** held back for a provisional day: every scoring of a day, also one that
leaves it `provisional`, is followed by it, so the app can show the provisional score and then the
final one. Only the `MORNING_SCORE` alert waits for `final` (table above); the 5-minute cap above can fold the
final refresh into the provisional one, so refresh the day when the app opens as well.

An alert's payload:

```json
{ "aps": { "alert": { "title-loc-key": "MORNING_SCORE_TITLE", "title-loc-args": ["82%"],
                      "loc-key": "MORNING_SCORE_BODY_BALANCED", "loc-args": ["78"] },
           "sound": "default", "category": "MORNING_SCORE", "thread-id": "MORNING_SCORE",
           "mutable-content": 1 },
  "ryft": { "category": "MORNING_SCORE", "day": "2026-10-19", "url": "https://ryftlab.de/day/2026-10-19" } }
```

`category` is the `UNNotificationCategory` identifier, `thread-id` groups by category,
`mutable-content` lets a Notification Service Extension attach the ring. A notification
replaces an undelivered one of the same category and day (`apns-collapse-id`). An alert
with health values (`MORNING_SCORE`, `SESSION_SCORED`, `PR`) and `COACH_GUARDRAIL` is deliver-now-or-never
(`apns-expiration: 0`, D327): APNs does not keep it for a phone that is offline, so it
cannot arrive later, after another account took over the install. `SYNC_STALE`
expires after 6 h. Arguments are formatted for the registered `locale`:
`82%` / `82 %`, `11.2` / `11,2`, exercise names in English or German.

The keys, as the app ships them in `Localizable.xcstrings` (`%@` and positional
`%1$@`, as iOS fills `loc-args`):

| Key | en | de |
| --- | --- | --- |
| `MORNING_SCORE_BODY_BALANCED` | Readiness %@. You're ready to perform: a good day to push. | Bereitschaft %@. Du bist bereit: ein guter Tag für hohe Belastung. |
| `MORNING_SCORE_BODY_CALIBRATING` | Readiness %@. RYFT is still learning your baselines. | Bereitschaft %@. RYFT lernt noch deine Ausgangswerte. |
| `MORNING_SCORE_BODY_DEPLETED` | Readiness %@. Take it easy today and protect tonight's sleep. | Bereitschaft %@. Geh es heute ruhig an und schütze deinen Schlaf. |
| `MORNING_SCORE_BODY_STRAINED` | Readiness %@. Keep the load moderate today. | Bereitschaft %@. Belaste dich heute moderat. |
| `MORNING_SCORE_TITLE` | Recovery %@ | Erholung %@ |
| `PR_BODY_E1RM` | Estimated one-rep max %@ kg. | Geschätztes 1RM %@ kg. |
| `PR_BODY_MAX_REPS` | %@ reps in one set, your most yet. | %@ Wiederholungen in einem Satz, so viele wie nie. |
| `PR_BODY_MAX_VOLUME` | %@ kg in one set (reps × kg), your best yet. | %@ kg in einem Satz (Wdh. × kg), dein Bestwert. |
| `PR_BODY_MAX_WEIGHT` | %@ kg, your heaviest set yet. | %@ kg, dein schwerster Satz bisher. |
| `PR_TITLE` | New record: %@ | Neuer Rekord: %@ |
| `SESSION_SCORED_BODY` | Strain %@. | Belastung %@. |
| `SESSION_SCORED_BODY_PR` | Strain %@, 1 new record. | Belastung %@, 1 neuer Rekord. |
| `SESSION_SCORED_BODY_PRS` | Strain %1$@, %2$@ new records. | Belastung %1$@, %2$@ neue Rekorde. |
| `SESSION_SCORED_TITLE` | %@ scored | %@ ausgewertet |
| `SESSION_SCORED_TITLE_UNTITLED` | Workout scored | Training ausgewertet |
| `SYNC_STALE_BODY` | Nothing new from your watch for %@ hours. Open RYFT to sync. | Seit %@ Stunden nichts Neues von deiner Uhr. Öffne RYFT zum Synchronisieren. |
| `SYNC_STALE_TITLE` | No new data | Keine neuen Daten |

#### The morning notification with the brief; the guardrail notification (D358; A3; not served yet)

While `flags["today.recommendation"]` is on for the account **and** the day has a brief (`GET /v1/coach/brief`), the `MORNING_SCORE` alert says that the day's brief is ready instead of giving the readiness sentence. It is still **one morning notification**: the same category, the same send conditions and the same title key `MORNING_SCORE_TITLE` (recovery `82%`); the body is **one key for every brief, `MORNING_SCORE_BODY_BRIEF`, with no argument**, whatever the stance:

| Brief | `loc-key` | `loc-args` |
| --- | --- | --- |
| any stance (`build`, `hold`, `ease`, `recover`, `paused`, or one the server does not know), with or without a range | `MORNING_SCORE_BODY_BRIEF` | none |

**Why one body** (Codex r1 on #316, finding 5, and its re-verify). The title shows the recovery, so anything in the body that depends on the stance can be checked against it by whoever sees the lock screen. A range can: at recovery 72 an ordinary range tops out at 12.7 or more (11.2–15.2 less both shifts, 8.7–12.7), while `recover` caps it at 10.0, and a `hold` range 1.0 below D331's base shows the fuel shift. A stance word can too: which stances an ordinary day can have at a given recovery depends on whether the account has a measured fuel pillar (`ease` at 72 needs the load above the usual **and** the fuel low), so for most testers, who log no food, "72 %" with "ease" could only mean a status. No mapping of `recover` and `paused` onto an ordinary word is safe for every account, and telling someone who is sick, or in an energy guardrail, to keep the usual routine is not acceptable. So the lock screen shows the recovery, as it does today, and nothing the brief decided; the stance, the range and the reasons are in the app. The payloads below are byte-for-byte equal; A3 pins them with a test:

| Recovery 72, the day | Brief | `title-loc-args` | `loc-key` | `loc-args` |
| --- | --- | --- | --- | --- |
| ordinary, no food log | `build`, 11.2–15.2 | `["72%"]` | `MORNING_SCORE_BODY_BRIEF` | none |
| ordinary: load above the usual | `hold`, 9.7–13.7 | `["72%"]` | `MORNING_SCORE_BODY_BRIEF` | none |
| ordinary: load above the usual, fuel low | `ease`, 8.7–12.7 | `["72%"]` | `MORNING_SCORE_BODY_BRIEF` | none |
| availability `RED` | `recover`, 6.0–10.0 | `["72%"]` | `MORNING_SCORE_BODY_BRIEF` | none |
| a counted `sick` status | `paused`, no range | `["72%"]` | `MORNING_SCORE_BODY_BRIEF` | none |

The notification holds the recovery (the title, as today) and nothing else from the brief: no stance, no range, no recovery reason, no energy figure, no status, no guardrail. Its payload is deliver-now-or-never as before (`apns-expiration: 0`).

```json
{ "aps": { "alert": { "title-loc-key": "MORNING_SCORE_TITLE", "title-loc-args": ["52%"],
                      "loc-key": "MORNING_SCORE_BODY_BRIEF", "loc-args": [] },
           "sound": "default", "category": "MORNING_SCORE", "thread-id": "MORNING_SCORE",
           "mutable-content": 1 },
  "ryft": { "category": "MORNING_SCORE", "day": "2027-01-18", "url": "https://ryftlab.de/day/2027-01-18" } }
```

| Key | en | de |
| --- | --- | --- |
| `COACH_GUARDRAIL_BODY` | Open RYFT to see what changed and why. | Öffne RYFT, um zu sehen, was sich geändert hat und warum. |
| `COACH_GUARDRAIL_TITLE` | Today's plan has changed | Dein Plan für heute hat sich geändert |
| `MORNING_SCORE_BODY_BRIEF` | Your brief for today is ready. | Dein Briefing für heute ist da. |

**`COACH_GUARDRAIL`** (served with `today.recommendation`, beside `MORNING_SCORE`): sent on the first day the brief lists a fuel guardrail within its period (the period is the run of days the brief's availability, from complete intake days, `SCORING.md` → `avail`, is `YELLOW` or `RED`, **either: a change from `YELLOW` to `RED` or back stays in the same period**, so the lock screen never tells an escalation from a guardrail that holds (Codex r2 on #316, finding 4); only a `GREEN` day ends it; its first day is `CoachGuardrail.since`; a day the brief does not list it, because the fuel pillar is `missing` or that availability is `UNKNOWN`, sends nothing and neither starts nor ends a period, so a gate that opens late sends it once, later, and a gate that flaps does not send it again), **at most once per guardrail period**, never during quiet hours, with the title and body above: **no argument and no health value**, so it does not say what the guardrail is. It opens the day's page like the others (`ryft.url`), collapses with `apns-collapse-id` per category and day, and is delivered now or never (`apns-expiration: 0`), like the alerts that carry a value (D327): its category alone says something about the day. The category joins `User.notifications.categories` and the keys `PATCH /v1/me/notifications` accepts **only when the flag is on for the account** (`PATCH` answers `422` when the category is unavailable): an app builds its toggle from the keys of the last `GET /v1/me` and never from its own list. Analytics events and logs carry no guardrail. **A3's test:** two consecutive days outside quiet hours, guardrail alerts on, the same recovery, `YELLOW` → `YELLOW` against `YELLOW` → `RED`: the two full notification sequences (every `MORNING_SCORE` and `COACH_GUARDRAIL` payload, in order) are byte-equal, one `COACH_GUARDRAIL` on day 1 and none on day 2.

**Before a flag moves.** An alert whose `loc-key` the installed app does not have shows the raw key. The app therefore ships the `MORNING_SCORE_BODY_BRIEF` string (and `COACH_GUARDRAIL_*`) in the build that reads the brief (A4), and the operator turns `today.recommendation` on only for accounts on such a build: the server does not read the app's build for this.

### `POST /v1/me/consent` · `DELETE /v1/me/consent` — consent to health-data processing

Heart rate, sleep and the rest are health data (GDPR Art. 9); RYFT processes them on
the user's explicit consent to the current privacy policy. `POST` records it:

<!-- type: model.ConsentPost -->
```json
{ "policy_version": "2026-10-20", "app_version": "0.9.0 (41)" }
```

`204`. `422` when `policy_version` is not `GET /v1/config` → `privacy_policy_version`
(the app showed an outdated text). Repeating it while that version is already the
newest grant keeps the first `granted_at`; a grant of any other version, also an older
one than the user's newest grant, becomes the current consent. `409 consent_changed` when another grant or a
withdrawal of the account was recorded after this request read it: nothing is recorded (Errors; D319). `DELETE` withdraws it (`204`, also when there was none): from then on
`POST /v1/sync` answers `403 consent_required`, at once, and no day is scored any more
(stored scores stay readable). Withdrawing deletes nothing, **with two exceptions (D336, not served yet): it erases the RYFT Age weekly values** (`GET /v1/age` → `history`, derived data that a withdrawal would otherwise leave stored and unreadable, since `GET /v1/age` answers `403` without a consent that names RYFT Age), **and it strips `heart_zone_minutes` and `hr_minutes_awake` from the account's stored day rows** (`DailyScore.heart_zone_minutes`, `hr_minutes_awake` and the same two keys in `details`; they are `null` / absent from the next read on, and the rest of the day is untouched). A grant to a version that does not name RYFT Age strips the two values too (the server's sweep), and the app sends `POST /v1/recompute` after a later grant to a version that names it; the
app offers export and deletion next to it (`DELETE /v1/me`), and the export of those values first. **A withdrawal also deletes the coach's decision log** (D361: `GET /v1/coach/decisions` is `[]` from then on; the log exists only under a consent to a version that names it), so the app offers that export before a withdrawal too. **A withdrawal also deletes the coach's notes** (D367, not served yet: `GET /v1/coach/notes` is `[]` from then on, and the note work still pending is dropped); the AI choice (`User.ai_consent`) stays as it was, and no note is written again until a consent to the version in force is recorded. **A withdrawal also deletes every meal recognition draft** (D372, D374, not served yet: `GET /v1/nutrition/recognition/{id}` is `404` from then on, and a photo log in progress ends); both AI choices (`User.ai_consents`) stay as they were, **but `ai_consents.meal_photo.revision` is replaced** (a photo request carries the revision it was taken under, so one from before the withdrawal answers `409 consent_changed` for good; **Nutrition → Meal recognition from a photo**). Every grant and withdrawal
is kept with its time, policy version and app version.

### `POST /v1/me/ai-consent` — the AI consent (D367, D372)

D2 serves `purpose: "meal_photo"`. The absent, null and explicit `coach` purpose return `404` without a code.
Unknown or non-string purposes return `422`. `GET /v1/me` serves only `ai_consents.meal_photo` in the map.
`ai_consent` and `ai_consent_revision` are null until C2. A meal photo grant requires an account on the enabled
flag's alpha allow-list and a published privacy version in force that names the configured provider route.
The server's policy map starts empty. Direct Anthropic and Google Cloud Vertex AI are separate routes. An existing
grant for the previous route ceases to authorize recognition when the route changes. A photo request that reaches
the AI consent gate then receives `403 ai_consent_required`, and the app shows the meal photo consent screen.

The coach contract below describes C2.

The coach's note is written by a language model (Anthropic's Claude) that RYFT calls through Google Cloud's Vertex AI, on its `eu` multi-region endpoint only (`docs/COACH.md` → The route); what Google and its sub-processors do with a request is what the privacy text says, from Google's terms, not what this contract promises. The note is computed from the user's training, recovery and fuel data. Sending that data is a processing the health-data consent above does not cover, so it has **a choice of its own**: off by default, asked once, and changeable at any time. **Both answers go through this one route with the same body and the same weight** (D367): saying no is as light as saying yes, and a `declined` after a `granted` is the withdrawal.

Body `AIConsentPost`: `choice` (`granted` or `declined`; a **closed** request enum: anything else is `422`), `policy_version` (string, at most 32 characters: the `privacy_policy_version` the app showed, `GET /v1/config`), `app_version` (string, at most 64 characters: the app's version and build; recorded with the choice, its content never checked, and an empty one never refuses a request, so a withdrawal cannot fail on it) and `revision` (optional, any JSON value on the wire: `GET /v1/me` → `ai_consent_revision` as the screen read it; **required for a `granted`**, where it must be a string of 1 to 64 characters; never read for a `declined`). The key may be absent: the Swift mirror omits it when `nil`. For a `granted`, a missing, `null`, empty, non-string or longer `revision`, a control character in it, or a longer `policy_version` or `app_version` is `422`; **a `declined` is never refused for any of them**: the server reads no `revision` (absent, `null`, a number, an object or 10,000 characters alike), drops control characters, cuts the strings to those lengths and records the choice (Codex r2 on #330, finding 3: the wire type decodes `revision` as raw JSON and interprets it only for a `granted`). Response `204`, no body.

<!-- type: model.AIConsentPost -->
```json
{ "choice": "granted", "policy_version": "2027-01-15", "app_version": "1.3.0 (58)", "revision": "Yq3v9TzKmP2w" }
```

A `declined` as the Swift mirror sends it without a revision, and one with a revision of another type (both `204`):

<!-- type: model.AIConsentPost -->
```json
{ "choice": "declined", "policy_version": "2027-01-15", "app_version": "1.3.0 (58)" }
```

<!-- type: model.AIConsentPost -->
```json
{ "choice": "declined", "policy_version": "2027-01-15", "app_version": "1.3.0 (58)", "revision": 7 }
```

**The purpose (D372).** The AI choice is **per purpose**: `coach` (the coach's model features) and `meal_photo` (meal recognition from a photo, **Nutrition → Meal recognition from a photo**), each **off by default**, each with its own policy version and its own revision, so a user may say yes to one and no to the other. `AIConsentPost` gains the optional **`purpose`**: a **closed** request enum, `coach` or `meal_photo`; **absent or `null` means `coach`**, so every build that exists keeps its meaning; any other value (an empty string, another case, a purpose a later server adds, and **a non-string**: a number, an object, an array or a boolean) is **`422`**, a `declined` too: **a `declined` with an unknown purpose is `422`, not `204`** (there is no such purpose to decline, and a `204` would pretend a withdrawal was recorded). The server reads the key as raw JSON, as it does `revision`, so a non-string is a `422` and never a `400`. The key may be absent: the Swift mirror omits it when `nil`. The `revision` a `granted` sends is that purpose's: `User.ai_consents[purpose].revision` (for `coach` also `ai_consent_revision`, the same value). `User.ai_consent` and `User.ai_consent_revision` keep meaning the `coach` purpose, unchanged. A `granted` for `meal_photo`, and the same for a `declined`:

<!-- type: model.AIConsentPost -->
```json
{ "choice": "granted", "policy_version": "2027-01-15", "app_version": "1.3.0 (58)", "revision": "Kd82nQp4WxT7", "purpose": "meal_photo" }
```

<!-- type: model.AIConsentPost -->
```json
{ "choice": "declined", "policy_version": "2027-01-15", "app_version": "1.3.0 (58)", "purpose": "meal_photo" }
```

**The revision (Codex r1 on #330).** The account's AI choice has one revision **per purpose**; for `coach` it is `User.ai_consent_revision`. It exists before the first choice (an account that was never asked has one too), and **every accepted choice of that purpose replaces it** (a choice for the other purpose leaves it alone): a `granted`, a `declined`, and a `declined` that repeats a `declined`. A `granted` is recorded only when its `revision` equals the current one, **compared at the write, in the statement that records the choice** (no read-then-write window): so a `granted` from a screen that was read before any later choice, from this device or another, delayed or replayed, never records anything and never undoes a `declined`.

**What the server accepts.**

| `choice` | Answer |
| --- | --- |
| any | `401`, or `403 app_attest_required`, as on every route (Conventions); a body that is not JSON, or has an unknown field, is `400`; a `choice` other than `granted` or `declined` is `422`, and so is a `purpose` other than `coach` or `meal_photo` (**a `declined` too**; D372) |
| `declined` | **Always `204`** (for either purpose, and for no purpose, which is `coach`; an unknown purpose is `422`, as in the row above): whatever `flags["coach.enabled"]` (or, for `meal_photo`, `flags["nutrition.recognition"]`) says, outside the beta gate (never `invite_required`), without a policy check (any `policy_version` is recorded as sent) and **without a revision check** (a `revision` of any JSON type or length, or none, is accepted and not read; the revision is replaced). Repeating the current choice is `204` too. After a `granted` it is the withdrawal: **the server calls no model for the account from then on** (no request for the account's pending work is sent after this `204`, retries included, and a request already sent before it stores nothing; `docs/COACH.md` → The gates → Bound at dispatch), **and deletes the account's coach notes and the note work still pending** in one transaction (`GET /v1/coach/notes` is `[]`). |
| `granted` | The beta gate first (`403 invite_required`). `404` without a `code` while `flags["coach.enabled"]` is off for the account (nothing recorded). `422` when the account's birth year does not make the user at least 19 in the account's local year (`local year − birth_year ≥ 19`; no birth year fails it too), **or** `policy_version` is not the privacy version in force (`GET /v1/config` → `privacy_policy_version`), **or** the version in force does not name the coach (`model.NamesCoachAI`, empty until the privacy version that names Vertex AI as the route, the data sent and the notes with their retention is published; D367). `409 consent_changed` when `revision` is not the account's current `ai_consent_revision` at the write (another choice was accepted after the screen read it; D319's rule, D367): nothing is recorded; read `GET /v1/me` and let the user answer again. The app still sends a `granted` only as the direct answer to the screen, once, never queued and never retried on its own (a retry would carry a spent revision and get `409`). Otherwise `204`, `User.ai_consent` is `{choice: "granted", …}` at once, and `ai_consent_revision` is a new one. |

The two rows are the `coach` purpose's (the default). **The purpose `meal_photo` differs in these ways (D372):**

- **`granted`** follows the same order and age rule with the purpose's own values. It returns `404` without a `code`
  if `flags["nutrition.recognition"]` is disabled or the account is outside the alpha allow-list. It returns
  `422` with `invalid AI consent grant` if the version in force has no entry in `mealPhotoAIPolicies` or the entry
  names a different route. **The map's first entry is privacy 2026-12-08 with the direct Anthropic route** (D389;
  published on the owner's decision, the lawyer's review follows), so no `granted` for `meal_photo` is accepted by a
  server before that version is in force, nor for a configured `vertex` route (D372, D384, D386).
  It returns `409 consent_changed` when `revision` is stale at the write. Otherwise it returns `204` and
  updates `ai_consents.meal_photo` to a `granted` choice with a new `revision`. The update applies to `meal_photo` alone.
- **`declined`:** a withdrawal after a `granted`. **The server makes no photo call for the account from then on** (the gateway checks the choice again at dispatch, D368's bound-at-dispatch rule) **and deletes every recognition draft of the account in the same transaction** (`GET /v1/nutrition/recognition/{id}` is then `404`). **A photo request already in flight stores nothing:** the draft is stored only under the account's lock and only while the request's admission row and both admitting grants (the `meal_photo` AI grant and the health-data grant) are still current; otherwise nothing is stored, the call still counts against the quota, and that request is answered `403 ai_consent_required` (`403 consent_required` for the health-data grant). **The photo request names the revision it was taken under** (`NutritionRecognitionImagePost.ai_consent_revision`, the `meal_photo` revision the app read): every choice for this purpose replaces it, so a request from before a withdrawal and a new grant answers `409 consent_changed` and sends nothing. The coach's notes and the coach choice are untouched, and a `declined` for `coach` leaves the photo choice and the drafts untouched.
- **A withdrawal of the health-data consent** (`DELETE /v1/me/consent`) also deletes every recognition draft (and a request in flight stores nothing, as above), and leaves **both** AI choices as they were (as it leaves `ai_consent`, D367), **but replaces `ai_consents.meal_photo.revision`** (Codex r1 on #334, H2; the `choice` stays, `ai_consent_revision` and `ai_consents.coach` do not change; **a grant of the health-data consent replaces it too**): a photo request carries the revision it was taken under, so one from before the withdrawal can never be admitted again, and a `granted` screen for `meal_photo` that was read before it gets `409 consent_changed` and reads `GET /v1/me` again, as after any other choice.
- **An account merge** (the operator's `POST /v1/admin/users/{id}/merge-into/{to}`; never the app) keeps the target account's choice per purpose and drops the source's choices and drafts: nothing the source granted carries over, and no draft moves.

A meal photo grant under a privacy version for a different provider returns `422`.

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "request_id": "00000000-0000-7000-8000-000000000417" }
```

A `granted` counts **for a feature** only while its `policy_version` is one the server lists as naming that feature (`model.NamesCoachAI`, per feature: the daily note first; the weekly review, Ask and meal recognition each need a version that names them, D367): a later privacy version that changes the coach's processing takes the older versions out, the note's `plus.unavailable_reason` becomes `ai_consent_required` and the app asks again. The AI choice neither replaces the health-data consent nor RYFT Plus, and neither of them grants it: each is a gate of its own (`docs/COACH.md` → The gates).

`User.ai_consent` after a choice (the one `model.AIConsent`, as `GET /v1/me` serves it):

<!-- type: model.AIConsent -->
```json
{ "choice": "granted", "policy_version": "2027-01-15", "decided_at": "2027-01-18T07:12:30Z" }
```

**The date and the version above are examples**: the privacy version that names the coach is not published, so no `granted` is accepted by any server today.

**`User.ai_consents` (D372).** One `AIConsentPurposeState` per purpose: `choice`, `policy_version`, `decided_at` (`null` while the purpose was never asked) and `revision` (always a string). A `granted` for `meal_photo` as `GET /v1/me` serves it afterwards (the revision is the one **after** the choice, and differs from the one the `granted` carried):

<!-- type: model.AIConsentPurposeState -->
```json
{ "choice": "granted", "policy_version": "2027-01-15", "decided_at": "2027-01-18T07:30:02Z", "revision": "Rm5xH8cL1vB6" }
```

A purpose that was never asked, with the revision a first `granted` must carry:

<!-- type: model.AIConsentPurposeState -->
```json
{ "choice": null, "policy_version": null, "decided_at": null, "revision": "Kd82nQp4WxT7" }
```

The map in `GET /v1/me` in D2, with a meal photo choice the user has yet to make:

<!-- type: model.User shape -->
```json
{ …, "ai_consent": null, "ai_consent_revision": null,
  "ai_consents": { "meal_photo": { "choice": null, "policy_version": null, "decided_at": null, "revision": "Kd82nQp4WxT7" } }, … }
```

Every server before the implementing change serves `"ai_consents": null` (the key is there, the value is `null`; `GET /v1/me`'s first example), which the app reads as "no per-purpose state": it keeps using `ai_consent` and `ai_consent_revision` for the coach and offers no `meal_photo` choice.

**What the app does.**

- **Read `GET /v1/me` when the screen opens** (the ask and Profile → Privacy alike) and send its `ai_consent_revision` with a `granted`; never a revision kept from an earlier screen. On `409 consent_changed` read `GET /v1/me` again and show the choice as it now is. Without an `ai_consent_revision` (`null` or absent: a server before C2) offer no `granted`.
- Ask only when the brief's `plus.unavailable_reason` is `ai_consent_required` (the note is open to the account under the feature map, the user is old enough and has the health-data consent; `User.ai_consent` is then `null`, a `declined`, or a `granted` to a version that no longer names the coach) **and** `User.ai_consent` is not a `declined`: the user who declined has answered, and changes the answer in Profile → Privacy. Never at sign-up, never in the same sheet as the health-data consent, and never as a condition of anything else: **RYFT Plus never depends on it**, and the Plus introduction says that the note needs a separate AI choice (Art. 7(4)), so nobody buys Plus without knowing.
- Show **two buttons of the same style, size and order weight, none preselected**, with no default and no timer. The text says what is sent (the brief's numbers and the last weeks' codes, never anything the user typed), to whom (Anthropic's model Claude, called through Google Cloud's Vertex AI on its EU endpoint; the details are the privacy text's), what is stored (the notes, 90 days; D366, the owner's decision of 2026-12-04; word it as the published privacy text does) and that the answer can be changed at any time in Profile → Privacy. Nothing else in the app changes with the answer, and the brief is complete without the note.
- A `declined` is recorded too (`POST` with `declined`), so no device asks again; the choice is changed in Profile → Privacy, where both buttons stay available. Offer the export of the notes (`GET /v1/coach/notes`) before a `declined` that follows a `granted`.
- `404` without a `code` to a `granted`: the coach is off for the account; show nothing and drop the choice. `422`: the privacy version in force does not name the coach yet; show nothing, do not loop, and re-read `GET /v1/config`.
- **The purpose `meal_photo` (D372).** Send `purpose` `meal_photo` only for the photo log's own screen, with `ai_consents.meal_photo.revision` as the screen read it (offer no `granted` without one). **Ask the first time the user opens the photo log** while it is otherwise available (the flag, the diary, the feature map, the age), **never at sign-up and never bundled with the coach's ask**: its own screen, **two buttons of equal weight, none preselected**, no default and no timer. The text says what is sent (the photo and the language), to whom (Anthropic (USA), its model Claude, called directly through Anthropic's API, D384; the details are the privacy text's), that the photo is not kept and that the draft's text lives 24 hours. Ask only when `ai_consents.meal_photo.choice` is not a `declined` (the user who declined changes the answer in Profile → Privacy) and, after a `403 ai_consent_required`, only when the photo log is otherwise open. A `declined` is recorded too, so no device asks again. After a `granted` read `GET /v1/me` again: a photo is taken or chosen **after** that read, and its request carries that `ai_consents.meal_photo.revision` as `ai_consent_revision`.
- **Profile → Privacy shows each purpose whose `choice` is not `null`**, whatever the flags or RYFT Plus say (a user who said yes can always say no): the coach from `ai_consent` or `ai_consents.coach`, the photo meal from `ai_consents.meal_photo`, each with both buttons. Offer the export of the notes before a `coach` withdrawal as above; a `meal_photo` withdrawal deletes the drafts (a suggestion of at most 24 hours, nothing to export).
- `404` without a `code` to a `granted` for `meal_photo`: the photo log is off for the account; show nothing and drop the choice. `422`: the privacy version in force does not name meal photos yet (**until the privacy text is published, this is the answer of every server**); show nothing, do not loop.

### `POST /v1/me/invite` — redeem an invite code

`{"code": "RYFT-7K3M-QX9P"}` → `204`, and `User.beta_access` becomes `true`. Case,
spaces and dashes do not matter. `422 "invalid or used code"` for an unknown, expired or
used-up code (one message for all three), and, since 2026-11-05, for a **revoked** code and for a code
**bound to an email address** that is not the account's confirmed email, and for a code this account has **already
redeemed** (an account whose access the operator removed cannot redeem the same multi-use code again): one message
and one status for every refusal, so the answer reveals nothing about a code. At most 5 attempts per user and hour (`429`).
An account that already has access gets `204` without using the code. Only for a bound code, `503` with
`Retry-After: 5` (and no `code`) when the account's email cannot be checked right now: send the same request
again. The request and the app's handling do not change (Admin routes → Invites for a person has the rules).

### `GET` · `PUT` · `DELETE /v1/me/status` — the status switch (D332, served behind the flag)

One status per account: `normal`, `sick`, `injured`, `travelling` or `on_break` ("on a break"), with an optional end
date. Anything but normal hides the strain target (`DailyScore.strain_target` is `null`), marks the days in Trends
(`Trend.status_periods`) and on the day (`DailyScore.athlete_status`). **`sick` is the Nutrition sick mode:** there
is no second switch; while the briefing's day is `sick`, the coaching plan is protective (`CoachingBriefing` below). A status
says something about the user's health, so storing one needs consent to a privacy version that names it.

**Served** behind the flag `today.recommendation` (`GET /v1/config`), enabled at 0 %. While the flag is off for the
account, `PUT` with a status other than `normal` answers `404` without a `code` (hide the switch; drop nothing local);
`GET`, `PUT` with `normal` and `DELETE` keep working, so a stored status can always be seen and removed. `GET` and
`DELETE` are also outside the beta gate (never `invite_required`), like the Nutrition export; `PUT` is not. A server
older than the implementation answers every route here `404` without a `code` (an unknown route).

**Stored periods count only while both hold:** the flag is on for the account **and** its current consent is to a
policy version that names the status. Otherwise (the flag off, consent withdrawn, or consent to a version that does
not name it) they count nowhere: `DailyScore.athlete_status` is `null`, the strain target is not hidden for them,
`Trend.status_periods` is `[]` and the coaching plan ignores `sick`. `GET /v1/me/status` still lists them, and
`PUT normal` and `DELETE` still remove them.

The status is kept as **periods**: `from` and `until` are local days (`users.tz`), both inclusive; `until: null`
means "until I change it". A period whose `until` has passed ends by itself: the next day is normal, with no request.

<!-- type: model.StatusState -->
```json
{ "status": "sick",
  "current": { "status": "sick", "from": "2026-11-29", "until": "2026-12-03", "updated_at": "2026-11-29T07:42:10Z" },
  "periods": [
    { "status": "sick", "from": "2026-11-29", "until": "2026-12-03", "updated_at": "2026-11-29T07:42:10Z" },
    { "status": "travelling", "from": "2026-11-10", "until": "2026-11-14", "updated_at": "2026-11-09T18:03:55Z" } ] }
```

`StatusState`:

| Field | Type | Notes |
| --- | --- | --- |
| `status` | string | Today's status (the user's local today): `normal` when no period covers today. **Open** in responses: show an unknown value like `on_break`. |
| `current` | `StatusPeriod?` | The period that covers today; `null` when `status` is `normal`. |
| `periods` | `[StatusPeriod]` | **Every** stored period, newest `from` first (nothing stored is left out: it is the user's own health data). Periods never overlap. |

`StatusPeriod`: `status` (string, never `normal`), `from` (`YYYY-MM-DD`), `until` (`YYYY-MM-DD`?, `null` = open),
`updated_at` (timestamp: the last write that created or changed this period; a neighbour a write shortened or moved
gets the time of that write).

**`PUT /v1/me/status`** with `StatusPut` → `200 StatusState`:

<!-- type: model.StatusPut -->
```json
{ "status": "sick", "from": "2026-11-29", "until": "2026-12-03" }
```

| Field | Type | Notes |
| --- | --- | --- |
| `status` | string | Required: `normal`, `sick`, `injured`, `travelling`, `on_break` (**closed** on input; another value is `422`). |
| `from` | string? | `YYYY-MM-DD`; absent or `null` = today. Never after today (`422`). For a status other than `normal`, at most 30 days back (`422`); for `normal`, any earlier day (removing has no limit). |
| `until` | string? | `YYYY-MM-DD`; absent or `null` = open. Not before `from` and not after today + 180 days, else `422`. |

**The write paints `[from, until]`** (an open `until`: every day from `from` on) with the status; `normal` paints
"no status". Whatever was stored on those days is replaced: a period that started earlier ends the day before `from`;
one that lies inside the range is removed; one that runs past `until` starts the day after it, unless it has the
same status: then `until` ends it (nothing of it is left after `until`). A period of the same status that ends on
the day before `from` or covers it is joined with the painted one (it keeps its earlier start). So:

- `PUT {"status":"sick"}`: sick from today, open; whatever covered today and later is replaced.
- `PUT {"status":"sick","until":"2026-12-03"}` while sick since 2026-11-28 with no end: one period, sick
  2026-11-28 to 2026-12-03 (this is how an end date is set on a running status).
- `PUT {"status":"normal"}`: no status from today on: the period that covers today ends yesterday (one that started
  today is removed) and every later one is removed; past days keep theirs.
- `PUT {"status":"normal","from":"2026-11-10","until":"2026-11-14"}`: removes the status of those five days only
  (a wrong past entry), whatever the flag.

The same body twice leaves the same periods (only `updated_at` moves): retrying is safe. Checks, in this order:

1. `400` on a malformed body or date; `422` as in the table.
2. `404` without a `code` for a status other than `normal` while the flag is off (above).
3. `403 consent_required` for a status other than `normal` unless the account's consent is to a privacy policy
   version that names the status (none does yet: a later version will, 2026-12-01 does not; D332, D337). The check ignores
   `CONSENT_ENFORCE` (`warn` and `off` act as `on`, as for `sex` and `weight_kg`) and is repeated inside the write,
   so a consent withdrawn in between refuses it. `normal` is never refused for consent: removing a status needs no
   consent, as clearing `sex` (D316).

**`DELETE /v1/me/status`** → `204`: removes every stored period (today becomes normal, the marks in Trends go). It
is idempotent and works whatever the flag. Account deletion erases the periods. An account merge moves them only
when the target account's consent names the status (else they are dropped, as the target never agreed to store
them), and the target's own periods win where they overlap: a moved period that overlaps one of the target's is
dropped whole. `GET` and `DELETE` are outside the beta gate. The app's data export takes them from `GET`.

### `GET /v1/me/sync` — what the server has, and what it is doing with it

<!-- type: model.SyncStatus -->
```json
{ "gate": null, "last_sync_at": "2026-10-21T06:58:12Z", "last_sync_device": "iPhone",
  "latest": { "hr": "2026-10-21T06:55:00Z", "hrv": "2026-10-21T04:10:00Z", "sleep": "2026-10-21T06:41:00Z",
              "steps": "2026-10-21T06:50:00Z", "workout": "2026-10-20T18:45:00Z" },
  "today": { "day": "2026-10-21", "state": "pending", "scored_at": null, "model_version": "2026.10.1" },
  "pending_days": ["2026-10-21"], "expected_within_sec": 20, "resync_requested_at": null,
  "freshness": "scores_pending", "scores_pending_since": "2026-10-21T06:58:12Z",
  "sources": [ { "source": "healthkit", "last_sync_at": "2026-10-21T06:58:12Z", "status": "ok", "reason": null } ] }
```

| Field | Type | Notes |
| --- | --- | --- |
| `gate` | string? | `invite_required` or `consent_required` when a gate stands between this account and its scores, **also while that gate is in `warn` mode** (Errors): prompt for it. `null` when nothing does. The beta gate is checked first. |
| `last_sync_at` | timestamp? | The newest accepted sync of any of the account's devices; `null` before the first. |
| `last_sync_device` | string? | That device's name. |
| `latest` | object | The newest record per kind (the `UserSource` kinds that ever arrived: `energy`, `hr`, `hrv`, `resp`, `sleep`, `spo2`, `steps`, `workout`), as timestamps. Missing keys: never arrived. |
| `today.day` | day | Today in the user's timezone. |
| `today.state` | string | `scored`, `pending`, `waiting_for_sleep`, `stale`, as `DailyScore.scoring_state`. |
| `today.scored_at` | timestamp? | When today was last scored; `null` before. |
| `today.model_version` | string | The current scoring model (`GET /v1/model`). |
| `pending_days` | `[day]` | Days a sync or a training import queued that scoring has not finished yet, oldest first. |
| `expected_within_sec` | int | As in `SyncResponse.scoring`: when to look again (or wait for the silent refresh push). |
| `resync_requested_at` | timestamp? | Set by the operator when the server is missing data (`scripts/user.sh --resync-hint`): if it is newer than the app's last full re-sync, run one (re-read the HealthKit window without anchors). `null` otherwise. |
| `sources`, `freshness`, `scores_pending_since` | | D297, D301: **The sync button** below. |

Cheap to call (cached 10 s per user). After a sync, poll it every `expected_within_sec`
until `pending_days` is empty, or wait for the silent refresh push (Push).

#### The sync button: `sources`, `freshness`, `scores_pending_since` (D297, D301)

The home screen's sync button (syncing, up to date, stale, error; a long press lists each source's last
sync) reads this route. It gains three fields, additively. The server serves all three, always. An older
server (a build from before 2026-11-27) leaves them **absent**: decode all three as optional, and read an
absent `freshness` as `scores_pending` when `pending_days` holds a day of the last 30, else `current` (an
older server's approximation of the rule below).

| Field | Type | Notes |
| --- | --- | --- |
| `sources` | `[SyncSource]` | One entry per way data reaches RYFT, `healthkit` first, then the direct connections by `source`. Never `null`. |
| `freshness` | string | `current` or `scores_pending`, a **closed** enum. `scores_pending`: the server holds data that today's scores and readiness do not include yet. That is: `pending_days` holds today or yesterday (local), or a day of the last 30 that was queued in the last 10 minutes (scoring a past day rescores the days after it, today included); **or** a `sources` entry is `pending`. `current` otherwise. An older pending day (a long recompute, a stuck day) stays in `pending_days` but does not hold the button. |
| `scores_pending_since` | timestamp? | While `scores_pending`: when the earliest of that waiting work was queued or received. A day queued again (another sync of it) restarts its time. `null` while `current`. |

How long the work takes: a sync's or a connection's days are scored in seconds (`expected_within_sec`).
**Not tracked:** for accounts with Nutrition-to-Recovery, the morning N2R baseline, and the coaching briefing
built on it, follow the scores within one 15-minute pass. The coaching pilot's partner deliveries
(Training-to-Nutrition coaching) are processed by the same pass. `freshness` does not wait for these. In
the pilot, the briefing can lag the green button by up to 15 minutes. Reload it at the next foreground or
silent push, as today.

`SyncSource`:

| Field | Type | Notes |
| --- | --- | --- |
| `source` | string | `healthkit`, or a provider id of Connections (`garmin`, later `suunto`): an **open** set, ignore an id this build has no copy for. |
| `last_sync_at` | timestamp? | `healthkit`: the newest accepted `POST /v1/sync` of any of the account's devices, the same time as `last_sync_at` above. A provider: when RYFT last stored a record from it (`Connection.last_data_at`). `null`: nothing yet. |
| `status` | string | `ok`, `pending`, `error`, a **closed** enum (below). |
| `reason` | string? | Why, with `error`: an **open** set, `null` otherwise. Today `needs_reauth` (a provider), `consent_required` and `invite_required` (`healthkit`). Show a generic error for a reason you don't know. |

| `status` | `healthkit` | A provider |
| --- | --- | --- |
| `ok` | The server accepts this account's syncs. | `connected`, and nothing it delivered is still waiting to be stored. |
| `pending` | Never sent: an upload in flight is the app's own state. | `connected` or `needs_reauth`, and a delivery has arrived that ingest has not stored yet (usually seconds). |
| `error` | A gate refuses this account's syncs (`gate` is set **and** enforced; in `warn` mode syncs pass and the status stays `ok`). `reason` is the gate's `code`. | `needs_reauth`: the provider's grant needs renewing (Connections → Statuses). `reason: "needs_reauth"`. |

**Which sources are listed.** `healthkit` always, also before the first sync (`last_sync_at: null`,
`status: "ok"`). A provider when all three hold: the account has a connection to it that is `connected` or
`needs_reauth`, this server serves the provider, and its flag `connect.<provider>` is on for the account. So
until Connections is served and its flag is on for the account, Garmin and Suunto are **absent**, never an
`error`. A `revoked` connection is absent too: the Connect screen says it was removed. The coaching pilot's
partner links (Training-to-Nutrition coaching) are not listed as sources.

**What the app shows** (the server reports times and work in progress, never a colour; the 30-minute rule
is the app's):

1. **Syncing** while the app's own `POST /v1/sync` is in flight.
2. **Error** when the app's last upload failed and has not succeeded since, or any entry of `sources` is
   `error` (the long press names it, with Reconnect for `needs_reauth`).
3. **Syncing** while `freshness` is `scores_pending` and `scores_pending_since` is less than 3 minutes old.
4. **Up to date** when `freshness` is `current`, no sync of the app is still waiting for its scores (After
   a sync, below), and the newer of the app's last successful upload and `last_sync_at` is less than
   30 minutes old.
5. **Stale** otherwise: 30 minutes or more since the last sync, no sync yet, or scores still pending after
   3 minutes (long press: "Scores are still being calculated"; the data itself is stored).

The button's age is Apple Health's: that is what a tap syncs. A provider delivers on its own schedule, so
its `last_sync_at` appears in the long press and counts for the button only through `pending` and `error`.

**After a sync** (a `POST /v1/sync` with a non-empty `scoring.queued_days`): treat the scores as pending
at once, from the response, without waiting for this route. Its first call comes no sooner than
`max(expected_within_sec, 10)` seconds after the sync's `200` (its answer is cached for 10 s and could
otherwise predate the sync). Then call it again at the same interval while `freshness` is `scores_pending`,
for at most 3 minutes after the sync. Then stop polling. Call it once more at the next foreground or the
next silent refresh push (Push): on the push, reload today, then call this route once, at least 10 s after
the push. The push comes at most once per 5 minutes per account, so it cannot replace the polling. When
`freshness` is `current` and the call came at least 10 s after the sync's `200`, the sync's wait is over:
reload today (`GET /v1/days/{today}`) and, in the coaching pilot, `GET /v1/coaching/daily-briefing`, and only
then turn the button green. `POST /v1/sync` does not wait for scoring and does not change (D297): scoring
runs after it, in another service.

`freshness` can say `current` too early only in a rare race: a scoring run that started while a connection's
delivery was being stored marks the day done, and the run the delivery starts updates the score seconds
later. The silent refresh push follows that run.

Fresh: synced a minute ago, everything scored (a Garmin connection last delivered at 05:02):

<!-- type: model.SyncStatus -->
```json
{ "gate": null, "last_sync_at": "2026-11-27T06:58:12Z", "last_sync_device": "iPhone",
  "latest": { "hr": "2026-11-27T06:55:00Z", "hrv": "2026-11-27T05:02:00Z", "sleep": "2026-11-27T06:41:00Z" },
  "today": { "day": "2026-11-27", "state": "scored", "scored_at": "2026-11-27T06:58:31Z", "model_version": "2026.10.3" },
  "pending_days": [], "expected_within_sec": 20, "resync_requested_at": null,
  "freshness": "current", "scores_pending_since": null,
  "sources": [ { "source": "healthkit", "last_sync_at": "2026-11-27T06:58:12Z", "status": "ok", "reason": null },
               { "source": "garmin", "last_sync_at": "2026-11-27T05:02:11Z", "status": "ok", "reason": null } ] }
```

Scores pending: the sync's day is queued, and a Garmin delivery is still being stored:

<!-- type: model.SyncStatus -->
```json
{ "gate": null, "last_sync_at": "2026-11-27T06:58:12Z", "last_sync_device": "iPhone",
  "latest": { "hr": "2026-11-27T06:55:00Z", "hrv": "2026-11-26T05:01:40Z", "sleep": "2026-11-27T06:41:00Z" },
  "today": { "day": "2026-11-27", "state": "pending", "scored_at": null, "model_version": "2026.10.3" },
  "pending_days": ["2026-11-27"], "expected_within_sec": 20, "resync_requested_at": null,
  "freshness": "scores_pending", "scores_pending_since": "2026-11-27T06:58:12Z",
  "sources": [ { "source": "healthkit", "last_sync_at": "2026-11-27T06:58:12Z", "status": "ok", "reason": null },
               { "source": "garmin", "last_sync_at": "2026-11-26T05:03:02Z", "status": "pending", "reason": null } ] }
```

Stale (at 15:20Z, the last sync at 09:10Z; scored, nothing pending; no connection, so only `healthkit`):
the app shows stale from the age alone.

<!-- type: model.SyncStatus -->
```json
{ "gate": null, "last_sync_at": "2026-11-27T09:10:44Z", "last_sync_device": "iPhone",
  "latest": { "hr": "2026-11-27T09:08:00Z", "sleep": "2026-11-27T06:41:00Z", "steps": "2026-11-27T09:05:00Z" },
  "today": { "day": "2026-11-27", "state": "scored", "scored_at": "2026-11-27T09:11:02Z", "model_version": "2026.10.3" },
  "pending_days": [], "expected_within_sec": 20, "resync_requested_at": null,
  "freshness": "current", "scores_pending_since": null,
  "sources": [ { "source": "healthkit", "last_sync_at": "2026-11-27T09:10:44Z", "status": "ok", "reason": null } ] }
```

A provider error: Garmin's grant needs renewing (Apple Health is fine, the scores are current):

<!-- type: model.SyncStatus -->
```json
{ "gate": null, "last_sync_at": "2026-11-27T06:58:12Z", "last_sync_device": "iPhone",
  "latest": { "hr": "2026-11-27T06:55:00Z", "hrv": "2026-11-24T05:02:00Z", "sleep": "2026-11-27T06:41:00Z" },
  "today": { "day": "2026-11-27", "state": "scored", "scored_at": "2026-11-27T06:58:31Z", "model_version": "2026.10.3" },
  "pending_days": [], "expected_within_sec": 20, "resync_requested_at": null,
  "freshness": "current", "scores_pending_since": null,
  "sources": [ { "source": "healthkit", "last_sync_at": "2026-11-27T06:58:12Z", "status": "ok", "reason": null },
               { "source": "garmin", "last_sync_at": "2026-11-24T05:02:11Z", "status": "error", "reason": "needs_reauth" } ] }
```

### `GET /v1/model` — the scoring model and what changed

<!-- type: model.ModelInfo -->
```json
{ "current": "2026.10.1",
  "changelog": [ { "version": "2026.10.1", "date": "2026-10-20",
                   "summary": "The model at the start of the beta: …",
                   "summary_en": "The model at the start of the beta: …",
                   "summary_de": "Das Modell zum Start der Beta: …",
                   "affects": ["readiness", "recovery", "strain", "sleep", "sleep_quality"] } ] }
```

Newest first. `summary` follows `Accept-Language`. `affects` names trend metrics
(`GET /v1/trends`); it is always an array, never `null` or absent, and **may be empty** (a change that moves no score metric, e.g. 2026.10.3, which changes workout handling only), so do not assume a non-empty list. Scores with an older `model_version` move when they are rescored;
the app can say "recalculated with model 2026.11.1" and show the entry.

### `POST /v1/feedback` — report a problem

<!-- type: model.FeedbackPost -->
```json
{ "message": "Recovery 41 after a great night?", "category": "data",
  "app_version": "0.9.0", "build": "41", "device_model": "iPhone17,1", "os_version": "iOS 26.1",
  "request_ids": ["01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c"],
  "diagnostics": { "last_sync": "2026-10-20T06:58:00Z", "healthkit_types": 9 } }
```

`message` 1–4000 characters; `category` `bug`, `idea`, `data` or `other` (default);
`app_version`, `build`, `device_model`, `os_version` strings up to 64 characters;
`request_ids` up to 20 (each up to 64); `diagnostics` any JSON object up to 32 KiB,
stored as decoded (numbers as double precision; Errors → NUL). `204`. At most 10 per user and day (`429`). Deleted with the account. Do not put health
values into `message` or `diagnostics` that the user did not write themselves.

### `GET /v1/days?from=YYYY-MM-DD&to=YYYY-MM-DD` — daily scores

Both parameters optional; default is the 30 days ending today (local). Returns the
scored days in `[from, to]`, oldest first; days that were never scored are absent.
`400` on a malformed date, `422` when `from > to`.

<!-- type: model.DailyScore shape -->
```json
{ "day": "2026-10-18", "readiness": 84, "state": "balanced", "recovery": 82, "strain": 12.4,
  "steps": 9412, "active_kcal": 612, "strength_min": 59, "volume_kg": 7420, "sleep_performance": 87, "sleep_need_min": 538, "sleep_actual_min": 468, "sleep_debt_min": 137,
  "sleep_need_base_min": 460, "sleep_need_strain_min": 37, "sleep_need_debt_min": 41, "sleep_need_nap_min": 0, "nap_min": 25,
  "sleep_quality": 91, "sleep_consistency": 81,
  "hrv_ms": 58.2, "rhr": 48.9, "resp_rate": 14.6, "spo2": 96.4,
  "hrv_baseline_ms": 53.1, "rhr_baseline": 50.2, "baseline_days": 30, "baseline_hrv_days": 30, "baseline_rhr_days": 30,
  "calibrating": false, "calibrating_reason": null,
  "coverage": { "sleep_hr_minutes": 400, "hrv_readings": 5, "sleep_source": "Garmin Connect",
                "hr_source_hours": { "Garmin Connect": 14, "Apple Watch": 9 }, "night_complete": true, "status": "final",
                "sleep_origin": "healthkit", "hrv_metric": "sdnn" },
  "details": { … }, "computed_at": "2026-10-18T07:15:02.123456Z" }
```

A night recorded only as time in bed still reports Sleep: estimated asleep minutes (90 % of the time in bed,
`sleep_estimated: true`), performance and quality, plus sleep need and debt. The estimated performance does not enter
Recovery or Readiness. Recovery uses the available HRV, resting heart rate and respiratory rate. Without any of them,
Recovery and Readiness are both `null`. With a Recovery, Readiness equals it less the same overreach penalty as on any
day (the `readiness` row), with no sleep-performance term.

<!-- type: model.DailyScore shape -->
```json
{ "day": "2026-12-02", "sleep_estimated": true, "sleep_actual_min": 427, "sleep_performance": 89,
  "sleep_need_min": 480, "sleep_debt_min": 0, "sleep_quality": 89, "recovery": null, "readiness": null,
  "state": "calibrating" }
```

`DailyScore`:

| Field | Type | Notes |
| --- | --- | --- |
| `day` | string | `YYYY-MM-DD` |
| `readiness` | int? | 1–100. Today's headline: `round(0.6·recovery + 0.4·sleep_performance)` minus up to 10 points when yesterday's strain was > 14 on a recovery < 50. `null` when there is no recovery. |
| `state` | string | `balanced` (readiness ≥ 67), `strained` (34–66), `depleted` (< 34), `calibrating` (fewer than 7 nights of baseline, or no readiness). |
| `recovery` | int? | 1–100. ≥ 67 green, 34–66 yellow, < 34 red. |
| `strain` | number? | 0–21, one decimal: heart-rate load plus the muscular load of completed strength sessions (`SCORING.md` → Strength). `null` when there was neither heart-rate data nor such a session that day. The heart-rate load uses the midpoint coefficients (0.75 / 1.795) whatever `sex` says: the profile `sex` counts only under a privacy-policy version that names sex for Strain, and no version does today (D343). When a later version names that use, the sex counts for accounts whose current consent is to such a version, after a rescore. Then a change of `sex` (or of that consent) re-scores nothing by itself: the app sends `POST /v1/recompute`, as after a max-HR change (`PATCH /v1/me`). |
| `steps` | int? | Steps that day (local day), counting each hour from one device only (`SCORING.md`). `null` when no step samples arrived; days scored before this field existed stay `null` until rescored. |
| `active_kcal` | int? | Active energy that day in whole kcal, de-duplicated the same way. `null` without samples. |
| `strength_min` | int? | Minutes of the completed strength sessions started that day. `null` without one. |
| `volume_kg` | number? | Their volume, Σ reps × kg of working sets. `null` without a session. |
| `sleep_performance` | int? | 0–100, actual / need. |
| `sleep_need_min` | int? | Minutes: `sleep_need_base_min + sleep_need_strain_min + sleep_need_debt_min − sleep_need_nap_min`. |
| `sleep_need_base_min` | int? | The baseline the need started from (`User.sleep_base_min` when scored). |
| `sleep_need_strain_min` | int? | Top-up for yesterday's strain: 3 min per strain point, at most 60. |
| `sleep_need_debt_min` | int? | Top-up for sleep debt: 30 % of `sleep_debt_min`, at most 60. |
| `sleep_need_nap_min` | int? | Nap credit: yesterday's `nap_min`, which lowers last night's need. |
| `nap_min` | int? | Naps that day: sleep ending 10:00–20:00 local that is not part of the night, each nap ≥ 20 min, the sum capped at 90. It lowers the **following** night's need (the next day's `sleep_need_nap_min`). `0` when there was none; `null` for days scored before this field existed. |
| `sleep_quality` | int? | 0–100, the night's quality (`DayDetail.sleep.quality`, `SCORING.md` → Sleep): `0.6·performance + 0.2·efficiency + 0.2·restorative`. `null` without a night. |
| `sleep_consistency` | int? | 0–100: how regular bedtime and wake time were over the last 7 nights, `100 − 0.5·(σ bedtime + σ wake time)` in minutes. Needs 5 nights with data, else `null`. |
| `sleep_actual_min` | int? | Minutes asleep last night. |
| `sleep_estimated` | bool? | `true` when `sleep_actual_min` is estimated from time in bed alone (90 % of it). **Omitted otherwise, never `false` and never `null`**: read an absent key as a measured night (or no night). Also absent on rows scored before model 2026.12.3 until they are rescored. |
| `sleep_debt_min` | int? | Decayed shortfall of the 7 calendar nights before last night. A night without data contributes 0. |
| `hrv_ms` | number? | Overnight mean SDNN, ms; RMSSD instead on a day whose `coverage.hrv_metric` is `rmssd` (Connections, from the platform PR `connect/scoring`). Never compare values of different metrics. |
| `rhr` | number? | Resting HR, bpm: the latest positive reading of the day, or the previous day's value when the day has none (then `details.rhr_carried` is `true`). |
| `resp_rate` | number? | Overnight breaths/min. |
| `spo2` | number? | Overnight mean, percent. For overnight source selection, see below. |
| `hrv_baseline_ms` | number? | The 30-day HRV baseline `hrv_ms` was scored against: geometric mean from the 30 calendar days before `day`. In the same metric as `hrv_ms`, from days of that metric only (`coverage.hrv_metric`). |
| `rhr_baseline` | number? | The 30-day resting-HR baseline `rhr` was scored against. |
| `baseline_days` | int | Nights of history behind the baselines (the smaller of HRV and resting-HR days within the 30 calendar days before `day`), 0–30. "Calibrating — N nights to go" is `7 − baseline_days` and holds only when `calibrating_reason` is `short_history`; with `no_hrv` / `no_rhr` waiting does not end it. |
| `calibrating` | bool | `baseline_days < 7` on a scored day; `false` on a day that was never scored (the placeholder of `GET /v1/days/{day}`). |
| `baseline_hrv_days` | int? | N of the HRV baseline: days within the 30 calendar days before `day` that have an overnight HRV (from the platform PR `connect/scoring`: an HRV of the day's metric, `coverage.hrv_metric`), 0-30. `baseline_days = min(baseline_hrv_days, baseline_rhr_days)`. `null` (read it as unknown) on a day that was never scored, on rows scored before this field existed (until rescored), and on a row last written by an older scoring image after a rollback that disagrees with `baseline_days` / `calibrating` (the server serves such a row's fields as unknown). |
| `baseline_rhr_days` | int? | The same for resting HR (days within the 30 calendar days before `day` with a resting HR), 0-30. Same `null` rule. |
| `calibrating_reason` | string? | Why `calibrating` is `true`: `short_history`, `no_hrv` or `no_rhr` (closed enum, rule below). `null` when `calibrating` is `false` and on a day that was never scored. Also `null` on a calibrating row scored before this field existed (until it is rescored) or written by an older scoring image after a rollback: treat that as "unknown", not as a fourth reason. |
| `scoring_state` | string | `scored`, `pending` (data newer than the score: scoring is queued or running), `waiting_for_sleep` (today: no night uploaded yet), `stale` (today: no new data for over 20 h). Past days are `scored` or `pending`. Closed enum, as `SyncStatus.today.state`. |
| `coverage` | `ScoreCoverage?` | What the day's night and heart rate are based on, and whether the night is complete: `status` `provisional` or `final`. `null` on a day that was never scored and on rows scored before 2026-10-31 (until rescored): read `null` as **final, nothing known**. See **Coverage and provisional scores** below. |
| `details` | object | Free-form scoring breakdown. Not part of the typed contract, but these keys stay as they are for clients that already read them: `baseline_days`, `trimp`, `hr_minutes`, `zone_minutes`, `sleep_start`, `sleep_end` (local RFC 3339), `sleep_stages`, `sleep_has_stages`, `recovery`. Prefer the typed fields: `baseline_days`, `DayDetail.strain`, `DayDetail.sleep`. **`heart_zone_minutes` and `hr_minutes_awake` (D334, D336, D339)**, two whole minutes next to `zone_minutes` (which keeps its five zones, unchanged), RYFT Age's basis, **also typed as `DailyScore.heart_zone_minutes` and `DailyScore.hr_minutes_awake` (the next two rows; the same values)**. Absent from `details` exactly when the typed field is `null`: one rule for all four, under the table. **New from model 2026.12.1 (D339): `rhr_carried` and `sleep_in_bed_only`**, booleans present only when `true` and absent otherwise: `rhr_carried` when the row's `rhr` is the previous day's reading (the day had none of its own when it was scored), `sleep_in_bed_only` when the night had no asleep or stage data and `sleep_actual_min` is 90 % of the time in bed. With `sleep_in_bed_only`, and only then, **`sleep_in_bed_union_min`** (int): the night's time in bed with overlapping in-bed records counted once (the summed `in_bed_min` can count a minute twice). RYFT Age reads all three; nothing else changes. |
| `heart_zone_minutes` | int? | D334, D336, D339. Whole minutes, 0 to twice the day's length (2,880; 3,000 on a 25-hour day): a minute with the heart rate at 40–59 % of the heart-rate reserve counts once, at 60 % or more twice (the same resting and maximum heart rate as strain); a recorded workout that has only an average heart rate counts at that average for its whole length, clipped to the day, and **a minute inside such a workout is not counted again from the samples** (D339). RYFT Age's per-day basis, and for a consenting adult a day measure of its own (**not tied to `flags["age.enabled"]`**). **`null`, never `0`, when the rule under the table does not hold**, which includes **a day without any heart rate** (no sample with a reading above 0 followed by a later sample, and no such workout with an average above 0; a 0 or omitted reading is missing, not measured, D339) and a row of a model before 2026.12.1 (a `0` is a real day with heart rate and none in the zones). Also in `details.heart_zone_minutes`. The export carries it. Not `zone_minutes`, `strain.zone_min` or `active_min`. |
| `hr_minutes_awake` | int? | D334, D336, D339. Whole minutes, 0 to the day's length (1,440; 1,500 on a 25-hour day): the minutes with a heart rate outside the day's main night; it tells a watch worn only in bed from a quiet day. Same `null` rule (a day without any heart rate included) and same `details` twin as `heart_zone_minutes`. Not `strain.hr_min`, which counts the whole day's wear. |
| `computed_at` | timestamp | When the row was last scored. |
| `model_version` | string? | The scoring model that computed it (`GET /v1/model`), e.g. `2026.10.1`; `null` for rows scored before versions existed, until they are rescored. A row whose version differs from `GET /v1/model` → `current` will move when it is rescored. |
| `training_load` | `TrainingLoad?` | D304, D308. Cardio and muscular load over the last 7 days against the last 28, with the optimal band. Computed on read for every scored day, including today so far. `null` on the never-scored placeholder of `GET /v1/days/{day}`. See **Training load** below. Not `CoachingBriefing.training_load`. |
| `energy` | `DayEnergy?` | D304, D310. Intake, active and resting energy and the day's net balance (see **Net energy** below). **Assembled on read.** |
| `strain_target` | `StrainTarget?` | D331, served behind the flag. Today's recommended strain range (0–21) from the day's recovery and the training load up to the day before. **Computed on read.** `null` while `flags["today.recommendation"]` is off for the account, without a recovery, on a wearable day calibrating with `short_history` or a null reason, and on a day whose `athlete_status` is not `null`. **Today: strain target, sleep regularity, status** below. |
| `sleep_regularity` | int? | D331, served behind the flag. 0–100: how alike the main sleep windows of the last 8 nights were, compared each night with the night before (an approximation of the Sleep Regularity Index). Needs 4 such pairs. Not `sleep_consistency`. `null` while the flag is off. |
| `social_jetlag_min` | int? | D331, served behind the flag. Minutes between the sleep midpoint of weekend nights (waking on Saturday or Sunday) and that of weekday nights, over the 28 nights ending on `day`. Needs 2 weekend and 5 weekday nights. `null` while the flag is off. |
| `athlete_status` | string? | D332, served behind the flag. The status the user set for `day` (`sick`, `injured`, `travelling`, `on_break`; **open**: show an unknown value like `on_break`), `null` for normal. Set with `PUT /v1/me/status`. `null` while the flag is off or the current consent version does not name the status. Not `state`, `scoring_state` or `coverage.status`. |
| `vo2max` | number? | D304, from the platform PR `days: VO2 max with its 7-day change, heart-rate recovery, active time`. ml/kg/min: the newest `vo2max` reading in the 30 days up to the day's end; `null` without one. **`null` unless the account's current consent is to a privacy policy version that covers the Fitness types** (see `active_min`): without it the server does not read the account's `vo2max` samples for this field. |
| `vo2max_delta_7d` | number? | D304, from the platform PR `days: VO2 max with its 7-day change, heart-rate recovery, active time`. `vo2max` minus the same value as of 7 days earlier; `null` when either is `null`, and **`null` unless a `vo2max` reading lies within the last 7 days up to the day's end** (an older reading alone is not a change). The earlier value is the `vo2max` the same rule gives for the day 7 days earlier, from whichever source it came (a switch to another device's estimate is a change), and both are taken as shown, with one decimal, so the change is exactly the difference of the two values (D311). **Also `null` when the day 7 days earlier has no stored score** (no `daily_scores` row, so the app was never shown a `vo2max` for it), even if a reading lies in its window. **`null` unless the account's current consent is to a privacy policy version that covers the Fitness types** (see below). |
| `hrr_bpm` | number? | D304, from the platform PR `days: VO2 max with its 7-day change, heart-rate recovery, active time`. Heart-rate recovery in bpm: the mean of the day's `heart_rate_recovery` samples (the 1-minute drop after a workout) from 0 to 120 bpm, both inclusive (0 counts), rounded once to one decimal, half away from zero (D349); `null` without one. **`null` unless the account's current consent is to a privacy policy version that covers the Fitness types** (see below). |
| `active_min` | int? | D304, from the platform PR `days: VO2 max with its 7-day change, heart-rate recovery, active time`. Active time in minutes: the union of the day's workout time and the minutes with heart rate in zone 1 or above (50 % of heart-rate reserve or more, as `strain.zone_min`), so overlapping minutes count once. A workout counts on every local day it overlaps, clipped to it (a 23:20–00:40 run counts 40 minutes on each day). `null` without heart rate and without a workout. Also `null` on rows scored before model 2026.11.2, until they are rescored. Not `strain.hr_min`, which is the minutes the watch was worn. **`null` unless the account's current consent is to a privacy policy version that covers the Fitness types**: the versions that let `POST /v1/sync` store `heart_rate_recovery` (2026-11-28 and later ones that name the types). With no consent, after a withdrawal, or with a consent to an earlier version, `vo2max`, `vo2max_delta_7d`, `hrr_bpm` and `active_min` are `null` on both day routes, whatever the consent enforcement mode (D311). |

Overnight SDNN, respiratory rate and SpO₂ each use one source. The source selected for the night's sleep wins
when it has samples of that type. Otherwise the source with the most samples in the overnight window wins,
with ties ordered by source name. Resting heart rate is not a source choice: it is the latest positive reading of
the day or, when the day has none, the previous day's value (`details.rhr_carried: true`, D351).

**The day keys `heart_zone_minutes` and `hr_minutes_awake` for consenting adults (D334, D336, D339).** One rule, for the two typed fields and the two `details` keys alike:

- **Stored** only when the account's grant is to a policy version that names RYFT Age **and** the account has a `birth_year` with `year(day) − birth_year ≥ 19` (the same "certainly 18" rule as RYFT Age: the year-only birth date cannot tell 17 from 18 in the year one turns 18). Rechecked together with the grant when the day is scored. Both keys require a positive sample interval or a counted average-only workout and are read only from model 2026.12.1 or later.
- **Served** only while the account's *current* consent names RYFT Age.
- **Stripped** from the stored rows by a withdrawal (`DELETE /v1/me/consent`) and by the server's sweep for a grant to a version that does not name RYFT Age: the rest of the row stays, and the two fields are `null` from the next read.
- Otherwise `null`, and absent from `details`: an account that never consented to a naming version, a user who is 16 or 17 (or 18 in the year it turns 18), no `birth_year`, a row of an older model, a day without a positive heart-rate sample interval or a counted average-only workout, a day not scored yet, the never-scored placeholder of `GET /v1/days/{day}`. Never `0` for "unknown".
- After a grant to a naming version the earlier days stay `null` until they are scored again: the app sends `POST /v1/recompute` for the last 180 days (**The days it reads** under `GET /v1/age`).
- Not tied to `flags["age.enabled"]`. Additive: an old build ignores the two fields and the two keys.

Example with a carried resting heart rate, an in-bed-only night and no heart-rate intervals or average-only workouts (changed fields only).

<!-- type: model.DailyScore shape -->
```json
{ "model_version": "2026.12.1", "rhr": 70, "sleep_actual_min": 351,
  "details": { "rhr_carried": true, "sleep_in_bed_only": true, "sleep_in_bed_union_min": 390 },
  "heart_zone_minutes": null, "hr_minutes_awake": null }
```

#### `calibrating_reason`

With `H = baseline_hrv_days`, `R = baseline_rhr_days` and `W` = the days with any data within the 30 calendar
days before `day` (the engine's window; a day stored without data, e.g. before the account's first sync, and a
calendar day with no stored score do not count), the engine decides in this order:

1. `min(H, R) >= 7` (`calibrating == false`) gives `null`.
2. If the day brings a signal its window never had (`H == 0` and the day has an HRV, or `R == 0` and the day has a resting HR), `short_history`, for both signals: the source has just appeared.
3. `W >= 7 && H == 0` and the day itself has no HRV (`hrv_ms` is `null`) gives `no_hrv`: the history is long enough, yet not one night in the window, and not this one, has an HRV.
4. `W >= 7 && R == 0` and the day itself has no resting HR (`rhr` is `null`) gives `no_rhr`: likewise for resting HR.
5. Otherwise `short_history`.

So `calibrating_reason` is `null` exactly when `calibrating` is `false` (apart from the legacy and never-scored
`null`s in the table). Decisions: a day-one account has `H = R = 0` too but `W < 7`, so it is `short_history` and
waiting is correct; when both are 0, `no_hrv` wins because HRV is the heavier recovery signal and the app reads
`baseline_rhr_days == 0` for the second gap (no combined value). One to six HRV nights in the window is
`short_history` (sporadic data: more nights do end it), not `no_hrv`. So does the first morning a source arrives, for either signal: `H` and `R` count the days before `day` and are still 0, but the day's own `hrv_ms` (or `rhr`) is there, so it is `short_history`, not `no_hrv` / `no_rhr`. A new watch writes HRV at night and resting HR later in the morning, so without this step the morning would say `no_rhr` until the next sync.

What each reason means for the app (no copy here):

| Reason | Meaning | Does waiting end it? | Counts |
| --- | --- | --- | --- |
| `short_history` | Too little history to tell (fewer than 7 days with data), or a signal present on fewer than 7 days (including the first day one arrives, for either signal). | Yes: `7 - baseline_days` more nights with both. | "N of 7 nights" (`baseline_days`) is meaningful. |
| `no_hrv` | At least 7 days with data, but no overnight HRV in the 30-day window or on the day itself (phone only, or a watch that does not write HRV to Apple Health). | No, not until an HRV source appears. | Do not show "N of 7 nights"; `baseline_hrv_days` is 0. |
| `no_rhr` | At least 7 days with data, but no resting HR in the window or on the day itself. | No, until a resting-HR source appears. | Do not show "N of 7 nights"; `baseline_rhr_days` is 0. |

`recovery` and `readiness` may still be present while calibrating (recovery averages the inputs that exist, here
mostly sleep); `state` stays `calibrating`. Old clients ignore the new fields and keep showing `baseline_days`.
`calibrating_reason` is a closed enum in v1: it gains no values without `/v2`, so it decodes as a Swift enum.

Examples (the changed fields only):

<!-- type: model.DailyScore*8 shape -->
```json
{ "baseline_days": 3,  "baseline_hrv_days": 3,  "baseline_rhr_days": 5,  "calibrating": true,  "calibrating_reason": "short_history" }
{ "baseline_days": 0,  "baseline_hrv_days": 0,  "baseline_rhr_days": 0,  "calibrating": true,  "calibrating_reason": "short_history" }
{ "baseline_days": 0,  "baseline_hrv_days": 0,  "baseline_rhr_days": 24, "calibrating": true,  "calibrating_reason": "no_hrv" }
{ "baseline_days": 0,  "baseline_hrv_days": 0,  "baseline_rhr_days": 24, "calibrating": true,  "calibrating_reason": "short_history" }
{ "baseline_days": 0,  "baseline_hrv_days": 28, "baseline_rhr_days": 0,  "calibrating": true,  "calibrating_reason": "short_history" }
{ "baseline_days": 0,  "baseline_hrv_days": 28, "baseline_rhr_days": 0,  "calibrating": true,  "calibrating_reason": "no_rhr" }
{ "baseline_days": 0,  "baseline_hrv_days": 0,  "baseline_rhr_days": 0,  "calibrating": true,  "calibrating_reason": "no_hrv" }
{ "baseline_days": 12, "baseline_hrv_days": 12, "baseline_rhr_days": 19, "calibrating": false, "calibrating_reason": null }
```

The second is day one (`W = 0`, whatever empty days are stored before it). The third has 24 resting-HR nights and no HRV in the window, and the day has no `hrv_ms`; the fourth is the first morning a watch's HRV arrives (`hrv_ms` present, `H` still 0), hence `short_history`. The fifth is the same for resting HR (`R` = 0, the day has `rhr`); the sixth has `R` = 0 and no `rhr` on the day, hence `no_rhr`. The seventh has 30 days with data, neither signal in the window and neither on the day (`no_hrv` by precedence).

#### Coverage and provisional scores

`DailyScore.coverage` (`ScoreCoverage`) says how much data the numbers rest on:

```json
{ "sleep_hr_minutes": 170, "hrv_readings": 0, "sleep_source": "Garmin Connect",
  "hr_source_hours": { "Garmin Connect": 3 }, "night_complete": false, "status": "provisional",
  "sleep_origin": "healthkit", "hrv_metric": null }
```

| Field | Type | Notes |
| --- | --- | --- |
| `sleep_hr_minutes` | int | Minutes of heart-rate data (de-duplicated, from whichever source won each hour, as `details.hr_minutes`) inside the winning sleep source's window, from its first segment's start to its last segment's end. `0` without a night. |
| `hrv_readings` | int | Number of overnight HRV readings (`hrv_sdnn` samples in the night; from the platform PR `connect/scoring`, samples of the night's metric, `hrv_metric`) behind `hrv_ms`. `0` when `hrv_ms` is `null` for lack of them. |
| `sleep_source` | string? | The `source` (HealthKit name, as `UserSource.name`) whose sleep won the night (the longest, `SCORING.md`). `null` without a night. A direct connection's night: the provider's display name, as its `UserSource.name` (`"Garmin"`). |
| `hr_source_hours` | `{string: int}` | Whole hours of the local day `day` (up to 24, fewer for today so far) for which each source was the one heart-rate source used, keyed by source name. `{}` without heart rate. The keys are source names, so treat them as data (they may contain underscores or spaces), not as field names. |
| `night_complete` | bool | The night is over: **wake evidence** (a sample of any type that starts at least 30 minutes after the winning sleep source's last segment ended, from that same source; for a source that wrote nothing but sleep in the last 7 days, a `steps` sample from any source counts) **or 10:00 local time on `day` has passed** (the ceiling; every earlier day is complete). It reflects the latest computation. |
| `status` | string | `provisional` or `final` (closed enum). `final` once `night_complete` has held, or at the 10:00 ceiling. **Sticky:** once a day is `final` it stays `final`, even if a later sleep segment makes `night_complete` `false` again; its numbers still follow later scorings. So `final` with `night_complete: false` is possible, `provisional` with `night_complete: true` is not. |
| `sleep_origin` | string? | Connections (D257). Where the winning night came from: `healthkit` or `direct` (closed, as `UserSource.origin`). `null` without a night. |
| `hrv_metric` | string? | Connections (D257). The metric of `hrv_ms`, `hrv_baseline_ms` and `baseline_hrv_days`: `sdnn` or `rmssd`, a **closed** enum. It names the metric, not the path: `rmssd` comes from a direct connection today, but a `hrv_rmssd` sample from `POST /v1/sync` counts too, so read the night's path from `sleep_origin` and the sources, not from this. `null` without an HRV. Absent (a row scored before it, or a server before it) with an `hrv_ms`: read it as `sdnn`. |

**`sleep_origin` and `hrv_metric` arrive with `coverage` itself:** the platform PR `connect/scoring` builds
`coverage` (until then the server does not send it, and `null` reads as final, nothing known, as above), with
these two keys in it. Rows scored before stay without them until rescored. The rules behind them (D257, `SCORING.md`):

- **Two HRV metrics, never mixed.** A night's HRV is the overnight mean of one metric. With both, the one with
  more days in the 30-day window wins (a tie: `rmssd`). The baseline is built only from days of the night's
  metric, so `hrv_ms` and `hrv_baseline_ms` are always the same metric, and so are Trends' `hrv` points (Trends).
- **A change of metric recalibrates.** After a switch (SDNN, then RMSSD, or back; today SDNN comes from Apple Health and RMSSD
  from a connection), `baseline_hrv_days` counts the new metric's nights only, so the day is `calibrating` with
  `calibrating_reason` `short_history` until 7 nights of it exist: waiting ends it, as that reason says. No new
  reason.
- **One night, one record.** A direct connection's night beats the same vendor's night from Apple Health
  (`sleep_origin: "direct"`); across vendors the longest night wins, as before. A provider that sends a night
  again (a revised record) replaces it, and `night_complete` follows the provider's own validation of the night
  (there is no wake evidence from a direct source: complete once the provider calls it final, or at the 10:00
  ceiling).

`coverage` is an object that may gain fields (and `hr_source_hours` has open keys): ignore
what you do not know. The score fields stay as they are; a `provisional` day carries a real
score computed from what has arrived, and a rescore of it (as more of the night syncs) changes
the numbers. After the 10:00 ceiling, or once the night is complete, a day is rescored into
`final` by the next scoring (the scoring pass runs every 15 minutes for active users, so by about 10:15 at the latest).

**Floors.** Below a floor, a component is *absent*, never a low score:

| Floor | Rule |
| --- | --- |
| Sleep heart rate | `sleep_hr_minutes` < **120**: Recovery drops the resting-heart-rate input and is renormalised over the inputs it has (as it already does without HRV). The stored `rhr` field, `rhr_baseline`, `baseline_rhr_days` and `calibrating_reason` are **not** changed by this. |
| Sleep | Less than **60** minutes of sleep from the winning source: `sleep_performance` is `null` (and what follows from a missing performance, as for a day without a night); `sleep_actual_min` and `SleepDetail` still report the minutes. |

Both are in `SCORING.md` with the model version that introduced them. A client recognises the
first floor by `coverage.sleep_hr_minutes < 120` (and the second by `sleep_performance` being `null`
with `sleep_actual_min` below 60).

**Morning push.** `MORNING_SCORE` is sent on the first scoring of the day with a `final`
status, a recovery and a night's sleep, not on the first scoring (Push notifications). The silent
refresh push still follows **every** scoring, provisional ones too, so the app can show the
provisional number and then the final one.

Examples of what a client sees for one morning: after a 03:00 Garmin sync, the `coverage` above
(`provisional`, 170 minutes of heart rate) and no push; after the watch syncs the rest of the
night, the same day with `"sleep_hr_minutes": 400, "hrv_readings": 5, "night_complete": true,
"status": "final"`, the push, and a silent refresh for both.

#### Fitness fields: training load, net energy and tiles (D304, D308, D310, D311)

These optional `DailyScore` fields use the existing Fitness reads, `GET /v1/days?from&to` and
`GET /v1/days/{day}` (`score`), so no new route. `training_load` is served from 2026-11-27 (D308), `energy`
from net energy's merge (D310), and VO₂ max, its 7-day change, heart-rate recovery and active time from the
Fitness tiles' merge (D311). Muscle freshness is not served yet. Decode each field as optional for older
servers; old builds ignore them. The never-scored placeholder has `null` for the fields the server serves. A
scored day has an object for `training_load` and for `energy`. An excerpt of one scored day with the full
D304 contract:

```http
HTTP/2 200
content-type: application/json

{ "score": { "day": "2026-11-26", …, "active_kcal": 640,
    "energy": { "intake_kcal": 2150, "active_kcal": 640, "resting_kcal": 1712, "resting_source": "healthkit",
                "net_kcal": -202, "missing": [], "confidence": "high", "partial_day": false },
    "vo2max": 47.5, "vo2max_delta_7d": 0.4, "hrr_bpm": 33.5, "active_min": 74, … }, … }
```

##### Training load: `DailyScore.training_load`

`TrainingLoad`: `{cardio: LoadPart, muscular: LoadPart}`, both always present when the object is. It is
**computed on read** by the api from stored day values (a pure function, `SCORING.md`): a sync that
backfills an old day moves the following 28 days at once without a cascade of rescoring, and no stored number
changes. A request for a range reads the 27 days before its first day too.

**It is not `CoachingBriefing.training_load`.** That one (`acute_7d`, `chronic_28d_weekly`, `acwr`, `tsb`; the
Nutrition coaching pilot, `GET /v1/coaching/daily-briefing`) is workout-based, counts power (TSS) and stays as
documented; this one is the day-based load of the Fitness tab, with two parts and its own band. The two numbers
differ and must not be shown as one. The same words (`acute_7d`) name different quantities.

`LoadPart`:

| Field | Type | Notes |
| --- | --- | --- |
| `acute_7d` | number | The sum of the daily load of the 7 days ending on `day` (today: so far). |
| `chronic_28d_weekly` | number | The sum of the 28 days ending on `day` (today: so far), divided by 4: weekly units, comparable to `acute_7d` (the name `CoachingBriefing.training_load` uses for the same arithmetic). |
| `ratio` | number? | `acute_7d / chronic_28d_weekly`; `null` when `chronic_28d_weekly` is 0, and while `state` is `null`. |
| `optimal_low`, `optimal_high` | number? | The optimal band for `acute_7d`: `chronic_28d_weekly` × 0.8 and × 1.3 (the band Gabbett 2016 describes, used here as a RYFT display heuristic, pinned in `SCORING.md`). `null` while `state` is `null`. The band is a training guide, **not a medical or injury-risk claim**: the app shows it as a guide and never as a risk of injury. |
| `state` | string? | `below` (`acute_7d` < `optimal_low`), `optimal`, `above` (> `optimal_high`). **Closed** enum. `null` while `days_with_data` < 21. |
| `days_with_data` | int | Days of the 28 that count as having data (below), 0–28. |
| `window_days` | int | `28`. |

**Decode every figure as a number.** Round `acute_7d` and `chronic_28d_weekly` to one decimal first.
Multiply the rounded chronic value by 0.8 and 1.3 and round both band edges to one decimal. Divide the
rounded acute and chronic values for `ratio`, then round it to two decimals. `state` compares the
rounded acute with the rounded band, including both edges in `optimal`. With at least 21 days of data
and rounded chronic load of zero, both band edges are zero and `ratio` is `null`. The state is
`optimal` at zero acute load and `above` at positive acute load.

The daily load behind it:

- **Cardio** is the stored, unrounded day TRIMP (the day's heart-rate samples) plus, for the visible workouts that
  start that local day, the load of those **whose heart-rate curve no stored day integrated** (fewer than two of a
  date's de-duplicated samples inside the workout window, as that date's scoring run saw them; below). The workout of
  a Train session is left out of both cases: its sets are the muscular part, so it would be counted twice.
  - With an `avg_hr`: the workout's own stored load, the one scoring computed from that average over its duration
    (`0` while it is not scored yet). The day's TRIMP does not hold it, because the day integrates samples only. A
    session rating never adds on top. This holds **whether the ratings flag is on or off.**
  - Without an `avg_hr`, and with a valid session RPE (1-10): the rating's TRIMP, on `strain.trimp`'s scale and its
    0.25 heart-rate-reserve floor, so a rating below 3 adds no load (it still makes a data day). The calculation uses the midpoint coefficients (0.75 / 1.795) whatever `sex` says: the profile `sex` counts only under a privacy-policy version that names sex for Strain, and no version does today (D343). When a later version names that use, it applies to accounts whose current consent is to such a version, on every read at once (a change of `sex` shows on
    `GET /v1/days` without a recompute). Ratings count only while `recovery.checkin` is on for the account (the flag is their kill switch,
    **Recovery without a watch**).

  Whether a curve was integrated is what each day's scoring run recorded with that day's TRIMP, never a recount of
  the live samples (D321): each date judges its own samples, so a workout across midnight counts its curve on the
  date that holds two of its samples, and one sample on each side of midnight is no curve. A read takes the stored
  days through the day after the last day it returns, so `GET /v1/days?to=D`, `?to=D+1` and `GET /v1/days/{D}` give
  D the same load. A heart-rate upload or deletion therefore changes nothing until the rescore it triggers: the
  number neither dips nor counts twice in between. A day last scored before this record existed (migration 0075)
  that holds heart-rate load adds none of the workouts it may hold until it is scored again; one without heart-rate
  load adds them as above.
  See [Training load (Fitness)](SCORING.md#training-load-fitness).
- **Muscular** is the stored, unrounded `muscular_trimp`, the sum of the day's completed sessions' loads.
- **`days_with_data`**: cardio counts the days of the 28 with heart-rate data (`hr_min` > 0), with a workout that has an
  `avg_hr` whose curve no stored day integrated (flag on or off), or with a rated workout (while the flag is on). Muscular
  counts calendar days on or after the local date of the account's first completed session, including days without a
  score.

Null stored TRIMP values contribute zero. A date without a score has no stored load, but a
workout on it that counts as above still adds its load and counts as a cardio data day. The first example has optimal cardio load and below-band muscular load. The second
shows a new account with only six cardio data days and no completed sessions.

<!-- type: model.TrainingLoad*2 shape -->
```json
{"cardio":{"acute_7d":612,"chronic_28d_weekly":540,"ratio":1.13,"optimal_low":432,"optimal_high":702,"state":"optimal","days_with_data":27,"window_days":28},"muscular":{"acute_7d":118,"chronic_28d_weekly":150,"ratio":0.79,"optimal_low":120,"optimal_high":195,"state":"below","days_with_data":28,"window_days":28}}
{"cardio":{"acute_7d":180,"chronic_28d_weekly":45,"ratio":null,"optimal_low":null,"optimal_high":null,"state":null,"days_with_data":6,"window_days":28},"muscular":{"acute_7d":0,"chronic_28d_weekly":0,"ratio":null,"optimal_low":null,"optimal_high":null,"state":null,"days_with_data":0,"window_days":28}}
```

##### Net energy: `DailyScore.energy`

`DayEnergy` is served on both day endpoints and assembled **on read**. `active_kcal` and the day's measured
resting total come from the stored day. Intake comes from the diary at request time, so logging or deleting
a meal moves the day's `net_kcal` without a rescore. The `estimated` source needs the account's own
(`weight_source: "manual"`) weight, never a weight from a HealthKit `body_mass` sample, and a current consent to a
policy version that names the profile body data (`User.consent.policy_version`; the server lists the versions, as for
`PATCH /v1/me` `sex`/`weight_kg`); without that consent the estimate is `null`. It uses the weight `GET /v1/me`
serves: when that is a newer HealthKit weigh-in (`weight_source: "healthkit"`), there is no estimate (`null`, and
`missing` keeps `resting`) rather than one from an older manual weight. A measured total stored while a consent was
active is still served after a withdrawal (retained data, privacy policy §8); the estimate is not. `healthkit` needs `basal_energy`
samples, which the server stores only while `flags["sync.fitness_types"]` is on, and it scores them only under a
current consent to such a policy version: a day scored without one has no measured resting total, and the estimate
may apply. Until one of the two sources exists, `resting_kcal` is `null`, `missing` has `resting` and `net_kcal` is
`null`.

The diary read has its own short deadline: when it fails or does not answer in time, `intake_kcal` is `null` and
`missing` has `intake` (the route still answers `200` with everything else).

| Field | Type | Notes |
| --- | --- | --- |
| `intake_kcal` | int? | The day's `nutrients.energy_kcal.known_subtotal` from `GET /v1/nutrition/daily`, rounded to a whole number with halves away from zero. `null` without a logged meal or when both `nutrition.diary_enabled` and `nutrition.enabled` are off. With meals and no item kcal, the subtotal is an incomplete `0`. |
| `active_kcal` | int? | `DailyScore.active_kcal`. |
| `resting_kcal` | int? | The sum of the day's `basal_energy` samples in kcal (`resting_source: "healthkit"`), else an estimate from the manual `weight_kg`, `birth_year` and `sex` (Henry 2005; weight only; `"estimated"`; the weight and sex only under a consent that names them, above), else `null` (`resting_source: null`). |
| `resting_source` | string? | `healthkit` or `estimated`: **closed** enum; `null` exactly when `resting_kcal` is. |
| `net_kcal` | int? | `intake_kcal − (active_kcal + resting_kcal)`: **negative is a deficit**. `null` when any of the three is `null`. |
| `missing` | `[string]` | The parts that are `null`, in lexicographic order (`active`, `intake`, `resting`, all **closed** values). `[]` when all three are there. |
| `confidence` | string? | `null` when `net_kcal` is `null`. Otherwise, count the unmet conditions among measured resting kcal (`healthkit`), at least two logged meals and a finished day. Zero unmet gives `high`, one gives `medium` and two or more gives `low` (**closed**). Drop one step when `nutrients.energy_kcal.complete_for_logged_items` is `false` or when the day has logged items and no energy total. `low` is the minimum. |
| `partial_day` | bool | `true` for today in the user's timezone. The totals and balance are for the day so far. |

A finished day with measured resting energy and at least two meals with complete kcal can have this balance.

<!-- type: model.DayEnergy -->
```json
{ "intake_kcal": 2150, "active_kcal": 640, "resting_kcal": 1712, "resting_source": "healthkit",
  "net_kcal": -202, "missing": [], "confidence": "high", "partial_day": false }
```

Today with measured resting energy and no logged meal has `intake_kcal: null` and `intake` in `missing`.

<!-- type: model.DayEnergy -->
```json
{ "intake_kcal": null, "active_kcal": 310, "resting_kcal": 850, "resting_source": "healthkit",
  "net_kcal": null, "missing": ["intake"], "confidence": null, "partial_day": true }
```

The adult resting estimate and its pro-rating for today are defined in [Net energy in `SCORING.md`](SCORING.md#net-energy).

##### Fitness tiles

| Tile | Field |
| --- | --- |
| VO₂ max with its 7-day change | `DailyScore.vo2max`, `vo2max_delta_7d` |
| Heart-rate recovery | `DailyScore.hrr_bpm` (from `Sample.type` `heart_rate_recovery`, `POST /v1/sync`) |
| Active time | `DailyScore.active_min` |
| Active energy | `DailyScore.active_kcal` (exists) |
| Heart-rate zones | `DayDetail.strain.zone_min`, `WorkoutDetail.zone_min` (exist) |
| Muscle freshness | `DayDetail.muscles` (`GET /v1/days/{day}`, below) |

`vo2max` was synced and counted in `samples_7d` before, and is read here for the first time, and only for an account whose current consent covers the Fitness types.

#### Today: strain target, sleep regularity, status (M3; D331, D332, served behind the flag)

Four optional `DailyScore` fields on the existing reads, `GET /v1/days?from&to` and `GET /v1/days/{day}` (`score`):
`strain_target`, `sleep_regularity`, `social_jetlag_min` and `athlete_status`. All four are **computed on read** from stored
days (no stored score changes, no model bump) and are served only while `GET /v1/config` →
`flags["today.recommendation"]` is `true` for the account (enabled at 0 %: allow-listed testers only). While it is
off, and on a server that does not have them, all four are `null` or absent: decode each as optional, and with
`null` show what the app shows today (the fixed moderate band 10–14, labelled as a band, never "target"). They are
served for every returned day, past days included, so the Strain tab can show yesterday's target against yesterday's
strain.

<!-- type: model.DayDetail shape -->
```json
{ "score": { "day": "2026-12-01", "recovery": 72, "strain": 4.1, "calibrating": false, …,
    "strain_target": { "min": 9.7, "max": 13.7, "recovery": 72, "recovery_source": "wearable",
                       "form": -210, "form_state": "fatigued", "reasons": ["recovery_high", "load_above_usual"] },
    "sleep_regularity": 83, "social_jetlag_min": 90, "athlete_status": null, … }, … }
```

A day with a status: no target, the other two as usual.

<!-- type: model.DayDetail shape -->
```json
{ "score": { "day": "2026-12-02", "recovery": 41, …,
    "strain_target": null, "sleep_regularity": 64, "social_jetlag_min": null, "athlete_status": "sick", … }, … }
```

##### The strain target: `DailyScore.strain_target`

`StrainTarget`:

| Field | Type | Notes |
| --- | --- | --- |
| `min`, `max` | number | The recommended strain range for the day, on the 0–21 strain scale, one decimal, `min` < `max`, always 4.0 apart. |
| `recovery` | int | The recovery it was computed from, 0–100 (a check-in's `recovery_score` can be 0). |
| `recovery_source` | string | `wearable` (`DailyScore.recovery`) or `checkin` (the day's current check-in's `recovery_score`, **Recovery without a watch**). **Closed** enum. |
| `form` | number? | Training form, in the weekly load units of `training_load`: the combined `chronic_28d_weekly` minus the combined `acute_7d` of the parts that have a `state` (21 days of data), **as of the day before** `day`. Positive: fresher than usual; negative: more load than usual. `null` while neither part has a `state` on the day before. |
| `form_state` | string? | `fresh`, `neutral` or `fatigued` (**closed**), from the combined loads against the `training_load` band (below). `null` exactly when `form` is. |
| `reasons` | `[string]` | Why the range is where it is, recovery first: `recovery_high` (≥ 67), `recovery_medium` (34–66), `recovery_low` (< 34); then `load_above_usual` (`form_state` `fatigued`), `load_below_usual` (`fresh` with `recovery_high`: the range moved up). **Open**: ignore a value you don't know. |

**When it is `null`:** the flag is off for the account; the day has neither a wearable night (asleep stages or
HRV readings in the sleep window, and a non-null `DailyScore.recovery`: **Recovery without a watch**, *The wearable
night*; a night recorded only as time in bed is not one, even though it now reports an estimated Sleep) nor,
while `recovery.checkin` is on, a current check-in; the recovery is a wearable one on a day that is `calibrating`
with `calibrating_reason` `short_history` or `null` (fewer than 7 nights of baseline, or a reason not known); or the
day has an `athlete_status`. `no_hrv` and `no_rhr` do not withhold it: waiting does not end them, and a check-in
recovery is used whatever the day's `calibrating` (a phone-only account is always calibrating). Then the app shows
the fixed band, labelled as a band.

**How it is computed** (a pure function, `SCORING.md` → **Strain target**; pinned by its tests):

1. The recovery is `DailyScore.recovery` on a wearable night (D291, defined above; `wearable`). A non-null
   `DailyScore.recovery` without a wearable night is not used. Otherwise, while `recovery.checkin` is on, use the
   `recovery_score` of the day's current, not superseded check-in (`checkin`). Without either source there is no
   target.
2. The base range is centred on `6 + 0.1 × recovery` and 4 wide: `min = 4 + 0.1 × recovery`, `max = 8 + 0.1 ×
   recovery` (recovery 72: 11.2–15.2; 50: 9.0–13.0; 20: 6.0–10.0).
3. The load: `training_load` as of the **day before** `day` (so today's training never moves today's target),
   computed for that day whether or not it has a score row (the same rules as `training_load`). The parts whose
   `state` is not `null` (21 days of data) are added: `acute` = their `acute_7d`, `chronic` = their
   `chronic_28d_weekly` (the rounded one-decimal values the app sees). A part without a `state` is left out, so a
   first week of lifting does not read as overload. `form = chronic − acute`. With neither part, `form` and
   `form_state` are `null` and the range does not move. The sum can differ from each part's own `state` (cardio
   `above` and muscular well `below` can add up to `neutral`): the Fitness tiles show the parts, Today the whole.
4. `form_state`: with `chronic` 0, `neutral` at `acute` 0 and `fatigued` above; else `fatigued` when `acute` >
   round1(1.3 × `chronic`), `fresh` when `acute` < round1(0.8 × `chronic`), `neutral` between (both edges included),
   the band of `training_load`.
5. The shift: `fatigued` moves both ends down by 1.5; `fresh` moves them up by 1.0 **only with `recovery_high`**
   (a fresh body on a poor morning gets no push); `neutral` none.
6. Both ends are clamped to 0–21 (a guard; with recovery 0–100 it never binds) and stay on one decimal (the
   arithmetic is exact in tenths: no rounding step).

It is a training guide, **not a medical claim**: the app says "today's target" or "suggested range", never that
exceeding it is unsafe. Sleep regularity and social jetlag do not move the range (D331).

##### Sleep regularity and social jetlag

Both read each night's main sleep window, the stored `details.sleep_start` and `details.sleep_end` of the day the
night ends on (local clock, the offset in the timestamp). Naps and wake inside the window do not count. A day without
a stored night is skipped. Both are pure functions (`SCORING.md` → **Sleep regularity and social jetlag**).

- **`sleep_regularity`** (0–100, int): for each of the 7 pairs of consecutive nights ending on `day` (the nights of
  `day − 7` … `day`), place each night on its own day's clock (minutes from that day's local midnight; 23:00 the
  evening before is −60), and count the minutes asleep in one and not the other (`|A| + |B| − 2·|A ∩ B|`, at most
  1440). A pair agrees by `1 − mismatch / 1440`. `sleep_regularity = round(200 × mean agreement − 100)`, clamped to
  0–100. Needs both nights of at least 4 pairs, else `null`. Identical nights are 100; every night an hour later than
  the one before is 83. It is **not** `sleep_consistency` (bedtime and wake-time spread over 7 nights), which stays.
- **`social_jetlag_min`** (int, ≥ 0): over the 28 nights ending on `day`, the circular mean of the sleep midpoints of
  the nights that end on a Saturday or a Sunday (local calendar) against that of the other nights, as the shorter way
  round the clock, rounded to whole minutes. Needs 2 weekend and 5 weekday nights, else `null`. Midpoints 03:00 on
  weekdays and 04:30 at the weekend are 90. The weekend stands in for "free days" (Wittmann 2006), which RYFT does not
  know.

##### Status on a day: `DailyScore.athlete_status`

The status (**`GET /v1/me/status`**) that covered `day`: `sick`, `injured`, `travelling` or `on_break`, `null` for
normal. **Open** in responses: show a value you don't know like `on_break` (hide the target, mark the day). A day
with a status has no `strain_target`. Trends mark the same days from `Trend.status_periods`.

### `GET /v1/days/{day}` — one day

<!-- type: model.DayDetail shape -->
```jsonc
{ "score": DailyScore, "sleep": SleepDetail?, "strain": DayStrain?, "workouts": [Workout] }
```

A day that has not been scored yet returns `200` with a `score` whose numbers are
all `null`, `state: "calibrating"`, `calibrating: false`, `computed_at:
"0001-01-01T00:00:00Z"`, `coverage: null`, and `sleep: null`, `strain: null`, `workouts: []`. `400` on a
malformed day. `sleep` is `null` when no sleep was recorded for the night ending on
`day` (also for days scored before the platform upgrade until they are recomputed).

`SleepDetail` — last night as the Sleep screen's *Day* tab shows it:

<!-- type: model.SleepDetail shape -->
```json
{
  "start": "2026-10-17T21:00:00Z", "end": "2026-10-18T05:12:00Z",
  "total_min": 427, "in_bed_min": 475, "efficiency": 90, "sleep_estimated": true,
  "stages": [ {"stage":"deep","min":0,"pct":0}, {"stage":"light","min":0,"pct":0},
              {"stage":"rem","min":0,"pct":0}, {"stage":"awake","min":0,"pct":0} ],
  "quality": 89, "quality_label": "good", "restorative": 89, "has_stages": false,
  "need": { "base": 480, "strain": 0, "debt": 0, "nap_credit": 0, "total": 480 },
  "segments": []
}
```

| Field | Type | Notes |
| --- | --- | --- |
| `start`, `end` | timestamp | First and last sleep segment of the night (including `inbed`). |
| `total_min` | int | Minutes asleep (= `score.sleep_actual_min`). |
| `sleep_estimated` | bool? | `true` when `total_min` is estimated from time in bed alone (90 % of `in_bed_min`; `stages` are all 0 and `has_stages` is `false`). **Omitted otherwise, never `false` and never `null`**: read an absent key as a measured night. Also served on `SleepDay` with the same rule. |
| `in_bed_min` | int | Recorded time in bed; without an `inbed` record, the span `start`→`end`; never less than asleep + awake. |
| `efficiency` | int | `round(100 · total_min / in_bed_min)`, 0–100. |
| `stages` | `[SleepStage]` | Always four entries in this order: `deep`, `light`, `rem`, `awake`. HealthKit `core` is reported as `light`. |
| `quality` | int | 0–100: `round(0.6·performance + 0.2·efficiency + 0.2·restorative)`, with performance = `score.sleep_performance`. Was equal to performance before 2026-10-19. |
| `restorative` | int | 0–100: the share of deep + REM sleep against 40 % of time asleep, `min(100, (deep + rem) / asleep / 0.40 · 100)`; equal to performance when the source records no stages. |
| `quality_label` | string | `good` (quality ≥ 80), `fair` (60–79), `poor` (< 60). |
| `need` | `SleepNeed` | Why the night's need is what it is: `{base, strain, debt, nap_credit, total}` in minutes, the `sleep_need_*` fields of the score (`total = base + strain + debt − nap_credit` = `score.sleep_need_min`). Days scored before 2026-10-19 report the whole need as `base` until they are rescored. Only on this endpoint. |
| `has_stages` | bool | `false` when the source recorded no stages (older firmware): `deep`/`light`/`rem` are then 0 min and 0 %. |
| `segments` | `[SleepInterval]` | The hypnogram, oldest first: `{stage, start, end}` with `stage` one of `deep`, `light`, `rem`, `awake`, `asleep` (stage unknown). Touching segments of one stage are merged; `inbed` is not a stage and is left out. Only on this endpoint. |

`DayStrain` — the load behind `score.strain` (Strain screen); `null` exactly when
`score.strain` is `null` (no heart-rate data and no completed strength session that day):

<!-- type: model.DayStrain shape -->
```json
{ "trimp": 99, "hr_min": 912, "zone_min": [12, 24, 37, 7, 0], "steps": 9412, "active_kcal": 612,
  "muscular_trimp": 55, "sessions": [ SessionSummary, … ] }
```

| Field | Type | Notes |
| --- | --- | --- |
| `trimp` | int | Banister TRIMP for the whole day. It uses the midpoint coefficients (0.75 / 1.795) whatever `sex` says; the profile `sex` counts only under a privacy-policy version that names sex for Strain, and no version does today (D343). Once one does, a change of `sex` is re-scored only by `POST /v1/recompute`, as for a max-HR change (see `DailyScore.strain`). |
| `hr_min` | int | Minutes of usable heart-rate data (watch worn). |
| `zone_min` | `[int]` | Five entries: minutes at 50–60, 60–70, 70–80, 80–90 and ≥ 90 % of heart-rate reserve. |
| `steps` | int? | Same as `score.steps`, for the Strain screen. |
| `active_kcal` | int? | Same as `score.active_kcal`. |
| `muscular_trimp` | int | Muscular load of the day's completed strength sessions (TRIMP-equivalent); `score.strain` is the strain of `trimp + muscular_trimp`. `0` without sessions; then `hr_min` and `zone_min` may be `0` too on a day with only a session. |
| `sessions` | `[SessionSummary]` | The day's completed sessions, oldest first (see **Train**); `[]` without. |

`SleepStage`: `{ "stage": string, "min": int, "pct": int }`. For `deep`, `light`, `rem`,
`pct` is the share of staged sleep and the three always sum to exactly 100 (or are all 0
when `has_stages` is false). For `awake`, `pct` is the share of `in_bed_min`.

`DayDetail.muscles` (`[MuscleFreshness]?`, served in D309, decode as optional for compatibility with servers
before D309) — how recovered each muscle is, for the Fitness tab. Not part of the
`shape` block above, and not tied to scoring: a day that was never scored (the placeholder above) still has it
once the account has completed a session. `null` when the account **never completed a session**; otherwise
always **18 entries, one per muscle of the closed vocabulary of `Exercise.primary_muscles`, in this order**:
`chest`, `lats`, `upper_back`, `traps`, `front_delts`, `side_delts`, `rear_delts`, `biceps`, `triceps`,
`forearms`, `abs`, `obliques`, `lower_back`, `glutes`, `quads`, `hamstrings`, `adductors`, `calves`. It is
evaluated at the **time of the request for today**, and at the **end of the day** for any other day.

`MuscleFreshness`:

| Field | Type | Notes |
| --- | --- | --- |
| `muscle` | string | One of the 18 above (a **closed** vocabulary, as in Train). |
| `freshness` | int | 0–100, whole number. 100: no recent load on the muscle. |
| `state` | string | `fresh` (freshness ≥ 80), `recovering` (50–79), `fatigued` (< 50). **Closed** enum. |
| `last_trained_at` | timestamp? | The completion time of the latest completed working set that loads the muscle, up to the evaluation time and at most 90 days before it. `null` when there is none: the muscle was not trained recently. |
| `sets_7d` | int | Completed working sets that load the muscle (as a primary or a secondary muscle) in the 7 days up to the evaluation time. `0` when none. |

The model (a RYFT heuristic; `SCORING.md` pins the constants): each completed working set's load is
attributed to the exercise's primary muscles (× 1) and secondary muscles (× ½), decays exponentially with a time
constant per muscle size (provisionally 24–48 h), and is scaled so that a hard session on a muscle leaves its
freshness at about 40 right after it. The other 13 entries have the same shape as this excerpt.

<!-- type: model.DayDetail shape -->
```json
{ "score": { … }, "sleep": { … }, "strain": { … }, "workouts": [ … ],
  "muscles": [
    { "muscle": "chest",       "freshness": 38,  "state": "fatigued",   "last_trained_at": "2026-11-26T17:48:00Z", "sets_7d": 14 },
    { "muscle": "lats",        "freshness": 64,  "state": "recovering", "last_trained_at": "2026-11-25T18:10:00Z", "sets_7d": 9 },
    { "muscle": "upper_back",  "freshness": 71,  "state": "recovering", "last_trained_at": "2026-11-25T18:10:00Z", "sets_7d": 9 },
    { "muscle": "traps",       "freshness": 100, "state": "fresh",      "last_trained_at": null,                   "sets_7d": 0 },
    …,
    { "muscle": "calves",      "freshness": 100, "state": "fresh",      "last_trained_at": "2026-11-18T09:30:00Z", "sets_7d": 0 } ] }
```

The **training load** of this day, and the net energy, are on `score` (`GET /v1/days` → **Fitness fields**).

### `GET /v1/sleep?range=week|month&to=YYYY-MM-DD` — Week / Month tabs

`range` is `week` (7 days) or `month` (30 days), default `week`; `to` is the last day,
default today. `422` on another `range`, `400` on a malformed `to`.

<!-- type: model.SleepRange shape -->
```json
{
  "range": "week", "from": "2026-10-12", "to": "2026-10-18", "nights": 7,
  "days": [ { "day": "2026-10-12", "start": "…", "end": "…", "total_min": 427, "in_bed_min": 475,
              "efficiency": 90, "stages": [ … ], "quality": 89, "quality_label": "good", "restorative": 89,
              "has_stages": false, "sleep_estimated": true, "consistency": 84, "nap_min": 0 }, … ],
  "avg_total_min": 455, "avg_in_bed_min": 486, "avg_efficiency": 94, "avg_quality": 90, "avg_consistency": 83,
  "avg_stages": [ {"stage":"deep","min":85,"pct":19}, … ],
  "bedtimes": [ { "day": "2026-10-12", "bed": "2026-10-11T21:08:00Z", "wake": "2026-10-12T05:01:00Z" }, … ]
}
```

| Field | Type | Notes |
| --- | --- | --- |
| `range`, `from`, `to` | string | The window actually served, inclusive. |
| `days` | `[SleepDay]` | Only nights with data, oldest first. A `SleepDay` is `day` plus every `SleepDetail` field except `segments` and `need`, plus `consistency` (int?, = that day's `score.sleep_consistency`) and `nap_min` (int?, = `score.nap_min`). Missing nights are absent — fill the gaps from `from`/`to`. |
| `nights` | int | `len(days)`. |
| `avg_total_min`, `avg_in_bed_min`, `avg_quality` | int? | Means over `days`; `null` when there are none. |
| `avg_efficiency` | int? | `avg_total_min / avg_in_bed_min`. |
| `avg_stages` | `[SleepStage]` | Mean minutes per stage over nights with `has_stages`, same order and `pct` rules as `stages`; `[]` when no night had stages. |
| `avg_consistency` | int? | Mean of `days[].consistency`; `null` when no day has one. |
| `bedtimes` | `[SleepBedtime]` | `{day, bed, wake}` for each night in `days` (the night's start and end) for the bedtime / wake-time strip. |

### `GET /v1/sleep/plan?wake=HH:MM` — Sleep Planner

`wake` is a local wake time (`07:00`): the next time it occurs, today or tomorrow. `422`
when it is missing or not `HH:MM`.

<!-- type: model.SleepPlan -->
```json
{ "wake": "2026-10-20T05:00:00Z", "need_min": 512, "in_bed_min": 569, "efficiency": 90,
  "bedtime_100": "2026-10-19T19:31:00Z", "bedtime_85": "2026-10-19T20:56:00Z", "bedtime_70": "2026-10-19T22:22:00Z",
  "basis": { "base": 460, "strain_topup": 36, "debt_topup": 16, "nap_credit": 0, "efficiency": 90 } }
```

| Field | Type | Notes |
| --- | --- | --- |
| `wake` | timestamp | The wake time asked for, resolved. |
| `need_min` | int | Tonight's need: `base + strain_topup + debt_topup − nap_credit`. |
| `in_bed_min` | int | Time in bed for the full need: `need_min / efficiency`. |
| `efficiency` | int | The efficiency planned with: the mean of available values in the last 7 calendar nights through today, never below 85 (90 without nights). |
| `bedtime_100`, `bedtime_85`, `bedtime_70` | timestamp | When to go to bed to get 100 %, 85 % and 70 % of the need: `wake − share · in_bed_min`. Ascending. |
| `basis.base` | int | `User.sleep_base_min`. |
| `basis.strain_topup` | int | **Today's** strain so far × 3 min, at most 60 (the night's score will use the day's final strain). |
| `basis.debt_topup` | int | 30 % of the debt including last night, at most 60. |
| `basis.nap_credit` | int | Today's naps (`score.nap_min`), at most 90. |
| `basis.efficiency` | int | As `efficiency`. |

### `GET /v1/workouts?from&to` — workouts

Same `from`/`to` semantics as `/v1/days`. Workouts whose start falls in the range,
oldest first. Cross-source duplicates are left out (see **Duplicate workouts** below);
`include_hidden=true` (optional; `true` or `false`, absent = `false`; anything else is `422`) returns
them too, each with `duplicate_of` set to the id of the primary it is hidden behind. A visible primary
still carries `also_recorded_by`. **The app's data export passes `include_hidden=true`**, so the file
holds every workout the account has (the export promises completeness); every other screen leaves it off.
`GET /v1/days/{day}` has no such parameter and never lists hidden duplicates. Same-source copies that
were folded are deleted, not hidden, and are not returned.

`Workout`:

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | The HealthKit workout UUID. |
| `activity` | string | e.g. `running`; `other` when unknown. |
| `start`, `end` | timestamp | |
| `avg_hr`, `max_hr` | number? | bpm, as sent by the app. Omitted when absent. |
| `energy_kcal` | number? | Omitted when absent. |
| `distance_m` | number? | Omitted when absent. |
| `source` | string | |
| `strain` | number? | 0–21, filled by scoring, including an attached session's muscular load. Omitted until scored. |
| `muscular_load` | number? | Muscular load (TRIMP-equivalent) of the strength session attached to this workout. Omitted when none. |
| `session_id` | uuid? | That session. Omitted when none. A workout with `source` `ryft-session` was created for a session that has no matching HealthKit workout. |
| `model_version` | string? | The scoring model of its `strain`, as on `DailyScore`. Omitted until scored. |
| `duplicate_of` | uuid? | Only with `include_hidden=true`, on a hidden duplicate: the `id` of the primary it is hidden behind. Absent on visible workouts, and always absent without `include_hidden`. |
| `also_recorded_by` | `[string]?` | The `source` names of other recordings of this same workout that the server hid (a Watch and a Garmin that both recorded one run): "also recorded by Garmin Connect". Distinct, sorted. Omitted when there are none (a client treats missing and `[]` alike). Ignored on input. |
| `session_rpe`, `session_rpe_load` | number?, int? | Served from 2026-11-27 (D293): the user's session RPE (1–10) and Foster's load (minutes × RPE). Omitted without a rating; shown while `recovery.checkin` is off too (the owner's own data). Read-only; set with `PUT /v1/workouts/{id}/rpe`, which is behind the flag ([Recovery without a watch](#recovery-without-a-watch--check-ins-and-session-rpe-d291d295-d298-d299)). |

**Duplicate workouts.** One activity must appear once. Two rules, both server-side:

- *Same source.* Copies of one `source` with the same `activity` whose `start`s and whose `end`s each lie within
  120 seconds of each other are one workout (Garmin Connect re-writes a workout in Apple Health under a new UUID and deletes the old one).
  When a sync stores such a copy, the server **removes the older copies** and keeps the most recently uploaded id (the one Apple Health still has); a
  one-off run does the same for copies stored earlier. The removed ids answer `404` on `GET /v1/workouts/{id}`, a Train session that was attached to one stays and is
  re-attached to the kept workout when the day is rescored (`session_id`, `muscular_load`). These removals are not counted in `SyncResponse.deleted`, which counts the requested deletions only; their days are queued. If a request is too large for the fold on sync, the fold is skipped for that request: it still succeeds (`200`) and the one-off run folds the copies later.
- *Different sources.* Workouts of **different** `source`s with the same `activity` (either one `other` counts as the same) that overlap by at least **80 %** of the shorter one's duration are one workout. Nothing is deleted. The server picks a **primary** (a workout with a specific `activity` ranks before one whose activity is `other`; then the one with at least 2 heart-rate samples from its own source inside its window; then the longer one; then the lower `id`). So an `other` workout still matches as a duplicate but can only be hidden behind a specific one: a Watch `strength` workout stays visible against a longer Garmin `other`, which is listed in its `also_recorded_by`, lists only the primary in `GET /v1/days/{day}` → `workouts` and `GET /v1/workouts`, and puts the other sources in the primary's `also_recorded_by`. The primary's heart-rate window, zones and strain are the day's de-duplicated heart rate, so the day's strain does not change. `DayDetail.workouts` and `details.workouts` count the visible workouts.
- A workout with `source` `ryft-session` is never hidden.
- Hiding is decided **when the day is scored** (not at upload), so a copy can show until `scoring_state` leaves `pending`. If a primary is deleted, its duplicate is visible again **at once**, before the re-score, which later picks a new primary.
- `GET /v1/workouts/{id}` on a primary carries `also_recorded_by` too (distinct, sorted sources of its duplicates; omitted when none). On a hidden duplicate's id it still answers `200` with that workout as stored and **no** `also_recorded_by`, so a link the app holds keeps working.

`GET /v1/workouts?include_hidden=true`, a primary and the duplicate hidden behind it:

<!-- type: []model.Workout -->
```json
[ { "id": "7d1b6c3e-2c1a-4b8e-9d3a-5a0e4f6b8c12", "activity": "running", "start": "2026-10-20T16:02:00Z", "end": "2026-10-20T16:58:30Z",
    "avg_hr": 156.2, "max_hr": 181, "distance_m": 10240, "source": "Garmin Connect", "strain": 12.8, "also_recorded_by": ["Tim's Apple Watch"] },
  { "id": "2b9f4a60-8d3e-4c71-a5b2-6e0d1c9f3a77", "activity": "running", "start": "2026-10-20T16:02:10Z", "end": "2026-10-20T16:58:20Z",
    "avg_hr": 155.0, "max_hr": 179, "source": "Tim's Apple Watch", "duplicate_of": "7d1b6c3e-2c1a-4b8e-9d3a-5a0e4f6b8c12" } ]
```

A single workout (`GET /v1/days/{day}`, `GET /v1/workouts`):

<!-- type: model.Workout -->
```json
{ "id": "7d1b6c3e-2c1a-4b8e-9d3a-5a0e4f6b8c12", "activity": "running", "start": "2026-10-20T16:02:00Z", "end": "2026-10-20T16:58:30Z",
  "avg_hr": 156.2, "max_hr": 181, "distance_m": 10240, "energy_kcal": 702, "source": "Garmin Connect",
  "strain": 12.8, "model_version": "2026.10.3", "also_recorded_by": ["Tim's Apple Watch"] }
```

### `GET /v1/workouts/{id}` — one workout

`id` is the workout UUID. `400` when it is not a UUID, `404` when no such workout.
Returns every `Workout` field plus:

<!-- type: model.WorkoutDetail shape -->
```json
{
  "id": "…", "activity": "running", "start": "2026-10-17T17:30:00Z", "end": "2026-10-17T18:40:00Z",
  "avg_hr": 151.6, "max_hr": 178, "source": "Garmin Connect", "strain": 14.9,
  "hr": [ {"t":"2026-10-17T17:30:00Z","bpm":96}, {"t":"2026-10-17T17:31:00Z","bpm":131}, … ],
  "zone_min": [2, 24, 37, 7, 0],
  "trimp": 99
}
```

| Field | Type | Notes |
| --- | --- | --- |
| `avg_hr`, `max_hr` | number? | As sent by the app; when the app sent none, derived from the heart-rate samples in the workout window. Still omitted when there are no samples either. |
| `hr` | `[HRSample]` | The heart-rate curve between `start` and `end` (inclusive, also past midnight), oldest first, at most 600 points. Longer series are down-sampled with Largest-Triangle-Three-Buckets, so peaks survive and every point is a real sample. `[]` when there are no samples. |
| `HRSample.t` | timestamp | |
| `HRSample.bpm` | int | Rounded bpm. |
| `zone_min` | `[int]?` | Five entries, minutes in the heart-rate-reserve zones (as `DayStrain`). `null` until scored. |
| `trimp` | int? | Banister TRIMP of the workout. It uses the midpoint coefficients (0.75 / 1.795) whatever `sex` says; the profile `sex` counts only under a privacy-policy version that names sex for Strain, and no version does today (D343). Once one does, a change of `sex` moves it only after `POST /v1/recompute`, as for a max-HR change. `null` until scored. |
| `strain` | number? | 0–21. Omitted until scored. |

A workout logged without heart-rate samples is scored from `avg_hr` and duration:
the whole duration counts at that intensity and in that zone.

### `GET /v1/trends?metric=…&range=7d|30d|90d&to=YYYY-MM-DD` — Trends charts

| Parameter | Values | Default |
| --- | --- | --- |
| `metric` | `readiness`, `recovery`, `strain`, `sleep` (sleep performance %), `sleep_min` (minutes asleep), `hrv` (ms), `rhr` (bpm), `steps`, `active_kcal`, `strength_min`, `volume_kg`, `sleep_quality`, `sleep_consistency`, `nap_min` | required |
| `range` | `7d`, `30d`, `90d` — days ending at `to`, inclusive | `7d` |
| `to` | `YYYY-MM-DD` | today |

`422` on a missing/unknown `metric` or `range`, `400` on a malformed `to`.

<!-- type: model.Trend shape -->
```json
{ "metric": "hrv", "range": "7d", "from": "2026-10-12", "to": "2026-10-18",
  "points": [ {"day":"2026-10-12","value":47.4}, {"day":"2026-10-13","value":50.8}, … ],
  "avg": 51.7, "min": 47.1, "max": 57.6, "baseline": 52.3, "status_periods": [] }
```

| Field | Type | Notes |
| --- | --- | --- |
| `metric`, `range`, `from`, `to` | string | The window actually served. |
| `points` | `[TrendPoint]` | `{day, value}` for each scored day with a value, oldest first. Days without a value are absent (a gap in the chart), so there can be fewer points than days. Same numbers as the matching `DailyScore` field. |
| `avg` | number? | Mean of `points`, one decimal. `null` without points. |
| `min`, `max` | number? | `null` without points. |
| `baseline` | number? | `hrv` and `rhr` only: the 30-day baseline stored on the most recent day in the window that has one (= that day's `hrv_baseline_ms` / `rhr_baseline`). `null` for other metrics. |
| `status_periods` | `[StatusPeriod]` | D332, served behind the flag. The status periods (`GET /v1/me/status`) that overlap `[from, to]`, unclipped, newest `from` first (as `GET /v1/me/status`), so the chart can mark sick, injured, travelling and break days for every metric. `[]` without an overlapping period, while the flag is off, or without a current consent version that names the status; absent on an older server (decode as optional). |

**`metric=hrv` with two HRV metrics** (Connections, from the platform PR `connect/scoring`): `points` holds only
the days whose HRV metric (`coverage.hrv_metric`, absent = `sdnn`) is the one of the newest day in the window that
has an HRV; days of the other metric are gaps. `avg`, `min`, `max` and `baseline` are in that metric. The response
does not name the metric: read it from that day's `coverage.hrv_metric`.

### `GET /v1/insights` — Insights screen

Short rule-based cards about today, most urgent first (`warn`, then `notice`, then
`info`). `[]` when nothing stands out. Computed on read from the last 30 days and cached
for 5 minutes, so a sync can take up to 5 minutes to change the cards.

<!-- type: []model.Insight -->
```json
[ { "id": "hrv-low-3d", "severity": "warn", "title": "HRV below your baseline for 3 nights",
    "body": "Your overnight HRV has been under your 30-day baseline of 55 ms for 3 nights in a row (47 ms last night). …",
    "metric": "hrv", "day": "2026-10-18" } ]
```

| Field | Type | Notes |
| --- | --- | --- |
| `id` | string | Stable per rule (table below); use it for icons and de-duplication. New ids may appear — show unknown ones generically. |
| `severity` | string | `warn`, `notice` or `info` (positive news is `info`). |
| `title`, `body` | string | Display text, English, numbers already formatted. |
| `metric` | string | A `GET /v1/trends` metric to deep-link to. |
| `day` | string | The day the card is about (today, or yesterday when today has not synced yet; for streaks, the latest day). |

| `id` | Severity | Fires when |
| --- | --- | --- |
| `hrv-low-3d` | warn | Overnight HRV below its 30-day baseline for ≥ 3 consecutive nights. |
| `rhr-elevated` | warn | Last night's resting HR ≥ 5 bpm above its baseline. |
| `strain-no-recovery` | warn | ≥ 3 days at strain ≥ 14 in the last 14 days with no recovery ≥ 67 since the first of them. |
| `sleep-debt` | notice | Sleep debt (`DailyScore.sleep_debt_min`) ≥ 90 min. |
| `bedtime-irregular` | notice | Bedtime spread (latest − earliest) > 90 min over the last 7 nights (≥ 5 nights with data). |
| `readiness-up` | info | Readiness rising ≥ 1 point/day over the last 7 days (least-squares fit, ≥ 5 days). |
| `hrv-best-30d` | info | Last night's HRV is the highest of the last 30 days (≥ 14 nights of data). |
| `pr` | info | A personal record in a session completed today or yesterday (the newest; an `e1rm` record before the others). Metric `volume_kg`. |
| `no-heart-rate-source` | info | Data arrived in the last 7 days (steps, sleep) but no heart rate: strain, recovery and readiness need a watch or ring that writes heart rate to Apple Health. Fixed copy. Metric `strain`. |
| `max-hr-observed` | info | In the last 90 days a workout went at least 3 bpm above `max_hr` on two different days; the card names the lower of the two highest days' peaks as a likely max HR (nothing changes by itself). Metric `strain`. |
| `behavior-impact` | notice | A behavior logged for yesterday whose effect on recovery is unlocked, significant and negative (the largest such): "Alcohol yesterday — your recovery is typically 14 points lower". Metric `recovery`. |
| `sleep-consistency-low` | notice | `sleep_consistency` below 60 (over the last 7 nights). Metric `sleep_consistency`. |
| `nap-credit` | info | A nap of ≥ 45 min today (or yesterday, before today syncs): tonight's need is that much lower. Metric `nap_min`. |
| `baseline-learned` | info | The learned sleep baseline became the one in use in the last 2 days (`sleep_base_source` turned `learned`). Metric `sleep_min`. |

Baseline-relative rules stay silent while `calibrating`.

### `POST /v1/recompute` — rescore a range

Body `{ "from": "YYYY-MM-DD", "to": "YYYY-MM-DD" }` (inclusive, `from ≤ to`, `to − from`
at most 400 days). At most one request per user per minute: a second one gets `429` with
`Retry-After`. Responds `202 {"status":"queued","from":"…","to":"…"}`; scoring
rebuilds the days oldest first; a 90-day range takes a few seconds. `422` on bad dates, an
inverted or too-large range; `503` if the queue is down. Use it after `PATCH /v1/me`
and after the first big backfill, **and (D334, D336) after a grant to a privacy version that names RYFT Age: send it for the last 180 days**, so the days scored before the grant get their heart-zone minutes (`DailyScore.details`, **The days it reads** under `GET /v1/age`).

### `GET /v1/age` — RYFT Age (D333–D336, served behind the flag)

RYFT Age is the user's calendar age plus or minus the years that their habits and fitness are worth by a published formula (`docs/RYFT_AGE.md`; D333–D335). Every year traces to one input the user can see and change: resting heart rate, steps, sleep, heart-zone minutes and, when there is a reading or enough nights, cardio fitness (VO₂ max) and sleep regularity. It compares the user's habits with what is typical, in years. It is information, not a measurement of the body and not a medical statement, and it says nothing about how long anyone lives: the app's copy stays with years and habits. In copy the feature is called "RYFT Age". Nothing about it depends on RYFT Plus.

**Served.** Behind the flag `age.enabled` (`GET /v1/config`; enabled at 0 % with an empty allow-list: allow-listed testers only). **Not served yet:** the contract comes first so that the app can build against it. A server before the implementation answers `404` without a `code` (an unknown route), exactly like the flag being off: on that `404` hide RYFT Age and drop nothing local. RYFT Age needs a consent to a privacy policy version that names it, and **no version names it yet** (the January version will, D336): until that version is in force, every account that gets past checks 1–5 below receives `403 consent_required`, and no age is computed or stored for anyone.

The request has no body and no query parameter (an unknown parameter is ignored). It is an api route under the Conventions: bearer token, rate limits, App Attest, and the beta gate (`403 invite_required`; `GET /v1/age` is **not** among the routes the code table lists as open). While it answers, the server may store the account's weekly values (`history` below). That is invisible: the same request twice gives the same answer while the account's days do not change.

**The checks, in this order** (D336):

| # | Check | Answer |
| --- | --- | --- |
| 1 | The bearer token and App Attest (Conventions) | `401`, or `403 app_attest_required`, as on every route |
| 2 | The beta gate | `403 invite_required` |
| 3 | `flags["age.enabled"]` is off for the account | `404` without a `code` |
| 4 | The account has no `birth_year` | `200`, `status` `locked`, `locked.reason` `birth_year_missing`. No health data is read. The card asks for the birth year (`PATCH /v1/me`). |
| 5 | `year(window.to) − birth_year < 19`: the year of `window.to` (the last finished local day, yesterday) minus `birth_year` is 18 or less. **RYFT Age starts in the calendar year one turns 19.** RYFT knows only the year of birth, which cannot tell 17 from 18 in the year one turns 18 (born in 2008, one is 17 or 18 in 2026: `2026 − 2008 = 18`, below 19, `unavailable`; born in 2007, `2026 − 2007 = 19`, served), so an age is shown only when the account is certainly 18 or older | `200` with the body **exactly** `{"status":"unavailable"}`: no other key. No health table is read and nothing is computed or stored. Show nothing: no card, no entry, no explanation. |
| 6 | The account's current consent is not to a policy version that names RYFT Age | `403` with `code` `consent_required`, **whatever `CONSENT_ENFORCE` says** (`warn` and `off` act as `on`, as for `sex` and `weight_kg`, D306) |
| 7 | The computation | `200`: `locked` with `locked.reason` `not_enough_data` and its progress, or `preliminary`, or `ok`. A failed read of the stored days is `503` with `Retry-After: 5` (never an age from partial data) and nothing is stored. Before it answers, the server runs checks 5 and 6 again under the account's lock: a withdrawal or a `birth_year` change that lands while it computes gives `403 consent_required` or `unavailable` (no value), and a check it cannot finish in time is `503` with `Retry-After: 5`. `history` holds only stored weeks. |

Checks 4 and 5 come before 6 on purpose: an account that is not yet in its 19th calendar year sees nothing, not a consent screen for a feature it cannot have, and neither check reads health data. An account without a birth year may be under 19; it sees the locked card that asks for the year, with `history: []` (no table is read for it, not even the stored weeks).

**The statuses.** `status` is **open** in responses: an unknown value shows no card.

| `status` | Meaning | What is in the body |
| --- | --- | --- |
| `ok` | An age from at least 5 valid weeks. | Every field; `window` (and `trend`) `null` only for a held headline (below). |
| `preliminary` | An age from 2 to 4 valid weeks: shown with a wider range, `confidence` at best `medium`, and no `trend`. | Every field; `trend` is `null`; `window` `null` only for a held headline (below). |
| `locked` | No age yet. `locked.reason` says why; for `not_enough_data` `locked.progress` and `window` say how far the account is (both `null` while a rescore defers the age, below). | `status`, `floor_applied` (`false`), `locked`, `window` (`not_enough_data` only, `null` while a rescore defers), `components` and `options` (`[]`), `history`; every other field `null`. |
| `unavailable` | `year(window.to) − birth_year < 19` (check 5). | `status` only. |

Before a rescore finishes, no age is computed from days an older model scored. While yesterday's window holds such a
day there is no live age: if the latest closed week is stored, that committed week supplies the headline; otherwise
the headline is `locked` with `locked.reason` `not_enough_data` and **`window` and `locked.progress` `null`** (nothing
to count yet). The latest closed week also supplies the headline when yesterday's window would be `locked` for
`not_enough_data` and that week's own window awaits scoring. A held headline
uses the week's status, age, interval, confidence, components and model version. It has `locked: null`,
`window: null`, `trend: null` and `options: []`. The week's dates and valid-week count are in `history[0]`.
A live age from a rescored window takes precedence. An older history entry alone leaves the headline locked. A week
not yet stored whose window holds such a day is neither computed nor stored until the rescore reaches it. **The app recognises a held
headline by `status` `ok` or `preliminary` with `window: null`:** show the age with the week's dates from `history[0]`,
no window progress and no what-if. It occurs only while a week's window still holds days an older model scored, which
the rescore after a model change ends (D339, D351).

`RyftAge`:

| Field | Type | Notes |
| --- | --- | --- |
| `status` | string | `ok`, `preliminary`, `locked` or `unavailable` (above). **Open.** |
| `age` | number? | Years, one decimal, never below 18.0: `max(18, chronological_age + delta)`. `null` while `locked`. |
| `chronological_age` | int? | The calendar age: the year of `window.to` (or the held week's `week_end`) minus `birth_year`, so up to one year above the real age (RYFT knows only the year). At least 19 whenever it is not `null` (check 5), while `age` stays at least 18.0. `null` while `locked`. |
| `delta` | number? | Years, one decimal: what the inputs are worth together. **Positive: older than the calendar age; negative: younger.** Equal to the sum of `components[].years` exactly (the sum is made in tenths, no rounding drift). Not changed by the floor. `null` while `locked`. |
| `interval` | `RyftAgeInterval?` | The range the age could lie in, `low` ≤ `age` ≤ `high` (years, one decimal, each at least 18.0), `level` the confidence level of the range, always `90` (a whole-number percent). From resampling the counted days (D335): the same account and window give the same range, a preliminary age a wider one. It shows the spread of the data; `confidence` shows what the data cannot say; show both. `null` while `locked`. |
| `confidence` | string? | `high`, `medium` or `low` (**closed**; said in words, never as a percent). One point for each of `resting_hr`, `steps`, `sleep_duration` and `heart_zone_minutes` whose `quality` is `estimated` or `missing` or whose `state` is `limited`, and one for a `preliminary` age; 0 points is `high`, 1 `medium`, 2 or more `low`. `vo2max` and `sleep_regularity` never lower it. `null` while `locked`. |
| `trend` | number? | Years, one decimal: the `delta` of the 4 newest weeks minus the `delta` of all 13. **Negative: the last four weeks are worth more years younger than the 13-week number.** `null` while `preliminary`, and unless at least 3 of the 4 newest weeks are valid. Only inputs both windows have count in both (like with like). |
| `window` | `RyftAgeWindow?` | The days the live age rests on. `null` for `birth_year_missing`, when the latest held week supplies the headline, or while a rescore leaves yesterday's window unscored and no week is stored (above). |
| `floor_applied` | bool | `true` when `chronological_age + delta` is below 18, so `age` is 18.0 and not that sum. `delta` and `components` are not changed by it (they still add up). The what-if cannot show a change in an age that is at the floor: do not offer it then. |
| `locked` | `RyftAgeLocked?` | `null` unless `status` is `locked`. |
| `components` | `[RyftAgeComponent]` | **Always all six inputs, in this fixed order:** `resting_hr`, `steps`, `sleep_duration`, `heart_zone_minutes`, `vo2max`, `sleep_regularity`; `[]` while `locked`. |
| `options` | `[RyftAgeOption]` | The what-if: 0 to 3 options, best first. `[]` while `locked`. |
| `history` | `[RyftAgeWeek]` | Every stored closed week, newest first, at most 52. The account's own export (below). Present, possibly `[]`, in every answer except `unavailable`. |
| `model_version` | string? | The scoring model that computed the headline (`GET /v1/model`), e.g. `2026.11.3`. `null` while `locked`. |

Numbers may arrive without their decimal point (`-3` for `-3.0`): decode every number with a fraction as a double. All ages, `delta`, the range bounds, `trend` and every `years` are **rounded to one decimal, half away from zero**, and the app shows them as given: it does not add, round or derive them again.

`RyftAgeWindow`: `from`, `to` (`YYYY-MM-DD`, local days; `to` is the last finished local day, **yesterday, never today**, whose steps and heart rate are still arriving), `days` (91), `weeks` (13: seven-day blocks counted back from `to`), `valid_weeks` (blocks with at least 2 complete days), `counted_days` (the complete days that lie in valid weeks: every mean and the range run over them). A **complete day** has steps (more than 0) and a main night: a device night from model 2026.12.1 or later, or the morning check-in when the day has no admitted device night, **and a check-in completes a day only while `flags["recovery.checkin"]` is on for the account** (with the flag off, a day without a measured night is not complete, whatever check-ins are stored). Heart rate is not needed. `ok` needs `valid_weeks` ≥ 5, `preliminary` 2 to 4, fewer is `locked`.

`RyftAgeLocked`: `reason` (string, **open**; `birth_year_missing` or `not_enough_data` in v1: a missing input never locks, it is a component with `state` `missing`) and `progress` (`RyftAgeProgress?`, `null` for `birth_year_missing`, and for `not_enough_data` while a rescore leaves yesterday's window unscored: show the locked card without progress): `valid_weeks` (what the account has, as `window.valid_weeks`), `weeks_for_preliminary` (2) and `weeks_for_full` (5), the numbers of valid weeks needed. "1 of 2 weeks" and "4 more weeks to a full age" come from these three.

**`RyftAgeComponent`** (each of the six; also the items of `RyftAgeWeek.components`):

| Field | Type | Notes |
| --- | --- | --- |
| `input` | string | `resting_hr`, `steps`, `sleep_duration`, `heart_zone_minutes`, `vo2max`, `sleep_regularity`. **Open:** a later model may add an input; ignore one you do not know. |
| `value` | number? | The value the formula used (table below); `null` exactly when `quality` is `missing`. |
| `unit` | string | `bpm`, `steps_per_day`, `min`, `min_per_week`, `ml_kg_min`, `min`. **Open**; always present, also when `value` is `null`. |
| `years` | number | Years, in tenths, **positive: older, negative: younger**; `0.0` for a `missing` input. The six `years` add up exactly to `delta`. |
| `state` | string | `ok`, `limited` or `missing` (**closed**). `limited` only for `heart_zone_minutes`: the watch was worn little during the day, so the number may be low; what was measured still counts and can only take years away, so the age is shown anyway. `missing`: the input is not counted (0 years, the published weights unchanged, which is why `confidence` drops). |
| `quality` | string | `measured`, `estimated` or `missing` (**closed**). `estimated`: at least a quarter of the counted nights are in-bed-only device nights or morning check-ins, which use time in bed (`sleep_duration` and `sleep_regularity` only). `missing` exactly when `state` is `missing`. |
| `source` | string? | Where the number came from: `apple_health` (data the user's devices wrote to Apple Health, whatever the device; no device name is ever given), `check_in` (the morning check-in), `both` (nights from both). **Open.** `null` exactly when `quality` is `missing`. |
| `needs` | `[string]` | What would make the input better or present, so the app can say so: any of `sex`, `weight`, `vo2max_reading`, `consent`, `watch_resting_hr`, `watch_sleep`, `more_nights`, `more_days`, `daytime_heart_rate` (table below). Closed on the server in v1, **open for the app**: ignore a value you do not know. `[]` when there is nothing to do. |
| `expected` | number? | `vo2max` only: the VO₂ max expected for the account's age, sex and weight, in ml/kg/min, one decimal, so the app can show "38.0 against 35.8 expected". **Omitted** on every other input, and on a `vo2max` whose `value` is `null`. |

What each input is, its `value` and where it pays:

| `input` | `value` | `unit` | 0 years at | Source |
| --- | --- | --- | --- | --- |
| `resting_hr` | the mean of each counted day’s own resting heart rate from model 2026.12.1 or later, one decimal. `missing` with fewer than 4 own readings | `bpm` | 60 or below; only adds years above | `apple_health` |
| `steps` | the mean steps a day, whole; always present | `steps_per_day` | 8,000; years younger above, flat from 9,000; older below | `apple_health` |
| `sleep_duration` | the mean main night in whole minutes: the asleep time of a measured night or the time in bed of an in-bed-only device night or check-in | `min` | 360 to 540 (6 to 9 hours); older outside | `apple_health`, `check_in` or `both` |
| `heart_zone_minutes` | 7 × the mean of the day's `heart_zone_minutes` (`DailyScore.heart_zone_minutes`, stored under the consent rule of `DailyScore`) over the counted days that hold a value, whole minutes a week. `missing` with fewer than 4 such days | `min_per_week` | below 115; years younger from there, flat from 500 | `apple_health` |
| `vo2max` | the latest plausible reading (10 to 100) in the window, one decimal. Needs `sex` `female` or `male` and a weight; `unspecified` is `missing`, no value is guessed. | `ml_kg_min` | the `expected` value; younger above it, older below | `apple_health` |
| `sleep_regularity` | the SD of the sleep midpoint over the counted nights, one decimal; `missing` with fewer than 7 nights | `min` | 30 or below; only adds years above, capped at 120 | `apple_health`, `check_in` or `both` |

`needs`:

| Value | On | Means |
| --- | --- | --- |
| `sex` | `vo2max` | The profile has no `sex`, or `unspecified`: it needs `female` or `male` (`PATCH /v1/me`). |
| `weight` | `vo2max` | No weight (typed, or a HealthKit weigh-in as `GET /v1/me` resolves it). |
| `vo2max_reading` | `vo2max` | No plausible VO₂ max reading in the 91 days (a watch that estimates it, or a workout it can estimate it from). |
| `consent` | `vo2max` | The account's consent does not let RYFT read sex, weight or the reading. Cannot arise from a published privacy text (every version that names RYFT Age also names the profile and the fitness data); handled anyway. |
| `watch_resting_hr` | `resting_hr` | Fewer than 4 counted days with a resting heart rate: it comes from a watch or another device that writes one. |
| `watch_sleep` | `sleep_duration`, `sleep_regularity` | At least a quarter of the counted nights are morning check-ins or in-bed-only device nights. A device that records time asleep can make this input `measured`. |
| `more_nights` | `sleep_regularity` | Fewer than 7 counted nights. |
| `more_days` | `heart_zone_minutes` | Fewer than 4 counted days carry the value although at least 4 have heart rate: days scored before the account's consent to a version that names RYFT Age (a rescore fills them, below). |
| `daytime_heart_rate` | `heart_zone_minutes` | `limited`: fewer than half of days with a value have 300 or more awake heart-rate minutes; or `missing`: fewer than 4 counted days have any heart rate (an iPhone without a watch; a day without heart rate has no value, D339). |

**`RyftAgeOption`** (the what-if, `options[]`): `input` (`steps`, `sleep_duration` or `heart_zone_minutes`; **open**), `current` (the component's `value`), `target` (the value to reach), `unit` (as the component), `years_gained` (years, one decimal, at least 0.1, positive: younger) and `age` (the age it gives: the headline `age` minus `years_gained`, not below 18.0; one decimal). The target is the fewest whole steps of the user's own week-to-week spread away from `current` that gain at least 0.1 years (the spread of the weekly means, with a floor of 500 steps, 15 minutes of sleep and 30 heart-zone minutes a week), rounded (steps to 100, sleep to 5 minutes, heart-zone minutes to 5 a week), and never beyond where the formula stops paying (9,000 steps; 360 or 540 minutes of sleep; 500 minutes a week). **Never an option for `resting_hr`, `vo2max` or `sleep_regularity`** (not habits one sets a target for), none for an input that is `missing` or already at its plateau. At most one per input and 3 in all, best first: most years gained for the effort (the number of the user's own spreads away), which is not the order of `years_gained`. **The what-if is static:** it changes one input and recomputes. More activity also lowers resting heart rate over time, which it does not show; the app says so next to the options. `[]` is a normal answer.

**`RyftAgeWeek`** (`history[]`: the weekly values RYFT stores; the account's own export, GDPR Art. 15 and 20). A row is the result the model gave for the 91 days that end on a Sunday (the account's timezone), a **closed week**: `week_end` (that Sunday), `window_from` (its first day), `status` (`ok` or `preliminary`; a `locked` week is never stored), `age`, `chronological_age`, `delta`, `interval` (`RyftAgeInterval`; always present in v1, typed optional because the table allows `null`), `confidence`, `valid_weeks`, `floor_applied`, `components` (the six, as above), `model_version`, `computed_at` (when this row was last computed). It carries **every stored value but the internal check digest**, rounded as the headline is. Newest `week_end` first, at most the newest 52 closed weeks. The first read stores up to 12 closed weeks back (the ones with at least 2 valid weeks); after that history grows by one a week. A row is recomputed when one of its days changes (late data, a deletion in Apple Health, a rescore, a changed profile) or when the model moves, so `computed_at` moves and the numbers may; on a Monday the newest row equals the headline. **The app's data export includes `history`** (and the headline) from this route. A row exists only for a week whose last day satisfies `year(week_end) − birth_year ≥ 19` (the rule of check 5), so every `chronological_age` in `history` is at least 19. **Erasure:** withdrawing the consent erases every row at once, so the app offers the export before the withdrawal; **any `PATCH /v1/me` that changes `sex`, `weight_kg` or `birth_year` deletes all the account's rows** (they are rebuilt from the days on the next read, which stores up to 12 closed weeks back as on a first read, so `history` may be shorter right after such a change; it grows by one a week from there); deleting the account erases them. Deleting a morning check-in immediately erases the stored weeks whose 91-day windows include its wake date. The next eligible age read rebuilds them from the remaining data, back to the earliest erased week (within the 52 stored weeks), not only the newest 12; `history` is complete again after that read. An account without a `birth_year` has no weeks to list: `history` is always `[]` for `birth_year_missing`, and no table is read for it. While the flag is off for the account the weeks stay stored but this route is `404`: they are available on request (privacy text, section 9).

**The days it reads** (D334, D339). RYFT Age reads each day's own resting heart rate, device sleep and the two heart-zone keys only from model 2026.12.1 or later. An in-bed-only night uses the device's time in bed and keeps source `apple_health`. A morning check-in fills a day without an admitted device night.

**The days it reads: heart-zone minutes** (D334, D339). RYFT Age's heart-zone minutes need a number per day, so a scored day carries two whole numbers: `heart_zone_minutes` (0 to twice the day's length in minutes: 2,880 on most days, 3,000 on a 25-hour day) and `hr_minutes_awake` (0 to the day's length: 1,440, or 1,500 on a 25-hour day), typed as `DailyScore.heart_zone_minutes` and `DailyScore.hr_minutes_awake` (`int?`) and repeated as the same two keys in `DailyScore.details`. `heart_zone_minutes`: a minute with the heart rate at 40 to 59 % of the heart-rate reserve counts once, at 60 % or more twice, with the same resting and maximum heart rate as strain; a recorded workout that has only an average heart rate counts at that average for its whole length, clipped to the day, and a minute inside it is not counted again from the samples. `hr_minutes_awake`: the minutes of heart rate outside the day's main night; it tells a watch worn only in bed from a quiet day. **They follow the rule under the `DailyScore` table (the day keys), not the RYFT Age flag:** a day measure of their own for consenting adults, **stored** only under a grant to a version that names RYFT Age for an account whose `birth_year` gives `year(day) − birth_year ≥ 19`, **served** only while the current consent names RYFT Age, **stripped** at a withdrawal and by the sweep for a non-naming grant; otherwise `null` (and absent from `details`), never `0` for "unknown" (a `0` is a real day with heart rate and none in the zones). Also `null` on **a day without any heart rate** (an iPhone without a watch: it is not counted, D339) and on rows of a model before 2026.12.1, which RYFT Age does not read. They are typed so that the app's data export carries them (`DailyScore` has no `details`); the app does not otherwise read them. **The app's to-do:** after a grant (`POST /v1/me/consent`) to a version that names RYFT Age, send `POST /v1/recompute` for the last 180 days (`from` = today − 179, `to` = today): days scored before the grant have no value until they are scored again, and until they are, `heart_zone_minutes` is `missing` with `needs` `more_days`. The operator rescores everyone once after the deploy of model 2026.12.1 (`RYFT_AGE.md` §12).

**Examples.** These responses use the historical model 2026.11.3. The bodies are `http` blocks. Each answer is complete: the six inputs add up to `delta` in every example, and each `history` is what that account would have stored.

An `ok` age with `high` confidence, the worked example of `docs/RYFT_AGE.md` (resting heart rate 60, 9,000 steps, 7.0 hours, 420 heart-zone minutes: steps −0.6, heart-zone minutes −2.4, together −3.0), a 29-year-old whose VO₂ max sits at the expected value. The account has 5 valid weeks, so the `history` holds the three `preliminary` weeks on the way and the first `ok` one. Today is Monday 2026-11-30, so the newest row equals the headline. The one option crosses heart-zone minutes 420 → 450; steps are at their plateau and sleep is inside 6 to 9 hours. **Spreads behind the option** (the SD of the weekly means, floors applied; the app never sees them): heart-zone minutes 25 a week, raised to the floor of 30. One spread (30) away gains 0.11 years (−2.388 → −2.497), at least 0.1, so the target is 420 + 30 = 450, `years_gained` 0.1 and `age` 26.0 − 0.1 = 25.9. The app does not repeat that arithmetic.

```http
GET /v1/age

HTTP/2 200
content-type: application/json

{ "status": "ok", "age": 26.0, "chronological_age": 29, "delta": -3.0,
  "interval": { "low": 25.9, "high": 27.6, "level": 90 }, "confidence": "high", "trend": -0.4,
  "window": { "from": "2026-08-31", "to": "2026-11-29", "days": 91, "weeks": 13, "valid_weeks": 5, "counted_days": 33 },
  "floor_applied": false, "locked": null,
  "components": [
    { "input": "resting_hr", "value": 60.0, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "steps", "value": 9000, "unit": "steps_per_day", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "sleep_duration", "value": 420, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "heart_zone_minutes", "value": 420, "unit": "min_per_week", "years": -2.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "vo2max", "value": 47.6, "unit": "ml_kg_min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [], "expected": 47.6 },
    { "input": "sleep_regularity", "value": 24.0, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
  ],
  "options": [
    { "input": "heart_zone_minutes", "current": 420, "target": 450, "unit": "min_per_week", "years_gained": 0.1, "age": 25.9 }
  ],
  "history": [
    { "week_end": "2026-11-29", "window_from": "2026-08-31", "status": "ok", "age": 26.0, "chronological_age": 29, "delta": -3.0,
      "interval": { "low": 25.9, "high": 27.6, "level": 90 }, "confidence": "high", "valid_weeks": 5, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 60.0, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 9000, "unit": "steps_per_day", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 420, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 420, "unit": "min_per_week", "years": -2.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": 47.6, "unit": "ml_kg_min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [], "expected": 47.6 },
        { "input": "sleep_regularity", "value": 24.0, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-30T07:04:12Z" },
    { "week_end": "2026-11-22", "window_from": "2026-08-24", "status": "preliminary", "age": 26.2, "chronological_age": 29, "delta": -2.8,
      "interval": { "low": 25.9, "high": 28.3, "level": 90 }, "confidence": "medium", "valid_weeks": 4, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 60.8, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 8800, "unit": "steps_per_day", "years": -0.5, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 425, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 395, "unit": "min_per_week", "years": -2.3, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": 47.6, "unit": "ml_kg_min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [], "expected": 47.6 },
        { "input": "sleep_regularity", "value": 27.0, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-23T06:41:09Z" },
    { "week_end": "2026-11-15", "window_from": "2026-08-17", "status": "preliminary", "age": 26.8, "chronological_age": 29, "delta": -2.2,
      "interval": { "low": 26.4, "high": 29.4, "level": 90 }, "confidence": "medium", "valid_weeks": 3, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 61.5, "unit": "bpm", "years": 0.1, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 8300, "unit": "steps_per_day", "years": -0.2, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 430, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 340, "unit": "min_per_week", "years": -2.2, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": 47.6, "unit": "ml_kg_min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [], "expected": 47.6 },
        { "input": "sleep_regularity", "value": 32.0, "unit": "min", "years": 0.1, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-16T07:12:30Z" },
    { "week_end": "2026-11-08", "window_from": "2026-08-10", "status": "preliminary", "age": 27.2, "chronological_age": 29, "delta": -1.8,
      "interval": { "low": 26.6, "high": 30.6, "level": 90 }, "confidence": "medium", "valid_weeks": 2, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 62.0, "unit": "bpm", "years": 0.1, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 8100, "unit": "steps_per_day", "years": -0.1, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 410, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 300, "unit": "min_per_week", "years": -2.1, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": 47.6, "unit": "ml_kg_min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [], "expected": 47.6 },
        { "input": "sleep_regularity", "value": 36.0, "unit": "min", "years": 0.3, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-09T06:55:48Z" }
  ],
  "model_version": "2026.11.3" }
```

A headline supplied by the latest held week while the live window awaits rescoring.

```http
GET /v1/age

HTTP/2 200
content-type: application/json

{ "status": "preliminary", "age": 44.3, "chronological_age": 41, "delta": 3.3,
  "interval": { "low": 42.5, "high": 46.2, "level": 90 }, "confidence": "medium", "trend": null,
  "window": null, "floor_applied": false, "locked": null,
  "components": [
    {"input": "resting_hr", "value": 67.5, "unit": "bpm", "years": 0.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": []},
    {"input": "steps", "value": 4400, "unit": "steps_per_day", "years": 2.2, "state": "ok", "quality": "measured", "source": "apple_health", "needs": []},
    {"input": "sleep_duration", "value": 335, "unit": "min", "years": 0.7, "state": "ok", "quality": "measured", "source": "apple_health", "needs": []},
    {"input": "heart_zone_minutes", "value": 55, "unit": "min_per_week", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": []},
    {"input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"]},
    {"input": "sleep_regularity", "value": null, "unit": "min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["more_nights"]}
  ],
  "options": [],
  "history": [
    { "week_end": "2026-11-29", "window_from": "2026-08-31", "status": "preliminary", "age": 44.3, "chronological_age": 41, "delta": 3.3,
      "interval": { "low": 42.5, "high": 46.2, "level": 90 }, "confidence": "medium", "valid_weeks": 2, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 67.5, "unit": "bpm", "years": 0.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 4400, "unit": "steps_per_day", "years": 2.2, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 335, "unit": "min", "years": 0.7, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 55, "unit": "min_per_week", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"] },
        { "input": "sleep_regularity", "value": null, "unit": "min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["more_nights"] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-30T06:58:44Z" }
  ],
  "model_version": "2026.11.3" }
```

A `preliminary` age: 2 valid weeks and 6 counted days, a 41-year-old, resting heart rate 68, 4,500 steps, 5.5 hours, 60 minutes (resting heart rate +0.4, steps +2.2, sleep +0.8, together +3.4: older than the calendar age). No `trend`, a wide range, `medium` confidence at best. VO₂ max has no reading and regularity has too few nights, so both are `missing` with their `needs`. All three options are open, ranked by years gained for the effort: sleep, then steps, then heart-zone minutes, although heart-zone minutes gain more years than steps (they are 3 spreads away, steps 1). **Spreads behind the options:** sleep 20 minutes (one spread: 330 → 350 gains 0.53), steps 700 (one spread: 4,500 → 5,200 gains 0.43), heart-zone minutes 30, the floor (1 spread: 90 gains 0.00, as years start at 115; 2: 120 gains 0.07; 3: 150 gains 0.51), so the target is 60 + 3 × 30 = 150. Today is Wednesday, so the headline's window ends yesterday and the stored Sunday row differs from it.

```http
HTTP/2 200
content-type: application/json

{ "status": "preliminary", "age": 44.4, "chronological_age": 41, "delta": 3.4,
  "interval": { "low": 42.7, "high": 46.1, "level": 90 }, "confidence": "medium", "trend": null,
  "window": { "from": "2026-09-02", "to": "2026-12-01", "days": 91, "weeks": 13, "valid_weeks": 2, "counted_days": 6 },
  "floor_applied": false, "locked": null,
  "components": [
    { "input": "resting_hr", "value": 68.0, "unit": "bpm", "years": 0.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "steps", "value": 4500, "unit": "steps_per_day", "years": 2.2, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "sleep_duration", "value": 330, "unit": "min", "years": 0.8, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "heart_zone_minutes", "value": 60, "unit": "min_per_week", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"] },
    { "input": "sleep_regularity", "value": null, "unit": "min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["more_nights"] }
  ],
  "options": [
    { "input": "sleep_duration", "current": 330, "target": 350, "unit": "min", "years_gained": 0.5, "age": 43.9 },
    { "input": "steps", "current": 4500, "target": 5200, "unit": "steps_per_day", "years_gained": 0.4, "age": 44.0 },
    { "input": "heart_zone_minutes", "current": 60, "target": 150, "unit": "min_per_week", "years_gained": 0.5, "age": 43.9 }
  ],
  "history": [
    { "week_end": "2026-11-29", "window_from": "2026-08-31", "status": "preliminary", "age": 44.3, "chronological_age": 41, "delta": 3.3,
      "interval": { "low": 42.5, "high": 46.2, "level": 90 }, "confidence": "medium", "valid_weeks": 2, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 67.5, "unit": "bpm", "years": 0.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 4400, "unit": "steps_per_day", "years": 2.2, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 335, "unit": "min", "years": 0.7, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 55, "unit": "min_per_week", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"] },
        { "input": "sleep_regularity", "value": null, "unit": "min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["more_nights"] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-30T06:58:44Z" }
  ],
  "model_version": "2026.11.3" }
```

A user with no watch at night, a morning check-in only: resting heart rate and heart-zone minutes are `missing`, sleep and regularity are `estimated` from the check-in (`source` `check_in`), steps come from the phone. Three points, so `low` confidence; the age is still shown. The account has `recovery.checkin` on, which is what lets the check-ins complete its days. Today is Monday 2026-11-30, so the window ends on the Sunday 2026-11-29 and the headline equals the newest `history` row. **Spread behind the option:** steps 600 a day (the SD of the weekly means; one spread, 6,800 → 7,400, gains 0.37).

```http
HTTP/2 200
content-type: application/json

{ "status": "ok", "age": 33.8, "chronological_age": 32, "delta": 1.8,
  "interval": { "low": 32.5, "high": 35.3, "level": 90 }, "confidence": "low", "trend": 0.3,
  "window": { "from": "2026-08-31", "to": "2026-11-29", "days": 91, "weeks": 13, "valid_weeks": 5, "counted_days": 31 },
  "floor_applied": false, "locked": null,
  "components": [
    { "input": "resting_hr", "value": null, "unit": "bpm", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["watch_resting_hr"] },
    { "input": "steps", "value": 6800, "unit": "steps_per_day", "years": 0.7, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "sleep_duration", "value": 450, "unit": "min", "years": 0.0, "state": "ok", "quality": "estimated", "source": "check_in", "needs": ["watch_sleep"] },
    { "input": "heart_zone_minutes", "value": null, "unit": "min_per_week", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["daytime_heart_rate"] },
    { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"] },
    { "input": "sleep_regularity", "value": 52.0, "unit": "min", "years": 1.1, "state": "ok", "quality": "estimated", "source": "check_in", "needs": ["watch_sleep"] }
  ],
  "options": [
    { "input": "steps", "current": 6800, "target": 7400, "unit": "steps_per_day", "years_gained": 0.4, "age": 33.4 }
  ],
  "history": [
    { "week_end": "2026-11-29", "window_from": "2026-08-31", "status": "ok", "age": 33.8, "chronological_age": 32, "delta": 1.8,
      "interval": { "low": 32.5, "high": 35.3, "level": 90 }, "confidence": "low", "valid_weeks": 5, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": null, "unit": "bpm", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["watch_resting_hr"] },
        { "input": "steps", "value": 6800, "unit": "steps_per_day", "years": 0.7, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 450, "unit": "min", "years": 0.0, "state": "ok", "quality": "estimated", "source": "check_in", "needs": ["watch_sleep"] },
        { "input": "heart_zone_minutes", "value": null, "unit": "min_per_week", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["daytime_heart_rate"] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"] },
        { "input": "sleep_regularity", "value": 52.0, "unit": "min", "years": 1.1, "state": "ok", "quality": "estimated", "source": "check_in", "needs": ["watch_sleep"] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-30T06:31:27Z" },
    { "week_end": "2026-11-22", "window_from": "2026-08-24", "status": "preliminary", "age": 34.1, "chronological_age": 32, "delta": 2.1,
      "interval": { "low": 32.6, "high": 36.0, "level": 90 }, "confidence": "low", "valid_weeks": 4, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": null, "unit": "bpm", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["watch_resting_hr"] },
        { "input": "steps", "value": 6600, "unit": "steps_per_day", "years": 0.9, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 452, "unit": "min", "years": 0.0, "state": "ok", "quality": "estimated", "source": "check_in", "needs": ["watch_sleep"] },
        { "input": "heart_zone_minutes", "value": null, "unit": "min_per_week", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["daytime_heart_rate"] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"] },
        { "input": "sleep_regularity", "value": 55.0, "unit": "min", "years": 1.2, "state": "ok", "quality": "estimated", "source": "check_in", "needs": ["watch_sleep"] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-23T07:20:05Z" },
    { "week_end": "2026-11-15", "window_from": "2026-08-17", "status": "preliminary", "age": 34.3, "chronological_age": 32, "delta": 2.3,
      "interval": { "low": 32.5, "high": 36.6, "level": 90 }, "confidence": "low", "valid_weeks": 3, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": null, "unit": "bpm", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["watch_resting_hr"] },
        { "input": "steps", "value": 6500, "unit": "steps_per_day", "years": 0.9, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 445, "unit": "min", "years": 0.0, "state": "ok", "quality": "estimated", "source": "check_in", "needs": ["watch_sleep"] },
        { "input": "heart_zone_minutes", "value": null, "unit": "min_per_week", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["daytime_heart_rate"] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"] },
        { "input": "sleep_regularity", "value": 58.0, "unit": "min", "years": 1.4, "state": "ok", "quality": "estimated", "source": "check_in", "needs": ["watch_sleep"] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-16T06:47:51Z" },
    { "week_end": "2026-11-08", "window_from": "2026-08-10", "status": "preliminary", "age": 34.7, "chronological_age": 32, "delta": 2.7,
      "interval": { "low": 32.5, "high": 37.7, "level": 90 }, "confidence": "low", "valid_weeks": 2, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": null, "unit": "bpm", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["watch_resting_hr"] },
        { "input": "steps", "value": 6300, "unit": "steps_per_day", "years": 1.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 455, "unit": "min", "years": 0.0, "state": "ok", "quality": "estimated", "source": "check_in", "needs": ["watch_sleep"] },
        { "input": "heart_zone_minutes", "value": null, "unit": "min_per_week", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["daytime_heart_rate"] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"] },
        { "input": "sleep_regularity", "value": 62.0, "unit": "min", "years": 1.7, "state": "ok", "quality": "estimated", "source": "check_in", "needs": ["watch_sleep"] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-09T07:03:16Z" }
  ],
  "model_version": "2026.11.3" }
```

An account with no `sex` (or `unspecified`) and no weight: no fitness component. `vo2max` is `missing` with `value` `null` (also when the account has a reading: without them the expected value cannot be known), `years` `0.0` and `needs` `["sex", "weight"]`. Nothing else changes, and `confidence` stays `high` (VO₂ max never lowers it). Today is Thursday 2026-12-03, so the window ends on the Wednesday and the stored Sunday row differs from the headline. **Spread behind the option:** heart-zone minutes 40 a week (steps and sleep are on their plateaus; one spread, 340 → 380, gains 0.11, so the target is 380).

```http
HTTP/2 200
content-type: application/json

{ "status": "ok", "age": 33.6, "chronological_age": 36, "delta": -2.4,
  "interval": { "low": 32.7, "high": 35.0, "level": 90 }, "confidence": "high", "trend": -0.1,
  "window": { "from": "2026-09-03", "to": "2026-12-02", "days": 91, "weeks": 13, "valid_weeks": 5, "counted_days": 33 },
  "floor_applied": false, "locked": null,
  "components": [
    { "input": "resting_hr", "value": 54.8, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "steps", "value": 11200, "unit": "steps_per_day", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "sleep_duration", "value": 455, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "heart_zone_minutes", "value": 340, "unit": "min_per_week", "years": -2.2, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["sex", "weight"] },
    { "input": "sleep_regularity", "value": 38.0, "unit": "min", "years": 0.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
  ],
  "options": [
    { "input": "heart_zone_minutes", "current": 340, "target": 380, "unit": "min_per_week", "years_gained": 0.1, "age": 33.5 }
  ],
  "history": [
    { "week_end": "2026-11-29", "window_from": "2026-08-31", "status": "ok", "age": 33.7, "chronological_age": 36, "delta": -2.3,
      "interval": { "low": 32.8, "high": 35.2, "level": 90 }, "confidence": "high", "valid_weeks": 5, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 54.6, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 11000, "unit": "steps_per_day", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 452, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 320, "unit": "min_per_week", "years": -2.1, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["sex", "weight"] },
        { "input": "sleep_regularity", "value": 39.0, "unit": "min", "years": 0.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-30T06:12:09Z" },
    { "week_end": "2026-11-22", "window_from": "2026-08-24", "status": "preliminary", "age": 33.8, "chronological_age": 36, "delta": -2.2,
      "interval": { "low": 32.7, "high": 35.7, "level": 90 }, "confidence": "medium", "valid_weeks": 4, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 54.9, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 10600, "unit": "steps_per_day", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 450, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 310, "unit": "min_per_week", "years": -2.1, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["sex", "weight"] },
        { "input": "sleep_regularity", "value": 41.0, "unit": "min", "years": 0.5, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-23T06:44:33Z" },
    { "week_end": "2026-11-15", "window_from": "2026-08-17", "status": "preliminary", "age": 33.9, "chronological_age": 36, "delta": -2.1,
      "interval": { "low": 32.6, "high": 36.1, "level": 90 }, "confidence": "medium", "valid_weeks": 3, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 55.2, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 10200, "unit": "steps_per_day", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 448, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 300, "unit": "min_per_week", "years": -2.1, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["sex", "weight"] },
        { "input": "sleep_regularity", "value": 42.0, "unit": "min", "years": 0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-16T07:01:58Z" },
    { "week_end": "2026-11-08", "window_from": "2026-08-10", "status": "preliminary", "age": 34.1, "chronological_age": 36, "delta": -1.9,
      "interval": { "low": 32.5, "high": 36.8, "level": 90 }, "confidence": "medium", "valid_weeks": 2, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 55.5, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 9800, "unit": "steps_per_day", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 445, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 290, "unit": "min_per_week", "years": -2.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["sex", "weight"] },
        { "input": "sleep_regularity", "value": 44.0, "unit": "min", "years": 0.7, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-09T06:38:21Z" }
  ],
  "model_version": "2026.11.3" }
```

Heart-zone minutes `limited` (a watch worn mostly at night): the value counts, the component says its number may be low (`needs` `daytime_heart_rate`), and `confidence` is `medium`. This 35-year-old has a VO₂ max above the expected value for her age, sex and weight (38.0 against 35.8, −0.8 years). **Spreads behind the options:** steps 700 a day (one spread, 7,500 → 8,200, gains 0.43) and heart-zone minutes 40 a week (one spread, 250 → 290, gains 0.11); sleep is inside 6 to 9 hours. Steps rank first: 0.43 against 0.11 for one spread each.

```http
HTTP/2 200
content-type: application/json

{ "status": "ok", "age": 32.7, "chronological_age": 35, "delta": -2.3,
  "interval": { "low": 31.6, "high": 34.3, "level": 90 }, "confidence": "medium", "trend": -0.2,
  "window": { "from": "2026-09-04", "to": "2026-12-03", "days": 91, "weeks": 13, "valid_weeks": 5, "counted_days": 32 },
  "floor_applied": false, "locked": null,
  "components": [
    { "input": "resting_hr", "value": 57.0, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "steps", "value": 7500, "unit": "steps_per_day", "years": 0.3, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "sleep_duration", "value": 480, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "heart_zone_minutes", "value": 250, "unit": "min_per_week", "years": -1.9, "state": "limited", "quality": "measured", "source": "apple_health", "needs": ["daytime_heart_rate"] },
    { "input": "vo2max", "value": 38.0, "unit": "ml_kg_min", "years": -0.8, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [], "expected": 35.8 },
    { "input": "sleep_regularity", "value": 33.0, "unit": "min", "years": 0.1, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
  ],
  "options": [
    { "input": "steps", "current": 7500, "target": 8200, "unit": "steps_per_day", "years_gained": 0.4, "age": 32.3 },
    { "input": "heart_zone_minutes", "current": 250, "target": 290, "unit": "min_per_week", "years_gained": 0.1, "age": 32.6 }
  ],
  "history": [
    { "week_end": "2026-11-29", "window_from": "2026-08-31", "status": "ok", "age": 32.9, "chronological_age": 35, "delta": -2.1,
      "interval": { "low": 31.8, "high": 34.6, "level": 90 }, "confidence": "medium", "valid_weeks": 5, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 57.2, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 7400, "unit": "steps_per_day", "years": 0.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 478, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 245, "unit": "min_per_week", "years": -1.9, "state": "limited", "quality": "measured", "source": "apple_health", "needs": ["daytime_heart_rate"] },
        { "input": "vo2max", "value": 38.0, "unit": "ml_kg_min", "years": -0.8, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [], "expected": 35.8 },
        { "input": "sleep_regularity", "value": 34.0, "unit": "min", "years": 0.2, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-30T06:20:41Z" },
    { "week_end": "2026-11-22", "window_from": "2026-08-24", "status": "preliminary", "age": 33.3, "chronological_age": 35, "delta": -1.7,
      "interval": { "low": 32.0, "high": 35.4, "level": 90 }, "confidence": "low", "valid_weeks": 4, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 57.5, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 7300, "unit": "steps_per_day", "years": 0.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 475, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 225, "unit": "min_per_week", "years": -1.6, "state": "limited", "quality": "measured", "source": "apple_health", "needs": ["daytime_heart_rate"] },
        { "input": "vo2max", "value": 38.0, "unit": "ml_kg_min", "years": -0.8, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [], "expected": 35.8 },
        { "input": "sleep_regularity", "value": 36.0, "unit": "min", "years": 0.3, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-23T06:59:12Z" },
    { "week_end": "2026-11-15", "window_from": "2026-08-17", "status": "preliminary", "age": 33.9, "chronological_age": 35, "delta": -1.1,
      "interval": { "low": 32.3, "high": 36.4, "level": 90 }, "confidence": "low", "valid_weeks": 3, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 57.8, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 7200, "unit": "steps_per_day", "years": 0.5, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 470, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 210, "unit": "min_per_week", "years": -1.4, "state": "limited", "quality": "measured", "source": "apple_health", "needs": ["daytime_heart_rate"] },
        { "input": "vo2max", "value": 37.5, "unit": "ml_kg_min", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [], "expected": 35.8 },
        { "input": "sleep_regularity", "value": 38.0, "unit": "min", "years": 0.4, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-16T07:08:37Z" },
    { "week_end": "2026-11-08", "window_from": "2026-08-10", "status": "preliminary", "age": 34.3, "chronological_age": 35, "delta": -0.7,
      "interval": { "low": 32.3, "high": 37.4, "level": 90 }, "confidence": "low", "valid_weeks": 2, "floor_applied": false,
      "components": [
        { "input": "resting_hr", "value": 58.0, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 7000, "unit": "steps_per_day", "years": 0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 470, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 200, "unit": "min_per_week", "years": -1.2, "state": "limited", "quality": "measured", "source": "apple_health", "needs": ["daytime_heart_rate"] },
        { "input": "vo2max", "value": 37.5, "unit": "ml_kg_min", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [], "expected": 35.8 },
        { "input": "sleep_regularity", "value": 41.0, "unit": "min", "years": 0.5, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-09T06:52:03Z" }
  ],
  "model_version": "2026.11.3" }
```

The floor: a 19-year-old (born 2007: `2026 − 2007 = 19`, the first calendar year RYFT Age is served) in a first `preliminary` age, on the best case of the four core inputs (steps −0.6, heart-zone minutes −2.7, together −3.3), would be 15.7 by the sum, so `age` is 18.0, `floor_applied` is `true`, and `delta` and `components` still add up. The range's lower bound is 18.0 as well. Nothing is left to improve, so `options` is `[]`.

```http
HTTP/2 200
content-type: application/json

{ "status": "preliminary", "age": 18.0, "chronological_age": 19, "delta": -3.3,
  "interval": { "low": 18.0, "high": 19.0, "level": 90 }, "confidence": "medium", "trend": null,
  "window": { "from": "2026-08-31", "to": "2026-11-29", "days": 91, "weeks": 13, "valid_weeks": 2, "counted_days": 6 },
  "floor_applied": true, "locked": null,
  "components": [
    { "input": "resting_hr", "value": 56.0, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "steps", "value": 9500, "unit": "steps_per_day", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "sleep_duration", "value": 480, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "heart_zone_minutes", "value": 520, "unit": "min_per_week", "years": -2.7, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
    { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"] },
    { "input": "sleep_regularity", "value": null, "unit": "min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["more_nights"] }
  ],
  "options": [],
  "history": [
    { "week_end": "2026-11-29", "window_from": "2026-08-31", "status": "preliminary", "age": 18.0, "chronological_age": 19, "delta": -3.3,
      "interval": { "low": 18.0, "high": 19.0, "level": 90 }, "confidence": "medium", "valid_weeks": 2, "floor_applied": true,
      "components": [
        { "input": "resting_hr", "value": 56.0, "unit": "bpm", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "steps", "value": 9500, "unit": "steps_per_day", "years": -0.6, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "sleep_duration", "value": 480, "unit": "min", "years": 0.0, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "heart_zone_minutes", "value": 520, "unit": "min_per_week", "years": -2.7, "state": "ok", "quality": "measured", "source": "apple_health", "needs": [] },
        { "input": "vo2max", "value": null, "unit": "ml_kg_min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["vo2max_reading"] },
        { "input": "sleep_regularity", "value": null, "unit": "min", "years": 0.0, "state": "missing", "quality": "missing", "source": null, "needs": ["more_nights"] }
      ], "model_version": "2026.11.3", "computed_at": "2026-11-30T07:15:22Z" }
  ],
  "model_version": "2026.11.3" }
```

Locked, no birth year (no health data was read and no table at all, so `history` is `[]`, always):

```http
HTTP/2 200
content-type: application/json

{ "status": "locked", "age": null, "chronological_age": null, "delta": null, "interval": null, "confidence": null, "trend": null,
  "window": null, "floor_applied": false,
  "locked": { "reason": "birth_year_missing", "progress": null },
  "components": [], "options": [], "history": [], "model_version": null }
```

Locked, not enough data: 1 valid week so far, 2 needed for a preliminary age and 5 for a full one. `history` is `[]` here; an account that once had an age and then stopped syncing still lists its stored weeks.

```http
HTTP/2 200
content-type: application/json

{ "status": "locked", "age": null, "chronological_age": null, "delta": null, "interval": null, "confidence": null, "trend": null,
  "window": { "from": "2026-08-31", "to": "2026-11-29", "days": 91, "weeks": 13, "valid_weeks": 1, "counted_days": 3 },
  "floor_applied": false,
  "locked": { "reason": "not_enough_data", "progress": { "valid_weeks": 1, "weeks_for_preliminary": 2, "weeks_for_full": 5 } },
  "components": [], "options": [], "history": [], "model_version": null }
```

`year(window.to) − birth_year < 19` (born 2008 or later on a read in 2026: `2026 − 2008 = 18`): exactly this body, nothing else. The same answer for a 16-year-old, a 17-year-old and an 18-year-old in the year it turns 18.

```http
HTTP/2 200
content-type: application/json

{"status":"unavailable"}
```

The flag is off for the account (or the server is older): a `404` without a `code`. Hide RYFT Age.

```http
HTTP/2 404
content-type: application/json

{ "error": "…", "request_id": "01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c" }
```

The account's consent is not to a version that names RYFT Age (every account until it consents to 2026-12-01 or a later naming version):

```http
HTTP/2 403
content-type: application/json

{ "error": "…", "code": "consent_required", "request_id": "01a14ffb-0a52-7c3d-8e47-5b0d1e8c7a10" }
```

**What the app does.**

- Offer RYFT Age only while `flags["age.enabled"]` is `true` in the last `GET /v1/config`, and treat a `404` without a `code` as "off": hide it, drop nothing local.
- `403 consent_required`: when `User.consent.policy_version` differs from `GET /v1/config` → `privacy_policy_version`, show the consent screen, `POST /v1/me/consent`, send the request again, then `POST /v1/recompute` for the last 180 days (above). When it already equals it, that version does not name RYFT Age: **show nothing and do not loop** (the January version is the first that does). Never show the age, a number from it or a placeholder before the consent.
- Decode `locked`, `unavailable` and a status you do not know without failing the screen; for `unavailable` show nothing at all. For `locked` show the card with the progress (`not_enough_data`) or the birth-year prompt (`birth_year_missing`).
- Show each component from `years`, `state`, `quality` and `source` (and `needs` for what to do next), never from the value alone; mark `estimated` and `limited` as such; show `confidence` and `interval` together. Never compute or re-round a figure.
- Copy says years and habits ("your habits are worth 3.0 years younger than your calendar age"); it makes no medical statement and no claim about how long anyone lives, and it says RYFT Age compares the user's habits with what is typical. The what-if says it is static.
- The data export reads `history` from this route and `heart_zone_minutes` and `hr_minutes_awake` from the day routes (`DailyScore`). Offer the export before the consent is withdrawn: the withdrawal erases the weekly values and strips the two per-day values from the stored days.
- After a `PATCH /v1/me` that changes `sex`, `weight_kg` or `birth_year`, read `GET /v1/age` again and expect a shorter `history` for a while (the server deleted the stored weeks and rebuilds them); never keep a local copy of it as the truth.
- Analytics events, push payloads and logs carry no RYFT Age value (the server's rule too, D336).

### Coach — the daily brief (D358–D361, served behind the flag)

The brief is one read that says what today asks of the user: a **stance** (`build`, `hold`, `ease`, `recover`, `paused`), the day's strain range, the fuel plan and what changed in it since yesterday, tonight's sleep window, the reasons as codes and numbers, how sure it is, and up to two things the user can do. It joins what the platform already holds (recovery, the training load, the status, the coaching plan, the energy balance) and is **computed on read**: no stored score moves, there is no scoring-model version and no rescore. It is a training guide, not a medical statement: it describes load and habits ("above your usual load", "a suggested range"), and the app's copy never says that something is unsafe or a sign of anything about the body.

**No display text.** The response holds codes and numbers; the app writes every sentence, in the user's language. **Every string enum is open** in responses (a code a later server adds must not fail the screen). **Every field is always present**: a nullable field is `null`, a list is `[]`. Numbers with a fraction may arrive without their decimal point (`6` for `6.0`): decode them as doubles; kcal, grams, minutes and scores are whole numbers.

**Served.** The brief is behind `today.recommendation`, which stays on its allow-list. The decision log export is served regardless of the flag. `GET /v1/coaching/daily-briefing` serves the same plan variant when the flag is on. A server before the implementation answers `404` without a `code` for the brief, as does a server with the flag off for the account. No field asks the entitlement, except `plus` (D366).

#### `GET /v1/coach/brief[?day=YYYY-MM-DD]` — the brief for a day

No body. `day` is the only parameter (an unknown parameter is ignored). An api route under the Conventions: bearer token, rate limits, App Attest and the beta gate (`403 invite_required`, like `GET /v1/days`). There is no consent gate on the read (reads keep working, never a `403 consent_required`), but three inputs count only under a consent: **the fuel pillar** under the Nutrition pilot's check (below), the status (D332) and the decision log (D361, below).

**The fuel pillar needs the Nutrition consent.** The coaching plan, the food log and everything computed from them (`fuel`, the fuel term, `guardrails`, the fuel reasons, `yesterday.energy_kcal` and `energy_target_kcal`, the `fuel_low` shift and the plan's `deficit_paused`, `deficit_loosened` and `carbs_raised` `effect`s) are read only while the account passes the check the Nutrition routes apply (`GET /v1/coaching/daily-briefing` answers `403 consent_required` without it: the current grant is to the privacy version in force, whatever `CONSENT_ENFORCE` says). Without it the brief is still `200`, with `fuel` `null`, `setup.missing` holding `consent`, `confidence.fuel` `missing`, `guardrails` `[]`, no fuel reason, and D331's range moved by the load shift only, as if there were no plan. A profile's contents and a food log kept after a withdrawal are never read for the brief; `setup` still says whether a profile exists (`state`) and lists `consent` with whatever else is missing. **The flag stays on its allow-list until the January privacy version is live** (the owner's decision of 2026-12-03, D358).

**The checks, in this order:**

| # | Check | Answer |
| --- | --- | --- |
| 1 | The bearer token and App Attest (Conventions) | `401`, or `403 app_attest_required`, as on every route |
| 2 | The beta gate | `403 invite_required` |
| 3 | `day` is not a date | `400`; a date outside today − 13 … today (the account's local today) is `422` |
| 4 | `flags["today.recommendation"]` is off for the account | `404` without a `code` |
| 5 | The computation | `200 CoachBrief`; a failed read of the stored days is `503` with `Retry-After: 5` (never a brief from partial data) |

**Which day.**

- `day` absent: the account's local today once today has a **morning input** (a wearable night with a recovery, or a current check-in while `flags["recovery.checkin"]` is on). Before that, yesterday's brief, with `stale: true`, when yesterday had a morning input: it is computed now for yesterday exactly as `?day=` would compute it (not read from the decision log). Otherwise today's brief, with the recovery `missing` (`confidence.recovery`).
- `day` present: that day, `stale` is `false`. A past day's brief is computed now from what is stored for that day and the days before it; it can differ from the decision log's row for that day, which is the brief as it was produced then.

**The status** counts only while the flag is on **and** the account's current consent is to a privacy version that names it (D332): otherwise the stance is never `paused` and no `status_*` reason appears. **The decision log** (D361) is written only under a consent that names it; the brief is served either way, with `yesterday.stance` `null` and `yesterday.effect` `[]` while there is no log row.

`CoachBrief`:

| Field | Type | Notes |
| --- | --- | --- |
| `day` | string | The brief's local day, `YYYY-MM-DD`. |
| `as_of` | timestamp | When the server computed it. |
| `stale` | bool | `true` when `day` is before the account's local today (served before today's morning input, above). Never `true` when the request had `day`. |
| `setup` | `CoachSetup` | Whether the account has what the coaching plan needs. |
| `stance` | string | `build`, `hold`, `ease`, `recover`, `paused`. **Open:** show an unknown value like `hold`. The rules are pure functions (`SCORING.md` → **Daily brief**); the app never derives the stance. |
| `train` | `CoachTrain` | The day's strain range after the brief's shifts. |
| `fuel` | `CoachFuel?` | The day's coaching plan. `null` without a plan (`setup.missing` says why). |
| `recover` | `CoachRecover?` | Tonight's sleep window. `null` without a usual wake time. |
| `reasons` | `[CoachReason]` | Why the brief is what it is, as codes and numbers. Recovery first, then training, then fuel, then the rest. May be `[]`. |
| `confidence` | `CoachConfidence` | How sure the brief is, per pillar and overall. |
| `calibration` | `CoachCalibration?` | Non-null while the training load has no part with 21 days of data, or while the recovery baseline calibrates with `short_history`. |
| `guardrails` | `[CoachGuardrail]` | The fuel guardrails in force on `day`, and what each changed. Usually `[]`. |
| `yesterday` | `CoachYesterday?` | How yesterday went against what it asked for. `null` when yesterday has neither a score row nor a plan. |
| `levers` | `[CoachStep]` | At most two things the user can do, most useful first. Behaviours only. May be `[]`. |
| `plus` | `CoachPlus?` | **The Plus fields (D366; not served yet).** The coach's note and whether it is available: `{note_state, unavailable_reason, note}` (**Coach — the note** below). `null` while `flags["coach.enabled"]` is off for the account, while `coach.note` is not a key of the feature map (`GET /v1/config` → `plus.features`: not offered), **and from every server before the coach service (C2)**: always present, so decode it as optional and read `null` as "no coach note here". **The only field of the brief that depends on RYFT Plus** (D366): outside `plus` a Free and a Plus brief are equal, field by field, so "no field asks the entitlement" holds **except `plus`**. The decision log stores its briefs with `plus` `null` always (the log is the free brief). |

`CoachSetup`: `state` (string: `ready`, `incomplete`, `not_started`; **open**) and `missing` (`[string]`: `birth_year`, `goal`, `height`, `weight`, `nutrition_access`, `consent`; **open**, `[]` when `ready`). `not_started` means the account has neither a goal profile nor a Nutrition-to-Recovery profile; `incomplete` means a profile exists and something in `missing` is not there. `consent`: no current consent to the privacy version in force, so the plan is not read (above); the app offers the consent screen, not the Nutrition setup. Without a plan `fuel` is `null`.

`CoachTrain`:

| Field | Type | Notes |
| --- | --- | --- |
| `strain_target` | `CoachRange?` | The strain range for the day: D331's range (**The strain target** under `GET /v1/days`) after the brief's shifts. `null` when there is no target: stance `paused`, no recovery, or a wearable recovery while the baseline calibrates (D331's `null` rule). |
| `shift` | `[string]` | What moved the range from D331's base, in the order applied. **Open:** `load_above_usual`, `load_below_usual` (the training load, as D331's shift), `fuel_low` (the fuel term: both ends down; only with at least 2 credible, complete intake days of the last 3 completed, i.e. `confidence.fuel` `measured`, it fires on availability `YELLOW` or `RED` computed from complete intake days only, on yesterday's under-fuelled hard day, or on the 3-day energy balance, and `reasons` names which), `availability_red` (the range is then capped to the light range, below). Without those 2 days no fuel signal moves the range or the stance, whatever the plan's availability says. `[]` when nothing moved it. |

`CoachRange`: `min`, `max` (numbers on the 0–21 strain scale, one decimal, `max` = `min` + 4.0 exactly). Both ends are from D331's base `min = 4 + 0.1 × recovery`, `max = min + 4.0`, moved by `shift`: the load shift (−1.5 for `load_above_usual`, +1.0 for `load_below_usual` with a high recovery) and the fuel shift (−1.0 for `fuel_low`), together at most −2.5; the shifts never raise the range above D331's, and on a `fuel_low` day the load's +1.0 is dropped. `availability_red` then caps the shifted range: `max = min(max, 10.0)`, `min = max − 4.0` (never above D331's range). The exact rules and their constants are in `SCORING.md` → **Daily brief**; the app shows the range as served.

`CoachFuel`:

| Field | Type | Notes |
| --- | --- | --- |
| `energy_kcal`, `protein_g`, `carb_g`, `fat_g` | int | The day's targets from the coaching plan (`energy_target_kcal`, `protein_target_g`, `carb_target_g`, `fat_target_g`), rounded to whole numbers. |
| `deficit` | string | `active` (a deficit is running at its target), `loosened` (running at half: the brief's signals say so, below), `paused` (suspended: `deficit_reason` says why) or `none` (the goal has no deficit). **Open:** show an unknown value's numbers as served, without a deficit label. `loosened` never comes from a rest day, from fuel low alone or from the class from the target. |
| `deficit_reason` | string? | Set **exactly when** `deficit` is `paused` or `loosened`, else `null`. The plan's own `deficit_suspended_reason` values (`availability`, `race_window`, `protective`, `rapid_weight_loss`, `macro_floors`; `macro_floors` for the session-derived class, `REST` included, never caused by the class from the target) come first and always mean `paused`. `availability` is also the brief's own value when its availability (complete intake days only) is `RED`, whatever the signals. **`signals`** is the brief's own: two coinciding signals (`loosened`) or three (`paused`), named by `deficit_signals`. **`unknown`** is the brief's own for a saved plan from before D344 (coaching 1.1.0) with `deficit_suspended` `true` and no saved reason: the brief projects a reason in the plan's own order, `availability` when the saved `availability.state` is set and not `GREEN`, else `race_window` when `session_class` is `RACE` or `TAPER_CARB_LOAD`, else `unknown` (a legacy pause whose cause the saved plan does not establish). Such a day is `paused` with `deficit_signals` `[]`, so `deficit_reason` stays non-null exactly when `deficit` is `paused` or `loosened`. `GET /v1/coaching/daily-briefing` is unchanged: its `deficit_suspended_reason` can still be `null` on an old plan. The app shows `unknown` as a pause without a named cause. **Open.** `fuel_low` is **not** a `deficit_reason` (an earlier draft's value, never served): it stays a `shift` and a reason code. |
| `deficit_signals` | `[string]` | The signals that decided a `signals` deficit, in this order: `load_above_usual` (the 7-day load above the usual, `fatigued`), `recovery_low` (the recovery the stance reads is below 34; it is withheld while the baseline calibrates with `short_history`, whereas the `recovery_low` reason code reads the recovery the user sees, so a calibrating day can list the reason without the signal), `fuel_low` (the fuel term). **Open.** Non-empty **only when** `deficit_reason` is `signals` (two values `loosened`, three `paused`); `[]` otherwise, a deficit the plan or `RED` availability paused included, so the app never names a signal that did not decide it. Always present. The rule is in `SCORING.md` → Daily brief → **Deficit decision**. |
| `session_class` | string | The plan's class: `REST`, `ZONE2_LOW`, `MODERATE`, `KEY_HIGH_INTENSITY`, `TAPER_CARB_LOAD`, `RACE`. **Open.** |
| `session_class_source` | string | Where the class came from: `session` (a planned or recorded session), `race` (a race window), `target` (no session and no race window: the class follows the day's `strain_target`, a midpoint below 9 is `ZONE2_LOW`, else `MODERATE`; never `KEY_HIGH_INTENSITY`, `TAPER_CARB_LOAD` or `RACE` from a target. **The class from the target only sets the carbohydrate ceiling within the energy the plan has for the day** (`SCORING.md` → Class from target): it never raises `energy_kcal`, imposes no training floor, never pauses or loosens a deficit and never gives `macro_floors`; on a deficit day the room left after protein and the fat floor binds first, so both classes serve the plan's numbers, and the extra carbohydrate shows only on a loosened, paused or surplus day) or `none` (no target: `REST`). **Open.** |
| `delta` | `CoachFuelDelta?` | Today's plan minus **yesterday's plan as the same read serves it now** (its frozen plan with the variants that count, the energy of yesterday's recorded training included), so `delta.energy_kcal` = `energy_kcal` − `yesterday.energy_target_kcal`. `null` without yesterday's plan. |

`CoachFuelDelta`: `energy_kcal`, `protein_g`, `carb_g`, `fat_g` (ints, signed, today minus yesterday) and `reason` (string, the change that explains most of it: `deficit_paused`, `deficit_loosened`, `deficit_resumed`, `session_class`, `race_window`, `other`; **open**; `deficit_loosened` is the half deficit of a `signals` day, next to `deficit_paused`).

**The deficit decision** (`SCORING.md` → Daily brief → **Deficit decision**; the owner's rule of 2026-12-03). The deficit moves only when signals coincide: fuel low alone, a rest day, a heavy week alone, a poor night alone and a class from the target never pause or loosen it. Only a deficit the frozen plan runs can move. The first applicable row wins:

| # | Condition | `deficit` | `deficit_reason` | `deficit_signals` | Energy |
| --- | --- | --- | --- | --- | --- |
| 1 | the plan's own reason holds (availability outside `GREEN`, race window, protective, rapid weight loss, `macro_floors` for the session-derived class, `REST` included) | `paused` | the plan's | `[]` | the plan's |
| 2 | the brief's availability is `RED` (complete intake days only, `confidence.fuel` `measured`), whatever the signals | `paused` | `availability` | `[]` | maintenance |
| 3 | three signals | `paused` | `signals` | all three | maintenance |
| 4 | two signals | `loosened` | `signals` | the two that hold | maintenance minus half the deficit |
| 5 | at most one signal | `active` | `null` | `[]` | the plan's deficit target |

The signals are `load_above_usual` (the 7-day load above the usual), `recovery_low` (the recovery the stance reads, below 34; none, or withheld while `short_history`, is not low) and `fuel_low` (the fuel term, so only with `confidence.fuel` `measured`). Maintenance keeps the day's measured or planned exercise. The extra energy of a loosened or paused day goes to carbohydrate first: **protein is the same on every variant of a day** and fat stays at the plan's floor until the class's carbohydrate ceiling is reached. A deficit the frozen plan does not run (`none`, or one the plan paused) stays as it is, with `deficit_signals` `[]`.

**`GET /v1/coaching/daily-briefing` serves the same day** (A3, from the same variant; the brief is the only place with the explanation). A **loosened** day has `plan.energy_target_kcal`, `protein_target_g`, `carb_target_g` and `fat_target_g` as the brief's `fuel` has them (the loosened energy and macros), **`deficit_suspended` `false`** and **`deficit_suspended_reason` `null`**, and no new field: the deficit is still running, at half. A **paused** day has `deficit_suspended` `true`; its `deficit_suspended_reason` is the plan's own value, `availability` for the brief's `RED`, and `signals` for three signals (a new value of the open set; an older client shows it as an unknown reason). A frozen past plan does not change, and the Nutrition-to-Recovery budget and the evaluation keep reading the plan without the brief's variants.

`CoachRecover`: `bedtime_from`, `bedtime_to`, `wake` (local `HH:MM`, the account's timezone; `wake` is the usual wake time, `bedtime_from` the planner's full-need bedtime for it, `wake − need_min ÷ efficiency` as `GET /v1/sleep/plan` → `bedtime_100`, floored to the quarter hour, and `bedtime_to` 30 minutes later; either can be after midnight), `need_min` (int, the night's sleep need in whole minutes, as the planner's). The rule is in `SCORING.md` → Daily brief → Sleep window. **The time zone (D369, CB6):** the three times are in the account's time zone, `User.tz`, the zone that also decides `day` and `stale`. The app shows them as given and **never converts them to the phone's zone** (a traveller sees the home bedtime until the account's `tz` changes); they follow a new `tz` once the app sends it (`PATCH /v1/me`).

`CoachReason`:

| Field | Type | Notes |
| --- | --- | --- |
| `code` | string | **Open**; the table below. |
| `pillar` | string? | `training`, `recovery`, `fuel`, or `null` for a status code. **Open.** |
| `value` | number? | The number behind the code, in `unit`. |
| `usual` | number? | The account's usual for the same number, in `unit`. |
| `unit` | string? | `score`, `load_weekly`, `kcal_per_day`, `kcal_per_kg_ffm`. **Open.** |
| `days` | int? | How many days `value` rests on. |
| `quality` | string | `measured` or `estimated`; `missing` is reserved (a pillar that is missing shows in `confidence`, not as a reason). **Open.** |
| `source` | string? | **D369, CB3; served from C2, `null` until then.** Where the recovery the user sees came from: `wearable` or `checkin` for a `recovery_*` code, `null` for every other code. **Open** (show an unknown value like `null`: no source sentence). With `quality` it says why a recovery is `estimated`: `estimated` with `wearable` is the baseline still being short (`calibration`), `estimated` with `checkin` is the morning check-in; `measured` is always `wearable`. A day that has both a wearable night and a check-in shows the wearable's, as the reason does. |

| `code` | `pillar` | `value` | `usual` | `unit` | `days` | `source` |
| --- | --- | --- | --- | --- | --- | --- |
| `recovery_high` (≥ 67), `recovery_medium` (34–66), `recovery_low` (< 34) | `recovery` | the recovery the user sees, 0–100: the wearable's (also while its baseline is short, then `estimated`), else the current check-in's | **From C2 (D369, CB1):** the median of the recovery the user saw over the 28 days before `day` (`SCORING.md` → `R_usual`), a whole number on the `score` scale; `null` with fewer than 7 such days, and while the wearable baseline is short. `null` until C2 | `score` | `null` | `wearable` or `checkin` (from C2) |
| `load_above_usual`, `load_below_usual` | `training` | the acute 7-day load (the parts with 21 days of data added) | the chronic weekly load | `load_weekly` | `null` | `null` |
| `fuel_low` | `fuel` | the mean daily energy balance against the rule-independent plan (`SCORING.md` → `ref`, not `yesterday.energy_target_kcal`), negative below it | `null` | `kcal_per_day` | the days averaged (2 or 3) | `null` |
| `availability_yellow`, `availability_red` | `fuel` | the energy availability | `null` | `kcal_per_kg_ffm` | `null` | `null` |
| `underfueled_yesterday` | `fuel` | yesterday's balance against the rule-independent plan (`ref`), negative | `null` | `kcal_per_day` | 1 | `null` |
| `status_sick`, `status_injured`, `status_travelling`, `status_on_break` | `null` | `null` | `null` | `null` | `null` | `null` |

A status reason has `quality` `measured` (the user set it). The app shows the numbers it is given and never recomputes them.

**`usual` is `null` by design for `fuel_low`, `underfueled_yesterday` and `availability_*` (D369, CB2).** The fuel reasons are measured against the plan (zero balance is the reference) and the availability against fixed bands, not against a personal usual: the Why sheet shows their value without a ruler. It is not a gap. **The recovery's `usual` is not a second baseline** (D369): the score is already relative to the person's baselines, so the usual is the median of the scores the person saw, which is what the ruler's tick means. **A band** (`usual_low`, `usual_high`, CB4) is **not now**: a recovery band needs a definition RYFT has not checked against data, and the load's optimal band is per part (the Fitness tiles) while the reason sums the parts; the ruler draws `usual` as one tick, and the weekly review (C5) revisits it.

**Served from C2.** Until the coach service, `usual` of a `recovery_*` reason and `source` are `null`, **and the examples below show them `null`** (the tests pin the examples against what the server serves today); the recovery reasons as C2 serves them:

<!-- type: []model.CoachReason -->
```json
[
  { "code": "recovery_high", "pillar": "recovery", "value": 72, "usual": 64, "unit": "score", "days": null, "quality": "measured", "source": "wearable" },
  { "code": "recovery_medium", "pillar": "recovery", "value": 52, "usual": 64, "unit": "score", "days": null, "quality": "estimated", "source": "checkin" },
  { "code": "recovery_medium", "pillar": "recovery", "value": 61, "usual": null, "unit": "score", "days": null, "quality": "estimated", "source": "wearable" }
]
```

The first is a build day (wearable, 72 against a usual of 64); the second the ease day's check-in (`estimated` with `checkin`: "from your check-in"); the third the calibrating day (`estimated` with `wearable`, the baseline short, so no usual: "while your baseline builds").

`CoachConfidence`: `overall` (`high`, `medium`, `low`) and one per pillar, `training`, `recovery`, `fuel` (`measured`, `estimated`, `missing`); all **open**. Training is `measured` when a load part has 21 days of data, else `missing` (`estimated` is reserved). Recovery is `measured` for a wearable recovery outside `short_history`, `estimated` for a check-in or a wearable recovery while `short_history`, `missing` without one. Fuel is `measured` with at least 2 credible, complete intake days of the last 3 completed, `missing` otherwise or without a plan (`estimated` is reserved). Overall is `high` when all three are `measured`, `low` when the recovery is `missing` or two pillars are, `medium` otherwise. **A brief with `overall` `low` is never `build`.**

`CoachCalibration`: `load_days` (days of data the larger load part has), `load_days_needed` (21), `nights` (nights of the recovery baseline) and `nights_needed` (7), ints.

`CoachGuardrail`:

| Field | Type | Notes |
| --- | --- | --- |
| `code` | string | `availability_red` or `availability_yellow`. **Open.** |
| `since` | string | `YYYY-MM-DD`: the first day of the guardrail period `day` is in: the run of days the brief's availability (complete intake days, `SCORING.md` → `avail`) is `YELLOW` or `RED`, either (a change between them does not start a new period; a `GREEN` day ends it; an `UNKNOWN` day neither starts nor ends it). So on a `RED` day it can be a day that was `YELLOW`. It can be before the first day the brief listed the guardrail. The read walks the 14 days ending on `day` and reports the first active day found in that window. |
| `changed` | `[string]` | What the guardrail changed in this brief: `target_capped`, `deficit_paused`, `energy_raised`, `carb_floor`. **Open.** |
| `clears_when` | `CoachStep` | The behaviour that ends it, e.g. `eat_to_plan`; `days` is `null` for an availability guardrail (it clears over the availability's own 7-day window). |

`CoachStep`: `code` (string: `eat_to_plan`, `sleep_window`, `easy_day`, `check_in`; **open**) and `days` (int?: for `eat_to_plan` the number of days of eating to the plan; `null` otherwise). Behaviours only: a step never names a number the app has to compute, and never a health value.

`CoachYesterday`:

| Field | Type | Notes |
| --- | --- | --- |
| `strain` | number? | Yesterday's strain (`DailyScore.strain`). |
| `strain_target` | `CoachRange?` | The range yesterday's brief gave (from the decision log; before it, D331's range). `null` without one. Without the Nutrition consent check (below) D331's range for yesterday, never the row's. |
| `energy_kcal` | int? | The energy eaten yesterday (the day's `energy.intake_kcal`). `null` without a food log, and without the Nutrition consent check. |
| `energy_target_kcal` | int? | The target yesterday **closed with**: yesterday's plan as the coaching read serves it now, its variants included (a deficit the brief loosened or paused, the class from the target), the energy of the training that was recorded included. The same plan `fuel.delta` is measured against. It is **not** the reference of the fuel term's balance: that is the rule-independent plan (`SCORING.md` → Daily brief → `ref`), so a variant served yesterday never feeds back into today's `fuel_low` (vector E16). The two differ on a day whose deficit the brief loosened or paused. `null` without the Nutrition consent check. |
| `stance` | string? | Yesterday's stance, from the decision log (A3). `null` before it, without a row, and without the Nutrition consent check. |
| `effect` | `[string]` | What yesterday (its load, its intake, its stored brief) changed in **today's** brief: `target_lowered`, `target_raised`, `deficit_paused`, `deficit_loosened`, `carbs_raised`. **Open.** `deficit_loosened` and `deficit_paused` say that today's deficit is at half or suspended because of what yesterday (with the days before) showed; `[]` without a log row or when nothing changed. It describes today, so it can differ from yesterday's own `stance`. Without the Nutrition consent check only what yesterday's load changed (no `deficit_paused`, no `deficit_loosened`, no `carbs_raised`, no `target_lowered` from the fuel term). |

**`yesterday` and the Nutrition consent check.** A decision row is an earlier read of the plan and the food log, and it survives a change of privacy version (only a withdrawal deletes it, D361). So the check that withholds `fuel` (`setup.missing` `consent`) also withholds what the row and the food log would project into `yesterday`: `strain_target` falls back to D331's range for yesterday, `stance`, `energy_kcal` and `energy_target_kcal` are `null`, `effect` keeps only the load's. The row itself is still stored and still in `GET /v1/coach/decisions` (the user's own export). `SCORING.md` vector E17b: yesterday's `recover` row (6.0–10.0 at recovery 58) under a policy not yet accepted gives `yesterday.strain_target` 9.8–13.8, `stance` `null`, `effect` `[]`.

**What the app can rely on** (each is a rule of the server, pinned by tests there, and holds in every example below):

- `stance` `paused`: `train.strain_target` is `null` and `reasons` holds a `status_*` code.
- `stance` `build`: `train.strain_target` is not `null`, `confidence.overall` is not `low`, `calibration` is `null`, `guardrails` is `[]`, and `train.shift` has none of `load_above_usual`, `fuel_low`, `availability_red`.
- `stance` `recover`: `confidence.fuel` is `measured`, `guardrails` holds `availability_red`, and `train.strain_target`, when not `null`, has `max` ≤ 10.0 (`train.shift` holds `availability_red` only when the cap lowered it; recovery 20 gives 5.0–9.0 with `fuel_low` alone).
- `confidence.recovery` `missing`: `train.strain_target` is `null`, `stance` is not `build`, `reasons` has no `recovery_*` code, and, unless the stance is `paused`, `levers` holds `check_in` while `flags["recovery.checkin"]` is on.
- `stance` `paused`: `levers` is `[]`.
- `calibration` non-null: `confidence.overall` is not `high` and `stance` is not `build`.
- `fuel` `null`: `confidence.fuel` is `missing`.
- `fuel.deficit_reason` is not `null` exactly when `fuel.deficit` is `paused` or `loosened`. `fuel.deficit_signals` is not `[]` exactly when `deficit_reason` is `signals`: two values with `loosened`, three with `paused`, in the order `load_above_usual`, `recovery_low`, `fuel_low`; with `fuel_low` among them `confidence.fuel` is `measured`. `loosened` always has `deficit_reason` `signals`.
- `confidence.fuel` `missing`: `stance` is not `recover`, `train.shift` has neither `fuel_low` nor `availability_red`, `guardrails` is `[]`, and `reasons` has no `fuel` code (no log, no signal: the plan's availability alone never moves the brief). `fuel`, when not `null`, is still the plan as the plan computes it, so its `deficit_reason` can be `availability` with no guardrail listed: show it as the plan's own pause, without a guardrail.
- `setup.missing` holds `consent`: `fuel` is `null`, and `yesterday`, when not `null`, has `stance`, `energy_kcal` and `energy_target_kcal` `null` and none of `deficit_paused`, `deficit_loosened` and `carbs_raised` in `effect`.
- `guardrails` is not `[]`: `confidence.fuel` is `measured`. The brief's availability reads complete intake days only, so `fuel.deficit_reason` `availability` (the plan's own pause, from every credible day) can come with `guardrails` `[]` even when `confidence.fuel` is `measured` (`SCORING.md` vector E15d).

**Examples.** All nine are real shapes of the same response, decoded strictly by the tests and by the Swift mirror (`scripts/check_swift.sh`, the fixture step). Dates are 2027-01-18 (a Monday) unless said. The stance, range, shift, class and its source, confidence, levers and guardrails follow `SCORING.md`'s vectors; the gram and kcal figures are illustrative (no body mass is given, so they are not solver output) and only their signs and reasons are pinned, except the ease day's fuel block, which is `SCORING.md` F2's, pinned against the plan's solver.

A build day: recovery 72 from a wearable night, the load as usual, the plan measured. The class follows the day's range (`MODERATE`), which adds 40 g of carbohydrate against yesterday's plan.

<!-- type: model.CoachBrief -->
```json
{
  "day": "2027-01-18",
  "as_of": "2027-01-18T06:42:17Z",
  "stale": false,
  "setup": { "state": "ready", "missing": [] },
  "stance": "build",
  "train": { "strain_target": { "min": 11.2, "max": 15.2 }, "shift": [] },
  "fuel": { "energy_kcal": 2395, "protein_g": 130, "carb_g": 300, "fat_g": 75,
            "deficit": "none", "deficit_reason": null, "deficit_signals": [],
            "session_class": "MODERATE", "session_class_source": "target",
            "delta": { "energy_kcal": 90, "protein_g": 0, "carb_g": 40, "fat_g": -8, "reason": "session_class" } },
  "recover": { "bedtime_from": "22:00", "bedtime_to": "22:30", "wake": "06:45", "need_min": 465 },
  "reasons": [
    { "code": "recovery_high", "pillar": "recovery", "value": 72, "usual": null, "unit": "score", "days": null, "quality": "measured", "source": null }
  ],
  "confidence": { "overall": "high", "training": "measured", "recovery": "measured", "fuel": "measured" },
  "calibration": null,
  "guardrails": [],
  "yesterday": { "strain": 11.6, "strain_target": { "min": 10.9, "max": 14.9 }, "energy_kcal": 2290, "energy_target_kcal": 2305,
                 "stance": "build", "effect": [] },
  "levers": [],
  "plus": null
}
```

An ease day: recovery 52 from a morning check-in (`estimated`), the 7-day load above the usual (810 against 600), and 640 kcal a day under the plan for 3 days. Both shifts apply (−1.5 and −1.0 from D331's 9.2–13.2), and the plan's class follows the lowered range (`ZONE2_LOW`). Two signals coincide, `load_above_usual` and `fuel_low` (recovery 52 is not low), so the deficit that was running (the plan's availability is `GREEN`) is **loosened** to half: 250 kcal instead of the 500 kcal cap, all of it carbohydrate (`SCORING.md` F2's fuel block: a 90 kg body with 70 kg of fat-free mass, the frozen plan 2,650 kcal; protein unchanged at 182 g). Fuel low alone would have left the deficit as it was. Eating to the plan for 2 days brings the 3-day balance back within its margin.

<!-- type: model.CoachBrief -->
```json
{
  "day": "2027-01-18",
  "as_of": "2027-01-18T07:05:44Z",
  "stale": false,
  "setup": { "state": "ready", "missing": [] },
  "stance": "ease",
  "train": { "strain_target": { "min": 6.7, "max": 10.7 }, "shift": ["load_above_usual", "fuel_low"] },
  "fuel": { "energy_kcal": 2900, "protein_g": 182, "carb_g": 398, "fat_g": 64,
            "deficit": "loosened", "deficit_reason": "signals", "deficit_signals": ["load_above_usual", "fuel_low"],
            "session_class": "ZONE2_LOW", "session_class_source": "target",
            "delta": { "energy_kcal": 250, "protein_g": 0, "carb_g": 50, "fat_g": 5, "reason": "deficit_loosened" } },
  "recover": { "bedtime_from": "21:15", "bedtime_to": "21:45", "wake": "06:30", "need_min": 495 },
  "reasons": [
    { "code": "recovery_medium", "pillar": "recovery", "value": 52, "usual": null, "unit": "score", "days": null, "quality": "estimated", "source": null },
    { "code": "load_above_usual", "pillar": "training", "value": 810, "usual": 600, "unit": "load_weekly", "days": null, "quality": "measured", "source": null },
    { "code": "fuel_low", "pillar": "fuel", "value": -640, "usual": null, "unit": "kcal_per_day", "days": 3, "quality": "measured", "source": null }
  ],
  "confidence": { "overall": "medium", "training": "measured", "recovery": "estimated", "fuel": "measured" },
  "calibration": null,
  "guardrails": [],
  "yesterday": { "strain": 15.8, "strain_target": { "min": 10.6, "max": 14.6 }, "energy_kcal": 2010, "energy_target_kcal": 2650,
                 "stance": "hold", "effect": ["target_lowered", "deficit_loosened"] },
  "levers": [ { "code": "eat_to_plan", "days": 2 }, { "code": "sleep_window", "days": null } ],
  "plus": null
}
```

Calibrating: day 9 of the 21 load days and 4 of the 7 nights. The wearable recovery (61) is `estimated` while the baseline is short, so D331 gives no range; no food log, so the fuel pillar is `missing`, and with the training pillar missing too the overall is `low`. The plan has no target to follow: `REST`, source `none`. Four nights are enough for a usual wake time, so the sleep window is there and is the one lever.

<!-- type: model.CoachBrief -->
```json
{
  "day": "2027-01-18",
  "as_of": "2027-01-18T06:58:03Z",
  "stale": false,
  "setup": { "state": "ready", "missing": [] },
  "stance": "hold",
  "train": { "strain_target": null, "shift": [] },
  "fuel": { "energy_kcal": 2020, "protein_g": 120, "carb_g": 250, "fat_g": 60,
            "deficit": "none", "deficit_reason": null, "deficit_signals": [],
            "session_class": "REST", "session_class_source": "none", "delta": null },
  "recover": { "bedtime_from": "21:45", "bedtime_to": "22:15", "wake": "06:45", "need_min": 480 },
  "reasons": [
    { "code": "recovery_medium", "pillar": "recovery", "value": 61, "usual": null, "unit": "score", "days": null, "quality": "estimated", "source": null }
  ],
  "confidence": { "overall": "low", "training": "missing", "recovery": "estimated", "fuel": "missing" },
  "calibration": { "load_days": 9, "load_days_needed": 21, "nights": 4, "nights_needed": 7 },
  "guardrails": [],
  "yesterday": { "strain": 7.4, "strain_target": null, "energy_kcal": null, "energy_target_kcal": null, "stance": null, "effect": [] },
  "levers": [ { "code": "sleep_window", "days": null } ],
  "plus": null
}
```

Paused: the status is `sick` (counted: the flag is on and the consent names it). No range, the plan is the protective one (the deficit paused with `protective`, class `REST`), and the reasons still show the recovery.

<!-- type: model.CoachBrief -->
```json
{
  "day": "2027-01-18",
  "as_of": "2027-01-18T06:35:50Z",
  "stale": false,
  "setup": { "state": "ready", "missing": [] },
  "stance": "paused",
  "train": { "strain_target": null, "shift": [] },
  "fuel": { "energy_kcal": 2190, "protein_g": 130, "carb_g": 260, "fat_g": 70,
            "deficit": "paused", "deficit_reason": "protective", "deficit_signals": [],
            "session_class": "REST", "session_class_source": "none",
            "delta": { "energy_kcal": 180, "protein_g": 0, "carb_g": 45, "fat_g": 0, "reason": "deficit_paused" } },
  "recover": { "bedtime_from": "21:00", "bedtime_to": "21:30", "wake": "06:30", "need_min": 510 },
  "reasons": [
    { "code": "recovery_low", "pillar": "recovery", "value": 31, "usual": null, "unit": "score", "days": null, "quality": "measured", "source": null },
    { "code": "status_sick", "pillar": null, "value": null, "usual": null, "unit": null, "days": null, "quality": "measured", "source": null }
  ],
  "confidence": { "overall": "medium", "training": "measured", "recovery": "measured", "fuel": "missing" },
  "calibration": null,
  "guardrails": [],
  "yesterday": { "strain": 8.4, "strain_target": { "min": 10.2, "max": 14.2 }, "energy_kcal": 1960, "energy_target_kcal": 2010,
                 "stance": "hold", "effect": [] },
  "levers": [],
  "plus": null
}
```

A guardrail day: energy availability 24 kcal per kg of fat-free mass since 2027-01-16 (`availability_red`). RED availability is a fuel-low signal, so D331's range for recovery 58 (9.8–13.8) first moves down by the fuel shift (8.8–12.8) and is then capped to the light range, 6.0–10.0, which makes the class `ZONE2_LOW`; the deficit is paused, the energy raised and the carbohydrate floor applies. The step that clears it is eating to the plan; `days` is `null` because availability clears over its own 7-day window, not a count the brief can promise.

<!-- type: model.CoachBrief -->
```json
{
  "day": "2027-01-18",
  "as_of": "2027-01-18T06:47:29Z",
  "stale": false,
  "setup": { "state": "ready", "missing": [] },
  "stance": "recover",
  "train": { "strain_target": { "min": 6.0, "max": 10.0 }, "shift": ["fuel_low", "availability_red"] },
  "fuel": { "energy_kcal": 2480, "protein_g": 140, "carb_g": 300, "fat_g": 80,
            "deficit": "paused", "deficit_reason": "availability", "deficit_signals": [],
            "session_class": "ZONE2_LOW", "session_class_source": "target",
            "delta": { "energy_kcal": 80, "protein_g": 0, "carb_g": 20, "fat_g": 0, "reason": "other" } },
  "recover": { "bedtime_from": "21:30", "bedtime_to": "22:00", "wake": "06:45", "need_min": 495 },
  "reasons": [
    { "code": "recovery_medium", "pillar": "recovery", "value": 58, "usual": null, "unit": "score", "days": null, "quality": "measured", "source": null },
    { "code": "availability_red", "pillar": "fuel", "value": 24, "usual": null, "unit": "kcal_per_kg_ffm", "days": null, "quality": "measured", "source": null }
  ],
  "confidence": { "overall": "high", "training": "measured", "recovery": "measured", "fuel": "measured" },
  "calibration": null,
  "guardrails": [
    { "code": "availability_red", "since": "2027-01-16",
      "changed": ["target_capped", "deficit_paused", "energy_raised", "carb_floor"],
      "clears_when": { "code": "eat_to_plan", "days": null } }
  ],
  "yesterday": { "strain": 5.2, "strain_target": { "min": 6.0, "max": 10.0 }, "energy_kcal": 1890, "energy_target_kcal": 2400,
                 "stance": "recover", "effect": ["target_lowered", "deficit_paused"] },
  "levers": [ { "code": "eat_to_plan", "days": null }, { "code": "sleep_window", "days": null } ],
  "plus": null
}
```

No food log: recovery 70, the plan is there, but no intake was logged, so `confidence.fuel` is `missing` and the overall `medium`. The brief still builds.

<!-- type: model.CoachBrief -->
```json
{
  "day": "2027-01-18",
  "as_of": "2027-01-18T06:31:48Z",
  "stale": false,
  "setup": { "state": "ready", "missing": [] },
  "stance": "build",
  "train": { "strain_target": { "min": 11.0, "max": 15.0 }, "shift": [] },
  "fuel": { "energy_kcal": 2540, "protein_g": 150, "carb_g": 305, "fat_g": 80,
            "deficit": "none", "deficit_reason": null, "deficit_signals": [],
            "session_class": "MODERATE", "session_class_source": "target",
            "delta": { "energy_kcal": 120, "protein_g": 0, "carb_g": 30, "fat_g": 0, "reason": "session_class" } },
  "recover": { "bedtime_from": "21:45", "bedtime_to": "22:15", "wake": "06:30", "need_min": 465 },
  "reasons": [
    { "code": "recovery_high", "pillar": "recovery", "value": 70, "usual": null, "unit": "score", "days": null, "quality": "measured", "source": null }
  ],
  "confidence": { "overall": "medium", "training": "measured", "recovery": "measured", "fuel": "missing" },
  "calibration": null,
  "guardrails": [],
  "yesterday": { "strain": 10.2, "strain_target": { "min": 10.6, "max": 14.6 }, "energy_kcal": null, "energy_target_kcal": 2420,
                 "stance": "hold", "effect": [] },
  "levers": [],
  "plus": null
}
```

Not set up: no goal and no Nutrition-to-Recovery profile, so there is no plan (`fuel` is `null`) and `setup` names what is missing. Recovery 55 gives D331's range, 9.5–13.5, and `hold`.

<!-- type: model.CoachBrief -->
```json
{
  "day": "2027-01-18",
  "as_of": "2027-01-18T06:50:12Z",
  "stale": false,
  "setup": { "state": "not_started", "missing": ["goal", "height", "weight"] },
  "stance": "hold",
  "train": { "strain_target": { "min": 9.5, "max": 13.5 }, "shift": [] },
  "fuel": null,
  "recover": { "bedtime_from": "21:45", "bedtime_to": "22:15", "wake": "07:00", "need_min": 495 },
  "reasons": [
    { "code": "recovery_medium", "pillar": "recovery", "value": 55, "usual": null, "unit": "score", "days": null, "quality": "measured", "source": null }
  ],
  "confidence": { "overall": "medium", "training": "measured", "recovery": "measured", "fuel": "missing" },
  "calibration": null,
  "guardrails": [],
  "yesterday": { "strain": 8.6, "strain_target": { "min": 9.2, "max": 13.2 }, "energy_kcal": null, "energy_target_kcal": null,
                 "stance": "hold", "effect": [] },
  "levers": [ { "code": "sleep_window", "days": null } ],
  "plus": null
}
```

Stale: served at 05:10 on 2027-01-18, before the morning input, so it is the brief of the day before, `stale: true`. The app shows it as yesterday's and asks again when the night arrives.

<!-- type: model.CoachBrief -->
```json
{
  "day": "2027-01-17",
  "as_of": "2027-01-18T05:10:00Z",
  "stale": true,
  "setup": { "state": "ready", "missing": [] },
  "stance": "build",
  "train": { "strain_target": { "min": 10.9, "max": 14.9 }, "shift": [] },
  "fuel": { "energy_kcal": 2305, "protein_g": 130, "carb_g": 260, "fat_g": 83,
            "deficit": "none", "deficit_reason": null, "deficit_signals": [],
            "session_class": "ZONE2_LOW", "session_class_source": "session", "delta": null },
  "recover": { "bedtime_from": "22:00", "bedtime_to": "22:30", "wake": "06:45", "need_min": 465 },
  "reasons": [
    { "code": "recovery_high", "pillar": "recovery", "value": 69, "usual": null, "unit": "score", "days": null, "quality": "measured", "source": null }
  ],
  "confidence": { "overall": "high", "training": "measured", "recovery": "measured", "fuel": "measured" },
  "calibration": null,
  "guardrails": [],
  "yesterday": { "strain": 10.4, "strain_target": { "min": 10.4, "max": 14.4 }, "energy_kcal": null, "energy_target_kcal": null,
                 "stance": "hold", "effect": [] },
  "levers": [],
  "plus": null
}
```

No recovery: a phone-only night and no check-in, so the recovery pillar is `missing`: no range, `hold`, the overall `low`, and the one thing that helps is the morning check-in.

<!-- type: model.CoachBrief -->
```json
{
  "day": "2027-01-18",
  "as_of": "2027-01-18T06:20:31Z",
  "stale": false,
  "setup": { "state": "ready", "missing": [] },
  "stance": "hold",
  "train": { "strain_target": null, "shift": [] },
  "fuel": { "energy_kcal": 2215, "protein_g": 125, "carb_g": 260, "fat_g": 75,
            "deficit": "active", "deficit_reason": null, "deficit_signals": [],
            "session_class": "REST", "session_class_source": "none",
            "delta": { "energy_kcal": -240, "protein_g": 0, "carb_g": -60, "fat_g": 0, "reason": "deficit_resumed" } },
  "recover": { "bedtime_from": "22:00", "bedtime_to": "22:30", "wake": "07:00", "need_min": 480 },
  "reasons": [],
  "confidence": { "overall": "low", "training": "measured", "recovery": "missing", "fuel": "measured" },
  "calibration": null,
  "guardrails": [],
  "yesterday": { "strain": 9.9, "strain_target": { "min": 9.8, "max": 13.8 }, "energy_kcal": 2390, "energy_target_kcal": 2455,
                 "stance": "hold", "effect": [] },
  "levers": [ { "code": "check_in", "days": null } ],
  "plus": null
}
```

**In every example above** `plus` is `null` (no coach note on the account) and the recovery reasons' `usual` and `source` are `null`, as the server serves them until C2; the C2 values are in the reason table's example, and a brief with a note is in **Coach — the note** below.

**Unknown values.** Every string above is open. An unknown `stance` shows like `hold` (the range if `train.strain_target` is not `null`, else no range); an unknown `reasons[].code` is left out of the Why sheet (its numbers are not shown on their own); an unknown `levers[].code` is left out; an unknown `session_class` shows the plan's numbers without its name; an unknown `setup.state` is treated as `incomplete`. A `404` without a `code` hides the brief:

```http
HTTP/2 404
content-type: application/json

{ "error": "…", "request_id": "01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c" }
```

**What the app does.**

- Offer the brief only while `flags["today.recommendation"]` is `true` in the last `GET /v1/config`, and treat a `404` without a `code` as "off": hide it, drop nothing local, keep showing the fixed band and the plain Today as today.
- Decode every field as optional and every enum as an open string (the mirror's structs); never fail the screen on an unknown value.
- Build the card, the Why sheet and the notifications from the nine examples above before the server serves it (A4). Write every sentence in the app: the server sends none.
- Show the strain range as served, as "a suggested range" (never "target you must keep to", never that exceeding it is unsafe); never compute, shift or round a figure.
- Show `confidence` with the stance: `estimated` and `missing` are said in words ("based on your check-in", "no recovery yet"), and `calibration` as progress ("day 9 of 21").
- `stale: true`: show it as the previous day's brief, and read again when the morning input arrives (a refresh push, `GET /v1/me/sync`).
- Copy stays with load, habits and plans ("above your usual load", "under your plan for 3 days"). It makes no medical statement, names no injury or diagnosis, and does not say why a body feels as it does. Analytics events, push payloads and logs carry no brief value (the server's rule too).
- **Why the fuel pillar is `missing` (D369, CB5; no new field; Codex r1 on #330).** With `fuel` not `null` and no `consent` in `setup.missing`, the logs were not enough: say so generically ("not enough complete food days yet"), **whatever `yesterday` says**. Never say "no food logged yesterday": the brief has no signal that says whether anything was logged, and `yesterday.energy_kcal` is `null` both for a day without a food log and for a day whose logged meals carry no energy value (an item without kcal). With `consent` in `setup.missing` the pillar is missing because of the consent: offer the consent, not a food log.
- **The Why sheet's ruler (D369, CB1, CB2, CB4).** Draw it from `value` and `usual` when `usual` is not `null`, and show the value alone when it is `null` (always for the fuel reasons and `availability_*`; for a recovery while it is fewer than 7 days or the baseline is short, and everywhere until C2). A band is not now (above).
- **Why a recovery is `estimated` (D369, CB3).** Read `reasons[].source` with `quality`: `estimated` + `wearable` → "while your baseline builds"; `estimated` + `checkin` → "from your check-in"; `source` `null` (a server before C2) → the plain "estimated" without a cause. Never guess the cause from `calibration`.
- **The sleep window's times are the account's (CB6):** show `recover.*` as given, without converting to the phone's time zone.
- **The note is `plus` (D366):** `plus` `null` → no note block; otherwise **Coach — the note** below. Everything above is complete without it.

#### `GET /v1/coach/decisions?from=YYYY-MM-DD&to=YYYY-MM-DD` — the decision log (D361)

The server keeps what each brief said and what the day turned out to be, one row per account and day, so the user can see their own history and take it with them (GDPR Art. 15 and 20). This is the history and the export of that log. Both parameters are optional; the default is the 30 days ending today (local), as `GET /v1/days`. Returns `[CoachDecision]`, oldest `day` first, `[]` when there are none. `400` on a malformed date; `422` when `from > to` or the range is over 400 days (`to − from`).

**Whatever the flag**, and outside the beta gate (never `invite_required`; like `GET /v1/me/status`), so the export keeps working when the brief is off or the account's access ends. A server older than the implementation answers `404` without a `code` (an unknown route): then there is nothing to export.

**Rows exist only under a consent to a privacy version that names the decision log** (D361). No privacy version names it yet; the January version will, and until it is in force the server writes no row for anyone, so the answer is `[]`. **A withdrawal of the consent deletes the rows** (and the work still pending for them: a later consent never brings an erased day back, D361), and so does deleting the account, so the app offers the export before either (`DELETE /v1/me/consent`, `DELETE /v1/me`). **A row is kept 400 days** (its `day` older than today − 399 is deleted), so one request with `from` = today − 399 and `to` = today returns everything stored: the export asks for exactly that, not the 30-day default.

`CoachDecision`:

| Field | Type | Notes |
| --- | --- | --- |
| `day` | string | The local day the brief was for. |
| `brief` | `CoachBrief` | The brief as it was produced and stored, every field as above (`stale` is `false`: a row is written when the day's own brief is produced). |
| `model_version` | string | The scoring model the numbers came from (`GET /v1/model`), e.g. `2026.12.3`. |
| `coaching_version` | string | The coaching plan's version that produced the fuel block, e.g. `1.2.0`. |
| `written_at` | timestamp | When the row was written. |
| `outcome` | `CoachOutcome?` | What the day turned out to be. `null` until the day is over (the next day's first final scoring, or at the latest the end of the next day, D361). |

`CoachOutcome`: `strain` (number?), `energy_kcal` (int?), `energy_target_kcal` (int?: the target the day closed with, as `CoachYesterday`), `athlete_status` (string?: the status that covered the day **as it counted** (D332: the flag on and a consent that names the status), `null` for normal and for a status that did not count; **open**) and `final_at` (timestamp: when the outcome was written).

<!-- type: []model.CoachDecision -->
```json
[
  {
    "day": "2027-01-17",
    "brief": {
      "day": "2027-01-17",
      "as_of": "2027-01-17T06:38:52Z",
      "stale": false,
      "setup": { "state": "ready", "missing": [] },
      "stance": "build",
      "train": { "strain_target": { "min": 10.9, "max": 14.9 }, "shift": [] },
      "fuel": { "energy_kcal": 2235, "protein_g": 130, "carb_g": 260, "fat_g": 75,
                "deficit": "none", "deficit_reason": null, "deficit_signals": [],
                "session_class": "ZONE2_LOW", "session_class_source": "session", "delta": null },
      "recover": { "bedtime_from": "22:00", "bedtime_to": "22:30", "wake": "06:45", "need_min": 465 },
      "reasons": [
        { "code": "recovery_high", "pillar": "recovery", "value": 69, "usual": null, "unit": "score", "days": null, "quality": "measured", "source": null }
      ],
      "confidence": { "overall": "high", "training": "measured", "recovery": "measured", "fuel": "measured" },
      "calibration": null,
      "guardrails": [],
      "yesterday": { "strain": 10.4, "strain_target": { "min": 10.4, "max": 14.4 }, "energy_kcal": null, "energy_target_kcal": null,
                     "stance": "hold", "effect": [] },
      "levers": [],
      "plus": null
    },
    "model_version": "2026.12.3",
    "coaching_version": "1.2.0",
    "written_at": "2027-01-17T06:38:53Z",
    "outcome": { "strain": 11.6, "energy_kcal": 2290, "energy_target_kcal": 2305, "athlete_status": null, "final_at": "2027-01-18T06:42:18Z" }
  }
]
```

**What the app does.** Offer the history and the export only from a server that serves the route (a `404` without a `code` hides them). Add the rows to the data export and offer the export before a consent is withdrawn. Never show another day's row as today's.

#### Coach — the note (RYFT Plus; D366–D368, not served yet)

The coach's note is two or three sentences on the brief card that connect today's training, recovery and fuel, written by a language model. **The model writes, RYFT calculates** (D366): every number in a note is the platform's. The model never writes a number; it places **references** into its sentences, and the server resolves each reference to the value and unit it points at, so the note is stored and served as segments of text and numbers (below). **Nothing here is served yet:** the contract comes first so that the app can build the note block and the consent against the examples (package C4); the coach service (C2) serves it, and until then `CoachBrief.plus` is `null`, `POST /v1/coach/note` and `GET /v1/coach/notes` answer `404` without a `code`. Writing and serving the note is behind `flags["coach.enabled"]` (enabled, 0 %, an empty allow-list) and the feature `coach.note` in the feature map (`GET /v1/config` → `plus.features`, D362): **the key absent**, the note is not offered (`plus` `null`, `POST /v1/coach/note` `404` without a `code`, no model call), **while `GET /v1/coach/notes` keeps exporting the retained notes** (from C2 on, whatever the flag and the map say, so a user can always take their notes before a withdrawal; Codex r2 on #330, finding 5); **`false`**, it is free for every account; **`true`**, it needs RYFT Plus (`plus_required`). The route, the brief and the gateway read the same map with the same check (Codex r1 on #330); `flags["plus.enabled"]` never gates the note, it only decides whether the Plus introduction may be shown. **No read waits for a model:** the brief is served at once, with `plus.note_state` `pending` while a note is being written, and the app reads it again. The note is never needed: the brief is complete without it, and a day with no note looks like a day before the coach. What may be sent to the model, when, and what is checked before a text is kept (the eleven gates, the validator, the prompt's fixed rules) is in [`docs/COACH.md`](COACH.md); this section is what the app sees.

**Every string enum here is open** (`note_state`, `unavailable_reason`, `kind`, `language`, `generated_by`, `unit`, `stance`), like the rest of the brief: a value a later server adds must not fail the screen. **Every field is always present** (a nullable one is `null`, a list is `[]`). The one closed set is a request's: `CoachNotePost.language`.

`CoachBrief.plus` is `CoachPlus`:

| Field | Type | Notes |
| --- | --- | --- |
| `note_state` | string | One state at a time. **Open:** show an unknown value like `outdated` (no text, no offer). `ready`: a current note is stored, `note` is set. `pending`: a note is being written (queued by the morning brief or by `POST /v1/coach/note`); read the brief again. It never lasts: when the work fails (a timeout or an error after its one retry) or has not finished within 10 minutes, the state is `none` again. `none`: no note has been written for `day` and a gate would allow one: the app may offer "write today's note" (today's brief only). `outdated`: a note is stored but no longer matches the brief (below); no text is served, and the app may offer to write it again (today only). `discarded`: the checks rejected the model's text and its one retry; **no further attempt that day and no text**. `unavailable`: a gate is closed, `unavailable_reason` says which first. |
| `unavailable_reason` | string? | Non-null **exactly when** `note_state` is `unavailable`, else `null`. The first closed gate, in this order: `age` (no birth year, or the user is under 19 in the account's local year: show nothing, and no Plus introduction for the note), `plus_required` (`coach.note` is `true` in the feature map and the account has no RYFT Plus: the Plus introduction, only while `flags["plus.enabled"]` says; never when the map makes the note free), `consent_required` (no current health-data consent to the version in force: the consent screen), `ai_consent_required` (the AI choice is not a `granted` to a version that names the coach: **the AI consent**, below), `stance_paused` (the stance is `paused`, a counted status: no note is written on such a day, D366; show nothing), `recent_pause` (today's plan is the protective one, or one of the three days before today was paused by a status or had a protective plan: the brief's fuel numbers still carry that day, so no model is called for today, D366, Codex r2 on #330; it clears on its own on the fourth day; show nothing), `budget` (the account's daily or monthly number of calls is spent: show nothing; the day's counter resets), `off` (the service is switched off or at its monthly ceiling: show nothing). **Open:** for an unknown value show nothing and offer nothing. |
| `note` | `CoachNote?` | Non-null **exactly when** `note_state` is `ready`. |

A stored, current note stays `ready` when a gate closes afterwards (D362: when Plus ends, nothing is deleted and only new work stops), **except** after a withdrawal of the health-data consent or of the AI consent, which deletes the notes (D367). `plus` is read for the brief's `day`: a note written for another day is never shown, and on a brief that is not for the account's local today (`stale` or `?day=`) a day without a note is `none` and the app offers nothing, because `POST /v1/coach/note` writes today's note only.

**When a note is written.** Automatically, at most once a day, when the day's morning brief is produced and its stance differs from yesterday's stance in the decision log (so not before the January privacy version names the log, D361: no decision row for yesterday, no automatic note); and on request (`POST /v1/coach/note`). Never on a read, and **never on a `paused` day** (D366). One note per account, day and kind; a ready note is never written again, an `outdated` one can be written again on request within the budget.

`CoachNote` (in `plus.note`, and `GET /v1/coach/notes`):

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | The stored note's id. |
| `day` | string | The local day the note was written for, `YYYY-MM-DD`. |
| `kind` | string | `daily`. **Open** (the weekly review adds its own, C5). |
| `language` | string | `en` or `de`, the language the text is written in. **Open.** It is `de` when the account's newest registered device's `locale` (`POST /v1/devices/{id}/push`) starts with `de`, else `en`, unless the request named one. The app shows the text as written: it never translates a note. |
| `stance` | string | The brief's `stance` the note was written for (open, as `CoachBrief.stance`). |
| `segments` | `[CoachNoteSegment]` | The note, in order: text and references to numbers. At least one, at most 12. |
| `generated_by` | string | `ai`: written by a language model. **Open;** `ryft` is reserved for fixed standard texts a later feature (Ask) will serve, which no model wrote. **Label every `ai` note as written by AI** (below). |
| `model` | string? | The model whose text was kept, e.g. `claude-haiku-5-5` (the first attempt) or `claude-sonnet-5-5` (the retry). `null` unless `generated_by` is `ai`. A model ID is configuration: show it as given in an info sheet, never branch on it. |
| `written_at` | timestamp | When the note was stored. |

**Served only while current (D366; Codex r1 on #330).** A note is bound to a fingerprint of the brief it was written from: everything the model was given about the day (the stance, the deficit, its reason and signals, the session class, the guardrails, the range, the plan, every reason's numbers and units, `yesterday`, the levers), not the volatile `as_of` or `stale` (`docs/COACH.md` → What is stored and served). It is served in a brief only while that brief's fingerprint is the same, its `stance` equals the brief's `stance` **and** every reference still resolves to the value stored in the note; otherwise `note_state` is `outdated` and no text is served. A note written at 07:00 therefore never shows a number the brief changed at 12:00 after a food log, and never says the deficit is loosened once a new signal has paused it, even when the numbers it cites did not move: the note goes away, and the app may offer to write it again. `GET /v1/coach/notes` lists every stored note as written, current or not.

`CoachNoteSegment`: **exactly one** of `text` and `ref` is non-null; `value` and `unit` are non-null **exactly when** `ref` is.

| Field | Type | Notes |
| --- | --- | --- |
| `text` | string? | A piece of the sentence. **Never holds a digit or a number word**: every number is a reference (the server's check). It carries its own spaces and punctuation: segments are concatenated in order, nothing is added between them. |
| `ref` | string? | An opaque path to the number in the model's input, e.g. `brief.reasons.load_above_usual.value`. **The app never parses, shows or logs it** and never computes from it; it only tells that this segment is a number. |
| `value` | number? | The platform's number the reference resolved to, in `unit`: the same figure the brief shows (whole numbers for kcal, grams, minutes, days and scores; strain with one decimal). Signed where the brief's is (a delta). |
| `unit` | string? | **Open.** The brief's units, `score`, `load_weekly`, `kcal_per_day`, `kcal_per_kg_ffm`, and `strain`, `kcal`, `g`, `days`, `min`. For a unit you do not know, leave the whole note out. |

**The app formats `value` in `unit` for the user's locale exactly as it formats the brief's own number of that unit** (the unit's word where the brief shows one, the locale's separators and minus sign), and never computes, rounds or converts one. The text around a reference therefore does not repeat the unit. The note is the concatenation of its segments, rendered as one paragraph.

A note on the ease day of the second example above (the load 810 against a usual of 600, the intake 640 kcal a day under the plan on average across the 3 days logged in full, the deficit loosened by those two signals, carbohydrate up and protein unchanged), **ready**. The text names both signals and says the deficit is loosened; its numbers are references:

<!-- type: model.CoachPlus -->
```json
{
  "note_state": "ready",
  "unavailable_reason": null,
  "note": {
    "id": "0b6f2f0e-5d3a-4d0b-8b1e-7c9a1f4a2d10",
    "day": "2027-01-18",
    "kind": "daily",
    "language": "en",
    "stance": "ease",
    "segments": [
      { "text": "Your load over the past week is ", "ref": null, "value": null, "unit": null },
      { "text": null, "ref": "brief.reasons.load_above_usual.value", "value": 810, "unit": "load_weekly" },
      { "text": ", above your usual ", "ref": null, "value": null, "unit": null },
      { "text": null, "ref": "brief.reasons.load_above_usual.usual", "value": 600, "unit": "load_weekly" },
      { "text": ", and across the ", "ref": null, "value": null, "unit": null },
      { "text": null, "ref": "brief.reasons.fuel_low.days", "value": 3, "unit": "days" },
      { "text": " you logged in full, your balance against your plan averaged ", "ref": null, "value": null, "unit": null },
      { "text": null, "ref": "brief.reasons.fuel_low.value", "value": -640, "unit": "kcal_per_day" },
      { "text": ". With both showing, the deficit is loosened for today, it still runs: carbohydrate goes up, protein stays unchanged, and the suggested range is lighter.", "ref": null, "value": null, "unit": null }
    ],
    "generated_by": "ai",
    "model": "claude-haiku-5-5",
    "written_at": "2027-01-18T07:05:52Z"
  }
}
```

Shown as: "Your load over the past week is 810, above your usual 600, and across the 3 days you logged in full, your balance against your plan averaged −640 kcal/day. With both showing, the deficit is loosened for today, it still runs: carbohydrate goes up, protein stays unchanged, and the suggested range is lighter." (the numbers in the app's own format for each unit). The text does not say "half" or any number: the validator's number-word check forbids it, so the brief's `fuel.deficit` `loosened` and `fuel.delta` carry the amounts. **`fuel_low.days` is the number of qualifying days the average is over** (2 or 3: the complete, credible food days with a plan among the three before today), not a span ending yesterday and not a count of days each below the plan: "under your plan for 3 days" would claim that every one of them was, and "over the last 2 days" would be false when D − 2 was not logged in full and the average is over D − 3 and D − 1, so the validator keeps only the average's wording "across the ⟨n⟩ days you logged in full" (`docs/COACH.md` → the claim lexicon; Codex r1 and r2 on #330).

A German note on a rest day (the plan's carbohydrate for the day is a reference; protein unchanged, and never "eat more because you rest"), as `GET /v1/coach/notes` returns it:

<!-- type: model.CoachNote -->
```json
{
  "id": "5c1d9e42-7f0b-4a63-9a1c-2e8b6d3f0c77",
  "day": "2027-01-16",
  "kind": "daily",
  "language": "de",
  "stance": "hold",
  "segments": [
    { "text": "Heute ist Ruhetag: Dein Plan sieht ", "ref": null, "value": null, "unit": null },
    { "text": null, "ref": "brief.fuel.carb_g", "value": 250, "unit": "g" },
    { "text": " Kohlenhydrate vor, weniger als an Trainingstagen. Das Eiweiß bleibt unverändert.", "ref": null, "value": null, "unit": null }
  ],
  "generated_by": "ai",
  "model": "claude-haiku-5-5",
  "written_at": "2027-01-16T06:48:10Z"
}
```

The other states carry no text. A note being written (a `202` of `POST /v1/coach/note`, or the brief during the morning's write):

<!-- type: model.CoachPlus -->
```json
{ "note_state": "pending", "unavailable_reason": null, "note": null }
```

A gate is closed, here the AI consent (the app offers it, **The AI consent** above):

<!-- type: model.CoachPlus -->
```json
{ "note_state": "unavailable", "unavailable_reason": "ai_consent_required", "note": null }
```

The checks rejected the text and its retry; the day has no note and no further attempt (the app shows nothing, not an apology):

<!-- type: model.CoachPlus -->
```json
{ "note_state": "discarded", "unavailable_reason": null, "note": null }
```

`none` and `outdated` look the same (`note_state` and two `null`s).

##### `POST /v1/coach/note` — write today's note

Body: none (an empty body or `{}`), or `CoachNotePost` with the one optional field `language` (`en` or `de`, a **closed** request enum; anything else is `422`; absent or `null`: the server decides as `CoachNote.language` says):

<!-- type: model.CoachNotePost -->
```json
{ "language": "de" }
```

**Today only:** the note is for the account's local today; there is no `day`. An api route under the Conventions (rate limits as every route; the budget below is separate).

**The checks, in this order:**

| # | Check | Answer |
| --- | --- | --- |
| 1 | The bearer token and App Attest | `401`, or `403 app_attest_required` |
| 2 | The beta gate | `403 invite_required` |
| 3 | The body is not JSON, or has an unknown field | `400`; a `language` other than `en` or `de`: `422` |
| 4 | `flags["coach.enabled"]` or `flags["today.recommendation"]` is off for the account, **or** `coach.note` is not a key of the feature map (not offered) | `404` without a `code` |
| 5 | `plus.May(…, "coach.note")` fails on the account: `coach.note` is `true` in the feature map and the account has no RYFT Plus (D362; a `false` passes for every account) | `403 plus_required` (Errors → RYFT Plus) |
| 6 | The note's state | `202 CoachPlus` or `200 CoachPlus` (below) |

**Before today's morning input** (the brief would be yesterday's, `stale`), the answer is `200` with `note_state` `none` and nothing is queued: a note is written for today's brief, and the morning's write follows when the night or the check-in arrives.

**Answers.** `202` with `CoachPlus` `pending`: work was queued by this request, read the brief again. **`200` with `CoachPlus` for every other state** and no new work: the note is already `pending` (a repeat is idempotent and queues nothing), `ready` (the note), `discarded` (no further attempt that day), or `unavailable` with its reason (`age`, `consent_required`, `ai_consent_required`, `stance_paused`, `recent_pause`, `budget`, `off`; a closed gate is **not an error**, so `plus_required` is a `403` here only because the route checks the feature map itself (check 5: `coach.note` `true` and no Plus; never when the map makes it free), and `plus.unavailable_reason` is the brief's way to say it). A call that finds a `none` or an `outdated` note queues the work (`202`). **Idempotent:** the same request twice in a row is `202` then `200`, never two notes. **An attempt counts against the account's budget only when a model is called** (a `200` never does).

##### `GET /v1/coach/notes?from=YYYY-MM-DD&to=YYYY-MM-DD` — the notes (export)

Both parameters are optional; the default is the 30 days ending today (local), as `GET /v1/coach/decisions`. Returns `[CoachNote]`, oldest `day` first, `[]` when there are none. `400` on a malformed date; `422` when `from > to` or the range is over 400 days (`to − from`; the general range limit stays although a note is kept 90 days: a longer range simply returns less). **Whatever the flag, and outside the beta gate** (never `invite_required`, like `GET /v1/coach/decisions`), so the export keeps working when the coach is off or the account's access ends. `[]` until the coach service (C2) exists; a server older than that answers `404` without a `code` (an unknown route): then there is nothing to export. One request with `from` = today − 89 and `to` = today returns everything stored (a note is kept 90 days).

<!-- type: []model.CoachNote -->
```json
[
  {
    "id": "5c1d9e42-7f0b-4a63-9a1c-2e8b6d3f0c77",
    "day": "2027-01-16",
    "kind": "daily",
    "language": "de",
    "stance": "hold",
    "segments": [
      { "text": "Heute ist Ruhetag: Dein Plan sieht ", "ref": null, "value": null, "unit": null },
      { "text": null, "ref": "brief.fuel.carb_g", "value": 250, "unit": "g" },
      { "text": " Kohlenhydrate vor, weniger als an Trainingstagen. Das Eiweiß bleibt unverändert.", "ref": null, "value": null, "unit": null }
    ],
    "generated_by": "ai",
    "model": "claude-haiku-5-5",
    "written_at": "2027-01-16T06:48:10Z"
  },
  {
    "id": "0b6f2f0e-5d3a-4d0b-8b1e-7c9a1f4a2d10",
    "day": "2027-01-18",
    "kind": "daily",
    "language": "en",
    "stance": "ease",
    "segments": [
      { "text": "Your load over the past week is ", "ref": null, "value": null, "unit": null },
      { "text": null, "ref": "brief.reasons.load_above_usual.value", "value": 810, "unit": "load_weekly" },
      { "text": ", above your usual ", "ref": null, "value": null, "unit": null },
      { "text": null, "ref": "brief.reasons.load_above_usual.usual", "value": 600, "unit": "load_weekly" },
      { "text": ", and across the ", "ref": null, "value": null, "unit": null },
      { "text": null, "ref": "brief.reasons.fuel_low.days", "value": 3, "unit": "days" },
      { "text": " you logged in full, your balance against your plan averaged ", "ref": null, "value": null, "unit": null },
      { "text": null, "ref": "brief.reasons.fuel_low.value", "value": -640, "unit": "kcal_per_day" },
      { "text": ". With both showing, the deficit is loosened for today, it still runs: carbohydrate goes up, protein stays unchanged, and the suggested range is lighter.", "ref": null, "value": null, "unit": null }
    ],
    "generated_by": "ai",
    "model": "claude-haiku-5-5",
    "written_at": "2027-01-18T07:05:52Z"
  }
]
```

**What is stored, and for how long (privacy).** A note is **health data** (GDPR Art. 9): it is computed from the account's training, recovery and fuel data. The server stores the resolved segments, the language, the stance, `generated_by`, the model and the time, **one row per account, day and kind, for 90 days** (`day` older than today − 89 is deleted; D366, decided by the owner 2026-12-04; the export's 400-day range limit stays, so a longer range simply returns less; the decision log keeps its 400 days). It stores no input sent to the model, no raw output and no text a check rejected. A note is written only under the health-data consent **and** the AI consent. **It is deleted** on a `declined` after a `granted` (`POST /v1/me/ai-consent`), on `DELETE /v1/me/consent`, and with the account (`DELETE /v1/me`), together with the note work still pending; so the app offers the export of the notes before any of them. **No note text, segment, reference value or stance is in a log line, a metric label, a push payload or an analytics event** (the server's rule; the app's too). **Not live yet:** a privacy version that names the coach (Google's Vertex AI as the route, the data sent, the notes and their retention) must be published before any AI choice counts; until then no `granted` is accepted and no model is called.

**What the app does.**

- **Label every note with `generated_by` `ai` as written by AI**, in the card itself (a mark, not only the settings), and offer the model and the time (`model`, `written_at`) in an info sheet. Never present an `ai` text as the coach's or the user's own words; a note with `generated_by` `ryft` (a fixed text, later) carries no such mark.
- Offer the note block only while `flags["coach.enabled"]` is `true` and `CoachBrief.plus` is not `null`. `plus` `null` means no block at all (and a server before C2 never sends anything else).
- By `note_state`: `ready`: the note, rendered from its segments. `pending`: a placeholder and nothing else. `none`: on today's brief only, an offer "write today's note" that calls `POST /v1/coach/note`. `outdated`, `discarded` and `unavailable`: **no text** (for `outdated` on today's brief an offer to write it again). `discarded` shows nothing, not an error. **The card is complete without the note**: a day without one is the day the brief describes, with nothing missing.
- After a `202` read `GET /v1/coach/brief` again a few times (for example after 5, 15 and 45 seconds, stopping on any state other than `pending`) and on the next foreground; never block the screen, and never loop. A `200` of `POST /v1/coach/note` already says the state.
- By `unavailable_reason`: `ai_consent_required` → offer **the AI consent** (above), never anything else with it. `plus_required` → show the RYFT Plus introduction **only while `flags["plus.enabled"]` says** (the purchase surface, D362), else nothing. `consent_required` → the health-data consent screen as everywhere. `age`, `stance_paused`, `recent_pause`, `budget`, `off`, and an unknown reason → nothing (no apology, no explanation of the model's budget).
- `403 plus_required` from `POST /v1/coach/note`: refresh `GET /v1/me`, then show the Plus introduction as above; do not retry. Decide nothing about the note from `plus.features` or `plus.active` on the app's side: the brief's `plus` already says it (a free `coach.note` never answers `plus_required`). `404` without a `code`: the coach is off; hide the block and drop nothing local.
- Never compute, round, convert or re-order a number of a note, and never show `ref`. If a segment has neither a text nor a value you can render, leave the **whole note out**. A note's numbers are what the brief says on the same day; if the app shows both, they agree.
- Copy around a note (labels, buttons, the info sheet) makes no medical statement and says what the note is: a short explanation of the day's numbers, written by an AI from the user's own data, which RYFT checked for numbers it did not calculate.
- Add `GET /v1/coach/notes` to the data export and offer the export before a withdrawal of either consent and before the account is deleted. Never show another day's note as today's. No analytics event, log line or push payload carries note text, a segment or a reference value.

### Train — exercises, plans, sessions

Strength training lives inside the Strain screen: an exercise library (built-in and
the user's own), training plans with an enrolment, and logged sessions whose sets
become muscular load on the day's strain (`SCORING.md` → Strength). Every id in this
section is a UUID; the ids of sessions, their exercises and sets, custom exercises and
custom plans are generated by the app, so it can create them offline. Built-in
exercises and plans have fixed ids that never change.

**Consent (D338).** The six writes that store the user's training data need a current consent to the
policy in force: `POST /v1/exercises`, `PATCH /v1/exercises/{id}`, `PUT /v1/plans/{id}`,
`POST /v1/plans/{id}/enroll`, `PUT /v1/sessions/{id}` and `POST /v1/sessions/{id}/complete`. Without one
they answer `403` with `code` `consent_required` (the body of [Errors](#errors)), whatever the request body
holds and before it is read, and write nothing. **Order:** the consent check comes before any validation
of the path or the body, so a malformed `{id}` gets `403`, not `400` or `404`. **Discarding and archiving
are writes:** `PUT /v1/sessions/{id}` with `status: discarded` and `PATCH /v1/exercises/{id}` with
`archived: true` are refused too; to remove one's own data without a consent use
`DELETE /v1/sessions/{id}` and `DELETE /v1/exercises/{id}`, which need none. `CONSENT_ENFORCE=warn` acts as `on`, as for
`POST /v1/train/import`; only `off` serves them. The app shows the consent screen, sends
`POST /v1/me/consent`, then sends the same request again (a queued write stays queued: never "drop the
edit"). Every `DELETE` here (`/v1/exercises/{id}` archives, `/v1/plans/{id}`, `/v1/plans/enrollment`,
`/v1/sessions/{id}`) and every `GET` needs no consent: deleting or archiving one's own data is never
refused for it. A `403` **without** a `code` on these routes is the built-in rule below, not a consent.
No new field and no new code.

**Language.** Built-in exercises have an English and a German name. `name` follows the
request's `Accept-Language` (`de…` → German, anything else → English); `name_en` and
`name_de` are always both present.

**Closed enums** (decode as Swift enums): `kind`, `load_type`, the muscle names, plan
`goal`, `target_kind`, `progression.type`, session `status`, session `origin`, enrolment `status`, PR
`kind`. `equipment` entries are open strings.

| Muscle names (`primary_muscles`, `secondary_muscles`, `?muscle=`) |
| --- |
| `chest`, `lats`, `upper_back`, `traps`, `front_delts`, `side_delts`, `rear_delts`, `biceps`, `triceps`, `forearms`, `abs`, `obliques`, `lower_back`, `glutes`, `quads`, `hamstrings`, `adductors`, `calves` |

#### `GET /v1/exercises?q=&muscle=&kind=&include_archived=` — the library

All built-in exercises plus the user's own, sorted by `name`. `q` matches a substring of
either name or the slug (case-insensitive); `muscle` matches a primary or secondary
muscle; `kind` one kind; archived exercises only with `include_archived=true`. `422` on
an unknown `muscle` or `kind`.

<!-- type: []model.Exercise -->
```json
[ { "id": "053b5627-084e-5417-a033-a6602d812f86", "slug": "back-squat", "name": "Back squat",
    "name_en": "Back squat", "name_de": "Kniebeuge", "kind": "barbell",
    "primary_muscles": ["quads", "glutes"], "secondary_muscles": ["hamstrings", "adductors", "lower_back"],
    "equipment": ["barbell", "rack"], "load_type": "weight", "bodyweight_factor": 0,
    "is_unilateral": false, "is_custom": false, "archived": false } ]
```

`Exercise`:

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | |
| `slug` | string | Unique per owner, e.g. `back-squat`; derived from the name for custom exercises. |
| `name` | string | In the request's language (see above). |
| `name_en`, `name_de` | string | Both names; a custom exercise has the same name twice unless `name_de` was given. |
| `kind` | string | `barbell`, `dumbbell`, `kettlebell`, `bodyweight`, `machine`, `cable`, `cardio`. |
| `primary_muscles`, `secondary_muscles` | `[string]` | Muscle names (table above); at least one primary. |
| `equipment` | `[string]` | Open strings, e.g. `barbell`, `bench`, `rack`, `pullup_bar`. |
| `load_type` | string | What a set records: `weight` (reps × kg), `bodyweight` (reps; `weight_kg` is added load, e.g. a belt), `time` (`duration_sec`), `distance` (`distance_m`). |
| `bodyweight_factor` | number | Share of body weight moved in a `bodyweight` exercise (push-up 0.64, pull-up 1.0); 0 otherwise. |
| `is_unilateral` | bool | Sets log reps **per side**; the load counts both sides. |
| `is_custom` | bool | `true` for the user's own exercises. |
| `archived` | bool | Hidden from the library, still resolvable in old sessions and plans. |

#### `POST /v1/exercises` — create a custom exercise

<!-- type: model.ExerciseInput shape -->
```json
{ "id": "9b0e…", "name": "Landmine press", "name_de": "Landmine-Drücken", "kind": "barbell",
  "primary_muscles": ["front_delts", "chest"], "secondary_muscles": ["triceps"],
  "equipment": ["barbell", "landmine"], "load_type": "weight", "is_unilateral": true }
```

Required: `id`, `name` (1–80 characters), `kind`, `primary_muscles`, `load_type`.
Optional: `name_de` (default `name`), `secondary_muscles`, `equipment`,
`bodyweight_factor` (default 0.65 for `bodyweight`, else 0), `is_unilateral` (default
`false`). `201` with the `Exercise`; repeating the request with the same `id` updates it
and answers `200` (safe to retry). Without a consent: `403` `consent_required` (D338; the example in
Errors, checked before the body is read). The repeat replaces every field the request can set,
`archived` included: it is `false` afterwards, so **posting an archived custom exercise's
id un-archives it** (no `PATCH` needed; [T12](#t12)). `409` when the `id` belongs to a built-in or another
user's exercise; `422` on invalid values.

#### `PATCH /v1/exercises/{id}` · `DELETE /v1/exercises/{id}`

`PATCH` takes any of the `POST` fields except `id`, plus `archived`; `200` with the
`Exercise`. `DELETE` archives (it never removes an exercise that sessions refer to):
`204`, idempotent. Both: `403` for a built-in exercise, `404` when the exercise is not
the user's. `PATCH` without a consent: `403` `consent_required` (D338; the example in Errors, checked
before the body is read). `DELETE` needs no consent.

#### `GET /v1/exercises/{id}/history?limit=50` — exercise detail

The user's completed sessions with this exercise, newest first (`limit` 1–200, default
50), its personal records and the best estimated 1RM per day. `404` when the exercise is
neither built-in nor the user's.

<!-- type: model.ExerciseHistory shape -->
```json
{ "exercise_id": "053b5627…",
  "prs": [ { "exercise_id": "053b5627…", "kind": "e1rm", "value": 142.5, "set_id": "…", "session_id": "…",
             "achieved_at": "2026-10-17T17:41:00Z" } ],
  "sessions": [ { "session_id": "…", "date": "2026-10-17", "started_at": "2026-10-17T17:02:00Z",
                  "sets": [ Set, … ] } ],
  "e1rm": [ { "day": "2026-09-20", "value": 131.3 }, { "day": "2026-10-17", "value": 142.5 } ] }
```

`e1rm` covers the same sessions, oldest first, `weight` and loaded `bodyweight` sets only:
`weight × (1 + reps/30)` with reps capped at 12 (Epley), one decimal.

`PR` — a personal record, the best value of one `kind` for one exercise:

| Field | Type | Notes |
| --- | --- | --- |
| `exercise_id` | uuid | |
| `kind` | string | `e1rm` (kg, Epley as above), `max_weight` (kg in one set), `max_reps` (reps in one set), `max_volume` (reps × kg in one set). `bodyweight` exercises have `max_reps`, and `max_weight` for added load; `time` and `distance` exercises have none. |
| `value` | number | One decimal for kg, whole for reps. |
| `set_id`, `session_id` | uuid | The set that set the record (the first one, on a tie). |
| `achieved_at` | timestamp | That set's `completed_at` (or the session's end). |

#### `GET /v1/plans` — plans overview

<!-- type: model.PlansOverview shape -->
```json
{ "builtin": [ PlanSummary, … ], "mine": [ PlanSummary, … ], "active": Enrollment? }
```

`PlanSummary`: `{ id, slug?, name, goal, weeks?, days_per_week, description, is_builtin,
archived, day_count, exercise_count }` (the `Plan` fields below without `days`, plus the
number of plan days and plan exercises). `mine` leaves archived plans out. `active` is
the active enrolment, or `null`.

`Enrollment`:

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | |
| `plan_id` | uuid | |
| `started_at` | timestamp | |
| `current_week` | int | 1-based. |
| `current_day_index` | int | 0-based, the next plan day to train. |
| `status` | string | `active`, `paused`, `completed`. At most one enrolment is `active`. |

#### `GET /v1/plans/{id}` — one plan

Built-in or the user's own; `404` otherwise.

<!-- type: model.Plan shape -->
```json
{ "id": "…", "slug": "full-body-3x", "name": "Full Body 3×", "goal": "strength", "weeks": null,
  "days_per_week": 3, "description": "…", "is_builtin": true, "archived": false,
  "progression": { "type": "linear", "increment_kg": 2.5, "on_fail": "repeat", "deload_after": 3 },
  "days": [ { "id": "…", "week": null, "day_index": 0, "name": "A",
              "exercises": [ { "id": "…", "exercise_id": "053b5627…", "exercise": Exercise, "position": 0,
                               "sets": 5, "reps_min": 5, "reps_max": 5, "target_kind": "kg",
                               "target_value": 20, "rest_sec": 180, "superset_group": null, "notes": "" } ] } ] }
```

`Plan`:

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | |
| `slug` | string? | Built-in plans only. |
| `name`, `description` | string | |
| `goal` | string | `strength`, `hypertrophy`, `weightlifting`, `general`. |
| `weeks` | int? | Length of the plan; `null` repeats forever. |
| `days_per_week` | int | 1–7. |
| `progression` | object? | `{"type":"linear","increment_kg":2.5,"on_fail":"repeat","deload_after":3}` (raise the target after every set was completed at the top of the rep range, repeat it after a miss, 10 % less after `deload_after` misses in a row), `{"type":"percent"}` (targets follow the current e1RM) or `{"type":"none"}`. `null` = `none`. |
| `is_builtin` | bool | Built-in plans are read-only. |
| `archived` | bool | |
| `days` | `[PlanDay]` | Ordered by `week`, then `day_index`. |
| `PlanDay.week` | int? | 1-based week this day belongs to; `null` = the same every week. |
| `PlanDay.day_index` | int | 0-based position in the week (0 … `days_per_week` − 1). |
| `PlanDay.name` | string | e.g. `Upper A`. |
| `PlanExercise.exercise_id` | uuid | |
| `PlanExercise.exercise` | `Exercise` | Resolved, read-only (ignored on `PUT`). |
| `PlanExercise.position` | int | 0-based order within the day. |
| `PlanExercise.sets`, `reps_min`, `reps_max` | int | 1–20 sets; 1 ≤ `reps_min` ≤ `reps_max` ≤ 100. |
| `PlanExercise.target_kind` | string | `pct_1rm` (`target_value` is percent of e1RM, e.g. 80), `rpe` (`target_value` is the RPE, 1–10), `kg`, `bodyweight` (`target_value` is `null`, or the added load in kg, 0–500; [T11](#t11)). |
| `PlanExercise.target_value` | number? | See `target_kind`. For `bodyweight` it is informational: the app shows it as the planned added load; the server never turns it into `target_kg`. |
| `PlanExercise.rest_sec` | int | 0–900. |
| `PlanExercise.superset_group` | int? | Exercises of one day with the same number form a superset. |
| `PlanExercise.notes` | string | |

#### `PUT /v1/plans/{id}` · `DELETE /v1/plans/{id}` — the user's own plans

`PUT` creates or replaces the whole plan document (the `Plan` shape; `id` must match the
path; `slug`, `is_builtin` and `PlanExercise.exercise` are ignored): `201` when created,
`200` when replaced, with the stored `Plan`. Day and plan-exercise ids come from the app;
ids left out of a replacement are deleted. `403` for a built-in plan, `409` when the id
belongs to another user's plan, `422` on invalid values or an exercise that is neither
built-in nor the user's. `DELETE` removes the plan and any enrolment in it: `204`; past
sessions keep their sets (their `plan_day_id` becomes `null`). Request bodies up to
256 KiB. `PUT` without a consent: `403` `consent_required` (D338; the example in Errors, checked before
the body is read); `DELETE` needs no consent.

#### `POST /v1/plans/{id}/enroll` · `DELETE /v1/plans/enrollment`

`POST` makes the plan the active one: `201` with the `Enrollment` (week 1, day 0), or
`200` resuming a paused enrolment in the same plan where it stopped. Another active
enrolment is paused first. `404` for an unknown plan. Without a consent: `403` `consent_required` (D338;
the example in Errors, checked before the body is read, so before the `404`); `DELETE /v1/plans/enrollment`
needs no consent.

**Enrolling where the user is** ([T8](#t8)). The body is optional (none, empty or `{}`: the
behaviour above, unchanged). With `EnrollPost` the enrolment starts, or is moved, to a
position:

<!-- type: model.Enrollment -->
```json
{ "started_at": "2026-06-01T00:00:00Z", "current_week": 3, "current_day_index": 1 }
```

| Field | Type | Notes |
| --- | --- | --- |
| `started_at` | timestamp? | When the plan began. Default: now for a new enrolment, the stored value for an existing one. Not before 2000-01-01, at most 24 h in the future. |
| `current_week` | int? | 1-based. Default 1 (existing: unchanged). At most the plan's `weeks`; plans with `weeks` `null` accept 1–1000. |
| `current_day_index` | int? | 0-based, the next plan day to train. Default 0 (existing: unchanged). 0 … `days_per_week` − 1. |

A field that is absent or `null` takes its default. With at least one field set, an
enrolment of this plan that is already active, or paused, is **updated in place** (`200`,
status `active`) instead of being returned or resumed as it was; with none, a new one is
created (`201`). An unknown field is `400`; `422` when a value is out of range or the plan has
no day at that week and index (the same lookup as `GET /v1/plans/today`; a plan whose days
have `week` `null` has a day for every week). Importing sessions never moves an enrolment
(`POST /v1/train/import`); this is how an app places one where the imported history ends.

`DELETE` pauses the active enrolment: `204`, also when there is none. Completing a session of the current plan
day moves the enrolment to the next day (and week); after the last day of a plan with
`weeks` it becomes `completed`.

#### `GET /v1/plans/today` — what to train today

`204` (no body) without an active enrolment. Otherwise:

<!-- type: model.PlanToday shape -->
```json
{ "enrollment": Enrollment, "day": PlanDay,
  "targets": [ { "plan_exercise_id": "…", "exercise_id": "053b5627…", "sets": 5, "reps_min": 5, "reps_max": 5,
                 "target_kind": "kg", "target_kg": 102.5, "rest_sec": 180,
                 "last_time": [ Set, … ] } ] }
```

| Field | Type | Notes |
| --- | --- | --- |
| `day` | `PlanDay` | The enrolment's current day. |
| `targets` | `[PlanTarget]` | One per plan exercise of that day, in `position` order. |
| `PlanTarget.target_kg` | number? | The weight to use, rounded to 2.5 kg: `pct_1rm` from the current e1RM, the best of the exercise's completed working sets in the **last 90 days** (imported sessions included; model 2026.10.2), `kg` with the plan's progression applied to the history of this plan exercise, each attempt scored against the weight it was shown (D349); attempts whose session started before the change keep the rule they were shown under, so no target already shown moves. `null` for `rpe` and `bodyweight` targets, and for `pct_1rm` without a completed set of the exercise in the last 90 days (an older best is history, not a target). |
| `PlanTarget.last_time` | `[Set]` | The working sets of the most recent completed session with this exercise (imported sessions count, by `started_at`); `[]` when none. |

#### `PUT /v1/sessions/{id}` — save a session (after every set)

The whole session document as the app has it; idempotent, so the app can replay its
offline queue. Body: the `Session` shape below (`id` must match the path;
`muscular_trimp`, `strain`, `volume_kg`, `workout_id`, `prs`, `origin`, `import_source`
and `updated_at` of the session are ignored). Up to 256 KiB, 50 exercises, 50 sets per exercise.
Without a consent: `403` `consent_required` (D338; the example in Errors, checked before the body is
read; nothing is stored, so keep the save queued and send it again after the consent).

<!-- type: model.Session shape -->
```json
{ "id": "a7f2…", "title": "Upper A", "started_at": "2026-10-18T17:02:00Z", "ended_at": null,
  "status": "in_progress", "plan_day_id": "…", "notes": "", "bodyweight_kg": 80, "device_id": "…",
  "exercises": [ { "id": "…", "exercise_id": "053b5627…", "plan_exercise_id": "…", "position": 0, "notes": "",
                   "shown_target_kg": 100,
                   "sets": [ { "id": "…", "set_index": 0, "reps": 5, "weight_kg": 100, "assist_kg": null, "rpe": 8,
                               "duration_sec": null, "distance_m": null, "is_warmup": false,
                               "completed_at": "2026-10-18T17:09:30Z", "updated_at": "2026-10-18T17:09:31Z" } ] } ] }
```

Rules:

- Send a session exercise's `shown_target_kg` only after a `Session` response from
  this server carries the key, even if its value is null. Servers that do not know
  the key reject it with `400`. Send the `target_kg` from `GET /v1/plans/today` as
  displayed when the session ran. An omitted or null value keeps the stored value.
  A number greater than 0 and at most 500 is stored. Any other number clears it
  without refusing the save. Every `Session` response includes the key as a number
  or null.

- **Merge while `in_progress`.** Exercises and sets are matched by `id`. Ones in the body
  are inserted or updated; ones the server has but the body leaves out are **kept** (an
  older queued save never deletes newer sets).
- **Conflict.** When a set exists on both sides and the server's `updated_at` is later
  than the body's, nothing is written and the answer is **`409` with the server's
  `Session` as the body** (not the error shape). Merge by set id, keep the later
  `updated_at` per set, and `PUT` again.
- **Completed sessions** are replaced whole: sets and exercises left out are deleted, and
  the day is rescored. `status` `completed` is only accepted for a session that is
  already completed; use `…/complete` to finish one. `discarded` keeps the session out
  of every total.
- **Validation** (`422`): `started_at` required, `ended_at ≥ started_at`, exercise
  `position`s unique within the session and `set_index`es unique within an exercise
  (both ≥ 0), every `exercise_id` built-in or the user's (archived is fine).
  **Clamped**, not rejected: `reps` 0–100, `weight_kg` 0–500, `assist_kg` 0–200, `rpe` 1–10,
  `duration_sec` 0–21 600, `distance_m` 0–100 000, `bodyweight_kg` 30–300. `assist_kg` on a
  set of an exercise whose `load_type` is not `bodyweight`, or above 0 together with a
  `weight_kg` above 0, is `422` (a set has an added load or a support, not both).
- `origin` and `import_source` of the body are ignored (the server owns them, like
  `muscular_trimp`): a session saved here is `origin` `app`, and a session that was
  imported keeps `import` when it is saved again.
- `201` when the session was created, `200` otherwise, with the stored `Session`.
- Rate limit: its own budget of 2 requests per second (bursts of 60), like sync.

`Session`:

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | |
| `title` | string | Up to 120 characters. |
| `started_at` | timestamp | The session's day is the local day of `started_at`. |
| `ended_at` | timestamp? | Set on completion at the latest. |
| `status` | string | `in_progress`, `completed`, `discarded`. |
| `plan_day_id` | uuid? | The plan day it was started from. |
| `workout_id` | uuid? | The workout the load is attached to (see `…/complete`); `null` until completed. |
| `notes` | string | Up to 2 000 characters. |
| `origin` | string | `app` (logged in RYFT, the default) or `import` (created by `POST /v1/train/import`). Closed enum. Read-only. A client decodes a missing value as `app` (servers before 2026-10-26). |
| `import_source` | string? | The import's `source` (e.g. `alpha_progression`) when `origin` is `import`, else `null`. Open string: show unknown values generically. Read-only. |
| `bodyweight_kg` | number? | For `bodyweight` exercises; without it the last known value (else 75 kg) is used. |
| `muscular_trimp` | number? | Muscular load (TRIMP-equivalent), one decimal; `null` until completed. |
| `strain` | number? | 0–21, the muscular load alone on the strain scale; `null` until completed. |
| `volume_kg` | number? | Σ reps × kg of working sets (bodyweight sets with body weight × factor + added load); `null` until completed. |
| `device_id` | uuid? | |
| `exercises` | `[SessionExercise]` | Ordered by `position`. |
| `prs` | `[PR]` | Records this session set; `[]` before completion. |
| `updated_at` | timestamp | Server time of the last change. |
| `SessionExercise.id`, `exercise_id` | uuid | |
| `SessionExercise.plan_exercise_id` | uuid? | The plan exercise it fulfils, for progression; optional. |
| `SessionExercise.position` | int | |
| `SessionExercise.notes` | string | |
| `SessionExercise.shown_target_kg` | number? | The plan target shown for this exercise, in kg. |
| `SessionExercise.sets` | `[Set]` | Ordered by `set_index`. |

`Set`:

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | |
| `set_index` | int | 0-based. |
| `reps` | int? | |
| `weight_kg` | number? | For `bodyweight` exercises: added load (a belt, a vest); `null` and `0` mean the same there ([T3](#t3)). |
| `assist_kg` | number? | `bodyweight` exercises only: the support that makes the movement lighter (an assisted pull-up machine, a band), in kg, 0–200. `null` = none. Instead of a negative `weight_kg` ([T4](#t4)). The support comes off the moved weight: the set counts `max(0, body weight × bodyweight_factor + weight_kg − assist_kg)` for volume and muscular load, holds **no** personal record and gives no e1RM chart point (model 2026.10.2, `SCORING.md` → Assisted sets). `null` and `0` are a plain bodyweight set. |
| `rpe` | number? | 1–10, halves allowed. |
| `duration_sec` | int? | For `time` exercises. |
| `distance_m` | number? | For `distance` exercises. |
| `is_warmup` | bool | Warm-up sets count a quarter of their load and never set records. |
| `completed_at` | timestamp? | `null` = planned, not done; only completed sets count. A live session keeps this meaning; an import sends only sets that were done and refuses one with `null` ([T2](#t2)). |
| `updated_at` | timestamp | Set by the app on every change (its clock); decides conflicts. |

#### `POST /v1/sessions/{id}/complete` — finish a session

Body (optional fields): `{ "bodyweight_kg": 80, "ended_at": "2026-10-18T18:01:00Z" }`.
`ended_at` defaults to the stored `ended_at`, then the last set's `completed_at`, then
now — send it when completing from the offline queue. Answers `200` with the `Session`,
now with `muscular_trimp`, `strain`, `volume_kg`, `prs` and `workout_id`; repeating it
recomputes and returns the same. `404` for an unknown session, `409` for a discarded one. Without a consent: `403` `consent_required`
(D338; the example in Errors, checked before the body is read, so before the `404`; the session stays
`in_progress`, send the completion again after the consent).

The load is attached to one workout: a HealthKit workout of activity `strength`,
`functional_strength` or `crossfit` that overlaps at least half of the session, or else a
workout the platform creates (`source` `ryft-session`, activity `strength`, the session's
start and end) so the Strain screen lists it. If a matching HealthKit workout syncs
later, the load moves to it, the created workout disappears and `workout_id` changes.
The day's strain includes the load within seconds (it is rescored in the background).

#### `GET /v1/sessions?from=&to=&status=` · `GET /v1/sessions/{id}` · `DELETE /v1/sessions/{id}`

The list returns `SessionSummary` for sessions started in `[from, to]` (same semantics
as `/v1/days`), newest first, optionally only one `status` (`422` on another value):

<!-- type: []model.SessionSummary shape -->
```json
[ { "id": "a7f2…", "title": "Upper A", "started_at": "…", "ended_at": "…", "status": "completed",
    "plan_day_id": "…", "workout_id": "…", "duration_min": 59, "exercise_count": 5, "set_count": 19,
    "volume_kg": 7420, "muscular_trimp": 55.3, "strain": 10.6, "pr_count": 2,
    "origin": "app", "import_source": null },
  { "id": "3d8c…", "title": "Push", "started_at": "2026-06-08T17:02:00Z", "ended_at": "2026-06-08T18:01:00Z",
    "status": "completed", "plan_day_id": null, "workout_id": "9e41…", "duration_min": 59, "exercise_count": 2,
    "set_count": 5, "volume_kg": 2310, "muscular_trimp": 31.2, "strain": 6.4, "pr_count": 0,
    "origin": "import", "import_source": "alpha_progression" } ]
```

`SessionSummary`: the `Session` fields `id`, `title`, `started_at`, `ended_at`, `status`,
`plan_day_id`, `workout_id`, `volume_kg`, `muscular_trimp`, `strain`, plus
`duration_min` (int?, `null` while in progress), `exercise_count`, `set_count`
(completed working sets), `pr_count`, and `origin` / `import_source` as on `Session`.

`GET /v1/sessions/{id}` returns the `Session` (`404` if unknown). `DELETE` removes it with
its sets: `204`; a completed session's day is rescored. The reads and `DELETE` need no consent (D338).

#### `POST /v1/train/import` — import plans and history from another training app

The app parses an export of another training app (a CSV file) on the device and sends
structured plans and finished sessions here, in batches. The file itself never leaves the
phone. The ids of plans, sessions, their exercises and sets are chosen by the app and are
**derived from the file's content and the account** (UUIDv5 under a namespace that is itself
UUIDv5(the app's import namespace, the account's id as in `GET /v1/me` → `id`, lowercase)), so
sending the same workout again is the same id, and the same file imported into another account
gives other ids. Plan ids are global (session ids are per account): an id derived without the
account would clash with another account's import of the same file (`id_taken`). The call is
**idempotent by id**, and the answer says per item what happened. It is
**not all-or-nothing**: an item that is rejected does not undo the others.

Auth as every `/v1/*` route, plus: the **beta invite gate** (`403 invite_required`) and the
**consent gate** (`403 consent_required`), because the sessions are stored for scoring
(health data, GDPR Art. 9). The invite gate in `warn` mode serves the request with
`X-RYFT-Gate` (Errors); the consent gate does **not**: on this route `warn` acts as `on`,
because every app build that calls it has the consent screen, so an import without consent is
always `403 consent_required`. Then the feature flag `train.import` (`GET /v1/config`): off for
the account, `403 import_not_enabled`. All of it is checked before anything in the body is read.

Body up to **1 MiB** (`413`), `Content-Type: application/json`. Request `TrainImportRequest`:

<!-- type: model.TrainImportRequest -->
```json
{ "source": "alpha_progression",
  "plans": [
    { "id": "6a1f3c7e-1b52-5d0a-9c34-7e2b8d4f1a09", "name": "Upper / Lower", "goal": "general", "weeks": null,
      "days_per_week": 2, "description": "", "archived": false, "progression": null,
      "days": [ { "id": "0c5e9b2a-3d71-5f48-a6b0-91c4e7d2f385", "week": null, "day_index": 0, "name": "Lower",
                  "exercises": [ { "id": "f27d4a18-6c3b-5e90-8b15-d0a3c9e47b62",
                                   "exercise_id": "053b5627-084e-5417-a033-a6602d812f86", "position": 0,
                                   "sets": 3, "reps_min": 5, "reps_max": 8, "target_kind": "kg", "target_value": 100,
                                   "rest_sec": 120, "superset_group": null, "notes": "" } ] } ] } ],
  "sessions": [
    { "id": "3d8c5a21-7e4f-5b96-a0d3-c18f2e6b9047", "title": "Lower", "started_at": "2026-06-08T17:02:00Z",
      "ended_at": "2026-06-08T18:01:00Z", "status": "completed",
      "plan_day_id": "0c5e9b2a-3d71-5f48-a6b0-91c4e7d2f385", "notes": "", "bodyweight_kg": 82, "device_id": null,
      "exercises": [
        { "id": "a4c81e07-93b2-5d6f-8e10-5b7c2f9d3a46", "exercise_id": "053b5627-084e-5417-a033-a6602d812f86",
          "plan_exercise_id": "f27d4a18-6c3b-5e90-8b15-d0a3c9e47b62", "position": 0, "notes": "",
          "sets": [
            { "id": "e90b3d52-1a7c-5f84-b6d9-02c4e8a17f35", "set_index": 0, "reps": 5, "weight_kg": 100, "assist_kg": null,
              "rpe": null, "duration_sec": null, "distance_m": null, "is_warmup": false,
              "completed_at": "2026-06-08T17:20:00Z", "updated_at": "2026-06-08T17:20:00Z" },
            { "id": "17f5a6c9-d3e2-5b08-9a41-c6e0b8d27f93", "set_index": 1, "reps": 5, "weight_kg": 100, "assist_kg": null,
              "rpe": null, "duration_sec": null, "distance_m": null, "is_warmup": false,
              "completed_at": "2026-06-08T17:28:00Z", "updated_at": "2026-06-08T17:28:00Z" } ] },
        { "id": "5e2d9c80-4b6a-5173-a8f2-d1b3e7c05a69", "exercise_id": "9b0e4c52-6d1a-4f0e-8a77-2c5d9e13b8f4",
          "plan_exercise_id": null, "position": 1, "notes": "",
          "sets": [
            { "id": "c3b7e194-5a08-5d2f-b1c6-8f4a0d9e2b57", "set_index": 0, "reps": 6, "weight_kg": null, "assist_kg": 20,
              "rpe": null, "duration_sec": null, "distance_m": null, "is_warmup": false,
              "completed_at": "2026-06-08T17:50:00Z", "updated_at": "2026-06-08T17:50:00Z" } ] } ] } ] }
```

| Field | Type | Notes |
| --- | --- | --- |
| `source` | string | Required. Which app the file came from. **Request enum, closed:** `alpha_progression`. Another value is `422`. New sources arrive additively (changelog), and an app only sends one it knows. The server stores it on every session as `import_source`. |
| `plans` | `[Plan]` | Optional (default `[]`), at most 5. The `Plan` shape of `PUT /v1/plans/{id}`, the same rules (1–364 days, `target_kind`s, an `exercise_id` that is built-in or the user's); `slug`, `is_builtin` and `PlanExercise.exercise` are ignored. App-chosen ids. Saved like `PUT /v1/plans/{id}`: the plan is replaced whole when the id exists. |
| `sessions` | `[Session]` | Optional (default `[]`), at most 50. The `Session` shape of `PUT /v1/sessions/{id}` with the rules below. App-chosen ids. |

Whole-request errors (nothing is processed): `400` malformed JSON or an unknown field —
**including `origin` and `import_source` on a session**: the endpoint decides the origin,
the request never carries one ([T1](#t1)); `403` a gate; `413` over 1 MiB; `422` an unknown
or missing `source`, more than 5 plans or 50 sessions, the same plan id or session id twice in
the request, a string with NUL (Errors → NUL: strip U+0000 from titles and notes taken from a file); `429` with `code` `import_in_progress` or the
rate limit; `503` with `Retry-After` when the database or the queue is down or the request ran
out of its 50 s (what was stored stays stored, see **Retries**). A request with no plans and no
sessions is `200` with `results: []`.

**Rules for a session.** An item that breaks one is `rejected` (below), the rest go on.

- `status` must be `completed`, `started_at` and `ended_at` are required with
  `ended_at ≥ started_at`, and `started_at` lies between 2000-01-01 and 24 h from now. The
  session's day is the local day of `started_at` in the user's timezone.
- A session lasts at most 24 h (`ended_at − started_at`), and `ended_at` is at most 24 h from
  now. Every set's `completed_at` lies between an hour before `started_at` and an hour after
  `ended_at`, and its `updated_at` is at most 24 h from now. At most 300 sets in a session.
- Every set of an imported session was done: `completed_at` is required on each, and a `null`
  is `invalid` ([T2](#t2)). Sets the user skipped are not sent. `set_index` is unique per
  exercise, positions unique per session; ids unique as for `PUT`.
- Limits and clamping as `PUT /v1/sessions/{id}`: ≤ 50 exercises, ≤ 50 sets per exercise,
  `reps` 0–100, `weight_kg` 0–500, `assist_kg` 0–200, `rpe` 1–10, `bodyweight_kg` 30–300 (clamped,
  not rejected). `assist_kg` only on a `bodyweight` exercise and not together with a
  `weight_kg` above 0 ([T4](#t4)).
- `bodyweight_kg` is the user's body weight, `weight_kg` of a `bodyweight` set the **added**
  load, and `null` and `0` mean the same there ([T3](#t3)).
- Every `exercise_id` is built-in or one of the user's own (archived is fine). The app creates
  custom exercises first, with `POST /v1/exercises` one at a time.
- `plan_day_id` and `plan_exercise_id` may point at a built-in plan, at a plan of the user, or
  at a plan of **this request** ([T5](#t5)).
- A set without `updated_at` takes its `completed_at` (not the time of the request), so a
  resend is identical.
- Imports ignore `shown_target_kg` because those sessions were never shown a RYFT target.
- Ignored on input, as for `PUT`: `workout_id`, `muscular_trimp`, `strain`, `volume_kg`, `prs`
  and the session's `updated_at`. The set's `updated_at` is content (below).

Response `200 TrainImportResponse`, whenever the request was understood, even when every item is rejected:

<!-- type: model.TrainImportResponse -->
```json
{ "results": [
    { "kind": "plan", "id": "6a1f3c7e-1b52-5d0a-9c34-7e2b8d4f1a09", "status": "created" },
    { "kind": "session", "id": "3d8c5a21-7e4f-5b96-a0d3-c18f2e6b9047", "status": "created" },
    { "kind": "session", "id": "b84e1d63-0a9c-5f27-9e51-3c7a6d2f8b10", "status": "unchanged" },
    { "kind": "session", "id": "71c9e3a5-2f8d-5604-b3a7-e95d1c4802fb", "status": "updated" },
    { "kind": "session", "id": "d2a60f94-8b17-5c3e-a145-6f9e0b7d3c28", "status": "rejected",
      "code": "unknown_exercise", "message": "exercise 4f6a1b30-2c9d-5e87-b0a3-7d15c8e92f64 is neither built-in nor yours" } ],
  "days_touched": ["2026-06-08", "2026-06-10"],
  "scoring": { "queued_days": ["2026-06-08", "2026-06-10"], "expected_within_sec": 40 } }
```

| Field | Type | Notes |
| --- | --- | --- |
| `results` | `[ImportResult]` | **One entry per submitted item**: the plans in request order, then the sessions in request order (not the order they were processed in). |
| `ImportResult.kind` | string | `plan` or `session`. `exercise` is reserved (a later `exercises` array); this version never sends it, and a client decodes unknown kinds leniently. |
| `ImportResult.id` | uuid | The item's id from the request. |
| `ImportResult.status` | string | `created` (new), `unchanged` (stored, identical content: nothing written), `updated` (stored, different content: replaced), `rejected` (not stored; the stored copy, if any, is as before). Closed enum. |
| `ImportResult.code` | string? | Only with `rejected`. Open string with the values below; treat an unknown one as a generic rejection. |
| `ImportResult.message` | string? | Only with `rejected`. English text for logs and support. Never holds a title, a note or another value from the file, only ids and field names. |
| `days_touched` | `[day]` | The local days queued for rescoring, oldest first, as in `SyncResponse` (see **Rescoring** below). `[]` when nothing changed. |
| `scoring` | `SyncScoring` | `queued_days` equals `days_touched`; `expected_within_sec` is when to look at `GET /v1/me/sync` again (or wait for the silent refresh push): the sync estimate plus 2 s per queued day, at most 300; never below the value `POST /v1/sync` would give. |

`rejected` `code`s:

| `code` | Item | Meaning |
| --- | --- | --- |
| `invalid` | plan, session | A value fails validation (the rules of `PUT`, and the import rules above). `message` names the field. Not retryable without a change. |
| `unknown_exercise` | plan, session | An `exercise_id` is neither built-in nor the user's. |
| `unknown_plan_reference` | session | `plan_day_id` or `plan_exercise_id` is not a built-in plan's, the user's, or one stored by this request. A session whose plan was `rejected` in the same request lands here; resend it without the references ([T5](#t5)). |
| `id_taken` | plan, session | Plan (the `message` is the same whoever holds the id): the id (or a day or exercise id in it) belongs to a built-in plan, another account's plan, or another of the user's plans. Session: the id, or one of its exercise or set ids, belongs to a session that is not this import's (logged in the app, or another of the user's sessions). |
| `newer_on_server` | plan, session | The stored copy was changed in the app after the import last wrote it, or made there: a session saved (`PUT`, any field: a title or a note too) or completed in the app, a set with a later `updated_at` than the request's, a discarded session; a plan saved with `PUT /v1/plans/{id}` (edited or archived), or one the app made under that id. Any save of an imported session or plan counts as an edit, even one back to the imported content. The import left it as it is, and a resend never overwrites it. |

**Idempotency and "identical"** ([T10](#t10)). An id that is not stored is `created`. For a stored
one the server compares the stored item with the request's **after the same clamping and
defaults**, over everything the request determines, and nothing the server computes:

- *Session:* `title`, `started_at`, `ended_at`, `notes`, `bodyweight_kg`, `device_id`, `plan_day_id`,
  `import_source`; its exercises by id (`exercise_id`, `plan_exercise_id`, `position`, `notes`);
  their sets by id (`set_index`, `reps`, `weight_kg`, `assist_kg`, `rpe`, `duration_sec`,
  `distance_m`, `is_warmup`, `completed_at`, `updated_at`). `weight_kg` and `assist_kg` `null`
  equal `0`. Timestamps are compared as instants to the microsecond, so `Z` and `+00:00` and
  fractional zeros do not matter, and so does the order of the arrays. Not compared:
  `muscular_trimp`, `strain`, `volume_kg`, `workout_id`, `prs`, the server's `updated_at`,
  `origin`.
- *Plan:* every field of the `Plan` document except `slug`, `is_builtin` and the resolved
  `exercise`; days and exercises by id; `progression: null` equals `{"type":"none"}`.

Equal is `unchanged`: nothing is written, nothing is rescored. Different is `updated`: the
stored item is **replaced whole**, as a completed session or a plan is by `PUT` (exercises, sets,
days that the request leaves out are deleted). Only an item **as the import left it** can be
replaced: the id of a session logged in the app is `id_taken`, and an imported session or plan
that the app changed after the import last wrote it, in any field, is left alone
(`newer_on_server`); so is a plan the app made itself under that id. The server keeps when
the import last wrote each item and compares it with the item's last change.

**What an import does**

- Sessions are stored as `completed` at their original times, `origin` `import`, `import_source`
  the request's `source`. They feed history (`GET /v1/sessions`, exercise history and the e1RM
  chart), personal records and `last_time` / `target_kg` in `GET /v1/plans/today`, by `started_at`.
- **Records** are recomputed once per affected exercise after the batch. They are recorded
  **silently**: no `PR` push and no `pr` insight card for a record an imported session holds,
  however recent; everywhere else (exercise history, `Session.prs`, `pr_count`) they are records
  like any other. An assisted set holds none ([T4](#t4)).
- **No `SESSION_SCORED` and no `PR` push**, for any imported session, however recent. The one
  notification an import may cause is the silent refresh push once its days are scored.
- **No enrolment moves**, even for a session with the active plan's `plan_day_id`
  ([T6](#t6)). Enrolling is `POST /v1/plans/{id}/enroll`, which can now take a position.
- **Rescoring** ([T7](#t7)): one event for the whole request, after the last item, not one per
  session. `muscular_trimp`, `strain`, `volume_kg` and `workout_id` of an imported session are
  `null` until scoring has run, as `pending_days` in `GET /v1/me/sync` shows; the scored days then
  carry the sessions' strain (the Strain screen lists each as a workout with source `ryft-session`).
  `days_touched` holds: the local day of every session that was `created` or `updated`; the days of
  `unchanged` sessions that an earlier, interrupted attempt queued and scoring has not finished;
  and the days of the user's other completed sessions whose load the import can move: those that
  start after the oldest imported session, share an exercise with an imported one and start
  **within 90 days after the newest imported session ends** (a set's load is measured against the
  best e1RM of the 90 days before its session), and those without their own `bodyweight_kg` that
  hold a `bodyweight` exercise and start after the oldest imported session with a body weight (they
  take the last body weight logged before them). An updated session counts with the version it
  replaced. Only days in the **400 days ending today** are queued (like a sync's window): an older
  session is stored and counts for history and records, but it is not scored, so its
  `muscular_trimp`, `strain`, `volume_kg` and `workout_id` stay `null`.
- Deleting works as for any session (`DELETE /v1/sessions/{id}`, and the day is rescored);
  deleting the account removes everything. Sending a deleted session again creates it again.

**Order within a request** ([T5](#t5)). Plans are stored first, in request order, each in its own
transaction; so a session of the same request can name one of them. Then the sessions, **oldest
`started_at` first** (ties by id) whatever their order in the array, so that a record or an e1RM
is measured against the history before it. The `results` keep the request's order.

**Transactions.** Every item is its own unit: an item is stored completely or not at all, and a
failed item never undoes another. The finishing steps (queueing the days with the rescoring
event, then the records) run once after the last item, also when the client has gone.

**Retries.** The request is safe to repeat as it is. After a network failure, `429`, `503` or
`408` send the same request again (after `Retry-After`): items already stored come back
`unchanged`, and the days of an interrupted attempt that scoring has not finished are queued in the
answer. After `413` halve the number of sessions. A `200` with `rejected` items is final for those
items until the app changes them. A resend never undoes what the user changed in the app since
the import: such items come back `newer_on_server`, as they are.

**Rate limit and concurrency.** The request costs one token of the import's own budget (bursts of
5, then one every 5 seconds) however many items it holds. At most
one import per user runs at a time, across all devices and servers: a second one gets
`429`, `code` `import_in_progress`, `Retry-After: 10`, and none of its items is processed. The
server gives an import 50 s; if it runs out, the answer is `503 "request timed out"` with
`Retry-After`, and the items that were done stay stored.

**Not logged:** bodies, titles, notes and values are never written to the server log or a
metric label; only counts per status and the request id are.

**For the app.** Derive every id with the account (above): `uuid5(uuid5(importNamespace,
userID.lowercased), content)`, never from the file alone. Leave `origin` and `import_source` out
of the request. Create custom exercises with `POST /v1/exercises` first. Strip U+0000 from titles
and notes. Keep sets within an hour of their session and sessions within a day. On `429`
`import_in_progress` wait `Retry-After` and resend unchanged; on `413`, and on the `422` "at most
2500 sets per request", split the batch (halve it) and send the halves; on `403`
`import_not_enabled` hide the import. Treat `rejected` + `newer_on_server` as "already there,
changed by the user since": nothing to do. **After two accounts are merged** (an operator's
merge, `GET /v1/me` → `account_hint`), do not import the same file again: its ids derive from
the account's id, so the kept account would get the merged-away account's imported history a
second time, under other ids.

**Export and deletion.** `origin`, `import_source` and `assist_kg` are part of `GET /v1/sessions`
and `GET /v1/sessions/{id}`, so an export built from them includes them; account deletion
(`DELETE /v1/me`) removes imported sessions, plans and records with the rest of the account.

<a id="training-import-answers"></a>
#### Training import: answers to T1–T13

(The anchor `training-import-answers` is unchanged; the heading was "answers to T1–T12" until T13 was added.)

The app's questions from `docs/API_REQUESTS.md` → "Training import (open, 2026-10-23)", answered
against the platform as it is. **Changed** marks an answer that differs from the app's proposal.

| # | Answer |
| --- | --- |
| <a id="t1"></a>**T1** | Yes. The endpoint sets `origin: import` and `import_source` = `source` on every session; a per-session `origin` or `import_source` in the request is `400` (unknown field). `Session` and `SessionSummary` gain `origin` (`app` \| `import`, closed, default `app`) and `import_source` (string?, open). `PUT /v1/sessions/{id}` ignores both on input, so an app that echoes a `Session` back is not refused there, and cannot turn an imported session into an app one. **The app must leave both out of its import request** (encode them as absent). |
| <a id="t2"></a>**T2** | Yes, no `skipped`. A set that is sent was done. In a live session `completed_at: null` still means "planned, not done" and such a set counts for nothing; in an import it is refused (`invalid`), so a skipped set is never stored by accident. |
| <a id="t3"></a>**T3** | Convention confirmed: `load_type: bodyweight` → `weight_kg` is the added load and `Session.bodyweight_kg` the body weight. `null` and `0` mean the same for a bodyweight set: the effective weight, the records and the e1RM chart already treat them alike. **Changed:** not normalised on write. The value is stored as sent (live sets send `null`, and a read must show what was written), and the T10 comparison treats `null` and `0` as equal for `weight_kg` and `assist_kg`. |
| <a id="t4"></a>**T4** | `assist_kg` (number? on `Set`, 0–200, bodyweight sets only, not with a `weight_kg` above 0) instead of a negative `weight_kg`, which stays clamped to 0–500. The moved weight is body weight × factor + added load − `assist_kg`, floored at 0 (model 2026.10.2, `SCORING.md` → Assisted sets): the support lowers the set's volume and load, and an assisted set holds no record and gives no e1RM chart point; `null` and `0` are a plain bodyweight set. The same field is accepted by `PUT /v1/sessions/{id}`. |
| <a id="t5"></a>**T5** | Plans first, then sessions (oldest first); `plan_day_id` / `plan_exercise_id` may point into the request. They are validated. **Changed:** an unknown reference is not `422` for the request but a `rejected` item with `code` `unknown_plan_reference`, because the other items are still good. A session whose plan was rejected needs resending without the references. **Ids per account:** plan ids are global, so the app derives every id from the content under a namespace of the account (UUIDv5(import namespace, user id)); the same file in two accounts gives two plans. |
| <a id="t6"></a>**T6** | Confirmed. Enrolment moves only when a session is completed with `POST /v1/sessions/{id}/complete`, which the import never uses. No `SESSION_SCORED` or `PR` push for `origin: import`: the rescoring event carries no session, and notify refuses imported sessions as well. |
| <a id="t7"></a>**T7** | Yes. `days_touched` and `scoring.expected_within_sec` as in `SyncResponse` (estimate grows 2 s per queued day, max 300). The days stay in `GET /v1/me/sync` → `pending_days` until scored, and the silent refresh push follows once (`day` = the newest of `days_touched`; at most one per 5 minutes per account, so keep polling as the fallback). `days_touched` may also hold days of the user's other sessions whose load depends on the imported history. |
| <a id="t8"></a>**T8** | Yes: `POST /v1/plans/{id}/enroll` takes an optional `EnrollPost` `{started_at?, current_week?, current_day_index?}` (defaults: now, 1, 0). **Changed:** with a field set, an enrolment of that plan that is already active or paused is moved in place (`200`) instead of returned or resumed as it was. Ranges and `422`s: under the endpoint. |
| <a id="t9"></a>**T9** | In **Conventions**: body 1 MiB (`413`), ≤ 5 plans and ≤ 50 sessions (`422`), 50 s, one token per request from the import's own budget (bursts of 5, then one every 5 s). A second import while one runs: `429` + `Retry-After: 10` + `code` `import_in_progress` (new in the closed `code` list); nothing of that request was processed. |
| <a id="t10"></a>**T10** | Server fields are left out (`updated_at` of the session, scoring, `workout_id`, `prs`); **everything else the request sets is compared**, including each set's `updated_at` and `completed_at`, which the app derives deterministically, and `import_source`. `null` = `0` for `weight_kg` and `assist_kg`. Equal → `unchanged`. A re-sent import never overwrites a later edit, of a session (any field) or a plan (edited or archived): `newer_on_server`; any save of an imported item in the app counts as an edit, even one back to the imported content. Details: under the endpoint. |
| <a id="t11"></a>**T11** | The documentation was wrong, not the builder: the server stores a `bodyweight` plan target's `target_value` as sent and has never used it. Now documented: `null`, or the added load in kg (0–500). **Changed:** 0–500 is validated (`422` / `invalid`; it was unchecked). `PlanTarget.target_kg` stays `null` for `bodyweight`. The import may send `null`. |
| <a id="t12"></a>**T12** | Yes, today and now documented: `POST /v1/exercises` with an existing custom exercise's id replaces all of its fields, `archived` included, so it is `false` afterwards (`200`). `PATCH` with `archived: false` does the same without resending the rest. |
| <a id="t13"></a>**T13** | Yes, both already hold; no field changed. `results` has **one entry per submitted item whatever its status** (`created`, `unchanged`, `updated` or `rejected`; plans in request order, then sessions in request order; see `results` under the endpoint), so the app can match every item to a result by position and `id`. `X-Request-ID` is on every response, `2xx` included (Conventions → Request IDs), so log the header. |

**Decided since the answers** (model 2026.10.2, `docs/SCORING.md`; no shape changed):

1. *Scoring of assisted sets*: the support comes off the moved weight, `max(0, body weight ×
   factor + added − assist_kg)`, for volume and muscular load; an assisted set holds no record and
   gives no e1RM chart point ([T4](#t4)). Stored numbers moved with the model version
   (`GET /v1/model`, rescored after the deploy).
2. *Imported records*: they stay silent, the newest one too: no `pr` insight card and no push for
   a record an imported session holds; they are records everywhere else.

### Journal — behaviors and their impact

The morning journal ("How was yesterday?"): yes/no toggles, and a count or a time for a
few, about what the user did **on a day**. Once a behavior has enough days with and
without it, RYFT shows how the **morning after** differs: recovery, HRV and sleep
performance (`SCORING.md` → Journal). Built-in behaviors have fixed ids; custom ones get
their id from the app, like custom exercises. `name` follows `Accept-Language` as in
Train; `name_en` and `name_de` are always both present.

**Closed enums:** behavior `kind` (`yes_no`, `count`, `time`), `category`
(`substances`, `sleep`, `recovery`, `supplements`, `health`, `lifestyle`, `custom`),
impact `status` (`locked`, `unlocked`).

#### `GET /v1/behaviors` — the catalog with the user's choice

Every built-in behavior and the user's own (not deleted), by `category`, then `sort`.

<!-- type: []model.Behavior -->
```json
[ { "id": "bad67883-7fb1-5f98-9761-feba0a813536", "slug": "alcohol", "name": "Alcohol",
    "name_en": "Alcohol", "name_de": "Alkohol", "category": "substances", "kind": "yes_no",
    "default_on": true, "enabled": true, "is_custom": false, "sort": 10 },
  { "id": "89a9dd86-4767-5eed-9718-24370f52078b", "slug": "last_caffeine", "name": "Last caffeine",
    "name_en": "Last caffeine", "name_de": "Letztes Koffein", "category": "substances", "kind": "time",
    "default_on": false, "enabled": false, "is_custom": false, "sort": 40 } ]
```

| Field | Type | Notes |
| --- | --- | --- |
| `id` | uuid | Fixed for built-ins. |
| `slug` | string | Unique per owner; derived from the name for custom behaviors. |
| `name`, `name_en`, `name_de` | string | See Language above. |
| `category` | string | Closed enum above; custom behaviors are `custom` unless given one. |
| `kind` | string | `yes_no`; `count` (how many, e.g. drinks); `time` (a local `HH:MM`, e.g. the last coffee). |
| `default_on` | bool | On for users who never changed it. |
| `enabled` | bool | On the user's journal sheet. |
| `is_custom` | bool | The user's own. |
| `sort` | int | Order within the category. |

#### `PATCH /v1/behaviors` — choose behaviors

`{"enabled": {"<behavior id>": true, "<behavior id>": false}}` → `200` with the whole
list as `GET` returns it. `422` for an id that is not a built-in or the user's own.

#### `POST /v1/behaviors` · `DELETE /v1/behaviors/{id}` — custom behaviors

<!-- type: model.BehaviorInput shape -->
```json
{ "id": "3f1c…", "name": "Late screen meeting", "name_de": "Spätes Online-Meeting", "kind": "yes_no" }
```

Required: `id` (from the app), `name` (1–60 characters), `kind`. Optional: `name_de`
(default `name`), `category` (default `custom`). `201` with the `Behavior`, enabled;
repeating it with the same `id` updates it and answers `200`. `409` when the `id`
belongs to a built-in or another user's behavior; `422` on invalid values or past 50
custom behaviors. `DELETE` removes a custom behavior from the catalog (its past entries
stay, without effect on the impact list): `204`, idempotent; `403` for a built-in.

#### `GET /v1/journal/{day}` · `PUT /v1/journal/{day}` — one day's journal

`{day}` is the day the behaviors happened (the morning sheet asks about yesterday).

<!-- type: model.JournalDay -->
```json
{ "day": "2026-10-18", "answered": true, "answered_at": "2026-10-19T06:41:12Z", "editable": true,
  "entries": [
    { "behavior_id": "bad67883-7fb1-5f98-9761-feba0a813536", "value_bool": true, "value_num": null, "value_time": null },
    { "behavior_id": "8cf20bff-9124-5fba-95e5-fd2083b90318", "value_bool": true, "value_num": 2, "value_time": null },
    { "behavior_id": "89a9dd86-4767-5eed-9718-24370f52078b", "value_bool": true, "value_num": null, "value_time": "16:30" },
    { "behavior_id": "ce48b6cf-43e3-5c6b-baf9-0a13e5d767d9", "value_bool": false, "value_num": null, "value_time": null } ] }
```

| Field | Type | Notes |
| --- | --- | --- |
| `day` | string | `YYYY-MM-DD`, local. |
| `answered` | bool | The day was saved at least once. A day never saved is unknown, not "no". The Today card asks until yesterday is answered. |
| `answered_at` | timestamp? | Last save; `null` when not answered. |
| `editable` | bool | Within the last 14 days and not in the future. |
| `entries` | `[JournalEntry]` | `[]` when not answered. |

`JournalEntry`: `behavior_id`; `value_bool` (bool, always: did it happen); `value_num`
(int?, `count` behaviors: how many, ≥ 1 when `value_bool`); `value_time` (string?,
`time` behaviors: local `HH:MM` when `value_bool`). Other kinds leave both `null`.

`PUT` takes `{"entries": [JournalEntry, …]}` and **replaces** the day: send every
behavior the sheet showed, the ones left off as `value_bool: false`. That is what makes
them a "no"; a behavior not sent that day counts as unknown for it. Returns the
`JournalDay`. `422` when the day is not `editable`, for a behavior that is not
the user's, a duplicate, or a value that does not fit the kind; `400` for unknown fields.

#### `GET /v1/behaviors/impact` — how behaviors change the morning after

Computed on request from the last 90 days: every entry day D with a scored morning on
D+1. A behavior is `unlocked` with at least 5 days with it and 5 without (`needed` says
how many more). Each effect is the difference **yes − no** of the mean, with a 90 %
bootstrap interval; `significant` when the interval excludes 0.

<!-- type: model.BehaviorImpacts -->
```json
{ "window_days": 90, "computed_at": "2026-10-19T06:45:03Z",
  "impacts": [
    { "behavior_id": "bad67883-7fb1-5f98-9761-feba0a813536", "slug": "alcohol", "name": "Alcohol", "kind": "yes_no",
      "status": "unlocked", "n_yes": 12, "n_no": 31, "needed": { "yes": 0, "no": 0 },
      "recovery":          { "delta": -14.2, "ci_lo": -19.8, "ci_hi": -8.1, "significant": true,  "n_yes": 12, "n_no": 31 },
      "hrv_pct":           { "delta": -11.5, "ci_lo": -17.0, "ci_hi": -5.9, "significant": true,  "n_yes": 12, "n_no": 30 },
      "sleep_performance": { "delta": -3.0,  "ci_lo": -8.2,  "ci_hi": 2.4,  "significant": false, "n_yes": 12, "n_no": 31 } },
    { "behavior_id": "ce48b6cf-43e3-5c6b-baf9-0a13e5d767d9", "slug": "sauna", "name": "Sauna", "kind": "yes_no",
      "status": "locked", "n_yes": 2, "n_no": 20, "needed": { "yes": 3, "no": 0 },
      "recovery": null, "hrv_pct": null, "sleep_performance": null } ] }
```

| Field | Type | Notes |
| --- | --- | --- |
| `impacts` | `[BehaviorImpact]` | Every enabled behavior and every one with entries in the window: `unlocked` first, by the size of the recovery effect; then `locked`, fewest days needed first. |
| `n_yes`, `n_no` | int | Entry days with and without it that have a scored morning after (recovery). |
| `needed` | `{yes, no}` | More days needed to unlock; `0, 0` when unlocked. |
| `recovery` | `BehaviorEffect?` | Recovery points (0–100) the morning after: yes − no. `null` while locked. |
| `hrv_pct` | `BehaviorEffect?` | HRV, in % of the mean on "no" mornings. `null` while locked or with fewer than 5 + 5 nights with HRV. |
| `sleep_performance` | `BehaviorEffect?` | Sleep performance points of the night after. `null` like `hrv_pct`. |

`BehaviorEffect`: `delta`, `ci_lo`, `ci_hi` (one decimal), `significant`, and the `n_yes` /
`n_no` it rests on. A yes is `value_bool` for every kind (a `count` of 0 or a `time`
behavior that did not happen is a no). Show `−14 recovery` as points, not a percentage
of recovery; the CI as a thin range bar.

<a id="recovery-without-a-watch--check-ins-and-session-rpe-d291d295-not-served-yet"></a>
<a id="recovery-without-a-watch--check-ins-and-session-rpe-d291d297"></a>
### Recovery without a watch — check-ins and session RPE (D291–D295, D298, D299)

A user who does not wear a watch at night still gets a recovery estimate: a **morning check-in** (when they
went to bed and woke up, how well they think they slept, how fresh they feel, whether they are sore) and,
for a workout without heart rate, a **session RPE** (how hard it felt, 1–10). The server computes the sleep
duration, a recovery estimate 0–100 and how much data it rests on. Wearable data always wins: a check-in
is the fallback, never a second opinion (D291).

**When it is served.** From 2026-11-27 (the implementation PR; D298, D299), behind the flag `recovery.checkin`
(`GET /v1/config`): enabled at 0 %, so on only for allow-listed testers, and only after a published privacy
version names the check-in. A server older than that answers every route here with `404` without a `code` (an
unknown route). While the flag is off for the account, the two writes and `GET /v1/recovery/status` answer that
`404`; the reads of stored
check-ins and both `DELETE`s keep working. **On that `404`, hide the check-in and the RPE prompt; never drop
the workout, the day or any other local data** (it is not the `404` of a resource that is gone). The bodies
of the examples are `json` blocks tied to their model types (`model.RecoveryCheckin`, `RecoveryCheckinPut`,
`RecoveryStatus`, `WorkoutRPEPut`; D295); the request and status lines stay `http`.

**The wearable night** (D291). One rule decides everything below: the night ending on the day is a
**wearable night** when it has asleep stages (`asleep`, `core`, `deep`, `rem`; an `in_bed`-only night, such
as the iPhone's, is not one) or HRV readings in the sleep window, and `DailyScore.recovery` is not `null`. A resting heart rate alone does not make one: a watch worn only by day
writes resting heart rate every day, and its user is the `medium` tier.

**Tiers** (`RecoveryStatus.confidence`, a **closed** enum):

| Tier | When | `source` | `confidence` |
| --- | --- | --- | --- |
| Wearable night | The day has a wearable night. | `wearable` | `high` |
| Day watch + check-in | No wearable night; a check-in for the day; the day before has wearable heart rate in at least 8 distinct hours. | `checkin` | `medium` |
| Check-in only | No wearable night; a check-in for the day; less heart rate than that the day before. | `checkin` | `low` |
| Nothing | Neither. | `none` | `null` |

A sync that later brings a wearable night for a day that has a check-in **supersedes** the check-in: it stays
stored and readable (`superseded: true`), and the day's status, the briefing and the periodization use the
wearable. Deleting that wearable data makes the check-in current again. While the flag is off, stored
check-ins and ratings count nowhere (status, readiness, load, the N2R bedtime): the flag is a kill switch,
and they stay stored and readable. That includes the Fitness `DailyScore.training_load` (D308): with the flag
off its cardio part is heart-rate TRIMP alone, and a rating makes no day a data day.

**The Today ring** (decided 2026-11-27, D291). On a day without a wearable night, the Today ring shows the
check-in's estimate: `RecoveryStatus.recovery_score` while `source` is `checkin`, **visibly marked as
estimated**, with `confidence` (`medium`, `low`) saying how much it rests on. The app takes the label from
`source` and `confidence`, never from the number. `DailyScore.recovery` and `readiness` keep their meaning: they
stay wearable-only and `null` on such a day, so trends, baselines, insights and `GET /v1/trends` never contain a
check-in. With `source` `wearable` the ring shows `DailyScore.recovery` as today; with `none` it stays empty.

**Who is asked** (decided 2026-11-27, D291). The one rule above, with no special case: a night with asleep stages
from a sleep-only tracker but no recovery (no heart rate, no HRV) is not a wearable night, so its user is asked
too, and the check-in is scored on the reported times; the measured sleep is not blended in. A night typed into
Apple Health by hand counts as measured (the sync does not mark it); no sync field is added for it now. Apple's
workout effort score is not read: `session_rpe` comes only from the user's rating in RYFT.

**Answers common to every route here.** They are api routes under the Conventions: the bearer, the rate
limits, App Attest, the beta gate (`403 invite_required`), 64 KiB bodies with unknown fields `400`,
`X-Request-ID`, `401`, `503` with `Retry-After`. The writes (`PUT /v1/recovery/checkins/{date}`,
`PUT /v1/workouts/{id}/rpe`) store health data and need consent to the policy in force
(`403 consent_required`; `CONSENT_ENFORCE=warn` acts as `on`, as for Nutrition writes and the import). The
reads and the two `DELETE`s need no consent and work while the flag is off (the owner's access and erasure,
as for Nutrition). No new `code`.

#### `PUT /v1/recovery/checkins/{date}` — the morning check-in

`{date}` is the **wake day** (`YYYY-MM-DD`): the night that ends on `{date}` belongs to it, as everywhere
in this API. One check-in per account and wake day; `PUT` **replaces** it (an idempotent upsert: the same
body twice gives the same check-in, `created_at` unchanged). Body `RecoveryCheckinPut`, every field required:

```http
PUT /v1/recovery/checkins/2026-11-26
Authorization: Bearer <access token>
Content-Type: application/json
```

<!-- type: model.RecoveryCheckinPut -->
```json
{ "bedtime": "2026-11-25T22:10:00Z", "wake_time": "2026-11-26T05:40:00Z", "tz_offset_sec": 3600,
  "perceived_sleep_quality": 7, "perceived_freshness": 6, "soreness": false }
```

| Field | Type | Rule |
| --- | --- | --- |
| `bedtime` | timestamp | When the user went to bed (as they report it; UTC). |
| `wake_time` | timestamp | When they woke up (UTC). After `bedtime`, by 60 to 960 minutes (1–16 h). Not more than 5 minutes in the future. |
| `tz_offset_sec` | int | The UTC offset of the clock the user saw at `wake_time` (as on a HealthKit workout), −50400 to 50400, a multiple of 60 (`TimeZone.current.secondsFromGMT(for: wakeTime)`). `{date}` must be the calendar date of `wake_time + tz_offset_sec`. |
| `perceived_sleep_quality` | int | 1–10: how well they think they slept (1 very poorly, 10 very well). |
| `perceived_freshness` | int | 1–10: how fresh they feel now (1 exhausted, 10 fully fresh). |
| `soreness` | bool | They feel sore. Captured with **zero weight** (decided 2026-11-27, D292): stored, shown, exported and kept for a later calibration; it moves neither the score nor `acute_drop` nor the readiness state, and only adds the reason `soreness_reported`. |

`{date}` must be within the last 14 days (today included, the account's timezone), like the journal. A
number with a fraction in an `int` field is `400` (it does not decode). `422` for everything else above: a
value out of range, `wake_time` not after `bedtime`, a duration outside 60–960 minutes, `{date}` that is not
the wake day, older than 14 days or in the future, a `wake_time` more than 5 minutes in the future. `404`
while the flag is off.
`200` with the `RecoveryCheckin`:

<!-- type: model.RecoveryCheckin -->
```json
{ "date": "2026-11-26", "bedtime": "2026-11-25T22:10:00Z", "wake_time": "2026-11-26T05:40:00Z", "tz_offset_sec": 3600,
  "perceived_sleep_quality": 7, "perceived_freshness": 6, "soreness": false,
  "sleep_duration_min": 450, "recovery_score": 77,
  "components": { "wellness": 63, "wellness_absolute": 63, "wellness_personal": null, "duration": 100, "regularity": null, "n2r": null },
  "acute_drop": false, "confounders": [], "confidence": "low", "superseded": false, "n2r_bedtime_applied": false,
  "model_version": "2026.11.1", "created_at": "2026-11-26T05:52:10Z", "updated_at": "2026-11-26T05:52:10Z" }
```

| Field | Type | Notes |
| --- | --- | --- |
| `date`, `bedtime`, `wake_time`, `tz_offset_sec`, `perceived_sleep_quality`, `perceived_freshness`, `soreness` | | As sent. |
| `sleep_duration_min` | int | `wake_time − bedtime` in whole minutes. Time in bed as the user reports it: nothing is taken off for falling asleep or waking at night. |
| `recovery_score` | int | 0–100, the hybrid estimate (below). Always present on a stored check-in. |
| `components` | `RecoveryComponents` | The parts behind it, each 0–100: `wellness` (what enters the score), `wellness_absolute`, `wellness_personal` (int?, `null` until there are 5 check-ins in the 14 days before), `duration`, `regularity` (int?, `null` with fewer than 3 nights to compare), `n2r` (int?, yesterday's Nutrition-to-Recovery score; `null` without one). A `null` part is left out and the weights of the others are scaled up. |
| `acute_drop` | bool | The check-in is well below the user's usual: the personal `z` (below; it needs 5 check-ins in the 14 days before, its SD floored at 6) is −1.5 or lower, or quality and freshness are both ≤ 4. |
| `confounders` | `[string]` | With `acute_drop`, what the evening before may explain it (D294): Nutrition-to-Recovery tags `alcohol_above_035gkg`, `caffeine_bed_high`, `late_satfat_meal`; journal behaviors of the day before `journal_alcohol` (`alcohol` or `alcohol_drinks`), `journal_late_caffeine` (`caffeine_after_2pm`, or `last_caffeine` within 8 h of `bedtime`), `journal_late_meal` (`late_meal`), and the journal states of the day before `journal_sick` (`sick`), `journal_travel` (`travel`), `journal_work_stress` (`work_stress`; decided 2026-11-27). An **open** set: ignore a value you don't know. `[]` without `acute_drop` or without one found. |
| `confidence` | string | `medium` or `low` (the tiers above). |
| `superseded` | bool | `date` has a wearable night: the day uses it, not this check-in. |
| `n2r_bedtime_applied` | bool | Yesterday's Nutrition-to-Recovery uses this `bedtime` (the account is enrolled, the flag is on and the night has no measured sleep start; D293). |
| `model_version` | string | The scoring model that computed it (`GET /v1/model`). A newer model rescores stored check-ins. |
| `created_at`, `updated_at` | timestamp | First save; last change of the content. |

**The score** (D292; every constant is a versioned RYFT heuristic unless cited, `docs/SCORING.md`):

- `wellness_absolute` = `(0.65 · quality + 0.35 · freshness − 1) / 9 · 100` (1 → 0, 10 → 100). Hooper-style
  self-report (Hooper & Mackinnon 1995); the weights are RYFT's.
- `wellness_personal`, from 5 check-ins in the 14 days before `{date}`: `z = (absolute − mean) / max(SD, 6)`,
  `personal = clamp(50 + 25 · z, 0, 100)`; then `wellness = 0.7 · absolute + 0.3 · personal`. Without it,
  `wellness = absolute`.
- `duration`: 100 from the lower edge `L` to `L + 120` minutes (7.5–9.5 h by default); below `L` linear down
  to 40 at 5 h, 40 below that; above `L + 120` minus 10 per hour, never under 75. `L` is 450 minutes, or
  `User.sleep_base_min` (clamped to 360–600) while `sleep_base_source` is `learned` or `manual`.
- `regularity`: the sleep midpoint (local clock, `tz_offset_sec`) against the circular mean of the up to 7
  nights before (a wearable night or a check-in, the wearable first; at least 3): 100 within 30 minutes, 50
  from 120 minutes, linear between.
- `recovery_score` = `0.50 · wellness + 0.30 · duration + 0.10 · regularity + 0.10 · n2r` over the parts
  present, rounded and clamped to 0–100.

So 5 h with quality and freshness 3 and no history is **29**; 8 h with 9 and 9 is **93**.

A check-in's score depends on the check-ins before it: changing or deleting one rescores the later ones
within 14 days. `GET /v1/me/sync` → `pending_days` does not list them; the answer of the `PUT` is final for
its own day.

#### `GET /v1/recovery/checkins?from=&to=` · `GET /v1/recovery/checkins/{date}` · `DELETE /v1/recovery/checkins/{date}`

The range takes the `from`/`to` of `GET /v1/days` (both optional, default the 30 days ending today; `400` on a
malformed date, `422` when `from > to` or the range is over 400 days) and returns `[RecoveryCheckin]`, oldest
first, superseded ones included (`[]` when none). It is also what the app's data export reads. One day:
`200 RecoveryCheckin`, `404` when there is none. `DELETE`: `204`, also when there was none; the day falls
back to whatever else it has, and yesterday's Nutrition-to-Recovery returns to the expected bedtime. Both
work while the flag is off.

```http
GET /v1/recovery/checkins?from=2026-11-25&to=2026-11-26
```

<!-- type: []model.RecoveryCheckin -->
```json
[ { "date": "2026-11-26", "bedtime": "2026-11-25T22:10:00Z", "wake_time": "2026-11-26T05:40:00Z", "tz_offset_sec": 3600,
    "perceived_sleep_quality": 7, "perceived_freshness": 6, "soreness": false,
    "sleep_duration_min": 450, "recovery_score": 77,
    "components": { "wellness": 63, "wellness_absolute": 63, "wellness_personal": null, "duration": 100, "regularity": null, "n2r": null },
    "acute_drop": false, "confounders": [], "confidence": "low", "superseded": false, "n2r_bedtime_applied": false,
    "model_version": "2026.11.1", "created_at": "2026-11-26T05:52:10Z", "updated_at": "2026-11-26T05:52:10Z" } ]
```

#### `GET /v1/recovery/status` — today's recovery: which source, and whether to ask

`RecoveryStatus` for today (the account's timezone). The same object is `CoachingBriefing.recovery` (below);
this route serves accounts without the coaching pilot, which have no briefing (D291). `404` while the flag
is off.

```http
GET /v1/recovery/status
```

<!-- type: model.RecoveryStatus -->
```json
{ "date": "2026-11-26", "source": "none", "confidence": null, "recovery_score": null, "needs_checkin": true,
  "checkin": null, "suggested_bedtime": "22:45", "suggested_wake_time": "06:45", "suggestion_basis": "expected_bedtime" }
```

| Field | Type | Notes |
| --- | --- | --- |
| `date` | string | Today, `YYYY-MM-DD`, the wake day it describes. |
| `source` | string | `wearable`, `checkin` or `none` (the tiers above). **Closed.** |
| `confidence` | string? | `high`, `medium`, `low`; `null` with `none`. **Closed.** |
| `recovery_score` | int? | `wearable`: `DailyScore.recovery`; `checkin`: `RecoveryCheckin.recovery_score`; `null` with `none`. |
| `needs_checkin` | bool | Ask for the check-in now: it is 04:00 or later locally, today has **no wearable night** (above), and there is no check-in for today. The sync does not say which sleep was typed into Apple Health by hand, so a typed night with asleep stages on a day with a recovery counts as a wearable night (decided 2026-11-27: kept so, no sync field for now; D291). |
| `checkin` | `RecoveryCheckin?` | Today's check-in; `null` without one. |
| `suggested_bedtime`, `suggested_wake_time` | string? | Local `HH:MM` to pre-fill the check-in: the median of the check-ins of the last 7 days (at least 3), else the Nutrition-to-Recovery `expected_bedtime` and 8 hours after it, else `null`. Never a recommendation to the user; the Sleep Planner (`GET /v1/sleep/plan`) stays that. |
| `suggestion_basis` | string? | `checkins_7d`, `expected_bedtime`, or `null` with no suggestion. **Closed.** |

#### `PUT /v1/workouts/{id}/rpe` · `DELETE /v1/workouts/{id}/rpe` — session RPE

How hard a workout felt, the session RPE of Foster et al. (2001), 1–10. Meant for a workout without heart rate
(entered by hand in Apple Health, `was_user_entered`, or a Train session without a watch: rate
`Session.workout_id`). Any of the user's workouts can be rated; the rating counts for load only where heart
rate or power cannot (D293). The rating is the user's own input in RYFT: the app does not forward Apple's
workout effort score as `session_rpe` (decided 2026-11-27).

```http
PUT /v1/workouts/7d1b6c3e-2c1a-4b8e-9d3a-5a0e4f6b8c12/rpe
Authorization: Bearer <access token>
Content-Type: application/json
```

<!-- type: model.WorkoutRPEPut -->
```json
{ "session_rpe": 8 }
```

`200` with the `Workout`:

<!-- type: model.Workout -->
```json
{ "id": "7d1b6c3e-2c1a-4b8e-9d3a-5a0e4f6b8c12", "activity": "strength", "start": "2026-11-25T17:00:00Z", "end": "2026-11-25T18:00:00Z",
  "source": "Tim's iPhone", "session_rpe": 8, "session_rpe_load": 480 }
```

Body `WorkoutRPEPut`: `session_rpe` (number, 1–10 in steps of 0.5; else `422`). Answers the `Workout` with
the rating. `404` when the workout is not the user's or the flag is off; `422` on a hidden duplicate
(`duplicate_of` set): rate the primary. `PUT` replaces the rating; `DELETE` removes it (`204` for any of the
user's workouts, rated or not; `404` for a workout that is not the user's or no longer exists, which the app
treats as done; it works while the flag is off). The rating belongs to the workout: a sync of the same
HealthKit workout keeps it, the same-source fold (Duplicate workouts) and a session re-attached to another
workout move it along, and a HealthKit deletion of the workout deletes it.

`Workout` gains two read-only fields, on every route that returns workouts (`GET /v1/workouts`,
`GET /v1/workouts/{id}`, `GET /v1/days/{day}` → `workouts`); `POST /v1/sync` ignores them on upload:

| Field | Type | Notes |
| --- | --- | --- |
| `session_rpe` | number? | The rating. Omitted when there is none. |
| `session_rpe_load` | int? | Foster's session load in arbitrary units: the duration in whole minutes (rounded) × `session_rpe`, rounded (60 minutes at 8 is 480). Omitted when there is no rating. |

**Load.** The coaching training load (`CoachingBriefing.training_load`: `acute_7d`, `chronic_28d_weekly`, `acwr`,
`tsb`) counts a rated workout that has no usable heart rate and no power on its TRIMP scale: Banister's TRIMP
with `session_rpe / 10` in place of the heart-rate-reserve fraction, `minutes × r × a × e^(b·r)` with the
constants the heart-rate path uses for the user's sex. 60 minutes at 8 (480 AU) is **151** with `sex`
unspecified, 143 male, 157 female. Heart rate or power, when present, wins and the rating only shows. **Day
strain does not use the rating** (decided 2026-11-27, D293). `DailyScore.strain`, its sleep-need top-up and
`WorkoutDetail.trimp` stay based on heart rate and the muscular load of logged sessions. In the coaching
briefing the rating feeds acute and chronic load, ACWR and TSB. The Fitness tab uses
`DailyScore.training_load` (D304, D308), with separate cardio and muscular loads and its own band.
A workout without usable heart rate can contribute there using its rating on the day-strain TRIMP scale,
but it does not use power, and its `acute_7d` is not this one's.

#### `CoachingBriefing.recovery` and `N2RScore.bedtime_source`

`GET /v1/coaching/daily-briefing` gains `recovery`: the `RecoveryStatus` above for today, also when the
briefing's `local_date` is still yesterday (before the expected bedtime); `null` while `recovery.checkin` is off.
`readiness` and `training_load` come with a coaching `plan`, as today (without a goal profile, `plan` is `null`,
`readiness` `UNKNOWN`). Where the HRV path yields `UNKNOWN` (no overnight HRV, or not enough of it for its
baseline) and the day has a current check-in, `readiness` uses the check-in (D294):

| Check-in | `readiness` | `readiness_reasons` |
| --- | --- | --- |
| No `acute_drop` | `OPTIMAL` | `[]` |
| `acute_drop` with `confounders` | `ACUTE_LIFESTYLE_SUPPRESSION` (as today) | the `confounders`, then `checkin_below_usual` or `checkin_low_quality_and_freshness` |
| `acute_drop` without | **`LOW_RECOVERY_UNEXPLAINED`** (new) | `checkin_below_usual` or `checkin_low_quality_and_freshness` |

`soreness` adds `soreness_reported` to the reasons and changes nothing else. `journal_sick`, `journal_travel` and
`journal_work_stress` explain a drop like the other confounders (decided 2026-11-27), so a drop with one of them
is `ACUTE_LIFESTYLE_SUPPRESSION`, not `LOW_RECOVERY_UNEXPLAINED`; with `journal_sick` the plan stays protective
(no deficit, the carbohydrate floor), as for an unexplained drop. These three apply to the check-in path only;
the HRV path's confounders do not change. `LEA_GUARDRAIL_ACTIVE` and the HRV path come first, as
today. `LOW_RECOVERY_UNEXPLAINED` gets the protective plan of the HRV path's unexplained drop (no deficit, the
carbohydrate floor). `readiness` gains this one value; **treat a value you don't know as `UNKNOWN`**. Copy for
it and for `ACUTE_LIFESTYLE_SUPPRESSION` from a check-in says what the user reported ("you rated your sleep and
freshness lower than usual", "you noted feeling sick"), never a cause in the body ("your nervous system is
fatigued" is out).

**The status `sick` is the Nutrition sick mode** (D332, served behind the flag). While the status (`GET /v1/me/status`) of the
briefing's `local_date` (which can still be yesterday before the expected bedtime) is `sick` and
`flags["today.recommendation"]` is on and the account’s current consent version names the status, the plan is protective whatever the readiness:
no deficit (`deficit_suspended: true` for a fat-loss goal) and the carbohydrate floor, as for `journal_sick` above,
and `readiness_reasons` gains `status_sick` (last, once). `readiness` and `readiness_display` do not change.
`injured`, `travelling` and `on_break` change nothing in the plan. The journal's one-day "Feeling sick" stays as it is.
Today's live plan feeds `n2r.budget` on the Nutrition routes, so on a sick day their energy and carbohydrate targets
follow the same protective plan; a past day's frozen plan does not change.

**`readiness_display`, the neutral name** (decided 2026-11-27, D294). `CoachingBriefing` gains `readiness_display`
(string, always present from 2026-11-27 on, on every briefing and independent of the flag): the name to show and to key
copy on. It equals `readiness`, except that **`AUTONOMIC_FATIGUE` is shown as `LOW_RECOVERY_UNEXPLAINED`**: what
was observed (recovery below the user's usual, no lifestyle explanation), not a cause. `readiness` itself does not
change: the HRV path still emits `AUTONOMIC_FATIGUE` there, so existing clients keep decoding and branching on it,
and the plan logic (deficit, carbohydrate floor) still follows `readiness`. The app shows copy from
`readiness_display` when present and falls back to `readiness` when it is absent (an older server); an unknown
value reads as `UNKNOWN`. Which path produced it is in `readiness_reasons` and `recovery.source`. No copy, on
either path, claims a physiological cause.

A fat-loss account with one rated workout (60 minutes at RPE 8, no heart rate) in its history, after a
short night it rated 3 and 4; yesterday's logging was below the N2R threshold, so `n2r_score` is `null` and
the check-in has no `n2r` part (an excerpt: `…` stands for fields that do not change):

<!-- type: model.CoachingBriefing shape -->
```json
{ "local_date": "2026-11-26",
  "plan": { "energy_target_kcal": 2480, "session_class": "REST", "deficit_suspended": true, … },
  "readiness": "LOW_RECOVERY_UNEXPLAINED", "readiness_display": "LOW_RECOVERY_UNEXPLAINED",
  "readiness_reasons": ["checkin_low_quality_and_freshness"],
  "training_load": { "acute_7d": 151.3, "chronic_28d_weekly": 37.8, "acwr": 4.0, "tsb": -113.5 },
  "n2r": { "version": "1.2.0", "n2r_score": null, …, "bedtime": "2026-11-26T22:00:00Z", "bedtime_source": "expected", "tags": [] },
  "yesterday_n2r": { "version": "1.2.0", "n2r_score": null, …, "bedtime": "2026-11-26T00:40:00Z", "bedtime_source": "checkin", "tags": [] },
  "morning_biometrics": null, "cards": [ … ],
  "recovery": { "date": "2026-11-26", "source": "checkin", "confidence": "low", "recovery_score": 31, "needs_checkin": false,
                "checkin": { "date": "2026-11-26", "bedtime": "2026-11-26T00:40:00Z", "wake_time": "2026-11-26T05:40:00Z", "tz_offset_sec": 3600,
                             "perceived_sleep_quality": 3, "perceived_freshness": 4, "soreness": false,
                             "sleep_duration_min": 300, "recovery_score": 31,
                             "components": { "wellness": 26, "wellness_absolute": 26, "wellness_personal": null, "duration": 40, "regularity": null, "n2r": null },
                             "acute_drop": true, "confounders": [], "confidence": "low", "superseded": false, "n2r_bedtime_applied": true,
                             "model_version": "2026.11.1", "created_at": "2026-11-26T05:52:10Z", "updated_at": "2026-11-26T05:52:10Z" },
                "suggested_bedtime": "23:00", "suggested_wake_time": "07:00", "suggestion_basis": "expected_bedtime" } }
```

`N2RScore` (`n2r`, `yesterday_n2r`, the Nutrition daily summaries) gains `bedtime_source`: `expected` (the
profile's `expected_bedtime`), `wearable` (the night's measured sleep start) or `checkin` (the check-in of the
next morning; D293), a **closed** enum. It is absent when `bedtime` is `null` (no expected bedtime and nothing
measured or reported), and absent on a server before 2026-11-27: read absent as unknown. Sent on every briefing and Nutrition summary from 2026-11-27, whatever the flag (with the flag off, or without a check-in, it is `expected` or `wearable`). **Retroactive N2R:** these
N2R values are computed when they are read, so a check-in saved or deleted changes the day before's N2R at once,
with the reported bedtime in its alcohol, caffeine and late-meal penalties. `bedtime_source` and the check-in's
`n2r_bedtime_applied` say which bedtime was used. A wearable night's measured sleep start beats the check-in.

<a id="hydration"></a>

### Hydration — tags, logs and the daily guide value (D390–D395; served behind the flag, not served yet)

#### Access and errors

Hydration belongs to the signed-in account. The gates follow the diary's order. Hydration is free and has no age gate.

| Order | Gate | Answer if refused |
| --- | --- | --- |
| 1 | Standard bearer and App Attest checks | `401` or `403 app_attest_required` |
| 2 | The diary's beta gate on every `/v1/hydration/*` route, including both `DELETE`s | `403 invite_required` with `BETA_GATE=on`. With `warn`, the request continues with `X-RYFT-Gate: invite_required`. |
| 3 | `hydration.enabled` on the `/v1/hydration/*` reads and `POST`, `PUT` and `PATCH` | `404` without a `code` while off. |
| 4 | Current health-data consent for `POST`, `PUT` and `PATCH`. The grant's policy version must name hydration. `2026-12-08` is the first such version. | `403 consent_required` with `CONSENT_ENFORCE=on` or `warn`. Hydration writes treat `warn` as `on`, like the diary. |

Both `DELETE`s work with the flag off and without consent. Owner reads continue after a withdrawal while the flag
is on. Withdrawal leaves the saved data in place and the goal's sweat source becomes `none`. When consent is
enforced, a write whose admitting grant was withdrawn or replaced before its transaction acquires the consent
lock returns the gate's `403 consent_required` and stores nothing. With `CONSENT_ENFORCE=off`, writes follow
the diary and bypass this consent gate. The account export
has the standard bearer and App Attest checks and works outside the beta, flag and consent gates.

Requests and responses with bodies use JSON. Write bodies are at most 64 KiB. Malformed JSON is `400`, invalid
fields are `422`, and reads use `Cache-Control: no-store`. The API keeps volumes, names (including tag names) and
caffeine out of server logs. The tag and log path parameters contain only UUIDs: a path ID that is not a
lowercase-or-uppercase 36-character UUID (or is the nil UUID) is `400`. Write bodies accept only the fields shown
here: an unknown field is `400`, so a newer build must not send a field before this contract lists it.

#### Tags and stickers

The app generates a UUID and writes one NDEF URI record with `https://ryftlab.de/h/{tag_id}`. The universal link
opens the app. The site's static fallback shows English and German on the same URL. It reads no tag or URL data
and runs no analytics (D393).

Tags are keyed by `(user_id, tag_id)`. `GET /v1/hydration/tags/{tag_id}` returns `200 HydrationTag` for the
caller's live tag. An unknown tag, a deleted tag and a tag configured only by another account all return the
same `404` without a `code`. With Hydration available, a scan that gets this answer offers to set up the sticker
for this account with `PUT`.

`PUT /v1/hydration/tags/{tag_id}` takes `HydrationTagInput`. `name` is 1–60 characters after trimming, and
`volume_ml` is an integer from 50 to 3,000. The app offers presets of 250, 500, 750 and 1,000 ml. `drink_type`
is currently `water`, `electrolytes`, `coffee` or `tea` (additive). `default_mode` is `instant` or `ask_half`.
Optional `caffeine_mg` is nullable, 0–1,000 mg per full serving.

<!-- type: model.HydrationTagInput -->
```json
{
  "revision": 0,
  "name": "Bottle",
  "volume_ml": 500,
  "drink_type": "water",
  "default_mode": "ask_half",
  "caffeine_mg": null
}
```

| Revision and existing record | Answer |
| --- | --- |
| `0`, no tag for this account | `201 HydrationTag` |
| `0`, the account's tag is a tombstone | `409 hydration_tag_deleted` |
| `0`, the account has a live tag with identical fields | `200 HydrationTag` replay |
| The current revision of a live tag | `200 HydrationTag` with the revision incremented by 1 |
| `0` with different fields on a live tag, a stale revision, or a nonzero revision on a tombstone | `409 revision_conflict` |

The account can have at most 100 live tags. Creating or restoring one above that cap returns `409 hydration_tag_limit`.

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "code": "hydration_tag_deleted", "request_id": "00000000-0000-7000-8000-000000000417" }
```

<!-- type: model.HydrationTag -->
```json
{
  "tag_id": "0b4a1f48-07a1-464f-a274-8ce9b4dcdc3a",
  "name": "Bottle",
  "volume_ml": 500,
  "drink_type": "water",
  "default_mode": "ask_half",
  "caffeine_mg": null,
  "revision": 1,
  "created_at": "2026-12-07T08:30:00Z",
  "updated_at": "2026-12-07T08:30:00Z",
  "deleted_at": null
}
```

`GET /v1/hydration/tags` returns `200 HydrationTagList` with the account's live tags, newest first.

<!-- type: model.HydrationTagList -->
```json
{
  "tags": []
}
```

`POST /v1/hydration/tags/{tag_id}/restore` takes `HydrationTagInput` with the tombstone's revision from the change
feed and the full preset to save. The usual write gates and tag cap apply. The matching tombstone becomes live
at revision + 1 with a new change sequence. The response is `200 HydrationTag`. A live tag at exactly one
revision above the supplied revision with identical fields returns the same `200` without another change.
An unknown tag returns `404` without a `code`. Any other revision or field conflict returns `409 revision_conflict`.

<!-- type: model.HydrationTagInput -->
```json
{
  "revision": 2,
  "name": "Bottle",
  "volume_ml": 500,
  "drink_type": "water",
  "default_mode": "ask_half",
  "caffeine_mg": null
}
```

<!-- type: model.HydrationTag -->
```json
{
  "tag_id": "0b4a1f48-07a1-464f-a274-8ce9b4dcdc3a",
  "name": "Bottle",
  "volume_ml": 500,
  "drink_type": "water",
  "default_mode": "ask_half",
  "caffeine_mg": null,
  "revision": 3,
  "created_at": "2026-12-07T12:45:00Z",
  "updated_at": "2026-12-07T12:45:00Z",
  "deleted_at": null
}
```

`DELETE /v1/hydration/tags/{tag_id}?revision=3` takes the last seen live revision as a positive 32-bit integer.
A matching live tag becomes a tombstone and the API returns `204` with an empty body. An existing tombstone or
unknown ID returns the same empty `204` without changing anything. A live tag at another revision returns
`409 revision_conflict` and stays live. A missing or invalid `revision` returns `422`. The request has no body
and works with the flag and consent off. Deleting a tag leaves its drink logs intact.

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "code": "revision_conflict", "request_id": "00000000-0000-7000-8000-000000000418" }
```

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "request_id": "00000000-0000-7000-8000-000000000419" }
```

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "request_id": "00000000-0000-7000-8000-000000000420" }
```

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "code": "hydration_tag_limit", "request_id": "00000000-0000-7000-8000-000000000421" }
```

#### Drink logs

`POST /v1/hydration/logs` takes `HydrationLogInput`. The app supplies `client_log_id` and may include a `tag_id`.
The server stores that tag ID as given, including when there is no corresponding live tag. `volume_ml` is an
integer from 1 to 5,000, `drink_type` uses the tag's set, and optional `caffeine_mg` is nullable, 0–1,000 mg.
`source` is `nfc`, `quick_add` or `manual`. Send `logged_at` in RFC 3339 with the device's offset and `timezone`
as an IANA zone. The response echoes the timestamp with its offset. The server derives `local_date` from
`logged_at` in `timezone`, as the diary does for meals.

<!-- type: model.HydrationLogInput -->
```json
{
  "client_log_id": "c42f2a67-434b-44ed-9499-80b9df95036b",
  "tag_id": "0b4a1f48-07a1-464f-a274-8ce9b4dcdc3a",
  "volume_ml": 500,
  "drink_type": "water",
  "logged_at": "2026-12-07T10:15:00+01:00",
  "timezone": "Europe/Berlin",
  "source": "nfc"
}
```

Creates return `201 HydrationLog`. A replay of the same ID and original create fields returns `200 HydrationLog`
as stored now, including later patches. Reusing the ID with different create fields or targeting a tombstone
returns `409 hydration_conflict`. The server computes `effective_hydration_ml` as
`round(volume_ml × factor[drink_type])`, with ties rounded half away from zero. `factor_version` gives the drink
factor table version.

<!-- type: model.HydrationLog -->
```json
{
  "client_log_id": "c42f2a67-434b-44ed-9499-80b9df95036b",
  "tag_id": "0b4a1f48-07a1-464f-a274-8ce9b4dcdc3a",
  "volume_ml": 500,
  "drink_type": "water",
  "caffeine_mg": null,
  "effective_hydration_ml": 500,
  "factor_version": "1.0.0",
  "logged_at": "2026-12-07T10:15:00+01:00",
  "timezone": "Europe/Berlin",
  "local_date": "2026-12-07",
  "source": "nfc",
  "healthkit_sample_uuid": null,
  "revision": 1,
  "created_at": "2026-12-07T09:15:01Z",
  "updated_at": "2026-12-07T09:15:01Z",
  "deleted_at": null
}
```

`PATCH /v1/hydration/logs/{client_log_id}` takes `HydrationLogPatch`. Send the current `revision` and any edits
to `volume_ml`, `caffeine_mg` or `healthkit_sample_uuid`. An omitted field keeps its value. Explicit `null` clears
`caffeine_mg` or `healthkit_sample_uuid`. A successful patch returns `200 HydrationLog`, increments `revision` by
1 and recomputes `effective_hydration_ml`. A stale revision returns `409 revision_conflict`. A tombstone returns
`409 hydration_conflict`. An unknown ID or a log belonging only to another account returns `404` without a `code`.

<!-- type: model.HydrationLogPatch -->
```json
{
  "revision": 1,
  "volume_ml": 250,
  "caffeine_mg": null,
  "healthkit_sample_uuid": "50367bf8-7e53-4183-80c4-dc8ba7c13f43"
}
```

`DELETE /v1/hydration/logs/{client_log_id}` returns `204` and is idempotent. It always erases a saved log.
For an unknown ID, it writes a tombstone only if the caller previously wrote hydration data or currently has
the flag on and a current grant whose policy names hydration, and holds fewer than 1,000 tombstones made
by deleting unknown log IDs. A delayed create for a retained tombstone returns `409 hydration_conflict`.
Other unknown IDs return the same `204` without creating a row or advancing sync.

#### Changes and tombstones

`GET /v1/hydration/changes?since=<cursor>&limit=<limit>` returns `200 HydrationChanges`. Omit `since` to start
from the beginning. Subsequent requests pass `next_cursor` unchanged as `since`. The cursor is an opaque string
and a malformed cursor returns `422`. `limit` is 1–500 (default 200) and counts tags and logs together. The server
pages over the two tables together in increasing account change sequence, then returns each kind in its own
array in that order. `has_more` says whether there are more rows. For a valid incremental `since`, `next_cursor` equals `since`
when nothing changed. An empty `since=` is invalid. A cursor from a previous format or database generation, or a
sequence ahead of the account's head, or a cursor older than the oldest retained tombstone (below the last
pruned change), returns `409 hydration_sync_reset`. Drop the server mirror, retain unsent writes and read
`/changes` without `since`. After a database recovery, the old cursor always triggers this reset and a tag or
log revision can advance by more than 1 from the last revision the app saw. Export cursors are independent
of the change feed.

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "code": "hydration_sync_reset", "request_id": "00000000-0000-7000-8000-000000000422" }
```

Deleted records appear in the feed with `deleted_at` set and their other values `null` except for their IDs and
`revision`. Apply the deletion locally when the feed sends a tombstone. The server prunes tombstones after
90 days. A new record's initial revision can be above 1 after the account's tombstones have been pruned.
`DELETE /v1/me` erases the account's hydration data and sync state.

<!-- type: model.HydrationChanges -->
```json
{
  "tags": [
    {
      "tag_id": "0b4a1f48-07a1-464f-a274-8ce9b4dcdc3a",
      "name": null,
      "volume_ml": null,
      "drink_type": null,
      "default_mode": null,
      "caffeine_mg": null,
      "revision": 2,
      "created_at": null,
      "updated_at": null,
      "deleted_at": "2026-12-07T12:30:00Z"
    }
  ],
  "logs": [
    {
      "client_log_id": "c42f2a67-434b-44ed-9499-80b9df95036b",
      "tag_id": null,
      "volume_ml": null,
      "drink_type": null,
      "caffeine_mg": null,
      "effective_hydration_ml": null,
      "factor_version": null,
      "logged_at": null,
      "timezone": null,
      "local_date": null,
      "source": null,
      "healthkit_sample_uuid": null,
      "revision": 2,
      "created_at": null,
      "updated_at": null,
      "deleted_at": "2026-12-07T12:31:00Z"
    }
  ],
  "next_cursor": "AgAAAAAAAEAAgAAAAAAAAAEAAAAAAAAABw",
  "has_more": false
}
```

#### Daily totals and the guide value

`GET /v1/hydration/daily?date=YYYY-MM-DD` returns `200 HydrationDay`. `GET /v1/hydration/summary?from=YYYY-MM-DD&to=YYYY-MM-DD`
returns `200 [HydrationDay]` for an inclusive range of up to 31 days, oldest first. `total_ml` sums
`effective_hydration_ml` from live hydration logs on `local_date`. `volume_ml` sums their raw volume, `log_count`
counts them and `caffeine_mg` sums their known caffeine amounts (0 when none). `goal` contains the guide and its
breakdown.

The server total counts only RYFT hydration logs and excludes the food diary's `water` nutrient. The app adds
HealthKit water from other apps on the device. The server never sees those samples. The app writes its own
hydration logs to HealthKit and patches `healthkit_sample_uuid` so it can skip its own samples when adding water
from HealthKit.

<!-- type: model.HydrationDay -->
```json
{
  "local_date": "2026-12-07",
  "total_ml": 500,
  "volume_ml": 500,
  "log_count": 1,
  "caffeine_mg": 0,
  "goal": {
    "goal_ml": 2950,
    "base_ml": 2310,
    "sweat_ml": 640,
    "body_mass_kg": 70,
    "fallback": false,
    "sweat_source": "n2r",
    "formula_version": "1.0.0"
  }
}
```

<!-- type: []model.HydrationDay -->
```json
[
  {
    "local_date": "2026-12-06",
    "total_ml": 0,
    "volume_ml": 0,
    "log_count": 0,
    "caffeine_mg": 0,
    "goal": {
      "goal_ml": 2500,
      "base_ml": 2500,
      "sweat_ml": 0,
      "body_mass_kg": null,
      "fallback": true,
      "sweat_source": "none",
      "formula_version": "1.0.0"
    }
  }
]
```

**Goal formula (D391, D394).** This is a guide value, not a medical recommendation.
`base_ml = round(body_mass_kg × 33)` and `goal_ml = round(body_mass_kg × 33 + sweat_ml)`.
Without weight, `body_mass_kg` is `null`, `base_ml` is 2,500 and `fallback` is `true`.
`sweat_ml` is an integer, so `goal_ml = base_ml + sweat_ml` in either case. Round ties half away from zero
(Go `math.Round`, Swift `.rounded()`). `formula_version` is `"1.0.0"`.

`body_mass_kg` is today's `weight_kg` from `GET /v1/me`, using the same manual or HealthKit weigh-in selection
for every requested date. The app can use that value offline.

The sweat estimate uses N2R's profile `sweat_rate_l_per_h` (default 0.8 L/h) and its budget's `workout_minutes`
for the requested local date. `sweat_ml = round(sweat_rate_l_per_h × workout_minutes / 60 × 1000)`.
`sweat_source` is an open string. It is `n2r` when the account is enrolled in N2R, has the `nutrition.enabled`
pilot and holds current health-data consent. Otherwise it is `none` and `sweat_ml` is 0.

<!-- type: model.HydrationGoal -->
```json
{
  "goal_ml": 2900,
  "base_ml": 2500,
  "sweat_ml": 400,
  "body_mass_kg": null,
  "fallback": true,
  "sweat_source": "n2r",
  "formula_version": "1.0.0"
}
```

**Test vectors** (`backend/internal/hydration/testdata/goal_vectors.json`).

| `body_mass_kg` | `sweat_ml` | `base_ml` | `goal_ml` | `fallback` |
| ---: | ---: | ---: | ---: | --- |
| `null` | 0 | 2500 | 2500 | `true` |
| `null` | 400 | 2500 | 2900 | `true` |
| 70 | 0 | 2310 | 2310 | `false` |
| 70 | 640 | 2310 | 2950 | `false` |
| 68.5 | 0 | 2261 | 2261 | `false` |
| 80.2 | 133 | 2647 | 2780 | `false` |
| 25 | 0 | 825 | 825 | `false` |
| 350 | 0 | 11550 | 11550 | `false` |

**Drink factors (D392, version `1.0.0`).** The table uses the goal's `formula_version`. Still water is the
reference. In the trial, the coffee, tea and sports drink tested performed similarly to still water. The
`electrolytes` entry covers generic electrolyte drinks. The oral rehydration solution tested is outside that
entry. [Maughan et al., *Am J Clin Nutr* 2016, 103(3), 717–723, doi:10.3945/ajcn.115.114769](https://doi.org/10.3945/ajcn.115.114769).

| `drink_type` | Factor |
| --- | ---: |
| `water` | 1.0 |
| `electrolytes` | 1.0 |
| `coffee` | 1.0 |
| `tea` | 1.0 |
| Unknown future type | 1.0 |

#### Account export

`GET /v1/me/hydration-export?after=<cursor>&limit=<limit>` returns `200 HydrationExportPage`. As with the diary
export, send the account bearer and applicable App Attest token. It works while beta access, the flag and
consent are off, and uses `Cache-Control: no-store`. `limit` is 1–25 (default 20). The first page (omit `after`)
includes all live tags, as `[]` if there are none. Each page contains live logs ordered by `logged_at` and then
`client_log_id`. Pass `next_after` unchanged as `after` until it is `null`. Later pages omit `tags`.

<!-- type: model.HydrationExportPage -->
```json
{
  "tags": [],
  "logs": [],
  "next_after": null
}
```

### Health

Every service answers the same paths, unauthenticated. **On Cloud Run use `/health/live` and
`/health/ready`** (Cloud Run reserves paths ending in `z`); `/healthz` and `/readyz` have the same
handlers and stay for local compose.

| Path | Answer |
|---|---|
| `GET /health/live`, `GET /healthz` | `200 {"status":"ok"}` while the process runs, from the moment it listens (before it reaches the database). Cloud Run's startup and liveness probe. |
| `GET /health/ready`, `GET /readyz` on Cloud Run | `200 {"status":"ready"}`, or `503 {"error":"not ready"}` without `Retry-After` while starting or when a check fails (Postgres; api's signing keys; scoring and notify also while draining). The cause is only in the service's log, and the answer is reused for 5 s. The synthetics' target. |
| `GET /health/ready`, `GET /readyz` locally, api and ingest | `200 {"status":"ready"}`; `503` with an `error` that names the cause when a check fails, as before A2. `503 {"error":"starting"}` before the start is done. |
| `GET /health/ready`, `GET /readyz` locally, scoring and notify | `200 {"status":"ready","checks":{"db":"ok"}}`; `503` with `"status":"unready"` and an `error` that names the failed check and its cause when Postgres is unreachable, `"status":"draining"` during the shutdown, and `503 {"error":"starting"}` before the start is done. |
| `GET /metrics` (port 9090, local only) | Prometheus text format (`OBSERVABILITY.md`). On Cloud Run the metrics are pushed instead. |

```http
GET /health/ready HTTP/2
Host: api.ryftlab.de

HTTP/2 503
content-type: application/json

{"error":"not ready"}
```

**While a service starts** (a cold start on Cloud Run: it listens before it has opened the database), a
request to any other path waits up to 5 s for the start, then gets
`503 {"error":"temporarily unavailable, send the request again"}` with `Retry-After: 5`. The app's 503
handling (Conventions → Errors) covers it: wait and send the same request again.

## Admin routes (operator only)

`/v1/admin/*` is the operator's surface: scripts (`scripts/*.sh`, `make smoke-prod`) and, since
2026-11-05, a Supabase sign-in for the operator's web page at `https://ryftlab.de/admin` (merged in
timkrebs/ryft-platform#128, pinned in #138, confirmed working by the owner on 2026-11-05). **The app never calls these
routes** and does not mirror their types; the page builds its own types from the shapes below. The
routes exist only when the api has an `ADMIN_API_KEY` (otherwise every `/v1/admin/*` path is `404`).
The Conventions apply (bodies up to 64 KiB, `X-Request-ID`, the response headers), except the per-user
rate limit, which these routes replace by the per-IP limit below.

### `GET /v1/admin/users/{id}/nutrition-recognition` — recognition access export (D374)

Requires the admin key. Returns the account's recognition data at export time, with expired draft
text and expired admission echoes omitted. The export does not extend retention.

```json
{ "captured_at": "2026-12-07T18:45:00Z",
  "drafts": [],
  "admissions": [],
  "ai_consents": {},
  "ai_consent_history": [],
  "quota": [],
  "usage": [],
  "memory": [],
  "retention": [
    {"category": "draft contents", "retention": "24 hours after draft creation"},
    {"category": "recognition memory", "retention": "12 months after last use"}
  ]
}
```


`memory` lists the account's [recognition memory rows](#delete-v1nutritionrecognitionmemory). Both export routes
include memory regardless of the rollout. The operator export also covers drafts, admissions and consent history.

### `GET /v1/admin/nutrition/recognition/corrections` — correction rates

Requires the admin key and uses the normal admin authentication and rate limit. Send no query parameters.
Any query parameter returns `422`. The response lists finalized ISO weeks, newest first. Each bucket covers
Monday through Sunday in UTC, inclusive. The current week is excluded. Cleanup finalizes ended weeks and
erases their temporary salted contributor hashes. Entire weeks expire once their Monday boundary is older than 400 days.

In `labels`, `label` is the chosen public catalog food's `food_id` as a UUID string. Unmatched, removed,
added and account-created items use the fixed `other` bucket. The language is the draft language. An account
contributes at most once to each bucket, label, language and outcome. Counts under five distinct accounts,
including missing counts, are `null`. Label-language groups with no disclosed cells are omitted. Only
weeks with disclosed cells appear in `weeks`. The top-level `from`, `to` and `labels` mirror the
latest disclosed bucket. With no disclosed buckets, the bounds describe the previous calendar week and both
arrays are empty. The compatibility `totals` keys always have `null` values.

<!-- type: model.NutritionRecognitionCorrections -->
```json
{
  "from": "2026-11-30",
  "to": "2026-12-06",
  "totals": {"kept": null, "food_changed": null, "amount_changed": null, "removed": null, "added": null},
  "labels": [
    {
      "label": "ce4d62a6-0842-4c65-99f6-040cef51dd99",
      "language": "de-DE",
      "counts": {"kept": 12, "food_changed": 5, "amount_changed": null, "removed": null, "added": null}
    }
  ],
  "weeks": [
    {
      "from": "2026-11-30",
      "to": "2026-12-06",
      "labels": [
        {
          "label": "ce4d62a6-0842-4c65-99f6-040cef51dd99",
          "language": "de-DE",
          "counts": {"kept": 12, "food_changed": 5, "amount_changed": null, "removed": null, "added": null}
        }
      ]
    }
  ]
}
```

### Who may call: two bearers

`Authorization: Bearer <token>` (the scheme is case-insensitive). The api tries the key first.

| Bearer | Accepted when | Reaches |
| --- | --- | --- |
| **The admin key** (`ADMIN_API_KEY`, unchanged) | the value matches; compared in constant time on every request; it does not depend on Supabase | every `/v1/admin/*` route |
| **A Supabase access token** (the page) | all of: it verifies like every `/v1/*` token (ES256 or RS256 signature from the project's keys, `iss`, `aud = authenticated`, `exp`); `app_metadata.role` is the string `"admin"` (never the top-level `role`, never `user_metadata`); its user has a row in the allow-list `admin_accounts` (written only by the operator, in SQL) and the account is not deleted; `aal` is `aal2` **and** the newest `totp` entry of `amr` is at most **12 hours** old (and not more than 30 s in the future) | the **Token** column of the route table below |

Granting access needs the claim and the row, so deleting the row ends a session on the very next
request; removing the claim ends it when the token expires (at most 1 h). The 12 h rule bounds what a
stolen refresh token is worth without the second factor. A Supabase user who is not allow-listed gets the
same answer as no session at all.

**Answers.** Every refusal of a bearer is the same `401`: status, headers and body are identical
whatever was wrong (no bearer, garbage, an expired or foreign token, an app user's token, a token without
the role, a user without a row), so the answer is no oracle for the key or for who is an admin. **One
exception, said plainly:** a token signed with a key id the api does not know, while it fetched the signing
keys less than a minute ago, answers `503` with `Retry-After: 5` (the refresh limit: it cannot tell a key
rotation from a forged id yet), not `401`. Anyone can send such a token, so a `503` on an admin route does not
by itself mean an outage; send the request again. In general the `503` says that the api could not complete
a key fetch or the database check for this token (the signing keys unreachable, a fetch that did not finish
within its 1 s, or the refresh limit), not that an outage is proven.

| Situation | Status | Body and headers |
| --- | --- | --- |
| No bearer, not the key, not a valid admin token (any reason) | `401` | `WWW-Authenticate: Bearer realm="ryft-admin"`; the error shape with the message `admin key or admin sign-in required`; no `code` |
| Valid token, `role` admin, allow-listed, but `aal` is not `aal2` or the TOTP is older than 12 h | `403` | `code` **`mfa_required`**. Only a real, allow-listed admin ever sees it |
| Valid admin token on a **key-only** route (route table below) | `403` | no `code`; message `this route needs the admin key` |
| The signing keys or the database cannot be reached while a **token** is checked, or the token names a key id the api does not know and the keys were fetched in the last minute | `503` | `Retry-After: 5`; message `authentication temporarily unavailable`. Never a reason to sign out. The key path is not affected |
| More than 10 requests a second from one client address (bursts of 20; counted per api pod, before any bearer is checked) | `429` | `Retry-After` (whole seconds); message `too many requests`. A preflight is not counted here (the per-address limit of every route, Errors → `429`, counts it) |

The message texts are for people and not pinned by tests (the `…` in the examples stands for the message; for `mfa_required` it reads `a second factor confirmed in the last 12 hours is required`); branch on the status and the `code`. What the page does: `401` →
refresh the Supabase session once and send again, a second `401` means sign in again; `403`
`mfa_required` → run the TOTP challenge (Supabase MFA) and send again with the new token; if it is still
`mfa_required`, sign in again. With `AUTH_MODE=apikey` (local development) a token is never admitted: only
the key works.

```http
HTTP/1.1 401 Unauthorized
WWW-Authenticate: Bearer realm="ryft-admin"
X-Request-ID: 01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c

{"error": "…", "request_id": "01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c"}
```

```http
HTTP/1.1 403 Forbidden
X-Request-ID: 01a14ffb-0a52-7c3d-8e47-5b0d1e8c7a10

{"error": "…", "code": "mfa_required", "request_id": "01a14ffb-0a52-7c3d-8e47-5b0d1e8c7a10"}
```

### Routes and who may call them

The key reaches every route. A token reaches only the routes the page needs; the others are **key-only** and
answer a token with `403` (no `code`); the attempt is audited.

| Route | Key | Token | Used by the page |
| --- | --- | --- | --- |
| `GET /v1/admin/evaluation/metrics?since=YYYY-MM-DD` | yes | no | Anonymized coaching cohorts with at least ten accounts, up to 90 days |
| `GET /v1/admin/users/{id}/nutrition-recognition` | yes | **403** | no (recognition access export) |
| `GET /v1/admin/nutrition/recognition/corrections` | yes | **403** | no (aggregate correction rates) |
| `GET /v1/admin/flags` | yes | yes | Flags, read-only: the page shows key, on or off, rollout and only the **count** of allow-listed accounts. The answer itself has no projection for a token: it carries `allow_user_ids` (user ids) to either bearer |
| `PUT`, `DELETE /v1/admin/flags/{key}` | yes | **403** | no |
| `POST /v1/admin/invites`, `GET /v1/admin/invites[?emails=1]`, `DELETE /v1/admin/invites/{code}` | yes | yes | Invites (`?emails=1` only while the page's "Show email addresses" switch is on; off by default) |
| `GET /v1/admin/feedback[?since=]`, `POST /v1/admin/feedback/{id}/resolve` | yes | yes | Feedback (`?since=` 30 days back) |
| `GET /v1/admin/users[?emails=1]` | yes | yes | Users (`?emails=1` as for invites) |
| `POST`, `DELETE /v1/admin/users/{id}/access` | yes | yes | Users: grant, revoke |
| `GET /v1/admin/users/{id}` | yes | **403** | no (sync details; `scripts/user.sh`) |
| `POST /v1/admin/users/{id}/merge-into/{to}` | yes | **403** | no (refused with `409 merge_has_connections` while `{id}` holds a connection, below) |
| `POST /v1/admin/users/{id}/resync-hint` | yes | **403** | no |
| `GET /v1/admin/users/{id}/plus` | yes | **403** | no (an account's purchase state for support; RYFT Plus, D362, not served yet) |
| `POST /v1/admin/users/{id}/plus`, `POST /v1/admin/users/{id}/plus/revoke` | yes | yes | not yet (grant and revoke Plus; RYFT Plus, D362, not served yet) |
| `POST /v1/admin/users/{id}/plus/purchases/{original_transaction_id}/unbind` | yes | **403** | no (release a purchase bound to the wrong account; D365, not served yet) |
| `POST /v1/admin/users/{id}/plus/link` | yes | **403** | no (link an unlinked purchase after checking the buyer's order ID with Apple; D365, not served yet) |
| `GET /v1/admin/audit[?since=]` | yes | yes | Audit, read-only (no `since`, so the default 7 days) |

`{id}` is a user id or its first 8 hex digits (`404` when none matches, `409` when the short id is
ambiguous). An unknown path under `/v1/admin/` is `404` after the bearer check.

### CORS (the page's origin only)

Only `/v1/admin/*` sends CORS headers; no other route does (`GET /v1/config` with an `Origin` has no
`Access-Control-*` header). The allowed origins come from the api's `ADMIN_WEB_ORIGINS` (a comma-separated
list of exact origins, production `https://ryftlab.de`). **Empty or unset means no CORS at all**: a browser
page then cannot read any answer; scripts are not affected. Matching is exact string equality: no
wildcards, no `*`, no `null`.

| Request | Answer |
| --- | --- |
| `OPTIONS` (preflight) with an allowed `Origin`, an `Access-Control-Request-Method` of `GET`, `POST` or `DELETE`, and every `Access-Control-Request-Headers` entry one of `authorization`, `content-type` (case-insensitive) | `204`, no body, no bearer needed: `Access-Control-Allow-Origin: <that origin>`, `Access-Control-Allow-Methods: GET, POST, DELETE`, `Access-Control-Allow-Headers: Authorization, Content-Type`, `Access-Control-Max-Age: 600`, `Vary: Origin, Access-Control-Request-Method, Access-Control-Request-Headers` |
| `OPTIONS` from another origin, or asking for another method or header (`PUT` included) | `204` **without** any `Access-Control-*` header (the browser refuses it) |
| Any other request with an allowed `Origin` | served as usual (`401`, `403` and `429` too); the answer adds `Access-Control-Allow-Origin: <origin>`, `Access-Control-Expose-Headers: X-Request-ID, Retry-After` and `Vary: Origin` |
| Any other request without an `Origin` or with another one | served as usual with `Vary: Origin` and no `Access-Control-*`; it still needs a bearer |

There is no `Access-Control-Allow-Credentials` (no cookies exist; the bearer is the only credential), so the
page sends `credentials: 'omit'`. CORS is hygiene, not access control: the bearer is. Answers that never reach
the CORS layer carry no CORS headers: the per-address limit's plain-text `429` (Errors → `429`; it runs before
everything else, preflights included) and the errors of Google's front end itself (a `502`). A browser reports
them as a network error without a status: show "no answer" and no request id.

```http
OPTIONS /v1/admin/invites HTTP/1.1
Origin: https://ryftlab.de
Access-Control-Request-Method: POST
Access-Control-Request-Headers: authorization,content-type

HTTP/1.1 204 No Content
Access-Control-Allow-Origin: https://ryftlab.de
Access-Control-Allow-Methods: GET, POST, DELETE
Access-Control-Allow-Headers: Authorization, Content-Type
Access-Control-Max-Age: 600
Vary: Origin, Access-Control-Request-Method, Access-Control-Request-Headers
```

### The actor: who did it

Every authorized admin call writes an audit row (`GET /v1/admin/audit`) that names its **actor** (type `Actor`):

| `actor.kind` | `actor.id` | Meaning |
| --- | --- | --- |
| `key` | the key's fingerprint (8 hex digits, the same value as `key_fingerprint`) | a call with `ADMIN_API_KEY` |
| `user` | the admin's user id (UUID, lower case) | a call with an admin token |

`kind` is a **closed** enum. `id` is `string?`: it is `null` only in the `created_by` of an invite created
before 2026-11-05 by the key (the fingerprint was not kept: `{"kind": "key", "id": null}`). An attempt on a
key-only route is audited too, with status `403`. `GET /v1/admin/audit?since=` takes RFC 3339 or `YYYY-MM-DD`
(default 7 days), newest first, at most 1 000 rows; another format is `422`.

`AuditRecord.actor` is new. `key_fingerprint` stays (a string; never removed) and is `""` on rows whose actor is a
user. `details` is an open object (the route adds a few values, never an email): a create or revoke of an invite holds
its `code`, a list of users or invites holds `emails` (whether the addresses were asked for).

<!-- type: []model.AuditRecord -->
```json
[
  { "id": 9142, "at": "2026-11-05T18:02:44Z", "key_fingerprint": "",
    "actor": { "kind": "user", "id": "1b2c3d4e-5f60-4718-9a2b-3c4d5e6f7081" },
    "action": "POST /v1/admin/invites", "target_user": null, "status": 201,
    "request_id": "01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c", "details": { "code": "RYFT-7K3M-QX9P" } },
  { "id": 9141, "at": "2026-11-05T17:58:03Z", "key_fingerprint": "",
    "actor": { "kind": "user", "id": "1b2c3d4e-5f60-4718-9a2b-3c4d5e6f7081" },
    "action": "PUT /v1/admin/flags/{key}", "target_user": null, "status": 403,
    "request_id": "01a14ff9-91c0-7a2e-b6d3-0f4e5a6b7c8d", "details": {} },
  { "id": 9140, "at": "2026-11-05T09:12:31Z", "key_fingerprint": "3fa1c2d9",
    "actor": { "kind": "key", "id": "3fa1c2d9" },
    "action": "GET /v1/admin/users", "target_user": null, "status": 200,
    "request_id": "01a14ff1-0b7a-7d21-a3c4-5e6f708192a3", "details": { "emails": false, "n": 12 } }
]
```

### Invites for a person

An invite code (`RYFT-7K3M-QX9P`; case, spaces and dashes never matter where a code is read) is either
**unbound** (anyone with the code, today's behaviour) or **bound to an email address**. The tester opens the
universal link `https://ryftlab.de/invite/RYFT-7K3M-QX9P` (the `link` field) or types the code in the app
(`POST /v1/me/invite`).

#### `POST /v1/admin/invites` — create a code

| Field | Type | Rule |
| --- | --- | --- |
| `note` | string | optional, at most 200 characters (`422 "note has at most 200 characters"`); may name the person; never shown to the tester |
| `max_uses` | int? | 1 to 1000, default 1 (`422 "max_uses must be 1-1000"`) |
| `expires_at` | RFC 3339? | must be in the future (`422 "expires_at must be in the future"`); **omitted means it never expires** (the page's default is 14 days; its "Never", offered only for a code without `email`, omits the field), **except for a code with an `email`**: that always expires, so an omitted `expires_at` becomes 14 days from now, and one more than 90 days away is `422 "expires_at is at most 90 days away for a code for one email"` |
| `email` | string? (**new**) | the address this code is for. Trimmed and lower-cased; ASCII printable, at most 254 characters, one `@`, a dot in the domain, else `422 "email is not a valid address"`. A bound code has `max_uses` 1: a larger value is `422 "a code for one email has max_uses 1"`. `null` or omitted: an unbound code. The api never looks the address up. A code for an email is only made while bound codes can be redeemed safely: the Supabase project must confirm emails (*Confirm email* on) and the api must be able to ask Supabase for an account. Otherwise `422` with `"email-bound invites are not available: the Supabase project confirms no emails (Confirm email is off)"`, `"email-bound invites are not available right now: the Supabase sign-up settings could not be read"` (the api re-reads the setting every hour) or `"email-bound invites are not available: the api has no Supabase admin key"`. A code without `email` is never affected |

<!-- type: model.BetaInviteInput -->
```json
{ "note": "Anna", "email": "Anna@Example.com", "max_uses": 1, "expires_at": "2026-11-19T10:00:00Z" }
```

`201` with the new `BetaInvite`. In this answer `email` is the address **as stored** (lower case, not masked:
the caller just sent it), `uses_by` is `[]` and `created_by` is the caller's actor.

<!-- type: model.BetaInvite -->
```json
{ "code": "RYFT-7K3M-QX9P", "note": "Anna", "max_uses": 1, "uses": 0,
  "expires_at": "2026-11-19T10:00:00Z", "created_at": "2026-11-05T10:00:00Z",
  "email": "anna@example.com", "created_by": { "kind": "user", "id": "1b2c3d4e-5f60-4718-9a2b-3c4d5e6f7081" },
  "revoked_at": null, "status": "open", "link": "https://ryftlab.de/invite/RYFT-7K3M-QX9P",
  "uses_by": [] }
```

#### `GET /v1/admin/invites[?emails=1]` — the list

Still a JSON **array** of `BetaInvite`, newest first, without pagination (beta size). Every code is listed,
revoked and used-up ones too. The new fields are all additive:

| Field | Type | Meaning |
| --- | --- | --- |
| `code`, `max_uses`, `uses`, `expires_at`, `created_at` | as before | unchanged |
| `note` | string | as before; the api sets it to `""` 30 days after the code could no longer be redeemed (revoked, expired or used up), bound or not (D161, D249). An `open` code keeps its note |
| `email` | string? | the bound address; `null` for an unbound code. **Masked** (`a***@e***.com`) unless `?emails=1`. The api clears it, and the code's `note`, 30 days after the code could no longer be redeemed (revoked, expired or used up), so `null` on a code that is not `open` does **not** mean "anyone with the code". A bound code always has an `expires_at` |
| `created_by` | `Actor` | who created it; `{"kind": "key", "id": null}` for codes from before 2026-11-05 |
| `revoked_at` | RFC 3339? | set by `DELETE`; `null` otherwise |
| `status` | string | **closed** enum, the first match wins: `revoked` (`revoked_at` set), `used` (`uses` ≥ `max_uses`), `expired` (`expires_at` not in the future), `open` |
| `link` | string | `<PUBLIC_WEB_URL>/invite/<code with dashes>`, i.e. `https://ryftlab.de/invite/RYFT-7K3M-QX9P`. Always present |
| `uses_by` | `[InviteUse]` | the accounts that redeemed the code, oldest first |

`InviteUse`: `user_id` (uuid), `short_id` (its first 8 hex digits), `email` (string?, the account's email, masked unless
`?emails=1`; `null` when the account has none), `private_relay` (bool, an Apple "Hide My Email" address) and `at`
(RFC 3339). `uses_by` lists only accounts that still exist: `uses` stays the count, so `uses > len(uses_by)` means
"redeemed by an account deleted since". Codes redeemed before 2026-11-05 are listed with `at` = the account's
`beta_access_at`. The call is audited with `emails` true or false. The page passes `?emails=1`:

<!-- type: []model.BetaInvite -->
```json
[
  { "code": "RYFT-7K3M-QX9P", "note": "Anna", "max_uses": 1, "uses": 1,
    "expires_at": "2026-11-19T10:00:00Z", "created_at": "2026-11-05T10:00:00Z",
    "email": "anna@example.com", "created_by": { "kind": "user", "id": "1b2c3d4e-5f60-4718-9a2b-3c4d5e6f7081" },
    "revoked_at": null, "status": "used", "link": "https://ryftlab.de/invite/RYFT-7K3M-QX9P",
    "uses_by": [ { "user_id": "9f8e7d6c-5b4a-4392-8170-6f5e4d3c2b1a", "short_id": "9f8e7d6c", "email": "anna@example.com",
                   "private_relay": false, "at": "2026-11-05T18:02:11Z" } ] },
  { "code": "RYFT-H2NP-4WCX", "note": "Ben", "max_uses": 1, "uses": 0,
    "expires_at": "2026-11-05T11:30:00Z", "created_at": "2026-11-05T09:00:00Z",
    "email": "ben@example.com", "created_by": { "kind": "key", "id": "3fa1c2d9" },
    "revoked_at": "2026-11-05T11:30:00Z", "status": "revoked", "link": "https://ryftlab.de/invite/RYFT-H2NP-4WCX",
    "uses_by": [] },
  { "code": "RYFT-A9KT-3DMF", "note": "TestFlight wave 2", "max_uses": 20, "uses": 3,
    "expires_at": null, "created_at": "2026-10-20T08:00:00Z",
    "email": null, "created_by": { "kind": "key", "id": "3fa1c2d9" },
    "revoked_at": null, "status": "open", "link": "https://ryftlab.de/invite/RYFT-A9KT-3DMF",
    "uses_by": [ { "user_id": "0a1b2c3d-4e5f-4061-8283-949a5b6c7d8e", "short_id": "0a1b2c3d", "email": "mia@icloud.com",
                   "private_relay": false, "at": "2026-10-22T07:41:00Z" },
                 { "user_id": "7c6b5a49-3827-4160-8f0e-1d2c3b4a5968", "short_id": "7c6b5a49", "email": "x7k2m9q4@privaterelay.appleid.com",
                   "private_relay": true, "at": "2026-10-23T19:05:30Z" } ] }
]
```

Without `?emails=1` the same first entry reads:

<!-- type: []model.BetaInvite -->
```json
[
  { "code": "RYFT-7K3M-QX9P", "note": "Anna", "max_uses": 1, "uses": 1,
    "expires_at": "2026-11-19T10:00:00Z", "created_at": "2026-11-05T10:00:00Z",
    "email": "a***@e***.com", "created_by": { "kind": "user", "id": "1b2c3d4e-5f60-4718-9a2b-3c4d5e6f7081" },
    "revoked_at": null, "status": "used", "link": "https://ryftlab.de/invite/RYFT-7K3M-QX9P",
    "uses_by": [ { "user_id": "9f8e7d6c-5b4a-4392-8170-6f5e4d3c2b1a", "short_id": "9f8e7d6c", "email": "a***@e***.com",
                   "private_relay": false, "at": "2026-11-05T18:02:11Z" } ] }
]
```

#### `DELETE /v1/admin/invites/{code}` — revoke

**The meaning of this route changes.** `DELETE` no longer removes the row: it **revokes** the code. The row stays
in the list with `status: "revoked"`; a hard delete is not offered. A revoked code redeems nothing, and accounts that
already redeemed it keep their access. `204` with no body, also when the code was already revoked (idempotent; the
first revoke time is kept); `404 "no such code"` for a code that does not exist. `{code}` may be written with or
without dashes. A revoke also sets `expires_at` to the revoke time (an earlier value is kept), so the listed
`expires_at` of a revoked code is not the one it was created with: read `status`.

#### Redeeming: `POST /v1/me/invite`

The request and the answers are unchanged: `{"code": "…"}` → `204`, and **one** `422 "invalid or used code"` for
every refusal (unknown, expired, used up, and now also **revoked**, **already redeemed by this account**, **bound to another email**, and bound while the
account's email is not confirmed). The binding compares the email address Supabase holds for the account, and only
when Supabase has confirmed it (not the token's `email` claim, not the app's stored copy), trimmed and lower-cased,
with no plus-address or dot folding. A Sign in with Apple "Hide My Email" address matches only a code made for exactly
that relay address: when the tester used it and the operator does not have it, the operator leaves `email` empty.
While the Supabase project does not confirm emails (*Confirm email* off) or the api has no Supabase admin key, a bound code redeems for nobody: the same `422`; while the project's setting cannot be read, the same `503` as for an account lookup that fails. A bound code has one use, so an account cannot redeem it twice (a second attempt is the `422`; an account that already
has access still gets `204` without using the code). New for **bound** codes only: when Supabase's account lookup is
unavailable the answer is `503` with `Retry-After: 5` and no `code` (`"the invite could not be checked right now"`);
send the same request again. Unbound codes never depend on that lookup. The 5 attempts an hour apply as before. The
app's `InvitePost` and its handling of this route do not change.

### Users, feedback, flags (existing shapes)

These shapes are unchanged **for the admin key**; they are listed because the page uses them. `AdminUser.email` is
present only with `?emails=1`. **An operator's token gets a smaller answer for the users list and the feedback**
(the next two subsections): the server leaves out the health-derived data-quality fields, the device fields, the
consent version, the request ids and the diagnostics, so none of them reaches a browser. The key keeps the whole
answers (only fields are omitted for a token; no field of the key's answer changes).

| Route | Answer |
| --- | --- |
| `GET /v1/admin/users[?emails=1]` | `200` `[AdminUser]` for the key, `[AdminUserBrief]` for a token |
| `POST /v1/admin/users/{id}/access` | `204`: beta access without a code |
| `DELETE /v1/admin/users/{id}/access` | `204`: takes it away |
| `GET /v1/admin/feedback[?since=]` | `200` `[Feedback]` for the key, `[FeedbackBrief]` for a token, newest first, at most 500; `since` is RFC 3339 or `YYYY-MM-DD` (default 7 days), else `422` |
| `POST /v1/admin/feedback/{id}/resolve` | `204`; `400` when `id` is not a number, `404 "no such feedback"` |
| `GET /v1/admin/flags` | `200` `[FeatureFlag]` ordered by `key` |

<!-- type: []model.AdminUser -->
```json
[
  { "id": "9f8e7d6c-5b4a-4392-8170-6f5e4d3c2b1a", "short_id": "9f8e7d6c", "created_at": "2026-11-05T18:00:02Z",
    "provider": "email", "email": "anna@example.com", "beta_access": true, "consent_version": "2026-10-26",
    "app_version": "0.9.0 (41)", "os_version": "26.1", "last_sync_at": "2026-11-05T18:20:00Z",
    "sources": [ { "name": "Apple Watch", "kinds": ["hr", "hrv", "sleep"] } ],
    "days_scored_14d": 1, "nights_with_stages_14d": 1, "days_with_hrv_14d": 1, "calibrating": true,
    "max_hr_source": "tanaka", "open_feedback": 0, "dup": 0 }
]
```

<!-- type: []model.Feedback -->
```json
[
  { "id": 42, "user_id": "9f8e7d6c-5b4a-4392-8170-6f5e4d3c2b1a", "category": "bug",
    "message": "Sleep stages are empty for last night.", "app_version": "0.9.0", "build": "41",
    "device_model": "iPhone17,1", "os_version": "26.1", "request_ids": ["01a14ffa-eb7c-73e3-9cf9-262c70d5ed9c"],
    "diagnostics": null, "created_at": "2026-11-05T07:30:00Z", "resolved_at": null }
]
```

#### What an operator's token gets of the users list and the feedback

`AdminUserBrief` (the same rows, same order, same `?emails=1` rule): `id`, `short_id`, `created_at`, `provider`,
`email` (only with `?emails=1`), `beta_access`, `last_sync_at`. **Left out:** `consent_version`, `app_version`,
`os_version`, `sources`, `days_scored_14d`, `nights_with_stages_14d`, `days_with_hrv_14d`, `calibrating`,
`max_hr_source`, `open_feedback`, `dup`.

<!-- type: []model.AdminUserBrief -->
```json
[
  { "id": "9f8e7d6c-5b4a-4392-8170-6f5e4d3c2b1a", "short_id": "9f8e7d6c", "created_at": "2026-11-05T18:00:02Z",
    "provider": "email", "email": "anna@example.com", "beta_access": true, "last_sync_at": "2026-11-05T18:20:00Z" }
]
```

`FeedbackBrief`: `id`, `user_short_id` (the account's first 8 hex digits, not its id), `category`, `message`,
`created_at`, `resolved_at`. **Left out:** `user_id`, `app_version`, `build`, `device_model`, `os_version`,
`request_ids`, `diagnostics`.

<!-- type: []model.FeedbackBrief -->
```json
[
  { "id": 42, "user_short_id": "9f8e7d6c", "category": "bug",
    "message": "Sleep stages are empty for last night.", "created_at": "2026-11-05T07:30:00Z", "resolved_at": null }
]
```

<!-- type: []model.FeatureFlag -->
```json
[
  { "key": "train.import", "enabled": true, "rollout_pct": 0,
    "allow_user_ids": ["9f8e7d6c-5b4a-4392-8170-6f5e4d3c2b1a"], "updated_at": "2026-10-26T12:00:00Z" }
]
```

The key-only routes (`GET /v1/admin/users/{id}`, merge, resync-hint, flag writes) are operator tooling for
`scripts/user.sh` and the flag scripts; their shapes are not part of this contract. One behaviour is (Connections,
D257; from the platform PR `connect/foundation`): `POST /v1/admin/users/{id}/merge-into/{to}` refuses, also with
`force=1`, with `409` and `code` `merge_has_connections` while the account `{id}` holds any connection; the dry run
reports the count. Ask the user to disconnect first.

Both the dry run and live merge also return a plain `409` when the source has any hydration records, including
tombstones or only sync state. `force=1` has no effect on this guard. The message is
`merge is unavailable for the source account while it has hydration records`.

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "request_id": "00000000-0000-7000-8000-000000000423" }
```

`PUT /v1/admin/flags/{key}` returns `400` if `allow_user_ids` contains an id with a tombstone in
`deleted_users` (D328). The `error` is `allow_user_ids holds a deleted account: ` followed by the first deleted id
in request order, and the flag is left as it was. An id that has never had an account row is accepted if it has no
tombstone. The `422` validation runs first.

`PUT /v1/admin/flags/nutrition.recognition` requires `rollout_pct: 0` for the alpha allow-list (D384).
The same rule applies to `nutrition.recognition_memory` (D406). A nonzero value returns `422` with a message
naming the alpha allow-list and leaves the stored row unchanged.

<!-- type: model.APIError -->
```json
{ "error": "human-readable message", "request_id": "00000000-0000-7000-8000-000000000416" }
```

### RYFT Plus for an account (D362; not served yet)

The operator grants Plus to one account (support, founders, testers, press) and revokes it; App Store purchases are
Apple's and cannot be revoked here (a refund is Apple's, through the user). Every call is audited with its actor
(**The actor**), the route, the account, and in `details` the `reason` and `until` (never the `note`). `{id}` as above.

#### `POST /v1/admin/users/{id}/plus` — grant

| Field | Type | Rule |
| --- | --- | --- |
| `until` | RFC 3339 | required; in the future and at most 730 days away, else `422`. The grant ends then |
| `reason` | string | required; **closed** enum `founder`, `tester`, `support`, `press`, `other`, else `422` |
| `note` | string? | optional, at most 200 characters (`422`); for the operator only: never shown to the user, never in a log or in the audit's `details` |

One grant per account: a new grant replaces the account's current one (it may extend or shorten it), and the replaced
one stays in the history with the time it was replaced. `200` with the account's `Plus` (as `GET /v1/me` → `plus`
shows it; the page needs nothing more, and Apple's IDs stay on the key-only read below).

```http
POST /v1/admin/users/9f8e7d6c/plus HTTP/1.1
content-type: application/json

{ "until": "2027-06-30T00:00:00Z", "reason": "founder", "note": "beta cohort 1" }
```

#### `POST /v1/admin/users/{id}/plus/revoke` — revoke

Body `{ "reason": "support" }` (the same enum, required). Ends the account's current grant now. `204`; also when there
is none (idempotent: no grant changes, and the call is audited like every other). The account keeps any App Store
purchase.

#### `POST /v1/admin/users/{id}/plus/purchases/{original_transaction_id}/unbind` — release a purchase (key only)

Releases the binding of one App Store purchase from the account (D365), for support when a purchase landed on the
wrong account. No body. `204`; `404` when the account holds no such purchase. The account loses what the purchase
gave it at once; the purchase is then unbound (its facts kept, D365): the account whose token its next transaction
carries gets it, or support links it with the route below. A submission alone never does
(`POST /v1/me/plus/transactions` answers `409 plus_unlinked`). When that next transaction carries the token of the
account it was released from, the purchase goes back there (D365, rule 1): release only a purchase that account did
not buy with its own token. Audited with the account and the outcome; **the audit holds no transaction or original
transaction ID** (it outlives the account, and the route is recorded as its pattern, never with the ID in it).

#### `POST /v1/admin/users/{id}/plus/link` — link an unlinked purchase (key only)

For a buyer whose purchase answers `409 plus_unlinked` (an offer code redeemed in the App Store, a purchase made
outside the app's flow, a restore after the account was deleted). The buyer gives support the **order ID** from
Apple's receipt e-mail, which only the buyer has. Body `{ "order_id": "MQ00000001" }`. The server asks Apple's App Store
Server API (Look Up Order ID) for the order's signed transactions, verifies each as D363 says, keeps the Plus ones,
asks Apple for each purchase's current state (Get All Subscription Statuses, so a refund or an expiry since is
applied), then binds the purchase to `{id}` and sets the account's app account token on it with Apple's Set App
Account Token, so its renewals and notifications carry the account from then on (D365, rule 1). `200` with the
account's `Plus`. Apple serves Look Up Order ID in production only, so a sandbox purchase is never linked here.
Audited with the actor, the account, the outcome and the **number of purchases**: **`admin_audit` outlives the account,
so it holds no transaction ID, no original transaction ID and no order ID** (D365). The IDs live in the Plus rows
(`plus_links`, `plus_purchases`), which are erased with the account.

**The order of writes** (D365, Support's link): Apple's token can change only after RYFT has checked both owners,
and the link is a pending state until Apple has answered.

1. Apple is read (the order, the signed transactions, the current statuses); no binding is written.
2. **The owner check, three sides**: the app account token of Apple's most recent verified transaction for the
   purchase, **the stored transactions later than Apple's answer, by the app's own rule** (D365 rule 1: the latest
   later purchased period that carries a live account's token, even when a still later one carries none; such a
   period may already be on file, sent by the app but not yet bound; since 2026-12-04), and RYFT's binding. Any naming another
   live account, or a pending link to another account:
   `409` with `code` `plus_other_account`, audited, **no binding change and no write to Apple**. The purchase belongs
   to the account whose token Apple holds (D365, rule 1); a link never takes it, and a bound one is released there
   first.
3. A **pending link** is recorded (audited): it binds and unlocks nothing.
4. Apple's Set App Account Token. Apple's `200`: the purchase is bound to `{id}` and the link is done, in one
   database transaction, **which applies the same rule to the same answer of Apple's again before binding** (a token of another
   live account stored meanwhile: the link fails, audited, `502`, as for the residual risk in D365); `200`. Apple
   refuses: the link fails, nothing is bound, `502`. **No answer (a timeout,
   `429`, `5xx`): the outcome is unknown**, the link stays pending, `502`.

**Retry after a `502`**: send the same request again. It resumes a pending link: when Apple's most recent
transaction already carries `{id}`'s token, the server completes the link without writing to Apple; otherwise it
sets the token again (the same value; repeating it is harmless). The daily reconcile completes a pending link
whose token Apple holds and fails one still pending after 7 days (audited); either way, once Apple holds `{id}`'s
token, the next transaction binds `{id}` (rule 1). The key-only read below lists pending and failed links.

| Status | `code` | When |
| --- | --- | --- |
| `200` | — | Linked (or already linked to `{id}`); the account's `Plus` |
| `404` | — | Apple knows no such order, or it holds no Plus purchase |
| `409` | `plus_other_account` | Apple's current token, a later stored transaction's token (D365 rule 1) or RYFT's binding names another live account, or a link to another account is pending; nothing changed |
| `422` | — | A malformed `order_id` |
| `501` | — | No in-app purchase key: Apple cannot be asked; nothing changed |
| `502` | — | Apple did not answer before step 3 (nothing changed), refused the token (the link failed), a token of another live account was stored before the bind (the link failed; the same request again answers `409`), or its answer to the token is unknown (the link is pending): send the same request again |

#### `GET /v1/admin/users/{id}/plus` — the account's purchase state (key only)

For support (`OPERATIONS.md` → RYFT Plus, with the implementing PR): the account's `Plus` as the app sees it, its
grants, its App Store purchases and the last 20 notifications that concerned them. Apple's IDs are shown so that
support can find a purchase in App Store Connect; no price, currency or storefront is stored, so none is shown.

```http
HTTP/1.1 200 OK
content-type: application/json

{ "plus": { "active": true, "source": "grant", "product": null, "expires_at": "2027-06-30T00:00:00Z",
            "will_renew": false, "in_grace": false, "environment": null },
  "grants": [ { "until": "2027-06-30T00:00:00Z", "reason": "founder", "note": "beta cohort 1",
                "created_at": "2026-12-10T09:00:00Z", "created_by": { "kind": "user", "id": "1b2c3d4e-5f60-4718-9a2b-3c4d5e6f7081" },
                "ended_at": null, "ended_by": null, "ended_reason": null } ],
  "purchases": [ { "original_transaction_id": "2000000812345678", "product": "dev.timkrebs.ryft.plus.monthly",
                   "environment": "sandbox", "ownership": "PURCHASED", "status": "expired",
                   "expires_at": "2026-12-08T09:41:07Z", "will_renew": false, "revoked_at": null,
                   "updated_at": "2026-12-08T09:41:09Z" } ],
  "links": [ { "original_transaction_id": "2000000812345679", "state": "pending",
               "created_at": "2026-12-09T10:00:00Z", "updated_at": "2026-12-09T10:00:05Z" } ],
  "notifications": [ { "type": "EXPIRED", "subtype": "VOLUNTARY", "environment": "sandbox",
                       "signed_at": "2026-12-08T09:41:08Z", "received_at": "2026-12-08T09:41:09Z", "outcome": "applied" } ] }
```

`AdminPlus.purchases[].status` is **closed**: `active`, `grace`, `billing_retry`, `expired`, `revoked`, `not_counted`
(a verified purchase that unlocks nothing: shared, assigned, or a sandbox purchase for an account it does not count
for, D364).
`notifications[].outcome` is **closed**: `applied`, `duplicate`, `ignored` (a type that changes nothing, or one the
server does not know), `unbound` (no account held the purchase then), `invalid` (an inner signed object failed).
`links[]` are support's links to this account that are not done (D365): `state` is **closed**, `pending` (Apple's
answer to the token is unknown; send the link again) or `failed` (Apple refused, the bind lost to another owner, or
7 days passed); a done link is the purchase in `purchases`.
`grants[].ended_reason` is **closed**: `replaced` (a new grant), `revoked` (with the revoke's `reason` in the audit),
`expired`, `merged` (a merge kept the other account's grant); `null` while the grant runs. `type` and `subtype` are
Apple's strings as sent (open). The page does not use this route; its shape may grow.

## Swift mirror

Codable types for the iOS app, matching the shapes above with the app's decoder
(`.convertFromSnakeCase`, RFC 3339 dates with or without fractional seconds). They
extend `Models.swift`: `DailyScore`, `DayDetail`, `DayStrain`, `Workout`, `User`,
`UserPatch` and the sleep types replace the existing structs (new fields only), the rest
are new. The sync request types are not mirrored here; on the app's `Sample` and `SleepSegment` add `id: UUID?`
(the HealthKit object UUID) and on `SyncRequest` `deleted: [DeletedRecord]?` (below). The response types `IgnoredCounts` and `SyncResponse` gain the fields below. The sample type `hrv_rmssd` (Connections) needs no case on the app's `SampleType` unless it ever sends one (Apple Health has none); `samples_7d` keys stay strings. The sample types `basal_energy`, `heart_rate_recovery` and `body_mass` (D304, not served yet) are cases the app's `SampleType` gains with the build that ships the bundled privacy update (`POST /v1/sync`), never before. New with D304: `UserGoal` (open, a struct), `Sex`, `WeightSource`, `TrainingLoad`, `LoadPart`, `LoadState`, `DayEnergy`, `RestingSource`, `EnergyPart`, `EnergyConfidence`, `MuscleFreshness`, `FreshnessState`, and optional fields on `User`, `UserPatch`, `DailyScore` and `DayDetail`; the wire keys ending in `_7d` decode as `…7D` (capital D) under `.convertFromSnakeCase`, and `chronic_28d_weekly` as `chronic28DWeekly` (the same rule; the Fitness types are decoded against a stack only once the server serves them). New with RYFT Plus (D362–D365, not served yet): `Plus`, `PlusSource`, `PlusEnvironment`, `PlusConfig`, `PlusToken`, `PlusTransactionPost`, and the optional `User.plus` and `RemoteConfig.plus`; `APIErrorBody` decodes `code` leniently (an unknown code is `nil`, kept as `rawCode`). New with the coach's note and the AI consent (D366–D369, not served yet): `CoachPlus`, `CoachNote`, `CoachNoteSegment`, `AIConsent`, `AIConsentPost`, `CoachNotePost`, the closed request enum `AIConsentChoice` (`granted`, `declined`), the open sets as `CoachOpenCode` structs (`CoachNoteState`, `CoachNoteUnavailableReason`, `CoachNoteKind`, `CoachNoteGeneratedBy`, `CoachNoteUnit`, `CoachReasonSource`, and `AIConsentState` for the response's `choice`), and the optional `CoachBrief.plus`, `CoachReason.source`, `User.aiConsent`, `User.aiConsentRevision` and `AIConsentPost.revision` (Codex r1 on #330). New with meal recognition from a photo (D370–D374, not served yet): `NutritionRecognitionDraft`, `NutritionRecognitionItem`, `NutritionRecognitionCandidate`, `NutritionRecognitionImagePost`, `NutritionRecognitionConfirm`, `NutritionRecognitionConfirmItem`, `FoodPortionSelection` (the catalog's selection; the app may use its own equivalent), the closed request enums `NutritionRecognitionInputMethod` and `AIConsentPurpose`, the open sets as `CoachOpenCode` structs (`NutritionRecognitionState`, `NutritionRecognitionFailureReason`, `NutritionRecognitionGeneratedBy`, `NutritionItemKind`, `NutritionRecognitionUnit`, `NutritionRecognitionConfidence`, `NutritionMatchBasis`), `AIConsentPurposeState` (the wire type `model.AIConsentPurposeState`; not `AIConsentState`, which is the mirror's open `choice`), and the optional `User.aiConsents` and `AIConsentPost.purpose` (omitted when `nil`, which means `coach`). A logged set is `SessionSet` in Swift (`Set` is taken). `scripts/check_swift.sh` compiles this block and decodes every
endpoint of a running stack with it.

```swift
import Foundation

enum ReadinessState: String, Codable { case balanced, strained, depleted, calibrating }
enum CalibratingReason: String, Codable { case shortHistory = "short_history", noHrv = "no_hrv", noRhr = "no_rhr" }
enum SleepQualityLabel: String, Codable { case good, fair, poor }
enum SleepStageName: String, Codable { case deep, light, rem, awake, asleep }
enum InsightSeverity: String, Codable { case warn, notice, info }
enum ScoreStatus: String, Codable { case provisional, final }   // closed in v1

struct ScoreCoverage: Codable {   // DailyScore.coverage; may gain fields, ignore unknown ones
    let sleepHrMinutes: Int
    let hrvReadings: Int
    let sleepSource: String?
    let hrSourceHours: [String: Int]   // keys are source names, open
    let nightComplete: Bool
    let status: ScoreStatus
    let sleepOrigin: SourceOrigin?     // Connections: null without a night; absent before connect/scoring
    let hrvMetric: HRVMetric?          // Connections: null without HRV; absent with an hrvMs = .sdnn
}

struct DailyScore: Codable, Identifiable {
    let day: String
    let readiness: Int?
    let state: ReadinessState
    let recovery: Int?
    let strain: Double?
    let steps: Int?
    let activeKcal: Int?
    let strengthMin: Int?
    let volumeKg: Double?
    let sleepPerformance: Int?
    let sleepNeedMin: Int?
    let sleepActualMin: Int?
    let sleepEstimated: Bool?
    let sleepDebtMin: Int?
    let sleepNeedBaseMin: Int?
    let sleepNeedStrainMin: Int?
    let sleepNeedDebtMin: Int?
    let sleepNeedNapMin: Int?
    let napMin: Int?
    let sleepQuality: Int?
    let sleepConsistency: Int?
    let hrvMs: Double?
    let rhr: Double?
    let respRate: Double?
    let spo2: Double?
    let hrvBaselineMs: Double?
    let rhrBaseline: Double?
    let baselineDays: Int
    let baselineHrvDays: Int?
    let baselineRhrDays: Int?
    let calibrating: Bool
    let calibratingReason: CalibratingReason?
    let computedAt: Date
    let modelVersion: String?
    let scoringState: ScoringState
    let coverage: ScoreCoverage?      // null: never scored, or scored before 2026-10-31 (read as final)
    var trainingLoad: TrainingLoad? = nil   // D308: computed on read; null on a never-scored day
    // Remaining D304 fields: not served yet
    var energy: DayEnergy? = nil            // assembled on read
    var vo2max: Double? = nil               // ml/kg/min
    var vo2maxDelta7D: Double? = nil        // wire key vo2max_delta_7d: .convertFromSnakeCase yields vo2maxDelta7D (capital D)
    var hrrBpm: Double? = nil
    var activeMin: Int? = nil
    // M3 (D331, D332): served behind the flag; null while flags["today.recommendation"] is off
    var strainTarget: StrainTarget? = nil
    var sleepRegularity: Int? = nil         // 0–100; not sleepConsistency
    var socialJetlagMin: Int? = nil
    var athleteStatus: String? = nil        // open: sick, injured, travelling, on_break; null = normal
    // RYFT Age (D334, D336, D339): a day measure of its own for consenting adults, NOT tied to flags["age.enabled"]: null unless
    // the day was stored under a grant to a version that names RYFT Age for a user with year(day) - birth_year >= 19, and served only
    // while the current consent names it; stripped by a withdrawal; null on a day without any heart rate and on rows of a model
    // before 2026.12.1. Never 0 for "unknown". The details keys rhr_carried, sleep_in_bed_only and sleep_in_bed_union_min need no Swift fields.
    var heartZoneMinutes: Int? = nil        // wire key heart_zone_minutes; 0-2,880 (3,000 on a 25-hour day); also details.heart_zone_minutes
    var hrMinutesAwake: Int? = nil          // wire key hr_minutes_awake; 0-1,440 (1,500 on a 25-hour day); also details.hr_minutes_awake
    var id: String { day }
}

// ---- Today: strain target and status (M3; D331, D332, served behind the flag) ----

enum FormState: String, Codable { case fresh, neutral, fatigued }     // closed; null exactly when form is

struct StrainTarget: Codable {   // DailyScore.strainTarget
    let min: Double              // 0–21, one decimal
    let max: Double              // min + 4.0
    let recovery: Int
    let recoverySource: RecoverySource   // Recovery without a watch's enum; here wearable or checkin, never none
    let form: Double?            // chronic − acute of the parts with a state, as of the day before; null with neither
    let formState: FormState?
    let reasons: [String]        // open: recovery_high/medium/low, load_above_usual, load_below_usual
}

struct StatusPeriod: Codable {   // GET /v1/me/status, Trend.statusPeriods
    let status: String           // open in responses; never "normal"
    let from: String             // YYYY-MM-DD, inclusive
    let until: String?           // inclusive; null = open
    let updatedAt: Date
}

struct StatusState: Codable {    // GET and PUT /v1/me/status
    let status: String           // today's; "normal" when no period covers today
    let current: StatusPeriod?
    let periods: [StatusPeriod]  // every stored period, newest from first
}

struct StatusPut: Codable {      // PUT /v1/me/status
    let status: String           // closed on input: normal, sick, injured, travelling, on_break
    var from: String? = nil      // nil = today; ≤ today; a status: ≥ today − 30; normal: any earlier day
    var until: String? = nil     // nil = open; ≤ today + 180; normal paints "no status" over [from, until]
}

// ---- RYFT Age (D333–D336; GET /v1/age, behind flags["age.enabled"]; not served yet) ----
// The open sets are structs, not enums, so a value a later server adds still decodes (the app ignores or hides it).

struct RyftAgeStatus: RawRepresentable, Codable, Hashable {   // RyftAge.status, RyftAgeWeek.status: OPEN; an unknown value shows no card
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    init(from decoder: Decoder) throws { rawValue = try decoder.singleValueContainer().decode(String.self) }
    func encode(to encoder: Encoder) throws { var c = encoder.singleValueContainer(); try c.encode(rawValue) }
    static let ok = RyftAgeStatus(rawValue: "ok")
    static let preliminary = RyftAgeStatus(rawValue: "preliminary")
    static let locked = RyftAgeStatus(rawValue: "locked")
    static let unavailable = RyftAgeStatus(rawValue: "unavailable")   // year(window.to) - birth_year < 19: the body is {"status":"unavailable"} and nothing else
}

struct RyftAgeLockedReason: RawRepresentable, Codable, Hashable {   // RyftAgeLocked.reason: closed on the server in v1, OPEN for the app
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    init(from decoder: Decoder) throws { rawValue = try decoder.singleValueContainer().decode(String.self) }
    func encode(to encoder: Encoder) throws { var c = encoder.singleValueContainer(); try c.encode(rawValue) }
    static let birthYearMissing = RyftAgeLockedReason(rawValue: "birth_year_missing")   // card asks for the birth year; progress is nil
    static let notEnoughData = RyftAgeLockedReason(rawValue: "not_enough_data")         // progress says how far; nil during a rescore
}

struct RyftAgeInput: RawRepresentable, Codable, Hashable {   // RyftAgeComponent.input, RyftAgeOption.input: OPEN
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    init(from decoder: Decoder) throws { rawValue = try decoder.singleValueContainer().decode(String.self) }
    func encode(to encoder: Encoder) throws { var c = encoder.singleValueContainer(); try c.encode(rawValue) }
    static let restingHr = RyftAgeInput(rawValue: "resting_hr")
    static let steps = RyftAgeInput(rawValue: "steps")
    static let sleepDuration = RyftAgeInput(rawValue: "sleep_duration")
    static let heartZoneMinutes = RyftAgeInput(rawValue: "heart_zone_minutes")
    static let vo2max = RyftAgeInput(rawValue: "vo2max")
    static let sleepRegularity = RyftAgeInput(rawValue: "sleep_regularity")
    static let all: [RyftAgeInput] = [.restingHr, .steps, .sleepDuration, .heartZoneMinutes, .vo2max, .sleepRegularity]   // the fixed order of components
}

struct RyftAgeSource: RawRepresentable, Codable, Hashable {   // RyftAgeComponent.source: OPEN; nil exactly when the input is missing; never a device name
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    init(from decoder: Decoder) throws { rawValue = try decoder.singleValueContainer().decode(String.self) }
    func encode(to encoder: Encoder) throws { var c = encoder.singleValueContainer(); try c.encode(rawValue) }
    static let appleHealth = RyftAgeSource(rawValue: "apple_health")
    static let checkIn = RyftAgeSource(rawValue: "check_in")
    static let both = RyftAgeSource(rawValue: "both")
}

struct RyftAgeNeed: RawRepresentable, Codable, Hashable {   // RyftAgeComponent.needs[]: closed on the server in v1, OPEN for the app: ignore one you do not know
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    init(from decoder: Decoder) throws { rawValue = try decoder.singleValueContainer().decode(String.self) }
    func encode(to encoder: Encoder) throws { var c = encoder.singleValueContainer(); try c.encode(rawValue) }
    static let sex = RyftAgeNeed(rawValue: "sex")                                    // vo2max: female or male
    static let weight = RyftAgeNeed(rawValue: "weight")                              // vo2max
    static let vo2maxReading = RyftAgeNeed(rawValue: "vo2max_reading")              // vo2max: no reading in the 91 days
    static let consent = RyftAgeNeed(rawValue: "consent")                            // vo2max: cannot arise from a published text
    static let watchRestingHr = RyftAgeNeed(rawValue: "watch_resting_hr")            // resting_hr
    static let watchSleep = RyftAgeNeed(rawValue: "watch_sleep")                     // sleep_duration, sleep_regularity: at least a quarter estimated
    static let moreNights = RyftAgeNeed(rawValue: "more_nights")                     // sleep_regularity: fewer than 7
    static let moreDays = RyftAgeNeed(rawValue: "more_days")                         // heart_zone_minutes: fewer than 4 days carry the value
    static let daytimeHeartRate = RyftAgeNeed(rawValue: "daytime_heart_rate")        // heart_zone_minutes: limited or missing
}

enum RyftAgeConfidence: String, Codable { case high, medium, low }           // closed; null while locked; words, never a percent
enum RyftAgeState: String, Codable { case ok, limited, missing }              // closed; limited only for heart_zone_minutes
enum RyftAgeQuality: String, Codable { case measured, estimated, missing }    // closed; missing exactly when state is missing

struct RyftAgeInterval: Codable {   // the 90 % range of the age: low <= age <= high, one decimal, each >= 18.0
    let low: Double
    let high: Double
    let level: Int                  // 90
}

struct RyftAgeWindow: Codable {     // the days the age rests on; to = yesterday, never today
    let from: String                // YYYY-MM-DD
    let to: String
    let days: Int                   // 91
    let weeks: Int                  // 13
    let validWeeks: Int             // blocks with >= 2 complete days: ok >= 5, preliminary 2-4
    let countedDays: Int            // complete days in valid weeks
}

struct RyftAgeProgress: Codable {   // RyftAgeLocked.progress
    let validWeeks: Int
    let weeksForPreliminary: Int    // 2
    let weeksForFull: Int           // 5
}

struct RyftAgeLocked: Codable {     // RyftAge.locked, non-nil only while locked
    let reason: RyftAgeLockedReason
    let progress: RyftAgeProgress?  // nil for birth_year_missing, and for not_enough_data during a rescore
}

struct RyftAgeComponent: Codable {  // RyftAge.components (always six, fixed order) and RyftAgeWeek.components
    let input: RyftAgeInput
    let value: Double?              // nil exactly when quality is missing; steps, minutes and minutes a week arrive as whole numbers
    let unit: String                // open: bpm, steps_per_day, min, min_per_week, ml_kg_min, min
    let years: Double               // tenths; + older, - younger; the six add up exactly to delta; 0 when missing
    let state: RyftAgeState
    let quality: RyftAgeQuality
    let source: RyftAgeSource?
    let needs: [RyftAgeNeed]
    var expected: Double? = nil     // vo2max only (ml/kg/min); omitted on every other input and when value is nil
}

struct RyftAgeOption: Codable {     // RyftAge.options: the static what-if, at most 3, best first
    let input: RyftAgeInput         // steps, sleep_duration or heart_zone_minutes
    let current: Double
    let target: Double
    let unit: String
    let yearsGained: Double         // one decimal, >= 0.1, positive = younger
    let age: Double                 // the age it gives: age - yearsGained, not below 18.0
}

struct RyftAgeWeek: Codable {       // RyftAge.history: a stored closed week; the export (Art. 15, 20), every stored value but the digest
    let weekEnd: String             // the Sunday the 91 days end on
    let windowFrom: String
    let status: RyftAgeStatus       // ok or preliminary; a locked week is never stored
    let age: Double
    let chronologicalAge: Int
    let delta: Double
    let interval: RyftAgeInterval?  // always present in v1; the table allows nil
    let confidence: RyftAgeConfidence
    let validWeeks: Int
    let floorApplied: Bool
    let components: [RyftAgeComponent]
    let modelVersion: String
    let computedAt: Date
}

struct RyftAge: Codable {           // GET /v1/age
    let status: RyftAgeStatus
    var age: Double? = nil                  // one decimal, >= 18.0; nil while locked
    var chronologicalAge: Int? = nil        // year of window.to or held week.weekEnd minus birth_year; nil while locked
    var delta: Double? = nil                // + older, - younger than chronologicalAge; the components add up to it
    var interval: RyftAgeInterval? = nil
    var confidence: RyftAgeConfidence? = nil   // nil while locked
    var trend: Double? = nil                // nil while preliminary or with fewer than 3 of the 4 newest weeks valid; negative = recent weeks are younger
    var window: RyftAgeWindow? = nil        // nil for birth_year_missing or a headline from the latest held week
    var floorApplied: Bool = false          // age is 18.0 although chronologicalAge + delta is lower
    var locked: RyftAgeLocked? = nil
    var components: [RyftAgeComponent] = [] // six when ok or preliminary, else []
    var options: [RyftAgeOption] = []
    var history: [RyftAgeWeek] = []         // newest first, at most 52; absent only for unavailable; [] for birth_year_missing
    var modelVersion: String? = nil

    enum CodingKeys: String, CodingKey {
        case status, age, chronologicalAge, delta, interval, confidence, trend, window, floorApplied, locked,
             components, options, history, modelVersion
    }
}

// In an extension, so the memberwise initializer stays (previews and tests build a RyftAge by hand).
extension RyftAge {
    // {"status":"unavailable"} has no other key, so every other field is read with a default.
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        status = try c.decode(RyftAgeStatus.self, forKey: .status)
        age = try c.decodeIfPresent(Double.self, forKey: .age)
        chronologicalAge = try c.decodeIfPresent(Int.self, forKey: .chronologicalAge)
        delta = try c.decodeIfPresent(Double.self, forKey: .delta)
        interval = try c.decodeIfPresent(RyftAgeInterval.self, forKey: .interval)
        confidence = try c.decodeIfPresent(RyftAgeConfidence.self, forKey: .confidence)
        trend = try c.decodeIfPresent(Double.self, forKey: .trend)
        window = try c.decodeIfPresent(RyftAgeWindow.self, forKey: .window)
        floorApplied = try c.decodeIfPresent(Bool.self, forKey: .floorApplied) ?? false
        locked = try c.decodeIfPresent(RyftAgeLocked.self, forKey: .locked)
        components = try c.decodeIfPresent([RyftAgeComponent].self, forKey: .components) ?? []
        options = try c.decodeIfPresent([RyftAgeOption].self, forKey: .options) ?? []
        history = try c.decodeIfPresent([RyftAgeWeek].self, forKey: .history) ?? []
        modelVersion = try c.decodeIfPresent(String.self, forKey: .modelVersion)
    }
}

// ---- The coach's daily brief (D358–D361; GET /v1/coach/brief and GET /v1/coach/decisions, behind flags["today.recommendation"]; not served yet) ----
// Every string enum of the brief is OPEN, so each is a struct (the RyftAgeStatus pattern, written once in CoachOpenCode):
// a value a later server adds still decodes and the screen shows it like the nearest known one. Every field is always on the
// wire (a nullable one is null, a list is []); the app decodes them as written here or more leniently, never less.

protocol CoachOpenCode: RawRepresentable, Codable, Hashable where RawValue == String {
    init(rawValue: String)
}
extension CoachOpenCode {
    init(from decoder: Decoder) throws { self.init(rawValue: try decoder.singleValueContainer().decode(String.self)) }
    func encode(to encoder: Encoder) throws { var c = encoder.singleValueContainer(); try c.encode(rawValue) }
}

struct CoachStance: CoachOpenCode {   // CoachBrief.stance, CoachYesterday.stance: an unknown value shows like hold
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let build = CoachStance(rawValue: "build")
    static let hold = CoachStance(rawValue: "hold")
    static let ease = CoachStance(rawValue: "ease")
    static let recover = CoachStance(rawValue: "recover")
    static let paused = CoachStance(rawValue: "paused")   // the status is not normal: no range
}

struct CoachSetupState: CoachOpenCode {   // CoachSetup.state: an unknown value is treated as incomplete
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let ready = CoachSetupState(rawValue: "ready")
    static let incomplete = CoachSetupState(rawValue: "incomplete")
    static let notStarted = CoachSetupState(rawValue: "not_started")   // no goal profile and no N2R profile
}

struct CoachSetupNeed: CoachOpenCode {   // CoachSetup.missing[]
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let birthYear = CoachSetupNeed(rawValue: "birth_year")
    static let goal = CoachSetupNeed(rawValue: "goal")
    static let height = CoachSetupNeed(rawValue: "height")
    static let weight = CoachSetupNeed(rawValue: "weight")
    static let nutritionAccess = CoachSetupNeed(rawValue: "nutrition_access")
    static let consent = CoachSetupNeed(rawValue: "consent")   // no current consent to the privacy version in force
}

struct CoachShift: CoachOpenCode {   // CoachTrain.shift[]: what moved the range from D331's base
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let loadAboveUsual = CoachShift(rawValue: "load_above_usual")
    static let loadBelowUsual = CoachShift(rawValue: "load_below_usual")
    static let fuelLow = CoachShift(rawValue: "fuel_low")
    static let availabilityRed = CoachShift(rawValue: "availability_red")   // the range is capped to the light range
}

struct CoachDeficit: CoachOpenCode {   // CoachFuel.deficit
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let active = CoachDeficit(rawValue: "active")
    static let loosened = CoachDeficit(rawValue: "loosened")   // half the deficit: two coinciding signals
    static let paused = CoachDeficit(rawValue: "paused")
    static let noDeficit = CoachDeficit(rawValue: "none")
}

struct CoachDeficitReason: CoachOpenCode {   // CoachFuel.deficitReason: set exactly when deficit is paused or loosened
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let availability = CoachDeficitReason(rawValue: "availability")
    static let raceWindow = CoachDeficitReason(rawValue: "race_window")
    static let protective = CoachDeficitReason(rawValue: "protective")
    static let rapidWeightLoss = CoachDeficitReason(rawValue: "rapid_weight_loss")
    static let macroFloors = CoachDeficitReason(rawValue: "macro_floors")
    static let signals = CoachDeficitReason(rawValue: "signals")   // the brief's own: two signals loosened it, three paused it
    static let unknown = CoachDeficitReason(rawValue: "unknown")   // the brief's own: a pre-D344 plan paused the deficit and saved no reason; show a pause without a named cause
}

struct CoachDeficitSignal: CoachOpenCode {   // CoachFuel.deficitSignals[]: the order of this list; non-empty only with reason signals
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let loadAboveUsual = CoachDeficitSignal(rawValue: "load_above_usual")
    static let recoveryLow = CoachDeficitSignal(rawValue: "recovery_low")
    static let fuelLow = CoachDeficitSignal(rawValue: "fuel_low")
}

struct CoachSessionClass: CoachOpenCode {   // CoachFuel.sessionClass: the coaching plan's classes
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let rest = CoachSessionClass(rawValue: "REST")
    static let zone2Low = CoachSessionClass(rawValue: "ZONE2_LOW")
    static let moderate = CoachSessionClass(rawValue: "MODERATE")
    static let keyHighIntensity = CoachSessionClass(rawValue: "KEY_HIGH_INTENSITY")
    static let taperCarbLoad = CoachSessionClass(rawValue: "TAPER_CARB_LOAD")
    static let race = CoachSessionClass(rawValue: "RACE")
}

struct CoachSessionClassSource: CoachOpenCode {   // CoachFuel.sessionClassSource
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let session = CoachSessionClassSource(rawValue: "session")
    static let race = CoachSessionClassSource(rawValue: "race")
    static let target = CoachSessionClassSource(rawValue: "target")   // follows the day's strain range
    static let noSource = CoachSessionClassSource(rawValue: "none")   // no range: REST
}

struct CoachFuelDeltaReason: CoachOpenCode {   // CoachFuelDelta.reason
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let deficitPaused = CoachFuelDeltaReason(rawValue: "deficit_paused")
    static let deficitLoosened = CoachFuelDeltaReason(rawValue: "deficit_loosened")
    static let deficitResumed = CoachFuelDeltaReason(rawValue: "deficit_resumed")
    static let sessionClass = CoachFuelDeltaReason(rawValue: "session_class")
    static let raceWindow = CoachFuelDeltaReason(rawValue: "race_window")
    static let other = CoachFuelDeltaReason(rawValue: "other")
}

struct CoachPillar: CoachOpenCode {   // CoachReason.pillar; nil for a status code
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let training = CoachPillar(rawValue: "training")
    static let recovery = CoachPillar(rawValue: "recovery")
    static let fuel = CoachPillar(rawValue: "fuel")
}

struct CoachReasonCode: CoachOpenCode {   // CoachReason.code: leave an unknown one out of the Why sheet
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let recoveryHigh = CoachReasonCode(rawValue: "recovery_high")
    static let recoveryMedium = CoachReasonCode(rawValue: "recovery_medium")
    static let recoveryLow = CoachReasonCode(rawValue: "recovery_low")
    static let loadAboveUsual = CoachReasonCode(rawValue: "load_above_usual")
    static let loadBelowUsual = CoachReasonCode(rawValue: "load_below_usual")
    static let fuelLow = CoachReasonCode(rawValue: "fuel_low")
    static let availabilityYellow = CoachReasonCode(rawValue: "availability_yellow")
    static let availabilityRed = CoachReasonCode(rawValue: "availability_red")
    static let underfueledYesterday = CoachReasonCode(rawValue: "underfueled_yesterday")
    static let statusSick = CoachReasonCode(rawValue: "status_sick")
    static let statusInjured = CoachReasonCode(rawValue: "status_injured")
    static let statusTravelling = CoachReasonCode(rawValue: "status_travelling")
    static let statusOnBreak = CoachReasonCode(rawValue: "status_on_break")
}

struct CoachReasonUnit: CoachOpenCode {   // CoachReason.unit
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let score = CoachReasonUnit(rawValue: "score")
    static let loadWeekly = CoachReasonUnit(rawValue: "load_weekly")
    static let kcalPerDay = CoachReasonUnit(rawValue: "kcal_per_day")
    static let kcalPerKgFfm = CoachReasonUnit(rawValue: "kcal_per_kg_ffm")
}

struct CoachQuality: CoachOpenCode {   // CoachReason.quality and CoachConfidence.training / recovery / fuel
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let measured = CoachQuality(rawValue: "measured")
    static let estimated = CoachQuality(rawValue: "estimated")
    static let missing = CoachQuality(rawValue: "missing")
}

struct CoachOverallConfidence: CoachOpenCode {   // CoachConfidence.overall; low is never build
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let high = CoachOverallConfidence(rawValue: "high")
    static let medium = CoachOverallConfidence(rawValue: "medium")
    static let low = CoachOverallConfidence(rawValue: "low")
}

struct CoachGuardrailCode: CoachOpenCode {   // CoachGuardrail.code
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let availabilityRed = CoachGuardrailCode(rawValue: "availability_red")
    static let availabilityYellow = CoachGuardrailCode(rawValue: "availability_yellow")
}

struct CoachGuardrailChange: CoachOpenCode {   // CoachGuardrail.changed[]
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let targetCapped = CoachGuardrailChange(rawValue: "target_capped")
    static let deficitPaused = CoachGuardrailChange(rawValue: "deficit_paused")
    static let energyRaised = CoachGuardrailChange(rawValue: "energy_raised")
    static let carbFloor = CoachGuardrailChange(rawValue: "carb_floor")
}

struct CoachStepCode: CoachOpenCode {   // CoachStep.code: leave an unknown one out
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let eatToPlan = CoachStepCode(rawValue: "eat_to_plan")   // days: how many days
    static let sleepWindow = CoachStepCode(rawValue: "sleep_window")
    static let easyDay = CoachStepCode(rawValue: "easy_day")
    static let checkIn = CoachStepCode(rawValue: "check_in")
}

struct CoachEffect: CoachOpenCode {   // CoachYesterday.effect[]
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let targetLowered = CoachEffect(rawValue: "target_lowered")
    static let targetRaised = CoachEffect(rawValue: "target_raised")
    static let deficitPaused = CoachEffect(rawValue: "deficit_paused")
    static let deficitLoosened = CoachEffect(rawValue: "deficit_loosened")
    static let carbsRaised = CoachEffect(rawValue: "carbs_raised")
}

struct CoachSetup: Codable {      // CoachBrief.setup
    let state: CoachSetupState
    let missing: [CoachSetupNeed]
}

struct CoachRange: Codable {      // 0–21 strain scale, one decimal; max = min + 4.0
    let min: Double
    let max: Double
}

struct CoachTrain: Codable {      // CoachBrief.train
    let strainTarget: CoachRange?   // nil: no target (paused, no recovery, a wearable recovery still calibrating)
    let shift: [CoachShift]
}

struct CoachFuelDelta: Codable {  // CoachFuel.delta: today's plan minus yesterday's plan as served now
    let energyKcal: Int           // wire keys energy_kcal, protein_g, carb_g, fat_g; signed
    let proteinG: Int
    let carbG: Int
    let fatG: Int
    let reason: CoachFuelDeltaReason
}

struct CoachFuel: Codable {       // CoachBrief.fuel: nil without a coaching plan
    let energyKcal: Int
    let proteinG: Int
    let carbG: Int
    let fatG: Int
    let deficit: CoachDeficit
    let deficitReason: CoachDeficitReason?   // non-nil exactly when deficit is paused or loosened
    let deficitSignals: [CoachDeficitSignal] // wire key deficit_signals, always present; [] unless deficitReason is signals
    let sessionClass: CoachSessionClass
    let sessionClassSource: CoachSessionClassSource
    let delta: CoachFuelDelta?               // nil without yesterday's plan
}

struct CoachRecover: Codable {    // CoachBrief.recover: nil without a usual wake time
    let bedtimeFrom: String       // local HH:MM; the bedtime that gives needMin before wake
    let bedtimeTo: String         // local HH:MM; later, can be after midnight
    let wake: String              // local HH:MM
    let needMin: Int
}

struct CoachReason: Codable {     // CoachBrief.reasons: recovery first, then training, then fuel, then the rest
    let code: CoachReasonCode
    let pillar: CoachPillar?      // nil for a status code
    let value: Double?            // in unit; recovery 0–100; fuel_low negative below the plan
    let usual: Double?
    let unit: CoachReasonUnit?
    let days: Int?
    let quality: CoachQuality     // measured or estimated; missing is reserved
    let source: CoachReasonSource? // D369, CB3; served from C2 (nil before): wearable or checkin for recovery_*, nil otherwise
}

struct CoachConfidence: Codable { // CoachBrief.confidence
    let overall: CoachOverallConfidence
    let training: CoachQuality
    let recovery: CoachQuality
    let fuel: CoachQuality
}

struct CoachCalibration: Codable { // CoachBrief.calibration: non-nil while the baselines calibrate
    let loadDays: Int
    let loadDaysNeeded: Int       // 21
    let nights: Int
    let nightsNeeded: Int         // 7
}

struct CoachStep: Codable {       // CoachBrief.levers, CoachGuardrail.clearsWhen
    let code: CoachStepCode
    let days: Int?                // eat_to_plan: how many days; nil otherwise
}

struct CoachGuardrail: Codable {  // CoachBrief.guardrails
    let code: CoachGuardrailCode
    let since: String             // YYYY-MM-DD: the first day of the period
    let changed: [CoachGuardrailChange]
    let clearsWhen: CoachStep
}

struct CoachYesterday: Codable {  // CoachBrief.yesterday: nil without a score row and a plan
    let strain: Double?
    let strainTarget: CoachRange?
    let energyKcal: Int?          // nil without a food log or without the Nutrition consent check
    let energyTargetKcal: Int?    // the target the day closed with; the same plan fuel.delta is measured against
    let stance: CoachStance?      // from the decision log; nil before it, without a row, without the Nutrition consent check
    let effect: [CoachEffect]
}

struct CoachBrief: Codable {      // GET /v1/coach/brief
    let day: String               // YYYY-MM-DD
    let asOf: Date
    let stale: Bool               // day is before the account's local today
    let setup: CoachSetup
    let stance: CoachStance
    let train: CoachTrain
    let fuel: CoachFuel?
    let recover: CoachRecover?
    let reasons: [CoachReason]
    let confidence: CoachConfidence
    let calibration: CoachCalibration?
    let guardrails: [CoachGuardrail]
    let yesterday: CoachYesterday?
    let levers: [CoachStep]       // at most two
    let plus: CoachPlus?          // D366, not served yet: nil while coach.enabled is off and before C2; the only field that depends on RYFT Plus
}

struct CoachOutcome: Codable {    // CoachDecision.outcome
    let strain: Double?
    let energyKcal: Int?
    let energyTargetKcal: Int?
    let athleteStatus: String?    // open; nil for normal
    let finalAt: Date
}

struct CoachDecision: Codable {   // GET /v1/coach/decisions: [CoachDecision], oldest day first
    let day: String
    let brief: CoachBrief         // as produced and stored
    let modelVersion: String
    let coachingVersion: String
    let writtenAt: Date
    let outcome: CoachOutcome?    // nil until the day is over
}

// ---- The coach's note and the AI consent (D366–D369; CoachBrief.plus, POST /v1/coach/note, GET /v1/coach/notes, POST /v1/me/ai-consent; not served yet) ----
// Every string enum here is OPEN (a struct, CoachOpenCode); the one closed set is a request's, AIConsentChoice.

struct CoachReasonSource: CoachOpenCode {   // CoachReason.source: where the recovery came from; an unknown value shows like nil (no source sentence)
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let wearable = CoachReasonSource(rawValue: "wearable")   // estimated + wearable: the baseline is short
    static let checkin = CoachReasonSource(rawValue: "checkin")     // estimated + checkin: from the morning check-in
}

struct CoachNoteState: CoachOpenCode {   // CoachPlus.noteState: an unknown value shows like outdated (no text, no offer)
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let ready = CoachNoteState(rawValue: "ready")             // note is non-nil exactly then
    static let pending = CoachNoteState(rawValue: "pending")         // being written: read the brief again
    static let noNote = CoachNoteState(rawValue: "none")             // nothing written today: the app may offer POST /v1/coach/note
    static let outdated = CoachNoteState(rawValue: "outdated")       // no longer matches the brief: no text
    static let discarded = CoachNoteState(rawValue: "discarded")     // the checks rejected the text: no text, no further attempt that day
    static let unavailable = CoachNoteState(rawValue: "unavailable") // a gate is closed: unavailableReason says which
}

struct CoachNoteUnavailableReason: CoachOpenCode {   // CoachPlus.unavailableReason: non-nil exactly when unavailable; an unknown value shows nothing
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let plusRequired = CoachNoteUnavailableReason(rawValue: "plus_required")           // the Plus introduction, while flags["plus.enabled"]
    static let age = CoachNoteUnavailableReason(rawValue: "age")
    static let consentRequired = CoachNoteUnavailableReason(rawValue: "consent_required")
    static let aiConsentRequired = CoachNoteUnavailableReason(rawValue: "ai_consent_required") // offer the AI consent
    static let stancePaused = CoachNoteUnavailableReason(rawValue: "stance_paused")
    static let recentPause = CoachNoteUnavailableReason(rawValue: "recent_pause")         // a status or protective day in today's lookback; show nothing
    static let budget = CoachNoteUnavailableReason(rawValue: "budget")
    static let off = CoachNoteUnavailableReason(rawValue: "off")
}

struct CoachNoteKind: CoachOpenCode {   // CoachNote.kind
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let daily = CoachNoteKind(rawValue: "daily")
}

struct CoachNoteGeneratedBy: CoachOpenCode {   // CoachNote.generatedBy: label every ai note as written by AI
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let ai = CoachNoteGeneratedBy(rawValue: "ai")
    static let ryft = CoachNoteGeneratedBy(rawValue: "ryft")   // reserved: a fixed standard text no model wrote
}

struct CoachNoteUnit: CoachOpenCode {   // CoachNoteSegment.unit: the brief's units and more; for an unknown unit leave the whole note out
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let score = CoachNoteUnit(rawValue: "score")
    static let loadWeekly = CoachNoteUnit(rawValue: "load_weekly")
    static let kcalPerDay = CoachNoteUnit(rawValue: "kcal_per_day")
    static let kcalPerKgFfm = CoachNoteUnit(rawValue: "kcal_per_kg_ffm")
    static let strain = CoachNoteUnit(rawValue: "strain")
    static let kcal = CoachNoteUnit(rawValue: "kcal")
    static let g = CoachNoteUnit(rawValue: "g")
    static let days = CoachNoteUnit(rawValue: "days")
    static let min = CoachNoteUnit(rawValue: "min")
}

struct CoachNoteSegment: Codable {   // exactly one of text and ref is non-nil; value and unit are non-nil exactly when ref is
    let text: String?                // never holds a digit; carries its own spaces
    let ref: String?                 // opaque: the app never parses, shows or logs it
    let value: Double?               // the platform's number, in unit: format it as the brief's numbers, never compute it
    let unit: CoachNoteUnit?
}

struct CoachNote: Codable, Identifiable {   // CoachPlus.note and GET /v1/coach/notes: [CoachNote], oldest day first
    let id: UUID
    let day: String                  // YYYY-MM-DD
    let kind: CoachNoteKind
    let language: String             // en, de (open); the note is shown as written, never translated
    let stance: CoachStance          // the brief's stance the note was written for
    let segments: [CoachNoteSegment] // concatenate in order
    let generatedBy: CoachNoteGeneratedBy
    let model: String?               // the model whose text was kept; nil unless generatedBy is ai; for an info sheet, never branch on it
    let writtenAt: Date
}

struct CoachPlus: Codable {          // CoachBrief.plus
    let noteState: CoachNoteState
    let unavailableReason: CoachNoteUnavailableReason?   // non-nil exactly when noteState is unavailable
    let note: CoachNote?                                 // non-nil exactly when noteState is ready
}

enum CoachNoteLanguage: String, Encodable { case en, de }   // CoachNotePost.language: CLOSED in requests (anything else is 422)

struct CoachNotePost: Encodable {    // POST /v1/coach/note: an empty body, {} or this
    var language: CoachNoteLanguage? = nil
}

enum AIConsentChoice: String, Codable { case granted, declined }   // AIConsentPost.choice: CLOSED in requests (anything else is 422)

enum AIConsentPurpose: String, Codable { case coach, mealPhoto = "meal_photo" }   // AIConsentPost.purpose: CLOSED in requests (anything else is 422, a declined too)

struct AIConsentPost: Encodable {    // POST /v1/me/ai-consent → 204; both answers, same body, same weight
    let choice: AIConsentChoice
    let policyVersion: String        // GET /v1/config → privacy_policy_version
    let appVersion: String
    var revision: String? = nil      // the purpose's revision as the screen read it (coach: User.aiConsentRevision; meal_photo: User.aiConsents["meal_photo"].revision): required for granted (else 422; stale: 409 consent_changed), never read for declined; nil omits the key (the server allows that)
    var purpose: AIConsentPurpose? = nil   // D372: nil omits the key, which means coach; send .mealPhoto only from the photo log's own ask
}

struct AIConsent: Codable {          // User.aiConsent: nil = never asked (the default)
    let choice: AIConsentState       // OPEN in responses: show an unknown value like declined
    let policyVersion: String
    let decidedAt: Date
}

struct AIConsentState: CoachOpenCode {   // AIConsent.choice and AIConsentPurposeState.choice as a response
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let granted = AIConsentState(rawValue: "granted")
    static let declined = AIConsentState(rawValue: "declined")
}

// model.AIConsentPurposeState: one purpose's AI choice. Not AIConsentState, which is the open choice above (C1).
struct AIConsentPurposeState: Codable {   // User.aiConsents[purpose] (D372, not served yet)
    let choice: AIConsentState?      // nil = this purpose was never asked (policyVersion and decidedAt are nil then); OPEN: show an unknown value like declined
    let policyVersion: String?
    let decidedAt: Date?
    let revision: String             // always a string; replaced by every accepted choice OF THIS PURPOSE; a granted for it sends it back
}

// ---- Meal recognition from a photo (D370–D374; POST /v1/nutrition/recognition/image, GET and DELETE /v1/nutrition/recognition/{id},
// POST /v1/nutrition/recognition/{id}/confirm; behind flags["nutrition.recognition"]) ----
// Every string enum of a response is OPEN, so each is a struct (CoachOpenCode, above): a value a later server adds still decodes. The two
// closed ones are the image request's input method and the confirm's unit (a String here, the meal item rules: g, ml, portion, serving).
// The confirmed meal is the app's existing NutritionMeal. The four new error codes (ai_consent_required 403, recognition_quota 429,
// image_unsupported 422, recognition_not_open 409) join APIErrorCode with the implementing change (D2); until then they decode as code == nil
// with rawCode kept (APIErrorBody below), and the app falls back to the status.

enum NutritionRecognitionInputMethod: String, Codable { case photoCapture = "photo_capture", photoImport = "photo_import" }   // CLOSED in requests (422 otherwise)

struct NutritionRecognitionState: CoachOpenCode {   // NutritionRecognitionDraft.state: for an unknown value show nothing of the draft and offer to log by hand
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let ready = NutritionRecognitionState(rawValue: "ready")           // items to review (1 to 50)
    static let noFood = NutritionRecognitionState(rawValue: "no_food")        // the model saw no food; items is []
    static let failed = NutritionRecognitionState(rawValue: "failed")         // failureReason says why; items is []; not an HTTP error
    static let expired = NutritionRecognitionState(rawValue: "expired")       // tombstone: 24 hours passed
    static let confirmed = NutritionRecognitionState(rawValue: "confirmed")   // tombstone: mealId is the saved meal
    static let discarded = NutritionRecognitionState(rawValue: "discarded")   // tombstone: deleted by the user (DELETE)
}

struct NutritionRecognitionFailureReason: CoachOpenCode {   // NutritionRecognitionDraft.failureReason: non-nil exactly when state is failed; an unknown value reads like providerError
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let unclear = NutritionRecognitionFailureReason(rawValue: "unclear")               // the model could not tell: another photo or by hand
    static let invalidAnswer = NutritionRecognitionFailureReason(rawValue: "invalid_answer")  // the answer broke the schema or a bound
    static let timeout = NutritionRecognitionFailureReason(rawValue: "timeout")               // may offer "try again" (a NEW clientRequestId)
    static let providerError = NutritionRecognitionFailureReason(rawValue: "provider_error")  // may offer "try again" (a NEW clientRequestId)
}

struct NutritionRecognitionGeneratedBy: CoachOpenCode {   // NutritionRecognitionDraft.generatedBy: ai whenever a model answer was received; nil for timeout, provider_error and a tombstone
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let ai = NutritionRecognitionGeneratedBy(rawValue: "ai")   // label the review as an AI suggestion
}

struct NutritionItemKind: CoachOpenCode {   // NutritionRecognitionItem.kind: an unknown value reads like food
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let food = NutritionItemKind(rawValue: "food")
    static let drink = NutritionItemKind(rawValue: "drink")   // takes only ml, l, glass or cup
}

struct NutritionRecognitionUnit: CoachOpenCode {   // NutritionRecognitionItem.unit: OPEN on the wire; for an unknown unit show the label without an amount
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let g = NutritionRecognitionUnit(rawValue: "g")
    static let ml = NutritionRecognitionUnit(rawValue: "ml")
    static let l = NutritionRecognitionUnit(rawValue: "l")
    static let glass = NutritionRecognitionUnit(rawValue: "glass")       // review screen only: proposedPortion converts to ml; the saved meal never has it
    static let cup = NutritionRecognitionUnit(rawValue: "cup")           // as glass
    static let piece = NutritionRecognitionUnit(rawValue: "piece")
    static let slice = NutritionRecognitionUnit(rawValue: "slice")
    static let tbsp = NutritionRecognitionUnit(rawValue: "tbsp")
    static let tsp = NutritionRecognitionUnit(rawValue: "tsp")
    static let bowl = NutritionRecognitionUnit(rawValue: "bowl")
    static let plate = NutritionRecognitionUnit(rawValue: "plate")
    static let portion = NutritionRecognitionUnit(rawValue: "portion")
}

struct NutritionRecognitionConfidence: CoachOpenCode {   // recognitionConfidence, portionConfidence and a candidate's matchConfidence: words, never combined, never a percentage; unknown reads like low
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let low = NutritionRecognitionConfidence(rawValue: "low")
    static let medium = NutritionRecognitionConfidence(rawValue: "medium")
    static let high = NutritionRecognitionConfidence(rawValue: "high")
}

struct NutritionMatchBasis: CoachOpenCode {   // NutritionRecognitionCandidate.matchBasis[]: what a match rests on (the search's ranking factors); ignore an unknown value
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    static let name = NutritionMatchBasis(rawValue: "name")
    static let alias = NutritionMatchBasis(rawValue: "alias")
    static let language = NutritionMatchBasis(rawValue: "language")
    static let market = NutritionMatchBasis(rawValue: "market")
    static let favorite = NutritionMatchBasis(rawValue: "favorite")
    static let recent = NutritionMatchBasis(rawValue: "recent")
    static let personal = NutritionMatchBasis(rawValue: "personal")
}

struct FoodPortionSelection: Codable {   // model.FoodPortionSelection (Nutrition food selection): a quantity and the catalog's own preview; an absent macro is unknown, never 0. Use the app's equivalent if it has one.
    var portionId: UUID? = nil
    let quantity: Double
    let unit: String                // g, ml, portion, serving
    var label: String? = nil
    var shortLabel: String? = nil
    var gramWeight: Double? = nil
    var volumeMl: Double? = nil     // wire key volume_ml
    var kcal: Double? = nil
    var proteinG: Double? = nil
    var carbsG: Double? = nil
    var fatG: Double? = nil
}

struct NutritionRecognitionCandidate: Codable {   // a catalog food from local matching, never an id the model made up
    let foodId: UUID
    let name: String
    let brand: String                          // "" for a generic food
    let matchConfidence: NutritionRecognitionConfidence
    let matchBasis: [NutritionMatchBasis]
    let proposedPortion: FoodPortionSelection? // remembered or model amount as a catalog selection
}

struct RecognitionMemorySetting: Codable {
    let enabled: Bool
    let applies: Bool
}

struct RecognitionMemoryPatch: Codable {
    let enabled: Bool
}

struct RecognitionMemoryRow: Codable {
    let label: String
    let language: String
    let foodId: UUID
    let quantity: Double
    let unit: String
    let portionId: UUID?
    let timesChosen: Int64
    let lastChosenAt: Date
    let createdAt: Date
}

struct NutritionRecognitionCorrectionCounts: Codable {
    let kept: Int64?
    let foodChanged: Int64?
    let amountChanged: Int64?
    let removed: Int64?
    let added: Int64?
}

struct NutritionRecognitionCorrectionLabel: Codable {
    let label: String
    let language: String
    let counts: NutritionRecognitionCorrectionCounts
}

struct NutritionRecognitionCorrectionWeek: Codable {
    let from: String
    let to: String
    let labels: [NutritionRecognitionCorrectionLabel]
}

struct NutritionRecognitionCorrections: Codable {
    let from: String
    let to: String
    let totals: NutritionRecognitionCorrectionCounts
    let labels: [NutritionRecognitionCorrectionLabel]
    let weeks: [NutritionRecognitionCorrectionWeek]?
}

struct NutritionFavorite: Decodable {
    let foodId: UUID
    let foodName: String
    let favoritedAt: Date
}

// Use the app's existing meal model for Meal.
struct NutritionMealExportPage<Meal: Decodable>: Decodable {
    let meals: [Meal]
    let nextAfter: UUID?
    let favorites: [NutritionFavorite]?
    let recognitionMemory: [RecognitionMemoryRow]?
}

// The operator recognition access export includes memory: [RecognitionMemoryRow].

struct NutritionRecognitionItem: Codable, Identifiable {
    let id: UUID                               // the confirm's draftItemId
    let label: String                          // the model's words, at most 80 characters; shown as written
    let kind: NutritionItemKind
    let quantity: Double?                      // nil together with unit: the user sets the amount
    let unit: NutritionRecognitionUnit?
    let assumptions: [String]
    let alternatives: [String]
    let recognitionConfidence: NutritionRecognitionConfidence
    let portionConfidence: NutritionRecognitionConfidence
    let candidates: [NutritionRecognitionCandidate]   // best first, at most 5; [] = unmatched: offer the search or a private food
}

struct NutritionRecognitionDraft: Codable, Identifiable {   // a suggestion, not a record: nothing reaches a meal before the confirm
    let id: UUID                               // also the saved meal's client_request_id
    let state: NutritionRecognitionState
    let failureReason: NutritionRecognitionFailureReason?   // non-nil exactly when state is failed
    let inputMethod: String?                   // photo_capture or photo_import, as sent; nil on a tombstone (expired, confirmed, discarded), non-nil on ready, no_food, failed
    let consumedAt: Date?                      // as sent; nil on a tombstone
    let timezone: String?                      // as sent; nil on a tombstone
    let mealType: String?                      // as sent; nil on a tombstone
    let language: String?                      // as sent (normalised by the server); nil on a tombstone
    let items: [NutritionRecognitionItem]      // [] unless state is ready; never nil. Show every text of it as plain text, data detectors off
    let clarifications: [String]               // hints on the review screen, never a blocking step; plain text, data detectors off
    let generatedBy: NutritionRecognitionGeneratedBy?
    let model: String?                         // for an info sheet, never branch on it
    let generatedAt: Date?                     // nil when no answer came and on a tombstone
    let createdAt: Date
    let expiresAt: Date                        // createdAt + 24 hours
    let mealId: UUID?                          // non-nil exactly when state is confirmed
}

struct NutritionRecognitionImagePost: Encodable {   // POST /v1/nutrition/recognition/image → 201 (new) or 200 (replay of clientRequestId) NutritionRecognitionDraft
    let clientRequestId: UUID                  // one per photo, never the zero UUID (422); a retry of a dropped connection reuses it, "try again" makes a new one
    let inputMethod: NutritionRecognitionInputMethod
    let consumedAt: Date                       // with an offset
    let timezone: String
    let mealType: String                       // breakfast, lunch, dinner, snack, other (closed in requests)
    let language: String                       // required: a BCP 47 tag of a language the catalog serves (de, en today), no private-use subtag or extension (else 422)
    var market: String? = nil                  // ISO 3166-1 alpha-2 from the server's list (else 422); nil omits the key
    let aiConsentRevision: String              // required: User.aiConsents["meal_photo"]?.revision as read when the user took or chose the photo (1–64 chars, else 422); not the current one → 409 consent_changed, nothing sent: never resend that clientRequestId after a 403 or 409, except 403 app_attest_required (renew, then resend once while within 45 s of the first send)
    let image: Data                            // ONE upright JPEG, metadata removed, long edge 1568 px; JSONEncoder writes Data as standard base64 text by itself (the server reads it as a string: bad base64 is 422 image_unsupported)
}

struct NutritionRecognitionConfirmItem: Encodable {   // the meal item rules of POST /v1/nutrition/meals
    var draftItemId: UUID? = nil               // the draft item it came from; nil omits the key (= null on the wire): an item the user added
    let foodId: UUID
    let quantity: Double
    let unit: String                           // g, ml, portion, serving only (closed): never glass, cup, piece …
    var portionId: UUID? = nil                 // required for portion and serving
    var language: String? = nil
}

struct NutritionRecognitionConfirm: Encodable {   // POST /v1/nutrition/recognition/{id}/confirm → 201 NutritionMeal (200 on a replay); 409 recognition_not_open
    let items: [NutritionRecognitionConfirmItem]   // 1 to 50: the list as the user left it
    var consumedAt: Date? = nil                // nil keeps the draft's
    var timezone: String? = nil
    var mealType: String? = nil
    var name: String? = nil
    var notes: String? = nil
}

// ---- Fitness training load (D304, D308) ----

enum LoadState: String, Codable { case below, optimal, above }   // closed; LoadPart.state is null while daysWithData < 21

struct LoadPart: Codable {   // TrainingLoad.cardio / .muscular; decode every figure as a number
    let acute7D: Double          // wire key acute_7d (capital D, as samples7D)
    let chronic28DWeekly: Double // wire key chronic_28d_weekly (capital D, as acute7D: .convertFromSnakeCase capitalizes each word after the first, "28d" → "28D"): the 28-day sum / 4
    let ratio: Double?           // null: chronic28DWeekly is 0, or state is null
    let optimalLow: Double?      // round1(chronic28DWeekly × 0.8); null while state is null
    let optimalHigh: Double?     // round1(chronic28DWeekly × 1.3); null while state is null
    let state: LoadState?
    let daysWithData: Int
    let windowDays: Int          // 28
}

struct CoachingPlan: Codable {
    let energyTargetKcal: Double
    let proteinTargetG: Double
    let carbTargetG: Double
    let fatTargetG: Double
    let netExerciseKcal: Double
    let sessionClass: String
    let deficitSuspended: Bool
    let deficitSuspendedReason: String?  // open set, including future reasons
    let trainLow: Bool
    let availability: Availability
    let fueling: Fueling?

    struct Availability: Codable {
        let state: String
        let energyKcalPerKgFfm: Double?
        let carbsGPerKg: Double?
        let markers: [String]?
    }

    struct Fueling: Codable {
        let carbsMinGPerH: Double
        let carbsMaxGPerH: Double
        let glucoseFructoseRatio: String?
        let preRaceMinG: Double?
        let preRaceMaxG: Double?
        let postWorkoutFluidsL: Double?
        let sweatSodiumMg: Double?
    }
}

struct TrainingLoad: Codable {   // DailyScore.trainingLoad; not CoachingBriefing.training_load
    let cardio: LoadPart
    let muscular: LoadPart
}

// ---- Remaining Fitness fields (D304; not served yet) ----

enum RestingSource: String, Codable { case healthkit, estimated }   // closed
enum EnergyPart: String, Codable { case intake, active, resting }    // closed; DayEnergy.missing
enum EnergyConfidence: String, Codable { case high, medium, low }    // closed; null when netKcal is

struct DayEnergy: Codable {   // DailyScore.energy
    let intakeKcal: Int?         // null without a logged meal or without the diary
    let activeKcal: Int?
    let restingKcal: Int?
    let restingSource: RestingSource?
    let netKcal: Int?            // intake − (active + resting); negative = deficit; null when a part is null
    let missing: [EnergyPart]    // lexicographic order; [] when all three are there
    let confidence: EnergyConfidence?
    let partialDay: Bool         // true for today
}

enum FreshnessState: String, Codable { case fresh, recovering, fatigued }   // closed

struct MuscleFreshness: Codable {   // DayDetail.muscles: 18 entries in the order of the muscle vocabulary
    let muscle: String           // closed: the 18 values of Exercise.primary_muscles
    let freshness: Int           // 0–100
    let state: FreshnessState
    let lastTrainedAt: Date?
    let sets7D: Int              // wire key sets_7d (capital D)
}

struct SleepStage: Codable {
    let stage: SleepStageName
    let min: Int
    let pct: Int
}

struct SleepInterval: Codable {
    let stage: SleepStageName
    let start: Date
    let end: Date
}

struct SleepNeed: Codable {
    let base: Int
    let strain: Int
    let debt: Int
    let napCredit: Int
    let total: Int
}

struct SleepDetail: Codable {
    let start: Date
    let end: Date
    let totalMin: Int
    let sleepEstimated: Bool?
    let inBedMin: Int
    let efficiency: Int
    let stages: [SleepStage]
    let quality: Int
    let qualityLabel: SleepQualityLabel
    let restorative: Int
    let hasStages: Bool
    let need: SleepNeed
    let segments: [SleepInterval]
}

struct DayStrain: Codable {
    let trimp: Int
    let hrMin: Int
    let zoneMin: [Int]
    let steps: Int?
    let activeKcal: Int?
    let muscularTrimp: Int
    let sessions: [SessionSummary]
}

struct Workout: Codable, Identifiable {
    let id: UUID
    let activity: String
    let start: Date
    let end: Date
    let avgHr: Double?
    let maxHr: Double?
    let energyKcal: Double?
    let distanceM: Double?
    let source: String
    var strain: Double?
    let muscularLoad: Double?
    let sessionId: UUID?
    let modelVersion: String?
    let alsoRecordedBy: [String]?     // omitted when none
    let duplicateOf: UUID?            // only with GET /v1/workouts?include_hidden=true, on a hidden duplicate
    var sessionRpe: Double? = nil     // D293, served from 2026-11-27: omitted without a rating
    var sessionRpeLoad: Int? = nil    // minutes × sessionRpe (Foster); omitted without a rating
}

struct DayDetail: Codable {
    let score: DailyScore
    let sleep: SleepDetail?
    let strain: DayStrain?
    let workouts: [Workout]
    var muscles: [MuscleFreshness]? = nil   // D309: null until the account completes a session, absent on older servers
}

struct SleepDay: Codable, Identifiable {
    let day: String
    let start: Date
    let end: Date
    let totalMin: Int
    let sleepEstimated: Bool?
    let inBedMin: Int
    let efficiency: Int
    let stages: [SleepStage]
    let quality: Int
    let qualityLabel: SleepQualityLabel
    let restorative: Int
    let hasStages: Bool
    let consistency: Int?
    let napMin: Int?
    var id: String { day }
}

struct SleepBedtime: Codable {
    let day: String
    let bed: Date
    let wake: Date
}

struct SleepRange: Codable {
    let range: String
    let from: String
    let to: String
    let days: [SleepDay]
    let nights: Int
    let avgTotalMin: Int?
    let avgInBedMin: Int?
    let avgEfficiency: Int?
    let avgQuality: Int?
    let avgStages: [SleepStage]
    let avgConsistency: Int?
    let bedtimes: [SleepBedtime]
}

struct SleepPlanBasis: Codable {
    let base: Int
    let strainTopup: Int
    let debtTopup: Int
    let napCredit: Int
    let efficiency: Int
}

struct SleepPlan: Codable {   // GET /v1/sleep/plan?wake=HH:MM
    let wake: Date
    let needMin: Int
    let inBedMin: Int
    let efficiency: Int
    let bedtime100: Date
    let bedtime85: Date
    let bedtime70: Date
    let basis: SleepPlanBasis
}

struct HRSample: Codable {
    let t: Date
    let bpm: Int
}

struct WorkoutDetail: Codable, Identifiable {
    let id: UUID
    let activity: String
    let start: Date
    let end: Date
    let avgHr: Double?
    let maxHr: Double?
    let energyKcal: Double?
    let distanceM: Double?
    let source: String
    let strain: Double?
    let hr: [HRSample]
    let zoneMin: [Int]?
    let trimp: Int?
}

struct TrendPoint: Codable, Identifiable {
    let day: String
    let value: Double
    var id: String { day }
}

struct Trend: Codable {
    let metric: String
    let range: String
    let from: String
    let to: String
    let points: [TrendPoint]
    let avg: Double?
    let min: Double?
    let max: Double?
    let baseline: Double?
    var statusPeriods: [StatusPeriod]? = nil   // D332, served behind the flag; [] without flag or naming consent
}

struct Insight: Codable, Identifiable {
    let id: String
    let severity: InsightSeverity
    let title: String
    let body: String
    let metric: String
    let day: String
}

enum SleepBaseSource: String, Codable { case `default`, learned, manual }

struct User: Codable {
    let id: UUID
    let name: String
    let email: String?
    let provider: String?
    let tz: String
    let maxHr: Int
    let sleepBaseMin: Int
    let sleepBaseSource: SleepBaseSource
    let sleepBaseLearnedMin: Int?
    let sleepBaseLearnedAt: Date?
    let notifications: NotificationPrefs
    let betaAccess: Bool
    let consent: Consent?
    let birthYear: Int?
    let maxHrSource: MaxHRSource
    let sources: [UserSource]
    let accountHint: AccountHint?
    // D304, served from D306: absent from a server before it, null until set
    var goal: UserGoal? = nil             // open: an unknown value decodes (isKnown == false); show it like nil
    var sex: Sex? = nil                   // closed
    var weightKg: Double? = nil           // 25–350, one decimal
    var weightSource: WeightSource? = nil // closed; nil exactly when weightKg is
    var weightMeasuredAt: Date? = nil
    // Detecting the server: `goal == nil` cannot tell an absent key (a server before D304) from `"goal": null`.
    // Decode the key's presence once per GET /v1/me, e.g. with a second decode of the same data:
    //     struct FitnessFieldsProbe: Decodable { let hasGoalKey: Bool
    //         enum K: String, CodingKey { case goal }
    //         init(from d: Decoder) throws { hasGoalKey = try d.container(keyedBy: K.self).contains(.goal) } }
    // (decode it with the same JSONDecoder; .convertFromSnakeCase leaves "goal" as it is.) Send goal, sex and
    // weightKg in a UserPatch only while hasGoalKey was true in the last GET /v1/me: today's server answers 400
    // to the unknown fields and applies nothing. From the implementing server on the key is always present.
    // RYFT Plus (D362, not served yet): always present from the implementing server on; absent before = no Plus
    var plus: Plus? = nil
    // The AI consent (D367, not served yet): always present from the implementing server on (nil = never asked); absent before = nil
    var aiConsent: AIConsent? = nil
    // The AI choice's opaque revision (D367, Codex r1 on #330): exists before the first choice, replaced by every accepted
    // choice; send it back with a granted. nil from a server before C2: offer no granted then
    var aiConsentRevision: String? = nil
    // The AI consent per purpose (D372, not served yet): keys "coach" and "meal_photo" today, OPEN (dictionary keys are not
    // converted). nil from every server before the implementing change and so from every server today, and the key is present
    // as null: read nil as "no per-purpose state" and keep using aiConsent / aiConsentRevision for the coach. aiConsent and
    // aiConsentRevision keep meaning the coach purpose.
    var aiConsents: [String: AIConsentPurposeState]? = nil
    var recognitionMemory: RecognitionMemorySetting? = nil
}

struct UserGoal: RawRepresentable, Codable, Hashable {   // User.goal: OPEN, so a struct, not an enum: a value a later server adds still decodes
    let rawValue: String
    init(rawValue: String) { self.rawValue = rawValue }
    init(from decoder: Decoder) throws { rawValue = try decoder.singleValueContainer().decode(String.self) }
    func encode(to encoder: Encoder) throws { var c = encoder.singleValueContainer(); try c.encode(rawValue) }
    static let health = UserGoal(rawValue: "health")
    static let endurance = UserGoal(rawValue: "endurance")
    static let strength = UserGoal(rawValue: "strength")
    static let bodyComposition = UserGoal(rawValue: "body_composition")
    static let performance = UserGoal(rawValue: "performance")
    static let known: [UserGoal] = [.health, .endurance, .strength, .bodyComposition, .performance]   // what PATCH accepts
    var isKnown: Bool { Self.known.contains(self) }
}
enum Sex: String, Codable { case female, male, unspecified }       // User.sex; closed (also N2RProfile.sex's values, a separate field)
enum WeightSource: String, Codable { case manual, healthkit }      // User.weightSource; closed

// ---- Beta: consent, invite, profile, sources, model, feedback ---------------------

enum MaxHRSource: String, Codable { case `default`, estimated, manual }
enum SourceKind: String, Codable { case energy, hr, hrv, resp, sleep, spo2, steps, workout }

struct Consent: Codable {
    let policyVersion: String
    let grantedAt: Date
}

struct UserSource: Codable {
    let name: String
    let bundleId: String?
    let kinds: [SourceKind]
    let lastSeen: Date
    let samples7D: [String: Int]?     // wire key samples_7d: .convertFromSnakeCase yields samples7D (capital D). Sample.type → count; dictionary keys are not converted
    let origin: SourceOrigin?         // Connections: absent (servers before connect/foundation) = .healthkit
}

struct ConsentPost: Encodable {   // POST /v1/me/consent
    let policyVersion: String
    var appVersion: String? = nil
}

struct InvitePost: Encodable {   // POST /v1/me/invite
    let code: String
}

struct ModelChange: Codable {
    let version: String
    let date: String
    let summary: String
    let summaryEn: String
    let summaryDe: String
    let affects: [String]
}

// ---- Accounts and sync state -------------------------------------------------------

enum ScoringState: String, Codable { case scored, pending, waitingForSleep = "waiting_for_sleep", stale }

struct AccountHint: Codable {   // GET /v1/me → account_hint
    let kind: String            // "other_account_on_device"
    let otherProvider: String?
    let otherLastSync: Date
}

struct TodayState: Codable {
    let day: String
    let state: ScoringState
    let scoredAt: Date?
    let modelVersion: String
}

struct SyncStatus: Codable {    // GET /v1/me/sync
    let gate: APIErrorCode?
    let lastSyncAt: Date?
    let lastSyncDevice: String?
    let latest: [String: Date]  // keys: SourceKind raw values
    let today: TodayState
    let pendingDays: [String]
    let expectedWithinSec: Int
    let resyncRequestedAt: Date?
    var sources: [SyncSource]? = nil           // D297, not served yet: absent until then
    var freshness: SyncFreshness? = nil        // absent: .scoresPending if pendingDays holds a day of the last 30
    var scoresPendingSince: Date? = nil
}

enum SyncFreshness: String, Codable { case current; case scoresPending = "scores_pending" }   // closed
enum SyncSourceStatus: String, Codable { case ok, pending, error }                          // closed

struct SyncSource: Codable {    // GET /v1/me/sync → sources (D297)
    let source: String          // "healthkit" or a provider id (open set: ignore unknown ids)
    let lastSyncAt: Date?
    let status: SyncSourceStatus
    let reason: String?         // open set: "needs_reauth", "consent_required", "invite_required"
}

struct SyncCounts: Codable { let samples: Int; let sleep: Int; let workouts: Int }
struct IgnoredCounts: Codable {
    let duplicate: Int
    let outsideWindow: Int
    let unknownType: Int
    let unknownId: Int?
    let invalid: Int?  // absent on an older server means 0
}
struct SyncIgnored: Codable { let samples: IgnoredCounts; let sleep: IgnoredCounts; let workouts: IgnoredCounts }
struct SyncScoring: Codable { let queuedDays: [String]; let expectedWithinSec: Int }
enum DeletionKind: String, Codable { case sample, sleep, workout }
struct DeletedRecord: Codable { let kind: DeletionKind; let id: UUID }   // SyncRequest.deleted, ≤ 2000
struct SyncDeleted: Codable { let samples: Int; let sleep: Int; let workouts: Int }   // SyncResponse.deleted

struct SyncResponse: Codable {  // POST /v1/sync
    let samples: Int
    let sleep: Int
    let workouts: Int
    let daysTouched: [String]
    let accepted: SyncCounts
    let ignored: SyncIgnored
    let deleted: SyncDeleted?         // always present from 2026-10-31
    let scoring: SyncScoring
}

struct ModelInfo: Codable {   // GET /v1/model
    let current: String
    let changelog: [ModelChange]
}

enum FeedbackCategory: String, Codable { case bug, idea, data, other }

struct FeedbackPost: Encodable {   // POST /v1/feedback
    let message: String
    var category: FeedbackCategory? = nil
    var appVersion: String? = nil
    var build: String? = nil
    var deviceModel: String? = nil
    var osVersion: String? = nil
    var requestIds: [String] = []
    var diagnostics: [String: String]? = nil   // the server takes any JSON object up to 32 KiB
}

// ---- Journal ----------------------------------------------------------------------

enum BehaviorKind: String, Codable { case yesNo = "yes_no", count, time }
enum BehaviorCategory: String, Codable { case substances, sleep, recovery, supplements, health, lifestyle, custom }
enum ImpactStatus: String, Codable { case locked, unlocked }

struct Behavior: Codable, Identifiable {   // GET /v1/behaviors
    let id: UUID
    let slug: String
    let name: String
    let nameEn: String
    let nameDe: String
    let category: BehaviorCategory
    let kind: BehaviorKind
    let defaultOn: Bool
    let enabled: Bool
    let isCustom: Bool
    let sort: Int
}

struct BehaviorsPatch: Encodable {   // PATCH /v1/behaviors
    let enabled: [String: Bool]       // behavior id (lowercase) → on
}

struct BehaviorInput: Encodable {   // POST /v1/behaviors
    let id: UUID
    let name: String
    var nameDe: String? = nil
    let kind: BehaviorKind
    var category: BehaviorCategory? = nil
}

struct JournalEntry: Codable {
    let behaviorId: UUID
    let valueBool: Bool
    var valueNum: Int? = nil         // count behaviors
    var valueTime: String? = nil     // time behaviors, local "HH:MM"
}

struct JournalDay: Codable {   // GET/PUT /v1/journal/{day}
    let day: String
    let answered: Bool
    let answeredAt: Date?
    let editable: Bool
    let entries: [JournalEntry]
}

struct JournalPut: Encodable {   // PUT /v1/journal/{day}
    let entries: [JournalEntry]
}

struct BehaviorEffect: Codable {   // BehaviorImpact.recovery, .hrvPct, .sleepPerformance
    let delta: Double
    let ciLo: Double
    let ciHi: Double
    let significant: Bool
    let nYes: Int
    let nNo: Int
}

struct ImpactNeeded: Codable {
    let yes: Int
    let no: Int
}

struct BehaviorImpact: Codable {
    let behaviorId: UUID
    let slug: String
    let name: String
    let kind: BehaviorKind
    let status: ImpactStatus
    let nYes: Int
    let nNo: Int
    let needed: ImpactNeeded
    let recovery: BehaviorEffect?
    let hrvPct: BehaviorEffect?
    let sleepPerformance: BehaviorEffect?
}

struct BehaviorImpacts: Codable {   // GET /v1/behaviors/impact
    let windowDays: Int
    let computedAt: Date
    let impacts: [BehaviorImpact]
}

// ---- Remote config and push ----------------------------------------------------

struct RemoteConfig: Codable {   // GET /v1/config
    let flags: [String: Bool]     // open keys
    let evaluatedAt: Date
    let ttlSec: Int
    let privacyPolicyVersion: String
    let privacyPolicyUrl: String
    let analytics: AnalyticsConfig?   // null without a project key on the server; send only with flags["analytics.enabled"] and the opt-in
    let appAttest: String?  // "off" | "warn" | "on" (closed; D247); absent from a server before D247 (a rollback), so optional; a 501/404 from POST /v1/app-attest/challenge stays authoritative
    var plus: PlusConfig? = nil   // RYFT Plus (D362, not served yet): always present from the implementing server on
}

struct AnalyticsConfig: Codable {   // RemoteConfig.analytics (PostHog EU Cloud)
    let host: String         // https origin
    let projectKey: String   // phc_…; never logged
}

// ---- RYFT Plus (D362–D365; not served yet) ---------------------------------------

enum PlusSource: String, Codable { case appStore = "app_store", grant }   // closed
enum PlusEnvironment: String, Codable { case production, sandbox }      // closed

struct Plus: Codable {   // User.plus; 200 of POST /v1/me/plus/transactions
    let active: Bool                    // the only field to branch on: unlock only when true
    let source: PlusSource?             // nil exactly when !active
    let product: String?                // App Store product ID; nil unless .appStore. Name and price come from StoreKit
    let expiresAt: Date?                // nil when !active, or an active purchase without an end
    let willRenew: Bool
    let inGrace: Bool                   // a billing grace period runs: on until expiresAt
    let environment: PlusEnvironment?   // nil unless .appStore; .sandbox = a test purchase
}

struct PlusConfig: Codable {   // RemoteConfig.plus
    let productIds: [String]            // load with Product.products(for:), offer in this order; [] = no purchase surface
    let subscriptionGroupId: String?    // App Store Connect's group ID
    let features: [String: Bool]        // open keys: feature → needs Plus; a feature that is not a key is not offered
    func needsPlus(_ feature: String) -> Bool? { features[feature] }   // nil: not offered here, hide it
}

struct PlusToken: Codable {   // GET /v1/me/plus/token
    let appAccountToken: UUID           // pass to product.purchase(options: [.appAccountToken(token)])
}

struct PlusTransactionPost: Encodable {   // POST /v1/me/plus/transactions
    let signedTransaction: String       // VerificationResult<Transaction>.jwsRepresentation, unchanged
    var signedRenewalInfo: String? = nil   // the subscription's status.renewalInfo.jwsRepresentation, when StoreKit has it
    enum CodingKeys: String, CodingKey {
        case signedTransaction = "signed_transaction", signedRenewalInfo = "signed_renewal_info"
    }
}

enum NotificationCategory: String, Codable, CaseIterable {
    case morningScore = "MORNING_SCORE", sessionScored = "SESSION_SCORED", pr = "PR", syncStale = "SYNC_STALE"
    // Build toggles from the categories returned by GET /v1/me.
    case coachGuardrail = "COACH_GUARDRAIL"
}

struct QuietHours: Codable, Equatable {
    var from: String   // local "HH:MM"
    var to: String
}

struct NotificationPrefs: Codable {   // User.notifications, PATCH /v1/me/notifications
    let categories: [String: Bool]    // keyed by NotificationCategory.rawValue
    let quietHours: QuietHours?
}

struct NotificationPatch: Encodable {   // PATCH /v1/me/notifications
    var categories: [String: Bool]? = nil
    /// nil: leave unchanged; .some(nil): clear; .some(q): set.
    var quietHours: QuietHours?? = nil

    enum CodingKeys: String, CodingKey { case categories, quietHours = "quiet_hours" }
    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encodeIfPresent(categories, forKey: .categories)
        if let q = quietHours { try c.encode(q, forKey: .quietHours) }   // .some(nil) encodes null
    }
}

enum PushEnvironment: String, Codable { case sandbox, production }

struct PushRegistration: Encodable {   // POST /v1/devices/{id}/push
    let token: String                   // hex
    let env: PushEnvironment
    let locale: String
}

struct RyftPushInfo: Decodable {   // userInfo["ryft"] of a notification
    let category: String?          // absent on the silent refresh
    let kind: String?              // "refresh" on the silent refresh
    let day: String
    let url: String?
}

struct UserPatch: Codable {   // PATCH /v1/me, every field optional
    var tz: String?
    var maxHr: Int?
    var maxHrManual: Bool?
    var birthYear: Int?
    var sleepBaseMin: Int?
    var sleepBaseManual: Bool?
    // D304, served from D306. Double optional: nil leaves the field out (unchanged), .some(nil) sends null (clears)
    // Send these only when the last GET /v1/me had the key "goal" (see User); sex and weightKg set to a
    // value also need the consent to a policy version that names them: else 403 consent_required, whole request refused.
    // .some(nil) (a clear) needs no consent (D316).
    var goal: UserGoal??            // not gated by consent
    var sex: Sex??
    var weightKg: Double??          // 25–350; .some(nil) clears the manual weigh-in only
    var recognitionMemory: RecognitionMemoryPatch?
}

struct AccountDeleted: Codable {   // DELETE /v1/me
    let status: String
    let authUserDeleted: Bool
    let appleTokenRevoked: Bool?
    let connectionsDeregistered: Bool?   // Connections: null (none to end) or absent; false = retried in the background
}

struct AppleAuthorization: Codable {   // POST /v1/me/apple-authorization
    let code: String
}

// App Attest (D245, D247): 501 until the server has its token key (404 on a server before D247).
// Every request also carries X-RYFT-App-Token and X-RYFT-App-Build (CFBundleVersion; optional).
struct AppAttestChallenge: Codable {   // POST /v1/app-attest/challenge (no body)
    let challenge: String   // opaque; clientDataHash = SHA-256 of its UTF-8 bytes; send it back as is, never decode it
    let expiresAt: Date     // 5 minutes; use it at once
}

struct AppAttestKeyPost: Encodable {   // POST /v1/app-attest/keys
    let keyId: String         // as DCAppAttestService.generateKey returned it: standard base64, 44 characters
    let attestation: String   // attestKey's Data, .base64EncodedString()
    let challenge: String
}

struct AppAttestKey: Codable {   // 201 of POST /v1/app-attest/keys
    let keyId: String
}

struct AppAttestTokenPost: Encodable {   // POST /v1/app-attest/token
    let keyId: String
    let challenge: String     // a new one for every call
    let assertion: String     // generateAssertion's Data, .base64EncodedString()
}

struct AppAttestToken: Codable {   // 200 of POST /v1/app-attest/token
    let token: String         // opaque; the X-RYFT-App-Token header; never parse or log it
    let expiresAt: Date
    let ttlSec: Int           // 3600 today, never below 600; the next token when under min(300, ttlSec / 2) s are left, on the app's own clock
}

// ---- Connections (D257; not served yet: 404 without a code before connect/foundation) ----

enum SourceOrigin: String, Codable { case healthkit, direct }   // UserSource.origin, ScoreCoverage.sleepOrigin; closed
enum HRVMetric: String, Codable { case sdnn, rmssd }            // ScoreCoverage.hrvMetric; closed
enum ConnectionStatus: String, Codable {                        // closed; a flow waiting for its confirm is never listed
    case connected, needsReauth = "needs_reauth", revoked
}

struct Connection: Codable, Identifiable {   // GET /v1/me/connections → connections[]; 200 of POST …/confirm
    let provider: String          // open id ^[a-z][a-z0-9]{1,31}$: "garmin"; ignore an id this build has no copy for
    let status: ConnectionStatus
    let connectedAt: Date
    let lastDataAt: Date?         // null until the first record
    let provides: [SourceKind]    // closed vocabulary of UserSource.kinds
    let history: String           // open: "none" today; read an unknown value as "none"
    let providerUserId: String?   // null when revoked; show, don't interpret, never log
    let permissions: [String]     // the provider's own words, open; [] when revoked
    var id: String { provider }
}

struct AvailableConnection: Codable, Identifiable {   // GET /v1/me/connections → available[]
    let provider: String
    let provides: [SourceKind]
    let history: String
    let accepting: Bool           // false: the user cap is full (start answers 409 connection_limit); true for a reconnect
    var id: String { provider }
}

struct ConnectionsResponse: Codable {   // GET /v1/me/connections
    let connections: [Connection]
    let available: [AvailableConnection]   // authoritative for what to offer, not the flag
}

struct ConnectStart: Codable {   // 200 of POST /v1/me/connections/{provider}/start (no body)
    let authorizeUrl: String     // https; open as is in ASWebAuthenticationSession (callback scheme "ryft"); never parse, log or store it
    let expiresAt: Date          // 10 minutes
}

struct ConnectConfirmPost: Encodable {   // POST /v1/me/connections/{provider}/confirm → Connection
    let ticket: String           // from the redirect, unchanged: 32 lowercase hex characters, single use
}

struct ConnectionDeleted: Codable {   // DELETE /v1/me/connections/{provider}
    let status: String            // "disconnected"
    let deregistered: Bool?       // null: nothing to end; false: retried in the background for up to 30 days
    let dataDeleted: Bool         // always true
}

enum ConnectCallbackStatus: String { case ok, denied, expired, error }   // closed

struct ConnectCallback {   // the redirect ryft://connect/{provider}?status=…[&ticket=…] from GET /v1/connect/{provider}/callback
    let provider: String
    let status: ConnectCallbackStatus
    let ticket: String?           // with .ok only

    init?(url: URL) {
        guard url.scheme == "ryft", url.host == "connect",
              let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems else { return nil }
        // exactly one path component, a well-formed provider id ("unknown" included: reserved, read as an error)
        let parts = url.path.split(separator: "/", omittingEmptySubsequences: false)
        guard parts.count == 2, parts[0].isEmpty,
              String(parts[1]).range(of: "^[a-z][a-z0-9]{1,31}$", options: .regularExpression) != nil else { return nil }
        self.provider = String(parts[1])
        // an unknown status is read as .error; other query items are ignored
        let s = items.first(where: { $0.name == "status" })?.value.flatMap(ConnectCallbackStatus.init(rawValue:)) ?? .error
        status = provider == "unknown" ? .error : s
        ticket = status == .ok ? items.first(where: { $0.name == "ticket" })?.value : nil
    }
}

// ---- Train ----------------------------------------------------------------------

enum ExerciseKind: String, Codable { case barbell, dumbbell, kettlebell, bodyweight, machine, cable, cardio }
enum LoadType: String, Codable { case weight, bodyweight, time, distance }
enum Muscle: String, Codable {
    case chest, lats, traps, biceps, triceps, forearms, abs, obliques, glutes, quads, hamstrings, adductors, calves
    case upperBack = "upper_back", frontDelts = "front_delts", sideDelts = "side_delts", rearDelts = "rear_delts"
    case lowerBack = "lower_back"
}
enum PlanGoal: String, Codable { case strength, hypertrophy, weightlifting, general }
enum TargetKind: String, Codable { case pct1rm = "pct_1rm", rpe, kg, bodyweight }
enum ProgressionType: String, Codable { case linear, percent, none }
enum SessionStatus: String, Codable { case inProgress = "in_progress", completed, discarded }
enum SessionOrigin: String, Codable { case app, `import` }   // closed; absent (servers before 2026-10-26) = app
enum EnrollmentStatus: String, Codable { case active, paused, completed }
enum PRKind: String, Codable { case e1rm, maxWeight = "max_weight", maxReps = "max_reps", maxVolume = "max_volume" }

struct Exercise: Codable, Identifiable {
    let id: UUID
    let slug: String
    let name: String
    let nameEn: String
    let nameDe: String
    let kind: ExerciseKind
    let primaryMuscles: [Muscle]
    let secondaryMuscles: [Muscle]
    let equipment: [String]
    let loadType: LoadType
    let bodyweightFactor: Double
    let isUnilateral: Bool
    let isCustom: Bool
    let archived: Bool
}

struct ExerciseInput: Codable {   // POST /v1/exercises (PATCH: the same fields, all optional, plus archived)
    let id: UUID
    let name: String
    let nameDe: String?
    let kind: ExerciseKind
    let primaryMuscles: [Muscle]
    let secondaryMuscles: [Muscle]?
    let equipment: [String]?
    let loadType: LoadType
    let bodyweightFactor: Double?
    let isUnilateral: Bool?
}

struct PersonalRecord: Codable {
    let exerciseId: UUID
    let kind: PRKind
    let value: Double
    let setId: UUID
    let sessionId: UUID
    let achievedAt: Date
}

struct SessionSet: Codable, Identifiable {
    let id: UUID
    let setIndex: Int
    let reps: Int?
    let weightKg: Double?
    let assistKg: Double?     // bodyweight sets only, 0...200; absent from servers before 2026-10-26
    let rpe: Double?
    let durationSec: Int?
    let distanceM: Double?
    let isWarmup: Bool
    let completedAt: Date?
    let updatedAt: Date
}

struct E1RMPoint: Codable {
    let day: String
    let value: Double
}

struct ExerciseHistorySession: Codable {
    let sessionId: UUID
    let date: String
    let startedAt: Date
    let sets: [SessionSet]
}

struct ExerciseHistory: Codable {
    let exerciseId: UUID
    let prs: [PersonalRecord]
    let sessions: [ExerciseHistorySession]
    let e1rm: [E1RMPoint]
}

struct Progression: Codable {
    let type: ProgressionType
    let incrementKg: Double?
    let onFail: String?
    let deloadAfter: Int?
}

struct PlanExercise: Codable, Identifiable {
    let id: UUID
    let exerciseId: UUID
    let exercise: Exercise   // read-only, ignored on PUT
    let position: Int
    let sets: Int
    let repsMin: Int
    let repsMax: Int
    let targetKind: TargetKind
    let targetValue: Double?
    let restSec: Int
    let supersetGroup: Int?
    let notes: String
}

struct PlanDay: Codable, Identifiable {
    let id: UUID
    let week: Int?
    let dayIndex: Int
    let name: String
    let exercises: [PlanExercise]
}

struct Plan: Codable, Identifiable {
    let id: UUID
    let slug: String?
    let name: String
    let goal: PlanGoal
    let weeks: Int?
    let daysPerWeek: Int
    let description: String
    let progression: Progression?
    let isBuiltin: Bool
    let archived: Bool
    let days: [PlanDay]
}

struct PlanSummary: Codable, Identifiable {
    let id: UUID
    let slug: String?
    let name: String
    let goal: PlanGoal
    let weeks: Int?
    let daysPerWeek: Int
    let description: String
    let isBuiltin: Bool
    let archived: Bool
    let dayCount: Int
    let exerciseCount: Int
}

struct Enrollment: Codable, Identifiable {
    let id: UUID
    let planId: UUID
    let startedAt: Date
    let currentWeek: Int
    let currentDayIndex: Int
    let status: EnrollmentStatus
}

struct PlansOverview: Codable {
    let builtin: [PlanSummary]
    let mine: [PlanSummary]
    let active: Enrollment?
}

struct PlanTarget: Codable {
    let planExerciseId: UUID
    let exerciseId: UUID
    let sets: Int
    let repsMin: Int
    let repsMax: Int
    let targetKind: TargetKind
    let targetKg: Double?
    let restSec: Int
    let lastTime: [SessionSet]
}

struct PlanToday: Codable {   // GET /v1/plans/today; 204 = nothing planned
    let enrollment: Enrollment
    let day: PlanDay
    let targets: [PlanTarget]
}

struct SessionExercise: Codable, Identifiable {
    let id: UUID
    let exerciseId: UUID
    let planExerciseId: UUID?
    let position: Int
    let notes: String
    let shownTargetKg: Double?
    let sets: [SessionSet]
}

struct Session: Codable, Identifiable {   // PUT body and response; 409 body
    let id: UUID
    let title: String
    let startedAt: Date
    let endedAt: Date?
    let status: SessionStatus
    let planDayId: UUID?
    let workoutId: UUID?
    let notes: String
    let origin: SessionOrigin?        // read-only; nil = app. Encode as nil in TrainImportRequest (the server answers 400 otherwise)
    let importSource: String?         // read-only; open string
    let bodyweightKg: Double?
    let muscularTrimp: Double?
    let strain: Double?
    let volumeKg: Double?
    let deviceId: UUID?
    let exercises: [SessionExercise]
    let prs: [PersonalRecord]
    let updatedAt: Date
}

struct SessionSummary: Codable, Identifiable {
    let id: UUID
    let title: String
    let startedAt: Date
    let endedAt: Date?
    let status: SessionStatus
    let planDayId: UUID?
    let workoutId: UUID?
    let durationMin: Int?
    let exerciseCount: Int
    let setCount: Int
    let volumeKg: Double?
    let muscularTrimp: Double?
    let strain: Double?
    let prCount: Int
    let origin: SessionOrigin?
    let importSource: String?
}

struct SessionComplete: Codable {   // POST /v1/sessions/{id}/complete
    let bodyweightKg: Double?
    let endedAt: Date?
}

struct EnrollPost: Codable {   // POST /v1/plans/{id}/enroll; the body is optional, nil fields take their defaults
    var startedAt: Date? = nil
    var currentWeek: Int? = nil
    var currentDayIndex: Int? = nil
}

enum TrainImportSource: String, Codable { case alphaProgression = "alpha_progression" }   // request enum; extended additively

struct TrainImportRequest: Codable {   // POST /v1/train/import, body <= 1 MiB, <= 5 plans, <= 50 sessions
    let source: TrainImportSource
    let plans: [Plan]
    let sessions: [Session]   // origin and importSource must be nil here
}

enum ImportKind: String, Codable {
    case plan, session, exercise   // exercise: reserved, not sent yet
    case unknown                   // a kind this build does not know: decoded leniently
    init(from decoder: Decoder) throws {
        self = ImportKind(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .unknown
    }
}
enum ImportStatus: String, Codable { case created, unchanged, updated, rejected }

struct ImportResult: Codable {
    let kind: ImportKind
    let id: UUID
    let status: ImportStatus
    let code: String?      // rejected only: invalid, unknown_exercise, unknown_plan_reference, id_taken, newer_on_server (open)
    let message: String?
}

struct TrainImportResponse: Codable {
    let results: [ImportResult]       // one per submitted item: plans, then sessions, in request order
    let daysTouched: [String]
    let scoring: SyncScoring
}

// Recovery without a watch (D291–D295, D298, D299; served from 2026-11-27: 404 without a code while
// flags["recovery.checkin"] is off for the account, and on a server before that date).
// CoachingBriefing gains `recovery: RecoveryStatus?` and `readinessDisplay: String?` (a string; nil from an older
// server: fall back to `readiness`); N2RScore gains `bedtimeSource: String?` ("expected", "wearable", "checkin";
// closed, absent when `bedtime` is null). The mirror carries no CoachingBriefing or N2RScore; add these to yours.
enum RecoverySource: String, Codable { case wearable, checkin, none }        // closed
enum RecoveryConfidence: String, Codable { case high, medium, low }          // closed
enum SuggestionBasis: String, Codable { case checkins7d = "checkins_7d", expectedBedtime = "expected_bedtime" }   // closed

struct RecoveryCheckinPut: Codable {   // PUT /v1/recovery/checkins/{date}; every field required
    let bedtime: Date
    let wakeTime: Date
    let tzOffsetSec: Int                // TimeZone.current.secondsFromGMT(for: wakeTime)
    let perceivedSleepQuality: Int      // 1–10
    let perceivedFreshness: Int         // 1–10
    let soreness: Bool
}

struct RecoveryComponents: Codable {   // each 0–100; a nil part is left out of the score
    let wellness: Int
    let wellnessAbsolute: Int
    let wellnessPersonal: Int?
    let duration: Int
    let regularity: Int?
    let n2r: Int?
}

struct RecoveryCheckin: Codable {
    let date: String                    // the wake day, YYYY-MM-DD
    let bedtime: Date
    let wakeTime: Date
    let tzOffsetSec: Int
    let perceivedSleepQuality: Int
    let perceivedFreshness: Int
    let soreness: Bool
    let sleepDurationMin: Int
    let recoveryScore: Int
    let components: RecoveryComponents
    let acuteDrop: Bool
    let confounders: [String]           // open: ignore values this build doesn't know
    let confidence: RecoveryConfidence  // .medium or .low
    let superseded: Bool                // a wearable recovery exists for the day
    let n2rBedtimeApplied: Bool
    let modelVersion: String
    let createdAt: Date
    let updatedAt: Date
}

struct RecoveryStatus: Codable {   // GET /v1/recovery/status; CoachingBriefing.recovery
    let date: String
    let source: RecoverySource
    let confidence: RecoveryConfidence?
    let recoveryScore: Int?
    let needsCheckin: Bool
    let checkin: RecoveryCheckin?
    let suggestedBedtime: String?       // local HH:MM, a pre-fill, not advice
    let suggestedWakeTime: String?
    let suggestionBasis: SuggestionBasis?
}

struct WorkoutRPEPut: Codable {   // PUT /v1/workouts/{id}/rpe
    let sessionRpe: Double              // 1–10, steps of 0.5
}

// Hydration (D390–D395), not served yet. Drink type and sweat source are open strings.
enum HydrationDefaultMode: String, Codable { case instant, askHalf = "ask_half" }
enum HydrationLogSource: String, Codable { case nfc, quickAdd = "quick_add", manual }

// PUT sends revision 0 for setup. POST /tags/{id}/restore sends the tombstone's revision.
// DELETE /tags/{id} puts the observed live revision in ?revision= and has no body.
struct HydrationTagInput: Codable {
    let revision: Int
    let name: String
    let volumeMl: Int
    let drinkType: String
    let defaultMode: HydrationDefaultMode
    let caffeineMg: Double?
}

struct HydrationTag: Codable {
    let tagId: UUID
    let revision: Int
    let deletedAt: Date?
    // Tombstones set the rest of these fields to null.
    let name: String?
    let volumeMl: Int?
    let drinkType: String?
    let defaultMode: HydrationDefaultMode?
    let caffeineMg: Double?
    let createdAt: Date?
    let updatedAt: Date?
}

struct HydrationTagList: Codable {
    let tags: [HydrationTag]
}

struct HydrationLogInput: Codable {
    let clientLogId: UUID
    let tagId: UUID?
    let volumeMl: Int
    let drinkType: String
    let caffeineMg: Double?
    let loggedAt: String   // RFC 3339, preserving the device's offset
    let timezone: String
    let source: HydrationLogSource
}

struct HydrationLog: Codable {
    let clientLogId: UUID
    let revision: Int
    let deletedAt: Date?
    // Tombstones set the rest of these fields to null.
    let tagId: UUID?
    let volumeMl: Int?
    let drinkType: String?
    let caffeineMg: Double?
    let effectiveHydrationMl: Int?
    let factorVersion: String?
    let loggedAt: String?   // RFC 3339, preserving the device's offset
    let timezone: String?
    let localDate: String?
    let source: HydrationLogSource?
    let healthkitSampleUuid: UUID?
    let createdAt: Date?
    let updatedAt: Date?
}

struct HydrationLogPatch: Encodable {
    let revision: Int
    var volumeMl: Int? = nil
    // nil omits the field, .some(nil) clears it, .some(value) sets it.
    var caffeineMg: Double?? = nil
    var healthkitSampleUuid: UUID?? = nil
}

// On hydrationSyncReset, clear the server mirror, keep unsent writes and omit since on the next read.
struct HydrationChanges: Codable {
    let tags: [HydrationTag]
    let logs: [HydrationLog]
    let nextCursor: String
    let hasMore: Bool
}

struct HydrationDay: Codable {
    let localDate: String
    let totalMl: Int
    let volumeMl: Int
    let logCount: Int
    let caffeineMg: Double
    let goal: HydrationGoal
}

struct HydrationGoal: Codable {
    let goalMl: Int
    let baseMl: Int
    let sweatMl: Int
    let bodyMassKg: Double?
    let fallback: Bool
    let sweatSource: String
    let formulaVersion: String
}

struct HydrationExportPage: Codable {
    let tags: [HydrationTag]?   // present on the first page
    let logs: [HydrationLog]
    let nextAfter: String?
}

enum APIErrorCode: String, Codable {
    case hydrationTagLimit = "hydration_tag_limit"
    case hydrationTagDeleted = "hydration_tag_deleted"
    case hydrationSyncReset = "hydration_sync_reset"
    case hydrationConflict = "hydration_conflict"
    case revisionConflict = "revision_conflict"
    case preconditionFailed = "precondition_failed"         // 412 on a conditional goal-profile write
    case inviteRequired = "invite_required", consentRequired = "consent_required"
    case consentChanged = "consent_changed"        // 409 on POST /v1/me/consent: nothing recorded; GET /v1/me, agree again if needed (D319)
    case importInProgress = "import_in_progress"   // 429 on POST /v1/train/import; wait Retry-After
    case importNotEnabled = "import_not_enabled"   // 403 on POST /v1/train/import: the flag is off for the account
    case mfaRequired = "mfa_required"              // 403 on /v1/admin/* only; the app never receives it
    case appAttestRequired = "app_attest_required"                     // 403 under APP_ATTEST=on: a new token, send again once; keep the write queued
    case appAttestChallengeInvalid = "app_attest_challenge_invalid"   // 422 on /v1/app-attest/keys and /token: a new challenge, the same step once
    case appAttestInvalid = "app_attest_invalid"                       // 422 on /v1/app-attest/keys and /token: drop the key_id, attest a new key once
    case appAttestKeyUnknown = "app_attest_key_unknown"                // 404 on POST /v1/app-attest/token: drop the key_id, attest a new key
    case unknownProvider = "unknown_provider"                // Connections: 404 on start/confirm: hide the provider's Connect entry
    case connectionLimit = "connection_limit"                // Connections: 409 on start/confirm: the provider is full; no automatic retry
    case connectTicketInvalid = "connect_ticket_invalid"     // Connections: 409 on confirm: GET /v1/me/connections; not connected: start again
    case connectExpired = "connect_expired"                  // Connections: 410 on confirm: GET /v1/me/connections; not connected: start again
    case plusRequired = "plus_required"
    case aiConsentRequired = "ai_consent_required"
    case recognitionQuota = "recognition_quota"
    case imageUnsupported = "image_unsupported"
    case recognitionNotOpen = "recognition_not_open"
    case plusOtherAccount = "plus_other_account"
    case plusUnlinked = "plus_unlinked"
    case plusPurchaseNotFound = "plus_purchase_not_found"    // 409 on POST /v1/me/plus/transactions: Apple knows no such subscription; finish(), offer Restore purchases, no automatic retry
    case mergeHasConnections = "merge_has_connections"       // 409 on /v1/admin/* only; the app never receives it
}
// App Attest (D245, D247): the four app_attest_* cases reach the app only once the server has its token key
// (until then the three routes answer 501). A build without them reads them as no code (Errors → App Attest).
// Connections (D257): the five connection codes are sent from the platform PR connect/foundation on (Errors → Connections).
// RYFT Plus (D362, D365; not served yet): the implementing PR (B2) adds four values to APIErrorCode with their
// constants (the API doc test pins the enum to them): plusRequired for "plus_required" (403), plusOtherAccount for
// "plus_other_account" (409), plusUnlinked for "plus_unlinked" (409) and, since 2026-12-04, plusPurchaseNotFound for
// "plus_purchase_not_found" (409: Apple answered that it knows no such subscription; the three 409s are
// POST /v1/me/plus/transactions only). A build from before the fourth reads it as code == nil and branches on 409.
// A code this build does not know decodes as code == nil with rawCode, error and requestId kept (below), never as a
// decoding failure (Errors → RYFT Plus).
// Meal recognition (D370) uses the four recognition cases above. Older builds keep the raw code.


struct APIErrorBody: Codable {
    let error: String
    var code: APIErrorCode? = nil  // closed enum; branch on it. nil for a code this build does not know
    let requestId: String?   // same as the X-Request-ID header
    var rawCode: String? = nil     // the code as sent, also when this build does not know it (not encoded)
    enum CodingKeys: String, CodingKey { case error, code, requestId }
}

extension APIErrorBody {   // lenient code: an unknown string is nil, not a thrown DecodingError
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        error = try c.decode(String.self, forKey: .error)
        requestId = try c.decodeIfPresent(String.self, forKey: .requestId)
        rawCode = try c.decodeIfPresent(String.self, forKey: .code)
        code = rawCode.flatMap(APIErrorCode.init(rawValue:))
    }
}
```

## Changelog

| Date | Change |
| --- | --- |
| 2026-12-08 | **Recognition memory review (D407–D410). Additive.** Erasure clears personal suggestions in open drafts. A stale draft saves the meal without contributing memory or rates. The key-only correction report adds `weeks` with finalized UTC ISO-week buckets and counts distinct accounts. Catalog IDs and the fixed `other` bucket identify cells. The existing `totals` fields return null. The Swift mirror adds `NutritionRecognitionCorrectionWeek` and `NutritionRecognitionCorrections.weeks`. |
| 2026-12-08 | **Meal photo recognition memory (D397–D406). Additive.** Adds the `recognition_memory` setting and erasure route, the `personal` match basis, memory rows in both account exports, and suppressed aggregate correction counts in a key-only admin route. `nutrition.recognition_memory` ships off. The JSON examples and Swift mirror cover the new shapes. **The app:** show "Learn from my corrections" (Profile → Privacy) only while `GET /v1/me` carries `recognition_memory`, and say it has no effect while `applies` is `false`; turning it off erases (`PATCH /v1/me`), "Erase" calls `DELETE /v1/nutrition/recognition/memory`; mark a `personal` candidate as the user's own earlier choice and ignore any other unknown `match_basis` value. Old builds ignore the new keys. **Swift:** `RecognitionMemorySetting`, `RecognitionMemoryPatch`, `RecognitionMemoryRow`, `NutritionMatchBasis.personal`, `User.recognitionMemory`, `UserPatch.recognitionMemory`. |
| 2026-12-08 | **Privacy 2026-12-08 names meal photos, Sentry and RYFT Plus** (D389). No field, route or code changes. `GET /v1/config` → `privacy_policy_version` becomes `2026-12-08` with the merge, so every account is asked to consent again (`403 consent_required` on uploads until it does, as for every new version). It is the first entry of `mealPhotoAIPolicies`, with the direct Anthropic route: a `granted` for `meal_photo` with `policy_version` `2026-12-08` is no longer `422` while `MEAL_PHOTO_PROVIDER` is `anthropic`, and it still needs the account on `flags["nutrition.recognition"]`'s allow-list (`404` without a `code` otherwise; the list stays empty). It keeps naming RYFT Age, the profile body data and the analytics events of 2026-12-01. The server's model switch is `on` with a monthly ceiling of 10 USD and Haiku 5.5's token prices. **Docs only (the app's API_REQUESTS MR1, MR2):** the photo log's consent text in **Meal recognition → What the app does** names Anthropic (USA) and the direct API (D384), not Vertex AI `eu`, and the `503` list there names the provider connection instead of a `coach` service; **`market`** now spells out the server's list (two upper-case letters that CLDR names a country, and the markets the catalog prefers), and the app leaves `market` out when the user's region is numeric (`en_150`). **The app:** nothing new to decode; the crash-report switch (Profile → Privacy → Crash reports) is the app's own and sends nothing to this API. **Swift:** none. |
| 2026-12-07 | **[Hydration](#hydration) (D390, review amendments).** Adds `409 hydration_sync_reset` for pre-restore or ahead-of-head change cursors and `POST /v1/hydration/tags/{tag_id}/restore` against a tombstone revision. A setup retry on a tombstone returns `409 hydration_tag_deleted`. Tag `DELETE` now requires `?revision=N`, a pre-release change allowed because the section is still dark and has never been served. With enforcement on, a changed consent returns the existing `403 consent_required`. The admin merge refuses a hydration source in both dry runs and live runs. The error tables, JSON examples and Swift mirror cover the revised contract. |
| 2026-12-07 | **[Hydration](#hydration) (D390–D395, implementation, not served yet). Additive.** Registers the documented hydration routes and export, seeds the rollout at 0 %, and serves `hydration_tag_limit`, `hydration_conflict` and `revision_conflict` for their documented conflicts. |
| 2026-12-07 | **[Hydration](#hydration) (D390–D395, contract only, not served yet). Additive.** Adds account-owned sticker setup, drink logs with replay and revision checks, tombstone sync, daily and range totals, the versioned daily guide, and an account export. `GET /v1/config` gains `hydration.enabled`, seeded off by migration 0104. The contract covers the `/h/{tag_id}` universal link, the three planned `409` codes, the ten JSON shapes and their Swift mirrors. |
| 2026-12-07 | **[Hydration recovery](#hydration) (D396). Additive.** Database recovery resets old change-feed cursors. Recovered tag and log revisions can advance by more than 1. |
| 2026-12-07 | **[Hydration consent](#hydration) (D396). Additive.** With consent enforcement on or warn, hydration writes require a current grant to a policy that names hydration. The first is 2026-12-08. Refusals use the existing `403 consent_required`. |
| 2026-12-07 | **[Hydration log erasure](#hydration) (D396). Additive.** A log DELETE always returns `204` for saved or unknown IDs. An unknown ID receives a tombstone only with current or recorded eligibility and fewer than 1,000 tombstones created by unknown-ID deletes. |
| 2026-12-07 | **[Hydration retention](#hydration) (D396). Additive.** Tombstones are pruned after 90 days. A change cursor below the last pruned change returns the existing `409 hydration_sync_reset`. Initial revisions can be above 1 after pruning. |
| 2026-12-07 | **Meal photo withdrawal, dispatch and usage (D2).** Draft GET uses the existing `404` when either required consent is missing. Revoked beta access yields the existing `403 invite_required` at dispatch and takes back the quota and reservation. A model without a verified bound or with missing token prices closes new requests with the existing `503` and `Retry-After: 60`. Admission reserves the verified bound against the monthly ceiling. The operator export includes account usage repaired from settled receipts by the API tick. Existing JSON shapes and Swift types apply. |
| 2026-12-07 | **Meal photo alpha scope and provider consent (D2, D384).** `nutrition.recognition` requires explicit membership in the enabled flag's allow-list. Admin writes with a nonzero percentage return `422`. New AI grants require the current privacy version to name the configured provider route. After a provider switch, an old grant yields `403 ai_consent_required` at the photo gate or `409 consent_changed` at dispatch. The app uses the existing consent screen and error handling. Existing JSON shapes and Swift types apply. |
| 2026-12-07 | **Meal photo eligibility at dispatch (D2).** The existing `404` without a `code` and `403 plus_required` can also occur after the upload, before the server sends the photo. The server refunds the daily photo count and releases the spend reservation. The JSON responses and Swift types are unchanged. |
| 2026-12-07 | **Meal photo spend reservations (D2).** The global ceiling includes in-flight calls and refuses a request if its estimated cost will not fit. The existing `429 recognition_quota` JSON response, `Retry-After`, and Swift `APIErrorCode.recognitionQuota` still apply. |
| 2026-12-07 | **Meal photo admission and accounting (D2).** All `User` responses include `ai_consents`. Busy upload slots use the existing `503` retry rule with `Retry-After: 2`. A busy draft store returns `503` with `Retry-After: 5` and keeps the billed attempt for timeout recovery. The existing Swift types cover these responses. |
| 2026-12-07 | **Meal recognition from a photo, served behind the flag (D2; D370–D374, D384, D385). Additive; no wire shape changes.** **The route changes (D384, the owner's decision of 2026-12-07):** the photo goes to Anthropic's API directly (Anthropic, USA), not through Vertex AI `eu` and not through a `coach` service; the api makes the call itself. What the app sends and receives is unchanged. Only the consent screen's "to whom" changes: it now names Anthropic (USA). **Now served:** `POST /v1/nutrition/recognition/image`, `GET`/`DELETE /v1/nutrition/recognition/{id}`, `POST /v1/nutrition/recognition/{id}/confirm`, and `POST /v1/me/ai-consent` for the purpose `meal_photo`. **`POST /v1/me/ai-consent` with the purpose `coach` (absent or `null` included) still answers `404` without a `code`**, because the coach purpose comes with C2 (D385). `GET /v1/me` → `ai_consents` is now an object with the `meal_photo` key only (keys are open); `ai_consent` and `ai_consent_revision` stay `null`. The flag `nutrition.recognition` is seeded enabled at 0 % with an empty allow-list (alpha testers only). The server's model switch ships `off` and its monthly ceiling at 0. `model.NamesMealPhotoAI` is empty, so every `granted` for `meal_photo` is `422` until the privacy version that names this route is published. **New codes in the Errors tables and `APIErrorCode`:** `aiConsentRequired`, `recognitionQuota`, `imageUnsupported`, `recognitionNotOpen`. **New operator route:** `GET /v1/admin/users/{id}/nutrition-recognition`, key only (D374's Art. 15 export). |
| 2026-12-07 | **Meal recognition from a photo, the contract (D370–D374; not served yet). Additive.** Docs and wire types only (package D1; the implementing change is D2): nothing is served, stored or called, no v1 field is renamed, removed or retyped. Alpha only, dark, behind a flag that is not seeded yet. **New routes (not served yet):** [`POST /v1/nutrition/recognition/image`](#meal-recognition-from-a-photo-d370d374-not-served-yet) (`NutritionRecognitionImagePost` → `201` `NutritionRecognitionDraft`; `200` for a replay of the `client_request_id`; synchronous), `GET /v1/nutrition/recognition/{id}` (`200` the account's draft in any state, tombstones included, else `404`), `POST /v1/nutrition/recognition/{id}/confirm` (`NutritionRecognitionConfirm` → `201` `NutritionMeal`, `200` for a replay, `409 recognition_not_open`), `DELETE /v1/nutrition/recognition/{id}` (`204` for any well-formed id, outside the beta gate and every flag and consent). **New shapes:** `NutritionRecognitionImagePost` (`client_request_id`, `input_method` `photo_capture`/`photo_import`, `consumed_at`, `timezone`, `meal_type`, `language`, `market?`, **`ai_consent_revision`** (required, 1–64 characters: `ai_consents.meal_photo.revision` as read when the user took or chose the photo; missing or invalid is `422`), `image` as base64 text of a JPEG; the body is JSON, 5 MiB), `NutritionRecognitionDraft` (`id`, `state`, `failure_reason`, `input_method`, `consumed_at`, `timezone`, `meal_type`, `language`, `items`, `clarifications`, `generated_by`, `model`, `generated_at`, `created_at`, `expires_at`, `meal_id`), `NutritionRecognitionItem` (`id`, `label`, `kind`, `quantity?`, `unit?`, `assumptions`, `alternatives`, `recognition_confidence`, `portion_confidence`, `candidates`), `NutritionRecognitionCandidate` (`food_id`, `name`, `brand`, `match_confidence`, `match_basis`, `proposed_portion?`), `NutritionRecognitionConfirm` (`items`, `consumed_at?`, `timezone?`, `meal_type?`, `name?`, `notes?`) and `NutritionRecognitionConfirmItem` (`draft_item_id?`, `food_id`, `quantity`, `unit`, `portion_id?`, `language?`). **New fields:** `User.ai_consents` (`{string: AIConsentPurposeState}?`: per purpose `choice?`, `policy_version?`, `decided_at?`, `revision`; always present from D2 on, **`null` from every server before it, so from every server today**; the keys are open), `AIConsentPost.purpose` (optional, a closed request enum `coach`/`meal_photo`; absent or `null` is `coach`; anything else `422`, a non-string and a `declined` too: the server reads the key as raw JSON, so it is never a `400`; a `declined` with an unknown purpose is `422`, not `204`). `User.ai_consent` and `User.ai_consent_revision` keep meaning the coach, unchanged. **New open values:** the draft's `state` (`ready`, `no_food`, `failed`, `expired`, `confirmed`, `discarded`), `failure_reason` (`unclear`, `invalid_answer`, `timeout`, `provider_error`), `generated_by` (`ai`), an item's `kind` (`food`, `drink`), `unit` (`g`, `ml`, `l`, `glass`, `cup`, `piece`, `slice`, `tbsp`, `tsp`, `bowl`, `plate`, `portion`), `recognition_confidence` and `portion_confidence` and a candidate's `match_confidence` (`low`, `medium`, `high`), `match_basis` (`name`, `alias`, `language`, `market`, `favorite`, `recent`), and the keys and `choice` of `ai_consents`. **New codes (literal `APIError` bodies in Errors → Meal recognition; their table rows and `APIErrorCode` cases come with D2):** `403 ai_consent_required` (the AI consent for `meal_photo` is not a `granted` to a version that names it; **not** `consent_required`, which stays the health-data consent), `429 recognition_quota` (with `Retry-After`: 20 photos per account and local day, and the global ceiling; counted when a request leaves for the model, whatever the answer, a draft not stored because of a withdrawal meanwhile included; not a refused request, a replay or a `503`; **a daily cap of 20 on `422 image_unsupported` answers** ends in this `429` too), `422 image_unsupported`, `409 recognition_not_open`. **Not a new code, new on this route (Codex r1 on #334, H2):** `409 consent_changed` (D319's code, which every build knows) answers `POST …/image` when the request's `ai_consent_revision` is not the account's current `ai_consents.meal_photo.revision` (check 11a, after the replay check, again at the admission and at dispatch): nothing is sent or counted; every `meal_photo` choice and every grant or withdrawal of the health-data consent replace that revision (the choice stays), so a resend from before either can never be admitted again, after the 7-day clean-up too. **The app never sends a `client_request_id` again after any `403` or `409` from this route**, `403 app_attest_required` excepted (below): after a new grant it reads `GET /v1/me` and the user takes or chooses the photo again (a new `client_request_id`, the new revision). **The flag:** `nutrition.recognition` (D2's migration seeds it: enabled, 0 %, an empty allow-list; alpha cohort only) gates `POST …/image` (with the diary gate) and a `granted` for `meal_photo`; not `GET`, `confirm`, `DELETE` or a `declined`. Feature key `nutrition.photo` in `plus.features` (already listed, D362). **Behaviour:** the gates of `POST …/image` run in a fixed order and the **body is read only after the first seven** (gates 1–7: bearer and App Attest, beta gate, flag and diary gate, age 19+, Plus by the feature map, health-data consent, AI consent for `meal_photo`; then `413`, `400`, `422` for the fields, a replay `200`, a stale `ai_consent_revision` `409 consent_changed`, the quota `429`, the image `422`; the gate table in Nutrition), so a dark feature does not decode a photo for an account that may not send one (the owner's call to reverse, D370); **a gate refusal drains the body** (up to 5 MiB, unparsed) before it answers, so the app sees the status and not a reset connection. **Gate 6 is the health-data consent to the privacy version in force whatever `CONSENT_ENFORCE` says** (`off`, `warn` and `on`: COACH.md's G7 rule, not the meal writes' rule; Codex r1 on #334, H1). **A replay is recognised before the quota and the image** (`200`, nothing decoded, sent or counted), and **a request with a stale `ai_consent_revision` is `409 consent_changed` after the replay check** (new check 11a). **The admission:** D2 writes an admission row (unique on the account and `client_request_id`) with the quota count before the request leaves, **under the account's consent lock (the one every grant and withdrawal of either consent takes) and only while both grants are current; the gateway checks both again at dispatch, so a withdrawal that commits before the send sends nothing**. The row also holds `claimed_at` (the dispatch claim), the draft's `id`, the request's five echoes (cleared once the draft is stored, and 24 hours after the admission in any case) and the two grant revisions; **once the claim is committed no failure rolls anything back** (only the final check's own refusal, which knows nothing left) (every failure is a counted `failed` draft, never a `503`, so a resend never uploads twice), and gate 6 refuses when no privacy version is in force at all (a crash-recovered `failed` `timeout` draft is built from the row alone, with the first request's `id` and echoes, never a replay's fields). **One rule for every `503` on this route (Codex r1 on #334, M5):** after any `503` the app sends the same request again after `Retry-After`, as long as that resend starts within 45 s of the first send, then stops and says "not available right now"; the server sets `Retry-After: 5` for an in-flight replay, at most 10 for a busy decode slot or an unreachable coach (the route's budget is at most 35 s) and **at least 60** for a closed gateway switch, so the app stops at once there; a connection still open 45 s after the first send is abandoned and not resent. **Codex r2 on #334:** the dispatch takes a **durable, single-use claim** (`claimed_at`, committed before any byte of the photo leaves; the dispatch names its admission by the draft `id`, new for every admission; a dispatch that finds the row claimed stops there), then a final check under the account's lock writes the request before a send deadline (the route's budget minus the model timeout), the count is taken back only by the transaction that deletes the row, so an aborted transaction after the provider received the photo can never lead to a second upload; **the claim and the final check re-check `flags["nutrition.recognition"]` and the diary gate** (a gate closed after the admission is `404` without a `code`, nothing sent or counted); **the admission row has deadlines of its own** (echoes cleared 24 hours after the admission, a row without a draft deleted after 7 days, the operator export through the same filter, a replay after 24 hours an `expired` tombstone); **`403 app_attest_required` is the one `403` the app sends again**: once, after the token's renewal, with the same body, `client_request_id` and `ai_consent_revision`, while that resend starts within 45 s of the first send. **The draft is stored only while it is still allowed:** under the account's lock, and only while the admission row and both admitting grants (the `meal_photo` AI grant and the health-data grant) are still current; a withdrawal during the call stores nothing, the call still counts, and the answer is `403 ai_consent_required` (or `403 consent_required`). A missing or all-zero `client_request_id` is `422`. **The photo is never stored** (D371): JSON in, decoded in memory, scaled to a long edge of 1568 px, sent once to Claude Haiku 5.5 on Vertex AI's `eu` endpoint by the `coach` service, gone with the response; **the app sends upright pixels, metadata removed, 1568 px on the long edge**; limits: a JPEG of at most 3 MiB, each edge at least 256 px, the long edge at most 2048 px, at most 4,194,304 pixels (header read before the pixels; at most 2 decodes per instance at once, else `503` with `Retry-After`); `image` is plain text on the server until the image check, so bad base64 is `422 image_unsupported`, not `400`, and **`422 image_unsupported` has a daily cap of its own** (20 per account and local day, then `429 recognition_quota`). `language` is a BCP 47 tag of a language the catalog serves (`de`, `en` today) without private-use subtags or extensions, normalised by the server, and `market` an ISO 3166-1 alpha-2 code from the server's list; anything else is `422`. **Every model text is NFKC-normalised and a control, zero-width or direction-changing character makes the answer `failed` `invalid_answer`; the app shows every draft text as plain text with data detectors off.** **No nutrient in any model text (Codex r1 on #334, M6):** a `label`, assumption, alternative or clarification that holds an energy word, a nutrient word (`de`/`en`) next to a mass, or a `BE`/`KE` amount fails the whole answer as `failed` `invalid_answer` ("ein Glas, etwa 150 ml" is kept, "etwa 95 kcal" is refused). A timeout or a refused answer is a `failed` draft (`201`), never a silent retry; `503` with `Retry-After` only before anything left. A draft lives 24 hours; **a tombstone (`expired`, `confirmed`, `discarded`) lives 7 days and keeps only `id`, `state`, `created_at`, `expires_at` and `meal_id`: `items` and `clarifications` are `[]` and `input_method`, `consumed_at`, `timezone`, `meal_type`, `language`, `generated_by`, `model`, `generated_at` and `failure_reason` are `null`** (the first five are therefore nullable in the draft, always non-null on `ready`, `no_food` and `failed`). A confirm saves the meal with the draft's `input_method` and **the draft's `id` as the meal's `client_request_id`**, recomputed from the catalog, through the gates of `POST /v1/nutrition/meals` only, **in one transaction under the account's lock** (ownership, `ready`, `expires_at` later than now, the health-data consent, the meal insert, the `confirmed` tombstone; Codex r1 on #334, H3): a discard that committed first is `409 recognition_not_open`, a withdrawal that committed first is `404`, and after a confirm that committed first the meal stays (a later `DELETE` is `204` on the tombstone, a later withdrawal deletes the tombstone, not the meal). A withdrawal of the AI consent for `meal_photo` or of the health-data consent deletes every draft; an account merge keeps the target's choice per purpose and drops the source's choices and drafts. Drinks have an explicit `kind` and take only `ml`, `l`, `glass` or `cup`; recognition may miss peripheral items and the user adds them. No nutrient value appears in a draft outside `proposed_portion`. The route has a time budget of its own, longer than the 15 s of the others; the app waits up to 45 s. **Old builds** ignore `ai_consents` and never call the routes; an unknown `code` decodes as no code. **The app (to do, when the flag is on for the account):** decode `User.aiConsents` as optional and `null` as "no per-purpose state"; ask the AI consent for `meal_photo` the first time the photo log opens, on its own screen with two equal buttons, never bundled with the coach's; send one upright 1568 px JPEG per `client_request_id` with the `ai_consent_revision` read when the photo was taken or chosen; after any `403` or `409` never send that `client_request_id` again (read `GET /v1/me`, the user takes or chooses the photo again), except after `403 app_attest_required`: renew the token and send the same request once more while that resend starts within 45 s of the first send; after any `503` resend the same request after `Retry-After` only while the resend starts within 45 s of the first send, and abandon (not resend) a connection still open at 45 s; show the review as an AI suggestion with the three confidences as marks, clarifications as hints and the user's edits (remove, add by search, change amounts); confirm once with the list as the user left it; on `failed` offer "try again" as a **new** `client_request_id`; on `429 recognition_quota` offer search; show Profile → Privacy for each purpose whose choice is not `null`. **Privacy (not in this change):** a new processor and data flow for the photo (Vertex AI, the photo not kept, drafts 24 hours): **the privacy version that names it must be published, and added to `model.NamesMealPhotoAI`, before any `granted` for `meal_photo` is accepted**; the lawyer confirms a consent per purpose as the basis (brief section 7). **Open:** whether a fuel day built from unedited photo amounts is `measured` or `estimated` (the scoring-scientist; a wire marker on meals comes with that decision, `draft_item_id` gives the server what it needs). The app's export does not list drafts (D374); the operator's access export is captured when the operator runs it and lists what exists then, holding nothing back from expiry, withdrawal, discard or deletion (D374; Codex r1 on #334, M7). **Swift** (`NutritionRecognitionDraft.inputMethod`, `.consumedAt`, `.timezone`, `.mealType` and `.language` are optionals: `nil` on a tombstone): `NutritionRecognitionDraft`, `NutritionRecognitionItem`, `NutritionRecognitionCandidate`, `NutritionRecognitionImagePost` (with `aiConsentRevision: String`, required), `NutritionRecognitionConfirm`, `NutritionRecognitionConfirmItem`, `FoodPortionSelection`, `NutritionRecognitionInputMethod` and `AIConsentPurpose` (closed), the open sets `NutritionRecognitionState`, `NutritionRecognitionFailureReason`, `NutritionRecognitionGeneratedBy`, `NutritionItemKind`, `NutritionRecognitionUnit`, `NutritionRecognitionConfidence`, `NutritionMatchBasis`, `AIConsentPurposeState` (Go: `model.AIConsentPurposeState`), and the optional `User.aiConsents` and `AIConsentPost.purpose`. **Go:** the wire types `model.NutritionRecognitionImagePost`, `NutritionRecognitionDraft`, `NutritionRecognitionItem`, `NutritionRecognitionCandidate`, `NutritionRecognitionConfirm`, `NutritionRecognitionConfirmItem`, `AIConsentPurposeState`, the fields `User.AIConsents` and `AIConsentPost.Purpose` (`json.RawMessage`, `omitempty`, like `Revision`) and the helper `AIConsentPost.PurposeOrDefault` (`NutritionRecognitionImagePost.Image` is a `string`, `AIConsentRevision` a required `string`, and the draft's five echoes are pointers; types only, in `contractTypes`, with schema snapshots). |
| 2026-12-07 | **Conditional goal-profile writes (D381, CB12).** Additive. `GoalProfile` gains `version` and `GET` and successful `PUT` with a profile send a matching `ETag`. Old builds may ignore `version` and keep writing without headers. Send `If-Match` with the last `version`, or `If-None-Match: *` to create after a `null` GET. Handle `412 precondition_failed` by reloading the editor from `current` when present and asking before resending. Conflicts omit `current` and `ETag` when the flag and consent after the write decision do not allow reading the profile or cannot be checked. Swift adds `APIErrorCode.preconditionFailed`. |
| 2026-12-04 | **The coach notes are kept 90 days (the owner's decision of 2026-12-04; D366, D367; not served yet).** Additive, docs only; no field, route, code or Swift change. A `CoachNote` is kept **90 days, not 400**: `day` older than today − 89 is deleted, and one `GET /v1/coach/notes` with `from` = today − 89 and `to` = today returns everything stored. The route's general range limit stays 400 days (a longer range simply returns less); the decision log (`GET /v1/coach/decisions`) keeps its 400 days. The AI-consent screen names 90 days for the notes. Also decided as proposed: no note on a `paused` day (`stance_paused`), and a `declined` AI choice is stored so the app does not ask again. |
| 2026-12-04 | **RYFT Plus, Codex r2 on #323 and the owner's decision of 2026-12-04 (D362, D365, D377, D378; not served yet).** Additive; no field, route or code changes. **Behaviour:** (1) `DELETE /v1/me` erases everything Plus holds for the account (its purchases, the unbound ones whose transactions carry its token, its token on other accounts' transactions, tokens, grants, links, renewal facts, notification rows) and keeps **nothing** in their place: no hash, no tombstone. A later account is treated as for any purchase (D365 rule 1): a transaction carrying its own token binds to it; one carrying only the deleted account's token answers `409 plus_unlinked`, and support links it (as before r1). A purchase write that committed before the deletion locked the account's token is erased with it; a later one stores a record without an account whose token names nobody, as does every notification Apple sends afterwards for a subscription not cancelled (purged 60 days after it became unbound). (2) Support's link (`POST /v1/admin/users/{id}/plus/link`) checks owners by the app's own rule relative to Apple's answer: the latest later purchased period carrying a live account's token names the owner even when a still later period carries none (`409 plus_other_account`, no write to Apple), and the finish applies the same rule again. (3) `POST /v1/me/plus/transactions`, step 4: only Apple's explicit transaction-not-found answers (`4040005`, `4040010`) give `409 plus_purchase_not_found`; any other `404` from Apple is `503`, nothing recorded. (4) The daily reconcile counts Apple's answer only for the period it covers or an older one: a stale answer leaves a newer ended period in the reconcile. **The app:** nothing new; `plus_unlinked` after a deleted account is the documented restore case. **Swift:** none. |
| 2026-12-04 | **RYFT Plus, Codex r1 on #323 and the owner's decisions of 2026-12-04 (D362, D363, D365, D377, D378; not served yet).** Additive. **New code `409 plus_purchase_not_found`** (`POST /v1/me/plus/transactions` only, step 4 of the order of answers): the server asked Apple (Get All Subscription Statuses) and Apple knows no such subscription; nothing unlocks, nothing is bound, the facts stay unconfirmed. It joins the code table, the `409` row of the status table, the literal error bodies (`request_id` `00000000-0000-7000-8000-000000000411`), the route's status table and `APIErrorCode`; the Go constant is `model.CodePlusPurchaseNotFound`. **Old builds** read the unknown code as `code: nil` (lenient `APIErrorBody`, `rawCode` kept) and branch on `409`: a conflict not to resend unchanged. **The app:** `finish()` the transaction after `200` and any of the three `409`s (it was "either `409`"); on `plus_purchase_not_found` say that Plus could not be confirmed with the App Store and offer "Restore purchases" (`AppStore.sync()`, then send every verified `Transaction.currentEntitlements` entry); no automatic retry. **Behaviour changes, no shape changes:** (1) `DELETE /v1/me` erases the account link and every raw purchase identifier (amended by Codex r2, the row above: nothing is kept in their place, and a later account binds as for any purchase). (2) Support's link: the owner check also reads the latest stored verified transaction of the purchase (`409 plus_other_account`, audited, no write to Apple), and the bind's database transaction checks it again (a token stored meanwhile: the link fails, audited, `502`). (3) `admin_audit` holds no transaction, original transaction or order ID, only the actor, the action, the outcome and the number of purchases. (4) Renewal info counts for the current period only when signed at or after that period's `purchaseDate`; earlier renewal info is ignored for the new period, which counts as renewing until newer renewal info arrives, so a fresh paid period activates (`will_renew: true`, `in_grace: false`) despite an earlier billing failure. (5) The daily reconcile keeps a bound subscription after its period (or billing grace) ended until Apple answered successfully after that end, so a missed `DID_RENEW` is recovered. (6) The signature segment of an Apple JWS must decode to exactly 64 bytes, else `422` (`signature`; the notification route: `400`). **Swift:** `APIErrorCode.plusPurchaseNotFound` (`"plus_purchase_not_found"`); no other type changes. |
| 2026-12-03 | **The coach note, the AI consent, the model gateway (contract)** (D366–D369; RFT-169, package C1; platform PR `docs: the coach note, the AI consent and the model gateway (RFT-169)`, branch `docs/coach-note-contract`; app `API_REQUESTS.md` → Coach brief, CB1–CB6). Additive; docs and wire types only, so the app can build the note, the AI consent and the Why sheet's gaps before the server has them: no v1 field renamed, removed or retyped. **New fields:** `CoachBrief.plus` (`CoachPlus?`: `note_state`, `unavailable_reason`, `note`; always present, `null` while `coach.enabled` is off and from every server before C2; the only field of the brief that depends on RYFT Plus, D366; the decision log stores briefs with `plus` `null`), `CoachReason.source` (string?, open: `wearable` or `checkin` for `recovery_*`, `null` otherwise; D369, CB3), `User.ai_consent` (`AIConsent?`: `choice`, `policy_version`, `decided_at`; always present, `null` = never asked; D367). **New shapes:** `CoachPlus`, `CoachNote` (`id`, `day`, `kind`, `language`, `stance`, `segments`, `generated_by`, `model`, `written_at`), `CoachNoteSegment` (`text` or `ref`, with `value` and `unit` for a `ref`: the model places references, RYFT's numbers fill them, a text segment never holds a digit), `CoachNotePost` (`language`), `AIConsent`, `AIConsentPost` (`choice`, `policy_version`, `app_version`). **New routes (not served yet):** [`POST /v1/coach/note`](#post-v1coachnote--write-todays-note) (today's note on request; `202 CoachPlus` when work is queued, `200` for every other state, `403 plus_required` without Plus, `404` without a `code` while `coach.enabled` is off), `GET /v1/coach/notes?from&to` (`[CoachNote]`, the export; whatever the flag, outside the beta gate, a range of up to 400 days), `POST /v1/me/ai-consent` (`204`; `granted` or `declined` through one route with one body; a `granted` needs `coach.enabled`, an age of at least 19, the privacy version in force and a version that names the coach, else `404` without a `code` or `422`; a `declined` is always accepted and, after a `granted`, is the withdrawal: calls stop and the notes and pending work are deleted; a `granted` whose screen was read before another choice was accepted is `409 consent_changed`, D319's rule, by the revision (below), so a slow grant never undoes a withdrawal; a grant counts per feature, only while its version names that feature). `POST /v1/coach/note` also needs `today.recommendation` (`404` without a `code`), and before today's morning input it answers `200` `none`. `pending` falls back to `none` when the work fails or after 10 minutes. **New open values:** `plus.note_state` (`ready`, `pending`, `none`, `outdated`, `discarded`, `unavailable`), `plus.unavailable_reason` (`age`, `plus_required`, `consent_required`, `ai_consent_required`, `stance_paused`, `budget`, `off`), `CoachNote.kind` (`daily`), `generated_by` (`ai`; `ryft` reserved), `CoachNoteSegment.unit` (the brief's units plus `strain`, `kcal`, `g`, `days`, `min`). **Served only while current:** a note is served in a brief only while its `stance` equals the brief's and every reference into the brief still resolves to its stored value, else `outdated` and no text. **The flag:** `coach.enabled` (seeded since migration 0014; enabled, 0 %, an empty allow-list) gates every model call, `plus`, `POST /v1/coach/note` and a `granted`, not the exports and not a `declined`. `POST /v1/me/consent`'s withdrawal also deletes the coach's notes (the AI choice stays). **The app's brief gaps (D369):** CB1 `usual` for `recovery_*` = the median of the recovery the user saw over the 28 days before `day` (whole number, `score`; `null` with fewer than 7 days or a short wearable baseline), served from C2; CB2 `usual` stays `null` by design for `fuel_low`, `underfueled_yesterday` and `availability_*`; CB3 `reasons[].source`, served from C2 (`short_history` is a quality, not a source); CB4 the usual as a band: not now (revisit with the weekly review); CB5 no new field (`fuel` non-null, no `consent` in `setup.missing`: generic "not enough complete food days" copy, never "no food logged", amended below); CB6 confirmed: `recover.*` are in `User.tz`, shown as given. **Behaviour:** none; the new fields are served `null` (`plus`, `source`, `ai_consent`) and the routes answer `404` without a `code` until the coach service (C2); the recovery's `usual` stays `null` until then, so the brief's examples show `plus`, `source` and the recovery's `usual` as `null` and the C2 values are in a separate `model.CoachReason` example. **Old builds** ignore the new keys and never call the routes. **The app (C4):** decode `plus` and `ai_consent` as optional; show the note block only while `flags["coach.enabled"]` is `true` and `plus` is not `null`; label every `ai` note as written by AI; show no text for `pending`, `outdated`, `discarded` or `unavailable`; after a `202` read the brief again a few times, never block; offer the AI consent only for `ai_consent_required`, as two buttons of equal weight with none preselected, and show the AI choice in Profile → Privacy whenever `User.ai_consent` is not `null`, whatever the flag or Plus (a withdrawal must always be possible); say in the Plus introduction that the note needs a separate AI choice; show the Plus introduction for `plus_required` only while `flags["plus.enabled"]` says so; format `value` in `unit` as the brief's numbers, never compute one. **Privacy (not in this change):** the coach sends the user's training, recovery and fuel data to a model on Vertex AI (Europe); **the privacy version that names it (route, data, notes, retention) must be published, and added to `model.NamesCoachAI` in the same PR, before any `granted` is accepted**; the notes are health data, kept 90 days (decided by the owner 2026-12-04, D366; it read 400 until then), deleted with either withdrawal and the account. **Errors:** no new `code` (`plus_required` is D362's, its constant comes with the Plus implementation). **Swift:** `CoachPlus`, `CoachNote`, `CoachNoteSegment`, `CoachNotePost`, `AIConsent`, `AIConsentPost`, `AIConsentChoice` and `CoachNoteLanguage` (closed), the open sets `CoachNoteState`, `CoachNoteUnavailableReason`, `CoachNoteKind`, `CoachNoteGeneratedBy`, `CoachNoteUnit`, `CoachReasonSource`, `AIConsentState`, and the optional `CoachBrief.plus`, `CoachReason.source`, `User.aiConsent`. **Go:** the wire types `model.CoachPlus`, `CoachNote`, `CoachNoteSegment`, `CoachNotePost`, `AIConsent`, `AIConsentPost` and the fields `CoachBrief.Plus`, `CoachReason.Source`, `User.AIConsent` (types only, in `contractTypes`, with schema snapshots). (Amended by Codex r1 on #330 before anything was served: **the AI choice's revision**, `User.ai_consent_revision` (string?, opaque, exists before the first choice, replaced by every accepted choice) and `AIConsentPost.revision` (required for a `granted`, `422` without it; compared at the write, `409 consent_changed` when another choice came first; ignored for a `declined`, which stays unconditional), so a delayed or replayed `granted` never undoes a `declined`; **the feature map** decides the note in the route, the brief and the gateway alike (`coach.note` absent: not offered, `plus` `null` and `404`; `false`: free; `true`: Plus), `plus.enabled` stays the purchase surface's flag; **freshness** binds a note to a fingerprint of the brief it was written from (deficit, reason, signals, class, guardrails, the reasons' numbers and units; not `as_of`), so a new signal makes it `outdated` even when its cited numbers did not move; **the ready example** says the intake *averaged* a value over `fuel_low.days` (the averaging window, not a count of days below the plan) and cites `fuel_low.value`; **CB5**: generic copy whenever the pillar is missing for the logs, never "no food logged" (a `null` `yesterday.energy_kcal` can be a day with meals none of which has an energy value); the notes' 400 days are marked as waiting on the owner (decided: 90 days, the owner, 2026-12-04). Server side, in `docs/COACH.md`: every model request authorized under the account's lock against the live pending record and both grants, an allow-listed model input without anything a status decided, the claim lexicon on the rendered note. **Swift:** `User.aiConsentRevision`, `AIConsentPost.revision`.) (Amended by Codex r2 on #330 before anything was served: **`AIConsentPost.revision` is optional and any JSON value on the wire**; only a `granted` needs it, as a string of 1–64 characters (else `422`); a `declined` without the key (the Swift mirror omits `nil`), with `null`, a number or any length is `204`; the Go type decodes it as raw JSON and the schema no longer requires it; **the new open `plus.unavailable_reason` `recent_pause`**: no model is called on a day whose plan is protective or after a day of the last three that a status paused or a protective plan covered, because the brief's fuel numbers still carry that day (show nothing; it clears on its own on the fourth day); **the feature map's absent key** closes `POST /v1/coach/note` only, and `GET /v1/coach/notes` keeps exporting retained notes; **the ready example** says "across the ⟨3 days⟩ you logged in full" (`fuel_low.days` counts the qualifying days, not a span). Server side, in `docs/COACH.md`: the dispatch message carries the pending record's id, the claim lexicon's below-plan wording needs a negative balance. **Swift:** `CoachNoteUnavailableReason.recentPause`.) |
| 2026-12-03 | **Coach A3 (RFT-170, D379–D380).** The daily brief serves the fuel signals, guardrails and plan variants. The Nutrition briefing serves the same variant behind the flag. The decision log export is served regardless of the flag, with writes gated by naming consent. The morning brief body and the guardrail category are served behind `today.recommendation`. Guardrail `since` looks back 14 days including the brief day. The internal `scored` event carries the optional `due: end_of_day` marker. `COACH_GUARDRAIL` is delivered now or never (`apns-expiration: 0`), like the alerts that carry a value (D327), so APNs does not queue a notification whose category alone says something about the day. (Amended by Codex r2 on #324: `PATCH /v1/me` answers `422` "tz must be an IANA time zone name" for `tz` `Local`, which Go's zone loader accepted and PostgreSQL refuses; the app sends IANA names, so nothing it sends changes. No shape change. **Swift:** none.) |
| 2026-12-03 | **The coach's daily brief, served from existing fields (A2)** (D376; RFT-170, RFT-204; platform PR `coach: the daily brief from existing fields (RFT-170)`, branch `feat/coach-brief-read`). **Behaviour:** `GET /v1/coach/brief[?day=]` answers behind `flags["today.recommendation"]` (allow-list only until the January privacy version, D358): the checks as documented (`400`, `422`, then `404` without a `code` while the flag is off, `503` with `Retry-After: 5` on a failed stored read). Computed on read; no stored score moves, no scoring-model version, no rescore, no migration. **No shape change:** no field added, renamed, removed or retyped; every field present. **Until A3** the brief carries no fuel signal: `train.shift` and `reasons` never hold `fuel_low` or `availability_*`, the stance is never `recover`, `guardrails` is `[]`, `levers` never `eat_to_plan`, `fuel.deficit` is the frozen plan's (`active`, `paused` or `none`, never `loosened`; `deficit_signals` `[]`), `session_class_source` is `session`, `race` or `none` (never `target`), and `yesterday.stance` is `null` and `effect` `[]` (no decision row exists). So Jonas's example (2) is served as `hold` 7.7–11.7 and the guardrail example (5) as `hold` 9.8–13.8 until A3; the other examples differ only in their A3 fields. `confidence.fuel` is `measured` with 2 credible, complete intake days of the last 3 (D359). The fuel block, the food log and `yesterday`'s energy fields need the Nutrition consent check (E17, E17b); `sex` is not read (D375). **The app:** nothing new; decode as the contract says, offer the brief while the flag is `true`. (Amended by Codex r1 on #321: `CoachFuel.deficit_reason` gains the open value `unknown`, additive; the brief projects a reason for a saved plan from before D344 with `deficit_suspended` `true` and none saved, in the plan's order: `availability` when the saved `availability.state` is set and not `GREEN`, else `race_window` when `session_class` is `RACE` or `TAPER_CARB_LOAD`, else `unknown`, so `deficit_reason` stays non-null exactly when `deficit` is `paused` or `loosened`; `GET /v1/coaching/daily-briefing` is unchanged and can still serve `null`; an old build decodes `unknown` as an unknown reason and shows a pause without a named cause. Behaviour fixes that change no shape: a failed read logs only an operation name and an SQLSTATE or error class, the morning input (scores and check-ins) is read from one snapshot, and a day whose plan and the previous day's are both frozen is served from the saved rows without the live calculation. **Swift:** `CoachDeficitReason.unknown`.) |
| 2026-12-03 | **RYFT Plus, the contract (D362–D365, RFT-144; not served yet).** Additive. `User.plus` (`Plus`: `active`, `source`, `product`, `expires_at`, `will_renew`, `in_grace`, `environment`; always present from the implementing server on, `active: false` for every account today). `RemoteConfig.plus` (`PlusConfig`: `product_ids`, `subscription_group_id`, `features`, the feature map with `coach.note`, `coach.weekly_review`, `coach.proposals`, `coach.ask`, `nutrition.photo`). `GET /v1/me/plus/token` (the app account token for StoreKit, D365), `POST /v1/me/plus/transactions` (a signed transaction and optionally its signed renewal info, verified on the standard library, D363; the owner of a purchase by its token, D365), `POST /v1/webhooks/app-store` (App Store Server Notifications V2; Apple calls it, no bearer). The codes `403 plus_required`, `409 plus_other_account` and `409 plus_unlinked` (they join the Errors tables and `APIErrorCode` with the implementing PR; their bodies are literal blocks under Errors → RYFT Plus). Admin: `POST /v1/admin/users/{id}/plus` (grant), `POST /v1/admin/users/{id}/plus/revoke`, `GET /v1/admin/users/{id}/plus`, `POST /v1/admin/users/{id}/plus/purchases/{original_transaction_id}/unbind`, `POST /v1/admin/users/{id}/plus/link` (support links an unlinked purchase by the buyer's Apple order ID). The flag `plus.enabled` (enabled, 0 %, an empty allow-list) gates the purchase surface and the two purchase routes, not `plus` itself; its allow-list is also the cohort whose sandbox purchases count (D364). A purchase without a live account's token and bound to none unlocks nothing from a submission (`409 plus_unlinked`); a purchase without an Apple-confirmed fact, bought more than 24 hours earlier, counts only after Apple confirms its state (`503` until then; a resend does not confirm it); the order of the route's answers is fixed (verify, unlocks-nothing `200`, the two `409`s, `503`, `200`). Apple's renewal info has no bundle ID and is tied to its transaction by environment and original transaction ID. Nothing raw from Apple or the app is stored. No field outside `plus` depends on the entitlement; nothing is deleted when Plus ends. No price, currency or product name anywhere. Every Plus shape has a literal `json` example. (Amended by Codex r1 on #317 before anything was served.) (Amended by Codex r2 on #317: Apple's confirmation is per period, so a notification about an older renewal never confirms a later one; an expiry seen only in an unconfirmed transaction is provisional and asks Apple, `503` while Apple cannot be asked, active when Apple reports billing grace; support's link checks Apple's current token as well as RYFT's binding (`409 plus_other_account`, no write to Apple), records a pending link before Set App Account Token, and resumes it on the same request after a `502`; `AdminPlus.links`.) **The app (B3):** decode both `plus` fields as optional; buy with the token; send every verified Plus transaction with its renewal info; finish after `200` and either `409` only; unlock only on `plus.active`. **Swift:** `Plus`, `PlusSource`, `PlusEnvironment`, `PlusConfig`, `PlusToken`, `PlusTransactionPost`, `User.plus`, `RemoteConfig.plus`; `APIErrorBody` decodes `code` leniently (`rawCode` keeps an unknown one). |
| 2026-12-03 | **The coach's daily brief (contract)** (D358–D361; RFT-170, package A1 of the coach build; platform PR `docs: the daily brief (contract)`, branch `docs/coach-brief-contract`; no `API_REQUESTS.md` entry, the owner's build brief of 2026-12-03). Additive; docs and wire types only, so the app can build the card, the Why sheet and the notifications before the server has them: no v1 field renamed, removed or retyped. **New routes:** [`GET /v1/coach/brief[?day=]`](#coach--the-daily-brief-d358d361-served-behind-the-flag) → `CoachBrief`, behind `flags["today.recommendation"]` (the strain target's flag, 0 %; `404` without a `code` while off or on an older server: hide the card), the beta gate, no consent gate on the read, but **the fuel pillar only under the Nutrition pilot's consent check** (without it `fuel` `null`, `setup.missing` `consent`, D331's range with the load shift only) and **no fuel signal without 2 credible, complete intake days of the last 3** (the plan's availability alone never makes `recover`, a guardrail or a shift; the availability the brief acts on is computed from complete intake days only), the same consent check also withholding what the decision log projects into `yesterday` (stance, the stored range, intake); **its own route** (it joins scoring, nutrition, the status and later the decision log, is per account and day, has its own lifecycle), `GET /v1/coaching/daily-briefing` is unchanged; `day` from today − 13 to today (`400` not a date, `422` outside), absent: today once it has a morning input, else yesterday's with `stale: true`; **computed on read**: no stored score moves, no scoring-model version, no rescore. `GET /v1/coach/decisions?from&to` → `[CoachDecision]` (the decision log's history and export, served from A3; whatever the flag, **outside the beta gate** like `GET /v1/me/status`, range at most 400 days, `422` for `from > to`, `[]` when none). **Shape (`CoachBrief`):** `day`, `as_of`, `stale`, `setup` (`state` `ready`/`incomplete`/`not_started`, `missing`), `stance` (`build`/`hold`/`ease`/`recover`/`paused`), `train` (`strain_target` `{min, max}?` = D331's range after the brief's shifts, `shift`), `fuel` (`CoachFuel?`: the plan's four targets, `deficit` `active`/`loosened`/`paused`/`none`, `deficit_reason` (set exactly when `deficit` is `paused` or `loosened`), `deficit_signals`, `session_class` and `session_class_source` `session`/`race`/`target`/`none`, `delta` against yesterday's plan), `recover` (`CoachRecover?`: bedtime window, wake, `need_min`), `reasons` (`CoachReason`: `code`, `pillar`, `value`, `usual`, `unit`, `days`, `quality`), `confidence` (`overall` and the three pillars), `calibration` (`CoachCalibration?`), `guardrails` (`CoachGuardrail`: `code`, `since`, `changed`, `clears_when`), `yesterday` (`CoachYesterday?`), `levers` (`CoachStep`, at most two, behaviours only). **The deficit and the class from the target** (the owner's rule of 2026-12-03, D360): the deficit of a fat-loss plan moves only when signals coincide. The signals are `load_above_usual` (`form_state` `fatigued`), `recovery_low` (recovery below 34) and `fuel_low` (the fuel term): two coinciding **loosen** it (half the deficit, `deficit` `loosened`), three **pause** it (`paused`), both with `deficit_reason` `signals` and `deficit_signals` naming them; the brief's availability `RED` pauses it on its own (`deficit_reason` `availability`, `deficit_signals` `[]`), and the plan's own reasons (`race_window`, `protective`, `rapid_weight_loss`, `macro_floors`, availability outside `GREEN`) come first. **Fuel low alone, a rest day or a class from the target alone never pause or loosen it**, and `fuel_low` is not a `deficit_reason` (it stays a `shift` and a reason code). The extra energy of a loosened or paused day goes to carbohydrate; protein is the same on every variant of a day. The class from the target (`session_class_source` `target`) only sets the carbohydrate ceiling within the plan's energy: it never raises energy, imposes no training floor and never gives `macro_floors`. `GET /v1/coaching/daily-briefing` serves the same day (A3): a loosened day has the loosened energy and macros, `deficit_suspended` `false` and `deficit_suspended_reason` `null` (no new field there); a day paused by three signals has `deficit_suspended` `true` and the new open reason `signals`. New open values: `fuel.deficit` `loosened`, `deficit_reason` `signals`, `deficit_signals` (`load_above_usual`, `recovery_low`, `fuel_low`), `deficit_loosened` in `fuel.delta.reason` and `yesterday.effect` (next to `deficit_paused`). Old builds ignore all of it. **No display text:** codes and numbers; the app writes every sentence. **Every string enum is open**, `confidence.*` and `quality` included; every field is always present (nullable ones `null`, lists `[]`). Nine examples (build, ease, calibrating, paused, guardrail day, no food log, not set up, stale, no recovery) and one decision list, **decoded strictly by the tests and by the Swift mirror offline** (`scripts/check_swift.sh`, the fixture step; `FIXTURES_ONLY=1` runs only it). **Push:** while the brief is served the `MORNING_SCORE` alert (still one morning notification, same category and title) says that the day's brief is ready: one body key `MORNING_SCORE_BODY_BRIEF` for every stance, no argument (next to the recovery in the title a range or a stance word could name a guardrail or a status, so the lock screen shows nothing the brief decided), English and German texts in the strings table; a new category `COACH_GUARDRAIL` (sent by A3; at most once per guardrail period, a run of `YELLOW` or `RED` days whichever, so an escalation sends nothing new; never in quiet hours, `COACH_GUARDRAIL_TITLE` and `_BODY`, no argument and no health value) joins `User.notifications.categories` only when served. **Errors:** no new `code`; `GET /v1/coach/decisions` joins the routes `invite_required` is not answered on; `422` for `day` outside the window. **Behaviour:** none yet; no route, no row, no notification is served. **Old builds:** never call the routes and ignore the keys; an installed build without the `MORNING_SCORE_BODY_BRIEF` string would show the raw key, so the operator turns the flag on only for accounts on a build that has them. **The app (A4):** decode every field as optional and every enum as an open string; an unknown stance shows like `hold`; build the card, the Why sheet and the notifications from the nine examples; show the range as a suggested range, never compute or round a figure, and keep copy to load, habits and plans (no medical statement, no injury or diagnosis); offer the brief only while the flag is `true` and hide it on a `404` without a `code`; add `GET /v1/coach/decisions` to the data export and offer the export before a consent is withdrawn. **Privacy (not in this change):** the decision log stores what each brief said about a person's recovery, load, fuel and status; **the January privacy version must name it** (D361), the server writes no row before an account consents to that version, a row is kept 400 days (the export asks for `from` = today − 399), and a withdrawal and account deletion delete the rows; the morning notification shows no stance, range or status; the status inside a brief counts only under a consent that names it (D332). **Swift:** `CoachBrief`, `CoachSetup`, `CoachTrain`, `CoachRange`, `CoachFuel`, `CoachFuelDelta`, `CoachRecover`, `CoachReason`, `CoachConfidence`, `CoachCalibration`, `CoachGuardrail`, `CoachStep`, `CoachYesterday`, `CoachDecision`, `CoachOutcome`, and the open sets as structs (`CoachOpenCode`, the `RyftAgeStatus` pattern written once): `CoachStance`, `CoachSetupState`, `CoachSetupNeed`, `CoachShift`, `CoachDeficit`, `CoachDeficitReason`, `CoachDeficitSignal`, `CoachSessionClass`, `CoachSessionClassSource`, `CoachFuelDeltaReason`, `CoachPillar`, `CoachReasonCode`, `CoachReasonUnit`, `CoachQuality`, `CoachOverallConfidence`, `CoachGuardrailCode`, `CoachGuardrailChange`, `CoachStepCode`, `CoachEffect`; `NotificationCategory` gains no case until `COACH_GUARDRAIL` is served. **Go:** the wire types `model.CoachBrief` … `model.CoachOutcome` exist (types only, in `contractTypes`, with schema snapshots), so the examples are fixtures decoded strictly; this deviates from "`http` blocks until the server has the model types" on purpose. |
| 2026-12-03 | **N2R and coaching 1.2.0 (D354–D357, RFT-187 and RFT-204).** N2R's bedtime caffeine subtotal and calibration include meals through bedtime, including on the next local date. Refuel sessions track reconciled recordings and keep measured zero workout load through replacement. New race-day plans cover the combined pre-race and in-race fueling minimums. Coaching uses sex-neutral calculations under all currently published policy versions. **Swift:** existing `N2RScore.version` and `CoachingPlan` types cover these values. |
| 2026-12-03 | **RYFT Age during a rescore (D339, D351; Codex #311 r2).** Behaviour only, no field, route or code changes. While any day of the 91 ending yesterday is still scored by a model older than 2026.12.3, `GET /v1/age` computes no live age: it answers the newest closed week's stored result as the held headline (`window`, `trend` and `locked` `null`, `options` `[]`) when one exists, otherwise `locked` with `locked.reason` `not_enough_data` and **`window` and `locked.progress` `null`**. A closed week whose own window holds such a day is never computed or stored for the first time; a stored one is served as stored. Once both windows are rescored nothing changes. **The app:** show a `not_enough_data` card without progress when `locked.progress` is `null`. **Swift:** none; `progress` is already optional. |
| 2026-12-02 | **Profile sex in Strain (D343, RFT-183).** The heart-rate loads (`DailyScore.strain`, `DayStrain.trimp`, `Workout.trimp` and the workout strain, the Fitness rated-workout load on `GET /v1/days`) use the midpoint coefficients 0.75 / 1.795 for every account, whatever `sex` says: the profile `sex` counts only under a privacy-policy version that names sex for Strain, and no version does today (the profile-body consent, D310, does not cover it). **Behaviour:** every account moves from the male coefficients (0.64 / 1.92), which all accounts used before model 2026.12.3, to the midpoint: a 60-minute run at 75 % of heart-rate reserve scores 14.9 instead of 14.4, and the rated-workout load for RPE 8 over 60 minutes is 123.1 instead of 115.1 (stored values after the rescore, the rated load at once). When a later policy version names this use, the sex counts for accounts whose current consent is to such a version: stored Strain and workout TRIMP after a rescore, the Fitness rated-workout load (a session RPE without `avg_hr`, **Training load**) at once on read. Women's Strain then rises by about a point at moderate-to-high effort, which can raise the next night's sleep need and the readiness penalty. A change of `sex` (or of the consent) re-scores nothing by itself, as after a max-HR change (`PATCH /v1/me`). **The app:** once a version names it, send `POST /v1/recompute` after a `PATCH /v1/me` that changes `sex` (model 2026.12.3). **Swift:** none; existing fields and types cover these values. |
| 2026-12-02 | **One source per overnight signal (D342, A-23).** Overnight SDNN, respiratory rate and SpO₂ come from the sleep source when it recorded that signal. Otherwise the source with the most readings supplies it, with ties ordered by name. Values can change on nights with several devices. Existing fields and Swift types cover these values. |
| 2026-12-02 | **Calendar windows for Sleep and Recovery (D341, RFT-177).** The HRV and resting-HR baselines (`hrv_baseline_ms`, `rhr_baseline`) and their counts `baseline_hrv_days`, `baseline_rhr_days` and `baseline_days` use the 30 calendar days before `day`, not the last 30 scored days; the window `W` of `calibrating_reason` is the same. The learned sleep baseline (`User.sleep_base_learned_min`) uses the 30 calendar days through today and counts only measured nights (not time-in-bed-only ones). Sleep debt (`sleep_debt_min`) and the planner's efficiency (`GET /v1/sleep/plan` → `efficiency`) use the seven calendar nights before last night and through today, respectively; a missing night contributes zero debt. **Behaviour:** after a gap in the data the counts fall and `calibrating` can be `true` again; stored baseline values can be `null` more often when older readings fall outside the window; the numbers move after the rescore (model 2026.12.3). **The app:** nothing to change; read the counts as served. **Swift:** none; existing fields and types cover these values. |
| 2026-12-02 | **Estimated Sleep (D340, RFT-176).** `DailyScore`, `SleepDetail` and `SleepDay` add optional `sleep_estimated`, present as `true` on nights recorded only as time in bed and **omitted otherwise (never `false`, never `null`)**: read an absent key as a measured night. On such a night asleep minutes are 90 % of the time in bed, and `stages` are all 0 with `has_stages: false`. The night still has sleep need, debt, performance and quality, but the estimated performance does not enter Recovery or Readiness. Recovery uses the available HRV, resting HR and respiratory rate; with Recovery, Readiness equals it less the overreach penalty. `recovery` and `readiness` are now `null` more often, and then `state` is `calibrating`, including phone-only nights with no HRV, resting heart rate or respiratory rate. The daily strain target follows the wearable-night rule and uses an eligible check-in on other nights when enabled. **Swift:** `sleepEstimated: Bool?` on all three shapes. |
| 2026-12-02 | **RYFT Age follow-ups (D351, RFT-186).** Model 2026.12.2 uses the latest positive resting heart rate and collapses simultaneous heart-rate readings. Zero-only heart-rate days count as missing, and time-in-bed-only source ranking uses the union. A deleted check-in immediately invalidates weeks whose windows include it. If the live headline lacks data during a rescore, the latest held closed week can supply the headline, with `locked`, `window` and `trend` null and `options` empty: `status` `ok` or `preliminary` with `window: null` marks it. `GET /v1/workouts/{id}`: `hr[]` holds one point per instant (the higher of two simultaneous readings), and an `avg_hr`/`max_hr` derived from the curve when the workout has none follows it. No field, route or code changes. **Numbers that move (model 2026.12.2, behaviour only):** (1) **Sleep cutoffs on clock-change days.** The night window (D−1 20:00 to D 13:00) and the nap window (to D 20:00) are the civil date plus those local clock times, not hours elapsed from local midnight. On a date with a clock change in the account's zone (for example Europe/Berlin 2026-03-29 and 2026-10-25, or America/Santiago 2026-09-06, where midnight is skipped), `sleep`, nap credit and sleep need, and what follows from them (the Sleep and Recovery scores), can differ from before; a block can no longer count both as one day's nap and in the next night. Other days are unchanged. `Workout.trimp` and heart-zone minutes are unchanged. (2) **History after a check-in delete:** the erased weeks of `RyftAgeWeek` are rebuilt on the next eligible age read back to the earliest erased week (within the 52 stored weeks), not only the newest 12. **The app:** treat `window: null` on a non-locked age as the held headline (no window progress, no what-if); expect the numbers above to move after the rescore. **Swift:** none; the mirror already decodes these nullable fields. |
| 2026-12-02 | **`SessionExercise.shown_target_kg` (D352, RFT-188).** `PUT /v1/sessions/{id}` accepts the optional target shown during the session, and every `Session` echoes it as a number or null. The server stores it but `PlanTarget.target_kg` doesn't use it yet: every attempt, a late-synced one too, is replayed in start order under the existing rule (D349), so `target_kg` is the same with or without the field. **Old builds:** behavior stays the same and saves without the field keep any stored value. **The app:** after a `Session` response carries the key, send the `target_kg` from `GET /v1/plans/today` that was displayed for the exercise. **Swift:** `SessionExercise.shownTargetKg: Double?`. |
| 2026-12-02 | **Served numbers as shown (D349, RFT-173).** No field, route, code or shape changes; three served values follow their documented rule, computed on read, so nothing stored moves and there is no model version. **`PlanTarget.target_kg`** (`GET /v1/plans/today`, kind `kg` with a linear progression): each attempt whose session starts from this release on is scored against the weight it was shown (the 2.5 kg-rounded target), so lifting the shown weight counts as met; before, a target off the grid (e.g. `target_value` 101, or `increment_kg` 1) showed a rounded weight but needed the unrounded one, and doing what was shown ended in a 10 % deload. The deload is 10 % off the shown weight. Attempts whose session started before keep the old rule, so the target served right after the release is the one served before it; the rule changes the next targets only. **`hrr_bpm`:** the sum of the readings divided by their number, rounded once to one decimal, half away from zero, now in exact decimal arithmetic (19.8, 18.0, 18.3 and 18.1 served 18.5, now 18.6); on a day whose midnight is skipped (America/Santiago in September) the readings are the day's from 01:00 to midnight, no longer 23:00 the evening before to 23:00. **`DayEnergy.resting_kcal` today** (`partial_day: true`): on a day whose midnight is skipped (the day starts at 01:00, e.g. America/Santiago in September) the elapsed share runs from 01:00, no longer an hour ahead. **The app:** nothing to do; show the values as served. **Swift:** none. |
| 2026-12-02 | **`PATCH /v1/me`: the same `weight_kg` sent again keeps the RYFT Age weekly values** (D348; amends the 2026-12-01 row below). Behaviour only, no field, route or code changes. A `weight_kg` set, sent again or replaced erases the stored weekly values only when the weight `GET /v1/me` serves (the one RYFT Age uses) changes value to the tenth: a re-send that overtakes a newer Apple Health weight of another value does; `70.04` set over an Apple Health `70.0` does not. A `null` that clears a manual weight always erases them, whatever weight remains: a stored week may hold values derived from the cleared entry. Before, every such `PATCH` erased them, and the next `GET /v1/age` rebuilt only the last 12 of up to 52 weeks. `sex` and `birth_year` are unchanged. A re-send that lands while a `GET /v1/age` computes can still make that read answer `503` with `Retry-After: 5` (the server's recheck before it answers). **The app:** nothing; it may re-send the weight. **Swift:** none. |
| 2026-12-02 | **Nutrition and coaching 1.1.0 (D344–D347, RFT-173).** Coaching adds nullable `plan.deficit_suspended_reason` to explain why a deficit pauses. Swift mirrors it as `CoachingPlan.deficitSuspendedReason` (`String?`). N2R `budget.strain` reports a load tier based on duration and intensity with a qualifying turnaround rule. See [Nutrition-to-Recovery](#nutrition-to-recovery) for the thresholds. |
| 2026-12-02 | **RYFT Age inputs (D339, RFT-173).** Additive. `DailyScore.details` gains two optional booleans, `rhr_carried` and `sleep_in_bed_only`, each present only when true, and the optional int `sleep_in_bed_union_min`, present exactly with `sleep_in_bed_only` (time in bed with overlapping records counted once). The two optional heart-zone fields and their details keys require heart-rate data (a reading above 0 over a positive interval, or a workout average above 0) and model 2026.12.1 or later. Overlapping workout and sampled minutes count once. RYFT Age uses each day's own resting heart rate and counts an in-bed-only device night as time in bed toward estimated sleep. Existing Swift types decode the response. |
| 2026-12-01 | **Train writes need a consent (D338).** Additive: a refusal the existing code already names; no field, route, code or shape is new or changed. The six Train writes `POST /v1/exercises`, `PATCH /v1/exercises/{id}`, `PUT /v1/plans/{id}`, `POST /v1/plans/{id}/enroll`, `PUT /v1/sessions/{id}` and `POST /v1/sessions/{id}/complete` answer `403` `consent_required` (the Errors body) without a consent to the policy in force, before the body is read, with `CONSENT_ENFORCE=warn` acting as `on` (as `POST /v1/train/import`, D140); nothing is written. The consent check comes before any validation of the path or body: a malformed `{id}` gets `403`, not `400` or `404`. Discarding (`PUT /v1/sessions/{id}` with `status: discarded`) and archiving (`PATCH /v1/exercises/{id}` with `archived: true`) are writes and are refused too; to remove one's own data without a consent use the `DELETE`s. **Never refused for consent:** every Train `DELETE` (`/v1/exercises/{id}` archive, `/v1/plans/{id}`, `/v1/plans/enrollment`, `/v1/sessions/{id}`) and every Train read: deleting one's own data needs no consent. A `403` without a `code` on these routes is still the built-in rule. **Old builds:** a build that sends these writes without a consent gets the `403`; one that reads it as an error without handling the code keeps the write queued or shows an error until the user consents. **The app:** nothing new; `APIClient` maps `403 consent_required` to the consent gate, `TrainSyncService` holds every `403` and sends again after the consent, and `DELETE` goes without consent (its ADR 0008). **Swift:** none (`APIErrorCode.consentRequired` exists). |
| 2026-12-01 | **Privacy 2026-12-01 names RYFT Age** (D337; RFT-141). No field, route or code changes. `GET /v1/config` → `privacy_policy_version` becomes `2026-12-01` with the merge, so every account is asked to consent again (`403 consent_required` on sync until it does, as for every new version). It is the first version that names RYFT Age: a consent to it opens `GET /v1/age` past the consent check and stores `DailyScore.heart_zone_minutes` and `hr_minutes_awake` for adults; it also names the profile body data (`sex`, `weight_kg`, the Fitness types). **The app:** nothing new to decode; the consent screen's summary of data types should name RYFT Age and heart-zone minutes in the build that ships RYFT Age (RFT-142), and that build sends `POST /v1/recompute` for 180 days after the grant (already in the contract). |
| 2026-12-01 | **`GET /v1/age` (RYFT Age, not served yet): checked again before it answers** (D336, Codex round 1 on the platform PR). Behaviour only, no field or code changes. The server checks the consent and `birth_year` again under the account's lock before every answer with a value: a withdrawal or a `birth_year` change that lands while it computes gives `403 consent_required` or `{"status":"unavailable"}`, a check it cannot finish in time `503` with `Retry-After: 5`; `history` holds only stored weeks. `PATCH /v1/me` with a `weight_kg` sent again, even with the same value, erases the stored weekly values (a new manual weigh-in can make it the current weight). **The app:** nothing new; the answers are the ones it already handles. |
| 2026-11-30 | **RYFT Age (contract)** (D333–D336; RFT-141; platform PR `docs: RYFT Age, the contract`, branch `docs/ryft-age-contract`; the head-architect's brief of 2026-11-30, no `API_REQUESTS.md` entry). Additive; docs only, so the app can build it before the server has it: no v1 field renamed, removed or retyped. **New route:** [`GET /v1/age`](#get-v1age--ryft-age-d333d336-served-behind-the-flag), behind `flags["age.enabled"]` (enabled at 0 %, an empty allow-list; `404` without a `code` while it is off or the server is older). **The checks, in this order (D336):** `401`/App Attest, the beta gate (`403 invite_required`), the flag (`404`), no `birth_year` (`200 locked`, `birth_year_missing`), `year(window.to) − birth_year < 19` (`200`, the body exactly `{"status":"unavailable"}`; **RYFT Age starts in the calendar year one turns 19**, because the year-only birth date cannot tell 17 from 18 in the year one turns 18; `chronological_age` stays `year(window.to) − birth_year`, so it is at least 19 whenever it is present), consent (`403 consent_required` whatever `CONSENT_ENFORCE` says), then `200` `locked` `not_enough_data` with progress, `preliminary` or `ok`; a failed read is `503` with `Retry-After: 5`. **Fields (`RyftAge`):** `status` (`ok`, `preliminary`, `locked`, `unavailable`; open), `age`, `chronological_age`, `delta` (+ older, − younger), `interval` (`low`, `high`, `level` 90), `confidence` (`high`/`medium`/`low`, closed, `null` while locked), `trend` (`null` while preliminary or with fewer than 3 of the 4 newest weeks valid), `window` (`from`, `to` = yesterday, `days` 91, `weeks` 13, `valid_weeks`, `counted_days`), `floor_applied`, `locked` (`reason` `birth_year_missing`/`not_enough_data`, open; `progress`: `valid_weeks`, `weeks_for_preliminary` 2, `weeks_for_full` 5), `components` (always the six inputs in the fixed order `resting_hr`, `steps`, `sleep_duration`, `heart_zone_minutes`, `vo2max`, `sleep_regularity`; each `input`, `value`, `unit`, `years`, `state` `ok`/`limited`/`missing`, `quality` `measured`/`estimated`/`missing`, `source` `apple_health`/`check_in`/`both`, `needs`, and `expected` on `vo2max`), `options` (at most 3: `input`, `current`, `target`, `unit`, `years_gained`, `age`; static), `history` (`RyftAgeWeek`: every stored closed week, at most 52, every stored value but the digest: the export, Art. 15 and 20) and `model_version`. Ages, `delta`, the range, `trend` and every `years` are rounded to one decimal, half away from zero; the six `years` add up exactly to `delta`, also at the floor of 18. **Behaviour:** `GET /v1/age` is not in the beta gate's open list; the floor of 18 (`floor_applied`) leaves `delta` and the components unchanged; `history` is present in every answer but `unavailable`; the server may store the weekly values while it answers, which the app cannot see. **Changes to existing routes, all additive or a stated exception:** `GET /v1/config` lists `age.enabled`; **`DailyScore` gains typed, optional `heart_zone_minutes` and `hr_minutes_awake` (`int?`, whole minutes; `Int?` `heartZoneMinutes`, `hrMinutesAwake` in the Swift mirror) and the same two keys in `details`** (next to `zone_minutes`, which keeps its five zones). They are a **day measure of their own for consenting adults, not tied to `age.enabled`:** stored only under a grant to a version that names RYFT Age and with a `birth_year` where `year(day) − birth_year ≥ 19`; served only while the current consent names RYFT Age; `null` (absent from `details`, never `0` for unknown) otherwise and on rows of a model before 2026.11.3; typed so that the app's export carries them. **`DELETE /v1/me/consent` now erases the RYFT Age weekly values and strips both day keys from the stored rows** (until now a withdrawal deleted nothing); a grant to a version that does not name RYFT Age strips them too (the server's sweep). **`PATCH /v1/me` that changes `sex`, `weight_kg` or `birth_year` deletes all the account's stored weekly values** (rebuilt on the next `GET /v1/age`, so `history` may be shorter right after), and `birth_year_missing` always answers `history: []`. A check-in completes a day only while `recovery.checkin` is on for the account. The examples state each option's weekly spreads and a few values were corrected to the published formula (example 1's heart-zone target is 450, 0.1 years, age 25.9). **Old builds:** never call the route and ignore the new fields, the new `details` keys and the flag. **The app:** offer RYFT Age only while `flags["age.enabled"]` is `true`; hide it on a `404` without a `code`; show nothing for `unavailable` and an unknown `status`; show the locked card from `locked` (the birth-year prompt, or the progress); on `403 consent_required` show the consent screen only when `User.consent.policy_version` differs from `privacy_policy_version`, else show nothing and do not loop; after a grant to a version that names RYFT Age send `POST /v1/recompute` for the last 180 days; show the age with its range and `confidence` together, each component from `years`, `state`, `quality` and `source`, `needs` as what to do next, `estimated` and `limited` marked as such; never compute or round a figure itself; say the what-if is static; do not offer it while `floor_applied`; copy stays with years and habits, makes no medical statement and no claim about how long anyone lives; add `history` and the two per-day values to the data export and offer the export before a consent is withdrawn; no RYFT Age value in analytics events, push or logs. **Privacy (not in this change):** RYFT Age needs a privacy version that names it; **the January version must name RYFT Age** (D336 has the lines), and until it is in force and added to the server's list of naming versions every account gets `403 consent_required` and nothing is computed or stored. **Swift:** `RyftAge`, `RyftAgeStatus`, `RyftAgeLockedReason`, `RyftAgeInput`, `RyftAgeSource`, `RyftAgeNeed` (open sets, structs), `RyftAgeConfidence`, `RyftAgeState`, `RyftAgeQuality` (closed), `RyftAgeInterval`, `RyftAgeWindow`, `RyftAgeProgress`, `RyftAgeLocked`, `RyftAgeComponent`, `RyftAgeOption`, `RyftAgeWeek` (`RyftAge.init(from:)` lives in an extension, so the memberwise initializer stays), and `DailyScore.heartZoneMinutes`, `DailyScore.hrMinutesAwake` (`Int?`). The examples are `http` blocks until the server has the model types (`model.RyftAge`, `RyftAgeComponent`, `RyftAgeOption`, `RyftAgeWeek`). |
| 2026-11-30 | **M3 and the status switch served behind `today.recommendation`** (D331, D332). Migrations 0081 and 0082 add the flag at 0 % and the status periods table. The day reads compute the target and both sleep measures. Status affects day reads, Trends, the live coaching briefing, the Nutrition guidance and `n2r.budget` only with the flag and naming consent. Access and removal remain available: `GET` and `DELETE /v1/me/status` are outside the beta gate (the `invite_required` row lists them). A merge drops a moved period that overlaps one of the target's whole. The status policy list awaits the January privacy version. |
| 2026-11-30 | **[Push](#push-notifications): alerts with health values are deliver-now-or-never (D327 I8).** `MORNING_SCORE`, `SESSION_SCORED` and `PR` go out with `apns-expiration: 0`: a phone offline at send time does not get them later. `SYNC_STALE` and the silent refresh keep their expiration. Payloads, keys and texts are unchanged. **The app:** nothing; the values are in the app when it is opened. **Swift:** none. |
| 2026-11-30 | **`POST /v1/devices/{id}/push` binds a token and install to one account (D327).** Registration atomically removes any other account's binding of the same token or install ID, even when the install gets a new token. Registering the same install again replaces the account's token. A registration sent before its account signed out of the install and arriving after another account registered it answers `204` and changes nothing (the older access token loses). So does an account's own registration that would move its token to another install ID when it was sent with an older access token than the one that bound the token. Request and response shapes are unchanged; the app needs no change. |
| 2026-11-30 | **`MuscleFreshness.last_trained_at` looks back 90 days; a past day ends at the first instant of the next date** (D309, #269 after review). No shape change: no field, route, status code or enum moves. **Behaviour:** `last_trained_at` is the latest working set in the 90 days up to the evaluation time; a muscle last trained before that has `null` ("not trained recently"), where the first #269 head looked through the whole history. `freshness`, `state` and `sets_7d` do not move (they read 14 and 7 days). For a past day the evaluation time is the first instant of the next local date also where that midnight does not exist (America/Santiago, the first Sunday of September): the day keeps its last hour. **The app:** nothing to do; `null` already reads as no recent training. |
| 2026-11-30 | **`POST /v1/sync`: an invalid record is dropped and counted, not a 422 for the page** (D326; answers `API_REQUESTS.md` SV1; branch `ingest/drop-invalid-records`). Additive. `IgnoredCounts` gains `invalid` per kind. A reserved source (workouts too, RFT-74) and an oversized `vo2max`/`heart_rate_recovery` unit stay `unknown_type`. **Behaviour:** the rest of the page is stored and the anchor can advance with `200`, even when every record is invalid. A `source_bundle_id` over 255 bytes is cleared to `null` without increasing `ignored`, versions over 64 bytes are treated as omitted, and a workout's out-of-range `tz_offset_sec` is stored as `null` (the workout is kept). **Old builds:** can advance past pages containing invalid records and can ignore the new field. **The app:** treat an absent `ignored.*.invalid` as zero. A time Go's JSON decoder cannot parse (RFC 3339, years 0000–9999 only) or a number beyond `float64` returns `400` for the whole body as a decode error before screening, so the app should mirror those limits. **Swift:** `IgnoredCounts.invalid: Int?`. |
| 2026-11-30 | **M3, the strain target, and the status switch (contract)** (D331, D332; RFT-145, RFT-166; platform PR `docs: the M3 strain target and the status switch (contract)`, branch `docs/m3-recommendation-contract`; answers the app's R-N1 and the Today redesign's `strain_target_lo`/`_hi` request with one object). Additive; docs only, so the app can build it before the server has it: no v1 field renamed, removed or retyped. **`GET /v1/days`, `GET /v1/days/{day}`:** `DailyScore.strain_target` (`StrainTarget`: `min`, `max` on the 0–21 scale, one decimal; `recovery`; `recovery_source` `wearable`/`checkin` (closed); `form` and `form_state` `fresh`/`neutral`/`fatigued` (closed) from `training_load` as of the day before, the parts with 21 days of data added; `reasons`, open), `sleep_regularity` (0–100, a Sleep Regularity Index approximation over 7 pairs of nights; not `sleep_consistency`), `social_jetlag_min` (weekend against weekday sleep midpoints over 28 nights), `athlete_status` (open; `null` = normal); all four computed on read. **New routes:** `GET`/`PUT`/`DELETE /v1/me/status` (`StatusState` with every stored period, `StatusPeriod`, `StatusPut`; `PUT` paints `[from, until]` with the status, or with "no status" for `normal`; `from` ≤ today, a status at most 30 days back; `until` ≤ today + 180 or open; checks 400/422, then the flag's 404, then 403; `DELETE` removes every period, `204`; a merge drops them when the target's consent does not name the status). **`GET /v1/trends`:** `Trend.status_periods`. **`GET /v1/coaching/daily-briefing`:** while the status of the briefing's `local_date` is `sick`, the plan is protective (no deficit, the carbohydrate floor) and `readiness_reasons` gains `status_sick`: the status is the Nutrition sick mode, no second switch. **`GET /v1/config`:** the flag `flags["today.recommendation"]` (enabled, 0 %); while it is off the four fields are `null`, `status_periods` is `[]`, a `PUT` of a status other than `normal` is `404` without a `code`, and `GET`, `PUT normal` and `DELETE` keep working. **Codes:** none new; `403 consent_required` on a `PUT` of a status other than `normal` until the account consents to a privacy version that names the status (none does yet). **Behaviour:** none yet. **Old builds:** ignore the new fields and never call the routes. **The app:** decode all of it as optional; with `strain_target` `null` keep the fixed moderate band labelled as a band; hide the target and mark the day when `athlete_status` is not `null`; show an unknown status like `on_break` and ignore unknown `reasons`; copy says "suggested range", never that exceeding it is unsafe; offer the switch only while the flag is `true`; on `403 consent_required` show the consent screen; Nutrition's sick mode reads and writes this status; the app's data export adds the periods from `GET /v1/me/status`; analytics events never carry a status value or its dates. **Privacy (not in this change):** the status is health-related (sick, injured); the January privacy version names it, the three computed values and the sick mode's use of the coaching plan (D332 has the lines), and the server stores no status before an account consents to that version. **Swift:** `StrainTarget`, `FormState`, `StatusPeriod`, `StatusState`, `StatusPut`; `DailyScore.strainTarget`, `.sleepRegularity`, `.socialJetlagMin`, `.athleteStatus`; `Trend.statusPeriods`. The examples are `http` blocks until the server has the model types. |
| 2026-11-30 | **Admin only: `PUT /v1/admin/flags/{key}` refuses a deleted account's id (400, names it)** (D328). **Fields:** none. **The app:** nothing. **Swift:** none. |
| 2026-11-30 | **`POST /v1/sync`: a workout may not claim a reserved source** (RFT-74; platform PR `fix/sync-workout-reserved-source`). No shape change: no field added, renamed, removed or retyped. **Behaviour:** a workout whose `source` starts with `ryft-direct-` (a direct connection's) or is exactly `ryft-session` (a Train session's own workout, which only the server writes) is not stored and is counted `ignored.workouts.unknown_type`; the answer stays `200` and the rest of the request is stored. Samples and sleep segments already were (`connect/foundation`). Before, such a workout was stored under the claimed source: a `ryft-session` one was hidden from the day like a Train workout and could never be deleted by a later sync. **Old builds and the app:** nothing; HealthKit source names never look like that. **Swift:** none. |
| 2026-11-30 | **`POST /v1/sync`: the `unit` of a `vo2max` or `heart_rate_recovery` sample is at most 32 bytes** (D311 amended; platform PR #271, Codex round 3). A longer one drops that sample and counts it in `ignored.samples.unknown_type`, like a sample outside its bound; the rest of the request is stored and the answer is `200`, never a `422` (app request SV1, RFT-126). No shape change. **The app:** nothing to do; it sends `ml/kg/min` and `bpm`. The Fitness tiles on `GET /v1/days` and `GET /v1/days/{day}` are unchanged. |
| 2026-11-30 | **[Fitness tiles](#fitness-tiles), before they ship: consent, the 7-day change and recovery's lower bound** (D311 amended; platform PR #271, Codex round 1). Additive: no field renamed, removed or retyped. On `GET /v1/days` and `GET /v1/days/{day}`, `DailyScore.vo2max_delta_7d`, `hrr_bpm` and `active_min` are `null` unless the account's current consent is to a privacy policy version that covers the Fitness types (2026-11-28 and later ones that name them), whatever the consent enforcement mode; `vo2max` follows the same rule (round 2: the privacy policy lists the VO₂ tile and its change as computed, so `vo2max` is `null` too without a covering consent and its samples are not read). `vo2max_delta_7d` is also `null` when the day 7 days earlier has no stored score (round 2: the app was never shown a value for it). It is the shown `vo2max` minus the `vo2max` shown for the day 7 days earlier, from whichever source, both with one decimal. `hrr_bpm` counts readings from 0 bpm (as `POST /v1/sync` stores them). `active_min` counts a workout on every local day it overlaps, clipped to the day. On `POST /v1/sync`, every workout queues every local date it overlaps (round 2: a whole 23-hour clock-change day too) and the date 24 hours after its start, and a workout moved under its `id` also queues the dates it left; they are in `days_touched` and `scoring.queued_days` (see Deletions → **Rescoring**). `active_min` is stored only while the account's consent covers it, so a day scored before such a consent keeps `active_min` `null` until it is scored again. **The app:** nothing to change; the four fields were already optional. |
| 2026-11-30 | **[Net energy](#net-energy-dailyscoreenergy): the consent behind the resting total, the unit, the diary deadline (D310, platform PR #270, Codex round 1).** Additive wording; no shape change, no field added, renamed or retyped. **`resting_kcal`:** the estimate (`resting_source: "estimated"`) uses the manual weight and the sex only while the account's current consent is to a policy version that names the profile body data (the list that gates `PATCH /v1/me` `sex`/`weight_kg`), never a HealthKit weight, and no estimate at all while the newest weigh-in `GET /v1/me` serves is a HealthKit one (`weight_source: "healthkit"`); without that consent it is `null`. The measured total (`"healthkit"`) is scored only under such a consent as well, and is `null` when the consent is withdrawn or replaced before the day is stored; a total stored under a consent is still served after a later withdrawal (retained data, privacy policy §8), the estimate is not. **`POST /v1/sync`:** a `basal_energy` sample whose `unit` is not `kcal` is counted `ignored.samples.unknown_type` (`200`, the rest stored), as a value outside 0–5 000 already is (D312). **`GET /v1/days`, `GET /v1/days/{day}`:** the diary read has its own 2-second deadline; when it fails or runs out, `intake_kcal` is `null` and `missing` has `intake`, and the route answers `200`. **The app:** nothing; send `kcal` as `basal_energy`'s unit (the table above). **Swift:** none. |
| 2026-11-29 | **[Training load](#training-load-dailyscoretraining_load): workouts with an average heart rate count, and late heart-rate uploads do not dip the load (D324).** Additive. No shape change: no field, route, status code or enum moves, and the app needs no decode change. **Numbers that move:** (1) an account with workouts that have an `avg_hr` and no heart-rate curve (a watch that sent the workout's summary but no curve) gains their stored load in the cardio part and their dates as cardio data days, with `recovery.checkin` on or off; before, such a workout added no load (the day's TRIMP is the samples alone, and its rating was ignored because `avg_hr` is present), and with the flag off its date was not even a data day. A rating never adds on top of an `avg_hr`. So `cardio.acute_7d`, `chronic_28d_weekly`, `days_with_data` and, with them, `ratio` and `state` can rise for such accounts; accounts without these workouts see no change. (2) Whether a workout's curve is in the day's TRIMP (so its average or rating must not add) is what each day's scoring run recorded with that TRIMP (D321), not a recount of the live samples: a late upload no longer removes a rated workout's load before the rescore adds the samples to the day's TRIMP (a 60 minute workout at RPE 8 lost about 115 from every window containing it), a deleted sample no longer doubles a load before the rescore, a workout across midnight gets the same load in `GET /v1/days?to=D`, `?to=D+1` and `GET /v1/days/{D}`, and each local date chooses its heart-rate source per hour as its own score did. Days last scored before migration 0075 that hold heart-rate load add no average or rating for the workouts on them until they are scored again. (3) A score row in year 1 (`0001-…`) no longer answers `500` on `GET /v1/days` and `GET /v1/days/{day}`: the lookback stops at 0001-01-01. (4) The rounding is decimal as documented, half up: a value on a .x5 edge no longer rounds down through binary floating point (acute 13.2 against 27.4 on the older days: chronic 10.2, band 8.2–13.3, `optimal`; it read 10.1, 13.1 and `above`), so `chronic_28d_weekly`, the band, `ratio` and `state` can move on such edges. No new field or flag, no model version change (computed on read); migration 0075 adds the internal column `daily_scores.hr_workouts` that scoring fills, which no response shows. **Old builds and the app:** nothing to do. |
| 2026-11-29 | **`POST /v1/me/consent`: a grant makes its version current (D319).** A grant of a version other than the newest unrevoked grant is recorded and becomes `GET /v1/me` → `consent`, also when an older version than the newest grant (the services rolled back to the revision that requires it): before, it answered `204` and changed nothing, and syncing stayed `403 consent_required`. A repeat of the newest grant still keeps its `granted_at`. **New error, additive: `409 consent_changed`** (Errors). A grant whose request read the account before another grant or a withdrawal was recorded (another device; a delayed grant from a retiring revision) records nothing and answers `409 consent_changed`, so a withdrawal is never undone by a grant sent before it. The app reads `GET /v1/me` again and lets the user agree again if the consent still does not match `GET /v1/config`. Builds without the case read it as an error without a code: the consent step shows an error and the user taps Agree again, a new request that lands. **Swift:** `APIErrorCode.consentChanged`. No field or shape changes. |
| 2026-11-28 | **Docs only: privacy policy 2026-11-28, the bundled privacy version of D304** (D315; platform PR #274 `web: privacy, the sync and Quick log analytics lines`; the policy list in `model/account.go` holds `2026-11-28`). No shape change. **`GET /v1/config`:** once merged, `privacy_policy_version` is `2026-11-28` and every user consents again before the next sync (D78). The text names resting (basal) energy, heart-rate recovery and body mass from Apple Health, the profile's `goal`, `sex` and `weight_*`, what is computed from them (training load, muscle freshness, net energy with the resting-energy estimate, VO₂ max with its 7-day change, heart-rate recovery, active time), and in its analytics section the sync events (app #137) and the Quick log action (app #155, D314). **The gates:** 2026-11-28 is the version "that names them" for `POST /v1/sync`'s `basal_energy`, `heart_rate_recovery`, `body_mass` and for `PATCH /v1/me` `sex`/`weight_kg`; the server lists it in its policy list in the same merge, so the `403 consent_required` for `sex`/`weight_kg` ends for an account that consented to 2026-11-28, and the sync types are stored once the operator turns `sync.fitness_types` on for it. **The app:** the consent screen's type list names the three Apple Health types and sex and weight; ask for the new HealthKit permissions only in that build, and that build records a new grant from its updated list before it first uses the new types, even when the account already holds a 2026-11-28 grant from an older build (D322). Send the Quick log and the new sync analytics events only while `GET /v1/config`'s `privacy_policy_version` is `2026-11-28` or later (the app checks it on every config fetch, so a server rollback to 2026-11-26 stops them), and only under the analytics opt-in. The sync event's duration is how long the app showed the sync as running, as the text says. **Unchanged:** the Nutrition pilot's HealthKit `body_mass` (its own allowlist) stays outside `sync.fitness_types`, as before. |
| 2026-11-28 | **The flag `app.structure_v2`** (D314; platform PR `config: the app.structure_v2 flag, off`, branch `feat/flag-structure-v2`; the head-architect's brief for app #155). Additive: no field renamed, removed or retyped, no new route, no new shape. **`GET /v1/config`:** `flags` gains the key `app.structure_v2` (migration 0072 inserts it enabled at 0 % with an empty allow-list, so it is `false` for every account until the operator puts testers on the allow-list). **Behaviour:** none on the server; no endpoint checks the flag. **Old builds:** ignore the key (flag keys are open). **The app:** show the new tabs, Profile behind the avatar and Quick log only while `flags["app.structure_v2"]` is `true`; `false` or absent means the old structure. **Privacy:** the Quick log analytics event (which action the user chose) is not in the current policy; it joins the next privacy version (D304's bundle), so the app sends it only once that version is published and only under the analytics rule (`analytics.enabled`, `analytics`, the opt-in). **Swift:** none (`RemoteConfig.flags` is a dictionary). |
| 2026-11-28 | **Clearing `sex` or `weight_kg` needs no consent (D316).** A `PATCH /v1/me` whose `sex` and `weight_kg` are absent or `null` is no longer refused with `403 consent_required`: removing data never needs consent. Setting either to a value still needs a consent to a policy version that names them, and a body that sets one and clears the other is still refused whole. Relaxes a refusal only; no field or shape changes. **The app:** offer "remove" for sex and weight whatever the consent. |
| 2026-11-27 | **[Training load is served](#training-load-dailyscoretraining_load)** (D308, D304 implementation PR 2). Additive. `GET /v1/days` and `GET /v1/days/{day}` return `DailyScore.training_load` on scored rows, with `null` on the never-scored detail placeholder. No shape change from the contract; the examples are typed now, and the rounding is pinned (one decimal for the sums and the band, two for `ratio`; `state` compares the rounded values, so an edge is `optimal`). Session ratings add to the cardio part only while `recovery.checkin` is on for the account (D298, D299), so today, with the flag at 0 %, the cardio part is heart-rate TRIMP alone. No migration, no flag, no model version change (computed on read). **Old builds:** ignore it. **The app:** show the Fitness tiles and chart from the live field, decode every figure as a number, show `state: null` as "not enough data yet" (it is `null` while `days_with_data` < 21), and present the band as a training guide, never as an injury risk. |
| 2026-11-27 | **`POST /v1/sync`: a per-sample bound for `basal_energy` and `heart_rate_recovery`** (D312; platform PR #267, branch `feat/sync-fitness-types`). No shape change: no field added, renamed, removed or retyped. **Behaviour (with D304's types, not served yet):** a `basal_energy` value outside 0–5 000 kcal or a `heart_rate_recovery` value outside 0–120 bpm is not stored and is counted `ignored.samples.unknown_type`; the answer stays `200` and the rest of the request is stored. `body_mass` keeps its `422` outside 25–350 kg. **Old builds:** send none of these types. **The app:** nothing; do not resend an ignored sample. **Swift:** none. |
| 2026-11-27 | **`goal`, `sex`, `weight_kg`, `weight_source`, `weight_measured_at` served (D306).** Patches containing sex or weight return `403 consent_required` until the account consents to a policy version that names them, and HealthKit weight also requires `sync.fitness_types`, whose flag row will be seeded in a later change. |
| 2026-11-27 | **`DayDetail.muscles` is served** (D309; implementation PR 6 of D304, branch `feat/muscle-freshness`). No shape change from the D304 contract: no field renamed, removed or retyped, no new route, no migration. **Behaviour:** `GET /v1/days/{day}` always has the key `muscles`: `null` while the account has no completed session, else the 18 muscles in the vocabulary's order, on scored and unscored days alike. It is evaluated at the request time for today and at the next local midnight for any other day, so a past day never shows a later set. A working set is a completed set, not a warm-up, of a **completed** session (an in-progress or discarded session counts nowhere), with the exercise's **current** muscle tags. The model (SCORING.md → Muscle freshness): primary × 1, secondary × ½, a set of a `cardio` exercise × 0.3, a decay per muscle size (τ 24 h + 24 h × the muscle's relative mass: quads 48 h, forearms 28.8 h) over 14 days, and ten primary working sets leave the muscle at 40; reps and weight do not count. `sets_7d` counts each set once, secondary included; `last_trained_at` looks back 90 days (the 2026-11-30 entry). Computed on read: no stored number moves, `GET /v1/model` is unchanged. **Old builds:** ignore the key. **The app:** decode `muscles` as optional (an older server omits it) and show `null` as "no session yet"; key the muscle map on `muscle`, not on the position. **Swift:** no new types; the comment on `DayDetail.muscles` says "served". The excerpt under `GET /v1/days/{day}` is now a checked `json` block. |
| 2026-11-27 | **[Net energy](#net-energy-dailyscoreenergy) is served** (D304, D310, branch `feat/net-energy`). `GET /v1/days` and `GET /v1/days/{day}` assemble `DailyScore.energy` from diary intake and the stored active and measured resting totals. Migration 0076 adds the nullable resting total. A never-scored day has `energy: null`. The `missing` array is in lexicographic order. The estimated resting source needs the profile weight and a consent to a policy version that names it, the measured one the `basal_energy` sync behind `sync.fitness_types`: until both ship, every day has `resting` in `missing` and `net_kcal: null`. **The app:** decode `energy` as before (optional); show the "resting energy missing" state. |
| 2026-11-27 | **The Fitness contract: goal, sex and weight, training load, net energy, the Fitness tiles** (D304; platform PR `api: goal, training load, net energy and the Fitness tiles (contract)`, branch `docs/fitness-contract`; the head-architect's brief of 2026-11-27, no `API_REQUESTS.md` entry). Additive; docs only, so the app can build it before the server has it: no v1 field renamed, removed or retyped, no new route. **`GET`/`PATCH /v1/me`:** `User.goal` (`health`, `endurance`, `strength`, `body_composition`, `performance`, or `null`; **open** in responses, `PATCH` accepts the five or `null`), `sex` (`female`, `male`, `unspecified`, `null`; closed), `weight_kg` (one decimal, `PATCH` 25–350, `null` clears the manual weigh-in), `weight_source` (`manual`, `healthkit`; closed), `weight_measured_at`; `UserPatch` gains `goal`, `sex`, `weight_kg` (absent leaves a field alone, `null` clears it, a value outside the lists or the range is `422`; **a body with `sex` or `weight_kg` (a value or `null`) needs a consent to a policy version that names them, else `403 consent_required` and the whole request is refused**, `goal` is not gated; **the app sends them only when the last `GET /v1/me` had the key `goal`**, because today's server answers `400` to unknown fields and applies nothing, and the implementing server always sends the key, `null` or a value); **the newest weigh-in wins**, a HealthKit `body_mass` sample measured after a manual entry replaces it and a manual entry replaces older readings, with no manual pin. `goal` is the app-wide goal and `GoalProfile.goal` stays the Nutrition pilot's plan goal and wins for nutrition targets; a table maps the one to the other for pre-filling, and neither writes the other. `N2RProfile` keeps its own `sex` and `body_mass_kg`. **`POST /v1/sync`:** `Sample.type` gains `basal_energy` (kcal), `heart_rate_recovery` (bpm) and `body_mass` (kg) for every account. They are stored only while the flag `sync.fitness_types` is on for the account **and** its consent is to a policy version that names them, and counted `ignored.samples.unknown_type` otherwise (never an error; an ignored sample is lost, the anchor moves on; a `cursor` for one of the three streams is skipped like the pilot's `body_mass` cursor). A source that sends only `body_mass` is not listed in `User.sources`. **`GET /v1/config`:** the new flag `flags["sync.fitness_types"]`; the app sends the three types only while it is `true` (the anchor loss is the reason for the flag). `UserSource.samples_7d` gains the keys `basal_energy`, `heart_rate_recovery`, `body_mass` (an open set); in `kinds`, `basal_energy` is `energy`, `heart_rate_recovery` is `hr` and `body_mass` adds none (the closed `kinds` enum does not change). **`GET /v1/days`, `GET /v1/days/{day}`:** `DailyScore.training_load` (`TrainingLoad`: `cardio` and `muscular`, each a `LoadPart` with `acute_7d`, `chronic_28d_weekly`, `ratio`, `optimal_low`, `optimal_high`, `state` `below`/`optimal`/`above` (closed, `null` below 21 days of data), `days_with_data`, `window_days`; computed on read, not the pilot's `CoachingBriefing.training_load`, which stays), `DailyScore.energy` (`DayEnergy`: `intake_kcal`, `active_kcal`, `resting_kcal`, `resting_source` `healthkit`/`estimated`, `net_kcal`, `missing` (`intake`/`active`/`resting`), `confidence` `high`/`medium`/`low`, `partial_day`; assembled on read), `vo2max`, `vo2max_delta_7d`, `hrr_bpm`, `active_min`, and `DayDetail.muscles` (`[MuscleFreshness]?`: the 18 muscles, `freshness` 0–100, `state` `fresh`/`recovering`/`fatigued` (closed), `last_trained_at`, `sets_7d`). **Behaviour:** none yet. **Old builds:** ignore every new field and send none of the new sample types. **The app:** decode every new field as optional; build the goal step, the Profile sheet and the Fitness and net-energy screens against fixtures now; show an unknown `goal` like `null`; ask for the new HealthKit permissions and send the new sample types only in the build that ships with the bundled privacy update **and only while `flags["sync.fitness_types"]` is `true`**; send `goal`, `sex` and `weight_*` only when the last `GET /v1/me` had the key `goal`. **Privacy (not in this change):** resting (basal) energy, heart-rate recovery and body mass from Apple Health, and the profile's sex, weight and goal, are not in the current policy (2026-10-26). They go into one bundled privacy update later: the text, `PRIVACY_POLICY_VERSION`, the consent screen's type list and App Store App Privacy. That update is the **next** privacy version after the pending one (#252), made when the sync-types PR (implementation step 3) is ready, and not part of #228 or #252; until then `sync.fitness_types` stays off, the server stores none of the three sample types, and a `PATCH` with `sex` or `weight_kg` gets `403 consent_required`. **Swift:** `UserGoal` (open, a struct), `Sex`, `WeightSource`, `TrainingLoad`, `LoadPart`, `LoadState`, `DayEnergy`, `RestingSource`, `EnergyPart`, `EnergyConfidence`, `MuscleFreshness`, `FreshnessState`; `User.goal`, `.sex`, `.weightKg`, `.weightSource`, `.weightMeasuredAt`; `UserPatch.goal`, `.sex`, `.weightKg` (double optionals); `DailyScore.trainingLoad`, `.energy`, `.vo2max`, `.vo2maxDelta7D`, `.hrrBpm`, `.activeMin`; `DayDetail.muscles`; `LoadPart.chronic28DWeekly` (wire `chronic_28d_weekly`). Details: `sex` feeds RYFT Age and the resting-energy estimate, not the training load; rated workouts count in the cardio load on `strain.trimp`'s scale, when they have fewer than 2 heart-rate samples in their window and no `avg_hr`; `training_load` includes today so far; `vo2max_delta_7d` is `null` unless a reading lies within the last 7 days; `confidence` drops one step when `energy_kcal.complete_for_logged_items` is false and `intake_kcal` is rounded to an integer; when HealthKit deletes the `body_mass` sample behind `weight_kg`, the next newest weigh-in takes over, else all three weight fields are `null`. The examples are `http` blocks until the server has the model types. |
| 2026-11-27 | **[The sync button](#the-sync-button-sources-freshness-scores_pending_since-d297-d301) is served: `GET /v1/me/sync` answers `sources`, `freshness`, `scores_pending_since`** (D297, D301; the implementation PR, branch `feat/sync-status`). No shape change from the contract of #258 (`docs: the sync status contract`): no field renamed, removed or retyped, no new route; the three fields are present in every answer, `sources` is never `null` and always holds `healthkit`. **Behaviour:** as the contract says. `healthkit`'s `last_sync_at` is the route's `last_sync_at`; its `status` is `error` with `invite_required` or `consent_required` only while that gate is `on` (in `warn` mode the status stays `ok` and `gate` is set, as before). A provider is listed only while its connection is `connected` or `needs_reauth`, the server serves it and `connect.<provider>` is on for the account; `needs_reauth` is `error`, a delivery waiting to be stored is `pending`. `freshness` is `scores_pending` while `pending_days` holds today or yesterday, a day from today − 30 through today (not after it) queued in the last 10 minutes, or a source is `pending`. **No consent recorded (D301):** scoring now closes the queued days of an account with no consent recorded (while the consent gate is `on`), so they leave `pending_days` and no longer hold `freshness`; they are not scored. An account that consented to an older policy is still scored: its `healthkit` source shows `consent_required` meanwhile, and nothing is closed. The cache stays 10 s. **Old apps:** ignore the fields. **The app:** nothing new; keep the fallback for an older server. The four examples under the section are typed now. |
| 2026-11-27 | **[Recovery without a watch](#recovery-without-a-watch--check-ins-and-session-rpe-d291d295-d298-d299): served** (D291–D295, D298, D299; platform PR #260, branch `feat/no-watch-recovery`; implements the contract of 2026-11-26). Additive: no v1 field renamed, removed or retyped; the shapes of the 2026-11-26 entry are unchanged, and the examples are now typed `json` blocks checked against the Go types. **Now served:** `PUT`/`GET`/`DELETE /v1/recovery/checkins/{date}`, `GET /v1/recovery/checkins?from&to`, `GET /v1/recovery/status`, `PUT`/`DELETE /v1/workouts/{id}/rpe`, `CoachingBriefing.recovery`, the check-in path of `readiness` (with `LOW_RECOVERY_UNEXPLAINED` and the new `readiness_reasons`) and the rated workout in the coaching training load. **Flag:** all of it behind `recovery.checkin` (migration 0066 inserts it enabled at 0 %: allow-listed testers only, and only after a published privacy version names the check-in; until then no account has it). **Observable on every account, whatever the flag:** `CoachingBriefing.readiness_display` is on every briefing (equals `readiness`, except `AUTONOMIC_FATIGUE` is shown as `LOW_RECOVERY_UNEXPLAINED`; `readiness` is unchanged); `N2RScore.bedtime_source` (`expected`/`wearable`/`checkin`, closed) is on every N2R with a `bedtime`; `Workout.session_rpe`/`session_rpe_load` show a stored rating (omitted without one). **Model:** `GET /v1/model` lists version **2026.11.1** (its changelog entry names the check-in and the session RPE); no stored daily score changes. A model bump rescores stored check-ins at the next `POST /v1/recompute` of the account (best effort: it never fails the recompute). **Migrations:** 0064 (`recovery_checkins`: one row per account and wake day), 0065 (`workout_ratings`, keyed to the workout's owner), 0066 (the flag row). Account deletion, merge and the export cover the new tables. **Behaviour the app can observe (D298, D299):** the flag is a kill switch for counting, not for showing: while it is off, the status, the readiness path, the training load, the N2R bedtime and `n2r_bedtime_applied` ignore check-ins and ratings, but `GET /v1/recovery/checkins`, `GET`/`DELETE /v1/recovery/checkins/{date}`, `DELETE /v1/workouts/{id}/rpe` and `Workout.session_rpe` still show and remove what is stored. Required fields: a missing `tz_offset_sec` or `soreness` in `RecoveryCheckinPut`, or `session_rpe` in `WorkoutRPEPut`, is `422` (not a silent 0 or `false`); a malformed `{id}` on the RPE routes is `400`, as on `GET /v1/workouts/{id}`. One `PUT` rescores the later check-ins within 14 days in the same transaction, so a read after it shows their new `recovery_score`. When a check-in is both 1.5 SD below the user's usual and rated ≤ 4 twice, `readiness_reasons` has `checkin_below_usual` (one reason, never both). `sleep_duration_min` truncates to whole minutes. The personal SD is the sample SD of the prior ratings, floored at 6; `regularity` is `null` when the prior sleep midpoints have no circular mean. `last_caffeine` counts as `journal_late_caffeine` at most 8 h before `bedtime`, and also when it is after `bedtime`. `confounders` are `[]` without `acute_drop` and are those of the save: a meal logged afterwards moves yesterday's N2R at once but the stored `confounders` only at the next rescore (a later check-in, a recompute, a model bump). `suggested_bedtime`/`suggested_wake_time` use the check-ins of the 7 days before today (at least 3), medians taken across midnight on each check-in's own clock. A night with asleep stages (`asleep`, `core`, `deep` or `rem` ending in the night window, local 20:00 to 13:00) or an overnight HRV counts as a wearable night once the day has a recovery, an unspecified `asleep` stage alone included; an `inbed`-only night does not. The rating of a workout counts as load only when heart rate has a reserve (resting and max heart rate known) and no power: a workout with `avg_hr` but no resting heart rate takes the rating; its duration is the workout's moving time. A rating outside 1–10 counts as none. A rating follows its workout: a sync of the same HealthKit workout keeps it, the same-source fold moves it to the copy that stays, and a Train session whose times are edited (its own workout is updated in place) or that scoring attaches to another workout, or back to its own, takes it along; a HealthKit deletion of the workout deletes it. **Old builds:** unchanged (ignore the new fields; never call the routes). **The app:** as the 2026-11-26 entry; key readiness copy on `readiness_display`; read an absent `bedtime_source` as unknown. **Swift:** no new types; the mirror's comments now say "served"; `CoachingBriefing.recovery` (`RecoveryStatus?`), `.readinessDisplay` (`String?`) and `N2RScore.bedtimeSource` (`String?`) belong to the app's own briefing types. |
| 2026-11-27 | **[The sync button](#the-sync-button-sources-freshness-scores_pending_since-d297-d301): `GET /v1/me/sync` gains `sources`, `freshness`, `scores_pending_since`** (D297; platform PR `docs: the sync status contract`, branch `docs/sync-status-contract`; the head-architect's brief of 2026-11-27). Additive; docs only, so the app can build it before the server has it: no v1 field renamed, removed or retyped, no new route. **Fields:** `sources` (`[SyncSource]`: `source`, an open set, `healthkit` or a provider id; `last_sync_at`; `status` `ok`/`pending`/`error`, closed; `reason`, an open set, `needs_reauth`/`consent_required`/`invite_required`); `freshness` (`current`/`scores_pending`, closed: `scores_pending` when today's scores and readiness do not include stored data yet, i.e. `pending_days` holds today or yesterday, or a day of the last 30 queued in the last 10 minutes, or a source is `pending`); `scores_pending_since` (timestamp?; a re-queued day restarts it). **Not tracked:** the N2R morning baseline, the coaching briefing built on it, and the pilot's partner deliveries follow within one 15-minute pass. The brief's names map onto the contract's conventions: `synced_at` is the existing `last_sync_at`, `last_sync_utc` is `last_sync_at` (every time here is UTC), `OK`/`PENDING`/`ERROR` are lower case, and `data_freshness` is `freshness` with only what the server knows (`UP_TO_DATE` and `STALE` are the app's 30-minute rule, `SYNCING_CLOUD` is `scores_pending`). **Behaviour:** none yet. A provider is listed only while its connection is `connected` or `needs_reauth`, the server serves it and its flag `connect.<provider>` is on for the account, so Garmin and Suunto stay absent until Connections is served. The coaching pilot's partner links are not sources. `POST /v1/sync` does not change and does not wait for scoring. **Old builds:** ignore the new fields. **The app:** the five-step rule under The sync button: after a sync, poll this route no sooner than `max(expected_within_sec, 10)` s, at that interval, for at most 3 minutes, then once at the next foreground or silent push; reload today and the briefing when `freshness` turns `current`, and only then turn the button green. Read absent fields as an older server (`freshness` from `pending_days` holding a day of the last 30). **Swift:** `SyncFreshness`, `SyncSourceStatus`, `SyncSource`; `SyncStatus.sources`, `.freshness`, `.scoresPendingSince`. The examples are `http` blocks until the server has the model types. |
| 2026-11-27 | **[Nutrition food selection](#nutrition-food-selection): BLS 4.0 foods and a staple tie-break** (D296; platform PR `nutrition-etl: the full BLS 4.0 catalog with German names`, branch `feat/nutrition-bls-full`). No shape change: no field is added, renamed, removed or retyped. **Behaviour:** once the operator imports it, the catalog gains about 7,140 generic foods from the Bundeslebensmittelschlüssel 4.0, each with a German name, an English name and curated search synonyms as aliases (`Karotte` finds `Möhre, roh`). They have no household portions, only `reference_portion` (100 g). `sources[].attribution` names the Max Rubner-Institut (CC BY 4.0), as for the three BLS staples. Ranking: when two foods tie on match quality, a curated staple now ranks first (migration 0061). Before, the caller's market decided, so an exact German BLS name could outrank the staple whose alias it equals. **Old builds** see more German results and nothing else. **The app:** show the source attribution as for the BLS staples, and name the BLS on the About or licences screen (wording in D296). **Swift:** none. |
| 2026-11-26 | **[Recovery without a watch](#recovery-without-a-watch--check-ins-and-session-rpe-d291d295-not-served-yet)** (D291–D295; platform PR `docs: the no-watch recovery contract`, branch `docs/no-watch-recovery-contract`; the head-architect's brief of 2026-11-26). Additive; docs only, so the app can build it before the server has it: no v1 field renamed, removed or retyped. **New routes:** `PUT /v1/recovery/checkins/{date}` (an idempotent upsert per wake day, body `RecoveryCheckinPut`: `bedtime`, `wake_time`, `tz_offset_sec`, `perceived_sleep_quality` and `perceived_freshness` 1–10, `soreness`; 14 days back; `200 RecoveryCheckin`), `GET /v1/recovery/checkins?from&to` (`/v1/days` semantics, ≤ 400 days; the export), `GET`/`DELETE /v1/recovery/checkins/{date}` (`DELETE` `204`, idempotent), `GET /v1/recovery/status` (`RecoveryStatus`: `source` `wearable`/`checkin`/`none`, `confidence` `high`/`medium`/`low`/`null`, `needs_checkin`, the pre-fill `suggested_bedtime`/`suggested_wake_time` with `suggestion_basis`; all three enums closed), `PUT`/`DELETE /v1/workouts/{id}/rpe` (body `WorkoutRPEPut` `{session_rpe}`, 1–10 in halves; `200 Workout`). **Fields:** `Workout.session_rpe` (number?) and `session_rpe_load` (int?, minutes × RPE), omitted without a rating, read-only; `CoachingBriefing.recovery` (`RecoveryStatus?`, `null` while the flag is off); `N2RScore.bedtime_source` (`expected`/`wearable`/`checkin`, closed; absent before). **Values:** `CoachingBriefing.readiness` gains `LOW_RECOVERY_UNEXPLAINED` (a check-in well below the user's usual with no lifestyle explanation; treat unknown values as `UNKNOWN`), and `readiness_reasons` gains `checkin_below_usual`, `checkin_low_quality_and_freshness`, `soreness_reported` and the `journal_*` confounders (including `journal_sick`, `journal_travel`, `journal_work_stress`); `CoachingBriefing.readiness_display` (string, the neutral name to show: `readiness`, with `AUTONOMIC_FATIGUE` shown as `LOW_RECOVERY_UNEXPLAINED`; `readiness` unchanged). **Decided 2026-11-27** (the user, D291–D294): the Today ring shows a check-in's `recovery_score`, marked as estimated from `source`/`confidence`, while `DailyScore.recovery` stays wearable-only; RPE feeds no day strain; soreness has zero weight; sick, travel and work stress explain a drop; no special case for sleep-only trackers; hand-typed sleep stays counted as measured; Apple's effort score is not read; testers by the allow-list only. **Flag:** `recovery.checkin`, enabled at 0 %; off: the writes and the status `404` without a `code`, reads and deletes keep working. **Codes:** none new; `consent_required` on both writes (`warn` acts as `on`). **Behaviour:** none on this date; served from 2026-11-27 (the entry above: migrations 0064–0066, model 2026.11.1 in `GET /v1/model`), which counts a rated workout without heart rate or power in the coaching training load as Banister's TRIMP with `session_rpe / 10` as the reserve fraction (60 min at 8: 151); day strain does not change. One rule, the **wearable night** (asleep stages or overnight HRV, and a recovery), decides the tiers, `needs_checkin`, `superseded` and the readiness path. The flag is a kill switch: while off, stored check-ins and ratings count nowhere. A `404` without a `code` from these routes means "hide the feature", never "drop local data". **Old builds:** ignore the new fields and never call the routes. **The app:** show the check-in when `needs_checkin`; pre-fill it from the suggestions; send `tz_offset_sec` for the wake time; show `superseded` check-ins as history only; with `source` `checkin`, fill the Today ring from `RecoveryStatus.recovery_score` and mark it as estimated; ask for the RPE on a workout without heart rate (a Train session: `Session.workout_id`); key readiness copy on `readiness_display` (fallback `readiness`); copy never names a physiological cause. **Swift:** `RecoverySource`, `RecoveryConfidence`, `SuggestionBasis`, `RecoveryCheckinPut`, `RecoveryComponents`, `RecoveryCheckin`, `RecoveryStatus`, `WorkoutRPEPut`; `Workout.sessionRpe`, `.sessionRpeLoad`. The examples were `http` blocks until the server had the model types (typed `json` blocks from 2026-11-27). |
| 2026-11-23 | **Connections** (D257; platform PR `docs: the Connections contract`, branch `connect/contract`; head-architect's brief of 2026-11-23, no `API_REQUESTS.md` entry). Additive; docs only, so the app can build it before the server has it: no v1 field renamed, removed or retyped. **New:** [Connections](#connections--direct-sources-d257-not-served-yet), a direct link to a provider's own service (`{provider}` a path parameter, an open id `^[a-z][a-z0-9]{1,31}$`; the first is `garmin`, `fake` is compose only): `GET /v1/me/connections` (`{connections: [Connection], available: [AvailableConnection]}`; `Connection` = `provider`, `status` `connected` / `needs_reauth` / `revoked` (closed), `connected_at`, `last_data_at?`, `provides` (the `kinds` vocabulary), `history` (`none`, open: unknown reads as `none`), `provider_user_id?` and `permissions` (open, the provider's words; `null` and `[]` when `revoked`); `available[].accepting` `false` at the provider's user cap, always `true` for a reconnect; `available` is authoritative, not the flag); `POST /v1/me/connections/{provider}/start` (no body → `{authorize_url, expires_at}`, 10 minutes, opaque, opened in `ASWebAuthenticationSession` with the scheme `ryft`; consent with `warn` acting as `on`, then `404 unknown_provider`, then `409 connection_limit`; its own budget, bursts of 5 then one a minute; a reconnect changes nothing until its confirm); `GET /v1/connect/{provider}/callback` (the provider's redirect, no bearer, no App Attest, no gates; always `302` to `ryft://connect/{provider}?status=ok|denied|expired|error` (closed), `&ticket=<32 lowercase hex>` with `ok` only; no token, code, provider user id or health value in the URL); `POST /v1/me/connections/{provider}/confirm` (`{ticket}` → `200 Connection`; only the confirm connects; a repeat answers `200` until 10 minutes after the callback, then `410 connect_expired`; `409 connect_ticket_invalid` (also a repeat once that connection has ended: moved, replaced, removed at the provider or disconnected); a consent refusal leaves the ticket usable; a different provider account replaces the live connection and deletes its data; a provider account connected to another RYFT account moves here and ends there as `revoked`); `DELETE /v1/me/connections/{provider}` (`{status: "disconnected", deregistered: bool?, data_deleted: true}`; idempotent; works whether or not the provider is served or its flag is on; exempt from App Attest and the beta gate, like `DELETE /v1/me/consent`; `deregistered`/`connections_deregistered` `false` also when another RYFT account holds that provider account live, a grant waiting for its confirm counts as something to end). **Cap:** never counts the caller's own open states (at most 3 per account and provider), pending grant or connection. **Flag off at confirm:** `404 unknown_provider`, the pending grant handled as an expired one; `unknown` is a reserved provider id. **Data when a connection ends** (disconnect, removed at the provider, moved to another RYFT account, replaced by another provider account, account deletion): everything received through it is deleted (samples, sleep, waiting records, the `direct` source entry; the tokens after the provider's deregistration, retried 30 days) and the touched days are rescored; the same vendor's Apple Health data and every other source stay; a `revoked` entry (no provider user id, no permissions) is listed 90 days. Deliveries while the consent is not to the policy in force are dropped, not stored. **Fields:** `DELETE /v1/me` → `connections_deregistered` (`bool?`: `null` none to end, `false` retried in the background); `User.sources[].origin` (`healthkit` | `direct`, closed; absent = `healthkit`; a direct source is named by the provider's display name, `bundle_id: null`); `Sample.type` `hrv_rmssd` (ms), also a new `samples_7d` key, accepted from `POST /v1/sync` too (an older server counts it `unknown_type`; Apple Health has no RMSSD, so the app sends none); `coverage.sleep_origin` (`healthkit` | `direct` | `null`) and `coverage.hrv_metric` (`sdnn` | `rmssd` | `null`; absent with an HRV = `sdnn`), both closed. **Flag:** `connect.garmin`, shipped enabled at 0 % (testers by the allow-list), gating `available`, start and confirm. **Codes** (Errors' `code` table, the status table's `403`, `404`, `409` rows and a new `410` row): `unknown_provider` (`404`), `connection_limit` (`409`), `connect_ticket_invalid` (`409`), `connect_expired` (`410`), and `merge_has_connections` (`409`, admin merge only); `consent_required` on start and confirm. **Behaviour:** none yet. With the platform PR `connect/foundation` the routes, `origin`, `hrv_rmssd`, `connections_deregistered`, the flag and the codes are served, and sync records whose `source` starts with the reserved `ryft-direct-` are counted `unknown_type`; production serves no provider until phase 2 (`available: []`, start `404 unknown_provider`). With the platform PR `connect/scoring` (a model version, a rescore) `coverage` is built for the first time with `sleep_origin` and `hrv_metric`; `hrv_ms`, `hrv_baseline_ms`, `baseline_hrv_days` and `hrv_readings` are in the day's metric, a baseline per metric (a change of metric is `short_history` for 7 nights), a direct night beats the same vendor's Apple Health night, and `GET /v1/trends?metric=hrv` serves only the newest day's metric. Conventions → Auth, Rate limits, Units and App Attest → Exempt name the new routes. **Old builds:** they ignore the new fields and never call the routes; a `hrv_ms` in RMSSD on a connected account reads as an HRV like any other (only allow-listed testers have one). **The app:** offer Connect from `available` only (an id this build knows; `404` without a `code`: hide every entry); data card, start, the sheet, confirm at once on `ok`; after a `409`/`410` on a repeated confirm read `GET /v1/me/connections`; show `needs_reauth` as Reconnect and `revoked` as removed at the provider; say on Disconnect that it deletes; ask for consent at once after a policy change (deliveries without it are lost); decode `origin`, `sleep_origin`, `hrv_metric`, `connections_deregistered` as optional and never compare HRV across metrics. **Swift:** `SourceOrigin`, `HRVMetric`, `ConnectionStatus`, `Connection`, `AvailableConnection`, `ConnectionsResponse`, `ConnectStart`, `ConnectConfirmPost`, `ConnectionDeleted`, `ConnectCallbackStatus`, `ConnectCallback` (parses the redirect); `UserSource.origin`, `ScoreCoverage.sleepOrigin` and `.hrvMetric`, `AccountDeleted.connectionsDeregistered`; `APIErrorCode` gains `unknownProvider`, `connectionLimit`, `connectTicketInvalid`, `connectExpired`, `mergeHasConnections`. The examples are `http` blocks until the server has the model types (`model.ConnectionsResponse`, `Connection`, `AvailableConnection`, `ConnectStart`, `ConnectConfirmPost`, `ConnectionDeleted`). |
| 2026-11-26 | **[Nutrition export favourites](#nutrition)** (D284). Additive: no v1 field renamed, removed or retyped. `GET /v1/me/nutrition-export` gains an optional `favorites` array (`NutritionFavorite`: `food_id`, `food_name`, `favorited_at`). It is present on the first page (no `after`), as `[]` when there are none, and omitted on later pages. `food_name` is `""` when the food is no longer readable; the ID stays. Entries are ordered by `favorited_at`, then `food_id`. Private foods and goals still go through the account rights process. [Nutrition food selection](#nutrition-food-selection) now describes the broad-query ranking order (staples, whole forms, exact matches, cultivars, other forms) and points its Favourites paragraph at the export. **Old builds** ignore `favorites` and keep working. **Swift:** `NutritionFavorite`; optional `favorites` on `NutritionMealExportPage`. |
| 2026-11-25 | **[Nutrition diary and portability](#nutrition)** (D278–D280). Adds a default-off diary flag, bilingual generic food search, source-backed portions and an authenticated owner-only meal export. Protected Nutrition score and coaching access continues to use `nutrition.enabled`. Under enforcement, HealthKit checks current consent before both write phases. |
| 2026-11-25 | **[Bilingual food suggestions](#nutrition)** (D283). Common German and English generic food suggestions support unambiguous prefixes of at least four normalized characters. |
| 2026-11-25 | **[Nutrition food selection](#nutrition-food-selection)** (D284; platform PR `nutrition: everyday staples, portions and favourites`, branch `feat/nutrition-everyday-catalog`, stacked on #247). Additive: no v1 field renamed, removed or retyped. **Search** (`POST /v1/nutrition/foods/search`): `foods[]` gains optional `subtitle`, `default_portion`, `last_used_portion`, `reference_portion` (each a new `FoodPortionSelection`) and `favorited`; staples rank above derivatives, then favourites and recent use. **Detail** (`GET /v1/nutrition/foods/{id}`): optional `?language=`; the same fields plus `last_used_selection`; `portions[]` ordered by `sort_order` and gaining `is_default`, `sort_order`, optional `portion_key`, `short_label_en`, `short_label_de`; at most one measured default; `sources[]` gain optional `attribution` (BLS, CC BY 4.0). **Meals** (`POST /meals`, `PATCH /meals/{id}`): items take optional `language`; the server computes portion weight and macros. Saved items (`POST`/`PATCH`/`GET /meals`, `GET /meals/{id}`, `GET /v1/me/nutrition-export`) gain optional `portion_label` and `portion_short_label`, which are snapshots; an `item_id`-only PATCH keeps the snapshot. **Favourites**: `PUT`/`DELETE /v1/nutrition/foods/{id}/favorite`, `204`, idempotent, account-bound; DELETE works with the flags off. **Old builds** ignore every new field and keep working. **Swift:** `FoodPortionSelection`; optional properties on `FoodSummary`, `FoodDetail`, `FoodPortion`, `FoodSource`, `NutritionMealItemInput` and `NutritionMealItem`. |
| 2026-11-25 | **Nutrition score consent** (D277). Daily and range summaries require current consent for freshly derived scores. Owner totals, retained meal records and deletions remain accessible under the Nutrition flag. |
| 2026-11-24 | **Training-to-Nutrition coaching** (D271). Signed-in goal profiles, planned sessions and feedback, daily briefing, additive HealthKit metadata and consent-scoped partner ingestion. Operator-only aggregate evaluation. |
| 2026-11-24 | **[Nutrition-to-Recovery](#nutrition-to-recovery)** (D268). Adds account opt-in, contextual scoring in daily summaries and current guidance. |
| 2026-11-24 | **Nutrition Score** (D266). Nutrition daily and range summaries report versioned quality and CGM subscores, ten components, per-meal impact and the optional timing penalty. Additive CGM upload/deletion and private food quality profiles. Examples in the [Nutrition contract](architecture/nutrition/04-api-contracts.md#nutrition-score). |
| 2026-11-24 | **[Nutrition API](#nutrition)** (D265). Gated catalog, search, barcode, private foods, submissions, meals with historical snapshots, daily summaries and goals. Additive endpoints and the `nutrition.enabled` flag. |
| 2026-11-20 | **Admin only: an unbound invite code's `note` expires; a deleted account leaves the flags' allow-lists** (D249; platform PR `store: deletion removes allow-list entries; invite notes expire`). `GET /v1/admin/invites`: the `note` of an unbound code is now `""` 30 days after the code could no longer be redeemed (revoked, expired or used up), as a bound code's already was; its `status` and `revoked_at` don't change. `GET /v1/admin/flags`: `allow_user_ids` no longer holds the id of a deleted account (`DELETE /v1/me` and the admin deletion remove it; migration 0038 removed those of earlier deletions). **Fields:** none added, renamed or removed. **The app:** nothing; it never calls `/v1/admin/*`, and `GET /v1/config` answers as before. **Swift:** none. |
| 2026-11-20 | **App Attest: the server (mode off)** (D247; platform PR `api: App Attest, the server (mode off)`; answers the app's `API_REQUESTS.md` → App Attest AA1–AA4). Additive; no v1 field renamed, removed or retyped. **Served:** `POST /v1/app-attest/challenge`, `POST /v1/app-attest/keys` and `POST /v1/app-attest/token` exist now, but answer only where the server has its token key; without it they answer `501`, which the app treats like the `404` without a `code` (not live, no header). Production ships in mode `off` without the token key, so it answers `501` until the `warn` PR sets it (after the privacy text names App Attest); local compose answers `501`. **Modes:** `off` doesn't read `X-RYFT-App-Token` and logs nothing; `warn` serves and logs a request without a valid token; `on` refuses it with `403 app_attest_required`; never `off` → `on`. **Codes:** `app_attest_required` (`403`), `app_attest_challenge_invalid` (`422`), `app_attest_invalid` (`422`), `app_attest_key_unknown` (`404`) join Errors' `code` table and the status table's `403`, `404` and `422` rows (they were a paragraph); the `invite_required` row's list of routes gains the three App Attest routes (outside the beta gate). **AA1:** Conventions → App build: the optional request header `X-RYFT-App-Build: <CFBundleVersion>`, `^[0-9]+(\.[0-9]+){0,3}$`, at most 24 characters; a missing or malformed value is ignored and never refused; written only into the App Attest warn line, never a metric label. **AA2:** `GET /v1/config` → `app_attest` (`"off"`, `"warn"` or `"on"`, closed, always present): the app may skip the challenge probe under `"off"`; a `501` or `404` from the challenge route stays authoritative; under `"on"` the config read itself needs a token. **AA3:** `ttl_sec` is 3600 today and never below 600; the app renews with under `min(300, ttl_sec / 2)` seconds left (it said 5 minutes). **AA4:** the three routes' `error` texts are fixed sentences and never echo `challenge`, `key_id`, `assertion`, `attestation` or a token. **Development attestations:** production only on every server (D247): `APP_ATTEST_ENVIRONMENTS` is gone from step 7, and a development attestation is `422 app_attest_invalid`. **Examples:** the three routes' bodies are type-checked `json` blocks now (`AppAttestChallenge`, `AppAttestKeyPost`, `AppAttestKey`, `AppAttestTokenPost`, `AppAttestToken`), the `http` exchanges keep the headers; a request with both headers is shown. **Behaviour:** none for the app in production until the token key is set; `GET /v1/config` gains a field. **Old builds:** they ignore `app_attest` and see `501` where they saw `404`, which D245 already told them to treat alike. **The app:** send `X-RYFT-App-Build` on every request; decode `app_attest` as optional (missing or unknown: probe as before); renew by `min(300, ttl_sec / 2)`. **Swift:** `RemoteConfig.appAttest: String`; `APIErrorCode` gains `appAttestRequired`, `appAttestChallengeInvalid`, `appAttestInvalid`, `appAttestKeyUnknown` (the comment after the enum is replaced); the `AppAttestToken.ttlSec` comment states the floor. |
| 2026-11-19 | **Docs only: no Kubernetes stack any more** (D246; platform PR `remove: Kubernetes, Argo CD, Vault, admission, AWS (D3)`). Conventions → Base URLs loses its last sentence: the Kubernetes manifests, whose Ingress served both services on one host, are deleted. Production stays `https://api.ryftlab.de` and `https://ingest.ryftlab.de`, local compose `:8082` and `:8081`. **Behaviour:** none; no route, field, status or `code` changes. **The app:** nothing. **Swift:** none. |
| 2026-11-19 | **App Attest: the contract, not served yet** (D245; platform PR `docs: the App Attest contract`; the user's decision of 2026-11-19, no `API_REQUESTS.md` entry). Additive; docs only, so the app can build it before the server has it. **New:** Conventions → [App Attest](#app-attest): `POST /v1/app-attest/challenge` (`200 {challenge, expires_at}`: opaque, single use, 5 minutes, for the account), `POST /v1/app-attest/keys` (`{key_id, attestation, challenge}` → `201 {key_id}`; Apple's attestation checks, production attestations only on the production servers), `POST /v1/app-attest/token` (`{key_id, challenge, assertion}` → `200 {token, expires_at, ttl_sec}`, one hour; the assertion's counter must rise); the request header `X-RYFT-App-Token` on every request to both hosts; the byte-exact rules (`clientDataHash` = SHA-256 of the challenge string's UTF-8 bytes for both steps; `key_id` and the CBOR blobs in standard base64). **Codes** (Errors → App Attest; not in the `code` table until the server sends them): `app_attest_required` (`403` on every route the check covers: get a new token, send again once), `app_attest_challenge_invalid` (`422`), `app_attest_invalid` (`422`), `app_attest_key_unknown` (`404`, `POST /v1/app-attest/token` only). **Exempt:** the health paths, `POST /internal/tick`, all of `/v1/admin/*`, the three App Attest routes, `DELETE /v1/me`, `POST /v1/me/apple-authorization`, `DELETE /v1/me/consent`, `DELETE /v1/devices/{id}/push`, `POST /v1/feedback`, and the accounts in `APP_ATTEST_EXEMPT_USERS` (the smoke user). **Behaviour:** none yet. Today `POST /v1/app-attest/challenge` is `404` and the header is ignored; the server's PR ships in mode `off` (served, header not read), then `warn` (served, logged), then `on` (`403 app_attest_required`), each a one-line PR; until the privacy text names App Attest the routes answer `501`. **Old builds:** nothing changes under `off` and `warn`; under `on` they get a `403` with a `code` they don't know (read as no `code`, never a sign-out) and drop their queued Train writes (`PUT /v1/sessions/{id}`, `POST /v1/sessions/{id}/complete`), so `on` waits until the `warn` lines show no request without a token from an app build for 7 days. **The app:** attest once per account and install after sign-in (only after `POST /v1/app-attest/challenge` answered `200`; `404` or `501`: no header, try at the next launch), get a token, send it on every request, renew it with 5 minutes left by `ttl_sec`, on `app_attest_required` get a new one once and keep the refused write queued (never drop it, never commit its HealthKit anchor), on `app_attest_key_unknown` attest again, one renewal per account and key at a time (refused requests wait for it), no header without App Attest; set the App Attest entitlement to `production`. **Swift:** `AppAttestChallenge`, `AppAttestKeyPost`, `AppAttestKey`, `AppAttestTokenPost`, `AppAttestToken`; the four `APIErrorCode` cases join the mirror with the server's PR (the app may add them now). The examples are `http` blocks until the server has the model types (D245). |
| 2026-11-18 | **The per-address limit is enforced by api and ingest on GCP** (D53, D240; platform PR `backend: the per-IP limit in api and ingest`). Documentation of behaviour that held on EKS and is true again on Cloud Run; the values and the answer are unchanged. Each client address (an IPv6 address by its /64) gets 20 requests a second, bursts of 50, counted per instance, before any token is checked, on every route of `https://api.ryftlab.de` and `https://ingest.ryftlab.de` except the health paths (`/health/live`, `/health/ready`). Over it: `429` with the plain-text body `Too Many Requests` (`text/plain; charset=utf-8`; no JSON and no `request_id` in the body, `X-Request-ID` and the response headers as on every answer, no CORS headers), `Retry-After` (the delay rounded up, at least 1: usually 1) and `X-Retry-In` (the delay as a Go duration, e.g. `37.5ms`; informative). The limit ran in Traefik at the edge and now runs in the services, so Conventions → Rate limits names it, and Errors → `429` and Admin routes → CORS no longer say "the edge"; a preflight counts like any request. **Fields:** none added, renamed or removed. **The app:** nothing; it already handles a non-JSON `429` with `Retry-After`. **Swift:** none. |
| 2026-11-16 | **Product analytics: `GET /v1/config` → `analytics` and the flag `analytics.enabled`** (D231; platform PR `config: analytics`). Additive. **Fields:** `RemoteConfig.analytics`, always present: `{"host": "https://eu.i.posthog.com", "project_key": "phc_…"}` (PostHog EU Cloud), or `null` while the server has no project key (until the operator stores it, and in local compose). **Flag:** `analytics.enabled`, shipped enabled at 0 %: on only for allow-listed testers, like `train.import`. The two are independent; nothing else changes. **The app:** decode `analytics` as optional; send events only while `flags["analytics.enabled"]` is `true`, `analytics` is not `null` and the user opted in (off by default); take the host and the key from the newest config, never from the build, and never log the key; when any of the three stops holding, stop sending and drop the queue. The event list, the pseudonymous identifier and the opt-in are the app's analytics plan (decisions 4–6). **Swift:** `AnalyticsConfig`, `RemoteConfig.analytics`. |
| 2026-11-16 | **Docs only: the privacy policy is published in English only** (web D18; platform PR `web: english only`). `GET /v1/config` → `privacy_policy_url` is unchanged (`https://ryftlab.de/privacy`); its note said "in German and English" and now says English. The site's German pages are gone; `/de`, `/de/privacy`, `/de/terms` and `/de/impressum`, which older app builds link, answer `301` to the English page. **Fields:** none added, renamed or removed; `privacy_policy_version` is unchanged (`2026-10-26`). **The app:** nothing required; a build that links `/de/…` lands on the English page. **Swift:** none. |
| 2026-11-15 | **Health paths for Cloud Run: `GET /health/live` and `GET /health/ready`** (D220; platform PR A2). Every service also answers `/health/live` (`200 {"status":"ok"}`, from the moment it listens) and `/health/ready` (`200 {"status":"ready"}`, or `503`), with the handlers of `/healthz` and `/readyz`, which stay for local compose. On Cloud Run the ready paths answer `503 {"error":"not ready"}` without `Retry-After` and without the cause, reused for 5 s; locally the body keeps its cause (api's and ingest's unchanged; scoring's and notify's with `status` and `checks`; Endpoints → Health). `/metrics` isn't served on Cloud Run. One new `503` cause for every route: during a cold start a request waits up to 5 s for the service to reach its database, then gets `503 {"error":"temporarily unavailable, send the request again"}` with `Retry-After: 5`, the shape and handling of every other `503`. HTTP/2 (h2c) end to end on Cloud Run keeps the 32 MiB sync unchanged. **Fields:** none added, renamed or removed in `/v1`. **The app:** nothing; its existing `503` retry covers the cold start. **Swift:** none. |
| 2026-11-14 | **Two hosts in production: the sync moves to `https://ingest.ryftlab.de`** (D217; platform PR A1, the move to Cloud Run). `POST /v1/sync` is served at **`https://ingest.ryftlab.de`**, every other route stays at **`https://api.ryftlab.de`** (Conventions → Base URLs); this replaces "for both services" in the D213 entry below. A Cloud Run domain mapping points one host at one service and cannot route `/v1/sync` to ingest by path. The api host answers `404` to `POST /v1/sync` (unknown route), the ingest host `404` to every other `/v1/*` route. Neither host is served until the GCP runbook has run (D217). Local compose is unchanged: ingest on `:8081`, api on `:8082`. The health paths for Cloud Run (`/health/live`, `/health/ready`) come in a later entry (PR A2). Nothing else in the contract changes: paths, bodies, statuses, `code`s, limits (32 MiB for a sync), timeouts and headers are as before. **Fields:** none added, renamed or removed. **The app:** a build configured with both URLs, `https://api.ryftlab.de` and `https://ingest.ryftlab.de`, that sends `POST /v1/sync` to the ingest URL and every other request to the api URL; the ingest URL is no longer optional in production (a build that falls back to the api URL for the sync gets `404` on every sync). **Swift:** none (no type changes; the URLs are configuration). |
| 2026-11-14 | **The domain is `ryftlab.de`, a hard cut** (D213; platform PR #161, the rebuild). The base URL is now **`https://api.ryftlab.de`** for both services (ingest's `POST /v1/sync` and everything else); `api.ryftapp.de` is not served any more: no alias, no redirect, no AASA on the old domain. Every URL the server emits moves with it: `privacy_policy_url` in `GET /v1/config` is `https://ryftlab.de/privacy`; the push payloads' `ryft.url` is `https://ryftlab.de/day/<day>` or `https://ryftlab.de/train/session/<id>`; an invite's `link` is `https://ryftlab.de/invite/<code>`; the operator's page and the CORS origin are `https://ryftlab.de` (Admin routes → CORS). The examples are updated. **Fields:** none added, renamed or removed; `privacy_policy_version` is unchanged (`2026-10-26`). **The app:** a build whose base URL is `https://api.ryftlab.de` and that accepts only `ryftlab.de` hosts in `ryft.url`, invite links and help links; its associated domains name `ryftlab.de`. Until the site is deployed again (D215), `https://ryftlab.de/...` has no page and no AASA, so these URLs are no universal links and `privacy_policy_url` does not load in a browser; the payload shapes are unchanged. **Swift:** none (no type changes; the base URL is configuration). |
| 2026-11-05 | **Docs only: the operator's page as built** (timkrebs/ryft-platform#128 merged, pinned in #138, confirmed working by the owner on 2026-11-05; no `API_REQUESTS.md` entry, the app is not involved). Admin routes → Routes and who may call them: the "Used by the page" column now matches the page: `GET /v1/admin/audit` is used (an Audit tab, read-only, the default 7 days; it said "not in v1"), flags are read-only and the page shows only the count of allow-listed accounts (the token's answer still carries `allow_user_ids`; flags have no projection), `?emails=1` is sent only while the page's email switch is on, feedback asks 30 days back. Screens → endpoints: the operator page's row lists the audit. `POST /v1/admin/invites`: the page's expiry default (14 days) and its "Never" (no `expires_at`, only without `email`) are said precisely. **Behaviour:** none; no route, field, status or `code` changes. **Swift:** none. |
| 2026-11-05 | **Invites for a person** (the operator's page; the app is not involved): `POST /v1/admin/invites` takes an optional `email` (a bound code has `max_uses` 1 and always expires: 14 days by default, at most 90; `422` otherwise, and `422` while bound invites are unavailable because the Supabase project does not confirm emails or cannot be asked); `BetaInvite` gains `email` (masked unless `?emails=1`), `created_by` (`Actor`), `revoked_at`, `status` (`open` \| `used` \| `expired` \| `revoked`, closed), `link` and `uses_by`; `GET /v1/admin/invites` is still an array; `DELETE /v1/admin/invites/{code}` now **revokes** (`204`, idempotent; the row stays listed) instead of deleting; `POST /v1/me/invite` refuses a revoked code, a bound code whose email is not the account's confirmed one and a code this account has already redeemed (an account whose access the operator removed cannot redeem the same multi-use code again), with the same single `422 "invalid or used code"`, and answers `503` with `Retry-After: 5` for a bound code when the account's email cannot be checked. **Behaviour:** nothing changes for the app, except that `DELETE /v1/admin/invites/{code}` no longer removes the row; codes created before this entry are unbound and list as created by `{"kind": "key", "id": null}`. Old clients ignore every new field. **Swift:** none (`InvitePost` is unchanged and the admin types are not mirrored). |
| 2026-11-05 | **Admin sign-in** (the api side of the operator's page at `https://ryftapp.de/admin`; the app is not involved, so no `API_REQUESTS.md` entry answers to this): a new section [Admin routes (operator only)](#admin-routes-operator-only) documents `/v1/admin/*`, which API.md did not cover before. **Auth:** `/v1/admin/*` accepts the admin key (unchanged) **or** a Supabase access token with `app_metadata.role` `admin`, an allow-list row and a TOTP (`aal2`, `amr` `totp`) at most 12 h old; every other bearer gets one identical `401`; a valid, allow-listed admin without a fresh second factor gets `403` with the new `code` **`mfa_required`** (Errors → `code` table and the `403` row); merge, flag writes, user detail and resync-hint stay key-only (`403` for a token, no `code`); a token whose signing keys or database check is unavailable gets `503` with `Retry-After: 5`; `/v1/admin/*` has a per-address limit (10/s, bursts of 20, `429` with `Retry-After`). **CORS:** only `/v1/admin/*`, only for the origins in `ADMIN_WEB_ORIGINS` (empty = none), `GET, POST, DELETE`, `Authorization`, `Content-Type`, preflight answered without auth, `Max-Age` 600, no credentials, `X-Request-ID` and `Retry-After` exposed. **Audit:** `AuditRecord.actor` (`{kind: key | user, id}`, `Actor`, closed `kind`); `key_fingerprint` stays and is `""` for a user actor. **Token answers:** the users list and the feedback are projections for an operator's token (`AdminUserBrief`, `FeedbackBrief`: no health-derived, device or diagnostic fields); the key's answers are unchanged. **Behaviour:** nothing changes for the app or for key-based scripts, except that a key caller can now get `429` above 10 requests a second per address, the `401` message is `admin key or admin sign-in required`, and the scheme `bearer` in lower case is accepted. Old clients ignore every new field. **Swift:** the closed `code` enum gains `mfa_required` in so many words, but only on `/v1/admin/*`, routes the app never calls, so no app request can receive it; the mirror gains `APIErrorCode.mfaRequired` for completeness; the app needs no change, it never calls `/v1/admin/*` (`APIErrorBody` is unchanged, and the admin types are not mirrored). |
| 2026-11-04 | **Errors: what the client does** (documentation only, behaviour unchanged): Errors → the status table gains a `code` column (the `code`s a status can carry) and a **Do** column with one line per status (`400`, `401`, `403`, `404`, `409`, `413`, `422`, `429`, `500`, `503`), consistent with the app's retry rules (`408`, `429` and `5xx` but `501` are transient; a `4xx` is not retried unchanged). The `When` cells state conditions only; the instructions moved to `Do`. `409` on `PUT /v1/sessions/{id}`: merge the returned `Session` with the local copy by set id (the later `updated_at` wins) and `PUT` the result. `503` When names its causes; a database failure mid-request is a `500`. `429` notes that the edge sends `Retry-After` too and names the feedback and invite limits. No status, `code` or field changed; the `code` enum is still the four values. The sample consent error body shows the real message (`consent to the privacy policy … is required before uploading health data`; it read `consent required`), and the `GET /v1/config` example shows the policy version in force (`2026-10-26`); the messages Errors quotes verbatim are fixed text, every other message stays free text: branch on the status and `code`. Tests check the `code` table, the status table and the quoted messages against the code (the Do wording only for being present). Swift: none (`APIErrorCode`, `APIErrorBody` unchanged). |
| 2026-10-31 | **Coverage and provisional scores** (answers the app's data-quality D2 and D4, `API_REQUESTS.md` → Sync and performance): `DailyScore.coverage` (`ScoreCoverage?`: `sleep_hr_minutes`, `hrv_readings`, `sleep_source`, `hr_source_hours`, `night_complete`, `status` `provisional` \| `final`, closed); `User.sources[].samples_7d` (sample counts per `Sample.type` over the last 7 days, all eight keys on every source). `details.hr_minutes` stays. **Behaviour:** a night is complete on wake evidence or at 10:00 local; a day is `provisional` until then and `final` after, sticky; scoring gains two floors (sleep heart rate < 120 min drops the resting-HR input of Recovery, which is renormalised, `rhr` itself stays; < 60 min of sleep from the winning source makes `sleep_performance` `null`), so stored numbers change for thin nights and the model version is bumped (`GET /v1/model`; rescore history to fill `coverage` on old rows); `MORNING_SCORE` now waits for the first `final` scoring of the day with recovery and sleep, the silent refresh still follows every scoring. Old clients ignore the new fields. Swift: `ScoreStatus`, `ScoreCoverage`, `DailyScore.coverage`, `UserSource.samples7D` (wire key `samples_7d`; the app's `.convertFromSnakeCase` maps it to `samples7D`, capital D). |
| 2026-10-31 | **Workout duplicates** (extended the same day with `include_hidden`): `GET /v1/workouts?include_hidden=true` (optional, `true`/`false`, else `422`) also returns the hidden cross-source duplicates, each with `Workout.duplicate_of` (uuid?, the primary's id); the app's export passes it so the file is complete; without it, and on `GET /v1/days/{day}`, nothing changes. `Workout.also_recorded_by` (`[string]?`, omitted when none). **Behaviour:** workouts of one source with the same activity and start and end within 120 s of each other are folded to the most recently uploaded id (the older ids are removed, `404` afterwards, a Train session stays and is re-attached when the day is rescored); workouts of different sources with the same activity (or `other`) that overlap by at least 80 % of the shorter are listed once, as the primary with the other sources in `also_recorded_by`, in `GET /v1/days/{day}` and `GET /v1/workouts` (`GET /v1/workouts/{id}` still answers for the hidden one). Distances, counts and `muscular_load` attachment on affected days change when they are rescored. Swift: `Workout.alsoRecordedBy`, `Workout.duplicateOf`. |
| 2026-10-31 | **Deletions and HealthKit ids** (answers the app's request, `API_REQUESTS.md` → Sync and performance §2): `Sample.id` and `SleepSegment.id` (uuid?, the HealthKit object UUID); `SyncRequest.deleted` (`[{kind: sample \| sleep \| workout, id}]`, ≤ 2 000, `422` above); `SyncResponse.deleted` (`samples`, `sleep`, `workouts`); `ignored.<kind>.unknown_id` (an id the server cannot delete for this user; a re-sent deletion). **Behaviour:** deletions apply after the same request's records; a record with an `id` adopts a stored row with the same natural key (and a sample takes the new value), so a source re-writing a value under a new UUID does not double it; a record whose `id` is already stored is `duplicate`; deleted days are queued for rescoring (in `days_touched`); `ryft-session` workouts are not deletable (`unknown_id`); deleting a workout that has a Train session keeps the session; a failed deletion is a `503` the app re-sends; more than 5 000 entries in `workouts` is a `422` (nothing stored; the limit lives in this entry's request changes). Request bodies reject unknown fields (`400`), so a platform from before this entry would refuse `deleted` and `id`: ship the app change only after this entry is deployed (there is no flag). Swift: `DeletionKind`, `DeletedRecord`, `SyncDeleted`, `SyncResponse.deleted`, `IgnoredCounts.unknownId`, `Sample.id` / `SleepSegment.id` / `SyncRequest.deleted` on the app's own request types. |
| 2026-10-29 | **Minimum age 16**: `PATCH /v1/me` `birth_year`: the accepted range is 1920 to the current year − 16 (it was − 13); `422` otherwise. No field renamed or removed, no shape change. **Behaviour:** birth years stored before stay as they are, also those now outside the range (nothing re-checks or clears them; `max_hr` is unchanged); a client that sends such a value again gets `422`. Swift: none. |
| 2026-10-27 | **UUID case** (documentation only, behaviour unchanged): Conventions → UUIDs. The server accepts ids in upper or lower case (Swift's `JSONEncoder` writes upper case) and always writes lower case, so `results[].id` of `POST /v1/train/import` is lower case whatever was sent. |
| 2026-10-27 | **Training import, T13** (documentation only, no field, status or header changed): [Training import: answers to T1–T13](#training-import-answers) gains **T13**: `results` of `POST /v1/train/import` has one entry per submitted item whatever its status, and `X-Request-ID` is on `2xx` responses too. The anchor is unchanged. |
| 2026-10-26 | **Training import** (answers the app's T1–T12, [Training import: answers to T1–T12](#training-import-answers)): `POST /v1/train/import` (`source` `alpha_progression`; ≤ 5 plans and ≤ 50 sessions in a 1 MiB body; partial success, idempotent by id: per item `created` / `unchanged` / `updated` / `rejected` with a `code`; `days_touched` and `scoring` as in `SyncResponse`). `Session` and `SessionSummary` gain `origin` (`app` \| `import`, closed) and `import_source` (string?); `Set` gains `assist_kg` (number?, 0–200, bodyweight sets); `POST /v1/plans/{id}/enroll` takes an optional `EnrollPost` (`started_at`, `current_week`, `current_day_index`); error `code`s `import_in_progress` (`429`, `Retry-After: 10`) and `import_not_enabled` (`403`, the flag off for the account); feature flag `train.import` (off by default), checked by the server too. **Behaviour:** imported sessions are completed sessions at their original times and feed history, e1RM, records and `last_time`; they send no `SESSION_SCORED` or `PR` push, move no enrolment, and are rescored once per request (silent refresh push afterwards); the import needs the consent gate (`403 consent_required`; on this route `warn` acts as `on`); it has its own rate budget (bursts of 5, then one every 5 s); ≤ 2 500 sets per request, ≤ 300 per session, sessions of at most 24 h with sets within an hour of them; ids are derived per account; a resend never overwrites an item the app changed since the import (`newer_on_server`, sessions and plans); sessions older than 400 days are stored but not scored; model 2026.10.2 (`GET /v1/model`): `assist_kg` comes off a bodyweight set's moved weight (`max(0, body weight × factor + added − assist_kg)`) and an assisted set holds no record and gives no e1RM chart point, a set's load and a `pct_1rm` target use the best e1RM of the last 90 days (a `pct_1rm` target is `null` without a set in them), imported records give no insight card or push, and an import's dependent days end 90 days after its newest session and include later sessions without a body weight that hold a bodyweight exercise; a `bodyweight` plan target's `target_value` is validated 0–500 (it was unchecked); `POST /v1/exercises` with an archived custom exercise's id un-archives it (documented, unchanged); `PUT /v1/sessions/{id}` ignores `origin` and `import_source`. Old clients ignore every new response field. Swift: `SessionOrigin`, `Session.origin` / `importSource`, `SessionSummary.origin` / `importSource`, `SessionSet.assistKg`, `EnrollPost`, `TrainImportSource`, `TrainImportRequest`, `ImportKind`, `ImportStatus`, `ImportResult`, `TrainImportResponse`, `APIErrorCode.importInProgress` / `importNotEnabled`. |
| 2026-10-23 | Errors → NUL: a NUL (U+0000, `\u0000` in JSON) in a string of a request body, value or object key, is `422` with the error shape and no `code`; nothing is stored. It was a `500` where the text reached the database: `POST /v1/feedback` (`message`, the version and device fields, `request_ids`, `diagnostics`), Train names and notes (`PUT /v1/sessions/{id}`, `PUT /v1/plans/{id}`, `POST /v1/exercises`, `PATCH /v1/exercises/{id}`), `POST /v1/behaviors` (`name`, `name_de`) and `POST /v1/me/consent` (`app_version`); fields checked before (`tz`, notification categories, the push `token`, invite codes, `policy_version`, journal times) were and stay `422`. **`POST /v1/sync`** (was `500`) removes the NULs from its strings and accepts the page instead. `%00` or bytes that are not UTF-8 in the path or query are `400` (`GET /v1/exercises?q=` was `500`; an enum parameter such as `kind=%00` was `422`). A raw 0x00 byte in a body stays `400` (not JSON), a NUL in a header the HTTP server's plain-text `400`. Feedback `diagnostics` with bytes that are not UTF-8 or a lone surrogate is stored with U+FFFD in their place, and with a number beyond double precision is `422` (all three were `500`). **Behaviour:** a NUL in push `locale`, which was normalised away (`204`), is now `422`; `diagnostics` numbers are stored as double precision. No shape change; Swift: none. |
| 2026-10-22 | `DailyScore.calibrating_reason` (`short_history` \| `no_hrv` \| `no_rhr` \| null, closed enum), `baseline_hrv_days` and `baseline_rhr_days` (int?, the two N's behind `baseline_days = min(...)`) added. **Behaviour:** none for existing fields; the new ones are `null` on rows scored before they existed until rescored, and `calibrating_reason` is `null` exactly when `calibrating` is `false` (rule: `DailyScore` > `calibrating_reason`). Old clients ignore them. Swift: `DailyScore.baselineHrvDays` / `baselineRhrDays` / `calibratingReason`, `CalibratingReason`. |
| 2026-10-21 | `GET /readyz` of ingest no longer answers `503` while the event broker is unreachable (a sync's events wait in the outbox, so syncs keep being accepted). No shape change. |
| 2026-10-20 | **Accounts and sync state**: gates in `warn` mode with the `X-RYFT-Gate` response header (Errors); request ids are to be shown exactly as received; the `X-RYFT-Device-ID` request header and `User.account_hint`; `GET /v1/me/sync` (`SyncStatus`: `gate`, last sync, newest record per kind, today's scoring state, pending days, `expected_within_sec`, `resync_requested_at`); `DailyScore.scoring_state`; `SyncResponse.accepted` / `ignored` / `scoring`; the silent refresh push after every sync's scored days (Push). **Behaviour:** an unknown sample `type` or sleep `stage` is ignored and counted (`ignored.*.unknown_type`) instead of failing the sync with `422`; records more than 24 h in the future or older than 400 days are ignored (`outside_window`); identical re-sends no longer count in `samples` / `workouts` (`ignored.*.duplicate`). Swift: `ScoringState`, `AccountHint`, `TodayState`, `SyncStatus`, `SyncResponse` and its parts, `DailyScore.scoringState`, `User.accountHint`. |
| 2026-10-20 | **Beta** (external TestFlight): error `code` (`invite_required`, `consent_required`; `APIErrorBody.code`); consent to health-data processing (`POST`/`DELETE /v1/me/consent`, `User.consent`, `GET /v1/config` → `privacy_policy_version` / `privacy_policy_url`; `POST /v1/sync` needs it); invite codes (`POST /v1/me/invite`, `User.beta_access`); `User.birth_year` / `max_hr_source` and `PATCH /v1/me` `birth_year` / `max_hr_manual` (Tanaka estimate); `User.sources`; `SyncRequest.app_version` / `os_version` and `source_bundle_id` on samples, sleep segments and workouts; `model_version` on `DailyScore` and `Workout`, `GET /v1/model`; `POST /v1/feedback`; insights `no-heart-rate-source`, `max-hr-observed`. **Behaviour:** sync answers `403 consent_required` until the user consents, and nothing is scored without consent; with the beta gate on, accounts without a redeemed code get `403 invite_required`. Swift: `APIErrorCode`, `Consent`, `UserSource`, `SourceKind`, `MaxHRSource`, `ConsentPost`, `InvitePost`, `ModelInfo`, `ModelChange`, `FeedbackCategory`, `FeedbackPost`, the new fields. |
| 2026-10-19 | **Journal and behavior impact** (M5): `GET`/`PATCH`/`POST /v1/behaviors`, `DELETE /v1/behaviors/{id}` (25 built-ins, custom behaviors with app ids), `GET`/`PUT /v1/journal/{day}` (a saved day; unsent behaviors are unknown, not "no"), `GET /v1/behaviors/impact` (recovery, HRV % and sleep performance the morning after, yes − no with a 90 % bootstrap interval, unlocked at 5 + 5 days), insight `behavior-impact`. Swift: `BehaviorKind`, `BehaviorCategory`, `ImpactStatus`, `Behavior`, `BehaviorsPatch`, `BehaviorInput`, `JournalEntry`, `JournalDay`, `JournalPut`, `BehaviorEffect`, `ImpactNeeded`, `BehaviorImpact`, `BehaviorImpacts`. |
| 2026-10-19 | **Remote config and push** (M7 core): `GET /v1/config` (feature flags evaluated per user, `ttl_sec` 21600); `PATCH /v1/me/notifications` and `User.notifications`; `POST` / `DELETE /v1/devices/{id}/push`; the push notifications `MORNING_SCORE`, `SESSION_SCORED`, `PR`, `SYNC_STALE` and the silent refresh, with their localisation keys. Nothing is sent until the APNs key is configured. Swift: `RemoteConfig`, `NotificationCategory`, `QuietHours`, `NotificationPrefs`, `NotificationPatch`, `PushEnvironment`, `PushRegistration`, `RyftPushInfo`, `User.notifications`. |
| 2026-10-19 | **Sleep upgrades** (M4): `DailyScore.nap_min`, `sleep_quality`, `sleep_consistency` and the need breakdown (`sleep_need_base_min`, `_strain_min`, `_debt_min`, `_nap_min`); `DayDetail.sleep.need` and `restorative`; `SleepRange.avg_consistency`, `bedtimes`, `days[].consistency` / `nap_min`; `User.sleep_base_source` / `sleep_base_learned_min` / `sleep_base_learned_at` and `UserPatch.sleep_base_manual`; `GET /v1/sleep/plan`; trend metrics `sleep_quality`, `sleep_consistency`, `nap_min`; insights `sleep-consistency-low`, `nap-credit`, `baseline-learned`. **Behaviour, no shape change:** `quality` is now its own score instead of a copy of sleep performance, so quality values and labels change; a nap lowers the following night's need; the baseline is learned weekly unless set by hand. Rescore history to fill past days. Swift: the new fields and types, `UserPatch` joins the mirror. |
| 2026-10-19 | **Train** (M3b): exercise library (`/v1/exercises`, history and records), plans with an enrolment (`/v1/plans`, `/v1/plans/today`), and logged sessions (`PUT /v1/sessions/{id}` with merge and a `409` that carries the server's copy, `…/complete`, list, detail, delete). `DailyScore.strength_min` / `volume_kg`, `Workout.muscular_load` / `session_id`, `DayStrain.muscular_trimp` / `sessions`, trend metrics `strength_min` and `volume_kg`, insight `pr`, status `403`. **Behaviour:** `strain` now includes the muscular load of completed sessions, so a day (or workout) with a logged session but no heart rate has a strain. Swift: the Train types, `Workout` joins the mirror. |
| 2026-10-18 | A per-IP limit at the edge (20 requests/s, bursts of 50) answers `429` with a plain-text body before the per-user limit applies. No shape change. |
| 2026-10-18 | `POST /v1/me/apple-authorization` added (the Sign in with Apple authorization code, so deletion can revoke the Apple grant). `DELETE /v1/me` responses add `apple_token_revoked` (nullable). Swift: `AccountDeleted.appleTokenRevoked`, `AppleAuthorization`. |
| 2026-10-18 | `DailyScore.steps` / `active_kcal` and `DayStrain.steps` / `active_kcal` added (nullable, daily totals after source de-duplication), with trend metrics `steps` and `active_kcal`. Rescore history to fill past days. |
| 2026-10-18 | Scoring: overlapping HealthKit sources are no longer mixed or summed (see `SCORING.md`). Heart rate is taken from one source per hour, sleep from one source per night. Values change for users with two devices: strain, sleep totals and stages, and the workout curve, which now shows only the winning source. No shape change. |
| 2026-10-18 | `DELETE /v1/me` added (account deletion: all data, then the Supabase auth user). Afterwards that user's tokens get `401` everywhere except a repeated `DELETE /v1/me`. Swift: `AccountDeleted`. |
| 2026-10-18 | **Request IDs and hardening**: every response carries `X-Request-ID`, and error bodies add `request_id` (`APIErrorBody.requestId`). `500` bodies no longer include internal error text. Request bodies other than `POST /v1/sync` are limited to 64 KiB, and an oversized body is `413` (was `400`). Per-user rate limits (`429` + `Retry-After`) and request timeouts (`503 "request timed out"` + `Retry-After`) were added, plus no-cache and security headers on every response. |
| 2026-10-18 | **Auth: Supabase access tokens** replace the shared API key; every response is scoped to the token's user, created on first request. `401` now strictly means "refresh / sign in again", `503` (with `Retry-After`) "retry". `User.email` and `User.provider` added. `POST /v1/recompute` answers `429` within a minute of the previous request. |
| 2026-10-18 | Production host `https://api.ryftapp.de` documented (both services, HTTPS only). No API change. |
| 2026-10-18 | Fixes: a workout running past midnight is scored on its whole window (was: only the part before midnight); `DayDetail.strain` is non-null whenever `score.strain` is; `PATCH /v1/me` returns `500`, not `422`, when the database fails; the 400-day recompute limit counts calendar days, so ranges across DST are judged the same by api and scoring. |
| 2026-10-18 | `DailyScore.baseline_days` added; `details` keys read by existing clients frozen. |
| 2026-10-18 | Errors: unknown routes and methods return a JSON `404` (was plain text); `GET /v1/days` and `/v1/workouts` with `from > to` return `422` (was `200 []`); `POST /v1/recompute` over 400 days returns `422` (was `202`, then failed in scoring). |
| 2026-10-18 | `GET /v1/insights` added. |
| 2026-10-18 | `GET /v1/trends` and `DailyScore.hrv_baseline_ms` / `rhr_baseline` added. |
| 2026-10-18 | `GET /v1/workouts/{id}` (heart-rate curve, zone minutes, TRIMP) and `DayDetail.strain` added. |
| 2026-10-18 | `DayDetail.sleep` (typed night with stages and hypnogram) and `GET /v1/sleep` added. |
| 2026-10-18 | `DailyScore.readiness` and `DailyScore.state` added. |
| 2026-10-18 | Initial v1: sync, me, days, day detail, workouts, recompute. |
| 2026-11-27 | **[Fitness tiles](#fitness-tiles): VO₂ max, its 7-day change, heart-rate recovery and active time** (D304, D311). `GET /v1/days` and `GET /v1/days/{day}` serve `DailyScore.vo2max`, `vo2max_delta_7d`, `hrr_bpm` and `active_min`. The three sample-based fields are computed on read. Active time is stored by model 2026.11.2 and appears on earlier scores when they are rescored. The never-scored day placeholder returns all four fields as `null`. `hrr_bpm` stays `null` for every account until the server stores `heart_rate_recovery` (`flags["sync.fitness_types"]` on and the bundled privacy update live). |
