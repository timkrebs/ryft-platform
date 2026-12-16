## The morning push without Recovery, and one push per scored activity (2026-12-15, D435, RFT-116)

- **PR.** Branch `notify/n5-morning-and-activity`.
- **Done.** notify's tick "morning check" sends `MORNING_SCORE` with `MORNING_NO_NIGHT_*` (no number) for a
  `no_night` day from 10:00 to 21:00 local, under the day's one morning claim. `ACTIVITY_SCORED`: one alert per workout
  with strain, within 12 h of its end, after a sync's refresh event, deduplicated through `workout_folds` and
  `duplicate_of`, gated by the `SESSION_SCORED` toggle and quiet hours. Migration 0111 lets notify read
  `workout_folds`. `docs/API.md` (push table, keys, changelog), OBSERVABILITY.
- **Open.** The app ships the four keys and the `ACTIVITY_SCORED` category. The owner's device test of the five
  morning cases, then `push.enabled` on.
- **Deploy.** The merge ships it: `deploy.yml`'s migrate job applies 0111, then notify rolls (scoring and api
  unchanged in behaviour).
