# RL D.1 + D.2: a score that stays low

Brief: head architect, 21 Dec (for 24 Dec), root plan §4 RL. Branch `test/low-band` from `origin/main` (33e48152).
No change to scoring behaviour; no constant moves; no new endpoint, migration, decision or model number.

## Tickets

### D.1 · Three synthetic people, 60 days each (`internal/scoring`, pure functions)
Owner: Codex (writes), platform-lead (verifies). File: `backend/internal/scoring/low_band_test.go`.

The test chains the same pure steps `computeDay` runs (`splitSleep` → `baselines` → `sleepNeed` → `recoveryOf`) over
a history it builds itself the way the engine stores it (`store.History`, newest first, 30 calendar days), seeded RNG.

- A: low HRV baseline (around 20 ms, stable), normal resting HR and sleep.
- B: no HRV at all (and no respiratory rate: the Garmin/Oura/Polar-through-Health case), resting HR and sleep only.
- C: shifted sleep, bed 02:00 and up 10:00, stable.

Acceptance:
- deterministic (fixed seed), Europe/Berlin, a range without a DST change;
- "after calibration": `!Calibrating`; for B, which is calibrating for ever by design (`no_hrv`), the days once
  the resting-HR baseline has `MinBaselineDays` nights; the test pins that B stays calibrating with reason `no_hrv`;
- each person is in the low band (`recovery < 34`, the app's red) on at most 10 % of those days, and never on 5 of
  any 7 consecutive days (the D.2 measure);
- `go test -run TestLowBand -v` logs per person the band per day and the driver of each low day;
- a section in `docs/SCORING.md` states the threshold and why.
- If the model pins someone low: no constant moves; the expectation is kept inverted or skipped with the numbers.

### D.2 · The operations read (counts only)
Owner: Codex (writes), platform-lead (verifies). Files: `scripts/sql/low_recovery_counts.sql`, a test in
`backend/internal/store/` that seeds `daily_scores` and runs the file read-only (the `workout_copies_counts.sql`
pattern), a runbook section in `docs/OPERATIONS.md`.

Acceptance: one result set, one row per local day of the last 28: accounts with a recovery that day, accounts in the
low band on ≥ 5 of the 7 days ending that day, accounts that never left the low band since calibration (≥ 7
calibrated scored days, all < 34). No ids, no health values, deleted accounts left out.

## Gate (the owner's rules, 2026-12-08)
`make lint`, `go vet ./...`, `go test ./...`, `make cloudrun-check`, `make smoke` (no container runtime on this Mac:
CI's `smoke` and `test` are the proof), no web change.

## Review classes
6 failure paths, 8 logs, 9 numbers apply (brief). Others not applicable (no write path, no flag, no app copy).

## Risks, rollback
Test- and docs-only plus one read-only SQL file: revert the PR. Nothing ships to Cloud Run behaviour; `deploy.yml`
rolls the images (unchanged code) as on any merge.

## Needs the owner
Run the SQL in the Supabase SQL editor (OPERATIONS → the new section) when he wants the numbers.
