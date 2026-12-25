## Garmin decoder in the observed structure (2026-12-25, D468, step 2)

- **PR.** `fix/garmin-decoder`. Step 1 is #482 (`cmd/garmin-shapes -failed`), owner command in
  `docs/work/garmin-shapes/OWNER-COMMAND.md` on that branch.
- **Done.** `hrv` and `sleep` decode the owner-observed structure; inner shapes are the marked assumptions A1–A6;
  bounded parse reason codes; hold mode unchanged (a new delivery goes `accepted → held`). Changes no score.
- **Open.** The owner's fixtures of the two failed rows (before 31 Dec 06:29 UTC) confirm A1–A6; steps 3–6 of
  D468 (apply, delivery state, HRV metric, one night, late data) with model versions.
- **Deploy.** Merge to main runs `deploy.yml`: the migrate job (no migration), ingest rolls. Nothing for the owner
  to run for this step.
