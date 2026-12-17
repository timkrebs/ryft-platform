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

## Codex round 2 (head 01897ec2, re-check of the round-1 fixes, static): no high finding

1. Class 2: the guards close the overwrite, and ReadAt equals the rows' computed_at. The second try can still
   re-insert a week that a newer read deleted (accepted below). `now` is taken before the snapshot, so two overlapping
   reads can take their snapshots in the other order than their times. Then the retry skips a row whose data is
   older, and the next read writes it. That is a skip, never a stale overwrite.
2. Class 8: `consentUnderLock` also reads `consents` after the lock, so a table lock that blocks that read is still
   busy. Fixed in round 2: the save runs `lockApply` itself, and only a 55P03 on that statement is busy.
3. Cancel during the pause is fixed. It has no store test: it needs a server stop in the pause, and the mapping is
   covered by `TestAgeWriteLogReasons` (canceled).
4. The test still depends on timing in theory: a slow release plus the save inside the pause against a 500 ms pause.
   Fixed in round 2: the pinned pause is two lock waits. The newer-upsert and newer-delete cases are the positive
   controls of "both orders".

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
