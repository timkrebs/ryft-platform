# Review · PR #459 (code-reviewer, round 1, on c573d657)

No blockers.

Should fix
1. low_band_test.go:39-42 — every night is ~8 h asleep against a need of ~480–490 min, so sleep performance is
   90–100 every night; B (rhr + sleep only) cannot reach red at all (lowest 49), A and C need ~1.6 SD on every signal,
   not "about one SD". Fix: sleep around the need with real spread and awake time; SCORING.md: a no-HRV person
   reaches red only through short sleep (weights); correct the SD claim.
2. low_recovery_counts.sql:24-34 — never_left_low never resets: an account that stops syncing after 7 red days is
   counted on every later date. Fix: require a scored day in the 7-day window, or document the stickiness.

Nits
3. sql:7 — rows scored before 0027 (calibrating, reason NULL) count as not calibrated.
4. sql:4,9 — current_date in the SQL editor is UTC; day is local; the newest row is partial. Say so in OPERATIONS.
5. store test:19,64 — seeds each take their own current_date; a run across DB midnight shifts them. Read today once,
   seed explicit dates.
6. low_band_test.go:16,101 — the 5-in-7 check counts only days after calibration; the SQL counts calibrating days too.
7. store test:27 — `dupUser // no days` adds no case.

Checked sound: history mirroring, 5-in-7 logic, SQL mechanics, all 28 expected rows, isolation, determinism, docs counts.

## Lead's call
1 fix (test + docs). 2 fix in SQL (require a scored day in the 7-day window ending that day) + test case.
4, 5, 6 fix. 3 document only (rescore fills the reason, OPERATIONS → Rescoring). 7 drop the line.
