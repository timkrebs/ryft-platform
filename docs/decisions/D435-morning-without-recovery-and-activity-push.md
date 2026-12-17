## D435 — The morning push without Recovery, and one push per scored activity (2026-12-15)

**Decision (RFT-116, beta scope row 2).** A day without a night (D434) still gets its morning notification, and it says
so without a number. A workout that gets its strain gets one notification, once. `push.enabled` and the existing
preferences gate both. No new flag. Migration 0111.

**The five morning cases, before → after.**

1. Apple Watch night with HRV, scored: `MORNING_SCORE` "Recovery 82%" with the readiness sentence when the day's
   first recovery lands. Unchanged.
2. Garmin night (sleep, resting HR, no HRV), scored without HRV (D294): the same alert with its recovery. Unchanged.
3. No night (`no_night`), daytime data only: nothing was sent (scoring emits the morning event only for a first
   recovery). Now notify's tick "morning check" sends `MORNING_SCORE` with `MORNING_NO_NIGHT_TITLE` / `_BODY`
   ("Your day is in" / "No night data yet, so no Recovery for now."), no argument, from 10:00 local. 10:00 is the
   ceiling at which a day turns final (`docs/API.md` → Push), so a night still syncing in the early morning gets its
   scored alert first. It stops at 21:00 (`StaleToHour`, so nobody is woken). Quiet hours hold it: a later tick sends
   it when they end.
4. The night arrives late: before, the first recovery sent the alert whenever it landed (still true when nothing went
   out yet). After a no-night alert, the late night's event finds the day's `MORNING_SCORE` claim and sends **no
   second alert**; its silent refresh still goes (the `REFRESH` claim is separate). That is the existing rule (one
   claim per user, day and category, D72), not a new one; the copy says "yet" so it stays true. If the night lands
   between the check's read and its claim, the check sends the scored morning instead (it reads the score after the
   claim, as the event path does).
5. Calibrating (first nights): a scored first night sends "Recovery x%" with the calibrating sentence, unchanged. A
   first day without a night is case 3. No case shows a number that is not served; there is no "1 %".

**The activity push.** `ACTIVITY_SCORED`, `Strain 9.5.`, opening the workout's day. Trigger: notify's handler of the
`refresh` event, which scoring publishes through the outbox (D101) after it scored a sync's or a direct connection
record's days; an import or a disconnect is history and announces nothing. The store lists the user's workouts with
strain that ended within `SessionFresh` (12 h, the horizon after which a session is "scored, not announced") and
skips a strength session's workout, a cross-source duplicate (`duplicate_of`), anything already claimed, and any
workout whose fold chain (`workout_folds`, D425/RFT-216, followed back from the kept copy) or hidden duplicates hold a
claim: a copy that replaces an announced workout is the same activity. Each workout has its own claim in
`notifications_sent` (`ACTIVITY_SCORED:<workout id>`), written before the send, released only when no device got it
(D100; a redelivery or the next sync's event finds the claim). The metric label and the log line say
`ACTIVITY_SCORED`, never the workout.

**Preferences.** No new category key: the `SESSION_SCORED` toggle ("workouts") gates it, so `GET /v1/me` and
`PATCH /v1/me/notifications` keep their four keys and an older app gets no unknown toggle. A workout scored while the
toggle is off or during quiet hours is settled with a claim and no send, so it is never announced later (a session in
quiet hours is dropped the same way). Owner-reversible: a toggle of its own is an additive category later.

**Consent.** Both reads require a current `health_processing` consent, and so does every send (review of #386,
class 1): a `MORNING_SCORE` (both the scored event's and the check's) and an `ACTIVITY_SCORED` push holds its device
binding in a transaction that first takes `lockApply`, the lock `RevokeConsent` takes, and requires a current consent
under it (`store.HoldHealthPushBinding`), for each device and each resend, until APNs answers. A withdrawal that
committed first stops the push before the next device; one that comes later waits for that answer (as for the coach
guardrail, D424). The claim stays, so a later grant does not replay the refused push. This closes the same gap the
scored morning push had on `main` before. `SESSION_SCORED` and `PR` kept the plain hold until the hardening below.

**Once per activity, also in a race.** The list is a hint; the claim decides. `store.ClaimActivity` writes a workout's
claim under `lockApply` (the lock of the fold, `SetWorkoutDuplicates` and the withdrawal) only while the workout is
still the kept copy with a current consent and nothing in its chain holds a claim, so a fold or a duplicate marking
between two handlers' lists leaves one alert. When every device's binding changed after the read, the batch stops and
gives the claim back, and the next event's fresh read announces it.

**An empty day is not "in".** A range rescore also stores an empty day (no night, so `no_night`). The check requires
day data: steps, heart-rate minutes, active energy or a workout.

**Hardening (2026-12-17, before the testers get push).** Four residuals of #386 closed, no migration, no new number:
- *A failed send leaves the morning alert to the next sender* (C6). A `MORNING_SCORE` claim whose send reached no
  device is no longer deleted: it stays with `devices = -1`, *undelivered* (`store.NotificationUndelivered`; a claim
  is written with 0 and settled with the count APNs accepted, so no other row has -1). `ClaimNotification` takes an
  undelivered claim over (of two takers one wins); a held or settled claim is never taken over, so a send in flight
  is never repeated. `NoNightCandidates` lists an undelivered day again even after its night arrived, so a scored
  event that met the morning check's claim and gave way still gets its alert: the next tick (or the day's next scored
  event) sends the scored morning, once, worded as the event would (the brief prompt where the brief is served).
  APNs answering 429 or 5xx on every device, and every device's binding changed before the send, count as no
  delivery too (undelivered), not as a settled send. A gate's hold (push flag off) still deletes the claim, as
  before. A withdrawal after the claim (and a new grant since) neither lists it again nor lets a scored event take
  it over (`ClaimNotificationAt`'s takeover requires no withdrawal after the claim); a new policy version's grant
  without a withdrawal does not count. When the brief wording's rollout cannot be read, the tick sends nothing and
  leaves the claim undelivered.
- *The day is re-read under the claim* (S4). `MorningScore` reports `NoNight` (no night, with day data); a day emptied
  between the check's read and its claim sends nothing (`stale`) and stays undelivered for a later tick.
- *Consent at the send for sessions* (class 1). `SESSION_SCORED` and `PR` take `HoldHealthPushBinding` too: a
  withdrawal after the event was read stops the push before the next device; the event is not failed (no retry
  storm) and the claim stays, so a later grant does not replay it. Every health delivery now keeps the grant its
  first device saw (a refused hold leaves it as it was) and requires it for the later devices and resends, so a
  withdrawal and a new grant between two devices stop the rest; with the claim's generation the first device also
  requires that nothing was withdrawn after the claim.
- *A failed give-back is retried* (S2). A release or undelivered mark that fails is logged as `release claim` with
  the category and the error's class or SQLSTATE alone (no account, request, day or error text: class 8). A morning
  claim's is tried again at the start of the next morning check (`store.RetryGiveback`) against the claim's
  generation, its `sent_at` as `ClaimNotificationAt` returned it: the retry touches the claim only while it is still
  that held, unsettled claim (`devices = 0`, the same `sent_at`). A first attempt that did land, a takeover and a
  settlement all move or settle it, so a retry never reopens an alert, whatever the clocks say. Other categories'
  failed give-backs are logged only (as on `main`), a guardrail's with its own line (D361, security review R2).
  Notify runs one instance at `minScale` 0, so a restart before that tick loses the retry; the line remains.

Left as residuals: the duplicate-then-folded workout (S1) needs the fold to keep `duplicate_of` (ingest, another code
path); quiet hours that end in the last tick period before 21:00 (C9) need the tick period as a number in notify,
which is the head architect's to give (and an in-memory "previous tick" does not survive `minScale` 0). From the
hardening's reviews: a lost APNs response (the request may have arrived) counts as no delivery, so the alert can come
twice (C5, as on `main`: closing it would lose more mornings than it saves, the owner's call); the day can still
empty in the milliseconds between the read under the claim and the first device's hold (closing it means reading the
day under scoring's write lock); an absent `push.enabled` sends and a flag hold deletes the claim (D416, as on `main`);
push log lines other than `release claim` carry the account from the context (C3, an account-wide logging decision).

**Index.** None at today's size: the check runs once per 15-minute tick over three days of `daily_scores` (a seq scan
of a beta-sized table) and filters by the primary keys of `push_tokens`, `consents` and `notifications_sent`. A
day-leading partial index (`daily_scores (day) WHERE recovery IS NULL`) is the step when the table nears a million rows.

**Not done.** No new flag; no scoring change (the morning event stays "first recovery"); the app must ship the four
keys and the `ACTIVITY_SCORED` category before `push.enabled` goes on.

**Rollback.** Re-pin the old notify image: the morning check and the activity push stop; migration 0111's grant
stays unused. Claims already written stay and mean nothing to the old image. After the hardening, an older notify
image treats an undelivered (`devices = -1`) claim as sent: that day's morning alert is not retried, nothing is sent
twice.
