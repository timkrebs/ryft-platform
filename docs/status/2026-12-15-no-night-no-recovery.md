## No recovery without a night; carried resting HR out of the baseline (2026-12-15, D434)

- **PR.** Branch `scoring/no-night-no-recovery`.
- **Done.** `scoring.HasNight` (sleep segment, overnight HRV or overnight breathing rate). A day without a night has
  `recovery` and `readiness` `null` and `DailyScore.recovery_missing: "no_night"` (`details.no_night`); strain and the
  rest are unchanged. A carried resting HR (`details.rhr_carried`) no longer counts in the resting-HR baseline, its N
  or the calibration window; `BehindHistoryDays` counts the same way. Model 2026.12.4 with its changelog entry;
  `docs/API.md`, `docs/SCORING.md` → No night, no recovery, OPERATIONS → Rescoring.
- **Open.** The golden files for 2026.12.4 (`make golden-update` with a throwaway Postgres) if they are not in the
  PR yet. The app decodes `recovery_missing` later (Swift mirror in the API changelog).
- **Deploy.** The merge ships it: `deploy.yml` rolls the scoring image (and api, which serves the field); no
  migration. Then the one-off 455-day rescore job (OPERATIONS.md → Rescoring → Every account on GCP).
  `docs/work/2026-12-15-no-night-no-recovery/affected_days.sql` counts the days scored without a night, read-only.
