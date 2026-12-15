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

**Consent.** Both reads require a current `health_processing` consent at read time, right before the claim and the
send, so a withdrawal stops a push that was not yet claimed.

**Not done.** No new flag; no scoring change (the morning event stays "first recovery"); the app must ship the four
keys and the `ACTIVITY_SCORED` category before `push.enabled` goes on.

**Rollback.** Re-pin the old notify image: the morning check and the activity push stop; migration 0111's grant
stays unused. Claims already written stay and mean nothing to the old image.
