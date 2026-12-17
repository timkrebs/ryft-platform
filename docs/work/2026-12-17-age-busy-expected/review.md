# PR #427 review: RYFT Age busy save

## Codex round 1 (head ed9970cd, classes 1, 2, 8, 9, static)

1. Class 1, consent: no defect. Each try takes lockApply and rechecks grant id, birth year, profile and age_rev.
2. Class 2, stale state, P2: A reads and loses the lock wait. During A's pause a sync commits new inputs and read B
   saves the week from them. A's retry then overwrites B's newer row, because the upsert compares digests only and
   has no freshness check. On main, A would have answered busy. No test covers it.
3. Class 8, P2: every 55P03 in the transaction becomes ErrAgeBusy. A table lock that blocks the week insert after
   lockApply succeeded would now be an expected 503 with no Sentry event. A stuck apply-lock holder is hidden too.
4. Class 8, P3: a shutdown during the pause returns ErrAgeBusy, so it logs `busy`, not `canceled`, and is marked expected.
5. Class 8, P3, pre-existing: the production context logger puts user_id on the save's WARN line. Out of scope.
6. Class 9: no defect. The only new constant names the existing 500 ms.
7. Test flake, P3: the fixed 750 ms release can land after the second wait on a slow CI, when the waiter is first
   seen late and the jitter is near zero.

## Disposition

- 2: fixed for the second try, which is the window this PR adds. Its week upserts and explicit deletes apply only
  when the stored row's computed_at is not after the read's (`AgeWrite.ReadAt`, the rows' computed_at). The first try
  is unchanged from main, so no existing write's behaviour moves. Tests cover both orders for an upsert and for a
  delete. Left as on main: a week that a newer read *deleted* in the pause can be inserted again by the older retry,
  and the next read deletes it again (its digest differs). An erasing change (check-in delete, PATCH) advances
  age_rev, so the retry is refused with `profile_changed` in that case anyway. The same read-then-save race on the first
  try is pre-existing on main. A general freshness guard is a follow-up for the head architect.
- 3: fixed. Only a 55P03 at lockApply is busy. A later one (batch, history read) is `error`: an ERROR line and a
  Sentry event. A stuck holder is accepted: the WARN lines stay, and the holder's own request times out (15 s/50 s)
  and reports there.
- 4: fixed. A cancel during the pause returns the context error, which logs `canceled` and is not marked expected.
- 5: not changed (pre-existing, the request logger's own field; no health value).
- 7: fixed. The pause can be pinned on the Store in tests, and the test releases the lock once it sees the first wait
  end, during the pause. No fixed sleep.
